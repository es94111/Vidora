/**
 * Update / connection notice service (計畫 §1.4.6, §2.3/4.4, X27; storage
 * contract 5.6).
 *
 * Semantics are ported from frontend/src/update-notice.ts with two deliberate
 * changes required by the migration plan:
 * - The page revision comes from `<meta name="vidora-app-revision">` or the
 *   root `data-app-revision` attribute — ES modules must never read
 *   `document.currentScript` (§2.3/4.4).
 * - Resume state is the `vidora:update-resume:v1` sessionStorage envelope with
 *   its ~10 minute TTL and page/source identity verification (core/updateResume,
 *   X27: a resume captured for A can never apply to B).
 *
 * 斷線不清畫面（§1.4.6）：this service only tracks state — it never reloads the
 * page or clears the UI by itself. Refreshing stays a user action and the
 * rendering of the notice belongs to the page components.
 */
import { computed, getCurrentScope, onScopeDispose, ref, type ComputedRef, type Ref } from "vue";
import { decodeAppVersionInfo, type AppVersionInfo, APP_REVISION_PATTERN } from "../core/dto";
import {
  consumeResumePosition,
  createResumeEnvelope,
  decodeResumeEnvelope,
  encodeResumeEnvelope,
  fingerprintSource,
  RESUME_STORAGE_KEY,
  RESUME_TTL_MS,
  type ResumePosition,
  type SourceHasher,
} from "../core/updateResume";
import type { FetchLike } from "../api/transport";
import { safeGet, safeRemove, safeSet, windowStorage, type KeyValueStore } from "../core/storage";
import { isRecord, readFiniteNumber, readOptionalString } from "../core/validate";

export const APP_REVISION_META_NAME = "vidora-app-revision";
export const APP_REVISION_ROOT_ATTRIBUTE = "app-revision";
/** Legacy cadence (update-notice.ts schedule():309-311). */
export const RECHECK_MS = 30_000;
export const RECHECK_WHILE_DOWN_MS = 5_000;
export const VERSION_CHECK_TIMEOUT_MS = 5_000;
/** Visible outages shorter than this stay quiet (update-notice.ts:39, :182). */
export const RECONNECT_CONFIRM_AFTER_MS = 8_000;
export const RECONNECT_NOTICE_MS = 10_000;

/**
 * Read the running build revision (§4.4). Returns "" when absent or malformed.
 * Never uses document.currentScript (unreliable in ES modules).
 */
export function readPageRevision(doc: Document | null = document): string {
  if (!doc) return "";
  const meta = doc.querySelector(`meta[name="${APP_REVISION_META_NAME}"]`);
  const fromMeta = meta ? meta.getAttribute("content") : null;
  if (fromMeta && APP_REVISION_PATTERN.test(fromMeta)) return fromMeta;
  const fromRoot = doc.documentElement.getAttribute(`data-${APP_REVISION_ROOT_ATTRIBUTE}`);
  if (fromRoot && APP_REVISION_PATTERN.test(fromRoot)) return fromRoot;
  return "";
}

export interface UpdateNoticeEventSource {
  addEventListener(
    type: "online" | "pageshow" | "pagehide" | "visibilitychange",
    listener: () => void,
  ): void;
  removeEventListener(
    type: "online" | "pageshow" | "pagehide" | "visibilitychange",
    listener: () => void,
  ): void;
}

export interface UpdateNoticeDeps {
  fetchImpl?: FetchLike;
  /** sessionStorage for the resume envelope (windowStorage("session")). */
  storage?: KeyValueStore | null;
  /** window for online/pageshow/pagehide + document for visibilitychange. */
  events?: UpdateNoticeEventSource | null;
  documentRef?: Document | null;
  locationHref?: () => string;
  subtle?: SourceHasher | null;
  now?: () => number;
}

export interface UpdateNoticeService {
  baseline: Ref<string>;
  latest: Ref<AppVersionInfo | null>;
  /** A newer build exists; refreshing stays a user decision. */
  changed: ComputedRef<boolean>;
  disconnected: Ref<boolean>;
  /** "已重新連線" confirmation, auto-retracted after RECONNECT_NOTICE_MS. */
  reconnected: Ref<boolean>;
  checkNow(): Promise<boolean>;
  noteUnavailable(): void;
  isTransientError(error: unknown): boolean;
  /** Capture playback positions before a *user-initiated* refresh (X27). */
  captureResume(players: readonly ResumePosition[]): Promise<boolean>;
  /** Fetch (without consuming) one stored position for the given player/source. */
  restorePosition(playerId: string, sourceHash: string): Promise<ResumePosition | null>;
  /** Spend the entry once its position was actually applied (consume-after-apply). */
  consumeResume(playerId: string, sourceHash: string): Promise<void>;
  forgetResume(): Promise<void>;
  dispose(): void;
}

