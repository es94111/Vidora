/**
 * Login / share-login flow (frontend/src/login.ts 的逐行為移植, A03–A06, X07).
 *
 * One flow module backs the two *separate* page components (login.ts served
 * both pages); authorization semantics stay split: the member endpoint is
 * `/auth/google`, the share endpoint is `/s/<token>/google`, and a share login
 * never touches the member session store (A06/X07). Every request keeps the
 * legacy method, headers and body construction byte-for-byte (login.ts:76-93):
 * challenge-on or share → POST (form-urlencoded for member, JSON for share),
 * challenge-off member → GET.
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import type { FetchLike } from "../../api/transport";
import { decodeLoginConfig, decodeLoginResponse } from "./dto";
import type { TurnstileHandlers } from "./turnstile";

/** login.ts:34 — the share login path shape. */
export const SHARE_LOGIN_PATH_PATTERN = /^\/s\/([A-Za-z0-9_-]+)\/login\/?$/;

const SHARE_TOKEN_PATTERN = /^[A-Za-z0-9_-]+$/;

/** login.ts:120-123 — the auth_error copy, verbatim. */
export const AUTH_ERROR_MESSAGES: Readonly<Record<string, string>> = {
  cancelled: "已取消 Google 登入，請重新登入。",
  missing_code: "Google 沒有回傳登入碼，請再試一次。",
};
export const AUTH_ERROR_FALLBACK = "登入未完成，請再試一次。";
export const CHALLENGE_LOAD_ERROR = "登入驗證無法載入，請重新整理後再試。";
export const CONFIG_LOAD_ERROR = "登入驗證設定無法載入，請聯絡管理員。";
export const SUBMIT_FALLBACK_ERROR = "登入失敗，請重試。";
export const SHARE_URL_ERROR = "Google 驗證網址無效，請稍後重試。";
export const INVALID_SHARE_ERROR = "分享連結無效，請從原分享頁重新開啟。";

export interface LoginFlowOptions {
  /** Structural fetch (api/transport FetchLike) so tests inject controlled doubles. */
  fetchImpl: FetchLike;
  /** `window.location.pathname` (login.ts:34). */
  pathname: string;
  /** `window.location.search` — auth_error / retry_after (login.ts:113-119). */
  search: string;
  /** Live form fields as strings (the FormData snapshot at submit time). */
  getFormFields: () => Record<string, string>;
  /** True on the share login page (it owns `#shareLoginBack`). */
  requireShare: boolean;
  /** `window.location.assign` (login.ts:101). */
  navigate: (url: string) => void;
  /** Renders exactly one Turnstile widget (the component wires features/auth/turnstile). */
  mountChallenge: (siteKey: string, action: string, handlers: TurnstileHandlers) => void;
  /** login.ts:98 — `window.turnstile?.reset()` after a submit that did not navigate. */
  resetChallenge: () => void;
}

export interface LoginFlow {
  /** `/s/<token>/` on the share login page, "" otherwise (login.ts:35). */
  shareBase: string;
  /** share: `/s/<token>/google`; member: `/auth/google` (login.ts:36). */
  endpoint: string;
  /** Share page whose path is not a share login path (login.ts:57-60). */
  invalidShare: boolean;
  ready: Ref<boolean>;
  submitting: Ref<boolean>;
  challengeEnabled: Ref<boolean>;
  cooldownRemaining: Ref<number>;
  errorText: Ref<string>;
  errorVisible: Ref<boolean>;
  /** login.ts setReady():49-54 — mirrors the button's disabled state exactly. */
  buttonDisabled: ComputedRef<boolean>;
  /** Member: `/auth/google` from the static form action; share: set to the share endpoint (login.ts:63). */
  formAction: Ref<string>;
  /** `#shareLoginBack` href (login.ts:61); "./" until validated. */
  shareBackHref: Ref<string>;
  submit: () => Promise<void>;
  /** login.ts:111-125 + :126-158 — cooldown/auth_error restore, then config → challenge. */
  start: () => Promise<void>;
  /** pagehide (login.ts:26-30): freeze, clear timers, abort in-flight work. */
  dispose: () => void;
}

