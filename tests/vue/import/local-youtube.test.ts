import { afterEach, describe, expect, it, vi } from "vitest";
import { localDownload, localResolutions, publicYouTubeVideo } from "../../../frontend/src/local-youtube";

const url = "https://youtu.be/abcdefghijk";
const signal = new AbortController().signal;

afterEach(() => vi.unstubAllGlobals());

describe("YouTube 本機下載", () => {
  it("只接收 YouTube 單部影片，移除分享參數", () => {
    expect(publicYouTubeVideo("https://m.youtube.com/shorts/abcdefghijk?si=private"))
      .toBe("https://www.youtube.com/watch?v=abcdefghijk");
    for (const input of ["https://www.youtube.com/playlist?list=PL1", "https://youtube.com.example/watch?v=abcdefghijk",
      "https://user@youtu.be/abcdefghijk", "https://127.0.0.1/watch?v=abcdefghijk", "file:///etc/hosts"]) {
      expect(publicYouTubeVideo(input)).toBeNull();
    }
  });

  it("本機也需要驗證時停止，不重試也不轉送至雲端", async () => {
    const request = vi.fn(async () => new Response("raw extractor trace", {
      status: 422, headers: { "X-Vidora-Error": "verification" },
    }));
    vi.stubGlobal("fetch", request);
    await expect(localResolutions(url, signal)).rejects.toThrow("YouTube 也要求這台電腦完成驗證");
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("不接受錯誤的解析度或下載不完整的影片", async () => {
    vi.stubGlobal("fetch", vi.fn().mockResolvedValueOnce(Response.json({ resolutions: [720, -1] }))
      .mockResolvedValueOnce(new Response("clip", { headers: {
        "Content-Length": "8", "Content-Type": "video/mp4", "X-Vidora-Filename": "clip.mp4",
      } })));
    await expect(localResolutions(url, signal)).rejects.toThrow("有效的解析度");
    await expect(localDownload(url, 720, 16, signal)).rejects.toThrow("下載不完整");
  });
});
