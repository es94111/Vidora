<script setup lang="ts">
/**
 * ApiTokensSection — personal API keys and OAuth grants for AI tools.
 *
 * - The full key is shown exactly once, right after create, and is dropped
 *   when the panel closes or unmounts; listings only ever show the tail.
 * - Revoking a key or an OAuth grant asks once, then takes effect at once.
 * - Admin scope is offered only to console staff, capped at maxAdminDays;
 *   the server enforces the same rules and stays the final authority.
 */
import { computed, onBeforeUnmount, onMounted, ref, watch } from "vue";
import { errorPresentation } from "../../../api/errors";
import { useWorkspaceConfirm } from "../../workspace/confirmation";
import {
  createApiTokensApi,
  type ApiScope,
  type ApiTokenList,
  type ApiTokensApi,
  type OAuthGrantView,
} from "../api-tokens";

const props = defineProps<{
  api?: ApiTokensApi;
  formatTime: (value: unknown) => string;
}>();

const api = props.api ?? createApiTokensApi();
const confirmAction = useWorkspaceConfirm();

const state = ref<ApiTokenList | null>(null);
const grants = ref<OAuthGrantView[]>([]);
const status = ref("");
const busy = ref(false);
const name = ref("");
const adminScope = ref(false);
const writeScope = ref(false);
const aiScope = ref(false);
const days = ref(90);
const revealed = ref<string | null>(null);
const copied = ref(false);
let generation = 0;

const maxDays = computed(() => (adminScope.value ? state.value?.maxAdminDays ?? 30 : state.value?.maxDays ?? 365));
// A guest account cannot use the API: the server refuses with 403, and the
// section then shows that instead of a form that cannot work.
const unavailable = ref(false);

// Ticking admin lowers the maximum: bring the days box down with it.
watch(maxDays, (limit) => {
  if (Number.isInteger(Number(days.value)) && Number(days.value) > limit) days.value = limit;
});

const atLimit = computed(() => (state.value ? state.value.tokens.length >= state.value.limit : true));

function describeScopes(scopes: string[]): string {
  const labels: string[] = [];
  if (scopes.includes("vidora.read")) labels.push("讀取自己的影片庫");
  if (scopes.includes("vidora.write")) labels.push("修改、分享與刪除");
  if (scopes.includes("vidora.ai")) labels.push("呼叫 AI（可能產生費用）");
  if (scopes.includes("vidora.admin")) labels.push("管理員權限");
  return labels.join("、") || "無";
}

async function load(): Promise<void> {
  const run = ++generation;
  status.value = "正在載入 API 金鑰…";
  try {
    const [list, grantList] = await Promise.all([api.list(), api.listGrants()]);
    if (run !== generation) return;
    // Only the first load sets the default; a reload after creating or
    // revoking a key keeps the days the user typed.
    if (!state.value) days.value = Math.min(days.value, list.defaultDays);
    state.value = list;
    grants.value = grantList;
    status.value = "";
  } catch (cause) {
    if (run !== generation) return;
    const failure = cause as { kind?: string; status?: number };
    unavailable.value = failure?.kind === "http" && failure.status === 403;
    status.value = errorPresentation(cause).message;
  }
}

async function create(): Promise<void> {
  const trimmed = name.value.trim();
  if (!trimmed || busy.value) {
    status.value = trimmed ? status.value : "請先為金鑰取個名字，例如使用的 AI 工具名稱。";
    return;
  }
  // An empty, non-numeric or too-large box must not silently become another lifetime.
  const requested = Number(days.value);
  if (String(days.value).trim() === "" || !Number.isInteger(requested) || requested < 1 || requested > maxDays.value) {
    status.value = `有效天數請填 1 到 ${maxDays.value} 之間的整數。`;
    return;
  }
  const lifetime = requested;
  const scopes: ApiScope[] = ["vidora.read"];
  if (writeScope.value) scopes.push("vidora.write");
  if (aiScope.value) scopes.push("vidora.ai");
  if (adminScope.value) scopes.push("vidora.admin");
  if (adminScope.value) {
    const accepted = await confirmAction("這把金鑰擁有和你的管理員帳號一樣的權限，請只交給你信任的工具。", {
      title: "建立管理員金鑰？", label: "建立金鑰", destructive: true,
    });
    if (!accepted) return;
  }
  if (aiScope.value) {
    const accepted = await confirmAction("此金鑰可啟動 STT、AI 校正、Ask AI、翻譯、摘要等可能產生費用的功能。每次實際執行仍須由工具先向你說明數量與原因，取得你同意。勾選此項本身不代表同意任何一次執行。", {
      title: "授予付費 AI 功能權限？", label: "建立金鑰", destructive: true,
    });
    if (!accepted) return;
  }
  busy.value = true;
  try {
    const created = await api.create({ name: trimmed, scopes, expiresInDays: lifetime });
    revealed.value = created.secret;
    copied.value = false;
    name.value = "";
    adminScope.value = false;
    writeScope.value = false;
    aiScope.value = false;
    await load();
  } catch (cause) {
    status.value = errorPresentation(cause).message;
  } finally {
    busy.value = false;
  }
}

async function copySecret(): Promise<void> {
  if (!revealed.value) return;
  try {
    await navigator.clipboard.writeText(revealed.value);
    copied.value = true;
  } catch {
    status.value = "無法自動複製，請手動選取金鑰。";
  }
}

