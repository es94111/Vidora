<script setup lang="ts">
/** 影片裡說的語言。平常自動偵測就好，判斷錯了才需要指定。 */
import { computed, ref } from "vue";
import type { LanguageCatalogueInfo } from "../../api/types";
import UiIcon from "../../components/UiIcon.vue";
import { useToast } from "../../composables/useToast";
import type { Choice } from "../../core/correction";
import ChoiceField from "../jobs/ChoiceField.vue";
import { languageCatalogue, languageLabel, languageOptionLabel, type LanguageMode } from "./language";

const props = defineProps<{
  catalogue: LanguageCatalogueInfo | null;
  maxCandidates: number;
  disabled?: boolean;
}>();
const mode = defineModel<LanguageMode>("mode", { required: true });
const ids = defineModel<readonly string[]>("ids", { required: true });

const MODES: readonly Choice<LanguageMode>[] = [
  { value: "auto", label: "自動偵測", hint: "多數影片選這個就可以。" },
  { value: "fixed", label: "指定一種語言", hint: "開頭是音樂、沉默或夾雜外語，常被判斷錯時使用。" },
  { value: "candidates", label: "從幾種語言判斷", hint: "仍會自動偵測，再確認結果是清單裡的其中一種。" },
];

const toast = useToast();
const options = computed(() => languageCatalogue(props.catalogue));
const picked = ref("");
const primary = computed(() =>
  (mode.value === "fixed" ? ids.value[0] : "") || picked.value || options.value[0]?.id || "");

function chooseMode(next: LanguageMode): void {
  if (next === "fixed") ids.value = [primary.value];
  else if (next === "auto") ids.value = [];
  mode.value = next;
}

function chooseLanguage(event: Event): void {
  if (!(event.target instanceof HTMLSelectElement)) return;
  picked.value = event.target.value;
  if (mode.value === "fixed") ids.value = [picked.value];
}

function addCandidate(): void {
  const chosen = primary.value;
  if (props.disabled || !chosen) return;
  if (ids.value.includes(chosen)) {
    toast.show("error", `${languageLabel(props.catalogue, chosen)}已在清單中`);
  } else if (ids.value.length >= props.maxCandidates) {
    toast.show("error", `最多可以列出 ${props.maxCandidates} 種語言`);
  } else {
    ids.value = [...ids.value, chosen];
  }
}
</script>

<template>
  <ChoiceField
    :model-value="mode"
    label="影片語言"
    :choices="MODES"
    :disabled="disabled"
    select-id="importLanguageMode"
    @update:model-value="chooseMode"
  >
    <div v-if="mode !== 'auto'" class="language-pick">
      <ul v-if="mode === 'candidates' && ids.length" id="importLanguageCandidateList" class="tag-chips" aria-label="可能的語言">
        <li v-for="id in ids" :key="id" class="tag-chip">
          <span>{{ languageLabel(catalogue, id) }}</span>
          <button
            type="button"
            class="tag-remove"
            :disabled="disabled"
            :aria-label="`移除 ${languageLabel(catalogue, id)}`"
            @click="ids = ids.filter((item) => item !== id)"
          ><UiIcon name="x" /></button>
        </li>
      </ul>
      <div class="language-pick-row">
        <select
          id="transcriptionLanguageSelect"
          :aria-label="mode === 'fixed' ? '影片裡說的語言' : '要加入清單的語言'"
          :value="primary"
          :disabled="disabled"
          @change="chooseLanguage"
        >
          <option v-for="entry in options" :key="entry.id" :value="entry.id">{{ languageOptionLabel(entry) }}</option>
        </select>
        <button
          v-if="mode === 'candidates'"
          id="addImportLanguageCandidateButton"
          type="button"
          class="outline-button"
          :disabled="disabled"
          @click="addCandidate"
        >加入</button>
      </div>
    </div>
  </ChoiceField>
</template>

<style scoped>
.language-pick {
  display: grid;
  grid-column: 1 / -1;
  gap: var(--sp-2);
  margin-top: var(--sp-1);
}

.language-pick .tag-chips {
  margin: 0;
  padding: 0;
  list-style: none;
}

.language-pick-row {
  display: flex;
  gap: var(--sp-2);
}

.language-pick-row select {
  flex: 1;
  min-width: 0;
}

.language-pick-row button {
  flex: none;
}
</style>
