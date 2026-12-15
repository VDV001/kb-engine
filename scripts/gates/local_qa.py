"""Local Go diagnostics. Never infer a skip from a test failure."""
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
from pathlib import Path

# Whole packages using httptest/listeners. Unknown packages always run.
TCP = {"./cmd/kbengine-mcp"} | {
    "./internal/adapter/" + name for name in (
        "blob/blobs3 embedhttp ghrelease google httpapi imagegen "
        "kbserver linkcheck llm modelprices monium mpstats ozon stt weblink"
    ).split()
}


def run(args, cwd="."):
    try:
        env = os.environ.copy()
        if args[:2] == ["go", "test"]:
            # Never opt into a live service or a subprocess helper by inheritance.
            for name in list(env):
                if name.startswith(("KB_", "KBENGINE_", "DVK_")) or name == "LEDGER":
                    del env[name]
        p = subprocess.run(args, cwd=cwd, stdout=subprocess.PIPE, text=True, env=env)
        return p.returncode, p.stdout.rstrip("\r\n")
    except OSError as exc:
        return 127, str(exc)


def probe(kind):
    try:
        if kind == "tcp":
            with socket.socket() as s:
                s.bind(("127.0.0.1", 0))
                s.listen()
        else:
            with tempfile.TemporaryDirectory() as tmp:
                if kind == "unix":
                    with socket.socket(socket.AF_UNIX) as s:
                        s.bind(str(Path(tmp, "q.sock")))
                        s.listen()
                else:
                    path = str(Path(tmp, "qa.keychain"))
                    for action in (["create-keychain", "-p", "test"], ["delete-keychain"]):
                        p = subprocess.run(["security", *action, path], capture_output=True, timeout=10)
                        if p.returncode:
                            return f"security {action[0]} exit={p.returncode}: {p.stderr.decode(errors='replace').strip()}"
    except (OSError, subprocess.TimeoutExpired) as exc:
        return str(exc)
    return ""


def version(value):
    return tuple(map(int, value.split(".")))


def filters_tests(flags):
    # cmd/internal/quoted.Split accepts quotes at the start of a field,
    # with no shell escapes. A quoted field may be followed immediately by another.
    for token in re.findall(r"""'[^']*'|"[^"]*"|[^ \t\r\n]+""", flags):
        if token.startswith(("'", '"')):
            token = token[1:-1]
        name = token.partition("=")[0].lstrip("-").removeprefix("test.")
        if name in {"run", "skip", "list", "exec", "short", "c", "help"}:
            return True
    return False


def tools():
    required = []
    errors = set()
    for cwd in (".", "desktop"):
        mod = Path(cwd, "go.mod")
        minimum = re.search(r"^go ([\d.]+)", mod.read_text(), re.M)[1]
        required.append(version(minimum))
        rc, output = run(["go", "version"], cwd)
        print(mod, "requires", minimum, shutil.which("go"), output)
        match = re.search(r"\bgo(\d+\.\d+\.\d+)\b", output)
        if rc or not match or version(match[1]) < required[-1]:
            errors.add("go")
        rc, flags = run(["go", "env", "GOFLAGS"], cwd)
        if rc or filters_tests(flags):
            print("TOOLCHAIN: check go env GOFLAGS for test filters or execution overrides")
            errors.add("go")

    rc, output = run(["golangci-lint", "version"])
    print(shutil.which("golangci-lint"), output)
    compiler = re.search(r"built with go(\d+\.\d+)", output)
    target = max(required)[:2]
    release = re.search(r"version v?(2\.\d+)", output)
    if (rc or not release or not compiler or version(compiler[1]) < target
            or (target >= (1, 27) and version(release[1]) < (2, 13))):
        print("TOOLCHAIN: put golangci-lint v2.13+ built with Go >= %d.%d first in PATH" % target)
        errors.add("lint")
    rc, output = run(["node", "-v"])
    print(shutil.which("node"), output, "(CI: Node 24)")
    if rc or not output.startswith("v24."):
        errors.add("node")
    bundle = Path("frontend/dist/index.html").is_file()
    print("frontend/dist:", "ready" if bundle else "missing; run just web (ci builds missing directory)")
    if not bundle and Path("frontend/dist").is_dir():
        errors.add("dist")
    if errors:
        print("TOOLCHAIN:", ", ".join(sorted(errors)))
    return errors, bundle


def needs(cwd, pkg):
    if cwd == "desktop":
        return {"tcp", "unix"} if pkg == "." else set()
    if pkg == "./cmd/kbengine":
        return {"tcp", "unix"}
    if pkg == "./internal/adapter/keychain":
        return {"keychain"}
    return {"tcp"} if pkg in TCP else set()


def diagnose(blocked):
    ran = failed = skipped = 0
    for cwd in (".", "desktop"):
        packages = ["./..."]
        if blocked:
            rc, listing = run(["go", "list", "-f", "{{.Dir}}", "./..."], cwd)
            if rc or not listing:
                print("FAIL go list", cwd, "exit=", rc)
                failed += 1
                skipped += 1
                continue
            packages = []
            for directory in listing.splitlines():
                path = Path(directory)
                if path.is_absolute():
                    path = path.relative_to(Path(cwd).resolve())
                pkg = "." if path == Path(".") else "./" + str(path)
                reasons = needs(cwd, pkg) & blocked
                if reasons:
                    print("SKIP", cwd, pkg, ",".join(sorted(reasons)))
                    skipped += 1
                else:
                    packages.append(pkg)
        groups = [packages] if packages else []
        if cwd == "desktop" and blocked & {"tcp", "unix"}:
            groups.append(["-run", "^TestKbAuth_Copy$", "."])
        for group in groups:
            ran += 1
            rc, output = run(["go", "test", "-count=1", *group], cwd)
            print(output)
            label = " ".join(group) if group[0] == "-run" else (
                "./..." if group == ["./..."] else f"{len(group)} packages"
            )
            print("FAIL" if rc else "PASS", cwd, label, f"exit={rc}")
            failed += int(rc != 0)
    print(f"ran={ran} failed={failed} skipped={skipped} (test commands / skipped packages or modules)")
    return 1 if failed else 3 if skipped else 0


def main(mode):
    errors, bundle = tools()
    if mode == "gate" and errors:
        return 2
    kinds = ["tcp", "unix"]
    if sys.platform == "darwin":
        kinds.append("keychain")
    blocked = set()
    for kind in kinds:
        reason = probe(kind)
        print(kind, reason or "available")
        if reason:
            blocked.add(kind)
    if blocked and mode != "diagnose":
        print("INCOMPLETE: run just qa-diagnose for independent groups")
    if mode != "diagnose":
        if errors or (not bundle and mode != "gate"):
            return 2
        return 3 if blocked else 0
    if "go" in errors or not bundle:
        print("SKIP root, desktop: prerequisites missing; ran=0 skipped=2")
        return 2
    result = diagnose(blocked)
    return 1 if result == 1 else 2 if errors else result


if __name__ == "__main__":
    if sys.argv[1:] not in (["gate"], ["preflight"], ["diagnose"]):
        sys.exit("expected gate, preflight or diagnose")
    sys.stdout.reconfigure(line_buffering=True)
    sys.exit(main(sys.argv[1]))
