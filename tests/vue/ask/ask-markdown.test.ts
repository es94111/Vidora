import { describe, expect, it } from "vitest";
import { buildAskMarkdown, askMarkdownFilename } from "@/features/ask/askMarkdown";
import { historyOf } from "./helpers";

describe("Ask Markdown export", () => {
  it("exports saved turns, user-facing time/source references, and no internal metadata", () => {
    const history = historyOf([
      {
        role: "user",
        content: "請說明這段內容",
        context: { snapshot_time_ms: 125_000, frame_thumbnail: "data:image/png;base64,AAAA" },
      },
      {
        role: "assistant",
        content: "這裡是回答正文。",
        sources: [{ start_ms: 45_000, source_text: "原文片段", translated_text: "譯文片段" }],
        web_sources: [{ url: "https://example.test/reference", title: "參考資料" }],
        metadata: {
          model: { model_id: "private-model-name" },
          usage: { input_tokens: 1234, output_tokens: 5678 },
        },
      },
    ]);

    const markdown = buildAskMarkdown(history.messages, new Date("2025-04-05T12:30:00.000Z"));
    expect(markdown).toContain("# Ask AI 對話");
    expect(markdown).toContain("## 你\n\n> 影片時間：00:02:05");
    expect(markdown).toContain("請說明這段內容");
    expect(markdown).toContain("## Ask AI\n\n這裡是回答正文。");
    expect(markdown).toContain("00:00:45 — 譯文：譯文片段；原文：原文片段");
    expect(markdown).toContain("參考資料 — https://example.test/reference");
    expect(markdown).not.toContain("private-model-name");
    expect(markdown).not.toMatch(/1234|5678|data:image|frame_thumbnail|保留|紀錄/);
    expect(askMarkdownFilename(new Date(2025, 3, 5))).toBe("vidora-ask-ai-2025-04-05.md");
  });

  it("returns empty content when there are no user or assistant turns", () => {
    expect(buildAskMarkdown(historyOf([{ role: "system", content: "internal" }]).messages)).toBe("");
  });
});
