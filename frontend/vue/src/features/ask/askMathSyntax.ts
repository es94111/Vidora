import { inlineLiteralEnd, parseInline, type InlineNode } from "../reading/readingMarkdown";

export type AskMathNode = { kind: "math"; text: string; tex: string };

const PRICE_WITH_PROSE = /\d+(?:[.,]\d+)*(?:[ \t]*[，。；、！？：]|[ \t]+\p{L}{2})/uy;

function escaped(text: string, index: number): boolean {
  let start = index;
  while (start > 0 && text[start - 1] === "\\") start -= 1;
  return (index - start) % 2 !== 0;
}

function singleDollar(text: string, index: number): boolean {
  return text[index] === "$" && text[index - 1] !== "$" && text[index + 1] !== "$";
}

function findInlineMath(text: string, start: number): AskMathNode | undefined {
  const parentheses = text.startsWith("\\(", start);
  if (!parentheses && !singleDollar(text, start)) return;
  if (escaped(text, start)) return;
  const body = start + (parentheses ? 2 : 1);
  if (!parentheses) {
    if (/\s/.test(text[body] ?? " ")) return;
    if (/\d/.test(text[body])) {
      PRICE_WITH_PROSE.lastIndex = body;
      if (/[A-Za-z0-9]/.test(text[start - 1] ?? "") || PRICE_WITH_PROSE.test(text)) return;
    }
  }

  for (let end = body; end < text.length && text[end] !== "\n"; end += 1) {
    if (parentheses) {
      if (text.startsWith("\\(", end) && !escaped(text, end)) return;
      if (!text.startsWith("\\)", end) || escaped(text, end)) continue;
    } else {
      if ((text[end] === "`" || text[end] === "[") && inlineLiteralEnd(text, end) > end) return;
      if (text[end] !== "$" || escaped(text, end)) continue;
      // Keep adjacent prices as text, e.g. "$100 or $200".
      if (!singleDollar(text, end) || /\s/.test(text[end - 1]) || /\d/.test(text[end + 1] ?? "")) return;
    }
    const tex = text.slice(body, end).trim();
    return tex ? { kind: "math", text: text.slice(start, end + (parentheses ? 2 : 1)), tex } : undefined;
  }
}

export function parseAskInlineMath(text: string): (InlineNode | AskMathNode)[] {
  if (!text.includes("\\(") && !text.includes("$")) return parseInline(text);

  // Stand-ins keep Markdown delimiters inside TeX opaque while allowing the
  // surrounding Markdown emphasis to be parsed as one span.
  const usedMarkers = new Set(text.match(/\uE000\d+\uE001/g) ?? []);
  let marker = "\uE0000\uE001";
  for (let id = 1; usedMarkers.has(marker); id += 1) {
    marker = `\uE000${id}\uE001`;
  }
  const lookup = new RegExp(`${marker}(\\d+)\uE002`, "g");
  const formulas: AskMathNode[] = [];
  const chunks: string[] = [];
  let start = 0;
  for (let index = 0; index < text.length;) {
    if (text[index] === "`" || text[index] === "[") {
      const end = inlineLiteralEnd(text, index);
      if (end > index) {
        index = end;
        continue;
      }
    }
    const math = text[index] === "\\" || text[index] === "$" ? findInlineMath(text, index) : undefined;
    if (!math) {
      index += 1;
      continue;
    }
    chunks.push(text.slice(start, index), `${marker}${formulas.length}\uE002`);
    formulas.push(math);
    index += math.text.length;
    start = index;
  }
  if (!formulas.length) return parseInline(text);
  chunks.push(text.slice(start));

  return parseInline(chunks.join("")).flatMap((node) => {
    const result: (InlineNode | AskMathNode)[] = [];
    let start = 0;
    for (const match of node.text.matchAll(lookup)) {
      if (match.index > start) result.push({ ...node, text: node.text.slice(start, match.index) });
      result.push(formulas[Number(match[1])]);
      start = match.index + match[0].length;
    }
    if (start < node.text.length) result.push({ ...node, text: node.text.slice(start) });
    return result;
  });
}

/** Reads display math when the opening and closing delimiters occupy a whole block. */
export function readAskDisplayMath(lines: readonly string[], start: number): { block: AskMathNode; end: number } | undefined {
  const first = lines[start].trim();
  const opening = first.startsWith("\\[") ? "\\[" : first.startsWith("$$") && !first.startsWith("$$$") ? "$$" : "";
  if (!opening) return;
  const closing = opening === "$$" ? "$$" : "\\]";
  const body: string[] = [];
  for (let index = start; index < lines.length; index += 1) {
    const line = index === start ? first.slice(opening.length) : lines[index];
    const trimmed = line.trim();
    if (trimmed.startsWith("```") || trimmed.startsWith("\\[") ||
      (trimmed.startsWith("$$") && trimmed !== "$$")) return;
    const end = line.trimEnd().length - closing.length;
    if (end >= 0 && line.startsWith(closing, end) && !escaped(line, end)) {
      const tex = [...body, line.slice(0, end)].join("\n").trim();
      return tex ? { block: { kind: "math", text: lines.slice(start, index + 1).join("\n"), tex }, end: index + 1 } : undefined;
    }
    if (trimmed.startsWith("$$")) return;
    body.push(line);
  }
}
