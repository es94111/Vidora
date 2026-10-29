"""The public homepage is accessible, self-contained and never loads a video."""
import shutil
import subprocess
import unittest
from html.parser import HTMLParser
from pathlib import Path

from .test_frontend_contract import TagBalanceParser

ROOT = Path(__file__).resolve().parent.parent


class HomepageParser(HTMLParser):
    def __init__(self):
        super().__init__()
        self.nodes = []

    def handle_starttag(self, tag, attrs):
        self.nodes.append((tag, dict(attrs)))


class HomepageTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.page = (ROOT / "static" / "home.html").read_text(encoding="utf-8")
        cls.parsed = HomepageParser()
        cls.parsed.feed(cls.page)

    def test_markup_is_balanced_and_navigation_targets_exist(self):
        parser = TagBalanceParser()
        parser.feed(self.page)
        self.assertEqual(parser.problems, [])
        self.assertEqual(parser.stack, [])
        ids = [attrs["id"] for _tag, attrs in self.parsed.nodes if "id" in attrs]
        self.assertEqual(len(ids), len(set(ids)), "homepage IDs must be unique")
        self.assertEqual(sum(tag == "h1" for tag, _attrs in self.parsed.nodes), 1)
        self.assertIn(("html", {"lang": "zh-Hant"}), self.parsed.nodes)
        for tag, attrs in self.parsed.nodes:
            if tag == "a":
                href = attrs["href"]
                if href.startswith("#"):
                    self.assertIn(href[1:], ids)
                else:
                    self.assertIn(href, ("/", "/workspace"))
            if "aria-labelledby" in attrs:
                for target in attrs["aria-labelledby"].split():
                    self.assertIn(target, ids)

    def test_preview_is_static_and_resources_stay_local(self):
        scripts = []
        for tag, attrs in self.parsed.nodes:
            self.assertNotIn(tag, ("video", "audio", "iframe", "embed", "object", "source"))
            self.assertNotIn("autoplay", attrs)
            for name in attrs:
                self.assertFalse(name.startswith("on"), "homepage must work without inline event handlers")
            if tag == "script":
                scripts.append(attrs.get("src"))
            if tag in ("script", "link", "img"):
                resource = attrs.get("src") or attrs.get("href")
                if resource:
                    self.assertTrue(resource.startswith("/static/"), resource)
                    self.assertTrue((ROOT / resource.lstrip("/")).is_file(), resource)
        self.assertEqual(scripts, ["/static/update-notice.js", "/static/home.js"])
        self.assertIn("靜態示意，不會載入或播放影片", self.page)
        self.assertIn('href="/static/app.css"', self.page)
        self.assertIn('href="/static/home.css"', self.page)

    def test_only_explicit_legacy_video_links_navigate_to_the_workspace(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        result = subprocess.run(
            [node, str(ROOT / "tests" / "frontend" / "home-harness.mjs")],
            cwd=ROOT, capture_output=True, text=True, encoding="utf-8", timeout=30,
        )
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        self.assertIn("HOME_HARNESS_OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
