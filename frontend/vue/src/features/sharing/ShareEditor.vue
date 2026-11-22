<script setup lang="ts">
/**
 * ShareEditor — one owner share-link card (legacy `renderList` card body +
 * `linkControls`/`generalSettings`/`aiSettings`/`folderSelectionEditor`/
 * `changeHistory`/actions, share-manager.ts:278-355, :381-556, :557-645,
 * :763-851, :907-949). Folder links render a summary until opened for editing.
 *
 * S02/X12 delta (mandated): section drafts survive a 409/network failure and
 * remote refreshes; the base snapshot is kept separately so the card can
 * *compare* what changed elsewhere (`remote…Changes`) and the 儲存 button is
 * the explicit retry. 「放棄草稿並重新載入」 re-syncs a draft on request.
 * Legacy equivalence kept: save success collapses the settings section and
 * focuses its summary (`focusSettings`, share-manager.ts:401-403/:425-426).
 *
 * X16: the settings password clears after every network attempt (legacy
 * `fields.clearPassword()` finally, :448), when the section collapses (:553)
 * and with the draft reset; `share.path` is display/copy only.
 */
import { computed, nextTick, ref, watch, type Ref } from "vue";
import { useTimezone } from "../../composables/useTimezone";
import FolderVideoPicker from "./FolderVideoPicker.vue";
import {
  SHARE_COPY,
  SHARE_SETTING_FIELD_LABELS,
  shareDeliveryLabel,
  shareStatusLabel,
} from "./copy";
import {
  absoluteShareUrl,
  buildSettingsPayload,
  diffShareAi,
  diffShareSettings,
  parseAiLimit,
  settingsFormFromShare,
  type PasswordMode,
  type ShareSettingsFormValues,
} from "./form";
import { shareErrorMessage, type ShareManagerController } from "./shareState";
import type { ShareChange, ShareFolderVideo, ShareManagerItem, ShareSettingsPayload } from "./types";

const props = defineProps<{
  share: ShareManagerItem;
  folderMode: boolean;
  manageFolderLink?: boolean;
  videos: ShareFolderVideo[];
  controller: ShareManagerController;
}>();

const emit = defineEmits<{ manage: [shareId: string] }>();

const time = useTimezone();
const controller = props.controller;
const emailAvailable = controller.emailAvailable;
const folderVideosLoaded = controller.folderVideosLoaded;
const folderSummary = computed(() => props.folderMode && !props.manageFolderLink);
const linkName = computed(() => props.share.label || SHARE_COPY.unnamedLink);

const timezoneHelp = computed<string>(() =>
  `依${time.label.value}顯示與輸入；${SHARE_COPY.expiresEmptyHelp}。`);

/* ── link controls (share-manager.ts:907-949) ─────────────────────────────── */
const copyBusy = ref(false);
const manualUrlVisible = ref(false);
const urlInput: Ref<HTMLInputElement | null> = ref(null);

const shareUrl = computed<string>(() => {
  if (!props.share.path) return "";
  try {
    return absoluteShareUrl(props.share.path, window.location.origin);
  } catch {
    return "";
  }
});

const linkProblem = computed<string>(() => {
  if (!props.share.path) return SHARE_COPY.linkUnavailable;
  return shareUrl.value ? "" : SHARE_COPY.linkInvalid;
});

const urlAriaLabel = computed(() => `${linkName.value}的分享網址`);

async function copyUrl(event: MouseEvent): Promise<void> {
  const url = shareUrl.value;
  const button = event.currentTarget;
  if (!url || copyBusy.value || !(button instanceof HTMLButtonElement)) return;
  const isCurrentButton = () => button.isConnected && !button.closest("[hidden]") && shareUrl.value === url;
  copyBusy.value = true;
  try {
    let copied = false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(url);
        copied = true;
      }
    } catch {
      // Fall back to a selected read-only field when clipboard access fails.
    }
    if (!isCurrentButton()) return;
    if (!copied) {
      if (folderSummary.value) {
        manualUrlVisible.value = true;
        await nextTick();
      }
      const input = urlInput.value;
      if (!input || !isCurrentButton()) return;
      input.focus();
      input.select();
      try {
        copied = Boolean(document.execCommand?.("copy"));
      } catch {
        copied = false;
      }
    }
    controller.statusText.value = copied ? SHARE_COPY.copyDone : SHARE_COPY.copyFailed;
  } finally {
    copyBusy.value = false;
  }
}

