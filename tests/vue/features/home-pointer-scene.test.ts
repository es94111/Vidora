import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createPointerScene, type PointerScene } from "@/features/home/usePointerScene";
import fixture from "../../frontend/fixtures/home-scene.json";

// 首頁滑鼠場景（FR-009–FR-013）：游標位置寫到舞台元素；觸控、減少動態效果時
// 維持靜止的中間那一格。

interface FakeMotionQuery {
  matches: boolean;
  media: string;
  addEventListener(type: "change", listener: () => void): void;
  removeEventListener(type: "change", listener: () => void): void;
  emit(matches: boolean): void;
  listeners: Set<() => void>;
}

const frames = new Map<number, FrameRequestCallback>();
let nextFrame = 1;
let clock = 0;
let motion: FakeMotionQuery;
let stage: HTMLElement;
// 1001 × 601：游標從第一個像素到最後一個像素剛好跨 1000 × 600，位移的數字才會是整數。
let stageBox = { left: 0, top: 0, width: 1001, height: 601 };
let scene: PointerScene | null = null;

function fakeMotionQuery(matches: boolean): FakeMotionQuery {
  const listeners = new Set<() => void>();
  return {
    matches,
    media: "(prefers-reduced-motion: reduce)",
    listeners,
    addEventListener: (_type, listener) => void listeners.add(listener),
    removeEventListener: (_type, listener) => void listeners.delete(listener),
    emit(next: boolean) {
      this.matches = next;
      for (const listener of [...listeners]) listener();
    },
  };
}

function pendingFrames(): number {
  return frames.size;
}

/** Runs the frames requested so far, one 60 Hz frame apart; returns how many ran. */
function runFrames(limit = 1): number {
  let ran = 0;
  while (ran < limit && pendingFrames() > 0) {
    const due = [...frames.values()];
    frames.clear();
    clock += 1000 / 60;
    for (const callback of due) callback(clock);
    ran += 1;
  }
  return ran;
}

function settle(): number {
  const ran = runFrames(600);
  expect(pendingFrames(), "the loop must stop once everything has settled").toBe(0);
  return ran;
}

function move(clientX: number, clientY: number, pointerType = "mouse"): void {
  window.dispatchEvent(new PointerEvent("pointermove", { clientX, clientY, pointerType }));
}

function buildStage(): HTMLElement {
  const element = document.createElement("div");
  element.setAttribute("data-home-stage", "");
  element.setAttribute("data-chapter", "2");
  element.innerHTML = '<div data-home-halo></div><span data-home-clock>09:20</span>';
  element.getBoundingClientRect = () =>
    new DOMRect(stageBox.left, stageBox.top, stageBox.width, stageBox.height);
  const halo = element.querySelector<HTMLElement>("[data-home-halo]");
  if (halo) {
    // The light's resting point comes from the shared fixture (the stylesheet's job in a browser).
    Object.defineProperty(halo, "offsetLeft", { get: () => fixture.haloRest.x });
    Object.defineProperty(halo, "offsetTop", { get: () => fixture.haloRest.y });
  }
  document.body.append(element);
  return element;
}

function start(): PointerScene {
  scene = createPointerScene(stage);
  return scene;
}

function variable(name: string): string {
  return stage.style.getPropertyValue(name);
}

function clockText(): string {
  return stage.querySelector("[data-home-clock]")?.textContent ?? "";
}

beforeEach(() => {
  frames.clear();
  nextFrame = 1;
  clock = 1000;
  stageBox = { left: 0, top: 0, width: 1001, height: 601 };
  motion = fakeMotionQuery(false);
  vi.stubGlobal("matchMedia", () => motion);
  vi.stubGlobal("requestAnimationFrame", (callback: FrameRequestCallback) => {
    const handle = nextFrame;
    nextFrame += 1;
    frames.set(handle, callback);
    return handle;
  });
  vi.stubGlobal("cancelAnimationFrame", (handle: number) => {
    frames.delete(handle);
  });
  stage = buildStage();
});

afterEach(() => {
  scene?.destroy();
  scene = null;
  vi.unstubAllGlobals();
  document.body.innerHTML = "";
});

describe("features/home/usePointerScene 啟用條件", () => {
  it("turns on for a visitor who has not asked for reduced motion", () => {
    start();
    expect(stage.getAttribute("data-scene")).toBe("on");
    // 還沒移動滑鼠：仍是標記與樣式的靜止畫面，不排任何畫格。
    expect(pendingFrames()).toBe(0);
    expect(stage.getAttribute("style")).toBeNull();
  });

  it("stays a still frame under prefers-reduced-motion", () => {
    motion = fakeMotionQuery(true);
    start();
    move(900, 100);
    expect(stage.hasAttribute("data-scene")).toBe(false);
    expect(pendingFrames()).toBe(0);
    expect(stage.getAttribute("data-chapter")).toBe("2");
    expect(clockText()).toBe("09:20");
  });

  it("stays a still frame when the browser cannot report the motion preference", () => {
    vi.stubGlobal("matchMedia", undefined);
    start();
    move(900, 100);
    expect(stage.hasAttribute("data-scene")).toBe(false);
    expect(pendingFrames()).toBe(0);
  });
});

