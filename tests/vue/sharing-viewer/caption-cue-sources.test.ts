/**
 * The guest player receives each translation cue's source segment ids, so a
 * word-aligned translation holds through the pauses of its own segment instead
 * of flashing「（尚未翻譯）」(captions.ts heldTranslation).
 */
import { describe, expect, it } from "vitest";
import { decodeShareViewerCaptions, shareCaptionsEngineData } from "@/features/sharing/types";

describe("share caption cues keep their source segments", () => {
  it("decodes source_segment_ids and drops malformed ids", () => {
    const captions = decodeShareViewerCaptions({
      enabled: true,
      id: "video-A",
      segments: [{ id: 1, ordinal: 0, start_ms: 0, end_ms: 1000, source_text: "one two" }],
      translation_cues: [
        { id: 4, start_ms: 100, end_ms: 400, text: "一", source_segment_ids: ["1", 2, null, { id: 3 }, Number.NaN] },
        { id: 5, start_ms: 600, end_ms: 900, text: "二", source_text: "two words." },
      ],
    });
    expect(captions?.translationCues).toEqual([
      { start_ms: 100, end_ms: 400, text: "一", source_segment_ids: ["1", 2] },
      { start_ms: 600, end_ms: 900, text: "二", source_text: "two words." },
    ]);
    const data = shareCaptionsEngineData(captions!, {});
    expect(data.translation_cues?.[0].source_segment_ids).toEqual(["1", 2]);
    expect(data.translation_cues?.[1].source_text).toEqual("two words.");
  });
});
