import { describe, expect, it } from "vitest";
import {
  applyLegacyVideoRedirect,
  legacyVideoRedirectTarget,
  type RedirectTarget,
} from "@/features/home/homeRedirect";

// P3-2「保留 #video=<id> 轉址，測試 URL encoding、重新整理與前後頁」——
// home.ts:3-7 的 hash 語意逐項覆蓋。

const ID = "01234567-89ab-cdef-0123-456789abcdef";

function fakeLocation(hash: string): RedirectTarget & { calls: string[] } {
  const calls: string[] = [];
  return {
    hash,
    calls,
    replace(url: string): void {
      calls.push(url);
    },
  };
}

describe("features/home/homeRedirect（home.ts 語意）", () => {
  it("maps a canonical #video=<uuid> hash to the workspace, hash verbatim (home.ts:5)", () => {
    expect(legacyVideoRedirectTarget(`#video=${ID}`)).toBe(`/workspace#video=${ID}`);
    // UUID 經 encodeURIComponent 往返不變：轉址不重新編碼，encoding 不會壞。
    expect(legacyVideoRedirectTarget(`#video=${encodeURIComponent(ID)}`)).toBe(`/workspace#video=${ID}`);
  });

  it("keeps uppercase hex and mixed-case IDs working like the legacy pattern", () => {
    const upper = ID.toUpperCase();
    const mixed = "01234567-89AB-cdef-0123-456789ABCDEF";
    expect(legacyVideoRedirectTarget(`#video=${upper}`)).toBe(`/workspace#video=${upper}`);
    expect(legacyVideoRedirectTarget(`#video=${mixed}`)).toBe(`/workspace#video=${mixed}`);
  });

  it("leaves the home page alone for missing, partial, encoded or extended hashes (無 hash／重新整理)", () => {
    const inert = [
      "",
      "#",
      "#video=",
      "#video=123",
      `#video=${ID}x`,
      `#video=${ID}&t=1`,
      `#video=${ID}#t=1`,
      `#video%3D${ID}`,
      `#video=${ID}%0A`,
      `#video=%01234567-89ab-cdef-0123-456789abcdef`,
      "#Video=" + ID,
      `#video=${ID.replace(/-/g, "")}`,
      "#features",
      "#how-it-works",
    ];
    for (const hash of inert) {
      expect(legacyVideoRedirectTarget(hash)).toBeNull();
    }
  });

  it("redirects once through location.replace so refresh and 前後頁 stay intact", () => {
    const location = fakeLocation(`#video=${ID}`);
    expect(applyLegacyVideoRedirect(location)).toBe(true);
    expect(location.calls).toEqual([`/workspace#video=${ID}`]);
  });

  it("does not navigate when the hash is not a legacy video link", () => {
    const location = fakeLocation("#video=nope");
    expect(applyLegacyVideoRedirect(location)).toBe(false);
    expect(location.calls).toEqual([]);
  });
});