/* ── general settings (:381-556) ──────────────────────────────────────────── */
const settingsStatus = ref("");
const settingsDetails: Ref<HTMLDetailsElement | null> = ref(null);
const settingsPassword: Ref<HTMLInputElement | null> = ref(null);
const settingsDraft: Ref<ShareSettingsFormValues> = ref(settingsFormFromShare(props.share, time.zone.value));
const settingsBase: Ref<ShareManagerItem> = ref(props.share);

function resetSettingsDraft(): void {
  settingsDraft.value = settingsFormFromShare(props.share, time.zone.value);
  settingsBase.value = props.share;
  settingsStatus.value = "";
}

watch(() => props.share.id, resetSettingsDraft);

const remoteSettingsChanges = computed<string[]>(() => diffShareSettings(settingsBase.value, props.share));

const settingsDirty = computed<boolean>(() => {
  const draft = settingsDraft.value;
  const base = settingsFormFromShare(settingsBase.value, time.zone.value);
  return draft.label !== base.label
    || draft.maxViewsInput !== base.maxViewsInput
    || draft.allowedEmailsInput !== base.allowedEmailsInput
    || draft.expiresInput !== draft.initialExpiryInput
    || draft.passwordMode !== "keep"
    || draft.password !== "";
});

const settingsComparison = computed<string>(() => {
  const labels = remoteSettingsChanges.value
    .map((key) => SHARE_SETTING_FIELD_LABELS[key] ?? key)
    .join("、");
  return labels ? SHARE_COPY.settingsChangedElsewhere(labels) : "";
});

function clearPassword(): void {
  // share-manager.ts:550-555 — value cleared, mode back to 保持, field hidden.
  settingsDraft.value.password = "";
  settingsDraft.value.passwordMode = "keep";
}

function onPasswordModeChange(): void {
  // share-manager.ts:538-542 — switching modes always empties the input.
  settingsDraft.value.password = "";
  if (settingsDraft.value.passwordMode === "change") void nextTick(() => settingsPassword.value?.focus());
}

function collapseSettings(): void {
  // share-manager.ts:552 — 收合設定 clears the password and moves focus back.
  clearPassword();
  if (settingsDetails.value) settingsDetails.value.open = false;
  focusSettings();
}

const passwordModeOptions = computed<Array<{ value: PasswordMode; text: string }>>(() => [
  {
    value: "keep",
    text: props.share.passwordProtected
      ? SHARE_COPY.passwordModeKeepProtected
      : SHARE_COPY.passwordModeKeepOpen,
  },
  { value: "change", text: SHARE_COPY.passwordModeChange },
  { value: "remove", text: SHARE_COPY.passwordModeRemove },
]);

function focusSettings(): void {
  settingsDetails.value?.querySelector("summary")?.focus();
}

function onSettingsToggle(): void {
  // share-manager.ts:553 — collapsing the section clears the password draft.
  if (!settingsDetails.value?.open) clearPassword();
}

async function saveGeneral(): Promise<void> {
  if (controller.mutationDisabled()) return; // legacy `updateControls` gate
  let payload: ShareSettingsPayload;
  try {
    // S02: only fields changed vs settingsBase come from the draft; untouched
    // fields follow the refreshed row (buildSettingsPayload merge rule).
    payload = buildSettingsPayload(settingsBase.value, props.share, settingsDraft.value, time.zone.value, Date.now());
  } catch (error) {
    settingsStatus.value = shareErrorMessage(error);
    return;
  }
  settingsStatus.value = SHARE_COPY.settingsSaving;
  const outcome = await controller.saveSettings(props.share.id, payload);
  clearPassword(); // legacy finally (:448)
  switch (outcome.kind) {
    case "saved":
      settingsStatus.value = "";
      resetSettingsDraft();
      if (settingsDetails.value) settingsDetails.value.open = false; // renderList rebuilt collapsed
      focusSettings();
      break;
    case "conflict":
      // X12/S02: the draft stays; the comparison line + 儲存 offer compare/retry.
      settingsStatus.value = "";
      focusSettings();
      break;
    case "gone":
      settingsStatus.value = "";
      break;
    case "failed":
      settingsStatus.value = outcome.message;
      break;
    case "stale":
      break;
  }
}

