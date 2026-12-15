/**
 * Account security state factory (A07–A10, M12) — the workspace's
 * 登入裝置管理 / 登入活動 / 撤銷 / 登出 logic as one testable unit.
 *
 * - A08: revoking other sessions never touches the caller's own `current`
 *   session row; the list reloads and the message reports the server count.
 * - A09: logout / unmount clears polling and any pending sensitive input
 *   state; a late response can never repaint lists after `clear()` — every
 *   load carries a request generation and writes back only while current.
 * - A10: after another tab revokes this identity, the next operation's 401
 *   converges the UI through `onUnauthorized` once; nothing retries forever.
 * - No session cookie, token or identifier is retained beyond the visible
 *   rows (X16); `clear()` empties every cached list.
 */
import { ref, type Ref } from "vue";
import { isApiError, type ApiError } from "../../api/errors";
import type { AccountApi } from "./api";
import type { AccountLoginActivity, AccountUserSession } from "./types";
import { WORKSPACE_LOGOUT_DRAFT_WARNING, type WorkspaceConfirm } from "../workspace/confirmation";

export type AccountLoadStatus = "idle" | "loading" | "ready" | "error";

export interface AccountSecurityDeps {
  api: AccountApi;
  confirm?: WorkspaceConfirm;
  hasWorkspaceDraft?: () => boolean;
  /** Post-logout navigation (legacy reloads the page, app.ts:6738-6741). */
  afterLogout?: () => void;
  notify?: (message: string, isError?: boolean) => void;
}

export interface AccountSecurity {
  sessions: Ref<AccountUserSession[]>;
  sessionsStatus: Ref<AccountLoadStatus>;
  sessionsError: Ref<ApiError | null>;
  activity: Ref<AccountLoginActivity[]>;
  activityStatus: Ref<AccountLoadStatus>;
  activityError: Ref<ApiError | null>;
  busy: Ref<boolean>;
  loadSessions: () => Promise<void>;
  loadActivity: () => Promise<void>;
  loadAll: () => Promise<void>;
  revokeOthers: () => Promise<void>;
  revokeOne: (jti: string) => Promise<void>;
  logout: (everywhere: boolean) => Promise<void>;
  /** A09/M12: unmount, logout and downgrade all end here. */
  clear: () => void;
}

