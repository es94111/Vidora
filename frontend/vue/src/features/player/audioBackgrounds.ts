import { isRecord } from "../../core/validate";

export interface AudioBackground {
  id: string;
  category: string;
  name: string;
  imageUrl: string;
  thumbnailUrl: string;
}

export function decodeAudioBackground(value: unknown): AudioBackground | null {
  if (!isRecord(value) || typeof value.image_url !== "string" ||
      !/^\/(?:static\/audio-backgrounds\/|api\/audio-backgrounds\/|s\/)/.test(value.image_url)) return null;
  return {
    id: typeof value.id === "string" ? value.id : "",
    category: typeof value.category === "string" ? value.category : "",
    name: typeof value.name === "string" ? value.name : "",
    imageUrl: value.image_url,
    thumbnailUrl: typeof value.thumbnail_url === "string" && /^\/(?:static|api)\/audio-backgrounds\//.test(value.thumbnail_url)
      ? value.thumbnail_url : value.image_url,
  };
}

export async function audioBackgroundRequest(path: string, init: RequestInit): Promise<unknown> {
  const response = await fetch(path, { credentials: "same-origin", redirect: "error", ...init });
  const body: unknown = await response.json().catch(() => null);
  if (response.ok && isRecord(body)) return body;
  throw new Error(isRecord(body) && typeof body.error === "string" ? body.error : "背景圖操作未完成，請再試一次。");
}

export function decodeBackgroundList(value: unknown): AudioBackground[] {
  return Array.isArray(value) ? value.map(decodeAudioBackground).filter((item) => item !== null) : [];
}
