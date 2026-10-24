(() => {
  const button = document.getElementById("googleLoginButton");
  const form = document.getElementById("loginForm");
  const target = document.getElementById("loginError");
  let ready = false;
  let challengeEnabled = true;
  const setReady = (value) => {
    ready = value;
    button.setAttribute("aria-disabled", String(!value));
  };
  const showError = (message) => {
    target.textContent = message;
    target.hidden = false;
  };
  button.addEventListener("click", (event) => {
    if (!ready || challengeEnabled) event.preventDefault();
    if (ready && challengeEnabled) {
      setReady(false);
      form.submit();
    }
  });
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
