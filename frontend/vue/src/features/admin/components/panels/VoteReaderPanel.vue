<script setup lang="ts">
/** 三份文字判讀：which model decides what three recognisers heard differently, and its prompt. */
import { computed, onBeforeUnmount, ref, watch } from "vue";
import { payloadOf, usePanelContext } from "../../panel";
import { can } from "../../sections";

const PROMPT_LIMIT = 8000;
const TERMS_LIMIT = 2000;
const CUSTOM = "custom";
/** The models measured for this, with the effort each of them did best at. */
const MODELS = [
  { id: "gpt-6.1-terra", label: "GPT-6.1 Terra（建議）", effort: "high" },
  { id: "gpt-6-luna", label: "GPT-6 Luna（最省）", effort: "high" },
  { id: "gpt-6.2-sol", label: "GPT-6.2 Sol（最貴）", effort: "medium" },
];

const { store, ui, clock, errorMessage } = usePanelContext();
const data = computed(() => payloadOf(store.sectionResult, "vote-reader"));
const disabled = computed(() => !can(store.session, "settings.write") || store.guards.formBusy);

const form = ref({ enabled: false, serviceId: "", model: "", effort: "", prompt: "", terms: "" });
const customModel = ref(false);
const baseline = ref("");
const error = ref("");
const dirty = computed(() => JSON.stringify(form.value) !== baseline.value);

function keep(): void {
  baseline.value = JSON.stringify(form.value);
  store.guards.formDirty = false;
}

watch(dirty, (value) => { store.guards.formDirty = value; }, { immediate: true });
watch(data, (value) => {
  if (!value) return;
  form.value = {
    enabled: value.enabled, serviceId: value.serviceId, model: value.model,
    effort: value.effort, prompt: value.prompt, terms: value.terms,
  };
  customModel.value = !MODELS.some((model) => model.id === value.model);
  error.value = "";
  keep();
}, { immediate: true });
onBeforeUnmount(() => { store.guards.formDirty = false; });

const services = computed(() => {
  const list = data.value?.services ?? [];
  const usual = list.find((service) => service.isDefault);
  const options = [{ id: "", label: `和 AI 校正相同${usual ? `（${usual.name}）` : ""}` },
    ...list.map((service) => ({ id: service.id, label: service.name }))];
  const saved = data.value?.serviceId ?? "";
  if (!options.some((option) => option.id === saved)) options.push({ id: saved, label: "原本的服務已停用或刪除，請重新選擇" });
  return options;
});
const length = (text: string): number => Array.from(text).length;
const tooLong = computed(() => length(form.value.prompt) > PROMPT_LIMIT || length(form.value.terms) > TERMS_LIMIT);

function pickModel(event: Event): void {
  const id = (event.target as HTMLSelectElement).value;
  const known = MODELS.find((model) => model.id === id);
  customModel.value = !known;
  form.value.model = known?.id ?? "";
  form.value.effort = known?.effort ?? "";
}

async function discardGuard(): Promise<boolean> {
  if (!dirty.value) return true;
  const accepted = await ui.confirm.confirm(
    "放棄尚未儲存的判讀設定？",
    "修改過的模型或提示詞還沒有儲存，離開或重新整理後會消失。",
    "放棄變更",
  );
  if (accepted) keep();
  return accepted;
}

async function save(): Promise<void> {
  if (disabled.value || !dirty.value || tooLong.value) return;
  store.guards.formBusy = true;
  error.value = "";
  try {
    await ui.api.saveVoteReader({
      enabled: form.value.enabled, service_id: form.value.serviceId, model: form.value.model.trim(),
      effort: form.value.effort, prompt: form.value.prompt, terms: form.value.terms,
    });
    keep();
    await store.loadSection();
    store.showNotice("判讀設定已儲存，之後開始的判讀會使用新設定。");
  } catch (cause) {
    error.value = errorMessage(cause);
  } finally {
    store.guards.formBusy = false;
  }
}

defineExpose({ discardGuard });
</script>

