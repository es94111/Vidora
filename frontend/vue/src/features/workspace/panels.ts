/**
 * Workspace panel registry (W07, 計畫 P5-1「WorkspaceShell」).
 *
 * One descriptor file describes every workspace panel by id, icon/label,
 * component type and load method (`eager` component vs `lazy` loader). This
 * batch registers exactly three: 影片庫（sidebar）、播放器（stage） and the
 * 處理工作 entry placeholder (tool). The next batch (upload / subtitles /
 * AskAI, W08–W09) adds **only its own descriptor module and one registration
 * entry** — no other feature file needs to change: call
 * `registerWorkspacePanel(defineWorkspacePanel({ … }))` from your feature's
 * panel module and import that module once from panelCatalog.ts (or the page
 * entry). The shell renders whatever is registered.
 *
 * Registry state is module-level on purpose: `<script setup>` top-level state
 * is per component instance, so cross-instance panel identity (and the stable
 * `<video>` node behind the stage panel) must never depend on component-scope
 * singletons. Re-registering the same id replaces the descriptor in place
 * (HMR-safe, no duplicate panels — G13) and hands back an unregister function.
 */
import {
  computed,
  shallowRef,
  type Component,
  type ComputedRef,
} from "vue";
import { loadOnDemand } from "../../components/loadOnDemand";
import BaseLoading from "../../components/BaseLoading.vue";

export type WorkspacePanelPlacement = "sidebar" | "stage" | "tool";
export type WorkspacePanelLoadMethod = "eager" | "lazy";

export type WorkspacePanelSource =
  | { load: "eager"; component: Component }
  | { load: "lazy"; component: () => Promise<Component> };

export interface WorkspacePanelDescriptor {
  /** Stable identity — also the DOM/test id. */
  id: string;
  /** Visible label (More-menu item / panel heading). */
  label: string;
  /** Tooltip / dialog title. */
  title: string;
  /** Icon-sprite symbol id (e.g. `i-activity`). */
  icon: string;
  placement: WorkspacePanelPlacement;
  /** Sidebar/stage/tool ordering; ties break on id. */
  order: number;
  /** 寬版對話框，給清單、表格或長文用。 */
  wide?: boolean;
  /** 元件型別 + 載入方式 (計畫 5.4: lazy panels load on first use). */
  source: WorkspacePanelSource;
}

export function defineWorkspacePanel(descriptor: WorkspacePanelDescriptor): WorkspacePanelDescriptor {
  return descriptor;
}

const registry = new Map<string, WorkspacePanelDescriptor>();
/** Bumped on every registration so mounted shells re-read the registry. */
const version = shallowRef(0);
const resolvedCache = new Map<string, Component>();

/** Register (or replace, by id) one panel; returns its unregister function. */
export function registerWorkspacePanel(descriptor: WorkspacePanelDescriptor): () => void {
  registry.set(descriptor.id, descriptor);
  resolvedCache.delete(descriptor.id);
  version.value += 1;
  return () => {
    const current = registry.get(descriptor.id);
    if (current !== descriptor) return;
    registry.delete(descriptor.id);
    resolvedCache.delete(descriptor.id);
    version.value += 1;
  };
}

export function listWorkspacePanels(): WorkspacePanelDescriptor[] {
  return [...registry.values()].sort((a, b) =>
    a.order - b.order || a.id.localeCompare(b.id));
}

export function getWorkspacePanel(id: string): WorkspacePanelDescriptor | null {
  return registry.get(id) ?? null;
}

/** Cached so `<component :is>` never sees a changing component type (X09). */
export function resolveWorkspacePanelComponent(descriptor: WorkspacePanelDescriptor): Component {
  const cached = resolvedCache.get(descriptor.id);
  if (cached) return cached;
  const source = descriptor.source;
  const resolved: Component = source.load === "eager"
    ? source.component
    : loadOnDemand(async () => ({ default: await source.component() }), { loading: BaseLoading });
  resolvedCache.set(descriptor.id, resolved);
  return resolved;
}

/** Reactive view of the registry for shells (tracks registrations at runtime). */
export function useWorkspacePanels(): ComputedRef<WorkspacePanelDescriptor[]> {
  return computed(() => {
    void version.value; // registration is the reactive source (G08)
    return listWorkspacePanels();
  });
}
