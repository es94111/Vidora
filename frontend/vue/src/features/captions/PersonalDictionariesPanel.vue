<script setup lang="ts">
import { computed, onMounted, ref } from "vue";

type DictionaryKind = "transcription" | "proofreading";
interface Entry { right: string; wrong: string[] }
interface DictionaryReply {
  kind: DictionaryKind;
  revision: number;
  count: number;
  limit: number;
  max_field_length: number;
  entries: Entry[];
  text: string;
  error?: string;
  problems?: Array<{ line: number; text: string; reason: string }>;
}

const kinds: ReadonlyArray<{ id: DictionaryKind; title: string; short: string; description: string }> = [
  { id: "transcription", title: "STT 常見轉錄錯誤", short: "STT", description: "轉錄完成後自動把常見錯字換成正確文字。" },
  { id: "proofreading", title: "AI 校正辭典", short: "AI", description: "提醒 AI 哪些寫法應修正，或哪些正確用詞要保留。" },
];

const active = ref<DictionaryKind>("transcription");
const dictionaries = ref<Record<DictionaryKind, DictionaryReply | null>>({ transcription: null, proofreading: null });
const drafts = ref<Record<DictionaryKind, Entry[]>>({ transcription: [], proofreading: [] });
const revisions = ref<Record<DictionaryKind, number>>({ transcription: 0, proofreading: 0 });
const search = ref("");
const selected = ref<string[]>([]);
function emptyForm() {
  return { batch: "", wrong: "", right: "", editing: null as string | null };
}
const forms = ref({ transcription: emptyForm(), proofreading: emptyForm() });
const form = computed(() => forms.value[active.value]);
const lineProblems = ref<Array<{ line: number; text: string; reason: string }>>([]);
const busy = ref(false);
const loading = ref(true);
const error = ref("");
const notice = ref("");
const remote = ref<DictionaryReply | null>(null);

const current = computed(() => dictionaries.value[active.value]);
const entries = computed(() => drafts.value[active.value]);
const currentKind = computed(() => kinds.find((kind) => kind.id === active.value)!);
const dirty = computed(() => current.value !== null && serialize(entries.value) !== current.value.text);
const filtered = computed(() => {
  const query = search.value.trim().toLocaleLowerCase();
  if (!query) return entries.value;
  return entries.value.filter((entry) => `${entry.right}\n${entry.wrong.join("\n")}`.toLocaleLowerCase().includes(query));
});
const used = computed(() => entries.value.reduce((sum, entry) => sum + Math.max(1, entry.wrong.length), 0));

