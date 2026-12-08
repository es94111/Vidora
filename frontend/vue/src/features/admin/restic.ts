import { isRecord, readOptionalString } from "../../core/validate";

export interface ResticSchedule {
  enabled: boolean;
  time: string;
}

interface ResticSnapshot {
  id: string;
  time: string;
}

interface ResticRun {
  status: "running" | "succeeded" | "failed";
  trigger: string | null;
  startedAt: string | null;
  finishedAt: string | null;
  message: string | null;
}

export const RESTIC_AVAILABILITY = {
  unconfigured: "尚未設定。請先在 Coolify 部署獨立的 Restic 備份服務。",
  worker_unavailable: "暫時無法連線到 Restic 備份服務。",
  checking: "正在檢查備份貯體。",
  repository_unavailable: "暫時無法讀取備份貯體，請在 Coolify 檢查備份服務。",
  ready: "備份服務已就緒",
} as const;

export interface ResticStatus {
  availability: keyof typeof RESTIC_AVAILABILITY;
  schedule: ResticSchedule | null;
  nextRunAt: string | null;
  lastRun: ResticRun | null;
  snapshots: ResticSnapshot[];
}

export function validResticTime(value: string): boolean {
  return /^(?:[01][0-9]|2[0-3]):[0-5][0-9]$/.test(value);
}

function decodeRun(value: unknown): ResticRun | null {
  if (!isRecord(value)) return null;
  const { status } = value;
  if (status !== "running" && status !== "succeeded" && status !== "failed") return null;
  return {
    status,
    trigger: readOptionalString(value.trigger),
    startedAt: readOptionalString(value.started_at),
    finishedAt: readOptionalString(value.finished_at),
    message: readOptionalString(value.message),
  };
}

export function decodeResticStatus(value: unknown): ResticStatus | null {
  if (!isRecord(value) || value.timezone !== "Asia/Taipei" || !Array.isArray(value.snapshots)) return null;
  const { availability } = value;
  if (availability !== "unconfigured" && availability !== "worker_unavailable" && availability !== "checking"
      && availability !== "repository_unavailable" && availability !== "ready") return null;
  const rawSchedule = value.schedule;
  const schedule = isRecord(rawSchedule) && typeof rawSchedule.enabled === "boolean"
    && typeof rawSchedule.time === "string" && validResticTime(rawSchedule.time)
    ? { enabled: rawSchedule.enabled, time: rawSchedule.time }
    : null;
  const snapshots: ResticSnapshot[] = [];
  for (const item of value.snapshots) {
    if (isRecord(item) && typeof item.id === "string" && /^[a-f0-9]{64}$/.test(item.id) && typeof item.time === "string") {
      snapshots.push({ id: item.id, time: item.time });
    }
  }
  return {
    availability,
    schedule,
    nextRunAt: readOptionalString(value.next_run_at),
    lastRun: decodeRun(value.last_run),
    snapshots,
  };
}
