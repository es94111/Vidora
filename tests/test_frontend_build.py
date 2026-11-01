"""TypeScript 編譯管線的回歸測試。

`static/` 底下由 `frontend/src/*.ts` 編譯而來的檔案是產出物（build artifact），
不得手動編輯。這裡驗證三件事：型別檢查會過、提交的產出物與重新編譯結果
逐位元組相同（避免原始碼與產出物不同步）、以及產出物仍是傳統 script 而非 ES
module。
"""

from __future__ import annotations

import json
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
FRONTEND = ROOT / "frontend"
STATIC = ROOT / "static"
TSC = FRONTEND / "node_modules" / ".bin" / "tsc"
NPM = shutil.which("npm")

# 產出物第一行必須標示「請勿手動編輯」，讓誤改的人立刻看到。
GENERATED_MARKER = "請勿手動編輯"

# TS 7 移除 `module: none`，因此改用 `preserve`；傳統 script 的保證改由
# 這裡的斷言負責：輸出不得含 import/export/require。
MODULE_SYNTAX = ("import ", "export ", "require(")


def run_tsc(*args: str) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [str(TSC), *args],
        cwd=FRONTEND,
        capture_output=True,
        text=True,
        timeout=300,
    )


def compiled_sources() -> list[Path]:
    return sorted(p for p in (FRONTEND / "src").glob("*.ts"))


class FrontendBuildTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls) -> None:
        if not TSC.exists():
            raise unittest.SkipTest("frontend/node_modules 未安裝，先執行 npm ci")
        if not compiled_sources():
            raise unittest.SkipTest("frontend/src 尚無 TypeScript 原始碼")

    def test_typecheck_passes(self) -> None:
        result = run_tsc("-p", "tsconfig.json", "--noEmit")
        self.assertEqual(result.returncode, 0, result.stdout + result.stderr)

    def test_committed_assets_match_a_fresh_compile(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            result = run_tsc("-p", "tsconfig.json", "--outDir", tmp)
            self.assertEqual(result.returncode, 0, result.stdout + result.stderr)
            for source in compiled_sources():
                with self.subTest(source=source.name):
                    expected = STATIC / f"{source.stem}.js"
                    actual = Path(tmp) / f"{source.stem}.js"
                    self.assertTrue(actual.exists(), f"{source.name} 沒有編譯產出")
                    self.assertTrue(expected.exists(), f"缺少產出物 {expected.name}")
                    self.assertEqual(
                        expected.read_text(encoding="utf-8"),
                        actual.read_text(encoding="utf-8"),
                        f"{expected.name} 與原始碼不同步，請在 frontend/ 執行 npm run build",
                    )

    def test_generated_assets_are_marked_as_generated(self) -> None:
        for source in compiled_sources():
            with self.subTest(source=source.name):
                self.assertIn(
                    GENERATED_MARKER,
                    source.read_text(encoding="utf-8"),
                    f"{source.name} 缺少「{GENERATED_MARKER}」註解",
                )
                self.assertIn(GENERATED_MARKER, (STATIC / f"{source.stem}.js").read_text(encoding="utf-8"))

    def test_assets_stay_classic_scripts(self) -> None:
        for source in compiled_sources():
            asset = STATIC / f"{source.stem}.js"
            for line in asset.read_text(encoding="utf-8").splitlines():
                stripped = line.lstrip()
                with self.subTest(asset=asset.name, line=stripped[:40]):
                    for syntax in MODULE_SYNTAX:
                        self.assertFalse(
                            stripped.startswith(syntax),
                            f"{asset.name} 使用了模組語法，瀏覽器需要傳統 script",
                        )

    def test_tsconfig_keeps_the_safety_guards(self) -> None:
        options = json.loads((FRONTEND / "tsconfig.json").read_text(encoding="utf-8"))
        compiler = options["compilerOptions"]
        self.assertTrue(compiler["strict"])
        self.assertTrue(compiler["noEmitOnError"])
        self.assertEqual(compiler["outDir"], "../static")
        self.assertEqual(compiler["rootDir"], "src")
        self.assertEqual(compiler["target"], "ES2020")


if __name__ == "__main__":
    unittest.main()
