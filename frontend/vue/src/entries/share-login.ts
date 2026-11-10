/**
 * Share-login page entry — one page controller per response (X14): create the
 * app + Pinia, mount, and render an understandable error instead of a white
 * screen when initialization fails. The legacy whole-page login.js controller
 * is never loaded alongside it (X14).
 */
import { createApp } from "vue";
import { createPinia } from "pinia";
import ShareLoginPage from "../pages/ShareLoginPage.vue";

const container = document.getElementById("app");

function renderBootError(target: HTMLElement, cause: unknown): void {
  target.replaceChildren();
  const alert = document.createElement("p");
  alert.setAttribute("role", "alert");
  alert.textContent =
    cause instanceof Error && cause.message
      ? `頁面載入失敗：${cause.message}`
      : "頁面載入失敗，請重新整理後再試。";
  target.append(alert);
}

if (container) {
  try {
    const app = createApp(ShareLoginPage);
    app.use(createPinia());
    app.config.errorHandler = (cause: unknown) => renderBootError(container, cause);
    app.mount(container);
  } catch (cause) {
    renderBootError(container, cause);
  }
}
