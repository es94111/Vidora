<script setup lang="ts">
/* eslint-disable vue/no-mutating-props -- `service` is the shared update-notice
   service (its refs are owned state); dismissing writes its reconnected flag
   exactly like components/UpdateNoticeBanner.vue does on its own instance. */
/**
 * ShareUpdateNotice — the version/connection notice for the share page
 * (§1.4.6, X15, D03/D04), sharing one update-notice service with the player
 * seams instead of creating a second poller.
 *
 * Copy and behaviour are components/UpdateNoticeBanner.vue verbatim: the
 * notice only informs, never reloads or clears the screen by itself, and
 * refreshing is a user action that first captures the resume envelope.
 */
import { computed, ref, watch, type ComputedRef, type Ref } from "vue";
import type { CollectResumePositions, UpdateNoticeService } from "../../../composables/useUpdateNotice";
import { shareResumeHref } from "./sharePath";

const RESUME_HINT = " 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。";
const OFFLINE_MESSAGE = `服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。${RESUME_HINT}`;
const CHANGED_MESSAGE = "新版已就緒，可繼續使用目前畫面，由你決定何時重新整理；請先儲存尚未提交的編輯。";
const RECONNECTED_MESSAGE = `服務已重新連線；目前畫面與播放位置已保留，不需要立即重新整理。${RESUME_HINT}`;

const props = defineProps<{
  service: UpdateNoticeService | null;
  /** Pre-reload capture seam (X27/D04): the page's live player positions.
   * Null keeps the legacy pages-without-players forget-only refresh. */
  collectPositions?: CollectResumePositions | null;
  /** Folder-share `?resume=<id>` selector (update-notice.ts:299-311); null
   * (single-video shares) rewrites nothing. */
  resumeVideoId?: (() => string | null) | null;
  /** Reload seam (kept injectable for tests). */
  reload?: (() => void) | null;
}>();

const dismissedRevision: Ref<string> = ref("");
const dismissedOffline: Ref<boolean> = ref(false);
const refreshing: Ref<boolean> = ref(false);

const changed: ComputedRef<boolean> = computed(() => {
  const latest = props.service?.latest.value ?? null;
  const baseline = props.service?.baseline.value ?? "";
  return Boolean(latest && latest.revision !== baseline && latest.revision !== dismissedRevision.value);
});
const offline: ComputedRef<boolean> = computed(() => props.service?.disconnected.value === true);
const visible: ComputedRef<boolean> = computed(
  () => (offline.value && !dismissedOffline.value) || changed.value || props.service?.reconnected.value === true,
);
const message: ComputedRef<string> = computed(() => {
  if (offline.value) return OFFLINE_MESSAGE;
  if (changed.value) return CHANGED_MESSAGE;
  return RECONNECTED_MESSAGE;
});

watch(offline, (down) => {
  if (!down) dismissedOffline.value = false;
});

function dismiss(): void {
  dismissedRevision.value = props.service?.latest.value?.revision ?? "";
  dismissedOffline.value = true;
  if (props.service) props.service.reconnected.value = false;
}

async function refresh(): Promise<void> {
  if (refreshing.value) return;
  refreshing.value = true;
  const service = props.service;
  // update-notice.ts:292-322 refresh(): a stale envelope dies first
  // (captureResume also forgets internally), the live positions and the
  // folder-share `?resume=<id>` selector are captured before the reload
  // (D04/X27), and capture trouble never blocks the refresh.
  await service?.forgetResume();
  try {
    const positions = props.collectPositions ? await props.collectPositions() : [];
    const resumeId = props.resumeVideoId ? props.resumeVideoId() : null;
    const target = shareResumeHref(window.location.pathname, resumeId);
    if (target && target !== `${window.location.pathname}${window.location.search}`) {
      window.history.replaceState(null, "", target);
    }
    if (service && positions.length > 0) await service.captureResume(positions);
  } catch {
    /* update-notice.ts:322 — storage/crypto problems never block the refresh. */
  }
  (props.reload ?? ((): void => window.location.reload()))();
}
</script>

<template>
  <section
    v-if="visible"
    class="vidora-update-notice"
    aria-label="Vidora 更新與連線狀態"
    role="status"
    aria-live="polite"
    data-testid="share-update-notice"
    @keydown.stop
  >
    <p>{{ message }}</p>
    <div class="vidora-update-actions">
      <button type="button" :disabled="offline || refreshing" @click="refresh">重新整理頁面</button>
      <button type="button" @click="dismiss">繼續使用目前畫面</button>
    </div>
  </section>
</template>

<style src="../../../components/update-notice.css"></style>
