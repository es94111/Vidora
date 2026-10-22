# Vidora

Vidora is a private, transcript-first video learning workspace. The v1 release indexes spoken and imported captions so learners can review bilingual subtitles, search a transcript, and ask questions with links back to the original video time. Keyframe extraction, vision analysis, and visual retrieval are reserved for v2.

## What is included

- Upload and play a video with byte-range seeking. Media stays on local disk by default, or can be stored in S3.
- Organize videos into named folders, search the library, archive or restore folders, mark favorites, and resume from the last saved playback position.
- Import a video by pasting a public video page URL supported by yt-dlp; Vidora downloads it into the video library in a persistent background job.
- Replace a source URL import by fetching it again, download the original video, or download a ZIP bundle with summaries and transcript exports.
- Import SRT, WebVTT, JSON, or plain-text transcripts. JSON can contain bilingual segments with their original millisecond timecodes.
- Run local FFmpeg silence detection before sending speech-only audio clips to an OpenAI-compatible transcription API. Original clip offsets are restored on the transcript.
- Choose a transcription language, correct original or translated text inline, and regenerate summaries after transcript changes. The web page no longer shows a transcript panel beside the player: the cue-by-cue editor lives in its own **字幕編輯** dialog, opened from the **更多動作** menu, so the reading column keeps the whole width for summaries and Ask AI.
- Correct subtitles in batches: search and replace across the original text, the translation or both, as literal text (the default) or a regular expression, with a case-sensitivity switch and a replacement limit, plus a **移除字面 \N** switch for the literal two-character sequence some subtitle files leave behind instead of a line break. **批次校正** previews the result before anything is written, then saves it as one new revision; **版本** lists the kept revisions so an earlier subtitle set can be read back and compared. Cue ids stay stable, and a save based on a stale revision answers `409` so two tabs cannot overwrite each other. Each cue's inline editor can also merge it with the previous or next cue, delete it, or adjust its timing; those edits use the same batch endpoint, keep the surviving cue's id, and produce one revision.
- Keep transcription corrections separate from translation terms. **轉錄校正詞庫** holds up to 200 literal `wrong → right` rules (120 characters per field) that are applied to the recognised original text after transcription and before translation. Matching is literal (never a regular expression), case-sensitive for ASCII, and requires an ASCII word boundary, so `cat` neither matches `concatenate` nor `cat_1`; Han characters are not word characters, so a Chinese rule still matches inside a sentence. At one position the longest rule wins, replacements never chain (`A → B` and `B → C` leave `B`), and the whole pass is a single scan of the original text. A new job snapshots the rules and the revision it started from, so retrying reproduces the same output after the rules change; a pass that does not match anything creates no revision, and the uncorrected original is kept as a subtitle revision. Editing is done in one dialog with unsaved-change protection, and a save based on a stale revision (`409`) keeps the local draft while the remote revision stays readable.
- When an AI API key is configured, video uploads and URL imports start background transcription, translation, and summary generation. Jobs continue after the page closes, survive a server restart by resuming from the last finished stage, can be cancelled or retried, and keep progress, logs, and errors in SQLite.
- Translate captions to Taiwan Traditional Chinese in context batches, using a per-video glossary to keep technical terms consistent. Keep transcription and subtitle segmentation separate: preserve provider-supplied word timings, let translated cues be edited, merged, or split for target-language readability, and retain source-cue/word-range mappings. If word timings are unavailable, use the original cue time range rather than inventing word-level alignment. Preview the mapped translation timing in the player, and import/export JSON v2 to preserve independent translation cues and their source mappings.
- Translate video titles automatically. When a title is entered, imported from a URL, or renamed, the configured AI service renders it as a natural Taiwan Traditional Chinese title and stores it in `translated_title` beside the untouched original. The player header and breadcrumb show the translation first and the original underneath, and library search matches either title. Without an AI key, on a failed call, or when the client supplies an explicit translation, the original title is still saved and no out-of-date translation is shown.
- Play original, translated, or bilingual captions, and style them with the full ASS parameter set: font family/size/bold/italic/underline/strikeout, the four colours with `&HAABBGGRR` transparency, the outline/shadow group (border style, outline width, shadow depth), the nine-grid alignment with left/right/vertical margins, scale/spacing/rotation, and the advanced style name, encoding and `{\\fs}` switch. All 25 fields come from one schema the server owns and sends to the page, so the controls the interface draws have exactly the bounds the server enforces, and a value shown in the preview is the value the ASS file receives; the six parameter groups from the plan are each covered, and a video that only stored a top/middle/bottom position is migrated once to the matching nine-grid value, so its placement is not reset. Turning `{\\fs}` on keeps an author's inline size overrides live in the export, while the default escapes the braces so stray text cannot change the look — and the stored cue text is never modified either way. Export ASS, VTT, SRT, or JSON, and create a video copy with captions embedded. The toolbar format button only changes the on-screen presentation — it never downloads a file and never touches the playhead, the paused state or the volume — and the download format is chosen separately in the export menu. The presentation says what it is: WebVTT styling, or an approximate ASS outline that keeps the full ASS file for the download; font family, size, weight, colours, outline, shadow, nine-grid placement (which also moves the preview text column), left/right margins and scale/spacing/rotation are the same stored values the export uses, while the vertical margin and the ASS-only columns are exact in the output file. **重設為預設樣式** puts every style field back to the schema default without touching the caption text. The outline/shadow group is one stored style, so playback and the ASS export (and a video copy written from it) all use the same values, and the exported ASS style line carries the chosen `BorderStyle`, `Outline` and `Shadow`. Player and output language default to the current active layout's canonical language mode (or bilingual without a current layout); an explicit language overrides it. The player's **無** only hides its overlay, and player-only language overrides do not change output defaults. Background exports/embedded copies pin their language and requested layout snapshot for retries. Caption bundles always contain original/translated/bilingual WebVTT and bilingual SRT/ASS, even with a single-language active layout. The embedded copy supports: SRT for MP4, M4V and MOV, and SRT, WebVTT or ASS for MKV, with the chosen language and format written into the subtitle track metadata. Exported and burned-in ASS captions reuse the size, colours, position, background box, outline and shadow chosen in the caption settings instead of one fixed style.
- Retrieve transcript passages for questions and show timestamped sources. Each video keeps its own saved conversation, so reopening a video restores its questions and answers, clearing the conversation deletes it on the server, and another account never sees it. Every question records the moment, the summary revision and the frame choice it was asked with, so the answer can be traced back to its context. Capturing a frame fixes that moment: the preview, the time badge and the next question all refer to the same snapshot, and playback can keep running without moving the context. The badge becomes a control that jumps back to the captured moment, removing the picture returns to the live playhead and sends no image, and switching videos drops the old snapshot. A fresh original summary is offered to the model together with the subtitle revision it came from; a summary that was generated from older subtitles is refused and the answer says so, and the retrieved cues are joined by the cues around the captured moment, all inside one context budget. While an answer is being generated the viewer can stop it (the stop button, or `Esc` in the question box): the server marks that generation cancelled, writes nothing back, and a cancelled identifier can never be revived, so a stopped or cleared answer does not reappear. A question belongs to the video it was asked on: if the viewer switches videos or clears the conversation while an answer is still being generated, the late answer is dropped instead of appearing in the other video or being sent as context with the next question. When AI is configured, Ask AI can also include the captured video frame and optional Google Custom Search results.
- Generate two introductions and four summaries (original and Traditional Chinese), and read or copy any of nine summary/transcript views. Each generated product records the subtitle revision it came from, so every editing path (inline cue save, batch correction, re-import, re-translation, source switch) keeps the last readable version and marks it as needing a refresh instead of silently deleting it; the reading window lists the kept copies so an older version can be read back for comparison. The model-written products are rendered as a controlled Markdown view — headings, paragraphs, lists, quotes, code blocks and links — built as DOM nodes, never as markup, so HTML in the text stays visible text and only an absolute http(s) address becomes a link; the transcript views keep their own line breaks and never turn a cue into a list item. **複製內容** copies the stored text rather than the rendered layout, so what is copied can still be pasted back as Markdown, and long content scrolls inside the reading area only.
- Download the reading material as a text ZIP, the captions as a captions ZIP (WebVTT, SRT, ASS and JSON), or both together; every bundle starts with a README that names the subtitle revision and any product that needs a refresh. **建立內嵌字幕副本** and **背景輸出字幕影片** both open one chooser that asks for the output language (original, Traditional Chinese, or bilingual) and format (SRT, WebVTT, or ASS) before anything is queued. It names the supported containers, only offers a format the current container can hold — an MP4, M4V or MOV is limited to SRT, an MKV takes all three — and states the downgrade before the job starts instead of silently changing it; a container that cannot carry subtitles at all cannot be submitted, and a caption mode of **無** no longer decides the output language on its own. A caption video can also be rendered as a tracked background job (**背景輸出字幕影片**): the job centre shows its progress and offers the finished file for download, and the video's own media is left untouched. **建立內嵌字幕副本** queues the same kind of job, producing a separate video with the chosen subtitles so the original is never rewritten; the job centre offers to open the copy, and a failed job removes the half-built copy instead of leaving an empty video behind. Format and container are checked before queueing, so an MP4 never accepts a WebVTT or ASS track it cannot hold, and a downgrade is stated before the job starts. Long recordings are summarised part by part and then merged, so every minute of the transcript contributes: nothing is cut off, and the job reports which part is being summarised.
- Use playback and navigation keyboard shortcuts — including the accelerating seek (repeated `←`／`→` moves 5, 10, 20 and then 40 seconds), `↑`／`↓` for previous questions and `Esc` to stop generation — with the explanation built into the app; a dialog owns the keyboard, so nothing behind it plays, seeks or switches videos, and closing a dialog returns focus to the control that opened it. Every dialog is opened and closed through one helper, which is what keeps that behaviour consistent.  save videos, transcripts, folders, settings, summaries, favorites, and playback progress in SQLite.
- Rename videos and folders, give a video its own tags, filter the library by tag, and search a video by its own title, its translated title, or file name. The library remembers the last video, folder and archive tab in the browser, so a page reload returns to where you were; a `#video=<id>` link takes priority over that memory.
- Choose the spoken language per video: automatic detection, one fixed language, or up to four candidates. Thirty-two languages are listed with their region variants, and a region variant sends the shared provider code. Candidate mode still lets the provider detect the language and then reports the detected language next to the selection, flagging a result that falls outside the candidates instead of pretending the restriction was honoured. The same picker and the same `{mode, ids}` payload are used before importing (the add-video dialog), when uploading a file, when re-transcribing, and when re-running the whole pipeline, so the choice never has to be made twice; an import records the selection on the video, and a one-off job pins it without changing the video's own setting.
- Manage an account-wide glossary of term translations with a revision check, so two tabs cannot silently overwrite each other. The account glossary and each video's own terms are merged for translation, with the video's wording winning.
- Queue every long operation through the same background job service: transcription, translation, summary generation and caption rendering each create a job that continues after the page closes, resumes from the last finished stage, and can be cancelled or retried from **處理工作**. The viewer no longer waits on a long synchronous request, and a second click cannot queue the same work twice.
- Optionally require Google sign-in and restrict access to an administrator-maintained email allowlist. Normal user APIs remain owner-scoped; explicitly configured administrators have separate, permission-guarded operational APIs.
- Open **管理後台** (`/admin`) for role-scoped operations: users, AI providers and encrypted keys, request/error history, alerting, backups, cost estimates and budgets, quality analytics, administrator audit, cross-user jobs, health checks, CSV exports, retention, and a 30-day overview. Roles come only from deployment environment variables.
- Keep previous subtitle revisions and reading-asset versions, so replacing a source, re-transcribing, translating, or editing captions does not destroy the earlier result.

