/**
 * App-level session/capabilities store (計畫 5.2).
 *
 * The server is the single source of truth: state only mirrors `/api/session`
 * and `/api/config` responses (app.ts:6804-6811, history.ts:702-715). Logout
 * and 401 clear it; nothing here infers member state from share authorization
 * (a share login is a different identity — 5.2). No tokens, cookies, share
 * credentials, DOM nodes or media elements are ever stored (X16, 5.1).
 */
import { computed, ref, type Ref } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceClient } from "../api/clients/workspace";
import type { ApiError } from "../api/errors";
import { isApiError } from "../api/errors";
import type { AppConfigInfo, SessionInfo } from "../api/types";

export type SessionStatus = "idle" | "loading" | "ready" | "error";

export const useSessionStore = defineStore("session", () => {
  const info: Ref<SessionInfo | null> = ref(null);
  const capabilities: Ref<AppConfigInfo | null> = ref(null);
  const status: Ref<SessionStatus> = ref("idle");
  const error: Ref<ApiError | null> = ref(null);

  const isAuthenticated = computed(() => info.value?.authenticated === true);
  const isAdmin = computed(() => info.value?.adminRole === true);
  const accountLabel = computed(() => {
    const session = info.value;
    if (!session) return "";
    return session.displayName && session.email
      ? `${session.displayName} (${session.email})`
      : session.email ?? session.displayName ?? "";
  });

  async function load(client: WorkspaceClient = createWorkspaceClient()): Promise<void> {
    status.value = "loading";
    error.value = null;
    try {
      // The session reply is the verdict (A01/history.ts:41-52 gates only on
      // /api/session): 401 flows through the workspace client's login handling.
      const session = await client.getSession();
      info.value = session;
      try {
        capabilities.value = await client.getConfig();
      } catch {
        // Capability config is auxiliary (legacy history never loads it); a
        // broken config endpoint must not look like an authentication failure.
        capabilities.value = null;
      }
      status.value = "ready";
    } catch (cause) {
      clear();
      error.value = isApiError(cause) ? cause : null;
      status.value = "error";
    }
  }

  function clear(): void {
    info.value = null;
    capabilities.value = null;
    error.value = null;
    status.value = "idle";
  }

  function markUnauthorized(): void {
    // 401 / logout: the server already rejected the session (5.2).
    clear();
  }

  return {
    info,
    capabilities,
    status,
    error,
    isAuthenticated,
    isAdmin,
    accountLabel,
    load,
    clear,
    markUnauthorized,
  };
});
