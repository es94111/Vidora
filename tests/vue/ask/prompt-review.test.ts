import { afterEach, expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import AskPromptReviewEntry from "@/features/ask/AskPromptReviewEntry.vue";
import { useSessionStore } from "@/stores/session";

afterEach(() => vi.unstubAllGlobals());

function setup(supported: boolean) {
  const pinia = createPinia();
  const session = useSessionStore(pinia);
  session.info = {
    authenticated: true, email: "guest@example.test", displayName: null, authEnabled: true, adminRole: false,
    askPromptReviewsAvailable: supported,
  };
  const api = "/api/ask-prompt-reviews";
  let revoked = false;
  const fetch = vi.fn((path: string, init?: RequestInit) => {
    const payload = path === api
      ? { rounds: revoked ? [] : [{ id: "round-1", created_at: "2026-01-01", votes: 0 }] }
      : path === `${api}/round-1`
        ? { id: "round-1", cases: [
          { id: "d01", question: "影片給的公式是什麼？", transcript: "速度等於距離除以時間。",
            a: "$v = d/t$", b: "影片有提到速度。", history: [{ role: "user", content: "先前的問題" }] },
        ] }
        : { case_id: "d01", choice: "a", reason: "有列出公式" };
    return Promise.resolve(new Response(JSON.stringify(payload), {
      status: revoked && init?.method === "PUT" ? 404 : 200,
      headers: { "Content-Type": "application/json" },
    }));
  });
  vi.stubGlobal("fetch", fetch);
  vi.stubGlobal("MathMLElement", class {});
  const view = mount(AskPromptReviewEntry, { global: { plugins: [pinia], stubs: { Teleport: true } } });
  return { view, fetch, api, session, revoke: () => { revoked = true; } };
}

it("shows invites, renders math, saves a vote, and clears revoked review content", async () => {
  const { view, fetch, api, revoke } = setup(true);
  try {
    await flushPromises();
    await view.get("button.session-action").trigger("click");
    await view.get(".review-list button").trigger("click");
    await flushPromises();
    await vi.dynamicImportSettled();
    expect(view.get("h3").text()).toBe("影片給的公式是什麼？");
    expect(view.get("math").text()).toContain("v");
    expect(view.get("details").text()).toContain("先前的問題");
    await view.get("input[value='a']").setValue();
    await view.get("textarea").setValue("有列出公式");
    await view.get("form").trigger("submit");
    await flushPromises();
    expect(fetch).toHaveBeenCalledWith(`${api}/round-1/votes/d01`, expect.objectContaining({
      method: "PUT",
      credentials: "same-origin",
      body: JSON.stringify({ choice: "a", reason: "有列出公式" }),
    }));
    expect(view.get("form [role='status']").text()).toBe("已儲存選擇");

    revoke();
    window.dispatchEvent(new Event("focus"));
    await flushPromises();
    expect(view.text()).toContain("這輪評選目前無法使用。");
    expect(view.text()).not.toContain("影片有提到速度。");
  } finally {
    view.unmount();
  }
});

it("skips the invitation API on a server without review capability", async () => {
  const { view, fetch } = setup(false);
  try {
    await flushPromises();
    expect(fetch).not.toHaveBeenCalled();
    expect(view.find("button").exists()).toBe(false);
  } finally {
    view.unmount();
  }
});
