/// <reference types="node" />
/**
 * Share form contracts: request-body serialization must match the legacy
 * `share-manager.ts` literals (S01 契約不變), the S02/X12 expiry rule keeps
 * untouched instants exact, and the X26 caption-preference scope serialization
 * is locked against the share.ts fixtures.
 *
 * 留待真實瀏覽器／Go E2E：datetime-local 的實機輸入法／DST 顯示、剪貼簿權限。
 */
import { describe, expect, it } from "vitest";
import {
  absoluteShareUrl,
  buildCreatePayload,
  buildSettingsPayload,
  diffShareSettings,
  formatPickerDuration,
  localExpiry,
  parseAiLimit,
  parseAllowedEmails,
  parseViewLimit,
  pickerMetaText,
  selectionValues,
  settingsFormFromShare,
  videoDisplayTitle,
  type PasswordMode,
} from "@/features/sharing/form";
import { sharePreferenceKeys } from "@/features/sharing/preferenceScope";
import { formatTimestamp, toInputValue, fromInputValue } from "@/core/time";
import { SHARE_COPY } from "@/features/sharing/copy";
import { folderShareItem, folderVideo, shareItem } from "./fixtures";

const NOW = Date.parse("2026-06-01T00:00:00.000Z");

function formValues(overrides: Partial<ReturnType<typeof settingsFormFromShare>> = {}) {
  return {
    ...settingsFormFromShare(shareItem(), "Asia/Taipei"),
    ...overrides,
  };
}

