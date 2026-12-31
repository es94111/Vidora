<script setup lang="ts">
/** The Mac transcription service's models: the main one, voting, and the two that check it. */
import { computed } from "vue";
import { MAC_MODELS, macModelLabel, pickMacModel, type MacChoice, type MacVoting } from "../../macSpeech";

const props = defineProps<{
  choice: MacChoice;
  /** The models the Mac reported, or null while nobody asked it. */
  installed: string[] | null;
  status: string;
  statusError: boolean;
  disabled: boolean;
}>();
const emit = defineEmits<{ change: [choice: MacChoice]; check: [] }>();

const options = computed(() => {
  const ids = new Set([...MAC_MODELS.map((model) => model.id), ...(props.installed ?? []), props.choice.main, props.choice.second, props.choice.third]);
  ids.delete("");
  return [...ids].map((id) => ({
    id,
    label: `${macModelLabel(id)}${props.installed && !props.installed.includes(id) ? "（這台 Mac 沒有安裝）" : ""}`,
  }));
});

function pick(place: "main" | "second" | "third", event: Event): void {
  emit("change", pickMacModel(props.choice, place, (event.target as HTMLSelectElement).value));
}

function setVoting(event: Event): void {
  emit("change", { ...props.choice, voting: (event.target as HTMLSelectElement).value as MacVoting });
}
</script>

<template>
  <div class="form-field">
    <button type="button" class="button secondary small" :disabled="disabled" @click="emit('check')">檢查這台 Mac 裝了哪些模型</button>
    <p class="field-help model-status" :class="{ error: statusError }" role="status" aria-live="polite">{{ status }}</p>
  </div>
  <div class="form-field">
    <label for="mac-main">主要模型</label>
    <select id="mac-main" :value="choice.main" :disabled="disabled" @change="pick('main', $event)">
      <option v-for="item in options" :key="item.id" :value="item.id">{{ item.label }}</option>
    </select>
    <p class="field-help">逐字原稿以主要模型聽到的為準。建議用 Cohere，它投票後的錯字最少，也是唯一提供逐字時間的模型。中文以外的語言固定使用 Cohere。</p>
  </div>
  <div class="form-field">
    <label for="mac-voting">投票</label>
    <select id="mac-voting" :value="choice.voting" :disabled="disabled" @change="setVoting">
      <option value="on">三個模型投票</option>
      <option value="off">不投票，只用主要模型</option>
      <option v-if="choice.voting === 'mac'" value="mac">依 Mac 上的設定</option>
    </select>
    <p class="field-help">投票時，中文會切成短句讓三個模型各聽一次。另外兩個模型寫法一致、又和主要模型不同時，才改那幾個字。比較準，但處理時間約為 6 到 7 倍。</p>
  </div>
  <template v-if="choice.voting === 'on'">
    <div v-for="[place, text] in ([['second', '第二個模型'], ['third', '第三個模型']] as const)" :key="place" class="form-field">
      <label :for="`mac-${place}`">{{ text }}</label>
      <select :id="`mac-${place}`" :value="choice[place]" :disabled="disabled" @change="pick(place, $event)">
        <option v-for="item in options.filter((option) => option.id !== choice.main)" :key="item.id" :value="item.id">{{ item.label }}</option>
      </select>
    </div>
  </template>
</template>
