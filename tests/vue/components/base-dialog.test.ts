import { afterEach, describe, expect, it } from "vitest";
import { defineComponent, h, nextTick, ref } from "vue";
import { flushPromises, mount } from "@vue/test-utils";
import BaseDialog from "@/components/BaseDialog.vue";
import { loadDialogOnDemand } from "@/components/loadDialogOnDemand";
import { mountOnFirstUse } from "@/components/loadOnDemand";

// 計畫 U04/G19: focus enters the dialog, Tab/Shift+Tab cycle inside it, Esc
// requests close (the parent decides — dirty guard), focus returns to the
// opener, the background is inert, and the teleport target is configurable
// for fullscreen containers.

function dialogSlots() {
  return {
    default: () => [h("button", { class: "slot-a" }, "A"), h("button", { class: "slot-b" }, "B")],
    footer: () => [h("button", { class: "slot-save" }, "儲存")],
  };
}

function focusables(): HTMLElement[] {
  const root = document.querySelector(".vidora-dialog-backdrop");
  const selector = [
    "a[href]",
    "button:not([disabled])",
    "input:not([disabled])",
    "select:not([disabled])",
    "textarea:not([disabled])",
    '[tabindex]:not([tabindex="-1"])',
  ].join(", ");
  return root ? Array.from(root.querySelectorAll<HTMLElement>(selector)) : [];
}

function pressKey(target: EventTarget, key: string, shiftKey = false): void {
  target.dispatchEvent(new KeyboardEvent("keydown", { key, shiftKey, bubbles: true, cancelable: true }));
}

let mounted: ReturnType<typeof mount> | null = null;

afterEach(() => {
  mounted?.unmount();
  mounted = null;
  document.body.innerHTML = "";
});

