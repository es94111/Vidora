<script setup lang="ts">
/**
 * ShareSnapshotPanel — share.html:144-149 (the screenshot figure, S09).
 *
 * The canvas is the shared capture surface (snapshot.ts draws the frame,
 * captions and watermark into it); only the visible figure is new here.
 */
import { ref } from "vue";
import type { ShareSnapshotModel } from "./snapshot";
import { SHARE_VIEWER_COPY } from "./viewerCopy";

const props = defineProps<{ snapshot: ShareSnapshotModel; canvasId: string }>();

/** The capture surface, handed to the snapshot model via the page. */
const canvasEl = ref<HTMLCanvasElement | null>(null);

defineExpose({ canvasEl });
</script>

<template>
  <figure
    class="share-snapshot card"
    :hidden="!props.snapshot.visible.value"
    aria-labelledby="shareSnapshotTime"
    data-testid="share-snapshot"
  >
    <canvas :id="props.canvasId" ref="canvasEl" :aria-label="SHARE_VIEWER_COPY.snapshotCanvasAria" data-testid="share-snapshot-canvas"></canvas>
    <figcaption id="shareSnapshotTime">{{ props.snapshot.captionText.value }}</figcaption>
    <button type="button" data-testid="share-snapshot-save" @click="props.snapshot.save()">{{ SHARE_VIEWER_COPY.snapshotSave }}</button>
    <button type="button" data-testid="share-snapshot-clear" @click="props.snapshot.clearFromFigure()">{{ SHARE_VIEWER_COPY.snapshotClear }}</button>
  </figure>
</template>
