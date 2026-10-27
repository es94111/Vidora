import sys
import tempfile
import threading
import types
import unittest
import urllib.error
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest import mock

from vidora import downloader

PUBLIC_URL = "https://cdn.example.com/v.mp4"


def quiet(*args, **kwargs):
    return None


class RedirectTargets(BaseHTTPRequestHandler):
    """A tiny redirect server; ``routes`` maps a path to a status and Location."""

    routes = {}

    def do_GET(self):
        route = self.routes.get(self.path)
        if route is None:
            self.send_response(404)
            self.end_headers()
            return
        status, location = route
        self.send_response(status)
        if location is not None:
            self.send_header("Location", location)
        self.send_header("Content-Length", "0")
        self.end_headers()

    def log_message(self, *args):
        pass


class AddressPolicyTests(unittest.TestCase):
    def test_only_globally_routable_addresses_pass(self):
        for address in ("8.8.8.8", "1.1.1.1", "2606:4700::1111"):
            self.assertTrue(downloader._is_public_address(address), address)

    def test_private_and_special_addresses_are_rejected(self):
        for address in ("127.0.0.1", "10.0.0.1", "192.168.1.1", "172.16.0.1", "169.254.1.1",
                        "100.64.0.1", "0.0.0.0", "224.0.0.1", "::1", "fd00::1", "fe80::1",
                        "::ffff:127.0.0.1", "not-an-address", "", None):
            self.assertFalse(downloader._is_public_address(address), address)

    def test_scoped_and_dotted_forms_are_understood(self):
        self.assertFalse(downloader._is_public_address("fe80::1%en0"))
        self.assertFalse(downloader._is_public_address("127.0.0.1.5"))


class ValidateUrlTests(unittest.TestCase):
    def test_rejects_non_http_and_credential_urls(self):
        for url in ("file:///etc/passwd", "ftp://example.com/a.mp4", "https://user:pw@example.com/a.mp4",
                    "https://", "example.com/a.mp4", "javascript:alert(1)"):
            with self.assertRaises(ValueError, msg=url) as caught:
                downloader._validate_public_url(url)
            self.assertNotIn("Traceback", str(caught.exception))

    def test_rejects_loopback_and_internal_hosts(self):
        for url in ("http://localhost/a.mp4", "http://LOCALHOST./a.mp4", "http://host.local/a.mp4",
                    "http://printer.internal/a.mp4", "http://127.0.0.1/a.mp4", "http://[::1]/a.mp4",
                    "http://10.0.0.1/a.mp4", "http://169.254.169.254/latest/meta-data/"):
            with self.assertRaises(ValueError, msg=url) as caught:
                downloader._validate_public_url(url)
            self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_rejects_bad_ports_and_empty_hosts(self):
        with self.assertRaises(ValueError):
            downloader._validate_public_url("https://example.com:0/a.mp4")

    def with_public_dns(self):
        patcher = mock.patch.object(downloader, "_resolve_host", return_value={"93.184.216.34"})
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_accepts_a_public_url_unchanged(self):
        self.with_public_dns()
        self.assertEqual(downloader._validate_public_url(PUBLIC_URL), PUBLIC_URL)
        self.assertEqual(
            downloader._validate_public_url("https://cdn.example.com/a.mp4?x=1#frag"),
            "https://cdn.example.com/a.mp4?x=1#frag",
        )

    def test_a_hostname_resolving_to_a_private_address_is_rejected(self):
        patcher = mock.patch.object(downloader, "_resolve_host", return_value={"10.1.2.3"})
        patcher.start()
        self.addCleanup(patcher.stop)
        with self.assertRaises(ValueError) as caught:
            downloader._validate_public_url(PUBLIC_URL)
        self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_one_private_address_in_a_mixed_answer_is_enough_to_reject(self):
        patcher = mock.patch.object(
            downloader, "_resolve_host", return_value={"93.184.216.34", "127.0.0.1"},
        )
        patcher.start()
        self.addCleanup(patcher.stop)
        with self.assertRaises(ValueError):
            downloader._validate_public_url(PUBLIC_URL)

    def test_unresolvable_hosts_are_reported_as_unreachable(self):
        with mock.patch.object(downloader.socket, "getaddrinfo", side_effect=OSError("no dns")):
            with self.assertRaises(ValueError) as caught:
                downloader._validate_public_url("https://no-such-host.invalid/a.mp4")
        self.assertIn("無法連線", str(caught.exception))


