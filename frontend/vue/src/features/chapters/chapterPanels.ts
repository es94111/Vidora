/**
 * W09 chapters panel registration (小節).
 *
 * Self-registers through `registerWorkspacePanel`; imported by
 * WorkspaceShell (see captionPanels.ts for why not panelCatalog.ts).
 * Label/title keep the legacy entry copy (index.html:155 `小節`).
 */
import { defineWorkspacePanel, registerWorkspacePanel } from "../workspace/panels";

registerWorkspacePanel(defineWorkspacePanel({
  id: "chapters",
  label: "小節",
  title: "小節",
  icon: "i-book-open",
  placement: "tool",
  order: 60,
  source: { load: "lazy", component: () => import("./ChaptersPanel.vue").then((module) => module.default) },
}));
