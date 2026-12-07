import { afterEach, describe, expect, it, vi } from "vitest";
import { mountReadingVoiceSettings } from "../../../frontend/src/reading-voice-settings";

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

describe("shared reading voice settings", () => {
  it("keeps keyboard focus in the dialog while preview audio loads and restores it after playback starts", async () => {
    let finishPreview!: (response: Response) => void;
    const preview = new Promise<Response>((resolve) => { finishPreview = resolve; });
    const fetch = vi.fn<(path: string, options: RequestInit) => Promise<Response>>()
      .mockResolvedValueOnce(Response.json({
        presets: [{ voice_id: "CaseSensitiveID", label: "測試音色" }],
        default_voice_id: "",
      }))
      .mockReturnValueOnce(preview);
    vi.stubGlobal("fetch", fetch);
    const revoke = vi.fn();
    vi.stubGlobal("URL", class extends URL {
      static override createObjectURL = vi.fn().mockReturnValue("blob:preview");
      static override revokeObjectURL = revoke;
    });
    const play = vi.spyOn(HTMLMediaElement.prototype, "play").mockResolvedValue();
    vi.spyOn(HTMLMediaElement.prototype, "pause").mockImplementation(() => {});
    const container = document.body.appendChild(document.createElement("div"));
    const controller = new AbortController();
    try {
      mountReadingVoiceSettings(container, controller.signal);
      await vi.waitFor(() => expect(container.querySelector('button[aria-label="試聽：測試音色"]')).not.toBeNull());
      const button = container.querySelector<HTMLButtonElement>('button[aria-label="試聽：測試音色"]')!;
      expect(fetch).toHaveBeenCalledTimes(1);
      button.focus();
      button.click();
      expect(document.activeElement).toBe(container.querySelector('[role="status"]'));
      expect(fetch.mock.calls[1]?.[0]).toBe("/api/user/reading-voice-preview");
      expect(fetch.mock.calls[1]?.[1]).toMatchObject({ method: "POST", body: '{"voice_id":"CaseSensitiveID"}' });
      finishPreview(new Response(new Blob(["audio"]), { headers: { "Content-Type": "audio/mpeg" } }));
      await vi.waitFor(() => expect(play).toHaveBeenCalledOnce());
      expect(document.activeElement).toBe(button);
      expect(container.querySelector("audio")?.hidden).toBe(false);
      controller.abort();
      expect(revoke).toHaveBeenCalledWith("blob:preview");
    } finally {
      controller.abort();
      container.remove();
    }
  });
});
