/**
 * SharePage access flow — S03/S04/S05 (share.ts:2155-2258, :1089-1122).
 *
 * URL normalization, the password/Google unlock flows and the strict
 * classification of expired/revoked/exhausted/429 outcomes: invalid access
 * stops the polling and never leaks the previous content (S05).
 */
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  createHarness,
  folderFixture,
  httpFailure,
  viewFixture,
} from "./helpers";
import { parseShareBase, readResumeVideoId } from "@/features/sharing/viewer/sharePath";
import { SHARE_VIEWER_COPY } from "@/features/sharing/viewer/viewerCopy";

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

describe("SharePage URL normalization (S03)", () => {
  it("accepts the trailing-slash and bare token page paths like the legacy regex", () => {
    expect(parseShareBase("/s/abc-123/")).toBe("/s/abc-123/");
    expect(parseShareBase("/s/abc-123")).toBe("/s/abc-123/");
    expect(parseShareBase("/s/bad token/")).toBe("");
    expect(parseShareBase("/s/abc/extra")).toBe("");
    expect(parseShareBase("/share/abc/")).toBe("");
  });

  it("reads ?resume= exactly like the history deep link (share.ts:2537)", () => {
    expect(readResumeVideoId("?resume=video-b")).toBe("video-b");
    expect(readResumeVideoId("?resume=")).toBe("");
    expect(readResumeVideoId("")).toBeNull();
  });

  it("stops with the legacy invalid-link copy for a malformed share path", async () => {
    const harness = createHarness({ pathname: "/share/abc/" });
    await harness.state.initialize();
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
    expect(harness.state.errorText.value).toBe(SHARE_VIEWER_COPY.invalidLink);
    expect(harness.state.retryVisible.value).toBe(true);
    expect(harness.calls).toEqual([]);
  });
});

describe("SharePage unlock flow (S04)", () => {
  it("auto-unlocks a password-less, Google-authorized share in one open call", async () => {
    const harness = createHarness();
    await harness.state.initialize();
    const opens = harness.calls.filter((call) => call.action === "open");
    expect(opens).toHaveLength(1);
    expect(opens[0].body).toEqual({});
    expect(harness.state.playbackVisible.value).toBe(true);
    expect(harness.state.unlockVisible.value).toBe(false);
  });

  it("requires the password before open and keeps the typed secret out of storage", async () => {
    const harness = createHarness({
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: true, googleRequired: false, googleAuthorized: false, googleEmail: "",
        }),
        open: (input) => Promise.resolve({
          folderSelected: false,
          folder: null,
          view: viewFixture("video-a"),
          ...(input ? {} : {}),
        }),
      },
    });
    await harness.state.initialize();
    expect(harness.state.unlockVisible.value).toBe(true);
    expect(harness.calls.some((call) => call.action === "open")).toBe(false);

    // No password typed → the legacy validation message, no request.
    await harness.state.submitUnlock();
    expect(harness.state.errorText.value).toBe(SHARE_VIEWER_COPY.passwordRequired);
    expect(harness.calls.some((call) => call.action === "open")).toBe(false);

    harness.state.passwordValue.value = "watch-me";
    await harness.state.submitUnlock();
    const opens = harness.calls.filter((call) => call.action === "open");
    expect(opens).toHaveLength(1);
    expect(opens[0].body).toEqual({ password: "watch-me" });
    // X16 — the password never reaches browser storage.
    const stored = harness.storage && "data" in harness.storage
      ? [...(harness.storage as { data: Map<string, string> }).data.values()].join("")
      : "";
    expect(stored).not.toContain("watch-me");
  });

  it("keeps a wrong-password failure on the unlock form without stopping the page", async () => {
    const harness = createHarness({
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: true, googleRequired: false, googleAuthorized: false, googleEmail: "",
        }),
        open: () => Promise.reject(httpFailure(403, "分享密碼不正確。")),
      },
    });
    await harness.state.initialize();
    harness.state.passwordValue.value = "wrong";
    await harness.state.submitUnlock();
    expect(harness.state.errorText.value).toBe("分享密碼不正確。");
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.notUnlocked);
    expect(harness.state.retryVisible.value).toBe(true);
    expect(harness.state.unlockVisible.value).toBe(true);
  });

  it("routes the Google-gated flow to the share login entry (A06/X07)", async () => {
    const harness = createHarness({
      pathname: "/s/tok-google/",
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: false, googleRequired: true, googleAuthorized: false, googleEmail: "",
        }),
      },
      search: "?google=denied",
    });
    await harness.state.initialize();
    expect(harness.state.unlockVisible.value).toBe(true);
    expect(harness.state.statusText.value).toBe("請完成驗證以觀看影片。");
    expect(harness.state.errorText.value).toBe(SHARE_VIEWER_COPY.googleDeniedNotice);
    expect(harness.state.googleStatusText.value).toBe(SHARE_VIEWER_COPY.googleIdle);
    expect(harness.state.googleButtonLabel.value).toBe(SHARE_VIEWER_COPY.googleLogin);
    // The unlock submit is gated until the allowlisted account is verified.
    expect(harness.state.unlockDisabled.value).toBe(true);

    harness.state.startGoogle();
    expect(harness.navigations).toEqual(["/s/tok-google/login"]);
  });

  it("labels the verified/denied Google identity like the legacy status line", async () => {
    const denied = createHarness({
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: false, googleRequired: true, googleAuthorized: false, googleEmail: "a@b.c",
        }),
      },
    });
    await denied.state.initialize();
    expect(denied.state.googleStatusText.value).toBe("a@b.c：未在獲准名單，請切換帳號");
    expect(denied.state.googleButtonLabel.value).toBe(SHARE_VIEWER_COPY.googleRelogin);

    const allowed = createHarness({
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: false, googleRequired: true, googleAuthorized: true, googleEmail: "a@b.c",
        }),
      },
    });
    await allowed.state.initialize();
    expect(allowed.state.googleStatusText.value).toBe("a@b.c：已獲准觀看");
    expect(allowed.calls.some((call) => call.action === "open")).toBe(true);
  });
});

