<script setup lang="ts">
/**
 * WorkspacePage — /workspace（W07：工作區影片庫、導航；計畫 P5、§2.2）.
 *
 * Page-level responsibilities only (§5.1): boot order, the auth gate, and the
 * window-level listeners. The skeleton lives in features/workspace/
 * WorkspaceShell.vue and all data in stores/library.ts.
 *
 * After session verification, the player/library can load in parallel with
 * feature configuration. `#video=` takes precedence over saved selection.
 * Unauthenticated/guest handling
 * is Go's contract (1.4.2): this page only presents the legacy gate copy, it
 * never re-implements authorization. `hashchange` reselects like
 * app.ts:6776-6780 (no router exists or may rewrite the hash — X08/L06), and
 * the beforeunload draft guard keeps the legacy prompt trigger
 * (app.ts:6771-6775) behind the reserved editor/upload probe seam (L09).
 *
 * No-JS fallback (1.4.11): the `<noscript>` block keeps the static workspace
 * copy readable (the empty-state wording from static/index.html:134-135), and
 * the auth gate markup itself is static readable content.
 *
 * X14: this page loads only Vue components — never the legacy app.js.
 */
import { onBeforeUnmount, onMounted, provide, ref } from "vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import BaseToast from "../components/BaseToast.vue";
import UpdateNoticeBanner from "../components/UpdateNoticeBanner.vue";
import WorkspaceShell from "../features/workspace/WorkspaceShell.vue";
import WorkspaceConfirmDialog from "../features/workspace/WorkspaceConfirmDialog.vue";
import { WORKSPACE_CONFIRM, type WorkspaceConfirm } from "../features/workspace/confirmation";
import { createConfirmController } from "../components/confirmation";
import { useLibraryStore, libraryErrorMessage } from "../stores/library";
import { useSessionStore } from "../stores/session";
import { useToast } from "../composables/useToast";
import { isCancelled } from "../api/errors";
import { resolveResumeSourceIdentity } from "../core/playerResume";
import { fingerprintSource, type ResumePosition } from "../core/updateResume";
import { createUpdateNoticeService, type UpdateNoticeService } from "../composables/useUpdateNotice";

const session = useSessionStore();
const library = useLibraryStore();
const toast = useToast();
const confirmation = createConfirmController();
const confirmAction: WorkspaceConfirm = (message, { title, label, destructive = false }) =>
  confirmation.confirm(title, message, label, destructive);
provide(WORKSPACE_CONFIRM, confirmAction);
library.setConfirm(confirmAction);

// One update-notice service shared by the player seam and the notice banner:
// the player's noteUnavailable() must surface on the banner (SharePage pattern).
const updates: UpdateNoticeService | null =
  typeof globalThis.fetch === "function" ? createUpdateNoticeService() : null;
const playerUpdateNotice = updates ? { noteUnavailable: updates.noteUnavailable } : null;

type BootState = "loading" | "gate" | "ready" | "offline";

const bootState = ref<BootState>("loading");
const gateMessage = ref("請使用 Google 帳號登入；新帳號依站台註冊政策加入。");

function onHashChange(): void {
  if (bootState.value !== "ready") return;
  confirmation.settle(false);
  library.handleHashChange();
}

let skipLogoutUnloadPrompt = false;

function reloadAfterLogout(): void {
  skipLogoutUnloadPrompt = true;
  try {
    window.location.reload();
  } catch (cause) {
    skipLogoutUnloadPrompt = false;
    throw cause;
  }
}

function onBeforeUnload(event: BeforeUnloadEvent): void {
  if (skipLogoutUnloadPrompt) {
    skipLogoutUnloadPrompt = false;
    return;
  }
  // app.ts:6771-6775 — unsaved editor work protects the leave (L09).
  if (!library.guardActive()) return;
  event.preventDefault();
  event.returnValue = "";
}

function isTypingTarget(target: EventTarget | null): boolean {
  return target instanceof HTMLElement
    && (target.isContentEditable
      || ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName));
}

