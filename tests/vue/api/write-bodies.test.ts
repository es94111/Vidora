import { describe, expect, it } from "vitest";
import { createTransport, type FetchLike, type ResponseLike } from "@/api/transport";
import { createWorkspaceClient } from "@/api/clients/workspace";

// W09 wire contract (E02/E10): the five write domains carry their legacy JSON
// keys verbatim — `base_revision` / `expected_revision` stay per-domain and are
// never merged. Seam-level tests record pre-serialization bodies; these assert
// the actual wire JSON, so a mapping regression cannot pass silently.

function jsonResponse(status: number, body: unknown): ResponseLike {
  return {
    ok: status >= 200 && status < 300,
    status,
    headers: { get: (name: string) => (name.toLowerCase() === "content-type" ? "application/json" : null) },
    async text() { return JSON.stringify(body); },
    async json() { return body; },
    async blob() { return new Blob([JSON.stringify(body)]); },
  };
}

interface WireCall {
  url: string;
  method: string;
  body: Record<string, unknown> | null;
}

function recordingClient(): { calls: WireCall[]; client: ReturnType<typeof createWorkspaceClient> } {
  const calls: WireCall[] = [];
  const fetchImpl: FetchLike = async (input, init) => {
    const url = String(input);
    calls.push({
      url,
      method: init?.method ?? "GET",
      body: init?.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null,
    });
    // Decode failures are irrelevant here: the wire body is the contract.
    return jsonResponse(200, {});
  };
  const client = createWorkspaceClient({
    transport: createTransport({ fetchImpl }),
    onUnauthorized: () => undefined,
  });
  return { calls, client };
}

describe("W09 write-domain wire bodies (legacy JSON keys verbatim)", () => {
  it("subtitle batch carries base_revision, snake_case ops and omits `regex` for the literal \\N rule (E08)", async () => {
    const { calls, client } = recordingClient();
    await client.putSubtitles("v1", {
      baseRevision: 4,
      operations: [
        { type: "replace", find: "A", replace: "B", field: "both", caseSensitive: true, regex: true, limit: 5 },
        { type: "replace", find: "\\N", replace: " ", field: "both", caseSensitive: false },
        { type: "merge", ids: ["c1", "c2"] },
        { type: "delete", id: "c3" },
        { type: "split_long" },
      ],
    }).catch(() => null);
    const body = calls[0].body as { operations: Array<Record<string, unknown>>; base_revision: number };
    expect(calls[0].url).toBe("/api/videos/v1/subtitles");
    expect(body.base_revision).toBe(4); // per-domain base, never merged
    expect(body.operations[0]).toEqual({
      type: "replace", find: "A", replace: "B", field: "both", case_sensitive: true, regex: true, limit: 5,
    });
    expect(body.operations[1]).toEqual({
      type: "replace", find: "\\N", replace: " ", field: "both", case_sensitive: false,
    });
    expect("regex" in body.operations[1]).toBe(false); // literal rule is never a regex (E08)
    expect(body.operations[2]).toEqual({ type: "merge", ids: ["c1", "c2"] });
    expect(body.operations[3]).toEqual({ type: "delete", id: "c3" });
    expect(body.operations[4]).toEqual({ type: "split_long" });
  });

  it("video tag updates carry the legacy tags array", async () => {
    const { calls, client } = recordingClient();
    await client.updateVideo("v1", { tags: ["ml", "go"] }).catch(() => null);
    expect(calls[0]).toMatchObject({
      method: "PUT",
      url: "/api/videos/v1",
      body: { tags: ["ml", "go"] },
    });
  });

  it("cue writes carry start_ms/end_ms, cue_ids and split_at_ms", async () => {
    const { calls, client } = recordingClient();
    await client.updateTranslationCue("v1", "cue-1", { startMs: 1000, endMs: 2000, text: "字幕" }).catch(() => null);
    await client.mergeTranslationCues("v1", ["a", "b"]).catch(() => null);
    await client.splitTranslationCue("v1", "cue-1", { firstText: "前", secondText: "後", splitAtMs: 1500 }).catch(() => null);
    expect(calls[0]).toMatchObject({
      method: "PUT",
      url: "/api/videos/v1/translation-cues/cue-1",
      body: { start_ms: 1000, end_ms: 2000, text: "字幕" },
    });
    expect(calls[1]).toMatchObject({
      method: "POST",
      url: "/api/videos/v1/translation-cues/merge",
      body: { cue_ids: ["a", "b"] },
    });
    expect(calls[2]).toMatchObject({
      method: "POST",
      url: "/api/videos/v1/translation-cues/cue-1/split",
      body: { first_text: "前", second_text: "後", split_at_ms: 1500 },
    });
  });

  it("chapters carry their own expected_revision + entry ms keys and overwrite_confirmed", async () => {
    const { calls, client } = recordingClient();
    await client.saveChapters("v1", {
      expectedRevision: 9,
      chapters: [
        { title: "一", points: ["重點"], startMs: 0, endMs: 1000 },
        { id: "ch-2", title: "二", points: [], startMs: 1000, endMs: 2000 },
      ],
    }).catch(() => null);
    await client.generateChapters("v1", { expectedRevision: 9, overwriteConfirmed: true }).catch(() => null);
    expect(calls[0]).toMatchObject({
      method: "PUT",
      url: "/api/videos/v1/chapters",
      body: {
        expected_revision: 9,
        chapters: [
          { title: "一", points: ["重點"], start_ms: 0, end_ms: 1000 },
          { id: "ch-2", title: "二", points: [], start_ms: 1000, end_ms: 2000 },
        ],
      },
    });
    expect(calls[1]).toMatchObject({
      method: "POST",
      url: "/api/videos/v1/chapters/generate",
      body: { expected_revision: 9, overwrite_confirmed: true },
    });
  });

  it("keeps the chapter revision as the same JSON integer on the read→write round trip", async () => {
    // The server sends `revision` as a JSON integer and `chapters.Revision`
    // refuses anything else ("expected_revision 必須是非負整數。"). An empty
    // video starts at 0 — the decode must never collapse it to null/string.
    const calls: WireCall[] = [];
    const fetchImpl: FetchLike = async (input, init) => {
      const url = String(input);
      if (!init?.method || init.method === "GET") {
        return jsonResponse(200, {
          video_id: "v1",
          revision: 0,
          source_revision: 0,
          source_version: "",
          needs_update: false,
          manually_edited: false,
          model: "",
          updated_at: null,
          chapters: [],
        });
      }
      calls.push({ url, method: init.method, body: init.body ? (JSON.parse(String(init.body)) as Record<string, unknown>) : null });
      return jsonResponse(200, {});
    };
    const client = createWorkspaceClient({
      transport: createTransport({ fetchImpl }),
      onUnauthorized: () => undefined,
    });

    const info = await client.getChapters("v1");
    expect(info.revision).toBe(0);
    await client.generateChapters("v1", { expectedRevision: info.revision, overwriteConfirmed: false }).catch(() => null);
    await client.saveChapters("v1", { expectedRevision: info.revision, chapters: [] }).catch(() => null);
    expect(calls[0]?.body).toEqual({ expected_revision: 0, overwrite_confirmed: false });
    expect(calls[1]?.body).toEqual({ expected_revision: 0, chapters: [] });
  });
});