## Run locally

Requirements: Python 3.10 or newer. FFmpeg and ffprobe are needed for automatic transcription; FFmpeg is also used to merge separate video and audio streams during URL imports. AWS credentials and `boto3` are needed only when S3 storage is configured. URL video import uses `yt-dlp`, installed with `requirements.txt`. YouTube imports also require Deno 2.3 or newer on your `PATH`; install it using the [official instructions](https://docs.deno.com/runtime/getting_started/installation/). The Docker image includes Deno and FFmpeg.

```sh
python -m venv .venv
source .venv/bin/activate
pip install -r requirements.txt
cp .env.example .env
python run.py
```

Open <http://127.0.0.1:8000>. The app binds to localhost by default and stores its SQLite database and media under `./data`.

## Tests

The test runner uses the standard library; install `requirements.txt` first for the saved-key encryption tests. Tests need no network access; they create a throwaway database per test and stub the AI, storage, and download providers. The frontend tests additionally need Node on the `PATH` and skip themselves if it is missing. The optional administrator smoke test runs in an installed Chromium browser and skips itself when none can start; set `VIDORA_TEST_BROWSER` to a browser binary to choose one explicitly. SQLite must be built with the JSON functions (the official Python images provide them), which the tag filter uses.

```sh
python3 -m unittest discover -s tests -t .
```

| Module | Covers |
| --- | --- |
| `tests/test_media_switch.py` | Replacing a source keeps or discards stored objects correctly |
| `tests/test_migrations.py` | Fresh databases and upgrades from a v0 database |
| `tests/test_subtitle_versions.py` | Subtitle and reading-asset revision snapshots |
| `tests/test_owner_isolation.py` | Owner scoping across videos, folders, subtitles, assets and jobs |
| `tests/test_jobs.py` | Leases, heartbeats, reclaim, cancel, retry and job logs |
| `tests/test_job_routes.py` | The job HTTP endpoints and stage-by-stage resumption |
| `tests/test_downloader.py` | Import address policy, redirect validation and size limits |
| `tests/test_library.py` | Tags, search, paging, folder summaries and folder deletion |
| `tests/test_lexicon.py` | The account glossary, revision conflicts and job snapshots |
| `tests/test_corrections.py` | The transcription correction rule engine (case, word boundaries, longest rule, no chaining) |
| `tests/test_correction_lexicon.py` | The correction rule book, its API, and applying rules during a job |
| `tests/test_frontend_contract.py` | Page, script and server route wiring |
| `tests/test_frontend_runtime.py` | Runs `tests/frontend/harness.mjs` (needs Node) against a DOM stub |
| `tests/test_languages.py` | The language catalogue, selection rules and detection reporting |
| `tests/test_speech.py` | Speech clip discovery, transcription and per-clip progress callbacks |
| `tests/test_embed_captions.py` | Embedded caption copies, format and language selection |
| `tests/test_summaries.py` | Transcript lines, part splitting and chunked summary generation |
| `tests/test_captions.py` | ASS styling from the caption settings, VTT/SRT output |
| `tests/test_subtitle_editing.py` | Batch operations, revisions, conflicts and the editing API |
| `tests/test_reading_exports.py` | Reading product provenance and the split downloads |
| `tests/test_chat.py` | Saved conversations, generation records, cancellation, vision capability, question persistence and the Ask AI context (snapshot time, summary revision, nearby cues) |
| `tests/test_sessions.py` | Session revocation, log-out scopes, media cleanup and private headers |
| `tests/test_admin.py` | Administrator permissions, admission, encrypted keys, managed services, exports, retention and cross-user job controls |
| `tests/test_admin_usage.py` | Concurrent monthly quotas, UTC rollover, token capture, telemetry failures and HTTP/job attribution |
| `tests/test_admin_frontend.py` | Administrator navigation, permission gates, safe rendering, forms, pagination and stale-request protection |
| `tests/test_admin_roles.py` | Environment-managed roles, per-request revalidation, capability gates and staff protection |
| `tests/test_admin_alerts.py` | Persistent alert aggregation, acknowledgement, delivery leases and signed webhook payloads |
| `tests/test_admin_backups.py` | Snapshot consistency guards, archive validation and retention, download streaming and offline restore |
| `tests/test_admin_costs.py` | Price snapshots, per-request estimates, durable monthly aggregates, budgets and redaction |
| `tests/test_admin_quality.py` | UTC date bounds, request-weighted success rates, sampling and latency percentiles |
| `tests/test_admin_operations.py` | HTTP integration for the new routes, roles/redaction, guards, backup streaming and server lifecycle |
| `tests/test_exports.py` | Media assets, export jobs, rendering and owner-scoped downloads |
| `tests/test_review_fixes.py` | Reading-product consistency, cue revisions, generation scoping, download headers |
| `tests/test_subtitle_layout.py` | Unicode-safe, language-aware subtitle line breaking and reading warnings |
| `tests/test_subtitle_layout_api.py` | Subtitle layout preview, apply, restore and conflict contracts |
| `tests/test_subtitle_layout_store.py` | Layout revisions, deduplication, active history and owner isolation |

## Security automation

The repository runs these checks automatically:

| Workflow | Trigger | Checks |
| --- | --- | --- |
| `.github/workflows/ci.yml` | Pull requests and pushes to `main` | Installs `requirements.txt` and runs the full test suite on Python 3.12, with Node 24 for the frontend harness. |
| `.github/workflows/security.yml` | Pull requests, pushes to `main`, and a weekly schedule | `pip-audit` for runtime dependencies, Gitleaks over the full Git history, Semgrep Python rules, and zizmor for the workflow files. |
| `.github/workflows/container-security.yml` | `Dockerfile` or `requirements.txt` changes, pushes to `main`, and a weekly schedule | Builds the image and scans its OS and Python packages with Trivy. |

Each scan writes a report to the workflow run summary and uploads it as an artifact for 30 days. Jobs fail on findings that meet their configured thresholds (HIGH/CRITICAL for Trivy, ERROR for Semgrep), so a required check blocks a vulnerable change.

Dependabot is configured in `.github/dependabot.yml` with grouped weekly updates for pip packages, GitHub Actions, and the Docker base image. Dependabot alerts and automated security fixes are enabled on the repository, so security updates are proposed as soon as an advisory is published; merge them after the CI and security checks pass.

GitHub-native code scanning, dependency review, and secret scanning require GitHub Code Security on private repositories. The workflows above use tools that run without that license. Enable Code Security as well if you want findings in the Security tab, SARIF uploads, and push protection. Gitleaks Action is free for personal accounts; organizations need a free `GITLEAKS_LICENSE` secret.

For effective gates, require the CI and security jobs on `main` in **Settings → Branches** and keep the default branch protected.

Run the same checks locally:

```sh
python3 -m pip install -r requirements-dev.txt
pip-audit -r requirements.txt --strict
semgrep scan --config p/python --severity ERROR
gitleaks detect --source . --config .gitleaks.toml
docker build -t vidora:scan .
docker run --rm aquasec/trivy:0.76.1 image --severity HIGH,CRITICAL --ignore-unfixed vidora:scan
```

## Run with Docker

Build and start Vidora with a named volume so the database and locally stored videos remain available when the container is replaced:

```sh
docker build -t vidora:latest .
docker run --name vidora --env-file .env -p 8000:8000 -v vidora-data:/data vidora:latest
```

Open <http://127.0.0.1:8000>. Add `-e OPENAI_API_KEY=...` to enable AI features. FFmpeg is included in the image for automatic transcription, duration checks, caption embedding, and merging separate video and audio streams during URL imports. Google sign-in is optional; keep the service on a trusted network when it is disabled.

### Publish to Docker Hub with GitHub Actions

Create a Docker Hub repository named `vidora`, then add these repository secrets in **Settings → Secrets and variables → Actions**:

- `DOCKERHUB_USERNAME`: your Docker Hub username
- `DOCKERHUB_TOKEN`: a Docker Hub access token with read and write permissions

The workflow in `.github/workflows/docker-publish.yml` builds and publishes `YOUR_DOCKERHUB_USERNAME/vidora:latest` when code is pushed to `main`. Pushing a Git tag such as `v1.0.0` also publishes an image with that tag. Each run publishes a multi-architecture image manifest covering `linux/amd64` and `linux/arm64`, so the same tag works on Intel/AMD hosts and on ARM64 hosts such as Apple Silicon and ARM servers. Docker Hub credentials are stored as GitHub Actions secrets and should not be committed to the repository.

To build the same multi-architecture image locally, create a builder that supports both platforms and push the result straight to a registry:

```sh
docker buildx create --use --name vidora-builder
docker buildx build --platform linux/amd64,linux/arm64 -t YOUR_DOCKERHUB_USERNAME/vidora:latest --push .
```

Keep using `docker build -t vidora:latest .` for a single-architecture image matching the machine you build on.

AI features need an API key in the environment or `.env`. Chat features — translation, generated summaries and Ask AI — use the chat provider (`VIDORA_CHAT_API_KEY`, `VIDORA_CHAT_BASE_URL`, `VIDORA_CHAT_MODEL`); automatic transcription uses the speech-to-text provider (`VIDORA_TRANSCRIPTION_API_KEY`, `VIDORA_TRANSCRIPTION_BASE_URL`, `VIDORA_TRANSCRIPTION_MODEL`). Both are OpenAI-compatible endpoints that fall back to `OPENAI_API_KEY` and `OPENAI_BASE_URL`, and transcription keeps reusing the chat settings until you give it a key or base URL of its own, so a single key still configures both while a second provider can take the audio. The API format is detected from the address, and `VIDORA_CHAT_PROTOCOL` / `VIDORA_TRANSCRIPTION_PROTOCOL` (`auto`, `openai`, `gemini` or `openai_compatible`) force one, for example for a proxy whose host does not reveal it; each AI service in the admin page has the same “API 格式” choice. Admin-saved service endpoints require HTTPS except for explicit local endpoints (`localhost`, `127.x.x.x`, `::1`, `*.localhost`, and `host.docker.internal`); query strings, fragments and credentials remain disallowed. When Vidora runs in Docker, loopback service URLs (`localhost`, `127.x.x.x`, `::1`, `*.localhost`) are automatically sent to `host.docker.internal`, so a provider configured for the host keeps working inside the container (the deployment scripts configure that host-gateway mapping). A Google Gemini address (`https://generativelanguage.googleapis.com/v1beta`) is handled too: chat is sent to its OpenAI-compatible layer under `/openai`, and speech-to-text uses the native transcription API, where one interaction receives each speech clip inline as base64 and answers with word-level timestamps. A proxy for Gemini does not need the Files API either: `auto` also treats a Gemini model name as the native format, and when `/audio/transcriptions` answers `404` the clip is retried once at the gateway's `/v1beta/interactions` (the address is remembered, so later clips skip the missing endpoint). A proxy configured with an OpenAI-style address such as `http://127.0.0.1:8317/v1` therefore works without a second speech service. If neither endpoint exists, the error says `/audio/transcriptions` is missing and suggests choosing the Gemini API format. An unset model follows the provider (`gpt-4o-mini` and `whisper-1` for OpenAI, a Gemini chat model and `gemini-3.5-transcribe` for Gemini). Transcription requires FFmpeg and sends only detected speech clips; translation, summaries and generated answers send transcript text to the chat provider. Ask AI sends a still image only when the user leaves “附上目前畫面” enabled and asks a question. Set `VIDORA_VISION_MODEL=none` when the configured model cannot see images: the checkbox is disabled, the request says so before sending, and the frame is dropped instead of being sent to a provider that would ignore it. The saved question records whether a frame was actually used. Google Search context is optional and requires a Custom Search API key and search engine ID. The container needs working DNS and outbound HTTPS to the provider host; when a lookup fails (`Temporary failure in name resolution`) or the connection is refused before anything is sent, the request is retried twice after 2 s and 5 s, and a persistent failure names the host that could not be resolved. A provider that answers `429` (rate limit or quota) or `503` (unavailable) is retried too, after 5 s, 15 s, 30 s and 60 s (a `Retry-After` header or Gemini's `retryDelay` replaces the planned wait, capped at 60 s), because those responses mean the request was not processed; a persistent rate limit says it was retried and suggests lowering the number of jobs running at once. If it keeps failing, set the resolver explicitly (`dns:` in Compose or `--dns` with `docker run`).

