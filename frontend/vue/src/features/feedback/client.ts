import { createInvalidResponseError, isApiError } from "../../api/errors";
import { runOnce } from "../../api/retry";
import { createTransport, type Transport } from "../../api/transport";
import { isRecord, readNonEmptyString } from "../../core/validate";

export interface ProblemReportInput {
  description: string;
  videoId?: string;
}

export interface ProblemReportReceipt {
  id: number;
  createdAt: string;
}

export interface FeedbackClient {
  submit(input: ProblemReportInput, signal?: AbortSignal): Promise<ProblemReportReceipt>;
}

export interface FeedbackClientOptions {
  transport?: Transport;
  onUnauthorized?: () => void;
}

function decodeReceipt(value: unknown): ProblemReportReceipt | null {
  if (!isRecord(value) || !isRecord(value.report)) return null;
  const id = value.report.id;
  const createdAt = readNonEmptyString(value.report.created_at);
  if (typeof id !== "number" || !Number.isSafeInteger(id) || id <= 0 || createdAt === null) return null;
  return { id, createdAt };
}

export function createFeedbackClient(options: FeedbackClientOptions = {}): FeedbackClient {
  const transport = options.transport ?? createTransport();
  let unauthorizedHandled = false;
  return {
    async submit(input, signal) {
      try {
        return await runOnce(async (innerSignal) => {
          const body: Record<string, string> = { description: input.description };
          if (input.videoId) body.video_id = input.videoId;
          const result = await transport.send("/api/feedback", {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: JSON.stringify(body),
            signal: innerSignal,
            responseKind: "json",
          });
          const receipt = decodeReceipt(result.body);
          if (receipt === null) {
            throw createInvalidResponseError(result.body === null ? "empty" : "unexpected-content-type", "", result.status);
          }
          return receipt;
        }, { signal });
      } catch (cause) {
        if (isApiError(cause) && cause.kind === "http" && cause.status === 401 && !unauthorizedHandled) {
          unauthorizedHandled = true;
          (options.onUnauthorized ?? (() => window.location.assign("/login")))();
        }
        throw cause;
      }
    },
  };
}
