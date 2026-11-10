/**
 * W09 reading panel registration (閱讀).
 *
 * Self-registers through `registerWorkspacePanel`; imported by
 * WorkspaceShell (see captionPanels.ts for why not panelCatalog.ts).
 * Label/title keep the legacy entry copy (index.html:154
 * `閱讀` + title「閱讀摘要與逐字稿」).
 */
import { defineWorkspacePanel, registerWorkspacePanel } from "../workspace/panels";

registerWorkspacePanel(defineWorkspacePanel({
  id: "reading",
  label: "閱讀",
  title: "閱讀摘要與逐字稿",
  icon: "i-book-open",
  placement: "tool",
  order: 70,
  source: { load: "lazy", component: () => import("./ReadingPanel.vue").then((module) => module.default) },
}));
