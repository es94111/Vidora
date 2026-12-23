/**
 * AI 校正報告的狀態：這支影片校正了什麼、還有哪些地方等人確認。
 *
 * 字幕本身仍由 captions store 擁有。這裡只負責讀報告、送出決定，並把伺服器
 * 回傳的新字幕交回 captions，所以播放器、逐字稿與報告永遠看同一份內容。
 * 報告會跟著字幕版本走：字幕在別處改過，下一次同步就會重新讀取。
 */
import { computed, ref, shallowRef, type ShallowRef } from "vue";
import { defineStore } from "pinia";
import { createWorkspaceClient, type WorkspaceProofreadingApi, type WorkspaceTransferClient } from "../api/clients/workspace";
import { isApiError, isCancelled } from "../api/errors";
import type { LexiconEntryInfo } from "../api/types";
import type {
  ProofreadingDecisionInfo,
  ProofreadingDecisionInput,
  ProofreadingItemInfo,
  ProofreadingStateInfo,
} from "../api/proofreading";
import { failureMessage, failureStatus } from "../features/captions/conflict";
import { useCaptionsStore } from "./captions";
import { useLibraryStore } from "./library";

type ProofreadingClient = WorkspaceProofreadingApi
  & Pick<WorkspaceTransferClient, "getCorrectionLexicon" | "saveCorrectionLexicon">;

/** 復原一次決定所需的資料：這次改到的每一段原本是什麼、改成什麼，以及詞庫的變化。 */
interface UndoRecord {
  itemId: string;
  kind: ProofreadingItemInfo["kind"];
  action: ProofreadingDecisionInput["action"];
  quote: string;
  texts: Map<string, { before: string; after: string }>;
  /** 記住寫法時新增的規則，以及被蓋掉的舊規則。 */
  rules: Promise<{ added: LexiconEntryInfo[]; lost: LexiconEntryInfo[] }> | null;
}

export const PROOFREADING_STALE_MESSAGE = "字幕剛剛在別處更新，已載入最新內容，請再確認一次。";

