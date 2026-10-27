import http.client
import ipaddress
import math
import re
import socket
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path


VIDEO_EXTENSIONS = {".mp4", ".m4v", ".mov", ".webm", ".mkv", ".avi", ".mpg", ".mpeg"}
REDIRECT_STATUSES = {301, 302, 303, 307, 308}
MAX_REDIRECTS = 5
USER_AGENT = "Vidora/1.0 (+video import)"
BLOCKED_MESSAGE = "無法匯入本機或內部網路網址。"
SIZE_LIMIT_MESSAGE = "影片超過匯入上限。"
DURATION_LIMIT_MESSAGE = "影片片長超過匯入上限。"
YOUTUBE_VIDEO_ID = re.compile(r"^[A-Za-z0-9_-]{11}$")


class DownloadSizeLimitError(RuntimeError):
    pass


class DownloadDurationLimitError(RuntimeError):
    pass


class DownloadBlockedError(ValueError):
    """The request targeted a private, loopback or otherwise non-public address."""


def _is_public_address(address):
    """True only for globally routable addresses, so local hosts are never fetched."""
    try:
        parsed = ipaddress.ip_address(str(address).split("%", 1)[0])
    except (TypeError, ValueError):
        return False
    if (parsed.is_private or parsed.is_loopback or parsed.is_link_local
            or parsed.is_reserved or parsed.is_multicast or parsed.is_unspecified):
        return False
    return parsed.is_global


def _resolve_host(hostname, port):
    try:
        infos = socket.getaddrinfo(hostname, port, type=socket.SOCK_STREAM)
    except OSError as error:
        raise ValueError("無法連線到這個影片網址。") from error
    return {info[4][0] for info in infos}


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
        raise ValueError(BLOCKED_MESSAGE)
    addresses = _resolve_host(hostname, port)
    if not addresses or any(not _is_public_address(address) for address in addresses):
        raise ValueError(BLOCKED_MESSAGE)
    return urllib.parse.urlunsplit(parsed)


class _GuardedConnection:
    """Refuse to talk to a peer whose address is not publicly routable.

    Checking the connected peer instead of the resolved name closes the gap
    between validating a hostname and connecting to it.
    """

    def connect(self):
        super().connect()
        try:
            peer = self.sock.getpeername()[0]
        except OSError as error:
            self.close()
            raise DownloadBlockedError(BLOCKED_MESSAGE) from error
        if not _is_public_address(peer):
            self.close()
            raise DownloadBlockedError(BLOCKED_MESSAGE)


class _GuardedHTTPConnection(_GuardedConnection, http.client.HTTPConnection):
    pass


class _GuardedHTTPSConnection(_GuardedConnection, http.client.HTTPSConnection):
    pass


class _GuardedHTTPHandler(urllib.request.HTTPHandler):
    def http_open(self, request):
        return self.do_open(_GuardedHTTPConnection, request)


class _GuardedHTTPSHandler(urllib.request.HTTPSHandler):
    def https_open(self, request):
        return self.do_open(_GuardedHTTPSConnection, request, context=self._context)


class _NoRedirectHandler(urllib.request.HTTPRedirectHandler):
    """Hand redirects back to the caller so every hop can be validated."""

    def redirect_request(self, request, response, code, message, headers, new_url):
        return None


def build_opener():
    return urllib.request.build_opener(
        _NoRedirectHandler(), _GuardedHTTPHandler(), _GuardedHTTPSHandler(),
    )


def _location_target(current_url, headers):
    location = headers.get("Location") if headers else None
    if not location:
        raise ValueError("影片網址的重新導向缺少目標。")
    return _validate_public_url(urllib.parse.urljoin(current_url, location))


def _follow_public_url(url, max_redirects=MAX_REDIRECTS, opener=None):
    """Validate the start URL and every redirect hop, then return the final target.

    Redirects are resolved here instead of inside the downloader, so a chain that
    ends at a private, internal or rebinding address is rejected before any media
    request is made. The caller hands the validated target to the downloader.
    """
    target = _validate_public_url(url)
    opener = opener or build_opener()
    for _ in range(max_redirects + 1):
        request = urllib.request.Request(target, method="GET", headers={
            "Range": "bytes=0-0",
            "User-Agent": USER_AGENT,
            "Accept": "*/*",
        })
        try:
            with opener.open(request, timeout=20):
                return target
        except urllib.error.HTTPError as error:
            try:
                if error.code not in REDIRECT_STATUSES:
                    raise ValueError(f"無法連線到這個影片網址（HTTP {error.code}）。") from error
                target = _location_target(target, error.headers)
            finally:
                error.close()
            continue
        except urllib.error.URLError as error:
            if isinstance(error.reason, DownloadBlockedError):
                raise error.reason from None
            raise ValueError(f"無法連線到這個影片網址：{error.reason}") from error
    raise ValueError("影片網址重新導向次數過多。")


