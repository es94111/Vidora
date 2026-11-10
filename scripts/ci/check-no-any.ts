#!/usr/bin/env node
/**
 * Strong-typing guard: fails when the `any` type creeps back into the
 * TypeScript sources (frontend/src, frontend/vue — including the `<script>`
 * blocks of `.vue` SFCs —, tests/frontend, tests/vue, scripts/ci).
 *
 * TypeScript itself cannot ban explicit `any` (`noExplicitAny` is not a tsc
 * option), so this check masks comments, string/template literals and regex
 * literals, then rejects any remaining word "any" — in code that can only be
 * a type. (Type assertions inside template-literal ${} holes are not scanned;
 * they are vanishingly rare and review covers them. For `.vue` files only the
 * `<script>` blocks are scanned; other blocks are masked with line structure
 * preserved.)
 *
 * Usage: node scripts/ci/check-no-any.ts
 */
import { readFileSync, readdirSync, statSync } from "node:fs";
import { dirname, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const targets = ["frontend/src", "frontend/vue", "tests/frontend", "tests/vue", "scripts/ci"];

/** Characters after which a `/` starts a regex literal, not division. */
const REGEX_PRECEDERS = new Set(["(", ",", "=", ":", "[", "!", "&", "|", "?", "{", "}", ";", "+", "-", "*", "%", "~", "^", "<", ">", "\n", ""]);
const REGEX_PRECEDING_WORDS = new Set(["return", "typeof", "case", "in", "of", "do", "else", "yield", "await"]);

/** Replaces comments, string/template literals and regex literals with spaces. */
function maskNonCode(source: string): string {
  const out = source.split("");
  let i = 0;
  const blank = (from: number, to: number) => {
    for (let j = Math.max(from, 0); j < to && j < out.length; j += 1) {
      if (out[j] !== "\n") out[j] = " ";
    }
  };
  while (i < source.length) {
    const ch = source[i];
    const next = source[i + 1];
    if (ch === "/" && next === "/") {
      const end = source.indexOf("\n", i);
      blank(i, end === -1 ? source.length : end);
      i = end === -1 ? source.length : end;
    } else if (ch === "/" && next === "*") {
      const end = source.indexOf("*/", i + 2);
      blank(i, end === -1 ? source.length : end + 2);
      i = end === -1 ? source.length : end + 2;
    } else if (ch === "'" || ch === '"' || ch === "`") {
      let j = i + 1;
      while (j < source.length) {
        if (source[j] === "\\") j += 2;
        else if (source[j] === ch) { j += 1; break; }
        else j += 1;
      }
      blank(i + 1, j - 1);
      i = j;
    } else if (ch === "/" && regexCanStartHere(source, i)) {
      let j = i + 1;
      let inClass = false;
      while (j < source.length) {
        const c = source[j];
        if (c === "\\") j += 2;
        else if (c === "[") { inClass = true; j += 1; }
        else if (c === "]") { inClass = false; j += 1; }
        else if (c === "/" && !inClass) { j += 1; break; }
        else if (c === "\n") break;
        else j += 1;
      }
      while (j < source.length && /[a-z]/.test(source[j])) j += 1;
      blank(i + 1, j - 1);
      i = j;
    } else {
      i += 1;
    }
  }
  return out.join("");
}

function regexCanStartHere(source: string, index: number): boolean {
  let k = index - 1;
  while (k >= 0 && /[ \t]/.test(source[k])) k -= 1;
  const prev = k >= 0 ? source[k] : "";
  if (REGEX_PRECEDERS.has(prev)) return true;
  const wordMatch = /[A-Za-z_$][A-Za-z0-9_$]*$/.exec(source.slice(Math.max(0, k - 15), k + 1));
  return wordMatch !== null && REGEX_PRECEDING_WORDS.has(wordMatch[0]);
}

function collect(directory: string, files: string[]): void {
  for (const entry of readdirSync(directory)) {
    const path = join(directory, entry);
    if (statSync(path).isDirectory()) collect(path, files);
    else if (entry.endsWith(".ts") || entry.endsWith(".vue")) files.push(path);
  }
}

/** Blanks SFC blocks outside `<script>`, preserving line numbers. */
function maskNonScriptBlocks(source: string): string {
  const out = source.split("");
  const blank = (from: number, to: number) => {
    for (let j = Math.max(from, 0); j < to && j < out.length; j += 1) {
      if (out[j] !== "\n") out[j] = " ";
    }
  };
  let cursor = 0;
  let search = 0;
  while (search < source.length) {
    const open = source.indexOf("<script", search);
    if (open === -1) break;
    const openEnd = source.indexOf(">", open);
    const close = source.indexOf("</script>", openEnd === -1 ? open : openEnd);
    const keepEnd = close === -1 ? source.length : close + "</script>".length;
    blank(cursor, open);
    cursor = keepEnd;
    search = keepEnd;
    if (close === -1) break;
  }
  blank(cursor, source.length);
  return out.join("");
}

const files: string[] = [];
for (const target of targets) collect(join(root, target), files);

const failures: string[] = [];
for (const file of files.sort()) {
  const source = readFileSync(file, "utf8");
  const scannable = file.endsWith(".vue") ? maskNonScriptBlocks(source) : source;
  maskNonCode(scannable).split("\n").forEach((line, index) => {
    if (/\bany\b/.test(line)) {
      failures.push(`${relative(root, file)}:${index + 1}: ${source.split("\n")[index].trim()}`);
    }
  });
}

if (failures.length > 0) {
  console.error("Explicit `any` is banned (遷移計畫書 §2.1 rule 9). Offending lines:");
  for (const failure of failures) console.error(`  ${failure}`);
  process.exit(1);
}
console.log(`NO_ANY_OK ${files.length} files`);
