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
 * Folder sharing switches between the link list, creation, and one editor.
 */
import { computed, nextTick, onBeforeUnmount, ref, shallowRef, useId, watch } from "vue";
import BaseDialog from "../../components/BaseDialog.vue";
import { useTimezone } from "../../composables/useTimezone";
import { createSharingClient, type ShareTargetKind, type SharingClient } from "../../api/clients/sharing";
import ShareEditor from "./ShareEditor.vue";
import FolderVideoPicker from "./FolderVideoPicker.vue";
import { SHARE_COPY } from "./copy";
import { buildCreatePayload } from "./form";
import {
  createShareManagerController,
  defaultCreateForm,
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
  folderVideos,
  listLoaded,
  createDraft,
} = controller;

const folderMode = computed(() => props.mode === "folder");
const dialogTitle = computed(() => folderMode.value ? SHARE_COPY.titleFolder : SHARE_COPY.titleVideo);

const createButtonText = computed<string>(() => (submitting.value ? SHARE_COPY.creating : SHARE_COPY.createButton));

const showUnavailable = computed<boolean>(() => listLoaded.value && !sharingEnabled.value);
const displayedStatus = computed(() => statusText.value || (folderMode.value && loading.value ? SHARE_COPY.loading : ""));

const timezoneHelp = computed<string>(() =>
  `依${time.label.value}顯示與輸入；${SHARE_COPY.expiresEmptyHelp}。`);

type FolderView = { kind: "list" } | { kind: "create" } | { kind: "manage"; shareId: string };
const folderView = shallowRef<FolderView>({ kind: "list" });
const managedShareId = computed(() => folderView.value.kind === "manage" ? folderView.value.shareId : null);
const folderCreateFormId = `folder-share-create-${useId()}`;
const scrollArea = ref<HTMLElement | null>(null);
const listHeading = ref<HTMLElement | null>(null);
const startCreateButton = ref<HTMLButtonElement | null>(null);
const createOptions = ref<HTMLDetailsElement | null>(null);
const errorNotice = ref<HTMLElement | null>(null);

function showFolderView(view: FolderView, focusTarget?: () => HTMLElement | null | undefined): void {
  folderView.value = view;
  void nextTick(() => {
    if (!props.open || !controller.active.value || folderView.value !== view || !scrollArea.value) return;
    scrollArea.value.scrollTop = 0;
    const heading = view.kind === "list"
      ? listHeading.value
      : scrollArea.value.querySelector<HTMLElement>("[data-folder-share-heading]");
    (focusTarget?.() ?? heading)?.focus();
  });
}

function linkAction(shareId: string, selector: string): HTMLButtonElement | null | undefined {
  const cards = scrollArea.value?.querySelectorAll<HTMLElement>(".folder-share-summary[data-share-id]");
  const card = Array.from(cards ?? []).find((entry) => entry.dataset.shareId === shareId);
  return card?.querySelector<HTMLButtonElement>(selector);
}

function startFolderCreate(): void {
  if (controller.createDisabled()) return;
  errorText.value = "";
  statusText.value = "";
  showFolderView({ kind: "create" });
}

function cancelFolderCreate(): void {
  if (submitting.value) return;
  createDraft.value = defaultCreateForm();
  errorText.value = "";
  showFolderView({ kind: "list" }, () => startCreateButton.value);
}

function manageFolderLink(shareId: string): void {
  errorText.value = "";
  statusText.value = "";
  showFolderView({ kind: "manage", shareId });
}

function returnToFolderList(): void {
  const shareId = managedShareId.value;
  if (!shareId || submitting.value) return;
  showFolderView({ kind: "list" }, () => linkAction(shareId, ".folder-share-manage-button"));
}

watch(listLoaded, (loaded) => {
  if (loaded && props.open && folderMode.value && !shares.value.length) startFolderCreate();
});

