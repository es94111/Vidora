<script setup lang="ts">
/**
 * ServiceTestBody — admin.ts:2113-2200 testService / testTranscription:
 * runs one connection or transcription inference test and renders the
 * legacy verdict copy.
 *
 * M04: the request is cancellable (abort = 已取消, never an alarm, G22) and
 * the result renders separately from the capability list; a chat test
 * explains that it sends a SAY HI inference (counted in usage), a
 * transcription test states 音訊與逐字稿均不會保存. Duplicate runs are
 * impossible: exactly one request starts on mount.
 */
import { onBeforeUnmount, ref, type Ref } from "vue";
import { usePanelContext } from "../../panel";
import { isCancelled } from "../../../../api/errors";
import { duration, number } from "../../format";

const props = defineProps<{
  serviceId: string;
  mode: "test" | "transcription";
  /** Transcription sample (kept in memory only; never stored, X16). */
  file?: Blob | null;
  fileName?: string;
  extension?: string;
}>();

const { ui, errorMessage } = usePanelContext();

const output: Ref<string> = ref("");
const running = ref(true);
const failed = ref(false);
let controller: AbortController | null = null;

function cancel(): void {
  controller?.abort();
}

async function run(): Promise<void> {
  const current = new AbortController();
  controller = current;
  running.value = true;
  output.value = props.mode === "test" ? "正在讀取模型清單並送出 SAY HI 測試推論…" : "正在使用所選模型測試音訊轉錄…";
  try {
    const result = props.mode === "test"
      ? await ui.api.testService(props.serviceId, current.signal)
      : await ui.api.testTranscription(props.serviceId, props.file ?? new Blob(), props.extension ?? "", current.signal);
    if (current.signal.aborted) return;
    if (props.mode === "test") {
      const reply = result.reply ? `\n測試回覆：${result.reply}` : "";
      output.value = `${result.ok ? "連線成功" : "連線未成功"}\n${result.message || ""}${reply}\n耗時：${duration(result.latencyMs)}\n這是連線測試，不代表實際推論品質或即時外部服務健康。`;
    } else {
      output.value = `${result.ok ? "轉錄測試成功" : "轉錄測試未成功"}\n${result.message || ""}\n耗時：${duration(result.latencyMs)} · 字元：${number(result.characterCount)} · 片段：${number(result.segmentCount)}`;
    }
    failed.value = result.ok === false;
  } catch (cause) {
    if (current.signal.aborted || isCancelled(cause)) {
      output.value = "已取消。";
      return;
    }
    failed.value = true;
    output.value = errorMessage(cause);
  } finally {
    running.value = false;
  }
}

onBeforeUnmount(() => {
  controller?.abort();
  controller = null;
});

void run();
</script>

<template>
  <div>
    <p class="test-result" :class="{ error: failed }" style="white-space: pre-line">{{ output }}</p>
    <button v-if="running" type="button" class="button secondary small" @click="cancel">取消測試</button>
  </div>
</template>