describe("components/BaseDialog focus management (U04)", () => {
  it("cancels a dialog during its first download and restores focus to the opener", async () => {
    const ToolDialog = defineComponent({
      props: { open: Boolean },
      emits: ["request-close"],
      setup: (props, { emit }) => () => h(BaseDialog, {
        open: props.open,
        label: "影片工具",
        onRequestClose: () => emit("request-close"),
      }),
    });
    let finishLoad!: (module: { default: typeof ToolDialog }) => void;
    const chunk = new Promise<{ default: typeof ToolDialog }>((resolve) => { finishLoad = resolve; });
    const DeferredDialog = loadDialogOnDemand(() => chunk);
    const host = defineComponent({
      setup() {
        const open = ref(false);
        const used = mountOnFirstUse(() => open.value);
        return () => h("main", [
          h("button", { onClick: () => { open.value = true; } }, "開啟工具"),
          used.value ? h(DeferredDialog, { open: open.value, onRequestClose: () => { open.value = false; } }) : null,
        ]);
      },
    });
    mounted = mount(host, { attachTo: document.body });
    const opener = mounted.get("button");
    opener.element.focus();
    await opener.trigger("click");
    await nextTick();
    expect(document.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("功能載入中");
    pressKey(document.activeElement ?? document.body, "Escape");
    await nextTick();
    expect(document.activeElement).toBe(opener.element);

    const module = { default: ToolDialog, [Symbol.toStringTag]: "Module" };
    finishLoad(module);
    await flushPromises();
    expect(document.querySelector('[role="dialog"]')).toBeNull();

    await opener.trigger("click");
    await nextTick();
    expect(document.querySelector('[role="dialog"]')?.getAttribute("aria-label")).toBe("影片工具");
  });

  it("moves focus inside on open and restores the opener on close", async () => {
    const opener = document.createElement("button");
    opener.id = "opener";
    document.body.append(opener);
    opener.focus();

    mounted = mount(BaseDialog, {
      props: { open: false, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await mounted.setProps({ open: true });
    await nextTick();

    const dialog = document.querySelector(".vidora-dialog-backdrop");
    expect(dialog).not.toBeNull();
    expect(dialog?.contains(document.activeElement)).toBe(true); // G12: focus after nextTick

    await mounted.setProps({ open: false });
    await nextTick();
    expect(document.activeElement).toBe(opener); // opener restored (G19)
  });

  it("cycles Tab forward and Shift+Tab backward inside the dialog", async () => {
    mounted = mount(BaseDialog, {
      props: { open: false, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await mounted.setProps({ open: true });
    await nextTick();

    const items = focusables();
    expect(items.length).toBeGreaterThanOrEqual(3);
    const first = items[0];
    const last = items[items.length - 1];

    last.focus();
    pressKey(last, "Tab");
    expect(document.activeElement).toBe(first); // wraps to the first

    first.focus();
    pressKey(first, "Tab", true);
    expect(document.activeElement).toBe(last); // Shift+Tab wraps to the last
  });

  it("cycles to a closed disclosure summary past hidden and disabled controls", async () => {
    mounted = mount(BaseDialog, {
      props: { open: true, label: "測試對話框" },
      slots: {
        default: () => [
          h("details", [h("summary", "觀看設定"), h("button", "收合中的按鈕")]),
          h("div", { hidden: true }, [h("button", "隱藏畫面中的按鈕")]),
          h("fieldset", { disabled: true }, [h("input")]),
        ],
      },
    });
    await nextTick();

    const close = document.querySelector<HTMLButtonElement>(".vidora-dialog-close")!;
    const summary = document.querySelector<HTMLElement>(".vidora-dialog summary")!;
    close.focus();
    pressKey(close, "Tab", true);
    expect(document.activeElement).toBe(summary);
    pressKey(summary, "Tab");
    expect(document.activeElement).toBe(close);
  });

  it("esc emits request-close but never closes itself (dirty-guard hook, G10/X12)", async () => {
    mounted = mount(BaseDialog, {
      props: { open: false, label: "草稿編輯" },
      slots: dialogSlots(),
    });
    await mounted.setProps({ open: true });
    await nextTick();

    pressKey(document.activeElement ?? document.body, "Escape");
    expect(mounted.emitted("request-close")).toEqual([["esc"]]);
    // The parent decides: the dialog stays mounted until `open` flips.
    expect(document.querySelector(".vidora-dialog")).not.toBeNull();

    const close = document.querySelector<HTMLButtonElement>(".vidora-dialog-close");
    close?.click();
    expect(mounted.emitted("request-close")).toEqual([["esc"], ["button"]]);
    expect(document.querySelector(".vidora-dialog")).not.toBeNull();
  });

  it("backdrop clicks request close while inner clicks do not", async () => {
    mounted = mount(BaseDialog, {
      props: { open: false, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await mounted.setProps({ open: true });
    await nextTick();

    const backdrop = document.querySelector<HTMLElement>(".vidora-dialog-backdrop");
    const section = document.querySelector<HTMLElement>(".vidora-dialog");
    section?.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
    expect(mounted.emitted("request-close")).toBeUndefined();
    backdrop?.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
    expect(mounted.emitted("request-close")).toEqual([["backdrop"]]);
  });
});

describe("components/BaseDialog background isolation and teleport (G19)", () => {
  it("mutes the background while open and restores it after", async () => {
    const sibling = document.createElement("div");
    sibling.id = "sibling";
    document.body.append(sibling);

    mounted = mount(BaseDialog, {
      props: { open: false, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await mounted.setProps({ open: true });
    await nextTick();
    expect(sibling.getAttribute("aria-hidden")).toBe("true");
    expect(sibling.hasAttribute("inert")).toBe(true);

    await mounted.setProps({ open: false });
    await nextTick();
    expect(sibling.hasAttribute("aria-hidden")).toBe(false);
    expect(sibling.hasAttribute("inert")).toBe(false);
  });

  it("teleports into a configured fullscreen container without muting it", async () => {
    const stage = document.createElement("div");
    stage.id = "stage";
    const sibling = document.createElement("div");
    document.body.append(stage, sibling);

    mounted = mount(BaseDialog, {
      props: { open: true, label: "全螢幕對話框", to: "#stage" },
      slots: dialogSlots(),
    });
    await nextTick();
    const backdrop = document.querySelector(".vidora-dialog-backdrop");
    expect(stage.contains(backdrop)).toBe(true); // G19: visible in the fullscreen container
    expect(stage.hasAttribute("inert")).toBe(false);
    expect(sibling.getAttribute("aria-hidden")).toBe("true");
  });
});

describe("components/BaseDialog background isolation (G19)", () => {
  it("mutes sibling branches along a nested teleport chain", async () => {
    const app = document.createElement("div");
    app.id = "app";
    const stage = document.createElement("div");
    stage.id = "stage";
    const sidebar = document.createElement("aside");
    sidebar.id = "sidebar";
    const footer = document.createElement("footer");
    footer.id = "page-footer";
    document.body.append(app, footer);
    app.append(stage, sidebar);

    mounted = mount(BaseDialog, {
      props: { open: true, label: "全螢幕對話框", to: "#stage" },
      slots: dialogSlots(),
    });
    await nextTick();

    // Sibling branches *inside* body must be muted, not just body's children.
    for (const element of [sidebar, footer]) {
      expect(element.getAttribute("aria-hidden")).toBe("true");
      expect(element.hasAttribute("inert")).toBe(true);
    }
    // The dialog's own chain stays interactive.
    expect(app.hasAttribute("inert")).toBe(false);
    expect(stage.hasAttribute("inert")).toBe(false);
    expect(document.querySelector(".vidora-dialog-backdrop")).not.toBeNull();

    await mounted.setProps({ open: false });
    await nextTick();
    expect(sidebar.hasAttribute("inert")).toBe(false);
    expect(footer.getAttribute("aria-hidden")).toBeNull();
  });

  it("restores the page when unmounted while open (G15)", async () => {
    const page = document.createElement("div");
    page.id = "page-content";
    document.body.append(page);
    const opener = document.createElement("button");
    document.body.append(opener);
    opener.focus();

    mounted = mount(BaseDialog, {
      props: { open: true, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await nextTick();
    expect(page.hasAttribute("inert")).toBe(true);

    mounted.unmount();
    mounted = null;
    expect(page.hasAttribute("inert")).toBe(false);
    expect(page.getAttribute("aria-hidden")).toBeNull();
    expect(document.activeElement).toBe(opener); // opener restored even on teardown
  });

  it("emits closed only after a real close, never on mount", async () => {
    mounted = mount(BaseDialog, {
      props: { open: false, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await nextTick();
    expect(mounted.emitted("closed")).toBeUndefined();
    await mounted.setProps({ open: true });
    await nextTick();
    await mounted.setProps({ open: false });
    await nextTick();
    expect(mounted.emitted("closed")).toHaveLength(1);
  });
});

describe("components/BaseDialog stacked dialogs (G19)", () => {
  it("restores the page whatever the close order", async () => {
    const page = document.createElement("div");
    page.id = "page-content";
    document.body.append(page);

    const first = mount(BaseDialog, {
      props: { open: true, label: "A" },
      slots: dialogSlots(),
    });
    const second = mount(BaseDialog, {
      props: { open: true, label: "B" },
      slots: dialogSlots(),
    });
    await nextTick();
    expect(page.getAttribute("aria-hidden")).toBe("true");
    expect(page.hasAttribute("inert")).toBe(true);

    // Close the first-opened dialog first (FIFO): the second dialog still
    // needs the page muted, and the recorded state must not be re-applied
    // when the last dialog closes.
    await first.setProps({ open: false });
    await nextTick();
    expect(page.getAttribute("aria-hidden")).toBe("true");

    await second.setProps({ open: false });
    await nextTick();
    expect(page.getAttribute("aria-hidden")).toBeNull();
    expect(page.hasAttribute("inert")).toBe(false);

    first.unmount();
    second.unmount();
  });

  it("keeps an originally-inert node inert after close", async () => {
    const page = document.createElement("div");
    page.id = "page-content";
    page.setAttribute("inert", "");
    document.body.append(page);

    mounted = mount(BaseDialog, {
      props: { open: true, label: "測試對話框" },
      slots: dialogSlots(),
    });
    await nextTick();
    await mounted.setProps({ open: false });
    await nextTick();
    expect(page.hasAttribute("inert")).toBe(true); // symmetric restore
    expect(page.getAttribute("aria-hidden")).toBeNull();
  });
});
