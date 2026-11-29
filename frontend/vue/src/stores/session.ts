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
  const loadingCapabilities = ref(false);
  const capabilitiesPending = computed(() => loadingCapabilities.value);
  const status: Ref<SessionStatus> = ref("idle");
  const error: Ref<ApiError | null> = ref(null);
  let request: AbortController | null = null;
  let capabilitiesRequest: Promise<void> | null = null;

  const isAuthenticated = computed(() => info.value?.authenticated === true);
  const isAdmin = computed(() => info.value?.adminRole === true);
  const accountLabel = computed(() => {
    const session = info.value;
    if (!session) return "";
    return session.displayName && session.email
      ? `${session.displayName} (${session.email})`
      : session.email ?? session.displayName ?? "";
  });

  async function loadCapabilities(client: WorkspaceClient, signal: AbortSignal): Promise<void> {
    loadingCapabilities.value = true;
    try {
      const config = await client.getConfig(signal);
      if (!signal.aborted) capabilities.value = config;
    } catch {
      // The session response remains the verdict if auxiliary config fails.
      if (!signal.aborted) capabilities.value = null;
    } finally {
      if (!signal.aborted) loadingCapabilities.value = false;
    }
  }

  async function whenCapabilitiesReady(): Promise<void> {
    await capabilitiesRequest;
  }

  async function load(
    client: WorkspaceClient = createWorkspaceClient(),
    { waitForCapabilities = true } = {},
  ): Promise<void> {
    clear();
    request = new AbortController();
    const { signal } = request;
    status.value = "loading";
    try {
      // The session reply is the verdict (A01/history.ts:41-52 gates only on
      // /api/session): 401 flows through the workspace client's login handling.
      const session = await client.getSession(signal);
      if (signal.aborted) return;
      info.value = session;
      if (waitForCapabilities || session.authenticated) {
        capabilitiesRequest = loadCapabilities(client, signal);
        if (waitForCapabilities) await capabilitiesRequest;
      }
      if (!signal.aborted) status.value = "ready";
    } catch (cause) {
      if (signal.aborted) return;
      clear();
      error.value = isApiError(cause) ? cause : null;
      status.value = "error";
    }
  }

  function clear(): void {
    request?.abort();
    request = null;
    capabilitiesRequest = null;
    info.value = null;
    capabilities.value = null;
    loadingCapabilities.value = false;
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
    capabilitiesPending,
    status,
    error,
    isAuthenticated,
    isAdmin,
    accountLabel,
    load,
    whenCapabilitiesReady,
    clear,
    markUnauthorized,
  };
});
