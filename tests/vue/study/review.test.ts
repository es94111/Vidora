import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import { createPinia, setActivePinia, type Pinia } from "pinia";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { WorkspaceProofreadingApi, WorkspaceTransferClient } from "@/api/clients/workspace";
import type { ProofreadingDecisionInfo, ProofreadingStateInfo } from "@/api/proofreading";
import CorrectionStartDialog from "@/features/study/CorrectionStartDialog.vue";
import ProofreadingReport from "@/features/study/ProofreadingReport.vue";
import ReviewWizard from "@/features/study/ReviewWizard.vue";
import TranscriptPane from "@/features/study/TranscriptPane.vue";
import { useCaptionsStore } from "@/stores/captions";
import { useLibraryStore } from "@/stores/library";
import { PROOFREADING_STALE_MESSAGE, useProofreadingStore } from "@/stores/proofreading";
import { fakeClient, httpFailure } from "../captions/helpers";
import { item, lesson, nameItem, segmentsWith, spelledItem, spelledTexts, guessedItem, guessedTexts, stateOf } from "./fixtures";

type Decide = WorkspaceProofreadingApi["decideProofreading"];

let pinia: Pinia;
let wrapper: VueWrapper | null = null;
let served: ProofreadingStateInfo;
const decide = vi.fn<Decide>();
const saveProofreadingDictionary = vi.fn();
const putSubtitles = vi.fn();
let lexicon: { source: string; target: string }[] = [];

/** 伺服器的回應：決定過的項目離開清單，文字有改就換成新的字幕與版本。 */
function answer(remaining: ProofreadingStateInfo["items"], texts: Record<string, string> = {}, remembered = 0): ProofreadingDecisionInfo {
  const changed = Object.keys(texts).length;
  const revision = changed ? 8 : 7;
  served = stateOf(remaining, revision);
  return {
    state: served, changed, remembered,
    subtitles: changed ? {
      applied: true, segments: segmentsWith(lesson(), texts), translationCues: null, summary: "", revision,
    } : null,
  };
}

beforeEach(() => {
  pinia = createPinia();
  setActivePinia(pinia);
  window.localStorage.clear();
  decide.mockReset();
  saveProofreadingDictionary.mockReset();
  putSubtitles.mockReset();
  lexicon = [];
  served = stateOf([item(), nameItem]);
  const client: WorkspaceTransferClient = {
    ...fakeClient().client,
    getVideo: async () => lesson(),
    getProofreading: async () => served,
    decideProofreading: decide,
    getProofreadingDictionary: async () => ({ entries: lexicon, revision: 3, limit: 200, maxFieldLength: 120 }),
    saveProofreadingDictionary,
    putSubtitles,
  };
  useCaptionsStore().setClient(client);
  useCaptionsStore().attach(lesson());
  useProofreadingStore().setClient(client);
});

afterEach(() => {
  wrapper?.unmount();
  wrapper = null;
  document.body.innerHTML = "";
});

async function openWizard(): Promise<VueWrapper> {
  await useProofreadingStore().load();
  wrapper = mount(ReviewWizard, { props: { startId: "" }, attachTo: document.body, global: { plugins: [pinia] } });
  await flushPromises();
  return wrapper;
}

describe("CorrectionStartDialog", () => {
  it("keeps the reason on screen when the correction cannot start", async () => {
    const reason = "這份字幕有 787 句的時間對不上錄音，無法重聽核對。請先重新轉錄這部影片。";
    const startVideoJob = vi.fn<WorkspaceTransferClient["startVideoJob"]>().mockRejectedValue(httpFailure(409, reason));
    useCaptionsStore().setClient({ ...fakeClient().client, startVideoJob });
    wrapper = mount(CorrectionStartDialog, { props: { open: true }, attachTo: document.body, global: { plugins: [pinia] } });
    const alert = () => document.querySelector("[role=alert]")?.textContent;
    document.querySelector<HTMLButtonElement>("[data-testid=correction-start]")!.click();
    await flushPromises();
    expect(startVideoJob).toHaveBeenCalledWith("video", "ai_correct", { passes: 7 }, "");
    expect(alert()).toBe(reason);
    expect(wrapper.emitted("close")).toBeUndefined();

    await wrapper.setProps({ open: false });
    await wrapper.setProps({ open: true });
    expect(alert()).toBeUndefined();
  });
});

