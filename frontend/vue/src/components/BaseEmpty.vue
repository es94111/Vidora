<script setup lang="ts">
/**
 * BaseEmpty — empty-list state (計畫 U05).
 * Distinguished from loading and from error: "空資料與首次載入有可理解的狀態".
 */
withDefaults(defineProps<{ title: string; description?: string }>(), { description: "" });
</script>

<template>
  <div class="vidora-empty">
    <p class="vidora-empty-title">{{ title }}</p>
    <p v-if="description" class="vidora-empty-description">{{ description }}</p>
    <slot />
  </div>
</template>

<style>
.vidora-empty {
  padding: 1.25rem 1rem;
  text-align: center;
  color: var(--text-3, #57696e);
}

.vidora-empty-title {
  margin: 0;
  color: var(--text-2, #43565b);
}

.vidora-empty-description {
  margin: 0.4rem 0 0;
}
</style>
