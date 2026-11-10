import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { effectScope, nextTick, ref } from "vue";
import { useAdminAutoRefresh } from "@/features/admin/useAdminAutoRefresh";
import type { AutoRefreshBlockState } from "@/features/admin/refresh";

// M09／X23：自動刷新 tick 依跳過規則決定是否覆蓋；G13：interval 不累積
// （rearm／重複掛載永遠只有一個 poller 迴圈）。

function state(overrides: Partial<AutoRefreshBlockState> = {}): AutoRefreshBlockState {
  return {
    editorOpen: false,
    editorBusy: false,
    confirmOpen: false,
    pendingCount: 0,
    formDirty: false,
    formBusy: false,
    hidden: false,
    loadInFlight: false,
    updatePolling: false,
    backupRunning: false,
    inlineFormsDirty: false,
    focusInFormControl: false,
    ...overrides,
  };
}

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

async function flush(): Promise<void> {
  await vi.advanceTimersByTimeAsync(0);
  await nextTick();
}

describe("auto-refresh loop (M09/X23/G13)", () => {
  it("refreshes on cadence while clean and skips blocked ticks without losing the loop", async () => {
    const refresh = vi.fn(async () => undefined);
    const blocked = ref<AutoRefreshBlockState>(state());
    const seconds = ref(30);
    const scope = effectScope();
    scope.run(() => {
      useAdminAutoRefresh({
        blockState: blocked as never,
        seconds: seconds as never,
        refresh,
      });
    });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(refresh).toHaveBeenCalledTimes(1);

    // A dirty form skips the tick (X23: not just modal checks)…
    blocked.value = state({ formDirty: true });
    await vi.advanceTimersByTimeAsync(60_000);
    expect(refresh).toHaveBeenCalledTimes(1);

    // …and the loop recovers once the input is saved.
    blocked.value = state();
    await vi.advanceTimersByTimeAsync(30_000);
    expect(refresh).toHaveBeenCalledTimes(2);

    // Background tabs skip as well (M09 背景分頁略過).
    blocked.value = state({ hidden: true });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(refresh).toHaveBeenCalledTimes(2);

    scope.stop();
    await vi.advanceTimersByTimeAsync(120_000);
    expect(refresh).toHaveBeenCalledTimes(2); // disposal stops the loop (no leak)
  });

  it("seconds=0 (關閉) never schedules and rearm keeps exactly one loop (G13)", async () => {
    const refresh = vi.fn(async () => undefined);
    const seconds = ref(0);
    const scope = effectScope();
    let auto: ReturnType<typeof useAdminAutoRefresh> | null = null;
    scope.run(() => {
      auto = useAdminAutoRefresh({
        blockState: ref(state()) as never,
        seconds: seconds as never,
        refresh,
      });
    });
    await vi.advanceTimersByTimeAsync(600_000);
    expect(refresh).not.toHaveBeenCalled();

    seconds.value = 15;
    await flush();
    auto?.rearm();
    auto?.rearm(); // repeated re-arm must not stack intervals
    await vi.advanceTimersByTimeAsync(45_000);
    expect(refresh).toHaveBeenCalledTimes(3); // 15s cadence × 45s = 3 ticks, not 9
    scope.stop();
  });

  it("a blocked tick while a load is in flight defers to the next tick", async () => {
    const refresh = vi.fn(async () => undefined);
    const blocked = ref<AutoRefreshBlockState>(state({ loadInFlight: true }));
    const scope = effectScope();
    scope.run(() => {
      useAdminAutoRefresh({
        blockState: blocked as never,
        seconds: ref(15) as never,
        refresh,
      });
    });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(refresh).not.toHaveBeenCalled();
    blocked.value = state();
    await vi.advanceTimersByTimeAsync(15_000);
    expect(refresh).toHaveBeenCalledTimes(1);
    scope.stop();
  });
});
