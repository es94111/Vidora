import { afterEach, describe, expect, it } from "vitest";
import { isApiError, type ApiError } from "@/api/errors";
import {
  CHUNK_CANCELLED_MESSAGE,
  CHUNK_NETWORK_MESSAGE,
  CHUNK_TIMEOUT_MESSAGE,
  CHUNK_TOO_LARGE_MESSAGE,
  UPLOAD_CHUNK_TIMEOUT_MS,
  createXhrChunkSender,
  type XhrFactory,
} from "@/features/upload/chunkSender";

// 5.7 / X13: the chunk stream stays on XMLHttpRequest — this suite pins the
// wire contract (PUT + application/octet-stream + 300,000 ms bound + upload
// progress events) and the legacy failure copy so a fetch rewrite cannot slip
// through unnoticed.

type Listener = (event: Event) => void;

class FakeUploadTarget {
  listeners = new Map<string, Listener[]>();

  addEventListener(type: string, listener: Listener): void {
    const list = this.listeners.get(type) ?? [];
    list.push(listener);
    this.listeners.set(type, list);
  }

  fire(type: string, event: Event): void {
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }
}

class FakeXhr {
  method = "";
  url = "";
  headers: Record<string, string> = {};
  timeout = 0;
  body: Blob | null = null;
  status = 0;
  responseText = "";
  aborted = false;
  sent = false;
  upload = new FakeUploadTarget();
  listeners = new Map<string, Listener[]>();

  addEventListener(type: string, listener: Listener): void {
    const list = this.listeners.get(type) ?? [];
    list.push(listener);
    this.listeners.set(type, list);
  }

  fire(type: string, event: Event = new Event(type)): void {
    for (const listener of this.listeners.get(type) ?? []) listener(event);
  }

  open(method: string, url: string): void {
    this.method = method;
    this.url = url;
  }

  setRequestHeader(name: string, value: string): void {
    this.headers[name] = value;
  }

  send(body: Blob): void {
    this.sent = true;
    this.body = body;
  }

  abort(): void {
    this.aborted = true;
    this.fire("abort");
  }
}

function harness(): { xhrs: FakeXhr[]; factory: XhrFactory } {
  const xhrs: FakeXhr[] = [];
  return {
    xhrs,
    factory: () => {
      const xhr = new FakeXhr();
      xhrs.push(xhr);
      return xhr as unknown as XMLHttpRequest;
    },
  };
}

function progressEvent(loaded: number, lengthComputable = true): Event {
  const event = new Event("progress") as Event & { loaded: number; lengthComputable: boolean };
  event.loaded = loaded;
  event.lengthComputable = lengthComputable;
  return event;
}

function apiErrorOf(cause: unknown): ApiError {
  if (!isApiError(cause)) throw new Error(`expected ApiError, got ${String(cause)}`);
  return cause;
}

let active: Array<() => void> = [];

afterEach(() => {
  for (const cleanup of active) cleanup();
  active = [];
});

describe("features/upload/chunkSender — XHR protocol (計畫 5.7)", () => {
  it("sends each chunk as an octet-stream PUT with progress events and the legacy timeout", async () => {
    const { xhrs, factory } = harness();
    const sender = createXhrChunkSender(factory);
    const seen: number[] = [];
    const blob = new Blob([new Uint8Array(8)]);

    const pending = sender("/api/videos/v1/uploads/up-1?offset=4194304", blob, (loaded) => seen.push(loaded));
    const xhr = xhrs[0];
    expect(xhr.method).toBe("PUT");
    expect(xhr.url).toBe("/api/videos/v1/uploads/up-1?offset=4194304");
    expect(xhr.headers["Content-Type"]).toBe("application/octet-stream");
    expect(xhr.timeout).toBe(300_000);
    expect(UPLOAD_CHUNK_TIMEOUT_MS).toBe(300_000);
    expect(xhr.body).toBe(blob);

    xhr.upload.fire("progress", progressEvent(3));
    xhr.upload.fire("progress", progressEvent(99, false)); // non-computable is ignored
    xhr.upload.fire("progress", progressEvent(8));
    xhr.status = 200;
    xhr.responseText = JSON.stringify({ upload: { upload_id: "up-1", offset: 4194312, chunk_size: 4194304, size: 10 } });
    xhr.fire("load");

    const upload = await pending;
    expect(seen).toEqual([3, 8]);
    expect(upload).toEqual({ uploadId: "up-1", offset: 4194312, chunkSize: 4194304, size: 10 });
  });

  it("keeps the legacy 413 / HTTP fallback / payload.error message rules", async () => {
    const cases: Array<{ status: number; body: string; message: string }> = [
      { status: 413, body: "{}", message: CHUNK_TOO_LARGE_MESSAGE },
      { status: 413, body: JSON.stringify({ error: "custom limit" }), message: "custom limit" },
      { status: 500, body: "{}", message: "Request failed (500)" },
    ];
    for (const testCase of cases) {
      const { xhrs, factory } = harness();
      const sender = createXhrChunkSender(factory);
      const pending = sender("/api/videos/v1/uploads/up-1?offset=0", new Blob([new Uint8Array(1)]), () => undefined);
      const xhr = xhrs[0];
      xhr.status = testCase.status;
      xhr.responseText = testCase.body;
      xhr.fire("load");
      const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
      expect(error.kind).toBe("http");
      expect(error.message).toBe(testCase.message);
    }
  });

  it("distinguishes network drop, timeout and cancellation with the legacy copy", async () => {
    {
      const { xhrs, factory } = harness();
      const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined);
      xhrs[0].fire("error");
      const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
      expect(error).toMatchObject({ kind: "network", message: CHUNK_NETWORK_MESSAGE });
    }
    {
      const { xhrs, factory } = harness();
      const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined);
      xhrs[0].fire("timeout");
      const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
      expect(error).toMatchObject({ kind: "timeout", message: CHUNK_TIMEOUT_MESSAGE });
    }
    {
      const { xhrs, factory } = harness();
      const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined);
      xhrs[0].fire("abort");
      const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
      expect(error).toMatchObject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
    }
  });

  it("aborts the in-flight XHR when the cancel signal fires (F04)", async () => {
    const { xhrs, factory } = harness();
    const controller = new AbortController();
    const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined, controller.signal);
    controller.abort();
    const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
    expect(xhrs[0].aborted).toBe(true);
    expect(error).toMatchObject({ kind: "cancelled", message: CHUNK_CANCELLED_MESSAGE });
  });

  it("never sends on an already-aborted signal", async () => {
    const { xhrs, factory } = harness();
    const controller = new AbortController();
    controller.abort();
    const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined, controller.signal);
    const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
    expect(xhrs).toHaveLength(0);
    expect(error.kind).toBe("cancelled");
  });

  it("classifies an unparseable 2xx body as invalid-response instead of trusting it", async () => {
    const { xhrs, factory } = harness();
    const pending = createXhrChunkSender(factory)("/p", new Blob(), () => undefined);
    const xhr = xhrs[0];
    xhr.status = 200;
    xhr.responseText = "<html>oops";
    xhr.fire("load");
    const error = apiErrorOf(await pending.then(() => null, (cause: unknown) => cause));
    expect(error).toMatchObject({ kind: "invalid-response", detail: "malformed-json" });
  });
});
