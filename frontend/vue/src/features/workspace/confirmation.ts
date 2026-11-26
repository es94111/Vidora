import { inject, type InjectionKey } from "vue";
import type { ConfirmRequest } from "../../components/confirmation";

export type WorkspaceConfirm = (
  message: string,
  action: Omit<ConfirmRequest, "message" | "destructive"> & { destructive?: boolean },
) => boolean | Promise<boolean>;

export const WORKSPACE_CONFIRM: InjectionKey<WorkspaceConfirm> = Symbol("workspace-confirm");

export const WORKSPACE_LOGOUT_DRAFT_WARNING = "登出會放棄未儲存的變更，並中斷進行中的上傳。";

export function useWorkspaceConfirm(): WorkspaceConfirm {
  return inject(WORKSPACE_CONFIRM, () => false);
}
