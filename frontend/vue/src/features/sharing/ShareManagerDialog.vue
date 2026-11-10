<script setup lang="ts">
/**
 * ShareManagerDialog — 擁有者分享管理入口 (legacy `#shareManagerDialog`,
 * static/index.html:688-731 + share-manager.ts `open/refresh/create/init`
 * :853-1046). §5.1 boundary: this owner-side dialog never shares state with
 * the viewer share app — its controller is a private `.ts` module instance.
 *
 * Entry points (W11): the video/folder share buttons in LibraryToolbar open it
 * with the current target; switching the library target while it is open
 * auto-dismisses like legacy `current()` (share-manager.ts:251-258).
 * Copy is transcribed verbatim (copy.ts cites each legacy line) and carries no
 * viewer-facing retention disclosure (AGENTS.md product decision).
 */
import { computed, onBeforeUnmount, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useTimezone } from "../../composables/useTimezone";
import { createSharingClient, type ShareTargetKind, type SharingClient } from "../../api/clients/sharing";
import ShareEditor from "./ShareEditor.vue";
import FolderVideoPicker from "./FolderVideoPicker.vue";
import { SHARE_COPY } from "./copy";
import { buildCreatePayload } from "./form";
import {
  createShareManagerController,
  shareErrorMessage,
  type ShareManagerTarget,
} from "./shareState";

const props = defineProps<{
  open: boolean;
  mode: ShareTargetKind;
  target: ShareManagerTarget | null;
  /** Test seam; production leaves this empty (one shared owner client). */
  client?: SharingClient;
}>();

const emit = defineEmits<{
  close: [];
}>();

const time = useTimezone();

// One stateless client per dialog instance (session data lives in the
// controller's `.ts` module); tests inject a double via the `client` prop.
const controller = createShareManagerController({
  client: props.client ?? createSharingClient(),
  getZone: () => time.zone.value,
  getTargetId: (kind) => (kind === props.mode ? props.target?.id ?? null : null),
});

const {
  errorText,
  statusText,
  targetName,
  shares,
  loading,
  submitting,
  sharingEnabled,
  emailAvailable,
  folderVideos,
  listLoaded,
  createDraft,
} = controller;

const dialogTitle = computed<string>(() =>
  props.mode === "folder" ? SHARE_COPY.titleFolder : SHARE_COPY.titleVideo);

const createButtonText = computed<string>(() => (submitting.value ? SHARE_COPY.creating : SHARE_COPY.createButton));

/** Legacy hides both notices until a list read concluded (:860-861, :1028). */
const showUnavailable = computed<boolean>(() => listLoaded.value && !sharingEnabled.value);
const showEmailUnavailable = computed<boolean>(() =>
  listLoaded.value && props.mode === "folder" && !emailAvailable.value);

const timezoneHelp = computed<string>(() =>
  `依${time.label.value}顯示與輸入；${SHARE_COPY.expiresEmptyHelp}。`);

/* ── lifecycle (legacy `open`/`dismiss`/`init`, :1012-1046) ───────────────── */
let unregisterTimezoneGuard: (() => void) | null = null;

function registerTimezoneGuard(): void {
  unregisterTimezoneGuard?.();
  // share-manager.ts:365-370 — the manager dialog blocks display-zone edits.
  unregisterTimezoneGuard = time.registerChangeGuard(() => {
    controller.errorText.value = SHARE_COPY.timezoneGuardMessage;
    return false;
  });
}

function requestClose(): void {
  controller.dismiss();
  unregisterTimezoneGuard?.();
  unregisterTimezoneGuard = null;
  emit("close");
}

watch(
  () => props.open,
  (open) => {
    if (!open) {
      controller.dismiss();
      unregisterTimezoneGuard?.();
      unregisterTimezoneGuard = null;
      return;
    }
    registerTimezoneGuard();
    if (props.target) {
      void controller.openSession(props.mode, { ...props.target });
    }
  },
  { immediate: true },
);

watch(
  () => [props.mode, props.target?.id] as const,
  () => {
    // Legacy `current()` dismisses when the library selection moves on.
    if (!props.open || !controller.active.value) return;
    if (!controller.checkTarget(props.mode, props.target?.id ?? null)) emit("close");
  },
);

onBeforeUnmount(() => {
  unregisterTimezoneGuard?.();
  unregisterTimezoneGuard = null;
  controller.dismiss();
});

/* ── create form (legacy `create`, :951-974) ──────────────────────────────── */
async function onSubmitCreate(): Promise<void> {
  if (controller.createDisabled()) return;
  let payload;
  try {
    payload = buildCreatePayload(createDraft.value, {
      folderMode: props.mode === "folder",
      zone: time.zone.value,
      now: Date.now(),
    });
  } catch (error) {
    // Legacy surfaces validation verbatim on the global error line (:957).
    errorText.value = shareErrorMessage(error);
    return;
  }
  await controller.submitCreate(payload);
}

/** Legacy `#shareRefreshButton` (:1043) — disabled while a read/write runs. */
function refreshList(): void {
  if (loading.value || submitting.value) return;
  void controller.refresh();
}
</script>

