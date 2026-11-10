/**
 * Fake panel module (W07 extension proof). Importing THIS file is the only
 * step needed to add a workspace panel: no existing feature file, shell or
 * catalog entry is touched. The registry accepts it exactly like a future
 * W08 upload/subtitle/AskAI panel module would.
 */
import { defineComponent, h } from "vue";
import { defineWorkspacePanel, registerWorkspacePanel } from "@/features/workspace/panels";

export const fakePanelRenders = defineComponent({
  name: "FakePanel",
  setup() {
    return () => h("div", { class: "fake-panel-content", "data-testid": "fake-panel" }, "假面板內容");
  },
});

export const unregisterFakePanel = registerWorkspacePanel(defineWorkspacePanel({
  id: "fake-tool",
  label: "假工具",
  title: "假工具面板",
  icon: "i-activity",
  placement: "tool",
  order: 99,
  source: { load: "lazy", component: () => Promise.resolve(fakePanelRenders) },
}));
