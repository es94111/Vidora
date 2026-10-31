"""Isolated markup and dependency-free sharing frontend runtime checks."""
import json
import os
import re
import shutil
import subprocess
import unittest
from html.parser import HTMLParser
from pathlib import Path

from vidora import captions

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
    def test_both_players_offer_only_none_chinese_and_bilingual_in_order(self):
        expected = [("none", "無"), ("translated", "中文"), ("bilingual", "雙語")]
        for page, attribute, select_id in (
            ("index.html", "data-caption-mode", "captionModeSelect"),
            ("share.html", "data-share-caption-mode", "shareCaptions"),
        ):
            with self.subTest(page=page):
                source = (STATIC / page).read_text(encoding="utf-8")
                buttons = re.findall(
                    rf'<button\b[^>]*{attribute}="([^"]+)"[^>]*>([^<]+)</button>', source,
                )
                self.assertEqual(buttons, expected)
                select = re.search(rf'<select\b[^>]*id="{select_id}"[^>]*>(.*?)</select>', source)
                self.assertIsNotNone(select)
                options = re.findall(r'<option value="([^"]+)"[^>]*>([^<]+)</option>', select.group(1))
                self.assertEqual(options, expected)

    def test_viewer_copy_omits_duplicate_information_but_preserves_access_guidance(self):
        page = (STATIC / "share.html").read_text(encoding="utf-8")
        script = (STATIC / "share.js").read_text(encoding="utf-8")
        for removed_id in ("shareVideoMeta", "shareListCurrent", "shareListHelp"):
            self.assertNotIn(f'id="{removed_id}"', page)
            self.assertNotIn(f'$("{removed_id}")', script)
            self.assertNotIn(f'message("{removed_id}"', script)
        self.assertNotIn("WebM 串流播放。", script)
        self.assertNotIn("驗證成功，可以開始觀看。", script)
        self.assertNotIn("影片字幕是主要回答來源", page)
        for control in ("sharePrivacy", "shareExpiry", "shareSelectionHint", "shareAskMemory", "shareAskQuota"):
            self.assertIn(f'id="{control}"', page)
        self.assertIn("切換影片不另計次", page)

    def test_balanced_markup_unique_ids_and_label_references(self):
        for name in ("index.html", "share.html", "share-login.html"):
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
                script_name = {"index.html": "share-manager.js", "share.html": "share.js", "share-login.html": "login.js"}[name]
                script = (STATIC / script_name).read_text(encoding="utf-8")
                references = set(re.findall(r'\$\("([\w-]+)"\)', script))
                self.assertEqual(references - set(ids), set())

    def test_guest_google_login_uses_the_shared_challenge_on_a_dedicated_page(self):
        source = (STATIC / "share-login.html").read_text(encoding="utf-8")
        markup = SharingMarkup()
        markup.feed(source)
        controls = {attrs["id"]: (tag, attrs) for tag, attrs in markup.tags if "id" in attrs}
        tag, button = controls["googleLoginButton"]
        self.assertEqual((tag, button["type"]), ("button", "submit"))
        self.assertIn("disabled", button)
        self.assertEqual(button["aria-disabled"], "true")
        self.assertEqual(controls["loginForm"][1]["method"], "post")
        self.assertNotIn('action="/auth/google"', source)
        self.assertIn("loginChallenge", controls)
        self.assertEqual(controls["shareLoginBack"][1]["href"], "./")
        scripts = [attrs["src"] for tag, attrs in markup.tags if tag == "script"]
        self.assertEqual(scripts, ["/static/login.js"])
        self.assertIn('name="referrer" content="no-referrer"', source)
        self.assertNotIn("加入允許名單", source)
        script = (STATIC / "share.js").read_text(encoding="utf-8")
        self.assertIn('window.location.assign(base + "login")', script)
        self.assertNotIn('request("google"', script)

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
        self.assertEqual(scripts, ["/static/timezone.js", "/static/update-notice.js", "/static/captions.js", "/static/chapters.js", "/static/player-controls.js", "/static/watch-activity.js", "/static/share.js"])
        self.assertIn('href="/static/captions.css" data-vidora-captions', source)
        links = [attrs.get("href") for tag, attrs in markup.tags if tag == "a"]
        self.assertEqual(links, ["/history"], "Guests get only the personal-history navigation link, never private-library controls")
        self.assertIn('id="shareSnapshotCanvas"', source)
        self.assertIn('id="shareViewingFields" disabled', source)
        for control in ("shareCaptionStylePanel", "shareCaptionFormat", "shareCaptionSource", "shareCaptionTranslation", "shareCaptionNote"):
            self.assertIn(f'id="{control}"', source)
        self.assertEqual(len(captions.style_schema()["groups"]), 6)
        self.assertEqual(len(captions.style_schema()["fields"]), 25)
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
        self.assertIn("VidoraCaptions.create({", script)
        self.assertIn("scope.video_id === payload.id", script)
        self.assertIn("vidora:share-captions:v1:${scope.share_id}:${scope.video_id}", script)
        self.assertNotRegex(script, r"(?:getItem|setItem|removeItem)\([^)]*(?:token|password|challenge|cookie|base)\b")
        self.assertIn("wrapper.requestFullscreen()", script)

    def test_owner_folder_picker_and_open_ended_expiry(self):
        source = (STATIC / "index.html").read_text(encoding="utf-8")
        self.assertIn('id="shareFolderVideos" class="folder-share-choices" role="group" aria-label="選擇可分享的影片"', source)
        self.assertIn("未填寫即代表此連結不會過期，直到你手動取消", source)
        self.assertIn('aria-describedby="shareExpiryHelp shareTimezone"', source)
        script = (STATIC / "share-manager.js").read_text(encoding="utf-8")
        for token in (
            "folder-share-search", "folder-share-select-all-input", "folder-share-selection-count",
            "folder-share-video-list", "folder-share-video-meta", "indeterminate", "__vidoraPicker",
        ):
            self.assertIn(token, script)
        self.assertIn("values: () =>", script)
        self.assertNotRegex(script, r"function renderFolderChoices")
        css = (STATIC / "share-manager.css").read_text(encoding="utf-8")
        self.assertIn(":has(input:checked)", css)
        self.assertIn("@media(prefers-reduced-motion:reduce)", css)

    def test_viewer_reuses_workspace_and_permission_scoped_tools(self):
        markup = SharingMarkup()
        source = (STATIC / "share.html").read_text(encoding="utf-8")
        markup.feed(source)
        self.assertLess(source.index('href="/static/app.css"'), source.index('href="/static/share.css"'))
        controls = {attrs["id"]: (tag, attrs) for tag, attrs in markup.tags if "id" in attrs}
        for control, shared_class in {
            "sharePage": "app-shell", "shareFolder": "sidebar", "shareStudyView": "study-view",
            "shareWorkspaceToolbar": "workspace-toolbar", "sharePlayback": "study-content",
            "shareFolderVideos": "video-nav", "sharePlayerWrap": "player-wrap",
            "shareCaptionBar": "caption-bar", "shareDock": "assistant-column",
            "shareAsk": "assistant-card", "shareCaptionSettings": "settings-card",
        }.items():
            self.assertIn(shared_class, controls[control][1]["class"].split())
        for control in ("shareWorkspaceToolbar", "shareAskToggleButton", "shareCaptionSettingsButton",
                        "shareDockTabAsk", "shareDockTabStyle", "shareCaptionBar", "shareDock",
                        "shareHistoryLink", "shareActionsMenu"):
            self.assertIn("hidden", controls[control][1], control)
        tag, toggle = controls["shareListToggle"]
        self.assertEqual((tag, toggle["type"]), ("button", "button"))
        self.assertEqual(toggle["aria-controls"], "shareFolder")
        self.assertEqual(toggle["aria-expanded"], "false")
        self.assertIn("hidden", toggle)
        self.assertEqual(controls["shareSidebarToggle"][1]["aria-controls"], "shareListContent")
        self.assertEqual(controls["shareFolderVideos"][0], "ul")
        self.assertEqual(controls["shareDockTabStyle"][1]["role"], "tab")
        self.assertEqual(controls["shareCaptionSettings"][1]["role"], "tabpanel")
        modes = {attrs["data-share-caption-mode"] for _, attrs in markup.tags if "data-share-caption-mode" in attrs}
        self.assertEqual(modes, {"none", "translated", "bilingual"})
        css = (STATIC / "share.css").read_text(encoding="utf-8")
        self.assertIn(".share-page:not([data-view]) .main-area{margin-left:0}", css)
        self.assertIn("grid-auto-flow:column;grid-auto-columns:1fr", css)
        self.assertNotIn(":root{", css, "Guest overrides must not replace the shared workspace theme")
        script = (STATIC / "share.js").read_text(encoding="utf-8")
        self.assertIn('(max-width: 860px)', script)
        self.assertNotIn("shareListToggleAction", script)

    def test_share_ai_policy_and_viewer_controls(self):
        markup = SharingMarkup()
        source = (STATIC / "share.html").read_text(encoding="utf-8")
        markup.feed(source)
        ids = {attrs.get("id") for _, attrs in markup.tags}
        self.assertTrue({
            "shareAsk", "shareAskQuota", "shareAskMemory", "shareAskHistory", "shareAskIntro",
            "shareAskSuggestions", "shareAskForm", "shareAskQuestion", "shareAskCapture",
            "shareAskIncludeFrame", "shareAskSubmit", "shareAskStop", "shareAskClear",
            "shareAskNotice", "shareAskSources", "shareAskTime",
        } <= ids)
        self.assertTrue({"shareAskWebSearchToggle", "shareAskWebSearch"} <= ids)
        form = next(attrs for tag, attrs in markup.tags if attrs.get("id") == "shareAskForm")
        self.assertIn("ask-form", form["class"])
        history = next(attrs for tag, attrs in markup.tags if attrs.get("id") == "shareAskHistory")
        self.assertIn("chat-messages", history["class"])
        self.assertEqual(history["role"], "log")
        self.assertEqual(history["aria-live"], "polite")
        suggestions = [attrs for tag, attrs in markup.tags
                       if tag == "button" and attrs.get("data-question")]
        main = SharingMarkup()
        main.feed((STATIC / "index.html").read_text(encoding="utf-8"))
        self.assertEqual(len(suggestions), 3)
        self.assertEqual([attrs["data-question"] for attrs in suggestions],
                         [attrs["data-question"] for tag, attrs in main.tags
                          if tag == "button" and attrs.get("data-question")])
        self.assertTrue(all(attrs.get("data-question") for attrs in suggestions))
        section = next(attrs for tag, attrs in markup.tags if attrs.get("id") == "shareAsk")
        self.assertIn("hidden", section, "Ask AI stays hidden until the share policy enables it")
        self.assertEqual(section["aria-labelledby"], "shareAskTitle")
        self.assertEqual(section["aria-describedby"], "shareAskQuota")
        script = (STATIC / "share.js").read_text(encoding="utf-8")
        self.assertIn("videos/${encodeURIComponent(selectedVideo)}/ai", script)
        self.assertIn('askPath() + "/stop"', script)
        self.assertIn("window.crypto?.randomUUID?.()", script)
        self.assertIn("request_id: askRequestId", script)
        self.assertIn("snapshot_time_ms:", script)
        self.assertIn("frame_data_url: frame", script)
        self.assertIn("sequence !== askSeq", script)
        self.assertIn("status === 409", script)
        self.assertIn("status === 429 || status === 403", script)
        for token in (
            "requestDelete(", 'method: "DELETE"', "normalizeAskMemory", "applyShareAi",
            "appendAskMessage", "normalizeAskMessages(result.messages)", "chat-message", "chat-answer",
            "chat-usage", "chat-context", "chat-copy-button", "source-list",
            "已登入：個人對話保存在這個分享連結與影片", "其他觀看者與一般分享者看不到",
            "提問文字另存管理紀錄 90 天", "完整管理員可查閱", "清除對話不會刪除管理紀錄",
            "提問文字仍以匿名身分另存管理紀錄 90 天",
        ):
            self.assertIn(token, script)
        self.assertNotIn("localStorage", script.split("askHistory")[0].split("shareAi")[-1])
        manager = (STATIC / "share-manager.js").read_text(encoding="utf-8")
        for token in (
            "allow_ai", "ai_anonymous_limit", "ai_anonymous_used", "ai_revision", "expected_revision",
            "method: \"PUT\"", "留空表示不開放匿名提問",
            "limit.value = share.ai_anonymous_limit == null ? \"\" : String(share.ai_anonymous_limit)",
        ):
            self.assertIn(token, manager)
        self.assertNotIn("ai_anonymous_limit || 10", manager)
        self.assertNotIn("ai_anonymous_limit ?? 10", manager)
        self.assertIn("匿名上限採累計次數，調高不會重設已用量", manager)
        css = (STATIC / "share.css").read_text(encoding="utf-8")
        self.assertIn(".share-ask", css)
        self.assertIn(".share-ask-help", css)
        self.assertIn(".share-ask .chat-usage", css)
        sizes = [float(value) for value in re.findall(r"font-size:([0-9.]+)px", css)]
        self.assertTrue(sizes)
        self.assertGreaterEqual(min(sizes), 13, "分享頁補充說明文字不得小於 13px")
        shared_css = (STATIC / "app.css").read_text(encoding="utf-8")
        for selector in (
            ".assistant-heading", ".ai-badge", ".suggestion-chips", ".chat-messages",
            ".chat-message", ".chat-answer", ".chat-copy-button", ".chat-context",
            ".chat-usage", ".source-list", ".source-link", ".ask-form",
            ".ask-context-controls", ".privacy-note", ".ask-bottom",
        ):
            self.assertIn(selector, shared_css)
        self.assertNotIn(".chat-message.user{", css, "Chat bubbles use the same theme as the owner workspace")
        manager_css = (STATIC / "share-manager.css").read_text(encoding="utf-8")
        self.assertIn(".share-ai-settings", manager_css)
        self.assertIn("font-size: max(0.78rem, 12px)", manager_css)

    def test_ask_ai_settings_use_the_dark_theme_tokens(self):
        # The workspace is always dark; a light panel with the inherited light text was unreadable.
        manager_css = (STATIC / "share-manager.css").read_text(encoding="utf-8")
        block = manager_css[manager_css.index(".share-ai-settings"):]
        self.assertNotRegex(
            block, r"#[0-9a-fA-F]{3,8}\b|\b(?:rgba?|hsla?)\(",
            "Ask AI 設定區塊須使用深色主題 token，不可寫死淺色色碼",
        )
        for token in ("var(--raised)", "var(--line-strong)", "var(--control-line)", "var(--warn-ink)"):
            self.assertIn(token, block)
        # Must out-rank `.share-manager-dialog .share-manager-help`, otherwise the warning colour never applies.
        self.assertIn(".share-manager-dialog .share-ai-status", block)

    def test_safe_rendering_and_responsive_assets(self):
        for name in ("share-manager.js", "share.js"):
            with self.subTest(script=name):
                source = (STATIC / name).read_text(encoding="utf-8")
                self.assertNotRegex(source, r"\b(?:innerHTML|outerHTML|insertAdjacentHTML|sessionStorage)\b")
                if name == "share-manager.js":
                    self.assertNotIn("localStorage", source)
                else:
                    self.assertEqual(set(re.findall(r"localStorage\.(\w+)\((\w+)", source)), {
                        ("getItem", "captionPreferenceKey"), ("setItem", "captionPreferenceKey"),
                        ("removeItem", "captionPreferenceKey"),
                    })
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
                    input=json.dumps({"schema": captions.style_schema()}),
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
                    input=json.dumps({"schema": captions.style_schema()}),
                    env={**os.environ, "VIDORA_SHARING_TEST_TZ": timezone},
                )
                self.assertEqual(result.returncode, 0, f"{result.stdout}\n{result.stderr}")
                self.assertIn("SHARING_FRONTEND_HARNESS_OK", result.stdout)


if __name__ == "__main__":
    unittest.main()
