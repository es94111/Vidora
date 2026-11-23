import { mount } from "@vue/test-utils";
import { createPinia } from "pinia";
import { afterEach, describe, expect, it, vi } from "vitest";
import { useAskStore } from "@/stores/ask";
import AskAnswerBody from "@/features/ask/AskAnswerBody.vue";
import ShareAskAnswerBody from "@/features/sharing/viewer/ShareAskAnswerBody.vue";

function renderAnswer(surface: "workspace" | "share", content: string) {
  const seek = vi.fn();
  const props = { content, durationMs: 120_000 };
  if (surface === "share") {
    return { seek, wrapper: mount(ShareAskAnswerBody, { props: { ...props, onSeek: seek } }) };
  }
  const pinia = createPinia();
  useAskStore(pinia).setSeekHandler(seek);
  return { seek, wrapper: mount(AskAnswerBody, { props, global: { plugins: [pinia] } }) };
}

afterEach(() => vi.unstubAllGlobals());

describe.each(["workspace", "share"] as const)("%s Ask AI formulas", (surface) => {
  it("typesets fraction, scripts, root and matrix, and keeps the video moment clickable", async () => {
    vi.stubGlobal("MathMLElement", class {});
    const { seek, wrapper } = renderAnswer(surface, [
      "第一行",
      String.raw`第二行 \(\frac{x_1}{y^2}\)，在 01:14。`,
      String.raw`\[\sqrt{x}\]`,
      "$$",
      String.raw`\begin{pmatrix}1 & 2 \\ 3 & 4\end{pmatrix}`,
      "$$",
    ].join("\n"));
    await vi.dynamicImportSettled();
    expect(wrapper.find("p math mfrac msub").exists()).toBe(true);
    expect(wrapper.find("p math mfrac msup").exists()).toBe(true);
    expect(wrapper.find("math[display='block'] msqrt").exists()).toBe(true);
    expect(wrapper.findAll("math[display='block'] mtable mtr")).toHaveLength(2);
    expect(wrapper.find("p").text()).toContain("第二行");
    await wrapper.get("button").trigger("click");
    expect(seek).toHaveBeenCalledWith(74_000);
    wrapper.unmount();
  });

  it("keeps invalid TeX and browsers without MathML readable as literal text", async () => {
    vi.stubGlobal("MathMLElement", class {});
    const invalid = String.raw`\(\frac{a}\)`;
    const rendered = renderAnswer(surface, invalid).wrapper;
    await vi.dynamicImportSettled();
    expect(rendered.find("math").exists()).toBe(false);
    expect(rendered.text()).toBe(invalid);
    rendered.unmount();

    vi.stubGlobal("MathMLElement", undefined);
    const original = String.raw`\(\frac{a}{b}\)`;
    const fallback = renderAnswer(surface, original).wrapper;
    expect(fallback.find("math").exists()).toBe(false);
    expect(fallback.text()).toBe(original);
    fallback.unmount();
  });

  it("keeps model-controlled links and markup outside the formula DOM", async () => {
    vi.stubGlobal("MathMLElement", class {});
    const { wrapper } = renderAnswer(surface, String.raw`\(\href{https://example.test}{x}\) <img src=x>`);
    await vi.dynamicImportSettled();
    expect(wrapper.find("a, math [href], img").exists()).toBe(false);
    expect(wrapper.text()).toContain("<img src=x>");
    wrapper.unmount();
  });
});
