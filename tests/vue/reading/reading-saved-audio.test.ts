import { afterEach, describe, expect, it, vi } from "vitest";
import { createReadingAudio } from "../../../frontend/src/reading-audio";
import {
  createSavedSpeechSession,
  savedSpeechPresentation,
  type SavedSpeechState,
  type SavedSpeechVersion,
} from "../../../frontend/src/reading-saved-audio";

const target = { videoId: "video-test", kind: "transcript_original", revision: "r1" };
const version: SavedSpeechVersion = {
  id: "stored-version", status: "completed", revision: "r1", provider: "elevenlabs",
  voice: "existing-voice", voice_label: "我的音色", completed_at: "2026-12-07T04:00:00Z",
  ready_parts: 2, total_parts: 2, first_part_ready: true, current: true, retry_requires_confirmation: false,
};
const matched = { status: "completed", revision: "r1", active: version, candidate: null, can_generate: false };

function json(value: object, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}

describe("saved reading", () => {
  let session: ReturnType<typeof createSavedSpeechSession> | undefined;
  afterEach(() => {
    session?.setTarget(undefined);
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it("exposes saved audio even when there is no available provider", async () => {
    const fetch = vi.fn(async () => json(matched));
    const play = vi.fn();
    let state: SavedSpeechState = { busy: false, error: "" };
    vi.stubGlobal("fetch", fetch);
    session = createSavedSpeechSession((next) => { state = next; }, play);
    session.setTarget(target);
    await vi.waitFor(() => expect(savedSpeechPresentation(state).message).toContain("我的音色"));
    const action = savedSpeechPresentation(state).actions.find((item) => item.label === "播放已存語音");
    expect(action).toBeDefined();
    if (action) await session.dispatch(action);
    expect(play.mock.calls[0]?.[0]).toMatchObject({ generationId: version.id });
    expect(typeof play.mock.calls[0]?.[1]).toBe("string");
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(expect.stringContaining("/generations?"), expect.objectContaining({ method: "GET" }));
  });

  it("requires confirmation to replace the current version", async () => {
    const request = vi.fn(async (_path: string, init: RequestInit) => init.method === "POST"
      ? json({ ...version, id: "new-version", status: "generating", first_part_ready: false }, 202)
      : json({ ...matched, can_generate: true }));
    vi.stubGlobal("fetch", request);
    const confirm = vi.spyOn(window, "confirm").mockReturnValueOnce(false).mockReturnValueOnce(true);
    let state: SavedSpeechState = { busy: false, error: "" };
    session = createSavedSpeechSession((next) => { state = next; }, vi.fn());
    session.setTarget({ ...target, provider: "elevenlabs" });
    await vi.waitFor(() => expect(savedSpeechPresentation(state).actions.some((item) => item.kind === "replace")).toBe(true));
    const action = savedSpeechPresentation(state).actions.find((item) => item.kind === "replace");
    if (!action) throw new Error("missing replacement action");
    await session.dispatch(action);
    expect(request).toHaveBeenCalledTimes(1);
    await session.dispatch(action);
    expect(confirm).toHaveBeenCalledTimes(2);
    const generated = request.mock.calls.find(([, init]) => init.method === "POST");
    expect(JSON.parse(String(generated?.[1].body))).toMatchObject({
      mode: "regenerate", confirmed: true, expected_generation_id: version.id,
    });
  });

  it("keeps saved playback on read-only endpoints when a part needs repair", async () => {
    const request = vi.fn(async (path: string) => path.includes("/parts/")
      ? json({ error: "已存朗讀音檔遺失或損壞，請選擇修復。" }, 409)
      : json({ ...version, status: "needs_repair" }));
    vi.stubGlobal("fetch", request);
    const status = vi.fn();
    const player = createReadingAudio(status);
    player.start({ ...target, provider: "elevenlabs", generationId: version.id }, 1.5);
    await vi.waitFor(() => expect(status).toHaveBeenCalledWith({ state: "error", message: expect.stringContaining("請選擇修復") }));
    expect(request.mock.calls.map(([path]) => path)).toEqual([
      "/api/videos/video-test/reading/speech/generations/stored-version/parts/0",
      "/api/videos/video-test/reading/speech/generations/stored-version",
    ]);
    player.stop();
  });
});
