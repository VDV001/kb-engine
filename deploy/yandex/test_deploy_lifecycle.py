"""Exercise deploy.sh --verify offline with synthetic bucket policies."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest


DEPLOYS = Path(__file__).with_name("deploy.sh")
BUCKET = "synthetic-kb"

YC = """#!/usr/bin/env python3
import os
import sys
from pathlib import Path

args = sys.argv[1:]
if args[:1] == ["--folder-name"]:
    args = args[2:]
if args[:3] == ["iam", "service-account", "get"]:
    print('{"id":"fixture-account"}')
elif args[:3] == ["kms", "symmetric-key", "get"]:
    print('{"id":"fixture-key","deletion_protection":true}')
elif args[:3] == ["storage", "bucket", "get"]:
    print(os.environ["KB_TEST_BUCKET_JSON"])
elif args[:3] == ["storage", "s3api", "list-objects"]:
    print('{"contents":[]}')
elif args[:3] == ["resource-manager", "folder", "get"]:
    print('{"cloud_id":"fixture-cloud"}')
elif args[:1] == ["resource-manager"] and args[2:3] == ["list-access-bindings"]:
    print('[]')
elif args[:3] == ["serverless", "container", "get"]:
    print('{"id":"fixture-container","url":"https://verify.invalid"}')
elif args[:3] == ["container", "registry", "get"]:
    print('{"id":"fixture-registry"}')
elif args[:4] == ["serverless", "container", "revision", "deploy"]:
    Path(os.environ["DEPLOYED"]).touch()
elif args[2:3] == ["list-access-bindings"]:
    print('[]')
elif args[2:3] in (["update"], ["add-access-binding"], ["configure-docker"], ["allow-unauthenticated-invoke"]):
    pass
else:
    sys.exit(f"unexpected yc command: {args!r}")
"""

CURL = """#!/usr/bin/env bash
case "${*: -1}" in
  https://verify.invalid/api/engine)
    if [[ " $* " == *" -i "* ]]; then
      printf 'HTTP/1.1 401 Unauthorized\nWWW-Authenticate: Bearer realm="kbengine"\n'
    else
      printf '401'
    fi ;;

  *) exit 1 ;;