describe("ReviewWizard", () => {
  it("asks one question at a time and moves on after each answer", async () => {
    const page = await openWizard();
    expect(page.get(".rv-count").text()).toBe("第 1 處，共 2 處");
    expect(page.get(".rv-suggestion").text()).toContain("正規化");

    decide.mockResolvedValueOnce(answer([nameItem], { s0: "今天談正規化" }));
    await page.get("[data-testid=review-confirm]").trigger("click");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "d1", { action: "accept", everywhere: false, remember: false, baseRevision: 7 });
    expect(useCaptionsStore().segments[0].sourceText).toBe("今天談正規化");
    expect(page.get(".rv-notice").text()).toBe("已採用建議");
    expect(page.get(".rv-count").text()).toBe("第 2 處，共 2 處");
    expect(page.get(".rv-question").text()).toContain("「李炭」這個名字寫對了嗎？");
    // 換到下一題時焦點跟著走，鍵盤使用者不會停在消失的按鈕上。
    expect(document.activeElement).toBe(page.get(".rv-question").element);
  });

  it("rewrites a name through the whole video and remembers it", async () => {
    served = stateOf([nameItem]);
    const page = await openWizard();
    await page.get("[data-testid=review-edit]").trigger("click");
    await page.get("[data-draft]").setValue("李坦");
    decide.mockResolvedValueOnce(answer([], { s1: "請李坦老師說明", s2: "李坦老師會示範" }, 1));
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "n1", { action: "edit", text: "李坦", everywhere: false, remember: true, baseRevision: 7 });
    expect(page.get(".rv-notice").text()).toBe("已改寫，共改了 2 句，已加入 AI 校正辭典");
    expect(page.text()).toContain("都確認完了");
  });

  it("lets one tap settle a name that was written in several ways", async () => {
    useCaptionsStore().attach(lesson(spelledTexts));
    served = stateOf([spelledItem]);
    const page = await openWizard();
    expect(page.get(".rv-question").text()).toBe("這個名字哪一種寫法才對？");
    expect(page.findAll("[data-spelling]").map((button) => button.text())).toEqual(["REM", "Realm", "RE-M"]);
    // 每一種寫法各有一句可以聽，而且只標名字，不標 remove。
    expect(page.findAll(".rv-places p").map((line) => line.text())).toEqual([spelledTexts[0], spelledTexts[2], spelledTexts[3]]);
    expect(page.findAll(".rv-places .proof-mark").map((mark) => mark.text())).toEqual(["REM", "REM", "Realm", "RE-M"]);
    expect(page.find("[data-testid=review-confirm]").exists()).toBe(false);
    await page.trigger("keydown", { key: "a" });
    expect(decide).not.toHaveBeenCalled();

    const unified = { s0: "Realm reads it first", s2: "then Realm answers and Realm", s3: "so Realm wins" };
    decide.mockResolvedValueOnce({ ...answer([]), changed: 3, subtitles: { applied: true, segments: segmentsWith(lesson(spelledTexts), unified), translationCues: null, summary: "", revision: 8 } });
    await page.trigger("keydown", { key: "2" });
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "n2", { action: "edit", text: "Realm", everywhere: false, remember: false, baseRevision: 7 });
    expect(page.get(".rv-notice").text()).toBe("已改寫，共改了 3 句");
  });

  it("asks once about a word only a model takes for another one", async () => {
    useCaptionsStore().attach(lesson(guessedTexts));
    served = stateOf([guessedItem]);
    const page = await openWizard();
    expect(page.get(".rv-question").text()).toBe("講者說的是哪一個詞？");
    expect(page.text()).toContain(guessedItem.reason);
    expect(page.text()).not.toContain("讀音分不出哪個才對");
    expect(page.findAll("[data-spelling]").map((button) => button.text())).toEqual(["genie", "GenAI"]);
    expect(page.findAll(".rv-places .proof-mark").map((mark) => mark.text())).toEqual(["genie", "Genie"]);
    // 下一位講者說的可能真的是另一個詞，不提供「加入 AI 校正辭典，供日後校正參考」。
    expect(page.find("input[type=checkbox]").exists()).toBe(false);
    await page.get("[data-testid=review-edit]").trigger("click");
    expect(page.find("input[type=checkbox]").exists()).toBe(false);
    expect(page.get("button[type=submit]").text()).toBe("改成這個詞");
  });

  it("says what happened when the usual spelling is the right one", async () => {
    useCaptionsStore().attach(lesson(spelledTexts));
    served = stateOf([spelledItem]);
    const page = await openWizard();
    decide.mockResolvedValueOnce({ ...answer([]), changed: 2 });
    await page.get("[data-spelling=REM]").trigger("click");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "n2", { action: "keep", remember: false, baseRevision: 7 });
    expect(page.get(".rv-notice").text()).toBe("已統一寫法，共改了 2 句");
  });

  it("refuses an empty rewrite and treats an unchanged one as correct", async () => {
    const page = await openWizard();
    await page.get("[data-testid=review-edit]").trigger("click");
    await page.get("[data-draft]").setValue("  ");
    await page.get("form").trigger("submit");
    expect(page.get("[role=alert]").text()).toBe("請輸入正確的文字。");
    expect(decide).not.toHaveBeenCalled();

    await page.get("[data-draft]").setValue("今天談正則化");
    decide.mockResolvedValueOnce(answer([nameItem]));
    await page.get("form").trigger("submit");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "d1", { action: "keep", baseRevision: 7 });
  });

  it("keeps skipped questions and offers to go through them again", async () => {
    const page = await openWizard();
    await page.get("[data-testid=review-skip]").trigger("click");
    await page.get("[data-testid=review-skip]").trigger("click");
    expect(page.text()).toContain("還有 2 處沒有確認");
    await page.findAll("button").find((button) => button.text() === "從頭再看一次")?.trigger("click");
    expect(page.get(".rv-count").text()).toBe("第 1 處，共 2 處");
  });

  it("answers to single keys, but not while typing", async () => {
    const page = await openWizard();
    const clip = vi.fn();
    useCaptionsStore().setClipHandler(clip);
    await page.trigger("keydown", { key: "p" });
    expect(clip).toHaveBeenCalledWith(0, 4_400);

    await page.trigger("keydown", { key: "e" });
    await page.get("[data-draft]").trigger("keydown", { key: "k" });
    expect(decide).not.toHaveBeenCalled();
    await page.get("[data-draft]").trigger("keydown", { key: "Escape" });
    expect(page.find("[data-draft]").exists()).toBe(false);
    expect(page.emitted("close")).toBeUndefined();

    decide.mockResolvedValueOnce(answer([nameItem]));
    await page.trigger("keydown", { key: "k" });
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "d1", { action: "keep", baseRevision: 7 });
  });

  it("shows the newest text when the subtitles changed elsewhere", async () => {
    const page = await openWizard();
    decide.mockRejectedValueOnce(httpFailure(409, "衝突", 9));
    await page.get("[data-testid=review-keep]").trigger("click");
    await flushPromises();
    expect(page.get("[role=alert]").text()).toBe(PROOFREADING_STALE_MESSAGE);
    expect(page.get(".rv-count").text()).toContain("共 2 處");
  });

  it("puts an answered question back with undo", async () => {
    const page = await openWizard();
    decide.mockResolvedValueOnce(answer([nameItem]));
    await page.get("[data-testid=review-keep]").trigger("click");
    await flushPromises();
    decide.mockResolvedValueOnce(answer([item(), nameItem]));
    await page.get("[data-testid=review-undo]").trigger("click");
    await flushPromises();
    expect(decide).toHaveBeenLastCalledWith("video", "d1", { action: "reopen", baseRevision: 7 });
    expect(page.get(".rv-count").text()).toBe("第 1 處，共 2 處");
    expect(page.find("[data-testid=review-undo]").exists()).toBe(false);
  });
});