export function createAccountSecurity(deps: AccountSecurityDeps): AccountSecurity {
  const sessions: Ref<AccountUserSession[]> = ref([]);
  const sessionsStatus: Ref<AccountLoadStatus> = ref("idle");
  const sessionsError: Ref<ApiError | null> = ref(null);
  const activity: Ref<AccountLoginActivity[]> = ref([]);
  const activityStatus: Ref<AccountLoadStatus> = ref("idle");
  const activityError: Ref<ApiError | null> = ref(null);
  const busy = ref(false);

  let sessionRequest = 0;
  let activityRequest = 0;
  let epoch = 0;
  let signingOut = false;
  const pendingRevoke = new Set<string>();

  function fail(cause: unknown): ApiError | null {
    if (isApiError(cause) && cause.kind === "cancelled") return null;
    if (isApiError(cause) && cause.kind === "http" && cause.status === 401) {
      // A07/A10: the client reports the invalid session exactly once (its
      // `onUnauthorized` hook); this state only converges — never resends.
      clear();
    }
    return isApiError(cause) ? cause : null;
  }

  async function loadSessions(): Promise<void> {
    const run = ++sessionRequest;
    const runEpoch = epoch;
    sessionsStatus.value = "loading";
    sessionsError.value = null;
    try {
      const list = await deps.api.listSessions();
      if (run !== sessionRequest || runEpoch !== epoch) return; // late response: never repaints (A09)
      sessions.value = list;
      sessionsStatus.value = "ready";
    } catch (cause) {
      const error = fail(cause);
      if (run !== sessionRequest || runEpoch !== epoch || error === null) return;
      sessionsError.value = error;
      sessionsStatus.value = "error";
    }
  }

  async function loadActivity(): Promise<void> {
    const run = ++activityRequest;
    const runEpoch = epoch;
    activityStatus.value = "loading";
    activityError.value = null;
    try {
      const list = await deps.api.listLoginActivity();
      if (run !== activityRequest || runEpoch !== epoch) return;
      activity.value = list;
      activityStatus.value = "ready";
    } catch (cause) {
      const error = fail(cause);
      if (run !== activityRequest || runEpoch !== epoch || error === null) return;
      activityError.value = error;
      activityStatus.value = "error";
    }
  }

  async function loadAll(): Promise<void> {
    await Promise.all([loadSessions(), loadActivity()]);
  }

  /** app.ts:6713-6726 revokeOtherSessions — the current session survives. */
  async function revokeOthers(): Promise<void> {
    if (busy.value || pendingRevoke.has("__others__")) return;
    const runEpoch = epoch;
    const accepted = await deps.confirm?.("其他瀏覽器開啟的 Vidora 需要重新登入。", {
      title: "登出其他裝置？", label: "登出其他裝置", destructive: true,
    }) ?? false;
    if (!accepted || busy.value || runEpoch !== epoch) return;
    pendingRevoke.add("__others__");
    busy.value = true;
    try {
      const result = await deps.api.revokeOtherSessions();
      deps.notify?.(result.revoked ? `已登出 ${result.revoked} 個其他裝置` : "沒有其他需要登出的裝置");
      await loadSessions();
    } catch (cause) {
      const error = fail(cause);
      if (error) deps.notify?.(error.message, true);
    } finally {
      pendingRevoke.delete("__others__");
      busy.value = false;
    }
  }

  /** app.ts:6728-6735 revokeUserSession — one specific device only. */
  async function revokeOne(jti: string): Promise<void> {
    if (busy.value || pendingRevoke.has(jti)) return;
    // A08: the caller's own session is never revocable from this UI.
    const target = sessions.value.find((item) => item.jti === jti);
    if (!target || target.current) return;
    const runEpoch = epoch;
    const accepted = await deps.confirm?.("該裝置需要重新登入才能繼續使用。", {
      title: "登出這個裝置？", label: "登出裝置", destructive: true,
    }) ?? false;
    if (!accepted || busy.value || runEpoch !== epoch
      || !sessions.value.some((item) => item.jti === jti && !item.current)) return;
    pendingRevoke.add(jti);
    busy.value = true;
    try {
      await deps.api.revokeSession(jti);
      deps.notify?.("裝置已登出");
      await loadSessions();
    } catch (cause) {
      const error = fail(cause);
      if (error) deps.notify?.(error.message, true);
    } finally {
      pendingRevoke.delete(jti);
      busy.value = false;
    }
  }

  /** app.ts:6737-6743 signOut — everywhere adds `?all=1`. */
  async function logout(everywhere: boolean): Promise<void> {
    if (signingOut) return;
    signingOut = true;
    const runEpoch = epoch;
    try {
      const dirty = deps.hasWorkspaceDraft?.() ?? false;
      if (everywhere || dirty) {
        const message = [
          everywhere ? "目前在其他瀏覽器開啟的 Vidora 也需要重新登入，所有 API 金鑰與已授權的 AI 工具也會失效，需要重新設定。" : "",
          dirty ? WORKSPACE_LOGOUT_DRAFT_WARNING : "",
        ].filter(Boolean).join("\n");
        const accepted = await deps.confirm?.(message, {
          title: everywhere ? "登出所有裝置？" : "離開工作區並登出？",
          label: everywhere ? "登出所有裝置" : "登出",
          destructive: true,
        }) ?? false;
        if (!accepted || runEpoch !== epoch) return;
      }
      await deps.api.logout(everywhere);
      clear();
      deps.afterLogout?.();
    } catch (cause) {
      const error = fail(cause);
      if (error) deps.notify?.(error.message, true);
    } finally {
      signingOut = false;
    }
  }

  /** A09/M12: late responses find a bumped epoch and are dropped. */
  function clear(): void {
    epoch += 1;
    sessionRequest += 1;
    activityRequest += 1;
    sessions.value = [];
    sessionsStatus.value = "idle";
    sessionsError.value = null;
    activity.value = [];
    activityStatus.value = "idle";
    activityError.value = null;
  }

  return {
    sessions,
    sessionsStatus,
    sessionsError,
    activity,
    activityStatus,
    activityError,
    busy,
    loadSessions,
    loadActivity,
    loadAll,
    revokeOthers,
    revokeOne,
    logout,
    clear,
  };
}

/** Copy helpers (app.ts:6552-6556, :6558-6560, :6598-6608). */
export function deviceSummary(device: { browser: string | null; version: string | null; os: string | null } | null): string {
  const browser = device?.browser || "未知瀏覽器";
  const version = device?.version ? ` ${device.version}` : "";
  const platform = device?.os || "未知系統";
  return `${browser}${version} · ${platform}`;
}

export function sessionMetaLine(item: Pick<AccountUserSession, "locationLabel" | "ipAddress">): string {
  const location = item.locationLabel || "位置未知";
  const address = item.ipAddress || "IP 未記錄";
  return `${address} · ${location}`;
}

export const LOGIN_ACTIVITY_FLAGS: Record<string, string> = {
  new_device: "新裝置",
  new_network: "新來源網段",
  impossible_travel: "地理位置異常",
  many_ips: "多個來源 IP",
  repeated_failures: "連續登入失敗",
};

export const LOGIN_ACTIVITY_REASONS: Record<string, string> = {
  not_allowed: "帳號未獲授權",
  share_not_allowed: "帳號未獲授權存取此分享",
  unverified_email: "電子郵件未驗證",
};
