"""Offline controls. Never invoke a real tool or system service."""
import contextlib
import io
import os
import unittest
from unittest.mock import patch

import local_qa as qa


class LocalQA(unittest.TestCase):
    def exercise(self, mode, denied=(), broken=False, compiler="1.27.4", lint="2.16.0"):
        calls = []

        def run(args, cwd="."):
            calls.append((cwd, args))
            if args == ["go", "version"]:
                return 0, "go version go1.27.4 darwin/arm64"
            if args == ["golangci-lint", "version"]:
                return 0, f"golangci-lint has version {lint} built with go{compiler}"
            if args == ["go", "env", "GOFLAGS"]:
                return 0, os.getenv("GOFLAGS", "")
            if args == ["node", "-v"]:
                return 0, "v24.22.3"
            if args[:2] == ["go", "list"]:
                return 0, ("." if cwd == "desktop" else
                           "./internal/domain\n./internal/adapter/httpapi\n"
                           "./cmd/kbengine\n./internal/adapter/keychain")
            self.assertEqual(args[:2], ["go", "test"])
            if broken and cwd == "." and ("./internal/domain" in args or "./..." in args):
                return 1, "FAIL bind: permission denied"
            return 0, "ok"

        out = io.StringIO()
        with patch.object(qa.sys, "platform", "darwin"), patch.object(qa, "run", run), patch.object(qa, "probe", lambda k: "denied" if k in denied else ""), \
                patch.object(qa.shutil, "which", lambda k: "/fixture/" + k), \
                patch.object(qa.Path, "is_file", return_value=True), contextlib.redirect_stdout(out):
            code = qa.main(mode)
        return code, out.getvalue(), [(d, a) for d, a in calls if a[:2] == ["go", "test"]]

    def test_keychain_commands_are_scoped_to_one_temporary_store(self):
        with patch.object(qa.subprocess, "run") as command:
            command.return_value.returncode = 0
            self.assertEqual(qa.probe("keychain"), "")
        create, dispose = [call.args[0] for call in command.call_args_list]
        self.assertEqual(create[:-1], ["security", "create-keychain", "-p", "test"])
        self.assertEqual(dispose, ["security", "delete-keychain", create[-1]])
        self.assertTrue(qa.Path(create[-1]).is_absolute())
        self.assertEqual(qa.Path(create[-1]).name, "qa.keychain")

    def test_diagnostics_cannot_opt_in_to_live_tests(self):
        names = ["LEDGER", "KB_BLOB_LIVE_BUCKET", "KB_BLOB_LIVE_TOKEN_FILE",
                 "KBENGINE_LOCALSTACK_RESTORE", "KB_BROWSER_E2E", "DVK_HOME_E2E"]
        with patch.dict(os.environ, dict.fromkeys(names, "fixture")), patch.object(qa.subprocess, "run") as command:
            command.return_value.stdout = ""
            qa.run(["go", "test", "./..."])
            child = command.call_args.kwargs.get("env", os.environ)
            self.assertFalse(set(names) & child.keys())
            self.assertIn("PATH", child)

    def test_filters_are_rejected_before_testing(self):
        for value in ("-run=^NoSuchTest$", "-skip=.", "-test.run=^X$", "-list=.", '"-skip=."', "'--run=X'", '"-v""-skip=."'):
            with self.subTest(value=value), patch.dict(os.environ, GOFLAGS=value):
                code, out, calls = self.exercise("diagnose")
                self.assertEqual((code, calls), (2, []))
                self.assertIn("GOFLAGS", out)

    def test_only_go_space_bytes_separate_flags(self):
        # Python whitespace also includes NBSP and VT. Go keeps these inside
        # the tags value, so the quote after them does not start a new field.
        for ws in ("\u00a0", "\v", "\f"):
            with self.subTest(ws=ws):
                self.assertTrue(qa.filters_tests(f'-tags=x{ws}" -skip=.*|"'))
        for ws in (" ", "\t", "\n", "\r"):
            with self.subTest(ws=ws):
                self.assertTrue(qa.filters_tests(f'-mod=readonly{ws}"-skip=."'))

    def test_build_flags_do_not_filter_tests(self):
        with patch.dict(os.environ, GOFLAGS='"-ldflags=-s -w" -mod=readonly'):
            self.assertEqual(self.exercise("gate")[0], 0)

    def test_old_lint_rebuilt_on_new_go(self):
        code, _, calls = self.exercise("gate", lint="2.12.2")
        self.assertEqual((code, calls), (2, []))

    def test_old_lint_stops_gate(self):
        code, out, calls = self.exercise("gate", compiler="1.26.2")
        self.assertEqual((code, calls), (2, []))
        for detail in ("PATH", "/fixture/golangci-lint", "1.26.2", "1.27"):
            self.assertIn(detail, out)

    def test_gate_cannot_pass_with_missing_capabilities(self):
        for kind in ("tcp", "unix", "keychain"):
            code, out, calls = self.exercise("gate", (kind,))
            self.assertEqual((code, calls), (3, []))
            self.assertIn(kind + " denied", out)

    def test_complete(self):
        code, out, calls = self.exercise("diagnose")
        self.assertEqual(code, 0)
        for directory in (".", "desktop"):
            self.assertIn((directory, ["go", "test", "-count=1", "./..."]), calls)
        self.assertIn("skipped=0", out)

    def test_restricted(self):
        code, out, calls = self.exercise("diagnose", ("tcp", "unix", "keychain"))
        self.assertEqual(code, 3)
        for name in ("tcp", "unix", "keychain", "./internal/adapter/httpapi", "./cmd/kbengine", "desktop"):
            self.assertIn(name, out)
        self.assertIn("./internal/domain", str(calls))
        self.assertIn("^TestKbAuth_Copy$", str(calls))
        self.assertNotIn("./...", str(calls))
        self.assertNotIn("./internal/adapter/keychain", str(calls))

    def test_unix_only(self):
        code, _, calls = self.exercise("diagnose", ("unix",))
        self.assertEqual(code, 3)
        self.assertIn("./internal/adapter/httpapi", str(calls))
        self.assertNotIn("./cmd/kbengine", str(calls))

    def test_failure_wins_even_with_bind_message(self):
        for denied in ((), ("tcp",)):
            code, out, _ = self.exercise("diagnose", denied, broken=True)
            self.assertEqual(code, 1)
            self.assertIn("FAIL", out)


if __name__ == "__main__":
    unittest.main()
