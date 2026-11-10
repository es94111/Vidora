<script setup lang="ts">
/**
 * BaseToast — success / error / retry notifications (計畫 U05).
 *
 * One polite live region hosts all toasts ("live region 節制使用"): assistive
 * technology hears each message once without per-toast assertive chatter.
 * Cancellation never produces a toast (U05/G22) — callers simply don't show
 * one for cancelled work. Controlled classes + theme tokens only (G17), no
 * static inline styles (§4.7).
 */
import { useToast } from "../composables/useToast";

const toast = useToast();
const { toasts, dismiss } = toast;
</script>

<template>
  <div class="vidora-toast-region" role="status" aria-live="polite" aria-atomic="false">
    <div
      v-for="item in toasts"
      :key="item.id"
      class="vidora-toast"
      :class="`vidora-toast-${item.kind}`"
    >
      <span class="vidora-toast-message">{{ item.message }}</span>
      <button
        type="button"
        class="vidora-toast-dismiss"
        aria-label="關閉通知"
        @click="dismiss(item.id)"
      >
        ×
      </button>
    </div>
  </div>
</template>

<style>
.vidora-toast-region {
  position: fixed;
  right: 1rem;
  bottom: 1rem;
  z-index: 90;
  display: flex;
  flex-direction: column;
  gap: 0.5rem;
  max-width: min(24rem, calc(100vw - 2rem));
}

.vidora-toast {
  display: flex;
  align-items: flex-start;
  gap: 0.5rem;
  padding: 0.6rem 0.75rem;
  border-radius: 8px;
  border: 1px solid var(--line, #d3dcdf);
  background: var(--toast-bg, #ffffff);
  color: var(--text, #172528);
  box-shadow: var(--shadow-pop, 0 2px 10px rgba(23, 37, 40, 0.1));
}

.vidora-toast-success {
  border-color: var(--ok-line, #9ccbb0);
  color: var(--ok-ink, #1d6b44);
}

.vidora-toast-error {
  border-color: var(--danger-line, #e39c95);
  color: var(--danger-text, #8c211a);
}

.vidora-toast-retry {
  border-color: var(--warn-line, #d8bf74);
  color: var(--warn-text, #6a5718);
}

.vidora-toast-message {
  flex: 1;
}

.vidora-toast-dismiss {
  border: none;
  background: none;
  color: inherit;
  cursor: pointer;
  line-height: 1;
  padding: 0.1rem 0.3rem;
}
</style>
