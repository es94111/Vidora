/**
 * W10 Ask AI panel registration (Ask AI).
 *
 * Self-registers through `registerWorkspacePanel`; imported by WorkspaceShell
 * (see captionPanels.ts for why not panelCatalog.ts). Label/title keep the
 * legacy entry copy (index.html:157 `Ask AI` + title「開啟 Ask AI」).
 */
import { defineWorkspacePanel, registerWorkspacePanel } from "../workspace/panels";

registerWorkspacePanel(defineWorkspacePanel({
  id: "ask",
  label: "Ask AI",
  title: "開啟 Ask AI",
  icon: "i-sparkles",
  placement: "tool",
  order: 10,
  source: { load: "lazy", component: () => import("./AskPanel.vue").then((module) => module.default) },
}));
