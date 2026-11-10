/**
 * Toast notification service (計畫 U05).
 *
 * Success / error / retry notices share one polite live region rendered by
 * BaseToast.vue (aria-live is used sparingly: one region, not one per toast).
 * Cancellation never produces a toast — it is not a failure (U05/G22). The
 * default 3s visibility matches the legacy `notify()` (app.ts:923-929).
 */
import { ref, type Ref } from "vue";

export type ToastKind = "success" | "error" | "retry";

export interface ToastItem {
  id: number;
  kind: ToastKind;
  message: string;
}

export interface ToastService {
  toasts: Ref<ToastItem[]>;
  show(kind: ToastKind, message: string, durationMs?: number): number;
  dismiss(id: number): void;
  clear(): void;
  dispose(): void;
}

export interface ToastDeps {
  now?: () => number;
  setTimeoutFn?: (callback: () => void, ms: number) => ReturnType<typeof setTimeout>;
  clearTimeoutFn?: (timer: ReturnType<typeof setTimeout>) => void;
}

export const TOAST_DEFAULT_DURATION_MS = 3000;

export function createToastService(deps: ToastDeps = {}): ToastService {
  const setTimeoutFn = deps.setTimeoutFn ?? ((callback: () => void, ms: number) => setTimeout(callback, ms));
  const clearTimeoutFn = deps.clearTimeoutFn ?? ((timer: ReturnType<typeof setTimeout>) => clearTimeout(timer));
  const toasts = ref<ToastItem[]>([]);
  const timers = new Map<number, ReturnType<typeof setTimeout>>();
  let nextId = 1;

  function dismiss(id: number): void {
    const timer = timers.get(id);
    if (timer !== undefined) {
      clearTimeoutFn(timer);
      timers.delete(id);
    }
    toasts.value = toasts.value.filter((item) => item.id !== id);
  }

  return {
    toasts,
    show(kind: ToastKind, message: string, durationMs: number = TOAST_DEFAULT_DURATION_MS): number {
      const id = nextId++;
      toasts.value = [...toasts.value, { id, kind, message }];
      const timer = setTimeoutFn(() => dismiss(id), durationMs);
      timers.set(id, timer);
      return id;
    },
    dismiss,
    clear(): void {
      for (const timer of timers.values()) clearTimeoutFn(timer);
      timers.clear();
      toasts.value = [];
    },
    dispose(): void {
      for (const timer of timers.values()) clearTimeoutFn(timer);
      timers.clear();
      toasts.value = [];
    },
  };
}

let shared: ToastService | null = null;

export function useToast(): ToastService {
  shared ??= createToastService();
  return shared;
}
