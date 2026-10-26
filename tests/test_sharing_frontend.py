"""Isolated markup and dependency-free sharing frontend runtime checks."""
import os
import re
import shutil
import subprocess
import unittest
from html.parser import HTMLParser
from pathlib import Path

from .test_frontend_contract import TagBalanceParser

ROOT = Path(__file__).resolve().parent.parent
STATIC = ROOT / "static"
HARNESS = ROOT / "tests" / "frontend" / "sharing_harness.mjs"


class SharingMarkup(HTMLParser):
    def __init__(self):
        super().__init__()
        self.tags = []

    def handle_starttag(self, tag, attrs):
        self.tags.append((tag, dict(attrs)))


class SharingFrontendContractTests(unittest.TestCase):
    def test_balanced_markup_unique_ids_and_label_references(self):
        for name in ("index.html", "share.html"):
            with self.subTest(page=name):
                source = (STATIC / name).read_text(encoding="utf-8")
                balance = TagBalanceParser()
                balance.feed(source)
                balance.close()
                self.assertEqual(balance.problems, [])
                self.assertEqual(balance.stack, [])
                markup = SharingMarkup()
                markup.feed(source)
                ids = [attrs["id"] for _, attrs in markup.tags if "id" in attrs]
                self.assertEqual(len(ids), len(set(ids)))
                for _, attrs in markup.tags:
                    for attribute in ("for", "aria-labelledby", "aria-describedby", "aria-controls"):
                        for reference in attrs.get(attribute, "").split():
                            self.assertIn(reference, ids)
                script = (STATIC / ("share-manager.js" if name == "index.html" else "share.js")).read_text(encoding="utf-8")
                references = set(re.findall(r'\$\("([\w-]+)"\)', script))
                self.assertEqual(references - set(ids), set())

    def test_manager_integrates_through_existing_dialog_helpers(self):
        index = (STATIC / "index.html").read_text(encoding="utf-8")
        app = (STATIC / "app.js").read_text(encoding="utf-8")
        self.assertLess(index.index('src="/static/share-manager.js"'), index.index('src="/static/app.js"'))
        self.assertIn('href="/static/share-manager.css"', index)
        self.assertIn("window.VidoraSharing?.init({", app)
        self.assertIn('request, getVideo: () => state.video, openDialog, closeDialog, dialog: $("#shareManagerDialog")', app)
        self.assertIn('aria-labelledby="shareManagerTitle"', index)
        self.assertNotIn("無法再次取得完整網址", index)
        self.assertIn("可隨時查看、複製完整網址", index)
        script = (STATIC / "share-manager.js").read_text(encoding="utf-8")
        self.assertNotIn(".showModal(", script)
        self.assertIn("hooks.openDialog(dialog,", script)
        self.assertIn("hooks.closeDialog(dialog)", script)
        self.assertIn('dialog.addEventListener("cancel"', script)
        self.assertNotRegex(script, r"share\??\.password\b")

    def test_guest_is_a_separate_local_read_only_page(self):
        markup = SharingMarkup()
        source = (STATIC / "share.html").read_text(encoding="utf-8")
        markup.feed(source)
        self.assertIn('lang="zh-Hant"', source)
        scripts = [attrs["src"] for tag, attrs in markup.tags if tag == "script"]
        self.assertEqual(scripts, ["/static/share.js"])
        self.assertFalse(any(tag == "a" for tag, _ in markup.tags), "Guests have no library, video/subtitle download or internal navigation links")
        self.assertIn('id="shareSnapshotCanvas"', source)
        self.assertIn('id="shareViewingFields" disabled', source)
        self.assertIn('id="shareCaptionSize"', source)
        self.assertIn('id="shareSaveSnapshot"', source)
        ids = {attrs.get("id") for _, attrs in markup.tags}
        self.assertFalse(ids & {"askForm", "studyView", "videoList", "newVideoButton", "subtitleEditorDialog", "readingDialog", "downloadVideoLink"})
        self.assertTrue({"shareUnlockForm", "sharePlayback", "shareWatermark"} <= ids)
        video = next(attrs for tag, attrs in markup.tags if tag == "video")
        for name in ("controls", "playsinline", "disablepictureinpicture", "disableremoteplayback"):
            self.assertIn(name, video)
        self.assertEqual(video["controlslist"], "nodownload nofullscreen noremoteplayback")
        self.assertNotIn("src", video)
        self.assertNotIn("此頁僅供授權觀看", source)
        self.assertNotIn("share-notice", source)
        self.assertIn('name="referrer" content="no-referrer"', source)
        for tag, attrs in markup.tags:
            if tag in {"link", "script"}:
                url = attrs.get("href", attrs.get("src", ""))
                self.assertTrue(url.startswith("/static/"), url)
                self.assertTrue((ROOT / url.lstrip("/")).is_file(), url)
        script = (STATIC / "share.js").read_text(encoding="utf-8")
        self.assertNotIn("/api/", script)
        self.assertNotIn("/login", script)
        self.assertNotIn("video_id", script)
        self.assertIn("wrapper.requestFullscreen()", script)

    def test_safe_rendering_and_responsive_assets(self):
        for name in ("share-manager.js", "share.js"):
            with self.subTest(script=name):
                source = (STATIC / name).read_text(encoding="utf-8")
                self.assertNotRegex(source, r"\b(?:innerHTML|outerHTML|insertAdjacentHTML|localStorage|sessionStorage)\b")
                self.assertNotIn("document.write", source)
                self.assertIn('credentials: "same-origin"', source)
                self.assertIn('cache: "no-store"', source)
        for name in ("share-manager.css", "share.css"):
            with self.subTest(style=name):
                source = (STATIC / name).read_text(encoding="utf-8")
                self.assertEqual(source.count("{"), source.count("}"))
                self.assertIn("[hidden]", source)
                self.assertIn("focus-visible", source)
                self.assertIn("@media(max-width:640px)", source)
                self.assertNotIn("@import", source)
                self.assertNotRegex(source, r"url\([\"']?https?://")


class SharingFrontendRuntimeTests(unittest.TestCase):
    def test_owner_folder_runtime_in_local_timezones(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        for timezone in ("Asia/Taipei", "America/New_York"):
            with self.subTest(timezone=timezone):
                result = subprocess.run(
                    [node, str(HARNESS), "--owner-only"], cwd=ROOT,
                    capture_output=True, text=True, encoding="utf-8", timeout=30,
                    env={**os.environ, "VIDORA_SHARING_TEST_TZ": timezone},
                )
                self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
                self.assertIn("SHARING_FRONTEND_HARNESS_OK", result.stdout)

    def test_runtime_in_local_timezones(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        for timezone in ("Asia/Taipei", "America/New_York"):
            with self.subTest(timezone=timezone):
                result = subprocess.run(
                    [node, str(HARNESS)], cwd=ROOT, capture_output=True,
                    text=True, encoding="utf-8", timeout=30,
                    env={**os.environ, "VIDORA_SHARING_TEST_TZ": timezone},
                )
                self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
                self.assertIn("SHARING_FRONTEND_HARNESS_OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
