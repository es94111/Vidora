"""Static contract checks between the page, the script and the server routes.

There is no browser in this environment, so these tests keep the wiring honest:
every element the script touches must exist in the page, every API path the
script calls must be served, and the page must be free of duplicate ids.
"""
import re
import unittest
from html.parser import HTMLParser
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
INDEX = ROOT / "static" / "index.html"
LOGIN = ROOT / "static" / "login.html"
LOGIN_SCRIPT = ROOT / "static" / "login.js"
SCRIPT = ROOT / "static" / "app.js"
STYLE = ROOT / "static" / "app.css"
CAPTION_SCRIPT = ROOT / "static" / "captions.js"
CAPTION_STYLE = ROOT / "static" / "captions.css"
SERVER = ROOT / "vidora" / "server.py"

ID_SELECTOR = re.compile(r"""[$]\(\s*["']#([A-Za-z0-9_-]+)["']\s*\)""")
DATA_SELECTOR = re.compile(r"""querySelectorAll\(\s*["']\[([a-z-]+)\]""")
HTML_ID = re.compile(r"""\bid=["']([A-Za-z0-9_-]+)["']""")
HTML_DIALOG = re.compile(r"""<dialog[^>]*\bid=["']([A-Za-z0-9_-]+)["']""")
# Dialogs opened through the shared helper name their id as a string.
DIALOG_HELPER = re.compile(r"""(?:open|close)DialogById\(\s*["']#([A-Za-z0-9_-]+)["']""")
PATH_PREFIXES = ("/api/", "/media/", "/auth/", "/static/")
SERVER_ROUTE = re.compile(r"""re\.fullmatch\(r["'](/[^"']+)["']""")
SERVER_LITERAL = re.compile(r"""path\s*(?:==|\.startswith\()\s*["'](/[^"']*)["']""")


def script_ids():
    return set(ID_SELECTOR.findall(SCRIPT.read_text(encoding="utf-8")))


def page_ids():
    return HTML_ID.findall(INDEX.read_text(encoding="utf-8"))


def dialog_helper_ids():
    return set(DIALOG_HELPER.findall(SCRIPT.read_text(encoding="utf-8")))


def replace_interpolations(text):
    """Replace every ``${...}`` (including nested braces) with ``{}``."""
    output = []
    index = 0
    while index < len(text):
        if text.startswith("${", index):
            depth = 1
            index += 2
            while index < len(text) and depth:
                if text[index] == "{":
                    depth += 1
                elif text[index] == "}":
                    depth -= 1
                index += 1
            output.append("{}")
            continue
        output.append(text[index])
        index += 1
    return "".join(output)


def normalise_path(path):
    """Turn a script path and a server route into the same placeholder form."""
    path = replace_interpolations(path)
    path = re.sub(r":videoId\b", "{}", path)
    path = path.split("?", 1)[0].split("#", 1)[0].rstrip("/")
    # An interpolation glued to a word is a query suffix, not another path segment.
    if path.endswith("{}") and not path[:-2].endswith("/"):
        path = path[:-2]
    return path or "/"


def server_routes():
    source = SERVER.read_text(encoding="utf-8")
    routes = set()
    for pattern in SERVER_ROUTE.findall(source):
        routes.add(normalise_path(re.sub(r"\([^)]*\)", "{}", pattern)))
    for literal in SERVER_LITERAL.findall(source):
        routes.add(normalise_path(literal))
    # Regex alternation groups represent concrete route suffixes. Keep the
    # canonical plural action paths explicit so template calls are checked.
    for route in tuple(routes):
        if route == "/api/videos/{}/subtitle-layouts/{}":
            routes.update({
                "/api/videos/{}/subtitle-layouts/preview",
                "/api/videos/{}/subtitle-layouts/apply",
                "/api/videos/{}/subtitle-layouts/restore",
            })
        elif route == "/api/videos/{}/subtitle-layouts{})":
            routes.update({
                "/api/videos/{}/subtitle-layouts",
                "/api/videos/{}/subtitle-layouts/active",
            })
    return routes


