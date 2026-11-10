/**
 * Account security wire DTOs (A07–A10) — verbatim legacy payloads from
 * app.ts:495-528 (AppUserSession / AppLoginActivity / AppRevokeResult).
 * In-memory names are camelCased; timestamps stay the server's strings
 * (1.4.4) and are formatted through the shared timezone service.
 */
import { isRecord, readBoolean, readString, readOptionalString, readStringList } from "../../core/validate";

export interface AccountDeviceSummary {
  browser: string | null;
  version: string | null;
  os: string | null;
}

export interface AccountUserSession {
  jti: string;
  /** The caller's own session — never revocable from this UI (A08). */
  current: boolean;
  device: AccountDeviceSummary | null;
  ipAddress: string | null;
  locationLabel: string | null;
  lastActiveAt: string | null;
  createdAt: string | null;
}

export interface AccountLoginActivity {
  status: string;
  risk: string;
  reason: string | null;
  device: AccountDeviceSummary | null;
  ipAddress: string | null;
  locationLabel: string | null;
  createdAt: string | null;
  flags: string[];
}

export interface AccountRevokeResult {
  revoked: number | null;
}

function decodeDevice(value: unknown): AccountDeviceSummary | null {
  if (!isRecord(value)) return null;
  return {
    browser: readOptionalString(value.browser),
    version: readOptionalString(value.version),
    os: readOptionalString(value.os),
  };
}

function locationLabel(value: unknown): string | null {
  return isRecord(value) ? readOptionalString(value.label) : null;
}

export function decodeUserSession(value: unknown): AccountUserSession | null {
  if (!isRecord(value)) return null;
  const jti = readOptionalString(value.jti);
  if (!jti) return null;
  return {
    jti,
    current: readBoolean(value.current),
    device: decodeDevice(value.device),
    ipAddress: readOptionalString(value.ip_address),
    locationLabel: locationLabel(value.location),
    lastActiveAt: readOptionalString(value.last_active_at),
    createdAt: readOptionalString(value.created_at),
  };
}

export function decodeUserSessionList(value: unknown): AccountUserSession[] | null {
  if (!isRecord(value) || !Array.isArray(value.sessions)) return null;
  const sessions: AccountUserSession[] = [];
  for (const entry of value.sessions) {
    const session = decodeUserSession(entry);
    if (session) sessions.push(session);
  }
  return sessions;
}

export function decodeLoginActivity(value: unknown): AccountLoginActivity | null {
  if (!isRecord(value)) return null;
  return {
    status: readString(value.status),
    risk: readString(value.risk),
    reason: readOptionalString(value.reason),
    device: decodeDevice(value.device),
    ipAddress: readOptionalString(value.ip_address),
    locationLabel: locationLabel(value.location),
    createdAt: readOptionalString(value.created_at),
    flags: readStringList(value.flags),
  };
}

export function decodeLoginActivityList(value: unknown): AccountLoginActivity[] | null {
  if (!isRecord(value) || !Array.isArray(value.events)) return null;
  const events: AccountLoginActivity[] = [];
  for (const entry of value.events) {
    const event = decodeLoginActivity(entry);
    if (event) events.push(event);
  }
  return events;
}

export function decodeRevokeResult(value: unknown): AccountRevokeResult {
  if (!isRecord(value)) return { revoked: null };
  const revoked = value.revoked;
  return {
    revoked: typeof revoked === "number" && Number.isInteger(revoked) ? revoked : null,
  };
}