def _guarded_youtube_dl(yt_dlp):
    """Return a YoutubeDL that keeps every HTTP hop on the guarded connections.

    yt-dlp resolves redirects and fetches manifests and fragments with its own
    HTTP client, so validating only the start URL leaves those requests
    unchecked. Replacing its request handler routes every request, including
    redirect targets and secondary media URLs, through the peer check.
    """
    try:
        from yt_dlp.networking._urllib import ProxyHandler, RedirectHandler, UrllibRH
    except (ImportError, AttributeError):
        return yt_dlp.YoutubeDL

    try:
        from yt_dlp.networking._requests import (
            RequestsHTTPAdapter, RequestsRH, RequestsSession, requests, urllib3,
        )
    except (ImportError, AttributeError):
        RequestsHTTPAdapter = RequestsRH = RequestsSession = requests = urllib3 = None

    class _ValidatingRedirectHandler(RedirectHandler):
        def redirect_request(self, request, response, code, message, headers, new_url):
            try:
                _validate_public_url(urllib.parse.urljoin(request.full_url, new_url))
            except ValueError:
                response.close()
                raise
            return super().redirect_request(request, response, code, message, headers, new_url)

    class _GuardedUrllibRH(UrllibRH):
        RH_KEY = "Urllib"
        RH_NAME = "Urllib"
        _SUPPORTED_URL_SCHEMES = ("http", "https", "data")

        def _create_instance(self, proxies, cookiejar, legacy_ssl_support=None):
            opener = urllib.request.OpenerDirector()
            opener.addheaders = []
            for handler in (
                ProxyHandler(proxies),
                _GuardedHTTPHandler(debuglevel=int(bool(self.verbose))),
                _GuardedHTTPSHandler(context=self._make_sslcontext(legacy_ssl_support)),
                urllib.request.HTTPCookieProcessor(cookiejar),
                urllib.request.DataHandler(),
                urllib.request.UnknownHandler(),
                urllib.request.HTTPDefaultErrorHandler(),
                urllib.request.HTTPErrorProcessor(),
                _ValidatingRedirectHandler(),
            ):
                opener.add_handler(handler)
            return opener

    if RequestsRH is not None:
        class _GuardedRequestsHTTPConnection(_GuardedConnection, urllib3.connection.HTTPConnection):
            pass

        class _GuardedRequestsHTTPSConnection(_GuardedConnection, urllib3.connection.HTTPSConnection):
            pass

        class _GuardedRequestsHTTPConnectionPool(urllib3.connectionpool.HTTPConnectionPool):
            ConnectionCls = _GuardedRequestsHTTPConnection

        class _GuardedRequestsHTTPSConnectionPool(urllib3.connectionpool.HTTPSConnectionPool):
            ConnectionCls = _GuardedRequestsHTTPSConnection

        guarded_pool_classes = {
            "http": _GuardedRequestsHTTPConnectionPool,
            "https": _GuardedRequestsHTTPSConnectionPool,
        }

        class _GuardedRequestsHTTPAdapter(RequestsHTTPAdapter):
            def _guard_pool_manager(self, manager):
                manager.pool_classes_by_scheme = guarded_pool_classes
                return manager

            def init_poolmanager(self, *args, **kwargs):
                super().init_poolmanager(*args, **kwargs)
                self._guard_pool_manager(self.poolmanager)

            def proxy_manager_for(self, proxy, **proxy_kwargs):
                manager = super().proxy_manager_for(proxy, **proxy_kwargs)
                return self._guard_pool_manager(manager)

            def send(self, request, *args, **kwargs):
                _validate_public_url(request.url)
                return super().send(request, *args, **kwargs)

        class _GuardedRequestsRH(RequestsRH):
            RH_KEY = "Requests"
            RH_NAME = "Requests"
            _SUPPORTED_URL_SCHEMES = ("http", "https")

            def _create_instance(self, cookiejar, legacy_ssl_support=None):
                session = RequestsSession()
                adapter = _GuardedRequestsHTTPAdapter(
                    ssl_context=self._make_sslcontext(legacy_ssl_support=legacy_ssl_support),
                    source_address=self.source_address,
                    max_retries=urllib3.util.retry.Retry(False),
                )
                session.adapters.clear()
                session.headers = requests.models.CaseInsensitiveDict()
                session.mount("https://", adapter)
                session.mount("http://", adapter)
                session.cookies = cookiejar
                session.trust_env = False
                return session
    else:
        _GuardedRequestsRH = None

    class _GuardedYoutubeDL(yt_dlp.YoutubeDL):
        def build_request_director(self, handlers, preferences=None):
            guarded_handlers = [_GuardedUrllibRH]
            if _GuardedRequestsRH is not None:
                guarded_handlers.insert(0, _GuardedRequestsRH)
            return super().build_request_director(guarded_handlers, preferences)

    return _GuardedYoutubeDL


