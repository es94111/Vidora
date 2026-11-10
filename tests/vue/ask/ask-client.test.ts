/**
 * W10 Ask API client — the legacy HTTP contract on the wire (1.4: URLs and
 * fields stay exactly as app.ts): POST /api/videos/{id}/ask with
 * `question`/`frame_data_url`/`google_search`/`snapshot_time_ms`/`history`/
 * `generation_id` (app.ts:3760-3769), GET/DELETE …/chat (:5799/:5831) and
 * POST /api/chat/generations/{id}/cancel (:3926) — all one-shot (Q08: an AI
 * inference is never blindly re-sent, 計畫 5.3).
 */
import { describe, expect, it } from "vitest";
import { createWorkspaceClient, type AskQuestionInput } from "@/api/clients/workspace";
import type { Transport, TransportRequest } from "@/api/transport";
import { httpFailure } from "../captions/helpers";

interface SentCall {
  path: string;
  request: TransportRequest;
}

function recordingTransport(
  respond: (path: string, request: TransportRequest) => unknown,
): { transport: Transport; sent: SentCall[] } {
  const sent: SentCall[] = [];
  const transport: Transport = {
    send: (path, request = {}) => {
      sent.push({ path, request });
      return Promise.resolve({ status: 200, body: respond(path, request) });
    },
  };
  return { transport, sent };
}

const input: AskQuestionInput = {
  question: "這一段在說什麼？",
  frameDataUrl: "data:image/jpeg;base64,AAAA",
  googleSearch: true,
  snapshotTimeMs: 30_000,
  history: [{ role: "user", content: "舊問題", sources: [], web_sources: [] }],
  generationId: "gen-1",
};

describe("W10 Ask API — wire contract", () => {
  it("POST /ask keeps the legacy JSON keys verbatim (app.ts:3760-3769)", async () => {
    const { transport, sent } = recordingTransport(() => ({ answer: "回答", messages: [] }));
    const client = createWorkspaceClient({ transport, onUnauthorized: () => undefined });
    const result = await client.askVideo("A", input);
    expect(sent).toHaveLength(1);
    expect(sent[0].path).toBe("/api/videos/A/ask");
    expect(sent[0].request.method).toBe("POST");
    expect(JSON.parse(String(sent[0].request.body))).toEqual({
      question: "這一段在說什麼？",
      frame_data_url: "data:image/jpeg;base64,AAAA",
      google_search: true,
      snapshot_time_ms: 30_000,
      history: [{ role: "user", content: "舊問題", sources: [], web_sources: [] }],
      generation_id: "gen-1",
    });
    expect(result.answer).toBe("回答");
  });

  it("GET/DELETE …/chat and the generation cancel keep their URLs", async () => {
    const { transport, sent } = recordingTransport((path) => {
      if (path.endsWith("/chat")) return { messages: [] };
      return { generation: { id: "gen-1", status: "cancelled" } };
    });
    const client = createWorkspaceClient({ transport, onUnauthorized: () => undefined });
    await client.getChat("A");
    await client.deleteChat("A");
    await client.cancelGeneration("gen-1");
    expect(sent.map((call) => `${call.request.method ?? "GET"} ${call.path}`)).toEqual([
      "GET /api/videos/A/chat",
      "DELETE /api/videos/A/chat",
      "POST /api/chat/generations/gen-1/cancel",
    ]);
  });

  it("a failed inference is never blind-retried (Q08/X11)", async () => {
    let calls = 0;
    const transport: Transport = {
      send: () => {
        calls += 1;
        return Promise.reject(httpFailure(500, "問答服務暫時無法使用"));
      },
    };
    const client = createWorkspaceClient({ transport, onUnauthorized: () => undefined });
    await expect(client.askVideo("A", input)).rejects.toMatchObject({ kind: "http", status: 500 });
    expect(calls).toBe(1);
  });

  it("an unparseable 200 is an invalid response, never a silent turn (G21)", async () => {
    const { transport } = recordingTransport(() => "not-a-record");
    const client = createWorkspaceClient({ transport, onUnauthorized: () => undefined });
    await expect(client.askVideo("A", input)).rejects.toMatchObject({ kind: "invalid-response" });
  });
});