describe("proofreading store", () => {
  it("forgets a remembered spelling when the rename is undone", async () => {
    const store = useProofreadingStore();
    await store.load();
    // 記住時蓋掉了同一個詞原本的規則，復原要放回去。
    lexicon = [{ source: "李炭", target: "李歎" }, { source: "甲", target: "乙" }];
    decide.mockImplementationOnce(async () => {
      lexicon = [{ source: "李炭", target: "李坦" }, { source: "甲", target: "乙" }];
      return answer([item()], { s1: "請李坦老師說明", s2: "李坦老師會示範" }, 1);
    });
    await store.decide(nameItem, { action: "edit", text: "李坦", remember: true });
    lexicon = [...lexicon, { source: "丙", target: "丁" }];
    decide.mockResolvedValueOnce(answer([item(), nameItem], { s1: "請李炭老師說明", s2: "李炭老師會示範" }));
    decide.mockResolvedValueOnce(answer([item(), nameItem]));
    await store.undo();
    expect(decide.mock.calls.slice(1).map((call) => call[2].action)).toEqual(["edit", "reopen"]);
    expect(decide.mock.calls[1][2].text).toBe("李炭");
    expect(saveProofreadingDictionary).toHaveBeenCalledWith({ revision: 3, entries: [
      { source: "甲", target: "乙" }, { source: "丙", target: "丁" }, { source: "李炭", target: "李歎" },
    ] });
  });

  it("forgets a remembered suggestion when it is undone", async () => {
    const store = useProofreadingStore();
    await store.load();
    decide.mockImplementationOnce(async () => {
      lexicon = [{ source: "正則化", target: "正規化" }];
      return answer([nameItem], { s0: "今天談正規化" }, 1);
    });
    await store.decide(item(), { action: "accept", remember: true });
    putSubtitles.mockResolvedValueOnce(answer([item(), nameItem], { s0: "今天談正則化" }).subtitles);
    decide.mockResolvedValueOnce(answer([item(), nameItem]));
    await store.undo();
    expect(saveProofreadingDictionary).toHaveBeenCalledWith({ entries: [], revision: 3 });
  });

  it("forgets every spelling that was remembered with a name", async () => {
    const store = useProofreadingStore();
    useCaptionsStore().attach(lesson(spelledTexts));
    served = stateOf([spelledItem]);
    await store.load();
    lexicon = [{ source: "realm", target: "領域" }];
    decide.mockImplementationOnce(async () => {
      lexicon = [...lexicon, { source: "Realm", target: "REM" }, { source: "RE-M", target: "REM" }];
      return { ...answer([]), remembered: 2 };
    });
    await store.decide(spelledItem, { action: "keep", remember: true });
    decide.mockResolvedValueOnce(answer([spelledItem]));
    await store.undo();
    expect(decide.mock.calls.map((call) => call[2].action)).toEqual(["keep", "reopen"]);
    expect(saveProofreadingDictionary).toHaveBeenCalledWith({ entries: [{ source: "realm", target: "領域" }], revision: 3 });
  });

  it("brings back every line when a name is undone, also those that were right before", async () => {
    const before = ["REM reads", "Realm answers", "RE-M wins", "Realm again"];
    const chosen = ["Realm reads", "Realm answers", "Realm wins", "Realm again"];
    const page = lesson(before);
    const question = item({ id: "n2", kind: "name", segmentIds: ["s0", "s1", "s2", "s3"], quote: "REM", spellings: ["Realm", "RE-M"], suggestion: "", parts: [] });
    const replied = (texts: readonly string[], revision: number, open: boolean): ProofreadingDecisionInfo => ({
      state: stateOf(open ? [question] : [], revision), changed: 1, remembered: 0,
      subtitles: { applied: true, translationCues: null, summary: "", revision, segments: segmentsWith(page, Object.fromEntries(texts.map((text, at) => [`s${at}`, text]))) },
    });
    const store = useProofreadingStore();
    const captions = useCaptionsStore();
    captions.attach(page);
    served = stateOf([question]);
    await store.load();
    decide.mockResolvedValueOnce(replied(chosen, 8, false));
    await store.decide(question, { action: "edit", text: "Realm" });
    // 之後有人手動改了一句，復原不能把它蓋掉。
    captions.applyBatchResult(replied([chosen[0], chosen[1], "Realm wins again", chosen[3]], 9, false).subtitles!);

    // 伺服器把 Realm 全部換回 REM，本來就是 Realm 的句子也被換掉。
    decide.mockResolvedValueOnce(replied(["REM reads", "REM answers", "REM wins again", "REM again"], 10, false));
    decide.mockResolvedValueOnce(replied(["REM reads", "Realm answers", "Realm wins again", "Realm again"], 11, true));
    putSubtitles.mockResolvedValueOnce(replied(["REM reads", "Realm answers", "Realm wins again", "Realm again"], 11, true).subtitles);
    await store.undo();
    expect(putSubtitles).toHaveBeenCalledWith("video", { baseRevision: 10, operations: [
      { type: "set_text", id: "s1", sourceText: "Realm answers" },
      { type: "set_text", id: "s2", sourceText: "Realm wins again" },
      { type: "set_text", id: "s3", sourceText: "Realm again" },
    ] });
    expect(decide.mock.calls.map((call) => call[2].action)).toEqual(["edit", "edit", "reopen"]);
  });

  it("drops an answer that arrives after another video was opened", async () => {
    const store = useProofreadingStore();
    await store.load();
    let finish: (value: ProofreadingDecisionInfo) => void = () => undefined;
    decide.mockReturnValueOnce(new Promise((resolve) => { finish = resolve; }));
    const pending = store.decide(item(), { action: "keep" });
    const late = answer([], { s0: "舊影片的文字" });
    useCaptionsStore().attach({ ...lesson(["另一部影片"]), id: "other" });
    served = stateOf([]);
    await store.load();
    finish(late);
    expect(await pending).toBeNull();
    expect(useCaptionsStore().segments[0].sourceText).toBe("另一部影片");
    expect(store.videoId).toBe("other");
  });

  it("keeps an open doubt visible above a repair on the same sentence", async () => {
    served = stateOf([item({ id: "c1", kind: "change", status: "applied" }), item()]);
    const store = useProofreadingStore();
    await store.load();
    expect(store.marks.get("s0")?.id).toBe("d1");
  });
});

