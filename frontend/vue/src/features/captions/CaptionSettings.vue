<script setup lang="ts">
/**
 * CaptionSettings — 字幕樣式面板（W09, C01/C02/C03/C07, X19/X21）.
 *
 * The bilingual form is driven completely by the *server* style schema
 * (`/api/config → caption_style`): groups, labels, kinds, ranges, max
 * lengths, choice lists and defaults all arrive with the schema and every
 * value is clamped by the classic engine's `normaliseValues` — this component
 * hard-codes no style limit (計畫 5.1「不另造一份伺服器樣式限制」, X19).
 *
 * The player caption bar owns the mode and VTT/ASS presentation controls.
 * This panel owns style edits and reset:
 * - 「重設為預設樣式」 writes *schema defaults only* (caption text and the
 *   mode/format/glossary keys are untouched — app.ts:3356-3361, C07).
 * - style edits save with the legacy 350 ms debounce (app.ts:3363-3381).
 *
 * The form is the local draft (G10): inputs are never re-synced under the
 * user's fingers; they re-sync on video change and after an explicit reset.
 */
import { computed, onMounted, ref, watch } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { settingsForEngine, type VideoSettingsInfo } from "../../api/types";
import type { CaptionsStyleField, CaptionsStyleSchema, CaptionsValues } from "../../adapters/classicEngines";
import { captionsApi, loadCaptionsApi } from "./captionsApi";
import {
  formStateFromValues,
  normaliseForm,
  styleGroups,
  styleReadout,
  type StyleFormState,
  type StyleGroupView,
} from "./captionSettings";

const captions = useCaptionsStore();
const toast = useToast();

const schema = ref<CaptionsStyleSchema | null>(null);
const groups = computed<StyleGroupView[]>(() => (schema.value ? styleGroups(schema.value) : []));
const form = ref<StyleFormState>({});
const ready = ref(false);

function syncFormFrom(settings: VideoSettingsInfo): void {
  const current = schema.value;
  if (!current) return;
  form.value = formStateFromValues(
    current.fields,
    normaliseForm(captionsApi(), current, flatFormInput(settings)),
  );
}

/** Engine settings view of the stored values (snake_case keys). */
function flatFormInput(settings: VideoSettingsInfo): StyleFormState {
  const flat = settingsForEngine(settings);
  const state: StyleFormState = {};
  for (const [key, value] of Object.entries(flat)) {
    if (value === undefined || value === null) continue;
    state[key] = typeof value === "boolean" ? value : String(value);
  }
  return state;
}

function readout(field: CaptionsStyleField): string {
  const current = schema.value;
  if (!current) return "";
  const values = normaliseForm(captionsApi(), current, form.value);
  return styleReadout(field, values[field.key] ?? field.default);
}

function onFieldInput(): void {
  const current = schema.value;
  if (!current) return;
  const values: CaptionsValues = normaliseForm(captionsApi(), current, form.value);
  captions.applyStyleValues(values);
}

async function resetStyle(): Promise<void> {
  try {
    await captions.resetCaptionStyle();
    syncFormFrom(captions.settings);
  } catch (cause) {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  }
}

onMounted(async () => {
  try {
    await captions.ensureStyleSchema();
    await loadCaptionsApi();
    const source = captions.styleSchemaSource;
    schema.value = captionsApi().styleSchema(source ?? undefined);
    syncFormFrom(captions.settings);
    ready.value = true;
  } catch (cause) {
    toast.show("error", cause instanceof Error ? cause.message : String(cause));
  }
});

// Video switch: the form follows the new video's settings. Style edits while
// open never re-sync the inputs under the user's fingers (G10); an explicit
// reset re-syncs above.
watch(
  () => captions.videoId,
  () => {
    if (schema.value) syncFormFrom(captions.settings);
  },
);
</script>

<template>
  <section class="settings-card" data-testid="caption-settings">
    <div class="settings-body">
      <!-- Server-schema-driven form (X19): every range/default comes from the schema. -->
      <div class="caption-style-groups" data-testid="caption-style-groups">
        <div v-if="!ready" class="settings-note">樣式載入中…</div>
        <div v-for="group in groups" :key="group.group" class="caption-style-group">
          <div class="caption-style-group-title">{{ group.label }}</div>
          <div class="caption-style-grid">
            <label
              v-for="field in group.fields"
              :key="field.key"
              class="setting-label caption-style-field"
              :class="field.type"
              :for="`captionStyle_${field.key}`"
            >
              <span>{{ field.label }}</span>
              <span class="caption-style-value" :id="`captionStyle_${field.key}Value`">{{ readout(field) }}</span>
              <select
                v-if="field.type === 'choice'"
                :id="`captionStyle_${field.key}`"
                v-model="form[field.key]"
                @change="onFieldInput"
              >
                <option v-for="choice in field.choices || []" :key="choice[0]" :value="choice[0]">{{ choice[1] }}</option>
              </select>
              <input
                v-else-if="field.type === 'bool'"
                :id="`captionStyle_${field.key}`"
                v-model="form[field.key]"
                type="checkbox"
                @change="onFieldInput"
              >
              <input
                v-else-if="field.type === 'colour'"
                :id="`captionStyle_${field.key}`"
                v-model="form[field.key]"
                type="color"
                @input="onFieldInput"
              >
              <input
                v-else-if="field.type === 'int'"
                :id="`captionStyle_${field.key}`"
                v-model="form[field.key]"
                type="range"
                :min="String(field.min ?? 0)"
                :max="String(field.max ?? 100)"
                step="1"
                @input="onFieldInput"
              >
              <input
                v-else
                :id="`captionStyle_${field.key}`"
                v-model="form[field.key]"
                type="text"
                :maxlength="field.max_length ?? 64"
                @input="onFieldInput"
              >
            </label>
          </div>
        </div>
      </div>
      <div class="caption-style-actions">
        <button class="text-button" type="button" data-testid="reset-caption-style" @click="resetStyle">重設為預設樣式</button>
      </div>
    </div>
  </section>
</template>
