<script setup lang="ts">
/**
 * BaseLoading — first-load / busy state (計畫 U05).
 * A polite status region; the label is plain text (no retention wording ever,
 * per AGENTS.md — guarded by tests/vue/components/viewer-copy.test.ts).
 */
withDefaults(defineProps<{ label?: string }>(), { label: "載入中…" });
</script>

<template>
  <div class="vidora-loading" role="status" aria-live="polite">
    <span class="vidora-loading-mark" aria-hidden="true">…</span>
    <span class="vidora-loading-label">{{ label }}</span>
  </div>
</template>

<style>
.vidora-loading {
  display: flex;
  align-items: center;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  color: var(--text-2, #43565b);
}

.vidora-loading-mark {
  color: var(--accent-ink, #0a6b71);
}
</style>
