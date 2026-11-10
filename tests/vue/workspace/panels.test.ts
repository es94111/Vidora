import { describe, expect, it } from "vitest";
import { h } from "vue";
import {
  defineWorkspacePanel,
  getWorkspacePanel,
  listWorkspacePanels,
  registerWorkspacePanel,
  resolveWorkspacePanelComponent,
  useWorkspacePanels,
} from "@/features/workspace/panels";
// The built-in registration entry (one import = the whole W07 catalog).
import "@/features/workspace/panelCatalog";
// The extension proof: this single import registers a brand-new panel
// without modifying any existing workspace/library file.
import { fakePanelRenders, unregisterFakePanel } from "./fixtures/fakePanel";

// W07 panel registry (計畫 P5-1): descriptors carry id / icon-label /
// component type / load method; the shell renders whatever is registered.

describe("features/workspace/panels — descriptor registry", () => {
  it("registers the three W07 panels with id, icon/label, component and load method", () => {
    const panels = listWorkspacePanels();
    // Sorted by (order, id): the three built-ins share order 10 (W07).
    const ids = panels.map((panel) => panel.id);
    expect(ids).toEqual(["jobs", "library", "player", "fake-tool"]);

    const library = getWorkspacePanel("library");
    expect(library?.label).toBe("影片庫");
    expect(library?.placement).toBe("sidebar");
    expect(library?.source.load).toBe("eager");

    const player = getWorkspacePanel("player");
    expect(player?.placement).toBe("stage");
    expect(player?.icon).toBe("i-play");
    expect(player?.source.load).toBe("eager");

    const jobs = getWorkspacePanel("jobs");
    expect(jobs?.label).toBe("處理工作");
    expect(jobs?.title).toBe("處理工作");
    expect(jobs?.placement).toBe("tool");
    expect(jobs?.source.load).toBe("lazy");
  });

  it("adds a new panel from its own file without touching existing files", () => {
    // fixtures/fakePanel.ts self-registered on import — that is the whole
    // extension surface future batches need.
    expect(getWorkspacePanel("fake-tool")?.label).toBe("假工具");
    unregisterFakePanel();
    expect(getWorkspacePanel("fake-tool")).toBeNull();
  });

  it("replaces same-id registrations in place (no duplicate panels, G13)", () => {
    const first = defineWorkspacePanel({
      id: "dup", label: "A", title: "A", icon: "i-menu", placement: "tool", order: 50,
      source: { load: "eager", component: { render: () => h("i") } },
    });
    const second = defineWorkspacePanel({
      id: "dup", label: "B", title: "B", icon: "i-menu", placement: "tool", order: 50,
      source: { load: "eager", component: { render: () => h("i") } },
    });
    const offFirst = registerWorkspacePanel(first);
    const offSecond = registerWorkspacePanel(second);
    expect(listWorkspacePanels().filter((panel) => panel.id === "dup")).toHaveLength(1);
    expect(getWorkspacePanel("dup")?.label).toBe("B");
    offFirst(); // stale unregister must not remove the newer registration
    expect(getWorkspacePanel("dup")?.label).toBe("B");
    offSecond();
    expect(getWorkspacePanel("dup")).toBeNull();
  });

  it("keeps a stable resolved component identity for the stage (X09)", () => {
    const player = getWorkspacePanel("player");
    expect(player).not.toBeNull();
    if (!player) return;
    const first = resolveWorkspacePanelComponent(player);
    const second = resolveWorkspacePanelComponent(player);
    expect(second).toBe(first);
  });

  it("resolves lazy panels through the async loader", async () => {
    const fake = defineWorkspacePanel({
      id: "lazy-fake", label: "L", title: "L", icon: "i-menu", placement: "tool", order: 60,
      source: { load: "lazy", component: () => Promise.resolve(fakePanelRenders) },
    });
    const off = registerWorkspacePanel(fake);
    const resolved = resolveWorkspacePanelComponent(fake);
    expect(resolved).not.toBe(fakePanelRenders); // async wrapper, loaded on use
    off();
  });

  it("exposes a reactive panel view for shells (runtime registrations)", () => {
    const panels = useWorkspacePanels();
    const before = panels.value.length;
    const off = registerWorkspacePanel(defineWorkspacePanel({
      id: "reactive-fake", label: "R", title: "R", icon: "i-menu", placement: "tool", order: 70,
      source: { load: "eager", component: { render: () => h("i") } },
    }));
    expect(panels.value).toHaveLength(before + 1);
    off();
    expect(panels.value).toHaveLength(before);
  });
});
