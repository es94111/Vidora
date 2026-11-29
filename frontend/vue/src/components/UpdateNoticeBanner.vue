<script setup lang="ts">
/**
 * UpdateNoticeBanner — 版本更新與連線提示（計畫 §1.4.6、X3、D07）。
 *
 * Copy and behaviour are the legacy update-notice.ts ensureNotice/renderNotice
 * verbatim: the notice only informs, it never reloads or clears the screen by
 * itself (斷線不清畫面) — refreshing stays a user action and first captures /
 * forgets the resume envelope like update-notice.ts refresh() does on pages
 * without media. "產品決策：更新提示只做簡短說明，不對使用者顯示版本號。"
 */
import { computed, onBeforeUnmount, onMounted, ref, watch, type ComputedRef, type Ref } from "vue";
import {
  createUpdateNoticeService,
  type CollectResumePositions,
  type UpdateNoticeService,
} from "../composables/useUpdateNotice";

const RESUME_HINT = " 重新整理會嘗試保留播放位置、速度與暫停狀態；請先儲存尚未提交的編輯。";
const OFFLINE_MESSAGE = `服務暫時無法連線，正在重連；目前畫面與播放位置會保留，不會自動重新整理。${RESUME_HINT}`;
const CHANGED_MESSAGE = "新版已就緒，可繼續使用目前畫面，由你決定何時重新整理；請先儲存尚未提交的編輯。";
const RECONNECTED_MESSAGE = `服務已重新連線；目前畫面與播放位置已保留，不需要立即重新整理。${RESUME_HINT}`;

const props = defineProps<{
  /** Pre-reload capture seam (X27/D04): the page's live player positions.
   * Null keeps the legacy pages-without-players forget-only refresh. */
  collectPositions?: CollectResumePositions | null;
  /** Reload seam (kept injectable for tests). */
  reload?: (() => void) | null;
  /** Shared-service seam: a page passes its own service so the player's
   * noteUnavailable() surfaces on this banner (SharePage pattern). */
  service?: UpdateNoticeService | null;
}>();

const service: UpdateNoticeService | null =
  props.service !== undefined
    ? props.service
    : (typeof window !== "undefined" && typeof globalThis.fetch === "function" ? createUpdateNoticeService() : null);

const dismissedRevision: Ref<string> = ref("");
const dismissedOffline: Ref<boolean> = ref(false);
const refreshing: Ref<boolean> = ref(false);

const changed: ComputedRef<boolean> = computed(() => {
  const latest = service?.latest.value ?? null;
  const baseline = service?.baseline.value ?? "";
  return Boolean(latest && latest.revision !== baseline && latest.revision !== dismissedRevision.value);
});
const offline: ComputedRef<boolean> = computed(() => service?.disconnected.value === true);
const visible: ComputedRef<boolean> = computed(
  () => (offline.value && !dismissedOffline.value) || changed.value || service?.reconnected.value === true,
);
const message: ComputedRef<string> = computed(() => {
  if (offline.value) return OFFLINE_MESSAGE;
  if (changed.value) return CHANGED_MESSAGE;
  return RECONNECTED_MESSAGE;
});

// Legacy renderNotice(): every successful check clears the offline dismissal
// when no media reconnect is pending, so a later outage shows again.
watch(offline, (down) => {
  if (!down) dismissedOffline.value = false;
});

function dismiss(): void {
  dismissedRevision.value = service?.latest.value?.revision ?? "";
  dismissedOffline.value = true;
  if (service) service.reconnected.value = false;
}

async function refresh(): Promise<void> {
  if (refreshing.value) return;
  refreshing.value = true;
  // update-notice.ts:292-322 refresh(): forget the stale envelope first
  // (captureResume also forgets internally), then capture the live player
  // positions before the reload (D04/X27). Without a player seam this stays
  // the legacy pages-without-players forget-only path; capture trouble never
  // blocks the refresh.
  await service?.forgetResume();
  try {
    const positions = props.collectPositions ? await props.collectPositions() : [];
    if (service && positions.length > 0) await service.captureResume(positions);
  } catch {
    /* update-notice.ts:322 — storage/crypto problems never block the refresh. */
  }
  (props.reload ?? ((): void => window.location.reload()))();
}

onMounted(() => {
  void service?.checkNow();
});

onBeforeUnmount(() => {
  service?.dispose();
});
</script>

<template>
  <section
    v-if="visible"
    class="vidora-update-notice"
    aria-label="Vidora 更新與連線狀態"
    role="status"
    aria-live="polite"
    @keydown.stop
  >
    <p>{{ message }}</p>
    <div class="vidora-update-actions">
      <button type="button" :disabled="offline || refreshing" @click="refresh">重新整理頁面</button>
      <button type="button" @click="dismiss">繼續使用目前畫面</button>
    </div>
  </section>
</template>

<style src="./update-notice.css"></style>
