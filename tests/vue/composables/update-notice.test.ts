import { describe, expect, it } from "vitest";
import {
  createUpdateNoticeService,
  readPageRevision,
  RECONNECT_CONFIRM_AFTER_MS,
  type UpdateNoticeEventSource,
} from "@/composables/useUpdateNotice";
import type { FetchLike, ResponseLike } from "@/api/transport";
import type { KeyValueStore } from "@/core/storage";
import { RESUME_STORAGE_KEY, type ResumePosition, type SourceHasher } from "@/core/updateResume";

// 計畫 §1.4.6 / §4.4 / X27: revision comes from meta/root data (never
// document.currentScript); a disconnect never clears the screen — only state
// flags change and refreshing stays a user action; the resume envelope keeps
// its TTL and page/source scope.

const REVISION_A = "a".repeat(64);
const REVISION_B = "b".repeat(64);

function json(body: unknown, status = 200): ResponseLike {
  const text = JSON.stringify(body);
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => (name.toLowerCase() === "content-type" ? "application/json" : null) },
    async json() { return JSON.parse(text) as unknown; },
    async text() { return text; },
    async blob() { return new Blob([text]); },
  };
}

function fakeStorage(initial: Record<string, string> = {}): KeyValueStore & { data: Map<string, string> } {
  const data = new Map(Object.entries(initial));
  return {
    data,
    getItem: (key) => data.get(key) ?? null,
    setItem: (key, value) => { data.set(key, value); },
    removeItem: (key) => { data.delete(key); },
  };
}

function fakeEvents(): UpdateNoticeEventSource & { emit(type: string): void } {
  const listeners = new Map<string, Set<() => void>>();
  return {
    addEventListener(type, listener) {
      const set = listeners.get(type) ?? new Set();
      set.add(listener);
      listeners.set(type, set);
    },
    removeEventListener(type, listener) { listeners.get(type)?.delete(listener); },
    emit(type) { for (const listener of listeners.get(type) ?? []) listener(); },
  };
}

const fakeSubtle: SourceHasher = {
  async digest(_algorithm: string, data: BufferSource): Promise<ArrayBuffer> {
    const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer);
    const out = new Uint8Array(32);
    out[0] = bytes.length ? bytes[0] : 0;
    return out.buffer;
  },
};

function documentWithRevision(content: string | null): Document {
  const doc = document.implementation.createHTMLDocument("probe");
  if (content !== null) {
    const meta = doc.createElement("meta");
    meta.setAttribute("name", "vidora-app-revision");
    meta.setAttribute("content", content);
    doc.head.append(meta);
  }
  return doc;
}

describe("composables/useUpdateNotice revision bootstrap (§4.4, never currentScript)", () => {
  it("reads the revision from the meta tag", () => {
    expect(readPageRevision(documentWithRevision(REVISION_A))).toBe(REVISION_A);
  });

  it("falls back to the root data attribute and rejects malformed values (X03)", () => {
    const doc = document.implementation.createHTMLDocument("probe");
    expect(readPageRevision(doc)).toBe("");
    doc.documentElement.setAttribute("data-app-revision", REVISION_B);
    expect(readPageRevision(doc)).toBe(REVISION_B);
    const bad = documentWithRevision("not-64-hex");
    expect(readPageRevision(bad)).toBe("");
  });
});

