import ipaddress
import socket
import urllib.parse
from pathlib import Path


VIDEO_EXTENSIONS = {".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".mpg", ".mpeg"}


class DownloadSizeLimitError(RuntimeError):
    pass


def _validate_public_url(url):
    try:
        parsed = urllib.parse.urlsplit(url)
        hostname = parsed.hostname
        port = parsed.port
    except ValueError as error:
        raise ValueError("影片網址格式不正確。") from error
    if parsed.scheme not in {"http", "https"} or not hostname or parsed.username or parsed.password:
        raise ValueError("請輸入公開的 HTTP 或 HTTPS 影片網址。")
    if port is not None and not 1 <= port <= 65535:
        raise ValueError("影片網址的連接埠不正確。")
    hostname = hostname.rstrip(".").lower()
    if hostname == "localhost" or hostname.endswith((".localhost", ".local", ".internal")):
        raise ValueError("無法匯入本機或內部網路網址。")
    try:
        addresses = {item[4][0].split("%", 1)[0] for item in socket.getaddrinfo(hostname, port, type=socket.SOCK_STREAM)}
    except OSError as error:
        raise ValueError("無法連線到這個影片網址。") from error
    if not addresses or any(not ipaddress.ip_address(address).is_global for address in addresses):
        raise ValueError("無法匯入本機或內部網路網址。")
    return urllib.parse.urlunsplit(parsed)


def download_video(url, output_dir, max_bytes):
    try:
        import yt_dlp
    except ImportError as error:
        raise ImportError("網址匯入需要 yt-dlp；請重新安裝 requirements.txt。") from error

    safe_url = _validate_public_url(url)
    output_dir = Path(output_dir)
    exceeded_limit = False

    def check_size(progress):
        nonlocal exceeded_limit
        if progress.get("status") != "downloading":
            return
        received = progress.get("total_bytes") or progress.get("total_bytes_estimate") or progress.get("downloaded_bytes") or 0
        if received > max_bytes:
            exceeded_limit = True
            raise DownloadSizeLimitError("影片超過匯入上限。")

    options = {
        "outtmpl": str(output_dir / "%(id)s.%(ext)s"),
        "format": "best[ext=mp4]/best[ext=webm]/best",
        "noplaylist": True,
        "quiet": True,
        "no_warnings": True,
        "noprogress": True,
        "socket_timeout": 20,
        "retries": 2,
        "fragment_retries": 2,
        "max_filesize": max_bytes,
        "progress_hooks": [check_size],
    }
    try:
        with yt_dlp.YoutubeDL(options) as downloader:
            info = downloader.extract_info(safe_url, download=True)
            if not info:
                raise ValueError("找不到可下載的影片。")
    except Exception as error:
        message = str(error).lower()
        if exceeded_limit or isinstance(error, DownloadSizeLimitError) or "max-filesize" in message or "maximum file size" in message:
            raise DownloadSizeLimitError("影片超過匯入上限。") from error
        raise

    candidates = [
        path for path in output_dir.iterdir()
        if path.is_file() and path.suffix.lower() in VIDEO_EXTENSIONS
    ]
    if not candidates:
        raise ValueError("網址沒有提供可播放的影片檔案。")
    media_path = max(candidates, key=lambda path: path.stat().st_size)
    if media_path.stat().st_size > max_bytes:
        raise DownloadSizeLimitError("影片超過匯入上限。")

    title = " ".join(str(info.get("title") or "網路影片").split())[:160]
    try:
        duration_ms = max(0, round(float(info.get("duration") or 0) * 1000))
    except (TypeError, ValueError, OverflowError):
        duration_ms = 0
    return title, duration_ms, media_path
