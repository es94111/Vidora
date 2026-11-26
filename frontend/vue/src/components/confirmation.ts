import { ref, type Ref } from "vue";

export interface ConfirmRequest {
  title: string;
  message: string;
  label: string;
  destructive: boolean;
}

export interface ConfirmController {
  request: Ref<ConfirmRequest | null>;
  confirm(title: string, message: string, label?: string, destructive?: boolean): Promise<boolean>;
  settle(accepted: boolean): void;
}

export function createConfirmController(): ConfirmController {
  const request = ref<ConfirmRequest | null>(null);
  let pending: ((accepted: boolean) => void) | null = null;

  return {
    request,
    confirm(title, message, label = "確認", destructive = true) {
      if (pending) return Promise.resolve(false);
      return new Promise<boolean>((resolve) => {
        pending = resolve;
        request.value = { title, message, label, destructive };
      });
    },
    settle(accepted) {
      const resolve = pending;
      pending = null;
      request.value = null;
      resolve?.(accepted);
    },
  };
}
