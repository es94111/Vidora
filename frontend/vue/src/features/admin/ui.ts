/**
 * Shared admin UI controllers (confirm dialog + detail dialog) and their
 * injection keys (§5.1 AdminShell + per-feature tabs).
 *
 * The controllers are created once per AdminShell instance and injected
 * into the panels — never module-level per-component state (Vue 陷阱:
 * `<script setup>` top-level state would be recreated per instance). The
 * confirmation flow mirrors admin.ts:1031-1046 askConfirm / settle: one
 * pending verdict at a time, Escape and 取消 resolve `false`.
 */
import { inject, ref, shallowRef, type InjectionKey, type Ref, type ShallowRef } from "vue";
import type { Component } from "vue";
import type { AdminApi } from "./api";
import type { AdminClock } from "./format";
import type { AdminDetailField } from "./detail";
import type { AdminSectionId } from "./sections";

export interface AdminConfirmRequest {
  title: string;
  message: string;
  label: string;
  destructive: boolean;
}

export interface AdminConfirmController {
  request: Ref<AdminConfirmRequest | null>;
  /** One pending verdict at a time (admin.ts:1042 askConfirm). */
  confirm(title: string, message: string, label?: string, destructive?: boolean): Promise<boolean>;
  settle(accepted: boolean): void;
}

export function createConfirmController(): AdminConfirmController {
  const request: Ref<AdminConfirmRequest | null> = ref(null);
  let pending: ((accepted: boolean) => void) | null = null;

  function settle(accepted: boolean): void {
    const resolve = pending;
    pending = null;
    request.value = null;
    if (resolve) resolve(accepted);
  }

  return {
    request,
    confirm(title, message, label = "確認", destructive = true) {
      if (pending) return Promise.resolve(false);
      request.value = { title, message, label, destructive };
      return new Promise<boolean>((resolve) => {
        pending = resolve;
      });
    },
    settle,
  };
}

export interface AdminDetailRequest {
  title: string;
  fields: AdminDetailField[];
  /** Optional rich body (watch-events timeline, job logs, shares). */
  body?: Component | null;
  bodyProps?: Record<string, unknown>;
}

export interface AdminDetailController {
  request: ShallowRef<AdminDetailRequest | null>;
  /** Bumped on every close so late async fills are dropped (admin.ts:1210). */
  generation: Ref<number>;
  show(title: string, fields: AdminDetailField[], body?: Component | null, bodyProps?: Record<string, unknown>): number;
  close(): void;
}

export function createDetailController(): AdminDetailController {
  const request: ShallowRef<AdminDetailRequest | null> = shallowRef(null);
  const generation = ref(0);

  return {
    request,
    generation,
    show(title, fields, body = null, bodyProps = {}) {
      generation.value += 1;
      request.value = { title, fields, body, bodyProps };
      return generation.value;
    },
    close() {
      generation.value += 1;
      request.value = null;
    },
  };
}

export interface AdminUiBundle {
  api: AdminApi;
  clock: AdminClock;
  confirm: AdminConfirmController;
  detail: AdminDetailController;
  navigate?: (section: AdminSectionId) => void;
}

export const ADMIN_UI_KEY: InjectionKey<AdminUiBundle> = Symbol("vidora-admin-ui");

export function useAdminUi(): AdminUiBundle {
  const bundle = inject(ADMIN_UI_KEY);
  if (!bundle) throw new Error("admin ui bundle missing");
  return bundle;
}
