/**
 * API keys and OAuth grants for AI tools (/api/v1, /mcp).
 *
 * Endpoints: GET/POST /api/user/api-tokens, DELETE /api/user/api-tokens/{id},
 * GET /api/user/oauth-grants, DELETE /api/user/oauth-grants/{clientId}.
 * These only accept the signed-in session cookie; a key can never manage
 * keys. The full secret comes back exactly once, from create, and the UI
 * keeps it only until the dialog closes.
 */
import { createTransport, type Transport } from "../../api/transport";
import { createInvalidResponseError } from "../../api/errors";
import { runOnce, runSafeRead } from "../../api/retry";
import { isRecord, readBoolean, readCount, readOptionalString, readString, readStringList } from "../../core/validate";

export type ApiScope = "vidora.read" | "vidora.write" | "vidora.ai" | "vidora.admin";

export interface ApiTokenView {
  id: string;
  name: string;
  hint: string;
  scopes: string[];
  createdAt: string | null;
  expiresAt: string | null;
  lastUsedAt: string | null;
}

export interface ApiTokenList {
  tokens: ApiTokenView[];
  limit: number;
  adminAllowed: boolean;
  maxDays: number;
  maxAdminDays: number;
  defaultDays: number;
  rateLimitRpm: number;
}

export interface CreatedApiToken {
  token: ApiTokenView;
  secret: string;
}

export interface OAuthGrantView {
  clientId: string;
  clientName: string;
  scopes: string[];
  createdAt: string | null;
  lastUsedAt: string | null;
  expiresAt: string | null;
}

export interface CreateApiTokenInput {
  name: string;
  scopes: ApiScope[];
  expiresInDays: number;
}

export interface ApiTokensApi {
  list(signal?: AbortSignal): Promise<ApiTokenList>;
  create(input: CreateApiTokenInput): Promise<CreatedApiToken>;
  revoke(id: string): Promise<void>;
  listGrants(signal?: AbortSignal): Promise<OAuthGrantView[]>;
  revokeGrant(clientId: string): Promise<void>;
}

function decodeToken(value: unknown): ApiTokenView | null {
  if (!isRecord(value)) return null;
  const id = readOptionalString(value.id);
  if (!id) return null;
  return {
    id,
    name: readString(value.name),
    hint: readString(value.hint),
    scopes: readStringList(value.scopes),
    createdAt: readOptionalString(value.created_at),
    expiresAt: readOptionalString(value.expires_at),
    lastUsedAt: readOptionalString(value.last_used_at),
  };
}

export function decodeTokenList(value: unknown): ApiTokenList | null {
  if (!isRecord(value) || !Array.isArray(value.tokens)) return null;
  const tokens: ApiTokenView[] = [];
  for (const entry of value.tokens) {
    const token = decodeToken(entry);
    if (token) tokens.push(token);
  }
  return {
    tokens,
    limit: readCount(value.limit, 10),
    adminAllowed: readBoolean(value.admin_allowed),
    maxDays: readCount(value.max_days, 365),
    maxAdminDays: readCount(value.max_admin_days, 30),
    defaultDays: readCount(value.default_days, 90),
    rateLimitRpm: readCount(value.rate_limit_rpm, 60),
  };
}

export function decodeCreated(value: unknown): CreatedApiToken | null {
  if (!isRecord(value)) return null;
  const token = decodeToken(value.token);
  const secret = readOptionalString(value.secret);
  if (!token || !secret || !/^vdr_pat_[A-Za-z0-9_-]{43}$/.test(secret)) return null;
  return { token, secret };
}

export function decodeGrantList(value: unknown): OAuthGrantView[] | null {
  if (!isRecord(value) || !Array.isArray(value.grants)) return null;
  const grants: OAuthGrantView[] = [];
  for (const entry of value.grants) {
    if (!isRecord(entry)) continue;
    const clientId = readOptionalString(entry.client_id);
    if (!clientId) continue;
    grants.push({
      clientId,
      clientName: readString(entry.client_name),
      scopes: readStringList(entry.scopes),
      createdAt: readOptionalString(entry.created_at),
      lastUsedAt: readOptionalString(entry.last_used_at),
      expiresAt: readOptionalString(entry.expires_at),
    });
  }
  return grants;
}

export function createApiTokensApi(transport: Transport = createTransport()): ApiTokensApi {
  async function read<T>(path: string, decode: (value: unknown) => T | null, signal?: AbortSignal): Promise<T> {
    return runSafeRead(async (inner) => {
      const result = await transport.send(path, { method: "GET", signal: inner, responseKind: "json" });
      const decoded = decode(result.body);
      if (decoded === null) throw createInvalidResponseError("unexpected-content-type", "", result.status);
      return decoded;
    }, { signal });
  }

  return {
    list: (signal) => read("/api/user/api-tokens", decodeTokenList, signal),
    listGrants: (signal) => read("/api/user/oauth-grants", decodeGrantList, signal),
    create: (input) => runOnce(async (inner) => {
      const result = await transport.send("/api/user/api-tokens", {
        method: "POST",
        signal: inner,
        responseKind: "json",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ name: input.name, scopes: input.scopes, expires_in_days: input.expiresInDays }),
      });
      const created = decodeCreated(result.body);
      if (created === null) throw createInvalidResponseError("unexpected-content-type", "", result.status);
      return created;
    }),
    revoke: (id) => runOnce(async (inner) => {
      await transport.send(`/api/user/api-tokens/${encodeURIComponent(id)}`, { method: "DELETE", signal: inner, responseKind: "json" });
    }),
    revokeGrant: (clientId) => runOnce(async (inner) => {
      await transport.send(`/api/user/oauth-grants/${encodeURIComponent(clientId)}`, { method: "DELETE", signal: inner, responseKind: "json" });
    }),
  };
}
