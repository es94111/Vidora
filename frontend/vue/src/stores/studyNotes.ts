import { computed, ref, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import { isApiError, isCancelled } from "../api/errors";
import { createStudyNotesClient, type StudyNote, type StudyNoteInput, type StudyNotesClient } from "../features/notes/client";

export type StudyNotesStatus = "idle" | "loading" | "ready" | "error";

export const useStudyNotesStore = defineStore("study-notes", () => {
  let client: StudyNotesClient | null = null;
  let seekHandler: ((milliseconds: number) => void) | null = null;
  let generation = 0;
  let mutationSequence = 0;
  let activeMutation = 0;
  let loadAbort: AbortController | null = null;

  function api(): StudyNotesClient {
    return (client ??= createStudyNotesClient());
  }

  function setClient(next: StudyNotesClient | null): void {
    client = next;
  }

  function setSeekHandler(next: ((milliseconds: number) => void) | null): void {
    seekHandler = next;
  }

  const videoId = ref("");
  const notes: Ref<StudyNote[]> = ref([]);
  const status = ref<StudyNotesStatus>("idle");
  const errorMessage = ref("");
  const playheadMs = ref(0);
  const saving = ref(false);
  const sortedNotes: ComputedRef<StudyNote[]> = computed(() =>
    [...notes.value].sort((a, b) => a.timestampMs - b.timestampMs || a.id - b.id));
  const hasNotes = computed(() => notes.value.length > 0);

  function isCurrent(token: number, forVideoId: string): boolean {
    return generation === token && videoId.value === forVideoId;
  }

  function presentError(cause: unknown): string {
    if (isApiError(cause)) return cause.message;
    return cause instanceof Error && cause.message ? cause.message : "筆記載入失敗，請稍後再試。";
  }

  async function load(forVideoId: string): Promise<void> {
    generation += 1;
    const token = generation;
    loadAbort?.abort();
    loadAbort = null;
    videoId.value = forVideoId;
    notes.value = [];
    errorMessage.value = "";
    playheadMs.value = 0;
    if (!forVideoId) {
      status.value = "idle";
      return;
    }
    const controller = new AbortController();
    loadAbort = controller;
    status.value = "loading";
    try {
      const result = await api().list(forVideoId, controller.signal);
      if (!isCurrent(token, forVideoId)) return;
      notes.value = result;
      status.value = "ready";
    } catch (cause) {
      if (!isCurrent(token, forVideoId) || isCancelled(cause)) return;
      errorMessage.value = presentError(cause);
      status.value = "error";
    } finally {
      if (loadAbort === controller) loadAbort = null;
    }
  }

  function setPlayheadMs(milliseconds: number): void {
    if (Number.isFinite(milliseconds) && milliseconds >= 0) playheadMs.value = Math.floor(milliseconds);
  }

  function seekToMs(milliseconds: number): void {
    if (!Number.isSafeInteger(milliseconds) || milliseconds < 0) return;
    setPlayheadMs(milliseconds);
    seekHandler?.(milliseconds);
  }

  function navigatePrevious(): void {
    const target = [...sortedNotes.value].reverse().find((note) => note.timestampMs < playheadMs.value);
    if (target) seekToMs(target.timestampMs);
  }

  function navigateNext(): void {
    const target = sortedNotes.value.find((note) => note.timestampMs > playheadMs.value);
    if (target) seekToMs(target.timestampMs);
  }

  async function save(input: StudyNoteInput, noteId: number | null = null): Promise<boolean> {
    const forVideoId = videoId.value;
    if (!forVideoId) {
      errorMessage.value = "請先選擇影片。";
      return false;
    }
    if (saving.value) return false;
    const token = generation;
    const operation = ++mutationSequence;
    activeMutation = operation;
    saving.value = true;
    errorMessage.value = "";
    try {
      const result = noteId === null
        ? await api().create(forVideoId, input)
        : await api().update(forVideoId, noteId, input);
      if (!isCurrent(token, forVideoId)) return false;
      const index = notes.value.findIndex((note) => note.id === result.id);
      if (index < 0) notes.value = [...notes.value, result];
      else notes.value = notes.value.map((note) => note.id === result.id ? result : note);
      status.value = "ready";
      return true;
    } catch (cause) {
      if (isCurrent(token, forVideoId) && !isCancelled(cause)) errorMessage.value = presentError(cause);
      return false;
    } finally {
      if (activeMutation === operation) {
        activeMutation = 0;
        saving.value = false;
      }
    }
  }

  async function remove(noteId: number): Promise<boolean> {
    const forVideoId = videoId.value;
    if (!forVideoId || saving.value) return false;
    const token = generation;
    const operation = ++mutationSequence;
    activeMutation = operation;
    saving.value = true;
    errorMessage.value = "";
    try {
      await api().delete(forVideoId, noteId);
      if (!isCurrent(token, forVideoId)) return false;
      notes.value = notes.value.filter((note) => note.id !== noteId);
      return true;
    } catch (cause) {
      if (isCurrent(token, forVideoId) && !isCancelled(cause)) errorMessage.value = presentError(cause);
      return false;
    } finally {
      if (activeMutation === operation) {
        activeMutation = 0;
        saving.value = false;
      }
    }
  }

  function dispose(): void {
    generation += 1;
    loadAbort?.abort();
    loadAbort = null;
    seekHandler = null;
  }

  return {
    setClient,
    setSeekHandler,
    videoId,
    notes,
    sortedNotes,
    status,
    errorMessage,
    playheadMs,
    saving,
    hasNotes,
    load,
    setPlayheadMs,
    seekToMs,
    navigatePrevious,
    navigateNext,
    save,
    remove,
    dispose,
  };
});