describe("SharePage invalid-access classification (S05)", () => {
  it("treats a grant-shape violation as authorization loss and stops polling", async () => {
    const harness = createHarness({
      handlers: {
        status: () => Promise.resolve({ active: true }), // no expires_at → invalid
      },
    });
    await harness.state.initialize();
    expect(harness.state.active.value).toBe(true);
    await harness.state.checkStatus();
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
    expect(harness.state.errorText.value).toBe(SHARE_VIEWER_COPY.authorizationLost);
    // Old content is gone and the 15s poller is stopped (S05: no leaks).
    expect(harness.state.playbackVisible.value).toBe(false);
    expect(harness.state.view.value).toBeNull();
    const before = harness.calls.length;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(harness.calls.length).toBe(before);
  });

  it("stops on a definite refusal during polling and clears the previous view", async () => {
    let fail = false;
    const harness = createHarness({
      handlers: {
        status: () => (fail
          ? Promise.reject(httpFailure(410, "這個分享連結已無法使用。"))
          : Promise.resolve({ active: true, expires_at: null })),
      },
    });
    await harness.state.initialize();
    expect(harness.state.view.value).not.toBeNull();
    fail = true;
    await harness.state.checkStatus();
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
    expect(harness.state.errorText.value).toBe("這個分享連結已無法使用。");
    expect(harness.state.view.value).toBeNull();
    expect(harness.state.playbackVisible.value).toBe(false);
  });

  it("stops when the grant expires by clock (share.ts:1043-1047)", async () => {
    const harness = createHarness({
      handlers: {
        open: () => Promise.resolve({
          folderSelected: false,
          folder: null,
          view: viewFixture("video-a", { expiresAt: new Date(2_000_000).toISOString() }),
        }),
      },
      now: () => 1_000_000,
    });
    await harness.state.initialize();
    expect(harness.state.active.value).toBe(true);
    harness.setNow(2_000_001);
    expect(harness.state.ensureActive()).toBe(false);
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.stopped);
    expect(harness.state.errorText.value).toBe(SHARE_VIEWER_COPY.expired);
    expect(harness.state.playbackVisible.value).toBe(false);
  });

  it("shows the 429 outcome on the unlock form and never auto-resends open", async () => {
    let attempts = 0;
    const harness = createHarness({
      handlers: {
        info: () => Promise.resolve({
          passwordRequired: true, googleRequired: false, googleAuthorized: false, googleEmail: "",
        }),
        open: () => {
          attempts += 1;
          return Promise.reject(httpFailure(429, "嘗試次數過多，請稍後再試。"));
        },
      },
    });
    await harness.state.initialize();
    harness.state.passwordValue.value = "watch-me";
    await harness.state.submitUnlock();
    expect(harness.state.errorText.value).toBe("嘗試次數過多，請稍後再試。");
    expect(harness.state.statusText.value).toBe(SHARE_VIEWER_COPY.notUnlocked);
    await vi.advanceTimersByTimeAsync(120_000);
    expect(attempts).toBe(1);
  });
});

describe("SharePage folder deep link (S03/S07)", () => {
  it("opens ?resume= exactly once for a video the listing contains", async () => {
    const selected: string[] = [];
    const harness = createHarness({
      search: "?resume=video-b",
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => {
          selected.push(videoId);
          return Promise.resolve(viewFixture(videoId));
        },
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(0);
    expect(selected).toEqual(["video-b"]);
    // The same resume id must not select again after a folder refresh.
    await harness.state.refreshFolder();
    await vi.advanceTimersByTimeAsync(0);
    expect(selected).toEqual(["video-b"]);
    expect(harness.state.folderMode.value).toBe(true);
    expect(harness.state.playbackVisible.value).toBe(true);
  });

  it("ignores a resume id the listing does not contain", async () => {
    const selected: string[] = [];
    const harness = createHarness({
      search: "?resume=video-zzz",
      handlers: {
        open: () => Promise.resolve({ folderSelected: true, folder: folderFixture(), view: null }),
        view: (videoId) => {
          selected.push(videoId);
          return Promise.resolve(viewFixture(videoId));
        },
      },
    });
    await harness.state.initialize();
    await vi.advanceTimersByTimeAsync(0);
    expect(selected).toEqual([]);
    expect(harness.state.playbackVisible.value).toBe(false);
    expect(harness.state.selectionHintVisible.value).toBe(true);
    expect(harness.state.selectionHintText.value).toBe(SHARE_VIEWER_COPY.selectionHint);
  });
});
