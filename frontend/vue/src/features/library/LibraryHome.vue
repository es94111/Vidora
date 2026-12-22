<script setup lang="ts">
/**
 * 首頁：接著看、處理中、等你確認，以及最近加入的影片。
 *
 * 沒開影片時佔滿主畫面。點了側欄的資料夾、搜尋或已封存之後，同一個位置改列
 * 那一份清單。這裡只列影片，不會自動開啟（P02）。
 */
import { computed, ref, watch } from "vue";
import BaseLoading from "../../components/BaseLoading.vue";
import UiIcon from "../../components/UiIcon.vue";
import { useTimezone } from "../../composables/useTimezone";
import { useJobsStore } from "../../stores/jobs";
import { useLibraryStore } from "../../stores/library";
import { useSessionStore } from "../../stores/session";
import { jobTitleText } from "../jobs/jobText";
import AddVideoEntry from "../upload-placeholder/AddVideoEntry.vue";
import { lengthText, newestVideos, resumableVideos, resumeText, videoTitleAttribute, videoTitleText } from "./labels";
import { runLibraryAction } from "./notify";
import VideoStatus from "./VideoStatus.vue";
import VideoThumb from "./VideoThumb.vue";
import type { VideoListItem } from "../../api/types";

const emit = defineEmits<{
  "add-video": [tab: "url" | "file"];
  "open-jobs": [];
  "start-review": [videoId: string];
}>();

const RECENT_COUNT = 12;
const PAGE_COUNT = 50;
const RESUME_COUNT = 4;
const SIDE_COUNT = 4;

const store = useLibraryStore();
const jobs = useJobsStore();
const session = useSessionStore();
const time = useTimezone();

/* ── 現在列的是哪一份清單 ───────────────────────────────────────────── */

type Scope = "overview" | "search" | "folder" | "archived";
const folder = computed(() => store.folders.find((item) => item.id === store.browsedFolderId) ?? null);
const scope = computed<Scope>(() => {
  if (store.libraryFilterActive) return "search";
  if (folder.value) return "folder";
  return store.archived ? "archived" : "overview";
});

const loading = computed(() => store.status === "loading" && store.videos.length === 0);
const failed = computed(() => store.status === "error" && store.videos.length === 0);
/** 還沒有任何影片：整頁只做一件事，請使用者加入第一部。 */
const welcome = computed(() =>
  scope.value === "overview" && store.videos.length === 0 && !loading.value && !failed.value);

const listed = computed<readonly VideoListItem[]>(() => {
  if (scope.value === "overview") return newestVideos(store.videos);
  return scope.value === "folder" ? store.visibleVideos : store.videos;
});

const heading = computed(() => {
  if (scope.value === "search") return "搜尋結果";
  if (scope.value === "folder") return folder.value?.name ?? "";
  return scope.value === "archived" ? "已封存的影片" : "今天，想學點什麼？";
});

const summary = computed(() => {
  if (loading.value || failed.value || scope.value === "overview") return "";
  const count = `${listed.value.length} 部影片`;
  if (scope.value === "search") {
    const query = store.search.trim();
    const terms = [query && `「${query}」`, store.tags.length ? `標籤 ${store.tags.join("、")}` : ""].filter(Boolean);
    return `${terms.join("，")}：找到 ${count}`;
  }
  const total = listed.value.reduce((sum, video) => sum + video.durationMs, 0);
  return total > 0 ? `${count}，總長 ${lengthText(total)}` : count;
});

const limit = ref(RECENT_COUNT);
watch([scope, () => store.browsedFolderId], () => {
  limit.value = scope.value === "overview" ? RECENT_COUNT : PAGE_COUNT;
}, { immediate: true });
const shown = computed(() => listed.value.slice(0, limit.value));
const remaining = computed(() => listed.value.length - shown.value.length);

/* ── 總覽的三個區塊 ─────────────────────────────────────────────────── */

