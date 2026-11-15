import { describe, expect, it } from "vitest";
import {
  APP_REVISION_PATTERN,
  decodeAppConfigInfo,
  decodeAppVersionInfo,
  decodeErrorEnvelope,
  decodeFolderListItem,
  decodeFolderListResult,
  decodeJobInfo,
  decodeJobResponse,
  decodeSessionInfo,
  decodeShareCapabilities,
  decodeShareStatusInfo,
  decodeShareViewerInfo,
  decodeSubtitleRevision,
  decodeUploadInfo,
  decodeVideoListItem,
  decodeVideoListPage,
} from "@/core/dto";
import { readMillis, readStringList } from "@/core/validate";

const REVISION = "a".repeat(64);

describe("core/dto error envelope", () => {
  it("keeps retry_after in server units plus offset/revision/error_id (5.3)", () => {
    const envelope = decodeErrorEnvelope({
      error: "busy",
      retry_after: 7,
      offset: 123,
      revision: 4,
      error_id: "err-pub-1",
    });
    expect(envelope.error).toBe("busy");
    expect(envelope.retryAfterSeconds).toBe(7); // seconds stay seconds (語意不轉換)
    expect(envelope.offset).toBe(123);
    expect(envelope.revision).toBe(4);
    expect(envelope.errorId).toBe("err-pub-1");
  });

  it("distinguishes null/missing/0 (X28) and tolerates garbage", () => {
    expect(decodeErrorEnvelope({ retry_after: 0 }).retryAfterSeconds).toBe(0);
    expect(decodeErrorEnvelope({}).retryAfterSeconds).toBeNull();
    expect(decodeErrorEnvelope({ retry_after: "soon" }).retryAfterSeconds).toBeNull();
    expect(decodeErrorEnvelope("not a record").error).toBeNull();
    expect(decodeErrorEnvelope(null).message).toBeNull();
  });
});

describe("core/dto session/whoami", () => {
  it("decodes the /api/session shape (history.ts:702, app.ts:6804)", () => {
    const info = decodeSessionInfo({
      authenticated: true,
      email: "a@b.c",
      display_name: "A",
      auth_enabled: true,
      admin_role: false,
    });
    expect(info).toEqual({
      authenticated: true,
      email: "a@b.c",
      displayName: "A",
      authEnabled: true,
      adminRole: false,
    });
  });

  it("rejects non-records and falls back on wrong field types", () => {
    expect(decodeSessionInfo([])).toBeNull();
    expect(decodeSessionInfo(null)).toBeNull();
    expect(decodeSessionInfo({ authenticated: "yes", email: 7 })).toEqual({
      authenticated: false,
      email: null,
      displayName: null,
      authEnabled: false,
      adminRole: false,
    });
  });
});

describe("core/dto video/folder list items", () => {
  it("keeps millisecond fields as milliseconds (1.4.4) with safe fallbacks", () => {
    const item = decodeVideoListItem({
      id: "vid-1",
      title: "T",
      translated_title: "TT",
      folder_id: null,
      has_media: true,
      duration_ms: 90_000,
      media_size_bytes: 1024,
      media_key: "mk",
      last_played_ms: 12_345,
      favorite: false,
      source_url: null,
      tags: ["a", 7, "b"],
      current_subtitle_revision: 0,
      segment_count: 3,
    });
    expect(item).not.toBeNull();
    expect(item?.durationMs).toBe(90_000);
    expect(item?.lastPlayedMs).toBe(12_345);
    expect(item?.tags).toEqual(["a", "b"]);
    expect(item?.currentSubtitleRevision).toBe(0); // 0 ≠ null (X28)
  });

  it("rejects items without a usable id and coerces broken measures to 0", () => {
    expect(decodeVideoListItem({ title: "no id" })).toBeNull();
    expect(decodeVideoListItem(null)).toBeNull();
    const broken = decodeVideoListItem({ id: "v", duration_ms: "long", last_played_ms: -5 });
    expect(broken?.durationMs).toBe(0);
    expect(broken?.lastPlayedMs).toBe(0);
  });

  it("decodes list pages while filtering invalid rows", () => {
    const page = decodeVideoListPage({
      videos: [{ id: "a" }, { nope: true }, { id: "b" }],
      total: "many",
    });
    expect(page?.videos.map((video) => video.id)).toEqual(["a", "b"]);
    expect(page?.total).toBe(2); // unusable total falls back to the row count
  });

  it("decodes folder rows with nullable stats", () => {
    const folder = decodeFolderListItem({
      id: "f1",
      name: "N",
      archived: true,
      video_count: 2,
      playable_count: 1,
      total_duration_ms: 5000,
    });
    expect(folder).not.toBeNull();
    expect(folder?.archived).toBe(true);
    expect(folder?.playableCount).toBe(1);
    expect(folder?.mediaSizeBytes).toBeNull();
    expect(decodeFolderListItem({ name: "x" })).toBeNull();
  });
});

describe("core/dto share capability payloads", () => {
  it("decodes ShareInfoResponse (share.ts:13-17)", () => {
    const capabilities = decodeShareCapabilities({
      password_required: true,
      google_required: true,
      google_authorized: false,
      google_email: null,
    });
    expect(capabilities).toEqual({
      passwordRequired: true,
      googleRequired: true,
      googleAuthorized: false,
      googleEmail: null,
    });
  });

  it("decodes share status with nullable expiry (share.ts:23-26)", () => {
    expect(decodeShareStatusInfo({ active: true, expires_at: null }))
      .toEqual({ active: true, expiresAt: null });
    expect(decodeShareStatusInfo(42)).toBeNull();
  });
});

