/**
 * PlayerFixture mount entry (計畫 P4 step 1). The Playwright webServer serves
 * `player-fixture.html`, which loads this module; the specs then drive the
 * fixture through its `data-testid` hooks. Requires a real browser — media
 * decode, seek/Range and fullscreen cannot run in jsdom (G25).
 */
import { createApp } from "vue";
import PlayerFixture from "./PlayerFixture.vue";

createApp(PlayerFixture).mount("#fixture-root");