export const useProofreadingStore = defineStore("proofreading", () => {
  let client: ProofreadingClient | null = null;
  const videoId = ref("");
  const state: ShallowRef<ProofreadingStateInfo | null> = shallowRef(null);
  const loading = ref(false);
  const loadError = ref("");
  const savingId = ref("");
  const undoRecord: ShallowRef<UndoRecord | null> = shallowRef(null);
  /** 從首頁按「確認」的影片：等影片與報告都到了，逐字稿分頁就直接開始確認。 */
  const reviewRequest = ref("");
  let generation = 0;

  function api(): ProofreadingClient {
    return (client ??= createWorkspaceClient());
  }

  function setClient(next: ProofreadingClient | null): void {
    client = next;
  }

  function requestReview(forVideoId: string): void {
    reviewRequest.value = forVideoId;
  }

  const report = computed(() => state.value?.report ?? null);
  const items = computed(() => state.value?.items ?? []);
  const open = computed(() => state.value?.open ?? 0);
  /** 等人確認的項目：人名在前，再依時間。 */
  const waiting = computed(() => items.value.filter((item) => item.status === "open" && item.kind !== "change"));
  /** 沒有其他證據的小疑問：不主動問，想看的人從報告進去。 */
  const minor = computed(() => items.value.filter((item) => item.status === "minor"));
  const changes = computed(() => items.value.filter((item) => item.kind === "change"));
  const canUndo = computed(() => undoRecord.value !== null && savingId.value === "");

  /** 逐字稿每一段上的校對記號；同一段若有疑點，先顯示疑點。 */
  const marks = computed(() => {
    const bySegment = new Map<string, ProofreadingItemInfo>();
    for (const item of items.value) {
      const doubtful = item.kind !== "change" && item.status === "open";
      const repaired = item.kind === "change" && item.status === "applied";
      if (!doubtful && !repaired) continue;
      for (const id of item.segmentIds) {
        const present = bySegment.get(id);
        if (!present || (doubtful && present.kind === "change")) bySegment.set(id, item);
      }
    }
    return bySegment;
  });

  function isCurrent(token: number, forVideoId: string): boolean {
    return token === generation && videoId.value === forVideoId;
  }

  async function load(): Promise<void> {
    const captions = useCaptionsStore();
    const forVideoId = captions.videoId;
    const token = ++generation;
    if (videoId.value !== forVideoId) {
      videoId.value = forVideoId;
      state.value = null;
      undoRecord.value = null;
      savingId.value = "";
    }
    loadError.value = "";
    if (!forVideoId || captions.segments.length === 0) {
      state.value = null;
      loading.value = false;
      return;
    }
    loading.value = true;
    try {
      const next = await api().getProofreading(forVideoId);
      if (!isCurrent(token, forVideoId)) return;
      state.value = next;
      useLibraryStore().setProofreadingOpen(forVideoId, next.open);
    } catch (cause) {
      if (!isCurrent(token, forVideoId) || isCancelled(cause)) return;
      loadError.value = failureMessage(cause);
    } finally {
      if (isCurrent(token, forVideoId)) loading.value = false;
    }
  }

  /** 影片或字幕版本變了才重新讀取；自己剛送出的決定已帶回新狀態。 */
  async function sync(): Promise<void> {
    const captions = useCaptionsStore();
    if (videoId.value === captions.videoId && state.value?.revision === captions.baseRevision) return;
    if (savingId.value) return;
    await load();
  }

  function take(result: ProofreadingDecisionInfo, forVideoId: string): void {
    state.value = result.state;
    if (result.subtitles) useCaptionsStore().applyBatchResult(result.subtitles);
    useLibraryStore().setProofreadingOpen(forVideoId, result.state.open);
  }

  /** 字幕已在別處改過：載入最新內容，讓使用者在正確的文字上再決定一次。 */
  async function recover(cause: unknown): Promise<never> {
    if (failureStatus(cause) === 409 && isApiError(cause) && cause.kind === "http" && cause.envelope.revision !== null) {
      await useCaptionsStore().reloadSubtitles().catch(() => undefined);
      await load();
      throw new Error(PROOFREADING_STALE_MESSAGE, { cause });
    }
    throw cause;
  }

  async function decide(item: ProofreadingItemInfo, input: ProofreadingDecisionInput): Promise<ProofreadingDecisionInfo | null> {
    if (savingId.value) return null;
    const captions = useCaptionsStore();
    const forVideoId = videoId.value;
    const token = generation;
    const texts = new Map(captions.segments.map((segment) => [segment.id, segment.sourceText]));
    savingId.value = item.id;
    try {
      const known = input.remember ? await dictionary().catch(() => null) : null;
      const result = await api().decideProofreading(forVideoId, item.id, {
        ...input,
        baseRevision: captions.baseRevision,
      });
      if (!isCurrent(token, forVideoId)) return null;
      take(result, forVideoId);
      undoRecord.value = {
        itemId: item.id,
        kind: item.kind,
        action: input.action,
        quote: item.quote,
        texts: new Map(captions.segments.flatMap((segment) => {
          const before = texts.get(segment.id);
          return before === undefined || before === segment.sourceText ? [] : [[segment.id, { before, after: segment.sourceText }]];
        })),
        rules: known && result.remembered > 0
          ? dictionary().then((now) => ({ added: without(now, known), lost: without(known, now) }), () => ({ added: [], lost: [] }))
          : null,
      };
      return result;
    } catch (cause) {
      if (!isCurrent(token, forVideoId)) return null;
      return await recover(cause);
    } finally {
      if (videoId.value === forVideoId) savingId.value = "";
    }
  }

  async function dictionary(): Promise<LexiconEntryInfo[]> {
    return (await api().getCorrectionLexicon()).entries;
  }

  function without(rules: readonly LexiconEntryInfo[], others: readonly LexiconEntryInfo[]): LexiconEntryInfo[] {
    return rules.filter((rule) => !others.some((other) => other.source === rule.source && other.target === rule.target));
  }

  /** 詞庫也要復原：拿掉剛記住的寫法，放回被它蓋掉的規則。 */
  async function forget(record: UndoRecord): Promise<void> {
    const change = await record.rules;
    if (!change || change.added.length === 0) return;
    const lexicon = await api().getCorrectionLexicon();
    const kept = without(lexicon.entries, change.added);
    const lost = change.lost.filter((rule) => !kept.some((other) => other.source === rule.source));
    await api().saveCorrectionLexicon({ entries: [...kept, ...lost], revision: lexicon.revision });
  }

  /** 復原上一個決定：文字改回原樣，項目回到待確認。 */
  async function undo(): Promise<void> {
    const record = undoRecord.value;
    if (!record || savingId.value) return;
    const captions = useCaptionsStore();
    const forVideoId = videoId.value;
    const token = generation;
    savingId.value = record.itemId;
    undoRecord.value = null;
    try {
      const send = async (input: ProofreadingDecisionInput): Promise<void> => {
        const result = await api().decideProofreading(forVideoId, record.itemId, {
          ...input,
          baseRevision: captions.baseRevision,
        });
        if (isCurrent(token, forVideoId)) take(result, forVideoId);
      };
      // 這次改到、之後沒有再動過的句子改回原本的文字，其他句子維持現在的樣子。
      const wanted = new Map(captions.segments.map((segment) => {
        const change = record.texts.get(segment.id);
        return [segment.id, change?.after === segment.sourceText ? change.before : segment.sourceText];
      }));
      // 人名改寫會改掉項目本身的寫法，先用同一條路改回來。原本就是新寫法的句子
      // 也會跟著被改，所以每一句都要對過。
      if (record.kind === "name" && record.action === "edit") await send({ action: "edit", text: record.quote });
      const changed = captions.segments.flatMap(({ id, sourceText }) => {
        const text = wanted.get(id) ?? sourceText;
        return text === sourceText ? [] : [{ type: "set_text" as const, id, sourceText: text }];
      });
      for (let start = 0; start < changed.length; start += 200) {
        await captions.putSubtitles(changed.slice(start, start + 200));
      }
      if (record.kind !== "change") await send({ action: "reopen" });
      else if (isCurrent(token, forVideoId)) await load();
      await forget(record);
    } catch (cause) {
      if (isCurrent(token, forVideoId)) await recover(cause);
    } finally {
      if (videoId.value === forVideoId) savingId.value = "";
    }
  }

  return {
    videoId,
    state,
    report,
    items,
    open,
    waiting,
    minor,
    changes,
    marks,
    loading,
    loadError,
    savingId,
    canUndo,
    reviewRequest,
    requestReview,
    setClient,
    load,
    sync,
    decide,
    undo,
  };
});