Google Search is optional. To enable it, configure both `GOOGLE_SEARCH_API_KEY` and `GOOGLE_SEARCH_ENGINE_ID` in the deployment environment (or `.env`) and restart Vidora; `/api/config` then reports `google_search_available=true`. The Ask AI checkbox stays disabled and explains these exact settings while either value is missing. Verify with a real public query before treating search as operational.

Signing out revokes the session on the server straight away: the cookie stops working even if it was copied, and **登出所有裝置** invalidates every session of the account that was issued before that moment. Records are pruned once the session would have expired anyway, and only a SHA-256 fingerprint of the cookie is stored, never the token itself. Media responses are marked `Cache-Control: private` so a shared cache cannot keep another account's video.

To require restricted Google sign-in, configure `VIDORA_GOOGLE_CLIENT_ID`, `VIDORA_GOOGLE_CLIENT_SECRET`, `VIDORA_GOOGLE_REDIRECT_URI`, `VIDORA_SESSION_SECRET` (at least 32 characters), and at least one address in `VIDORA_AUTH_ALLOWED_EMAILS` or `VIDORA_ADMIN_EMAILS` (comma-separated addresses). Generate a session secret with `python3 -c 'import secrets; print(secrets.token_urlsafe(48))'`. Register the redirect URI in the Google OAuth client. For a public deployment, use an HTTPS redirect URI and set `VIDORA_PUBLIC_ORIGIN` to the service origin if a reverse proxy's forwarded host or protocol differs. Startup rejects incomplete OAuth configuration. When OAuth settings are empty, Vidora remains unauthenticated for local use. Local `run.py` loads `.env` without replacing values already set in the process environment; Docker reads the same file through `--env-file`. With OAuth enabled, opening `/` without a valid session redirects to `/login`; after sign-in the sidebar shows the account's display name (configured in the administration page) and email address.

