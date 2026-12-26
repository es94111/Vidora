// Only a deliberate click in the workspace may contact the desktop companion.
// Keep both Vidora credentials and all YouTube query parameters off this wire.
export function publicYouTubeVideo(raw: string): string | null {
  try {
    const u = new URL(raw);
    if (!["https:", "http:"].includes(u.protocol) || u.username || u.password || u.port) return null;
    const host = u.hostname;
    let id: string | null = null;
    if (host === "youtu.be") id = u.pathname.slice(1);
    else if (["youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com",
      "www.youtube-nocookie.com", "youtube-nocookie.com"].includes(host)) {
      id = u.pathname === "/watch" ? u.searchParams.get("v")
        : /^\/(?:shorts|live|embed)\/([^/]+)$/.exec(u.pathname)?.[1] ?? null;
    }
    return id && /^[\w-]{11}$/.test(id) ? "https://www.youtube.com/watch?v=" + id : null;
  } catch { return null; }
}

async function requestLocal(action: "resolutions" | "download", raw: string, signal: AbortSignal, edge = 0, limit = 0) {
  const url = publicYouTubeVideo(raw);
  if (!url) throw new Error("請貼上單部 YouTube 影片網址。");
  let response: Response;
  try {
    response = await fetch("http://127.0.0.1:17643/v1/" + action, {
      method: "POST", credentials: "omit", redirect: "error", referrerPolicy: "no-referrer",
      cache: "no-store", signal, headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ url, edge, limit }),
    });
  } catch {
    throw new Error("無法連上本機下載工具。請先啟動 vidora-youtube，並允許瀏覽器存取本機網路。");
  }
  if (!response.ok) {
    if (response.status === 409) throw new Error("這台電腦正在下載另一部影片，請稍後重試。");
    if (response.status === 413) throw new Error("影片超過大小上限，請選較低的解析度。");
    if (response.status === 422 && response.headers.get("X-Vidora-Error") === "verification") {
      throw new Error("YouTube 也要求這台電腦完成驗證，請改用有權使用的影片檔。");
    }
    throw new Error("本機下載失敗，請確認這是可下載的公開影片。");
  }
  return response;
}

export async function localResolutions(raw: string, signal: AbortSignal): Promise<number[]> {
  const response = await requestLocal("resolutions", raw, signal);
  const data: unknown = await response.json();
  if (!data || typeof data !== "object" || !("resolutions" in data) || !Array.isArray(data.resolutions)
    || !data.resolutions.every((edge: unknown): edge is number =>
      typeof edge === "number" && Number.isSafeInteger(edge) && edge > 0 && edge <= 16384)) {
    throw new Error("本機下載工具未提供有效的解析度。");
  }
  return [...new Set(data.resolutions)].sort((a, b) => b - a);
}

export async function localDownload(raw: string, edge: number, maxBytes: number, signal: AbortSignal): Promise<File> {
  const limit = Math.min(maxBytes || 2 ** 31, 2 ** 31);
  const response = await requestLocal("download", raw, signal, edge, limit);
  const size = Number(response.headers.get("Content-Length"));
  const type = response.headers.get("Content-Type") || "";
  const name = decodeURIComponent(response.headers.get("X-Vidora-Filename") || "");
  if (!Number.isSafeInteger(size) || size < 1 || size > limit
      || !/^video\/(?:mp4|webm|quicktime|x-matroska)$/.test(type)
      || !/^[^/\\]+\.(?:mp4|webm|mov|mkv)$/i.test(name)) {
    throw new Error("本機影片格式或大小不符。");
  }
  const data = await response.blob();
  if (data.size !== size) throw new Error("影片下載不完整，請重試。");
  return new File([data], name, { type });
}