describe("ProofreadingReport", () => {
  it("lets whoever wants to look go through the minor doubts", async () => {
    const small = item({ id: "m1", status: "minor", quote: "談" });
    served = stateOf([item(), small]);
    wrapper = mount(TranscriptPane, { props: { active: true, stacked: false }, attachTo: document.body, global: { plugins: [pinia], stubs: { teleport: true } } });
    await useProofreadingStore().load();
    await flushPromises();
    expect(useProofreadingStore().open).toBe(1);
    await wrapper.get("[data-testid=open-report]").trigger("click");
    expect(wrapper.text()).toContain("另有 1 處小疑問沒有其他證據");
    await wrapper.get("[data-testid=report-minor]").trigger("click");
    await flushPromises();
    expect(wrapper.get(".rv-count").text()).toBe("第 1 處，共 1 處");
    decide.mockResolvedValueOnce(answer([item(), { ...small, status: "kept" }]));
    await wrapper.get("[data-testid=review-keep]").trigger("click");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "m1", { action: "keep", baseRevision: 7 });
    expect(wrapper.text()).toContain("小疑問都看完了");
    // 從逐字稿再進去，問的是等待確認的項目。
    await wrapper.get(".study-back").trigger("click");
    await wrapper.get("[data-testid=start-review]").trigger("click");
    expect(wrapper.get(".rv-count").text()).toBe("第 1 處，共 1 處");
    expect(wrapper.get(".rv-suggestion").text()).toContain("正規化");
  });

  it("lists every round and lets one repair be taken back", async () => {
    const change = item({ id: "c1", kind: "change", status: "applied", text: "今天談正規化" });
    served = stateOf([change]);
    await useProofreadingStore().load();
    wrapper = mount(ProofreadingReport, { props: { focusId: "" }, attachTo: document.body, global: { plugins: [pinia] } });
    await flushPromises();
    expect(wrapper.findAll(".rp-rounds tbody tr").map((row) => row.findAll("th, td").map((cell) => cell.text())))
      .toEqual([["校正前", "60%", "—", "—"], ["第 1 輪", "95%", "20", "3"], ["第 2 輪", "99%", "0", "2"]]);

    decide.mockResolvedValueOnce(answer([{ ...change, status: "reverted" }]));
    await wrapper.findAll("button").find((button) => button.text() === "改回原文")?.trigger("click");
    await flushPromises();
    expect(decide).toHaveBeenCalledWith("video", "c1", { action: "revert", baseRevision: 7 });
    expect(wrapper.text()).toContain("你改回了原文");
    expect(wrapper.findAll("button").some((button) => button.text() === "重新採用")).toBe(true);
  });
});

