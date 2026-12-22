/**
 * Background-job store (計畫 5.2, J01–J05, X29).
 *
 * The list state survives the job-center dialog so a reopened panel shows the
 * last known jobs at once and re-queries the server (X29: a request accepted
 * is not a finished job — the server state machine stays authoritative).
 *
 * - J04: a failed load keeps the previous rows on screen and parks an
 *   understandable note; a transient read error never marks a job failed;
 * - J05: every refresh carries a generation token — a late, older reply can
 *   never overwrite a newer list (rows stay keyed by job id);
 * - J02: one in-flight action per job — repeat clicks create no second POST —
 *   and the UI is restored from the server list afterwards;
 * - terminal transitions trigger one library refresh per job id (legacy
 *   `refreshedJobIds`, app.ts:5546-5552), so a finished background job shows
 *   up in the library without polling the per-video endpoint. The badge poll
 *   notices them too: a job that leaves the active list has ended, so the
 *   result appears while the reader is looking at the video, not only while
 *   the job center happens to be open.
 *
 * Polling itself is NOT here: the job center and the badge each own one scoped
 * `usePoller` (J01/J03) — this store only serves `refresh()`/`refreshActive()`.
 */
import { computed, reactive, ref, type Ref } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceJobsApi } from "../api/clients/workspace";
import { isApiError, isCancelled } from "../api/errors";
import { useToast } from "../composables/useToast";
import type { AppConfigInfo, JobDetailInfo } from "../api/types";
import { isJobTerminal, jobCenterNote, jobFinishedText } from "../features/jobs/jobText";
import { useLibraryStore } from "./library";
import { useSessionStore } from "./session";
import { useCaptionsStore } from "./captions";
import { useChaptersStore } from "./chapters";
import { useProofreadingStore } from "./proofreading";
import { useReadingStore } from "./reading";

export type JobsAction = "cancel" | "retry";

/** Legacy action toasts (app.ts:5498-5499). */
export const JOB_ACTION_NOTICES: Readonly<Record<JobsAction, string>> = {
  cancel: "已送出取消要求；工作會在下一個階段邊界停止",
  retry: "已重新排入工作",
};

/** 會改寫逐字稿的工作：做完後校正報告與缺漏的譯文也要跟著更新。 */
const TRANSCRIPT_JOBS: ReadonlySet<string> = new Set(["pipeline", "transcribe", "ai_correct"]);

/**
 * 把做完的工作帶進畫面。清單一定更新；字幕、摘要、小節與校正報告只在正看著
 * 同一支影片時更新，編輯中的草稿由各 store 自己保護。
 */
async function showJobResult(job: JobDetailInfo): Promise<void> {
  const library = useLibraryStore();
  const captions = useCaptionsStore();
  const watching = (): boolean => captions.videoId !== "" && captions.videoId === job.videoId;
  await library.refreshAfterJob(job.videoId).catch(() => undefined);
  if (!watching()) return;
  await captions.reloadSubtitles().catch(() => undefined);
  if (!watching()) return;
  await Promise.allSettled([
    useReadingStore().loadReading(),
    useChaptersStore().load(false),
    ...(TRANSCRIPT_JOBS.has(job.kind) ? [useProofreadingStore().load(), captions.autoFillMissingTranslations()] : []),
  ]);
}

export interface JobsStoreDeps {
  client: WorkspaceJobsApi;
  config: () => AppConfigInfo | null;
  onTerminal: (job: JobDetailInfo) => void;
  onNotice: (kind: "success" | "error", message: string) => void;
}

