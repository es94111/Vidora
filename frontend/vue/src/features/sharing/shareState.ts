/**
 * Share manager session controller (W11 owner half).
 *
 * The legacy module-level state machine of frontend/src/share-manager.ts is
 * ported here as a `.ts` factory on purpose: `<script setup>` top-level values
 * are per-instance, so every piece of state a session shares across the
 * dialog, its editors and its pickers lives in this module (Vue 遷移陷阱 rule),
 * instantiated once per dialog by `ShareManagerDialog.vue`.
 *
 * Behaviour equivalence anchors (share-manager.ts line numbers):
 * - `reset/dismiss/current/updateControls`   :233-267  (scope guards, S01)
 * - `refresh` (paging + generation fence)    :853-888  (S07 late responses)
 * - `create` (single-flight, no resend)      :951-974  (S01)
 * - `saveSettings` (409 conflict / 410 gone) :404-450  (S02/X12)
 * - `saveAi` (own revision family)           :557-603  (S02/X12)
 * - selection save (content revision)        :763-795
 * - change notifications (delivery states)   :797-851
 * - `revokeShare` / `deleteShare`            :976-1011 (S13 list state)
 *
 * X12 delta (intentional, mandated by 計畫 13 X12 + S02): a 409 or a network
 * failure must *keep the user's draft*. Legacy `renderList()` rebuilt the
 * editor DOM and dropped the input; here the remote/base state updates while
 * editor drafts stay untouched, the outcome exposes which fields changed
 * elsewhere (comparison) and the save button stays as the explicit retry.
 *
 * X16: nothing is persisted. `ShareManagerItem.path` embeds the viewer share
 * token and passwords only travel inside request payloads — neither is stored,
 * logged or placed in messages.
 */
import { ref, type Ref } from "vue";
import { isApiError } from "../../api/errors";
import type { ShareTargetKind, SharingClient } from "../../api/clients/sharing";
import type { TimezoneId } from "../../core/time";
import { SHARE_COPY } from "./copy";
import { diffShareAi, diffShareSettings, type ShareCreateFormValues } from "./form";
import type {
  ShareAiPayload,
  ShareCreatePayload,
  ShareFolderVideo,
  ShareManagerItem,
  ShareMutationResult,
  ShareSelectionPayload,
  ShareSettingsPayload,
} from "./types";

export interface ShareManagerTarget {
  id: string;
  /** Folder name or video display title (share-manager.ts:1023). */
  name: string;
}

/** Editor-scoped save verdicts; global messages are already placed. */
export type EditorSaveOutcome =
  | { kind: "saved" }
  | { kind: "conflict"; refreshed: boolean; changedFields: string[] }
  | { kind: "gone" }
  | { kind: "failed"; message: string }
  | { kind: "stale" };

export type CreateOutcome =
  | { kind: "created" }
  | { kind: "failed"; message: string }
  | { kind: "stale" };

export type SelectionOutcome =
  | { kind: "saved"; added: number; removed: number }
  | { kind: "failed"; message: string }
  | { kind: "stale" };

export type NotificationOutcome =
  | { kind: "sent"; uncertain: boolean }
  | { kind: "rejected"; message: string }
  | { kind: "failed"; message: string }
  | { kind: "stale" };

export interface ShareManagerControllerOptions {
  client: SharingClient;
  /** Display zone for the datetime-local ↔ UTC conversions (X18). */
  getZone: () => TimezoneId;
  now?: () => number;
  /** Live target identity (legacy `getVideo`/`getFolder` hooks, :1034-1040). */
  getTargetId?: (mode: ShareTargetKind) => string | null;
}

