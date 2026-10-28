"""Exercise the actual Docker workflow shell steps without a daemon or registry."""

import json
import os
import socket
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
WORKFLOWS = ROOT / ".github" / "workflows"
DOCKER_WORKFLOWS = ("docker-publish.yml", "container-security.yml")
SOURCE_REVISION = "a" * 40


def shell_step(workflow, name):
    text = (WORKFLOWS / workflow).read_text(encoding="utf-8")
    step = text.split(f"      - name: {name}\n", 1)[1]
    script = step.split("        run: |\n", 1)[1]
    lines = []
    for line in script.splitlines():
        if line.startswith("          "):
            lines.append(line[10:])
        elif not line.strip():
            lines.append("")
        else:
            break
    return "\n".join(lines)


class DockerWorkflowTests(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.bin = self.root / "bin"
        self.bin.mkdir()
        self.runner = self.root / "runner"
        self.runner.mkdir()
        self.application = self.root / "application"
        (self.application / "vidora").mkdir(parents=True)
        (self.application / "vidora" / "__init__.py").write_text(
            'VERSION = "1.33.0"\n', encoding="utf-8"
        )
        self.original_config = self.root / "original-config"
        self.original_config.mkdir()
        self.original_contents = json.dumps({
            "auths": {"private.example": {"auth": "private-test-credential"}},
            "credsStore": "osxkeychain",
        })
        (self.original_config / "config.json").write_text(self.original_contents, encoding="utf-8")
        self.daemon = socket.socket(socket.AF_UNIX)
        self.addCleanup(self.daemon.close)
        self.socket_path = self.root / "daemon.sock"
        self.daemon.bind(str(self.socket_path))
        self.environment = {
            **os.environ,
            "PATH": str(self.bin) + os.pathsep + os.environ.get("PATH", ""),
            "DOCKER_CONFIG": str(self.original_config),
            "RUNNER_TEMP": str(self.runner),
            "GITHUB_WORKSPACE": str(ROOT),
            "GITHUB_ENV": str(self.root / "github-env"),
            "GITHUB_PATH": str(self.root / "github-path"),
            "GITHUB_OUTPUT": str(self.root / "github-output"),
            "GITHUB_REF_TYPE": "branch",
            "GITHUB_REF_NAME": "main",
            "GITHUB_SHA": "b" * 40,
            "RELEASE_TAG": "",
            "CI_TEST_DOCKER_HOST": "unix://" + str(self.socket_path),
            "CI_TEST_DOCKER_PLUGINS": "[]",
            "CI_TEST_SOURCE_REVISION": SOURCE_REVISION,
        }
        self.write_command("docker", """import os, sys
args = sys.argv[1:]
if args == ['context', 'inspect', '--format', '{{.Endpoints.docker.Host}}']:
    print(os.environ['CI_TEST_DOCKER_HOST'])
elif args == ['info', '--format', '{{json .ClientInfo.Plugins}}']:
    print(os.environ['CI_TEST_DOCKER_PLUGINS'])
else:
    sys.exit('Unexpected docker invocation: ' + repr(args))
""")
        self.write_command("git", """import os, sys
if sys.argv[1:] != ['rev-parse', 'HEAD']:
    sys.exit('Unexpected git invocation')
print(os.environ['CI_TEST_SOURCE_REVISION'])
""")

    def write_command(self, name, script):
        path = self.bin / name
        path.write_text("#!/usr/bin/env python3\n" + script, encoding="utf-8")
        path.chmod(0o755)

    def run_step(self, workflow, name, **environment):
        for key in ("GITHUB_ENV", "GITHUB_PATH", "GITHUB_OUTPUT"):
            Path(self.environment[key]).write_text("", encoding="utf-8")
        return subprocess.run(
            ["bash", "-e", "-o", "pipefail", "-c", shell_step(workflow, name)],
            cwd=self.application,
            env={**self.environment, **environment},
            capture_output=True,
            text=True,
            timeout=15,
        )

    def output(self, key="GITHUB_OUTPUT"):
        return dict(line.split("=", 1) for line in Path(self.environment[key]).read_text().splitlines())

    def test_isolated_config_preserves_only_valid_buildx_plugin_directories(self):
        directory = '/installed/Docker Desktop "CLI"/cli-plugins'
        plugins = [
            {"Name": "buildx", "Path": directory + "/docker-buildx"},
            {"Name": "buildx", "Path": directory + "/docker-buildx"},
            {"Name": "compose", "Path": "/unrelated/plugins/docker-compose"},
            {"Name": "buildx", "Path": "/broken/docker-buildx", "Err": "invalid plugin"},
            {"Name": "buildx"},
        ]
        for workflow in DOCKER_WORKFLOWS:
            with self.subTest(workflow=workflow):
                result = self.run_step(workflow, "Configure Docker client for CI",
                                       CI_TEST_DOCKER_PLUGINS=json.dumps(plugins))
                self.assertEqual(result.returncode, 0, result.stderr)
                config = self.runner / "docker-ci" / "config.json"
                self.assertEqual(json.loads(config.read_text()), {
                    "auths": {}, "cliPluginsExtraDirs": [directory],
                })
                self.assertNotIn("private-test-credential", config.read_text())
                self.assertEqual((self.original_config / "config.json").read_text(), self.original_contents)
                exported = self.output("GITHUB_ENV")
                self.assertEqual(exported["DOCKER_CONFIG"], str(config.parent))
                self.assertEqual(exported["DOCKER_HOST"], self.environment["CI_TEST_DOCKER_HOST"])
                helper = config.parent / "bin" / "docker-credential-osxkeychain"
                self.assertTrue(os.access(helper, os.X_OK))
                self.assertEqual(Path(self.environment["GITHUB_PATH"]).read_text().strip(), str(helper.parent))

    def test_missing_plugins_preserve_the_normal_installer_fallback(self):
        for workflow in DOCKER_WORKFLOWS:
            for plugins in ("[]", "null"):
                with self.subTest(workflow=workflow, plugins=plugins):
                    result = self.run_step(workflow, "Configure Docker client for CI",
                                           CI_TEST_DOCKER_PLUGINS=plugins)
                    self.assertEqual(result.returncode, 0, result.stderr)
                    config = json.loads((self.runner / "docker-ci" / "config.json").read_text())
                    self.assertEqual(config, {"auths": {}, "cliPluginsExtraDirs": []})

    def test_invalid_plugin_metadata_does_not_export_an_unsafe_config(self):
        for workflow in DOCKER_WORKFLOWS:
            with self.subTest(workflow=workflow):
                result = self.run_step(workflow, "Configure Docker client for CI",
                                       CI_TEST_DOCKER_PLUGINS="not json")
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.output("GITHUB_ENV"), {})

    def test_non_unix_daemon_is_rejected(self):
        for workflow in DOCKER_WORKFLOWS:
            with self.subTest(workflow=workflow):
                result = self.run_step(workflow, "Configure Docker client for CI",
                                       CI_TEST_DOCKER_HOST="tcp://localhost:2375")
                self.assertNotEqual(result.returncode, 0)
                self.assertEqual(self.output("GITHUB_ENV"), {})

    def test_publish_bounds_buildkit_parallelism_without_dropping_platforms(self):
        workflow = (WORKFLOWS / "docker-publish.yml").read_text(encoding="utf-8")
        setup = workflow.split("      - name: Set up Docker Buildx\n", 1)[1]
        setup = setup.split("      - name: Log in to Docker Hub\n", 1)[0]
        self.assertIn("buildkitd-config-inline: |\n"
                      "            [worker.oci]\n"
                      "              max-parallelism = 1\n", setup)
        self.assertIn("          platforms: linux/amd64,linux/arm64\n", workflow)

    def test_normal_branch_version_uses_the_checked_out_revision(self):
        result = self.run_step("docker-publish.yml", "Determine application version")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.output(), {"version": "1.33.0", "tag": "", "revision": SOURCE_REVISION})

    def test_tag_push_uses_the_checked_out_version(self):
        result = self.run_step("docker-publish.yml", "Determine application version",
                               GITHUB_REF_TYPE="tag", GITHUB_REF_NAME="v1.33.0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.output(), {"version": "1.33.0", "tag": "v1.33.0", "revision": SOURCE_REVISION})

    def test_manual_rebuild_uses_the_tag_source_not_the_workflow_revision(self):
        result = self.run_step("docker-publish.yml", "Determine application version", RELEASE_TAG="v1.33.0")
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(self.output(), {"version": "1.33.0", "tag": "v1.33.0", "revision": SOURCE_REVISION})
        self.assertNotEqual(self.output()["revision"], self.environment["GITHUB_SHA"])

    def test_mismatched_or_malformed_tags_are_rejected_before_output(self):
        for tag in ("v1.32.0", "main", "v1.33.0\nrevision=forged"):
            for source in ("manual", "push"):
                with self.subTest(tag=tag, source=source):
                    environment = ({"RELEASE_TAG": tag} if source == "manual" else
                                   {"GITHUB_REF_TYPE": "tag", "GITHUB_REF_NAME": tag})
                    result = self.run_step("docker-publish.yml", "Determine application version", **environment)
                    self.assertNotEqual(result.returncode, 0)
                    self.assertEqual(self.output(), {})

    def test_unavailable_source_revision_is_rejected_before_output(self):
        self.write_command("git", "import sys; sys.exit(1)\n")
        result = self.run_step("docker-publish.yml", "Determine application version")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.output(), {})

    def test_invalid_application_version_is_rejected(self):
        (self.application / "vidora" / "__init__.py").write_text('VERSION = "not-semver"\n', encoding="utf-8")
        result = self.run_step("docker-publish.yml", "Determine application version")
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(self.output(), {})


if __name__ == "__main__":
    unittest.main()