Uploads and URL imports are limited to 2 GB and 3 hours by default. Adjust `VIDORA_MAX_UPLOAD_BYTES` and `VIDORA_MAX_DURATION_SECONDS` only when the deployment has enough storage and processing capacity. Duration validation requires `ffprobe`.

A URL import is only accepted when the address, every redirect hop and the connected peer resolve to a globally routable address, so loopback, private, link-local and metadata addresses cannot be reached through Vidora. A download is refused before it starts when the reported duration or file size is over the limit, and it is aborted while downloading when the transferred size exceeds it. The downloader is handed the validated final address of a redirect chain. Vidora cannot pin the socket that `yt-dlp` opens for a site it extracts by itself, so keep imports limited to sources you trust.

Long work runs in a bounded background worker pool (`VIDORA_JOB_CONCURRENCY`, default 2). A worker claims a job with an execution lease (`VIDORA_JOB_LEASE_SECONDS`, default 120), heartbeats it while running, and saves a checkpoint after every finished stage. When the process stops or a lease expires, the job returns to the queue and continues from the last checkpoint instead of starting over. Use `POST /api/jobs/{id}/cancel` to stop a job: a queued job stops at once, and a running job stops at the next stage boundary and never writes back the remaining stages. `POST /api/jobs/{id}/retry` queues a new attempt that reuses the original inputs and the finished stages. `GET /api/jobs/{id}/logs` returns the diagnostic log with credentials, cookies and signed URLs removed. When a job fails, the log also holds a separate `錯誤詳細資料` event with the exception type, the provider's raw reply when there is one (for example the mismatched subtitles from a translation service) and the end of the traceback, so the full cause is in the downloaded report even though the job row only shows a short message. When the translation service returns fewer subtitles than were sent, Vidora asks again for just the missing ones (and the last one returned, which may have been cut off) up to 2 more times before the job fails with that report.

