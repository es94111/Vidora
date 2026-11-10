#!/usr/bin/env node
/**
 * Publishes the validated Vue build (frontend/.build/vue) into static/vue/.
 *
 * Safety contract (遷移計畫書 4.1):
 *   - validates the staging output first (same checks as check:assets);
 *   - touches ONLY the static/vue/ subtree — never other version-controlled
 *     files under static/ (legacy HTML/CSS/favicons stay untouched);
 *   - replaces static/vue/ at the directory level via a single rename; the
 *     swap copy lives OUTSIDE the served static/ tree (frontend/.build/), so
 *     an interrupted or in-flight publish can never expose the internal Vue
 *     shells through the general static handler (plan 4.2 / B05-R06).
 *
 * Usage: node scripts/frontend/publish-assets.mjs
 */
import { cpSync, existsSync, mkdirSync, readdirSync, renameSync, rmSync } from "node:fs";
import { dirname, isAbsolute, join, relative, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { validateStaging } from "./check-assets.mjs";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..", "..");
const stagingDir = join(root, "frontend", ".build", "vue");
const staticDir = join(root, "static");
const targetDir = join(staticDir, "vue");

const errors = validateStaging();
if (errors.length > 0) {
  console.error("ASSET_PUBLISH_FAILED (validation)");
  for (const error of errors) console.error(`  ${error}`);
  process.exit(1);
}

if (!targetDir.startsWith(staticDir)) {
  console.error("ASSET_PUBLISH_FAILED: publish target escaped static/");
  process.exit(1);
}

// The swap copy must live outside the served static/ root: anything below
// static/ is publicly reachable, and only static/vue/pages/ is blocked from
// the general static handler. Fail hard if that invariant ever breaks.
// (path.relative-based so the guard also works with Windows separators.)
const swapDir = join(root, "frontend", ".build", "vue-publish-swap");
const swapRel = relative(staticDir, swapDir);
if (swapRel === "" || (!swapRel.startsWith("..") && !isAbsolute(swapRel))) {
  console.error("ASSET_PUBLISH_FAILED: swap directory must live outside the served static/ tree");
  process.exit(1);
}
// Remove leftovers of the previous in-static swap layout (interrupted runs).
rmSync(join(staticDir, ".vue-publish-swap"), { recursive: true, force: true });
rmSync(swapDir, { recursive: true, force: true });
mkdirSync(swapDir, { recursive: true });
cpSync(stagingDir, swapDir, { recursive: true });

// Replace only the static/vue/ subtree; everything else in static/ is intact.
rmSync(targetDir, { recursive: true, force: true });
renameSync(swapDir, targetDir);

const published = readdirSync(targetDir).sort();
console.log(`ASSET_PUBLISH_OK static/vue/ <= frontend/.build/vue (${published.join(", ")})`);
