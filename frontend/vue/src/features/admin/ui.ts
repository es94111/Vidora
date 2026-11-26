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
import type { ConfirmController } from "../../components/confirmation";
import type { AdminApi } from "./api";
import type { AdminClock } from "./format";
import type { AdminDetailField } from "./detail";
import type { AdminSectionId } from "./sections";

export { createConfirmController } from "../../components/confirmation";
export type { ConfirmController as AdminConfirmController, ConfirmRequest as AdminConfirmRequest } from "../../components/confirmation";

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
  confirm: ConfirmController;
  detail: AdminDetailController;
  navigate?: (section: AdminSectionId) => void;
}

export const ADMIN_UI_KEY: InjectionKey<AdminUiBundle> = Symbol("vidora-admin-ui");

export function useAdminUi(): AdminUiBundle {
  const bundle = inject(ADMIN_UI_KEY);
  if (!bundle) throw new Error("admin ui bundle missing");
  return bundle;
}
