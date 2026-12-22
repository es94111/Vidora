<script setup lang="ts" generic="T extends string | number">
/** 一個處理設定的選單，下方用一句話說明目前選項會做什麼。 */
import { computed, useId } from "vue";
import type { Choice } from "../../core/correction";

const props = defineProps<{
  label: string;
  choices: readonly Choice<T>[];
  disabled?: boolean;
  selectId?: string;
  testId?: string;
}>();
const value = defineModel<T>({ required: true });
defineSlots<{ default?: () => unknown }>();

const generatedId = useId();
const id = computed(() => props.selectId || generatedId);
const hint = computed(() => props.choices.find((choice) => choice.value === value.value)?.hint ?? "");
</script>

<template>
  <div class="choice-field">
    <label :for="id">{{ label }}</label>
    <select :id="id" v-model="value" :disabled="disabled" :aria-describedby="`${id}-hint`" :data-testid="testId">
      <option v-for="choice in choices" :key="choice.value" :value="choice.value">{{ choice.label }}</option>
    </select>
    <p :id="`${id}-hint`">{{ hint }}</p>
    <slot />
  </div>
</template>

<style scoped>
.choice-field {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(144px, auto);
  align-items: center;
  gap: var(--sp-1) var(--sp-3);
}

.choice-field > label {
  color: var(--text);
  font-size: var(--fs-14);
  font-weight: 600;
}

.choice-field > select {
  width: 100%;
}

.choice-field > p {
  grid-column: 1 / -1;
  margin: 0;
  color: var(--text-2);
  font-size: var(--fs-13);
  line-height: 1.6;
}
</style>