def _limit_filter(max_bytes, max_duration_ms):
    """Skip a video before downloading when its size or duration is already known."""
    def check(info, *, incomplete=False):
        try:
            duration = float(info.get("duration") or 0)
        except (TypeError, ValueError):
            duration = 0
        if max_duration_ms and duration * 1000 > max_duration_ms:
            return DURATION_LIMIT_MESSAGE
        try:
            size = float(info.get("filesize") or info.get("filesize_approx") or 0)
        except (TypeError, ValueError):
            size = 0
        if max_bytes and size > max_bytes:
            return SIZE_LIMIT_MESSAGE
        return None
    return check


def is_youtube_playlist_url(url):
    """Whether a URL is a YouTube playlist URL, rather than an arbitrary yt-dlp URL."""
    try:
        parsed = urllib.parse.urlsplit(str(url or ""))
        hostname = (parsed.hostname or "").rstrip(".").lower()
    except ValueError:
        return False
    youtube_host = (
        hostname == "youtube.com" or hostname.endswith(".youtube.com")
        or hostname == "youtube-nocookie.com" or hostname.endswith(".youtube-nocookie.com")
        or hostname == "youtu.be"
    )
    return youtube_host and bool(urllib.parse.parse_qs(parsed.query).get("list"))


def youtube_single_video_url(url):
    """The canonical single-video target of a YouTube URL that also has a playlist."""
    if not is_youtube_playlist_url(url):
        return None
    parsed = urllib.parse.urlsplit(url)
    video_id = urllib.parse.parse_qs(parsed.query).get("v", [""])[0]
    if (parsed.hostname or "").lower() == "youtu.be":
        video_id = parsed.path.strip("/").split("/")[0]
    if not YOUTUBE_VIDEO_ID.fullmatch(video_id):
        return None
    return f"https://www.youtube.com/watch?v={video_id}"


def youtube_thumbnail_url(value, video_id):
    """Only use HTTPS YouTube image hosts, never arbitrary metadata URLs."""
    try:
        parsed = urllib.parse.urlsplit(str(value or ""))
        host = (parsed.hostname or "").lower()
        if (parsed.scheme == "https" and not parsed.username and not parsed.password
                and parsed.port in (None, 443)
                and (host in {"ytimg.com", "ggpht.com"}
                     or host.endswith((".ytimg.com", ".ggpht.com")))):
            return urllib.parse.urlunsplit(parsed)
    except ValueError:
        pass
    return f"https://i.ytimg.com/vi/{video_id}/hqdefault.jpg"


