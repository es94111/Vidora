import { safeGet, safeSet, type KeyValueStore } from "../../core/storage";

export const WORKSPACE_SIDEBAR_WIDTH_KEY = "vidora:workspace-sidebar-width";
export const WORKSPACE_SIDEBAR_COLLAPSED_KEY = "vidora:workspace-sidebar-collapsed";
export const WORKSPACE_ASSISTANT_WIDTH_KEY = "vidora:workspace-assistant-width";
export const SIDEBAR_WIDTH_MIN = 260;
export const SIDEBAR_WIDTH_MAX = 560;
export const SIDEBAR_RAIL_WIDTH = 72;
export const ASSISTANT_WIDTH_MIN = 320;
export const ASSISTANT_WIDTH_MAX = 600;

export function clampSidebarWidth(width: number): number {
  return Math.round(Math.min(SIDEBAR_WIDTH_MAX, Math.max(SIDEBAR_WIDTH_MIN, width)));
}

export function readSidebarWidth(storage: KeyValueStore | null | undefined, fallback: number): number {
  const stored = safeGet(storage, WORKSPACE_SIDEBAR_WIDTH_KEY);
  if (stored === null || stored.trim() === "") return clampSidebarWidth(fallback);
  const value = Number(stored);
  return Number.isFinite(value) ? clampSidebarWidth(value) : clampSidebarWidth(fallback);
}

export function writeSidebarWidth(storage: KeyValueStore | null | undefined, width: number): boolean {
  return safeSet(storage, WORKSPACE_SIDEBAR_WIDTH_KEY, String(clampSidebarWidth(width)));
}

export function clampAssistantWidth(width: number): number {
  return Math.round(Math.min(ASSISTANT_WIDTH_MAX, Math.max(ASSISTANT_WIDTH_MIN, width)));
}

export function readAssistantWidth(storage: KeyValueStore | null | undefined, fallback: number): number {
  const stored = safeGet(storage, WORKSPACE_ASSISTANT_WIDTH_KEY);
  if (stored === null || stored.trim() === "") return clampAssistantWidth(fallback);
  const value = Number(stored);
  return Number.isFinite(value) ? clampAssistantWidth(value) : clampAssistantWidth(fallback);
}

export function writeAssistantWidth(storage: KeyValueStore | null | undefined, width: number): boolean {
  return safeSet(storage, WORKSPACE_ASSISTANT_WIDTH_KEY, String(clampAssistantWidth(width)));
}

export function readSidebarCollapsed(storage: KeyValueStore | null | undefined): boolean {
  return safeGet(storage, WORKSPACE_SIDEBAR_COLLAPSED_KEY) === "1";
}

export function writeSidebarCollapsed(storage: KeyValueStore | null | undefined, collapsed: boolean): boolean {
  return safeSet(storage, WORKSPACE_SIDEBAR_COLLAPSED_KEY, collapsed ? "1" : "0");
}