watch(() => managedShareId.value ? controller.findShare(managedShareId.value) : null, (share) => {
  if (!share && managedShareId.value && props.open && controller.active.value) showFolderView({ kind: "list" });
});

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
    folderView.value = { kind: "list" };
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
      folderMode: folderMode.value,
      zone: time.zone.value,
      now: Date.now(),
    });
  } catch (error) {
    // Legacy surfaces validation verbatim on the global error line (:957).
    errorText.value = shareErrorMessage(error);
    if (folderMode.value) {
      if (errorText.value !== SHARE_COPY.labelTooLong && createOptions.value) createOptions.value.open = true;
      void nextTick(() => errorNotice.value?.focus());
    }
    return;
  }
  const outcome = await controller.submitCreate(payload);
  if (!folderMode.value || folderView.value.kind !== "create") return;
  if (outcome.kind === "created") {
    createDraft.value = defaultCreateForm();
    showFolderView({ kind: "list" }, () => linkAction(outcome.shareId, ".folder-share-copy-button")
      ?? linkAction(outcome.shareId, ".folder-share-manage-button"));
  } else if (outcome.kind === "failed") {
    void nextTick(() => errorNotice.value?.focus());
  }
}

function revealInvalidOption(event: Event): void {
  const details = createOptions.value;
  if (folderMode.value && details && event.target instanceof Node && details.contains(event.target)) {
    details.open = true;
  }
}

/** Legacy `#shareRefreshButton` (:1043) — disabled while a read/write runs. */
function refreshList(): void {
  if (loading.value || submitting.value) return;
  if (folderMode.value) statusText.value = "";
  void controller.refresh();
}
</script>

