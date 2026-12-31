/**
 * The recognisers Vidora's Mac transcription service offers, and how a service
 * stores the choice: `model` is the main one, `voters` the two that check it.
 * The names match scripts/cohere/voting.py.
 */
export const VOTERS_OFF = "off";

export interface MacModel {
  id: string;
  label: string;
}

export const MAC_MODELS: readonly MacModel[] = [
  { id: "mlx-community/cohere-transcribe-2.0-bf16", label: "Cohere Transcribe 2" },
  { id: "mlx-local/qwen3-asr-1.7b", label: "Qwen3-ASR 1.7B" },
  { id: "mlx-local/blackbear-asr", label: "BlackBear ASR（黑熊）" },
];

/** A tuned Cohere has "@" and its version at the end of the name. */
export function isMacModel(model: string): boolean {
  return MAC_MODELS.some((known) => known.id === model.split("@")[0]);
}

export function macModelLabel(model: string): string {
  const [name, version] = model.split("@");
  const label = MAC_MODELS.find((known) => known.id === name)?.label ?? model;
  return version ? `${label}（調校版 ${version.slice(0, 12)}）` : label;
}

/** "mac" leaves it to the Mac: a service saved before there was a choice here. */
export type MacVoting = "on" | "off" | "mac";

export interface MacChoice {
  main: string;
  voting: MacVoting;
  second: string;
  third: string;
}

/** Fills the two voters with models that are still free. */
function complete(choice: MacChoice, available: readonly string[]): MacChoice {
  const taken = [choice.main];
  const next = (wanted: string): string => {
    const free = wanted && !taken.includes(wanted) ? wanted : available.find((id) => !taken.includes(id)) ?? "";
    taken.push(free);
    return free;
  };
  const second = next(choice.second);
  return { ...choice, second, third: next(choice.third) };
}

export function readMacChoice(model: string, voters: string | undefined, isNew: boolean): MacChoice {
  const ids = MAC_MODELS.map((known) => known.id);
  const [second = "", third = ""] = voters && voters !== VOTERS_OFF ? voters.split(",") : [];
  const voting: MacVoting = voters === VOTERS_OFF ? "off" : voters || isNew ? "on" : "mac";
  return complete({ main: isMacModel(model) ? model : ids[0], voting, second, third }, ids);
}

/** Picks a model for one place. Whoever had it moves to the place that became free. */
export function pickMacModel(choice: MacChoice, place: "main" | "second" | "third", id: string): MacChoice {
  const next = { ...choice };
  for (const other of ["main", "second", "third"] as const) {
    if (other !== place && next[other] === id) next[other] = choice[place];
  }
  next[place] = id;
  return next;
}

export function votersOf(choice: MacChoice): string {
  if (choice.voting === "mac") return "";
  return choice.voting === "off" ? VOTERS_OFF : `${choice.second},${choice.third}`;
}

/** One line for the service list: which model leads and which two check it. */
export function macServiceSummary(model: string, voters: string | undefined): string {
  const main = `主要 ${macModelLabel(model)}`;
  if (voters === VOTERS_OFF) return `${main} · 不投票`;
  if (!voters) return `${main} · 投票依 Mac 上的設定`;
  return `${main} · 投票 ${voters.split(",").map(macModelLabel).join("、")}`;
}
