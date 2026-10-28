"""Administrator markup contracts and optional dependency-free Chromium smoke tests."""
import re
import shutil
import subprocess
import unittest
from html.parser import HTMLParser
from pathlib import Path

from .test_frontend_contract import MarkupTree, TagBalanceParser, classes_of, inside

ROOT = Path(__file__).resolve().parent.parent
PAGE = ROOT / "static" / "admin.html"
SCRIPT = ROOT / "static" / "admin.js"
OPERATIONS = ROOT / "static" / "admin-operations.js"
UPDATES = ROOT / "static" / "admin-updates.js"
STYLE = ROOT / "static" / "admin.css"
APP_STYLE = ROOT / "static" / "app.css"
HARNESS = ROOT / "tests" / "frontend" / "admin_harness.mjs"


def strip_comments(css):
    return re.sub(r"/\*.*?\*/", "", css, flags=re.S)


def split_declarations(body):
    """Splits a rule body on the semicolons that are not inside parentheses or quotes."""
    parts, depth, quote, start = [], 0, "", 0
    for index, char in enumerate(body):
        if quote:
            quote = "" if char == quote else quote
        elif char in "\"'":
            quote = char
        elif char == "(":
            depth += 1
        elif char == ")":
            depth -= 1
        elif char == ";" and depth == 0:
            parts.append(body[start:index])
            start = index + 1
    parts.append(body[start:])
    declarations = {}
    for part in parts:
        if ":" in part:
            name, value = part.split(":", 1)
            declarations[name.strip()] = value.strip()
    return declarations


def css_rules(css):
    """Every style rule as (conditions, selector, declarations).

    `conditions` holds the enclosing @media / @container preludes, so a test can ask what a rule does on a
    phone or inside a narrow table. Other at-rules (keyframes) are skipped."""
    rules = []

    def walk(text, conditions):
        index = 0
        while True:
            opening = text.find("{", index)
            if opening < 0:
                return
            prelude = text[index:opening].strip()
            depth, closing = 1, opening + 1
            while depth and closing < len(text):
                depth += (text[closing] == "{") - (text[closing] == "}")
                closing += 1
            body = text[opening + 1:closing - 1]
            if prelude.startswith(("@media", "@container")):
                walk(body, conditions + (re.sub(r"\s+", " ", prelude),))
            elif not prelude.startswith("@"):
                rules.append((conditions, prelude, split_declarations(body)))
            index = closing

    walk(strip_comments(css), ())
    return rules


def root_tokens(rules):
    tokens = {}
    for conditions, selector, declarations in rules:
        if selector == ":root" and not conditions:
            tokens.update({name: value for name, value in declarations.items() if name.startswith("--")})
    return tokens


def as_px(value, tokens):
    """A length written as `12px` or `var(--token)`, in pixels; None for anything else."""
    value = value.strip()
    reference = re.fullmatch(r"var\((--[\w-]+)\)", value)
    if reference:
        value = tokens.get(reference.group(1), "")
    number = re.fullmatch(r"(\d+(?:\.\d+)?)px", value)
    return float(number.group(1)) if number else None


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
        cls.updates = UPDATES.read_text(encoding="utf-8")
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
        referenced = set(re.findall(r'\$\("#([\w-]+)"\)', self.script + self.operations + self.updates))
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
            "overview", "users", "roles", "jobs", "activity", "services", "keys", "usage", "costs",
            "quality", "pricing", "budgets", "alerts", "backups", "errors", "audit",
            "health", "updates", "retention", "login-rate-limit", "api-rate-limits", "web-search",
        })
        self.assertIn('src="/static/admin-operations.js"', self.page)
        self.assertIn('src="/static/admin-updates.js"', self.page)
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
        self.assertIn('href="/login"', self.page)
        self.assertNotIn('href="/auth/google"', self.page)
        self.assertIn('href="/"', self.page)

    def test_api_rendering_and_secret_handling_do_not_use_html_or_browser_storage(self):
        for script in (self.script, self.operations, self.updates):
            self.assertNotRegex(script, r"\b(?:innerHTML|outerHTML|insertAdjacentHTML|localStorage|sessionStorage)\b")
            self.assertNotIn("document.write", script)
        self.assertIn('credentials: "same-origin"', self.script)
        self.assertIn('cache: "no-store"', self.script)
        self.assertIn('requestOptions.headers["Content-Type"] = options.contentType || "application/json"', self.script)
        self.assertIn('type: "password"', self.script)
        self.assertIn('autoComplete: "new-password"', self.script)
        self.assertNotRegex(self.script, r"key\??\.secret\b")
        self.assertNotRegex(self.operations, r"webhook_url_configured.*\.value|settings\.webhook_url\b")
        self.assertIn('field.type === "password" ? Boolean(field.value)', self.script)


