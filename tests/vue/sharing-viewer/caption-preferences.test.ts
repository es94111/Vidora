/**
 * Share caption preference scope — S10/X26/X32 (share.ts:690-822,
 * preferenceScope.ts).
 *
 * The X26 regression: one share link × one video is one preference namespace.
 * Priority is per-video → share last-used → the share's defaults; reset clears
 * exactly that scope's two legacy keys; another share's keys never collide.
 */
import { describe, expect, it } from "vitest";
import { createCaptionPreferenceStore } from "@/features/sharing/viewer/captionPreferences";
import { sharePreferenceKeys } from "@/features/sharing/preferenceScope";
import type { ShareViewerCaptions } from "@/features/sharing/types";
import type {
  CaptionsGlobalApi,
  CaptionsPlaybackMode,
  CaptionsSettings,
} from "@/adapters/classicEngines";
import { memoryStorage } from "./helpers";

const api: Pick<CaptionsGlobalApi, "normaliseValues" | "playbackMode"> = {
  normaliseValues: (values: CaptionsSettings): Record<string, string | number | boolean> => {
    const plain: Record<string, string | number | boolean> = {};
    for (const [key, value] of Object.entries(values)) {
      if (typeof value === "string" || typeof value === "number" || typeof value === "boolean") plain[key] = value;
    }
    return plain;
  },
  playbackMode: (
    settings: CaptionsSettings | undefined,
  ): CaptionsPlaybackMode => {
    const mode = settings?.caption_mode;
    return typeof mode === "string" && (mode === "none" || mode === "translated") ? mode : "bilingual";
  },
};

function captions(shareId: string, videoId: string): ShareViewerCaptions {
  return {
    enabled: true,
    videoId,
    revision: 1,
    preferenceScope: { share_id: shareId, video_id: videoId },
    schema: { fields: [], groups: [] },
    durationMs: 60_000,
    settings: { caption_mode: "bilingual", caption_format: "vtt" },
    segments: [],
    translationCues: [],
    layout: null,
  };
}

describe("X26 preference scope derivation (share.ts:797-800)", () => {
  it("derives both legacy keys for a well-shaped share×video scope", () => {
    expect(sharePreferenceKeys({ share_id: "share-1", video_id: "video-a" }, "video-a")).toEqual({
      perVideo: "vidora:share-captions:v1:share-1:video-a",
      perShareLastUsed: "vidora:share-caption-last:v1:share-1",
    });
  });

  it("refuses keys when the scope is missing, malformed or foreign (X26 root cause)", () => {
    expect(sharePreferenceKeys({ share_id: "share-1", video_id: "video-b" }, "video-a")).toBeNull();
    expect(sharePreferenceKeys({ share_id: "bad id!", video_id: "video-a" }, "video-a")).toBeNull();
    expect(sharePreferenceKeys(null, "video-a")).toBeNull();
  });
});

describe("S10 viewer caption preferences", () => {
  it("loads per-video → share last-used → defaults in that order", () => {
    const storage = memoryStorage();
    const perVideo = createCaptionPreferenceStore({ api, storage });
    const shareLast = createCaptionPreferenceStore({ api, storage });
    const fresh = createCaptionPreferenceStore({ api, storage });

    shareLast.attach(captions("share-1", "video-b"));
    shareLast.update({ caption_mode: "translated" });
    expect(storage.data.get("vidora:share-caption-last:v1:share-1")).toContain("translated");

    // video-a has no own value → falls back to the share's last used.
    perVideo.attach(captions("share-1", "video-a"));
    expect(perVideo.mode()).toBe("translated");

    // video-a adjusts its own value → wins over the share last-used.
    perVideo.update({ caption_mode: "none" });
    expect(perVideo.mode()).toBe("none");
    const reloaded = createCaptionPreferenceStore({ api, storage });
    reloaded.attach(captions("share-1", "video-a"));
    expect(reloaded.mode()).toBe("none");

    // A video of another *share* never sees those values (X26).
    fresh.attach(captions("share-2", "video-a"));
    expect(fresh.mode()).toBe("bilingual");
  });

  it("shows a video in Chinese once, whatever was chosen for another one", () => {
    const prefs = createCaptionPreferenceStore({ api, storage: memoryStorage() });
    prefs.attach({ ...captions("share-1", "video-a"), chineseOnly: true });
    expect(prefs.mode()).toBe("translated");
    prefs.update({ caption_mode: "bilingual" });
    expect(prefs.mode()).toBe("translated");
    prefs.update({ caption_mode: "none" });
    expect(prefs.mode()).toBe("none");
    prefs.update({ caption_mode: "bilingual" });
    prefs.attach(captions("share-1", "video-b"));
    expect(prefs.mode()).toBe("bilingual");
  });

  it("reset clears exactly this share×video scope and restores the owner defaults", () => {
    const storage = memoryStorage();
    const store = createCaptionPreferenceStore({ api, storage });
    store.attach(captions("share-1", "video-a"));
    store.update({ caption_mode: "none", caption_format: "ass" });
    expect(storage.data.has("vidora:share-captions:v1:share-1:video-a")).toBe(true);
    expect(storage.data.has("vidora:share-caption-last:v1:share-1")).toBe(true);

    store.reset();
    expect(storage.data.has("vidora:share-captions:v1:share-1:video-a")).toBe(false);
    expect(storage.data.has("vidora:share-caption-last:v1:share-1")).toBe(false);
    // 恢復分享者預設 — the shipped settings are back (share.ts:818-819).
    expect(store.mode()).toBe("bilingual");
    expect(store.format()).toBe("vtt");

    // A different video of the same share keeps its own namespace intact.
    const other = createCaptionPreferenceStore({ api, storage });
    other.attach(captions("share-1", "video-b"));
    other.update({ caption_mode: "translated" });
    store.attach(captions("share-1", "video-a"));
    store.reset();
    expect(storage.data.has("vidora:share-captions:v1:share-1:video-b")).toBe(true);
  });

  it("maps the legacy mode aliases and never persists non-schema noise", () => {
    const storage = memoryStorage();
    const store = createCaptionPreferenceStore({ api, storage });
    store.attach(captions("share-1", "video-a"));
    store.update({ caption_mode: "original", caption_format: "srt", bogus_key: "x" });
    expect(store.mode()).toBe("bilingual");
    expect(store.format()).toBe("vtt");
    const raw = storage.data.get("vidora:share-captions:v1:share-1:video-a") ?? "";
    expect(raw).not.toContain("bogus_key");
    expect(raw).not.toContain("srt");
  });

  it("keeps adjustments in memory when browser storage is blocked (U06/X32)", () => {
    const store = createCaptionPreferenceStore({ api, storage: null });
    store.attach(captions("share-1", "video-a"));
    store.update({ caption_mode: "translated" });
    expect(store.mode()).toBe("translated");
    expect(() => store.reset()).not.toThrow();
    expect(store.mode()).toBe("bilingual");
  });

  it("survives a corrupt stored value without breaking startup (X32)", () => {
    const storage = memoryStorage();
    storage.setItem("vidora:share-captions:v1:share-1:video-a", "{not json");
    const store = createCaptionPreferenceStore({ api, storage });
    store.attach(captions("share-1", "video-a"));
    expect(store.mode()).toBe("bilingual");
  });
});