<template>
  <div v-if="data" class="retention-layout">
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>模型與提示詞</h2>
          <p>三個辨識模型聽到的不一樣時，把三份文字交給 AI 決定。{{ data.updatedAt ? `上次儲存：${clock.format(data.updatedAt)}` : "目前是內建設定。" }}</p>
        </div>
      </div>
      <form class="retention-form" @submit.prevent="save">
        <div class="form-fields">
          <label class="check-field">
            <input id="vote-reader-enabled" v-model="form.enabled" type="checkbox" :disabled="disabled">
            轉錄後由 AI 看三份文字判讀（會產生 AI 費用）
          </label>
          <div class="form-field">
            <label for="vote-reader-service">AI 服務</label>
            <select id="vote-reader-service" v-model="form.serviceId" :disabled="disabled">
              <option v-for="service in services" :key="service.id" :value="service.id">{{ service.label }}</option>
            </select>
            <p class="field-help">只使用這個服務的位址和金鑰，模型在下面另外選。文字會送到這個服務，聲音不會。</p>
          </div>
          <div class="form-field">
            <label for="vote-reader-model">模型</label>
            <select id="vote-reader-model" :value="customModel ? CUSTOM : form.model" :disabled="disabled" @change="pickModel">
              <option v-for="model in MODELS" :key="model.id" :value="model.id">{{ model.label }}</option>
              <option :value="CUSTOM">其他模型</option>
            </select>
            <input v-if="customModel" id="vote-reader-custom-model" v-model="form.model" type="text" maxlength="160" required aria-label="其他模型的名稱" placeholder="輸入服務提供的模型名稱" autocomplete="off" :disabled="disabled">
            <p class="field-help">這三個是 OpenAI 的模型，AI 服務也要選 OpenAI。</p>
          </div>
          <div class="form-field">
            <label for="vote-reader-effort">思考強度</label>
            <select id="vote-reader-effort" v-model="form.effort" :disabled="disabled">
              <option value="high">高（較準，較慢也較貴）</option>
              <option value="medium">中</option>
              <option value="low">低</option>
              <option value="">由模型決定</option>
            </select>
          </div>
          <div class="form-field">
            <label for="vote-reader-prompt">提示詞</label>
            <textarea id="vote-reader-prompt" v-model="form.prompt" rows="20" aria-describedby="vote-reader-prompt-help" :aria-invalid="length(form.prompt) > PROMPT_LIMIT" :disabled="disabled" />
            <p id="vote-reader-prompt-help" class="field-help">{{ length(form.prompt) }}／{{ PROMPT_LIMIT }} 字。清空後儲存會恢復內建提示詞。</p>
            <div><button id="vote-reader-prompt-reset" type="button" class="button secondary small" :disabled="disabled || form.prompt === data.promptDefault" @click="form.prompt = data.promptDefault">恢復內建提示詞</button></div>
          </div>
          <div class="form-field">
            <label for="vote-reader-terms">可能出現的詞</label>
            <textarea id="vote-reader-terms" v-model="form.terms" rows="4" aria-describedby="vote-reader-terms-help" :aria-invalid="length(form.terms) > TERMS_LIMIT" :disabled="disabled" />
            <p id="vote-reader-terms-help" class="field-help">{{ length(form.terms) }}／{{ TERMS_LIMIT }} 字。填影片常講到的專有名詞和產品名，用頓號分開。每次判讀都會一起送出。</p>
            <div><button type="button" class="button secondary small" :disabled="disabled || form.terms === data.termsDefault" @click="form.terms = data.termsDefault">恢復內建清單</button></div>
          </div>
        </div>
        <p v-if="error" class="form-error" role="alert">{{ error }}</p>
        <div class="form-actions">
          <button type="submit" class="button primary" :disabled="disabled || !dirty || tooLong">儲存判讀設定</button>
        </div>
      </form>
    </section>
    <section class="panel">
      <div class="panel-heading">
        <div>
          <h2>Vidora 自動加上的內容</h2>
          <p>這些不用寫進提示詞。</p>
        </div>
      </div>
      <div class="retention-form vote-reader-fixed">
        <ul>
          <li>影片標題和上面「可能出現的詞」。</li>
          <li>每句的前文和後文。</li>
          <li>Cohere、Qwen、黑熊各自聽到的文字，以及投票稿。</li>
        </ul>
        <h3>固定的回覆格式</h3>
        <pre>{{ data.format }}</pre>
        <p class="field-help">每次送 5 句，只送三個模型聽到不一樣的句子。中文影片要開啟三個模型投票，工作的 AI 校正輪數也要大於 0，才會判讀。</p>
      </div>
    </section>
  </div>
  <p v-else class="inline-note">正在載入資料…</p>
</template>
