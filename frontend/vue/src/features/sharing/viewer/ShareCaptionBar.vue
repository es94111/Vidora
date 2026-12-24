<script setup lang="ts">
/**
 * ShareCaptionBar — share.html:130-140 (the viewer caption mode/format bar,
 * S10/X26).
 *
 * Mode segments (無/中文/雙語) and the VTT/ASS presentation toggle are the
 * viewer's own display preferences; changes go through the X26-scoped
 * preference store (per share×video) and never touch the owner's data
 * (share.ts:802-811). The owner's *content* editor is intentionally not part
 * of this page — this bar only switches presentation.
 */
import type { CaptionPreferenceStore } from "./captionPreferences";
import CaptionDisplayBar from "../../captions/CaptionDisplayBar.vue";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

defineProps<{
  prefs: CaptionPreferenceStore;
  visible: boolean;
  styleExpanded: boolean;
  chineseOnly: boolean;
}>();
const emit = defineEmits<{
  "mode-change": [mode: string];
  "format-change": [format: string];
  "open-style": [event: MouseEvent];
}>();
</script>

<template>
  <CaptionDisplayBar
    v-if="visible"
    :mode="prefs.mode()"
    :format="prefs.format()"
    :format-title="SHARE_VIEWER_COPY.captionFormatTitle"
    :chinese-only="chineseOnly"
    :style-expanded="styleExpanded"
    style-controls="shareDock"
    data-testid="share-caption-bar"
    @mode-change="emit('mode-change', $event)"
    @format-change="emit('format-change', $event)"
    @open-style="emit('open-style', $event)"
  />
</template>