def iter_string_literals(source):
    """Yield every quoted JavaScript literal, including nested template expressions.

    A template literal may contain ``${...}`` expressions that hold further
    literals, so the scan keeps a stack of open quotes and braces instead of
    guessing where the outer literal ends.
    """
    index = 0
    length = len(source)
    while index < length:
        char = source[index]
        if char == "/" and index + 1 < length and source[index + 1] == "/":
            index = source.find("\n", index)
            if index < 0:
                return
            continue
        if char not in "\"'`":
            index += 1
            continue
        stack = [char]
        start = index + 1
        index += 1
        while index < length and stack:
            current = source[index]
            if stack[-1] in "\"'`" and current == "\\":
                index += 2
                continue
            if stack[-1] == "`" and current == "$" and index + 1 < length and source[index + 1] == "{":
                stack.append("{")
                index += 2
                continue
            if current == "}" and stack[-1] == "{":
                stack.pop()
                index += 1
                continue
            if current in "\"'`":
                if stack[-1] == current:
                    stack.pop()
                else:
                    stack.append(current)
                index += 1
                continue
            index += 1
        literal = source[start:index - 1]
        if literal.startswith(PATH_PREFIXES):
            yield literal


def script_paths():
    return {normalise_path(path) for path in iter_string_literals(SCRIPT.read_text(encoding="utf-8"))}


VOID_ELEMENTS = {"area", "base", "br", "col", "embed", "hr", "img", "input", "link",
                  "meta", "param", "source", "track", "wbr"}


class TagBalanceParser(HTMLParser):
    """Reports tags that are closed in the wrong order or never closed."""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.stack = []
        self.problems = []

    def handle_starttag(self, tag, attrs):
        if tag not in VOID_ELEMENTS:
            self.stack.append((tag, self.getpos()[0]))

    def handle_endtag(self, tag):
        if tag in VOID_ELEMENTS:
            return
        if not self.stack:
            self.problems.append(f"</{tag}> without an opening tag at line {self.getpos()[0]}")
            return
        opened, line = self.stack.pop()
        if opened != tag:
            self.problems.append(f"</{tag}> at line {self.getpos()[0]} closes <{opened}> from line {line}")