/* ── Ask AI settings (:557-645) ───────────────────────────────────────────── */
const aiStatus = ref("");
const aiLimitField: Ref<HTMLInputElement | null> = ref(null);
const aiAllow = ref(Boolean(props.share.allowAi));
const aiLimitInput = ref(props.share.aiAnonymousLimit == null ? "" : String(props.share.aiAnonymousLimit));
const aiBase: Ref<ShareManagerItem> = ref(props.share);

function resetAiDraft(): void {
  aiAllow.value = Boolean(props.share.allowAi);
  aiLimitInput.value = props.share.aiAnonymousLimit == null ? "" : String(props.share.aiAnonymousLimit);
  aiBase.value = props.share;
  aiStatus.value = "";
}

watch(() => props.share.id, resetAiDraft);

const aiEditable = computed<boolean>(() =>
  !props.share.revokedAt && props.share.status !== "revoked" && props.share.status !== "expired");

const remoteAiChanges = computed<string[]>(() => diffShareAi(aiBase.value, props.share));

const aiDirty = computed<boolean>(() =>
  aiAllow.value !== Boolean(aiBase.value.allowAi)
  || aiLimitInput.value !== (aiBase.value.aiAnonymousLimit == null ? "" : String(aiBase.value.aiAnonymousLimit)));

const aiComparison = computed<string>(() => {
  const labels = remoteAiChanges.value
    .map((key) => SHARE_SETTING_FIELD_LABELS[key] ?? key)
    .join("、");
  return labels ? SHARE_COPY.aiChangedElsewhere(labels) : "";
});

const aiUsageText = computed<string>(() => {
  const used = Math.max(0, props.share.aiAnonymousUsed ?? 0); // legacy `used || 0`
  const limit = props.share.aiAnonymousLimit;
  return limit == null
    ? SHARE_COPY.aiUsageNoLimit(used)
    : SHARE_COPY.aiUsageRemaining(used, Math.max(0, limit - used));
});

async function saveAi(): Promise<void> {
  if (controller.mutationDisabled()) return;
  let limit: number | null;
  try {
    limit = parseAiLimit(aiLimitInput.value);
  } catch (error) {
    aiStatus.value = shareErrorMessage(error);
    aiLimitField.value?.focus();
    return;
  }
  // share-manager.ts:569-571 — the note shows and the save still proceeds.
  aiStatus.value = !aiAllow.value && limit !== null ? SHARE_COPY.aiUncheckedNote : "";
  // S02: only fields changed vs aiBase come from the draft; untouched fields
  // follow the refreshed row (same merge rule as the general settings).
  const baseLimitInput = aiBase.value.aiAnonymousLimit == null ? "" : String(aiBase.value.aiAnonymousLimit);
  const currentLimitInput = props.share.aiAnonymousLimit == null ? "" : String(props.share.aiAnonymousLimit);
  const outcome = await controller.saveAi(props.share.id, {
    allow_ai: aiAllow.value !== Boolean(aiBase.value.allowAi) ? aiAllow.value : Boolean(props.share.allowAi),
    ai_anonymous_limit: aiLimitInput.value !== baseLimitInput
      ? limit
      : parseAiLimit(currentLimitInput),
    expected_revision: props.share.aiRevision,
  });
  switch (outcome.kind) {
    case "saved":
      resetAiDraft();
      break;
    case "conflict":
      // Draft kept (X12/S02); the comparison line explains the divergence.
      aiStatus.value = aiComparison.value;
      break;
    case "failed":
      aiStatus.value = outcome.message;
      break;
    case "stale":
      break;
  }
}

/* ── folder selection editor (:763-795) ───────────────────────────────────── */
const selectionDraft = ref<string[]>([...(props.share.videoIds ?? [])]);
const selectionBase = ref<string[]>([...(props.share.videoIds ?? [])]);

function resetSelectionDraft(): void {
  selectionDraft.value = [...(props.share.videoIds ?? [])];
  selectionBase.value = [...(props.share.videoIds ?? [])];
}

watch(() => props.share.id, resetSelectionDraft);

