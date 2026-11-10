/**
 * Ask answer rendering model (W10, Q02/Q11) — a structural port of app.ts
 * `renderReadingInto(..., { timestamps: true })` / `appendTextWithTimestamps`
 * / `htmlOf` (app.ts:3591-3690, :3944-4030).
 *
 * The blocks come from the W09 reading parser (readingMarkdown.ts), so an
 * answer keeps the exact legacy Markdown subset — and is XSS-safe by
 * construction: model text is rendered as text nodes (never `v-html`), a
 * `javascript:`/`data:` link stays literal text, and the clipboard's rich
 * variant is re-serialised from this model with escaping (never read back as
 * markup). Inline moments become seek buttons — but only inside plain text:
 * a moment in code is not a moment (app.ts:4072-4075).
 */
import { parseReadingBlocks, type BlockNode, type InlineNode } from "../reading/readingMarkdown";
import { parseTimestamp, timestampWithinVideo } from "./askTime";

export type AskInlineNode =
  | InlineNode
  | { kind: "timestamp"; text: string; ms: number };

export type AskBlockNode =
  | { kind: "heading"; level: number; inline: AskInlineNode[] }
  | { kind: "code"; language: string; body: string }
  | { kind: "rule" }
  | { kind: "quote"; inline: AskInlineNode[] }
  | { kind: "list"; ordered: boolean; indent: number; items: AskInlineNode[][] }
  | { kind: "paragraph"; inline: AskInlineNode[] };

/**
 * app.ts:3945-3948 — refuses a number that is part of a larger one, so "1.20"
 * or a "12:34:56" inside a code block is never mistaken for a timestamp.
 */
const INLINE_TIMESTAMP = /(?<![\d:.])((?:\d{1,2}:)?\d{1,2}:\d{2})(?![\d:])/g;

/** app.ts:3984-4005 `appendTextWithTimestamps` as a pure splitter. */
function splitTextWithTimestamps(text: string, durationMs: number): AskInlineNode[] {
  const nodes: AskInlineNode[] = [];
  let index = 0;
  INLINE_TIMESTAMP.lastIndex = 0;
  let match = INLINE_TIMESTAMP.exec(text);
  while (match) {
    if (match.index > index) nodes.push({ kind: "text", text: text.slice(index, match.index) });
    const milliseconds = parseTimestamp(match[1]);
    // A moment beyond the length of the video is not a button (app.ts:3958-3961).
    if (milliseconds === null || !timestampWithinVideo(milliseconds, durationMs)) {
      nodes.push({ kind: "text", text: match[1] });
    } else {
      nodes.push({ kind: "timestamp", text: match[1], ms: milliseconds });
    }
    index = match.index + match[1].length;
    match = INLINE_TIMESTAMP.exec(text);
  }
  if (index < text.length) nodes.push({ kind: "text", text: text.slice(index) });
  return nodes;
}

function mapInline(nodes: readonly InlineNode[], durationMs: number): AskInlineNode[] {
  const out: AskInlineNode[] = [];
  for (const node of nodes) {
    // Timestamps live only in plain text: strong/em/code/link text stays as
    // written (app.ts:4068-4077).
    if (node.kind !== "text") {
      out.push(node);
      continue;
    }
    out.push(...splitTextWithTimestamps(node.text, durationMs));
  }
  return out;
}

function mapBlock(block: BlockNode, durationMs: number): AskBlockNode {
  switch (block.kind) {
    case "heading":
      return { kind: "heading", level: block.level, inline: mapInline(block.inline, durationMs) };
    case "code":
      return { kind: "code", language: block.language, body: block.body };
    case "rule":
      return { kind: "rule" };
    case "quote":
      return { kind: "quote", inline: mapInline(block.inline, durationMs) };
    case "list":
      return {
        kind: "list",
        ordered: block.ordered,
        indent: block.indent,
        items: block.items.map((item) => mapInline(item, durationMs)),
      };
    case "paragraph":
      return { kind: "paragraph", inline: mapInline(block.inline, durationMs) };
  }
}

/** app.ts:3611 `renderReadingInto(body, content, true, { timestamps: true })`. */
export function parseAnswerBlocks(text: string | null | undefined, durationMs: number): AskBlockNode[] {
  return parseReadingBlocks(text, true).map((block) => mapBlock(block, durationMs));
}

/* ── rich-text copy (app.ts:3591-4028 `htmlOf`) ──────────────────────────── */

function escapeHtml(text: string | null | undefined): string {
  return String(text ?? "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
}

/** Attribute context additionally escapes quotes (hardening over legacy). */
function escapeAttribute(text: string): string {
  return escapeHtml(text).replace(/"/g, "&quot;");
}

function inlineHtml(nodes: readonly AskInlineNode[]): string {
  return nodes.map((node) => {
    switch (node.kind) {
      case "text":
        return escapeHtml(node.text).replace(/\n/g, "<br>");
      case "timestamp":
        // A seek button becomes plain text in the target (app.ts:4008-4012).
        return escapeHtml(node.text);
      case "strong":
        return `<strong>${escapeHtml(node.text)}</strong>`;
      case "em":
        return `<em>${escapeHtml(node.text)}</em>`;
      case "code":
        return `<code>${escapeHtml(node.text)}</code>`;
      case "link": {
        // Only the parser-approved http(s) address ever becomes a link.
        return `<a href="${escapeAttribute(node.href)}">${escapeHtml(node.text)}</a>`;
      }
    }
  }).join("");
}

/**
 * The rich half of the copy payload, rebuilt from the controlled model so
 * nothing the model wrote can become executable on the way to the clipboard
 * (app.ts:3990-4028 `htmlOf` semantics: buttons flatten, tags keep only their
 * safe shape).
 */
export function answerRichHtml(blocks: readonly AskBlockNode[]): string {
  return blocks.map((block) => {
    switch (block.kind) {
      case "heading":
        return `<h${block.level}>${inlineHtml(block.inline)}</h${block.level}>`;
      case "code":
        return `<pre><code>${escapeHtml(block.body)}</code></pre>`;
      case "rule":
        return "<hr>";
      case "quote":
        return `<blockquote>${inlineHtml(block.inline)}</blockquote>`;
      case "list": {
        const tag = block.ordered ? "ol" : "ul";
        const items = block.items.map((item) => `<li>${inlineHtml(item)}</li>`).join("");
        return `<${tag}>${items}</${tag}>`;
      }
      case "paragraph":
        return `<p>${inlineHtml(block.inline)}</p>`;
    }
  }).join("");
}