/**
 * update-notice.ts:104-124 + :298-318 — the workspace player's pre-reload
 * capture seam for UpdateNoticeBanner: the same-origin `data-playback-source`
 * identity (hashed, X27) with the live `{time, rate, paused}` read. Pages and
 * empty stages return no entries and keep the forget-only refresh (D04).
 */
async function collectPositions(): Promise<ResumePosition[]> {
  const element = document.getElementById("videoPlayer");
  if (!(element instanceof HTMLVideoElement) || element.hidden
    || element.readyState < 1 || !Number.isFinite(element.currentTime)) return [];
  const identity = resolveResumeSourceIdentity(
    element.dataset.playbackSource ?? null,
    element.getAttribute("src"),
    window.location.href,
  );
  if (!identity) return [];
  const source = await fingerprintSource(identity);
  if (!source) return [];
  return [{
    id: element.id,
    source,
    time: Math.max(0, element.currentTime),
    rate: element.playbackRate,
    paused: element.paused,
  }];
}

function onKeydown(event: KeyboardEvent): void {
  // app.ts:5945 — "/" jumps to the library search outside any text field (G20).
  if (event.key !== "/" || event.isComposing || isTypingTarget(event.target)) return;
  event.preventDefault();
  const search = document.getElementById("librarySearch");
  if (search instanceof HTMLInputElement) search.focus();
}

onMounted(async () => {
  window.addEventListener("hashchange", onHashChange);
  window.addEventListener("beforeunload", onBeforeUnload);
  document.addEventListener("keydown", onKeydown);
  await session.load(undefined, { waitForCapabilities: false });
  if (session.status === "idle") return; // the page unmounted during the request
  if (session.status === "error") {
    // app.ts:6828-6832 — connection failure keeps the gate readable.
    bootState.value = "offline";
    gateMessage.value = `Vidora 無法連線：${session.error?.message ?? ""}`;
    return;
  }
  if (!session.isAuthenticated) {
    bootState.value = "gate";
    return;
  }
  bootState.value = "ready";
  const authError = new URLSearchParams(window.location.search).get("auth_error");
  if (authError) {
    // app.ts:6825-6826 — the only auth notice the workspace shows itself.
    toast.show("error", authError === "cancelled" ? "已取消 Google 登入" : "Google 登入未完成");
  }
  try {
    await library.bootstrap();
  } catch (cause) {
    if (!isCancelled(cause)) toast.show("error", libraryErrorMessage(cause));
  }
});

onBeforeUnmount(() => {
  session.clear();
  confirmation.settle(false);
  library.setConfirm(null);
  window.removeEventListener("hashchange", onHashChange);
  window.removeEventListener("beforeunload", onBeforeUnload);
  document.removeEventListener("keydown", onKeydown);
});
</script>

<template>
  <main data-vidora-page="workspace">
    <noscript>
      <p>Vidora 影片學習工作區需要 JavaScript。請啟用後重新整理。</p>
      <p>從影片庫選擇一部影片，或加入新的學習素材。不會自動開啟影片，學習步調由你決定。</p>
    </noscript>

    <section
      id="authGate"
      class="auth-gate"
      :hidden="bootState !== 'gate' && bootState !== 'offline'"
      aria-labelledby="authTitle"
    >
      <div class="auth-card card">
        <span class="brand-mark">v</span>
        <h1 id="authTitle">Vidora 私人影片庫</h1>
        <p id="authMessage">{{ gateMessage }}</p>
        <a id="googleLoginButton" class="primary-button auth-login" href="/login">使用 Google 登入 <span>→</span></a>
        <ThemeToggle />
      </div>
    </section>

    <WorkspaceShell v-if="bootState === 'ready'" :update-notice="playerUpdateNotice" :after-logout="reloadAfterLogout" />
    <WorkspaceConfirmDialog :controller="confirmation" />
    <BaseToast />
    <UpdateNoticeBanner :collect-positions="collectPositions" :service="updates" />
  </main>
</template>

<style src="../components/page-base.css"></style>
<style src="../features/workspace/workspace.css"></style>
