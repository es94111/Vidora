<script setup lang="ts">
/**
 * 校正報告：每一輪改善了多少、改了哪些字、哪裡還不確定。
 *
 * 每輪都有一個可以直接比較的數字：到最後都不必再改、也沒有存疑的句子佔全片多少。
 * 改過的字都附原文，可以當場聽、當場改回去。
 */
import { computed, nextTick, onMounted, ref } from "vue";
import UiIcon from "../../components/UiIcon.vue";
import type { ProofreadingItemInfo } from "../../api/proofreading";
import { useCaptionsStore } from "../../stores/captions";
import { useJobsStore } from "../../stores/jobs";
import { useProofreadingStore } from "../../stores/proofreading";
import { useSessionStore } from "../../stores/session";
import { failureMessage } from "../captions/conflict";
import {
  changeNote,
  decisionNotice,
  percentLabel,
  repairedCount,
  reportEnding,
  reportHeadline,
  reportListening,
  reportMinor,
  reportNames,
  reportTidying,
  roundRows,
} from "./proofreadingText";
import { clockLabel } from "../../core/format";

const props = defineProps<{ focusId: string }>();
const emit = defineEmits<{ close: []; review: [minor: boolean]; correct: [] }>();

const CLIP_MARGIN_MS = 400;

const captions = useCaptionsStore();
const jobs = useJobsStore();
const proofreading = useProofreadingStore();
const session = useSessionStore();

const root = ref<HTMLElement | null>(null);
const heading = ref<HTMLElement | null>(null);
const error = ref("");
const notice = ref("");

const report = computed(() => proofreading.report);
const rounds = computed(() => report.value ? roundRows(report.value) : []);
const headline = computed(() => reportHeadline(repairedCount(proofreading.changes), proofreading.open));
const ending = computed(() => report.value ? reportEnding(report.value) : "");
/** 重聽與標點都是「另外做了什麼」，合成一句。 */
const extras = computed(() => report.value
  ? [reportListening(report.value), reportTidying(report.value)].filter(Boolean).join("；")
  : "");
const names = computed(() => reportNames(proofreading.waiting));
const minor = computed(() => reportMinor(proofreading.minor.length));
/** 只有管理員能加第二個轉錄模型，也只在這次真的重聽過時才提。 */
const suggestSecondModel = computed(() => session.info?.adminRole === true
  && report.value !== null && report.value.clips > 0 && !report.value.independent);
const busy = computed(() => jobs.activeJobs.some((job) => job.videoId === captions.videoId));
const canCorrect = computed(() => session.capabilities?.aiAvailable === true);

function listen(item: ProofreadingItemInfo): void {
  const segment = captions.segmentById.get(item.segmentIds[0] ?? "");
  const clock = segment ? captions.playbackSegment(segment) : item;
  captions.requestClip(Math.max(0, clock.startMs - CLIP_MARGIN_MS), clock.endMs + CLIP_MARGIN_MS);
}

async function toggle(item: ProofreadingItemInfo): Promise<void> {
  error.value = "";
  try {
    const action = item.status === "reverted" ? "accept" : "revert";
    const result = await proofreading.decide(item, { action });
    if (result) notice.value = action === "accept" ? "已重新採用修正" : decisionNotice(action, result);
  } catch (cause) {
    error.value = failureMessage(cause);
  }
}

async function undo(): Promise<void> {
  error.value = "";
  try {
    await proofreading.undo();
    notice.value = "已復原";
  } catch (cause) {
    error.value = failureMessage(cause);
  }
}

onMounted(async () => {
  await nextTick();
  const target = props.focusId
    ? root.value?.querySelector<HTMLElement>(`[data-change-id="${CSS.escape(props.focusId)}"]`)
    : null;
  target?.scrollIntoView?.({ block: "center", behavior: "instant" });
  (target ?? heading.value)?.focus({ preventScroll: true });
});
</script>

