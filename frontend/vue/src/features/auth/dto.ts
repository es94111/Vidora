/**
 * Login endpoint payload guards (login.ts LoginConfig / LoginResponse).
 *
 * External JSON stays `unknown` and is narrowed with the core guard
 * vocabulary (計畫 5.3): a non-object config is treated as a config-load
 * failure ("登入驗證設定無法載入，請聯絡管理員。"), and a non-object login
 * response degrades to the legacy `data.error || "登入失敗，請重試。"`
 * fallback instead of a property-access crash.
 */
import { isRecord, readOptionalString, readString } from "../../core/validate";

/** GET /api/auth/config (login.ts:11-15, :128). */
export interface LoginConfigInfo {
  enabled: boolean;
  siteKey: string;
  action: string;
  shareAction: string;
}

/** POST /auth/google | /s/<token>/google response (login.ts:17-21). */
export interface LoginResponseInfo {
  authorizationUrl: string | null;
  error: string | null;
  /** Legacy retry_after stays a seconds string (login.ts cool():46). */
  retryAfter: string | null;
}

export function decodeLoginConfig(value: unknown): LoginConfigInfo | null {
  if (!isRecord(value) || typeof value.enabled !== "boolean") return null;
  return {
    enabled: value.enabled,
    siteKey: readString(value.site_key),
    action: readString(value.action),
    shareAction: readString(value.share_action),
  };
}

export function decodeLoginResponse(value: unknown): LoginResponseInfo {
  const record = isRecord(value) ? value : {};
  return {
    authorizationUrl: readOptionalString(record.authorization_url),
    error: readOptionalString(record.error),
    retryAfter: readOptionalString(record.retry_after),
  };
}
