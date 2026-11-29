import { defineComponent, h, type Component } from "vue";
import DialogLoadStatus from "./DialogLoadStatus.vue";
import { loadOnDemand } from "./loadOnDemand";

export function loadDialogOnDemand<C extends Component>(load: () => Promise<{ default: C }>): C {
  let pendingCloseClick: Promise<void> | null = null;

  function holdCloseButton(event: PointerEvent): void {
    if (event.button !== 0 || pendingCloseClick) return;
    pendingCloseClick = new Promise((resolve) => {
      const finish = (): void => {
        window.removeEventListener("pointerup", release, true);
        window.removeEventListener("pointercancel", release, true);
        window.removeEventListener("blur", finish);
        // Let the browser dispatch the click on the original button first.
        setTimeout(() => {
          pendingCloseClick = null;
          resolve();
        }, 0);
      };
      const release = (up: PointerEvent): void => {
        if (up.pointerId === event.pointerId) finish();
      };
      window.addEventListener("pointerup", release, true);
      window.addEventListener("pointercancel", release, true);
      window.addEventListener("blur", finish);
    });
  }

  const LoadingDialog = defineComponent({
    inheritAttrs: false,
    props: { open: Boolean },
    setup: (props, { attrs }) => () => h(DialogLoadStatus, {
      ...attrs,
      open: props.open,
      loading: true,
      onClosePointerdown: holdCloseButton,
    }),
  });

  return loadOnDemand(async () => {
    try {
      return await load();
    } finally {
      await pendingCloseClick;
    }
  }, { loading: LoadingDialog, unavailable: DialogLoadStatus });
}