esac
"""


GO = r'''#!/usr/bin/env bash
set -eu
if [[ "$MODE" == deploy ]]; then
  [[ -f fixture-snapshot ]] || exit 4
fi
[[ "$1 $2 $4" == "build -o ./deploy/yandex/shellprobe" ]] || exit 2
cat > "$3" <<'PROBE'
#!/usr/bin/env bash
[[ "$1" == https://verify.invalid ]] || exit 2
[[ "$MODE" == verify || -f "$DEPLOYED" ]] || exit 3
echo "fixture probe" >&2
exit "$PROBE_STATUS"
PROBE
chmod +x "$3"
'''

DOCKER = '''#!/usr/bin/env bash
[[ -f "${!#}/fixture-snapshot" ]] || exit 4
while [[ $# -gt 0 ]]; do
  if [[ "$1" == --metadata-file ]]; then
    echo '{"containerimage.digest":"sha256:fixture"}' > "$2"
    exit 0
  fi
  shift
done
exit 1
'''

GIT = '''#!/usr/bin/env bash
case "$1 $2" in
  "rev-parse --show-toplevel") pwd ;;
  "status --porcelain") exit 0 ;;
  "archive 0123456789ab") tar -cf - -C "$FIXTURE" fixture-snapshot ;;
  "rev-parse --short=12") echo 0123456789ab ;;
  *) exit 1 ;;
esac
'''


def assigned_rules():
    return [
        {"id": "versions", "enabled": True,
         "noncurrentExpiration": {"noncurrentDays": "30"}},
        {"id": "test", "enabled": True, "filter": {"prefix": "test/"},
         "expiration": {"days": "1"},
         "noncurrentExpiration": {"noncurrentDays": "1"}},
        {"id": "mailfiles", "enabled": True, "filter": {"prefix": "mailfiles/"},
         "expiration": {"days": "2"},
         "noncurrentExpiration": {"noncurrentDays": "1"}},
    ]


class LifecycleTest(unittest.TestCase):
    def verify(self, lifecycle_key, rules, *, deploy=False, probe_status=0):
        bucket = {
            "name": BUCKET,
            "versioning": "VERSIONING_ENABLED",
            "encryption": {"rules": [{"kms_master_key_id": "fixture-key"}]},
            "anonymous_access_flags": {"read": False, "list": False, "config_read": False},
            "acl": {"grants": [{"grantee_id": "fixture-account", "permission": "PERMISSION_READ"}]},
            lifecycle_key: rules,
        }
        with tempfile.TemporaryDirectory() as directory:
            for name, script in [("yc", YC), ("curl", CURL), ("go", GO),
                                 ("docker", DOCKER), ("git", GIT)]:
                stub = Path(directory) / name
                stub.write_text(script)
                stub.chmod(0o700)
            (Path(directory) / "fixture-snapshot").touch()
            return subprocess.run(
                ["bash", str(DEPLOYS)] + ([] if deploy else ["--verify"]),
                cwd=DEPLOYS.parents[2],
                env={
                    "PATH": f"{directory}:{os.environ['PATH']}",
                    "BUCKET": BUCKET,
                    "FIXTURE": directory,
                    "MODE": "deploy" if deploy else "verify",
                    "DEPLOYED": str(Path(directory) / "deployed"),
                    "PROBE_STATUS": str(probe_status),
                    "YC": str(Path(directory) / "yc"),
                    "KB_TEST_BUCKET_JSON": json.dumps(bucket),
                },
                capture_output=True,
                text=True,
                check=False,
                timeout=15,
            )

    def test_shell_probe_in_both_modes(self):
        for deploy in (False, True):
            for status in (0, 1):
                with self.subTest(deploy=deploy, status=status):
                    result = self.verify("lifecycleRules", assigned_rules(),
                                         deploy=deploy, probe_status=status)
                    self.assertEqual(result.stderr.count("fixture probe"), 1, result.stderr)
                    self.assertEqual(result.returncode, status, result.stderr)

    def test_accepts_configured_policy(self):
        for key in ["lifecycleRules", "lifecycle_rules"]:
            with self.subTest(key=key):
                rules = assigned_rules()
                if key == "lifecycle_rules":
                    for rule in rules:
                        days = rule.pop("noncurrentExpiration")["noncurrentDays"]
                        rule["noncurrent_expiration"] = {"noncurrent_days": int(days)}
                result = self.verify(key, rules)
                self.assertEqual(result.returncode, 0, result.stderr)

    def test_rejects_policy_drift(self):
        wrong_days = assigned_rules()
        wrong_days[2]["expiration"]["days"] = "90"
        wrong_days[2]["noncurrentExpiration"]["noncurrentDays"] = "99"

        disabled = assigned_rules()
        disabled[2] = {"id": "mailfiles", "enabled": False, "filter": {"prefix": "mailfiles/"}}

        foreign_prefix = assigned_rules()
        foreign_prefix[0]["filter"] = {"prefix": "test/"}
        foreign_prefix[0]["enabled"] = False

        bucket_expiration = assigned_rules()
        bucket_expiration[0]["expiration"] = {"expiredObjectDeleteMarker": True}

        narrowed = assigned_rules()
        narrowed[0]["filter"] = {"tag": {"key": "fixture", "value": "scope"}}

        for name, rules in [("wrong days", wrong_days), ("disabled", disabled),
                            ("foreign prefix", foreign_prefix), ("bucket expiration", bucket_expiration),
                            ("narrowed scope", narrowed)]:
            with self.subTest(name=name):
                result = self.verify("lifecycleRules", rules)
                self.assertNotEqual(result.returncode, 0, result.stderr)
                self.assertIn("проверка не прошла", result.stderr)


if __name__ == "__main__":
    unittest.main()
