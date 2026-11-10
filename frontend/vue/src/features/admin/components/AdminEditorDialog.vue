<script setup lang="ts">
/**
 * AdminEditorDialog — the legacy #editorDialog shell (admin.ts:1064-1092
 * closeEditor / showEditor, :2980-3020 saveEditor) as a controlled dialog:
 *
 * - dirty-guard hook: `request-close` is emitted for every close attempt and
 *   the owner decides (BaseDialog contract, G10/X12); Escape never closes
 *   by itself.
 * - sensitive values (password/file fields) are cleared on close via the
 *   `clear-sensitive` emit — the owner resets its own short-lived form state
 *   (M03/M12/X16: values live only in the component, never persisted).
 * - busy state disables every control (save/cancel/close) exactly like
 *   saveEditor, so a double submit cannot fire (M08).
 */
import { useId } from "vue";
import BaseDialog from "../../../components/BaseDialog.vue";

defineProps<{
  open: boolean;
  title: string;
  description: string;
  saveLabel?: string;
  busyLabel?: string;
  busy?: boolean;
  error?: string;
}>();

const emit = defineEmits<{
  save: [];
  "request-close": [];
  "clear-sensitive": [];
}>();

const formId = `admin-editor-${useId()}`;

function requestClose(): void {
  emit("clear-sensitive");
  emit("request-close");
}
</script>

<template>
  <BaseDialog :open="open" :label="title" class="admin-dialog" @request-close="requestClose">
    <form :id="formId" @submit.prevent="emit('save')">
      <p class="dialog-description">{{ description }}</p>
      <div class="form-fields">
        <slot></slot>
      </div>
      <p v-if="error" class="form-error" role="alert">{{ error }}</p>
    </form>
    <template #footer>
      <div class="dialog-footer">
        <span class="form-hint">變更儲存後才會生效</span>
        <button type="button" class="button secondary" :disabled="busy" @click="requestClose">取消</button>
        <button
          type="submit"
          class="button primary"
          :form="formId"
          :disabled="busy"
        >{{ busy ? (busyLabel ?? '正在儲存…') : (saveLabel ?? '儲存變更') }}</button>
      </div>
    </template>
  </BaseDialog>
</template>
