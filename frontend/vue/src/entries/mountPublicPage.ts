import { createApp, createSSRApp, type Component } from "vue";

export function mountPublicPage(component: Component): void {
  const container = document.getElementById("app");
  if (!container) return;

  const prerendered = container.hasAttribute("data-prerendered");
  const renderBootError = (cause: unknown): void => {
    const alert = document.createElement("p");
    alert.setAttribute("role", "alert");
    alert.textContent = cause instanceof Error && cause.message
      ? `頁面載入失敗：${cause.message}`
      : "頁面載入失敗，請重新整理後再試。";
    if (!prerendered) container.replaceChildren();
    container.append(alert);
  };

  try {
    const app = prerendered ? createSSRApp(component) : createApp(component);
    app.config.errorHandler = renderBootError;
    app.mount(container);
  } catch (cause) {
    renderBootError(cause);
  }
}
