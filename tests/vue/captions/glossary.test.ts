/**
 * GlossaryPanel — E08 (校正詞庫／翻譯術語表：字面規則、未存保護、衝突保留).
 *
 * - Correction rules stay **literal text** — a source like `a.b*` is stored
 *   verbatim and never compiled/converted to a regex (E08).
 * - Case semantics mirror the legacy exactly: the translation lexicon replaces
 *   case-insensitively (keeping the existing wording), the correction lexicon
 *   only on an identical source (app.ts:5089/:5207).
 * - Unsaved changes are protected: closing/discard asks
 *  「轉錄校正詞庫有未儲存的變更，要放棄嗎？」and a declined confirm keeps the
 *   draft (E08 未儲存變更保護).
 */
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { flushPromises, mount } from "@vue/test-utils";
import { createPinia, type Pinia } from "pinia";
import "../../../frontend/src/captions";
import GlossaryPanel from "@/features/captions/GlossaryPanel.vue";
import { setCaptionsApiLoader } from "@/features/captions/captionsApi";
import {
  addCorrectionRule,
  addLexiconEntry,
  CORRECTION_COPY,
  correctionStatus,
  lexiconImportSummary,
  lexiconStatus,
  mergeLexiconEntries,
  parseGlossaryCSV,
  validateLanguageSelection,
} from "@/features/captions/glossary";
import { useCaptionsStore } from "@/stores/captions";
import { fakeClient, type RecordedRequest } from "./helpers";

let pinia: Pinia;
let requests: RecordedRequest[];

async function mountGlossary(overrides: Record<string, unknown> = {}): Promise<{
  wrapper: ReturnType<typeof mount>;
  store: ReturnType<typeof useCaptionsStore>;
}> {
  const fake = fakeClient({ onRequest: (entry) => requests.push(entry) });
  const client = { ...fake.client, ...overrides } as typeof fake.client;
  const store = useCaptionsStore(pinia);
  store.setClient(client);
  const wrapper = mount(GlossaryPanel, {
    attachTo: document.body,
    global: { plugins: [pinia], stubs: { teleport: true } },
  });
  await flushPromises();
  requests = [];
  return { wrapper, store };
}

beforeEach(() => {
  setCaptionsApiLoader(async () => undefined);
  pinia = createPinia();
  requests = [];
  window.localStorage.clear();
});

afterEach(() => {
  setCaptionsApiLoader(null);
  document.body.innerHTML = "";
});

