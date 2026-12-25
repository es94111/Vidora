import { afterEach, describe, expect, it, vi } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import PersonalDictionariesPanel from "@/features/captions/PersonalDictionariesPanel.vue";

function reply(kind: "transcription" | "proofreading", revision: number, entries: Array<{ right: string; wrong: string[] }>) {
  return {
    kind,
    revision,
    count: entries.reduce((total, entry) => total + Math.max(1, entry.wrong.length), 0),
    limit: 2000,
    max_field_length: 120,
    entries,
    text: entries.map((entry) => entry.wrong.length
      ? `${entry.wrong.join(",")} > ${entry.right}`
      : entry.right).join("\n"),
  };
}
function response(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

afterEach(() => vi.unstubAllGlobals());

describe("個人 STT 與 AI 校正辭典", () => {
  it("切換辭典保留尚未加入的輸入，並正確儲存引號與逗號", async () => {
    let saved = "";
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PUT") saved = (JSON.parse(String(init.body)) as { text: string }).text;
      return response(reply(String(input).endsWith("transcription") ? "transcription" : "proofreading", 0, []));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    const field = wrapper.get('[data-testid="dictionary-wrong"]');
    await field.setValue('"A,B",C');
    await wrapper.get('[data-testid="dictionary-tab-proofreading"]').trigger("click");
    await wrapper.get('[data-testid="dictionary-tab-transcription"]').trigger("click");
    await wrapper.get('[data-testid="dictionary-right"]').setValue('D"E');
    await wrapper.get(".pd-add-form").trigger("submit");
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();
    expect(saved).toEqual('"A,B",C > "D""E"');
    wrapper.unmount();
  });

  it("從空狀態新增多種錯誤寫法並以版本號儲存", async () => {
    const requests: Array<{ url: string; init?: RequestInit }> = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      requests.push({ url, init });
      if (init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as { text: string; revision: number };
        expect(body).toEqual({ text: "資量,資涼 > 資料", revision: 4 });
        return response(reply("transcription", 5, [{ right: "資料", wrong: ["資量", "資涼"] }]));
      }
      return response(reply(url.endsWith("transcription") ? "transcription" : "proofreading", 4, []));
    }));

    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    expect(wrapper.text()).toContain("辭典還是空的");
    await wrapper.get('[data-testid="dictionary-wrong"]').setValue("資量,資涼");
    await wrapper.get('[data-testid="dictionary-right"]').setValue("資料");
    await wrapper.get(".pd-add-form").trigger("submit");
    expect(wrapper.text()).toContain("資量");
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();

    expect(requests.map((item) => [item.url, item.init?.method ?? "GET"])).toEqual([
      ["/api/dictionaries/transcription", "GET"],
      ["/api/dictionaries/proofreading", "GET"],
      ["/api/dictionaries/transcription", "PUT"],
      ["/api/dictionaries/proofreading", "GET"],
    ]);
    expect(wrapper.text()).toContain("已儲存 2 個錯誤寫法");
    wrapper.unmount();
  });

  it("讓 AI 校正辭典可只記正確寫法，並支援刪除與搜尋", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PUT") return response(reply("proofreading", 3, []));
      return response(String(input).endsWith("proofreading")
        ? reply("proofreading", 2, [{ right: "資料", wrong: [] }])
        : reply("transcription", 2, []));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    await wrapper.get('[data-testid="dictionary-tab-proofreading"]').trigger("click");
    expect(wrapper.text()).toContain("保留寫法");
    await wrapper.get('[data-testid="dictionary-search"]').setValue("不相干");
    expect(wrapper.text()).toContain("找不到相符的規則");
    await wrapper.get('[data-testid="dictionary-search"]').setValue("");
    await wrapper.get('[aria-label="刪除 資料"]').trigger("click");
    expect(wrapper.text()).toContain("有尚未儲存的修改");
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("已同步到你的帳號");
    wrapper.unmount();
  });

  it("搜尋後可選取目前顯示的多筆規則並批次刪除", async () => {
    const initial = [
      { right: "資料", wrong: ["資量"] },
      { right: "伺服器", wrong: ["伺佛器"] },
      { right: "資料庫", wrong: ["數據庫"] },
    ];
    let savedText = "";
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PUT") {
        savedText = (JSON.parse(String(init.body)) as { text: string }).text;
        return response(reply("transcription", 4, [{ right: "資料庫", wrong: ["數據庫", "資料庫庫"] }]));
      }
      return response(String(input).endsWith("transcription")
        ? reply("transcription", 3, initial)
        : reply("proofreading", 3, []));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    await wrapper.get('[data-testid="dictionary-search"]').setValue("伺服器");
    expect(wrapper.findAll(".pd-entry")).toHaveLength(1);
    await wrapper.get(".pd-batch input").setValue(true);
    expect(wrapper.text()).toContain("刪除選取的 1 筆");
    await wrapper.get(".pd-batch button").trigger("click");
    expect(wrapper.text()).toContain("儲存後才會從辭典移除");
    await wrapper.get('[data-testid="dictionary-search"]').setValue("");
    expect(wrapper.findAll(".pd-entry")).toHaveLength(2);
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();
    expect(savedText).toBe("資量 > 資料\n數據庫 > 資料庫");
    wrapper.unmount();
  });

  it("批量貼上多行以 POST add 儲存，並把 API 的行錯誤顯示出來", async () => {
    const requests: Array<{ url: string; method: string; body?: Record<string, unknown> }> = [];
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? "GET";
      const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
      requests.push({ url, method, body });
      if (method === "POST") {
        if (String(body?.add).includes("缺少箭頭")) {
          return response({ error: "第 2 行：少了 >。", field: "add", problems: [{ line: 2, text: "缺少箭頭", reason: "少了 >。" }] }, 400);
        }
        return response(reply("transcription", 6, [
          { right: "資料", wrong: ["資量", "資涼"] },
          { right: "資料庫", wrong: ["數據庫", "資料庫庫"] },
        ]));
      }
      return response(url.endsWith("transcription")
        ? reply("transcription", 5, [])
        : reply("proofreading", 5, [{ right: "雲端", wrong: ["雲端端"] }]));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    const textarea = wrapper.get('[data-testid="dictionary-batch-input"]');
    await textarea.setValue("資量,資涼 > 資料\n缺少箭頭");
    await wrapper.get('[data-testid="dictionary-batch-add"]').trigger("click");
    await flushPromises();
    expect(wrapper.get(".pd-line-problems").text()).toContain("第 2 行");
    expect(wrapper.get('[data-testid="dictionary-batch-input"]').element).toHaveProperty("value", "資量,資涼 > 資料\n缺少箭頭");

    await wrapper.get('[data-testid="dictionary-batch-input"]').setValue("資量,資涼 > 資料\n數據庫,資料庫庫 > 資料庫");
    await wrapper.get('[data-testid="dictionary-batch-add"]').trigger("click");
    await flushPromises();
    expect(requests.find((request) => request.method === "POST")?.body).toEqual({ add: "資量,資涼 > 資料\n缺少箭頭", revision: 5 });
    expect(wrapper.text()).toContain("另一冊的版本也已同步");
    expect(requests.filter((request) => request.method === "GET")).toHaveLength(3);
    wrapper.unmount();
  });

  it("儲存一冊時保留另一冊未完成的草稿並提醒處理版本", async () => {
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (init?.method === "POST") return response(reply("transcription", 8, [{ right: "正字", wrong: ["錯字"] }]));
      return response(url.endsWith("transcription")
        ? reply("transcription", 7, [])
        : reply("proofreading", 7, [{ right: "雲端", wrong: ["雲端端"] }]));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    await wrapper.get('[data-testid="dictionary-tab-proofreading"]').trigger("click");
    await wrapper.get('[data-testid="dictionary-wrong"]').setValue("資涼");
    await wrapper.get('[data-testid="dictionary-right"]').setValue("資料");
    await wrapper.get(".pd-add-form").trigger("submit");
    await wrapper.get('[data-testid="dictionary-tab-transcription"]').trigger("click");
    await wrapper.get('[data-testid="dictionary-batch-input"]').setValue("錯字 > 正字");
    await wrapper.get('[data-testid="dictionary-batch-add"]').trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("另一冊也有待儲存修改");
    await wrapper.get('[data-testid="dictionary-tab-proofreading"]').trigger("click");
    expect(wrapper.find('[data-testid="dictionary-entry-資料"]').exists()).toBe(true);
    expect(wrapper.text()).toContain("有尚未儲存的修改");
    wrapper.unmount();
  });

  it("遇到版本衝突時讓使用者載入新版本或保留自己的草稿", async () => {
    let putCount = 0;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "PUT") {
        putCount += 1;
        if (putCount === 1) return response({ ...reply("transcription", 9, [{ right: "伺服器版本", wrong: ["伺服器錯字"] }]), error: "辭典已在別的地方更新，請重新載入後再儲存。" }, 409);
        expect(JSON.parse(String(init.body))).toEqual({ text: "我的錯字 > 我的正字", revision: 9 });
        return response(reply("transcription", 10, [{ right: "我的正字", wrong: ["我的錯字"] }]));
      }
      return response(reply(String(input).endsWith("transcription") ? "transcription" : "proofreading", 8, []));
    }));
    const wrapper = mount(PersonalDictionariesPanel);
    await flushPromises();
    await wrapper.get('[data-testid="dictionary-wrong"]').setValue("我的錯字");
    await wrapper.get('[data-testid="dictionary-right"]').setValue("我的正字");
    await wrapper.get(".pd-add-form").trigger("submit");
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-testid="dictionary-remote"]').text()).toContain("伺服器已有較新的版本");
    await wrapper.get(".pd-alert button:nth-of-type(2)").trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="dictionary-save"]').trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("已儲存 1 個錯誤寫法");
    wrapper.unmount();
  });
});