# Tokens the console copies from the workspace stylesheet. admin.html loads only admin.css, so they are
# duplicated on purpose; this list is what has to stay identical.
SHARED_TOKENS = (
    "--font-sans", "--font-mono", "--bg", "--panel", "--surface", "--raised", "--field",
    "--line", "--line-strong", "--control-line", "--text", "--text-2", "--text-3",
    "--accent", "--accent-ink", "--accent-solid", "--accent-solid-hover", "--accent-soft", "--accent-line", "--focus",
    "--on-accent", "--on-soft", "--line-soft", "--sunken", "--text-body", "--text-info", "--tint", "--tint-line",
    "--danger-text", "--warn-text", "--chip", "--danger-ink", "--danger-bg", "--danger-line",
    "--warn-ink", "--warn-bg", "--warn-line", "--ok-ink",
    "--fs-12", "--fs-13", "--fs-14", "--fs-15", "--fs-16", "--fs-18", "--fs-20", "--fs-24",
    "--sp-1", "--sp-2", "--sp-3", "--sp-4", "--sp-5", "--sp-6", "--sp-8", "--sp-10",
    "--r-sm", "--r-md", "--r-lg", "--r-xl", "--r-pill", "--shadow-pop", "--shadow-dialog",
    "--h-control", "--ease", "--t-fast", "--t-base",
)
# Selectors that are clicked or typed into: none of them may be shorter than a comfortable touch target.
CONTROL_SELECTOR = re.compile(r"\.button|\.icon-button|\.nav-item|\.back-link|\.check-field|summary|(?<![\w-])(?:input|select|textarea)(?![\w-])")
PHONE = "@media (max-width:760px)"
NARROW_TABLE = "@container table (max-width:900px)"


