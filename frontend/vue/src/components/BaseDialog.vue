<script setup lang="ts">
/**
 * BaseDialog — modal dialog with a11y semantics (計畫 U04, G19, §5.5).
 *
 * - `role="dialog" aria-modal="true"` with focus moved in on open, a Tab /
 *   Shift+Tab focus cycle inside the dialog, Esc → `request-close`, and focus
 *   restored to the opener on close (U04).
 * - Background content gets `inert` + `aria-hidden` while open ("背景不可誤操作").
 * - Teleport target is configurable via `to` (default `body`): fullscreen
 *   containers pass their own mount point so the dialog stays visible inside
 *   fullscreen (G19).
 * - Fully controlled: the dialog never closes itself. Esc / backdrop / close
 *   button emit `request-close` with a reason and the parent decides — this is
 *   the dirty-guard hook (a draft editor keeps the dialog open and shows its
 *   own confirmation, G10/X12).
 * - Styles are non-scoped controlled classes + theme CSS variables: scoped
 *   attributes do not reach teleported nodes (G17) and no static inline style
 *   is used (§4.7, share pages run style-src 'self').
 */
import { nextTick, onBeforeUnmount, ref, watch, type Ref } from "vue";
import { muteNode, registerDialogLayer, unmuteNode, unregisterDialogLayer } from "./dialogBackgroundMute";

type CloseReason = "esc" | "backdrop" | "button";

const props = withDefaults(defineProps<{
  open: boolean;
  /** Accessible name; also rendered as the default title text. */
  label?: string;
  describedBy?: string;
  /** Optional layout class on the teleported panel. */
  panelClass?: string;
  /** Teleport target selector (G19). */
  to?: string;
  closeOnEsc?: boolean;
}>(), {
  label: "",
  to: "body",
  closeOnEsc: true,
});

const emit = defineEmits<{
  "request-close": [reason: CloseReason];
  "dismiss-pointerdown": [event: PointerEvent];
  opened: [];
  closed: [];
}>();

const rootRef: Ref<HTMLElement | null> = ref(null);
let opener: HTMLElement | null = null;
let layeredRoot: HTMLElement | null = null;
// Nodes this instance muted (per-instance is correct here); the reference
// counts live in the shared dialogBackgroundMute registry so stacked dialogs
// restore the page in any close order (G19/U04).
let mutedNodes: HTMLElement[] = [];

const FOCUSABLE_SELECTOR = [
  "a[href]",
  "button",
  'input:not([type="hidden"])',
  "select",
  "textarea",
  "details > summary:first-of-type",
  "[tabindex]",
].join(", ");

function isTabStop(node: HTMLElement): boolean {
  if (node.matches(":disabled") || node.closest('[hidden], [inert], [aria-hidden="true"]')) return false;
  if (node.hasAttribute("tabindex") && node.tabIndex < 0) return false;

  const closedDetails = "details:not([open])";
  for (let detail = node.closest(closedDetails); detail; detail = detail.parentElement?.closest(closedDetails) ?? null) {
    if (!detail.querySelector(":scope > summary")?.contains(node)) return false;
  }
  return true;
}

function focusableElements(): HTMLElement[] {
  const root = rootRef.value;
  if (!root) return [];
  const hasLayout = root.getClientRects().length > 0;
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter((node) =>
    isTabStop(node) && (!hasLayout || (node.getClientRects().length > 0 && getComputedStyle(node).visibility === "visible")));
}

function requestClose(reason: CloseReason): void {
  // Dirty-guard hook: the parent decides whether close is allowed (G10/X12).
  emit("request-close", reason);
}

function resolveTeleportTarget(): HTMLElement | null {
  if (props.to === "body") return document.body;
  return document.querySelector<HTMLElement>(props.to);
}

/** Silence every branch outside the dialog's teleport chain. */
function muteBackground(): void {
  const target = resolveTeleportTarget();
  const root = rootRef.value;
  if (!target || !root) return;
  // Walk from the teleport target up to body and mute every sibling branch at
  // each level. With a custom `to` the page content sits in sibling branches
  // *inside* body (e.g. next to the fullscreen container's parent), so muting
  // only body's children would leave the whole app interactive (G19/U04).
  let child: HTMLElement = root;
  let parent: HTMLElement | null = target;
  while (parent) {
    for (const sibling of Array.from(parent.children)) {
      if (sibling !== child && sibling instanceof HTMLElement) {
        muteNode(sibling);
        mutedNodes.push(sibling);
      }
    }
    if (parent === document.body) break;
    child = parent;
    parent = parent.parentElement;
  }
}

function unmuteBackground(): void {
  for (const element of mutedNodes) unmuteNode(element);
  mutedNodes = [];
}