const selectionDirty = computed<boolean>(() =>
  selectionDraft.value.join("\n") !== selectionBase.value.join("\n"));

const selectionRemoteChanged = computed<boolean>(() =>
  (props.share.videoIds ?? []).join("\n") !== selectionBase.value.join("\n"));

async function saveSelection(): Promise<void> {
  if (controller.mutationDisabled() || !folderVideosLoaded.value) return;
  // S02: merge the draft's delta onto the refreshed row — untouched items
  // follow the remote (its removals apply), user additions keep the picker's
  // order (missing ids included, :727-733), remote additions append last.
  const userAdds = new Set(selectionDraft.value.filter((id) => !selectionBase.value.includes(id)));
  const userRemoves = new Set(selectionBase.value.filter((id) => !selectionDraft.value.includes(id)));
  const current = props.share.videoIds ?? [];
  const currentSet = new Set(current);
  const merged = selectionDraft.value.filter((id) => {
    if (userAdds.has(id)) return true;
    if (userRemoves.has(id)) return false;
    return currentSet.has(id);
  });
  for (const id of current) {
    if (!selectionBase.value.includes(id) && !merged.includes(id)) merged.push(id);
  }
  const outcome = await controller.saveSelection(props.share.id, {
    video_ids: merged,
    expected_revision: props.share.changes?.revision ?? 0, // legacy :783
  });
  if (outcome.kind === "saved") resetSelectionDraft();
  // `failed` keeps the draft (S02); the global line carries the legacy copy.
}

/* ── change history + notifications (:797-851) ────────────────────────────── */
const notifyChecked: Ref<Set<string>> = ref(new Set<string>());
const recipientsInput = ref("");

function toggleChange(changeId: string, checked: boolean): void {
  const next = new Set(notifyChecked.value);
  if (checked) next.add(changeId);
  else next.delete(changeId);
  notifyChecked.value = next;
}

async function sendNotification(): Promise<void> {
  if (controller.mutationDisabled()) return;
  const outcome = await controller.sendNotification(
    props.share.id,
    [...notifyChecked.value],
    recipientsInput.value,
  );
  if (outcome.kind === "sent") {
    // Legacy `renderList` after the successful send reset both controls (:845).
    notifyChecked.value = new Set<string>();
    recipientsInput.value = "";
  }
  // rejected/failed keep every input (content preserved, :828/:847).
}

/* ── facts (:275-302) ─────────────────────────────────────────────────────── */
function formatDate(value: string | null | undefined): string {
  return time.format(value, { withZone: true, empty: SHARE_COPY.notSet });
}

const viewsText = computed<string>(() =>
  `${Number(props.share.viewCount ?? 0)} / ${props.share.maxViews == null ? SHARE_COPY.noLimit : props.share.maxViews}`);

const emailsFact = computed<string>(() => {
  const emails = props.share.allowedEmails ?? [];
  return emails.length ? emails.join("、") : SHARE_COPY.emailsUnlimited;
});

const aiFact = computed<string>(() => {
  if (!props.share.allowAi) return SHARE_COPY.aiClosed;
  const limit = props.share.aiAnonymousLimit;
  if (limit == null) return SHARE_COPY.aiOpenNoAnon;
  return SHARE_COPY.aiOpenRemaining(Math.max(0, limit - (props.share.aiAnonymousUsed ?? 0)));
});

const dailyRows = computed(() => props.share.dailyViews.map((row) =>
  SHARE_COPY.dailyRow(row.day, row.views ?? 0)));

const recentRows = computed(() => props.share.recentViews.map((row) =>
  `${formatDate(row.startedAt)} · ${row.email || SHARE_COPY.recentGuest}`));

const changesCountsText = computed<string>(() => SHARE_COPY.changesCounts(
  props.share.changes?.added ?? 0,
  props.share.changes?.removed ?? 0,
));

function changeRowText(change: ShareChange): string {
  return SHARE_COPY.changeRow(
    formatDate(change.createdAt),
    change.action === "added" ? SHARE_COPY.changeAdded : SHARE_COPY.changeRemoved,
    change.title || SHARE_COPY.changeFallbackTitle,
  );
}

function onChangeToggle(changeId: string, event: Event): void {
  const control = event.currentTarget;
  if (control instanceof HTMLInputElement) toggleChange(changeId, control.checked);
}