class MarkupIntegrityTests(unittest.TestCase):
    def test_player_copy_omits_duplicate_metadata_and_explanations(self):
        page = INDEX.read_text(encoding="utf-8")
        script = SCRIPT.read_text(encoding="utf-8")
        for removed_id in ("videoMeta", "readingSubtitle"):
            self.assertNotIn(f'id="{removed_id}"', page)
            self.assertNotIn(f'$("#{removed_id}")', script)
        self.assertNotIn("renderVideoMeta", script)
        self.assertNotIn("WebM 串流播放。", script)
        self.assertNotIn("影片字幕是主要回答來源", page)
        self.assertNotIn("準備好時，直接問我", page)
        self.assertIn('id="captionFormatNote" hidden', page)
        self.assertIn('id="questionInput"', page)
        self.assertIn('id="jobCenterNote"', page)

    def test_subtitle_layout_contract_includes_language_mode_and_previous_restore(self):
        source = SCRIPT.read_text(encoding="utf-8")
        self.assertIn('language_mode:', source)
        self.assertIn('function previousSubtitleLayout()', source)
        self.assertIn('function activeCaptionLanguageDefault()', source)
        self.assertIn('function subtitleLayoutLanguageMode(value)', source)
        self.assertIn('return activeCaptionLanguageDefault();', source)
        self.assertIn('const language = activeCaptionLanguageDefault();', source)
        self.assertIn('languageMode !== "translated"', source)
        self.assertIn('languageMode !== "original"', source)

    def test_player_none_does_not_drive_output_language(self):
        source = SCRIPT.read_text(encoding="utf-8")
        start = source.index('function captionLanguageDefault()')
        end = source.index('\n}\n', start) + 2
        self.assertNotIn('caption_mode', source[start:end])
        start = source.index('function downloadExport(format)')
        end = source.index('\n}\n', start) + 2
        self.assertNotIn('caption_mode', source[start:end])

    def test_the_page_tags_are_balanced(self):
        parser = TagBalanceParser()
        parser.feed(INDEX.read_text(encoding="utf-8"))
        parser.close()
        self.assertEqual(parser.problems, [])
        self.assertEqual([tag for tag, _ in parser.stack], [], "unclosed elements remain")

    def test_the_stylesheet_braces_are_balanced(self):
        for path in (STYLE, CAPTION_STYLE):
            with self.subTest(stylesheet=path.name):
                css = path.read_text(encoding="utf-8")
                self.assertEqual(css.count("{"), css.count("}"))
                self.assertEqual(css.count("/*"), css.count("*/"))

    def test_main_uses_the_self_hosted_shared_caption_engine(self):
        page = INDEX.read_text(encoding="utf-8")
        main = SCRIPT.read_text(encoding="utf-8")
        shared = CAPTION_SCRIPT.read_text(encoding="utf-8")
        self.assertLess(page.index('src="/static/captions.js"'), page.index('src="/static/app.js"'))
        self.assertIn('href="/static/captions.css" data-vidora-captions', page)
        self.assertIn("VidoraCaptions.create({", main)
        self.assertIn("captionEngine.render();", main)
        self.assertIn("captionEngine.readControls()", main)
        self.assertNotIn("function nativeVttCaptionPayload(", main)
        self.assertNotIn("function renderCaptionLines(", main)
        self.assertNotIn("nativeCaptionStyle", page)
        self.assertNotIn('createElement("style")', shared)
        self.assertNotIn(".cssText", shared)
        self.assertNotIn("eval(", shared)
        self.assertNotIn("fetch(", shared)
        self.assertNotIn(".caption-overlay", STYLE.read_text(encoding="utf-8"))

    def test_the_caption_overlay_stacks_the_translation_above_the_original(self):
        page = INDEX.read_text(encoding="utf-8")
        self.assertLess(
            page.index('id="captionTranslation"'),
            page.index('id="captionSource"'),
            "the translation must be the first caption line",
        )
        script = CAPTION_SCRIPT.read_text(encoding="utf-8")
        start = script.index("function nativePayload(")
        # The compiled script is pretty-printed, so match the body by braces rather than indentation.
        opening = script.index("{", start)
        depth = 0
        for index in range(opening, len(script)):
            if script[index] == "{":
                depth += 1
            elif script[index] == "}":
                depth -= 1
                if depth == 0:
                    break
        body = script[start:index + 1]
        self.assertLess(
            body.index("<c.translation>"),
            body.index("<c.source>"),
            "native VTT cues must render the translation first",
        )

    def test_the_caption_overlay_wraps_cjk_text_without_overflow(self):
        css = CAPTION_STYLE.read_text(encoding="utf-8")
        rules = re.findall(r"\.caption-overlay>span\{([^}]*)\}", css)
        self.assertTrue(rules)
        for declaration in ("overflow-wrap:anywhere", "line-break:strict", "text-wrap:balance"):
            self.assertIn(declaration, rules[-1], declaration)

    def test_the_page_declares_the_library_additions(self):
        page = INDEX.read_text(encoding="utf-8")
        for hook in ("tagEditor", "tagFilterBar", "folderDialog", "jobCenterDialog", "activeJobBadge"):
            self.assertIn(f'id="{hook}"', page, hook)

    def test_a_closed_dialog_is_never_given_a_display(self):
        """A `display` on a dialog beats the UA's `dialog:not([open]){display:none}`."""
        css = STYLE.read_text(encoding="utf-8")
        page = INDEX.read_text(encoding="utf-8")
        for classes in re.findall(r'<dialog[^>]*class="([^"]*)"', page):
            for name in classes.split():
                for declaration in re.findall(rf"\.{re.escape(name)}\{{([^}}]*)\}}", css):
                    self.assertNotIn("display:", declaration, f".{name} would reveal a closed dialog")


