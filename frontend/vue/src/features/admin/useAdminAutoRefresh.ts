/**
 * Admin auto-refresh loop (M09/X23) — one usePoller owner, so the interval
 * never accumulates across mounts (G13). Each tick consults
 * `isAutoRefreshBlocked`; a blocked tick simply skips, exactly like the
 * legacy setTimeout chain (admin.ts:1249-1268), and the manual 重新整理
 * button stays independent of this loop.
 *
 * The poller is rebuilt whenever the preference changes — one loop, one
 * cadence (關閉 = no loop at all).
 */
import { onScopeDispose, watch, type ComputedRef } from "vue";
import { usePoller, type Poller } from "../../composables/usePoller";
import {
  isAutoRefreshBlocked,
  type AutoRefreshBlockState,
} from "./refresh";

export interface AdminAutoRefreshDeps {
  /** Current skip-rule inputs (store guard flags + tab visibility …). */
  blockState: ComputedRef<AutoRefreshBlockState>;
  /** Interval seconds; 0 = off (legacy 關閉 option). */
  seconds: ComputedRef<number>;
  /** The single refresh entry (store.refresh). */
  refresh: () => Promise<void>;
  onError?: (error: unknown) => void;
}

export interface AdminAutoRefresh {
  /** The live poller (null while the preference is 關閉). */
  current: () => Poller | null;
  /** Re-arm after the interval preference or state changed. */
  rearm(): void;
}

export function useAdminAutoRefresh(deps: AdminAutoRefreshDeps): AdminAutoRefresh {
  let poller: Poller | null = null;

  async function tick(): Promise<void> {
    if (isAutoRefreshBlocked(deps.blockState.value)) return;
    await deps.refresh();
  }

  function rearm(): void {
    poller?.stop();
    poller = null;
    const seconds = deps.seconds.value;
    if (seconds > 0) {
      // Fresh poller per cadence: exactly one interval can ever exist (G13).
      poller = usePoller(tick, {
        intervalMs: seconds * 1000,
        immediate: false,
        onError: deps.onError,
      });
      poller.start();
    }
  }

  watch(
    () => deps.seconds.value,
    () => rearm(),
    { immediate: true },
  );

  onScopeDispose(() => {
    poller?.stop();
    poller = null;
  });

  return {
    current: () => poller,
    rearm,
  };
}
