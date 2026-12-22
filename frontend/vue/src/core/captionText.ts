/**
 * 原文與譯文是不是同一句話。
 *
 * 影片本來就是中文時，「譯文」只是把同一句話整理過標點與用字；兩行並排只會讓人
 * 讀兩次。播放器（frontend/src/captions.ts 的 repeatsSource）與逐字稿用同一條
 * 規則，兩邊才不會一個顯示、一個不顯示。
 */

/** 漢字與假名逐字比，其他文字以單字為單位，共用一個英文術語不會被當成同一句。 */
const SPOKEN_UNIT = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]|(?:(?![\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}])[\p{L}\p{M}\p{N}])+/gu;
const HAN = /\p{Script=Han}/u;

/** 標點、空白與全半形不算差異；字幕與段落不一定切在同一處，所以用較短的一邊去比。 */
export function repeatsSource(source: string, translation: string): boolean {
  const [shorter, longer] = [source, translation]
    .map((text): string[] => text.normalize("NFKC").toLowerCase().match(SPOKEN_UNIT) ?? [])
    .sort((left, right) => left.length - right.length);
  if (shorter.length === 0) return false;
  if (shorter.join(" ") === longer.join(" ")) return true;
  if (!shorter.some((unit) => HAN.test(unit))) return false;
  const left = [...longer];
  const shared = shorter.filter((unit) => {
    const at = left.indexOf(unit);
    if (at >= 0) left.splice(at, 1);
    return at >= 0;
  });
  return shared.length > shorter.length * 0.75;
}