export interface ShareManagerController {
  active: Ref<boolean>;
  mode: Ref<ShareTargetKind>;
  targetId: Ref<string>;
  targetName: Ref<string>;
  loading: Ref<boolean>;
  submitting: Ref<boolean>;
  sharingEnabled: Ref<boolean>;
  emailAvailable: Ref<boolean>;
  shares: Ref<ShareManagerItem[]>;
  folderVideos: Ref<ShareFolderVideo[]>;
  folderVideosLoaded: Ref<boolean>;
  /** True once a list read succeeded this session (unavailable/email notices). */
  listLoaded: Ref<boolean>;
  errorText: Ref<string>;
  statusText: Ref<string>;
  createDraft: Ref<ShareCreateFormValues>;
  /** Legacy `updateControls` mutation gate (:259-267). */
  mutationDisabled: () => boolean;
  /** Create gate adds the folder-picker load (:260-261). */
  createDisabled: () => boolean;
  findShare: (shareId: string) => ShareManagerItem | null;
  openSession: (mode: ShareTargetKind, target: ShareManagerTarget) => Promise<void>;
  /** False once the live target diverged — the dialog must close (legacy `current`, :251-258). */
  checkTarget: (mode: ShareTargetKind, targetId: string | null) => boolean;
  dismiss: () => void;
  refresh: () => Promise<boolean>;
  submitCreate: (payload: ShareCreatePayload) => Promise<CreateOutcome>;
  saveSettings: (shareId: string, payload: ShareSettingsPayload) => Promise<EditorSaveOutcome>;
  saveAi: (shareId: string, payload: ShareAiPayload) => Promise<EditorSaveOutcome>;
  saveSelection: (shareId: string, payload: ShareSelectionPayload) => Promise<SelectionOutcome>;
  sendNotification: (
    shareId: string,
    changeIds: string[],
    recipientsInput: string,
  ) => Promise<NotificationOutcome>;
  revokeShare: (shareId: string) => Promise<void>;
  deleteShare: (shareId: string) => Promise<void>;
}

/** Legacy `(error as Error).message` surfacing over the ApiError union. */
export function shareErrorMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  return cause instanceof Error && cause.message ? cause.message : String(cause);
}

function httpStatusOf(cause: unknown): number | null {
  return isApiError(cause) && cause.kind === "http" ? cause.status : null;
}

/** `#shareCreateForm.reset()` defaults (static/index.html:711-723). */
export function defaultCreateForm(): ShareCreateFormValues {
  return {
    label: "",
    password: "",
    expiresInput: "",
    maxViewsInput: "",
    allowedEmailsInput: "",
    watermarkEnabled: true,
    watermarkText: SHARE_COPY.watermarkDefault,
    subtitlesEnabled: true,
    allowChapters: false,
    videoIds: [],
  };
}