describe("share settings payload (share-manager.ts:381-406 literal)", () => {
  it("serializes the legacy key set and values (capability flags included)", () => {
    const payload = buildSettingsPayload(
      shareItem({ settingsRevision: 7, maxViews: 10, allowedEmails: ["a@example.com"] }),
      shareItem({ settingsRevision: 7, maxViews: 10, allowedEmails: ["a@example.com"] }),
      formValues({
        label: "  新名稱  ",
        maxViewsInput: "20",
        allowedEmailsInput: "B@example.com, a@example.com",
        watermarkEnabled: false,
        watermarkText: "  ",
        subtitlesEnabled: true,
        allowChapters: true,
      }),
      "Asia/Taipei",
      NOW,
    );
    expect(payload).toEqual({
      expected_settings_revision: 7,
      label: "新名稱",
      max_views: 20,
      allowed_emails: ["b@example.com", "a@example.com"],
      watermark_enabled: false,
      watermark_text: "僅供授權觀看", // empty → legacy default (:383)
      subtitles_enabled: true,
      allow_chapters: true,
    });
  });

  it("keeps untouched expiries exact — no expires_at key (:396-397)", () => {
    const share = shareItem({ expiresAt: "2020-01-01T00:00:00.000Z" }); // already expired
    const initial = toInputValue(share.expiresAt, "Asia/Taipei");
    const payload = buildSettingsPayload(
      share,
      share,
      formValues({ expiresInput: initial, initialExpiryInput: initial }),
      "Asia/Taipei",
      NOW,
    );
    expect("expires_at" in payload).toBe(false);
  });

  it("converts a changed expiry exactly once and demands the future", () => {
    const values = formValues({
      expiresInput: "2026-07-01T12:00:00",
      initialExpiryInput: "",
    });
    const payload = buildSettingsPayload(shareItem(), shareItem(), values, "Asia/Taipei", NOW);
    // Taipei input → UTC ISO, one conversion only (X18).
    expect(payload.expires_at).toBe("2026-07-01T04:00:00.000Z");
    expect(() => buildSettingsPayload(
      shareItem(),
      shareItem(),
      formValues({ expiresInput: "2020-01-01T00:00:00", initialExpiryInput: "" }),
      "Asia/Taipei",
      NOW,
    )).toThrow(SHARE_COPY.expiryInPast);
    expect(localExpiry("", "Asia/Taipei", NOW)).toBeNull();
  });

  it("handles the three password modes like :398-402", () => {
    const base = shareItem({ passwordProtected: true });
    expect("password" in buildSettingsPayload(base, base, formValues(), "Asia/Taipei", NOW)).toBe(false);
    expect(buildSettingsPayload(
      base,
      base,
      formValues({ passwordMode: "change", password: "12345678" }),
      "Asia/Taipei",
      NOW,
    ).password).toBe("12345678");
    expect(buildSettingsPayload(
      base,
      base,
      formValues({ passwordMode: "remove" }),
      "Asia/Taipei",
      NOW,
    ).password).toBe("");
    expect(() => buildSettingsPayload(
      base,
      base,
      formValues({ passwordMode: "change", password: "short" }),
      "Asia/Taipei",
      NOW,
    )).toThrow(SHARE_COPY.passwordSettingsInvalid);
    expect(() => buildSettingsPayload(
      base,
      base,
      formValues({ passwordMode: "bogus" as PasswordMode }),
      "Asia/Taipei",
      NOW,
    )).toThrow(SHARE_COPY.passwordModeInvalid);
  });

  it("keeps the legacy validation order and copy", () => {
    expect(() => buildSettingsPayload(
      shareItem(),
      shareItem(),
      formValues({ maxViewsInput: "0", allowedEmailsInput: "not-an-email" }),
      "Asia/Taipei",
      NOW,
    )).toThrow(SHARE_COPY.viewLimitInvalid); // max checked before emails (:386-387)
    expect(() => buildSettingsPayload(
      shareItem(),
      shareItem(),
      formValues({ label: "x".repeat(81) }),
      "Asia/Taipei",
      NOW,
    )).toThrow(SHARE_COPY.labelTooLong);
    expect(() => parseAllowedEmails(Array.from({ length: 21 }, (_, i) => `a${i}@b.co`).join("\n")))
      .toThrow(SHARE_COPY.emailsInvalid);
    expect(parseAllowedEmails(" A@B.CO ; a@b.co，c@d.co \n")).toEqual(["a@b.co", "c@d.co"]);
    expect(parseViewLimit("")).toBeNull();
    expect(parseViewLimit("1000000")).toBe(1000000);
    expect(() => parseViewLimit("1000001")).toThrow(SHARE_COPY.viewLimitInvalid);
    expect(parseAiLimit("")).toBeNull();
    expect(parseAiLimit("0")).toBe(0);
    expect(() => parseAiLimit("x")).toThrow(SHARE_COPY.aiLimitInvalid);
  });

  it("diffs remote changes for the X12 comparison line", () => {
    const base = shareItem({ label: "A", maxViews: 10 });
    const remote = shareItem({ label: "B", maxViews: 10, expiresAt: "2026-01-01T00:00:00.000Z" });
    expect(diffShareSettings(base, remote)).toEqual(["label", "expires_at"]);
    expect(diffShareSettings(base, base)).toEqual([]);
  });
});

describe("share create payload (share-manager.ts:896-905 literal)", () => {
  const values = {
    label: "客戶審閱",
    password: "",
    expiresInput: "",
    maxViewsInput: "",
    allowedEmailsInput: "",
    watermarkEnabled: true,
    watermarkText: "",
    subtitlesEnabled: true,
    allowChapters: false,
    videoIds: ["v-a", "v-b"],
  };

  it("omits video_ids and password for single-video shares", () => {
    const payload = buildCreatePayload(values, { folderMode: false, zone: "Asia/Taipei", now: NOW });
    expect(payload).toEqual({
      label: "客戶審閱",
      expires_at: null,
      max_views: null,
      allowed_emails: [],
      watermark_enabled: true,
      watermark_text: "僅供授權觀看",
      subtitles_enabled: true,
      allow_chapters: false,
    });
    expect("video_ids" in payload).toBe(false);
    expect("password" in payload).toBe(false);
  });

  it("includes video_ids only for folder shares and keeps the picker order", () => {
    const payload = buildCreatePayload(
      { ...values, password: "12345678", expiresInput: "2026-07-01T08:00:00" },
      { folderMode: true, zone: "Asia/Taipei", now: NOW },
    );
    expect(payload.video_ids).toEqual(["v-a", "v-b"]);
    expect(payload.password).toBe("12345678");
    expect(payload.expires_at).toBe("2026-07-01T00:00:00.000Z");
  });

  it("validates the create password first like :897-898", () => {
    expect(() => buildCreatePayload(
      { ...values, password: "short", maxViewsInput: "0" },
      { folderMode: false, zone: "Asia/Taipei", now: NOW },
    )).toThrow(SHARE_COPY.passwordInvalid);
  });
});