describe("composables/useUpdateNotice version check (§1.4.6 斷線不清畫面)", () => {
  it("checks on a back-forward cache restore without duplicating the initial version check", async () => {
    const calls: string[] = [];
    const service = createUpdateNoticeService({
      fetchImpl: async (input) => {
        calls.push(input);
        return json({ revision: REVISION_A, version: "1.0.0" });
      },
      events: window,
      documentRef: documentWithRevision(REVISION_A),
    });
    try {
      window.dispatchEvent(new Event("pageshow"));
      expect(calls).toEqual([]);
      await service.checkNow();
      window.dispatchEvent(Object.assign(new Event("pageshow"), { persisted: true }));
      expect(calls).toEqual(["/api/app-version", "/api/app-version"]);
    } finally {
      service.dispose();
    }
  });

  function setup(response: () => ResponseLike) {
    let nowMs = Date.parse("2026-01-01T00:00:00Z");
    const calls: string[] = [];
    const fetchImpl: FetchLike = async (input) => {
      calls.push(input);
      return response();
    };
    const service = createUpdateNoticeService({
      fetchImpl,
      storage: fakeStorage(),
      events: fakeEvents(),
      documentRef: documentWithRevision(REVISION_A),
      locationHref: () => "https://vidora.test/preview",
      subtle: fakeSubtle,
      now: () => nowMs,
    });
    return { service, calls, advance: (ms: number) => { nowMs += ms; } };
  }

  it("flags a newer revision as changed without reloading anything", async () => {
    const { service, calls } = setup(() => json({ revision: REVISION_A, version: "1.0.0" }));
    await service.checkNow();
    expect(calls).toEqual(["/api/app-version"]);
    expect(service.changed.value).toBe(false);
    service.dispose();

    const newer = setup(() => json({ revision: REVISION_B, version: "1.0.1" }));
    await newer.service.checkNow();
    expect(newer.service.changed.value).toBe(true);
    // 斷線/更新都只換狀態：沒有任何自動 reload 行為 (§1.4.6)。
    expect(newer.service.disconnected.value).toBe(false);
    newer.service.dispose();
  });

  it("treats malformed version payloads as unavailable instead of crashing", async () => {
    const { service } = setup(() => json({ revision: "short", version: 5 }));
    await service.checkNow();
    expect(service.disconnected.value).toBe(true);
    expect(service.latest.value).toBeNull();
    service.dispose();
  });

  it("stays quiet for brief blips and confirms only visible outages (update-notice.ts:157-159)", async () => {
    let healthy = true;
    const { service, advance } = setup(() => {
      if (healthy) return json({ revision: REVISION_A, version: "1" });
      throw new TypeError("offline");
    });
    healthy = false;
    await service.checkNow();
    expect(service.disconnected.value).toBe(true);
    expect(service.reconnected.value).toBe(false);

    advance(RECONNECT_CONFIRM_AFTER_MS);
    healthy = true;
    await service.checkNow();
    expect(service.disconnected.value).toBe(false);
    expect(service.reconnected.value).toBe(true); // outage was visible ≥ 8s
    service.dispose();
  });

  it("keeps transient-error classification aligned with the legacy helper", () => {
    const { service } = setup(() => json({}));
    expect(service.isTransientError({ status: 500 })).toBe(true);
    expect(service.isTransientError({ status: 429 })).toBe(true);
    expect(service.isTransientError({ status: 404 })).toBe(false);
    expect(service.isTransientError({ name: "AbortError" })).toBe(false);
    expect(service.isTransientError({ kind: "cancelled" })).toBe(false);
    expect(service.isTransientError({ kind: "network" })).toBe(true);
  });
});