def extract_youtube_playlist(url):
    """Read all flat playlist metadata, including skipped positions, without media."""
    try:
        import yt_dlp
    except ImportError as error:
        raise ImportError("網址匯入需要 yt-dlp；請重新安裝 requirements.txt。") from error

    safe_url = _follow_public_url(url)
    downloader_class = _guarded_youtube_dl(yt_dlp)
    options = {
        "extract_flat": "in_playlist",
        "ignoreerrors": True,
        "noplaylist": False,
        "quiet": True,
        "no_warnings": True,
        "skip_download": True,
        "socket_timeout": 20,
        "retries": 2,
    }
    entries, skipped_entries, seen = [], [], set()
    with downloader_class(options) as downloader:
        info = downloader.extract_info(safe_url, download=False)
        if not isinstance(info, dict) or info.get("entries") is None:
            raise ValueError("這個網址不是可讀取的 YouTube 播放清單。")
        try:
            total_count = max(0, int(info.get("playlist_count")))
        except (TypeError, ValueError, OverflowError):
            total_count = None
        # yt-dlp can return lazy entries; consume them before closing its client.
        for position, entry in enumerate(info["entries"], 1):
            entry = entry if isinstance(entry, dict) else {}
            video_id = str(entry.get("id") or "").strip()
            title = " ".join(str(entry.get("title") or "").split())[:160]
            reason = ""
            if (entry.get("availability") in {"private", "premium_only", "subscriber_only", "needs_auth", "unavailable"}
                    or title.casefold() in {"[private video]", "[deleted video]"}):
                reason = "私人、已刪除或需要額外授權的影片，無法匯入。"
            elif not YOUTUBE_VIDEO_ID.fullmatch(video_id):
                reason = "YouTube 未提供可匯入的影片識別碼。"
            elif video_id in seen:
                reason = "重複的影片，僅保留第一次出現的項目。"
            if reason:
                skipped_entries.append({"position": position, "title": title or "無法提供的影片", "reason": reason})
                continue
            seen.add(video_id)
            try:
                duration = float(entry.get("duration"))
                duration_ms = round(duration * 1000) if math.isfinite(duration) and duration >= 0 else None
            except (TypeError, ValueError, OverflowError):
                duration_ms = None
            thumbnails = entry.get("thumbnails") or []
            thumbnail = entry.get("thumbnail") or next(
                (item.get("url") for item in reversed(thumbnails) if isinstance(item, dict) and item.get("url")), "",
            )
            entries.append({
                "id": video_id,
                "title": title or f"YouTube 影片 {video_id}",
                "url": f"https://www.youtube.com/watch?v={video_id}",
                "position": position,
                "duration_ms": duration_ms,
                "thumbnail_url": youtube_thumbnail_url(thumbnail, video_id),
            })

    if not entries and not skipped_entries:
        raise ValueError("播放清單中沒有可匯入的影片。")
    observed_count = len(entries) + len(skipped_entries)
    return {
        "title": " ".join(str(info.get("title") or "").split())[:160],
        "entries": entries,
        "skipped_entries": skipped_entries,
        "skipped_count": len(skipped_entries),
        "truncated": total_count is not None and total_count > observed_count,
        "total_count": total_count if total_count is not None else observed_count,
    }


def download_video(url, output_dir, max_bytes, max_duration_ms=None):
    try:
        import yt_dlp
    except ImportError as error:
        raise ImportError("網址匯入需要 yt-dlp；請重新安裝 requirements.txt。") from error

    safe_url = _follow_public_url(url)
    downloader_class = _guarded_youtube_dl(yt_dlp)
    output_dir = Path(output_dir)
    exceeded_limit = False

    def check_size(progress):
        nonlocal exceeded_limit
        if progress.get("status") != "downloading":
            return
        received = progress.get("total_bytes") or progress.get("total_bytes_estimate") or progress.get("downloaded_bytes") or 0
        if received > max_bytes:
            exceeded_limit = True
            raise DownloadSizeLimitError(SIZE_LIMIT_MESSAGE)

    options = {
        "outtmpl": str(output_dir / "%(id)s.%(ext)s"),
        "format": "bv*+ba/b",
        "noplaylist": True,
        "quiet": True,
        "no_warnings": True,
        "noprogress": True,
        "socket_timeout": 20,
        "retries": 2,
        "fragment_retries": 2,
        "max_filesize": max_bytes,
        "progress_hooks": [check_size],
        "match_filter": _limit_filter(max_bytes, max_duration_ms),
    }
    try:
        with downloader_class(options) as downloader:
            info = downloader.extract_info(safe_url, download=True)
            if not info:
                raise ValueError("找不到可下載的影片。")
    except Exception as error:
        message = str(error)
        lowered = message.lower()
        if exceeded_limit or isinstance(error, DownloadSizeLimitError) or "max-filesize" in lowered or "maximum file size" in lowered:
            raise DownloadSizeLimitError(SIZE_LIMIT_MESSAGE) from error
        if isinstance(error, DownloadDurationLimitError) or DURATION_LIMIT_MESSAGE in message:
            raise DownloadDurationLimitError(DURATION_LIMIT_MESSAGE) from error
        if isinstance(error, ValueError):
            raise
        raise

    candidates = [
        path for path in output_dir.iterdir()
        if path.is_file() and path.suffix.lower() in VIDEO_EXTENSIONS
    ]
    if not candidates:
        raise ValueError("網址沒有提供可播放的影片檔案。")
    media_path = max(candidates, key=lambda path: path.stat().st_size)
    if media_path.stat().st_size > max_bytes:
        raise DownloadSizeLimitError(SIZE_LIMIT_MESSAGE)

    title = " ".join(str(info.get("title") or "網路影片").split())[:160]
    try:
        duration_ms = max(0, round(float(info.get("duration") or 0) * 1000))
    except (TypeError, ValueError, OverflowError):
        duration_ms = 0
    if max_duration_ms and duration_ms > max_duration_ms:
        raise DownloadDurationLimitError(DURATION_LIMIT_MESSAGE)
    return title, duration_ms, media_path
