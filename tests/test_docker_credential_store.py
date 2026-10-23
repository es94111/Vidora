"""CI 的 Docker 憑證 helper 必須只靠檔案就能完成 get、store、erase、list。

macOS 上的 Docker CLI 預設把 registry 憑證放在登入鑰匙圈，由 launchd 啟動的 runner
拿不到可互動的 session，`docker pull` 只要碰到鑰匙圈就失敗。工作流程因此改用以
`docker-credential-osxkeychain` 為名的檔案版 helper；測試確認它遵守 Docker 的
helper 協定，尤其是「查無憑證」必須以結束碼 1 加特定訊息回應，Docker 才會退回匿名
存取而不是直接報錯。
"""
import contextlib
import importlib.util
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HELPER = Path(__file__).resolve().parents[1] / "scripts" / "ci" / "docker_credential_store.py"
SERVER = "https://index.docker.io/v1/"
NOT_FOUND = "credentials not found in native keychain"


def load_helper():
    spec = importlib.util.spec_from_file_location("vidora_docker_credential_store", HELPER)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class DockerCredentialStoreTests(unittest.TestCase):
    def setUp(self):
        self.helper = load_helper()
        self.directory = tempfile.TemporaryDirectory()
        self.addCleanup(self.directory.cleanup)
        patcher = mock.patch.dict(
            os.environ,
            {"DOCKER_CONFIG": self.directory.name, "DOCKER_CREDENTIAL_FILE": ""},
            clear=False,
        )
        patcher.start()
        self.addCleanup(patcher.stop)
        self.store_file = Path(self.directory.name) / "credentials.json"

    def run_helper(self, *argv, stdin=""):
        out, err = io.StringIO(), io.StringIO()
        with mock.patch("sys.stdin", io.StringIO(stdin)), \
                contextlib.redirect_stdout(out), contextlib.redirect_stderr(err):
            code = self.helper.main(["docker-credential-osxkeychain", *argv])
        return code, out.getvalue(), err.getvalue()

    def test_missing_credentials_are_reported_as_not_found(self):
        code, out, err = self.run_helper("get", SERVER)

        self.assertEqual(code, 1)
        self.assertIn(NOT_FOUND, out)
        self.assertIn(NOT_FOUND, err)

    def test_get_reads_the_server_from_stdin(self):
        code, _, _ = self.run_helper("get", stdin=SERVER + "\n")

        self.assertEqual(code, 1)

    def test_store_then_get_round_trips_the_credentials(self):
        stored = json.dumps({"ServerURL": SERVER, "Username": "bot", "Secret": "token"})
        code, _, _ = self.run_helper("store", stdin=stored)

        self.assertEqual(code, 0)
        self.assertEqual(oct(self.store_file.stat().st_mode & 0o777), oct(0o600))

        code, out, _ = self.run_helper("get", SERVER)

        self.assertEqual(code, 0)
        self.assertEqual(
            json.loads(out),
            {"ServerURL": SERVER, "Username": "bot", "Secret": "token"},
        )

    def test_store_keeps_other_registries(self):
        self.run_helper("store", stdin=json.dumps({"ServerURL": "https://a", "Username": "u", "Secret": "1"}))
        self.run_helper("store", stdin=json.dumps({"ServerURL": "https://b", "Username": "u", "Secret": "2"}))

        code, out, _ = self.run_helper("list")

        self.assertEqual(code, 0)
        self.assertEqual(sorted(json.loads(out)), ["https://a", "https://b"])

    def test_erase_removes_a_single_registry(self):
        self.run_helper("store", stdin=json.dumps({"ServerURL": SERVER, "Username": "u", "Secret": "s"}))

        code, _, _ = self.run_helper("erase", SERVER)
        self.assertEqual(code, 0)

        code, out, _ = self.run_helper("list")
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out), {})

    def test_corrupt_store_is_treated_as_empty(self):
        self.store_file.write_text("{not json", encoding="utf-8")

        code, out, _ = self.run_helper("list")

        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out), {})

    def test_unknown_action_fails(self):
        code, _, err = self.run_helper("verify")

        self.assertEqual(code, 1)
        self.assertIn("usage", err)


if __name__ == "__main__":
    unittest.main()