const resumable = computed(() => scope.value === "overview" ? resumableVideos(store.videos).slice(0, RESUME_COUNT) : []);
const activeJobs = computed(() => scope.value === "overview" ? jobs.activeJobs : []);
const waiting = computed(() => scope.value === "overview"
  ? newestVideos(store.videos).filter((video) => (video.proofreadingOpen ?? 0) > 0)
  : []);
const hasSide = computed(() => activeJobs.value.length > 0 || waiting.value.length > 0);

const folderNames = computed(() => new Map(store.folders.map((item) => [item.id, item.name])));

/** 標題下的一行：在哪個資料夾、什麼時候加入。看單一資料夾時不重複寫資料夾名稱。 */
function placeText(video: VideoListItem): string {
  const added = time.formatRelative(video.createdAt);
  return [
    scope.value === "folder" ? "" : folderNames.value.get(video.folderId ?? "") ?? "",
    added && `${added}${/\d$/.test(added) ? " " : ""}加入`,
  ].filter(Boolean).join(" · ");
}

const intro = computed(() => session.capabilities?.transcriptionAvailable
  ? "貼上影片網址或上傳檔案，就能得到逐字稿、雙語字幕、摘要和小節。"
  : "貼上影片網址或上傳檔案，開始整理你的學習素材。");

function open(videoId: string): void {
  void runLibraryAction(() => store.openVideo(videoId));
}

function clearSearch(): void {
  void runLibraryAction(() => store.goHome());
}
</script>