describe("share URL shape (share-manager.ts:907-910, S03)", () => {
  it("accepts only same-origin /s/<token>/ URLs and never echoes the path", () => {
    expect(absoluteShareUrl("/s/Abc-123_/", "https://vidora.example"))
      .toBe("https://vidora.example/s/Abc-123_/");
    for (const bad of ["/s/abc", "/s/abc/?x=1", "/s/abc/#h", "/login", "https://evil.example/s/abc/"]) {
      let message = "";
      try {
        absoluteShareUrl(bad, "https://vidora.example");
      } catch (error) {
        message = error instanceof Error ? error.message : String(error);
      }
      expect(message).toBe(SHARE_COPY.linkInvalid);
      expect(message).not.toContain("abc"); // X16: the token never echoes back
    }
  });
});

describe("folder picker semantics (share-manager.ts:658-758)", () => {
  it("keeps folder order for checked videos and preserves missing ids (S07)", () => {
    const videos = [folderVideo({ id: "v1" }), folderVideo({ id: "v2" }), folderVideo({ id: "v3" })];
    // `v-gone` left the folder but stays a member in its original spot (:727-733).
    expect(selectionValues(["v-gone", "v3", "v1"], videos)).toEqual(["v1", "v3", "v-gone"]);
    expect(selectionValues([], videos)).toEqual([]);
  });

  it("formats durations and meta exactly (:647-657, :709)", () => {
    expect(formatPickerDuration(null)).toBe("時長未提供");
    expect(formatPickerDuration(0)).toBe("時長未提供");
    expect(formatPickerDuration(65_000)).toBe("1:05");
    expect(formatPickerDuration(3_725_000)).toBe("1:02:05");
    expect(videoDisplayTitle({ title: "原題", translatedTitle: "譯題" })).toBe("譯題");
    expect(videoDisplayTitle({ title: null, translatedTitle: null })).toBe("影片");
    expect(pickerMetaText({ durationMs: 65_000, favorite: true }, false)).toBe("1:05 · 已收藏 · 未選取");
    expect(pickerMetaText({ durationMs: null, favorite: false }, true)).toBe("時長未提供");
  });
});

describe("X26 caption-preference scope serialization (share.ts:797-800 fixtures)", () => {
  it("derives the legacy per-video / per-share keys verbatim", () => {
    const keys = sharePreferenceKeys({ share_id: "share-1", video_id: "video-1" }, "video-1");
    expect(keys).toEqual({
      perVideo: "vidora:share-captions:v1:share-1:video-1",
      perShareLastUsed: "vidora:share-caption-last:v1:share-1",
    });
  });

  it("refuses to derive keys for malformed or mismatched scopes (no simplified video-id scope)", () => {
    expect(sharePreferenceKeys({ share_id: "share 1", video_id: "video-1" }, "video-1")).toBeNull();
    expect(sharePreferenceKeys({ share_id: "share-1", video_id: "other" }, "video-1")).toBeNull();
    expect(sharePreferenceKeys(null, "video-1")).toBeNull();
  });

  it("isolates preferences per share and per video (S10 分享隔離)", () => {
    const a = sharePreferenceKeys({ share_id: "share-a", video_id: "video-1" }, "video-1");
    const b = sharePreferenceKeys({ share_id: "share-b", video_id: "video-1" }, "video-1");
    const folderV2 = sharePreferenceKeys({ share_id: "share-a", video_id: "video-2" }, "video-2");
    expect(a?.perVideo).not.toBe(b?.perVideo); // two links of one video stay separate
    expect(a?.perVideo).not.toBe(folderV2?.perVideo); // folder shares namespace per video
    expect(a?.perShareLastUsed).toBe(folderV2?.perShareLastUsed); // share-level fallback
  });

  it("keeps subtitles_enabled as the owner-side exposure flag in both payload families", () => {
    const createBody = buildCreatePayload({
      label: "", password: "", expiresInput: "", maxViewsInput: "", allowedEmailsInput: "",
      watermarkEnabled: true, watermarkText: "", subtitlesEnabled: false, allowChapters: false,
      videoIds: [],
    }, { folderMode: false, zone: "Asia/Taipei", now: NOW });
    const settingsBody = buildSettingsPayload(
      folderShareItem(),
      folderShareItem(),
      formValues({ subtitlesEnabled: false }),
      "Asia/Taipei",
      NOW,
    );
    expect(createBody.subtitles_enabled).toBe(false);
    expect(settingsBody.subtitles_enabled).toBe(false);
  });
});

