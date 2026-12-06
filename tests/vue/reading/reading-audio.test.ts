/**
 * createReadingAudio client-event annotation binding.
 *
 * A browser-side failure is reported to the event endpoint and, when the
 * answer lands, the visible status gains the event code. The annotation
 * is bound to the one failure it belongs to: if the listener has already
 * moved on to another playback whose own (server) error is on screen, the
 * late answer must not overwrite that error's message or event code.
 */
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  createReadingAudio,
  type CloudReadingStatus,
  type ReadingAudioTarget,
} from "../../../frontend/src/reading-audio";

function jsonResponse(body: Record<string, string>, status: number): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function deferredResponse(): { promise: Promise<Response>; resolve: (response: Response) => void } {
  let resolve!: (response: Response) => void;
  const promise = new Promise<Response>((res) => { resolve = res; });
  return { promise, resolve };
}

async function flush(): Promise<void> {
  for (let round = 0; round < 5; round++) {
    await new Promise<void>((resolve) => { setTimeout(resolve, 0); });
  }
}

const targetA: ReadingAudioTarget = { videoId: "A", kind: "intro_zh", provider: "openai", revision: "r1" };
const targetB: ReadingAudioTarget = { videoId: "B", kind: "intro_zh", provider: "openai", revision: "r1" };

describe("reading audio client-event annotation", () => {
  let statuses: CloudReadingStatus[];
  let player: ReturnType<typeof createReadingAudio> | undefined;

  afterEach(() => {
    player?.stop();
    player = undefined;
    vi.unstubAllGlobals();
  });

  function startCollecting(): void {
    statuses = [];
    player = createReadingAudio((status) => { statuses.push(status); });
  }

  function lastStatus(): CloudReadingStatus {
    return statuses[statuses.length - 1];
  }

  it("annotates the still-visible failure with its event code", async () => {
    const gate = deferredResponse();
    vi.stubGlobal("fetch", vi.fn((path: string) => {
      if (path.includes("/reading/client-events")) return gate.promise;
      return Promise.reject(new TypeError("Failed to fetch"));
    }));
    startCollecting();
    player?.start(targetA);
    await flush();
    expect(lastStatus().state).toBe("retry");
    expect(lastStatus().message).toBe("無法載入語音，請檢查網路後再試。");

    gate.resolve(jsonResponse({ event_id: "EVT-AAA" }, 201));
    await flush();
    expect(lastStatus().state).toBe("retry");
    expect(lastStatus().message).toBe("無法載入語音，請檢查網路後再試。（事件編號 EVT-AAA）");
  });

  it("keeps the newer playback's server error when the older report lands late", async () => {
    const gate = deferredResponse();
    vi.stubGlobal("fetch", vi.fn((path: string) => {
      if (path.includes("/reading/client-events")) return gate.promise;
      if (path.includes("/videos/A/")) return Promise.reject(new TypeError("Failed to fetch"));
      return Promise.resolve(jsonResponse({ error: "伺服器合成失敗。", event_id: "EVT-BBB" }, 400));
    }));
    startCollecting();
    // Playback A fails on the network; its client-event report is still
    // in flight when the listener starts playback B.
    player?.start(targetA);
    await flush();
    expect(lastStatus().message).toBe("無法載入語音，請檢查網路後再試。");

    // Playback B reaches the server and fails there; its own error, with
    // its own event code, becomes the visible failure.
    player?.start(targetB);
    await flush();
    expect(lastStatus().state).toBe("error");
    expect(lastStatus().message).toContain("EVT-BBB");

    // A's report finally lands: nothing on screen may change, and A's
    // event code must not appear anywhere.
    gate.resolve(jsonResponse({ event_id: "EVT-AAA" }, 201));
    await flush();
    expect(lastStatus().state).toBe("error");
    expect(lastStatus().message).toContain("EVT-BBB");
    expect(statuses.some((status) => status.message.includes("EVT-AAA"))).toBe(false);
  });
});
