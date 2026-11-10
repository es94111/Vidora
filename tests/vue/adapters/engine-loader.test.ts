import { describe, expect, it } from "vitest";
import { createEngineLoader, isEngineLoadError, type EngineSpec } from "@/adapters/engineLoader";

// 計畫 5.4/X30/B08: classic engines load through an explicit promise — script
// `load` *and* API readiness — with per-document dedupe, diagnosable
// failures, no double initialization, and no reliance on defer/module timing.

let counter = 0;

function spec(): EngineSpec {
  counter += 1;
  return { url: `/static/engine-probe-${counter}.js`, globalName: `VidoraEngineProbe${counter}` };
}

function scriptFor(url: string): HTMLScriptElement {
  const script = document.head.querySelector<HTMLScriptElement>(`script[src="${url}"]`);
  if (!script) throw new Error(`script not mounted: ${url}`);
  return script;
}

function clearGlobal(name: string): void {
  Reflect.deleteProperty(window, name);
}

describe("adapters/engineLoader readiness and diagnostics (X30)", () => {
  it("resolves only after load + API readiness", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const loader = createEngineLoader({ timeoutMs: 5000 });
    let settled = false;
    const work = loader.load([target]).then(() => { settled = true; });

    // The explicit promise must not settle on script injection alone.
    await Promise.resolve();
    expect(settled).toBe(false);
    const script = scriptFor(target.url);
    expect(script.async).toBe(false); // classic script; timing comes from the promise

    Reflect.set(window, target.globalName, { create: () => null });
    script.dispatchEvent(new Event("load"));
    await work;
    expect(settled).toBe(true);
  });

  it("diagnoses a script that loads without its API (api-missing)", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const loader = createEngineLoader({ timeoutMs: 5000 });
    const work = loader.load([target]);
    scriptFor(target.url).dispatchEvent(new Event("load"));
    const error = await work.then(() => null, (cause: unknown) => cause);
    expect(isEngineLoadError(error)).toBe(true);
    if (isEngineLoadError(error)) {
      expect(error.reason).toBe("api-missing");
      expect(error.globalName).toBe(target.globalName);
      expect(error.url).toBe(target.url);
      expect(error.message).toContain(target.globalName);
    }
  });

  it("diagnoses script errors and timeouts", async () => {
    const broken = spec();
    const loader = createEngineLoader({ timeoutMs: 5000 });
    const work = loader.load([broken]);
    scriptFor(broken.url).dispatchEvent(new Event("error"));
    const scriptError = await work.then(() => null, (cause: unknown) => cause);
    expect(isEngineLoadError(scriptError) && scriptError.reason).toBe("script-error");

    const slow = spec();
    const slowLoader = createEngineLoader({ timeoutMs: 10 });
    const slowWork = slowLoader.load([slow]);
    const timeoutError = await slowWork.then(() => null, (cause: unknown) => cause);
    expect(isEngineLoadError(timeoutError) && timeoutError.reason).toBe("timeout");
    expect(document.head.querySelector(`script[src="${slow.url}"]`)).toBeNull(); // cleaned up
    slowLoader.dispose();
  });
});

