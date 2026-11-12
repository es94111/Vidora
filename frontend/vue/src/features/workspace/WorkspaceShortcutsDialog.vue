<script setup lang="ts">
import BaseDialog from "../../components/BaseDialog.vue";

withDefaults(defineProps<{ open: boolean }>(), { open: false });
const emit = defineEmits<{ "request-close": [] }>();
</script>

<template>
  <BaseDialog :open="open" label="鍵盤快捷鍵" @request-close="emit('request-close')">
    <div class="workspace-shortcut-list">
      <section aria-labelledby="workspaceShortcutPlayerHeading">
        <h3 id="workspaceShortcutPlayerHeading">播放器</h3>
        <dl>
          <div><dt><kbd>Space</kbd> / <kbd>K</kbd></dt><dd>播放或暫停</dd></div>
          <div><dt><kbd>J</kbd> / <kbd>←</kbd></dt><dd>向後搜尋</dd></div>
          <div><dt><kbd>L</kbd> / <kbd>→</kbd></dt><dd>向前搜尋</dd></div>
          <div><dt><kbd>0</kbd>–<kbd>9</kbd></dt><dd>跳至影片的 0%–90%</dd></div>
          <div><dt><kbd>M</kbd></dt><dd>切換靜音</dd></div>
          <div><dt><kbd>F</kbd></dt><dd>切換全螢幕</dd></div>
          <div><dt><kbd>,</kbd> / <kbd>&lt;</kbd></dt><dd>降低播放速度</dd></div>
          <div><dt><kbd>.</kbd> / <kbd>&gt;</kbd></dt><dd>提高播放速度</dd></div>
        </dl>
      </section>
      <section aria-labelledby="workspaceShortcutNavigationHeading">
        <h3 id="workspaceShortcutNavigationHeading">工作區</h3>
        <dl>
          <div><dt><kbd>/</kbd></dt><dd>聚焦影片庫搜尋</dd></div>
          <div><dt><kbd>?</kbd></dt><dd>開啟此快捷鍵說明</dd></div>
        </dl>
      </section>
      <p class="workspace-settings-help">輸入文字、使用 IME、操作播放器控制項或開啟對話框時，播放快捷鍵不會觸發。</p>
    </div>
  </BaseDialog>
</template>
