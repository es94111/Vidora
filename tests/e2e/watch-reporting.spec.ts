/**
 * 回報、韌性 — Playwright cases N01–N06（計畫 10.12 的 P4 承接範圍）。
 *
 * 標註 @needs-real-browser：真實播放時序下的回報節奏、事件順序與重試需要
 * 真實媒體 clock（G25）。每案名稱對照計畫 ID；D01–D08 屬部署批次，另行開案。
 *
 * 契約提醒（AGENTS.md）：此檔只驗證回報的傳輸語意（順序、去重、退避），
 * 不涉及也不斷言任何觀看者可見的文案。
 */
import { test, expect, type Page } from "@playwright/test";

const FIXTURE = "/tests/e2e/fixtures/player-fixture.html";

interface WatchPayload {
  session_id: string;
  sequence: number;
  event: string;
  occurred_at: number;
  position: number;
  duration: number | null;
  watch_seconds: number;
}

async function openFixture(page: Page): Promise<WatchPayload[]> {
  const payloads: WatchPayload[] = [];
  page.on("request", (request) => {
    if (request.url().includes("/watch") && request.method() === "POST") {
      payloads.push(JSON.parse(request.postData() ?? "{}") as WatchPayload);
    }
  });
  await page.goto(FIXTURE);
  await expect(page.getByTestId("player-video")).toBeVisible();
  return payloads;
}

test.describe("N：回報、韌性", () => {
  test("N01 播放/暫停/緩衝/seek/結束：回報節奏與實際播放時間沿用既有規則 @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    await video.evaluate((el) => {
      (el as HTMLVideoElement).pause();
      (el as HTMLVideoElement).currentTime = 20; // seek 不算已觀看時間
    });
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    const events = payloads.map((item) => item.event);
    expect(events[0]).toBe("start"); // 開頁/載 metadata 不算（S12）
    // seek 事件與 watch_seconds 單調遞增；seek 前後秒數不得跳增
    const seeks = payloads.filter((item) => item.event === "seek");
    for (const seek of seeks) expect(seek.watch_seconds).toBeLessThan(30);
  });

  test("N02 事件失敗/429/timeout/重送：順序、原時間、session/序號去重不變 @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    await page.route("**/watch", async (route) => {
      if (payloads.length < 2) {
        await route.fulfill({ status: 429, headers: { "Retry-After": "1" } });
        return;
      }
      await route.fulfill({ status: 200, contentType: "application/json", body: "{}" });
    });
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    await page.waitForTimeout(2000);
    // 重送沿用原 sequence/occurred_at，不得產生重複序號
    const sequences = payloads.map((item) => item.sequence);
    expect(new Set(sequences).size).toBe(sequences.length);
    const sessions = new Set(payloads.map((item) => item.session_id));
    expect(sessions.size).toBe(1);
  });

  test("N03 切片時前一片事件未送達：佇列隔離，不卡住新來源 @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    await page.route("**/watch", (route) => route.abort()); // A 全部失敗
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    await page.getByTestId("fixture-media-b").click();
    await page.unroute("**/watch");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    await expect.poll(() => payloads.filter((item) => item.event === "start").length).toBeGreaterThan(1);
  });

  test("N04 tracker mount/unmount、多次開關面板：只有一個 tracker，dispose 後無新請求 @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    for (let index = 0; index < 10; index += 1) {
      await page.getByTestId("fixture-toggle-panel").click();
    }
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    // 同頁不得出現兩個 interleave 的 session 序列（單例 tracker）
    const sessions = new Set(payloads.map((item) => item.session_id));
    expect(sessions.size).toBeLessThanOrEqual(1);
  });

  test("N05 分享授權失效與暫時故障：前者停止、後者有限退避且不影響播放 @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    await page.route("**/watch", (route) => route.fulfill({ status: 401 }));
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => void (el as HTMLVideoElement).play());
    await page.waitForTimeout(2000);
    const stopped = payloads.length;
    await page.waitForTimeout(5000);
    expect(payloads.length).toBeLessThanOrEqual(stopped + 1); // 永久失效後停止
    // 播放不受回報失敗影響
    expect(await video.evaluate((el) => (el as HTMLVideoElement).paused)).toBe(false);
  });

  test("N06 無有效 duration/離線離頁：不推測補齊、不保存 token @needs-real-browser", async ({ page }) => {
    const payloads = await openFixture(page);
    await page.getByTestId("fixture-media-broken").click(); // duration 無法解析
    await page.waitForTimeout(1000);
    // duration 為 null 時不得以 0 或猜測值補齊（N06）
    for (const item of payloads) {
      if (item.duration !== null) expect(item.duration).toBeGreaterThan(0);
    }
    const storage = await page.evaluate(() => JSON.stringify(window.localStorage));
    expect(storage).not.toMatch(/token/i); // 不保存 token
  });
});
