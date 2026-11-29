import { defineComponent, h, type Component } from "vue";
import DialogLoadStatus from "./DialogLoadStatus.vue";
import { loadOnDemand } from "./loadOnDemand";

const LoadingDialog = defineComponent({
  inheritAttrs: false,
  props: { open: Boolean },
  setup: (props, { attrs }) => () => h(DialogLoadStatus, { ...attrs, open: props.open, loading: true }),
});

export function loadDialogOnDemand<C extends Component>(load: () => Promise<{ default: C }>): C {
  return loadOnDemand(load, { loading: LoadingDialog, unavailable: DialogLoadStatus });
}