To store videos in S3, set `VIDORA_S3_BUCKET` and `AWS_REGION`. Credentials are loaded through the standard AWS SDK credential chain. Keep the bucket private and configure its lifecycle and access policy for your deployment.

Useful settings:

| Variable | Default | Purpose |
| --- | --- | --- |
| `VIDORA_HOST` | `127.0.0.1` | HTTP bind address |
| `VIDORA_PORT` | `8000` | HTTP port |
| `VIDORA_DATA_DIR` | `./data` | SQLite and local media directory |
| `VIDORA_MAX_UPLOAD_BYTES` | `2147483648` | Maximum upload size (2 GB) |
| `VIDORA_MAX_DURATION_SECONDS` | `10800` | Maximum video duration (3 hours) |
| `VIDORA_JOB_CONCURRENCY` | `2` | Number of background job workers |
| `VIDORA_JOB_LEASE_SECONDS` | `120` | Execution lease and reclaim window |
| `VIDORA_MIGRATION_OWNER` | `local` | Owner given to data created before owner isolation |
| `VIDORA_BUILD_COMMIT` | empty | Commit reported by `/api/config` and the page footer; the Docker image sets it from `BUILD_COMMIT` |
| `VIDORA_VISION_MODEL` | the chat model | Set to `none` for a text-only model so frames are refused up front |
| `VIDORA_CHAT_API_KEY` | `OPENAI_API_KEY` | Chat provider key for translation, summaries and Ask AI |
| `VIDORA_CHAT_BASE_URL` | `OPENAI_BASE_URL` | Chat provider base URL |
| `VIDORA_CHAT_PROTOCOL` | `auto` | Chat API format: `auto` (detect from the address), `openai`, `gemini` or `openai_compatible` |
| `VIDORA_CHAT_MODEL` | provider default | Chat model (`gpt-4o-mini`, or a Gemini model for a Gemini address) |
| `VIDORA_TRANSCRIPTION_API_KEY` | the chat key | Speech-to-text key; set it with a base URL to use a second provider |
| `VIDORA_TRANSCRIPTION_BASE_URL` | the chat base URL | Speech-to-text base URL |
| `VIDORA_TRANSCRIPTION_PROTOCOL` | the chat protocol, else `auto` | Speech-to-text API format; same values as `VIDORA_CHAT_PROTOCOL`, and `auto` retries a missing `/audio/transcriptions` on Gemini's `/v1beta/interactions` |
| `VIDORA_TRANSCRIPTION_MODEL` | provider default | Speech-to-text model (`whisper-1`, or `gemini-3.5-transcribe` for Gemini); a Gemini name also selects the native API behind a proxy |
| `GOOGLE_SEARCH_API_KEY` | empty | Google Custom Search API key; enables web context when paired with an engine ID |
| `GOOGLE_SEARCH_ENGINE_ID` | empty | Google Programmable Search Engine ID required with the API key |

The account glossary is edited from **翻譯術語** in the sidebar, and the transcription correction rules from **轉錄校正詞庫**. Each save sends the revision it was based on; if another tab saved first, the request answers `409` with the current rule book, the editor keeps the local draft, and it can reload the remote version on request. An empty save clears the rule book, and the revision keeps counting up so an old tab can never win.
| `VIDORA_S3_BUCKET` | empty | Set to enable S3 media storage |
| `VIDORA_GOOGLE_CLIENT_ID` | empty | Set with the other OAuth values to require Google sign-in |
| `VIDORA_AUTH_ALLOWED_EMAILS` | empty | Comma-separated sign-in allowlist |
| `GOOGLE_SEARCH_API_KEY` | empty | Enables optional Google Search context |

With all OAuth fields, the session secret, and both email allowlists empty, Vidora has no user authentication. Partially configured authentication fails startup instead of falling back to local mode. Keep unauthenticated deployments on a trusted local network or behind an authenticated reverse proxy before sharing them.

Background processing appears below the video details. If a job fails, the error remains visible and the action menu can process the video again. A job interrupted by a server restart is picked back up and continues from its last finished stage. Without an AI key, URL imports still download in the background; processing can be started later after a key is configured.

Deleting a video removes every stored object it owns, including sources that were replaced earlier, so local disk and S3 do not collect orphans.

