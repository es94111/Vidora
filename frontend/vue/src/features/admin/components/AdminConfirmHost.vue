<script setup lang="ts">
/**
 * AdminConfirmHost — the legacy #confirmDialog (static/admin.html:100-105,
 * admin.ts:1031-1046): one pending verdict, destructive variant swaps the
 * proceed button to `button danger`, Escape/取消 resolve false. Controlled
 * via AdminConfirmController so any panel can raise a confirm without
 * owning dialog state.
 */
import { computed, type ComputedRef } from "vue";
import BaseDialog from "../../../components/BaseDialog.vue";
import type { AdminConfirmController, AdminConfirmRequest } from "../ui";

const props = defineProps<{
  controller: AdminConfirmController;
}>();

const request: ComputedRef<AdminConfirmRequest | null> = computed(() => props.controller.request.value);

function settle(accepted: boolean): void {
  props.controller.settle(accepted);
}
</script>

<template>
  <BaseDialog
    :open="request !== null"
    :label="request?.title ?? '確認操作'"
    class="confirm-dialog"
    :close-on-esc="true"
    @request-close="settle(false)"
  >
    <div class="dialog-body">
      <div class="confirm-symbol" aria-hidden="true">!</div>
      <p style="white-space: pre-line">{{ request?.message }}</p>
    </div>
    <template #footer>
      <div class="dialog-footer">
        <button type="button" class="button secondary" @click="settle(false)">取消</button>
        <button
          type="button"
          :class="request?.destructive ? 'button danger' : 'button primary'"
          @click="settle(true)"
        >{{ request?.label ?? '確認' }}</button>
      </div>
    </template>
  </BaseDialog>
</template>