class AdminDesignContractTests(unittest.TestCase):
    """The layout decisions that keep the administrator console from getting cramped again."""

    @classmethod
    def setUpClass(cls):
        cls.css = STYLE.read_text(encoding="utf-8")
        cls.rules = css_rules(cls.css)
        cls.tokens = root_tokens(cls.rules)
        cls.script = SCRIPT.read_text(encoding="utf-8")
        tree = MarkupTree()
        tree.feed(PAGE.read_text(encoding="utf-8"))
        cls.elements = tree.elements

    def by_id(self, element_id):
        return next(node for node in self.elements if node["attrs"].get("id") == element_id)

    def rules_for(self, selector, conditions=()):
        found = [declarations for rule_conditions, rule_selector, declarations in self.rules
                 if rule_selector == selector and rule_conditions == conditions]
        self.assertTrue(found, f"no rule for {selector} {conditions}")
        merged = {}
        for declarations in found:
            merged.update(declarations)
        return merged

    def test_the_stylesheet_reader_sees_the_whole_file(self):
        self.assertGreater(len(self.rules), 250)
        self.assertEqual(self.tokens["--h-control"], "40px")

    def test_no_text_in_the_console_is_smaller_than_12px(self):
        sizes = {}
        for _, selector, declarations in self.rules:
            if "font-size" in declarations:
                value = declarations["font-size"]
                if value != "inherit":
                    sizes[(selector, "font-size")] = as_px(value, self.tokens)
                    self.assertIsNotNone(sizes[(selector, "font-size")], f"{selector} sizes its text with {value}; use px or a --fs token")
            shorthand = declarations.get("font", "")
            if shorthand and shorthand != "inherit":
                size = re.search(r"(?:^|\s)(\d+(?:\.\d+)?px|var\(--fs-\d+\))(?=/|\s|$)", shorthand)
                self.assertTrue(size, f"{selector} has a font shorthand without a size: {shorthand}")
                sizes[(selector, "font")] = as_px(size.group(1), self.tokens)
        self.assertGreater(len(sizes), 80, "the font declarations were not all found")
        small = {key: value for key, value in sizes.items() if value < 12}
        self.assertEqual(small, {}, "text under 12px is hard to read")
        for name in ("--fs-12", "--fs-13", "--fs-14", "--fs-15", "--fs-16", "--fs-18", "--fs-20", "--fs-24"):
            self.assertGreaterEqual(as_px(self.tokens[name], self.tokens), 12, name)

    def test_body_copy_is_14px_with_room_between_the_lines(self):
        body = self.rules_for("body")
        self.assertRegex(body["font"], r"^400 var\(--fs-14\)/1\.5 ")
        # Only labels, icons and headings may be set tighter than 1.5.
        tight = [(selector, declarations["line-height"]) for _, selector, declarations in self.rules
                 if re.fullmatch(r"\d+(?:\.\d+)?", declarations.get("line-height", "")) and float(declarations["line-height"]) < 1.5]
        allowed = re.compile(r"^(?:\.button|\.icon-button|\.nav-icon|\.brand-mark|\.page-heading h1|\.panel-heading h2|\.metric-value|"
                             r"\.storage-card strong|\.dialog-heading h2,\.confirm-dialog h2|\.auth-card h1|\.empty-state h2,\.failure-state h2)$")
        self.assertEqual([item for item in tight if not allowed.match(item[0])], [])

    def test_the_tokens_are_the_workspace_tokens(self):
        workspace = root_tokens(css_rules(APP_STYLE.read_text(encoding="utf-8")))
        for name in SHARED_TOKENS:
            self.assertIn(name, workspace, f"{name} is no longer a workspace token")
            self.assertIn(name, self.tokens, f"{name} is missing from admin.css")
            self.assertEqual(self.tokens[name], workspace[name], f"{name} drifted from static/app.css")

    def test_the_console_is_dark_in_every_os_theme(self):
        self.assertNotIn("prefers-color-scheme", strip_comments(self.css))
        self.assertEqual(self.rules_for(":root")["color-scheme"], "dark")
        self.assertEqual(self.rules_for("body")["background"], "var(--bg)")

    def test_controls_are_comfortable_and_grow_for_touch(self):
        self.assertEqual(self.tokens["--h-control"], "40px")
        self.assertEqual(self.rules_for(":root", ("@media (pointer:coarse)",))["--h-control"], "44px")
        tall = lambda value: value == "var(--h-control)" or (as_px(value, self.tokens) or 0) >= 40  # noqa: E731
        for selector in (".button", ".nav-item", ".back-link", ".check-field", ".usage-group-summary", ".chart-data summary", ".brand"):
            self.assertTrue(tall(self.rules_for(selector)["min-height"]), selector)
        self.assertTrue(tall(self.rules_for(".icon-button")["height"]))
        self.assertTrue(tall(self.rules_for(".usage-event-summary")["min-height"]))
        field = next(declarations for _, selector, declarations in self.rules if selector.startswith(":where(input:not("))
        self.assertTrue(tall(field["min-height"]), "text fields")
        self.assertTrue(tall(self.rules_for("textarea")["min-height"]), "text areas")
        # No rule may make a control shorter again (a checkbox is toggled through its 40px label).
        for _, selector, declarations in self.rules:
            if not CONTROL_SELECTOR.search(selector) or "[type=checkbox]" in selector:
                continue
            for name in ("min-height", "height"):
                size = as_px(declarations.get(name, ""), self.tokens)
                self.assertTrue(size is None or size >= 40, f"{selector} sets {name}:{declarations.get(name)}")

    def test_fields_stay_16px_on_phones_and_touch_screens(self):
        # iOS zooms into a focused field under 16px.
        sheet = next(declarations for conditions, selector, declarations in self.rules
                     if conditions == ("@media (max-width:760px),(pointer:coarse)",) and "select" in selector)
        self.assertEqual(sheet["font-size"], "16px")

    def test_the_drawer_and_sheet_breakpoint_matches_the_script(self):
        self.assertIn('window.matchMedia("(max-width: 760px)")', self.script)
        drawer = self.rules_for(".sidebar", (PHONE,))
        self.assertIn("translateX(-102%)", drawer["transform"])
        self.assertEqual(self.rules_for(".main-content", (PHONE,))["margin-left"], "0")

    def test_dialogs_only_get_a_display_when_open(self):
        for _, selector, declarations in self.rules:
            for part in selector.split(","):
                is_dialog = re.search(r"-dialog(?![\w-])(?:\[[^\]]*\]|:[\w-]+)*$", part)
                if is_dialog and "display" in declarations:
                    self.assertIn("[open]", part, f"{part} would show a closed dialog")

    def test_dialogs_become_bottom_sheets_on_phones(self):
        sheet = self.rules_for(".admin-dialog,.confirm-dialog,.detail-dialog", (PHONE,))
        self.assertEqual(sheet["margin"], "auto 0 0")
        self.assertEqual(sheet["width"], "100%")
        self.assertEqual(sheet["max-width"], "none")
        self.assertIn("env(safe-area-inset-bottom)", self.rules_for(".dialog-footer", (PHONE,))["padding"])

    def test_tables_reflow_into_cards_instead_of_scrolling_sideways(self):
        self.assertEqual(self.rules_for(".table-scroll")["container"], "table / inline-size")
        self.assertRegex(self.css, r"@container table \(max-width:900px\)")
        cell = self.rules_for(".data-table[data-layout=list] td::before", (NARROW_TABLE,))
        self.assertEqual(cell["content"], "attr(data-label)")
        header = self.rules_for(".data-table[data-layout=list] thead", (NARROW_TABLE,))
        self.assertEqual(header["position"], "absolute", "the header row stays for assistive technology")
        self.assertNotIn("display", header)
        self.assertIn("minmax(min(100%,320px),1fr)", self.rules_for(".data-table[data-layout=list] tbody", (NARROW_TABLE,))["grid-template-columns"])
        for _, selector, declarations in self.rules:
            if re.search(r"\.data-table\b|\.table-scroll", selector):
                self.assertNotIn("min-width", declarations, f"{selector} would force a horizontal scroll")
        # admin.js supplies what the card layout reads, and keeps the table semantics once rows are cards.
        for needle in ("td.dataset.label", "node.dataset.layout", '"cell-actions"', 'setAttribute("role", "row")',
                       'setAttribute("role", "cell")', 'setAttribute("role", "columnheader")', "new ResizeObserver"):
            self.assertIn(needle, self.script)

    def test_pre_formatted_text_wraps_instead_of_overflowing(self):
        self.assertEqual(self.rules_for("pre.inline-note")["white-space"], "pre-wrap")

    def test_destructive_row_actions_are_tinted_and_set_apart(self):
        self.assertIn("margin-left", self.rules_for(".row-actions .subtle-danger"))
        self.assertEqual(self.rules_for(".button.subtle-danger")["color"], "var(--danger-ink)")
        self.assertEqual(self.rules_for("#adminNav")["gap"], "var(--sp-2)", "navigation rows are separate targets: 8px apart")
        self.assertEqual(self.rules_for(".row-actions")["gap"], "var(--sp-2)")

    def test_each_screen_offers_one_primary_button(self):
        owners = {}
        for node in self.elements:
            if node["tag"] in {"a", "button"} and "primary" in classes_of(node):
                ids = [ancestor["attrs"].get("id") for ancestor in node["ancestors"]]
                owner = next((name for name in ("authGate", "editorDialog", "confirmDialog", "detailDialog") if name in ids),
                             "page-actions" if inside(node, "page-actions") else "elsewhere")
                owners[owner] = owners.get(owner, 0) + 1
        self.assertEqual(owners, {"authGate": 1, "page-actions": 1, "editorDialog": 1})
        # The confirmation is destructive by default and only becomes primary for harmless confirmations.
        self.assertIn("danger", classes_of(self.by_id("confirmProceedButton")))
        self.assertIn('destructive ? "button danger" : "button primary"', self.script)

    def test_dialogs_keep_their_heading_and_footer_in_view(self):
        for dialog_id in ("editorDialog", "confirmDialog", "detailDialog"):
            inner = [node for node in self.elements if any(a["attrs"].get("id") == dialog_id for a in node["ancestors"])]
            for part in ("dialog-body", "dialog-footer"):
                self.assertTrue(any(part in classes_of(node) for node in inner), f"{dialog_id} has no {part}")
        self.assertTrue(inside(self.by_id("editorFields"), "dialog-body"))
        self.assertIn("dialog-body", classes_of(self.by_id("detailContent")))
        # A failed save is announced between the scrolling body and the footer, so it is never scrolled out of sight.
        self.assertFalse(inside(self.by_id("editorError"), "dialog-body"))
        self.assertTrue(inside(self.by_id("editorError"), "admin-dialog"))
        # Every footer ends with its main action: save, confirm or close.
        footers = {}
        for node in self.elements:
            if node["tag"] == "button" and inside(node, "dialog-footer"):
                footer = next(a for a in reversed(node["ancestors"]) if "dialog-footer" in a["attrs"].get("class", "").split())
                footers.setdefault(id(footer), []).append(node["attrs"]["id"])
        self.assertEqual(sorted(ids[-1] for ids in footers.values()), ["confirmProceedButton", "detailDoneButton", "editorSaveButton"])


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
