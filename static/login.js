(() => {
  const messages = {
    cancelled: "已取消 Google 登入，請重新登入。",
    missing_code: "Google 沒有回傳登入碼，請再試一次。",
  };
  const reason = new URLSearchParams(window.location.search).get("auth_error");
  if (!reason) return;
  const target = document.getElementById("loginError");
  if (!target) return;
  target.textContent = messages[reason] || "登入未完成，請再試一次。";
  target.hidden = false;
})();
