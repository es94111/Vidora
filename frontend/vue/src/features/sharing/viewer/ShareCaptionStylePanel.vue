<script setup lang="ts">
/**
 * ShareCaptionStylePanel — share.html:201-210 (the viewer's local caption
 * style panel, S10/X26).
 *
 * The control grid is engine-owned: the classic captions engine renders the
 * server style schema (X19) into the hand-over host below (captions.ts
 * `renderControls`) and edits flow back through the page into the X26-scoped
 * preference store. The footer copy states the storage scope; 恢復分享者預設
 * clears exactly this share/video's stored adjustments (share.ts:816-821).
 * The owner's subtitle *content* editor is deliberately absent.
 */
import { ref } from "vue";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

defineProps<{ visible: boolean; enabled: boolean }>();
const emit = defineEmits<{ reset: [] }>();

/** Engine-owned leaf host (`captionsPanel` hand-over, 5.4.7/G16). */
const panelHost = ref<HTMLElement | null>(null);

defineExpose({ panelHost });
</script>

<template>
  <section
    class="settings-card card"
    role="tabpanel"
    :hidden="!visible"
    data-testid="share-caption-settings"
  >
    <fieldset id="shareCaptionFields" :disabled="!enabled">
      <legend>{{ SHARE_VIEWER_COPY.captionStyleLegend }}</legend>
      <div id="shareCaptionStylePanel" ref="panelHost" data-testid="share-caption-style-host"></div>
      <div class="settings-footer">
        <p class="share-caption-help">{{ SHARE_VIEWER_COPY.captionStyleHelp }}</p>
        <button
          id="shareResetSettings"
          class="text-button"
          type="button"
          :disabled="!enabled"
          data-testid="share-caption-reset"
          @click="emit('reset')"
        >{{ SHARE_VIEWER_COPY.captionStyleReset }}</button>
      </div>
    </fieldset>
  </section>
</template>
