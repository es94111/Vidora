/**
 * Table cell/action view models for the admin lists (W12). AdminTable.vue
 * renders these; the builders live in rows.ts so row semantics (which
 * actions a role may see, masking, unknown-value display) stay pure and
 * directly unit-testable (M01/M02/M03/M07/M08).
 */

/** Badge tones map to the legacy `badge` classes (admin.css). */
export type AdminBadgeTone = "ok" | "warning" | "error" | "teal" | "muted";

export interface AdminBadgeModel {
  label: string;
  tone: AdminBadgeTone;
}

export interface AdminActionModel {
  label: string;
  /** Mutating/inspect action. Omit together with `href` for separators. */
  run?: () => void;
  /** Navigation/download action (CSV export, backup download). */
  href?: string;
  download?: boolean;
  ariaLabel?: string;
  tone?: "default" | "danger" | "subtle-danger";
  disabled?: boolean;
}

export interface AdminLinesCellModel {
  kind: "lines";
  primary: string;
  secondary?: string;
  monoSecondary?: boolean;
  summary?: boolean;
  badges?: AdminBadgeModel[];
}

export type AdminCellModel =
  | { kind: "text"; text: string; mono?: boolean; summary?: boolean }
  | AdminLinesCellModel
  | { kind: "badges"; badges: AdminBadgeModel[]; note?: string; secondary?: string }
  | { kind: "quota"; used: number | null; limit: number | null }
  | { kind: "progress"; badge: AdminBadgeModel; note?: string; percent: number | null; step?: string | null }
  | { kind: "actions"; actions: AdminActionModel[] };

export interface AdminRowModel {
  key: string;
  cells: AdminCellModel[];
}

export interface AdminTableModel {
  headers: string[];
  rows: AdminRowModel[];
  caption: string;
}

export function badge(label: string, tone: AdminBadgeTone = "muted"): AdminBadgeModel {
  return { label, tone };
}

/** Legacy cellLines(primary, secondary, mono) (admin.ts:988-993). */
export function cellLines(
  primary: string | null,
  secondary?: string | null,
  mono = false,
): AdminLinesCellModel {
  const cell: AdminLinesCellModel = {
    kind: "lines",
    primary: primary || "—",
  };
  if (secondary !== null && secondary !== undefined && secondary !== "") {
    cell.secondary = String(secondary);
    cell.monoSecondary = mono;
  }
  return cell;
}

export function actionGroup(...actions: Array<AdminActionModel | false | null | undefined>): AdminCellModel {
  return { kind: "actions", actions: actions.filter((entry): entry is AdminActionModel => Boolean(entry)) };
}
