// Runs every dependency-free frontend harness that used to be invoked by the
// Python test suite. Each harness boots the shipped static/*.js inside a DOM
// stub, so a green run proves the browser code executes, not just that Node
// started. Usage: node tests/frontend/run-all.mjs
import { spawnSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const root = resolve(here, "..", "..");
const fixture = (name) => JSON.parse(readFileSync(join(here, "fixtures", name), "utf8"));

const schema = fixture("captions-schema.json");
const normalisationCases = fixture("captions-normalisation.json");
const subtitleLayoutFixtures = fixture("subtitle-layout-fixtures.json");
const captionPayload = () => JSON.stringify({ schema, normalisationCases });

const cases = [
  {
    name: "workspace player persistence envelopes",
    file: "harness.mjs",
    args: ["--subtitle-layout-fixtures"],
    stdin: () => JSON.stringify(subtitleLayoutFixtures),
    expect: "FRONTEND_HARNESS_OK",
    timeout: 120_000,
  },
  {
    name: "shared caption engine against the server schema",
    file: "captions-harness.mjs",
    stdin: captionPayload,
    expect: "CAPTIONS_HARNESS_OK 18",
    timeout: 60_000,
  },
  {
    name: "caption layout maths",
    file: "captions-layout-harness.mjs",
    expect: "CAPTIONS_LAYOUT_HARNESS_OK",
    timeout: 30_000,
  },
  {
    name: "home page",
    file: "home-harness.mjs",
    expect: "HOME_HARNESS_OK",
    timeout: 30_000,
  },
  {
    name: "login and guest challenge",
    file: "login_harness.mjs",
    expect: "Turnstile runtime checks passed",
    timeout: 30_000,
  },
  {
    name: "admin console",
    file: "admin_harness.mjs",
    expect: "ADMIN_FRONTEND_HARNESS_OK",
    timeout: 60_000,
  },
  {
    name: "chapters and player controls",
    file: "chapters_harness.mjs",
    expect: "CHAPTERS_FRONTEND_HARNESS_OK",
    timeout: 60_000,
  },
  {
    name: "storyboard hover preview",
    file: "storyboard_harness.mjs",
    expect: "Storyboard hover preview runtime:",
    timeout: 30_000,
  },
  {
    name: "streaming playback",
    file: "streaming_harness.mjs",
    expect: "WebM playback runtime:",
    timeout: 30_000,
  },
  {
    name: "timezone conversions",
    file: "timezone_harness.mjs",
    expect: "Timezone conversion, persistence, live updates, and edit guard passed.",
    timeout: 30_000,
  },
  {
    name: "workspace update notice",
    file: "update_notice_harness.mjs",
    expect: "update continuity assertions passed",
    timeout: 30_000,
  },
  {
    name: "share outages keep playback",
    file: "share_update_continuity_harness.mjs",
    stdin: () => JSON.stringify({ schema }),
    expect: "share update continuity assertions passed",
    timeout: 30_000,
  },
  {
    name: "watch activity reporting",
    file: "watch_activity_harness.mjs",
    expect: "WATCH_ACTIVITY_HARNESS_OK 16",
    timeout: 30_000,
  },
  {
    name: "sharing markup contract",
    file: "markup-contract.mjs",
    expect: "SHARING_MARKUP_OK",
    timeout: 30_000,
  },
];

for (const timezone of ["Asia/Taipei", "America/New_York"]) {
  for (const mode of [[], ["--owner-only"]]) {
    cases.push({
      name: `sharing ${mode.length ? "owner manager" : "guest playback"} in ${timezone}`,
      file: "sharing_harness.mjs",
      args: mode,
      stdin: () => JSON.stringify({ schema }),
      env: { VIDORA_SHARING_TEST_TZ: timezone },
      expect: "SHARING_FRONTEND_HARNESS_OK",
      timeout: 60_000,
    });
  }
}

const failures = [];
for (const entry of cases) {
  const started = Date.now();
  const result = spawnSync(process.execPath, [join(here, entry.file), ...(entry.args || [])], {
    cwd: root,
    input: entry.stdin ? entry.stdin() : "",
    env: { ...process.env, ...(entry.env || {}) },
    encoding: "utf8",
    timeout: entry.timeout,
    maxBuffer: 16 * 1024 * 1024,
  });
  const elapsed = ((Date.now() - started) / 1000).toFixed(1);
  const output = `${result.stdout || ""}${result.stderr || ""}`;
  if (result.error) {
    failures.push(`${entry.name}: ${result.error.message}`);
    console.error(`FAIL ${entry.name} (${elapsed}s): ${result.error.message}`);
    continue;
  }
  if (result.status !== 0) {
    failures.push(`${entry.name}: exit ${result.status}\n${output}`);
    console.error(`FAIL ${entry.name} (${elapsed}s): exit ${result.status}\n${output}`);
    continue;
  }
  if (!output.includes(entry.expect)) {
    failures.push(`${entry.name}: missing marker ${JSON.stringify(entry.expect)}\n${output}`);
    console.error(`FAIL ${entry.name} (${elapsed}s): missing marker ${JSON.stringify(entry.expect)}\n${output}`);
    continue;
  }
  console.log(`ok   ${entry.name} (${elapsed}s)`);
}

if (failures.length) {
  console.error(`\n${failures.length} of ${cases.length} frontend checks failed.`);
  process.exit(1);
}
console.log(`\nFRONTEND_HARNESS_SUITE_OK ${cases.length}`);
