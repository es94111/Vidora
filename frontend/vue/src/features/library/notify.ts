/**
 * Legacy `notify()` parity for the library UI (app.ts:923-929): one neutral
 * toast for each flow outcome. Store actions throw like their legacy
 * functions; fire-and-forget paths (search debounce, tag filters) park their
 * failure copy in `lastError` and the shell's notifier drains it. Cancelled
 * requests never toast — a cancel is not a failure (U05/G22).
 */
import { watch } from "vue";
import { isCancelled } from "../../api/errors";
import { useToast } from "../../composables/useToast";
import { libraryErrorMessage, useLibraryStore } from "../../stores/library";

export async function runLibraryAction(action: () => Promise<void>): Promise<boolean> {
  const store = useLibraryStore();
  const toast = useToast();
  try {
    await action();
    const notice = store.takeNotice();
    if (notice) toast.show("success", notice);
    return true;
  } catch (cause) {
    if (!isCancelled(cause)) toast.show("error", libraryErrorMessage(cause));
    return false;
  }
}

/** Drain the store's parked one-shot messages into toasts (mounted once). */
export function useLibraryNotifier(): void {
  const store = useLibraryStore();
  const toast = useToast();
  // Store refs are unwrapped on the store instance — watch through a getter.
  watch(() => store.lastError, (message) => {
    if (!message) return;
    store.takeLastError();
    toast.show("error", message);
  });
}