`POST /api/videos/{id}/jobs` queues one background job (`kind` is `pipeline`, `transcribe`, `translate`, `translate_preview`, `summarize`, `refetch`, `export` or `embed`) and answers `202` with the job record, including the input revision the job works from. Submitting a second job while one is active answers `409` together with the running job. Every job response keeps the existing fields. With authentication enabled, videos, folders, jobs and job logs are only visible to their owner, and data created before owner isolation belongs to `VIDORA_MIGRATION_OWNER`. A `transcribe` or `pipeline` job snapshots the language selection (`language_selection`, see below) and the account's correction rules, so a retry reproduces the original request instead of picking up settings that changed afterwards. `export` and `embed` take `subtitle_format` and `language` (or put them in the body) and share the same validation, so an unsupported container/format pair is refused before anything is queued. An `embed` job renders a caption video copy as a new video and records its id in the job's `checkpoint.embed_video`; a failed `embed` job removes the half-built copy instead of leaving an empty video behind.

`translate_preview` creates an owner-scoped candidate from the current subtitle revision without writing to the live transcript. Its job checkpoint exposes the candidate ID when the review is ready. `GET /api/videos/{id}/translation-previews/{preview_id}` returns original, current and candidate text for comparison; `POST /api/videos/{id}/translation-previews/{preview_id}/apply` applies only if the source subtitle revision is unchanged, archives the previous subtitles, and returns `409` if another edit won the race. Unapplied previews expire after one day.

`POST /api/videos/{id}/ask` accepts `snapshot_time_ms` (the moment the picture was captured) and falls back to `current_time_ms` when no snapshot was taken; the generation record keeps the moment, the summary revision it actually used and whether a frame was sent.

Language is chosen with one payload everywhere — import, upload, re-transcription and full re-processing:

```json
{ "language_selection": { "mode": "candidates", "ids": ["ja", "ko"] } }
```

`mode` is `auto`, `fixed` (exactly one id) or `candidates` (two to four ids). The older `language` string is still accepted and means "force this one language"; a region id such as `es-MX` sends the shared provider code. Uploads pass the same object as a JSON string in the `language_selection` query parameter. `GET /api/languages` lists the catalogue, the modes and the candidate limit.

`GET /api/lexicon` and `PUT /api/lexicon` manage the translation terms. `GET /api/correction-lexicon` and `PUT /api/correction-lexicon` manage the transcription correction rules with the same revision check: the payload is `{ "entries": [{ "source": "...", "target": "..." }], "revision": <current> }`, and a save based on a stale revision answers `409` with the current rule book under `correction_lexicon` while the caller keeps its draft. The response reports `limit` (200) and `max_field_length` (120).

`GET /api/config` reports the running `version` and `build_commit` next to the capability flags (`ai_available`, `transcription_available`, `vision_available`, `google_search_available`) and the upload limits, so the page footer, the service information and a release tag can be compared without guessing. The Docker image records the commit that built it (`BUILD_COMMIT`, exported as `VIDORA_BUILD_COMMIT`), and an empty value simply means no commit was recorded.

Before an upgrade the database is copied to `VIDORA_DATA_DIR/backups/vidora-v<version>-<timestamp>.sqlite3`, so a schema change can be rolled back by restoring that file.

## 管理員後台

完成 Google OAuth 設定後，以 `VIDORA_ADMIN_EMAILS`、`VIDORA_OPERATOR_EMAILS`、`VIDORA_VIEWER_EMAILS` 指派管理員、操作員與檢視者 Google 帳號，登入後從側欄 **管理後台** 或 `/admin` 進入。一般使用者、未登入者與本機免登入模式都不能存取 `/api/admin/*`。角色只讀取部署環境，且每次請求重新驗證；後台不能授予或變更角色，要求變更角色的請求會直接拒絕。同一帳號同時列於多個名單時依管理員 → 操作員 → 檢視者順序取最高權限；角色名單中的帳號不必重複列於 `VIDORA_AUTH_ALLOWED_EMAILS`。修改環境名單後重新啟動服務。啟用 Google 登入後，未登入造訪 `/` 會自動導向 `/login` 登入頁；登入成功後側欄會顯示後台設定的顯示名稱與 Google 電子郵件。

### 功能與權限