export function createLoginFlow(options: LoginFlowOptions): LoginFlow {
  const shareMatch = SHARE_LOGIN_PATH_PATTERN.exec(options.pathname);
  const shareBase = shareMatch && SHARE_TOKEN_PATTERN.test(shareMatch[1]) ? `/s/${shareMatch[1]}/` : "";
  const endpoint = shareBase ? shareBase + "google" : "/auth/google";

  let active = true;
  let ready = false;
  let submitting = false;
  let coolingUntil = 0;
  let timer: ReturnType<typeof setInterval> | undefined;
  const controller = new AbortController();

  const readyRef = ref(false);
  const submittingRef = ref(false);
  const challengeEnabled = ref(true);
  const cooldownRemaining = ref(0);
  const errorText = ref("");
  const errorVisible = ref(false);
  const formAction = ref(options.requireShare ? "" : endpoint);
  const shareBackHref = ref("./");
  const invalidShare = options.requireShare && !shareBase;

  const buttonDisabled = computed(
    () => !readyRef.value || submittingRef.value || cooldownRemaining.value > 0,
  );

  function setReady(value: boolean): void {
    // login.ts:49-54.
    if (!active) return;
    ready = value;
    readyRef.value = value;
  }

  function showError(text: string): void {
    // login.ts:55-59.
    if (!active) return;
    errorText.value = text;
    errorVisible.value = true;
  }

  /** login.ts:45-51 + :87-88 — 429 cooldown with the legacy countdown copy. */
  function cool(seconds: string | number | null): void {
    const delay = Math.max(1, Math.min(86400, Number(seconds) || 1));
    coolingUntil = Date.now() + delay * 1000;
    clearInterval(timer);
    const tick = (): void => {
      const remaining = Math.max(0, Math.ceil((coolingUntil - Date.now()) / 1000));
      cooldownRemaining.value = remaining;
      setReady(ready);
      if (remaining) showError(`登入嘗試過於頻繁，請等待 ${remaining} 秒後重試。`);
      else {
        clearInterval(timer);
        showError(challengeEnabled.value ? "冷卻已結束，請完成驗證後重新登入。" : "冷卻已結束，請重新登入。");
      }
    };
    tick();
    timer = setInterval(tick, 1000);
  }

  /** login.ts:133-140 — the challenge callback lifecycle. */
  const challengeHandlers: TurnstileHandlers = {
    onReady: () => setReady(true),
    onExpired: () => setReady(false),
    onError: () => {
      setReady(false);
      showError(CHALLENGE_LOAD_ERROR);
    },
    onScriptError: () => {
      setReady(false);
      showError(CHALLENGE_LOAD_ERROR);
    },
  };

  /** login.ts:66-108 — the OAuth bootstrap POST/GET, verbatim protocol. */
  async function submit(): Promise<void> {
    if (!active || !ready || submitting || coolingUntil > Date.now()) return;
    submitting = true;
    submittingRef.value = true;
    setReady(false);
    let navigating = false;
    try {
      const post = challengeEnabled.value || Boolean(shareBase);
      const fields = options.getFormFields();
      const response = await options.fetchImpl(endpoint, {
        method: post ? "POST" : "GET",
        credentials: "same-origin",
        cache: "no-store",
        signal: controller.signal,
        headers: {
          Accept: "application/json",
          ...(post ? { "Content-Type": shareBase ? "application/json" : "application/x-www-form-urlencoded" } : {}),
        },
        ...(post
          ? { body: shareBase ? JSON.stringify(fields) : new URLSearchParams(fields) }
          : {}),
      });
      const data = decodeLoginResponse(await response.json());
      if (!active) return;
      if (response.status === 429) {
        cool(response.headers.get("Retry-After") || data.retryAfter);
        return;
      }
      if (!response.ok) throw new Error(data.error || SUBMIT_FALLBACK_ERROR);
      const authorizationUrl = data.authorizationUrl || "";
      if (shareBase) {
        // login.ts:95-99 — only the real Google endpoint is accepted.
        const url = new URL(authorizationUrl);
        if (url.origin !== "https://accounts.google.com" || url.username || url.password) {
          throw new Error(SHARE_URL_ERROR);
        }
      }
      options.navigate(authorizationUrl);
      navigating = true;
    } catch (cause) {
      showError((cause instanceof Error && cause.message) || SUBMIT_FALLBACK_ERROR);
    } finally {
      if (active) {
        submitting = navigating;
        submittingRef.value = navigating;
        if (!navigating && challengeEnabled.value) options.resetChallenge();
        setReady(!challengeEnabled.value);
      }
    }
  }

  /** login.ts:126-158 — config → challenge bootstrap. */
  async function loadConfig(): Promise<void> {
    try {
      const response = await options.fetchImpl("/api/auth/config", {
        credentials: "same-origin",
        cache: "no-store",
        signal: controller.signal,
      });
      if (!response.ok) throw new Error("config");
      const config = decodeLoginConfig(await response.json());
      if (!active) return;
      if (config === null) throw new Error("config");
      challengeEnabled.value = config.enabled;
      if (!config.enabled) {
        setReady(true);
        return;
      }
      const action = shareBase ? config.shareAction : config.action;
      if (!config.siteKey.trim() || !action.trim()) throw new Error("config");
      options.mountChallenge(config.siteKey, action, challengeHandlers);
    } catch {
      showError(CONFIG_LOAD_ERROR);
    }
  }

  function start(): Promise<void> {
    // login.ts:57-64 — an invalid share path shows one error and initializes
    // nothing else (no listeners, no config fetch, no redirect loop, A05).
    if (invalidShare) {
      showError(INVALID_SHARE_ERROR);
      return Promise.resolve();
    }
    if (shareBase) {
      shareBackHref.value = shareBase;
      formAction.value = endpoint;
    }
    // login.ts:113-119 — the retry_after cooldown first, then the auth_error copy.
    const initialCooldown = Number(new URLSearchParams(options.search).get("retry_after"));
    if (initialCooldown > 0) cool(initialCooldown);
    const reason = new URLSearchParams(options.search).get("auth_error");
    if (reason) showError(AUTH_ERROR_MESSAGES[reason] || AUTH_ERROR_FALLBACK);
    return loadConfig();
  }

  return {
    shareBase,
    endpoint,
    invalidShare,
    ready: readyRef,
    submitting: submittingRef,
    challengeEnabled,
    cooldownRemaining,
    errorText,
    errorVisible,
    buttonDisabled,
    formAction,
    shareBackHref,
    submit: () => submit(),
    start,
    dispose(): void {
      // login.ts:26-30 (pagehide).
      active = false;
      clearInterval(timer);
      controller.abort();
    },
  };
}