/* ── actions (:318-355) ───────────────────────────────────────────────────── */
const confirmAction = ref<"" | "revoke" | "delete">("");
const dangerSection = ref<HTMLElement | null>(null);
const activeLink = computed<boolean>(() => !props.share.revokedAt && props.share.status !== "revoked");

const deleteWarning = computed<string>(() => SHARE_COPY.deleteConfirm(
  props.share.status === "active" ? SHARE_COPY.deleteConfirmActive : "",
));

function mutationBlocked(): boolean {
  return controller.mutationDisabled();
}

watch(() => props.manageFolderLink, (managing) => {
  if (managing) {
    if (!settingsDirty.value) resetSettingsDraft();
    if (!aiDirty.value) resetAiDraft();
    if (!selectionDirty.value) resetSelectionDraft();
  } else {
    clearPassword();
    confirmAction.value = "";
    manualUrlVisible.value = false;
  }
});

function requestConfirmation(action: "revoke" | "delete"): void {
  confirmAction.value = action;
  if (props.folderMode) void nextTick(() => dangerSection.value?.querySelector<HTMLElement>(".share-keep-link")?.focus());
}

function clearConfirmation(): void {
  confirmAction.value = "";
  if (props.folderMode) dangerSection.value?.querySelector<HTMLElement>("summary")?.focus();
}

async function confirmRevoke(): Promise<void> {
  clearConfirmation();
  await controller.revokeShare(props.share.id); // S13: list state follows below
}

async function confirmDelete(): Promise<void> {
  clearConfirmation();
  await controller.deleteShare(props.share.id);
}
</script>

