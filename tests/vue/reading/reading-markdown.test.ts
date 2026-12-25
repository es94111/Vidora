/**
 * Reading markdown parser — block fidelity for the 摘要／逐字稿 rendering
 * (app.ts:4033-4188 ported to features/reading/readingMarkdown.ts).
 *
 * Keeps the legacy rules: fenced code, h3-shifted headings (the dialog owns
 * h2), `---` rules, `>` quotes, mixed lists with --list-indent, paragraphs
 * whose single newline is a line break, inline markers, and the XSS rule that
 * only absolute http(s) addresses ever become links.
 */
import { describe, expect, it } from "vitest";
import { parseInline, parseReadingBlocks, safeLinkTarget } from "@/features/reading/readingMarkdown";

describe("parseReadingBlocks — 段落／標題／程式碼／清單", () => {
  it("parses the model-written Markdown subset like the legacy renderer", () => {
    const blocks = parseReadingBlocks([
      "# 大標題",
      "",
      "段落第一行",
      "段落第二行",
      "",
      "---",
      "",
      "> 引用一行",
      "",
      "- 項目一",
      "- 項目二",
      "",
      "```js",
      "const a = 1;",
      "```",
    ].join("\n"));
    expect(blocks.map((block) => block.kind)).toEqual([
      "heading", "paragraph", "rule", "quote", "list", "code",
    ]);
    // A level-1 title renders at h3 (the dialog owns h2 — app.ts:4124-4125).
    expect(blocks[0]).toMatchObject({ kind: "heading", level: 3 });
    // One paragraph keeps its inner newline (a break, not a new paragraph).
    expect(blocks[1]).toMatchObject({ kind: "paragraph" });
    expect(blocks[5]).toMatchObject({ kind: "code", language: "js", body: "const a = 1;" });
  });

  it("transcript kinds stay plain so a cue never becomes a list item", () => {
    const blocks = parseReadingBlocks("- not a list\nsecond line", false);
    expect(blocks).toHaveLength(1);
    expect(blocks[0].kind).toBe("paragraph");
  });
});

describe("parseInline — 行內標記與安全連結", () => {
  it("preserves complete web addresses and keeps a draft port placeholder readable", () => {
    const url = "https://example.test:8443/筆記?a=1&b=2#摘要";
    expect(safeLinkTarget("  " + url + "  ")).toBe(url);
    expect(parseInline("[筆記](" + url + ")")).toEqual([{ kind: "link", text: "筆記", href: url }]);
    expect(safeLinkTarget("http://example.test")).toBe("http://example.test");
    const draft = "[筆記](https://example.test:port/notes)";
    expect(parseInline(draft)).toEqual([{ kind: "text", text: draft }]);
  });

  it("keeps only absolute http(s) as links (XSS-safe by construction)", () => {
    expect(safeLinkTarget("https://example.com/a")).toBe("https://example.com/a");
    expect(safeLinkTarget("javascript:alert(1)")).toBeNull();
    expect(safeLinkTarget("data:text/html,x")).toBeNull();
    const source = "[點我](javascript:alert(1)) 與 [官網](https://vidora.example)";
    const nodes = parseInline(source);
    // The dangerous target never becomes a link node…
    expect(nodes.filter((node) => node.kind === "link").map((node) => (node.kind === "link" ? node.href : "")))
      .toEqual(["https://vidora.example"]);
    // …and the safe link renders as its label while the rejected one keeps
    // its full literal text (no character is silently dropped, C04).
    expect(nodes.map((node) => node.text).join("")).toBe("[點我](javascript:alert(1)) 與 官網");
  });

  it("parses bold/em/code markers and keeps text verbatim otherwise", () => {
    const nodes = parseInline("**粗** *斜* `code` 文字");
    expect(nodes.map((node) => node.kind)).toEqual(["strong", "text", "em", "text", "code", "text"]);
  });

  it("emoji、長單字與換行切分不破字元（C04 fixture 語意）", () => {
    const nodes = parseInline("Donaudampfschifffahrtsgesellschaftskapitaenswitwe 🎉\n第二行");
    expect(nodes[0].kind).toBe("text");
    const text = nodes.map((node) => (node.kind === "text" ? node.text : node.text)).join("");
    expect(text).toBe("Donaudampfschifffahrtsgesellschaftskapitaenswitwe 🎉\n第二行");
  });
});
