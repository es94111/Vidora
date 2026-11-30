<script setup lang="ts">
/**
 * ShareLoginPage — static/share-login.html + login.ts 的分享驗證（A05、A06、X07）。
 *
 * Separate from LoginPage: the endpoint is the share-scoped
 * `/s/<token>/google`, success establishes ONLY the share identity (never a
 * member session — A06), and the destination/return entry is the share page
 * (`#shareLoginBack` → `/s/<token>/`). An invalid share path shows the legacy
 * error and initializes nothing else (login.ts:57-60, no redirect loop).
 */
import { onBeforeUnmount, onMounted, ref, type Ref } from "vue";
import ThemeToggle from "../components/ThemeToggle.vue";
import { createLoginFlow } from "../features/auth/loginFlow";
import { mountTurnstile, type TurnstileController, type TurnstileHandlers } from "../features/auth/turnstile";

const formRef: Ref<HTMLFormElement | null> = ref(null);
const challengeRef: Ref<HTMLDivElement | null> = ref(null);
let challenge: TurnstileController | null = null;

const flow = createLoginFlow({
  fetchImpl: (input, init) => globalThis.fetch(input, init),
  pathname: typeof window === "undefined" ? "" : window.location.pathname,
  search: typeof window === "undefined" ? "" : window.location.search,
  getFormFields: () => {
    const form = formRef.value;
    if (!form) return {};
    const fields: Record<string, string> = {};
    for (const [key, value] of new FormData(form)) {
      if (typeof value === "string") fields[key] = value;
    }
    return fields;
  },
  requireShare: true,
  navigate: (url) => window.location.assign(url),
  mountChallenge: (siteKey, action, handlers: TurnstileHandlers) => {
    const target = challengeRef.value;
    if (!target) {
      // 5.4.5: a missing template ref must be diagnosable, not a `!` crash.
      handlers.onScriptError();
      return;
    }
    challenge?.dispose();
    challenge = mountTurnstile({ target, siteKey, action, handlers });
  },
  resetChallenge: () => challenge?.reset(),
});

function onSubmit(): void {
  flow.submit();
}

function onPageShow(event: PageTransitionEvent): void {
  // login.ts:31-33 — a bfcache restore reloads instead of reviving a dead flow.
  if (event.persisted) window.location.reload();
}

onMounted(() => {
  window.addEventListener("pageshow", onPageShow);
  flow.start();
});

onBeforeUnmount(() => {
  window.removeEventListener("pageshow", onPageShow);
  challenge?.dispose();
  challenge = null;
  flow.dispose();
});
</script>

<template>
  <main class="auth-gate login-gate" data-vidora-page="share-login" aria-labelledby="loginTitle">
    <section class="auth-card card">
      <span class="brand-mark">v</span>
      <p class="eyebrow">VIDORA 分享觀看</p>
      <h1 id="loginTitle">驗證分享觀看權限</h1>
      <p class="login-copy">請使用分享者指定的 Google 帳號。</p>
      <p class="login-error" id="loginError" role="alert" :hidden="!flow.errorVisible.value">{{ flow.errorText.value }}</p>
      <form id="loginForm" ref="formRef" method="post" :action="flow.formAction.value || undefined" @submit.prevent="onSubmit">
        <div id="loginChallenge" ref="challengeRef" aria-label="登入安全驗證"></div>
        <button class="primary-button auth-login" id="googleLoginButton" type="submit" :disabled="flow.buttonDisabled.value" :aria-disabled="flow.buttonDisabled.value ? 'true' : 'false'" @click.prevent="onSubmit">使用 Google 驗證 <span>→</span></button>
      </form>
      <noscript>登入需要 JavaScript 才能完成安全驗證。</noscript>
      <p class="login-note"><a id="shareLoginBack" :href="flow.shareBackHref.value">返回分享頁</a></p>
      <ThemeToggle />
    </section>
  </main>
</template>

<style src="../components/shell.css"></style>
