(() => {
  const button = document.getElementById("googleLoginButton");
  const form = document.getElementById("loginForm");
  const target = document.getElementById("loginError");
  let ready = false;
  let challengeEnabled = true;
  let submitting = false;
  let coolingUntil = 0;
  let timer;
  const setReady = (value) => {
    ready = value;
    button.setAttribute("aria-disabled", String(!value || submitting || coolingUntil > Date.now()));
  };
  const showError = (message) => {
    target.textContent = message;
    target.hidden = false;
  };
  const cool = (seconds) => {
    const delay = Math.max(1, Math.min(86400, Number(seconds) || 1));
    coolingUntil = Date.now() + delay * 1000;
    clearInterval(timer);
    const tick = () => {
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
  const submit = async (event) => {
    event.preventDefault();
    if (!ready || submitting || coolingUntil > Date.now()) return;
    submitting = true;
    setReady(false);
    let navigating = false;
    try {
      const response = await fetch("/auth/google", {
        method: challengeEnabled ? "POST" : "GET", credentials: "same-origin", cache: "no-store",
        headers: {Accept: "application/json", ...(challengeEnabled ? {"Content-Type": "application/x-www-form-urlencoded"} : {})},
        ...(challengeEnabled ? {body: new URLSearchParams(new FormData(form))} : {}),
      });
      const data = await response.json();
      if (response.status === 429) { cool(response.headers.get("Retry-After") || data.retry_after); return; }
      if (!response.ok) throw new Error(data.error || "登入失敗，請重試。");
      window.location.assign(data.authorization_url);
      navigating = true;
    } catch (error) { showError(error.message || "登入失敗，請重試。"); }
    finally {
      submitting = navigating;
      if (!navigating && challengeEnabled) window.turnstile?.reset();
      setReady(!challengeEnabled);
    }
  };
  button.addEventListener("click", submit);
  form.addEventListener("submit", submit);
  const initialCooldown = Number(new URLSearchParams(window.location.search).get("retry_after"));
  if (initialCooldown > 0) cool(initialCooldown);
  const messages = {
    cancelled: "已取消 Google 登入，請重新登入。",
    missing_code: "Google 沒有回傳登入碼，請再試一次。",
  };
  const reason = new URLSearchParams(window.location.search).get("auth_error");
  if (reason) showError(messages[reason] || "登入未完成，請再試一次。");
  fetch("/api/auth/config", {credentials: "same-origin", cache: "no-store"})
    .then((response) => {
      if (!response.ok) throw new Error("config");
      return response.json();
    })
    .then((config) => {
      challengeEnabled = config.enabled;
      if (!challengeEnabled) {
        setReady(true);
        return;
      }
      const script = document.createElement("script");
      script.src = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
      script.async = true;
      script.onload = () => {
        window.turnstile.render("#loginChallenge", {
          sitekey: config.site_key,
          action: config.action,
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
