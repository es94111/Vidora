import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { runInNewContext } from "node:vm";

const source = readFileSync(new URL("../../static/home.js", import.meta.url), "utf8");
const videoId = "abcdef01-2345-4678-9012-abcdef012345";
const noPrivateAccess = () => { throw new Error("the public homepage must not access private data or media"); };
for (const [hash, expected] of [
  ["", []],
  ["#main", []],
  ["#features", []],
  ["#how-it-works", []],
  ["#privacy", []],
  ["#video=invalid", []],
  [`#video=${"-".repeat(36)}`, []],
  [`#VIDEO=${videoId}`, []],
  [`#video=${videoId}&autoplay=1`, []],
  [`#video=${videoId}`, [`/workspace#video=${videoId}`]],
  [`#video=${videoId.toUpperCase()}`, [`/workspace#video=${videoId.toUpperCase()}`]],
]) {
  const replacements: string[] = [];
  const window = { location: { hash, replace: (url: string) => replacements.push(url) }, fetch: noPrivateAccess };
  Object.defineProperty(window, "localStorage", { get: noPrivateAccess });
  runInNewContext(source, { window, fetch: noPrivateAccess }, { filename: "home.js" });
  assert.deepEqual(replacements, expected, `unexpected navigation for ${JSON.stringify(hash)}`);
}
console.log("HOME_HARNESS_OK");