<template>
  <article
    class="share-link-card"
    :class="{ 'folder-share-summary': folderSummary, 'folder-share-detail': manageFolderLink }"
    :data-share-id="folderMode ? share.id : undefined"
  >
    <div class="share-link-heading">
      <h3 v-if="manageFolderLink" tabindex="-1" data-folder-share-heading>{{ linkName }}</h3>
      <h4 v-else>{{ linkName }}</h4>
      <span class="share-link-status" :data-status="share.status">{{ shareStatusLabel(share.status) }}</span>
    </div>

    <template v-if="folderSummary">
      <p class="folder-share-link-meta">
        <span>{{ SHARE_COPY.folderLinkVideos(share.videoIds?.length ?? 0) }}</span>
        <span>{{ SHARE_COPY.folderLinkViews(share.viewCount ?? 0) }}</span>
      </p>
      <div class="folder-share-link-buttons">
        <button
          v-if="!linkProblem"
          class="outline-button folder-share-copy-button"
          type="button"
          :aria-label="`${SHARE_COPY.copyButton}：${linkName}`"
          :aria-disabled="copyBusy"
          @click="copyUrl"
        >{{ SHARE_COPY.copyButton }}</button>
        <button
          class="outline-button folder-share-manage-button"
          type="button"
          :aria-label="`${SHARE_COPY.folderManageButton}：${linkName}`"
          @click="emit('manage', share.id)"
        >{{ SHARE_COPY.folderManageButton }}</button>
      </div>
    </template>

    <!-- link controls (:907-949) -->
    <div v-if="linkProblem" class="share-link-copy">
      <p class="share-manager-help">{{ linkProblem }}</p>
    </div>
    <div v-else-if="!folderSummary || manualUrlVisible" class="share-link-copy">
      <div class="share-created-copy">
        <label class="share-url-field">
          {{ SHARE_COPY.shareUrlLabel }}
          <input
            ref="urlInput"
            type="text"
            readonly
            :value="shareUrl"
            :aria-label="urlAriaLabel"
          >
        </label>
        <button
          v-if="!folderSummary"
          :class="{ 'outline-button': folderMode }"
          type="button"
          :aria-disabled="copyBusy"
          @click="copyUrl"
        >{{ SHARE_COPY.copyButton }}</button>
      </div>
      <p v-if="!folderSummary && share.status !== 'active'" class="share-manager-help">{{ SHARE_COPY.linkInactive }}</p>
    </div>

    <template v-if="!folderSummary">
      <details v-if="folderMode" class="folder-share-selection" :open="share.status === 'active' && activeLink">
        <summary>{{ SHARE_COPY.selectionLegend }}</summary>
        <fieldset
          class="folder-share-editor"
          :disabled="!activeLink || mutationBlocked() || !folderVideosLoaded"
          :aria-label="SHARE_COPY.selectionLegend"
        >
          <FolderVideoPicker
            v-model="selectionDraft"
            :videos="videos"
            :disabled="!activeLink || mutationBlocked() || !folderVideosLoaded"
          />
          <p v-if="selectionRemoteChanged" class="share-manager-help share-settings-comparison">
            {{ SHARE_COPY.settingsChangedElsewhere(SHARE_COPY.selectionLegend) }}
          </p>
          <div class="share-selection-actions">
            <button
              v-if="selectionDirty || selectionRemoteChanged"
              class="outline-button"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="resetSelectionDraft"
            >{{ SHARE_COPY.settingsResetDraft }}</button>
            <button
              v-if="activeLink"
              class="share-primary"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked() || !folderVideosLoaded"
              @click="saveSelection"
            >{{ SHARE_COPY.selectionSave }}</button>
          </div>
        </fieldset>
      </details>

      <!-- general settings (:381-556) -->
      <details
        ref="settingsDetails"
        class="share-general-settings"
        :data-share-id="share.id"
        @toggle="onSettingsToggle"
      >
        <summary>{{ SHARE_COPY.settingsSummary }}</summary>
        <p v-if="!activeLink" class="share-manager-help">{{ SHARE_COPY.revokedNotice }}</p>
        <fieldset
          v-else
          class="share-settings-fields"
          data-share-mutation="true"
          :disabled="mutationBlocked()"
        >
          <legend>{{ SHARE_COPY.settingsLegend }}</legend>
          <div class="share-form-grid">
            <label class="share-settings-label">
              {{ SHARE_COPY.settingsLabelField }}
              <input v-model="settingsDraft.label" type="text" maxlength="80">
            </label>
            <label class="share-settings-password-mode">
              {{ SHARE_COPY.passwordModeField }}
              <select v-model="settingsDraft.passwordMode" @change="onPasswordModeChange">
                <option
                  v-for="option in passwordModeOptions"
                  :key="option.value"
                  :value="option.value"
                >{{ option.text }}</option>
              </select>
            </label>
            <label v-show="settingsDraft.passwordMode === 'change'" class="share-settings-password">
              {{ SHARE_COPY.passwordNewField }}
              <input
                ref="settingsPassword"
                v-model="settingsDraft.password"
                type="password"
                minlength="8"
                maxlength="128"
                autocomplete="new-password"
                data-share-secret="true"
                :disabled="settingsDraft.passwordMode !== 'change'"
              >
            </label>
            <label class="share-settings-expires">
              {{ SHARE_COPY.expiresField }}
              <input v-model="settingsDraft.expiresInput" type="datetime-local" step="1">
              <small>{{ timezoneHelp }}</small>
            </label>
            <label class="share-settings-max-views">
              {{ SHARE_COPY.maxViewsSettingsField }}
              <input
                v-model="settingsDraft.maxViewsInput"
                type="number"
                min="1"
                max="1000000"
                step="1"
                inputmode="numeric"
              >
            </label>
          </div>
          <label class="share-settings-emails">
            {{ SHARE_COPY.emailsSettingsField }}
            <textarea
              v-model="settingsDraft.allowedEmailsInput"
              rows="2"
              :placeholder="SHARE_COPY.emailsPlaceholder"
            ></textarea>
          </label>
          <p class="share-manager-help">{{ SHARE_COPY.emailsSettingsHelp }}</p>
          <p class="share-manager-help">{{ SHARE_COPY.settingsKeepHelp }}</p>
          <p class="share-manager-help">{{ SHARE_COPY.settingsRightsHelp }}</p>
          <p v-if="settingsComparison" class="share-manager-help share-settings-comparison">{{ settingsComparison }}</p>
          <div class="share-settings-actions">
            <button
              :class="{ 'text-button': folderMode }"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="collapseSettings"
            >{{ SHARE_COPY.settingsClose }}</button>
            <button
              v-if="settingsDirty || remoteSettingsChanges.length > 0"
              :class="{ 'outline-button': folderMode }"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="resetSettingsDraft"
            >{{ SHARE_COPY.settingsResetDraft }}</button>
            <button
              type="button"
              class="share-primary"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="saveGeneral"
            >{{ SHARE_COPY.settingsSave }}</button>
          </div>
          <p v-if="settingsStatus" class="share-settings-status" role="alert">{{ settingsStatus }}</p>
        </fieldset>
      </details>

      <!-- Ask AI settings (:557-645) -->
      <component :is="folderMode ? 'details' : 'section'" class="share-ai-settings">
        <summary v-if="folderMode">{{ SHARE_COPY.aiTitle }}</summary>
        <h5 v-else>{{ SHARE_COPY.aiTitle }}</h5>
        <p v-if="!aiEditable" class="share-manager-help">{{ SHARE_COPY.aiInvalidNotice }}</p>
        <template v-else>
          <label class="share-ai-toggle">
            <input v-model="aiAllow" type="checkbox" :disabled="mutationBlocked()">
            {{ folderMode ? SHARE_COPY.folderAiAllowLabel : SHARE_COPY.aiAllowLabel }}
          </label>
          <label class="share-ai-limit">
            {{ SHARE_COPY.aiLimitField }}
            <input
              ref="aiLimitField"
              v-model="aiLimitInput"
              type="number"
              min="0"
              max="1000000"
              step="1"
              inputmode="numeric"
              :placeholder="SHARE_COPY.aiLimitPlaceholder"
              :disabled="mutationBlocked()"
            >
          </label>
          <p class="share-manager-help">{{ aiUsageText }}</p>
          <p class="share-manager-help">{{ SHARE_COPY.aiHelp }}</p>
          <p v-if="aiComparison" class="share-manager-help share-settings-comparison">{{ aiComparison }}</p>
          <div class="share-ai-actions">
            <button
              v-if="aiDirty || remoteAiChanges.length > 0"
              :class="{ 'outline-button': folderMode }"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="resetAiDraft"
            >{{ SHARE_COPY.settingsResetDraft }}</button>
            <button
              type="button"
              class="share-ai-save"
              :class="{ 'share-primary': folderMode }"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="saveAi"
            >{{ SHARE_COPY.aiSave }}</button>
          </div>
          <p v-if="aiStatus" class="share-manager-help share-ai-status" role="status" aria-live="polite">{{ aiStatus }}</p>
        </template>
      </component>

      <!-- link facts and viewing statistics (:275-316) -->
      <component :is="folderMode ? 'details' : 'div'" class="share-statistics">
        <summary v-if="folderMode">{{ SHARE_COPY.folderStatsSummary }}</summary>
        <dl class="share-link-facts">
          <dt>{{ SHARE_COPY.factViews }}</dt><dd>{{ viewsText }}</dd>
          <template v-if="folderMode">
            <dt>{{ SHARE_COPY.factShareId }}</dt><dd>{{ share.id }}</dd>
          </template>
          <dt>{{ SHARE_COPY.factCreated }}</dt><dd>{{ formatDate(share.createdAt) }}</dd>
          <dt>{{ SHARE_COPY.factExpires }}</dt><dd>{{ share.expiresAt ? formatDate(share.expiresAt) : SHARE_COPY.noLimit }}</dd>
          <dt>{{ SHARE_COPY.factLastView }}</dt><dd>{{ share.lastViewAt ? formatDate(share.lastViewAt) : SHARE_COPY.noViewsYet }}</dd>
          <dt>{{ SHARE_COPY.factPassword }}</dt><dd>{{ share.passwordProtected ? SHARE_COPY.passwordSet : SHARE_COPY.passwordUnset }}</dd>
          <dt>{{ SHARE_COPY.factEmails }}</dt><dd>{{ emailsFact }}</dd>
          <dt>{{ SHARE_COPY.factAi }}</dt><dd>{{ aiFact }}</dd>
          <template v-if="share.revokedAt">
            <dt>{{ SHARE_COPY.factRevoked }}</dt><dd>{{ formatDate(share.revokedAt) }}</dd>
          </template>
        </dl>
        <component :is="folderMode ? 'div' : 'details'" class="share-view-stats">
          <summary v-if="!folderMode">{{ SHARE_COPY.statsSummary }}</summary>
          <p class="share-manager-help">{{ SHARE_COPY.statsHelp }}</p>
          <h5>{{ SHARE_COPY.dailyTitle }}</h5>
          <ul v-if="dailyRows.length" class="share-daily-views">
            <li v-for="row in dailyRows" :key="row">{{ row }}</li>
          </ul>
          <p v-else class="share-manager-help">{{ SHARE_COPY.dailyEmpty }}</p>
          <h5>{{ SHARE_COPY.recentTitle }}</h5>
          <ul v-if="recentRows.length" class="share-recent-views">
            <li v-for="(row, index) in recentRows" :key="index">{{ row }}</li>
          </ul>
          <p v-else class="share-manager-help">{{ SHARE_COPY.recentEmpty }}</p>
        </component>
      </component>

      <!-- change history + notifications (:797-851) -->
      <details v-if="folderMode" class="folder-share-changes">
        <summary>{{ SHARE_COPY.changesSummary }}</summary>
        <p>{{ changesCountsText }}</p>
        <p>{{ SHARE_COPY.changesHelp }}</p>
        <template v-if="share.changeHistory.length">
          <div v-for="change in share.changeHistory" :key="change.id" class="folder-share-change">
            <label class="folder-share-choice">
              <input
                type="checkbox"
                data-share-mutation="true"
                :checked="notifyChecked.has(change.id)"
                :disabled="mutationBlocked()"
                @change="onChangeToggle(change.id, $event)"
              >
              <span>{{ changeRowText(change) }}</span>
            </label>
            <p
              v-for="(delivery, index) in change.deliveries"
              :key="index"
              class="share-manager-help"
            >{{ delivery.recipient }}：{{ shareDeliveryLabel(delivery.status) }}</p>
          </div>
        </template>
        <p v-else>{{ SHARE_COPY.changesEmpty }}</p>
        <label class="share-notify-recipients">
          {{ SHARE_COPY.notifyRecipientsField }}
          <input
            v-model="recipientsInput"
            type="text"
            :placeholder="SHARE_COPY.notifyRecipientsPlaceholder"
            :disabled="!emailAvailable || mutationBlocked()"
          >
        </label>
        <p v-if="!emailAvailable" class="share-manager-help">{{ SHARE_COPY.emailUnavailable }}</p>
        <button
          class="outline-button"
          type="button"
          data-share-mutation="true"
          data-share-email-required="true"
          :disabled="mutationBlocked() || !emailAvailable"
          @click="sendNotification"
        >{{ SHARE_COPY.notifySend }}</button>
      </details>

      <!-- actions (:318-355) -->
      <component :is="folderMode ? 'details' : 'div'" ref="dangerSection" class="share-danger-zone">
        <summary v-if="folderMode">{{ SHARE_COPY.folderDangerSummary }}</summary>
        <div class="share-link-actions">
          <template v-if="confirmAction === ''">
            <button
              v-if="activeLink"
              type="button"
              class="share-danger"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="requestConfirmation('revoke')"
            >{{ SHARE_COPY.revokeButton }}</button>
            <button
              type="button"
              class="share-danger"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="requestConfirmation('delete')"
            >{{ SHARE_COPY.deleteButton }}</button>
          </template>
          <template v-else-if="confirmAction === 'revoke'">
            <p>{{ SHARE_COPY.revokeConfirm }}</p>
            <button
              class="share-keep-link"
              :class="{ 'outline-button': folderMode }"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="clearConfirmation"
            >{{ SHARE_COPY.keepLink }}</button>
            <button
              type="button"
              class="share-danger"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="confirmRevoke"
            >{{ SHARE_COPY.revokeConfirmButton }}</button>
          </template>
          <template v-else>
            <p>{{ deleteWarning }}</p>
            <button
              class="share-keep-link"
              :class="{ 'outline-button': folderMode }"
              type="button"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="clearConfirmation"
            >{{ SHARE_COPY.keepLink }}</button>
            <button
              type="button"
              class="share-danger"
              data-share-mutation="true"
              :disabled="mutationBlocked()"
              @click="confirmDelete"
            >{{ SHARE_COPY.deleteConfirmButton }}</button>
          </template>
        </div>
      </component>
    </template>
  </article>
</template>
