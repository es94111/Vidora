<script setup lang="ts">
/** 一則筆記的編輯欄：內容、時間點與儲存，直接打開在清單裡。 */
import { clockLabel } from "../../core/format";

defineProps<{
  playheadMs: number;
  saving: boolean;
  error: string;
}>();
const emit = defineEmits<{ save: []; cancel: []; "use-playhead": [] }>();
const text = defineModel<string>("text", { required: true });
const time = defineModel<string>("time", { required: true });
</script>

<template>
  <form
    class="study-notes__editor"
    @submit.prevent="emit('save')"
    @keydown.esc.stop.prevent="emit('cancel')"
    @keydown.meta.enter.prevent="emit('save')"
    @keydown.ctrl.enter.prevent="emit('save')"
  >
    <textarea v-model="text" rows="3" maxlength="4000" aria-label="筆記內容" placeholder="記下這裡的重點" :disabled="saving" />
    <div class="study-notes__editor-row">
      <label class="study-notes__time-field">
        <span>時間</span>
        <input v-model="time" type="text" autocomplete="off" spellcheck="false" :disabled="saving">
      </label>
      <button type="button" class="text-button" :disabled="saving" @click="emit('use-playhead')">用目前時間 {{ clockLabel(playheadMs) }}</button>
      <div class="study-notes__editor-actions">
        <button type="button" class="text-button study-notes__cancel" :disabled="saving" @click="emit('cancel')">取消</button>
        <button type="submit" class="small-primary study-notes__save" :disabled="saving">{{ saving ? "儲存中…" : "儲存" }}</button>
      </div>
    </div>
    <p v-if="error" class="study-notes__error" role="alert">{{ error }}</p>
  </form>
</template>

<style scoped>
.study-notes__editor {
  display: grid;
  gap: var(--sp-2);
  padding: var(--sp-1) 0 var(--sp-2);
}

textarea {
  width: 100%;
  min-height: 76px;
  padding: var(--sp-2) var(--sp-3);
  line-height: 1.65;
  resize: vertical;
}

.study-notes__editor-row {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: var(--sp-1) var(--sp-2);
}

.study-notes__time-field {
  display: inline-flex;
  align-items: center;
  gap: var(--sp-2);
  color: var(--text-2);
  font-size: var(--fs-13);
}

.study-notes__time-field input {
  width: 84px;
  min-height: var(--h-control-sm);
  font-variant-numeric: tabular-nums;
}

.study-notes__editor-row .text-button {
  font-variant-numeric: tabular-nums;
}

.study-notes__editor-actions {
  display: flex;
  align-items: center;
  gap: var(--sp-2);
  margin-left: auto;
}

.study-notes__error {
  color: var(--danger-ink);
  font-size: var(--fs-13);
  line-height: 1.6;
}
</style>
