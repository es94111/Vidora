<script setup lang="ts">
/**
 * AdminPagination — admin.ts:1572-1613 renderPagination verbatim: page-size
 * choices 25/50/100 and ← 上一頁 / 下一頁 → over the server's limit/offset.
 */
import { computed, type ComputedRef } from "vue";

const props = defineProps<{
  label: string;
  total: number;
  limit: number;
  offset: number;
  itemCount: number;
}>();

const emit = defineEmits<{
  "update:limit": [limit: number];
  "update:offset": [offset: number];
}>();

const page: ComputedRef<number> = computed(() => Math.floor(props.offset / props.limit) + 1);
const pages: ComputedRef<number> = computed(() => Math.max(1, Math.ceil(props.total / props.limit)));
const hasPrevious: ComputedRef<boolean> = computed(() => props.offset > 0);
const hasNext: ComputedRef<boolean> = computed(() => props.offset + props.itemCount < props.total);

function onSize(event: Event): void {
  const target = event.target;
  if (!(target instanceof HTMLSelectElement)) return;
  emit("update:limit", Number(target.value));
}
</script>

<template>
  <div class="pagination">
    <label class="page-size">
      每頁
      <select :aria-label="`${label}每頁筆數`" :value="String(limit)" @change="onSize">
        <option value="25">25 筆</option>
        <option value="50">50 筆</option>
        <option value="100">100 筆</option>
      </select>
    </label>
    <div class="pagination-buttons">
      <button
        type="button"
        class="button secondary small"
        :disabled="!hasPrevious"
        @click="emit('update:offset', Math.max(0, offset - limit))"
      >← 上一頁</button>
      <span>{{ page }} / {{ pages }} 頁</span>
      <button
        type="button"
        class="button secondary small"
        :disabled="!hasNext"
        @click="emit('update:offset', offset + limit)"
      >下一頁 →</button>
    </div>
  </div>
</template>
