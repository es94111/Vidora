import type { JobDetailInfo, JobInfo } from "../../api/types";
import { decodeJobDetailResponse } from "../../api/types";
import { createTransport, type Transport } from "../../api/transport";
import type { WorkspaceTransferClient } from "../../api/clients/workspace";

export type AudioExportFormat = "mp3" | "m4a";

export const AUDIO_EXPORT_FORMATS: readonly { value: AudioExportFormat; label: string; description: string }[] = [
  { value: "mp3", label: "MP3", description: "相容性廣的 MP3 音訊檔" },
  { value: "m4a", label: "M4A（AAC 音訊）", description: "AAC 編碼音訊；不是原始或無損輸出" },
];

export interface AudioExportClient {
  start(videoId: string, format: AudioExportFormat, signal?: AbortSignal): Promise<JobDetailInfo>;
  getLatestVideoJob(videoId: string, signal?: AbortSignal): Promise<JobInfo | null>;
  getJob(jobId: string, signal?: AbortSignal): Promise<JobInfo | null>;
}

/** Keeps audio exports on the existing job and private-export APIs. */
export function createAudioExportClient(
  workspace: Pick<WorkspaceTransferClient, "startVideoJob" | "getVideoJob">,
  transport: Transport = createTransport(),
): AudioExportClient {
  return {
    async start(videoId, format, signal) {
      const job = await workspace.startVideoJob(videoId, "audio-export", { format }, "", signal);
      if (!job) throw new Error("伺服器沒有回傳音訊匯出工作。");
      return job;
    },
    getLatestVideoJob: (videoId, signal) => workspace.getVideoJob(videoId, signal),
    async getJob(jobId, signal) {
      const { body } = await transport.send(`/api/jobs/${encodeURIComponent(jobId)}`, { signal });
      const decoded = decodeJobDetailResponse(body);
      if (!decoded) throw new Error("伺服器回應的工作資料格式不正確。");
      return decoded.job;
    },
  };
}

export function audioExportAssetPath(videoId: string, assetId: string): string {
  return `/api/videos/${encodeURIComponent(videoId)}/exports/${encodeURIComponent(assetId)}`;
}