<template>
  <section ref="root" class="rp-report" aria-label="校正報告" data-testid="proofreading-report">
    <header class="study-subhead">
      <button class="study-back" type="button" @click="emit('close')"><UiIcon name="arrow-left" />逐字稿</button>
      <span>校正報告</span>
    </header>
    <div v-if="report" class="rp-scroll">
      <div class="rp-summary">
        <h3 ref="heading" tabindex="-1">{{ headline }}</h3>
        <p v-if="ending">{{ ending }}</p>
        <p v-if="extras">{{ extras }}。</p>
        <p v-if="names">{{ names }}</p>
        <p v-if="minor">{{ minor }}</p>
        <p v-if="suggestSecondModel" class="study-note">這次重聽用的是同一個辨識模型。在<a href="/admin#services">管理後台</a>替轉錄服務加上不同模型的備援，兩個模型互相核對，能找出更多聽錯的字。</p>
        <div v-if="proofreading.open || minor" class="rv-actions">
          <button v-if="proofreading.open" class="small-primary" type="button" data-testid="report-review" @click="emit('review', false)">開始確認</button>
          <button v-if="minor" class="outline-button" type="button" data-testid="report-minor" @click="emit('review', true)">看小疑問</button>
        </div>
      </div>

      <table v-if="rounds.length > 1" class="rp-rounds">
        <caption>每一輪的結果</caption>
        <thead>
          <tr><th scope="col">輪次</th><th scope="col">沒有問題的句子</th><th scope="col">修正</th><th scope="col">存疑</th></tr>
        </thead>
        <tbody>
          <tr v-for="row in rounds" :key="row.key">
            <th scope="row">{{ row.label }}</th>
            <td>
              <span class="rp-meter">
                <span class="rp-track" aria-hidden="true"><span class="rp-bar" :style="{ width: `${row.sound}%` }"></span></span>
                <span class="rp-value">{{ percentLabel(row.sound) }}</span>
              </span>
            </td>
            <td>{{ row.fixed ?? "—" }}</td>
            <td>{{ row.doubts ?? "—" }}</td>
          </tr>
        </tbody>
      </table>
      <p v-if="rounds.length > 1" class="study-note">「沒有問題的句子」是用校正結束時的結果回頭算的：到最後都不必再改、也沒有存疑的句子佔全片多少。</p>

      <section class="rp-changes" aria-labelledby="rp-changes-title">
        <h4 id="rp-changes-title">改過的句子<span class="count-pill">{{ proofreading.changes.length }}</span></h4>
        <p v-if="!proofreading.changes.length" class="study-note">這次校正沒有改動任何字。</p>
        <ul v-else>
          <li v-for="item in proofreading.changes" :key="item.id" tabindex="-1" :data-change-id="item.id" :class="{ 'is-focus': item.id === focusId, 'is-reverted': item.status === 'reverted' }">
            <button class="tx-time" type="button" :aria-label="`聽 ${clockLabel(item.startMs)} 這句`" title="聽這句" @click="listen(item)">{{ clockLabel(item.startMs) }}</button>
            <div class="rp-change">
              <p v-if="item.status === 'edited'">{{ item.text }}</p>
              <p v-else><template v-for="(part, at) in item.parts" :key="at"><template v-if="part.changed"><del v-if="part.was">{{ part.was }}</del><ins v-if="part.text">{{ part.text }}</ins></template><template v-else>{{ part.text }}</template></template></p>
              <p class="rp-note">{{ item.status === "reverted" ? "你改回了原文" : item.status === "edited" ? "你後來又改過這一句" : changeNote(item) }}</p>
            </div>
            <button v-if="item.status === 'applied' || item.status === 'reverted'" class="text-button" type="button" :disabled="proofreading.savingId !== ''" @click="toggle(item)">{{ item.status === "reverted" ? "重新採用" : "改回原文" }}</button>
          </li>
        </ul>
      </section>

      <div v-if="canCorrect" class="rp-again">
        <button class="outline-button" type="button" :disabled="busy" :title="busy ? '請等這部影片目前的工作完成' : undefined" @click="emit('correct')">再校正一次</button>
      </div>
    </div>
    <div v-else class="study-empty">
      <h3 ref="heading" tabindex="-1">還沒有校正報告</h3>
      <p>完成 AI 校正後，這裡會列出每一輪改了什麼。</p>
    </div>
    <footer v-if="notice || error" class="rv-footer">
      <p v-if="error" class="study-error" role="alert">{{ error }}</p>
      <p v-else class="rv-notice" role="status">{{ notice }}</p>
      <button v-if="!error && proofreading.canUndo" class="text-button" type="button" @click="undo"><UiIcon name="undo" />復原</button>
    </footer>
  </section>
</template>
