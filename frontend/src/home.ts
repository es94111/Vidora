// 由 frontend/src/home.ts 編譯產生 static/home.js；請勿手動編輯 static/home.js。
// Keep previously shared private-video links working after the workspace move.
(() => {
  const hash = window.location.hash;
  if (/^#video=[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$/.test(hash)) {
    window.location.replace(`/workspace${hash}`);
  }
})();

// The homepage's paused lesson frame follows a mouse or pen: moving across the
// page scrubs the pretend 18:40 lesson (clock, chapter, caption, the sun) and
// shifts the landscape in depth. The state goes on the stage element
// (--home-px/-py/-cx/-cy/-t, data-chapter, the [data-home-clock] text,
// data-scene="on") and static/home.css only turns it into transforms and
// opacity. Touch, reduced motion and script-less visitors keep the resting
// frame of the markup. Same rules as the Vue page
// (frontend/vue/src/features/home/sceneMath.ts, usePointerScene.ts); both are
// checked against tests/frontend/fixtures/home-scene.json.
(() => {
  if (typeof document === "undefined" || typeof window.matchMedia !== "function") return;
  const stage = document.querySelector<HTMLElement>("[data-home-stage]");
  if (!stage) return;

  const LESSON_SECONDS = 1120;
  const CHAPTER_STARTS = [0, 280, 560, 840];
  const EASE_MS = 100;
  const SETTLE_UNIT = 0.002;
  const SETTLE_PX = 0.5;
  const FIRST_FRAME_MS = 1000 / 60;
  const MAX_FRAME_MS = 100;

  const clamp = (value: number, low: number, high: number): number => Math.min(high, Math.max(low, value));
  // The span's first and last pixel are the two ends: the start and the end of the lesson.
  const pointerOffset = (position: number, start: number, size: number): number =>
    size > 1 ? clamp(((position - start) / (size - 1)) * 2 - 1, -1, 1) : 0;
  const progressOf = (offset: number): number => clamp((offset + 1) / 2, 0, 1);
  const secondAt = (progress: number): number => Math.round(clamp(progress, 0, 1) * LESSON_SECONDS);
  const clockAt = (progress: number): string => {
    const second = secondAt(progress);
    const pad = (value: number): string => String(value).padStart(2, "0");
    return `${pad(Math.floor(second / 60))}:${pad(second % 60)}`;
  };
  const chapterAt = (progress: number): number => {
    const second = secondAt(progress);
    let chapter = 0;
    CHAPTER_STARTS.forEach((start, index) => {
      if (second >= start) chapter = index;
    });
    return chapter;
  };
  const approach = (current: number, goal: number, elapsedMs: number, settle: number): number => {
    const gap = goal - current;
    if (Math.abs(gap) <= settle) return goal;
    return current + gap * (1 - Math.exp(-elapsedMs / EASE_MS));
  };

  // The pointer offset (x, y: -1…1) and the light's offset (cx, cy: px).
  const KEYS = ["x", "y", "cx", "cy"] as const;
  type SceneState = Record<(typeof KEYS)[number], number>;
  const SETTLE: SceneState = { x: SETTLE_UNIT, y: SETTLE_UNIT, cx: SETTLE_PX, cy: SETTLE_PX };
  // What the stage is told every frame; stop() removes the same properties.
  const VARIABLES: ReadonlyArray<readonly [string, (state: SceneState) => string]> = [
    ["--home-px", (state) => state.x.toFixed(4)],
    ["--home-py", (state) => state.y.toFixed(4)],
    ["--home-cx", (state) => `${state.cx.toFixed(1)}px`],
    ["--home-cy", (state) => `${state.cy.toFixed(1)}px`],
    ["--home-t", (state) => progressOf(state.x).toFixed(4)],
  ];
  // Puts a state back on the resting frame: the pointer in the middle, the light at rest.
  const centre = (state: SceneState): void => {
    for (const key of KEYS) state[key] = 0;
  };
  // Where the stage sits on screen, and where inside it the light rests (px from its top-left corner).
  interface StageLayout {
    rect: DOMRect;
    restX: number;
    restY: number;
  }

  const clock = stage.querySelector<HTMLElement>("[data-home-clock]");
  const halo = stage.querySelector<HTMLElement>("[data-home-halo]");
  const restChapter = stage.getAttribute("data-chapter");
  const restClock = clock ? clock.textContent || "" : "";
  const motion = window.matchMedia("(prefers-reduced-motion: reduce)");

  // Where the pointer asks the scene to be, and where the scene is on its way there (what the stage shows).
  const target: SceneState = { x: 0, y: 0, cx: 0, cy: 0 };
  const eased: SceneState = { x: 0, y: 0, cx: 0, cy: 0 };
  // Measured on the first pointer move; forgotten on resize and scroll.
  let layout: StageLayout | null = null;
  let frame = 0;
  let lastTime: number | null = null;
  let running = false;
  let shownChapter = restChapter;
  let shownClock = restClock;

  const measure = (): StageLayout => {
    // The light's resting centre comes from the stylesheet; offsetLeft/Top ignore the transform.
    layout = {
      rect: stage.getBoundingClientRect(),
      restX: halo ? halo.offsetLeft + halo.offsetWidth / 2 : 0,
      restY: halo ? halo.offsetTop + halo.offsetHeight / 2 : 0,
    };
    return layout;
  };
  const settled = (): boolean => KEYS.every((key) => eased[key] === target[key]);

  const publish = (): void => {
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
  };

  const tick = (time: number): void => {
    frame = 0;
    const elapsed = lastTime === null ? FIRST_FRAME_MS : Math.min(Math.max(time - lastTime, 0), MAX_FRAME_MS);
    lastTime = time;
    for (const key of KEYS) eased[key] = approach(eased[key], target[key], elapsed, SETTLE[key]);
    publish();
    if (settled()) lastTime = null;
    else frame = window.requestAnimationFrame(tick);
  };
  const schedule = (): void => {
    if (!frame && !settled()) frame = window.requestAnimationFrame(tick);
  };

  const aim = (clientX: number, clientY: number): void => {
    const { rect, restX, restY } = layout || measure();
    target.x = pointerOffset(clientX, rect.left, rect.width);
    target.y = pointerOffset(clientY, rect.top, rect.height);
    target.cx = clientX - rect.left - restX;
    target.cy = clientY - rect.top - restY;
    schedule();
  };
  const rest = (): void => {
    centre(target);
    schedule();
  };

  const start = (): void => {
    running = true;
    layout = null;
    stage.setAttribute("data-scene", "on");
  };
  const stop = (): void => {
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
  };

  const passive = { passive: true };
  window.addEventListener(
    "pointermove",
    (event: PointerEvent) => {
      if (running && event.pointerType !== "touch") aim(event.clientX, event.clientY);
    },
    passive,
  );
  const leave = (): void => {
    if (running) rest();
  };
  window.addEventListener("blur", leave);
  stage.ownerDocument.documentElement.addEventListener("pointerleave", leave);
  const relayout = (): void => {
    layout = null;
  };
  window.addEventListener("resize", relayout, passive);
  window.addEventListener("scroll", relayout, passive);
  motion.addEventListener("change", () => {
    if (motion.matches) {
      if (running) stop();
    } else if (!running) {
      start();
    }
  });
  if (!motion.matches) start();
})();
