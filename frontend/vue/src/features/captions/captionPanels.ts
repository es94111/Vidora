/**
 * W09 captions panel registrations (字幕編輯 / 字幕樣式 / 智慧換行 / 詞庫).
 *
 * Each panel self-registers through `registerWorkspacePanel` and this module
 * is the single registration entry imported by WorkspaceShell. (It is NOT
 * imported from panelCatalog.ts: the frozen panels.test.ts contract pins the
 * catalog to the W07 set, so the W09 registrations ride the shell's module
 * graph instead — same registry, same descriptor contract.)
 *
 * Labels/titles keep the legacy entry copy: 字幕編輯 (index.html:164),
 * 字幕樣式 (index.html:284), 智慧換行 (index.html:169), 詞庫與語言
 * (index.html:115-116 翻譯術語/校正詞庫 tiles combined).
 */
import { defineWorkspacePanel, registerWorkspacePanel } from "../workspace/panels";

registerWorkspacePanel(defineWorkspacePanel({
  id: "subtitles",
  label: "字幕編輯",
  title: "字幕編輯",
  icon: "i-book-open",
  placement: "tool",
  order: 20,
  wide: true,
  source: { load: "lazy", component: () => import("./SubtitleEditor.vue").then((module) => module.default) },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "caption-settings",
  label: "字幕樣式",
  title: "字幕樣式",
  icon: "i-sliders",
  placement: "tool",
  order: 30,
  source: { load: "lazy", component: () => import("./CaptionSettings.vue").then((module) => module.default) },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "subtitle-layout",
  label: "智慧換行",
  title: "智慧換行與斷行",
  icon: "i-sliders",
  placement: "tool",
  order: 40,
  source: { load: "lazy", component: () => import("./LayoutPreview.vue").then((module) => module.default) },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "glossary",
  label: "詞庫",
  title: "詞庫與語言",
  icon: "i-languages",
  placement: "tool",
  order: 50,
  source: { load: "lazy", component: () => import("./GlossaryPanel.vue").then((module) => module.default) },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "personal-dictionaries",
  label: "個人辭典",
  title: "個人 STT 與 AI 校正辭典",
  icon: "i-languages",
  placement: "tool",
  order: 55,
  wide: true,
  source: { load: "lazy", component: () => import("./PersonalDictionariesPanel.vue").then((module) => module.default) },
}));
