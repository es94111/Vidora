/**
 * Shared background-mute bookkeeping for BaseDialog (G19/U04).
 *
 * This must live in its own module: a `<script setup>` top-level `const` is
 * created per component instance, so a WeakMap declared there would give every
 * dialog its own registry and stacked dialogs would record each other's muted
 * state as the "original". One registry per document keeps the reference
 * counts meaningful: a node is restored only when the last interested dialog
 * unmutes it.
 */
export interface MuteRecord {
  interest: number;
  ariaHidden: string | null;
  inert: boolean;
}

const muteRecords = new WeakMap<HTMLElement, MuteRecord>();
const activeDialogs: HTMLElement[] = [];

function updateDialogLayers(): void {
  const topDialog = activeDialogs.at(-1);
  for (const dialog of activeDialogs) {
    dialog.classList.toggle("vidora-dialog-backdrop--top", dialog === topDialog);
  }
}

/** Brings a newly opened dialog above dialogs that were already open. */
export function registerDialogLayer(element: HTMLElement): void {
  const existingIndex = activeDialogs.indexOf(element);
  if (existingIndex >= 0) activeDialogs.splice(existingIndex, 1);
  activeDialogs.push(element);
  updateDialogLayers();
}

/** Removes a closing dialog and restores the next open dialog to the top layer. */
export function unregisterDialogLayer(element: HTMLElement): void {
  const index = activeDialogs.indexOf(element);
  if (index < 0) return;
  activeDialogs.splice(index, 1);
  element.classList.remove("vidora-dialog-backdrop--top");
  updateDialogLayers();
}

/** Mutes one node (or joins an existing mute) and records its original state once. */
export function muteNode(element: HTMLElement): void {
  const existing = muteRecords.get(element);
  if (existing) {
    existing.interest += 1;
    return;
  }
  muteRecords.set(element, {
    interest: 1,
    ariaHidden: element.getAttribute("aria-hidden"),
    inert: element.hasAttribute("inert"),
  });
  element.setAttribute("aria-hidden", "true");
  element.setAttribute("inert", "");
}

/** Releases one interest; the original state returns with the last release. */
export function unmuteNode(element: HTMLElement): void {
  const record = muteRecords.get(element);
  if (!record) return;
  record.interest -= 1;
  if (record.interest > 0) return;
  muteRecords.delete(element);
  // Restore symmetrically: both attributes return to their recorded state.
  if (record.ariaHidden === null) element.removeAttribute("aria-hidden");
  else element.setAttribute("aria-hidden", record.ariaHidden);
  if (record.inert) element.setAttribute("inert", "");
  else element.removeAttribute("inert");
}
