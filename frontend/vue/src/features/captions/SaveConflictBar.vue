<script setup lang="ts">
/**
 * SaveConflictBar — the shared 409 recovery strip (W09, X12/E02/E06/E10).
 *
 * Every editor that saves a base revision shows these three explicit actions
 * on a conflict: 讀取遠端 / 比較 / 重試. Nothing here touches the draft: a 409
 * never clears input and never auto-overwrites (計畫核心規則).
 */
import { computed } from "vue";
import { CONFLICT_ACTION_LABELS, RETRY_ACTION_LABEL, type SaveFailureView } from "./conflict";

const props = withDefaults(defineProps<{
  failure: SaveFailureView;
  /** Editors that can diff base vs remote show the 比較 action (E02). */
  canCompare?: boolean;
}>(), {
  canCompare: true,
});

const emit = defineEmits<{
  reload: [];
  compare: [];
  retry: [];
}>();

const showActions = computed(() => props.failure.kind === "conflict" || props.failure.kind === "transient");
</script>

<template>
  <div class="save-conflict-bar" role="group" aria-label="儲存衝突處理" data-testid="save-conflict-bar">
    <span class="save-conflict-message">{{ failure.message }}</span>
    <template v-if="showActions">
      <button
        v-if="failure.kind === 'conflict'"
        type="button"
        class="text-button"
        data-testid="conflict-reload"
        @click="emit('reload')"
      >{{ CONFLICT_ACTION_LABELS.reload }}</button>
      <button
        v-if="failure.kind === 'conflict' && props.canCompare !== false"
        type="button"
        class="text-button"
        data-testid="conflict-compare"
        @click="emit('compare')"
      >{{ CONFLICT_ACTION_LABELS.compare }}</button>
      <button
        type="button"
        class="text-button"
        data-testid="conflict-retry"
        @click="emit('retry')"
      >{{ failure.kind === "conflict" ? CONFLICT_ACTION_LABELS.retry : RETRY_ACTION_LABEL }}</button>
    </template>
  </div>
</template>
