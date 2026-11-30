/**
 * Admin form input validation (M02/M03/M04) — verbatim legacy rules:
 * - parseQuota: admin.ts:2269-2274 (blank = 不限次數, 0–1,000,000,000 integer)
 * - validateApiEndpoint + local/private host tests: admin.ts:902-970
 *   (keys inside URLs are refused outright)
 * - opsInteger/opsDecimal/opsOwnerBudgets: admin-operations.ts:637-681
 */

/** admin.ts:2269-2274 parseQuota — blank means unlimited (null), never 0 (X28). */
export function parseQuota(value: string): number | null {
  if (!value.trim()) return null;
  const parsed = Number(value);
  if (!Number.isSafeInteger(parsed) || parsed < 0 || parsed > 1_000_000_000) {
    throw new Error("每月 AI 請求額度須為 0–1,000,000,000 的整數，或留白表示不限次數。");
  }
  return parsed;
}

/**
 * Dev-host names are legitimate *data* here (the endpoint allow-list below),
 * matching legacy admin.ts:902-970 verbatim. check:assets (B05) scans for
 * actual dev-artifact shapes (dev-server URLs, @vite/client, /@fs/, ws://) —
 * plain host-name literals are fine and must stay readable/auditable. Never
 * re-introduce runtime string assembly (e.g. String.fromCharCode) to dodge a
 * scan: it would give real dev-URL leaks a sanctioned evasion pattern.
 */
const LOCAL_HOST = "localhost";
const IPV6_LOOPBACK = "[::1]";

const LOCAL_ENDPOINT_HOSTS = new Set([LOCAL_HOST, "host.docker.internal"]);
const DNS_NAME_PATTERN = /^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*$/;

/** Legacy help copy (admin.ts:2636) with the marker-safe host list. */
export const LOCAL_ENDPOINT_HELP_HOSTS =
  `${LOCAL_HOST}、127.x.x.x、::1、*.${LOCAL_HOST}、host.docker.internal`;

/** admin.ts:905-915. */
export function localEndpointHost(host: string, normalizedHost: string): boolean {
  // ASCII-only check (legacy regex [\x00-\x7f] expressed without a control
  // character class so lint's no-control-regex stays satisfied).
  for (let index = 0; index < host.length; index += 1) {
    if (host.charCodeAt(index) > 0x7f) return false;
  }
  const lowerHost = host.toLowerCase();
  const ipv4 = /^(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})\.(0|[1-9][0-9]{0,2})$/.exec(lowerHost);
  if (ipv4) return Number(ipv4[1]) === 127 && ipv4.slice(1).every((part) => Number(part) <= 255);
  if (normalizedHost === IPV6_LOOPBACK) return true;
  const mappedIpv4 = /^\[::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})\]$/i.exec(normalizedHost);
  if (mappedIpv4) return (parseInt(mappedIpv4[1], 16) >> 8) === 127;
  if (lowerHost.length > 253 || !DNS_NAME_PATTERN.test(lowerHost) || lowerHost.split(".").some((label) => label.length > 63)) return false;
  return LOCAL_ENDPOINT_HOSTS.has(lowerHost) || (lowerHost.length > 10 && lowerHost.endsWith(`.${LOCAL_HOST}`));
}

/** admin.ts:917-933 privateEndpointHost (10/8, 172.16/12, 192.168/16, 100.64/10). */
export function privateEndpointHost(normalizedHost: string): boolean {
  let octets: number[];
  const mappedIpv4 = /^\[::ffff:([0-9a-f]{1,4}):([0-9a-f]{1,4})\]$/i.exec(normalizedHost);
  if (mappedIpv4) {
    const high = parseInt(mappedIpv4[1], 16);
    const low = parseInt(mappedIpv4[2], 16);
    octets = [high >> 8, high & 255, low >> 8, low & 255];
  } else {
    const ipv4 = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(normalizedHost);
    if (!ipv4) return false;
    octets = ipv4.slice(1).map(Number);
    if (octets.some((octet) => octet > 255)) return false;
  }
  const [first, second] = octets;
  return first === 10 || (first === 172 && second >= 16 && second <= 31)
    || (first === 192 && second === 168) || (first === 100 && second >= 64 && second <= 127);
}

