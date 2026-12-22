<script setup lang="ts">
/** 逐字稿 AI 校正要做幾輪；預設跟著網站設定，通常是最高品質。 */
import { computed } from "vue";
import { correctionChoices } from "../../core/correction";
import { useSessionStore } from "../../stores/session";
import ChoiceField from "./ChoiceField.vue";

const props = withDefaults(defineProps<{ disabled?: boolean; allowOff?: boolean }>(), { allowOff: true });
const passes = defineModel<number>({ required: true });

const session = useSessionStore();
const choices = computed(() => correctionChoices(session.capabilities?.correctionPasses)
  .filter((choice) => props.allowOff || choice.value > 0));
</script>

<template>
  <ChoiceField v-model="passes" label="逐字稿校正" :choices="choices" :disabled="disabled" test-id="correction-passes" />
</template>
