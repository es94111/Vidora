<script setup lang="ts">
/**
 * LoginPage — static/login.html + login.ts 的成員登入（A03–A05）。
 *
 * The flow lives in features/auth/loginFlow (login.ts 逐行為移植); this
 * component owns only the legacy markup/copy and the Turnstile template-ref
 * lifecycle: one widget per mount, callbacks fenced on unmount (A03).
 * 分享登入語意在 ShareLoginPage，不合併（X07）。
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
  pathname: typeof window === "undefined" ? "/login" : window.location.pathname,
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
  requireShare: false,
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
  <main class="auth-gate login-gate" data-vidora-page="login" aria-labelledby="loginTitle">
    <section class="auth-card card">
      <span class="brand-mark">v</span>
      <p class="eyebrow">VIDORA 私人影片庫</p>
      <h1 id="loginTitle">登入你的影片庫</h1>
      <p class="login-copy">請使用 Google 帳號登入。</p>
      <p class="login-error" id="loginError" role="alert" :hidden="!flow.errorVisible.value">{{ flow.errorText.value }}</p>
      <form id="loginForm" ref="formRef" method="post" :action="flow.formAction.value" @submit.prevent="onSubmit">
        <div id="loginChallenge" ref="challengeRef" aria-label="登入安全驗證"></div>
        <button class="primary-button auth-login" id="googleLoginButton" type="submit" :disabled="flow.buttonDisabled.value" :aria-disabled="flow.buttonDisabled.value ? 'true' : 'false'" @click.prevent="onSubmit">使用 Google 登入 <span>→</span></button>
      </form>
      <noscript>登入需要 JavaScript 才能完成安全驗證。</noscript>
      <p class="login-note">還沒有授權嗎？請聯絡管理員，將你的 Google 電子郵件加入允許名單。</p>
      <ThemeToggle />
    </section>
  </main>
</template>

<style src="../components/shell.css"></style>
