/**
 * The signed-in user's own activity trail (GET /api/user/activity): web
 * writes, AI tool calls through /api/v1 and /mcp, and Ask AI questions with
 * their answers, last 90 days. Session-only; a key cannot read it.
 */
import { createTransport, type Transport } from "../../api/transport";
import { createInvalidResponseError } from "../../api/errors";
import { runSafeRead } from "../../api/retry";
import { isRecord, readCount, readFiniteNumber, readOptionalString, readString } from "../../core/validate";

export type ActivityLogType = "web" | "api" | "ai";

export interface ActivityLogEntry {
  id: string;
  type: ActivityLogType;
  createdAt: string | null;
  status: string;
  videoTitle: string | null;
  videoId: string | null;
  source: string | null;
  action: string | null;
  target: string | null;
  statusCode: number | null;
  ipAddress: string | null;
  question: string | null;
  answer: string | null;
}

export interface ActivityLogPage {
  items: ActivityLogEntry[];
  total: number;
  limit: number;
  offset: number;
  retentionDays: number;
}

export interface ActivityLogQuery {
  type?: ActivityLogType | "";
  limit?: number;
  offset?: number;
}

export interface ActivityLogApi {
  list(query: ActivityLogQuery, signal?: AbortSignal): Promise<ActivityLogPage>;
}

const TYPES: readonly ActivityLogType[] = ["web", "api", "ai"];

function decodeEntry(value: unknown): ActivityLogEntry | null {
  if (!isRecord(value)) return null;
  const id = readOptionalString(value.id);
  const type = readString(value.type) as ActivityLogType;
  if (!id || !TYPES.includes(type)) return null;
  return {
    id,
    type,
    createdAt: readOptionalString(value.created_at),
    status: readString(value.status),
    videoTitle: readOptionalString(value.video_title),
    videoId: readOptionalString(value.video_id),
    source: readOptionalString(value.source),
    action: readOptionalString(value.action),
    target: readOptionalString(value.target),
    statusCode: readFiniteNumber(value.status_code),
    ipAddress: readOptionalString(value.ip_address),
    question: readOptionalString(value.question),
    answer: readOptionalString(value.answer),
  };
}

export function decodeActivityLogPage(value: unknown): ActivityLogPage | null {
  if (!isRecord(value) || !Array.isArray(value.items)) return null;
  const items: ActivityLogEntry[] = [];
  for (const entry of value.items) {
    const decoded = decodeEntry(entry);
    if (decoded) items.push(decoded);
  }
  return {
    items,
    total: readCount(value.total),
    limit: readCount(value.limit, 25),
    offset: readCount(value.offset),
    retentionDays: readCount(value.retention_days, 90),
  };
}

export function createActivityLogApi(transport: Transport = createTransport()): ActivityLogApi {
  return {
    list: (query, signal) => runSafeRead(async (inner) => {
      const params = new URLSearchParams();
      if (query.type) params.set("type", query.type);
      params.set("limit", String(query.limit ?? 25));
      params.set("offset", String(query.offset ?? 0));
      const result = await transport.send(`/api/user/activity?${params.toString()}`, {
        method: "GET", signal: inner, responseKind: "json",
      });
      const decoded = decodeActivityLogPage(result.body);
      if (decoded === null) throw createInvalidResponseError("unexpected-content-type", "", result.status);
      return decoded;
    }, { signal }),
  };
}
