<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from "vue";
import AskAnswerBody from "../../../ask/AskAnswerBody.vue";
import {
  findPromptReviewers, promptAdminPath, promptMutation, promptRoundPath, readPromptRound,
  type PromptEvaluation, type PromptRoundDetail, type PromptRoundSummary, type PromptScore,
} from "../../../ask/promptReviewApi";
import { payloadOf, usePanelContext } from "../../panel";

const { store, clock, runAction, errorMessage } = usePanelContext();
const overview = computed(() => payloadOf(store.sectionResult, "ask-prompts"));
const active = computed(() => overview.value?.active);
const selected = ref("");
const detail = ref<PromptRoundDetail | null>(null);
const round = computed(() => detail.value?.round);
const isEvaluationRunning = (summary?: PromptRoundSummary): boolean =>
  summary?.status === "queued" || summary?.status === "running";
const isBusy = computed(() => overview.value?.rounds.some(isEvaluationRunning) ?? false);
const isDevelopmentReady = computed(() => round.value?.phase === "development" && round.value?.status === "ready");
const canValidate = computed(() => !!round.value && active.value?.revision === round.value.baseline_revision &&
  (isDevelopmentReady.value || (round.value.phase === "holdout" && round.value.requests === 0 && ["failed", "cancelled"].includes(round.value.status))));
const canIterate = computed(() => round.value?.baseline_revision === active.value?.revision &&
  !!round.value?.candidate && round.value.development?.at(-1)?.candidate.score != null);
const working = computed(() => store.isPending("ask-prompts"));
const focus = ref("");
const error = ref("");
const loading = ref(false);
let request: AbortController | undefined;
let searchRequest: AbortController | undefined;
let inviteRound: string | undefined;

const search = ref("");
const finding = ref(false);
const matches = ref<{ email: string; display_name: string }[]>([]);
const invitees = ref<string[]>([]);
const rollback = ref<string | undefined>();
const metrics = [
  { key: "grounding", text: "影片依據" },
  { key: "timestamps", text: "時間戳" },
  { key: "follow_up", text: "承接前文" },
  { key: "formula", text: "數學公式" },
] as const;
const phaseNames = { development: "開發評估", holdout: "保留題驗證" };
const statusNames = { queued: "排隊中", running: "進行中", ready: "已完成", failed: "失敗", cancelled: "已停止", closed: "已結束" };

const sections = computed(() => [
  { phase: "development", title: "開發題", pairs: round.value?.development ?? [] },
  { phase: "holdout", title: "保留題", pairs: round.value?.holdout ?? [] },
]);
const caseDetails = computed(() => new Map(detail.value?.cases.map((item) => [item.id, item])));
const voteNames = { baseline: "本輪基準", candidate: "候選回答", tie: "平手" };
const voteCounts = computed(() => {
  const counts = { baseline: 0, candidate: 0, tie: 0 };
  for (const vote of detail.value?.votes ?? []) counts[vote.choice] += 1;
  return counts;
});
const eligibleVersions = computed(() => [
  { id: "", label: "Vidora 內建提示詞" },
  ...(overview.value?.versions.map((version) => ({ id: version.id, label: `版本 ${version.id.slice(0, 8)} · ${version.created_at ? clock.format(version.created_at) : ""}` })) ?? []),
].filter((version) => version.id !== active.value?.id));

const edit = ref<{ id: string; caseId: string; side: "baseline" | "candidate"; score: PromptScore } | null>(null);

function openScore(caseId: string, side: "baseline" | "candidate", evaluation: PromptEvaluation): void {
  const existing = evaluation.override ?? evaluation.score;
  if (round.value && existing) edit.value = { id: round.value.id, caseId, side, score: { ...existing, reason: "" } };
}

