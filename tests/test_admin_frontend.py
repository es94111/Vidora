"""Administrator markup contracts and optional dependency-free Chromium smoke tests."""
import re
import shutil
import subprocess
import unittest
from html.parser import HTMLParser
from pathlib import Path

from .test_frontend_contract import TagBalanceParser

ROOT = Path(__file__).resolve().parent.parent
PAGE = ROOT / "static" / "admin.html"
SCRIPT = ROOT / "static" / "admin.js"
OPERATIONS = ROOT / "static" / "admin-operations.js"
STYLE = ROOT / "static" / "admin.css"
HARNESS = ROOT / "tests" / "frontend" / "admin_harness.mjs"


class AdminMarkup(HTMLParser):
    def __init__(self):
        super().__init__()
        self.tags = []

    def handle_starttag(self, tag, attrs):
        self.tags.append((tag, dict(attrs)))


class AdminFrontendContractTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.page = PAGE.read_text(encoding="utf-8")
        cls.script = SCRIPT.read_text(encoding="utf-8")
        cls.operations = OPERATIONS.read_text(encoding="utf-8")
        cls.markup = AdminMarkup()
        cls.markup.feed(cls.page)

    def test_markup_is_balanced_and_ids_are_unique(self):
        parser = TagBalanceParser()
        parser.feed(self.page)
        parser.close()
        self.assertEqual(parser.problems, [])
        self.assertEqual(parser.stack, [])
        ids = [attrs["id"] for _, attrs in self.markup.tags if "id" in attrs]
        self.assertEqual(len(ids), len(set(ids)))
        referenced = set(re.findall(r'\$\("#([\w-]+)"\)', self.script + self.operations))
        self.assertEqual(referenced - set(ids), set())

    def test_landmarks_dialogs_and_navigation_are_labelled(self):
        ids = {attrs["id"] for _, attrs in self.markup.tags if "id" in attrs}
        dialogs = [attrs for tag, attrs in self.markup.tags if tag == "dialog"]
        self.assertEqual(len(dialogs), 3)
        for _, attrs in self.markup.tags:
            for name in ("aria-labelledby", "aria-describedby", "aria-controls"):
                for reference in attrs.get(name, "").split():
                    self.assertIn(reference, ids)
        for dialog in dialogs:
            self.assertIn("aria-labelledby", dialog)
        sections = {attrs["data-section"] for _, attrs in self.markup.tags if "data-section" in attrs}
        self.assertEqual(sections, {
            "overview", "users", "roles", "jobs", "services", "keys", "usage", "costs",
            "quality", "pricing", "budgets", "alerts", "backups", "errors", "audit",
            "health", "retention", "login-rate-limit",
        })
        self.assertIn('src="/static/admin-operations.js"', self.page)
        self.assertIn('class="skip-link"', self.page)
        self.assertIn('lang="zh-Hant"', self.page)

    def test_assets_are_local_and_styles_support_responsive_accessibility(self):
        for tag, attrs in self.markup.tags:
            if tag in {"script", "link"}:
                url = attrs.get("src", attrs.get("href", ""))
                self.assertTrue(url.startswith("/static/"), url)
                self.assertTrue((ROOT / url.lstrip("/")).is_file(), url)
        css = STYLE.read_text(encoding="utf-8")
        self.assertEqual(css.count("{"), css.count("}"))
        self.assertNotIn("@import", css)
        self.assertNotRegex(css, r"url\([\"']?https?://")
        for feature in ("prefers-reduced-motion", "focus-visible", "[hidden]", "max-width:760px"):
            self.assertIn(feature, css)

    def test_admin_data_is_initially_hidden_and_navigation_is_session_gated(self):
        shell = next(attrs for _, attrs in self.markup.tags if attrs.get("id") == "adminShell")
        self.assertIn("hidden", shell)
        index = (ROOT / "static" / "index.html").read_text(encoding="utf-8")
        app = (ROOT / "static" / "app.js").read_text(encoding="utf-8")
        self.assertRegex(index, r'<a[^>]+id="adminNavLink"[^>]+href="/admin"[^>]+hidden')
        self.assertIn('$("#adminNavLink").hidden = !state.session.authenticated || !state.session.admin_role;', app)
        self.assertIn('if (!session.authenticated || !session.admin_role || !Array.isArray(session.admin_capabilities))', self.script)
        self.assertIn('href="/auth/google"', self.page)
        self.assertIn('href="/"', self.page)

    def test_api_rendering_and_secret_handling_do_not_use_html_or_browser_storage(self):
        for script in (self.script, self.operations):
            self.assertNotRegex(script, r"\b(?:innerHTML|outerHTML|insertAdjacentHTML|localStorage|sessionStorage)\b")
            self.assertNotIn("document.write", script)
        self.assertIn('credentials: "same-origin"', self.script)
        self.assertIn('cache: "no-store"', self.script)
        self.assertIn('requestOptions.headers["Content-Type"] = "application/json"', self.script)
        self.assertIn('type: "password"', self.script)
        self.assertIn('autoComplete: "new-password"', self.script)
        self.assertNotRegex(self.script, r"key\??\.secret\b")
        self.assertNotRegex(self.operations, r"webhook_url_configured.*\.value|settings\.webhook_url\b")
        self.assertIn('field.type === "password" ? Boolean(field.value)', self.script)


class AdminFrontendRuntimeTests(unittest.TestCase):
    def test_browser_harness(self):
        node = shutil.which("node")
        if not node:
            self.skipTest("node is not installed")
        result = subprocess.run(
            [node, str(HARNESS)], cwd=ROOT, capture_output=True,
            text=True, encoding="utf-8", timeout=120,
        )
        self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
        if "ADMIN_BROWSER_UNAVAILABLE" in result.stdout:
            self.skipTest(result.stdout.strip())
        self.assertIn("ADMIN_FRONTEND_HARNESS_OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