function quote(value: string): string {
  return /[,，、>＞→⇒"“”]/u.test(value) ? `"${value.replace(/["“”]/gu, "$&$&")}"` : value;
}
function serialize(list: readonly Entry[]): string {
  return list.map((entry) => entry.wrong.length
    ? `${entry.wrong.map(quote).join(",")} > ${quote(entry.right)}`
    : quote(entry.right)).join("\n");
}
function copy(reply: DictionaryReply): Entry[] {
  return reply.entries.map((entry) => ({ right: entry.right, wrong: [...entry.wrong] }));
}
async function request(kind: DictionaryKind, method = "GET", body?: Record<string, unknown>): Promise<DictionaryReply> {
  const response = await fetch(`/api/dictionaries/${kind}`, {
    method,
    credentials: "same-origin",
    headers: body ? { "Content-Type": "application/json" } : undefined,
    body: body ? JSON.stringify(body) : undefined,
  });
  let payload: Partial<DictionaryReply> = {};
  try { payload = await response.json() as Partial<DictionaryReply>; } catch { /* handled below */ }
  if (!response.ok) {
    const failure = new Error(typeof payload.error === "string" ? payload.error : `讀取失敗（${response.status}）`);
    Object.assign(failure, { status: response.status, payload });
    throw failure;
  }
  return payload as DictionaryReply;
}
function install(reply: DictionaryReply): void {
  dictionaries.value[reply.kind] = reply;
  revisions.value[reply.kind] = reply.revision;
  drafts.value[reply.kind] = copy(reply);
}
async function loadAll(): Promise<void> {
  loading.value = true;
  error.value = "";
  try {
    const [transcription, proofreading] = await Promise.all([
      request("transcription"), request("proofreading"),
    ]);
    install(transcription);
    install(proofreading);
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : "辭典讀取失敗。";
  } finally {
    loading.value = false;
  }
}
function changeKind(kind: DictionaryKind): void {
  if (busy.value || active.value === kind) return;
  active.value = kind;
  error.value = "";
  notice.value = "";
  remote.value = null;
  selected.value = [];
  search.value = "";
  lineProblems.value = [];
}
function splitWords(input: string): string[] | null {
  const words: string[] = [];
  let quoted = false;
  let word = "";
  for (let i = 0; i < input.length; i++) {
    const char = input.charAt(i);
    if (/["“”]/u.test(char)) {
      if (quoted && input[i + 1] === char) {
        word += char;
        i++;
      } else {
        quoted = !quoted;
      }
    } else if (!quoted && /[,，、]/u.test(char)) {
      if (word.trim()) words.push(word.trim());
      word = "";
    } else {
      word += char;
    }
  }
  if (word.trim()) words.push(word.trim());
  return quoted ? null : words;
}
function saveEntry(): void {
  const wrong = splitWords(form.value.wrong);
  if (wrong === null) {
    error.value = "錯誤寫法的引號沒有成對。";
    return;
  }
  const right = form.value.right.trim();
  if (!right || (active.value === "transcription" && wrong.length === 0)) {
    error.value = active.value === "transcription" ? "請填入至少一種錯誤寫法和正確文字。" : "請填入正確文字。";
    return;
  }
  if ([...wrong, right].some((word) => [...word].length > (current.value?.max_field_length ?? 120))) {
    error.value = `每個詞最多 ${current.value?.max_field_length ?? 120} 個字元。`;
    return;
  }
  const next = entries.value.filter((entry) => entry.right !== form.value.editing);
  if (next.some((entry) => entry.right === right)) {
    error.value = "這個正確文字已經有一筆規則，請直接修改那一筆。";
    return;
  }
  const normalizedWrong = [...new Set(wrong)];
  if (normalizedWrong.some((word) => word === right)) {
    error.value = "錯誤寫法和正確文字不能相同。";
    return;
  }
  next.push({ right, wrong: normalizedWrong });
  drafts.value[active.value] = next.sort((a, b) => a.right.localeCompare(b.right, "zh-Hant"));
  form.value.wrong = "";
  form.value.right = "";
  form.value.editing = null;
  error.value = "";
  lineProblems.value = [];
}
function editEntry(entry: Entry): void {
  form.value.editing = entry.right;
  form.value.wrong = entry.wrong.map(quote).join(", ");
  form.value.right = entry.right;
  error.value = "";
}
function removeEntry(entry: Entry): void {
  drafts.value[active.value] = entries.value.filter((item) => item !== entry);
  selected.value = selected.value.filter((right) => right !== entry.right);
  if (form.value.editing === entry.right) cancelEdit();
}
function toggleSelected(right: string): void {
  selected.value = selected.value.includes(right)
    ? selected.value.filter((item) => item !== right)
    : [...selected.value, right];
}
function selectVisible(): void {
  const visible = filtered.value.map((entry) => entry.right);
  const allSelected = visible.length > 0 && visible.every((right) => selected.value.includes(right));
  selected.value = allSelected
    ? selected.value.filter((right) => !visible.includes(right))
    : [...new Set([...selected.value, ...visible])];
}
function removeSelected(): void {
  if (!selected.value.length) return;
  const removed = new Set(selected.value);
  drafts.value[active.value] = entries.value.filter((entry) => !removed.has(entry.right));
  selected.value = [];
  cancelEdit();
  notice.value = `已選取 ${removed.size} 筆，儲存後才會從辭典移除。`;
}
function cancelEdit(): void {
  form.value.editing = null;
  form.value.wrong = "";
  form.value.right = "";
  error.value = "";
}
async function save(): Promise<void> {
  if (!current.value || !dirty.value || busy.value) return;
  busy.value = true;
  error.value = "";
  lineProblems.value = [];
  notice.value = "";
  remote.value = null;
  try {
    const reply = await request(active.value, "PUT", { text: serialize(entries.value), revision: revisions.value[active.value] });
    install(reply);
    const peerWarning = await refreshPeer(active.value);
    notice.value = `已儲存 ${reply.count} 個錯誤寫法。${peerWarning}`;
  } catch (cause) {
    const failure = cause as Error & { status?: number; payload?: DictionaryReply };
    error.value = failure.message;
    lineProblems.value = failure.payload?.problems ?? [];
    if (failure.status === 409 && failure.payload?.kind === active.value) remote.value = failure.payload;
  } finally {
    busy.value = false;
  }
}
async function refreshPeer(savedKind: DictionaryKind): Promise<string> {
  const peer: DictionaryKind = savedKind === "transcription" ? "proofreading" : "transcription";
  try {
    const latest = await request(peer);
    const baseline = dictionaries.value[peer];
    const hasDraft = baseline !== null && serialize(drafts.value[peer]) !== baseline.text;
    if (hasDraft) {
      dictionaries.value[peer] = latest;
      return " 另一冊也有待儲存修改，已保留草稿，儲存前請先處理版本衝突。";
    }
    install(latest);
    return " 另一冊的版本也已同步。";
  } catch {
    return " 另一冊稍後重新載入即可同步版本。";
  }
}
async function addBatch(): Promise<void> {
  if (busy.value || !current.value) return;
  if (dirty.value) {
    error.value = "請先儲存或放棄目前修改，再批量加入。";
    return;
  }
  if (!form.value.batch.trim()) {
    error.value = "請貼上至少一行規則。";
    return;
  }
  busy.value = true;
  error.value = "";
  notice.value = "";
  lineProblems.value = [];
  remote.value = null;
  try {
    const reply = await request(active.value, "POST", { add: form.value.batch, revision: revisions.value[active.value] });
    install(reply);
    form.value.batch = "";
    const peerWarning = await refreshPeer(active.value);
    notice.value = `已加入規則並儲存。${peerWarning}`;
  } catch (cause) {
    const failure = cause as Error & { status?: number; payload?: DictionaryReply };
    error.value = failure.message;
    lineProblems.value = failure.payload?.problems ?? [];
    if (failure.status === 409 && failure.payload?.kind === active.value) remote.value = failure.payload;
  } finally {
    busy.value = false;
  }
}
function reloadRemote(): void {
  if (!remote.value) return;
  install(remote.value);
  remote.value = null;
  error.value = "已載入伺服器上的新版本。";
}
function keepDraftAndRetry(): void {
  if (!remote.value) return;
  const local = entries.value.map((entry) => ({ ...entry, wrong: [...entry.wrong] }));
  install(remote.value);
  remote.value = null;
  drafts.value[active.value] = local;
  error.value = "已保留你的修改。再次儲存會覆蓋整本辭典，包括其他裝置新增的詞條。";
}
function discard(): void {
  if (!current.value) return;
  drafts.value[active.value] = copy(current.value);
  cancelEdit();
  notice.value = "已放棄尚未儲存的修改。";
}
function isDirty(): boolean {
  return kinds.some(({ id }) => {
    const input = forms.value[id];
    const saved = dictionaries.value[id];
    return Boolean(input.batch || input.wrong || input.right ||
      (saved && serialize(drafts.value[id]) !== saved.text));
  });
}
function discardDraft(): void {
  for (const { id } of kinds) {
    const saved = dictionaries.value[id];
    if (saved) drafts.value[id] = copy(saved);
    forms.value[id] = emptyForm();
  }
}
defineExpose({ isDirty, discardDraft });
onMounted(() => { void loadAll(); });
</script>

<template>
  <main class="personal-dictionaries" data-testid="personal-dictionaries">
    <header class="pd-header">
      <div>
        <p class="pd-eyebrow">個人設定</p>
        <h2>個人辭典</h2>
        <p class="pd-intro">把常見聽錯的字記下來，之後的轉錄與 AI 校正會依照你的用詞處理。同一個錯誤寫法只能放在一本辭典，新增到另一本時會移過去。</p>
      </div>
      <span class="pd-private"><span aria-hidden="true">●</span> 只套用在你的帳號</span>
    </header>

    <div class="pd-tabs" role="tablist" aria-label="選擇辭典">
      <button v-for="kind in kinds" :key="kind.id" type="button" role="tab" :disabled="busy" :aria-selected="active === kind.id" :class="{ selected: active === kind.id }" :data-testid="`dictionary-tab-${kind.id}`" @click="changeKind(kind.id)">
        <span class="pd-tab-icon" aria-hidden="true">{{ kind.short }}</span>
        <span class="pd-tab-copy"><strong>{{ kind.title }}</strong><small>{{ kind.description }}</small></span>
        <span v-if="dictionaries[kind.id]" class="pd-tab-count">{{ dictionaries[kind.id]?.count ?? 0 }}</span>
      </button>
    </div>

    <section class="pd-editor" :aria-labelledby="`pd-title-${active}`">
      <div class="pd-section-heading">
        <div><h3 :id="`pd-title-${active}`">{{ currentKind.title }}</h3><p>{{ active === 'transcription' ? '錯誤寫法會在語音轉文字後直接修正。' : 'AI 會參考這些個人用詞；只記正確文字時，會提醒 AI 保留原樣。' }}</p></div>
        <span v-if="current" class="pd-usage">{{ used }} / {{ current.limit }} 個錯誤寫法</span>
      </div>

      <form class="pd-add-form" @submit.prevent="saveEntry">
        <label v-if="active === 'transcription'" class="pd-field pd-field-wide">常見錯誤寫法
          <input v-model="form.wrong" type="text" maxlength="1200" :disabled="busy" autocomplete="off" placeholder="例如：資量,資涼" aria-describedby="pd-wrong-help" data-testid="dictionary-wrong">
          <small id="pd-wrong-help">多個寫法用逗號分開，含逗號的詞請加雙引號</small>
        </label>
        <label v-else class="pd-field pd-field-wide">錯誤寫法（可留空）
          <input v-model="form.wrong" type="text" maxlength="1200" :disabled="busy" autocomplete="off" placeholder="例如：資量,資涼" aria-describedby="pd-wrong-help" data-testid="dictionary-wrong">
          <small id="pd-wrong-help">多個寫法用逗號分開，含逗號的詞請加雙引號；留空表示提醒 AI 保留正確寫法</small>
        </label>
        <span class="pd-arrow" aria-hidden="true">→</span>
        <label class="pd-field pd-field-right">正確文字
          <input v-model="form.right" type="text" maxlength="120" :disabled="busy" autocomplete="off" placeholder="例如：資料" data-testid="dictionary-right">
        </label>
        <div class="pd-form-actions">
          <button class="pd-primary" type="submit" :disabled="busy" data-testid="dictionary-add">{{ form.editing ? '更新這筆' : '加入辭典' }}</button>
          <button v-if="form.editing" class="pd-quiet" type="button" @click="cancelEdit">取消</button>
        </div>
      </form>

      <details class="pd-bulk-add">
        <summary>批量貼上多行規則</summary>
        <p>每行一組，例如 <code>資量,資涼 &gt; 資料</code>。AI 校正辭典也可以只貼正確文字。</p>
        <textarea v-model="form.batch" :disabled="busy" rows="4" spellcheck="false" placeholder="資量,資涼 > 資料&#10;數據庫 > 資料庫" aria-label="批量貼上的辭典規則" data-testid="dictionary-batch-input"/>
        <ul v-if="lineProblems.length" class="pd-line-problems" aria-label="批量規則錯誤">
          <li v-for="problem in lineProblems" :key="`${problem.line}-${problem.text}`"><strong>第 {{ problem.line }} 行</strong> {{ problem.reason }}</li>
        </ul>
        <div class="pd-bulk-actions">
          <span>批量加入會立即儲存這些行。</span>
          <button class="pd-primary" type="button" :disabled="busy || !form.batch.trim()" data-testid="dictionary-batch-add" @click="addBatch">{{ busy ? '儲存中…' : '加入並儲存多行' }}</button>
        </div>
      </details>

      <p class="pd-hint"><span aria-hidden="true">✦</span> 每次發現新的 STT 常見錯字或 AI 校正錯誤，都可以加到對應辭典。</p>

      <div class="pd-list-heading">
        <label class="pd-search"><span aria-hidden="true">⌕</span><input v-model="search" type="search" placeholder="搜尋錯誤或正確文字" aria-label="搜尋辭典" data-testid="dictionary-search"></label>
        <span v-if="current" class="pd-count">{{ filtered.length }} 筆規則</span>
      </div>
      <div v-if="!loading && !error && filtered.length" class="pd-batch">
        <label><input type="checkbox" :checked="filtered.length > 0 && filtered.every((entry) => selected.includes(entry.right))" @change="selectVisible">選取目前顯示的 {{ filtered.length }} 筆</label>
        <button v-if="selected.length" :disabled="busy" type="button" @click="removeSelected">刪除選取的 {{ selected.length }} 筆</button>
      </div>

      <div v-if="loading" class="pd-state" role="status"><span class="pd-spinner" aria-hidden="true"/>正在載入個人辭典…</div>
      <div v-else-if="error" class="pd-alert" role="alert"><span>{{ error }}</span><button v-if="remote" type="button" @click="reloadRemote">載入伺服器版本</button><button v-if="remote && dirty" type="button" @click="keepDraftAndRetry">保留我的修改並覆蓋整本</button><button v-else-if="!current" type="button" @click="loadAll">重試讀取</button></div>
      <p v-else-if="notice" class="pd-notice" role="status">{{ notice }}</p>

      <div v-if="remote" class="pd-remote" data-testid="dictionary-remote">
        <strong>伺服器已有較新的版本</strong>
        <span>載入新版可以避免覆蓋其他地方剛儲存的內容。保留修改後，請重新儲存一次。</span>
      </div>

      <div v-if="!loading && !error && filtered.length" class="pd-list" role="list" aria-label="辭典內容">
        <article v-for="entry in filtered" :key="entry.right" class="pd-entry" role="listitem" :data-testid="`dictionary-entry-${entry.right}`">
          <input class="pd-select-entry" type="checkbox" :checked="selected.includes(entry.right)" :disabled="busy" :aria-label="`選取 ${entry.right}`" @change="toggleSelected(entry.right)">
          <div class="pd-entry-words">
            <div v-if="entry.wrong.length" class="pd-wrong-list"><span v-for="wrong in entry.wrong" :key="wrong" class="pd-wrong-word">{{ wrong }}</span></div>
            <span v-else class="pd-keep-label">保留寫法</span>
            <span class="pd-entry-arrow" aria-hidden="true">→</span>
            <strong class="pd-right-word">{{ entry.right }}</strong>
          </div>
          <div class="pd-entry-actions">
            <button type="button" class="pd-icon-button" :disabled="busy" :aria-label="`編輯 ${entry.right}`" :title="`編輯 ${entry.right}`" @click="editEntry(entry)">編輯</button>
            <button type="button" class="pd-icon-button pd-delete" :disabled="busy" :aria-label="`刪除 ${entry.right}`" :title="`刪除 ${entry.right}`" @click="removeEntry(entry)">刪除</button>
          </div>
        </article>
      </div>
      <div v-else-if="!loading && !error" class="pd-empty">
        <span class="pd-empty-mark" aria-hidden="true">字</span>
        <strong>{{ search ? '找不到相符的規則' : '辭典還是空的' }}</strong>
        <p>{{ search ? '換個關鍵字試試，或清除搜尋條件。' : '從上方加入一筆常見錯誤，讓之後的轉錄和校正更貼近你的用詞。' }}</p>
      </div>

      <footer class="pd-footer">
        <span v-if="dirty" class="pd-unsaved"><span aria-hidden="true">●</span> 有尚未儲存的修改</span>
        <span v-else-if="current" class="pd-saved">已同步到你的帳號</span>
        <span class="pd-footer-actions">
          <button v-if="dirty" class="pd-quiet" type="button" :disabled="busy" @click="discard">放棄修改</button>
          <button v-if="dirty" class="pd-primary pd-save" type="button" :disabled="busy" data-testid="dictionary-save" @click="save">{{ busy ? '儲存中…' : '儲存辭典' }}</button>
        </span>
      </footer>
    </section>
  </main>
</template>

<style scoped>
.personal-dictionaries{--pd-ink:#182236;--pd-muted:#66738a;--pd-line:#e2e7ef;--pd-accent:#5368dc;--pd-soft:#f5f7ff;max-width:940px;margin:0 auto;padding:clamp(20px,4vw,38px);color:var(--pd-ink)}
.pd-header{display:flex;align-items:flex-start;justify-content:space-between;gap:20px;margin-bottom:26px}.pd-eyebrow{margin:0 0 7px;color:var(--pd-accent);font-size:12px;font-weight:750;letter-spacing:.12em}.pd-header h2{margin:0;font-size:clamp(25px,4vw,34px);letter-spacing:-.035em}.pd-intro{max-width:600px;margin:9px 0 0;color:var(--pd-muted);font-size:14px;line-height:1.65}.pd-private{flex:none;display:inline-flex;align-items:center;gap:8px;margin-top:8px;padding:8px 11px;border:1px solid #e3e8f3;border-radius:999px;background:#fff;color:#586579;font-size:12px}.pd-private span{color:#36a986;font-size:9px}
.pd-tabs{display:grid;grid-template-columns:1fr 1fr;gap:12px;margin-bottom:23px}.pd-tabs button{position:relative;display:flex;align-items:center;gap:13px;min-width:0;padding:16px;border:1px solid var(--pd-line);border-radius:15px;background:#fff;text-align:left;color:inherit;cursor:pointer;transition:border-color .16s,background .16s,box-shadow .16s}.pd-tabs button:hover{border-color:#aab7ef}.pd-tabs button.selected{border-color:#8998ed;background:#f7f8ff;box-shadow:0 0 0 3px #5368dc12}.pd-tab-icon{display:grid;place-items:center;width:40px;height:40px;flex:none;border-radius:12px;background:#eef0ff;color:var(--pd-accent);font-size:12px;font-weight:800}.pd-tab-copy{display:grid;gap:4px;min-width:0}.pd-tab-copy strong{font-size:14px}.pd-tab-copy small{color:var(--pd-muted);font-size:12px;line-height:1.45}.pd-tab-count{align-self:flex-start;display:grid;place-items:center;min-width:26px;height:26px;margin-left:auto;padding:0 7px;border-radius:9px;background:#eef0f7;color:#536078;font-size:12px;font-weight:700}
.pd-editor{overflow:hidden;border:1px solid var(--pd-line);border-radius:17px;background:#fff;box-shadow:0 8px 28px #16234408}.pd-section-heading{display:flex;justify-content:space-between;align-items:flex-start;gap:15px;padding:21px 23px 17px}.pd-section-heading h3{margin:0;font-size:16px}.pd-section-heading p{margin:6px 0 0;color:var(--pd-muted);font-size:12px;line-height:1.5}.pd-usage{flex:none;padding:6px 9px;border:1px solid var(--pd-line);border-radius:8px;color:#66738a;font-size:11px}.pd-add-form{display:grid;grid-template-columns:minmax(180px,1fr) 22px minmax(170px,.8fr) auto;align-items:end;gap:12px;padding:18px 23px;background:#fafbfe;border-top:1px solid #eef1f6;border-bottom:1px solid #eef1f6}.pd-field{display:grid;gap:7px;color:#344056;font-size:12px;font-weight:650}.pd-field input{width:100%;height:41px;padding:0 11px;border:1px solid #d9deea;border-radius:9px;background:#fff;color:var(--pd-ink);font:inherit;font-weight:450;outline:none}.pd-field input:focus,.pd-search:focus-within{border-color:#8998ed;box-shadow:0 0 0 3px #5368dc18}.pd-field input::placeholder{color:#a0a9b7}.pd-field small{color:#7e899a;font-size:11px;font-weight:400}.pd-arrow{padding-bottom:9px;text-align:center;color:#a2acbb}.pd-form-actions{display:flex;gap:7px}.pd-primary,.pd-quiet{min-height:39px;padding:0 13px;border-radius:9px;font:inherit;font-size:12px;font-weight:700;cursor:pointer}.pd-primary{border:1px solid #5368dc;background:#5368dc;color:#fff;box-shadow:0 2px 4px #5368dc22}.pd-primary:hover{background:#4357ca}.pd-primary:disabled{opacity:.55;cursor:wait}.pd-quiet{border:1px solid var(--pd-line);background:#fff;color:#4c586e}.pd-quiet:hover{background:#f5f7fb}.pd-hint{display:flex;gap:8px;margin:0;padding:12px 23px;border-bottom:1px solid #eef1f6;background:#fcfcff;color:#737f92;font-size:11px;line-height:1.5}.pd-hint span{color:#7988e7}
.pd-list-heading{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:16px 23px 11px}.pd-search{display:flex;align-items:center;gap:9px;width:min(100%,400px);height:38px;padding:0 10px;border:1px solid var(--pd-line);border-radius:9px;background:#fff;color:#7d8798}.pd-search>span{font-size:21px;line-height:1}.pd-search input{width:100%;min-width:0;border:0;outline:0;background:transparent;color:var(--pd-ink);font:inherit;font-size:12px}.pd-search kbd{flex:none;padding:3px 5px;border:1px solid #e5e8ef;border-radius:5px;background:#f8f9fb;color:#8b94a3;font:10px system-ui}.pd-count{flex:none;color:#828da0;font-size:11px}.pd-list{padding:0 23px 12px}.pd-entry{display:flex;align-items:center;justify-content:space-between;gap:12px;min-height:59px;padding:10px 0;border-bottom:1px solid #eef1f5}.pd-entry:last-child{border-bottom:0}.pd-entry-words{display:flex;align-items:center;gap:12px;min-width:0;flex-wrap:wrap}.pd-wrong-list{display:flex;gap:6px;flex-wrap:wrap}.pd-wrong-word{padding:5px 8px;border:1px solid #f0e5dd;border-radius:7px;background:#fffaf7;color:#87634d;font-size:12px}.pd-entry-arrow{color:#a3adbd;font-size:13px}.pd-right-word{color:#233553;font-size:13px}.pd-keep-label{padding:5px 8px;border-radius:7px;background:#eef8f4;color:#46846a;font-size:11px}.pd-entry-actions{display:flex;flex:none;gap:4px}.pd-icon-button{padding:6px 8px;border:0;border-radius:7px;background:transparent;color:#69768b;font:inherit;font-size:11px;cursor:pointer}.pd-icon-button:hover{background:#f1f3f8;color:#38445c}.pd-icon-button.pd-delete:hover{background:#fff2f1;color:#c14d45}.pd-empty{display:grid;justify-items:center;padding:34px 20px 38px;text-align:center}.pd-empty-mark{display:grid;place-items:center;width:42px;height:42px;margin-bottom:12px;border:1px solid #e5e9f1;border-radius:13px;background:#fafbff;color:#7785db;font-size:17px}.pd-empty strong{font-size:13px}.pd-empty p{max-width:370px;margin:7px 0 0;color:#7a8698;font-size:12px;line-height:1.6}.pd-state{display:flex;align-items:center;justify-content:center;gap:10px;min-height:120px;color:#738096;font-size:12px}.pd-spinner{width:16px;height:16px;border:2px solid #e4e8f0;border-top-color:#6679df;border-radius:50%;animation:pd-spin .8s linear infinite}@keyframes pd-spin{to{transform:rotate(360deg)}}.pd-alert{display:flex;align-items:center;gap:9px;flex-wrap:wrap;margin:8px 23px 14px;padding:11px 12px;border:1px solid #f0c7be;border-radius:9px;background:#fff8f5;color:#a2483d;font-size:12px}.pd-alert span{flex:1}.pd-alert button{padding:6px 8px;border:1px solid #e8c6bc;border-radius:6px;background:#fff;color:#854237;font:inherit;cursor:pointer}.pd-notice{margin:8px 23px 12px;color:#368165;font-size:12px}.pd-remote{display:grid;gap:5px;margin:0 23px 12px;padding:12px;border:1px solid #e8d7a6;border-radius:9px;background:#fffcf2;color:#6e5a27;font-size:12px}.pd-remote span{color:#80734d;line-height:1.5}.pd-footer{display:flex;align-items:center;justify-content:space-between;gap:12px;min-height:58px;padding:10px 23px;border-top:1px solid #eef1f6;background:#fcfcfd}.pd-unsaved,.pd-saved{color:#8a94a4;font-size:11px}.pd-unsaved span{margin-right:5px;color:#e0a744;font-size:9px}.pd-footer-actions{display:flex;gap:8px}.pd-save{min-width:106px}.pd-primary:focus-visible,.pd-quiet:focus-visible,.pd-tabs button:focus-visible,.pd-icon-button:focus-visible,.pd-alert button:focus-visible{outline:3px solid #5368dc66;outline-offset:2px}
@media(max-width:720px){.personal-dictionaries{padding:17px 13px 24px}.pd-header{display:block;margin-bottom:18px}.pd-private{margin-top:14px}.pd-tabs{grid-template-columns:1fr;gap:8px;margin-bottom:14px}.pd-tabs button{padding:12px}.pd-tab-icon{width:36px;height:36px}.pd-section-heading{display:block;padding:17px 15px 14px}.pd-usage{display:inline-block;margin-top:10px}.pd-add-form{grid-template-columns:1fr 18px 1fr;gap:9px;padding:14px 15px}.pd-field{font-size:11px}.pd-field input{height:40px;padding:0 8px;font-size:12px}.pd-arrow{align-self:end;padding-bottom:11px}.pd-form-actions{grid-column:1/-1;justify-content:flex-end}.pd-primary,.pd-quiet{min-height:40px}.pd-hint{padding:10px 15px}.pd-list-heading{padding:13px 15px 9px}.pd-search{height:39px}.pd-search kbd{display:none}.pd-list{padding:0 15px 8px}.pd-entry{align-items:flex-start;padding:11px 0}.pd-entry-words{gap:8px}.pd-wrong-list{gap:5px}.pd-wrong-word{font-size:11px}.pd-right-word{font-size:12px}.pd-entry-actions{gap:0}.pd-icon-button{padding:6px 5px;font-size:10px}.pd-alert{margin:8px 15px 12px}.pd-footer{padding:10px 15px}.pd-footer-actions{gap:6px}}
@media(max-width:390px){.pd-add-form{grid-template-columns:1fr}.pd-arrow{display:none}.pd-field-right{grid-row:2}.pd-form-actions{grid-row:3}.pd-entry-actions{flex-direction:column}.pd-entry-words{gap:6px}}
@media(prefers-reduced-motion:reduce){.pd-tabs button,.pd-spinner{animation:none;transition:none}}
.pd-right-word,.pd-wrong-word,.pd-remote,.pd-alert{overflow-wrap:anywhere}
</style>
<style scoped>
.pd-batch{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:0 23px 10px;color:#778297;font-size:11px}
.pd-batch label{display:flex;align-items:center;gap:7px}
.pd-batch input,.pd-select-entry{accent-color:#5d70dc}
.pd-batch button{padding:5px 8px;border:1px solid #edcfce;border-radius:7px;background:#fff9f8;color:#ad514d;font:inherit;cursor:pointer}
.pd-bulk-add{margin:0 23px 14px;padding:11px 13px;border:1px solid #e8ebf2;border-radius:10px;background:#fcfcfe}
.pd-bulk-add summary{color:#4f5e79;font-size:12px;font-weight:700;cursor:pointer}
.pd-bulk-add p{margin:8px 0;color:#778297;font-size:11px;line-height:1.55}
.pd-bulk-add code{padding:2px 4px;border-radius:4px;background:#f0f2f7;color:#3f4d66}
.pd-bulk-add textarea{display:block;width:100%;box-sizing:border-box;resize:vertical;padding:10px;border:1px solid #d9deea;border-radius:8px;background:#fff;color:#26334a;font:12px/1.6 ui-monospace,SFMono-Regular,Menlo,monospace;outline:none}
.pd-bulk-add textarea:focus{border-color:#8998ed;box-shadow:0 0 0 3px #5368dc18}
.pd-bulk-actions{display:flex;align-items:center;justify-content:space-between;gap:12px;margin-top:9px}
.pd-bulk-actions>span{color:#838da0;font-size:10px}
.pd-line-problems{display:grid;gap:5px;margin:9px 0 0;padding:9px 11px 9px 27px;border:1px solid #f0d1cc;border-radius:7px;background:#fff8f6;color:#a14e44;font-size:11px}
@media(max-width:720px){.pd-batch{padding:0 15px 9px}}
@media(max-width:720px){.pd-bulk-add{margin:0 15px 12px}.pd-bulk-actions{align-items:flex-start;flex-direction:column}}
.pd-right-word,.pd-wrong-word,.pd-remote,.pd-alert{overflow-wrap:anywhere}
</style>
