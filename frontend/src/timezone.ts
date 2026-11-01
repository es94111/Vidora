interface TimezoneFormatOptions {
  empty?: string;
  zone?: string;
  dateOnly?: boolean;
  withZone?: boolean;
}

interface TimezoneApi {
  zone: () => string;
  label: (value?: string) => string;
  parse: (value: unknown) => Date | null;
  format: (value: unknown, options?: TimezoneFormatOptions) => string;
  localInput: (value: unknown, timeZone?: string) => string;
  fromLocal: (value: string, timeZone?: string) => string | null;
  daily: (value: string, toUTC?: boolean, timeZone?: string) => string;
  watch: (node: HTMLElement, render: () => void) => HTMLElement;
  set: (value: string, persist?: boolean) => void;
}

interface Window {
  VidoraTime: TimezoneApi;
}

// 由 frontend/src/timezone.ts 編譯產生 static/timezone.js；請勿手動編輯 static/timezone.js。
(() => {
  const KEY = "vidora.timezone";
  const zones: readonly string[] = ["Asia/Taipei", "UTC"];
  const tracked = new WeakMap<Element, () => void>();
  function saved(): string | null {
    try { return window.localStorage.getItem(KEY); } catch (_) { return null; }
  }
  const stored = saved();
  let selected: string = stored !== null && zones.includes(stored) ? stored : "Asia/Taipei";
  const zone = (): string => selected;
  const label = (value: string = selected): string => value === "UTC" ? "UTC" : "台灣時間";
  const offset = (value: string = selected): number => value === "UTC" ? 0 : 480;
  function parse(value: unknown): Date | null {
    if (value === null || value === undefined || value === "") return null;
    if (value instanceof Date) return Number.isFinite(value.getTime()) ? value : null;
    let raw = String(value).trim().replace(" ", "T");
    if (/^\d{4}-\d{2}-\d{2}T/.test(raw) && !/(Z|[+-]\d{2}:?\d{2})$/i.test(raw)) raw += "Z";
    const result = new Date(raw);
    return Number.isFinite(result.getTime()) ? result : null;
  }
  function format(value: unknown, options: TimezoneFormatOptions = {}): string {
    const date = parse(value);
    if (!date) return options.empty ?? "—";
    const timeZone = options.zone || selected;
    const fields: Intl.DateTimeFormatOptions = { timeZone, year: "numeric", month: "2-digit", day: "2-digit" };
    if (!options.dateOnly) Object.assign(fields, { hour: "2-digit", minute: "2-digit", second: "2-digit", hourCycle: "h23" });
    return new Intl.DateTimeFormat("zh-TW", fields).format(date).replace(/\s/g, " ") + (options.withZone ? ` ${timeZone === "UTC" ? "UTC" : "UTC+8"}` : "");
  }
  function localInput(value: unknown, timeZone: string = selected): string {
    const date = parse(value);
    if (!date) return "";
    return new Date(date.getTime() + offset(timeZone) * 60000).toISOString().slice(0, 19);
  }
  function fromLocal(value: string, timeZone: string = selected): string | null {
    if (!value) return null;
    if (!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}(?::\d{2})?$/.test(value)) throw new Error("日期時間格式不正確。");
    const raw = value.length === 16 ? `${value}:00` : value;
    const date = parse(`${raw}Z`);
    if (!date || date.toISOString().slice(0, 19) !== raw) throw new Error("日期時間無效。");
    return new Date(date.getTime() - offset(timeZone) * 60000).toISOString();
  }
  function daily(value: string, toUTC = false, timeZone: string = selected): string {
    if (!/^(?:[01]\d|2[0-3]):[0-5]\d$/.test(value)) return "";
    const [hour, minute] = value.split(":").map(Number);
    const total = (hour * 60 + minute + (toUTC ? -1 : 1) * offset(timeZone) + 1440) % 1440;
    return `${String(Math.floor(total / 60)).padStart(2, "0")}:${String(total % 60).padStart(2, "0")}`;
  }
  function watch<T extends HTMLElement>(node: T, render: () => void): T {
    tracked.set(node, render);
    node.dataset.timezoneAware = "";
    render();
    return node;
  }
  function refresh(): void {
    document.querySelectorAll<HTMLSelectElement>("[data-timezone-toggle] select").forEach((control) => { control.value = selected; });
    document.querySelectorAll<HTMLElement>("[data-timezone-aware]").forEach((node) => tracked.get(node)?.());
  }
  function set(value: string, persist = true): void {
    if (!zones.includes(value) || value === selected) { refresh(); return; }
    const before = new CustomEvent("vidora:timezone-beforechange", { cancelable: true, detail: { zone: value } });
    if (!window.dispatchEvent(before)) { refresh(); return; }
    selected = value;
    if (persist) { try { window.localStorage.setItem(KEY, value); } catch (_) { /* The current tab still works without browser storage. */ } }
    refresh();
    window.dispatchEvent(new CustomEvent("vidora:timezone-change", { detail: { zone: value } }));
  }
  function mount(): void {
    document.querySelectorAll<HTMLElement>("[data-timezone-toggle]").forEach((host) => {
      if (host.querySelector("select")) return;
      const title = document.createElement("span");
      title.textContent = "時間";
      const control = document.createElement("select");
      control.setAttribute("aria-label", "日期時間顯示時區");
      ([["Asia/Taipei", "台灣 UTC+8"], ["UTC", "UTC"]] as const).forEach(([value, text]) => {
        const option = document.createElement("option");
        option.value = value; option.textContent = text; control.append(option);
      });
      control.value = selected;
      control.addEventListener("change", () => set(control.value));
      host.append(title, control);
    });
  }
  window.VidoraTime = { zone, label, parse, format, localInput, fromLocal, daily, watch, set };
  window.addEventListener("storage", (event) => { if (event.key === KEY) set(event.newValue !== null && zones.includes(event.newValue) ? event.newValue : "Asia/Taipei", false); });
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", mount, { once: true });
  else mount();
})();
