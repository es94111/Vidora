/**
 * 「儲存到資料夾」target resolution for the add-video dialog
 * (app.ts:1342-1345 `activeFolderId`, :1320-1336 `populateFolderSelect`).
 */
import type { FolderListItem } from "../../api/types";

/** The preferred folder when it still exists, else the first active one. */
export function resolveActiveFolderId(
  folders: readonly FolderListItem[],
  preferredId: string | null,
): string | null {
  return folders.find((folder) => folder.id === preferredId)?.id
    || folders[0]?.id
    || null;
}

/** Dialog folder options list only non-archived folders (app.ts:1324). */
export function folderSelectOptions(folders: readonly FolderListItem[]): FolderListItem[] {
  return folders.filter((folder) => !folder.archived);
}