describe("E08 — 字面規則、大小寫語意、排序", () => {
  it("correction rules stay literal (regex metacharacters verbatim) and match case-sensitively", () => {
    const entries: Array<{ source: string; target: string; note?: string }> = [];
    // A source full of regex metacharacters is stored EXACTLY as typed.
    const added = addCorrectionRule(entries, "a.b* (test)?", "A.B* (TEST)?", 200);
    expect(added.kind).toBe("added");
    expect(entries[0].source).toBe("a.b* (test)?");
    expect(entries[0].target).toBe("A.B* (TEST)?");
    // Case matters: only an identical source replaces (app.ts:5207).
    expect(addCorrectionRule(entries, "A.B* (TEST)?", "other", 200).kind).toBe("added");
    expect(entries).toHaveLength(2);
    expect(addCorrectionRule(entries, "a.b* (test)?", "updated", 200).kind).toBe("updated");
    expect(entries.filter((entry) => entry.source === "a.b* (test)?")[0].target).toBe("updated");
  });

  it("translation lexicon replaces case-insensitively and sorts zh-Hant (app.ts:5089/:5100)", () => {
    const entries: Array<{ source: string; target: string; note?: string }> = [];
    addLexiconEntry(entries, "beta", "貝塔", 500);
    addLexiconEntry(entries, "Alpha", "阿法", 500);
    expect(entries.map((entry) => entry.source)).toEqual(["Alpha", "beta"]);
    const outcome = addLexiconEntry(entries, "alpha", "新版", 500);
    expect(outcome.kind).toBe("updated");
    // The existing wording is kept; only the translation changes.
    expect(entries.find((entry) => entry.source === "Alpha")?.target).toBe("新版");
    expect(entries).toHaveLength(2);
  });

  it("limits and status copy mirror the legacy counters", () => {
    expect(addLexiconEntry([], "a", "b", 1)).toBeTruthy();
    const full = [{ source: "a", target: "b" }];
    expect(addLexiconEntry(full, "c", "d", 1)).toEqual({ kind: "error", message: "詞庫已達數量上限" });
    expect(addCorrectionRule([{ source: "a", target: "b" }], "c", "d", 1)).toEqual({ kind: "error", message: "校正詞庫已達數量上限" });
    expect(addCorrectionRule([], "", "x", 200)).toEqual({ kind: "error", message: "請輸入辨識原文與校正後的寫法" });
    expect(lexiconStatus([], 500, 120)).toBe("共 0／500 筆，原文最多 120 個字元。");
    expect(correctionStatus([], 200, 120)).toContain("比對分辨英文大小寫、英數底線需完整符合、長詞優先，且只替換一次不連鎖。");
  });

  it("language selection keeps the legacy validation errors (E08 語言選擇)", () => {
    expect(validateLanguageSelection({ mode: "auto", ids: [] })).toEqual({ mode: "auto", ids: [] });
    expect(validateLanguageSelection({ mode: "fixed", ids: ["en", "zh"] }))
      .toEqual({ error: "指定單一語言時必須選擇一種語言。" });
    expect(validateLanguageSelection({ mode: "candidates", ids: ["en"] }))
      .toEqual({ error: "候選語言至少需要兩種。" });
    expect(validateLanguageSelection({ mode: "candidates", ids: ["en", "zh", "ja"] }, 2))
      .toEqual({ error: "候選語言最多 2 種。" });
    expect(validateLanguageSelection({ mode: "candidates", ids: ["en", "zh"] }))
      .toEqual({ mode: "candidates", ids: ["en", "zh"] });
  });
});

describe("E08 — 未儲存變更保護", () => {
  it("discard asks first; declining keeps the draft exactly", async () => {
    const confirms: boolean[] = [];
    const originalConfirm = window.confirm;
    window.confirm = (): boolean => {
      confirms.push(false);
      return false;
    };
    try {
      const { wrapper, store } = await mountGlossary();
      const inputs = wrapper.get("[data-testid='correction-lexicon-form']").findAll("input");
      await inputs[0].setValue("vid0ra");
      await inputs[1].setValue("Vidora");
      await wrapper.get("[data-testid='correction-lexicon-form'] button.outline-button").trigger("click");
      await flushPromises();
      expect(store.correctionDirty).toBe(true);

      // 放棄未儲存的變更 → confirm declined → the draft survives.
      await wrapper.get("[data-testid='correction-lexicon-form'] button.text-button").trigger("click");
      await flushPromises();
      expect(confirms).toEqual([false]);
      expect(store.correctionDraft.map((entry) => entry.source)).toEqual(["vid0ra"]);
      expect(store.correctionDirty).toBe(true);
    } finally {
      window.confirm = originalConfirm;
    }
  });

  it("confirming the discard reloads the remote version (app.ts:5244-5255)", async () => {
    const originalConfirm = window.confirm;
    window.confirm = () => true;
    try {
      const { wrapper, store } = await mountGlossary();
      const inputs = wrapper.get("[data-testid='correction-lexicon-form']").findAll("input");
      await inputs[0].setValue("vid0ra");
      await inputs[1].setValue("Vidora");
      await wrapper.get("[data-testid='correction-lexicon-form'] button.outline-button").trigger("click");
      await flushPromises();
      await wrapper.get("[data-testid='correction-lexicon-form'] button.text-button").trigger("click");
      await flushPromises();
      expect(store.correctionDraft).toEqual([]);
      expect(store.correctionDirty).toBe(false);
      expect(wrapper.text()).toContain(CORRECTION_COPY.reloaded);
    } finally {
      window.confirm = originalConfirm;
    }
  });
});

