<script setup lang="ts">
defineProps<{ subject: string; disabled?: boolean; selectId?: string }>();
const rounds = defineModel<number>({ required: true });
</script>

<template>
  <label class="review-rounds">
    <span>{{ subject }} AI 複審</span>
    <select :id="selectId" v-model.number="rounds" :disabled="disabled" data-testid="review-rounds">
      <option :value="0">標準處理 · 0 輪</option>
      <option :value="1">加 1 輪 · 核對原文</option>
      <option :value="2">高品質處理 · 2 輪，核對後潤飾</option>
    </select>
    <small>加做複審會增加 AI 用量與處理時間，長片每輪會分多次請求。</small>
  </label>
</template>

<style scoped>
.review-rounds {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-2);
  margin-block: var(--sp-2);
  font-size: var(--text-sm);
}
.review-rounds small { color: var(--text-2); }
</style>
