<script setup lang="ts">
/**
 * BaseError — classified failure state with a retry entry (計畫 U05, G22).
 *
 * Cancellation renders *nothing* and raises no alarm: an aborted request is
 * not a service failure. Other causes show their category (429 vs 404 vs 409
 * vs transient vs response-shape …, per 5.3) plus a retry button only when the
 * cause is actually retryable. The retry decision and any draft preservation
 * stay with the parent (X12).
 */
import { computed } from "vue";
import { errorPresentation } from "../api/errors";

const props = defineProps<{ error: unknown }>();
const emit = defineEmits<{ retry: [] }>();

const presentation = computed(() => (props.error === null || props.error === undefined
  ? null
  : errorPresentation(props.error)));
</script>

<template>
  <div
    v-if="presentation && !presentation.quiet"
    class="vidora-error-state"
    role="alert"
  >
    <p class="vidora-error-category">{{ presentation.categoryLabel }}</p>
    <p class="vidora-error-message">{{ presentation.message }}</p>
    <button
      v-if="presentation.retryable"
      type="button"
      class="vidora-error-retry"
      @click="emit('retry')"
    >
      重試
    </button>
  </div>
</template>

<style>
.vidora-error-state {
  padding: 1rem;
  border: 1px solid var(--danger-line, #e39c95);
  border-radius: 8px;
  background: var(--danger-bg, #fdeceb);
  color: var(--danger-text, #8c211a);
}

.vidora-error-category {
  margin: 0;
  font-weight: 600;
}

.vidora-error-message {
  margin: 0.35rem 0 0;
  color: var(--text-2, #43565b);
}

.vidora-error-retry {
  margin-top: 0.6rem;
  padding: 0.3rem 0.8rem;
  border-radius: 6px;
  border: 1px solid var(--control-line, #769095);
  background: var(--surface, #ffffff);
  color: var(--text, #172528);
  cursor: pointer;
}
</style>
