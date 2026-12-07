import { createApp, h, shallowRef } from "vue";
import { decodeAudioBackground, type AudioBackground } from "../features/player/audioBackgrounds";

function toWire(background: AudioBackground) {
  return {
    id: background.id,
    category: background.category,
    name: background.name,
    image_url: background.imageUrl,
    thumbnail_url: background.thumbnailUrl,
  };
}

/** Mount the shared picker when the legacy workspace opens an audio item. */
export async function mountAudioBackgroundPicker(host: HTMLElement, videoId: string, wire: unknown,
  signal: AbortSignal, onApplied: (background: ReturnType<typeof toWire>) => void) {
  const initial = decodeAudioBackground(wire);
  if (!initial) throw new Error("無法讀取音檔背景圖。");
  const { default: AudioBackgroundPicker } = await import("../features/player/AudioBackgroundPicker.vue");
  if (signal.aborted) return;
  const current = shallowRef(initial);
  const app = createApp({
    render: () => h(AudioBackgroundPicker, {
      videoId, current: current.value,
      onApplied(background: AudioBackground) {
        current.value = background;
        onApplied(toWire(background));
      },
    }),
  });
  app.mount(host);
  signal.addEventListener("abort", () => app.unmount(), { once: true });
}
