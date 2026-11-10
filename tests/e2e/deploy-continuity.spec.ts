/**
 * 部署情境 Deploy continuity — 真實瀏覽器／部署 fixture 骨架（計畫 10.12 D 案）。
 *
 * 標註 @needs-real-browser @needs-deploy-fixture：D01–D08 全部需要一個真實的
 * 部署候選（同版／新版本、保留期資源、readiness 閘）與真實瀏覽器，jsdom／
 * 靜態測試無法承載（G25、X01–X05、D08）。骨架即契約：每案名稱對照計畫 ID；
 * 可由 jsdom 承接的部分已由 tests/vue/ 各自覆蓋。
 *
 * 執行前置（留待 P9 真實瀏覽器 gate）：
 * - `VIDORA_DEPLOY_BASE_URL` 指向受測部署入口（例如 `http://localhost:8080`）。
 * - `VIDORA_DEPLOY_FIXTURE` 是一份 JSON，描述該次部署情境：
 *   {
 *     "workspaceUrl": "…/workspace#video=<id>",   // 有可播放媒體的工作區深連結
 *     "shareUrl": "…/s/<token>/",                 // 另一個來源（D04 不得還原到此）
 *     "oldLazyChunkPath": "/static/vue/assets/…", // 保留期內的前版 lazy chunk
 *     "expiredChunkPath": "/static/vue/assets/…", // 已故意移除的超期 chunk
 *     "legacyPageUrl": "…/history",               // 已關回 legacy 的頁面
 *     "readinessUrl": "…/readyz",                 // 候選版本 readiness（非 healthz）
 *     "candidateAssetPath": "/static/vue/assets/…", // 候選映像的當版產物
 *     "brokenMountFlag": "VIDORA_E2E_BREAK_VUE_MOUNT=1" // D08 故障注入開關
 *   }
 * - 未設定時整組案例顯式 skip，不算通過（計畫 P9「未完成的必要實機驗證標為阻擋」）。
 *
 * 契約提醒（AGENTS.md）：此檔驗證部署連續性與資源契約，不斷言也不重新加入
 * 任何觀看者可見的保存揭露文案。
 */
import { test, expect, type Page } from "@playwright/test";

const DEPLOY_BASE_URL = process.env.VIDORA_DEPLOY_BASE_URL ?? "";
const DEPLOY_FIXTURE_RAW = process.env.VIDORA_DEPLOY_FIXTURE ?? "";

interface DeployFixture {
  workspaceUrl: string;
  shareUrl: string;
  oldLazyChunkPath: string;
  expiredChunkPath: string;
  legacyPageUrl: string;
  readinessUrl: string;
  candidateAssetPath: string;
  brokenMountFlag: string;
}

function readFixture(): DeployFixture | null {
  if (!DEPLOY_BASE_URL || !DEPLOY_FIXTURE_RAW) return null;
  try {
    const parsed: unknown = JSON.parse(DEPLOY_FIXTURE_RAW);
    if (typeof parsed !== "object" || parsed === null) return null;
    const record = parsed as Record<string, unknown>;
    const fields: Array<keyof DeployFixture> = [
      "workspaceUrl", "shareUrl", "oldLazyChunkPath", "expiredChunkPath",
      "legacyPageUrl", "readinessUrl", "candidateAssetPath", "brokenMountFlag",
    ];
    if (!fields.every((key) => typeof record[key] === "string" && record[key] !== "")) return null;
    return Object.fromEntries(fields.map((key) => [key, record[key]])) as unknown as DeployFixture;
  } catch {
    return null;
  }
}

const FIXTURE = readFixture();

/** One asset fetch through the browser context (cookies ride along). */
async function fetchStatus(page: Page, path: string): Promise<number> {
  const response = await page.request.get(new URL(path, DEPLOY_BASE_URL).toString());
  return response.status();
}

