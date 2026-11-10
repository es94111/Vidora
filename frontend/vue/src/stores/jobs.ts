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
 *   up in the library without polling the per-video endpoint.
 *
 * Polling itself is NOT here: the single polling owner is the job-center
 * panel's scoped `usePoller` (J01/J03) — this store only serves `refresh()`.
 */
import { computed, reactive, ref, type Ref } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceJobsApi } from "../api/clients/workspace";
import { isApiError, isCancelled } from "../api/errors";
import { useToast } from "../composables/useToast";
import type { AppConfigInfo, JobDetailInfo } from "../api/types";
import { isJobTerminal, jobCenterNote } from "../features/jobs/jobText";
import { useLibraryStore } from "./library";
import { useSessionStore } from "./session";
import { useCaptionsStore } from "./captions";
import { useReadingStore } from "./reading";

export type JobsAction = "cancel" | "retry";

/** Legacy action toasts (app.ts:5498-5499). */
export const JOB_ACTION_NOTICES: Readonly<Record<JobsAction, string>> = {
  cancel: "已送出取消要求；工作會在下一個階段邊界停止",
  retry: "已重新排入工作",
};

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
    const library = useLibraryStore();
    const session = useSessionStore();
    return {
      client: createWorkspaceClient(),
      config: () => session.capabilities,
      // Legacy refreshProcessingStatus terminal handling (app.ts:5541-5552):
      // one library refresh per job, keeping the current selection.
      onTerminal: () => {
        void library.refresh(library.currentVideo?.id ?? undefined, { saveProgress: false })
          .catch(() => undefined);
        // Job output arrives as fresh subtitle/reading CONTENT with the same
        // video id — push it through the stores' content refresh (drafts
        // survive, baseRevision catches up) instead of an attach reset.
        void useCaptionsStore().reloadSubtitles().catch(() => undefined);
        void useReadingStore().loadReading().catch(() => undefined);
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
   */
  async function refresh(): Promise<void> {
    const run = ++generation;
    try {
      const list = await deps().client.listJobs(false);
      if (run !== generation) return;
      jobs.value = list;
      loadError.value = "";
      // Legacy `refreshJobs` → `updateJobBadge()` (app.ts:5380) re-derives the
      // badge from the full list the panel just loaded.
      activeJobs.value = list.filter(isActiveJob);
      detectTerminalTransitions(list);
    } catch (cause) {
      if (run !== generation || isCancelled(cause)) return;
      loadError.value = errorText(cause);
    }
  }

  /** Legacy `updateJobBadge` filter (app.ts:5372). */
  function isActiveJob(job: JobDetailInfo): boolean {
    return job.status === "queued" || job.status === "running";
  }

  /**
   * Legacy `refreshJobBadge` (app.ts:5364-5369): `GET /api/jobs?active=1` for
   * the tile badge only. A failed read is optional — the badge just keeps its
   * previous value and nothing else reacts.
   */
  async function refreshActive(): Promise<void> {
    const run = ++activeGeneration;
    try {
      const list = await deps().client.listJobs(true);
      if (run !== activeGeneration) return;
      activeJobs.value = list.filter(isActiveJob);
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
    loadError,
    note,
    refresh,
    refreshActive,
    runAction,
    isActionPending,
    setDeps,
  };
});
