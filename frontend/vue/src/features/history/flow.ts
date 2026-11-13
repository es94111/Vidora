/**
 * History page flow (frontend/src/history.ts 的逐行為移植, A01、A09、U05).
 *
 * The page component stays markup-only; every side effect is injectable so
 * the redirect call points (未登入 → /login) and API call points
 * (`/api/session`+`/api/config` via the session store, `/api/user/history`,
 * `POST /auth/logout`) can be asserted exactly like history.ts runs them.
 * All redirects funnel through one `go()` so a 401 can never bounce twice
 * (A05「不形成導向循環」).
 */
import { computed, ref, type ComputedRef, type Ref } from "vue";
import type { FetchLike } from "../../api/transport";
import { createTransport } from "../../api/transport";
import { createWorkspaceClient, type WorkspaceClient } from "../../api/clients/workspace";
import { isApiError, isCancelled } from "../../api/errors";
import { createRetryGate } from "../../api/retry";
import type { useSessionStore } from "../../stores/session";
import { createHistoryApi, logoutErrorMessage } from "./api";
import type { HistoryEntrySource } from "./dto";
import { safeSharePath } from "./sharePath";

export type SessionStoreLike = ReturnType<typeof useSessionStore>;

export interface HistoryRow {
  key: string;
  href: string;
  label: string;
  datetime: string;
  timeText: string;
}

export interface HistoryFlowOptions {
  session: SessionStoreLike;
  /** Structural fetch so tests inject controlled doubles. */
  fetchImpl: FetchLike;
  /** `window.location.assign`; the flow dedupes redirects (A05). */
  navigate: (url: string) => void;
  /** Legacy formatDate(): `VidoraTime.format(value, { withZone, empty })` (U02). */
  formatTime: (value: unknown) => string;
  /** Test seam; defaults to the workspace client with 401 → the flow's login redirect. */
  clientFactory?: (onUnauthorized: () => void) => WorkspaceClient;
}

export interface HistoryFlow {
  statusText: Ref<string>;
  errorText: Ref<string>;
  errorVisible: Ref<boolean>;
  accountVisible: Ref<boolean>;
  loggingOut: Ref<boolean>;
  rows: ComputedRef<HistoryRow[]>;
  accountLabel: ComputedRef<string>;
  load(): Promise<void>;
  /** history.ts:83-99 — logout with legacy copy; A09 clears the auth state. */
  logout(): Promise<void>;
  dispose(): void;
}

export function createHistoryFlow(options: HistoryFlowOptions): HistoryFlow {
  const historyApi = createHistoryApi(options.fetchImpl);
  let redirected = false;
  let signedOut = false;
  let itemsController: AbortController | null = null;

  function go(url: string): void {
    if (redirected) return;
    redirected = true;
    options.navigate(url);
  }

  const client: WorkspaceClient = options.clientFactory
    ? options.clientFactory(() => go("/login"))
    : createWorkspaceClient({
        transport: createTransport({ fetchImpl: options.fetchImpl }),
        onUnauthorized: () => go("/login"),
        // The session gate's default 200ms spacing only staggers the page's
        // two parallel bootstrap reads; retries keep their own backoff and the
        // shared 429 cooldown (api/retry.ts).
        gate: createRetryGate({ spacingMs: 0 }),
      });

  const statusText: Ref<string> = ref("正在載入紀錄…");
  const errorText: Ref<string> = ref("");
  const errorVisible: Ref<boolean> = ref(false);
  const accountVisible: Ref<boolean> = ref(false);
  const loggingOut: Ref<boolean> = ref(false);
  const items: Ref<HistoryEntrySource[]> = ref([]);

  const rows: ComputedRef<HistoryRow[]> = computed(() => {
    const origin = window.location.origin;
    const rendered: HistoryRow[] = [];
    for (const item of items.value) {
      // history.ts:736-738 — malformed rows are skipped silently.
      const href = safeSharePath(origin, item.path);
      if (!href) continue;
      const datetime = String(item.updatedAt || "");
      rendered.push({
        key: `${href}|${datetime}`,
        href,
        label: typeof item.label === "string" && item.label.trim() ? item.label : "分享影片",
        datetime,
        timeText: options.formatTime(item.updatedAt),
      });
    }
    return rendered;
  });

  const accountLabel: ComputedRef<string> = computed(() => options.session.accountLabel);

  function showError(text: string): void {
    errorText.value = text;
    errorVisible.value = true;
  }

  /** history.ts:717-751 — one single-shot load; cancel never alarms (U05). */
  async function loadItems(): Promise<void> {
    itemsController = new AbortController();
    const controller = itemsController;
    try {
      const result = await historyApi.list(controller.signal);
      if (signedOut || controller.signal.aborted) return;
      items.value = result.items;
      statusText.value = rows.value.length
        ? "以下紀錄只屬於目前登入帳號。"
        : "目前沒有仍有效的分享觀看紀錄。";
    } catch (cause) {
      if (isCancelled(cause) || controller.signal.aborted) return;
      statusText.value = "無法載入觀看紀錄。";
      showError(cause instanceof Error ? cause.message : "請重新登入後再試。");
    }
  }

  /** history.ts:695-715 — session gate, then the list (A01/A02). */
  async function load(): Promise<void> {
    await options.session.load(client);
    if (signedOut) return;
    if (options.session.status === "error") {
      const failure = options.session.error;
      // history.ts:702-707 redirects on any non-OK session reply; only
      // transport-level failures (network/response shape) keep the page and
      // show the legacy error state.
      if (failure === null || (isApiError(failure) && failure.kind === "http")) {
        go("/login");
        return;
      }
      statusText.value = "無法載入觀看紀錄。";
      showError(failure.message);
      return;
    }
    const info = options.session.info;
    if (!options.session.isAuthenticated || !info || !info.email) {
      go("/login");
      return;
    }
    accountVisible.value = true;
    await loadItems();
  }

  async function logout(): Promise<void> {
    if (loggingOut.value) return;
    loggingOut.value = true;
    try {
      await client.logout(false);
      // A09: clear the authorization state and fence late responses so
      // nothing refills the list after sign-out.
      signedOut = true;
      itemsController?.abort();
      options.session.clear();
      accountVisible.value = false;
      items.value = [];
      go("/login");
    } catch (cause) {
      showError(logoutErrorMessage(cause));
      loggingOut.value = false;
    }
  }

  return {
    statusText,
    errorText,
    errorVisible,
    accountVisible,
    loggingOut,
    rows,
    accountLabel,
    load,
    logout,
    dispose(): void {
      itemsController?.abort();
      options.session.clear();
    },
  };
}