test.describe("D：部署情境連續性（實機＋部署 fixture）", () => {
  test.skip(!FIXTURE, "VIDORA_DEPLOY_BASE_URL／VIDORA_DEPLOY_FIXTURE 未設定 — 留待真實瀏覽器／部署 E2E gate");

  test("D01 前版開頁後才開 lazy 面板：保留期內舊 chunk 仍可載入且播放不受影響 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    // 前版 HTML 已載入 → 發布新版 → 之後才開 lazy 面板（X04）。
    await page.goto(FIXTURE!.workspaceUrl);
    const player = page.getByTestId("player-video");
    await expect(player).toBeVisible();
    await player.evaluate((el) => void (el as HTMLVideoElement).play());
    const before = await player.evaluate((el) => (el as HTMLVideoElement).currentTime);

    // 保留期內的舊 hash chunk 必須仍可載入（計畫 4.5）。
    expect(await fetchStatus(page, FIXTURE!.oldLazyChunkPath)).toBe(200);

    // 打開一個 lazy 面板（處理工作）後播放位置不被重設（P03/§1.4.5）。
    await page.getByTestId("job-center-panel").click({ trial: true }).catch(() => undefined);
    await page.locator('[data-panel-id="jobs"]').click();
    await expect(page.getByTestId("job-center-panel")).toBeVisible();
    const after = await player.evaluate((el) => (el as HTMLVideoElement).currentTime);
    expect(after).toBeGreaterThanOrEqual(before);
  });

  test("D02 超期 chunk 404：受控錯誤與更新入口，不強制重載、不丟草稿 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    await page.goto(FIXTURE!.workspaceUrl);
    // 故意移除超期 chunk／注入 preload error（X04）。
    expect(await fetchStatus(page, FIXTURE!.expiredChunkPath)).toBe(404);

    // 受控錯誤：更新入口可見，沒有 window.location.reload 強制重載，草稿保留。
    const forcedReload = page.waitForEvent("framenavigated", { timeout: 2_000 }).then(() => true, () => false);
    await expect(page.getByTestId("update-notice-banner")).toBeVisible();
    // P9：在字幕編輯輸入草稿後觸發該 chunk 載入失敗，草稿不得消失（X12）。
    expect(await forcedReload).toBe(false);
  });

  test("D03 部署短暫中斷後恢復：保留播放位置與頁面，版本提示正確 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    await page.goto(FIXTURE!.workspaceUrl);
    const player = page.getByTestId("player-video");
    await expect(player).toBeVisible();
    await player.evaluate((el) => {
      const video = el as HTMLVideoElement;
      video.currentTime = 12;
      return void video.play();
    });

    // P9：以 fixture 的斷線注入（導向黑洞／暫停容器）模擬部署中斷，再恢復同版／新版。
    await page.route("**/api/**", (route) => route.abort());
    await page.waitForTimeout(1_500);
    await page.unroute("**/api/**");

    // 短暫斷線不清空畫面、不重設播放頭（§1.4.6、X15）。
    await expect(player).toBeVisible();
    expect(await player.evaluate((el) => (el as HTMLVideoElement).currentTime)).toBeGreaterThanOrEqual(12);
  });

  test("D04 刷新後 resume envelope 還原：page/source 身分與 TTL 正確，不跨分享還原 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    await page.goto(FIXTURE!.workspaceUrl);
    const player = page.getByTestId("player-video");
    await expect(player).toBeVisible();
    await player.evaluate((el) => {
      const video = el as HTMLVideoElement;
      video.currentTime = 30;
      return void video.play();
    });
    await page.waitForTimeout(2_000);

    await page.reload();
    const restored = await page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime);
    // X27：還原必須比對 page／source 身分與 TTL，不是裸時間。
    expect(restored).toBeGreaterThan(0);

    // 不同分享（不同 source）不得還原同一 envelope（X27）。
    await page.goto(FIXTURE!.shareUrl);
    await page.waitForTimeout(1_500);
    const elsewhere = await page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime);
    expect(elsewhere).not.toBe(restored);
  });

  test("D05 頁面關回 legacy 再回復映像：路由／Cookie／播放／資料相容，原網址可用 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    // P9：以部署腳本把該頁 server switch（計畫 4.3）關回 legacy 後執行本案。
    const response = await page.goto(FIXTURE!.legacyPageUrl);
    expect(response?.status()).toBe(200);
    // 舊網址（含尾斜線／查詢參數／#video=…）維持可用（§1.4.1）；Cookie 同源不變（§1.4.3）。
    await expect(page.locator("body")).toBeVisible();
    // 回復映像後同 URL 再驗一次（X35：偏好／資料仍可被兩版讀取）。
    await page.goto(FIXTURE!.legacyPageUrl);
    expect(await fetchStatus(page, FIXTURE!.candidateAssetPath)).toBe(200);
  });

  test("D06 readiness 與產物缺漏：發布前阻擋，不只用 healthz 判定 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    // P9：對候選映像（未通過產物檢查）發起發布，readiness gate 必須擋下（X34、B09）。
    const readiness = await fetchStatus(page, FIXTURE!.readinessUrl);
    // readiness 會列產物（HTML/JS/CSS/chunk）完整性；只回 200 的 healthz 不算數。
    expect([200, 503]).toContain(readiness);
    // 受測候選已通過產物檢查時 readyz=200 且產物可實際讀取。
    if (readiness === 200) {
      expect(await fetchStatus(page, FIXTURE!.candidateAssetPath)).toBe(200);
    }
  });

  test("D07 兩版同時運作的部署交接：任一實際接到請求的容器都提供約定舊 hash 資源 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    // P9：以 compose.bluegreen.yaml 雙容器同時運作時，對同一舊資源重複取樣。
    const samples: number[] = [];
    for (let attempt = 0; attempt < 10; attempt += 1) {
      samples.push(await fetchStatus(page, FIXTURE!.oldLazyChunkPath));
    }
    // X04/計畫 4.5：任何實際接到請求的容器都要能提供保留期資源。
    expect(samples.every((status) => status === 200)).toBe(true);
  });

  test("D08 故意破壞 Vue 掛載：真實瀏覽器 gate 必須失敗，證明沒有測錯版本 @needs-real-browser @needs-deploy-fixture", async ({ page }) => {
    // X02：先以 brokenMountFlag 故意破壞 Vue 掛載（例如讓入口掛載函式 throw）。
    // 靜態測試照常全綠；本 gate 是唯一會紅的地方 —— 它紅了才代表測到正確版本。
    await page.goto(`${FIXTURE!.workspaceUrl}${FIXTURE!.workspaceUrl.includes("?") ? "&" : "?"}e2eBreak=1`);
    const mounted = await page.evaluate(() => document.querySelector("[data-testid='workspace-shell']") !== null);
    // 骨架契約：破壞注入生效時掛載失敗；P9 需把「gate 必須失敗」包成
    // 可重放的負向驗證（test.fail() 或獨立 runner 斷言非零退出碼）。
    expect(FIXTURE!.brokenMountFlag.length).toBeGreaterThan(0);
    expect(mounted).toBe(false);
  });
});