class LimitFilterTests(unittest.TestCase):
    def test_a_long_video_is_rejected_before_downloading(self):
        check = downloader._limit_filter(1024, 60_000)
        self.assertEqual(check({"duration": 61}), downloader.DURATION_LIMIT_MESSAGE)
        self.assertIsNone(check({"duration": 59}))
        self.assertIsNone(check({"duration": None}))

    def test_an_oversized_video_is_rejected_before_downloading(self):
        check = downloader._limit_filter(1024, None)
        self.assertEqual(check({"filesize": 2048}), downloader.SIZE_LIMIT_MESSAGE)
        self.assertEqual(check({"filesize_approx": 2048}), downloader.SIZE_LIMIT_MESSAGE)
        self.assertIsNone(check({"filesize": 512}))
        self.assertIsNone(check({}))

    def test_unknown_values_do_not_reject(self):
        check = downloader._limit_filter(1024, 60_000)
        self.assertIsNone(check({"duration": "unknown", "filesize": "unknown"}))
        self.assertIsNone(check({"duration": "", "filesize": None}))


class GuardedConnectionTests(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), RedirectTargets)
        RedirectTargets.routes = {}
        self.thread = threading.Thread(target=self.server.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True)
        self.thread.start()
        self.addCleanup(self._stop)
        self.port = self.server.server_address[1]

    def _stop(self):
        self.server.shutdown()
        self.server.server_close()
        self.thread.join(timeout=5)

    def allow_loopback(self):
        patcher = mock.patch.object(
            downloader, "_is_public_address",
            side_effect=lambda address: str(address) in {"127.0.0.1", "::1"},
        )
        patcher.start()
        self.addCleanup(patcher.stop)

    def test_a_connection_to_a_non_public_peer_is_blocked_after_connecting(self):
        connection = downloader._GuardedHTTPConnection("127.0.0.1", self.port, timeout=5)
        with self.assertRaises(downloader.DownloadBlockedError):
            connection.connect()
        self.assertEqual(connection.sock, None)

    def test_a_public_peer_is_allowed(self):
        self.allow_loopback()
        connection = downloader._GuardedHTTPConnection("127.0.0.1", self.port, timeout=5)
        connection.connect()
        self.addCleanup(connection.close)
        self.assertEqual(connection.sock.getpeername()[0], "127.0.0.1")

    def test_the_opener_carries_the_guarded_handlers(self):
        opener = downloader.build_opener()
        handlers = opener.handlers
        self.assertTrue(any(isinstance(handler, downloader._GuardedHTTPHandler) for handler in handlers))
        self.assertTrue(any(isinstance(handler, downloader._GuardedHTTPSHandler) for handler in handlers))
        redirects = [handler for handler in handlers if isinstance(handler, urllib.request.HTTPRedirectHandler)]
        self.assertTrue(all(isinstance(handler, downloader._NoRedirectHandler) for handler in redirects))


