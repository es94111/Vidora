import { isRecord } from "../../core/validate";
import type { AdminClient } from "../../api/clients/admin";

interface Video { id: string; title: string; duration_ms: number }
export interface STTLibrary { videos: Video[]; more: boolean; model: string; local: boolean }
export type ReviewStatus = "pending" | "approved" | "rejected";
export interface Review {
  id: string;
  status: ReviewStatus;
  revision: number;
  text: string;
  language: string;
}
export interface Sample {
  id: string;
  hint: string;
  speaker: string;
  start_ms: number;
  end_ms: number;
  review: Review;
}
export interface SampleList { samples: Sample[]; raw: boolean; model: string; source_version: number }

export function decodeSTTLibrary(v: unknown): STTLibrary | null {
  if (!isRecord(v) || !Array.isArray(v.videos) || typeof v.more !== "boolean" ||
    typeof v.model !== "string" || typeof v.local !== "boolean") return null;
  const videos: Video[] = [];
  for (const row of v.videos) {
    if (!isRecord(row) || typeof row.id !== "string" || typeof row.title !== "string" ||
      typeof row.duration_ms !== "number") return null;
    videos.push({ id: row.id, title: row.title, duration_ms: row.duration_ms });
  }
  return { videos, more: v.more, model: v.model, local: v.local };
}

function decodeReview(v: unknown): Review | null {
  if (!isRecord(v) || typeof v.id !== "string" || typeof v.text !== "string" ||
    typeof v.language !== "string" || typeof v.revision !== "number" || !Number.isSafeInteger(v.revision) ||
    (v.status !== "pending" && v.status !== "approved" && v.status !== "rejected")) return null;
  return { id: v.id, status: v.status, text: v.text, language: v.language, revision: v.revision };
}

export function decodeSamples(v: unknown): SampleList | null {
  if (!isRecord(v) || !Array.isArray(v.samples) || typeof v.raw !== "boolean" ||
    typeof v.model !== "string" || typeof v.source_version !== "number") return null;
  const samples: Sample[] = [];
  for (const row of v.samples) {
    if (!isRecord(row) || typeof row.hint !== "string" || typeof row.speaker !== "string" ||
      typeof row.start_ms !== "number" || typeof row.end_ms !== "number" || row.end_ms <= row.start_ms) return null;
    const review = decodeReview(row.review);
    if (!review || row.id !== review.id) return null;
    samples.push({ id: review.id, start_ms: row.start_ms, end_ms: row.end_ms, hint: row.hint, speaker: row.speaker, review });
  }
  return { samples, raw: v.raw, model: v.model, source_version: v.source_version };
}

export function createSTTApi(client: AdminClient) {
  const path = (id: string) => "/api/admin/stt/samples?video_id=" + encodeURIComponent(id);
  return {
    library: (offset: number, query: string, signal: AbortSignal) =>
      client.read("/api/admin/stt?offset=" + offset + "&q=" + encodeURIComponent(query), decodeSTTLibrary, signal),
    samples: (id: string, signal: AbortSignal) => client.read(path(id), decodeSamples, signal),
    review: (id: string, body: Review) => client.mutate(path(id), { method: "PUT", body }, decodeReview),
  };
}
