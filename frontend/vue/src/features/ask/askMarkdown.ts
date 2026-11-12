import type { AskChatMessageInfo } from "../../api/types";
import { formatTime } from "../../core/format";
import { safeLinkTarget } from "../reading/readingMarkdown";

/** Export only the conversation content and user-facing source references. */
export function buildAskMarkdown(messages: readonly AskChatMessageInfo[], exportedAt = new Date()): string {
  const turns = messages
    .filter((message) => message.role === "user" || message.role === "assistant")
    .map((message) => formatTurn(message));
  if (!turns.length) return "";

  const timestamp = exportedAt.toLocaleString("zh-TW", { dateStyle: "medium", timeStyle: "short" });
  return `# Ask AI 對話\n\n匯出時間：${timestamp}\n\n${turns.join("\n\n---\n\n")}\n`;
}

/** A stable, filesystem-friendly name without exposing a video or account id. */
export function askMarkdownFilename(date = new Date()): string {
  const year = date.getFullYear();
  const month = String(date.getMonth() + 1).padStart(2, "0");
  const day = String(date.getDate()).padStart(2, "0");
  return `vidora-ask-ai-${year}-${month}-${day}.md`;
}

function formatTurn(message: AskChatMessageInfo): string {
  const sections = [`## ${message.role === "user" ? "你" : "Ask AI"}`];
  if (message.context.snapshotTimeMs !== null) {
    sections.push(`> 影片時間：${formatTime(message.context.snapshotTimeMs)}`);
  }
  sections.push(message.content || "（沒有內容）");

  if (message.sources.length) {
    const references = message.sources.map((source) => {
      const text = [
        source.translatedText ? `譯文：${source.translatedText}` : "",
        source.sourceText ? `原文：${source.sourceText}` : "",
      ].filter(Boolean).join("；");
      return `- ${formatTime(source.startMs)}${text ? ` — ${text}` : ""}`;
    });
    sections.push(`### 影片來源\n\n${references.join("\n")}`);
  }

  if (message.webSources.length) {
    const references = message.webSources.map((source) => {
      const url = safeLinkTarget(source.url);
      return `- ${source.title}${url ? ` — ${url}` : ""}`;
    });
    sections.push(`### 網路來源\n\n${references.join("\n")}`);
  }

  return sections.join("\n\n");
}
