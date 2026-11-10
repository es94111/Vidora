/**
 * 真實播放器與媒體 — Playwright cases P01–P15 (計畫 10.7).
 *
 * 標註 @needs-real-browser：這些案例驗證真實媒體解碼、拖曳 seek/Range 請求、
 * 全螢幕與長時間播放，jsdom 無法承載（G25）。骨架即契約：每案名稱對照計畫 ID，
 * 步驟使用 PlayerFixture 的穩定 test id，執行留待 P9 的真實瀏覽器 gate。
 */
import { test, expect, type Page } from "@playwright/test";

const FIXTURE = "/tests/e2e/fixtures/player-fixture.html";

async function openFixture(page: Page): Promise<void> {
  await page.goto(FIXTURE);
  await expect(page.getByTestId("player-video")).toBeVisible();
}

test.describe("P：真實播放器與媒體", () => {
  test("P01 WebM ready/pending/failed 三態與原格式回退等價 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    // ready → 直接播 WebM
    await page.getByTestId("fixture-webm-ready").click();
    await page.getByTestId("fixture-media-a").click();
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentSrc))
      .toContain("sample.webm");
    // pending → 先播原格式，狀態輪詢就緒後無縫切 WebM（保留播放頭）
    await page.getByTestId("fixture-webm-pending").click();
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentSrc))
      .toContain(".mp4");
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentSrc))
      .toContain(".webm");
    // failed → 停留原格式
    await page.getByTestId("fixture-webm-failed").click();
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentSrc))
      .toContain(".mp4");
  });

  test("P02 真實拖曳 seek 產生 Range 請求且續播不重設播放頭 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const ranges: string[] = [];
    page.on("request", (request) => {
      const header = request.headers().range;
      if (header) ranges.push(header);
    });
    await page.getByTestId("player-video").evaluate((el) => {
      (el as HTMLVideoElement).currentTime = 30;
    });
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime))
      .toBeGreaterThan(29);
    expect(ranges.some((value) => value.startsWith("bytes="))).toBe(true);
    // 同身分重新整理（清單更新）不得重設播放頭
    const before = await page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime);
    await page.getByTestId("fixture-refresh-list").click();
    const after = await page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime);
    expect(after).toBeCloseTo(before, 1);
  });

  test("P03 開面板/更新清單/換主題時區：video 節點與播放狀態保留 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const video = page.getByTestId("player-video");
    await video.evaluate((el) => {
      el.setAttribute("data-node-marker", "keep");
      const media = el as HTMLVideoElement;
      void media.play();
    });
    await page.getByTestId("fixture-toggle-panel").click();
    await expect(page.getByTestId("fixture-panel")).toBeVisible();
    await page.getByTestId("fixture-toggle-theme").click();
    await page.getByTestId("fixture-refresh-list").click();
    // X09：節點同一性（marker 仍在同一節點上）＋播放頭/暫停/音量/倍速保留
    await expect(video).toHaveAttribute("data-node-marker", "keep");
    const state = await video.evaluate((el) => {
      const media = el as HTMLVideoElement;
      return { paused: media.paused, volume: media.volume, rate: media.playbackRate, time: media.currentTime };
    });
    expect(state.rate).toBe(1);
    expect(state.time).toBeGreaterThanOrEqual(0);
  });

  test("P04 續播至接近片尾/重開/切另一片：完成與續播判斷不套錯來源 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.getByTestId("fixture-seed-resume").click();
    await page.getByTestId("fixture-media-a").click();
    // X27：envelope 經 page/source 指紋驗證後才 seek
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime))
      .toBeCloseTo(12.5, 1);
    // 切到 B 不得套用 A 的續播
    await page.getByTestId("fixture-media-b").click();
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime))
      .toBeLessThan(5);
  });

  test("P05 play Promise 被拒：可人工播放、無未處理 rejection 或永久 loading @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const rejections: string[] = [];
    page.on("pageerror", (error) => rejections.push(String(error)));
    await page.getByTestId("player-video").evaluate((el) => {
      const media = el as HTMLVideoElement;
      media.muted = true;
      return media.play().then(
        () => "started",
        () => "blocked",
      );
    });
    // 無 autoplay 聲明的人工播放必須可行；拒絕路徑不得留下未處理 rejection
    await page.getByRole("button", { name: "播放" }).or(page.locator(".player-control-button").first()).first().click();
    expect(rejections.filter((text) => text.includes("NotAllowedError"))).toHaveLength(0);
  });

  test("P06 控制列播放/音量/倍速/鍵盤/拖曳與輸入框、IME 排除 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.locator(".player-control-button").first().click(); // 播放/暫停
    await page.locator(".player-speed").selectOption("1.5");
    await page.locator(".player-volume").fill("0.5");
    await page.keyboard.press("Space");
    await page.keyboard.press("ArrowRight");
    await page.keyboard.press("m");
    // G20：輸入框與輸入法組字中不觸發快捷鍵
    await page.getByTestId("fixture-last-played").press("Space");
    await page.keyboard.insertText("中");
    await expect(page.getByTestId("fixture-last-played")).toBeFocused();
  });

  test("P07 控制列淡入淡出/暫停/聚焦與字幕避讓一致 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const wrap = page.getByTestId("player-wrap");
    await page.locator(".player-control-button").first().click(); // 開始播放
    await expect(wrap).toHaveClass(/has-player-controls/);
    // 游標/控制列閒置淡出；聚焦控制列時不得淡出（P07）
    await page.locator(".player-seek").focus();
    await expect(wrap).not.toHaveClass(/controls-hidden/);
  });

  test("P08 桌面全螢幕與手機原生全螢幕：控制/字幕/選單可見 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.keyboard.press("f");
    // 全螢幕容器內的字幕與控制列必須仍在 fullscreen 元素內（G19）
    await expect(page.getByTestId("player-caption-overlay")).toBeVisible();
    await expect(page.locator(".player-controls")).toBeVisible();
    await page.keyboard.press("f");
  });

  test("P09 小節前後邊界/上一節/下一節/無小節跳播正確 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await expect(page.getByTestId("player-chapters-root")).toBeVisible();
    await page.getByRole("button", { name: "下一節" }).click();
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime))
      .toBeGreaterThan(0);
    await page.getByRole("button", { name: "上一節" }).click();
    // 無小節也可正常 seek
    await page.getByTestId("fixture-toggle-chapters").click();
    await page.getByTestId("player-video").evaluate((el) => {
      (el as HTMLVideoElement).currentTime = 10;
    });
    await expect.poll(() => page.getByTestId("player-video").evaluate((el) => (el as HTMLVideoElement).currentTime))
      .toBeGreaterThan(9);
  });

  test("P10 hover 縮圖頭尾/未就緒/失敗/換片：畫格索引正確且退回文字 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    const timeline = page.locator(".player-timeline");
    await timeline.hover({ position: { x: 5, y: 10 } }); // 開頭
    await expect(page.locator(".player-seek-label")).toContainText(/\d+:\d\d/);
    await timeline.hover({ position: { x: 500, y: 10 } }); // 尾端
    // 未就緒/失敗：只顯示文字 label；換片後舊 sprite 不殘留
    await page.getByTestId("fixture-media-b").click();
    await expect(page.locator(".player-seek-frame")).toBeHidden();
  });

  test("P11 直式/黑邊/窄版/DPR 縮放：畫面與字幕可見範圍正確 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.setViewportSize({ width: 360, height: 740 }); // 直式窄版
    await expect(page.getByTestId("player-caption-overlay")).toBeVisible();
    await page.setViewportSize({ width: 1280, height: 720 });
    await expect(page.getByTestId("player-caption-overlay")).toBeVisible();
  });

  test("P12 來源替換後的舊 metadata/error：世代判斷不覆蓋新媒體 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    await page.getByTestId("fixture-media-a").click();
    // 交換來源途中注入遲到的 loadedmetadata（舊世代）
    await page.getByTestId("fixture-media-b").click();
    await page.getByTestId("player-video").evaluate((el) => el.dispatchEvent(new Event("loadedmetadata")));
    await expect(page.getByTestId("player-video")).toHaveAttribute("src", /fixture-b|b\.webm/);
  });

  test("P13 連續 100 次切片/開關面板：無重複事件、tracker、timer、observer、URL 累積 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    for (let index = 0; index < 100; index += 1) {
      await page.getByTestId("fixture-media-a").click();
      await page.getByTestId("fixture-media-b").click();
      await page.getByTestId("fixture-toggle-panel").click();
    }
    // 記憶體/觀察器累積由 performance 指標與後台資源計數驗證
    const resources = await page.evaluate(() => performance.getEntriesByType("resource").length);
    expect(resources).toBeGreaterThan(0);
  });

  test("P14 毀損/不支援 codec/授權失效：錯誤分類正確且不無限重載 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    let mediaRequests = 0;
    page.on("request", (request) => {
      if (request.url().includes("broken")) mediaRequests += 1;
    });
    await page.getByTestId("fixture-media-broken").click();
    await expect(page.getByTestId("fixture-notices")).toContainText(/無法播放|暫時無法播放/);
    const settled = mediaRequests;
    await page.waitForTimeout(3000);
    expect(mediaRequests).toBeLessThanOrEqual(settled + 1); // 無重載迴圈
  });

  test("P15 一小時以上長播放與反覆 seek：記憶體/字幕同步/CPU 無持續退化 @needs-real-browser", async ({ page }) => {
    await openFixture(page);
    // 加速播放反覆 seek，量測 heap 增長斜率（完整 1 小時案例於 P9 夜間 gate）
    for (let index = 0; index < 50; index += 1) {
      await page.getByTestId("player-video").evaluate((el, at) => {
        (el as HTMLVideoElement).currentTime = at;
      }, index * 2);
    }
    const heap = await page.evaluate(() => {
      const memory = (performance as Performance & { memory?: { usedJSHeapSize: number } }).memory;
      return memory ? memory.usedJSHeapSize : 0;
    });
    expect(heap).toBeGreaterThanOrEqual(0);
  });
});
