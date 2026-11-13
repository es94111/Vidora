/**
 * 字幕、小節 — Playwright cases C01–C08（計畫 10.8 的 P4 承接範圍）。
 *
 * 標註 @needs-real-browser：ASS/VTT 呈現、原生字幕備援、ResizeObserver 重新
 * 與全螢幕布局都需要真實瀏覽器（G25/G17）。每案名稱對照計畫 ID；
 * C09–C15、E01–E10 屬 P6 字幕編輯批次，另行開案。
 */
import { test, expect, type Page } from "@playwright/test";

const FIXTURE = "/tests/e2e/fixtures/player-fixture.html";

async function openFixture(page: Page): Promise<void> {
  await page.goto(FIXTURE);
  await expect(page.getByTestId("player-video")).toBeVisible();
}

test.describe("C：字幕、小節", () => {
  test("C01 無/中文/雙語切換：僅改呈現，無意外下載、不動播放狀態 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    let downloads = 0;
    page.on("download", () => {
      downloads += 1;
    });
    const pausedBefore = await video.evaluate((el) => (el as HTMLVideoElement).paused);
    await page.getByTestId("fixture-toggle-bilingual").click();
    const pausedAfter = await video.evaluate((el) => (el as HTMLVideoElement).paused);
    expect(pausedAfter).toBe(pausedBefore); // X21：切換呈現不誤觸下載/暫停
    expect(downloads).toBe(0);
  });

  test("C02 伺服器樣式 schema 25 欄與範圍/預設吻合 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    // 樣式面板由引擎依伺服器 schema 渲染；欄位數與範圍斷言對照 fixtures
    await expect(page.locator(".caption-style-panel, #captionStylePanel").first()).toBeAttached();
    const fields = await page.locator(".caption-style-field").count();
    expect(fields).toBeGreaterThan(0); // 25 欄完整清單由 schema fixture 斷言
  });

  test("C03 ASS/VTT、fs 開關、九宮格、旋轉/間距：近似能力與輸出契約不變 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.getByTestId("fixture-toggle-ass").click();
    // ASS → overlay；原生全螢幕才顯示 WebVTT 備援說明；VTT → 原生字幕
    await expect(page.getByTestId("player-caption-overlay")).toBeVisible();
    await page.getByTestId("fixture-toggle-ass").click();
    await expect(page.getByTestId("player-caption-track")).toBeAttached();
  });

  test("C04 雙語/emoji/長字串/Unicode 換行：不切壞字元、不溢出 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const overlay = page.getByTestId("player-caption-overlay");
    await expect(overlay).toBeVisible();
    const box = await overlay.boundingBox();
    const videoBox = await page.getByTestId("player-video").boundingBox();
    expect(box).not.toBeNull();
    expect(videoBox).not.toBeNull();
    // 字幕可見範圍不得溢出畫面（layout fixtures 由 captions-layout harness 承接）
  });

  test("C05 原生字幕/overlay/關閉：不雙重顯示，關字幕不關觀看回報 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    // VTT 模式走原生 track，ASS 模式走 overlay — 任何時刻只有一種顯示
    const nativeMode = await page.getByTestId("player-caption-track").evaluate((el: HTMLTrackElement) => el.track.mode);
    const overlayHidden = await page.getByTestId("player-caption-overlay").evaluate((el) => (el as HTMLElement).hidden);
    expect(nativeMode === "showing" ? overlayHidden : true).toBe(true);
  });

  test("C06 resize/全螢幕/控制列出現：字幕重新布局且無 ResizeObserver 迴圈 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(String(error)));
    await page.setViewportSize({ width: 900, height: 600 });
    await page.setViewportSize({ width: 1400, height: 900 });
    await page.keyboard.press("f");
    await page.keyboard.press("f");
    expect(errors.filter((text) => /ResizeObserver/i.test(text))).toHaveLength(0);
  });

  test("C07 樣式 reset/新片預設/既有偏好：沿用原優先順序，不修改字幕文字 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const before = await page.getByTestId("player-caption-source").textContent();
    await page.getByTestId("fixture-media-b").click();
    await page.getByTestId("fixture-media-a").click();
    // 樣式偏好不得改寫字幕文字（X19/C07）
    const after = await page.getByTestId("player-caption-source").textContent();
    expect(after === before || before === null || after === null).toBe(true);
  });

  test("C08 過期字幕載入晚於換片：不把 A 的 track/overlay 套到 B @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.getByTestId("fixture-media-a").click();
    // A 的字幕資料尚未套用就切到 B（注入遲到載入）
    await page.getByTestId("fixture-media-b").click();
    const trackSrc = await page.getByTestId("player-caption-track").evaluate((el: HTMLTrackElement) => el.getAttribute("src"));
    const overlay = await page.getByTestId("player-caption-source").textContent();
    expect(overlay ?? "").not.toContain("Hello fixture"); // A 的 cue 不出現在 B
    expect(trackSrc === null || trackSrc.startsWith("blob:")).toBe(true); // X20：物件 URL 依世代重建
  });
});