class PageContractTests(unittest.TestCase):
    def test_signed_in_workspace_and_share_pages_link_to_personal_history(self):
        workspace = INDEX.read_text(encoding="utf-8")
        share = (ROOT / "static" / "share.html").read_text(encoding="utf-8")
        self.assertIn('<a class="text-button" href="/history">觀看紀錄</a>', workspace)
        self.assertIn('href="/history"', share)

    def test_the_page_has_no_duplicate_element_ids(self):
        ids = page_ids()
        duplicates = {value for value in ids if ids.count(value) > 1}
        self.assertEqual(duplicates, set())

    def test_every_element_the_script_touches_exists_in_the_page(self):
        missing = sorted(script_ids() - set(page_ids()))
        self.assertEqual(missing, [], f"app.js references elements the page does not define: {missing}")

    def test_every_data_attribute_hook_exists_in_the_page(self):
        script = SCRIPT.read_text(encoding="utf-8")
        hooks = set(DATA_SELECTOR.findall(script))
        page = INDEX.read_text(encoding="utf-8")
        missing = sorted(hook for hook in hooks if not re.search(rf"\b{re.escape(hook)}\b", page))
        self.assertEqual(missing, [], f"app.js queries data attributes the page never sets: {missing}")

    def test_the_title_prefers_the_saved_translation_and_keeps_the_original(self):
        script = SCRIPT.read_text(encoding="utf-8")
        start = script.index("function videoTitleText(")
        end = script.index("\n}\n", start) + 2
        body = script[start:end]
        self.assertLess(
            body.index("translated_title"), body.index("video?.title"),
            "the translated title must win when it exists",
        )
        self.assertIn('id="videoOriginalTitle"', INDEX.read_text(encoding="utf-8"))
        self.assertIn("renderVideoTitle", script)
        self.assertIn('$("#videoOriginalTitle")', script)
        self.assertIn(".video-original-title", STYLE.read_text(encoding="utf-8"))

    def test_every_dialog_in_the_page_is_wired_by_the_script(self):
        dialogs = set(HTML_DIALOG.findall(INDEX.read_text(encoding="utf-8")))
        self.assertIn("showModal", SCRIPT.read_text(encoding="utf-8"))
        referenced = script_ids() | dialog_helper_ids()
        missing = sorted(dialogs - referenced)
        self.assertEqual(missing, [], f"dialogs that the script never opens or closes: {missing}")

    def test_the_page_loads_the_script_and_stylesheet(self):
        page = INDEX.read_text(encoding="utf-8")
        self.assertIn("/static/app.js", page)
        self.assertIn("/static/app.css", page)
        self.assertTrue(STYLE.read_text(encoding="utf-8").strip())


class LoginPageContractTests(unittest.TestCase):
    def test_the_login_page_is_self_contained_and_wired(self):
        page = LOGIN.read_text(encoding="utf-8")
        script = LOGIN_SCRIPT.read_text(encoding="utf-8")
        self.assertIn('method="post" action="/auth/google"', page)
        self.assertRegex(page, r'<button[^>]+id="googleLoginButton"[^>]+type="submit"[^>]+disabled\b')
        self.assertNotIn('href="/auth/google"', page)
        self.assertIn('src="/static/login.js"', page)
        self.assertIn('href="/static/app.css"', page)
        self.assertNotIn("http://", page)
        self.assertNotIn("https://", page)
        ids = set(HTML_ID.findall(page))
        self.assertTrue(set(ID_SELECTOR.findall(script)) <= ids, "login.js touches missing elements")
        self.assertIn("auth_error", script)

    def test_workspace_and_admin_login_links_use_the_challenge_page(self):
        for filename in ("index.html", "admin.html"):
            with self.subTest(page=filename):
                page = (ROOT / "static" / filename).read_text(encoding="utf-8")
                self.assertIn('href="/login"', page)
                self.assertNotIn('href="/auth/google"', page)


class ApiContractTests(unittest.TestCase):
    def test_every_api_path_the_script_calls_is_served(self):
        routes = server_routes()
        unknown = sorted(path for path in script_paths() if path not in routes)
        self.assertEqual(unknown, [], f"app.js calls paths the server does not route: {unknown}")

    def test_the_new_library_and_job_paths_are_both_sides_of_the_contract(self):
        script = SCRIPT.read_text(encoding="utf-8")
        routes = server_routes()
        self.assertIn("/api/jobs", routes)
        self.assertIn("/api/jobs/{}/logs", routes)
        self.assertIn("/api/jobs/{}/{}", routes)
        self.assertIn("/api/folders/{}", routes)
        self.assertIn("/api/videos", routes)
        self.assertIn("/api/videos/{}/jobs", routes)
        self.assertIn("logs?download=1", script)
        self.assertIn('"cancel"', script)
        self.assertIn('"retry"', script)

    def test_the_script_never_builds_a_tag_query_by_hand(self):
        script = SCRIPT.read_text(encoding="utf-8")
        self.assertIn("new URLSearchParams", script)
        self.assertIn('params.set("tags"', script)
        self.assertIn('params.set("q"', script)


