<script setup lang="ts">
import { computed } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import type { ConfirmController } from "../../components/confirmation";

const props = defineProps<{ controller: ConfirmController }>();
const request = computed(() => props.controller.request.value);
</script>

<template>
  <BaseDialog
    :open="request !== null"
    :label="request?.title"
    described-by="workspace-confirm-message"
    panel-class="workspace-confirm-dialog"
    @request-close="controller.settle(false)"
  >
    <p id="workspace-confirm-message" class="workspace-confirm-message">{{ request?.message }}</p>
    <template #footer>
      <div class="workspace-dialog-actions">
        <button type="button" class="outline-button" data-dialog-autofocus @click="controller.settle(false)">取消</button>
        <button
          type="button"
          class="small-primary"
          :class="{ 'workspace-danger-action': request?.destructive }"
          @click="controller.settle(true)"
        >{{ request?.label }}</button>
      </div>
    </template>
  </BaseDialog>
</template>

<style>
.workspace-confirm-dialog {
  width: min(27.5rem, 100%);
}
</style>