describe("S14 timezone display of expiry (owner/guest × 台灣/紐約 browsers)", () => {
  it("renders the same instant per selected zone regardless of browser timezone", () => {
    const share = shareItem({ expiresAt: "2026-07-01T04:00:00.000Z" });
    const original = process.env.TZ;
    const rendered: string[] = [];
    for (const browserZone of ["Asia/Taipei", "America/New_York"]) {
      process.env.TZ = browserZone;
      rendered.push(formatTimestamp(share.expiresAt, { withZone: true, zone: "Asia/Taipei" }));
      rendered.push(formatTimestamp(share.expiresAt, { withZone: true, zone: "UTC" }));
    }
    process.env.TZ = original;
    // Zone suffix + wall-clock follow the *selected* zone, not the browser one.
    expect(rendered[0]).toContain("12:00:00");
    expect(rendered[0]).toContain("UTC+8");
    expect(rendered[1]).toContain("04:00:00");
    expect(rendered[1]).toContain("UTC");
    expect(rendered).toEqual([rendered[0], rendered[1], rendered[0], rendered[1]]);
    // The empty-passthrough contract (未設定) is preserved for missing instants.
    expect(formatTimestamp(null, { empty: SHARE_COPY.notSet })).toBe(SHARE_COPY.notSet);
  });

  it("round-trips datetime-local inputs once per zone (X18)", () => {
    const instant = "2026-07-01T04:00:00.000Z";
    for (const zone of ["Asia/Taipei", "UTC"] as const) {
      const input = toInputValue(instant, zone);
      expect(fromInputValue(input, zone)).toBe(instant);
    }
  });
});

describe("S02 merge rule（不自動覆寫其他人的變更）", () => {
  it("only user-changed fields come from the draft; untouched fields follow the refreshed row", () => {
    const base = shareItem({ settingsRevision: 5, label: "舊名稱", watermarkText: "舊浮水印", maxViews: 10 });
    const current = shareItem({
      settingsRevision: 6,
      label: "他人改的名稱",
      watermarkText: "他人浮水印",
      maxViews: 99,
    });
    // The draft is exactly base-form + one edited field: everything else is
    // untouched and must survive from `current` even after a 409 auto-refresh.
    const draft = { ...settingsFormFromShare(base, "Asia/Taipei"), label: "我改的名稱" };
    const payload = buildSettingsPayload(base, current, draft, "Asia/Taipei", NOW);
    expect(payload.expected_settings_revision).toBe(6); // refreshed lock
    expect(payload.label).toBe("我改的名稱"); // the user's edit wins its field
    expect(payload.watermark_text).toBe("他人浮水印"); // untouched → remote kept
    expect(payload.max_views).toBe(99); // untouched → remote kept
  });

  it("user edits made before the conflict still win their own fields", () => {
    const base = shareItem({ settingsRevision: 5, label: "舊名稱", allowedEmails: ["a@example.com"] });
    const current = shareItem({ settingsRevision: 6, label: "他人改的名稱", allowedEmails: ["b@example.com"] });
    const draft = {
      ...settingsFormFromShare(base, "Asia/Taipei"),
      label: "我的名稱",
      allowedEmailsInput: "c@example.com",
    };
    const payload = buildSettingsPayload(base, current, draft, "Asia/Taipei", NOW);
    expect(payload.label).toBe("我的名稱");
    expect(payload.allowed_emails).toEqual(["c@example.com"]);
  });
});
