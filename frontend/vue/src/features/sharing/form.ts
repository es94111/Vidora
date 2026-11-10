/**
 * Pure form/validation helpers for the owner share manager. Behaviour and
 * every thrown message are ported 1:1 from frontend/src/share-manager.ts —
 * each function notes its legacy lines. Kept DOM-free so the S01/S02/X26
 * contracts are unit-testable without mounting components.
 *
 * Time rules (X18): `datetime-local` display values convert to the UTC/ISO
 * server contract exactly once (`core/time.fromInputValue`), and an untouched
 * input keeps its original instant byte-for-byte (share-manager.ts:396-397 —
 * including expired dates and DST-fold instants).
 */
import {
  fromInputValue,
  toInputValue,
  type TimezoneId,
} from "../../core/time";
import { SHARE_COPY } from "./copy";
import type {
  ShareCreatePayload,
  ShareFolderVideo,
  ShareManagerItem,
  ShareSettingsPayload,
} from "./types";

/** share-manager.ts:127-130 — password handling modes of the settings form. */
export type PasswordMode = "keep" | "change" | "remove";

/** Plain-data mirror of legacy `ShareManagerSettingsFields` (share-manager.ts:107-121). */
export interface ShareSettingsFormValues {
  label: string;
  passwordMode: PasswordMode;
  password: string;
  /** Current `datetime-local` display value (display zone, X18). */
  expiresInput: string;
  /** The display value captured when editing began; equality means "untouched". */
  initialExpiryInput: string;
  maxViewsInput: string;
  allowedEmailsInput: string;
  watermarkEnabled: boolean;
  watermarkText: string;
  subtitlesEnabled: boolean;
  allowChapters: boolean;
}

/** Plain-data mirror of legacy `#shareCreateForm` (static/index.html:701-726). */
export interface ShareCreateFormValues {
  label: string;
  password: string;
  expiresInput: string;
  maxViewsInput: string;
  allowedEmailsInput: string;
  watermarkEnabled: boolean;
  watermarkText: string;
  subtitlesEnabled: boolean;
  allowChapters: boolean;
  /** Folder mode only — the checked picker ids in legacy `values()` order. */
  videoIds: string[];
}

/** share-manager.ts:371-375 — split, de-dup, lowercase, validate ≤20 addresses. */
export function parseAllowedEmails(value: string): string[] {
  const emails = [...new Set<string>(
    value.split(/[\s,;，；]+/).filter(Boolean).map((email) => email.toLowerCase()),
  )];
  if (emails.length > 20 || emails.some((email) => !/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email))) {
    throw new Error(SHARE_COPY.emailsInvalid);
  }
  return emails;
}

/** share-manager.ts:376-379 — blank clears the limit; otherwise 1–1,000,000. */
export function parseViewLimit(value: string): number | null {
  const max = value.trim();
  if (max && (!/^\d+$/.test(max) || !Number.isSafeInteger(Number(max)) || Number(max) < 1 || Number(max) > 1000000)) {
    throw new Error(SHARE_COPY.viewLimitInvalid);
  }
  return max ? Number(max) : null;
}

/** share-manager.ts:563-569 — Ask AI anonymous limit: blank or 0–1000000. */
export function parseAiLimit(value: string): number | null {
  const raw = value.trim();
  if (raw === "") return null;
  if (!/^\d+$/.test(raw) || Number(raw) > 1000000) {
    throw new Error(SHARE_COPY.aiLimitInvalid);
  }
  return Number(raw);
}

/**
 * share-manager.ts:890-894 — blank means "no limit"; otherwise the display
 * input converts to a UTC ISO instant that must lie in the future.
 */
export function localExpiry(value: string | null | undefined, zone: TimezoneId, now: number): string | null {
  if (!value) return null;
  const iso = fromInputValue(value, zone);
  const date = new Date(iso ?? "");
  if (!iso || !Number.isFinite(date.getTime()) || date.getTime() <= now) {
    throw new Error(SHARE_COPY.expiryInPast);
  }
  return date.toISOString();
}

/** share-manager.ts:359-360 — UTC instant → `datetime-local` display value. */
export function expiryInputValue(value: string | null | undefined, zone: TimezoneId): string {
  return toInputValue(value, zone);
}

/** share-manager.ts:383-384 / :900-901 — shared 80-char guard with legacy copy. */
function assertLabelAndWatermark(label: string, watermark: string): void {
  if (label.length > 80 || watermark.length > 80) throw new Error(SHARE_COPY.labelTooLong);
}

