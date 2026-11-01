"""PR-00 契約守門測試。

對應 `docs/migration/contract.md`、`routes.md`、`test-matrix.md`：
路由文件必須與程式碼同步、公開路由必須凍結、管理員後綴必須有 capability、
fixture 資料集必須可重現。
"""

import contextlib
import importlib.util
import io
import json
import re
import unittest
from pathlib import Path
from unittest import mock

from vidora import access

from .fixtures import dataset as fixture
from .helpers import StoreTestCase

ROOT = Path(__file__).resolve().parent.parent
PUBLIC_GOLDEN = Path(__file__).with_name("fixtures") / "public_routes.json"
METHODS = {"GET", "POST", "PUT", "DELETE", "HEAD", "未標示"}


def exemption(method, suffix):
    """回傳免查 capability 表的理由；空字串代表必須登記在 access.endpoint_capability。"""
    if suffix == "activity" or suffix.startswith("activity/"):
        return "_admin_api 直接以 exports.read + is_full_admin 處理"
    if method == "DELETE" and suffix.split("/")[0] in {"users", "errors"}:
        return "_admin_write 的 DELETE 只實作 services|keys，其餘一律 404"
    return ""


def sample(suffix):
    """把 `users/([^/]+)/shares` 這類樣式換成可查表的具体字串（取第一個替代項）。"""
    value = re.sub(r"\(([^()|]*\|[^()]*)\)", lambda match: match[1].split("|")[0], suffix)
    value = re.sub(r"\((?:[^()]*)\)\?", "", value)
    value = re.sub(r"\(\[\^?/[^]]*\]\+\)", "x", value)
    return re.sub(r"\[\^?/[^]]*\]\+", "x", value)


def load_exporter():
    path = ROOT / "scripts" / "export_routes.py"
    spec = importlib.util.spec_from_file_location("export_routes", path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def index_rows(index):
    """把生成的索引 markdown 解析成 (方法, 路徑, 授權) 清單。"""
    rows = []
    for line in index.splitlines():
        # 只切表格分隔線；反引號內的 `|` 屬於正規表示式，不是欄位分隔。
        cells = [cell.strip() for cell in re.split(r"\|(?=(?:[^`]*`[^`]*`)*[^`]*$)", line.strip().strip("|"))]
        if len(cells) != 4 or cells[0] not in METHODS:
            continue
        for path in re.findall(r"`([^`]+)`", cells[1]):
            rows.append((cells[0], path, cells[2]))
    return rows


class RouteContractTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.exporter = load_exporter()
        cls.chain, cls.index = cls.exporter.build()
        cls.rows = index_rows(cls.index)

    def test_generated_regions_are_fresh(self):
        with contextlib.redirect_stdout(io.StringIO()) as output:
            self.assertEqual(self.exporter.main(["--check"]), 0)
        self.assertIn("一致", output.getvalue())

    def test_public_routes_match_frozen_list(self):
        actual = sorted([method, path] for method, path, permission in self.rows if permission == "公開")
        expected = json.loads(PUBLIC_GOLDEN.read_text(encoding="utf-8"))
        self.assertEqual(actual, expected, "公開路由清單變動時，請同步更新 docs/migration 與 Go 路由")

    def test_every_admin_suffix_has_a_capability(self):
        unmapped = []
        for method, path, _permission in self.rows:
            if not path.startswith("/api/admin/") or method == "未標示":
                continue
            suffix = sample(path[len("/api/admin/"):].rstrip("/"))
            if not suffix or exemption(method, suffix):
                continue
            if access.endpoint_capability(method, suffix) is None:
                unmapped.append(f"{method} {suffix}")
        self.assertEqual(unmapped, [], "新增管理員路由必須先在 access.endpoint_capability 登錄")


class FixtureDatasetTests(StoreTestCase):
    def test_dataset_matches_golden_file(self):
        with mock.patch.dict("os.environ", fixture.AUTH_ENV):
            document = fixture.snapshot(fixture.build())
        expected = json.loads(fixture.GOLDEN.read_text(encoding="utf-8"))
        self.assertEqual(document, expected, "fixture 契約變動時請重新執行 python -m tests.fixtures.dataset")


class DocumentReferenceTests(unittest.TestCase):
    def test_documents_only_reference_existing_test_files(self):
        root = Path(__file__).resolve().parent.parent
        dangling = []
        for document in sorted((root / "docs" / "migration").glob("*.md")):
            text = document.read_text(encoding="utf-8")
            for name in sorted(set(re.findall(r"tests/[\w./-]+\.(?:py|mjs)", text))):
                if not (root / name).exists():
                    dangling.append(f"{document.name} -> {name}")
        self.assertEqual(dangling, [], "移轉文件引用了不存在的測試檔案")
