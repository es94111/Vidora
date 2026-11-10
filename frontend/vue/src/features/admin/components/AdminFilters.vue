<script setup lang="ts">
/**
 * AdminFilters — the legacy filter bar (admin.ts:1474-1542) as a controlled
 * form: values are local until 套用篩選 so half-typed input is never sent,
 * and the date-range validations keep their exact legacy copy (UTC date
 * semantics, 1.4.4).
 */
import { ref, type Ref } from "vue";
import { validateFilterRange, type AdminFilterSpec } from "../sections";

const props = defineProps<{
  section: string;
  specs: AdminFilterSpec[];
  values: Record<string, string>;
  label: string;
}>();

const emit = defineEmits<{
  apply: [values: Record<string, string>];
  reset: [];
}>();

const controls: Ref<Record<string, string>> = ref({ ...props.values });
const error: Ref<string> = ref("");

function submit(): void {
  const values: Record<string, string> = {};
  for (const spec of props.specs) values[spec.key] = String(controls.value[spec.key] ?? "").trim();
  const problem = validateFilterRange(props.section, values);
  if (problem) {
    error.value = problem;
    return;
  }
  error.value = "";
  emit("apply", values);
}

function reset(): void {
  controls.value = {};
  error.value = "";
  emit("reset");
}
</script>

<template>
  <form class="filter-bar" :aria-label="`${label}篩選`" @submit.prevent="submit">
    <label
      v-for="spec in specs"
      :key="spec.key"
      class="filter-field"
      :class="{ search: spec.type === 'search' }"
    >
      {{ spec.label }}
      <select v-if="spec.choices" v-model="controls[spec.key]" :name="spec.key">
        <option v-for="[value, text] in spec.choices" :key="value" :value="value">{{ text }}</option>
      </select>
      <input
        v-else
        v-model="controls[spec.key]"
        :name="spec.key"
        :type="spec.type ?? 'text'"
        :placeholder="spec.placeholder ?? ''"
        maxlength="200"
      >
    </label>
    <div class="filter-actions">
      <button type="submit" class="button secondary">套用篩選</button>
      <button type="button" class="button text" @click="reset">重設</button>
    </div>
    <p v-if="error" class="filter-validation" role="alert">{{ error }}</p>
  </form>
</template>
