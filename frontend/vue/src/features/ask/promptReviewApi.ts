import { createInvalidResponseError } from "../../api/errors";
import { createTransport } from "../../api/transport";
import { isRecord } from "../../core/validate";

export type PromptChoice = "a" | "b" | "tie";

export interface PromptReviewCase {
  id: string;
  question: string;
  transcript: string;
  history?: { role: string; content: string }[];
  a: string;
  b: string;
  choice?: PromptChoice;
  reason?: string;
}

export interface PromptReviewInvitation {
  id: string;
  created_at: string;
  votes: number;
}

export interface PromptReview {
  id: string;
  cases: PromptReviewCase[];
}

export interface PromptVersion {
  id: string;
  guidance: string;
  created_at?: string;
}

export interface PromptRoundSummary {
  id: string;
  created_at: string;
  phase: "development" | "holdout";
  status: "queued" | "running" | "ready" | "failed" | "cancelled" | "closed";
  model: string;
}

export interface PromptOverview {
  active: PromptVersion & { revision: number };
  versions: PromptVersion[];
  rounds: PromptRoundSummary[];
}

export interface PromptScore {
  grounding: boolean;
  timestamps: boolean;
  follow_up: boolean;
  formula: boolean;
  reason: string;
}

export interface PromptEvaluation {
  answer: string;
  usable: boolean;
  format_ok: boolean;
  time_format_ok: boolean;
  score?: PromptScore;
  override?: PromptScore;
}

export interface PromptPair {
  case_id: string;
  baseline: PromptEvaluation;
  candidate: PromptEvaluation;
}

export interface PromptRoundDetail {
  round: PromptRoundSummary & {
    baseline_revision: number;
    baseline_guidance: string;
    candidate: string;
    candidate_summary: string;
    development?: PromptPair[];
    holdout?: PromptPair[];
    report_revision?: string;
    requests: number;
    error?: string;
  };
  can_apply: boolean;
  cases: {
    id: string;
    question: string;
    rubric: string;
    cues: { start_ms: number; source_text: string }[];
  }[];
  votes: { email: string; case_id: string; choice: "baseline" | "candidate" | "tie"; reason: string }[];
  reviewers: { email: string; revoked_at?: string }[];
}

export const promptAdminPath = "/api/admin/ask-prompts";
const reviewPath = "/api/ask-prompt-reviews";

const transport = createTransport();

export function promptRoundPath(id: string): string {
  return `${promptAdminPath}/rounds/${encodeURIComponent(id)}`;
}

async function request(path: string, signal?: AbortSignal): Promise<unknown> {
  return (await transport.send(path, { responseKind: "json", cache: "no-store", signal })).body;
}

function invalidResponse(): never {
  throw createInvalidResponseError("malformed-json", "application/json", 200);
}

export async function promptMutation(path: string, method: "POST" | "PUT", data: object): Promise<{ id?: string }> {
  const { body } = await transport.send(path, {
    method, headers: { "Content-Type": "application/json" }, body: JSON.stringify(data), responseKind: "json",
  });
  if (!isRecord(body)) return invalidResponse();
  return { id: typeof body.id === "string" ? body.id : undefined };
}

export function decodePromptOverview(value: unknown): PromptOverview | null {
  if (!isRecord(value) || !isRecord(value.active) || typeof value.active.revision !== "number" ||
      typeof value.active.id !== "string" || typeof value.active.guidance !== "string" ||
      !Array.isArray(value.versions) || !Array.isArray(value.rounds)) return null;
  return value as unknown as PromptOverview;
}

export async function readPromptRound(id: string, signal?: AbortSignal): Promise<PromptRoundDetail> {
  const value = await request(promptRoundPath(id), signal);
  if (!isRecord(value) || !isRecord(value.round) || value.round.id !== id || !Array.isArray(value.cases) ||
      !Array.isArray(value.votes) || !Array.isArray(value.reviewers)) return invalidResponse();
  return value as unknown as PromptRoundDetail;
}

export async function findPromptReviewers(query: string, signal?: AbortSignal): Promise<{ email: string; display_name: string }[]> {
  const params = new URLSearchParams({ q: query, enabled: "1", limit: "25" });
  const value = await request(`/api/admin/users?${params}`, signal);
  if (!isRecord(value) || !Array.isArray(value.items)) return invalidResponse();
  return value.items.flatMap((item: unknown) => isRecord(item) && typeof item.email === "string"
    ? [{ email: item.email, display_name: typeof item.display_name === "string" ? item.display_name : "" }]
    : []);
}

export async function readReviewInvitations(signal?: AbortSignal): Promise<PromptReviewInvitation[]> {
  const value = await request(reviewPath, signal);
  if (!isRecord(value) || !Array.isArray(value.rounds)) return invalidResponse();
  return value.rounds.flatMap((item: unknown) =>
    isRecord(item) && typeof item.id === "string" && typeof item.created_at === "string" && typeof item.votes === "number"
      ? [{ id: item.id, created_at: item.created_at, votes: item.votes }]
      : []);
}

export async function readPromptReview(id: string, signal?: AbortSignal): Promise<PromptReview> {
  const value = await request(`${reviewPath}/${encodeURIComponent(id)}`, signal);
  if (!isRecord(value) || value.id !== id || !Array.isArray(value.cases) || !value.cases.every((item: unknown) =>
    isRecord(item) && typeof item.id === "string" && typeof item.question === "string" &&
    typeof item.transcript === "string" && typeof item.a === "string" && typeof item.b === "string" &&
    (item.choice === undefined || item.choice === "a" || item.choice === "b" || item.choice === "tie") &&
    (item.reason === undefined || typeof item.reason === "string") &&
    (item.history === undefined || (Array.isArray(item.history) && item.history.every((turn: unknown) =>
      isRecord(turn) && typeof turn.role === "string" && typeof turn.content === "string"))))) return invalidResponse();
  return value as unknown as PromptReview;
}

export async function savePromptVote(id: string, caseId: string, choice: PromptChoice, reason: string): Promise<void> {
  await promptMutation(`${reviewPath}/${encodeURIComponent(id)}/votes/${encodeURIComponent(caseId)}`, "PUT", { choice, reason });
}