<template>
  <div v-if="welcome" class="empty-state">
    <h1>今天，想學點什麼？</h1>
    <p class="empty-copy">{{ intro }}<br>不會自動開啟影片，學習步調由你決定。</p>
    <div class="empty-actions-row">
      <AddVideoEntry label="貼上影片網址" variant="primary" icon="plus" @activate="emit('add-video', 'url')" />
      <AddVideoEntry label="上傳檔案" variant="text" @activate="emit('add-video', 'file')" />
      <slot name="tools" />
    </div>
  </div>
  <div v-else class="library-home">
    <header class="home-head">
      <div class="home-heading">
        <h1>{{ heading }}</h1>
        <p v-if="summary" role="status">{{ summary }}</p>
      </div>
      <slot name="tools" />
    </header>

    <BaseLoading v-if="loading" label="正在載入影片庫…" />
    <div v-else-if="failed" class="home-blank">
      <p role="alert">{{ store.errorMessage || '影片庫載入失敗' }}</p>
      <button class="outline-button" type="button" @click="void runLibraryAction(() => store.refresh())">重新載入</button>
    </div>
    <div v-else class="home-body" :class="{ 'has-side': hasSide }">
      <aside v-if="hasSide" class="home-side" aria-label="需要留意的影片">
        <section v-if="waiting.length" aria-labelledby="homeWaitingTitle" data-testid="home-waiting">
          <h2 id="homeWaitingTitle">等你確認</h2>
          <p class="home-note">AI 拿不準的人名和用字，聽一下就能決定。</p>
          <ul class="home-waiting">
            <li v-for="video in waiting.slice(0, SIDE_COUNT)" :key="video.id">
              <span class="home-side-title" :title="videoTitleAttribute(video)">{{ videoTitleText(video) }}</span>
              <span class="home-waiting-count">{{ video.proofreadingOpen }} 處</span>
              <button
                class="outline-button"
                type="button"
                :aria-label="`確認「${videoTitleText(video)}」的 ${video.proofreadingOpen} 處`"
                @click="emit('start-review', video.id)"
              >確認</button>
            </li>
          </ul>
          <p v-if="waiting.length > SIDE_COUNT" class="home-note">另外還有 {{ waiting.length - SIDE_COUNT }} 部影片</p>
        </section>
        <section v-if="activeJobs.length" aria-labelledby="homeJobsTitle" data-testid="home-jobs">
          <div class="home-section-head">
            <h2 id="homeJobsTitle">處理中</h2>
            <button class="text-button" type="button" @click="emit('open-jobs')">查看全部</button>
          </div>
          <ul class="home-jobs">
            <li v-for="job in activeJobs.slice(0, SIDE_COUNT)" :key="job.id">
              <span class="home-side-title" :title="jobTitleText(job)">{{ jobTitleText(job) }}</span>
              <span class="home-job-step" :title="job.step || undefined">{{ job.status === 'queued' ? '排隊中' : job.step || '處理中' }}</span>
              <span v-if="job.status !== 'queued'" class="home-job-percent">{{ job.progress }}%</span>
              <span
                v-if="job.status !== 'queued'"
                class="job-progress"
                role="progressbar"
                :aria-label="`「${jobTitleText(job)}」的進度`"
                aria-valuemin="0"
                aria-valuemax="100"
                :aria-valuenow="job.progress"
              ><span :style="{ transform: `scaleX(${job.progress / 100})` }" /></span>
            </li>
          </ul>
        </section>
      </aside>

      <div class="home-main">
        <section v-if="resumable.length" aria-labelledby="homeResumeTitle" data-testid="home-resume">
          <h2 id="homeResumeTitle">繼續觀看</h2>
          <div class="home-resume" :class="{ 'is-alone': resumable.length === 1 }">
            <button class="home-feature" type="button" :title="videoTitleAttribute(resumable[0])" @click="open(resumable[0].id)">
              <VideoThumb :video="resumable[0]" />
              <span class="home-feature-copy">
                <span class="home-feature-title">{{ videoTitleText(resumable[0]) }}</span>
                <span class="home-row-place">{{ resumeText(resumable[0]) }}</span>
              </span>
              <span class="home-feature-go"><UiIcon name="play" />繼續看</span>
            </button>
            <ul v-if="resumable.length > 1" class="home-list">
              <li v-for="video in resumable.slice(1)" :key="video.id">
                <button class="home-row is-compact" type="button" :title="videoTitleAttribute(video)" @click="open(video.id)">
                  <VideoThumb :video="video" />
                  <span class="home-row-copy">
                    <span class="home-row-title">{{ videoTitleText(video) }}</span>
                    <span class="home-row-place">{{ resumeText(video) }}</span>
                  </span>
                </button>
              </li>
            </ul>
          </div>
        </section>

        <section aria-labelledby="homeListTitle" data-testid="home-list">
          <h2 id="homeListTitle" :class="{ 'sr-only': scope !== 'overview' }">{{ scope === 'overview' ? '最近加入' : '影片' }}</h2>
          <ul v-if="shown.length" class="home-list">
            <li v-for="video in shown" :key="video.id">
              <button class="home-row" type="button" :title="videoTitleAttribute(video)" @click="open(video.id)">
                <VideoThumb :video="video" />
                <span class="home-row-copy">
                  <span class="home-row-title">{{ videoTitleText(video) }}</span>
                  <span class="home-row-place">{{ placeText(video) }}</span>
                </span>
                <VideoStatus :video="video" />
                <UiIcon v-if="video.favorite" name="star" class="home-row-favorite" />
              </button>
            </li>
          </ul>
          <div v-else class="home-blank">
            <template v-if="scope === 'search'">
              <p>沒有符合的影片。換個關鍵字，或清除搜尋看全部影片。</p>
              <button class="outline-button" type="button" @click="clearSearch">清除搜尋</button>
            </template>
            <p v-else-if="scope === 'archived'">封存的資料夾裡沒有影片。</p>
            <template v-else>
              <p>這個資料夾還沒有影片。</p>
              <button class="outline-button" type="button" @click="emit('add-video', 'url')">新增影片</button>
            </template>
          </div>
          <button v-if="remaining > 0" class="text-button home-more" type="button" @click="limit += PAGE_COUNT">
            {{ remaining > PAGE_COUNT ? `再列出 ${PAGE_COUNT} 部` : `列出其餘 ${remaining} 部` }}
          </button>
        </section>
      </div>
    </div>
  </div>
</template>