- **角色範圍**：管理員擁有全部功能；操作員可讀取報表、管理一般使用者與背景工作、處理服務錯誤、確認告警，但不能讀取或修改金鑰、服務設定、備份、價格、預算、設定與 CSV 匯出。檢視者只能讀取報表，且使用者、操作者、訊息與告警內容會遮罩。環境指定的工作人員帳號不可從後台停用，操作員也不能修改其他工作人員。
- **總覽**：最近 30 個 UTC 日的請求／錯誤趨勢、成功率、已回報 token 數、使用者與執行中工作。未回報的 token 保持未知，不推算金額。
- **使用者**：新增 Google 登入白名單、顯示名稱、停用／恢復、撤銷所有裝置工作階段、每月配額。停用立即使現有登入失效，但保留影片資料；環境指定的管理員不可從後台停用。移除環境一般使用者會取消其環境授權；資料庫明確新增的使用者仍以後台設定為準。
- **AI 服務與金鑰**：管理 chat（翻譯、摘要、問答）與 transcription（語音轉錄）兩種服務，設定 HTTPS API 網址（HTTP 僅限 `localhost`、`127.x.x.x`、`::1`、`*.localhost` 與 `host.docker.internal`）、模型、綁定金鑰、啟停與每類唯一預設。不得在網址加入帳密、查詢參數或片段。Vidora 若以 Docker 執行，設定為 loopback（`localhost`、`127.x.x.x`、`::1`、`*.localhost`）的服務會自動改走 `host.docker.internal`，因此主機上的 AI 服務不需另外改網址；部署腳本會設定 Docker 主機閘道映射。服務編輯器可先綁定金鑰或輸入一次性臨時 API Key，按「讀取可用模型」向供應商 `/models` 取得模型清單並從選單選擇，仍可手動輸入模型 ID；清單會依服務類型過濾：對話服務只列出對話模型，語音轉錄服務只列出轉錄模型，已知不相容的模型（如 TTS、圖片、影片、嵌入、即時語音與審核模型）會隱藏，用途無法確認的模型則歸在「其他模型」由使用者自行判斷。臨時金鑰只隨該次讀取送出，不會儲存或寫入稽核，儲存服務仍需綁定已建立的金鑰。每個服務可選「API 格式」：自動偵測（預設，依網址判斷；模型名稱是 Gemini 時也走 Gemini 原生格式）、OpenAI、Gemini 或 OpenAI 相容，用於網址無法判斷格式的代理或閘道。轉錄服務回報 `/audio/transcriptions` 404 時，自動偵測會改試代理的 `/v1beta/interactions`，成功後同一工作不再重試缺少的端點。回應 401／403 時，錯誤訊息會提示確認金鑰與 API 格式，並附上供應商回應狀態碼；Gemini 回應 400 時也會提醒確認使用的是 Gemini API 金鑰。連線測試只讀取 `/models`，不送出推論，不保證模型支援所有功能。
- **AI 使用紀錄**：記錄使用者、服務、模型、操作、影片／工作識別碼、時間、耗時、狀態與供應商回報 token；不保存提示詞、回答或媒體內容。清單依影片 ID 分組（沒有影片的請求歸在「未指定影片」），展開影片才載入該影片的 AI 事件，事件可再逐筆展開查看完整欄位；可用影片 ID 精確篩選，或直接搜尋影片 ID。匯出仍維持每筆請求一列。
- **服務錯誤／操作稽核**：彙整 AI、背景工作及伺服器錯誤，可標記已處理；設定修改、撤銷登入、工作操作、匯出與清理都有管理員與時間紀錄。後台錯誤訊息只含分類與狀態，不保存原始請求或供應商回應。既有工作詳細日誌可能含字幕診斷內容，只限授權的使用者／管理員查看。
- **背景工作**：跨使用者查看狀態及日誌、取消等待／執行中工作、重試失敗或已取消工作。取消在安全檢查點停止，不保證能中止已送出的供應商請求；重試沿用原輸入與完成階段。列表／操作回應不提供原始 params、詞庫或 checkpoint。
- **健康狀態**：SQLite 快速完整性檢查、資料磁碟容量、FFmpeg／FFprobe、登入／加密／AI 設定與媒體儲存類型。這些是本機／設定檢查，不代表遠端 S3 或 AI 可連線。
- **告警中心**：持續保存的服務錯誤率、工作卡住、配額與預算警示，可個別確認；恢復後自動標記已解決。管理員可選擇啟用 HTTPS Webhook 推送到自建端點，不寄送電子郵件。
- **備份與還原**：預設備份關閉，啟用後每天在指定 UTC 時間建立 SQLite 與本機媒體的壓縮快照，可手動建立、驗證、下載與刪除。正式還原只能在停止服務後用離線 CLI 執行，後台不提供線上還原。
- **AI 成本與預算**：管理員可為精確的服務／模型組合設定每百萬 token 的輸入與輸出美元價格，取得依實際 token 計算的每筆估算與 UTC 月彙總；可設定全域或每位使用者的月預算警示。這是估算，不是供應商帳單。
- **服務品質**：以保留的請求紀錄呈現各服務／模型的成功失敗數、成功率與延遲 P95；超過取樣上限時只取最新紀錄並明確標示。
- **匯出與保留**：使用紀錄、錯誤、稽核可依條件匯出 UTF-8 BOM CSV，每次最多最近 10,000 筆，並防護試算表公式注入。日期篩選包含起訖 UTC 日期。使用與錯誤預設保留 90 天、稽核 365 天；可調整為 7–3650 天（稽核至少 30 天），手動清理或由服務每天清理一次（每小時檢查）。保留政策不刪除影片、既有工作日誌、每月配額計數或成本帳本，請另行規劃資料庫／媒體備份與儲存政策。

### 金鑰加密與服務切換

先安裝 `requirements.txt`，以以下指令產生 32 bytes 隨機主金鑰，設定至 `VIDORA_KEY_ENCRYPTION_KEY`，再重新啟動服務：

```sh
python -c "import secrets; print(secrets.token_urlsafe(32))"
```

後台輸入的 API 金鑰以 AES-256-GCM 加密後存入 SQLite，每筆使用獨立 nonce 與識別碼驗證；API 只回傳遮罩與不可逆指紋，不能讀回明文。編輯留白保留原金鑰，輸入新值即可輪替；被服務引用的金鑰不能刪除。環境金鑰僅顯示已設定／未設定，不能由後台讀取、編輯或刪除。不設定加密主金鑰仍可使用原有環境 AI 設定。

**主金鑰必須與資料庫分開安全保存及備份，不要提交至 Git。** 遺失或直接更換主金鑰會使既有儲存金鑰無法解密，需要重新輸入 API 金鑰；不能只還原 SQLite 就恢復服務。主金鑰不是登入工作階段密鑰，不要重用 `VIDORA_SESSION_SECRET`。

沒有自訂服務的類型沿用既有環境設定；某類新增自訂服務後，只使用該類的自訂預設。停用預設服務、停用其金鑰、取消預設或無法解密時會停止該類 AI 功能，**不會偷偷退回環境金鑰**。刪除該類全部自訂服務才會恢復環境預設；chat 與 transcription 分開設定，自訂 chat 不會暗中把金鑰送到環境 transcription 網址。新增／切換網址會向該供應商傳送所綁定的金鑰及推論資料，請只設定信任的服務，部署端應限制對外網路與私人網段存取。

### 每月配額與計數

每位使用者預設不限量，可設定非負整數；`0` 表示禁止新 AI 推論。每次 `complete` 或音訊片段轉錄在送出前以 SQLite 交易原子預扣一次，並行請求不會超額；供應商失敗仍算一次，超額拒絕與尚未設定金鑰則不計。一次影片轉錄、翻譯、分段摘要、格式補問可能產生多次請求；Gemini 先嘗試 `/audio/transcriptions`、再改用原生端點的偵測重試，屬於同一片段推論的輔助操作，不另外計次。DNS／連線拒絕前未送出資料的安全重試不額外計次；供應商以 429／503 拒絕後的自動重試也包含在同一筆片段請求內。不使用估算金額或 token 限額。

配額月份以 UTC 月份區分，自動進入新月份；清理紀錄不會重設配額。達到上限後同步 API 回應 `429`，背景工作標示失敗並可在調高配額／下個月後重試。已預扣並開始的請求不會因調低配額而中斷；伺服器中斷或紀錄寫回失敗時已預扣的次數保留，未完成的使用紀錄不代表供應商成功或失敗；不擅自替其他 worker 判定結果，紀錄到保留期限後一併清理。

### 告警與 Webhook

告警保存在 SQLite，不是只存在瀏覽器的工作階段：服務錯誤率超過門檻且有足夠樣本、工作執行過久、每月請求配額接近上限、估算 AI 支出達到預算門檻時各建立一筆；相同條件在冷卻時間內不重複建立提醒，恢復後自動標記解決。操作員與管理員可確認告警，重複確認不會產生重複稽核紀錄。Webhook 預設關閉，只在管理員設定 HTTPS 網址後推送；網址為寫入專用，讀取設定只回報是否已設定，不會回傳網址，留白提交則保留原網址。