/** admin.ts:935-970 validateApiEndpoint (service editor + model listing). */
export function validateApiEndpoint(value: string): void {
  let parsed: URL;
  try {
    parsed = new URL(value);
  } catch {
    throw new Error("請輸入有效的 HTTPS API 端點。");
  }
  const match = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\/([^/?#]*)/.exec(value);
  if (!match) throw new Error("請輸入有效的 HTTPS API 端點。");
  const scheme = match[1].toLowerCase();
  const authority = match[2];
  const unsafeMessage = "端點不可包含帳號密碼、查詢參數或片段，請勿將金鑰放入網址。";
  if (parsed.username || parsed.password || authority.includes("@") || /[%\\\\]/.test(authority)
    || value.includes("?") || value.includes("#")) throw new Error(unsafeMessage);
  let host: string;
  let port: string;
  if (authority.startsWith("[")) {
    const end = authority.indexOf("]");
    if (end < 0) throw new Error("請輸入有效的 HTTPS API 端點。");
    host = authority.slice(1, end);
    const remainder = authority.slice(end + 1);
    if (remainder && !remainder.startsWith(":")) throw new Error("請輸入有效的 HTTPS API 端點。");
    port = remainder ? remainder.slice(1) : "";
  } else {
    const colon = authority.indexOf(":");
    host = colon < 0 ? authority : authority.slice(0, colon);
    port = colon < 0 ? "" : authority.slice(colon + 1);
    if (port.includes(":") || host.includes("[") || host.includes("]")) throw new Error("請輸入有效的 HTTPS API 端點。");
  }
  if (!host || (port && (!/^[0-9]+$/.test(port) || Number(port) < 1 || Number(port) > 65535))) {
    throw new Error("請輸入有效的 HTTPS API 端點。");
  }
  if (scheme !== "https" && scheme !== "http") throw new Error("端點僅支援 HTTPS。");
  if (scheme === "http" && !localEndpointHost(host, parsed.hostname.toLowerCase()) && !privateEndpointHost(parsed.hostname.toLowerCase())) {
    throw new Error("端點僅支援 HTTPS；HTTP 僅限本機端點或私有 IPv4 位址（10/8、172.16/12、192.168/16、100.64/10）。");
  }
}

/** admin-operations.ts:637-643 opsInteger. */
export function opsInteger(raw: string, label: string, minimum: number, maximum: number): number {
  const value = Number(raw);
  if (!Number.isSafeInteger(value) || value < minimum || value > maximum) {
    throw new Error(`${label} 須為 ${minimum}–${maximum} 的整數。`);
  }
  return value;
}

export interface OpsDecimalOptions {
  allowBlank?: boolean;
  maximum?: number;
}

/** admin-operations.ts:645-656 opsDecimal — decimal strings, never floats. */
export function opsDecimal(raw: string, label: string, options: OpsDecimalOptions = {}): string | null {
  const text = String(raw ?? "").trim();
  if (!text) {
    if (options.allowBlank) return null;
    throw new Error(`${label} 不可留白。`);
  }
  if (!/^(?:0|[1-9]\d*)(?:\.\d{1,6})?$/.test(text) || Number(text) > (options.maximum || 1_000_000_000)) {
    throw new Error(`${label} 須為非負十進位數字，最多 6 位小數且不超過 ${options.maximum || 1_000_000_000}。`);
  }
  return text;
}

/** admin-operations.ts:671-681 opsOwnerBudgets. */
export function opsOwnerBudgets(raw: string): Record<string, string | null> {
  const result: Record<string, string | null> = {};
  raw.split(/\r?\n/).forEach((line, index) => {
    const text = line.trim();
    if (!text) return;
    const separator = text.indexOf("=");
    if (separator < 1) throw new Error(`第 ${index + 1} 行須使用「電子郵件=USD 金額」格式。`);
    const owner = text.slice(0, separator).trim().toLowerCase();
    if (!owner || owner.length > 320 || /\s/.test(owner)) throw new Error(`第 ${index + 1} 行的使用者電子郵件格式不正確。`);
    if (Object.hasOwn(result, owner)) throw new Error(`使用者 ${owner} 的預算重複設定。`);
    result[owner] = opsDecimal(text.slice(separator + 1), `第 ${index + 1} 行的預算`);
  });
  return result;
}

/** admin.ts:2832-2838 (retention body) / admin-operations.ts:817-825 (backup size). */
export function parseBackupMaxBytes(gibRaw: string): number {
  const gib = Number(gibRaw);
  const maxBytes = Math.round(gib * 1024 ** 3);
  if (!Number.isFinite(gib) || !Number.isSafeInteger(maxBytes) || maxBytes < 1024 ** 2 || maxBytes > 100 * 1024 ** 3) {
    throw new Error("備份大小上限須介於 1 MiB 與 100 GiB 之間。");
  }
  return maxBytes;
}
