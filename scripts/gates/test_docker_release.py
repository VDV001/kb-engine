"""Exercise the release plan without credentials, a Docker daemon or a registry."""
import subprocess
import sys
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
PLAN = ROOT / "scripts/docker_release.py"


class DockerRelease(unittest.TestCase):
    def test_workflow(self):
        job = (ROOT / ".github/workflows/release.yml").read_text().split("\n  docker:\n")[1]
        self.assertIn("needs: goreleaser", job)
        self.assertIn("fetch-depth: 0", job)
        self.assertIn("queue: max", job)
        self.assertIn("platforms: linux/amd64,linux/arm64", job)
        self.assertNotIn("steps.meta.outputs.tags", job)
        self.assertNotIn("value=latest", job)
        self.assertIn("tags: ${{ steps.plan.outputs.image }}", job)
        self.assertIn("DIGEST: ${{ steps.build.outputs.digest }}", job)
        self.assertLess(job.index("docker/build-push-action"), job.index("imagetools create"))
        self.assertIn("needs.goreleaser.result", job)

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
            ("vtest", "success", "", []),
            ("v01.2.3", "success", "", []),
            ("v0.52.0", "failure", "", []),
            ("v0.52.0", "cancelled", "", []),
            ("v0.52.0", "skipped", "", []),
        ]:
            with self.subTest(tag=tag, result=result, other=other):
                proc = subprocess.run(
                    [sys.executable, str(PLAN), tag, result, "Test/KB"],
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
