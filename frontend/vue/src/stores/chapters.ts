/**
 * Chapters domain store (W09, C12-C14, E10).
 *
 * Ports the classic engine's chapter state machine (chapters.ts:65-370) with
 * the same endpoint contracts and the same "success keeps the old chapters"
 * rule (C12): opening the panel only GETs; generation is an explicit user
 * action and a failed/cancelled job keeps the previous chapters.
 *
 * E10: `revision` is this editor's own optimistic-lock base (`expected_revision`
 * verbatim — never converted) and it is never mixed with the subtitle or
 * lexicon bases. Every write-back is scope-checked (L07/X10): a late response
 * from video A cannot repaint video B, or a re-opened A.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import { defineStore } from "pinia";
import {
  createWorkspaceClient,
  type ChapterEntryInput,
  type WorkspaceChaptersApi,
  type WorkspaceJobsApi,
} from "../api/clients/workspace";
import { isApiError } from "../api/errors";
import type { ChapterEntryInfo, ChapterInfo, JobDetailInfo } from "../api/types";
import { CHAPTER_JOB_COPY, CHAPTER_SAVE_COPY } from "../features/chapters/chapterDraft";

export const useChaptersStore = defineStore("chapters", () => {
  /* ── seams ─────────────────────────────────────────────────────────── */
  let client: (WorkspaceChaptersApi & WorkspaceJobsApi) | null = null;
  let seekHandler: ((milliseconds: number) => void) | null = null;

  function api(): WorkspaceChaptersApi & WorkspaceJobsApi {
    return (client ??= createWorkspaceClient());
  }

  function setClient(next: (WorkspaceChaptersApi & WorkspaceJobsApi) | null): void {
    client = next;
  }

  function setSeekHandler(next: ((milliseconds: number) => void) | null): void {
    seekHandler = next;
  }

  function requestSeek(milliseconds: number): void {
    seekHandler?.(milliseconds);
  }

  /* ── scope (chapters.ts `scope` / `loadSequence` / `pollSequence`) ──── */
  const videoId = ref("");
  let scope = 0;
  let loadSequence = 0;
  let resumeJobAfterLoad = false;
  let pollSequence = 0;
  let pollTimer: ReturnType<typeof setTimeout> | null = null;

  function isCurrent(token: number, forVideoId: string): boolean {
    return token === scope && videoId.value === forVideoId;
  }

  /* ── state (chapters.ts `data` / `job` / flags) ─────────────────────── */
  const data: Ref<ChapterInfo | null> = ref(null);
  const job: Ref<JobDetailInfo | null> = ref(null);
  const loading = ref(false);
  const saving = ref(false);
  /** Playhead mirror for split-at-position + current highlight (chapters.ts:93). */
  const playheadMs = ref(0);
  /** Status line copy (chapters.ts `notice`); the panel renders it verbatim. */
  const notice = ref("");

  const chapters: ComputedRef<readonly ChapterEntryInfo[]> = computed(() => data.value?.chapters ?? []);
  const needsUpdate = computed(() => data.value?.needsUpdate === true);
  const running = computed(() =>
    saving.value || (job.value !== null && ["queued", "running"].includes(job.value.status)));

  function report(message: string): void {
    notice.value = message;
  }

  function setPlayheadMs(milliseconds: number): void {
    playheadMs.value = milliseconds;
  }

  /** chapters.ts:243-261 `poll` — one timer chain, scope/poll-sequence gated. */
  async function poll(): Promise<void> {
    const currentJob = job.value;
    if (!currentJob || !videoId.value) return;
    const token = scope;
    const forVideoId = videoId.value;
    const id = currentJob.id;
    const attempt = ++pollSequence;
    if (pollTimer !== null) clearTimeout(pollTimer);
    try {
      const jobs = await api().listJobs(false);
      if (!isCurrent(token, forVideoId) || job.value?.id !== id || attempt !== pollSequence) return;
      const latest = jobs.find((item) => item.id === id) ?? null;
      if (!latest) {
        job.value = null;
        report(CHAPTER_JOB_COPY.missing);
        await load(false);
        return;
      }
      job.value = latest;
      if (["completed", "failed", "cancelled"].includes(latest.status)) {
        // Success/failure both keep the previous chapters until the reload
        // below replaces them from the server (C12).
        report(latest.status === "completed"
          ? CHAPTER_JOB_COPY.generated
          : latest.status === "cancelled"
            ? CHAPTER_JOB_COPY.cancelled
            : CHAPTER_JOB_COPY.failed(latest.error || latest.step || ""));
        job.value = null;
        await load(false);
        return;
      }
    } catch (cause) {
      if (!isCurrent(token, forVideoId) || attempt !== pollSequence) return;
      void cause;
      report(CHAPTER_JOB_COPY.reconnecting);
    }
    if (isCurrent(token, forVideoId) && job.value && attempt === pollSequence) {
      pollTimer = setTimeout(() => void poll(), 1500);
    }
  }

  /** E10 比較: read-only remote peek — `data`/`expected_revision` never move. */
  async function peekRemote(): Promise<ChapterInfo | null> {
    const forVideoId = videoId.value;
    if (!forVideoId) return null;
    return api().getChapters(forVideoId);
  }

  /** chapters.ts:278-298 `load` — GET only; never an AI call (C12). */
  async function load(resume = true): Promise<void> {
    const forVideoId = videoId.value;
    if (!forVideoId || saving.value) return;
    // Opening the panel during the player's GET also restores the job.
    if (loading.value) {
      resumeJobAfterLoad ||= resume;
      return;
    }
    const token = scope;
    const requestId = ++loadSequence;
    resumeJobAfterLoad = resume;
    loading.value = true;
    try {
      const result = await api().getChapters(forVideoId);
      if (!isCurrent(token, forVideoId) || requestId !== loadSequence) return;
      data.value = result;
      // chapters.ts load(): the notice is NOT cleared here — the job-end and
      // reload copies must survive the follow-up GET (poll() relies on it).
      if (resumeJobAfterLoad && !job.value) {
        const jobs = await api().listJobs(false);
        if (!isCurrent(token, forVideoId) || requestId !== loadSequence) return;
        job.value = jobs.find((item) =>
          item.videoId === forVideoId && item.kind === "chapters" && ["queued", "running"].includes(item.status)) ?? null;
        if (job.value) {
          if (pollTimer !== null) clearTimeout(pollTimer);
          void poll();
        }
      }
    } catch (cause) {
      if (isCurrent(token, forVideoId) && requestId === loadSequence) {
        report(`無法載入小節：${isApiError(cause) ? cause.message : String(cause)}`);
      }
    } finally {
      if (isCurrent(token, forVideoId) && requestId === loadSequence) loading.value = false;
    }
  }

  /** chapters.ts:263-277 `generate` — explicit only (C12). */
  async function generate(overwriteConfirmed: boolean): Promise<void> {
    const forVideoId = videoId.value;
    const current = data.value;
    if (!forVideoId || !current || running.value) return;
    const token = scope;
    saving.value = true;
    try {
      const result = await api().generateChapters(forVideoId, {
        expectedRevision: current.revision,
        overwriteConfirmed,
      });
      if (!isCurrent(token, forVideoId)) return;
      if (!result.job?.id) {
        report(CHAPTER_SAVE_COPY.jobMissing);
        return;
      }
      job.value = result.job;
      void poll();
    } catch (cause) {
      if (isCurrent(token, forVideoId)) {
        report(CHAPTER_SAVE_COPY.generateFailed(isApiError(cause) ? cause.message : String(cause)));
      }
    } finally {
      if (isCurrent(token, forVideoId)) saving.value = false;
    }
  }

  /**
   * chapters.ts:211-233 `saveDraft` — PUT with this editor's own
   * `expected_revision`; a 409 keeps the caller's draft (E10/X12) and rethrows
   * for the conflict strip.
   */
  async function save(entries: readonly ChapterEntryInput[]): Promise<void> {
    const forVideoId = videoId.value;
    const current = data.value;
    if (!forVideoId || !current || saving.value) return;
    const token = scope;
    saving.value = true;
    try {
      const result = await api().saveChapters(forVideoId, {
        expectedRevision: current.revision,
        chapters: entries,
      });
      if (!isCurrent(token, forVideoId)) return;
      // The server result carries `needs_update` — a manual save never erases
      // the staleness marker by itself (C14).
      data.value = result;
      report(CHAPTER_SAVE_COPY.saved);
    } catch (cause) {
      if (isCurrent(token, forVideoId)) {
        report(CHAPTER_SAVE_COPY.unsaved(isApiError(cause) ? cause.message : String(cause)));
      }
      throw cause;
    } finally {
      if (isCurrent(token, forVideoId)) saving.value = false;
    }
  }

  /** chapters.ts:299-310 `cancelJob` — server cancel + status re-read (X29). */
  async function cancelJob(): Promise<void> {
    const current = job.value;
    if (!current || saving.value) return;
    const token = scope;
    const forVideoId = videoId.value;
    const id = current.id;
    pollSequence += 1;
    if (pollTimer !== null) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
    saving.value = true;
    try {
      await api().runJobAction(id, "cancel");
      if (isCurrent(token, forVideoId)) report(CHAPTER_SAVE_COPY.cancelRequested);
    } catch (cause) {
      if (isCurrent(token, forVideoId)) {
        report(CHAPTER_SAVE_COPY.cancelFailed(isApiError(cause) ? cause.message : String(cause)));
      }
    } finally {
      if (isCurrent(token, forVideoId)) {
        saving.value = false;
        if (job.value) void poll();
      }
    }
  }

  /* ── attach / detach (chapters.ts setVideo/clear) ───────────────────── */

  function attach(detail: { id: string } | null): void {
    // chapters.ts setVideo: same video only refreshes the identity.
    if (detail && videoId.value === detail.id) return;
    scope += 1;
    loadSequence += 1;
    pollSequence += 1;
    if (pollTimer !== null) {
      clearTimeout(pollTimer);
      pollTimer = null;
    }
    data.value = null;
    job.value = null;
    loading.value = false;
    saving.value = false;
    notice.value = "";
    videoId.value = detail?.id ?? "";
  }

  function detach(): void {
    attach(null);
  }

  return {
    setClient,
    setSeekHandler,
    requestSeek,
    videoId,
    data,
    job,
    loading,
    saving,
    playheadMs,
    setPlayheadMs,
    notice,
    chapters,
    needsUpdate,
    running,
    report,
    load,
    peekRemote,
    generate,
    save,
    cancelJob,
    poll,
    attach,
    detach,
  };
});