describe("CSV 匯入（術語庫）", () => {
  it("parses source/target CSVs: header stays out, an empty target becomes 保留原文", () => {
    const csv = "\uFEFFsource,target,tgt_lng\r\nFund,基金,zh-TW\r\n\"Elon Musk\",\"伊隆·馬斯克\",zh-TW\r\nGPT,,auto\r\n,broken,zh-TW\r\n";
    const result = parseGlossaryCSV(csv);
    expect(result.rows).toEqual([
      { source: "Fund", target: "基金", keepOriginal: false },
      { source: "Elon Musk", target: "伊隆·馬斯克", keepOriginal: false },
      { source: "GPT", target: "GPT", keepOriginal: true },
    ]);
    expect(result.skipped).toBe(1);
  });

  it("merges import-wins updates, first-spelling-wins within the batch, keep-original note", () => {
    const existing = [{ source: "Alpha", target: "阿法", note: "" }];
    const merged = mergeLexiconEntries(existing, [
      { source: "alpha", target: "新版", keepOriginal: false },
      { source: "grade", target: "年級", keepOriginal: false },
      { source: "Grade", target: "成績", keepOriginal: false },
      { source: "GPT", target: "GPT", keepOriginal: true },
    ], 500);
    expect(merged.entries.map((entry) => [entry.source, entry.target])).toEqual([
      ["Alpha", "新版"],
      ["GPT", "GPT"],
      ["grade", "年級"],
    ]);
    expect(merged.entries.find((entry) => entry.source === "GPT")?.note).toBe("保留原文");
    expect({
      added: merged.added,
      updated: merged.updated,
      skipped: merged.skipped,
      keepOriginal: merged.keepOriginal,
    }).toEqual({ added: 2, updated: 1, skipped: 1, keepOriginal: 1 });
    // The input draft is never mutated.
    expect(existing[0].target).toBe("阿法");
    expect(lexiconImportSummary(merged)).toBe("CSV 匯入完成：新增 2 筆、更新 1 筆、保留原文 1 筆、略過 1 筆，記得儲存。");
  });

  it("respects the entry ceiling while importing", () => {
    const merged = mergeLexiconEntries([{ source: "a", target: "A", note: "" }], [
      { source: "b", target: "B", keepOriginal: false },
      { source: "c", target: "C", keepOriginal: false },
    ], 2);
    expect(merged.entries.map((entry) => entry.source)).toEqual(["a", "b"]);
    expect(merged.added).toBe(1);
    expect(merged.skipped).toBe(1);
  });

  it("imports CSVs through the panel and leaves saving to the explicit save flow", async () => {
    const { wrapper, store } = await mountGlossary();
    const input = wrapper.get("[data-testid='lexicon-import-input']").element as HTMLInputElement;
    const file = new File(
      ["source,target,tgt_lng\nFund,基金,zh-TW\nGPT,,auto\n"],
      "金融_glossary.csv",
      { type: "text/csv" },
    );
    Object.defineProperty(input, "files", { value: [file] });
    await wrapper.get("[data-testid='lexicon-import-input']").trigger("change");
    await flushPromises();
    expect(store.lexiconDirty).toBe(true);
    expect(store.lexiconDraft.map((entry) => entry.source)).toEqual(["Fund", "GPT"]);
    expect(store.lexiconDraft.find((entry) => entry.source === "GPT")?.target).toBe("GPT");
    expect(store.lexiconDraft.find((entry) => entry.source === "GPT")?.note).toBe("保留原文");
    // Import only drafts; nothing is sent until 儲存詞庫.
    expect(requests.map((entry) => entry.path)).not.toContain("/api/lexicon");
  });
});

describe("保留原文列的匯入語意", () => {
  it("keeps the account's own spelling instead of prescribing the CSV casing", () => {
    const existing = [{ source: "GPT", target: "GPT", note: "保留原文" }];
    const merged = mergeLexiconEntries(existing, [
      { source: "gpt", target: "gpt", keepOriginal: true },
      { source: "claude", target: "claude", keepOriginal: true },
    ], 500);
    // GPT + gpt,,auto must stay GPT → GPT (保留原文), never GPT → gpt.
    expect(merged.entries.find((entry) => entry.source === "GPT"))
      .toEqual({ source: "GPT", target: "GPT", note: "保留原文" });
    expect(merged.entries.find((entry) => entry.source === "claude"))
      .toEqual({ source: "claude", target: "claude", note: "保留原文" });
  });
});
