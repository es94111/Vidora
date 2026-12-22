/**
 * 逐字稿 AI 校正的輪數選擇。
 *
 * 輪數是上限，不是一定要跑完的次數：伺服器每一輪都會再找一次可以改的地方，
 * 找不到就提早停止。`VIDORA_AI_CORRECTION_PASSES` 決定沒有指定時用幾輪。
 */
export const MAX_CORRECTION_PASSES = 7;

/** 選單裡的一個選項；選到時，下方用一句話說明它會做什麼。 */
export interface Choice<T extends string | number = number> {
  value: T;
  label: string;
  hint: string;
}

const CHOICES: readonly Choice[] = [
  { value: 7, label: "最高品質", hint: "最多校正 7 輪，找不到可以再改的地方就提早停止。" },
  { value: 3, label: "標準", hint: "最多校正 3 輪，完成得比較快。" },
  { value: 1, label: "快速", hint: "只校正 1 輪。" },
  { value: 0, label: "不校正", hint: "保留語音辨識的原始文字，之後仍可再校正。" },
];

export function defaultCorrectionPasses(deployment: number | null | undefined): number {
  return typeof deployment === "number" && Number.isInteger(deployment)
    && deployment >= 0 && deployment <= MAX_CORRECTION_PASSES
    ? deployment
    : MAX_CORRECTION_PASSES;
}

/** 部署的預設輪數不在四個選項裡時，也要能選到。 */
export function correctionChoices(deployment: number | null | undefined): readonly Choice[] {
  const value = defaultCorrectionPasses(deployment);
  if (CHOICES.some((choice) => choice.value === value)) return CHOICES;
  return [...CHOICES, { value, label: `${value} 輪（網站預設）`, hint: `最多校正 ${value} 輪，找不到可以再改的地方就提早停止。` }]
    .sort((a, b) => b.value - a.value);
}
