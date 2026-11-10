<script setup lang="ts">
/**
 * UserSharesBody — admin.ts:2345-2374 openUserShares: one admin's share
 * links with per-share revoke. Rendered inside the detail host; the reload
 * after a revoke re-reads the list (the share is gone server-side).
 */
import { onBeforeUnmount, ref, type Ref } from "vue";
import { useAdminUi } from "../../ui";
import { usePanelContext } from "../../panel";
import type { AdminShareRow } from "../../types";

const props = defineProps<{
  email: string;
}>();

const { clock, errorMessage, store } = usePanelContext();
const ui = useAdminUi();

const shares: Ref<AdminShareRow[]> = ref([]);
const error: Ref<string> = ref("");
const loaded = ref(false);
const busyId: Ref<string | null> = ref(null);
let controller: AbortController | null = null;

async function load(): Promise<void> {
  controller?.abort();
  const current = new AbortController();
  controller = current;
  loaded.value = false;
  error.value = "";
  try {
    shares.value = await ui.api.listUserShares(props.email, current.signal);
    loaded.value = true;
  } catch (cause) {
    if (current.signal.aborted) return;
    error.value = errorMessage(cause);
  }
}

async function revoke(share: AdminShareRow): Promise<void> {
  if (busyId.value !== null) return;
  const accepted = await ui.confirm.confirm(
    "撤銷這個分享連結？",
    "目前所有持有此連結的觀看者將立即失去授權。影片與其他資料不會刪除。",
    "撤銷分享",
    false,
  );
  if (!accepted) return;
  busyId.value = share.id;
  try {
    await ui.api.revokeUserShare(props.email, share.id);
    store.showNotice("已撤銷分享連結。");
    await load();
  } catch (cause) {
    store.showNotice(errorMessage(cause), true);
  } finally {
    busyId.value = null;
  }
}

onBeforeUnmount(() => {
  controller?.abort();
  controller = null;
  shares.value = [];
});

void load();
</script>

<template>
  <div class="detail-fields">
    <p v-if="error" class="form-error">{{ error }}</p>
    <p v-else-if="!loaded" class="inline-note">正在載入分享連結…</p>
    <template v-else>
      <div v-for="share in shares" :key="share.id" class="wide">
        <p>
          {{ share.label || (share.folder ? '資料夾分享' : '影片分享') }} · {{ share.status }}<template v-if="share.expiresAt"> · 到期 {{ clock.format(share.expiresAt) }}</template>
        </p>
        <button
          v-if="!share.revokedAt"
          type="button"
          class="button text small subtle-danger"
          :disabled="busyId !== null"
          @click="revoke(share)"
        >撤銷分享</button>
      </div>
      <p v-if="!shares.length" class="inline-note">此帳號沒有分享連結。</p>
    </template>
  </div>
</template>
