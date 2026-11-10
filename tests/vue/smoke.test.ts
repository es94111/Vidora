import { describe, expect, it } from "vitest";
import { mount } from "@vue/test-utils";
import { createPinia, defineStore, setActivePinia } from "pinia";
import HomePage from "../../frontend/vue/src/pages/HomePage.vue";

describe("home page root component", () => {
  it("renders the home mount marker", () => {
    const wrapper = mount(HomePage);
    expect(wrapper.find('main[data-vidora-page="home"]').exists()).toBe(true);
  });
});

describe("pinia integration", () => {
  it("creates a typed store against the pinned pinia + vue pair", () => {
    const useSmokeStore = defineStore("smoke", {
      state: (): { count: number } => ({ count: 0 }),
      actions: {
        increment(): void {
          this.count += 1;
        },
      },
    });
    setActivePinia(createPinia());
    const store = useSmokeStore();
    store.increment();
    expect(store.count).toBe(1);
  });
});
