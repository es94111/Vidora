import { createApp } from "vue";
import { DEFAULT_REVIEW_ROUNDS } from "../core/review";

// Use the same selector, styles and usage notice on legacy workspace pages.
// The legacy controller reads the native value when submitting a job.
export async function mountReviewRounds(root: ParentNode): Promise<void> {
  const { default: ReviewRounds } = await import("../features/jobs/ReviewRounds.vue");
  for (const host of root.querySelectorAll<HTMLElement>("[data-review-select]")) {
    createApp(ReviewRounds, {
      subject: host.dataset.subject,
      selectId: host.dataset.reviewSelect,
      modelValue: DEFAULT_REVIEW_ROUNDS,
    }).mount(host);
  }
}

void mountReviewRounds(document);