class FollowRedirectTests(GuardedConnectionTests):
    def url(self, path):
        return f"http://127.0.0.1:{self.port}{path}"

    def test_a_redirect_chain_is_followed_after_every_hop_is_validated(self):
        self.allow_loopback()
        RedirectTargets.routes = {
            "/start": (302, "/middle"),
            "/middle": (301, "/final.mp4"),
            "/final.mp4": (200, None),
        }
        self.assertEqual(downloader._follow_public_url(self.url("/start")), self.url("/final.mp4"))

    def test_a_redirect_to_a_private_address_is_rejected(self):
        self.allow_loopback()
        RedirectTargets.routes = {
            "/start": (302, "http://169.254.169.254/latest/meta-data/"),
        }
        with self.assertRaises(ValueError) as caught:
            downloader._follow_public_url(self.url("/start"))
        self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_a_redirect_without_a_location_is_rejected(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/start": (302, None)}
        with self.assertRaises(ValueError) as caught:
            downloader._follow_public_url(self.url("/start"))
        self.assertIn("重新導向缺少目標", str(caught.exception))

    def test_a_redirect_loop_stops(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/a": (302, "/b"), "/b": (302, "/a")}
        with self.assertRaises(ValueError) as caught:
            downloader._follow_public_url(self.url("/a"), max_redirects=2)
        self.assertIn("重新導向次數過多", str(caught.exception))

    def test_exactly_the_allowed_number_of_redirects_still_succeeds(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/1": (302, "/2"), "/2": (302, "/3"), "/3": (200, None)}
        self.assertEqual(
            downloader._follow_public_url(self.url("/1"), max_redirects=2), self.url("/3"),
        )

    def test_an_error_status_is_reported(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/gone": (410, None)}
        with self.assertRaises(ValueError) as caught:
            downloader._follow_public_url(self.url("/gone"))
        self.assertIn("410", str(caught.exception))

    def test_a_blocked_peer_surfaces_the_blocked_message(self):
        RedirectTargets.routes = {"/start": (200, None)}
        with self.assertRaises(ValueError) as caught:
            downloader._follow_public_url(self.url("/start"))
        self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_an_unreachable_host_is_reported(self):
        with mock.patch.object(downloader, "_validate_public_url", return_value="http://127.0.0.1:9/start"):
            self.allow_loopback()
            with self.assertRaises(ValueError) as caught:
                downloader._follow_public_url("http://127.0.0.1:9/start")
        self.assertIn("無法連線", str(caught.exception))


class FakeYoutubeDL:
    """Stands in for yt-dlp so the download limits can be tested without a network."""

    failure = None
    info = {"title": "  網路  影片 ", "duration": 12.5}
    media = b"video-bytes"
    media_name = "clip.mp4"
    urls = []

    def __init__(self, options):
        self.options = options
        FakeYoutubeDL.instances.append(self)

    def __enter__(self):
        return self

    def __exit__(self, *args):
        return False

    def extract_info(self, url, download=True):
        FakeYoutubeDL.urls.append(url)
        if FakeYoutubeDL.failure is not None:
            raise FakeYoutubeDL.failure
        if not download:
            return FakeYoutubeDL.info
        output_dir = Path(self.options["outtmpl"]).parent
        (output_dir / FakeYoutubeDL.media_name).write_bytes(FakeYoutubeDL.media)
        return FakeYoutubeDL.info

    instances = []


class DownloadVideoTests(unittest.TestCase):
    def setUp(self):
        FakeYoutubeDL.failure = None
        FakeYoutubeDL.info = {"title": "  網路  影片 ", "duration": 12.5}
        FakeYoutubeDL.media = b"video-bytes"
        FakeYoutubeDL.media_name = "clip.mp4"
        FakeYoutubeDL.instances = []
        FakeYoutubeDL.urls = []
        self.output_dir = Path(tempfile.mkdtemp(prefix="vidora-download-")).resolve()
        self.addCleanup(__import__("shutil").rmtree, self.output_dir, ignore_errors=True)
        module = types.ModuleType("yt_dlp")
        module.YoutubeDL = FakeYoutubeDL
        patcher = mock.patch.dict(sys.modules, {"yt_dlp": module})
        patcher.start()
        self.addCleanup(patcher.stop)
        follow = mock.patch.object(downloader, "_follow_public_url", return_value=PUBLIC_URL)
        self.follow = follow.start()
        self.addCleanup(follow.stop)

    def test_a_successful_download_reports_the_title_duration_and_file(self):
        title, duration_ms, media_path = downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertEqual(title, "網路 影片")
        self.assertEqual(duration_ms, 12500)
        self.assertEqual(media_path, self.output_dir / "clip.mp4")
        self.assertEqual(media_path.read_bytes(), b"video-bytes")
        self.assertEqual(self.follow.call_args[0][0], PUBLIC_URL)

    def test_the_validated_target_is_handed_to_the_downloader(self):
        self.follow.return_value = "https://cdn.example.com/final.mp4"
        downloader.download_video("https://short.example.com/abc", self.output_dir, 1024)
        self.assertEqual(FakeYoutubeDL.urls, ["https://cdn.example.com/final.mp4"])
        self.assertEqual(
            FakeYoutubeDL.instances[0].options["outtmpl"],
            str(self.output_dir / "%(id)s.%(ext)s"),
        )

    def test_limits_are_passed_to_the_downloader(self):
        downloader.download_video(PUBLIC_URL, self.output_dir, 4096, 60_000)
        options = FakeYoutubeDL.instances[0].options
        self.assertEqual(options["max_filesize"], 4096)
        self.assertTrue(options["noplaylist"])
        self.assertEqual(options["socket_timeout"], 20)
        self.assertEqual(len(options["progress_hooks"]), 1)
        self.assertEqual(
            options["match_filter"]({"duration": 61}), downloader.DURATION_LIMIT_MESSAGE,
        )

    def test_the_progress_hook_stops_an_oversized_download(self):
        options = {}
        original_init = FakeYoutubeDL.__init__

        def capture(self, options_arg):
            options.update(options_arg)
            original_init(self, options_arg)

        with mock.patch.object(FakeYoutubeDL, "__init__", capture):
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
            hook = options["progress_hooks"][0]
        self.assertIsNone(hook({"status": "finished", "downloaded_bytes": 99999}))
        self.assertIsNone(hook({"status": "downloading", "downloaded_bytes": 1024}))
        with self.assertRaises(downloader.DownloadSizeLimitError):
            hook({"status": "downloading", "downloaded_bytes": 1025})

    def test_a_size_limit_error_from_the_downloader_is_translated(self):
        FakeYoutubeDL.failure = RuntimeError("ERROR: maximum file size exceeded")
        with self.assertRaises(downloader.DownloadSizeLimitError) as caught:
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertEqual(str(caught.exception), downloader.SIZE_LIMIT_MESSAGE)

    def test_a_duration_rejection_is_translated(self):
        FakeYoutubeDL.failure = RuntimeError(f"ERROR: clip: {downloader.DURATION_LIMIT_MESSAGE}")
        with self.assertRaises(downloader.DownloadDurationLimitError) as caught:
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertEqual(str(caught.exception), downloader.DURATION_LIMIT_MESSAGE)

    def test_other_downloader_errors_are_passed_through(self):
        FakeYoutubeDL.failure = RuntimeError("ERROR: video unavailable")
        with self.assertRaises(RuntimeError) as caught:
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertIn("video unavailable", str(caught.exception))

    def test_an_oversized_result_file_is_rejected(self):
        FakeYoutubeDL.media = b"x" * 2048
        with self.assertRaises(downloader.DownloadSizeLimitError):
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)

    def test_a_too_long_result_is_rejected(self):
        FakeYoutubeDL.info = {"title": "長片", "duration": 7200}
        with self.assertRaises(downloader.DownloadDurationLimitError):
            downloader.download_video(PUBLIC_URL, self.output_dir, 10**9, 3_600_000)

    def test_missing_metadata_is_reported(self):
        class NoInfo(FakeYoutubeDL):
            def extract_info(self, url, download=True):
                return None

        sys.modules["yt_dlp"].YoutubeDL = NoInfo
        with self.assertRaises(ValueError) as caught:
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertIn("找不到可下載的影片", str(caught.exception))

    def test_a_download_without_a_playable_file_is_reported(self):
        FakeYoutubeDL.media_name = "clip.txt"
        with self.assertRaises(ValueError) as caught:
            downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertIn("沒有提供可播放的影片檔案", str(caught.exception))

    def test_the_largest_candidate_file_is_used(self):
        def extract(self, url, download=True):
            output_dir = Path(self.options["outtmpl"]).parent
            (output_dir / "small.mp4").write_bytes(b"a" * 4)
            (output_dir / "large.webm").write_bytes(b"b" * 64)
            (output_dir / "notes.txt").write_text("ignore me")
            return FakeYoutubeDL.info

        with mock.patch.object(FakeYoutubeDL, "extract_info", extract):
            _, _, media_path = downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertEqual(media_path.name, "large.webm")

    def test_a_missing_yt_dlp_asks_for_the_requirements_install(self):
        with mock.patch.dict(sys.modules, {"yt_dlp": None}):
            with self.assertRaises(ImportError) as caught:
                downloader.download_video(PUBLIC_URL, self.output_dir, 1024)
        self.assertIn("requirements.txt", str(caught.exception))

    def test_the_url_is_validated_before_any_download(self):
        self.follow.side_effect = ValueError("無法匯入本機或內部網路網址。")
        with self.assertRaises(ValueError):
            downloader.download_video("http://127.0.0.1/x.mp4", self.output_dir, 1024)
        self.assertEqual(FakeYoutubeDL.instances, [])

    def test_youtube_playlist_detection_requires_a_youtube_host_and_list_id(self):
        for url in (
            "https://www.youtube.com/playlist?list=PL123",
            "https://music.youtube.com/watch?v=abcdefghijk&list=PL123",
            "https://youtu.be/abcdefghijk?list=PL123",
        ):
            self.assertTrue(downloader.is_youtube_playlist_url(url), url)
        for url in (
            "https://example.com/playlist?list=PL123",
            "https://youtube.com.evil.example/playlist?list=PL123",
            "https://www.youtube.com/playlist",
            "https://www.youtube.com/playlist?list=",
        ):
            self.assertFalse(downloader.is_youtube_playlist_url(url), url)

    def test_playlist_extraction_returns_valid_entries_and_skips_unavailable_items(self):
        FakeYoutubeDL.info = {
            "title": "  播放清單  ", "playlist_count": 3,
            "entries": [
                {"id": "abcdefghijk", "title": "  第一支 影片 ", "duration": 12.5,
                 "thumbnail": "https://i.ytimg.com/vi/abcdefghijk/default.jpg"},
                None,
                {"id": "lmnopqrstuv", "title": "第二支影片"},
            ],
        }
        playlist = downloader.extract_youtube_playlist(PUBLIC_URL)
        self.assertEqual(playlist["title"], "播放清單")
        self.assertEqual(playlist["skipped_count"], 1)
        self.assertFalse(playlist["truncated"])
        self.assertEqual(playlist["entries"], [
            {"id": "abcdefghijk", "title": "第一支 影片", "position": 1, "duration_ms": 12500,
             "thumbnail_url": "https://i.ytimg.com/vi/abcdefghijk/default.jpg",
             "url": "https://www.youtube.com/watch?v=abcdefghijk"},
            {"id": "lmnopqrstuv", "title": "第二支影片", "position": 3, "duration_ms": None,
             "thumbnail_url": "https://i.ytimg.com/vi/lmnopqrstuv/hqdefault.jpg",
             "url": "https://www.youtube.com/watch?v=lmnopqrstuv"},
        ])
        self.assertEqual(playlist["skipped_entries"][0]["position"], 2)
        self.assertIn("識別碼", playlist["skipped_entries"][0]["reason"])
        self.assertEqual(list(self.output_dir.iterdir()), [], "preview must not download media")
        options = FakeYoutubeDL.instances[0].options
        self.assertTrue(options["skip_download"])
        self.assertEqual(options["extract_flat"], "in_playlist")
        self.assertFalse(options["noplaylist"])
        self.assertNotIn("playlistend", options)
        self.assertEqual(FakeYoutubeDL.urls, [PUBLIC_URL])

    def test_playlist_metadata_reports_restricted_duplicates_and_incomplete_results(self):
        FakeYoutubeDL.info = {
            "title": "清單", "playlist_count": 9,
            "entries": [
                {"id": "abcdefghijk", "title": "公開", "duration": 0,
                 "thumbnail": "http://127.0.0.1/private"},
                {"id": "lmnopqrstuv", "title": "[Private video]"},
                {"id": "12345678901", "title": "會員限定", "availability": "subscriber_only"},
                {"id": "abcdefghijk", "title": "重複"},
                {"id": "98765432109", "title": "公開二", "duration": float("nan")},
            ],
        }
        result = downloader.extract_youtube_playlist(PUBLIC_URL)
        self.assertEqual([entry["position"] for entry in result["entries"]], [1, 5])
        self.assertEqual([entry["duration_ms"] for entry in result["entries"]], [0, None])
        self.assertEqual(result["entries"][0]["thumbnail_url"], "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg")
        self.assertEqual([entry["position"] for entry in result["skipped_entries"]], [2, 3, 4])
        self.assertIn("重複", result["skipped_entries"][-1]["reason"])
        self.assertEqual(result["skipped_count"], 3)
        self.assertEqual(result["total_count"], 9)
        self.assertTrue(result["truncated"])
        self.assertEqual(list(self.output_dir.iterdir()), [])

    def test_lazy_playlist_entries_are_consumed_before_downloader_closes(self):
        active = False

        class LazyYoutubeDL(FakeYoutubeDL):
            def __enter__(self):
                nonlocal active
                active = True
                return self

            def __exit__(self, *args):
                nonlocal active
                active = False

            def extract_info(self, url, download=True):
                self_test.assertFalse(download)

                def entries():
                    self_test.assertTrue(active)
                    yield {"id": "abcdefghijk", "title": "第一課"}
                    self_test.assertTrue(active)
                    yield None

                return {"entries": entries()}

        self_test = self
        sys.modules["yt_dlp"].YoutubeDL = LazyYoutubeDL
        result = downloader.extract_youtube_playlist(PUBLIC_URL)
        self.assertEqual(len(result["entries"]), 1)
        self.assertEqual(result["skipped_count"], 1)
        self.assertFalse(active)

    def test_all_unavailable_playlist_still_returns_explanatory_metadata(self):
        FakeYoutubeDL.info = {"entries": [{"id": "abcdefghijk", "title": "[Deleted video]"}, None]}
        result = downloader.extract_youtube_playlist(PUBLIC_URL)
        self.assertEqual(result["entries"], [])
        self.assertEqual(result["skipped_count"], 2)
        self.assertEqual(result["total_count"], 2)
        FakeYoutubeDL.info = {"entries": []}
        with self.assertRaisesRegex(ValueError, "沒有可匯入"):
            downloader.extract_youtube_playlist(PUBLIC_URL)

    def test_mixed_video_target_and_thumbnail_urls_are_canonical_and_restricted(self):
        for url in ("https://youtube.com/watch?v=abcdefghijk&list=PL123",
                    "https://youtu.be/abcdefghijk?list=PL123"):
            self.assertEqual(downloader.youtube_single_video_url(url), "https://www.youtube.com/watch?v=abcdefghijk")
        self.assertIsNone(downloader.youtube_single_video_url("https://youtube.com/playlist?list=PL123"))
        self.assertIsNone(downloader.youtube_single_video_url("https://example.com/watch?v=abcdefghijk&list=PL123"))
        for url in ("http://i.ytimg.com/x", "https://i.ytimg.com.evil.example/x",
                    "https://user:secret@i.ytimg.com/x", "https://i.ytimg.com:8443/x", "file:///x"):
            self.assertEqual(downloader.youtube_thumbnail_url(url, "abcdefghijk"),
                             "https://i.ytimg.com/vi/abcdefghijk/hqdefault.jpg")
        self.assertEqual(downloader.youtube_thumbnail_url("https://i.ytimg.com/x", "abcdefghijk"),
                         "https://i.ytimg.com/x")

    def test_playlist_extraction_imports_every_entry_without_a_fixed_limit(self):
        video_ids = [f"{index:011d}" for index in range(1, 106)]
        FakeYoutubeDL.info = {
            "title": "長播放清單", "playlist_count": len(video_ids),
            "entries": [{"id": video_id, "title": video_id} for video_id in video_ids],
        }
        playlist = downloader.extract_youtube_playlist(PUBLIC_URL)
        self.assertEqual(len(playlist["entries"]), len(video_ids))
        self.assertFalse(playlist["truncated"])
        self.assertEqual(playlist["skipped_count"], 0)
        self.assertEqual(playlist["total_count"], len(video_ids))
        self.assertNotIn("playlistend", FakeYoutubeDL.instances[0].options)

    def test_playlist_extraction_rejects_non_playlist_results_and_bad_urls(self):
        FakeYoutubeDL.info = {"title": "單支影片"}
        with self.assertRaisesRegex(ValueError, "不是可讀取的 YouTube 播放清單"):
            downloader.extract_youtube_playlist(PUBLIC_URL)
        FakeYoutubeDL.instances.clear()
        self.follow.side_effect = ValueError("無法匯入本機或內部網路網址。")
        with self.assertRaises(ValueError):
            downloader.extract_youtube_playlist("http://127.0.0.1/playlist?list=PL123")
        self.assertEqual(FakeYoutubeDL.instances, [])


try:
    import yt_dlp
except ImportError:  # pragma: no cover - requirements.txt always installs it
    yt_dlp = None


@unittest.skipIf(yt_dlp is None, "yt-dlp is not installed")
class GuardedYoutubeDLTests(GuardedConnectionTests):
    """yt-dlp resolves redirects and fetches fragments with its own HTTP client."""

    def guarded(self):
        return downloader._guarded_youtube_dl(yt_dlp)(
            {"quiet": True, "no_warnings": True, "socket_timeout": 5}, auto_init=False,
        )

    def url(self, path):
        return f"http://127.0.0.1:{self.port}{path}"

    def test_every_request_goes_through_a_guarded_handler(self):
        with self.guarded() as ydl:
            handlers = ydl._request_director.handlers
            self.assertEqual(set(handlers), {"Requests", "Urllib"})
            self.assertEqual(
                tuple(handlers["Requests"]._SUPPORTED_URL_SCHEMES), ("http", "https"),
            )
            self.assertEqual(
                tuple(handlers["Urllib"]._SUPPORTED_URL_SCHEMES), ("http", "https", "data"),
            )

    def test_a_non_public_peer_is_blocked(self):
        RedirectTargets.routes = {"/ok": (200, None)}
        with self.guarded() as ydl:
            with self.assertRaises(Exception) as caught:
                ydl.urlopen(self.url("/ok"))
        self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_a_redirect_to_a_private_address_is_rejected(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/start": (302, "http://169.254.169.254/latest/meta-data/")}
        with self.guarded() as ydl:
            with self.assertRaises(Exception) as caught:
                ydl.urlopen(self.url("/start"))
        self.assertEqual(str(caught.exception), downloader.BLOCKED_MESSAGE)

    def test_a_public_redirect_is_followed(self):
        self.allow_loopback()
        RedirectTargets.routes = {"/start": (302, "/final"), "/final": (200, None)}
        with self.guarded() as ydl:
            response = ydl.urlopen(self.url("/start"))
            self.addCleanup(response.close)
            self.assertEqual(response.status, 200)
            self.assertEqual(response.url, self.url("/final"))

    def test_non_http_schemes_are_refused(self):
        with self.guarded() as ydl:
            for target in ("ftp://example.com/a.mp4", "file:///etc/passwd"):
                with self.assertRaises(Exception, msg=target):
                    ydl.urlopen(target)

    def test_the_guarded_class_downloads_through_the_guard(self):
        self.allow_loopback()
        body = b"\x00\x00\x00 ftypisom" + b"\x00" * 512

        class MediaHandler(BaseHTTPRequestHandler):
            def do_GET(self):
                self.send_response(200)
                self.send_header("Content-Type", "video/mp4")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)

            def log_message(self, *args):
                pass

        media_server = ThreadingHTTPServer(("127.0.0.1", 0), MediaHandler)
        threading.Thread(target=media_server.serve_forever, kwargs={"poll_interval": 0.02}, daemon=True).start()
        self.addCleanup(media_server.server_close)
        self.addCleanup(media_server.shutdown)
        output_dir = Path(tempfile.mkdtemp(prefix="vidora-download-")).resolve()
        self.addCleanup(__import__("shutil").rmtree, output_dir, ignore_errors=True)
        url = f"http://127.0.0.1:{media_server.server_address[1]}/v.mp4"
        _, _, media_path = downloader.download_video(url, output_dir, 10**6)
        self.assertEqual(media_path.suffix, ".mp4")
        self.assertGreater(media_path.stat().st_size, 0)
