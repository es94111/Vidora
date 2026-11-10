<script setup lang="ts">
/**
 * AdminDetailHost — the legacy #detailDialog (admin.ts:2107-2113
 * showRecord / fieldDetails): a read-only record view with a `dl` field
 * list, an optional rich body component (watch-events timeline / job logs /
 * user shares) and a close button. Values already carry their masking;
 * null renders as "—" (fieldDetails, admin.ts:2100-2105).
 */
import { computed, type ComputedRef } from "vue";
import BaseDialog from "../../../components/BaseDialog.vue";
import { timeHeading, type AdminClock } from "../format";
import type { AdminDetailRequest } from "../ui";

const props = defineProps<{
  request: AdminDetailRequest | null;
  clock: AdminClock;
}>();

const emit = defineEmits<{
  close: [];
}>();

const shown: ComputedRef<AdminDetailRequest | null> = computed(() => props.request);

function heading(label: string): string {
  return timeHeading(label, props.clock);
}

function display(value: string | null): string {
  return value === null || value === "" ? "—" : value;
}
</script>

<template>
  <BaseDialog
    :open="shown !== null"
    :label="shown?.title ?? '紀錄詳情'"
    class="detail-dialog"
    @request-close="emit('close')"
  >
    <div class="dialog-body">
      <dl class="detail-fields">
        <div v-for="field in shown?.fields ?? []" :key="field.label" :class="{ wide: field.wide }">
          <dt>{{ heading(field.label) }}</dt>
          <dd>{{ display(field.value) }}</dd>
        </div>
      </dl>
      <component :is="shown?.body" v-if="shown?.body" v-bind="shown.bodyProps ?? {}" />
    </div>
    <template #footer>
      <div class="dialog-footer">
        <button type="button" class="button secondary" @click="emit('close')">關閉</button>
      </div>
    </template>
  </BaseDialog>
</template>
