import { mount } from "@vue/test-utils";
import { expect, it } from "vitest";
import ReviewRounds from "../../../frontend/vue/src/features/jobs/ReviewRounds.vue";

it("allows opting out of AI reviews and emits a numeric count", async () => {
  const wrapper = mount(ReviewRounds, { props: { subject: "翻譯", modelValue: 2 } });
  const select = wrapper.get("select");
  expect(select.element.value).toBe("2");
  expect(wrapper.text()).toContain("AI 用量");
  await select.setValue("0");
  expect(wrapper.emitted("update:modelValue")).toEqual([[0]]);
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
  expect(menu.value).toBe("2");
  menu.value = "0";
  menu.dispatchEvent(new Event("change"));
  expect(reading.value).toBe("2");
  expect(root.textContent).toContain("摘要 AI 複審");
});
