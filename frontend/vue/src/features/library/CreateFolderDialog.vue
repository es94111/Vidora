<script setup lang="ts">
import { nextTick, onBeforeUnmount, ref, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useToast } from "../../composables/useToast";
import { LIBRARY_COPY, libraryErrorMessage, useLibraryStore } from "../../stores/library";

const props = defineProps<{ open: boolean }>();
const emit = defineEmits<{ close: [] }>();
const store = useLibraryStore();
const toast = useToast();
const name = ref("");
const error = ref("");
const saving = ref(false);
const nameInput = ref<HTMLInputElement | null>(null);
const unregisterGuard = store.registerGuardProbe(Symbol("create-folder"), () => props.open && Boolean(name.value.trim()));
onBeforeUnmount(unregisterGuard);

watch(() => props.open, (open) => {
  if (!open) return;
  name.value = "";
  error.value = "";
});

function requestClose(): void {
  if (!saving.value) emit("close");
}

async function submit(): Promise<void> {
  if (saving.value) return;
  const trimmed = name.value.trim();
  if (!trimmed) {
    error.value = LIBRARY_COPY.folderNameRequired;
    nameInput.value?.focus();
    return;
  }
  saving.value = true;
  error.value = "";
  try {
    await store.createFolder(trimmed);
    name.value = "";
    const notice = store.takeNotice();
    if (notice) toast.show("success", notice);
    emit("close");
  } catch (cause) {
    error.value = libraryErrorMessage(cause);
  } finally {
    saving.value = false;
    if (error.value) {
      await nextTick();
      nameInput.value?.focus();
    }
  }
}
</script>

<template>
  <BaseDialog
    :open="open"
    :close-on-esc="!saving"
    label="新增資料夾"
    panel-class="workspace-confirm-dialog"
    @request-close="requestClose"
  >
    <form class="workspace-dialog-form" novalidate @submit.prevent="submit">
      <label class="workspace-field-label" for="newFolderName">資料夾名稱</label>
      <input
        id="newFolderName"
        ref="nameInput"
        v-model="name"
        type="text"
        class="workspace-text-field"
        autocomplete="off"
        maxlength="120"
        :disabled="saving"
        :aria-invalid="error ? 'true' : undefined"
        data-dialog-autofocus
      >
      <p v-if="error" class="workspace-dialog-error" role="alert">{{ error }}</p>
      <div class="workspace-dialog-actions">
        <button class="outline-button" type="button" :disabled="saving" @click="requestClose">取消</button>
        <button class="small-primary" type="submit" :disabled="saving">{{ saving ? "建立中…" : "建立資料夾" }}</button>
      </div>
    </form>
  </BaseDialog>
</template>
