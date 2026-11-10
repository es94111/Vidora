import { describe, expect, it } from "vitest";
// Importing the shell executes its self-registering panel-module imports
// (W09/W10 registration path). Without this test, dropping those imports
// would make openPanelById silently no-op and no suite would notice.
import "@/features/workspace/WorkspaceShell.vue";
import { getWorkspacePanel } from "@/features/workspace/panels";

describe("workspace panel registration wiring", () => {
  it("WorkspaceShell's imports register every tool panel its openers can resolve", () => {
    const expected = [
      "library",
      "player",
      "jobs",
      "subtitles",
      "caption-settings",
      "subtitle-layout",
      "glossary",
      "chapters",
      "reading",
      "ask",
    ];
    for (const id of expected) {
      expect(getWorkspacePanel(id), `panel "${id}" must be registered`).toBeTruthy();
    }
  });
});