function action(path: string, method: "POST" | "PUT", body: object, success: string,
  confirmation?: { title: string; message: string; label: string }): void {
  void runAction("ask-prompts", {
    ...confirmation, destructive: false, success,
    call: () => promptMutation(path, method, body),
    after: (result) => {
      if (typeof result.id === "string") selected.value = result.id;
    },
  });
}

function start(iterate: boolean): void {
  if (!active.value) return;
  action(`${promptAdminPath}/rounds`, "POST", {
    baseline_revision: active.value.revision,
    focus: focus.value,
    ...(iterate && round.value ? { parent_id: round.value.id } : {}),
  }, "已排入開發評估。", {
    title: "開始開發評估？", message: "本輪使用預設聊天模型，最多發出 28 次 AI 請求，計入用量。", label: "開始評估",
  });
}

function validate(): void {
  if (!round.value) return;
  action(`${promptRoundPath(round.value.id)}/validate`, "POST", {}, "已排入保留題驗證。", {
    title: "用保留題驗證候選版本？", message: "此操作結束本輪的使用者評選，並以最多 18 次 AI 請求驗證候選提示詞。", label: "開始驗證",
  });
}

function stop(): void {
  if (!round.value) return;
  const closing = round.value.status === "ready";
  action(`${promptRoundPath(round.value.id)}/cancel`, "POST", {}, closing ? "已結束本輪。" : "已送出停止要求。", {
    title: closing ? "結束本輪開發評估？" : "停止評估？",
    message: closing ? "結束後停止接受評選與保留題驗證。開發結果和已送出的選擇會保留。" : "已完成的結果會保留，已送出的模型請求可能已計費。",
    label: closing ? "結束本輪" : "停止評估",
  });
}

function switchVersion(id: string, kind: "apply" | "rollback"): void {
  if (!active.value) return;
  const applying = kind === "apply";
  rollback.value = undefined;
  action(`${promptAdminPath}/active`, "PUT", {
    expected_revision: active.value.revision, version_id: id, action: kind,
    ...(applying ? { report_revision: round.value?.report_revision } : {}),
  },
    applying ? "已套用正式提示詞。" : "已回滾正式提示詞。", {
      title: applying ? "套用候選提示詞？" : "回滾正式提示詞？",
      message: "切換後，工作區、分享頁和 iPhone 的下一個 Ask AI 問題會使用這個版本。",
      label: applying ? "確認套用" : "確認回滾",
    });
}

async function loadDetail(id: string): Promise<void> {
  request?.abort();
  if (!id) return;
  const current = new AbortController();
  request = current;
  loading.value = !detail.value;
  try {
    const result = await readPromptRound(id, current.signal);
    if (current.signal.aborted || selected.value !== id) return;
    const prior = detail.value?.reviewers.filter((user) => !user.revoked_at).map((user) => user.email);
    const next = result.reviewers.filter((user) => !user.revoked_at).map((user) => user.email);
    if (inviteRound !== id || prior?.join(",") !== next.join(",")) {
      inviteRound = id;
      invitees.value = next;
    }
    detail.value = result;
    error.value = "";
  } catch (cause) {
    if (!current.signal.aborted) error.value = errorMessage(cause);
  } finally {
    if (!current.signal.aborted) loading.value = false;
  }
}

async function findUsers(): Promise<void> {
  searchRequest?.abort();
  const current = new AbortController();
  searchRequest = current;
  finding.value = true;
  try {
    matches.value = await findPromptReviewers(search.value.trim(), current.signal);
  } catch (cause) {
    if (!current.signal.aborted) error.value = errorMessage(cause);
  } finally {
    if (!current.signal.aborted) finding.value = false;
  }
}

function saveReviewers(): void {
  if (!round.value) return;
  action(`${promptRoundPath(round.value.id)}/reviewers`, "PUT", { emails: invitees.value }, "已更新評選邀請。");
}

function saveScore(): void {
  const current = edit.value;
  if (!current?.score.reason.trim()) return;
  edit.value = null;
  action(`${promptRoundPath(current.id)}/review`, "PUT", { case_id: current.caseId, side: current.side, ...current.score }, "已儲存人工判定。");
}