/** share-manager.ts:385-406 — settings PUT body; key set/order matches the legacy literal.
 *  `base` is the row the draft opened with; `current` is the (possibly
 *  refreshed) row now in the list. Only fields the user changed vs `base` come
 *  from the draft — untouched fields keep `current`'s values, so a save (or a
 *  retry after a 409 auto-refresh) never reverts another session's edits
 *  (S02「不自動覆寫其他人的變更」). */
export function buildSettingsPayload(
  base: ShareManagerItem,
  current: ShareManagerItem,
  values: ShareSettingsFormValues,
  zone: TimezoneId,
  now: number,
): ShareSettingsPayload {
  const baseForm = settingsFormFromShare(base, zone);
  const currentForm = settingsFormFromShare(current, zone);
  const pick = <K extends keyof ShareSettingsFormValues>(key: K): ShareSettingsFormValues[K] =>
    values[key] !== baseForm[key] ? values[key] : currentForm[key];
  const label = pick("label").trim();
  const watermark = pick("watermarkText").trim() || SHARE_COPY.watermarkDefault;
  assertLabelAndWatermark(label, watermark);
  const payload: ShareSettingsPayload = {
    expected_settings_revision: current.settingsRevision ?? 0,
    label,
    max_views: parseViewLimit(pick("maxViewsInput")),
    allowed_emails: parseAllowedEmails(pick("allowedEmailsInput")),
    watermark_enabled: pick("watermarkEnabled"),
    watermark_text: watermark,
    subtitles_enabled: pick("subtitlesEnabled"),
    allow_chapters: pick("allowChapters"),
  };
  // Keep untouched instants exact, including expired dates and the repeated
  // hour at a DST change (share-manager.ts:396-397).
  if (values.expiresInput !== values.initialExpiryInput) {
    payload.expires_at = localExpiry(values.expiresInput, zone, now);
  }
  if (values.passwordMode === "change") {
    const password = values.password;
    if (password.length < 8 || password.length > 128) throw new Error(SHARE_COPY.passwordSettingsInvalid);
    payload.password = password;
  } else if (values.passwordMode === "remove") {
    payload.password = "";
  } else if (values.passwordMode !== "keep") {
    throw new Error(SHARE_COPY.passwordModeInvalid);
  }
  return payload;
}

export function settingsFormFromShare(share: ShareManagerItem, zone: TimezoneId): ShareSettingsFormValues {
  const expiresInput = expiryInputValue(share.expiresAt, zone);
  return {
    label: share.label ?? "",
    passwordMode: "keep",
    password: "",
    expiresInput,
    initialExpiryInput: expiresInput,
    maxViewsInput: share.maxViews == null ? "" : String(share.maxViews),
    allowedEmailsInput: (share.allowedEmails ?? []).join("\n"),
    watermarkEnabled: share.watermarkEnabled ?? false,
    watermarkText: share.watermarkText || SHARE_COPY.watermarkDefault,
    subtitlesEnabled: share.subtitlesEnabled ?? false,
    allowChapters: share.allowChapters ?? false,
  };
}

/** share-manager.ts:896-905 — create POST body; validation order matches legacy. */
export function buildCreatePayload(
  values: ShareCreateFormValues,
  options: { folderMode: boolean; zone: TimezoneId; now: number },
): ShareCreatePayload {
  const password = values.password;
  if (password && (password.length < 8 || password.length > 128)) throw new Error(SHARE_COPY.passwordInvalid);
  const max = parseViewLimit(values.maxViewsInput);
  const emails = parseAllowedEmails(values.allowedEmailsInput);
  const label = values.label.trim();
  const watermark = values.watermarkText.trim() || SHARE_COPY.watermarkDefault;
  assertLabelAndWatermark(label, watermark);
  return {
    ...(options.folderMode ? { video_ids: values.videoIds } : {}),
    label,
    ...(password ? { password } : {}),
    expires_at: localExpiry(values.expiresInput, options.zone, options.now),
    max_views: max,
    allowed_emails: emails,
    watermark_enabled: values.watermarkEnabled,
    watermark_text: watermark,
    subtitles_enabled: values.subtitlesEnabled,
    allow_chapters: values.allowChapters,
  };
}

/**
 * share-manager.ts:907-910 — the share URL stays the legacy `/s/<token>/`
 * shape (no new normalization, S03): same origin, no query/hash, and the
 * error copy never echoes the path (X16).
 */
