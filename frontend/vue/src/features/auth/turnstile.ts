/**
 * Cloudflare Turnstile widget lifecycle (login.ts:128-141, 計畫 A03).
 *
 * One widget per mount, always: `mountTurnstile` is idempotent for its
 * controller, the shared api.js script is loaded at most once (an existing
 * tag is reused), and `dispose()` removes the widget and fences every late
 * callback — a Vue re-render or a slow script load can never render a second
 * challenge (A03「重複掛載只有一個 widget」「掛載/卸載清理完整」).
 */

export const TURNSTILE_SCRIPT_URL = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";

export interface TurnstileOptions {
  sitekey: string;
  action: string;
  callback: () => void;
  "expired-callback": () => void;
  "error-callback": () => void;
}

/** Widget id as returned by `render` — the reset/remove calls accept it verbatim. */
export type TurnstileWidgetId = string | number;

export interface TurnstileWidget {
  render(target: string | HTMLElement, options: TurnstileOptions): TurnstileWidgetId | void;
  reset(target?: TurnstileWidgetId | HTMLElement): void;
  remove?(target?: TurnstileWidgetId | HTMLElement): void;
}

export interface TurnstileHost {
  turnstile?: TurnstileWidget;
}

export interface TurnstileHandlers {
  /** challenge solved (login.ts callback → setReady(true)). */
  onReady: () => void;
  /** token expired (login.ts expired-callback → setReady(false)). */
  onExpired: () => void;
  /** widget error-callback (login.ts → setReady(false) + 重新整理提示). */
  onError: () => void;
  /** api.js failed to load (login.ts script.onerror → 重新整理提示). */
  onScriptError: () => void;
}

export interface TurnstileController {
  reset(): void;
  dispose(): void;
}

export interface TurnstileMountOptions {
  target: HTMLElement;
  siteKey: string;
  action: string;
  handlers: TurnstileHandlers;
  /** Defaults to `window` / `document`; injected in tests. */
  host?: TurnstileHost;
  doc?: Pick<Document, "createElement" | "querySelector" | "head">;
}

/** Loads api.js once per document; resolves null when the script fails (login.ts:134-137). */
function loadTurnstileScript(
  host: TurnstileHost,
  doc: Pick<Document, "createElement" | "querySelector" | "head">,
): Promise<TurnstileWidget | null> {
  const ready = host.turnstile;
  if (ready) return Promise.resolve(ready);
  return new Promise((resolve) => {
    const existing = doc.querySelector<HTMLScriptElement>(`script[src="${TURNSTILE_SCRIPT_URL}"]`);
    const script = existing ?? doc.createElement("script");
    script.addEventListener("load", () => {
      if (!host.turnstile) script.remove();
      resolve(host.turnstile ?? null);
    }, { once: true });
    script.addEventListener("error", () => {
      // Remove the dead tag so an in-document retry creates a fresh script
      // instead of waiting on events that already fired (A03 retryability).
      script.remove();
      resolve(null);
    }, { once: true });
    if (!existing) {
      script.src = TURNSTILE_SCRIPT_URL;
      script.async = true;
      doc.head.appendChild(script);
    }
  });
}

export function mountTurnstile(options: TurnstileMountOptions): TurnstileController {
  const host = options.host ?? (window as unknown as TurnstileHost);
  const doc = options.doc ?? document;
  let active = true;
  let rendered = false;
  let widget: TurnstileWidgetId | null = null;

  function renderNow(): void {
    if (!active || rendered) return;
    const api = host.turnstile;
    if (!api) {
      // 5.4.5: a missing ref must be diagnosable, not a `!` crash (login.ts
      // assumed `window.turnstile!` inside onload).
      options.handlers.onScriptError();
      return;
    }
    rendered = true;
    const result = api.render(options.target, {
      sitekey: options.siteKey,
      action: options.action,
      callback: () => {
        if (active) options.handlers.onReady();
      },
      "expired-callback": () => {
        if (active) options.handlers.onExpired();
      },
      "error-callback": () => {
        if (active) options.handlers.onError();
      },
    });
    widget = typeof result === "string" || typeof result === "number" ? result : null;
  }

  if (host.turnstile) {
    // The script already delivered the API: render synchronously so a Vue
    // re-render can never race a second mount into a duplicate widget.
    renderNow();
  } else {
    void loadTurnstileScript(host, doc).then((api) => {
      if (api === null) {
        if (active) options.handlers.onScriptError();
        return;
      }
      renderNow();
    });
  }

  return {
    reset(): void {
      if (!active || !rendered) return;
      host.turnstile?.reset(widget ?? options.target);
    },
    dispose(): void {
      active = false;
      if (rendered) {
        const api = host.turnstile;
        if (api && typeof api.remove === "function" && widget !== null) api.remove(widget);
        else api?.reset(widget ?? options.target);
      }
      rendered = false;
      widget = null;
    },
  };
}
