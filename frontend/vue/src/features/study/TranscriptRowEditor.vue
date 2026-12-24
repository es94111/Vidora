<script setup lang="ts">
/** 在逐字稿裡直接改這一句。草稿留在這裡，存檔失敗或字幕在別處更新都不會清掉。 */
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import { useToast } from "../../composables/useToast";
import { useCaptionsStore } from "../../stores/captions";
import { useLibraryStore } from "../../stores/library";
import { describeSaveFailure } from "../captions/conflict";
import type { TranscriptRow } from "./transcript";

const props = defineProps<{ row: TranscriptRow }>();
const emit = defineEmits<{ close: [] }>();

const captions = useCaptionsStore();
const library = useLibraryStore();
const toast = useToast();

const segment = captions.segmentById.get(props.row.segmentId) ?? null;
const cue = captions.translationCues.find((item) => item.id === props.row.cueId) ?? null;
const initialSource = segment?.sourceText ?? props.row.source;
const initialTranslation = cue?.text ?? props.row.translation;
/** 只看中文時不改原文；譯文由多條字幕組成時，留給字幕編輯處理。 */
const editsSource = props.row.source !== "";
const editsTranslation = cue !== null || (captions.translationCues.length === 0 && props.row.translation !== "");

const source = ref(initialSource);
const translation = ref(initialTranslation);
const saving = ref(false);
const failure = ref("");
const form = ref<HTMLFormElement | null>(null);

const sourceChanged = computed(() => editsSource && source.value.trim() !== initialSource.trim());
const translationChanged = computed(() => editsTranslation && translation.value.trim() !== initialTranslation.trim());
const dirty = computed(() => sourceChanged.value || translationChanged.value);
const clearsTranslation = computed(() =>
  sourceChanged.value && !translationChanged.value && props.row.translation !== "");

const unregister = library.registerGuardProbe("transcript-pane", () => dirty.value || saving.value);
onBeforeUnmount(unregister);
onMounted(async () => {
  await nextTick();
  form.value?.querySelector("textarea")?.focus({ preventScroll: true });
});

async function save(): Promise<void> {
  if (saving.value) return;
  if (!dirty.value || !segment && !cue) {
    emit("close");
    return;
  }
  if (sourceChanged.value && !source.value.trim()) {
    failure.value = "這一句不能是空的。要刪掉整句，請到「字幕編輯」。";
    return;
  }
  saving.value = true;
  failure.value = "";
  try {
    if (cue && !sourceChanged.value) {
      await captions.updateTranslationCue(cue.id, { startMs: cue.startMs, endMs: cue.endMs, text: translation.value.trim() });
      toast.show("success", "譯文已更新");
    } else {
      const result = await captions.saveSegment(props.row.segmentId, {
        sourceText: editsSource ? source.value.trim() : initialSource,
        ...(translationChanged.value ? { translatedText: translation.value.trim() } : {}),
      });
      toast.show("success", result.translationCleared ? "已儲存；這句的譯文已清空，可以按「補上譯文」" : "已儲存");
    }
    emit("close");
  } catch (cause) {
    failure.value = describeSaveFailure(cause).message;
  } finally {
    saving.value = false;
  }
}

function onKeydown(event: KeyboardEvent): void {
  if (event.isComposing) return;
  if (event.key === "Escape") {
    event.preventDefault();
    event.stopPropagation();
    if (!dirty.value) emit("close");
  } else if (event.key === "Enter" && (event.metaKey || event.ctrlKey)) {
    event.preventDefault();
    void save();
  }
}
</script>

<template>
  <form ref="form" class="tx-editor" data-testid="transcript-editor" @submit.prevent="save" @keydown="onKeydown">
    <label v-if="editsSource">
      <span>{{ captions.chineseOnly ? "字幕" : "原文" }}</span>
      <textarea v-model="source" rows="2" maxlength="10000" :disabled="saving"></textarea>
    </label>
    <label v-if="editsTranslation">
      <span>{{ captions.chineseOnly ? "字幕" : "中文" }}</span>
      <textarea v-model="translation" rows="2" maxlength="10000" :disabled="saving"></textarea>
    </label>
    <p v-if="failure" class="study-error" role="alert">{{ failure }}</p>
    <p v-else-if="clearsTranslation" class="study-note">改了原文，這句的譯文會清空，之後可以重新翻譯。</p>
    <div class="tx-editor-actions">
      <button class="outline-button" type="button" :disabled="saving" @click="emit('close')">取消</button>
      <button class="small-primary" type="submit" :disabled="saving">儲存</button>
    </div>
  </form>
</template>
