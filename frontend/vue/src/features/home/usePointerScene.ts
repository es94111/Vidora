/**
 * Pointer scene — lets the homepage's paused lesson frame follow the mouse.
 *
 * Moving a mouse or pen across the page scrubs the pretend lesson (clock,
 * chapter, caption, the sun) and shifts the landscape in depth with a light
 * that follows the pointer. Everything is published on the stage element and
 * the stylesheet turns it into transforms and opacity of the illustration
 * only; the headline, the lead, the links and the buttons never move:
 *   --home-px / --home-py   pointer offset from the stage centre, -1 … 1
 *   --home-cx / --home-cy   light offset from its resting place, px
 *   --home-t                lesson progress, 0 … 1
 *   data-chapter            chapter on screen, "0" … "3"
 *   [data-home-clock]       the lesson clock text
 *   data-scene="on"         set while the effect is running
 *
 * The markup and stylesheet defaults are the resting frame, the third chapter
 * (data-chapter "2") at 09:20, which is all that touch, prefers-reduced-motion
 * and script-less visitors see. The animation loop stops as soon as everything
 * has settled, so an idle page does no work. The legacy shell's script
 * (frontend/src/home.ts) does the same thing for static/home.html.
 */
import { onBeforeUnmount, onMounted, type Ref } from "vue";
import {
  approach,
  chapterAt,
  clockAt,
  pointerOffset,
  progressOf,
  SETTLE_PX,
  SETTLE_UNIT,
} from "./sceneMath";

const REDUCED_MOTION = "(prefers-reduced-motion: reduce)";
/** Time step assumed for the first frame after the loop starts. */
const FIRST_FRAME_MS = 1000 / 60;
/** Longest time step one frame may cover, so a stalled frame does not jump. */
const MAX_FRAME_MS = 100;

export interface PointerScene {
  /** Stops the effect, removes every listener and restores the resting frame. */
  destroy(): void;
}

/** The pointer offset (x, y: -1…1) and the light's offset (cx, cy: px). */
interface SceneState {
  x: number;
  y: number;
  cx: number;
  cy: number;
}

/** Where the stage sits on screen, and where inside it the light rests. */
interface StageLayout {
  rect: DOMRect;
  /** The light's resting centre, px from the stage's top-left corner. */
  restX: number;
  restY: number;
}

const KEYS = ["x", "y", "cx", "cy"] as const;
/** How close each value has to come to its target to land on it. */
const SETTLE: SceneState = { x: SETTLE_UNIT, y: SETTLE_UNIT, cx: SETTLE_PX, cy: SETTLE_PX };
/** What the stage is told every frame; stop() removes the same properties. */
const VARIABLES: ReadonlyArray<readonly [string, (state: SceneState) => string]> = [
  ["--home-px", (state) => state.x.toFixed(4)],
  ["--home-py", (state) => state.y.toFixed(4)],
  ["--home-cx", (state) => `${state.cx.toFixed(1)}px`],
  ["--home-cy", (state) => `${state.cy.toFixed(1)}px`],
  ["--home-t", (state) => progressOf(state.x).toFixed(4)],
];

/** Puts a state back on the resting frame: the pointer in the middle, the light at rest. */
function centre(state: SceneState): void {
  for (const key of KEYS) state[key] = 0;
}

