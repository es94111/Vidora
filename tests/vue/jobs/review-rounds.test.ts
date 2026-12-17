import { mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import ReviewRounds from "../../../frontend/vue/src/features/jobs/ReviewRounds.vue";

it("keeps extra AI reviews opt-in and emits a numeric count", async () => {
  const wrapper = mount(ReviewRounds, { props: { subject: "翻譯", modelValue: 0 } });
  const select = wrapper.get("select");
  expect(select.element.value).toBe("0");
  expect(wrapper.text()).toContain("AI 用量");
  await select.setValue("2");
  expect(wrapper.emitted("update:modelValue")).toEqual([[2]]);
  await wrapper.setProps({ disabled: true });
  expect(select.element.disabled).toBe(true);
});

it("mounts independent native selectors on the legacy workspace", async () => {
  const root = document.createElement("div");
  root.innerHTML = '<div data-review-select="jobReviewRounds" data-subject="翻譯"></div><div data-review-select="readingReviewRounds" data-subject="摘要"></div>';
  const { mountReviewRounds } = await import("@/entries/reviewRounds");
  await mountReviewRounds(root);
  const menu = root.querySelector<HTMLSelectElement>("#jobReviewRounds")!;
  const reading = root.querySelector<HTMLSelectElement>("#readingReviewRounds")!;
  expect(menu.options.length).toBe(3);
  menu.value = "2";
  menu.dispatchEvent(new Event("change"));
  expect(reading.value).toBe("0");
  expect(root.textContent).toContain("摘要 AI 複審");
});
