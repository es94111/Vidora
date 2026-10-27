/* Shared caption controls and playback. No owner/session state or network access. */
(() => {
  "use strict";

  const SOURCE_FONT_SCALE = 0.72;
  const MISSING_TRANSLATION = "（尚未翻譯）";
  const GROUP_LABELS = {
    text: "文字", colour: "顏色", outline: "描邊與陰影",
    placement: "位置與邊距", scale: "縮放與間距", advanced: "進階",
  };
  const FALLBACK_FONTS = '"PingFang TC", "Noto Sans TC", "Microsoft JhengHei", sans-serif';
  const COLOUR = /^#(?:[0-9a-f]{3}|[0-9a-f]{6})$/i;
  let instanceCount = 0;

  function styleSchema(value) {
    const fields = Array.isArray(value?.fields) ? value.fields.filter((field) => (
      field && /^[a-z][a-z0-9_]*$/.test(field.key)
      && !["constructor", "prototype", "__proto__"].includes(field.key)
      && ["int", "bool", "choice", "colour", "text"].includes(field.type)
    )) : [];
    const groups = Array.isArray(value?.groups) ? value.groups : [...new Set(fields.map((field) => field.group))];
    return { groups, fields };
  }

  function boundedInt(raw, fallback, low, high) {
    const numeric = typeof raw === "number" || typeof raw === "boolean"
      || (typeof raw === "string" && /^[+-]?(?:\d+(?:\.\d*)?|\.\d+)(?:e[+-]?\d+)?$/i.test(raw.trim()));
    const number = numeric ? Number(raw) : NaN;
    return Number.isFinite(number) ? Math.max(low, Math.min(high, Math.trunc(number))) : fallback;
  }

  function normaliseValues(settings, schema) {
    const values = {};
    for (const field of styleSchema(schema).fields) {
      const raw = settings?.[field.key];
      const fallback = field.default;
      if (field.type === "int") {
        values[field.key] = boundedInt(raw, fallback, field.min ?? 0, field.max ?? 100);
      } else if (field.type === "bool") {
        const value = raw === undefined ? fallback : raw;
        values[field.key] = typeof value === "string" ? ["1", "true", "yes", "on"].includes(value.trim().toLowerCase()) : Boolean(value);
      } else if (field.type === "colour") {
        const text = String(raw ?? "").trim();
        values[field.key] = COLOUR.test(text) ? text.toLowerCase() : fallback;
      } else if (field.type === "choice") {
        const text = String(raw ?? "").trim().toLowerCase();
        values[field.key] = (field.choices || []).some(([value]) => value === text) ? text : fallback;
      } else {
        let text = String(raw ?? "").replace(/\s+/gu, " ").trim();
        text = [...text].slice(0, field.max_length ?? 64).join("") || fallback;
        if (field.safe_name || ["font_family", "style_name"].includes(field.key)) {
          text = text.replace(/[,{}\\]/g, "").trim() || fallback;
        }
        values[field.key] = text;
      }
    }
    if (Object.hasOwn(values, "caption_alignment")) {
      const legacy = { top: 8, middle: 5, bottom: 2 }[String(settings?.position || "").trim().toLowerCase()] || 2;
      values.caption_alignment = boundedInt(settings?.caption_alignment, legacy, 1, 9);
    }
    return values;
  }

  function hexToRgba(hex, alpha) {
    const value = COLOUR.test(String(hex)) ? String(hex).slice(1) : "111827";
    const full = value.length === 3 ? value.split("").map((part) => part + part).join("") : value;
    const number = Number.parseInt(full, 16);
    return `rgba(${(number >> 16) & 255},${(number >> 8) & 255},${number & 255},${alpha})`;
  }

  function normaliseStyle(settings = {}, schema) {
    settings = settings || {};
    const values = normaliseValues(settings, schema);
    const alignment = values.caption_alignment || 2;
    return {
      values, alignment,
      fontSize: values.font_size ?? 22,
      fontColor: COLOUR.test(values.font_color) ? values.font_color : "#ffffff",
      background: hexToRgba(values.background_color, (values.background_opacity ?? 78) / 100),
      position: alignment >= 7 ? "top" : alignment >= 4 ? "middle" : "bottom",
      horizontal: (alignment - 1) % 3,
      borderStyle: values.border_style || "box",
      outline: values.outline_width ?? 1,
      shadow: values.shadow_depth ?? 0,
      marginLeft: values.margin_l ?? 60,
      marginRight: values.margin_r ?? 60,
      marginVertical: values.margin_v ?? 55,
      format: settings.caption_format === "ass" ? "ass" : "vtt",
    };
  }

  function fontStack(family) {
    const chosen = String(family || "").replace(/[^\p{L}\p{N}\s._-]/gu, "").trim();
    return chosen ? `"${chosen}", ${FALLBACK_FONTS}` : FALLBACK_FONTS;
  }

  function canonicalLanguage(value) {
    if (value && typeof value === "object") return canonicalLanguage(value.mode ?? value.language_mode);
    const mode = String(value ?? "").trim().toLowerCase();
    return ["original", "translated", "bilingual"].includes(mode) ? mode : null;
  }

  function layoutLanguage(value) {
    if (!value || typeof value !== "object") return null;
    for (const candidate of [value.language_mode, value.layout_context?.language_mode,
      value.layout_json?.language_mode, value.layout?.language_mode, value.metadata?.language_mode,
      value.layout_json?.layout_context?.language_mode, value.layout?.layout_context?.language_mode]) {
      const mode = canonicalLanguage(candidate);
      if (mode) return mode;
    }
    return null;
  }

  function captionMode(settings = {}, layout) {
    if (settings?.caption_mode === "none") return "none";
    return canonicalLanguage(settings?.caption_language_override) || layoutLanguage(layout) || "bilingual";
  }

  function layoutItems(value) {
    if (!value || typeof value !== "object") return [];
    if (Array.isArray(value)) return value;
    for (const key of ["layouts", "layout_results", "results", "cues", "segments", "items"]) {
      if (Array.isArray(value[key])) return value[key];
    }
    const history = value.layout_revision != null && value.cue_id == null
      && value.source_text == null && value.translated_text == null
      && ("layout_json" in value || "layout" in value);
    const cue = value.cue_id != null || value.source_text != null || value.translated_text != null
      || Array.isArray(value.source_lines) || Array.isArray(value.translated_lines)
      || (value.source && typeof value.source === "object")
      || (value.translated && typeof value.translated === "object");
    if (cue && !history) return [value];
    for (const nested of [value.layout_json, value.layout]) {
      if (nested && typeof nested === "object" && nested !== value) {
        const items = layoutItems(nested);
        if (items.length) return items;
      }
    }
    if ("layout_json" in value || "layout" in value) return [];
    return value.id != null || value.ordinal != null ? [value] : [];
  }

  function layoutCueFor(segment, index, layout) {
    const items = layoutItems(layout);
    const id = segment?.id ?? segment?.cue_id;
    const ordinal = segment?.ordinal;
    let match = items.find((item) => item && id != null && String(item.cue_id ?? item.id ?? "") === String(id));
    if (!match && ordinal != null) {
      match = items.find((item) => item && item.ordinal != null
        && (id == null || (item.cue_id == null && item.id == null)) && String(item.ordinal) === String(ordinal));
    }
    if (!match && items[index] && items.every((item) => item
      && item.id == null && item.cue_id == null && item.ordinal == null)) match = items[index];
    return match || null;
  }

  function layoutLines(row, language, fallback = "") {
    if (!row) return fallback ? [fallback] : [];
    const detail = row[language] || {};
    const lines = detail.raw_lines || detail.lines || row[`${language}_raw_lines`] || row[`${language}_lines`];
    return Array.isArray(lines) && lines.length ? lines.map((line) => String(line ?? "")) : (fallback ? [fallback] : []);
  }

  function dataMode(data) {
    if (data?.enabled === false) return "none";
    return ["original", "translated", "bilingual", "none"].includes(data?.mode)
      ? data.mode : captionMode(data?.settings, data?.layout);
  }

  /** A renderer-independent snapshot, also usable by a host's frame capture. */
  function selectCaption(data, milliseconds) {
    const segments = Array.isArray(data?.segments) ? data.segments : [];
    const cues = Array.isArray(data?.translation_cues) ? data.translation_cues : [];
    const active = (cue) => milliseconds >= cue.start_ms && (milliseconds < cue.end_ms
      || (milliseconds === data?.duration_ms && milliseconds === cue.end_ms));
    const index = segments.findIndex(active);
    const segment = segments[index] || null;
    const translationCue = cues.find(active) || null;
    const row = segment ? layoutCueFor(segment, index, data?.layout) : null;
    const mode = dataMode(data);
    const sourceText = String(segment?.source_text || "");
    const translatedText = String(translationCue?.text || (!cues.length ? segment?.translated_text : "")
      || (sourceText ? MISSING_TRANSLATION : ""));
    return {
      mode, segment, translationCue,
      sourceLines: mode === "translated" || mode === "none" ? [] : layoutLines(row, "source", sourceText),
      translatedLines: mode === "original" || mode === "none" ? [] : (cues.length
        ? [translatedText].filter(Boolean) : layoutLines(row, "translated", translatedText)),
      sourceApproved: Boolean(row),
      translatedApproved: !cues.length && Boolean(row),
      sourceTiming: segment,
      translationTiming: translationCue || segment,
    };
  }

  function nativeVttEscape(value) {
    return String(value ?? "").replace(/\0/g, "").replace(/&/g, "&amp;")
      .replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/\r\n?/g, "\n").replace(/\n(?=\n)/g, "\n\u200b");
  }

  function nativeVttTime(milliseconds) {
    const value = Math.max(0, Math.round(Number(milliseconds) || 0));
    const hours = Math.floor(value / 3600000);
    const minutes = Math.floor(value / 60000) % 60;
    const seconds = Math.floor(value / 1000) % 60;
    return `${String(hours).padStart(2, "0")}:${String(minutes).padStart(2, "0")}:${String(seconds).padStart(2, "0")}.${String(value % 1000).padStart(3, "0")}`;
  }

  function nativeCueSettings(style) {
    const left = Math.max(0, Math.min(20, style.marginLeft / 1920 * 100));
    const right = Math.max(0, Math.min(20, style.marginRight / 1920 * 100));
    const vertical = Math.max(0, Math.min(20, style.marginVertical / 1080 * 100));
    const column = style.horizontal;
    const line = style.position === "top" ? vertical : style.position === "middle" ? 50 : 100 - vertical;
    const position = column === 0 ? left : column === 1 ? 50 : 100 - right;
    const align = column === 0 ? "start" : column === 1 ? "center" : "end";
    return `line:${line.toFixed(2)}% position:${position.toFixed(2)}% align:${align} size:${Math.max(30, 100 - left - right).toFixed(2)}%`;
  }

  function nativePayload(data, style) {
    if (!data || dataMode(data) === "none") return "WEBVTT\n\n";
    const mode = dataMode(data);
    const boundaries = new Set();
    const segments = Array.isArray(data.segments) ? data.segments : [];
    const translations = Array.isArray(data.translation_cues) ? data.translation_cues : [];
    for (const cue of [...segments, ...(mode === "original" ? [] : translations)]) {
      if (Number(cue.end_ms) <= Number(cue.start_ms)) continue;
      boundaries.add(Number(cue.start_ms));
      boundaries.add(Number(cue.end_ms));
    }
    const times = [...boundaries].filter((time) => Number.isFinite(time) && time >= 0).sort((a, b) => a - b);
    const cues = [];
    const escape = (lines) => {
      let text = lines.join("\n");
      // Native fullscreen cannot implement ASS transforms/inline font runs.
      if (style.format === "ass" && style.values.inline_font_scale) text = text.replace(/\{\\fs\d+(?:\.\d+)?\}/g, "");
      return nativeVttEscape(text);
    };
    for (let index = 0; index + 1 < times.length; index += 1) {
      const start = times[index];
      const end = times[index + 1];
      const snapshot = selectCaption(data, start + (end - start) / 2);
      const parts = [];
      if (snapshot.translatedLines.join("")) parts.push(`<c.translation>${escape(snapshot.translatedLines)}</c>`);
      if (snapshot.sourceLines.join("")) parts.push(`<c.source>${escape(snapshot.sourceLines)}</c>`);
      if (parts.length) cues.push({ start, end, text: parts.join("\n") });
    }
    const settings = nativeCueSettings(style);
    return `WEBVTT\n\n${cues.map((cue, index) => (
      `${index + 1}\n${nativeVttTime(cue.start)} --> ${nativeVttTime(cue.end)} ${settings}\n${cue.text}`
    )).join("\n\n")}\n`;
  }

  const CJK = /[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]/;

  function captionCharWidth(character) {
    if (character === " " || character === "\t") return 0.3;
    if (CJK.test(character)) return 1;
    return /[A-Z0-9]/.test(character) ? 0.62 : 0.6;
  }

  function captionMeasure(text) {
    let width = 0;
    for (const character of String(text ?? "").replace(/\{[^}]*\}/g, "")) {
      if (character !== "\n") width += captionCharWidth(character);
    }
    return width;
  }

  function captionTokens(text) {
    const raw = String(text ?? "").match(/\{[^}]*\}|[^\s{}]+|\s+/g) || [];
    const tokens = [];
    for (const token of raw) {
      if (/^\s+$/.test(token) || /^\{[^}]*\}$/.test(token)) {
        tokens.push(token);
        continue;
      }
      const parts = token.match(/[\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]|[^\u2e80-\u9fff\u3000-\u303f\uff00-\uffef\uac00-\ud7af]+/g) || [token];
      for (const part of parts) {
        if (tokens.length && /^[，。、；：！？）〕］｝〉》」』】….,!?;:)\]}%]$/.test(part)) tokens[tokens.length - 1] += part;
        else tokens.push(part);
      }
    }
    return tokens;
  }

  function captionWrapParagraph(paragraph, maxWidth) {
    const lines = [];
    let line = "";
    let width = 0;
    let pendingSpace = false;
    const pushLine = () => { lines.push(line.trimEnd()); line = ""; width = 0; pendingSpace = false; };
    for (const token of captionTokens(paragraph)) {
      if (/^\s+$/.test(token)) { pendingSpace = Boolean(line); continue; }
      if (/^\{[^}]*\}$/.test(token)) { line += token; continue; }
      const tokenWidth = captionMeasure(token);
      if (width > 0 && width + (pendingSpace ? 0.3 : 0) + tokenWidth > maxWidth) pushLine();
      if (tokenWidth > maxWidth) {
        for (const character of token) {
          const characterWidth = captionCharWidth(character);
          if (width > 0 && width + characterWidth > maxWidth) pushLine();
          line += character;
          width += characterWidth;
        }
        pendingSpace = false;
        continue;
      }
      if (pendingSpace && line) { line += " "; width += 0.3; }
      pendingSpace = false;
      line += token;
      width += tokenWidth;
    }
    if (line || !lines.length) lines.push(line.trimEnd());
    return lines;
  }

  function styleReadout(field, value) {
    if (field.type === "bool") return value ? "開" : "關";
    if (field.type === "choice") return (field.choices || []).find(([option]) => option === value)?.[1] || "";
    return field.type === "text" ? "" : `${value}${field.suffix || ""}`;
  }

  function create(options) {
    const { player, overlay, source, translation, track, panel } = options;
    if (!player || !overlay || !source || !translation) throw new TypeError("Caption player, overlay and both text elements are required");
    const doc = options.document || player.ownerDocument || globalThis.document;
    const view = doc.defaultView || globalThis.window || globalThis;
    const prefix = options.controlPrefix ?? "captionStyle_";
    if (!/^[A-Za-z][A-Za-z0-9_-]*$/.test(prefix)) throw new TypeError("Invalid caption control prefix");
    const instanceId = `vc${++instanceCount}`;
    player.setAttribute("data-vidora-caption-engine", instanceId);
    overlay.classList.add("caption-overlay");
    let dataSource = options.data;
    let destroyed = false;
    let nativeEventFullscreen = null;
    let trackUrl = "";
    let trackKey = "";
    let trackInputs = [];
    let overlayKey = "";
    let cueSheet = null;
    let cueRules = [];
    let presentationKey = "";
    let pendingResize = null;
    const pendingUrls = new Map();
    const controls = new Map();
    const paginationCache = new Map();
    const removers = [];
    const getData = () => typeof dataSource === "function" ? dataSource() : dataSource;
    const schema = () => styleSchema(typeof options.schema === "function" ? options.schema() : options.schema);
    const style = (settings = getData()?.settings || {}) => normaliseStyle(settings, schema());
    const listen = (target, event, callback) => {
      target?.addEventListener?.(event, callback);
      removers.push(() => target?.removeEventListener?.(event, callback));
    };
    const nativeFullscreen = () => nativeEventFullscreen ?? (doc.fullscreenElement === player || doc.webkitFullscreenElement === player
      || player.webkitPresentationMode === "fullscreen" || Boolean(player.webkitDisplayingFullscreen));

    function presentation() {
      if (style().format === "ass") {
        return {
          format: "ass", approximate: true, nativeFullscreen: nativeFullscreen(),
          note: nativeFullscreen()
            ? "原生影片全螢幕使用可讀的 WebVTT 字幕備援；ASS 的縮放、旋轉、文字內字級及部分樣式受瀏覽器／系統限制，並非逐像素相同。"
            : "ASS 目前由 Vidora 樣式層近似呈現；複雜特效及部分進階欄位仍以輸出的 ASS 檔為準。",
        };
      }
      return { format: "vtt", approximate: false, nativeFullscreen: nativeFullscreen(),
        note: "畫面使用原生 WebVTT 字幕軌；瀏覽器會依 cue 時間呈現字幕。" };
    }

    function renderControls() {
      if (!panel || destroyed) return;
      panel.classList.add("caption-style-groups");
      panel.replaceChildren();
      controls.clear();
      const definition = schema();
      for (const group of definition.groups) {
        const fields = definition.fields.filter((field) => field.group === group);
        if (!fields.length) continue;
        const section = doc.createElement("div");
        section.className = "caption-style-group";
        const heading = doc.createElement("div");
        heading.className = "caption-style-group-title";
        heading.textContent = options.groupLabels?.[group] || GROUP_LABELS[group] || group;
        const grid = doc.createElement("div");
        grid.className = "caption-style-grid";
        for (const field of fields) {
          const label = doc.createElement("label");
          label.className = `setting-label caption-style-field ${field.type}`;
          label.setAttribute("for", `${prefix}${field.key}`);
          const caption = doc.createElement("span");
          caption.textContent = field.label;
          const readout = doc.createElement("span");
          readout.className = "caption-style-value";
          readout.id = `${prefix}${field.key}Value`;
          const input = doc.createElement(field.type === "choice" ? "select" : "input");
          input.id = `${prefix}${field.key}`;
          if (field.type === "choice") {
            for (const [value, text] of field.choices || []) {
              const option = doc.createElement("option");
              option.value = value;
              option.textContent = text;
              input.append(option);
            }
          } else if (field.type === "bool") input.type = "checkbox";
          else if (field.type === "colour") input.type = "color";
          else if (field.type === "int") {
            input.type = "range";
            input.min = String(field.min ?? 0);
            input.max = String(field.max ?? 100);
            input.step = "1";
          } else {
            input.type = "text";
            input.maxLength = field.max_length ?? 64;
          }
          controls.set(field.key, { input, readout });
          label.append(caption, readout, input);
          grid.append(label);
        }
        section.append(heading, grid);
        panel.append(section);
      }
      syncControls();
    }

    function syncControls(settings = getData()?.settings || {}) {
      const values = style(settings).values;
      for (const field of schema().fields) {
        const nodes = controls.get(field.key);
        if (!nodes) continue;
        if (field.type === "bool") nodes.input.checked = Boolean(values[field.key]);
        else nodes.input.value = String(values[field.key]);
        nodes.readout.textContent = styleReadout(field, values[field.key]);
      }
    }

    function readControls() {
      const values = {};
      for (const field of schema().fields) {
        const input = controls.get(field.key)?.input;
        if (input) values[field.key] = field.type === "bool" ? Boolean(input.checked) : input.value;
      }
      return normaliseValues(values, schema());
    }

    function reactToStyleInput(event) {
      if (!event.target?.id?.startsWith(prefix) || destroyed) return;
      const key = event.target.id.slice(prefix.length);
      const field = schema().fields.find((item) => item.key === key);
      const nodes = controls.get(key);
      if (!field || nodes?.input !== event.target) return;
      const values = readControls();
      nodes.readout.textContent = styleReadout(field, values[key]);
      options.onStyleInput?.(values, event);
    }

    function removeCueRules() {
      if (cueSheet) {
        for (let index = cueSheet.cssRules.length - 1; index >= 0; index -= 1) {
          if (cueRules.includes(cueSheet.cssRules[index])) cueSheet.deleteRule(index);
        }
      }
      cueRules = [];
      cueSheet = null;
    }

    function ensureCueRules() {
      // A self-hosted stylesheet is editable through CSSOM under style-src 'self'.
      // Never create an inline <style>, interpolate user CSS, or use cssText.
      const sheet = options.styleSheet || doc.querySelector('link[data-vidora-captions]')?.sheet;
      if (!sheet || sheet === cueSheet) return;
      removeCueRules();
      cueSheet = sheet;
      for (const suffix of ["", "(.source)", "(.translation)"]) {
        try {
          const index = sheet.insertRule(`video[data-vidora-caption-engine="${instanceId}"]::cue${suffix} {}`, sheet.cssRules.length);
          cueRules.push(sheet.cssRules[index]);
        } catch (_) { cueRules.push(null); } // Some native players only support the base ::cue selector.
      }
    }

    function applyNativeStyle(currentStyle) {
      ensureCueRules();
      const rect = player.getBoundingClientRect?.() || {};
      const scale = player.videoWidth > 0 && rect.width > 0 ? rect.width / player.videoWidth : 1;
      const size = Math.max(12, currentStyle.fontSize * 1.9 * scale);
      const outline = COLOUR.test(currentStyle.values.outline_color) ? currentStyle.values.outline_color : "#000000";
      const stroke = Math.min(12, currentStyle.outline);
      const shadow = Math.min(12, currentStyle.shadow * 2);
      const effects = [];
      if (stroke) {
        for (const [x, y] of [[-1, -1], [0, -1], [1, -1], [-1, 0], [1, 0], [-1, 1], [0, 1], [1, 1]]) {
          effects.push(`${x * stroke}px ${y * stroke}px 0 ${outline}`);
        }
      }
      if (shadow) effects.push(`0 ${shadow}px ${shadow}px ${outline}`);
      const base = cueRules[0]?.style;
      if (base) Object.assign(base, {
        fontFamily: fontStack(currentStyle.values.font_family), fontSize: `${size.toFixed(2)}px`,
        fontWeight: currentStyle.values.bold ? "700" : "400", fontStyle: currentStyle.values.italic ? "italic" : "normal",
        color: currentStyle.fontColor, backgroundColor: currentStyle.borderStyle === "outline" ? "transparent" : currentStyle.background,
        textShadow: effects.join(",") || "none", letterSpacing: `${currentStyle.values.spacing ?? 0}px`,
        textDecoration: [currentStyle.values.underline ? "underline" : "", currentStyle.values.strikeout ? "line-through" : ""].filter(Boolean).join(" ") || "none",
      });
      if (cueRules[1]?.style) Object.assign(cueRules[1].style, {
        color: currentStyle.fontColor, fontSize: `${Math.max(9, size * SOURCE_FONT_SCALE).toFixed(2)}px`,
      });
      if (cueRules[2]?.style) Object.assign(cueRules[2].style, { color: currentStyle.fontColor, fontSize: `${size.toFixed(2)}px` });
    }

    function revokePending(url) {
      const timer = pendingUrls.get(url);
      if (timer !== undefined) globalThis.clearTimeout(timer);
      pendingUrls.delete(url);
      globalThis.URL?.revokeObjectURL?.(url);
    }

    function clearNativeTrack() {
      if (track?.track) track.track.mode = "disabled";
      track?.removeAttribute?.("src");
      if (trackUrl) globalThis.URL?.revokeObjectURL?.(trackUrl);
      trackUrl = "";
      trackKey = "";
      trackInputs = [];
      for (const url of pendingUrls.keys()) revokePending(url);
    }

    function syncNativeTrack(data = getData(), currentStyle = style()) {
      if (destroyed || !track?.track || !data || data.enabled === false || player.hidden) {
        clearNativeTrack();
        return false;
      }
      if (!globalThis.Blob || !globalThis.URL?.createObjectURL) return false;
      const mode = dataMode(data);
      const inputs = [data.segments?.length ? data.segments : null,
        data.translation_cues?.length ? data.translation_cues : null, data.layout];
      const key = JSON.stringify([data.id, data.revision ?? data.current_subtitle_revision ?? 0,
        mode, currentStyle.format, currentStyle.values]);
      const useNative = currentStyle.format === "vtt" || nativeFullscreen();
      if (key !== trackKey || inputs.some((value, index) => value !== trackInputs[index])) {
        const nextUrl = globalThis.URL.createObjectURL(new globalThis.Blob([nativePayload(data, currentStyle)], { type: "text/vtt;charset=utf-8" }));
        const previous = trackUrl;
        // Hidden, rather than disabled, preloads ASS's fallback before a user
        // enters a native VIDEO fullscreen where its sibling overlay is absent.
        track.track.mode = "hidden";
        track.src = nextUrl;
        trackUrl = nextUrl;
        trackKey = key;
        trackInputs = inputs;
        if (previous) pendingUrls.set(previous, globalThis.setTimeout(() => revokePending(previous), 1500));
      }
      applyNativeStyle(currentStyle);
      track.track.mode = mode === "none" ? "disabled" : useNative ? "showing" : "hidden";
      return useNative;
    }

    function applyOverlayStyle(currentStyle, mode) {
      const rect = player.getBoundingClientRect?.() || {};
      const key = JSON.stringify([currentStyle.values, mode, rect.width, rect.height, player.videoWidth, player.videoHeight]);
      if (key === overlayKey) return;
      overlayKey = key;
      const horizontalScale = player.videoWidth > 0 && rect.width > 0 ? rect.width / player.videoWidth : 1;
      const verticalScale = player.videoHeight > 0 && rect.height > 0 ? rect.height / player.videoHeight : 1;
      const fontSize = currentStyle.fontSize * 1.9 * horizontalScale;
      const verticalMargin = currentStyle.marginVertical * verticalScale;
      overlay.classList.remove("position-top", "position-middle", "align-left", "align-right");
      if (currentStyle.position === "top") overlay.classList.add("position-top");
      if (currentStyle.position === "middle") overlay.classList.add("position-middle");
      if (currentStyle.horizontal === 0) overlay.classList.add("align-left");
      if (currentStyle.horizontal === 2) overlay.classList.add("align-right");
      overlay.classList.toggle("caption-outline", currentStyle.borderStyle === "outline");
      Object.assign(overlay.style, {
        left: `${(currentStyle.marginLeft / (player.videoWidth || 1920) * 100).toFixed(2)}%`,
        right: `${(currentStyle.marginRight / (player.videoWidth || 1920) * 100).toFixed(2)}%`,
        top: currentStyle.position === "top" ? `${verticalMargin}px` : currentStyle.position === "middle" ? "50%" : "auto",
        bottom: currentStyle.position === "bottom" ? `${verticalMargin}px` : "auto",
        transform: currentStyle.position === "middle" ? "translateY(-50%)" : "none",
      });
      for (const line of [source, translation]) Object.assign(line.style, {
        fontSize: `${line === source && mode !== "translated" ? fontSize * SOURCE_FONT_SCALE : fontSize}px`,
        fontFamily: fontStack(currentStyle.values.font_family), fontWeight: currentStyle.values.bold ? "700" : "400",
        fontStyle: currentStyle.values.italic ? "italic" : "normal", color: currentStyle.fontColor,
        backgroundColor: currentStyle.borderStyle === "outline" ? "transparent" : currentStyle.background,
        webkitTextStroke: currentStyle.outline && currentStyle.borderStyle === "outline"
          ? `${currentStyle.outline * horizontalScale}px ${currentStyle.values.outline_color || "#000000"}` : "0 transparent",
        textShadow: currentStyle.shadow ? `0 ${currentStyle.shadow * verticalScale}px ${Math.max(1, currentStyle.shadow * verticalScale)}px ${currentStyle.values.outline_color || "#000000"}` : "none",
        padding: currentStyle.borderStyle === "outline" ? "0" : "", letterSpacing: `${currentStyle.values.spacing ?? 0}px`,
        transform: `scale(${(currentStyle.values.scale_x ?? 100) / 100}, ${(currentStyle.values.scale_y ?? 100) / 100}) rotate(${currentStyle.values.rotation ?? 0}deg)`,
        textDecoration: [currentStyle.values.underline ? "underline" : "", currentStyle.values.strikeout ? "line-through" : ""].filter(Boolean).join(" ") || "none",
      });
    }

    function appendAssText(parent, text, currentStyle) {
      const raw = String(text ?? "");
      const pattern = currentStyle.format === "ass" && currentStyle.values.inline_font_scale ? /\{\\fs(\d+(?:\.\d+)?)\}/g : null;
      if (!pattern) { parent.append(doc.createTextNode(raw)); return; }
      const rect = player.getBoundingClientRect?.() || {};
      const scale = player.videoWidth > 0 && rect.width > 0 ? rect.width / player.videoWidth : 1;
      let cursor = 0;
      let size = null;
      const append = (text) => {
        if (size == null) parent.append(doc.createTextNode(text));
        else {
          const span = doc.createElement("span");
          span.className = "caption-inline-run";
          span.style.fontSize = `${Math.max(1, Math.min(400, Number(size))) * 1.9 * scale}px`;
          span.textContent = text;
          parent.append(span);
        }
      };
      for (const match of raw.matchAll(pattern)) {
        if (match.index > cursor) append(raw.slice(cursor, match.index));
        size = match[1];
        cursor = match.index + match[0].length;
      }
      if (cursor < raw.length) append(raw.slice(cursor));
    }

    function pages(text, element) {
      const raw = String(text ?? "");
      if (!raw) return [""];
      const playerRect = player.getBoundingClientRect?.() || {};
      const overlayRect = overlay.getBoundingClientRect?.() || {};
      const playerWidth = Number(playerRect.width) || Number(player.clientWidth) || 0;
      const overlayWidth = Number(overlayRect.width) || Number(overlay.clientWidth) || playerWidth * 0.82 || 600;
      const fontPx = Math.max(8, Number.parseFloat(element?.style?.fontSize) || 22);
      const playerHeight = Number(playerRect.height) || Number(player.clientHeight) || 0;
      const maxLines = playerHeight > 0 ? Math.max(1, Math.min(2,
        Math.floor((playerHeight * 0.16 + 6) / (fontPx * 1.45 + 6)))) : 2;
      const maxEm = Math.max(6, (Math.max(120, overlayWidth * 0.9 - 18) / fontPx) * 0.92);
      const key = `${maxEm.toFixed(2)}\u0000${maxLines}\u0000${raw}`;
      if (paginationCache.has(key)) return paginationCache.get(key);
      const result = [];
      let lines = [];
      for (const paragraph of raw.replace(/\r\n?/g, "\n").split("\n")) {
        for (const line of captionWrapParagraph(paragraph, maxEm)) {
          if (lines.length >= maxLines) { result.push(lines.join("\n")); lines = []; }
          lines.push(line);
        }
      }
      if (lines.length) result.push(lines.join("\n"));
      if (paginationCache.size >= 160) paginationCache.clear();
      paginationCache.set(key, result);
      return result;
    }

    function pageText(text, element, timing, milliseconds) {
      if (!text || !Number.isFinite(Number(timing?.start_ms)) || !Number.isFinite(Number(timing?.end_ms))
          || timing.end_ms <= timing.start_ms) return text;
      const parts = pages(text, element);
      if (parts.length <= 1) return text;
      const weights = parts.map((part) => Math.max(1, captionMeasure(part)));
      let remaining = Math.max(0, Math.min(1, (milliseconds - timing.start_ms) / (timing.end_ms - timing.start_ms)))
        * weights.reduce((sum, value) => sum + value, 0);
      for (let index = 0; index < parts.length; index += 1) {
        if (remaining < weights[index]) return parts[index];
        remaining -= weights[index];
      }
      return parts[parts.length - 1];
    }

    function renderLines(element, lines, approved, timing, milliseconds, currentStyle) {
      element.replaceChildren();
      element.classList.toggle("approved-layout-lines", approved);
      if (approved) {
        for (const line of lines) {
          const node = doc.createElement("span");
          node.className = "caption-line";
          appendAssText(node, line, currentStyle);
          element.append(node);
        }
      } else appendAssText(element, pageText(lines.join("\n"), element, timing, milliseconds), currentStyle);
      element.hidden = !lines.join("");
    }

    function render() {
      if (destroyed) return;
      const data = getData();
      if (!data || data.enabled === false || player.hidden) {
        clearNativeTrack();
        overlay.hidden = true;
        return;
      }
      const currentStyle = style(data.settings);
      const mode = dataMode(data);
      applyOverlayStyle(currentStyle, mode);
      const info = presentation();
      const nextPresentationKey = JSON.stringify(info);
      if (nextPresentationKey !== presentationKey) {
        presentationKey = nextPresentationKey;
        options.onPresentationChange?.(info);
      }
      if (syncNativeTrack(data, currentStyle) || mode === "none") { overlay.hidden = true; return; }
      const milliseconds = player.currentTime * 1000;
      const snapshot = selectCaption(data, milliseconds);
      const translatedOnly = mode === "translated";
      renderLines(source, translatedOnly ? snapshot.translatedLines : snapshot.sourceLines,
        translatedOnly ? snapshot.translatedApproved : snapshot.sourceApproved,
        translatedOnly ? snapshot.translationTiming : snapshot.sourceTiming, milliseconds, currentStyle);
      renderLines(translation, snapshot.translatedLines, snapshot.translatedApproved, snapshot.translationTiming, milliseconds, currentStyle);
      translation.hidden = mode !== "bilingual" || translation.hidden;
      overlay.hidden = source.hidden && translation.hidden;
    }

    function apply() { if (!destroyed) { syncControls(); render(); } }
    function clear() {
      clearNativeTrack();
      paginationCache.clear();
      overlayKey = "";
      overlay.hidden = true;
      source.replaceChildren();
      translation.replaceChildren();
    }

    const resize = () => {
      if (destroyed || pendingResize !== null) return;
      const callback = () => { pendingResize = null; render(); };
      pendingResize = view.requestAnimationFrame ? view.requestAnimationFrame(callback) : globalThis.setTimeout(callback, 0);
    };
    listen(panel, "input", reactToStyleInput);
    listen(panel, "change", reactToStyleInput);
    listen(player, "timeupdate", render);
    listen(player, "seeked", render);
    listen(player, "loadedmetadata", render);
    listen(player, "webkitbeginfullscreen", () => { nativeEventFullscreen = true; render(); });
    listen(player, "webkitendfullscreen", () => { nativeEventFullscreen = false; render(); });
    listen(player, "webkitpresentationmodechanged", () => {
      nativeEventFullscreen = player.webkitPresentationMode === "fullscreen";
      render();
    });
    const documentFullscreenChanged = () => { nativeEventFullscreen = null; render(); };
    listen(doc, "fullscreenchange", documentFullscreenChanged);
    listen(doc, "webkitfullscreenchange", documentFullscreenChanged);
    listen(view, "resize", resize);
    listen(track, "load", () => {
      for (const url of pendingUrls.keys()) revokePending(url);
      render();
    });
    const observer = globalThis.ResizeObserver ? new globalThis.ResizeObserver(resize) : null;
    observer?.observe(options.container || player);

    return Object.freeze({
      schema, style, presentation, renderControls, syncControls, readControls, apply, render, clear,
      defaults: () => Object.fromEntries(schema().fields.map((field) => [field.key, field.default])),
      setData(data) { dataSource = data; apply(); },
      invalidate() { trackKey = ""; overlayKey = ""; paginationCache.clear(); },
      snapshot: (milliseconds = player.currentTime * 1000) => selectCaption(getData(), milliseconds),
      nativePayload: () => nativePayload(getData(), style()),
      syncNativeTrack, pages,
      destroy() {
        if (destroyed) return;
        destroyed = true;
        clear();
        removers.forEach((remove) => remove());
        observer?.disconnect();
        if (pendingResize !== null) {
          if (view.cancelAnimationFrame) view.cancelAnimationFrame(pendingResize);
          else globalThis.clearTimeout(pendingResize);
        }
        removeCueRules();
        if (player.getAttribute("data-vidora-caption-engine") === instanceId) player.removeAttribute("data-vidora-caption-engine");
      },
    });
  }

  globalThis.VidoraCaptions = Object.freeze({
    create, styleSchema, normaliseValues, normaliseStyle, captionMode, canonicalLanguage, layoutLanguage,
    layoutItems, layoutCueFor, layoutLines, selectCaption, nativePayload, SOURCE_FONT_SCALE, MISSING_TRANSLATION,
  });
})();
