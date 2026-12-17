/**
 * Reading/summary domain store (W09, E09, C11).
 *
 * Owns the reading documents and their server-reported staleness (E09: a
 * product generated on an older subtitle revision always says so) plus the
 * caption-output/export flows. The output language default is the *layout*
 * language (`exportLanguageDefault`, app.ts:1105-1107) — a playback
 * preference (caption_mode) never changes the output default (C11); the
 * per-job menu can still pick 原文／中文／雙語 explicitly.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceSubtitleApi } from "../api/clients/workspace";
import { isApiError } from "../api/errors";
import type { JobDetailInfo, ReadingDocumentInfo, ReadingInfo } from "../api/types";
import { firstAvailableKind, readingStatusText } from "../features/reading/readingDocs";
import { useCaptionsStore } from "./captions";
import { useLibraryStore } from "./library";
import { useSessionStore } from "./session";

export type ReadingNotifier = (kind: "success" | "error", message: string) => void;

export const useReadingStore = defineStore("reading", () => {
  let client: WorkspaceSubtitleApi | null = null;
  let notifier: ReadingNotifier | null = null;

  function api(): WorkspaceSubtitleApi {
    return (client ??= createWorkspaceClient());
  }

  function setClient(next: WorkspaceSubtitleApi | null): void {
    client = next;
  }

  function setNotifier(next: ReadingNotifier | null): void {
    notifier = next;
  }

  function notify(kind: "success" | "error", message: string): void {
    if (notifier) notifier(kind, message);
  }

  function failureMessage(cause: unknown): string {
    if (isApiError(cause)) return cause.message;
    return cause instanceof Error && cause.message ? cause.message : String(cause);
  }

  /* ── scope (L07/X10) ───────────────────────────────────────────────── */
  const videoId = ref("");
  let generation = 0;

  function isCurrent(token: number, forVideoId: string): boolean {
    return token === generation && videoId.value === forVideoId;
  }

  /* ── reading documents (app.ts:4189-4264) ──────────────────────────── */
  const documents: Ref<readonly ReadingDocumentInfo[]> = ref([]);
  const reading: Ref<ReadingInfo | null> = ref(null);
  const activeKind = ref("");
  const activeBody = ref("");
  const loading = ref(false);

  /** E09: the staleness/invalid-format note (app.ts:4208-4233). */
  const statusText: ComputedRef<string> = computed(() => readingStatusText(reading.value));

  async function loadReading(): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId) return;
    const token = generation;
    loading.value = true;
    try {
      const result = await api().getReading(forVideoId);
      if (!isCurrent(token, forVideoId)) return;
      reading.value = result;
      documents.value = result.documents;
      activeKind.value = firstAvailableKind(result, activeKind.value);
      const active = result.documents.find((item) => item.kind === activeKind.value);
      activeBody.value = active?.body ?? "";
    } catch (cause) {
      if (isCurrent(token, forVideoId)) {
        notify("error", failureMessage(cause));
      }
    } finally {
      if (isCurrent(token, forVideoId)) loading.value = false;
    }
  }

  function selectKind(kind: string): void {
    activeKind.value = kind;
    activeBody.value = documents.value.find((item) => item.kind === kind)?.body ?? "";
  }

  /** app.ts:4266-4275 `generateReading` — explicit AI job start only. */
  async function generateReading(reviewRounds?: number): Promise<void> {
    const captions = useCaptionsStore();
    const session = useSessionStore();
    if (!captions.segments.length) {
      notify("error", "請先匯入或轉錄字幕");
      return;
    }
    if (!session.capabilities?.aiAvailable) {
      notify("error", "請先設定 AI 服務金鑰（VIDORA_CHAT_API_KEY 或 OPENAI_API_KEY）");
      return;
    }
    await api().startVideoJob(videoId.value, "summarize", reviewRounds !== undefined ? { review_rounds: reviewRounds } : {}, "");
    notify("success", "已在背景生成簡介與摘要；完成後「閱讀」會顯示最新內容");
  }

  /** app.ts:6463-6469 `copyReadingButton` — the ORIGINAL text round-trips. */
  async function copyActiveBody(): Promise<void> {
    try {
      await navigator.clipboard.writeText(activeBody.value);
      notify("success", "已複製原始內容");
    } catch {
      notify("error", "瀏覽器未授權剪貼簿存取");
    }
  }

  /* ── caption output / export (app.ts:5582-5669, C11) ───────────────── */

  const outputMode: Ref<"embed" | "export"> = ref("embed");
  const lastQueuedJob: Ref<JobDetailInfo | null> = ref(null);

  /** app.ts:5641-5661 `queueCaptionOutput` — format gate + job start. */
  async function queueCaptionOutput(
    mode: "embed" | "export",
    format: string,
    language: string,
    formatsSupported: readonly string[],
  ): Promise<boolean> {
    if (!formatsSupported.includes(format)) {
      notify("error", `這個影片容器只能輸出 ${formatsSupported.map((item) => item.toUpperCase()).join("、") || "不支援寫入字幕"}`);
      return false;
    }
    try {
      const job = await api().startVideoJob(
        videoId.value,
        mode === "export" ? "export" : "embed",
        {},
        `&subtitle_format=${format}&language=${language}`,
      );
      lastQueuedJob.value = job;
      return true;
    } catch (cause) {
      notify("error", failureMessage(cause));
      return false;
    }
  }

  /** The playback preference never feeds the output default (C11). */
  function outputLanguageDefault(): "original" | "translated" | "bilingual" {
    const captions = useCaptionsStore();
    return captions.exportLanguageDefault();
  }

  function outputCaptionMode(): string | null {
    const captions = useCaptionsStore();
    return captions.settings.captionMode;
  }

  function currentFilename(): string | null {
    return useLibraryStore().currentVideo?.filename ?? null;
  }

  /* ── attach / detach ───────────────────────────────────────────────── */

  function attach(detail: { id: string } | null): void {
    generation += 1;
    const forVideoId = detail?.id ?? "";
    videoId.value = forVideoId;
    documents.value = [];
    reading.value = null;
    activeKind.value = "";
    activeBody.value = "";
    loading.value = false;
  }

  function detach(): void {
    attach(null);
  }

  return {
    setClient,
    setNotifier,
    videoId,
    documents,
    reading,
    activeKind,
    activeBody,
    loading,
    statusText,
    loadReading,
    selectKind,
    generateReading,
    copyActiveBody,
    outputMode,
    lastQueuedJob,
    queueCaptionOutput,
    outputLanguageDefault,
    outputCaptionMode,
    currentFilename,
    attach,
    detach,
  };
});