async function revoke(id: string, label: string): Promise<void> {
  if (busy.value) return;
  const accepted = await confirmAction(`使用「${label}」的工具會立刻失去存取權。`, {
    title: "撤銷這把金鑰？", label: "撤銷", destructive: true,
  });
  if (!accepted) return;
  busy.value = true;
  try {
    await api.revoke(id);
    await load();
  } catch (cause) {
    status.value = errorPresentation(cause).message;
  } finally {
    busy.value = false;
  }
}

async function revokeGrant(grant: OAuthGrantView): Promise<void> {
  if (busy.value) return;
  const accepted = await confirmAction(`「${grant.clientName || "這個應用程式"}」需要重新取得你的同意才能再使用。`, {
    title: "取消這個授權？", label: "取消授權", destructive: true,
  });
  if (!accepted) return;
  busy.value = true;
  try {
    await api.revokeGrant(grant.clientId);
    await load();
  } catch (cause) {
    status.value = errorPresentation(cause).message;
  } finally {
    busy.value = false;
  }
}

onMounted(() => {
  void load();
});

onBeforeUnmount(() => {
  generation += 1;
  revealed.value = null;
});
</script>

<template>
  <section class="security-section api-tokens">
    <div class="security-section-head">
      <div>
        <h3>API 金鑰（給 AI 工具使用）</h3>
        <p>
          金鑰可以讓 AI 工具透過 /api/v1 或 /mcp 讀取你的影片庫，包含原始檔案、AI 對話與個人辭典。每把金鑰每分鐘最多
          {{ state?.rateLimitRpm ?? 60 }} 次請求，最多 {{ state?.limit ?? 10 }} 把。
        </p>
      </div>
    </div>

    <div v-if="revealed" class="api-token-reveal" role="alert">
      <p>這是唯一一次顯示完整金鑰，關閉後就看不到了，請立刻保存。</p>
      <code class="api-token-secret">{{ revealed }}</code>
      <div class="api-token-reveal-actions">
        <button type="button" class="text-button" @click="copySecret">{{ copied ? '已複製' : '複製金鑰' }}</button>
        <button type="button" class="text-button" @click="revealed = null">我已保存</button>
      </div>
    </div>

    <p v-if="unavailable" class="security-status" role="status">{{ status }}</p>
    <template v-else>
    <form class="api-token-form" @submit.prevent="create">
      <label>
        <span>名稱</span>
        <input v-model="name" type="text" maxlength="64" autocomplete="off" placeholder="例如 Claude Desktop" :disabled="busy || atLimit">
      </label>
      <label>
        <span>有效天數（最多 {{ maxDays }} 天）</span>
        <input v-model.number="days" type="number" min="1" :max="maxDays" :disabled="busy || atLimit">
      </label>
      <label class="api-token-admin">
        <input v-model="writeScope" type="checkbox" :disabled="busy || atLimit">
        <span>允許修改、移動、分享和刪除內容</span>
      </label>
      <label class="api-token-admin">
        <input v-model="aiScope" type="checkbox" :disabled="busy || atLimit || !writeScope">
        <span>允許 AI 與語音功能（可能產生費用）</span>
      </label>
      <p class="security-status">新金鑰預設只能讀取。啟動 AI 工作需要「修改、移動、分享和刪除內容」及「AI 與語音功能」兩項權限，請分別勾選。每次執行前仍須先說明數量與原因並取得你的同意。</p>
      <label v-if="state?.adminAllowed" class="api-token-admin">
        <input v-model="adminScope" type="checkbox" :disabled="busy || atLimit">
        <span>包含管理員權限（最多 {{ state?.maxAdminDays ?? 30 }} 天）</span>
      </label>
      <button type="submit" class="button" :disabled="busy || atLimit">建立金鑰</button>
    </form>
    <p class="security-status" role="status">{{ atLimit && state ? '已達金鑰數量上限，請先撤銷不用的金鑰。' : status }}</p>

    <ul class="security-list">
      <li v-if="state && !state.tokens.length" class="security-empty">還沒有任何 API 金鑰。</li>
      <li v-for="token in state?.tokens ?? []" :key="token.id" class="security-item">
        <div class="security-item-main">
          <strong>{{ token.name }} <span class="security-badge">{{ token.hint }}</span></strong>
          <span>權限：{{ describeScopes(token.scopes) }}</span>
          <span>到期：{{ formatTime(token.expiresAt) }} · 最近使用：{{ token.lastUsedAt ? formatTime(token.lastUsedAt) : '尚未使用' }}</span>
        </div>
        <button type="button" class="text-button" :disabled="busy" @click="revoke(token.id, token.name)">撤銷</button>
      </li>
    </ul>

    <h4 class="api-grants-title">已授權的應用程式（OAuth）</h4>
    <ul class="security-list">
      <li v-if="!grants.length" class="security-empty">目前沒有透過 OAuth 授權的應用程式。</li>
      <li v-for="grant in grants" :key="grant.clientId" class="security-item">
        <div class="security-item-main">
          <strong>{{ grant.clientName || '未命名的應用程式' }}</strong>
          <span>權限：{{ describeScopes(grant.scopes) }}</span>
          <span>授權時間：{{ formatTime(grant.createdAt) }} · 到期：{{ formatTime(grant.expiresAt) }}</span>
        </div>
        <button type="button" class="text-button" :disabled="busy" @click="revokeGrant(grant)">取消授權</button>
      </li>
    </ul>
    </template>
  </section>
</template>