/**
 * The notice components' pre-reload player seam (update-notice.ts:298-318):
 * live `{ id, hashed source, time, rate, paused }` entries for `captureResume`.
 * `null`/absent keeps the legacy pages-without-players forget-only refresh.
 */
export type CollectResumePositions = () => ResumePosition[] | Promise<ResumePosition[]>;

export function createUpdateNoticeService(deps: UpdateNoticeDeps = {}): UpdateNoticeService {
  const fetchImpl = deps.fetchImpl ?? globalThis.fetch.bind(globalThis);
  const storage = deps.storage !== undefined ? deps.storage : windowStorage("session");
  const events = deps.events !== undefined ? deps.events : window;
  const documentRef = deps.documentRef !== undefined ? deps.documentRef : document;
  const locationHref = deps.locationHref ?? ((): string => window.location.href);
  const now = deps.now ?? ((): number => Date.now());

  const baseline = ref(readPageRevision(documentRef));
  const latest = ref<AppVersionInfo | null>(null);
  const dismissedRevision = ref("");
  const disconnected = ref(false);
  const reconnected = ref(false);
  let disconnectedSince = 0;
  let timer: ReturnType<typeof setTimeout> | undefined;
  let checking: Promise<boolean> | null = null;
  let disposed = false;

  const changed = computed(() =>
    Boolean(latest.value && latest.value.revision !== baseline.value
      && latest.value.revision !== dismissedRevision.value));

  function schedule(delayMs?: number): void {
    if (disposed) return;
    clearTimeout(timer);
    timer = setTimeout(() => {
      void checkNow();
    }, delayMs ?? (disconnected.value ? RECHECK_WHILE_DOWN_MS : RECHECK_MS));
  }

  function resumeOutageClock(): void {
    // Returning to the page restarts the outage clock (update-notice.ts:288-292).
    if (disconnected.value) disconnectedSince = now();
  }

  async function checkNow(): Promise<boolean> {
    if (checking) return checking;
    if (disposed) return false;
    clearTimeout(timer);
    checking = (async (): Promise<boolean> => {
      const controller = new AbortController();
      const timeout = setTimeout(() => controller.abort(), VERSION_CHECK_TIMEOUT_MS);
      try {
        const response = await fetchImpl("/api/app-version", {
          credentials: "same-origin",
          cache: "no-store",
          redirect: "error",
          headers: { Accept: "application/json" },
          signal: controller.signal,
        });
        if (!response.ok) throw new Error("Version unavailable");
        const build = decodeAppVersionInfo(await response.json());
        if (!build) throw new Error("Invalid version");
        if (!baseline.value) baseline.value = build.revision;
        latest.value = build;
        // Only a *visible* outage earns the reconnect confirmation
        // (update-notice.ts:157-159 keeps one-off probe failures quiet).
        if (disconnected.value && now() - disconnectedSince >= RECONNECT_CONFIRM_AFTER_MS) {
          reconnected.value = true;
          scheduleReconnectRetract();
        }
        disconnected.value = false;
        disconnectedSince = 0;
        return true;
      } catch {
        if (!disconnected.value) disconnectedSince = now();
        disconnected.value = true;
        return false;
      } finally {
        clearTimeout(timeout);
        checking = null;
        schedule();
      }
    })();
    return checking;
  }

  let retractTimer: ReturnType<typeof setTimeout> | undefined;
  function scheduleReconnectRetract(): void {
    // The reconnect confirmation is informational; it retracts by itself
    // (update-notice.ts renderNotice() RECONNECT_NOTICE_MS branch).
    clearTimeout(retractTimer);
    retractTimer = setTimeout(() => {
      reconnected.value = false;
    }, RECONNECT_NOTICE_MS);
  }

  function noteUnavailable(): void {
    if (!disconnected.value) disconnectedSince = now();
    disconnected.value = true;
    if (!checking) schedule(RECHECK_WHILE_DOWN_MS);
  }

  /**
   * Legacy isTransientError (update-notice.ts:202-208) on duck-typed errors,
   * extended only to treat our normalized cancellation as non-transient.
   */
  function isTransientError(error: unknown): boolean {
    const record = isRecord(error) ? error : null;
    const response = record && isRecord(record.response) ? record.response : null;
    const status = Math.trunc(
      readFiniteNumber(record?.status) ?? readFiniteNumber(response?.status) ?? 0,
    );
    const name = record ? readOptionalString(record.name) : null;
    if (record && record.kind === "cancelled") return false;
    return status >= 500 || status === 408 || status === 429 || (!status && name !== "AbortError");
  }

  async function pageHash(): Promise<string> {
    return fingerprintSource(locationHref(), deps.subtle);
  }

  async function captureResume(players: readonly ResumePosition[]): Promise<boolean> {
    try {
      // Legacy forget-first (update-notice.ts:292-296): a failed capture must
      // not leave a stale resume eligible after the reload (X27).
      safeRemove(storage, RESUME_STORAGE_KEY);
      const hash = await pageHash();
      const envelope = createResumeEnvelope(hash, players, now());
      if (!envelope) return false;
      return safeSet(storage, RESUME_STORAGE_KEY, encodeResumeEnvelope(envelope));
    } catch {
      return false;
    }
  }

  async function restorePosition(playerId: string, sourceHash: string): Promise<ResumePosition | null> {
    try {
      // Non-destructive lookup (legacy update-notice.ts:145 orders verification
      // before consumption): the entry is spent only via consumeResume after
      // the seek was actually applied — a dropped or stale lookup must not
      // destroy the resume (X27).
      const hash = await pageHash();
      const raw = safeGet(storage, RESUME_STORAGE_KEY);
      if (raw === null) return null;
      const envelope = decodeResumeEnvelope(raw, now(), hash, RESUME_TTL_MS);
      if (!envelope) {
        safeRemove(storage, RESUME_STORAGE_KEY);
        return null;
      }
      const { position } = consumeResumePosition(envelope, playerId, sourceHash);
      return position;
    } catch {
      return null;
    }
  }

  async function consumeResume(playerId: string, sourceHash: string): Promise<void> {
    try {
      // Legacy consumption (update-notice.ts:151-157): remove just this
      // player's entry once its position was applied — a restored entry is not
      // offered twice on the same page. The read-modify-write below runs
      // without an await in between (X27 single-consume).
      const hash = await pageHash();
      const raw = safeGet(storage, RESUME_STORAGE_KEY);
      if (raw === null) return;
      const envelope = decodeResumeEnvelope(raw, now(), hash, RESUME_TTL_MS);
      if (!envelope) {
        safeRemove(storage, RESUME_STORAGE_KEY);
        return;
      }
      const { position, remaining } = consumeResumePosition(envelope, playerId, sourceHash);
      if (!position) return;
      if (remaining.length) safeSet(storage, RESUME_STORAGE_KEY, encodeResumeEnvelope({ ...envelope, players: remaining }));
      else safeRemove(storage, RESUME_STORAGE_KEY);
    } catch {
      // Consumption is housekeeping after an applied seek; never user-facing.
    }
  }

  async function forgetResume(): Promise<void> {
    safeRemove(storage, RESUME_STORAGE_KEY);
  }

  const onOnline = (): void => {
    resumeOutageClock();
    void checkNow();
  };
  const onPageShow = (event?: PageTransitionEvent): void => {
    if (event?.persisted) onOnline();
  };
  const onVisibility = (): void => {
    if (documentRef?.hidden !== true) {
      resumeOutageClock();
      void checkNow();
    }
  };
  const onPageHide = (): void => {
    clearTimeout(timer);
    clearTimeout(retractTimer);
  };

  events?.addEventListener("online", onOnline);
  events?.addEventListener("pageshow", onPageShow);
  events?.addEventListener("visibilitychange", onVisibility);
  events?.addEventListener("pagehide", onPageHide);

  const dispose = (): void => {
    disposed = true;
    clearTimeout(timer);
    clearTimeout(retractTimer);
    events?.removeEventListener("online", onOnline);
    events?.removeEventListener("pageshow", onPageShow);
    events?.removeEventListener("visibilitychange", onVisibility);
    events?.removeEventListener("pagehide", onPageHide);
  };
  // Disposal follows the composable scope when there is one (G13/G24);
  // standalone service instances dispose() manually.
  if (getCurrentScope()) onScopeDispose(dispose);

  return {
    baseline,
    latest,
    changed,
    disconnected,
    reconnected,
    checkNow,
    noteUnavailable,
    isTransientError,
    captureResume,
    restorePosition,
    consumeResume,
    forgetResume,
    dispose,
  };
}
