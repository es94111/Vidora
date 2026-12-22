/** 學習面板的分頁與版面判斷（純函式）。 */

export type StudyTab = "transcript" | "summary" | "chapters" | "notes";
export type DockTab = StudyTab | "ask";

const STUDY_TABS: readonly StudyTab[] = ["transcript", "summary", "chapters", "notes"];

export function readStudyTab(value: string | null): StudyTab {
  return STUDY_TABS.find((tab) => tab === value) ?? "transcript";
}

/** 並排時影片至少要有的寬度；再窄就把面板放到影片下方。 */
const SIDE_BY_SIDE_WIDTH = 860;
/** 橫放的手機很矮，上下排會看不到影片，寬度夠就左右並排。 */
const SHORT_HEIGHT = 600;
const SHORT_SIDE_BY_SIDE_WIDTH = 640;

/** 學習面板要不要排在影片下方。`availableWidth` 是扣掉影片庫之後的寬度。 */
export function isStackedLayout(availableWidth: number, height: number): boolean {
  if (availableWidth >= SIDE_BY_SIDE_WIDTH) return false;
  return !(height < SHORT_HEIGHT && availableWidth >= SHORT_SIDE_BY_SIDE_WIDTH);
}