describe("composables/useEngineLoader wrapper (5.4)", () => {
  it("loads named classic engines from the fixed /static paths", async () => {
    const { useEngineLoader } = await import("@/composables/useEngineLoader");
    const url = "/static/captions.js";
    clearGlobal("VidoraCaptions");
    document.head.querySelector(`script[src="${url}"]`)?.remove();
    const api = useEngineLoader({ doc: document, win: window, timeoutMs: 5000 });
    const work = api.load(["captions"]);
    const script = scriptFor(url);
    Reflect.set(window, "VidoraCaptions", { create: () => null });
    script.dispatchEvent(new Event("load"));
    await work;
    expect(script.src).toContain("/static/captions.js"); // URL fixed, list explicit
  });
});

  describe("adapters/engineLoader dedupe and retry (5.4, N04)", () => {
    it("shares one script between concurrent loads and never re-executes", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const first = createEngineLoader({ timeoutMs: 5000 });
    const second = createEngineLoader({ timeoutMs: 5000 });
    const one = first.load([target]);
    const two = second.load([target]);
    expect(document.head.querySelectorAll(`script[src="${target.url}"]`)).toHaveLength(1);

    Reflect.set(window, target.globalName, { create: () => null });
    scriptFor(target.url).dispatchEvent(new Event("load"));
    await Promise.all([one, two]);

    await first.load([target]); // already-ready engine: resolves without a new script
    expect(document.head.querySelectorAll(`script[src="${target.url}"]`)).toHaveLength(1);
  });

  it("allows a retry after a failure without duplicating successes", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const loader = createEngineLoader({ timeoutMs: 5000 });
    const failing = loader.load([target]);
    scriptFor(target.url).dispatchEvent(new Event("error"));
    await expect(failing).rejects.toBeTruthy();

    const retry = loader.load([target]);
    expect(document.head.querySelectorAll(`script[src="${target.url}"]`)).toHaveLength(1);
    Reflect.set(window, target.globalName, { create: () => null });
    scriptFor(target.url).dispatchEvent(new Event("load"));
    await retry;
  });

  it("rejects loads after dispose", async () => {
    const loader = createEngineLoader({ timeoutMs: 5000 });
    loader.dispose();
    await expect(loader.load([spec()])).rejects.toBeTruthy();
  });
});

describe("adapters/engineLoader disposal symmetry (5.4.6)", () => {
  it("dispose() cancels an in-flight load and frees it for a retry", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const loader = createEngineLoader({ timeoutMs: 5000 });
    const work = loader.load([target]);
    const script = scriptFor(target.url);
    loader.dispose();
    const failure = await work.then(() => null, (error: unknown) => error);
    expect(isEngineLoadError(failure)).toBe(true);
    if (isEngineLoadError(failure)) {
      expect(failure.reason).toBe("cancelled");
    }
    expect(script.isConnected).toBe(false); // the pending script was removed

    // The registry entry is released: a later load can retry the same engine.
    const retry = createEngineLoader({ timeoutMs: 5000 });
    const again = retry.load([target]);
    const next = scriptFor(target.url);
    Reflect.set(window, target.globalName, { ready: true });
    next.dispatchEvent(new Event("load"));
    await expect(again).resolves.toBeUndefined();
  });

  it("dispose() keeps an already loaded engine shared and usable", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const loader = createEngineLoader({ timeoutMs: 5000 });
    const work = loader.load([target]);
    Reflect.set(window, target.globalName, { ready: true });
    scriptFor(target.url).dispatchEvent(new Event("load"));
    await work;
    loader.dispose();
    // Loaded engines stay (contract): a fresh loader resolves without a fetch.
    const second = createEngineLoader({ timeoutMs: 5000 });
    await expect(second.load([target])).resolves.toBeUndefined();
  });
});

describe("adapters/engineLoader shared-load interest (5.4.6)", () => {
  it("a joined load survives the starter loader's dispose", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const starter = createEngineLoader({ timeoutMs: 5000 });
    const peer = createEngineLoader({ timeoutMs: 5000 });
    const starterWork = starter.load([target]);
    const peerWork = peer.load([target]);
    const script = scriptFor(target.url);
    starter.dispose(); // lets go; the peer still waits for the same script
    expect(script.isConnected).toBe(true);
    Reflect.set(window, target.globalName, { ready: true });
    script.dispatchEvent(new Event("load"));
    await expect(peerWork).resolves.toBeUndefined();
    await expect(starterWork).resolves.toBeUndefined(); // shared load completed
  });

  it("cancels only when the last interested loader disposes", async () => {
    const target = spec();
    clearGlobal(target.globalName);
    const starter = createEngineLoader({ timeoutMs: 5000 });
    const peer = createEngineLoader({ timeoutMs: 5000 });
    const starterWork = starter.load([target]);
    const peerWork = peer.load([target]);
    const script = scriptFor(target.url);
    starter.dispose();
    peer.dispose();
    expect(script.isConnected).toBe(false);
    await expect(peerWork).rejects.toMatchObject({ kind: "engine-load", reason: "cancelled" });
    await expect(starterWork).rejects.toMatchObject({ kind: "engine-load", reason: "cancelled" });
  });
});