export function absoluteShareUrl(path: string, origin: string): string {
  const url = new URL(path, origin);
  if (url.origin !== origin || !/^\/s\/[A-Za-z0-9_-]+\/$/.test(url.pathname) || url.search || url.hash) {
    throw new Error(SHARE_COPY.linkInvalid);
  }
  return url.href;
}

/** share-manager.ts:647-654 — picker duration text (`m:ss` / `h:mm:ss`). */
export function formatPickerDuration(milliseconds: number | null | undefined): string {
  if (typeof milliseconds !== "number" || !Number.isFinite(milliseconds) || milliseconds <= 0) {
    return SHARE_COPY.durationMissing;
  }
  const seconds = Math.floor(milliseconds / 1000);
  const minutes = Math.floor(seconds / 60);
  return minutes >= 60
    ? `${Math.floor(minutes / 60)}:${String(minutes % 60).padStart(2, "0")}:${String(seconds % 60).padStart(2, "0")}`
    : `${minutes}:${String(seconds % 60).padStart(2, "0")}`;
}

/** share-manager.ts:655-657 — translated title wins over the original. */
export function videoDisplayTitle(video: Pick<ShareFolderVideo, "title" | "translatedTitle">): string {
  return String(video.translatedTitle || video.title || SHARE_COPY.defaultVideoTitle);
}

/** share-manager.ts:678 / :736 — playable = has media and not archived anywhere. */
export function isShareableFolderVideo(video: ShareFolderVideo): boolean {
  return Boolean(video.hasMedia && !video.archived && !video.folderArchived);
}

/**
 * share-manager.ts:727-733 — the saved selection order: checked known videos
 * in folder-list order first, then any initially-known-but-missing ids kept in
 * their original order (removed/foreign videos stay members until the server
 * revokes them — S07 ordering, never silently dropped).
 */
export function selectionValues(selectedIds: Iterable<string>, videos: readonly ShareFolderVideo[]): string[] {
  const selected = new Set(selectedIds);
  const known = new Set(videos.map((video) => video.id));
  const result = videos.filter((video) => selected.has(video.id)).map((video) => video.id);
  const seen = new Set(result);
  for (const id of selected) {
    if (!known.has(id) && !seen.has(id)) {
      result.push(id);
      seen.add(id);
    }
  }
  return result;
}

/** share-manager.ts:709 / :718-719 — meta line under each picker title. */
export function pickerMetaText(
  video: Pick<ShareFolderVideo, "durationMs" | "favorite">,
  selected: boolean,
): string {
  return [
    formatPickerDuration(video.durationMs),
    video.favorite ? SHARE_COPY.pickerFavorite : "",
    selected ? "" : SHARE_COPY.pickerUnselected,
  ].filter(Boolean).join(" · ");
}

/** Fields whose remote value changed since the editing base (X12 comparison). */
export function diffShareSettings(
  base: ShareManagerItem,
  remote: ShareManagerItem,
): string[] {
  const changed: string[] = [];
  const check = (key: string, before: unknown, after: unknown): void => {
    if (before !== after) changed.push(key);
  };
  check("label", base.label ?? "", remote.label ?? "");
  check("max_views", base.maxViews, remote.maxViews);
  check("allowed_emails", (base.allowedEmails ?? []).join("\n"), (remote.allowedEmails ?? []).join("\n"));
  check("watermark_enabled", base.watermarkEnabled ?? false, remote.watermarkEnabled ?? false);
  check("watermark_text", base.watermarkText ?? "", remote.watermarkText ?? "");
  check("subtitles_enabled", base.subtitlesEnabled ?? false, remote.subtitlesEnabled ?? false);
  check("allow_chapters", base.allowChapters ?? false, remote.allowChapters ?? false);
  check("expires_at", base.expiresAt ?? "", remote.expiresAt ?? "");
  check("password", base.passwordProtected ?? false, remote.passwordProtected ?? false);
  return changed;
}

/** AI-scope twin of `diffShareSettings` (share-manager.ts:557-601 body keys). */
export function diffShareAi(base: ShareManagerItem, remote: ShareManagerItem): string[] {
  const changed: string[] = [];
  if ((base.allowAi ?? false) !== (remote.allowAi ?? false)) changed.push("allow_ai");
  if (base.aiAnonymousLimit !== remote.aiAnonymousLimit) changed.push("ai_anonymous_limit");
  return changed;
}