function onKeydown(event: KeyboardEvent): void {
  // Page-level shortcuts must not fire while a modal is open (G20 sibling rule).
  event.stopPropagation();
  if (event.key === "Escape" && props.closeOnEsc) {
    event.preventDefault();
    requestClose("esc");
    return;
  }
  if (event.key !== "Tab") return;
  const items = focusableElements();
  if (items.length === 0) {
    event.preventDefault();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement;
  const inside = rootRef.value ? rootRef.value.contains(active) : false;
  if (event.shiftKey) {
    if (!inside || active === first) {
      event.preventDefault();
      last.focus();
    }
  } else if (!inside || active === last) {
    event.preventDefault();
    first.focus();
  }
}

function onBackdropClick(event: MouseEvent): void {
  if (event.target === rootRef.value) requestClose("backdrop");
}

watch(() => props.open, async (open, previousOpen) => {
  if (open) {
    // Remember the opener before focus moves (G19/U04).
    opener = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    await nextTick();
    const root = rootRef.value;
    if (root) {
      layeredRoot = root;
      registerDialogLayer(root);
    }
    muteBackground();
    if (root) {
      const section = root.querySelector<HTMLElement>(".vidora-dialog");
      const preferred = root.querySelector<HTMLElement>("[data-dialog-autofocus]");
      const first = preferred ?? focusableElements()[0] ?? section;
      first?.focus();
    }
    emit("opened");
  } else {
    if (layeredRoot) {
      unregisterDialogLayer(layeredRoot);
      layeredRoot = null;
    }
    unmuteBackground();
    const target = opener;
    opener = null;
    if (target && target.isConnected) target.focus();
    // No `closed` before the dialog ever opened: parents wire focus restore
    // and draft resets to this event (G15).
    if (previousOpen === true) emit("closed");
  }
}, { immediate: true });

onBeforeUnmount(() => {
  // Unmounting while open (v-if teardown, shell switch, error paths) must not
  // leave the page inert/aria-hidden forever (G15).
  if (layeredRoot) {
    unregisterDialogLayer(layeredRoot);
    layeredRoot = null;
  }
  if (!props.open) return;
  unmuteBackground();
  const target = opener;
  opener = null;
  if (target && target.isConnected) target.focus();
});

watch(() => props.to, async () => {
  if (!props.open) return;
  // Re-anchor the inert chain when the fullscreen container changes (G19).
  await nextTick();
  unmuteBackground();
  muteBackground();
});
</script>

<template>
  <Teleport :to="to">
    <div
      v-if="open"
      ref="rootRef"
      class="vidora-dialog-backdrop"
      @pointerdown.self="emit('dismiss-pointerdown', $event)"
      @click="onBackdropClick"
      @keydown="onKeydown"
    >
      <section
        class="vidora-dialog"
        :class="panelClass"
        role="dialog"
        aria-modal="true"
        :aria-label="label || undefined"
        :aria-describedby="describedBy"
        tabindex="-1"
      >
        <header class="vidora-dialog-header">
          <slot name="title">
            <h2 v-if="label" class="vidora-dialog-title">{{ label }}</h2>
          </slot>
          <button
            type="button"
            class="vidora-dialog-close"
            aria-label="關閉對話框"
            @pointerdown="emit('dismiss-pointerdown', $event)"
            @click="requestClose('button')"
          >
            <svg viewBox="0 0 24 24" aria-hidden="true" focusable="false"><path d="M6 6l12 12M18 6 6 18"/></svg>
          </button>
        </header>
        <div class="vidora-dialog-body">
          <slot />
        </div>
        <footer v-if="$slots.footer" class="vidora-dialog-footer">
          <slot name="footer" />
        </footer>
      </section>
    </div>
  </Teleport>
</template>

<style>
/* Controlled global classes + theme tokens (G17/G18): teleported nodes carry
   no scope attribute, so scoped styles would silently not apply. */
.vidora-dialog-backdrop {
  position: fixed;
  inset: 0;
  z-index: 80;
  display: flex;
  align-items: center;
  justify-content: center;
  padding: 1rem;
  background: rgba(5, 8, 9, 0.55);
}

.vidora-dialog-backdrop--top {
  z-index: 81;
}

.vidora-dialog {
  width: min(34rem, 100%);
  max-height: calc(100vh - 2rem);
  max-height: calc(100dvh - 2rem);
  overflow: auto;
  overscroll-behavior: contain;
  background: var(--panel, #f7fafa);
  color: var(--text, #172528);
  border: 1px solid var(--line, #d3dcdf);
  border-radius: 14px;
  box-shadow: var(--shadow-dialog, 0 8px 28px rgba(23, 37, 40, 0.14));
}

.vidora-dialog--wide {
  width: min(52rem, 100%);
}

.vidora-dialog:focus {
  outline: none;
}

/* 標題列固定在上方：內容再長，關閉鈕都在同一個位置。 */
.vidora-dialog-header {
  position: sticky;
  top: 0;
  z-index: 3;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 0.75rem;
  min-height: 56px;
  padding: 0.5rem 0.5rem 0.5rem 1rem;
  border-bottom: 1px solid var(--line, #d3dcdf);
  background: var(--panel, #f7fafa);
}

.vidora-dialog-title {
  margin: 0;
  font-size: 1.0625rem;
  font-weight: 650;
  line-height: 1.4;
}

.vidora-dialog-close {
  display: grid;
  flex: none;
  place-items: center;
  width: 40px;
  height: 40px;
  margin-left: auto;
  padding: 0;
  border: 0;
  border-radius: 8px;
  background: transparent;
  color: var(--text-2, #43565b);
  cursor: pointer;
  transition: background-color 0.15s, color 0.15s;
}

.vidora-dialog-close:hover {
  background: var(--raised, #e7eded);
  color: var(--text, #172528);
}

.vidora-dialog-close svg {
  width: 20px;
  height: 20px;
  fill: none;
  stroke: currentColor;
  stroke-width: 1.75;
  stroke-linecap: round;
}

@media (pointer: coarse) {
  .vidora-dialog-close {
    width: 44px;
    height: 44px;
  }
}

.vidora-dialog-body {
  padding: 1rem;
}

/* 動作列固定在下方：不必捲到底就按得到。 */
.vidora-dialog-footer {
  position: sticky;
  bottom: 0;
  z-index: 3;
  display: flex;
  justify-content: flex-end;
  gap: 0.5rem;
  padding: 0.75rem 1rem;
  border-top: 1px solid var(--line, #d3dcdf);
  background: var(--panel, #f7fafa);
}
</style>