class AskAiContractTests(unittest.TestCase):
    """The Ask AI panel has to keep its promise to the viewer."""

    def setUp(self):
        self.page = INDEX.read_text(encoding="utf-8")
        self.script = SCRIPT.read_text(encoding="utf-8")
        self.css = STYLE.read_text(encoding="utf-8")

    def test_the_page_carries_the_ask_ai_controls(self):
        for hook in ("askForm", "questionInput", "askTimeBadge", "askResetTimeButton",
                     "includeFrameInput", "googleSearchInput", "stopGenerationButton"):
            self.assertIn(f'id="{hook}"', self.page, hook)

    def test_initial_suggestions_offer_exactly_three_generic_questions(self):
        questions = re.findall(r'<button[^>]*data-question="([^"]+)"[^>]*>([^<]+)</button>', self.page)
        self.assertEqual([label for _, label in questions], ["核心觀念", "目前段落", "關鍵步驟"])
        self.assertNotIn("ask-suggestions.js", self.page)
        self.assertNotIn("ask-followups", self.css)

    def test_a_pending_answer_shows_an_animation_instead_of_placeholder_text(self):
        self.assertNotIn("正在搜尋影片字幕", self.script)
        self.assertIn("ask-typing", self.script)
        self.assertIn("@keyframes ask-typing-dot", self.css)

    def test_the_reset_button_is_wired_to_the_fixed_time(self):
        self.assertIn("askResetTimeButton", self.script)
        self.assertIn("clearAskFixedTime", self.script)

    def test_the_answer_is_rendered_as_markdown_without_markup_injection(self):
        self.assertIn("renderReadingInto", self.script)
        self.assertIn("appendInlineMarkdown", self.script)
        self.assertIn("function copyChatMessage", self.script)
        self.assertIn("function htmlOf", self.script)

    def test_a_moment_in_the_answer_becomes_a_button(self):
        self.assertIn("appendTimestampNode", self.script)
        self.assertIn("inline-timestamp", self.script)
        self.assertIn("timestampWithinVideo", self.script)

    def test_the_answer_shows_the_model_without_token_usage(self):
        self.assertIn("function chatModelLine", self.script)
        self.assertNotIn("function chatUsageLine", self.script)
        self.assertNotIn("用量未提供", self.script)
        self.assertNotIn("function chatContextLine", self.script,
                         "the ask context line is no longer part of the answer")

    def test_only_one_generation_runs_at_a_time(self):
        self.assertIn("state.activeGenerationId", self.script)
        self.assertIn("function setGenerating", self.script)
        self.assertIn('input.disabled = Boolean(active)', self.script)
        self.assertIn('submit.disabled = Boolean(active)', self.script)
        self.assertIn('chip.disabled = Boolean(active)', self.script)

    def test_a_failed_question_can_be_asked_again(self):
        self.assertIn("renderChatPlaceholder", self.script)
        self.assertIn("retry", self.script)

    def test_the_body_text_of_the_chat_is_readable(self):
        rules = re.findall(r"\.chat-message\.assistant\{([^}]*)\}", self.css)
        self.assertTrue(rules, "the assistant message needs a readable colour")
        self.assertIn("#2f3a32", self.css, "the light theme body text must be dark enough to read")
        self.assertIn("#e4eeee", self.css, "the dark theme body text must be light enough to read")

    def test_the_dark_theme_gives_every_chat_text_its_own_colour(self):
        dark = self.css[self.css.find("--surface:#12191b"):]
        self.assertTrue(dark, "the dark theme must exist")
        for selector in (".chat-message", ".chat-usage", ".chat-notice"):
            self.assertRegex(dark, re.escape(selector) + r"\{[^}]*color:", selector)

    def test_the_chat_text_is_not_tiny(self):
        for selector in (r"\.chat-message", r"\.chat-notice", r"\.source-link"):
            found = re.findall(selector + r"\{[^}]*font-size:(\d+)px", self.css)
            self.assertTrue(found, selector)
            for size in found:
                self.assertGreaterEqual(int(size), 12, f"{selector} is too small to read")


