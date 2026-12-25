/**
 * Reading document block renderer (W09) — a structural port of app.ts
 * `renderReadingInto` / `appendInlineMarkdown` (app.ts:4033-4188).
 *
 * The legacy renderer built DOM by hand; this module parses the same Markdown
 * subset into a block model the Vue panel renders, keeping the exact rules:
 * fenced code, `#` headings (a level-1 title renders at h3 because the dialog
 * owns h2 — app.ts:4124-4125), `---` rules, `>` quotes, `-`/`*`/`1.` lists
 * with `--list-indent`, and paragraphs whose single newline is a line break,
 * not a new paragraph. Inline markers (`**bold**`, `__bold__`, `` `code` ``,
 * `*em*`, `_em_`, `[text](url)`) parse to spans; only an absolute http(s)
 * address ever becomes a link (`safeLinkTarget`, app.ts:3941-3946) and model
 * text is never interpreted as markup (XSS-safe by construction).
 *
 * Transcript kinds keep plain lines so one cue never turns into a list item
 * (app.ts:3953-3955 `MARKDOWN_READING_KINDS`).
 */

export type InlineNode =
  | { kind: "text"; text: string }
  | { kind: "strong"; text: string }
  | { kind: "em"; text: string }
  | { kind: "code"; text: string }
  | { kind: "link"; text: string; href: string };

export type BlockNode<Inline = InlineNode> =
  | { kind: "heading"; level: number; inline: Inline[] }
  | { kind: "code"; language: string; body: string }
  | { kind: "rule" }
  | { kind: "quote"; inline: Inline[] }
  | { kind: "list"; ordered: boolean; indent: number; items: Inline[][] }
  | { kind: "paragraph"; inline: Inline[] };

const LIST_ITEM = /^(\s*)([-*+]|\d+[.)])\s+(.*)$/;
const HEADING = /^(#{1,6})\s+(.*)$/;
const RULE = /^\s*((?:-\s*){3,}|(?:\*\s*){3,}|(?:_\s*){3,})$/;
const FENCE = /^\s*```\s*([A-Za-z0-9_+-]*)\s*$/;
const INLINE_CODE = /`[^`\n]+`/;
const INLINE_LINK = /\[[^\]\n]+\]\([^)\s]+\)/;
const INLINE_MARKDOWN = new RegExp(
  String.raw`(\*\*[^*\n]+\*\*|__[^_\n]+__|${INLINE_CODE.source}|\*[^*\n]+\*|_[^_\n]+_|${INLINE_LINK.source})`,
  "g",
);
const INLINE_LITERAL = new RegExp(`${INLINE_CODE.source}|${INLINE_LINK.source}`, "y");

/** Exclusive end of a code span or link at this position. */
export function inlineLiteralEnd(text: string, start: number): number {
  INLINE_LITERAL.lastIndex = start;
  return INLINE_LITERAL.test(text) ? INLINE_LITERAL.lastIndex : start;
}

/** app.ts:3941-3946 — only absolute http(s) becomes a link. */
export function safeLinkTarget(value: string | null | undefined): string | null {
  const text = String(value ?? "").trim();
  // Require an explicit authority before URL parsing can repair missing slashes
  // or discard control characters. Preserve the original spelling for exports.
  if (!/^https?:\/\/[^/?#]/i.test(text) || /[\s\\\p{Cc}]/u.test(text)) return null;
  try {
    const url = new URL(text);
    if (!url.hostname || url.username || url.password) return null;
    return text;
  } catch {
    return null;
  }
}

/** app.ts:4038-4079 `appendInlineMarkdown` as a pure parser. */
export function parseInline(text: string | null | undefined): InlineNode[] {
  const nodes: InlineNode[] = [];
  for (const piece of String(text ?? "").split(INLINE_MARKDOWN)) {
    if (!piece) continue;
    const link = /^\[([^\]\n]+)\]\(([^)\s]+)\)$/.exec(piece);
    const wrapped = /^(\*\*|__|`|\*|_)([\s\S]+)\1$/.exec(piece);
    if (link) {
      const target = safeLinkTarget(link[2]);
      // A javascript: or data: address must never become a clickable link.
      if (!target) {
        nodes.push({ kind: "text", text: piece });
        continue;
      }
      nodes.push({ kind: "link", text: link[1], href: target });
      continue;
    }
    if (wrapped) {
      const marker = wrapped[1];
      if (marker === "*" || marker === "_") nodes.push({ kind: "em", text: wrapped[2] });
      else if (marker === "`") nodes.push({ kind: "code", text: wrapped[2] });
      else nodes.push({ kind: "strong", text: wrapped[2] });
      continue;
    }
    // A single newline inside a paragraph is a line break, not a new paragraph.
    nodes.push({ kind: "text", text: piece });
  }
  return nodes;
}

