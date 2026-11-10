/**
 * Built-in workspace panel registration (W07, 計畫 P5-1).
 *
 * This file is the single registration point for workspace panels. Each panel
 * lives in its own feature module and only adds ONE entry below — extending
 * the workspace (upload / subtitles / AskAI, W08–W09) must not require
 * touching any other feature file:
 *
 *   import UploadPanel from "../upload/UploadPanel.vue";
 *   registerWorkspacePanel(defineWorkspacePanel({
 *     id: "upload", label: "新增學習影片", title: "新增學習影片",
 *     icon: "i-upload", placement: "tool", order: 40,
 *     source: { load: "lazy", component: () => Promise.resolve(UploadPanel) },
 *   }));
 *
 * This batch registers exactly: 影片庫 (sidebar), 播放器 (stage) and the
 * 處理工作 entry placeholder (tool). Registration is idempotent by id
 * (features/workspace/panels.ts), so importing this module twice is safe.
 */
import { defineWorkspacePanel, registerWorkspacePanel } from "./panels";
import LibrarySidebar from "../library/LibrarySidebar.vue";
import PlayerStagePanel from "./PlayerStagePanel.vue";
import JobCenterPanel from "./JobCenterPanel.vue";

registerWorkspacePanel(defineWorkspacePanel({
  id: "library",
  label: "影片庫",
  title: "影片庫",
  icon: "i-menu",
  placement: "sidebar",
  order: 10,
  source: { load: "eager", component: LibrarySidebar },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "player",
  label: "播放器",
  title: "播放器",
  icon: "i-play",
  placement: "stage",
  order: 10,
  // Eager + cached resolution: the stage panel owns the page's one <video>
  // node and must never swap component identity (X09/P03).
  source: { load: "eager", component: PlayerStagePanel },
}));

registerWorkspacePanel(defineWorkspacePanel({
  id: "jobs",
  label: "處理工作",
  title: "處理工作",
  icon: "i-activity",
  placement: "tool",
  order: 10,
  // Lazy: the W08 batch owns this real job-center panel module.
  source: { load: "lazy", component: () => Promise.resolve(JobCenterPanel) },
}));
