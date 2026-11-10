/**
 * Player keyboard subset contracts (計畫 P06, G20).
 *
 * The shortcuts mirror the legacy `handleShortcuts` player keys (app.ts:5908-5965)
 * with the exact exclusion rules: IME composition, editable targets and focus
 * inside `.player-controls` never trigger player actions (G20), and browser
 * chords keep their browser behaviour.
 */
import { afterEach, describe, expect, it, vi } from "vitest";
import { usePlayerShortcuts } from "@/features/player/usePlayerShortcuts";
import { installMediaStubEnv, type MediaStubEnv } from "./helpers";

let mediaStub: MediaStubEnv | null = null;
let shortcuts: { dispose(): void } | null = null;

afterEach(() => {
  shortcuts?.dispose();
  shortcuts = null;
  mediaStub?.restore();
  mediaStub = null;
  document.body.innerHTML = "";
});

interface Setup {
  player: HTMLVideoElement;
  notices: string[];
  fullscreen: ReturnType<typeof vi.fn>;
  setDialog(open: boolean): void;
  key(init: Partial<KeyboardEventInit>): KeyboardEvent;
  press(target: EventTarget | null, init: Partial<KeyboardEventInit>): void;
}

function setup(): Setup {
  mediaStub = installMediaStubEnv();
  const player = document.createElement("video");
  player.src = "/media/v1";
  document.body.append(player);
  const notices: string[] = [];
  const fullscreen = vi.fn(() => Promise.resolve());
  let dialogOpen = false;
  shortcuts = usePlayerShortcuts({
    player: () => player,
    controls: () => ({ toggleFullscreen: () => fullscreen() }),
    isDialogOpen: () => dialogOpen,
    onNotice: (message: string) => notices.push(message),
    now: () => 100_000,
  });
  function key(init: Partial<KeyboardEventInit>): KeyboardEvent {
    return new KeyboardEvent("keydown", { bubbles: true, cancelable: true, ...init });
  }
  return {
    player,
    notices,
    fullscreen,
    setDialog(open: boolean): void {
      dialogOpen = open;
    },
    key,
    press(target, init): void {
      (target ?? document.body).dispatchEvent(key(init));
    },
  };
}

describe("player keyboard subset (P06)", () => {
  it("Space/K toggle playback; J/L and arrows accelerate 5/10/20/40", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { paused: true, duration: 200, readyState: 4, currentTime: 100 });

    ctx.press(document.body, { key: " ", code: "Space" });
    expect(stub.counters(ctx.player).play).toBe(1);
    ctx.press(document.body, { key: "k" });
    expect(stub.counters(ctx.player).pause).toBe(1);

    ctx.press(document.body, { key: "ArrowRight" });
    expect(stub.state(ctx.player).currentTime).toBe(105);
    ctx.press(document.body, { key: "l" }); // J/L share the acceleration counter
    expect(stub.state(ctx.player).currentTime).toBe(115);
    // Switching direction restarts the ramp (legacy key is the direction).
    ctx.press(document.body, { key: "j" });
    expect(stub.state(ctx.player).currentTime).toBe(110);
  });

  it("digits jump by tenths of the duration (P06)", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { duration: 200, readyState: 4 });
    ctx.press(document.body, { key: "5" });
    expect(stub.state(ctx.player).currentTime).toBe(100);
    ctx.press(document.body, { key: "0" });
    expect(stub.state(ctx.player).currentTime).toBe(0);
  });

  it("M mutes, F fullscreens, < / > step the rate with the legacy notice (P06)", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { duration: 200, readyState: 4, playbackRate: 1 });

    ctx.press(document.body, { key: "m" });
    expect(stub.state(ctx.player).muted).toBe(true);
    ctx.press(document.body, { key: "f" });
    expect(ctx.fullscreen).toHaveBeenCalledTimes(1);
    ctx.press(document.body, { key: ">" });
    expect(stub.state(ctx.player).playbackRate).toBe(1.25);
    expect(ctx.notices).toContain("播放速度 1.25×");
    ctx.press(document.body, { key: "<" });
    expect(stub.state(ctx.player).playbackRate).toBe(1);
  });

  it("never triggers from inputs, contentEditable, IME composition or the controls (G20)", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { paused: true, duration: 200, readyState: 4, currentTime: 50 });

    const input = document.createElement("input");
    const textarea = document.createElement("textarea");
    const editable = document.createElement("div");
    editable.contentEditable = "true";
    // jsdom does not compute isContentEditable; stub the capability (G25).
    Object.defineProperty(editable, "isContentEditable", { configurable: true, value: true });
    const controlsBox = document.createElement("div");
    controlsBox.className = "player-controls";
    const inner = document.createElement("button");
    controlsBox.append(inner);
    document.body.append(input, textarea, editable, controlsBox);

    ctx.press(input, { key: " ", code: "Space" });
    ctx.press(textarea, { key: "ArrowRight" });
    ctx.press(editable, { key: "5" });
    ctx.press(inner, { key: "m" });
    expect(stub.counters(ctx.player).play).toBe(0);
    expect(stub.state(ctx.player).currentTime).toBe(50);
    expect(stub.state(ctx.player).muted).toBe(false);

    // IME composition (G20): the Enter/space of a composing keystroke is dead.
    ctx.press(document.body, { key: " ", code: "Space", isComposing: true });
    expect(stub.counters(ctx.player).play).toBe(0);

    // Browser chords must keep their browser behaviour.
    ctx.press(document.body, { key: "r", metaKey: true });
    ctx.press(document.body, { key: "ArrowRight", ctrlKey: true });
    expect(stub.state(ctx.player).currentTime).toBe(50);
  });

  it("an open dialog owns the keyboard (legacy anyDialogOpen guard)", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { paused: true, duration: 200, readyState: 4 });
    ctx.setDialog(true);
    ctx.press(document.body, { key: " ", code: "Space" });
    expect(stub.counters(ctx.player).play).toBe(0);
    ctx.setDialog(false);
    ctx.press(document.body, { key: " ", code: "Space" });
    expect(stub.counters(ctx.player).play).toBe(1);
  });

  it("dispose removes the document listener symmetrically (P13)", () => {
    const ctx = setup();
    const stub = mediaStub as MediaStubEnv;
    stub.configure(ctx.player, { paused: true, duration: 200, readyState: 4 });
    shortcuts?.dispose();
    ctx.press(document.body, { key: " ", code: "Space" });
    expect(stub.counters(ctx.player).play).toBe(0);
  });
});
