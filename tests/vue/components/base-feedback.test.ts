import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { mount } from "@vue/test-utils";
import BaseEmpty from "@/components/BaseEmpty.vue";
import BaseError from "@/components/BaseError.vue";
import BaseLoading from "@/components/BaseLoading.vue";
import BaseToast from "@/components/BaseToast.vue";
import { createCancelledError, createHttpError, createNetworkError } from "@/api/errors";
import { createToastService, useToast, TOAST_DEFAULT_DURATION_MS } from "@/composables/useToast";

// 計畫 U05: understandable loading/empty/error states, a retry entry for
// retryable causes, and — critically — cancellation is never shown as an
// alarm (G22).

describe("components/BaseError classification and retry (U05)", () => {
  it("renders nothing for cancellation — an abort is not a failure (G22)", () => {
    const wrapper = mount(BaseError, { props: { error: createCancelledError() } });
    expect(wrapper.find('[role="alert"]').exists()).toBe(false);
    expect(wrapper.text()).toBe("");
  });

  it("shows the failure category and a retry entry for retryable causes", () => {
    const wrapper = mount(BaseError, { props: { error: createHttpError(503, {}) } });
    expect(wrapper.find(".vidora-error-category").text()).toBe("服務暫時不可用");
    const retry = wrapper.find("button.vidora-error-retry");
    expect(retry.exists()).toBe(true);
    retry.trigger("click");
    expect(wrapper.emitted("retry")).toHaveLength(1);
  });

  it("distinguishes non-retryable classes without a retry button (5.3)", () => {
    const notFound = mount(BaseError, { props: { error: createHttpError(404, {}) } });
    expect(notFound.find(".vidora-error-category").text()).toBe("找不到內容");
    expect(notFound.find("button.vidora-error-retry").exists()).toBe(false);

    const conflict = mount(BaseError, { props: { error: createHttpError(409, {}) } });
    expect(conflict.find(".vidora-error-category").text()).toBe("內容已被變更");

    const rateLimited = mount(BaseError, { props: { error: createHttpError(429, { retry_after: 5 }) } });
    expect(rateLimited.find(".vidora-error-category").text()).toBe("操作過於頻繁");
  });

  it("labels transient connection causes as retryable", () => {
    const wrapper = mount(BaseError, { props: { error: createNetworkError() } });
    expect(wrapper.find(".vidora-error-category").text()).toBe("連線問題");
    expect(wrapper.find("button.vidora-error-retry").exists()).toBe(true);
  });
});

describe("components/BaseLoading and BaseEmpty (U05)", () => {
  it("renders a polite loading status", () => {
    const wrapper = mount(BaseLoading, { props: { label: "正在載入影片清單…" } });
    expect(wrapper.find('[role="status"]').exists()).toBe(true);
    expect(wrapper.text()).toContain("正在載入影片清單…");
  });

  it("renders empty states distinctly from errors", () => {
    const wrapper = mount(BaseEmpty, {
      props: { title: "目前沒有影片。", description: "上傳第一部影片後就會出現在這裡。" },
    });
    expect(wrapper.find(".vidora-empty-title").text()).toBe("目前沒有影片。");
    expect(wrapper.find(".vidora-empty-description").text()).toContain("上傳第一部影片");
  });
});

describe("components/BaseToast + useToast (U05)", () => {
  beforeEach(() => {
    useToast().clear();
    vi.useFakeTimers();
  });

  afterEach(() => {
    useToast().dispose();
    vi.useRealTimers();
  });

  it("renders toasts in a single polite live region and auto-dismisses", async () => {
    const wrapper = mount(BaseToast);
    const service = useToast();
    service.show("success", "已儲存");
    service.show("retry", "正在重試上傳…");
    await wrapper.vm.$nextTick();

    expect(wrapper.findAll(".vidora-toast")).toHaveLength(2);
    expect(wrapper.findAll('[role="status"]')).toHaveLength(1); // live region 節制使用
    expect(wrapper.text()).toContain("已儲存");

    service.dismiss(service.toasts.value[0].id);
    await wrapper.vm.$nextTick();
    expect(wrapper.findAll(".vidora-toast")).toHaveLength(1);

    vi.advanceTimersByTime(TOAST_DEFAULT_DURATION_MS);
    await wrapper.vm.$nextTick();
    expect(wrapper.findAll(".vidora-toast")).toHaveLength(0);
  });

  it("supports custom durations without leaking timers (G24)", () => {
    const service = createToastService();
    service.show("error", "失敗", 50);
    expect(service.toasts.value).toHaveLength(1);
    vi.advanceTimersByTime(50);
    expect(service.toasts.value).toHaveLength(0);
    service.dispose();
    expect(vi.getTimerCount()).toBe(0);
  });
});
