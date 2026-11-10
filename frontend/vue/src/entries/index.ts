/**
 * Workspace page entry — one page controller per response (X14): create the
 * app + Pinia (page + library/session stores initialize through it), mount,
 * and render an understandable error instead of a white screen when
 * initialization fails. The legacy app.js is deliberately NOT loaded — the
 * workspace root runs Vue components only (計畫 P5-9).
 */
import { createApp } from "vue";
import { createPinia } from "pinia";
import WorkspacePage from "../pages/WorkspacePage.vue";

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
    const app = createApp(WorkspacePage);
    app.use(createPinia());
    app.config.errorHandler = (cause: unknown) => renderBootError(container, cause);
    app.mount(container);
  } catch (cause) {
    renderBootError(container, cause);
  }
}
