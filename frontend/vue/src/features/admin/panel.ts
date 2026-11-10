/**
 * Shared panel plumbing (W12/W13): payload narrowing, the legacy `runAction`
 * flow (admin.ts:2099-2130) and the AdminClock wrapper over the shared
 * timezone service.
 *
 * `runAction` preserves the legacy behaviour exactly:
 * - the operation key guards duplicate clicks (a second click while pending
 *   is a no-op, M08),
 * - the confirmation happens before the request and can stop it,
 * - a 401/403 gate appearing mid-flight stops every later repaint,
 * - success toasts once ("操作只生效一次") and reloads the section; errors
 *   land in the page notice with the legacy message (incl. `error_id`).
 */
import { useAdminStore } from "../../stores/admin";
import { isApiError } from "../../api/errors";
import { useTimezone } from "../../composables/useTimezone";
import { useToast } from "../../composables/useToast";
import type { AdminActionResult, AdminUpdateStatus } from "./types";
import type { AdminSectionResult } from "./api";
import type { AdminClock } from "./format";
import type { AdminSectionId } from "./sections";
import { useAdminUi, type AdminUiBundle } from "./ui";

export interface RunActionOptions {
  /** Confirmation copy; omit for actions legacy runs without asking. */
  title?: string;
  message?: string;
  label?: string;
  destructive?: boolean;
  call: () => Promise<AdminActionResult>;
  success?: string | ((result: AdminActionResult) => string);
  after?: (result: AdminActionResult) => Promise<void> | void;
  /** Skip the automatic section reload (pollers reload themselves). */
  reload?: boolean;
}

export interface PanelContext {
  store: ReturnType<typeof useAdminStore>;
  ui: AdminUiBundle;
  clock: AdminClock;
  runAction(key: string, options: RunActionOptions): Promise<void>;
  notify(message: string, isError?: boolean): void;
  errorMessage(cause: unknown): string;
  /** In-page navigation via the section hash (admin.html quick links). */
  navigate(section: AdminSectionId): void;
}

export function usePanelContext(): PanelContext {
  const store = useAdminStore();
  const ui = useAdminUi();
  const toast = useToast();
  const time = useTimezone();
  const clock: AdminClock = {
    format: (value) => time.format(value),
    label: () => time.label.value,
  };

  function notify(message: string, isError = false): void {
    toast.show(isError ? "error" : "success", message);
  }

  function errorMessage(cause: unknown): string {
    if (isApiError(cause)) return cause.message;
    return cause instanceof Error && cause.message ? cause.message : "操作失敗（未知錯誤），請重新整理後重試。";
  }

  async function runAction(key: string, options: RunActionOptions): Promise<void> {
    if (!store.authorized || !store.beginAction(key)) return;
    try {
      if (options.title) {
        const accepted = await ui.confirm.confirm(
          options.title,
          options.message ?? "",
          options.label ?? (options.destructive ?? true ? "確認刪除" : "確認執行"),
          options.destructive ?? true,
        );
        if (!accepted) return;
      }
      if (!store.authorized) return;
      const result = await options.call();
      if (!store.authorized) return;
      notify(typeof options.success === "function" ? options.success(result) : options.success || "操作已完成。");
      await options.after?.(result);
      if (store.authorized && options.reload !== false) await store.loadSection();
    } catch (cause) {
      if (store.authorized) store.showNotice(errorMessage(cause), true);
    } finally {
      store.endAction(key);
    }
  }

  return {
    store,
    ui,
    clock,
    runAction,
    notify,
    errorMessage,
    navigate(section: AdminSectionId) {
      window.location.hash = `#${section}`;
    },
  };
}

/** Narrow the store payload to one section variant. */
type AdminSectionDataByKind = {
  [R in AdminSectionResult as R["kind"]]: R["data"];
};

export function payloadOf<K extends keyof AdminSectionDataByKind>(
  result: AdminSectionResult | null,
  kind: K,
): AdminSectionDataByKind[K] | null {
  // Assertion narrowing: `kind === K` with generic K cannot discriminate the
  // union for TS, but the guard makes the narrowed variant exact.
  if (result && result.kind === kind) {
    return result.data as AdminSectionDataByKind[K];
  }
  return null;
}

/** Exposed to AdminShell for the heading's create button + leave guards. */
export interface AdminPanelExpose {
  /** "新增…" button handler (sections with `create` copy). */
  create?: () => void;
  /** Unsaved-input guard consulted before manual refresh / navigation (M09). */
  discardGuard?: () => Promise<boolean>;
}

/** Updates request body binding (admin-updates.ts:164-177). */
export function updateInstallBody(
  status: AdminUpdateStatus,
): { confirm: "UPDATE"; expected_ref?: string; expected_image_id?: string } {
  const bluegreen = status.mode === "bluegreen";
  return bluegreen
    ? {
      confirm: "UPDATE",
      expected_ref: status.latestVersion || "",
      expected_image_id: status.latestImageId || "",
    }
    : { confirm: "UPDATE", expected_image_id: status.latestImageId || "" };
}
