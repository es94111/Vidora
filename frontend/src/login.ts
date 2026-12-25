interface TurnstileOptions {
  sitekey: string;
  action: string;
  callback: () => void;
  "expired-callback": () => void;
  "error-callback": () => void;
}

interface TurnstileWidget {
  render(target: string, options: TurnstileOptions): string;
  reset(target: string): void;
}

interface LoginConfig {
  enabled: boolean;
  site_key: string;
  share_action: string;
  action: string;
}

interface LoginResponse {
  authorization_url?: string;
  error?: string;
  retry_after?: string;
}

interface Window {
  turnstile?: TurnstileWidget;
}

// 由 frontend/src/login.ts 編譯產生 static/login.js；請勿手動編輯 static/login.js。
(() => {
  const button = document.getElementById("googleLoginButton") as HTMLButtonElement;
  const form = document.getElementById("loginForm") as HTMLFormElement;
  const target = document.getElementById("loginError")!;
  const shareBack = document.getElementById("shareLoginBack") as HTMLAnchorElement | null;
  const shareMatch = /^\/s\/([A-Za-z0-9_-]+)\/login\/?$/.exec(window.location.pathname);
  const shareBase = shareMatch ? `/s/${shareMatch[1]}/` : "";
  const endpoint = shareBase ? shareBase + "google" : "/auth/google";
  let active = true;
  let ready = false;
  let challengeEnabled = true;
  let widget: string | undefined;
  let submitting = false;
  let coolingUntil = 0;
  let timer: ReturnType<typeof setInterval> | undefined;
  const controller = new AbortController();
  window.addEventListener("pagehide", () => {
    active = false;
    clearInterval(timer);
    controller.abort();
  });
  window.addEventListener("pageshow", (event) => {
    if (event.persisted) window.location.reload();
  });
  const setReady = (value: boolean): void => {
    if (!active) return;
    ready = value;
    button.disabled = !value || submitting || coolingUntil > Date.now();
    button.setAttribute("aria-disabled", String(button.disabled));
  };
  setReady(false);
  const showError = (message: string): void => {
    if (!active) return;
    target.textContent = message;
    target.hidden = false;
  };
  if (shareBack) {
    if (!shareBase) {
      showError("分享連結無效，請從原分享頁重新開啟。");
      return;
    }
    shareBack.href = shareBase;
    form.action = endpoint;
  }
  const cool = (seconds: unknown): void => {
    const delay = Math.max(1, Math.min(86400, Number(seconds) || 1));
    coolingUntil = Date.now() + delay * 1000;
    clearInterval(timer);
    const tick = (): void => {
      const remaining = Math.max(0, Math.ceil((coolingUntil - Date.now()) / 1000));
      setReady(ready);
      if (remaining) showError(`登入嘗試過於頻繁，請等待 ${remaining} 秒後重試。`);
      else {
        clearInterval(timer);
        showError(challengeEnabled ? "冷卻已結束，請完成驗證後重新登入。" : "冷卻已結束，請重新登入。");
      }
    };
    tick();
    timer = setInterval(tick, 1000);
  };
  const submit = async (event: Event): Promise<void> => {
    event.preventDefault();
    if (!active || !ready || submitting || coolingUntil > Date.now()) return;
    submitting = true;
    setReady(false);
    let navigating = false;
    try {
      const post = challengeEnabled || Boolean(shareBase);
      const response = await fetch(endpoint, {
        method: post ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: {Accept: "application/json", ...(post ? {"Content-Type": shareBase ? "application/json" : "application/x-www-form-urlencoded"} : {})},
        // 瀏覽器接受 FormData 建構 URLSearchParams，lib.dom 的型別未涵蓋這個多載。
        ...(post ? {body: shareBase ? JSON.stringify(Object.fromEntries(new FormData(form))) : new URLSearchParams(new FormData(form) as unknown as Record<string, string>)} : {}),
      });
      const data = await response.json() as LoginResponse;
      if (!active) return;
      if (response.status === 429) { cool(response.headers.get("Retry-After") || data.retry_after); return; }
      if (!response.ok) throw new Error(data.error || "登入失敗，請重試。");
      const authorizationUrl = data.authorization_url || "";
      if (shareBase) {
        const url = new URL(authorizationUrl);
        if (url.origin !== "https://accounts.google.com" || url.username || url.password) throw new Error("Google 驗證網址無效，請稍後重試。");
      }
      window.location.assign(authorizationUrl);
      navigating = true;
    } catch (error) { showError(error instanceof Error && error.message || "登入失敗，請重試。"); }
    finally {
      if (active) {
        submitting = navigating;
        if (!navigating && challengeEnabled && widget !== undefined) window.turnstile?.reset(widget);
        setReady(!challengeEnabled);
      }
    }
  };
  button.addEventListener("click", submit);
  form.addEventListener("submit", submit);
  const initialCooldown = Number(new URLSearchParams(window.location.search).get("retry_after"));
  if (initialCooldown > 0) cool(initialCooldown);
  const messages: Record<string, string> = {
    cancelled: "已取消 Google 登入，請重新登入。",
    missing_code: "Google 沒有回傳登入碼，請再試一次。",
  };
  const reason = new URLSearchParams(window.location.search).get("auth_error");
  if (reason) showError(messages[reason] || "登入未完成，請再試一次。");
  fetch("/api/auth/config", {credentials: "same-origin", cache: "no-store", signal: controller.signal})
    .then((response) => {
      if (!response.ok) throw new Error("config");
      return response.json() as Promise<LoginConfig>;
    })
    .then((config) => {
      if (!active) return;
      if (typeof config.enabled !== "boolean") throw new Error("config");
      challengeEnabled = config.enabled;
      if (!challengeEnabled) {
        setReady(true);
        return;
      }
      const action = shareBase ? config.share_action : config.action;
      if (!config.site_key.trim() || !action.trim()) throw new Error("config");
      const script = document.createElement("script");
      script.src = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
      script.async = true;
      script.onload = () => {
        if (!active) return;
        if (!window.turnstile) {
          showError("登入驗證無法載入，請重新整理後再試。");
          return;
        }
        widget = window.turnstile.render("#loginChallenge", {
          sitekey: config.site_key,
          action,
          callback: () => setReady(true),
          "expired-callback": () => setReady(false),
          "error-callback": () => {
            setReady(false);
            showError("登入驗證無法載入，請重新整理後再試。");
          },
        });
      };
      script.onerror = () => showError("登入驗證無法載入，請重新整理後再試。");
      document.head.appendChild(script);
    })
    .catch(() => showError("登入驗證設定無法載入，請聯絡管理員。"));
})();
