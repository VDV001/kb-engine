"""Exercise the release plan without credentials, a Docker daemon or a registry."""
import subprocess
import sys
import unittest
from pathlib import Path
from itertools import product

ROOT = Path(__file__).resolve().parents[2]
PLAN = ROOT / "scripts/docker_release.py"


DIGEST = "sha256:" + "a" * 64


class DockerRelease(unittest.TestCase):
    def test_workflow(self):
        job = (ROOT / ".github/workflows/release.yml").read_text().split("\n  docker:\n")[1]
        self.assertIn("needs: goreleaser", job)
        promote = job.split("\n  promote:\n")[1]
        self.assertIn("needs: [goreleaser, docker]", promote)
        self.assertEqual([line.strip() for line in promote.splitlines() if line.strip().startswith("if:")], [
            "if: success() && needs.docker.outputs.digest",
            "if: steps.plan.outputs.minor",
            "if: steps.plan.outputs.minor",
            "if: success() && steps.plan.outputs.minor",
        ])
        self.assertIn("BUILD_RESULT: ${{ needs.docker.result }}", promote)
        self.assertIn('"$BUILD_RESULT" "$DIGEST"', promote)
        self.assertIn("if: success() && needs.docker.outputs.digest", job)
        self.assertIn("fetch-depth: 0", job)
        self.assertIn("queue: max", job)
        self.assertIn("platforms: linux/amd64,linux/arm64", job)
        self.assertNotIn("steps.meta.outputs.tags", job)
        self.assertNotIn("value=latest", job)
        self.assertIn("tags: ${{ steps.plan.outputs.image }}", job)
        self.assertIn("DIGEST: ${{ needs.docker.outputs.digest }}", job)
        self.assertLess(job.index("docker/build-push-action"), job.index("imagetools create"))
        self.assertIn("needs.goreleaser.result", job)

    def test_promotion_commands(self):
        workflow = (ROOT / ".github/workflows/release.yml").read_text()
        self.assertIn("if: success() && steps.plan.outputs.minor", workflow)
        commands = workflow.rsplit("run: |", 1)[1]
        # No executable search path, credentials or daemon. Fail the first
        # alias write and ensure latest is never attempted in that case.
        stub = 'docker() { echo "$*"; return "$FAIL"; }\n'
        for fail in (0, 1):
            env = dict(PATH="", FAIL=str(fail), IMAGE="repo:0.52.0", MINOR="0.52", DIGEST="sha256:abc")
            result = subprocess.run(["/bin/bash", "-ec", stub + commands], env=env,
                                    text=True, capture_output=True)
            self.assertEqual(result.returncode, fail, result.stderr)
            self.assertEqual(result.stdout.splitlines(), [
                f"buildx imagetools create --tag repo:{tag} repo@sha256:abc"
                for tag in (["0.52"] if fail else ["0.52", "latest"])
            ])

    def test_required_jobs(self):
        outcomes = ["success", "failure", "cancelled", "skipped"]
        for release, build, digest in product(outcomes, outcomes, [DIGEST, ""]):
            with self.subTest(release=release, build=build, digest=bool(digest)):
                proc = subprocess.run(
                    [sys.executable, str(PLAN), "v0.52.0", release, "Test/KB", build, digest],
                    input="v0.52.0\n", text=True, capture_output=True, check=True,
                )
                self.assertEqual(release == build == "success" and bool(digest), "minor=" in proc.stdout)

    def test_matrix(self):
        full = "0.52.0"
        for tag, result, other, expected in [
            ("v0.52.0", "success", "v0.51.99", [full, "0.52", "latest"]),
            ("v0.52.0", "success", "v0.52.0", [full, "0.52", "latest"]),
            ("v0.52.0", "success", "v0.53.0-rc.1", [full, "0.52", "latest"]),
            ("v0.52.0", "success", "v0.100.0", [full]),
            ("v0.52.0", "success", "v0.52.1", [full]),
            ("v0.52.0-rc.1", "success", "v0.51.0", ["0.52.0-rc.1"]),
            ("v0.52.0-beta.2", "success", "v0.51.0", ["0.52.0-beta.2"]),
            ("v0.52.0", "success", "v" + "9" * 125 + ".0.0", [full, "0.52", "latest"]),
            ("vtest", "success", "", []),
            ("v01.2.3", "success", "", []),
            ("v0.52.0", "failure", "", []),
            ("v0.52.0", "cancelled", "", []),
            ("v0.52.0", "skipped", "", []),
        ]:
            with self.subTest(tag=tag, result=result, other=other):
                proc = subprocess.run(
                    [sys.executable, str(PLAN), tag, result, "Test/KB", "success", DIGEST],
                    input=f"{tag}\n{other}\n", text=True, capture_output=True, check=True,
                )
                outputs = dict(line.split("=", 1) for line in proc.stdout.splitlines())
                actual = []
                if "image" in outputs:
                    self.assertTrue(outputs["image"].startswith("ghcr.io/test/kb:"))
                    actual.append(outputs["image"].split(":")[1])
                if "minor" in outputs:
                    actual.extend([outputs["minor"], "latest"])
                print(tag, result, other, "=>", ", ".join(actual) or "—")
                self.assertEqual(expected, actual)


if __name__ == "__main__":
    unittest.main()
