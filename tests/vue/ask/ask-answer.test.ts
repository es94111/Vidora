/**
 * Ask answer rendering model — Q02 (moments → seek buttons) and Q11 (safe
 * rendering: no `v-html`, hostile HTML stays text, source URLs validated).
 *
 * These are the pure parser/serialiser checks; the DOM-level assertions live
 * in ask-panel.test.ts.
 */
import { describe, expect, it } from "vitest";
import { answerRichHtml, parseAnswerBlocks, type AskInlineNode } from "@/features/ask/askAnswer";
import { parseTimestamp, timestampWithinVideo } from "@/features/ask/askTime";

function inlineOf(text: string, durationMs = 600_000): AskInlineNode[] {
  const blocks = parseAnswerBlocks(text, durationMs);
  const block = blocks.find((item) => item.kind === "paragraph" || item.kind === "heading");
  return block && (block.kind === "paragraph" || block.kind === "heading") ? block.inline : [];
}

describe("Ask AI formulas", () => {
  it("recognizes inline math ahead of emphasis and timestamps", () => {
    const formula = String.raw`\(x_{i}+x_{j}=\frac{1}{2}\)`;
    const nodes = inlineOf("**公式 " + formula + "**、$x^2$ 與 " + String.raw`\(\text{01:14}\)` + "，影片 01:14。");
    expect(nodes.filter((node) => node.kind === "math")).toEqual([
      { kind: "math", text: formula, tex: String.raw`x_{i}+x_{j}=\frac{1}{2}` },
      { kind: "math", text: "$x^2$", tex: "x^2" },
      { kind: "math", text: String.raw`\(\text{01:14}\)`, tex: String.raw`\text{01:14}` },
    ]);
    expect(nodes).toContainEqual({ kind: "strong", text: "公式 " });
    expect(nodes.filter((node) => node.kind === "timestamp")).toEqual([
      { kind: "timestamp", text: "01:14", ms: 74_000 },
    ]);
  });

  it("separates single-line and multiline display math from surrounding prose", () => {
    const single = String.raw`\[\sqrt{x}\]`;
    const matrix = String.raw`\begin{pmatrix}1 & 2 \\ 3 & 4\end{pmatrix}`;
    const multi = ["$$", matrix, "$$"].join("\n");
    const blocks = parseAnswerBlocks(["上文", single, multi, "下文"].join("\n"), 0);
    expect(blocks.map((block) => block.kind)).toEqual(["paragraph", "math", "math", "paragraph"]);
    expect(blocks[1]).toEqual({ kind: "math", text: single, tex: String.raw`\sqrt{x}` });
    expect(blocks[2]).toEqual({ kind: "math", text: multi, tex: matrix });
    expect(answerRichHtml(blocks)).toContain(matrix.replaceAll("&", "&amp;"));
  });

  it("preserves prices, escaped marks, code, links and unclosed formulas", () => {
    const source = "價格 $100 或 NT$200，" + String.raw`\$x\$、\\(z\\)` +
      "；`$x$`、[公式 $x$](https://example.test/$x$)，末尾 " + String.raw`\(y`;
    const nodes = inlineOf(source);
    expect(nodes.filter((node) => node.kind === "math")).toEqual([]);
    expect(nodes).toContainEqual({ kind: "code", text: "$x$" });
    expect(nodes).toContainEqual({ kind: "link", text: "公式 $x$", href: "https://example.test/$x$" });
    expect(nodes.map((node) => node.text).join("")).toContain("$100 或 NT$200");
    expect(inlineOf("價格 $100，公式$x$").filter((node) => node.kind === "math"))
      .toEqual([{ kind: "math", text: "$x$", tex: "x" }]);
    expect(inlineOf("價格 $100（`$x$`）").filter((node) => node.kind !== "text"))
      .toEqual([{ kind: "code", text: "$x$" }]);
    expect(parseAnswerBlocks("```tex\n$$x$$\n```\n\\[\n\n# 後文", 0).map((block) => block.kind))
      .toEqual(["code", "paragraph", "heading"]);
  });

  it("lets a later complete display formula start after an unmatched dollar fence", () => {
    const blocks = parseAnswerBlocks(["$$", "前一條公式沒有閉合", "$$x^2$$"].join("\n"), 0);
    expect(blocks.map((block) => block.kind)).toEqual(["paragraph", "math"]);
    expect(blocks[1]).toEqual({ kind: "math", text: "$$x^2$$", tex: "x^2" });
  });
});

