/**
 * History page entry — one page controller per response (X14): create the app
 * + Pinia (the page initializes the session store through it), mount, and
 * render an understandable error instead of a white screen when initialization
 * fails.
 */
import { createApp } from "vue";
import { createPinia } from "pinia";
import HistoryPage from "../pages/HistoryPage.vue";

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
    const app = createApp(HistoryPage);
    app.use(createPinia());
    app.config.errorHandler = (cause: unknown) => renderBootError(container, cause);
    app.mount(container);
  } catch (cause) {
    renderBootError(container, cause);
  }
}