watch(overview, (value) => {
  if (!value) return;
  if (!value.rounds.some((item) => item.id === selected.value)) selected.value = value.rounds[0]?.id ?? "";
  else void loadDetail(selected.value);
}, { immediate: true });

watch(selected, () => {
  request?.abort();
  searchRequest?.abort();
  detail.value = null;
  matches.value = [];
  finding.value = false;
  search.value = "";
  error.value = "";
  edit.value = null;
  void loadDetail(selected.value);
});

const poll = window.setInterval(() => {
  if (!document.hidden && store.loadStatus !== "loading" && !working.value && isBusy.value) void store.refresh();
}, 2500);
onBeforeUnmount(() => {
  window.clearInterval(poll);
  request?.abort();
  searchRequest?.abort();
});
</script>

<template>
  <div v-if="overview && active" class="prompt-panel">
    <section class="panel prompt-box">
      <h2>正式提示詞</h2>
      <p>{{ active.id ? `版本 ${active.id.slice(0, 8)}` : 'Vidora 內建提示詞' }}</p>
      <p v-if="active.guidance" class="prompt-copy">{{ active.guidance }}</p>
      <form v-if="eligibleVersions.length" class="prompt-actions" @submit.prevent="rollback !== undefined && switchVersion(rollback, 'rollback')">
        <label>回滾至 <select v-model="rollback">
          <option :value="undefined" disabled>選擇版本</option>
          <option v-for="version in eligibleVersions" :key="version.id" :value="version.id">{{ version.label }}</option>
        </select></label>
        <button class="button secondary" type="submit" :disabled="rollback === undefined || working || isBusy">回滾</button>
      </form>
    </section>

    <section class="panel prompt-box">
      <h2>開始一輪評估</h2>
      <form @submit.prevent="start(false)">
        <label class="prompt-field">想改善的回答行為（選填）
          <textarea v-model="focus" rows="2" maxlength="500" placeholder="例如：字幕不足時說清楚缺少哪些資訊"></textarea>
        </label>
        <div class="prompt-actions">
          <button type="submit" class="button primary" :disabled="isBusy || working">產生候選版本</button>
          <button v-if="canIterate" type="button" class="button secondary" :disabled="isBusy || working" @click="start(true)">以上一輪開發結果迭代</button>
          <span v-if="isBusy" role="status">已有評估執行中</span>
        </div>
      </form>
    </section>

    <section class="panel prompt-box">
      <h2>評估結果</h2>
      <label v-if="overview.rounds.length" class="prompt-field">評估輪次
        <select v-model="selected">
          <option v-for="item in overview.rounds" :key="item.id" :value="item.id">
            {{ clock.format(item.created_at) }} · {{ phaseNames[item.phase] }} · {{ statusNames[item.status] }}
          </option>
        </select>
      </label>
      <p v-else>尚未建立評估。</p>
      <p v-if="error" role="alert">{{ error }}</p>
      <p v-if="loading" role="status">正在載入評估…</p>
      <template v-if="detail && round">
        <p>{{ phaseNames[round.phase] }} · {{ statusNames[round.status] }} · {{ round.model }} · 已登記 {{ round.requests }}／{{ round.phase === 'development' ? 28 : 18 }} 次模型請求</p>
        <p v-if="round.error" role="status">{{ round.error }}</p>
        <p v-if="round.baseline_revision !== active.revision">本輪使用較早的正式版本作為基準。切換過正式版本後，請重新評估。</p>
        <div v-if="round.candidate" class="prompt-grid">
          <div><h3>本輪基準</h3><p class="prompt-copy">{{ round.baseline_guidance || 'Vidora 內建提示詞' }}</p></div>
          <div><h3>候選補充指引</h3><p>{{ round.candidate_summary }}</p><p class="prompt-copy">{{ round.candidate }}</p></div>
        </div>
        <div class="prompt-actions">
          <button v-if="canValidate" class="button primary" type="button" :disabled="isBusy || working" @click="validate">驗證候選版本</button>
          <button v-if="detail.can_apply" class="button primary" type="button" :disabled="isBusy || working" @click="switchVersion(round.id, 'apply')">套用為正式提示詞</button>
          <button v-if="isEvaluationRunning(round) || isDevelopmentReady" class="button secondary" type="button" :disabled="working || !!round.error" @click="stop">
            {{ isDevelopmentReady ? '結束本輪' : '停止評估' }}
          </button>
        </div>
        <p v-if="round.phase === 'holdout' && round.status === 'ready' && !detail.can_apply && round.baseline_revision === active.revision">
          套用須沿用驗證時的模型設定。候選回答須全部通過格式檢查、各項評分無退步，且至少一題改善影片依據或時間戳。
        </p>
      </template>
    </section>

    <template v-if="detail && round">
      <section v-if="isDevelopmentReady || detail.reviewers.length || detail.votes.length" class="panel prompt-box">
        <h2>使用者評選</h2>
        <template v-if="isDevelopmentReady">
          <p>受邀帳號可在網頁或 iPhone 逐題選擇偏好的回答。結果供管理員審閱。</p>
          <form class="prompt-actions" @submit.prevent="findUsers">
            <label>搜尋啟用的帳號 <input v-model="search" type="search" placeholder="電子郵件或顯示名稱"></label>
            <button class="button secondary" type="submit" :disabled="finding">{{ finding ? '搜尋中…' : '搜尋' }}</button>
          </form>
          <ul v-if="matches.length" class="prompt-list">
            <li v-for="user in matches" :key="user.email">
              <label><input v-model="invitees" type="checkbox" :value="user.email"> {{ user.display_name ? `${user.display_name}（${user.email}）` : user.email }}</label>
            </li>
          </ul>
          <h3>已選帳號（{{ invitees.length }}）</h3>
          <p v-if="!invitees.length">目前未選擇任何帳號。</p>
          <ul v-else class="prompt-list">
            <li v-for="email in invitees" :key="email">
              <button type="button" class="button text" @click="invitees = invitees.filter((item) => item !== email)">移除 {{ email }}</button>
            </li>
          </ul>
          <button type="button" class="button primary" :disabled="working || invitees.length > 100" @click="saveReviewers">儲存參與者名單</button>
        </template>
        <p>{{ detail.votes.length }} 筆選擇已送出</p>
        <template v-if="detail.votes.length">
          <ul class="prompt-actions prompt-tally" aria-label="評選票數">
            <li v-for="(label, choice) in voteNames" :key="choice">{{ label }} {{ voteCounts[choice] }} 票</li>
          </ul>
          <details>
            <summary>查看使用者的選擇與理由</summary>
            <ul class="prompt-list">
              <li v-for="vote in detail.votes" :key="vote.email + vote.case_id">
                <strong>{{ vote.email }} · {{ caseDetails.get(vote.case_id)?.question ?? vote.case_id }}</strong>
                <p class="prompt-copy">{{ voteNames[vote.choice] }}{{ vote.reason ? ` · ${vote.reason}` : '' }}</p>
              </li>
            </ul>
          </details>
        </template>
      </section>

      <section v-for="group in sections.filter((item) => item.pairs.length)" :key="group.phase" class="panel prompt-box">
        <h2>{{ group.title }}（{{ group.pairs.length }} 題）</h2>
        <details v-for="pair in group.pairs" :key="pair.case_id" class="prompt-case">
          <summary>{{ caseDetails.get(pair.case_id)?.question ?? pair.case_id }}</summary>
          <p v-if="caseDetails.get(pair.case_id)?.rubric">{{ caseDetails.get(pair.case_id)?.rubric }}</p>
          <ul v-if="caseDetails.get(pair.case_id)" class="prompt-list">
            <li v-for="cue in caseDetails.get(pair.case_id)?.cues" :key="cue.start_ms">{{ cue.source_text }}</li>
          </ul>
          <div class="prompt-grid">
            <section v-for="side in (['baseline', 'candidate'] as const)" :key="side">
              <h3>{{ voteNames[side] }}</h3>
              <AskAnswerBody :content="pair[side].answer || '目前沒有可顯示的回答。'" :duration-ms="-1" />
              <template v-if="pair[side].score">
                <p>JSON 格式{{ pair[side].format_ok ? '通過' : '未通過' }} · 時間標記{{ pair[side].time_format_ok ? '通過' : '未通過' }}</p>
                <ul class="prompt-list">
                  <li v-for="metric in metrics" :key="metric.key">
                    {{ metric.text }} · {{ (pair[side].override ?? pair[side].score)?.[metric.key] ? '通過' : '未通過' }}
                  </li>
                </ul>
                <p>AI 判定 · {{ pair[side].score?.reason }}</p>
                <p v-if="pair[side].override">人工判定 · {{ pair[side].override?.reason }}</p>
                <button v-if="group.phase === 'holdout' && round.status === 'ready'" type="button" class="button secondary"
                  :disabled="working" @click="openScore(pair.case_id, side, pair[side])">調整評分</button>
              </template>
              <form v-if="group.phase === 'holdout' && edit?.caseId === pair.case_id && edit.side === side" class="prompt-score" @submit.prevent="saveScore">
                <fieldset>
                  <legend>通過的項目</legend>
                  <label v-for="metric in metrics" :key="metric.key"><input v-model="edit.score[metric.key]" type="checkbox"> {{ metric.text }}</label>
                </fieldset>
                <label class="prompt-field">人工判定理由 <textarea v-model="edit.score.reason" rows="2" required maxlength="1000"></textarea></label>
                <div class="prompt-actions">
                  <button type="submit" class="button primary" :disabled="working || !edit.score.reason.trim()">儲存人工判定</button>
                  <button type="button" class="button secondary" @click="edit = null">取消</button>
                </div>
              </form>
            </section>
          </div>
        </details>
      </section>
    </template>
  </div>
