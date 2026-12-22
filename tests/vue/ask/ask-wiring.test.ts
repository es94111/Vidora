/**
 * Ask AI wiring — the W10 panel registration (askPanels.ts, W09 self-register
 * pattern) and the WorkspaceShell opener (legacy #askAiToggleButton copy,
 * index.html:157). Mounting the shell also proves the Ask panel switch leaves
 * the fixed player node alone (§5.1: never rebuild the player for a panel).
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import "@/features/ask/askPanels";
import { getWorkspacePanel, listWorkspacePanels } from "@/features/workspace/panels";
import WorkspaceShell from "@/features/workspace/WorkspaceShell.vue";
import { useSessionStore } from "@/stores/session";
import { installMediaStubEnv, type MediaStubEnv } from "../player/helpers";

let pinia: Pinia;
let wrappers: VueWrapper[] = [];
let media: MediaStubEnv;

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  media = installMediaStubEnv();
  const session = useSessionStore(pinia);
  session.info = {
    authenticated: true,
    email: "owner@vidora.test",
    displayName: "Owner",
    authEnabled: true,
    adminRole: false,
  };
});

afterEach(() => {
  for (const wrapper of wrappers) wrapper.unmount();
  wrappers = [];
  media.restore();
  document.body.innerHTML = "";
});

describe("W10 面板接線 — askPanels.ts 自註冊（照 W09 模式）", () => {
  it("registers the Ask AI descriptor with the legacy entry copy", async () => {
    const panel = getWorkspacePanel("ask");
    expect(panel).not.toBeNull();
    expect(panel?.label).toBe("Ask AI");
    expect(panel?.title).toBe("開啟 Ask AI");
    expect(panel?.icon).toBe("i-sparkles");
    expect(panel?.placement).toBe("tool");
    expect(panel?.source.load).toBe("lazy");
    // It joins the same registry as the W09 tool panels.
    expect(listWorkspacePanels().map((item) => item.id)).toContain("ask");
    // The lazy loader resolves the real panel component.
    if (panel && panel.source.load === "lazy") {
      const loaded = await panel.source.component();
      expect(loaded).toBeTruthy();
    }
  });
});

describe("W10 面板接線 — WorkspaceShell 的 Ask AI opener", () => {
  it("opens the Ask panel from its tab without touching the player", async () => {
    const wrapper = mount(WorkspaceShell, {
      props: { loadEngine: () => Promise.resolve() },
      global: { plugins: [pinia], stubs: { teleport: true } },
    });
    wrappers.push(wrapper);
    await flushPromises();

    const video = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    media.configure(video, { currentTime: 42, paused: true });

    const opener = wrapper.get("#askAiToggleButton");
    expect(opener.text()).toContain("Ask AI");
    expect(opener.attributes("role")).toBe("tab");
    expect(opener.attributes("aria-selected")).toBe("false");
    await opener.trigger("click");
    await flushPromises();
    await flushPromises();

    expect(opener.attributes("aria-selected")).toBe("true");
    expect(wrapper.find("[data-testid='ask-panel']").exists()).toBe(true);
    expect(wrapper.text()).toContain("影片學習助理");
    // §5.1/X09: the panel switch never re-creates the player node.
    const after = wrapper.get("video[data-testid='player-video']").element as HTMLVideoElement;
    expect(after).toBe(video);
    expect(media.state(video).currentTime).toBe(42);
  });
});