Webhook 內容刻意最小化，只含告警識別碼、類型、嚴重度、發生時間與次數；不會包含使用者、影片、提示詞、供應商回應或金鑰。設定 `VIDORA_ALERT_WEBHOOK_SECRET` 後，每次請求附上 `X-Vidora-Timestamp`（UTC Unix 秒）與 `X-Vidora-Signature: sha256=<HMAC-SHA256(timestamp + "." + 原始 JSON bytes)>`，並帶 `Idempotency-Key`。傳送為 at-least-once，接收端必須依 Idempotency-Key 去重。Vidora 只連線解析後的公開 DNS／IP，固定實際連線位址以防 DNS 重綁，不快取、不跟隨重導、不經代理、不讀回應內容，單次逾時 5 秒，每個告警最多嘗試 5 次、每輪最多送出 10 則。Webhook 是額外通知管道；告警本身仍在後台可見。

### 備份與還原

備份預設關閉，必須由管理員在後台啟用。啟用後每天在指定 UTC 時間（`HH:MM`）建立一次快照，可保留 1–50 份、單檔上限 1 MiB–20 GiB；也可手動建立、驗證、下載與刪除。每日建立有耐久 claim，同一天重啟或重試不會重複建立；程序崩潰留下的未完成檔案會在後續檢查中標為失敗並清理。下載與刪除會序列化，避免串流中的檔案被保留政策刪除；下載期間持有快照內容。

快照包含 SQLite 一致性副本與 `VIDORA_DATA_DIR/media` 中已登記的媒體檔。**只有當 Vidora 服務持有伺服器鎖，且所有資料庫／媒體寫入都經過共用活動鎖時，快照才保證一致**；直接修改資料庫或媒體目錄、或同時執行另一個未協調的寫入者，可能得到不一致的內容。備份不含加密主金鑰、環境變數或登入工作階段密鑰，這些必須另外安全保存；只還原 SQLite 無法恢復已加密的 AI 金鑰。使用 S3 媒體時，Vidora 不會為了備份而連線 S3，媒體必須由部署端另行備份。

還原只支援離線 CLI，後台不提供線上還原。先停止所有 Vidora 程序，再執行：

```sh
python -m vidora.restore ARCHIVE --confirm RESTORE --acknowledge-separate-secrets
```

CLI 會驗證壓縮檔完整性、SHA-256、schema 版本與 SQLite `quick_check`，保留可回滾的舊資料庫目錄及 WAL／SHM。執行中的服務持有伺服器鎖時會拒絕還原。若上次還原中斷，會留下 `.restore-pending` 紀錄並拒絕自動重試，需依訊息手動完成或回滾。還原後請以相同的主金鑰與環境設定啟動，否則已儲存的金鑰無法解密。

### AI 成本估算、預算與品質

管理員可為精確的 `service_id` 與 `model` 組合設定輸入、輸出價格（美元／每百萬 token，最多 6 位小數、上限 1e9）。每次請求在預扣配額的同一交易中保存當下價格快照，完成後以實際回報 token 計算；每筆合併估算四捨五入（half-up）到微美元，月彙總以整數文字保存以避免 SQLite 溢位。**這是估算，不是供應商帳單**；未回報 token、逾時或沒有價格的請求標為未知或待定，未知不等於 0。建立時找不到價格的請求先標為未知，待對應價格（手動價格或價格目錄同步）出現後自動補算一次；已有價格快照的請求永不重算，因此調價不會改動既有金額。啟動時會把上次中斷的待定請求結算為未知，並補算上述缺價紀錄；報表的 `unpriced` 會列出仍缺單價的模型與筆數。全程未回報 token 的請求（例如以秒計價的語音轉錄）永遠維持未知，不會以 0 計算；已清理的歷史紀錄無法恢復。成本帳本與月彙總不受使用紀錄保留政策刪除，以維持冪等與月報表。

沒有手動單價時，系統會定期同步 [TokenUsageInsights pricing.csv](https://github.com/doggy8088/TokenUsageInsights/blob/main/pricing.csv)，以正規化模型名稱建立自動價格目錄。查價順序是：完全符合的 `service_id`＋`model` 手動單價優先，其次才是目錄中的同名模型；供應商 ID 把思考強度寫成後綴時（例如 `gemini-3.8-flash-high` 對應目錄的 `Gemini 3.8 Flash (High)`），會先找完全相同的鍵，找不到才回退到基礎模型（`Gemini 3.8 Flash`）。預設每 24 小時檢查一次，使用 ETag／Last-Modified 條件請求，來源未變更時不重建目錄；同步失敗會保留上一份可用目錄並在後台顯示錯誤，格式不符、單位不支援或筆數異常的檔案不會覆蓋既有資料。可用 `VIDORA_PRICING_URL` 指向其他相容 CSV，以 `VIDORA_PRICING_SYNC_HOURS` 調整間隔（0–168 小時，0 表示停用自動同步，仍可由管理員手動同步）。目錄目前採基礎級距價格，長內容分級（例如 >200k tokens）尚未套用到既有平面費率帳本。

預算可設全域或每位使用者的 UTC 月上限與警示百分比（預設 80%），只會產生 warning 等級告警，永遠不會阻擋推論；硬性限制仍只有「每月請求次數配額」。當月有未知或待定請求時，報表會標示覆蓋不完整（`coverage_incomplete`），預算判斷可能偏低。價格與預算只有管理員能修改，非管理員回應會移除原始預算設定，檢視者的 owner 電子郵件會遮罩。

服務品質報表使用保留的 `ai_usage`：UTC 日期 `start` 含、`end` 不含，預設最近 30 天、最多 93 天，允許未來日期。成功率為成功數 ÷ 已完成嘗試數（0–1 的小數），只計 `success`／`error`；延遲只用有效的非負整數毫秒，P95 採 nearest-rank。超過 100,000 筆時只取最新樣本並標示 `sampled`，最多呈現 500 個服務／模型／類型群組；已刪除或超過保留期限的紀錄不在報表內。

## Transcript JSON shape

Times may use seconds (`start` / `end`) or milliseconds (`start_ms` / `end_ms`). Text fields can be `source_text` and `translated_text`, or `text` and `translation`.

```json
{
  "segments": [
    {
      "start_ms": 1200,
      "end_ms": 4300,
      "source_text": "A transcript line.",
      "translated_text": "一段逐字稿。"
    }
  ]
}
```

## v1 / v2 boundary

**v1:** transcript-only retrieval. The application does not extract frames, call vision models, or index visual descriptions.

**v2:** keyframe detection, vision analysis, visual descriptions, and visual retrieval can be added alongside the existing transcript timeline.
