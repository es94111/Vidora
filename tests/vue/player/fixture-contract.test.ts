/**
 * PlayerFixture contract smoke (計畫 P4 step 1): the real-browser fixture page
 * must compile and expose exactly the test ids the P01–P15/C01–C08/N01–N06
 * Playwright specs drive. jsdom only mounts it — media behaviour stays with
 * the @needs-real-browser specs (G25).
 */
import { afterEach, describe, expect, it } from "vitest";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";
import PlayerFixture from "../../e2e/fixtures/PlayerFixture.vue";
import { installMediaStubEnv, installTrackStubEnv, type MediaStubEnv, type TrackStubEnv } from "./helpers";
import "../../../frontend/src/captions";
import "../../../frontend/src/player-controls";
import "../../../frontend/src/chapters";
import "../../../frontend/src/watch-activity";

let mediaStub: MediaStubEnv | null = null;
let trackStub: TrackStubEnv | null = null;
let fixture: VueWrapper | null = null;

afterEach(() => {
  fixture?.unmount();
  fixture = null;
  mediaStub?.restore();
  mediaStub = null;
  trackStub?.restore();
  trackStub = null;
  document.body.innerHTML = "";
});

describe("PlayerFixture test-id contract (P01–P15/C01–C08/N01–N06)", () => {
  it("mounts and exposes every test id the e2e specs rely on", async () => {
    mediaStub = installMediaStubEnv();
    trackStub = installTrackStubEnv();
    fixture = mount(PlayerFixture, { attachTo: document.body });
    await flushPromises();

    const ids = [
      "fixture-controls",
      "fixture-media-a",
      "fixture-media-b",
      "fixture-media-broken",
      "fixture-webm-ready",
      "fixture-webm-pending",
      "fixture-webm-failed",
      "fixture-toggle-panel",
      "fixture-toggle-theme",
      "fixture-refresh-list",
      "fixture-toggle-bilingual",
      "fixture-toggle-ass",
      "fixture-toggle-chapters",
      "fixture-seed-resume",
      "fixture-last-played",
      "fixture-notices",
      "player-video",
      "player-wrap",
      "player-caption-track",
      "player-caption-overlay",
      "player-caption-source",
      "player-caption-translation",
      "player-chapters-root",
    ];
    for (const id of ids) {
      expect(fixture.find(`[data-testid="${id}"]`).exists(), `missing test id: ${id}`).toBe(true);
    }
  });

  it("toggling the panel keeps the media node identity (X09 fixture path)", async () => {
    mediaStub = installMediaStubEnv();
    trackStub = installTrackStubEnv();
    fixture = mount(PlayerFixture, { attachTo: document.body });
    await flushPromises();
    const video = fixture.find("video").element;
    video.setAttribute("data-marker", "fixture");

    await fixture.get('[data-testid="fixture-toggle-panel"]').trigger("click");
    await flushPromises();
    expect(fixture.find('[data-testid="fixture-panel"]').exists()).toBe(true);
    await fixture.get('[data-testid="fixture-toggle-panel"]').trigger("click");
    await flushPromises();
    expect(fixture.find('[data-testid="fixture-panel"]').exists()).toBe(false);
    expect(fixture.find("video").element).toBe(video);
    expect(video.getAttribute("data-marker")).toBe("fixture");
  });
});
