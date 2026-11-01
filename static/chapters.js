"use strict";
// 由 frontend/src/chapters.ts 編譯產生 static/chapters.js；請勿手動編輯 static/chapters.js。
(() => {
    "use strict";
    const clone = (value) => JSON.parse(JSON.stringify(value));
    function time(milliseconds, precise = false) {
        const value = Math.max(0, Math.round(Number(milliseconds) || 0));
        const seconds = Math.floor(value / 1000);
        const result = [Math.floor(seconds / 3600), Math.floor(seconds / 60) % 60, seconds % 60]
            .map((part) => String(part).padStart(2, "0")).join(":");
        return result + (precise ? `.${String(value % 1000).padStart(3, "0")}` : "");
    }
    function parseTime(value) {
        const match = /^(\d+):(\d{2}):(\d{2})(?:\.(\d{1,3}))?$/.exec(String(value).trim());
        if (!match || Number(match[2]) > 59 || Number(match[3]) > 59)
            return NaN;
        const result = (Number(match[1]) * 3600 + Number(match[2]) * 60 + Number(match[3])) * 1000
            + Number((match[4] || "").padEnd(3, "0"));
        return Number.isSafeInteger(result) ? result : NaN;
    }
    function node(tag, text, className) {
        const element = document.createElement(tag);
        if (text !== undefined)
            element.textContent = String(text);
        if (className)
            element.className = className;
        return element;
    }
    function create({ root, player, request, canGenerate = () => true, onSeek, onChange = () => { }, readOnly = false }) {
        let video = null;
        let data = null;
        let draft = null;
        let fields = [];
        let scope = 0;
        let loadSequence = 0;
        let pollSequence = 0;
        let loading = false;
        let saving = false;
        let job = null;
        let timer = undefined;
        let notice = "";
        let confirming = false;
        let sequence = 0;
        let current = -1;
        let rows = [];
        let previousButton;
        let nextButton;
        const running = () => saving || ["queued", "running"].includes(job?.status);
        const chapters = () => data?.chapters || [];
        const endpoint = () => `/api/videos/${encodeURIComponent(video.id)}/chapters`;
        function report(message) {
            notice = message;
            const status = root.querySelector(".chapter-status");
            if (status) {
                status.textContent = notice;
                status.hidden = !notice;
            }
        }
        function button(text, action, handler, disabled = false) {
            const element = node("button", text, "outline-button");
            element.type = "button";
            element.dataset.chapterAction = action;
            element.disabled = disabled;
            element.addEventListener("click", () => { if (!element.disabled)
                return handler(); });
            return element;
        }
        function seek(milliseconds) {
            if (!video || !Number.isFinite(milliseconds))
                return;
            if (onSeek)
                onSeek(milliseconds);
            else
                player.currentTime = milliseconds / 1000;
            updateCurrent();
        }
        function updateCurrent() {
            const now = Math.round((Number(player.currentTime) || 0) * 1000);
            current = chapters().findIndex((item, index, list) => now >= item.start_ms
                && (now < item.end_ms || (index === list.length - 1 && now === item.end_ms)));
            rows.forEach((row, index) => {
                row.classList.toggle("is-current", index === current);
                const target = row.querySelector(".chapter-seek");
                if (index === current)
                    target?.setAttribute("aria-current", "true");
                else
                    target?.removeAttribute("aria-current");
            });
            if (previousButton)
                previousButton.disabled = current <= 0;
            if (nextButton)
                nextButton.disabled = !chapters().length || current >= chapters().length - 1;
        }
        function renderEditor(list) {
            const form = node("form", undefined, "chapters-editor");
            form.append(node("p", "調整時間會同步更新相鄰小節。合併、拆分後，請確認名稱與重點再儲存。", "chapter-help"));
            fields = [];
            list.forEach((item, index) => {
                const group = node("fieldset", undefined, "chapter-editor-item");
                group.append(node("legend", `小節 ${index + 1}`));
                function input(labelText, value, multiline = false) {
                    const label = node("label", labelText);
                    const control = multiline ? node("textarea") : node("input");
                    if (!multiline)
                        control.type = "text";
                    control.value = value;
                    control.disabled = saving;
                    label.append(control);
                    group.append(label);
                    return control;
                }
                const title = input("名稱", item.title);
                title.maxLength = 160;
                title.required = true;
                const points = input("重點（每行一點，最多 5 點，每點 500 字）", item.points.join("\n"), true);
                points.rows = 4;
                points.maxLength = 2504;
                const start = input("開始（時:分:秒.毫秒）", time(item.start_ms, true));
                const end = input("結束（時:分:秒.毫秒）", time(item.end_ms, true));
                start.readOnly = index === 0;
                end.readOnly = index === list.length - 1;
                start.addEventListener("change", () => { if (fields[index - 1])
                    fields[index - 1].end.value = start.value; });
                end.addEventListener("change", () => { if (fields[index + 1])
                    fields[index + 1].start.value = end.value; });
                fields.push({ title, points, start, end });
                const actions = node("div", undefined, "chapter-actions");
                actions.append(button("在目前位置拆分", `split-${index}`, () => split(index), saving || item.end_ms - item.start_ms < 2));
                if (index < list.length - 1)
                    actions.append(button("與下一節合併", `merge-${index}`, () => merge(index), saving));
                group.append(actions);
                form.append(group);
            });
            const actions = node("div", undefined, "chapter-actions");
            const save = node("button", saving ? "儲存中…" : "儲存變更", "small-primary");
            save.type = "submit";
            save.disabled = saving;
            save.dataset.chapterAction = "save";
            actions.append(save, button("取消編修", "discard", () => { draft = null; notice = ""; render(); }, saving));
            form.append(actions);
            form.addEventListener("submit", (event) => { event.preventDefault(); return saveDraft(); });
            return form;
        }
        function collect() {
            return draft.map((item, index) => ({ ...item, title: fields[index].title.value.trim(),
                points: fields[index].points.value.split(/\r?\n/).map((point) => point.trim()).filter(Boolean),
                start_ms: parseTime(fields[index].start.value), end_ms: parseTime(fields[index].end.value) }));
        }
        function valid(list) {
            const listed = chapters();
            const duration = Number(video.duration_ms) || listed[listed.length - 1]?.end_ms;
            if (!list.length || list.length > 200)
                throw new Error("小節數需為 1–200 節。");
            list.forEach((item, index) => {
                if (!item.title || item.title.length > 160)
                    throw new Error(`小節 ${index + 1} 的名稱需為 1–160 字。`);
                if (item.points.length > 5 || item.points.some((point) => point.length > 500))
                    throw new Error(`小節 ${index + 1} 最多 5 個重點，每點 500 字。`);
                if (!Number.isSafeInteger(item.start_ms) || !Number.isSafeInteger(item.end_ms)
                    || item.start_ms < 0 || item.end_ms <= item.start_ms || item.end_ms > duration
                    || item.start_ms !== (index ? list[index - 1].end_ms : 0))
                    throw new Error("小節時間必須連續、不重疊，且結束晚於開始。");
            });
            if (list[list.length - 1].end_ms !== duration)
                throw new Error("最後一節需涵蓋至影片結束。");
            return list;
        }
        function split(index) {
            draft = collect();
            const item = draft[index];
            if (draft.some((item) => !Number.isSafeInteger(item.start_ms) || !Number.isSafeInteger(item.end_ms))) {
                report("請先修正時間格式。");
                return;
            }
            const now = Math.round((Number(player.currentTime) || 0) * 1000);
            const boundary = now > item.start_ms && now < item.end_ms ? now : Math.floor((item.start_ms + item.end_ms) / 2);
            if (boundary <= item.start_ms || boundary >= item.end_ms)
                return;
            const id = globalThis.crypto?.randomUUID?.() || `chapter-${Date.now()}-${++sequence}`;
            draft.splice(index, 1, { ...item, title: `${item.title}（上）`, end_ms: boundary }, { ...clone(item), id, title: `${item.title}（下）`, start_ms: boundary });
            notice = "已建立拆分預覽，請分配兩節的重點並儲存。";
            render();
        }
        function merge(index) {
            draft = collect();
            if (draft.some((item) => !Number.isSafeInteger(item.start_ms) || !Number.isSafeInteger(item.end_ms))) {
                report("請先修正時間格式。");
                return;
            }
            const first = draft[index];
            const next = draft[index + 1];
            if (!next)
                return;
            draft.splice(index, 2, { ...first, title: `${first.title}／${next.title}`, end_ms: next.end_ms,
                points: [...new Set([...first.points, ...next.points])] });
            notice = "已建立合併預覽，請確認名稱、保留最多 5 個重點後儲存。";
            render();
        }
        async function saveDraft() {
            if (!draft || saving || !video)
                return;
            let list;
            try {
                list = valid(collect());
            }
            catch (error) {
                report(error.message);
                return;
            }
            const token = scope;
            saving = true;
            draft = list;
            notice = "";
            render();
            try {
                const result = await request(endpoint(), { method: "PUT", headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ expected_revision: data.revision, chapters: list }) });
                if (token !== scope)
                    return;
                data = result;
                draft = null;
                notice = "小節已儲存。";
            }
            catch (error) {
                if (token !== scope)
                    return;
                notice = error.status === 409 ? "小節或來源已變更。你的編修仍保留，請先複製需要的內容，再取消編修並重新載入。" : `未儲存：${error.message}`;
            }
            finally {
                if (token === scope) {
                    saving = false;
                    render();
                }
            }
        }
        function render() {
            onChange(chapters());
            root.replaceChildren();
            rows = [];
            fields = [];
            previousButton = nextButton = null;
            const heading = node("div", undefined, "chapter-heading");
            heading.append(node("h2", "影片小節"));
            if (!readOnly) {
                heading.append(button(chapters().length ? "重新生成" : "AI 生成小節", "generate", () => {
                    if (chapters().length) {
                        confirming = true;
                        render();
                    }
                    else
                        return generate(false);
                }, !video || !data || loading || running() || Boolean(draft) || !canGenerate()));
            }
            root.append(heading);
            const status = node("p", notice, "chapter-status");
            status.setAttribute("role", "status");
            status.setAttribute("aria-live", "polite");
            status.hidden = !notice;
            root.append(status);
            if (data?.needs_update)
                root.append(node("p", "字幕或影片來源已變更，小節需重新生成。", "chapter-stale"));
            if (!readOnly && video && !canGenerate())
                root.append(node("p", "請先準備字幕並設定 AI 服務。", "chapter-help"));
            if (confirming) {
                const confirmation = node("div", undefined, "chapter-confirmation");
                confirmation.append(node("p", "重新生成會取代目前的小節與人工編修；成功前保留現有內容。"), button("確認重新生成", "confirm-generate", () => generate(true)), button("保留現有小節", "keep", () => { confirming = false; render(); }));
                root.append(confirmation);
            }
            if (job && ["queued", "running"].includes(job.status)) {
                const progress = node("div", undefined, "chapter-progress");
                progress.append(node("p", job.message || (job.status === "queued" ? "小節生成排隊中…" : "正在分析影片小節…")), button("停止生成", "cancel-job", cancelJob, saving));
                root.append(progress);
            }
            if (draft) {
                root.append(renderEditor(draft));
                return;
            }
            if (!chapters().length)
                root.append(node("p", loading ? "正在載入小節…" : "尚無小節。", "chapter-help"));
            else {
                const navigation = node("div", undefined, "chapter-actions");
                previousButton = button("上一節", "previous", () => seek(chapters()[current - 1]?.start_ms));
                nextButton = button("下一節", "next", () => seek(chapters()[current + 1]?.start_ms));
                navigation.append(previousButton, nextButton);
                if (!readOnly)
                    navigation.append(button("編修小節", "edit", () => { draft = clone(chapters()); notice = ""; render(); }, running() || loading));
                root.append(navigation);
                const list = node("ol", undefined, "chapter-list");
                chapters().forEach((item, index) => {
                    const row = node("li", undefined, "chapter-item");
                    const jump = button("", `seek-${index}`, () => seek(item.start_ms));
                    jump.className = "chapter-seek";
                    jump.append(node("span", `${index + 1}. ${item.title}`, "chapter-title"), node("span", `${time(item.start_ms)} – ${time(item.end_ms)} · ${time(item.end_ms - item.start_ms)}`, "chapter-time"));
                    row.append(jump);
                    if (item.points?.length) {
                        const points = node("ul", undefined, "chapter-points");
                        item.points.forEach((point) => points.append(node("li", point)));
                        row.append(points);
                    }
                    list.append(row);
                    rows.push(row);
                });
                root.append(list);
                updateCurrent();
            }
            if (!readOnly && video)
                root.append(button("重新載入", "reload", () => load(), loading || running()));
        }
        async function poll() {
            if (!job || !video || readOnly)
                return;
            const token = scope;
            const id = job.id;
            const attempt = ++pollSequence;
            clearTimeout(timer);
            try {
                const result = await request("/api/jobs");
                if (token !== scope || job?.id !== id || attempt !== pollSequence)
                    return;
                const latest = (result.jobs || []).find((item) => item.id === id);
                if (!latest) {
                    job = null;
                    notice = "工作紀錄已不在列表，已重新載入小節。";
                    await load(false);
                    return;
                }
                job = latest;
                if (["completed", "failed", "cancelled"].includes(job.status)) {
                    notice = job.status === "completed" ? "小節已生成。" : job.status === "cancelled" ? "已停止生成，原有小節保留。" : `生成失敗，原有小節保留。${job.error || job.message || "可重新嘗試。"}`;
                    job = null;
                    await load(false);
                    return;
                }
            }
            catch (_) {
                if (token !== scope || attempt !== pollSequence)
                    return;
                notice = "暫時無法取得進度，正在重新連線。";
            }
            if (token === scope && job && attempt === pollSequence) {
                render();
                timer = setTimeout(poll, 1500);
            }
        }
        async function generate(overwrite) {
            if (!video || !data || draft || loading || running() || !canGenerate())
                return;
            const token = scope;
            saving = true;
            confirming = false;
            notice = "";
            render();
            try {
                const result = await request(`${endpoint()}/generate`, { method: "POST", headers: { "Content-Type": "application/json" },
                    body: JSON.stringify({ expected_revision: data.revision, overwrite_confirmed: overwrite }) });
                if (token !== scope)
                    return;
                if (!result.job?.id)
                    throw new Error("伺服器未回傳生成工作，請重新載入確認。");
                job = result.job;
                void poll();
            }
            catch (error) {
                if (token === scope)
                    notice = `無法生成：${error.message}`;
            }
            finally {
                if (token === scope) {
                    saving = false;
                    render();
                }
            }
        }
        async function cancelJob() {
            if (!job || saving)
                return;
            const token = scope;
            const id = job.id;
            pollSequence += 1;
            clearTimeout(timer);
            saving = true;
            render();
            try {
                await request(`/api/jobs/${encodeURIComponent(id)}/cancel`, { method: "POST" });
                if (token === scope)
                    notice = "已要求停止生成，正在確認狀態。";
            }
            catch (error) {
                if (token === scope)
                    notice = `無法停止：${error.message}`;
            }
            finally {
                if (token === scope) {
                    saving = false;
                    render();
                    if (job)
                        void poll();
                }
            }
        }
        async function load(resume = true) {
            if (!video || readOnly || draft || saving)
                return;
            const token = scope;
            const requestId = ++loadSequence;
            loading = true;
            render();
            try {
                const result = await request(endpoint());
                if (token !== scope || requestId !== loadSequence || draft)
                    return;
                data = result;
                render();
                if (resume && !job) {
                    const jobs = await request("/api/jobs");
                    if (token !== scope || requestId !== loadSequence)
                        return;
                    job = (jobs.jobs || []).find((item) => item.video_id === video.id && item.kind === "chapters" && ["queued", "running"].includes(item.status)) || null;
                    if (job) {
                        clearTimeout(timer);
                        void poll();
                    }
                }
            }
            catch (error) {
                if (token === scope && requestId === loadSequence)
                    notice = `無法載入小節：${error.message}`;
            }
            finally {
                if (token === scope && requestId === loadSequence) {
                    loading = false;
                    render();
                }
            }
        }
        function clear() {
            scope += 1;
            loadSequence += 1;
            pollSequence += 1;
            clearTimeout(timer);
            video = data = draft = job = null;
            timer = undefined;
            loading = saving = confirming = false;
            notice = "";
            render();
        }
        function setVideo(value) {
            if (video?.id === value?.id && value) {
                video = value;
                return;
            }
            clear();
            video = value;
            render();
        }
        function show(value) {
            clear();
            if (value?.enabled === true) {
                data = value;
                video = { id: value.video_id || "shared" };
                render();
            }
        }
        ["timeupdate", "seeking", "seeked", "loadedmetadata"].forEach((event) => player.addEventListener(event, updateCurrent));
        render();
        return { setVideo, load, show, clear, hasDraft: () => Boolean(draft), updateCurrent };
    }
    window.VidoraChapters = { create, time, parseTime };
})();