</template>

<style scoped>
.prompt-panel { display: grid; gap: 1rem; }
.prompt-box { padding: 1rem; min-width: 0; }
.prompt-box h2 { margin-block: 0 .65rem; }
.prompt-copy { white-space: pre-wrap; overflow-wrap: anywhere; }
.prompt-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(100%, 20rem), 1fr)); gap: .75rem; margin-block: .75rem; }
.prompt-grid > * { min-width: 0; border: 1px solid var(--line, currentColor); border-radius: .65rem; padding: .8rem; overflow-wrap: anywhere; }
.prompt-grid h3 { margin-block: 0 .5rem; }
.prompt-field { display: grid; gap: .4rem; max-width: 48rem; }
.prompt-field textarea, .prompt-field select { width: 100%; font: inherit; }
.prompt-actions { display: flex; align-items: center; flex-wrap: wrap; gap: .65rem; margin-block: .75rem; }
.prompt-actions .button { min-height: 2.75rem; white-space: normal; }
.prompt-list { padding-inline-start: 1.35rem; overflow-wrap: anywhere; }
.prompt-list li + li { margin-top: .25rem; }
.prompt-case { border-top: 1px solid var(--line, currentColor); padding-block: .65rem; }
summary { cursor: pointer; }
.prompt-tally { padding: 0; list-style: none; }
.prompt-tally li { padding: .3rem .55rem; border: 1px solid var(--line, currentColor); border-radius: .4rem; }
.prompt-score fieldset { margin-block: .75rem; }
.prompt-score fieldset label { display: inline-block; margin-inline-end: .8rem; padding-block: .25rem; }
</style>
