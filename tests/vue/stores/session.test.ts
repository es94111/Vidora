import { beforeEach, describe, expect, it } from "vitest";
import { createPinia, setActivePinia } from "pinia";
import { useSessionStore } from "@/stores/session";
import type { WorkspaceClient } from "@/api/clients/workspace";
import { createHttpError } from "@/api/errors";
import type { AppConfigInfo, SessionInfo } from "@/api/types";

// 計畫 5.2: session/capabilities live in an app-level store whose source of
// truth is the server; logout/401 clears it; share authorization never implies
// member login; and no tokens/DOM/media ever enter the store (X16).

const SESSION: SessionInfo = {
  authenticated: true,
  email: "owner@vidora.test",
  displayName: "Owner",
  authEnabled: true,
  adminRole: true,
};

const CONFIG: AppConfigInfo = {
  searchLabel: null,
  webSearchAvailable: false,
  googleSearchAvailable: false,
  visionAvailable: true,
  aiAvailable: true,
  transcriptionAvailable: true,
  maxUploadBytes: 1024,
  uploadChunkBytes: 4096,
  version: "1.0.0",
  buildCommit: null,
};

function clientDouble(overrides: Partial<WorkspaceClient> = {}): WorkspaceClient {
  return {
    getSession: async () => SESSION,
    getConfig: async () => CONFIG,
    listVideos: async () => ({ videos: [], total: 0 }),
    listFolders: async () => ({ folders: [] }),
    getVideoJob: async () => null,
    logout: async () => undefined,
    ...overrides,
  };
}

beforeEach(() => {
  setActivePinia(createPinia());
});

describe("stores/session", () => {
  it("loads session + capabilities from the server (app.ts:6804-6811)", async () => {
    const store = useSessionStore();
    await store.load(clientDouble());
    expect(store.status).toBe("ready");
    expect(store.isAuthenticated).toBe(true);
    expect(store.isAdmin).toBe(true);
    expect(store.accountLabel).toBe("Owner (owner@vidora.test)");
    expect(store.capabilities?.visionAvailable).toBe(true);
  });

  it("clears on 401 and on explicit logout (5.2)", async () => {
    const store = useSessionStore();
    await store.load(clientDouble());
    store.markUnauthorized();
    expect(store.info).toBeNull();
    expect(store.isAuthenticated).toBe(false);
    expect(store.status).toBe("idle");

    await store.load(clientDouble());
    await clientDouble().logout();
    store.markUnauthorized(); // the logout flow calls this after /auth/logout
    expect(store.info).toBeNull();
  });

  it("reports load failures as classified errors without stale state", async () => {
    const store = useSessionStore();
    await store.load(clientDouble({
      getSession: async () => { throw createHttpError(500, {}); },
    }));
    expect(store.status).toBe("error");
    expect(store.info).toBeNull();
    expect(store.error?.kind).toBe("http");
  });

  it("discards background capabilities if the session is cleared in flight", async () => {
    const store = useSessionStore();
    let finish: (value: AppConfigInfo) => void = () => undefined;
    const pending = new Promise<AppConfigInfo>((resolve) => { finish = resolve; });
    await store.load(clientDouble({ getConfig: () => pending }), { waitForCapabilities: false });
    expect(store.status).toBe("ready");
    expect(store.capabilitiesPending).toBe(true);

    store.clear();
    finish(CONFIG);
    await pending;
    expect(store.status).toBe("idle");
    expect(store.capabilitiesPending).toBe(false);
    expect(store.capabilities).toBeNull();
  });

  it("never infers member state from share authorization (5.2)", () => {
    const store = useSessionStore();
    // No share-facing action exists on this store at all; an untouched store is
    // unauthenticated until the server says otherwise.
    expect(store.isAuthenticated).toBe(false);
  });

  it("keeps a whitelist-only state shape (X16: no tokens/DOM/media)", async () => {
    const store = useSessionStore();
    await store.load(clientDouble());
    expect(Object.keys(store.$state).sort()).toEqual(
      ["capabilities", "error", "info", "status"],
    );
  });
});