describe("Q02 — a moment in the answer becomes a moment node", () => {
  it("parses 01:14 / 1:02:03 and refuses numbers inside larger ones", () => {
    expect(parseTimestamp("01:14")).toBe(74_000);
    expect(parseTimestamp("1:02:03")).toBe(3_723_000);
    expect(parseTimestamp("99:99")).toBe(6_039_000);
    expect(parseTimestamp("1.20")).toBeNull();
    expect(parseTimestamp("-1:20")).toBeNull();

    const nodes = inlineOf("這個概念在 01:14 出現，版本 1.20 不是時間。");
    const stamps = nodes.filter((node) => node.kind === "timestamp");
    expect(stamps).toHaveLength(1);
    expect(stamps[0]).toEqual({ kind: "timestamp", text: "01:14", ms: 74_000 });
  });

  it("keeps a moment inside code as text (app.ts:4072-4075)", () => {
    const nodes = inlineOf("程式碼是 `at 01:14 do`。");
    expect(nodes.some((node) => node.kind === "timestamp")).toBe(false);
    expect(nodes.some((node) => node.kind === "code" && node.text === "at 01:14 do")).toBe(true);
  });

  it("refuses a moment beyond the length of the video (app.ts:3958-3961)", () => {
    expect(timestampWithinVideo(6_039_000, 600_000)).toBe(false);
    const nodes = inlineOf("在 99:99 這個時間點。", 600_000);
    expect(nodes.some((node) => node.kind === "timestamp")).toBe(false);
    // Without a known duration the moment stays available (legacy default).
    expect(inlineOf("在 99:99 這個時間點。", 0).some((node) => node.kind === "timestamp")).toBe(true);
  });
});

describe("Q11 — hostile model text never becomes markup", () => {
  it("keeps HTML/script strings literal in the block model", () => {
    const hostile = '<img src=x onerror="window.injected=true"> 與 <script>alert(1)</script>';
    const nodes = inlineOf(hostile);
    expect(nodes.every((node) => node.kind === "text" || node.kind === "timestamp")).toBe(true);
    expect(nodes.map((node) => node.text).join("")).toBe(hostile);
  });

  it("only an absolute http(s) address becomes a link (app.ts:3941-3946)", () => {
    const nodes = inlineOf("[安全](https://example.test/a) [危險](javascript:alert(1))");
    const links = nodes.filter((node) => node.kind === "link");
    expect(links).toHaveLength(1);
    expect(links[0]).toEqual({ kind: "link", text: "安全", href: "https://example.test/a" });
    // The dangerous address stays visible as text.
    expect(nodes.map((node) => node.text).join("")).toContain("javascript:alert(1)");
  });

  it("the rich copy escapes text, flattens seek buttons and keeps safe links", () => {
    const blocks = parseAnswerBlocks(
      '# 重點\n\n**重要** 在 01:14\n\n[安全](https://example.test/a) 與 [危險](javascript:alert(1))\n\n<b>raw</b>',
      600_000,
    );
    const html = answerRichHtml(blocks);
    expect(html).toContain("<h3>重點</h3>");
    expect(html).toContain("<strong>重要</strong>");
    expect(html).toContain("01:14"); // the moment flattens to plain text
    expect(html).not.toContain("inline-timestamp");
    expect(html).toContain('<a href="https://example.test/a">安全</a>');
    // The dangerous address stays visible text — never an href.
    expect(html).not.toContain('href="javascript:');
    expect(html).toContain("[危險](javascript:alert(1))");
    expect(html).toContain("&lt;b&gt;raw&lt;/b&gt;"); // raw tags are escaped
    expect(html).not.toContain("<b>raw</b>");
  });

  it("answers keep their markdown structure in the block model", () => {
    const blocks = parseAnswerBlocks(
      ["# 重點", "", "- 第一項", "- 第二項", "", "```python", "print('hi')", "```", "", "---", "", "> 引用"].join("\n"),
      600_000,
    );
    expect(blocks.map((block) => block.kind)).toEqual([
      "heading", "list", "code", "rule", "quote",
    ]);
    expect(blocks[0]).toMatchObject({ level: 3 }); // a # title renders at h3
    expect(blocks[1]).toMatchObject({ ordered: false });
    expect(blocks[2]).toMatchObject({ language: "python", body: "print('hi')" });
  });
});
