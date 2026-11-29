import { readFile, writeFile } from "node:fs/promises";

const staging = new URL("../../frontend/.build/", import.meta.url);
const manifest = JSON.parse(await readFile(new URL("vue/.vite/manifest.json", staging), "utf8"));
const themeBoot = manifest["src/entries/publicBoot.ts"]?.file;
if (typeof themeBoot !== "string" || !/^assets\/theme-boot-[\w-]{8}\.js$/.test(themeBoot)) {
  throw new Error("Missing hashed theme boot script in the Vue build");
}

const { renderPublicPages } = await import(new URL("prerender/render-public-pages.mjs", staging).href);

function prioritizeStyles(shell, name, beforeStyles = "") {
  const normalized = shell.replace(/\r\n/g, "\n");
  const styles = /^ +<link rel="stylesheet"[^>\n]*>\n/gm;
  const titleEnd = "</title>\n";
  const styleLinks = normalized.match(styles)?.join("");
  if (!normalized.includes(titleEnd) || !styleLinks) {
    throw new Error(`Missing title or styles in ${name}.html`);
  }
  return normalized.replace(styles, "").replace(titleEnd, () => titleEnd + beforeStyles + styleLinks);
}

const prePaintScript = `    <script src="/static/vue/${themeBoot}" fetchpriority="high"></script>\n`;
for (const { name, html } of await renderPublicPages()) {
  const page = new URL(`vue/pages/${name}.html`, staging);
  const shell = await readFile(page, "utf8");
  const mountPoint = '<div id="app"></div>';
  if (shell.split(mountPoint).length !== 2) {
    throw new Error(`Unexpected Vue shell markup in ${name}.html`);
  }
  // The theme script runs before any stylesheet can block it. Discover the
  // page's styles before the module graph competes for the same connections.
  let rendered = prioritizeStyles(shell, name, prePaintScript)
    .replace(mountPoint, () => `<div id="app" data-prerendered>${html}</div>`);
  if (name === "home") {
    rendered = rendered.replace(/<(script type="module"|link rel="modulepreload") /g, '<$1 fetchpriority="low" ');
  }
  await writeFile(page, rendered);
}

const sharePage = new URL("vue/pages/share.html", staging);
await writeFile(sharePage, prioritizeStyles(await readFile(sharePage, "utf8"), "share"));
