import { afterEach, describe, expect, it, vi } from "vitest";
import { WORKSPACE_CONFIRM, type WorkspaceConfirm } from "@/features/workspace/confirmation";
import ApiTokensSection from "@/features/account/components/ApiTokensSection.vue";
import type { ApiTokensApi, CreateApiTokenInput } from "@/features/account/api-tokens";
import { flushPromises, mount, type VueWrapper } from "@vue/test-utils";

let wrapper: VueWrapper | undefined;

afterEach(() => {
  wrapper?.unmount();
  wrapper = undefined;
});

function harness(confirm: WorkspaceConfirm) {
  const created: CreateApiTokenInput[] = [];
  const api: ApiTokensApi = {
    list: async () => ({ tokens: [], limit: 10, adminAllowed: false, maxDays: 365, maxAdminDays: 30, defaultDays: 90, rateLimitRpm: 60 }),
    listGrants: async () => [],
    create: async (input) => {
      created.push(input);
      return { token: { id: "id", name: input.name, hint: "abcd", scopes: input.scopes, createdAt: null, expiresAt: null, lastUsedAt: null }, secret: `vdr_pat_${"a".repeat(43)}` };
    },
    revoke: async () => undefined,
    revokeGrant: async () => undefined,
  };
  wrapper = mount(ApiTokensSection, {
    props: { api, formatTime: () => "" },
    global: { provide: { [WORKSPACE_CONFIRM]: confirm } },
  });
  return { created };
}

async function submit(): Promise<void> {
  const form = wrapper!.get("form");
  await form.get('input[type="text"]').setValue("My tool");
  await form.trigger("submit");
  await flushPromises();
}

describe("API credential scopes", () => {
  it("creates read-only keys by default", async () => {
    const { created } = harness(vi.fn(async () => true));
    await flushPromises();
    await submit();
    expect(created[0]?.scopes).toEqual(["vidora.read"]);
  });

  it("requires an explicit paid-scope confirmation and sends the selected scopes", async () => {
    const confirm = vi.fn<WorkspaceConfirm>(async () => true);
    const { created } = harness(confirm);
    await flushPromises();
    const checks = wrapper!.findAll('input[type="checkbox"]');
    await checks[0]!.setValue(true);
    await checks[1]!.setValue(true);
    await submit();
    expect(confirm).toHaveBeenCalledOnce();
    expect(String(confirm.mock.calls[0]?.[0])).toContain("不代表同意任何一次執行");
    expect(created[0]?.scopes).toEqual(["vidora.read", "vidora.write", "vidora.ai"]);
  });

  it("does not create a paid-capable key when consent is declined", async () => {
    const { created } = harness(vi.fn(async () => false));
    await flushPromises();
    const checks = wrapper!.findAll('input[type="checkbox"]');
    await checks[0]!.setValue(true);
    await checks[1]!.setValue(true);
    await submit();
    expect(created).toHaveLength(0);
  });
});