describe("TranscriptPane", () => {
  async function openPane(): Promise<VueWrapper> {
    await useProofreadingStore().load();
    wrapper = mount(TranscriptPane, {
      props: { active: true, stacked: false }, attachTo: document.body, global: { plugins: [pinia], stubs: { teleport: true } },
    });
    await flushPromises();
    return wrapper;
  }

  it("follows playback, seeks on a click and is a single tab stop", async () => {
    const page = await openPane();
    const seek = vi.fn();
    useCaptionsStore().setSeekHandler(seek);
    useCaptionsStore().setPlayheadMs(6_000);
    await flushPromises();
    expect(page.get("[aria-current=true]").attributes("data-row-id")).toBe("s1");
    expect(page.findAll(".tx-time").map((button) => button.attributes("tabindex"))).toEqual(["-1", "0", "-1"]);
    await page.get("[data-row-id=s2]").trigger("click");
    expect(seek).toHaveBeenCalledWith(10_000);
  });

  it("stops following when the reader scrolls and returns on request", async () => {
    const page = await openPane();
    useCaptionsStore().setPlayheadMs(6_000);
    await page.get("[data-testid=transcript-scroller]").trigger("wheel");
    await page.get("[data-testid=return-to-current]").trigger("click");
    expect(page.find("[data-testid=return-to-current]").exists()).toBe(false);
  });

  it("goes from a doubtful word to its question and back", async () => {
    const page = await openPane();
    await page.get(".proof-mark.is-doubt").trigger("click");
    expect(page.get(".rv-count").text()).toBe("第 1 處，共 2 處");
    await page.get(".study-back").trigger("click");
    await flushPromises();
    expect(page.find("[data-testid=review-wizard]").exists()).toBe(false);
  });

  it("starts the questions straight away when asked from the home page", async () => {
    useProofreadingStore().requestReview("video");
    const page = await openPane();
    expect(page.find("[data-testid=review-wizard]").exists()).toBe(true);
    expect(useProofreadingStore().reviewRequest).toBe("");
  });

  it("guards an unsaved sentence", async () => {
    const page = await openPane();
    await page.get("[data-row-id=s0]").trigger("pointerover");
    await page.get("[data-row-id=s0] [aria-label=編輯這句]").trigger("click");
    await page.get("[data-row-id=s0] textarea").setValue("改到一半");
    expect(useLibraryStore().guardActive()).toBe(true);
  });
});