export function createShareManagerController(
  options: ShareManagerControllerOptions,
): ShareManagerController {
  const client = options.client;
  const now = options.now ?? Date.now;

  const active = ref(false);
  const mode = ref<ShareTargetKind>("video");
  const targetId = ref("");
  const targetName = ref("");
  const loading = ref(false);
  const submitting = ref(false);
  const sharingEnabled = ref(false);
  const emailAvailable = ref(false);
  const shares = ref<ShareManagerItem[]>([]);
  const folderVideos = ref<ShareFolderVideo[]>([]);
  const folderVideosLoaded = ref(false);
  const listLoaded = ref(false);
  const errorText = ref("");
  const statusText = ref("");
  const createDraft = ref<ShareCreateFormValues>(defaultCreateForm());

  /** Session + list generation fences (legacy `revision`/`listRevision`, :203-204). */
  let sessionRevision = 0;
  let listRevision = 0;

  function setMessage(kind: "error" | "status", text: string): void {
    if (kind === "error") errorText.value = text;
    else statusText.value = text;
  }

  /** Legacy `current(scope)` (:251-258): stale scope or moved target auto-dismisses. */
  function isCurrent(scope: number): boolean {
    if (!active.value || scope !== sessionRevision) return false;
    const live = options.getTargetId ? options.getTargetId(mode.value) : targetId.value;
    if (String(live ?? "") !== targetId.value) {
      resetSession();
      return false;
    }
    return true;
  }

  /** Legacy `reset()` (:233-246) + `clearSecrets()` (:229-232, X16). */
  function resetSession(): void {
    sessionRevision += 1;
    listRevision += 1;
    active.value = false;
    targetId.value = "";
    submitting.value = false;
    loading.value = false;
    shares.value = [];
    folderVideos.value = [];
    folderVideosLoaded.value = false;
    listLoaded.value = false;
    sharingEnabled.value = false;
    emailAvailable.value = false;
    // clearSecrets: create password and every settings password input.
    createDraft.value.password = "";
    createDraft.value.allowedEmailsInput = ""; // `$("shareEmails").value = ""` (:243)
    errorText.value = "";
    statusText.value = "";
  }

  function findShare(shareId: string): ShareManagerItem | null {
    return shares.value.find((row) => String(row.id) === String(shareId)) ?? null;
  }

  function replaceShare(shareId: string, update: ShareManagerItem): void {
    // Legacy `{...row, ...result.share}` (:421/:590) merges a *complete* server
    // payload (internal/share/share.go:242-330 always fills every key), so a
    // replacement is equivalent — except `path`, which legacy also replaces.
    shares.value = shares.value.map((row) => (String(row.id) === String(shareId) ? update : row));
  }

  function mutationDisabled(): boolean {
    return loading.value || submitting.value || !sharingEnabled.value;
  }

  function createDisabled(): boolean {
    return mutationDisabled() || (mode.value === "folder" && !folderVideosLoaded.value);
  }

  async function openSession(nextMode: ShareTargetKind, target: ShareManagerTarget): Promise<void> {
    if (!target.id) return; // legacy `open()` bails silently (:1015-1016)
    resetSession();
    active.value = true;
    mode.value = nextMode;
    targetId.value = String(target.id);
    targetName.value = target.name;
    createDraft.value = defaultCreateForm(); // `$("shareCreateForm").reset()` (:1025)
    setMessage("error", "");
    setMessage("status", SHARE_COPY.loading);
    const scope = sessionRevision;
    await refreshWithScope(scope);
    // Legacy clears the status line whatever refresh concluded (:1031-1032).
    if (isCurrent(scope)) setMessage("status", "");
  }

  function dismiss(): void {
    resetSession();
  }

  function checkTarget(nextMode: ShareTargetKind, liveTargetId: string | null): boolean {
    if (!active.value) return false;
    if (nextMode !== mode.value || String(liveTargetId ?? "") !== targetId.value) {
      resetSession();
      return false;
    }
    return true;
  }

  /** Legacy `refresh(scope)` (:853-888) — generation-fenced, folder paging first. */
  async function refreshWithScope(scope: number): Promise<boolean> {
    if (!isCurrent(scope)) return false;
    const requestRevision = ++listRevision;
    loading.value = true;
    setMessage("error", "");
    try {
      if (mode.value === "folder") {
        const videos = await client.listFolderVideos(targetId.value);
        if (!isCurrent(scope) || requestRevision !== listRevision) return false;
        folderVideos.value = videos;
        folderVideosLoaded.value = true;
        // The create-form picker always restarts empty (:871 mountFolderChoices []).
        createDraft.value.videoIds = [];
      }
      const result = await client.listShares(mode.value, targetId.value);
      if (!isCurrent(scope) || requestRevision !== listRevision) return false;
      sharingEnabled.value = result.sharingEnabled;
      emailAvailable.value = result.emailAvailable;
      shares.value = result.shares;
      listLoaded.value = true;
      return true;
    } catch (cause) {
      if (isCurrent(scope) && requestRevision === listRevision) {
        setMessage("error", SHARE_COPY.refreshError(shareErrorMessage(cause)));
      }
      return false;
    } finally {
      if (active.value && scope === sessionRevision && requestRevision === listRevision) {
        loading.value = false;
      }
    }
  }

  async function refresh(): Promise<boolean> {
    return refreshWithScope(sessionRevision);
  }

  function mergedShareFrom(result: ShareMutationResult): ShareManagerItem | null {
    return result.share;
  }

  /** Legacy `create(event)` (:951-974): one submission per link, no resend. */
  async function submitCreate(payload: ShareCreatePayload): Promise<CreateOutcome> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || loading.value || submitting.value || !sharingEnabled.value
      || (mode.value === "folder" && !folderVideosLoaded.value)) {
      return { kind: "stale" };
    }
    setMessage("error", "");
    submitting.value = true;
    try {
      const result = await client.createShare(mode.value, targetId.value, payload);
      if (!isCurrent(scope)) return { kind: "stale" };
      createDraft.value.password = ""; // `$("sharePassword").value = ""` (:964)
      const share = mergedShareFrom(result);
      if (!share) {
        const message = SHARE_COPY.createFailed(SHARE_COPY.createMissingShare);
        setMessage("error", message);
        return { kind: "failed", message };
      }
      shares.value = [share, ...shares.value]; // `shares.unshift(share)` (:966)
      setMessage("status", SHARE_COPY.createDone);
      await refreshWithScope(scope);
      return { kind: "created" };
    } catch (cause) {
      if (!isCurrent(scope)) return { kind: "stale" };
      setMessage("error", SHARE_COPY.createFailed(shareErrorMessage(cause)));
      return { kind: "failed", message: SHARE_COPY.createFailed(shareErrorMessage(cause)) };
    } finally {
      createDraft.value.password = ""; // finally clear (:972)
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy `saveSettings` (:404-450) including its 409/410 placement. */
  async function saveSettings(shareId: string, payload: ShareSettingsPayload): Promise<EditorSaveOutcome> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || loading.value || submitting.value || !sharingEnabled.value) {
      return { kind: "stale" };
    }
    const before = findShare(shareId);
    submitting.value = true;
    setMessage("error", "");
    setMessage("status", "");
    try {
      const result = await client.updateSettings(mode.value, targetId.value, shareId, payload);
      if (!isCurrent(scope)) return { kind: "stale" };
      const updated = mergedShareFrom(result);
      if (!updated) return { kind: "failed", message: SHARE_COPY.settingsUnconfirmed(SHARE_COPY.settingsMissingShare) };
      replaceShare(shareId, updated);
      setMessage("status", SHARE_COPY.settingsSaved);
      return { kind: "saved" };
    } catch (cause) {
      if (!isCurrent(scope)) return { kind: "stale" };
      const status = httpStatusOf(cause);
      if (status === 409) {
        // X12/S02: keep the draft, reload the *base*, offer comparison + retry.
        const refreshed = await refreshWithScope(scope);
        if (!isCurrent(scope)) return { kind: "stale" };
        const after = findShare(shareId);
        const changedFields = before && after ? diffShareSettings(before, after) : [];
        setMessage("error", refreshed
          ? SHARE_COPY.settingsConflict
          : SHARE_COPY.settingsConflictReloadFailed);
        return { kind: "conflict", refreshed, changedFields };
      }
      if (status === 410) {
        if (before) replaceShare(shareId, { ...before, status: "revoked" });
        await refreshWithScope(scope);
        if (!isCurrent(scope)) return { kind: "stale" };
        setMessage("error", SHARE_COPY.settingsGone);
        return { kind: "gone" };
      }
      return { kind: "failed", message: SHARE_COPY.settingsUnconfirmed(shareErrorMessage(cause)) };
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy `saveAi` (:557-603) — its own `expected_revision` family (ai_revision). */
  async function saveAi(shareId: string, payload: ShareAiPayload): Promise<EditorSaveOutcome> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || loading.value || submitting.value) return { kind: "stale" };
    const before = findShare(shareId);
    submitting.value = true;
    setMessage("error", "");
    try {
      const result = await client.updateAi(mode.value, targetId.value, shareId, payload);
      if (!isCurrent(scope)) return { kind: "stale" };
      const updated = mergedShareFrom(result);
      if (!updated) return { kind: "failed", message: SHARE_COPY.aiFailed(SHARE_COPY.settingsMissingShare) };
      replaceShare(shareId, updated);
      setMessage("status", SHARE_COPY.aiSaved);
      return { kind: "saved" };
    } catch (cause) {
      if (!isCurrent(scope)) return { kind: "stale" };
      const status = httpStatusOf(cause);
      if (status === 409) {
        const refreshed = await refreshWithScope(scope);
        if (!isCurrent(scope)) return { kind: "stale" };
        const after = findShare(shareId);
        const changedFields = before && after ? diffShareAi(before, after) : [];
        setMessage("error", SHARE_COPY.aiConflict);
        return { kind: "conflict", refreshed, changedFields };
      }
      if (status === 410) return { kind: "failed", message: SHARE_COPY.aiGone };
      return { kind: "failed", message: SHARE_COPY.aiFailed(shareErrorMessage(cause)) };
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy folder-selection save (:763-795) — content_revision + delta copy. */
  async function saveSelection(shareId: string, payload: ShareSelectionPayload): Promise<SelectionOutcome> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || submitting.value || loading.value || !folderVideosLoaded.value) {
      return { kind: "stale" };
    }
    const before = findShare(shareId);
    submitting.value = true;
    setMessage("error", "");
    try {
      const result = await client.updateSelection(mode.value, targetId.value, shareId, payload);
      if (!isCurrent(scope)) return { kind: "stale" };
      const added = (result.share?.changes?.added ?? 0) - (before?.changes?.added ?? 0);
      const removed = (result.share?.changes?.removed ?? 0) - (before?.changes?.removed ?? 0);
      setMessage("status", SHARE_COPY.selectionSaved(added, removed));
      await refreshWithScope(scope);
      return { kind: "saved", added, removed };
    } catch (cause) {
      if (!isCurrent(scope)) return { kind: "stale" };
      const message = SHARE_COPY.selectionFailed(shareErrorMessage(cause));
      setMessage("error", message);
      return { kind: "failed", message };
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy change-notification send (:817-851) — split/dedupe/caps included. */
  async function sendNotification(
    shareId: string,
    changeIds: string[],
    recipientsInput: string,
  ): Promise<NotificationOutcome> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || submitting.value || loading.value) return { kind: "stale" };
    if (!emailAvailable.value) {
      // Legacy bails before any request and keeps the content (:828).
      setMessage("error", SHARE_COPY.notifyNoEmail);
      return { kind: "rejected", message: SHARE_COPY.notifyNoEmail };
    }
    const emails = [...new Set<string>(
      recipientsInput.split(/[\s,;，；]+/).filter(Boolean).map((email) => email.toLowerCase()),
    )];
    const ids = changeIds;
    if (!ids.length || !emails.length || emails.length > 20
      || emails.some((email) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email))) {
      setMessage("error", SHARE_COPY.notifyInvalid);
      return { kind: "rejected", message: SHARE_COPY.notifyInvalid };
    }
    submitting.value = true;
    setMessage("error", "");
    try {
      const result = await client.sendNotification(mode.value, targetId.value, shareId, {
        notification: { change_ids: ids, recipients: emails },
      });
      if (!isCurrent(scope)) return { kind: "stale" };
      const uncertain = result.deliveries.some((delivery) => delivery.status !== "sent");
      setMessage("status", uncertain ? SHARE_COPY.notifyUncertain : SHARE_COPY.notifySent);
      await refreshWithScope(scope);
      return { kind: "sent", uncertain };
    } catch (cause) {
      if (!isCurrent(scope)) return { kind: "stale" };
      const message = SHARE_COPY.notifyFailed(shareErrorMessage(cause));
      setMessage("error", message);
      return { kind: "failed", message };
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy `revokeShare` (:976-993) — optimistic 已取消 row, then re-read. */
  async function revokeShare(shareId: string): Promise<void> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || submitting.value || loading.value) return;
    submitting.value = true;
    setMessage("error", "");
    try {
      await client.revokeShare(mode.value, targetId.value, shareId);
      if (!isCurrent(scope)) return;
      const before = findShare(shareId);
      if (before) replaceShare(shareId, { ...before, status: "revoked", revokedAt: new Date(now()).toISOString() });
      setMessage("status", SHARE_COPY.revokeDone);
      await refreshWithScope(scope);
    } catch (cause) {
      if (isCurrent(scope)) setMessage("error", SHARE_COPY.revokeFailed(shareErrorMessage(cause)));
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  /** Legacy `deleteShare` (:994-1011) — permanent delete removes the row. */
  async function deleteShare(shareId: string): Promise<void> {
    const scope = sessionRevision;
    if (!isCurrent(scope) || submitting.value || loading.value) return;
    submitting.value = true;
    setMessage("error", "");
    try {
      await client.deleteShare(mode.value, targetId.value, shareId);
      if (!isCurrent(scope)) return;
      shares.value = shares.value.filter((row) => String(row.id) !== String(shareId));
      setMessage("status", SHARE_COPY.deleteDone);
      await refreshWithScope(scope);
    } catch (cause) {
      if (isCurrent(scope)) setMessage("error", SHARE_COPY.deleteFailed(shareErrorMessage(cause)));
    } finally {
      if (active.value && scope === sessionRevision) submitting.value = false;
    }
  }

  return {
    active,
    mode,
    targetId,
    targetName,
    loading,
    submitting,
    sharingEnabled,
    emailAvailable,
    shares,
    folderVideos,
    folderVideosLoaded,
    listLoaded,
    errorText,
    statusText,
    createDraft,
    mutationDisabled,
    createDisabled,
    findShare,
    openSession,
    checkTarget,
    dismiss,
    refresh,
    submitCreate,
    saveSettings,
    saveAi,
    saveSelection,
    sendNotification,
    revokeShare,
    deleteShare,
  };
}
