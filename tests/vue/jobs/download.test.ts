import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  BLOB_URL_RELEASE_MS,
  captionsExportFilename,
  captionsExportPath,
  jobLogPath,
  jobOutputPath,
  saveBlobDownload,
  triggerDownload,
  videoBundlePath,
  videoDownloadPath,
} from "@/features/jobs/download";

// F09 (trigger half): legacy URLs, filenames and cleanup rules
// (app.ts:2088-2092, 3915-3923, 5437, 5471). Authorization and attachment
// names stay the server's job on these same-origin GETs; blob saves must
// release their object URL after the download (share.ts:1043-1051).

const VIDEO_ID = "aaaaaaaa-1111-4222-8333-aaaaaaaaaaaa";

let clicked: HTMLAnchorElement[] = [];
let objectUrls: string[] = [];
let revokedUrls: string[] = [];
let urlCounter = 0;

beforeEach(() => {
  clicked = [];
  objectUrls = [];
  revokedUrls = [];
  urlCounter = 0;
  vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    clicked.push(this);
  });
  Object.defineProperty(URL, "createObjectURL", {
    configurable: true,
    writable: true,
    value: () => {
      urlCounter += 1;
      const url = `blob:vidora-${urlCounter}`;
      objectUrls.push(url);
      return url;
    },
  });
  Object.defineProperty(URL, "revokeObjectURL", {
    configurable: true,
    writable: true,
    value: (url: string) => {
      revokedUrls.push(url);
    },
  });
});

afterEach(() => {
  vi.restoreAllMocks();
  vi.useRealTimers();
  Reflect.deleteProperty(URL, "createObjectURL");
  Reflect.deleteProperty(URL, "revokeObjectURL");
  document.body.innerHTML = "";
});

describe("features/jobs/download — F09 legacy URLs and filenames", () => {
  it("keeps every download/export path verbatim", () => {
    expect(videoDownloadPath(VIDEO_ID)).toBe(`/api/videos/${VIDEO_ID}/download`);
    expect(videoBundlePath(VIDEO_ID, "all")).toBe(`/api/videos/${VIDEO_ID}/bundle?kind=all`);
    expect(videoBundlePath(VIDEO_ID, "text")).toBe(`/api/videos/${VIDEO_ID}/bundle?kind=text`);
    expect(videoBundlePath(VIDEO_ID, "captions")).toBe(`/api/videos/${VIDEO_ID}/bundle?kind=captions`);
    expect(captionsExportPath(VIDEO_ID, "srt", "bilingual")).toBe(
      `/api/videos/${VIDEO_ID}/captions?format=srt&language=bilingual`,
    );
    expect(captionsExportFilename("bilingual", "srt")).toBe("vidora-bilingual.srt");
    expect(captionsExportFilename("original", "json")).toBe("vidora-original.json");
    expect(jobLogPath("job-1")).toBe("/api/jobs/job-1/logs?download=1");
    expect(jobOutputPath(VIDEO_ID, "asset-9")).toBe(`/api/videos/${VIDEO_ID}/exports/asset-9`);
  });

  it("triggers the caption export through a temporary anchor and cleans it up", () => {
    triggerDownload(captionsExportPath(VIDEO_ID, "srt", "bilingual"), captionsExportFilename("bilingual", "srt"));

    expect(clicked).toHaveLength(1);
    expect(clicked[0].href).toContain(`/api/videos/${VIDEO_ID}/captions?format=srt&language=bilingual`);
    expect(clicked[0].download).toBe("vidora-bilingual.srt");
    // No download state is kept on the page afterwards.
    expect(document.body.querySelector("a")).toBeNull();
  });
});

describe("features/jobs/download — F09 object URL release", () => {
  it("creates one object URL per blob save and releases it afterwards", () => {
    vi.useFakeTimers();
    const timer = saveBlobDownload(new Blob(["bytes"]), "vidora-bilingual.srt");
    expect(objectUrls).toEqual(["blob:vidora-1"]);
    expect(clicked[0].href).toBe("blob:vidora-1");
    expect(clicked[0].download).toBe("vidora-bilingual.srt");
    expect(revokedUrls).toEqual([]);

    vi.advanceTimersByTime(BLOB_URL_RELEASE_MS);
    // The URL never outlives its download.
    expect(revokedUrls).toEqual(["blob:vidora-1"]);
    clearTimeout(timer);
    expect(document.body.querySelector("a")).toBeNull();
  });
});