export const useJobsStore = defineStore("jobs", () => {
  const jobs: Ref<JobDetailInfo[]> = ref([]);
  /**
   * Legacy `updateJobBadge` input (app.ts:5371-5377): the queued/running rows
   * the 處理工作 tile badge counts. Kept beside the full list so the badge
   * never drives (and never disturbs) the job-center panel behaviour.
   */
  const activeJobs: Ref<JobDetailInfo[]> = ref([]);
  const activeCount = computed(() => activeJobs.value.length);
  /** 每支影片現在的工作；同時有好幾個時，以正在跑的為準。 */
  const activeByVideo = computed(() => {
    const byVideo = new Map<string, JobDetailInfo>();
    for (const job of activeJobs.value) {
      if (!byVideo.has(job.videoId) || job.status === "running") byVideo.set(job.videoId, job);
    }
    return byVideo;
  });
  const loadError = ref("");
  let generation = 0;
  let activeGeneration = 0;
  let activeDeps: JobsStoreDeps | null = null;
  // Reactive so rows re-render their disabled action while a POST is pending.
  const pendingActions = reactive(new Set<string>());
  const seenStatuses = new Map<string, string>();
  const terminalHandled = new Set<string>();

  function deps(): JobsStoreDeps {
    if (activeDeps) return activeDeps;
    const session = useSessionStore();
    return {
      client: createWorkspaceClient(),
      config: () => session.capabilities,
      onTerminal: (job) => {
        const message = jobFinishedText(job);
        if (message) deps().onNotice(job.status === "failed" ? "error" : "success", message);
        void showJobResult(job).catch(() => undefined);
      },
      onNotice: (kind, message) => {
        useToast().show(kind, message);
      },
    };
  }

  function setDeps(next: Partial<JobsStoreDeps>): void {
    activeDeps = { ...deps(), ...next };
  }

  function errorText(cause: unknown): string {
    if (isApiError(cause)) return cause.message;
    return cause instanceof Error ? cause.message : String(cause);
  }

  /** Legacy `refreshJobs` note (app.ts:5384-5388). */
  const note = computed(() => jobCenterNote(deps().config()));

  /**
   * Legacy `refreshProcessingStatus` terminal handling (app.ts:5541-5552,
   * `refreshedJobIds` dedup): the library refreshes once per job whose
   * queued/running → terminal transition this observer actually witnessed.
   * Jobs that arrived already terminal do not storm the library on the first
   * list load (legacy watched only the current video's single job).
   */
  function detectTerminalTransitions(list: readonly JobDetailInfo[]): void {
    for (const job of list) {
      const previous = seenStatuses.get(job.id);
      seenStatuses.set(job.id, job.status);
      if (!isJobTerminal(job.status) || terminalHandled.has(job.id)) continue;
      const wasActive = previous === "queued" || previous === "running";
      if (!wasActive) continue;
      terminalHandled.add(job.id);
      deps().onTerminal(job);
    }
  }

  /**
   * J05: results apply only while they are still the newest request.
   * J04: failures keep `jobs` untouched and only park the load note.
   * Resolves to whether this request's list was applied.
   */
  async function refresh(): Promise<boolean> {
    const run = ++generation;
    try {
      const list = await deps().client.listJobs(false);
      if (run !== generation) return false;
      jobs.value = list;
      loadError.value = "";
      // Legacy `refreshJobs` → `updateJobBadge()` (app.ts:5380) re-derives the
      // badge from the full list the panel just loaded.
      activeJobs.value = list.filter(isActiveJob);
      detectTerminalTransitions(list);
      return true;
    } catch (cause) {
      if (run !== generation || isCancelled(cause)) return false;
      loadError.value = errorText(cause);
      return false;
    }
  }

  /** Legacy `updateJobBadge` filter (app.ts:5372). */
  function isActiveJob(job: JobDetailInfo): boolean {
    return job.status === "queued" || job.status === "running";
  }

  /**
   * Legacy `refreshJobBadge` (app.ts:5364-5369): `GET /api/jobs?active=1` for
   * the tile badge. A failed read is optional — the badge just keeps its
   * previous value and nothing else reacts. A job that was active a moment ago
   * and is gone from this list has ended, so the full list is read once to
   * learn how.
   */
  async function refreshActive(): Promise<void> {
    const run = ++activeGeneration;
    try {
      const list = (await deps().client.listJobs(true)).filter(isActiveJob);
      if (run !== activeGeneration) return;
      activeJobs.value = list;
      const listed = new Set(list.map((job) => job.id));
      const ended = [...seenStatuses.keys()].filter((id) => !listed.has(id) && !isJobTerminal(seenStatuses.get(id) ?? ""));
      for (const job of list) seenStatuses.set(job.id, job.status);
      if (!ended.length || !await refresh()) return;
      // A deleted video takes its jobs along: nothing is left to report.
      for (const id of ended) {
        if (!isJobTerminal(seenStatuses.get(id) ?? "")) seenStatuses.delete(id);
      }
    } catch {
      /* the badge is optional (app.ts:5368) */
    }
  }

  function isActionPending(jobId: string): boolean {
    return pendingActions.has(jobId);
  }

  /** J02/X29: accepted ≠ finished — report the legacy copy, re-read server state. */
  async function runAction(jobId: string, action: JobsAction): Promise<void> {
    if (pendingActions.has(jobId)) return;
    pendingActions.add(jobId);
    try {
      await deps().client.runJobAction(jobId, action);
      deps().onNotice("success", JOB_ACTION_NOTICES[action]);
    } catch (cause) {
      if (!isCancelled(cause)) {
        deps().onNotice("error", errorText(cause));
      }
    } finally {
      pendingActions.delete(jobId);
    }
    // app.ts:5499-5500: restore the row from the server's state machine.
    void await refresh();
  }

  return {
    jobs,
    activeJobs,
    activeCount,
    activeByVideo,
    loadError,
    note,
    refresh,
    refreshActive,
    runAction,
    isActionPending,
    setDeps,
  };
});