<template>
  <BaseDialog
    :open="open"
    :label="dialogTitle"
    class="share-manager-dialog"
    @request-close="requestClose"
  >
    <p class="share-manager-target">{{ targetName }}</p>
    <p id="shareManagerIntro">{{ SHARE_COPY.intro }}</p>
    <p class="share-manager-error" role="alert" :hidden="!errorText">{{ errorText }}</p>
    <p class="share-manager-status" role="status" aria-live="polite" :hidden="!statusText">{{ statusText }}</p>
    <section
      v-if="showUnavailable"
      class="share-manager-notice"
      aria-labelledby="shareUnavailableTitle"
    >
      <h3 id="shareUnavailableTitle">{{ SHARE_COPY.unavailableTitle }}</h3>
      <p>{{ SHARE_COPY.unavailableBody }}</p>
    </section>
    <p class="share-manager-help">{{ SHARE_COPY.listUrlHelp }}</p>

    <form id="shareCreateForm" @submit.prevent="onSubmitCreate">
      <fieldset id="shareCreateFields" :disabled="controller.createDisabled()">
        <legend>{{ SHARE_COPY.createLegend }}</legend>
        <p class="share-manager-help">{{ SHARE_COPY.createHelp }}</p>
        <section v-if="mode === 'folder'" aria-labelledby="shareFolderSelectionTitle">
          <h3 id="shareFolderSelectionTitle">{{ SHARE_COPY.folderSelectionTitle }}</h3>
          <p class="share-manager-help">{{ SHARE_COPY.folderSelectionHelp }}</p>
          <FolderVideoPicker
            v-model="createDraft.videoIds"
            :videos="folderVideos"
            :disabled="controller.createDisabled()"
            group-label="選擇可分享的影片"
          />
        </section>
        <div class="share-form-grid">
          <label for="shareLabel">
            {{ SHARE_COPY.labelField }}
            <input
              id="shareLabel"
              v-model="createDraft.label"
              type="text"
              maxlength="80"
              :placeholder="SHARE_COPY.labelPlaceholder"
            >
          </label>
          <label for="sharePassword">
            {{ SHARE_COPY.passwordField }}
            <input
              id="sharePassword"
              v-model="createDraft.password"
              type="password"
              minlength="8"
              maxlength="128"
              autocomplete="new-password"
              aria-describedby="sharePasswordHelp"
              data-share-secret="true"
            >
            <small id="sharePasswordHelp">{{ SHARE_COPY.passwordHelp }}</small>
          </label>
          <label for="shareExpires">
            {{ SHARE_COPY.expiresField }}
            <input
              id="shareExpires"
              v-model="createDraft.expiresInput"
              type="datetime-local"
              aria-describedby="shareExpiryHelp shareTimezone"
            >
            <small id="shareExpiryHelp">{{ SHARE_COPY.expiresHelp }}</small>
            <small id="shareTimezone">{{ timezoneHelp }}</small>
          </label>
          <label for="shareMaxViews">
            {{ SHARE_COPY.maxViewsField }}
            <input
              id="shareMaxViews"
              v-model="createDraft.maxViewsInput"
              type="number"
              min="1"
              max="1000000"
              step="1"
              inputmode="numeric"
              :placeholder="SHARE_COPY.maxViewsPlaceholder"
              aria-describedby="shareViewCountHelp"
            >
          </label>
        </div>
        <p id="shareViewCountHelp" class="share-manager-help">{{ SHARE_COPY.viewCountHelp }}</p>
        <label for="shareEmails">
          {{ SHARE_COPY.emailsField }}
          <textarea
            id="shareEmails"
            v-model="createDraft.allowedEmailsInput"
            rows="2"
            :placeholder="SHARE_COPY.emailsPlaceholder"
            aria-describedby="shareEmailHelp"
          ></textarea>
        </label>
        <p id="shareEmailHelp" class="share-manager-help">{{ SHARE_COPY.emailsHelp }}</p>
        <p v-if="showEmailUnavailable" class="share-manager-notice">{{ SHARE_COPY.emailUnavailable }}</p>
        <label class="share-check">
          <input id="shareWatermarkEnabled" v-model="createDraft.watermarkEnabled" type="checkbox">
          {{ SHARE_COPY.watermarkEnabled }}
        </label>
        <label for="shareWatermarkText">
          {{ SHARE_COPY.watermarkTextField }}
          <input
            id="shareWatermarkText"
            v-model="createDraft.watermarkText"
            type="text"
            maxlength="80"
            :disabled="!createDraft.watermarkEnabled"
          >
        </label>
        <label class="share-check">
          <input id="shareSubtitlesEnabled" v-model="createDraft.subtitlesEnabled" type="checkbox">
          {{ SHARE_COPY.subtitlesEnabled }}
        </label>
        <label class="share-check">
          <input id="shareChaptersEnabled" v-model="createDraft.allowChapters" type="checkbox">
          {{ SHARE_COPY.chaptersEnabled }}
        </label>
        <p class="share-manager-help">{{ SHARE_COPY.watermarkHelp }}</p>
        <button id="shareCreateButton" class="share-primary" type="submit" :disabled="controller.createDisabled()">
          {{ createButtonText }}
        </button>
      </fieldset>
    </form>

    <section aria-labelledby="shareListTitle">
      <div class="share-manager-list-heading">
        <h3 id="shareListTitle">{{ SHARE_COPY.listTitle }}</h3>
        <button id="shareRefreshButton" type="button" :disabled="loading || submitting" @click="refreshList">
          {{ SHARE_COPY.refreshButton }}
        </button>
      </div>
      <p class="share-manager-help">{{ SHARE_COPY.listHelp }}</p>
      <div class="share-link-list">
        <p v-if="shares.length === 0" class="share-manager-help">{{ SHARE_COPY.listEmpty }}</p>
        <ShareEditor
          v-for="share in shares"
          :key="share.id"
          :share="share"
          :folder-mode="mode === 'folder'"
          :videos="folderVideos"
          :controller="controller"
        />
      </div>
    </section>
  </BaseDialog>
</template>

<style src="./sharing.css"></style>