describe("features/home/usePointerScene 跟隨游標", () => {
  it("scrubs the lesson with the horizontal position and publishes the pointer", () => {
    start();
    move(900, 150);
    settle();
    expect(variable("--home-px")).toBe("0.8000");
    expect(variable("--home-py")).toBe("-0.5000");
    expect(variable("--home-t")).toBe("0.9000");
    expect(stage.getAttribute("data-chapter")).toBe("3");
    expect(clockText()).toBe("16:48");
    // 柔光的位移是相對於它在樣式裡的靜止位置（680, 204）。
    expect(variable("--home-cx")).toBe("220.0px");
    expect(variable("--home-cy")).toBe("-54.0px");
  });

  // US2：「時間由 00:00 走向 18:40」——游標停在最右邊的那一個像素，就到這堂課的結尾。
  it("reaches the end of the lesson on the last pixel of the stage", () => {
    start();
    move(1000, 600);
    settle();
    expect(variable("--home-px")).toBe("1.0000");
    expect(variable("--home-py")).toBe("1.0000");
    expect(variable("--home-t")).toBe("1.0000");
    expect(stage.getAttribute("data-chapter")).toBe("3");
    expect(clockText()).toBe("18:40");
  });

  it("eases toward the pointer instead of jumping", () => {
    start();
    move(900, 300);
    runFrames(1);
    const first = Number(variable("--home-px"));
    expect(first).toBeGreaterThan(0);
    expect(first).toBeLessThan(0.8);
    runFrames(1);
    expect(Number(variable("--home-px"))).toBeGreaterThan(first);
    expect(pendingFrames()).toBe(1);
  });

  it("follows a pen but ignores touch", () => {
    start();
    move(900, 300, "touch");
    expect(pendingFrames()).toBe(0);
    expect(stage.getAttribute("style")).toBeNull();
    move(100, 300, "pen");
    settle();
    expect(variable("--home-px")).toBe("-0.8000");
    expect(stage.getAttribute("data-chapter")).toBe("0");
    expect(clockText()).toBe("01:52");
  });

  it("is measured against the stage, not the window", () => {
    stageBox = { left: 100, top: 50, width: 800, height: 400 };
    start();
    move(100, 50);
    settle();
    expect(variable("--home-px")).toBe("-1.0000");
    expect(variable("--home-py")).toBe("-1.0000");
    expect(variable("--home-t")).toBe("0.0000");
    expect(clockText()).toBe("00:00");
  });

  it("measures the stage again after the window is resized or scrolled", () => {
    start();
    move(500, 300);
    settle();
    expect(variable("--home-px")).toBe("0.0000");

    stageBox = { left: 0, top: 0, width: 2001, height: 601 };
    window.dispatchEvent(new Event("resize"));
    move(500, 300);
    settle();
    expect(variable("--home-px")).toBe("-0.5000");

    stageBox = { left: 0, top: -300, width: 2001, height: 1201 };
    window.dispatchEvent(new Event("scroll"));
    move(1000, 300);
    settle();
    expect(variable("--home-py")).toBe("0.0000");
  });
});

describe("features/home/usePointerScene 回到中間那一格", () => {
  it.each([
    ["the pointer leaves the page", () => document.documentElement.dispatchEvent(new PointerEvent("pointerleave"))],
    ["the window loses focus", () => window.dispatchEvent(new Event("blur"))],
  ])("eases back when %s", (_label, leave) => {
    start();
    move(950, 80);
    settle();
    expect(stage.getAttribute("data-chapter")).toBe("3");

    leave();
    settle();
    expect(variable("--home-px")).toBe("0.0000");
    expect(variable("--home-py")).toBe("0.0000");
    expect(variable("--home-t")).toBe("0.5000");
    expect(variable("--home-cx")).toBe("0.0px");
    expect(variable("--home-cy")).toBe("0.0px");
    expect(stage.getAttribute("data-chapter")).toBe("2");
    expect(clockText()).toBe("09:20");
  });

  it("stops within a second of the pointer stopping (SC-005)", () => {
    start();
    move(1000, 0);
    const ran = settle();
    expect(ran * (1000 / 60)).toBeLessThanOrEqual(1000);
    // 靜止之後不再要求畫格。
    expect(pendingFrames()).toBe(0);
  });
});

describe("features/home/usePointerScene 偏好切換與卸載", () => {
  it("returns to the still frame as soon as reduced motion is switched on, and resumes when it is switched off", () => {
    start();
    move(900, 100);
    runFrames(3);
    expect(pendingFrames()).toBe(1);

    motion.emit(true);
    expect(stage.hasAttribute("data-scene")).toBe(false);
    expect(stage.getAttribute("style") ?? "").toBe("");
    expect(stage.getAttribute("data-chapter")).toBe("2");
    expect(clockText()).toBe("09:20");
    expect(pendingFrames()).toBe(0);
    move(100, 100);
    expect(pendingFrames()).toBe(0);

    motion.emit(false);
    expect(stage.getAttribute("data-scene")).toBe("on");
    move(100, 300);
    settle();
    expect(variable("--home-px")).toBe("-0.8000");
  });

  it("removes every listener and pending frame when destroyed", () => {
    const running = start();
    move(900, 100);
    runFrames(2);
    running.destroy();
    scene = null;

    expect(pendingFrames()).toBe(0);
    expect(motion.listeners.size).toBe(0);
    expect(stage.hasAttribute("data-scene")).toBe(false);
    expect(stage.getAttribute("style") ?? "").toBe("");
    expect(stage.getAttribute("data-chapter")).toBe("2");
    expect(clockText()).toBe("09:20");
    move(100, 100);
    window.dispatchEvent(new Event("blur"));
    expect(pendingFrames()).toBe(0);
  });
});
