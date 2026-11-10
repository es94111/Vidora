/**
 * Symmetric engine-host lifecycle helpers (計畫 5.4.5-5.4.6, P13, G12/G13).
 *
 * captureEventRegistrations must record and remove *every* registration a
 * classic engine performs during create() — including `document` listeners
 * from destroy-less engines — and the DisposalScope must unwind listeners,
 * timers, object URLs, observers and aborts exactly once.
 */
import { afterEach, describe, expect, it, vi } from "vitest";
import { captureEventRegistrations, createDisposalScope } from "@/adapters/engineHost";
import { installListenerLedger, installObjectUrlLedger, type ListenerLedger, type ObjectUrlLedger } from "../player/helpers";

let ledger: ListenerLedger | null = null;
let urls: ObjectUrlLedger | null = null;

afterEach(() => {
  ledger?.restore();
  ledger = null;
  urls?.restore();
  urls = null;
  vi.useRealTimers();
});

describe("engineHost captureEventRegistrations (P13)", () => {
  it("captures and removes listeners on every target a create() touches", () => {
    // jsdom's window proxy hands out a cached bound method that no wrapper can
    // intercept (browsers are fine); window-listener symmetry is covered
    // behaviourally by the watch engine's destroy() in player-shell.test.ts.
    const button = document.createElement("button");
    document.body.append(button);
    ledger = installListenerLedger([document, document.body, button]);

    const captured = captureEventRegistrations(() => {
      document.addEventListener("fullscreenchange", () => undefined);
      button.addEventListener("click", () => undefined);
      document.body.addEventListener("pointermove", () => undefined, true);
      window.addEventListener("online", () => undefined);
      return "created";
    });

    expect(captured.value).toBe("created");
    expect(captured.registrations).toHaveLength(3);
    expect(ledger.active.size).toBe(3);

    captured.removeListeners();
    expect(ledger.active.size).toBe(0);
    // Idempotent: disposing twice never double-removes.
    captured.removeListeners();
    expect(ledger.removed).toBe(3);
    button.remove();
  });

  it("restores the prototype even when the engine throws mid-create (G12)", () => {
    const original = EventTarget.prototype.addEventListener;
    expect(() => captureEventRegistrations(() => {
      document.addEventListener("click", () => undefined);
      throw new Error("engine exploded");
    })).toThrow("engine exploded");
    expect(EventTarget.prototype.addEventListener).toBe(original);
  });

  it("does not leak captured listeners across two engine mounts", () => {
    ledger = installListenerLedger([document]);
    const first = captureEventRegistrations(() => document.addEventListener("x-a", () => undefined));
    const second = captureEventRegistrations(() => document.addEventListener("x-b", () => undefined));
    expect(ledger.active.size).toBe(2);
    first.removeListeners();
    expect(ledger.active.size).toBe(1);
    second.removeListeners();
    expect(ledger.active.size).toBe(0);
  });
});

describe("engineHost DisposalScope (5.4.6)", () => {
  it("unwinds listeners, timers, object URLs, observers and aborts once", () => {
    vi.useFakeTimers();
    ledger = installListenerLedger([document]);
    urls = installObjectUrlLedger();
    const scope = createDisposalScope();
    let ran = 0;

    scope.addEventListener(document, "visibilitychange", () => undefined);
    scope.setTimer(() => {
      ran += 1;
    }, 1000);
    const url = URL.createObjectURL(new Blob(["x"]));
    scope.trackObjectUrl(url);
    const observer = { disconnect: vi.fn() };
    scope.trackObserver(observer);
    const controller = scope.createAbortController();
    scope.onDispose(() => {
      ran += 10;
    });

    expect(scope.disposed).toBe(false);
    scope.dispose();
    expect(scope.disposed).toBe(true);
    expect(ledger.active.size).toBe(0);
    expect(urls.pending()).toHaveLength(0);
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
    expect(controller.signal.aborted).toBe(true);
    expect(ran).toBe(10); // cleanup ran, the 1000 ms timer never did

    // Double dispose is a no-op (no second cleanup pass).
    scope.dispose();
    expect(observer.disconnect).toHaveBeenCalledTimes(1);
    expect(ran).toBe(10);
  });

  it("runs late registrations immediately once disposed", () => {
    urls = installObjectUrlLedger();
    const scope = createDisposalScope();
    scope.dispose();
    const url = URL.createObjectURL(new Blob(["x"]));
    scope.trackObjectUrl(url);
    expect(urls.pending()).toHaveLength(0);
  });

  it("keeps timers alive until they run and forgets them afterwards", () => {
    vi.useFakeTimers();
    const scope = createDisposalScope();
    let ran = 0;
    scope.setTimer(() => {
      ran += 1;
    }, 500);
    vi.advanceTimersByTime(500);
    expect(ran).toBe(1);
    scope.dispose();
    expect(ran).toBe(1);
  });
});