describe("core/dto job payloads", () => {
  it("requires a usable id and keeps open-string status (app.ts:216-233)", () => {
    const info = decodeJobInfo({
      id: "j1",
      kind: "translate",
      status: "queued",
      video_id: "v1",
      progress: 0,
      attempt: 0,
      created_at: "2026-01-01T00:00:00Z",
    });
    expect(info?.status).toBe("queued");
    expect(info?.progress).toBe(0);
    expect(decodeJobInfo({ id: "" })).toBeNull();
    expect(decodeJobInfo({ kind: "translate" })).toBeNull();
  });
});

describe("core/dto upload and subtitle contracts", () => {
  it("validates upload ID and offset strictly (5.7)", () => {
    expect(decodeUploadInfo({ upload_id: "up1", offset: 0, size: 100, chunk_size: 4096 }))
      .toEqual({ uploadId: "up1", offset: 0, chunkSize: 4096, size: 100 });
    expect(decodeUploadInfo({ upload_id: "", offset: 0, size: 100 })).toBeNull();
    expect(decodeUploadInfo({ upload_id: "up1", offset: -1, size: 100 })).toBeNull();
    expect(decodeUploadInfo({ upload_id: "up1", offset: "far", size: 100 })).toBeNull();
    expect(decodeUploadInfo({ upload_id: "up1", offset: 5, size: -1 })).toBeNull();
    // Invalid chunk_size collapses to null instead of a bogus number.
    expect(decodeUploadInfo({ upload_id: "up1", offset: 5, size: 10, chunk_size: 0 })?.chunkSize).toBeNull();
  });

  it("validates subtitle revisions strictly (1.4.4)", () => {
    expect(decodeSubtitleRevision({
      id: "rev1",
      revision: 3,
      kind: "auto",
      reason: "save",
      segment_count: 10,
      created_at: "2026-01-01T00:00:00Z",
    })?.revision).toBe(3);
    expect(decodeSubtitleRevision({ id: "rev1", revision: 0 })?.revision).toBe(0);
    expect(decodeSubtitleRevision({ id: "rev1" })).toBeNull();
    expect(decodeSubtitleRevision({ revision: 2 })).toBeNull();
    expect(decodeSubtitleRevision({ id: "rev1", revision: -1 })).toBeNull();
    expect(decodeSubtitleRevision({ id: "rev1", revision: 1.5 })).toBeNull(); // 整數契約，不接受浮點
  });
});

describe("core/dto app version (update-notice.ts:22-25, :143)", () => {
  it("accepts only 64-hex revisions and bounded version strings", () => {
    expect(decodeAppVersionInfo({ revision: REVISION, version: "1.2.3" }))
      .toEqual({ revision: REVISION, version: "1.2.3" });
    expect(APP_REVISION_PATTERN.test(REVISION)).toBe(true);
    expect(decodeAppVersionInfo({ revision: "A".repeat(64), version: "1" })).toBeNull(); // lowercase only
    expect(decodeAppVersionInfo({ revision: "short", version: "1" })).toBeNull();
    expect(decodeAppVersionInfo({ revision: REVISION, version: "x".repeat(129) })).toBeNull();
  });
});

describe("core/dto misc payloads", () => {
  it("decodes config capabilities with unknown features staying off (X28)", () => {
    const config = decodeAppConfigInfo({
      search: { label: "全文搜尋" },
      web_search_available: true,
      vision_available: false,
      ai_available: true,
      transcription_available: true,
      max_upload_bytes: 900,
      upload_chunk_bytes: 4096,
      version: "1.0.0",
    });
    expect(config?.searchLabel).toBe("全文搜尋");
    expect(config?.webSearchAvailable).toBe(true);
    expect(config?.googleSearchAvailable).toBe(false);
    expect(config?.maxUploadBytes).toBe(900);
    expect(config?.buildCommit).toBeNull();
    expect(decodeAppConfigInfo("nope")).toBeNull();
  });

  it("decodes share viewer and job responses (share.ts:27-31, app.ts:243-245)", () => {
    expect(decodeShareViewerInfo({ email: "guest@x", authenticated: true }))
      .toEqual({ email: "guest@x", authenticated: true });
    expect(decodeShareViewerInfo(null)).toBeNull();
    expect(decodeJobResponse({ job: null })).toEqual({ job: null });
    expect(decodeJobResponse({ job: { id: "j" } })?.job?.id).toBe("j");
    expect(decodeJobResponse({ job: {} })?.job).toBeNull();
    expect(decodeJobResponse(7)).toBeNull();
  });

  it("decodes folder list envelopes", () => {
    expect(decodeFolderListResult({ folders: [{ id: "f" }, { bad: 1 }] })?.folders)
      .toHaveLength(1);
    expect(decodeFolderListResult({})?.folders).toEqual([]);
    expect(decodeFolderListResult([])).toBeNull();
  });
});

describe("core/validate primitives", () => {
  it("reads millisecond values without converting semantics", () => {
    expect(readMillis(1500)).toBe(1500);
    expect(readMillis(-1)).toBe(0);
    expect(readMillis("1500")).toBe(0);
    expect(readMillis(undefined, 42)).toBe(42);
  });

  it("filters string lists", () => {
    expect(readStringList(["a", 1, null, "b"])).toEqual(["a", "b"]);
    expect(readStringList("nope")).toEqual([]);
  });
});
