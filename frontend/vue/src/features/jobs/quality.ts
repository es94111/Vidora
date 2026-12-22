/** 處理品質的共用狀態：還沒選過就跟著網站設定，選過就照使用者的。 */
import { computed, ref, type WritableComputedRef } from "vue";
import { defaultCorrectionPasses } from "../../core/correction";
import { useSessionStore } from "../../stores/session";

export function useCorrectionPasses(): { passes: WritableComputedRef<number>; resetPasses: () => void } {
  const session = useSessionStore();
  const picked = ref<number | null>(null);
  return {
    // 網站設定可能比畫面晚到，所以預設值即時計算，不在開啟時抄一份。
    passes: computed({
      get: () => picked.value ?? defaultCorrectionPasses(session.capabilities?.correctionPasses),
      set: (value) => { picked.value = value; },
    }),
    resetPasses: () => { picked.value = null; },
  };
}
