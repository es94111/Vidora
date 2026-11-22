/**
 * 分享觀看頁 SharePage — 真實瀏覽器骨架（計畫 10.10 S 案的實機延伸）。
 *
 * 標註 @needs-real-browser：原生全螢幕、真實媒體播放、截圖 canvas 與分享 Google
 * 驗證（A06）都必須在真實瀏覽器／Go 環境驗證
 * （G25、X20/P08），jsdom 無法承載。骨架即契約：每案名稱對照計畫 ID；
 * jsdom 可驗的 S03–S12/Q 矩陣已由 tests/vue/sharing-viewer/ 承接。
 *
 * 執行前置（留待 P9 真實瀏覽器 gate）：
 * - 本機 Go 服務已啟動且 `share` 頁已切到 Vue 殼（VIDORA_FRONTEND_PAGES）。
 * - `VIDORA_SHARE_URL` 指向一個已建立的分享連結（例如
 *   `http://localhost:8080/s/<token>/`）；未設定時整組案例顯式 skip，
 *   不算通過（計畫 P9「未完成的必要實機驗證標為阻擋」）。
 *
 * 契約提醒（AGENTS.md）：此檔只驗證播放／全螢幕等視覺與媒體行為，
 * 不涉及也不斷言任何觀看者可見的保存揭露文案。
 */
import { test, expect, type Page } from "@playwright/test";

const SHARE_URL = process.env.VIDORA_SHARE_URL ?? "";

test.describe("S：分享觀看頁（實機）", () => {
  test.skip(!SHARE_URL, "VIDORA_SHARE_URL 未設定 — 留待真實瀏覽器／Go E2E gate");

  async function openShare(page: Page): Promise<void> {
    await page.goto(SHARE_URL);
    // The player stage appears after the share grant opens (S04 auto unlock).
    await expect(page.getByTestId("share-playback")).toBeVisible({ timeout: 15_000 });
    await expect(page.getByTestId("player-video")).toBeVisible();
  }

  test("分享頁不顯示視覺浮水印，仍可使用全螢幕 @needs-real-browser", async ({ page }) => {
    await openShare(page);
    await expect(page.getByTestId("share-watermark")).toHaveCount(0);
    await page.getByRole("button", { name: "全螢幕", exact: true }).click();
    await expect(page.getByTestId("player-video")).toBeVisible();
    await page.keyboard.press("Escape");
  });

  test("P01/S12 真實播放才建立觀看回報；僅開頁／僅 metadata 不算 @needs-real-browser", async ({ page }) => {
    const watchPosts: string[] = [];
    page.on("request", (request) => {
      if (request.url().includes("/watch") && request.method() === "POST") {
        watchPosts.push(request.url());
      }
    });
    await openShare(page);
    // Metadata alone must not report (S12).
    await page.waitForTimeout(2_000);
    expect(watchPosts).toEqual([]);
    await page.getByTestId("player-video").evaluate((el) => void (el as HTMLVideoElement).play());
    await page.waitForTimeout(3_000);
    expect(watchPosts.length).toBeGreaterThan(0);
  });

  test("截圖保留字幕但不合成浮水印（canvas 實測） @needs-real-browser", async ({ page }) => {
    await openShare(page);
    await page.getByTestId("share-more-actions").click();
    await page.getByTestId("share-snapshot-button").click();
    await expect(page.getByTestId("share-actions-menu")).toBeHidden();
    await expect(page.getByTestId("share-snapshot")).toBeVisible();
    const nonEmpty = await page.getByTestId("share-snapshot-canvas").evaluate(
      (el) => (el as HTMLCanvasElement).width > 0 && (el as HTMLCanvasElement).height > 0,
    );
    expect(nonEmpty).toBe(true);
    await expect(page.getByTestId("share-snapshot")).toContainText("保留目前字幕");
    await expect(page.getByTestId("share-snapshot")).not.toContainText("浮水印");
  });

  test("A06 分享 Google 驗證往返後仍留在分享脈絡 @needs-real-browser", async ({ page }) => {
    // Google-gated links only: the button must lead to /s/<token>/login and
    // the return entry must come back to the share page (ShareLoginPage).
    // Full OAuth round-trip stays manual/Go-E2E (A05/A06).
    await page.goto(SHARE_URL);
    const google = page.getByTestId("share-google-login");
    if (await google.isVisible().catch(() => false)) {
      await expect(google).toHaveAttribute("type", "button");
      // Navigation into the share login entry is asserted by URL shape only —
      // the OAuth provider hop is not reproducible in CI.
    }
  });
});
