<script setup lang="ts">
/**
 * RolesPanel — 管理角色 (admin.ts:3413-3426 renderRoles): static role
 * matrix, no fetch (roles get no page state in the legacy either).
 */
import { computed, type ComputedRef } from "vue";
import AdminTable from "../AdminTable.vue";
import { usePanelContext } from "../../panel";
import { ROLE_LABELS } from "../../sections";
import type { AdminTableModel } from "../../rowModel";

const { store } = usePanelContext();

const tableModel: ComputedRef<AdminTableModel> = computed(() => ({
  caption: "管理角色權限矩陣",
  headers: ["角色", "環境變數", "權限範圍"],
  rows: [
    {
      key: "admin",
      cells: [
        { kind: "text", text: "完整管理員" },
        { kind: "text", text: "VIDORA_ADMIN_EMAILS", mono: true },
        { kind: "text", text: "全部功能，包括金鑰、系統設定、備份、單價、預算與 CSV 匯出。" },
      ],
    },
    {
      key: "operator",
      cells: [
        { kind: "text", text: "營運管理" },
        { kind: "text", text: "VIDORA_OPERATOR_EMAILS", mono: true },
        { kind: "text", text: "檢視報表；管理一般使用者、工作、錯誤及確認告警。不得修改部署角色、金鑰或系統設定，不能匯出 CSV。" },
      ],
    },
    {
      key: "viewer",
      cells: [
        { kind: "text", text: "唯讀檢視" },
        { kind: "text", text: "VIDORA_VIEWER_EMAILS", mono: true },
        { kind: "text", text: "檢視報表與遮蔽紀錄；不得修改資料、確認告警、取得金鑰或匯出 CSV。" },
      ],
    },
  ],
}));

const currentRole: ComputedRef<string> = computed(() => ROLE_LABELS[store.session?.adminRole ?? ""] || "未授權");
</script>

<template>
  <section class="panel">
    <div class="panel-heading">
      <div>
        <h2>部署授權與權限範圍</h2>
        <p>目前角色：{{ currentRole }}</p>
      </div>
    </div>
    <AdminTable :model="tableModel" :heading-for="(label) => label" :display-value="(value) => value" />
    <p class="inline-note">使用逗號分隔 Google 電子郵件；重複授權依完整管理員 → 營運 → 唯讀優先。修改部署環境並重啟後，每個 API 即時重新判斷角色。角色移除不等於刪除帳號；一般使用者授權仍依允許清單與帳號狀態判斷。</p>
  </section>
</template>
