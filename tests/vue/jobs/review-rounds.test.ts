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
