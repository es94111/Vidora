import { computed, defineAsyncComponent, defineComponent, h, type Component } from "vue";

const PanelUnavailable = defineComponent({
  inheritAttrs: false,
  props: { visible: { type: Boolean, default: true } },
  setup: (props) => () => h("p", { role: "alert", hidden: !props.visible }, "功能載入失敗，請重新整理頁面後再試。"),
});

export function loadOnDemand<C extends Component>(
  load: () => Promise<{ default: C }>,
  unavailable: Component = PanelUnavailable,
): C {
  return defineAsyncComponent<C>({
    suspensible: false,
    // Resolve to the local view on an import failure. Vue forwards the panel's
    // attributes and listeners to it, and the page-level error handler never
    // replaces a live workspace because an optional chunk is unavailable.
    loader: () => load().catch(() => unavailable as C),
  });
}

/** Mount once on first use and preserve the component's normal close lifecycle. */
export function mountOnFirstUse(active: () => boolean) {
  return computed<boolean>((mounted) => mounted === true || active());
}