describe("composables/useUpdateNotice resume envelope (X27 scope + TTL)", () => {
  function setup(storage: ReturnType<typeof fakeStorage>) {
    return createUpdateNoticeService({
      fetchImpl: async () => json({}),
      storage,
      events: fakeEvents(),
      documentRef: document.implementation.createHTMLDocument("probe"),
      locationHref: () => "https://vidora.test/preview",
      subtle: fakeSubtle,
      now: () => Date.parse("2026-01-01T00:00:00Z"),
    });
  }

  it("round-trips positions and consumes them once", async () => {
    const storage = fakeStorage();
    const service = setup(storage);
    const position: ResumePosition = { id: "videoPlayer", source: "d".repeat(64), time: 12.5, rate: 1, paused: false };
    expect(await service.captureResume([position])).toBe(true);
    expect(storage.data.has(RESUME_STORAGE_KEY)).toBe(true);
    expect(storage.data.get(RESUME_STORAGE_KEY)).not.toContain("https://"); // URL never stored

    const sourceHash = await service.restorePosition("videoPlayer", "d".repeat(64));
    // The service matches by the caller-supplied source hash (page hash is
    // derived internally); wrong ids/hashes must find nothing (X27).
    expect(sourceHash?.time).toBe(12.5);
    // The lookup is non-destructive until the seek is actually applied…
    expect((await service.restorePosition("videoPlayer", "d".repeat(64)))?.time).toBe(12.5);
    await service.consumeResume("videoPlayer", "d".repeat(64));
    // …and then the entry is spent exactly once (X27).
    expect(await service.restorePosition("videoPlayer", "d".repeat(64))).toBeNull();
    await service.consumeResume("videoPlayer", "d".repeat(64)); // idempotent no-op
    expect(storage.data.has(RESUME_STORAGE_KEY)).toBe(false);
  });

  it("refuses positions captured for another source identity", async () => {
    const storage = fakeStorage();
    const service = setup(storage);
    await service.captureResume([
      { id: "videoPlayer", source: "d".repeat(64), time: 12.5, rate: 1, paused: false },
    ]);
    expect(await service.restorePosition("videoPlayer", "e".repeat(64))).toBeNull();
  });

  it("forgets resume state on demand", async () => {
    const storage = fakeStorage();
    const service = setup(storage);
    await service.captureResume([
      { id: "videoPlayer", source: "d".repeat(64), time: 1, rate: 1, paused: true },
    ]);
    await service.forgetResume();
    expect(storage.data.has(RESUME_STORAGE_KEY)).toBe(false);
  });
});

describe("composables/useUpdateNotice resume consumption races (X27)", () => {
  function setup(storage: ReturnType<typeof fakeStorage>) {
    return createUpdateNoticeService({
      fetchImpl: async () => json({}),
      storage,
      events: fakeEvents(),
      documentRef: document.implementation.createHTMLDocument("probe"),
      locationHref: () => "https://vidora.test/preview",
      subtle: fakeSubtle,
      now: () => Date.parse("2026-01-01T00:00:00Z"),
    });
  }

  it("concurrent peeks and consumes never resurrect a spent entry", async () => {
    const storage = fakeStorage();
    const service = setup(storage);
    const source = "d".repeat(64);
    await service.captureResume([
      { id: "playerA", source, time: 11, rate: 1, paused: false },
      { id: "playerB", source, time: 22, rate: 1, paused: false },
    ]);
    // Both players look up at the same time (legacy fires per player): each
    // sees its own entry, and concurrent consumes must only remove their own.
    const [first, second] = await Promise.all([
      service.restorePosition("playerA", source),
      service.restorePosition("playerB", source),
    ]);
    expect(first?.time).toBe(11);
    expect(second?.time).toBe(22);
    await Promise.all([
      service.consumeResume("playerA", source),
      service.consumeResume("playerB", source),
    ]);
    expect(await service.restorePosition("playerA", source)).toBeNull();
    expect(await service.restorePosition("playerB", source)).toBeNull();
    expect(storage.data.has(RESUME_STORAGE_KEY)).toBe(false);
  });

  it("a failed capture forgets the stale envelope first (legacy parity)", async () => {
    const storage = fakeStorage();
    const service = setup(storage);
    await service.captureResume([
      { id: "playerA", source: "d".repeat(64), time: 5, rate: 1, paused: true },
    ]);
    // Legacy refresh() forgets before capturing: an empty capture must not
    // leave the previous position eligible after the reload.
    expect(await service.captureResume([])).toBe(false);
    expect(storage.data.has(RESUME_STORAGE_KEY)).toBe(false);
    expect(await service.restorePosition("playerA", "d".repeat(64))).toBeNull();
  });
});