export function createPointerScene(stage: HTMLElement): PointerScene {
  const doc = stage.ownerDocument;
  const clock = stage.querySelector<HTMLElement>("[data-home-clock]");
  const halo = stage.querySelector<HTMLElement>("[data-home-halo]");
  const restChapter = stage.getAttribute("data-chapter");
  const restClock = clock?.textContent ?? "";
  const motion = typeof window.matchMedia === "function" ? window.matchMedia(REDUCED_MOTION) : null;

  /** Where the pointer asks the scene to be. */
  const target: SceneState = { x: 0, y: 0, cx: 0, cy: 0 };
  /** Where the scene is on its way there: what the stage shows. */
  const eased: SceneState = { x: 0, y: 0, cx: 0, cy: 0 };
  /** Measured on the first pointer move; forgotten on resize and scroll. */
  let layout: StageLayout | null = null;
  let frame = 0;
  let lastTime: number | null = null;
  let running = false;
  let shownChapter = restChapter;
  let shownClock = restClock;

  function measure(): StageLayout {
    // The light's resting centre comes from the stylesheet; the offsets it
    // receives are relative to it. offsetLeft/Top ignore the transform.
    layout = {
      rect: stage.getBoundingClientRect(),
      restX: halo ? halo.offsetLeft + halo.offsetWidth / 2 : 0,
      restY: halo ? halo.offsetTop + halo.offsetHeight / 2 : 0,
    };
    return layout;
  }

  function settled(): boolean {
    return KEYS.every((key) => eased[key] === target[key]);
  }

  function publish(): void {
    for (const [name, value] of VARIABLES) stage.style.setProperty(name, value(eased));
    const progress = progressOf(eased.x);
    const chapter = String(chapterAt(progress));
    if (chapter !== shownChapter) {
      stage.setAttribute("data-chapter", chapter);
      shownChapter = chapter;
    }
    const time = clockAt(progress);
    if (clock && time !== shownClock) {
      clock.textContent = time;
      shownClock = time;
    }
  }

  function tick(time: number): void {
    frame = 0;
    const elapsed = lastTime === null ? FIRST_FRAME_MS : Math.min(Math.max(time - lastTime, 0), MAX_FRAME_MS);
    lastTime = time;
    for (const key of KEYS) eased[key] = approach(eased[key], target[key], elapsed, SETTLE[key]);
    publish();
    if (settled()) lastTime = null;
    else frame = window.requestAnimationFrame(tick);
  }

  function schedule(): void {
    if (!frame && !settled()) frame = window.requestAnimationFrame(tick);
  }

  function aim(clientX: number, clientY: number): void {
    const { rect, restX, restY } = layout ?? measure();
    target.x = pointerOffset(clientX, rect.left, rect.width);
    target.y = pointerOffset(clientY, rect.top, rect.height);
    target.cx = clientX - rect.left - restX;
    target.cy = clientY - rect.top - restY;
    schedule();
  }

  function rest(): void {
    centre(target);
    schedule();
  }

  function start(): void {
    running = true;
    layout = null;
    stage.setAttribute("data-scene", "on");
  }

  function stop(): void {
    running = false;
    if (frame) window.cancelAnimationFrame(frame);
    frame = 0;
    lastTime = null;
    centre(eased);
    centre(target);
    for (const [name] of VARIABLES) stage.style.removeProperty(name);
    if (restChapter === null) stage.removeAttribute("data-chapter");
    else stage.setAttribute("data-chapter", restChapter);
    shownChapter = restChapter;
    if (clock) clock.textContent = restClock;
    shownClock = restClock;
    stage.removeAttribute("data-scene");
  }

  function onPointerMove(event: PointerEvent): void {
    if (running && event.pointerType !== "touch") aim(event.clientX, event.clientY);
  }

  function onLeave(): void {
    if (running) rest();
  }

  function onLayoutChange(): void {
    layout = null;
  }

  function onMotionChange(): void {
    if (motion?.matches) {
      if (running) stop();
    } else if (!running) {
      start();
    }
  }

  const passive: AddEventListenerOptions = { passive: true };
  window.addEventListener("pointermove", onPointerMove, passive);
  window.addEventListener("blur", onLeave);
  window.addEventListener("resize", onLayoutChange, passive);
  window.addEventListener("scroll", onLayoutChange, passive);
  doc.documentElement.addEventListener("pointerleave", onLeave);
  motion?.addEventListener("change", onMotionChange);
  if (motion && !motion.matches) start();

  return {
    destroy(): void {
      window.removeEventListener("pointermove", onPointerMove, passive);
      window.removeEventListener("blur", onLeave);
      window.removeEventListener("resize", onLayoutChange, passive);
      window.removeEventListener("scroll", onLayoutChange, passive);
      doc.documentElement.removeEventListener("pointerleave", onLeave);
      motion?.removeEventListener("change", onMotionChange);
      stop();
    },
  };
}

/** Runs the pointer scene on `stage` while the calling component is mounted. */
export function usePointerScene(stage: Readonly<Ref<HTMLElement | null>>): void {
  let scene: PointerScene | null = null;
  onMounted(() => {
    if (stage.value) scene = createPointerScene(stage.value);
  });
  onBeforeUnmount(() => {
    scene?.destroy();
    scene = null;
  });
}
