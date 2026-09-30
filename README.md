# Vidora

Vidora is a private, transcript-first video learning workspace. The v1 release indexes spoken and imported captions so learners can review bilingual subtitles, search a transcript, and ask questions with links back to the original video time. Keyframe extraction, vision analysis, and visual retrieval are reserved for v2.

## What is included

- Upload and play a video with byte-range seeking. Media stays on local disk by default, or can be stored in S3.
- Import a video by pasting a public video page URL supported by yt-dlp; Vidora downloads it into the workspace and adds it to the video library.
- Import SRT, WebVTT, JSON, or plain-text transcripts. JSON can contain bilingual segments with their original millisecond timecodes.
- Run local FFmpeg silence detection before sending speech-only audio clips to an OpenAI-compatible transcription API. Original clip offsets are restored on the transcript.
- Translate captions to Taiwan Traditional Chinese in context batches, using a per-video glossary to keep technical terms consistent.
- Play original and translated subtitle lines, customize subtitle size, color, background, opacity, and position, and export bilingual VTT/SRT or segment JSON.
- Retrieve transcript passages for questions and show timestamped sources. An OpenAI-compatible chat model can draft answers; without a key, Vidora displays the matching transcript excerpts.
- Save videos, transcripts, and playback settings in SQLite.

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

## Run with Docker

Build and start Vidora with a named volume so the database and locally stored videos remain available when the container is replaced:

```sh
docker build -t vidora:latest .
docker run --name vidora -p 8000:8000 -v vidora-data:/data vidora:latest
```

Open <http://127.0.0.1:8000>. Add `-e OPENAI_API_KEY=...` to enable AI features. FFmpeg is included in the image for automatic transcription and merging separate video and audio streams during URL imports. As with the local run, Vidora has no user authentication; keep it on a trusted network or put it behind an authenticated reverse proxy.

### Publish to Docker Hub with GitHub Actions

Create a Docker Hub repository named `vidora`, then add these repository secrets in **Settings → Secrets and variables → Actions**:

- `DOCKERHUB_USERNAME`: your Docker Hub username
- `DOCKERHUB_TOKEN`: a Docker Hub access token with read and write permissions

The workflow in `.github/workflows/docker-publish.yml` builds and publishes `YOUR_DOCKERHUB_USERNAME/vidora:latest` when code is pushed to `main`. Pushing a Git tag such as `v1.0.0` also publishes an image with that tag. Docker Hub credentials are stored as GitHub Actions secrets and should not be committed to the repository.

To enable AI features, set `OPENAI_API_KEY` in the environment or `.env`. You can change the OpenAI-compatible base URL, chat model, and transcription model with `OPENAI_BASE_URL`, `VIDORA_CHAT_MODEL`, and `VIDORA_TRANSCRIPTION_MODEL`. Automatic transcription requires FFmpeg and sends only detected speech clips to the configured transcription service. Translation and generated answers send transcript text to the configured chat service.

To store videos in S3, set `VIDORA_S3_BUCKET` and `AWS_REGION`. Credentials are loaded through the standard AWS SDK credential chain. Keep the bucket private and configure its lifecycle and access policy for your deployment.

Useful settings:

| Variable | Default | Purpose |
| --- | --- | --- |
| `VIDORA_HOST` | `127.0.0.1` | HTTP bind address |
| `VIDORA_PORT` | `8000` | HTTP port |
| `VIDORA_DATA_DIR` | `./data` | SQLite and local media directory |
| `VIDORA_MAX_UPLOAD_BYTES` | `4294967296` | Maximum upload size |
| `VIDORA_S3_BUCKET` | empty | Set to enable S3 media storage |

Vidora currently has no user authentication. Keep it on a trusted local network or add an authenticated reverse proxy before sharing it with other users.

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