class MarkupTree(HTMLParser):
    """Records every element with the chain of its ancestors, to assert where controls live."""

    def __init__(self):
        super().__init__(convert_charrefs=True)
        self.stack = []
        self.elements = []

    def handle_starttag(self, tag, attrs):
        attributes = dict(attrs)
        self.elements.append({"tag": tag, "attrs": attributes, "ancestors": list(self.stack)})
        if tag not in VOID_ELEMENTS:
            self.stack.append({"tag": tag, "attrs": attributes})

    def handle_startendtag(self, tag, attrs):
        self.elements.append({"tag": tag, "attrs": dict(attrs), "ancestors": list(self.stack)})

    def handle_endtag(self, tag):
        if tag not in VOID_ELEMENTS and self.stack:
            self.stack.pop()


def parsed_index():
    tree = MarkupTree()
    tree.feed(INDEX.read_text(encoding="utf-8"))
    return tree.elements


def classes_of(node):
    return set(node["attrs"].get("class", "").split())


def inside(node, class_name):
    return any(class_name in set(ancestor["attrs"].get("class", "").split()) for ancestor in node["ancestors"])


class WorkspaceDesignContractTests(unittest.TestCase):
    """The workspace layout decisions that keep the interface from getting cramped again."""

    def setUp(self):
        self.css = STYLE.read_text(encoding="utf-8")
        self.script = SCRIPT.read_text(encoding="utf-8")
        self.elements = parsed_index()

    def by_id(self, element_id):
        return next(node for node in self.elements if node["attrs"].get("id") == element_id)

    def test_no_text_in_the_workspace_is_smaller_than_12px(self):
        for name in ("app.css", "share-manager.css"):
            css = (ROOT / "static" / name).read_text(encoding="utf-8")
            sizes = [float(value) for value in re.findall(r"font-size:(\d+(?:\.\d+)?)px", css)]
            self.assertTrue(sizes, name)
            self.assertGreaterEqual(min(sizes), 12, f"{name} has text under 12px")
        tokens = [int(value) for value in re.findall(r"--fs-\d+:(\d+)px", self.css)]
        self.assertGreaterEqual(min(tokens), 12, "the type scale must not go below 12px")

    def test_controls_are_comfortable_and_grow_for_touch(self):
        self.assertIn("--h-control:40px", self.css)
        coarse = re.search(r"@media \(pointer:coarse\)\{\s*:root\{([^}]*)\}", self.css)
        self.assertTrue(coarse, "coarse pointers need their own control height")
        self.assertIn("--h-control:44px", coarse.group(1))
        # iOS zooms into a focused field under 16px.
        self.assertRegex(self.css, r"@media \(max-width:720px\),\(pointer:coarse\)\{[^}]*font-size:16px")

    def test_layout_is_not_built_on_hard_coded_header_heights(self):
        for magic in ("top:86px", "top:126px", "top:138px", "calc(100% - 86px)", "calc(100% - 126px)", "calc(100% - 138px)"):
            self.assertNotIn(magic, self.css, f"{magic} breaks as soon as the header changes height")
        self.assertRegex(self.css, r"\.study-grid\{[^}]*grid-template-columns:minmax\(0,1fr\) auto")

    def test_the_player_follows_the_video_ratio_instead_of_a_fixed_height(self):
        self.assertRegex(self.css, r"\.player-wrap\{[^}]*aspect-ratio:16/9")
        self.assertNotRegex(self.css, r"\.player-wrap\{[^}]*(?<!aspect-)(?<!min-)height:")

    def test_the_top_bar_keeps_the_five_primary_tools_in_one_row(self):
        primary = {"readingButton", "chaptersButton", "shareVideoButton", "askAiToggleButton", "moreActionsButton"}
        ids = [node["attrs"]["id"] for node in self.elements
               if node["tag"] == "button" and inside(node, "workspace-toolbar") and node["attrs"].get("id") in primary]
        self.assertEqual(ids, ["readingButton", "chaptersButton", "shareVideoButton", "askAiToggleButton", "moreActionsButton"])
        # The caption mode belongs with the video, not in the header.
        mode = next(node for node in self.elements if "caption-mode-segments" in classes_of(node))
        self.assertTrue(inside(mode, "player-card"))
        self.assertFalse(inside(mode, "topbar"))

    def test_every_menu_action_sits_in_a_labelled_group_and_deleting_is_set_apart(self):
        ids = {node["attrs"]["id"] for node in self.elements if "id" in node["attrs"]}
        actions = [node for node in self.elements
                   if inside(node, "video-actions-menu") and node["tag"] in {"button", "a", "select"}
                   and "data-format" not in node["attrs"]]
        self.assertGreaterEqual(len(actions), 20)
        for node in actions:
            group = next((a for a in reversed(node["ancestors"]) if "menu-group" in set(a["attrs"].get("class", "").split())), None)
            self.assertIsNotNone(group, f"{node['attrs'].get('id')} is outside any menu group")
            label = group["attrs"].get("aria-labelledby")
            self.assertTrue(label and label in ids or group["attrs"].get("aria-label"),
                            f"{node['attrs'].get('id')} sits in an unlabelled group")
        delete = self.by_id("deleteVideoButton")
        self.assertTrue(inside(delete, "menu-danger-zone"))
        last_action = [node["attrs"].get("id") for node in actions if node["tag"] in {"button", "a"}][-1]
        self.assertEqual(last_action, "deleteVideoButton", "the destructive entry comes last")

    def test_the_dock_offers_chat_and_caption_style_as_tabs(self):
        tabs = {node["attrs"]["id"]: node for node in self.elements if node["attrs"].get("role") == "tab" and node["attrs"].get("id", "").startswith("dockTab")}
        self.assertEqual(set(tabs), {"dockTabAsk", "dockTabChapters", "dockTabStyle"})
        for tab_id, panel_id in (("dockTabAsk", "assistantCard"), ("dockTabChapters", "chaptersCard"), ("dockTabStyle", "settingsCard")):
            self.assertEqual(tabs[tab_id]["attrs"]["aria-controls"], panel_id)
            panel = self.by_id(panel_id)
            self.assertEqual(panel["attrs"].get("role"), "tabpanel")
            self.assertEqual(panel["attrs"].get("aria-labelledby"), tab_id)
        self.assertIn("hidden", self.by_id("settingsCard")["attrs"], "the chat is the default tab")

    def test_every_dialog_shares_the_dark_shell(self):
        self.assertNotIn("prefers-color-scheme", self.css, "the workspace is dark in every OS theme; dialogs must not flip to light")
        dialogs = [node for node in self.elements if node["tag"] == "dialog"]
        self.assertGreaterEqual(len(dialogs), 12)
        for node in dialogs:
            if node["attrs"].get("id") == "shareManagerDialog":
                continue  # styled by share-manager.css with the same tokens
            self.assertIn("app-dialog", classes_of(node), node["attrs"].get("id"))
        self.assertRegex(self.css, r"\.app-dialog\{[^}]*background:var\(--surface\)")

    def test_the_bulk_bar_is_driven_by_the_selection_count(self):
        self.assertIn('$("#libraryBulkActions").dataset.count', self.script)
        self.assertIn('#libraryBulkActions[data-count="0"]{display:none}', self.css)

    def test_the_build_version_lives_in_the_sidebar_footer(self):
        version = next(node for node in self.elements if "app-version" in classes_of(node))
        self.assertTrue(inside(version, "sidebar-bottom"), "the floating version pill used to cover the content")
        self.assertNotRegex(self.css, r"\.app-version\{[^}]*position:fixed")

    def test_tools_move_to_a_bottom_bar_on_phones(self):
        phone = self.css[self.css.index("@media (max-width:720px){\n  .study-view"):]
        self.assertRegex(phone, r"\.workspace-toolbar\{position:fixed;right:0;bottom:0;left:0")
        self.assertIn("env(safe-area-inset-bottom)", phone)
        self.assertIn("grid-template-columns:repeat(5,1fr)", phone)


class ScriptSafetyTests(unittest.TestCase):
    def test_the_script_does_not_use_the_unsafe_html_sinks(self):
        script = SCRIPT.read_text(encoding="utf-8")
        for sink in ("innerHTML", "outerHTML", "document.write", "insertAdjacentHTML", "eval("):
            self.assertNotIn(sink, script, f"{sink} would let transcript or model text become markup")

    def test_the_script_inserts_user_text_as_text_not_markup(self):
        script = SCRIPT.read_text(encoding="utf-8")
        self.assertGreaterEqual(script.count("textContent ="), 10)
        self.assertIn("encodeURIComponent", script)


if __name__ == "__main__":
    unittest.main()
