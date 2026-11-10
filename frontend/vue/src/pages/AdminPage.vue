<script setup lang="ts">
/**
 * AdminPage — the /admin page composition (W12/W13): one AdminShell plus
 * the legacy admin.css semantics (copied to features/admin/admin.css).
 */
import AdminShell from "../features/admin/components/AdminShell.vue";
</script>

<template>
  <main data-vidora-page="admin">
    <AdminShell />
  </main>
</template>

<style src="../features/admin/admin.css"></style>
