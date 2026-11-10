import { describe, expect, it } from "vitest";
import {
  clampResumeTime,
  consumeResumePosition,
  createResumeEnvelope,
  decodeResumeEnvelope,
  encodeResumeEnvelope,
  findResumePosition,
  fingerprintSource,
  isValidResumePosition,
  RESUME_MAX_PLAYERS,
  RESUME_TTL_MS,
  type SourceHasher,
} from "@/core/updateResume";

// 計畫 X27 / P04 / D04: the `vidora:update-resume:v1` envelope keeps its TTL
// and page/source identity verification (update-notice.ts:35-38, 75-104,
// 151-169). A resume captured for one page/video must never apply elsewhere.

const PAGE = "b".repeat(64);
const SOURCE_A = "c".repeat(64);
const SOURCE_B = "d".repeat(64);
const NOW = Date.parse("2026-01-01T00:00:00Z");

function position(overrides: Partial<{ id: string; source: string; time: number; rate: number; paused: boolean }> = {}) {
  return { id: "videoPlayer", source: SOURCE_A, time: 12.5, rate: 1, paused: false, ...overrides };
}

describe("core/updateResume envelope validation", () => {
  it("round-trips a valid envelope", () => {
    const envelope = createResumeEnvelope(PAGE, [position()], NOW);
    expect(envelope).not.toBeNull();
    const encoded = envelope ? encodeResumeEnvelope(envelope) : "";
    const decoded = decodeResumeEnvelope(encoded, NOW + 1000, PAGE);
    expect(decoded?.players).toEqual([position()]);
  });

  it("expires after the ~10 minute TTL and rejects future timestamps", () => {
    const envelope = createResumeEnvelope(PAGE, [position()], NOW);
    const encoded = envelope ? encodeResumeEnvelope(envelope) : "";
    expect(decodeResumeEnvelope(encoded, NOW + RESUME_TTL_MS, PAGE)).not.toBeNull();
    expect(decodeResumeEnvelope(encoded, NOW + RESUME_TTL_MS + 1, PAGE)).toBeNull();
    expect(decodeResumeEnvelope(encoded, NOW - 1, PAGE)).toBeNull(); // future createdAt
  });

  it("refuses envelopes from a different page identity (X27)", () => {
    const envelope = createResumeEnvelope(PAGE, [position()], NOW);
    const encoded = envelope ? encodeResumeEnvelope(envelope) : "";
    expect(decodeResumeEnvelope(encoded, NOW, "e".repeat(64))).toBeNull();
  });

  it("never matches a position to another source or player (X27 A 片不套 B)", () => {
    const envelope = createResumeEnvelope(PAGE, [position({ source: SOURCE_A })], NOW);
    const decoded = decodeResumeEnvelope(
      envelope ? encodeResumeEnvelope(envelope) : "",
      NOW,
      PAGE,
    );
    expect(findResumePosition(decoded, "videoPlayer", SOURCE_A)).not.toBeNull();
    expect(findResumePosition(decoded, "videoPlayer", SOURCE_B)).toBeNull();
    expect(findResumePosition(decoded, "otherPlayer", SOURCE_A)).toBeNull();
  });

  it("validates position shapes strictly (update-notice.ts validPosition)", () => {
    expect(isValidResumePosition(position())).toBe(true);
    expect(isValidResumePosition({ ...position(), id: "bad id!" })).toBe(false);
    expect(isValidResumePosition({ ...position(), time: -1 })).toBe(false);
    expect(isValidResumePosition({ ...position(), rate: 0.24 })).toBe(false);
    expect(isValidResumePosition({ ...position(), rate: 4.1 })).toBe(false);
    expect(isValidResumePosition({ ...position(), paused: "yes" })).toBe(false);
    expect(isValidResumePosition({ ...position(), source: "not-hex-64" })).toBe(false);
    expect(isValidResumePosition(null)).toBe(false);
  });

  it("rejects corrupt, oversized or malformed stored values safely (X32/U06)", () => {
    expect(decodeResumeEnvelope("{corrupt", NOW, PAGE)).toBeNull();
    expect(decodeResumeEnvelope(null, NOW, PAGE)).toBeNull();
    expect(decodeResumeEnvelope(JSON.stringify({ page: PAGE, createdAt: NOW }), NOW, PAGE)).toBeNull();
    const many = Array.from({ length: RESUME_MAX_PLAYERS + 1 }, (_, index) =>
      position({ id: `p${index}` }));
    expect(createResumeEnvelope(PAGE, many, NOW)).toBeNull();
    expect(createResumeEnvelope("short", [position()], NOW)).toBeNull();
    expect(createResumeEnvelope(PAGE, [position()], Number.NaN)).toBeNull();
    expect(createResumeEnvelope(PAGE, [], NOW)).toBeNull();
  });

  it("consumes a restored entry exactly once (update-notice.ts:163-169)", () => {
    const envelope = createResumeEnvelope(PAGE, [position({ id: "p1" }), position({ id: "p2" })], NOW);
    const decoded = decodeResumeEnvelope(
      envelope ? encodeResumeEnvelope(envelope) : "",
      NOW,
      PAGE,
    );
    const first = consumeResumePosition(decoded, "p1", SOURCE_A);
    expect(first.position?.id).toBe("p1");
    expect(first.remaining.map((item) => item.id)).toEqual(["p2"]);
    const again = consumeResumePosition({ ...decoded!, players: first.remaining }, "p1", SOURCE_A);
    expect(again.position).toBeNull();
  });

  it("clamps restores away from the very end (update-notice.ts:155)", () => {
    expect(clampResumeTime(10, 20)).toBe(10);
    expect(clampResumeTime(19.95, 20)).toBe(19.9);
    expect(clampResumeTime(50, 20)).toBe(19.9);
    expect(clampResumeTime(5, 0)).toBe(0);
  });
});

describe("core/updateResume fingerprint", () => {
  const fakeSubtle: SourceHasher = {
    async digest(_algorithm: string, data: BufferSource): Promise<ArrayBuffer> {
      const bytes = data instanceof ArrayBuffer ? new Uint8Array(data) : new Uint8Array(data.buffer);
      const out = new Uint8Array(32);
      for (let index = 0; index < out.length; index += 1) {
        out[index] = bytes.length ? bytes[index % bytes.length] : 0;
      }
      return out.buffer;
    },
  };

  it("hashes identities to 64-hex and never stores the raw URL", async () => {
    const hash = await fingerprintSource("https://vidora.test/s/abc/", fakeSubtle);
    expect(hash).toMatch(/^[a-f0-9]{64}$/);
    expect(hash).not.toContain("vidora");
  });

  it("returns empty string when crypto fails (no resume, no crash)", async () => {
    const broken: SourceHasher = {
      async digest(): Promise<ArrayBuffer> {
        throw new Error("crypto blocked");
      },
    };
    expect(await fingerprintSource("x", broken)).toBe("");
    expect(await fingerprintSource("", fakeSubtle)).toBe("");
  });
});