/** app.ts:4094-4188 `renderReadingInto` as a block parser. */
export function parseReadingBlocks(text: string | null | undefined, markdown = true): BlockNode[] {
  return parseMarkdownBlocks(text, markdown, parseInline);
}

/** Lets the answer parser supply its own inline nodes and additional block syntax. */
export function parseMarkdownBlocks<Inline, Extra = never>(
  text: string | null | undefined,
  markdown: boolean,
  inline: (text: string) => Inline[],
  extra?: (lines: readonly string[], start: number) => { block: Extra; end: number } | undefined,
): (BlockNode<Inline> | Extra)[] {
  const lines = String(text ?? "").replace(/\r\n?/g, "\n").split("\n");
  const blocks: (BlockNode<Inline> | Extra)[] = [];
  let index = 0;
  let extraBlock: { block: Extra; end: number } | undefined;
  while (index < lines.length) {
    const line = lines[index];
    if (!line.trim()) {
      index += 1;
      continue;
    }
    const fence = markdown ? FENCE.exec(line) : null;
    if (fence) {
      const body: string[] = [];
      index += 1;
      while (index < lines.length && !/^\s*```\s*$/.test(lines[index])) {
        body.push(lines[index]);
        index += 1;
      }
      index += 1; // the closing fence
      blocks.push({ kind: "code", language: fence[1], body: body.join("\n") });
      continue;
    }
    extraBlock ??= extra?.(lines, index);
    if (extraBlock) {
      blocks.push(extraBlock.block);
      index = extraBlock.end;
      extraBlock = undefined;
      continue;
    }
    const heading = markdown ? HEADING.exec(line) : null;
    if (heading) {
      // The dialog already owns h2, so a level-1 title renders as h3 and below.
      const level = Math.min(6, heading[1].length + 2);
      blocks.push({ kind: "heading", level, inline: inline(heading[2]) });
      index += 1;
      continue;
    }
    if (markdown && RULE.test(line)) {
      blocks.push({ kind: "rule" });
      index += 1;
      continue;
    }
    if (markdown && /^\s*>/.test(line)) {
      const body: string[] = [];
      while (index < lines.length && /^\s*>/.test(lines[index])) {
        body.push(lines[index].replace(/^\s*>\s?/, ""));
        index += 1;
      }
      blocks.push({ kind: "quote", inline: inline(body.join("\n")) });
      continue;
    }
    const item = markdown ? LIST_ITEM.exec(line) : null;
    if (item) {
      const ordered = item[2].endsWith(".") || item[2].endsWith(")");
      const items: Inline[][] = [];
      let indent = 0;
      while (index < lines.length) {
        const next = LIST_ITEM.exec(lines[index]);
        if (!next || (next[2].endsWith(".") || next[2].endsWith(")")) !== ordered) break;
        indent = Math.min(3, Math.floor(next[1].length / 2));
        items.push(inline(next[3]));
        index += 1;
      }
      blocks.push({ kind: "list", ordered, indent, items });
      continue;
    }
    const paragraph: string[] = [];
    while (index < lines.length && lines[index].trim()) {
      const candidate = lines[index];
      if (markdown && (HEADING.test(candidate) || RULE.test(candidate) || FENCE.test(candidate)
        || /^\s*>/.test(candidate) || LIST_ITEM.test(candidate))) break;
      if (paragraph.length && (extraBlock = extra?.(lines, index))) break;
      paragraph.push(candidate);
      index += 1;
    }
    if (!paragraph.length) {
      paragraph.push(lines[index]);
      index += 1;
    }
    blocks.push({ kind: "paragraph", inline: inline(paragraph.join("\n")) });
  }
  return blocks;
}
