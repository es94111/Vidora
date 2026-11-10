<script setup lang="ts">
/**
 * ShareWatermark — share.html:128 + share.ts:1067-1077.
 *
 * The overlay is presentational only (aria-hidden, pointer-transparent): the
 * rotating corner/line state comes from the view model so exactly one timer
 * drives it (S09).
 */
import type { WatermarkCorner } from "./watermark";

defineProps<{
  line: string;
  corner: WatermarkCorner;
  visible: boolean;
}>();
</script>

<template>
  <div
    class="share-watermark"
    :data-corner="corner"
    :hidden="!visible"
    aria-hidden="true"
    data-testid="share-watermark"
  >{{ line }}</div>
</template>
