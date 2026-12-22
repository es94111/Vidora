<script setup lang="ts">
/** 翻譯、簡介與摘要寫好之後，AI 要再回頭複查幾次。 */
import type { Choice } from "../../core/correction";
import ChoiceField from "./ChoiceField.vue";

defineProps<{ subject: string; disabled?: boolean; selectId?: string }>();
const rounds = defineModel<number>({ required: true });

const CHOICES: readonly Choice[] = [
  { value: 2, label: "核對並潤飾", hint: "先核對原文，再把文字修順。AI 用量與處理時間最多。" },
  { value: 1, label: "只核對", hint: "檢查有沒有譯錯或漏掉的內容。AI 用量居中。" },
  { value: 0, label: "不複查", hint: "直接使用第一次的結果，AI 用量最少。" },
];
</script>

<template>
  <ChoiceField v-model="rounds" :label="`${subject}複查`" :choices="CHOICES" :disabled="disabled" :select-id="selectId" test-id="review-rounds" />
</template>