<template>
  <BaseDialog
    :open="open"
    :label="dialogTitle"
    :panel-class="folderMode ? 'folder-share-dialog' : undefined"
    @request-close="requestClose"
  >
    <template v-if="folderMode" #title>
      <div class="folder-share-dialog-heading">
        <h2 class="vidora-dialog-title">{{ dialogTitle }}</h2>
        <p class="share-manager-target">{{ targetName }}</p>
      </div>
    </template>
    <template v-if="!folderMode">
      <p class="share-manager-target">{{ targetName }}</p>
      <p id="shareManagerIntro">{{ SHARE_COPY.intro }}</p>
    </template>
    <div v-if="folderMode && folderView.kind !== 'create'" class="folder-share-navigation">
      <h3 v-if="folderView.kind === 'list'" id="folderShareListTitle" ref="listHeading" tabindex="-1">
        {{ SHARE_COPY.folderListTitle }}
      </h3>
      <button v-else class="text-button" type="button" :disabled="submitting" @click="returnToFolderList">
        {{ SHARE_COPY.folderBackToList }}
      </button>
      <div class="folder-share-navigation-actions">
        <button
          id="shareRefreshButton"
          class="text-button"
          type="button"
          :disabled="loading || submitting"
          @click="refreshList"
        >{{ SHARE_COPY.refreshButton }}</button>
        <button
          v-if="folderView.kind === 'list'"
          ref="startCreateButton"
          class="primary-button"
          type="button"
          :disabled="controller.createDisabled()"
          @click="startFolderCreate"
        >{{ SHARE_COPY.folderCreateTitle }}</button>
      </div>
    </div>
    <div class="share-manager-feedback" :class="{ 'has-feedback': errorText || displayedStatus }">
      <p ref="errorNotice" class="share-manager-error" role="alert" tabindex="-1">{{ errorText }}</p>
      <p class="share-manager-status" role="status" aria-atomic="true">{{ displayedStatus }}</p>
    </div>

    <div ref="scrollArea" :class="{ 'folder-share-scroll': folderMode }">
      <section v-if="showUnavailable" class="share-manager-notice" aria-labelledby="shareUnavailableTitle">
        <h3 id="shareUnavailableTitle">{{ SHARE_COPY.unavailableTitle }}</h3>
        <p>{{ SHARE_COPY.unavailableBody }}</p>
      </section>
      <p v-if="!folderMode" class="share-manager-help">{{ SHARE_COPY.listUrlHelp }}</p>

      <form
        v-if="!folderMode || folderView.kind === 'create'"
        :id="folderMode ? folderCreateFormId : 'shareCreateForm'"
        :class="{ 'folder-share-create': folderMode }"
        @submit.prevent="onSubmitCreate"
        @invalid.capture="revealInvalidOption"
      >
        <h3 v-if="folderMode" id="folderShareCreateTitle" tabindex="-1" data-folder-share-heading>
          {{ SHARE_COPY.folderCreateTitle }}
        </h3>
        <fieldset
          id="shareCreateFields"
          :disabled="controller.createDisabled()"
          :aria-labelledby="folderMode ? 'folderShareCreateTitle' : undefined"
        >
          <legend v-if="!folderMode">{{ SHARE_COPY.createLegend }}</legend>
          <p v-if="!folderMode" class="share-manager-help">{{ SHARE_COPY.createHelp }}</p>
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
          <details ref="createOptions" class="share-create-options">
            <summary>觀看限制與安全性（選填）</summary>
            <div class="share-create-options-body">
              <p class="share-manager-help">不設定限制時，任何取得連結的人都可以觀看。</p>
              <div class="share-form-grid">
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
                  <small v-if="folderMode" id="shareViewCountHelp">{{ SHARE_COPY.viewCountHelp }}</small>
                </label>
              </div>
              <p v-if="!folderMode" id="shareViewCountHelp" class="share-manager-help">{{ SHARE_COPY.viewCountHelp }}</p>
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
            </div>
          </details>
          <section v-if="folderMode" class="folder-share-create-selection" aria-labelledby="shareFolderSelectionTitle">
            <div>
              <h4 id="shareFolderSelectionTitle">{{ SHARE_COPY.folderSelectionTitle }}</h4>
              <p class="share-manager-help">{{ SHARE_COPY.folderCreateSelectionHelp }}</p>
            </div>
            <FolderVideoPicker v-model="createDraft.videoIds" :videos="folderVideos" :disabled="controller.createDisabled()" />
          </section>
          <button v-else id="shareCreateButton" class="share-primary" type="submit" :disabled="controller.createDisabled()">
            {{ createButtonText }}
          </button>
        </fieldset>
      </form>

      <section
        :hidden="folderMode && folderView.kind === 'create'"
        :aria-labelledby="folderMode ? (managedShareId ? undefined : 'folderShareListTitle') : 'shareListTitle'"
      >
        <template v-if="!folderMode">
          <div class="share-manager-list-heading">
            <h3 id="shareListTitle">{{ SHARE_COPY.listTitle }}</h3>
            <button id="shareRefreshButton" type="button" :disabled="loading || submitting" @click="refreshList">
              {{ SHARE_COPY.refreshButton }}
            </button>
          </div>
          <p class="share-manager-help">{{ SHARE_COPY.listHelp }}</p>
        </template>
        <div class="share-link-list" :class="{ 'folder-share-link-list': folderMode }">
          <p v-if="!shares.length && (!folderMode || (listLoaded && !loading && !showUnavailable))" class="share-manager-help share-list-empty">
            {{ SHARE_COPY.listEmpty }}
          </p>
          <ShareEditor
            v-for="share in shares"
            :key="share.id"
            :hidden="folderMode && Boolean(managedShareId && managedShareId !== share.id)"
            :share="share"
            :folder-mode="folderMode"
            :manage-folder-link="managedShareId === share.id"
            :videos="folderVideos"
            :controller="controller"
            @manage="manageFolderLink"
          />
        </div>
      </section>
    </div>

    <template v-if="folderMode && folderView.kind === 'create'" #footer>
      <button class="outline-button" type="button" :disabled="submitting" @click="cancelFolderCreate">
        {{ SHARE_COPY.folderCreateCancel }}
      </button>
      <button
        id="shareCreateButton"
        class="primary-button"
        type="submit"
        :form="folderCreateFormId"
        :disabled="controller.createDisabled()"
      >{{ createButtonText }}</button>
    </template>
  </BaseDialog>
</template>

<style src="./sharing.css"></style>
