import { createInvalidResponseError, isApiError } from "../../api/errors";
import { createRetryGate, runOnce, runSafeRead, type RetryGate } from "../../api/retry";
import { createTransport, type Transport } from "../../api/transport";
import { isRecord, readNonEmptyString, readString } from "../../core/validate";

export interface StudyNote {
  id: number;
  videoId: string;
  timestampMs: number;
  text: string;
  createdAt: string;
  updatedAt: string;
}

export interface StudyNoteInput {
  timestampMs: number;
  text: string;
}

export interface StudyNotesClient {
  list(videoId: string, signal?: AbortSignal): Promise<StudyNote[]>;
  create(videoId: string, input: StudyNoteInput, signal?: AbortSignal): Promise<StudyNote>;
  update(videoId: string, noteId: number, input: StudyNoteInput, signal?: AbortSignal): Promise<StudyNote>;
  delete(videoId: string, noteId: number, signal?: AbortSignal): Promise<void>;
}

export interface StudyNotesClientOptions {
  transport?: Transport;
  gate?: RetryGate;
  onUnauthorized?: () => void;
}

function decodeNote(value: unknown): StudyNote | null {
  if (!isRecord(value)) return null;
  const id = value.id;
  const timestampMs = value.timestamp_ms;
  const videoId = readNonEmptyString(value.video_id);
  const text = value.text;
  const createdAt = readNonEmptyString(value.created_at);
  const updatedAt = readNonEmptyString(value.updated_at);
  if (typeof id !== "number" || !Number.isInteger(id) || id <= 0
    || typeof timestampMs !== "number" || !Number.isSafeInteger(timestampMs) || timestampMs < 0
    || videoId === null || typeof text !== "string" || createdAt === null || updatedAt === null) return null;
  return { id, videoId, timestampMs, text, createdAt, updatedAt };
}

function decodeNotes(value: unknown): StudyNote[] | null {
  if (!isRecord(value) || !Array.isArray(value.notes)) return null;
  const notes: StudyNote[] = [];
  for (const entry of value.notes) {
    const note = decodeNote(entry);
    if (note === null) return null;
    notes.push(note);
  }
  return notes;
}

function decodeNoteEnvelope(value: unknown): StudyNote | null {
  return isRecord(value) ? decodeNote(value.note) : null;
}

function decodeDelete(value: unknown, noteId: number): true | null {
  if (!isRecord(value) || value.deleted !== true || value.id !== noteId) return null;
  return true;
}

export function createStudyNotesClient(options: StudyNotesClientOptions = {}): StudyNotesClient {
  const transport = options.transport ?? createTransport();
  const gate = options.gate ?? createRetryGate();
  let unauthorizedHandled = false;

  function notifyUnauthorized(cause: unknown): void {
    if (!isApiError(cause) || cause.kind !== "http" || cause.status !== 401 || unauthorizedHandled) return;
    unauthorizedHandled = true;
    (options.onUnauthorized ?? (() => window.location.assign("/login")))();
  }

  async function send<T>(
    path: string,
    method: "GET" | "POST" | "PUT" | "DELETE",
    body: unknown,
    decode: (value: unknown) => T | null,
    signal?: AbortSignal,
  ): Promise<T> {
    const operation = async (innerSignal: AbortSignal): Promise<T> => {
      try {
        const result = await transport.send(path, {
          method,
          headers: body === undefined ? undefined : { "Content-Type": "application/json" },
          body: body === undefined ? null : JSON.stringify(body),
          signal: innerSignal,
          responseKind: "json",
        });
        const decoded = decode(result.body);
        if (decoded === null) {
          throw createInvalidResponseError(result.body === null ? "empty" : "unexpected-content-type", "", result.status);
        }
        return decoded;
      } catch (cause) {
        notifyUnauthorized(cause);
        throw cause;
      }
    };
    return method === "GET"
      ? runSafeRead(operation, { signal, gate })
      : runOnce(operation, { signal });
  }

  const pathFor = (videoId: string): string => `/api/videos/${encodeURIComponent(videoId)}/notes`;

  return {
    list: (videoId, signal) => send(pathFor(videoId), "GET", undefined, decodeNotes, signal),
    create: (videoId, input, signal) => send(pathFor(videoId), "POST", {
      timestamp_ms: input.timestampMs,
      text: input.text,
    }, decodeNoteEnvelope, signal),
    update: (videoId, noteId, input, signal) => send(`${pathFor(videoId)}/${noteId}`, "PUT", {
      timestamp_ms: input.timestampMs,
      text: input.text,
    }, decodeNoteEnvelope, signal),
    delete: (videoId, noteId, signal) => send(`${pathFor(videoId)}/${noteId}`, "DELETE", undefined,
      (value) => decodeDelete(value, noteId), signal).then(() => undefined),
  };
}

export function errorMessage(cause: unknown): string {
  if (isApiError(cause)) return cause.message;
  return cause instanceof Error && cause.message ? cause.message : readString(cause);
}
