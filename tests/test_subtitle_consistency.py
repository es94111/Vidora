import copy
import io
import json
import subprocess
import zipfile
from pathlib import Path
from unittest import mock

from vidora import jobs, server, store
from vidora.subtitle_layout import LayoutPolicy, LockedRange, layout_segment

from .helpers import ApiTestCase, StoreTestCase, quiet


MODES = ("bilingual", "original", "translated")
OWNER = server.LOCAL_OWNER
CUES = [
    {"start_ms": 0, "end_ms": 2000, "source_text": "source phrase", "translated_text": "譯文測試"},
    {"start_ms": 2000, "end_ms": 4000, "source_text": "another sentence", "translated_text": "第二句子"},
]


class SubtitleLanguageContracts(ApiTestCase):
    def setUp(self):
        super().setUp()
        self.video = store.create_video("mode contract", owner=OWNER)
        self.video_id = self.video["id"]
        self.base = f"/api/videos/{self.video_id}"
        store.replace_segments(self.video_id, CUES, owner=OWNER)
        store.update_video(self.video_id, {
            "media_key": "source.mkv", "filename": "source.mkv", "duration_ms": 4000,
            "media_type": "video/x-matroska",
        }, owner=OWNER)
        store.update_settings(self.video_id, {"caption_mode": "none"}, owner=OWNER)
        self.storage.objects["source.mkv"] = b"source-video"
        self.subtitle_files = []
        patcher = mock.patch.object(server.shutil, "which", return_value="ffmpeg")
        patcher.start()
        self.addCleanup(patcher.stop)
        patcher = mock.patch.object(server.subprocess, "run", side_effect=self.ffmpeg)
        patcher.start()
        self.addCleanup(patcher.stop)
        self.service = jobs.JobService(concurrency=1, handlers={
            "export": server._run_video_job, "embed": server._run_video_job,
        }, logger=quiet)
        self.addCleanup(self.service.stop)

    def ffmpeg(self, command, **kwargs):
        inputs = [command[index + 1] for index, arg in enumerate(command) if arg == "-i"]
        self.subtitle_files.append(Path(inputs[-1]).read_text(encoding="utf-8"))
        Path(command[-1]).write_bytes(b"rendered-video")
        return subprocess.CompletedProcess(command, 0, "", "")

    def apply_mode(self, mode):
        status, payload = self.request("POST", self.base + "/subtitle-layouts/apply", {
            "language_mode": mode, "policy": {"max_width": 2000},
            "manual_breaks": {"source": [6], "translated": [2]},
        })
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["language_mode"], mode)
        return payload["layout"]

    def assert_language(self, text, mode):
        # Explicit line breaks are representation, not content changes.
        flattened = text.replace("\\N", "").replace("\n", "")
        for cue in CUES:
            self.assertEqual(cue["source_text"] in flattened, mode != "translated", text)
            self.assertEqual(cue["translated_text"] in flattened, mode != "original", text)

    def queue(self, kind, query="", body=None):
        status, payload = self.request("POST", self.base + f"/jobs?kind={kind}{query}", body or {})
        self.assertEqual(status, 202, payload)
        return payload["job"]

    def run_job(self, job):
        finished = self.service.run_job(job["id"])
        self.assertEqual(finished["status"], "completed", finished.get("error"))
        return self.subtitle_files[-1]

    def test_direct_formats_default_and_explicit_override_for_all_active_modes(self):
        for active in MODES:
            self.apply_mode(active)
            for fmt in ("vtt", "srt", "ass"):
                for selected in ("", "&layout=active"):
                    for explicit in (None, *MODES):
                        with self.subTest(active=active, fmt=fmt, selected=selected, explicit=explicit):
                            query = f"?format={fmt}{selected}"
                            if explicit:
                                query += f"&language={explicit}"
                            status, _, text = self.get_text(self.base + "/captions" + query)
                            self.assertEqual(status, 200, text)
                            self.assert_language(text, explicit or active)
                            if selected and (explicit or active) == active and active == "translated":
                                self.assertIn(r"譯文\N測試" if fmt == "ass" else "譯文\n測試", text)

    def test_preview_apply_inherit_active_mode_and_explicit_mode_wins(self):
        for active in MODES:
            self.apply_mode(active)
            status, preview = self.request("POST", self.base + "/subtitle-layouts/preview", {})
            self.assertEqual(status, 200, preview)
            self.assertEqual(preview["language_mode"], active)
            status, applied = self.request("POST", self.base + "/subtitle-layouts/apply", {
                "preview": preview,
            })
            self.assertEqual(status, 200, applied)
            self.assertEqual(applied["language_mode"], active)
            for explicit in MODES:
                status, preview = self.request("POST", self.base + "/subtitle-layouts/preview", {
                    "language_mode": explicit,
                    "manual_breaks": {"source": [6], "translated": [2]},
                })
                self.assertEqual(status, 200, preview)
                status, applied = self.request("POST", self.base + "/subtitle-layouts/apply", {
                    "preview": preview,
                })
                self.assertEqual(status, 200, applied)
                self.assertEqual(applied["language_mode"], explicit)
                self.assertEqual(applied["layout"]["manual_breaks"],
                                 {"source": [6], "translated": [2]})
            self.apply_mode(active)
            status, applied = self.request("POST", self.base + "/subtitle-layouts/apply", {})
            self.assertEqual(status, 200, applied)
            self.assertEqual(applied["language_mode"], active)

    def test_fixed_bundle_variants_preserve_approved_and_other_language_content(self):
        variants = {
            "transcript-original.vtt": "original", "transcript-zh.vtt": "translated",
            "transcript-bilingual.vtt": "bilingual", "transcript.srt": "bilingual",
            "transcript.ass": "bilingual",
        }
        for active in MODES:
            self.apply_mode(active)
            status, _, data = self.get_bytes(self.base + "/bundle?layout=active&kind=captions")
            self.assertEqual(status, 200)
            with zipfile.ZipFile(io.BytesIO(data)) as archive:
                for name, mode in variants.items():
                    text = archive.read("captions/" + name).decode("utf-8")
                    self.assert_language(text, mode)
                    if mode == active or active == "bilingual":
                        separator = r"\N" if name.endswith(".ass") else "\n"
                        if mode != "translated":
                            self.assertIn("source" + separator + " phrase", text)
                        if mode != "original":
                            self.assertIn("譯文" + separator + "測試", text)

    def test_subset_layout_never_replaces_an_unselected_cue(self):
        rows = store.list_segments(self.video_id, owner=OWNER)
        selected = layout_segment(rows[1], {"max_width": 2000}, translated_manual_breaks=[2])
        store.apply_subtitle_layout(self.video_id, selected, owner=OWNER)
        for fmt in ("vtt", "srt", "ass"):
            status, _, text = self.get_text(self.base + f"/captions?format={fmt}&layout=active")
            self.assertEqual(status, 200, text)
            self.assert_language(text, "bilingual")
            separator = r"\N" if fmt == "ass" else "\n"
            self.assertIn("第二" + separator + "句子", text)

    def test_sync_embed_defaults_and_overrides_use_actual_caption_content(self):
        for active in MODES:
            self.apply_mode(active)
            for fmt in ("srt", "vtt", "ass"):
                for explicit in (None, *MODES):
                    query = f"?layout=active&format={fmt}"
                    if explicit:
                        query += f"&language={explicit}"
                    status, payload = self.request("POST", self.base + "/embed-captions" + query)
                    self.assertEqual(status, 201, payload)
                    self.assertEqual(payload["language"], explicit or active)
                    self.assert_language(self.subtitle_files[-1], explicit or active)

    def test_background_export_and_embed_pin_default_and_explicit_language(self):
        for active in MODES:
            saved = self.apply_mode(active)
            for kind in ("export", "embed"):
                for explicit in (None, *MODES):
                    query = "&layout=active"
                    if explicit:
                        query += f"&language={explicit}"
                    job = self.queue(kind, query)
                    self.assertEqual(job["params"]["language"], explicit or active)
                    self.assertEqual(job["params"]["layout_snapshot"]["id"], saved["id"])
                    self.assert_language(self.run_job(job), explicit or active)

    def test_retry_pins_language_and_snapshot_across_active_mode_changes(self):
        for kind in ("export", "embed"):
            for selection in ("", "&layout=active"):
                self.apply_mode("original")
                job = self.queue(kind, selection)
                params = json.loads(json.dumps(job["params"]))
                store.update_processing_job(job["id"], {"status": "failed", "error": "retry test"})
                self.apply_mode("translated")
                retried = store.retry_processing_job(job["id"], owner=OWNER)
                self.assertEqual(retried["params"], params)
                self.assert_language(self.run_job(retried), "original")

    def test_missing_active_snapshot_stays_absent_on_retry(self):
        for kind in ("export", "embed"):
            with store.connect() as db:
                db.execute("UPDATE subtitle_layouts SET active = 0 WHERE video_id = ?", (self.video_id,))
            job = self.queue(kind, "&layout=active")
            self.assertEqual(job["params"]["language"], "bilingual")
            self.assertIsNone(job["params"]["layout_snapshot"])
            store.update_processing_job(job["id"], {"status": "failed"})
            self.apply_mode("translated")
            retried = store.retry_processing_job(job["id"], owner=OWNER)
            self.assertEqual(retried["params"], job["params"])
            self.assert_language(self.run_job(retried), "bilingual")

    def test_body_override_beats_query_and_stale_implicit_default_is_bilingual(self):
        self.apply_mode("original")
        job = self.queue("export", "&language=original", {"language": "translated"})
        self.assert_language(self.run_job(job), "translated")
        cue = store.list_segments(self.video_id, owner=OWNER)[0]
        store.update_segment(self.video_id, cue["id"], {"end_ms": 1900}, owner=OWNER)
        status, _, text = self.get_text(self.base + "/captions")
        self.assertEqual(status, 200)
        self.assert_language(text, "bilingual")

    def test_restore_previous_language_revision_restores_output_default(self):
        first = self.apply_mode("original")
        self.apply_mode("translated")
        before = store.list_segments(self.video_id, owner=OWNER)
        revision = store.subtitle_revision(self.video_id, owner=OWNER)
        status, payload = self.request("POST", self.base + "/subtitle-layouts/restore", {
            "layout_revision": first["layout_revision"],
        })
        self.assertEqual(status, 200, payload)
        self.assertEqual(payload["language_mode"], "original")
        self.assertEqual(payload["layout"]["layout_revision"], 3)
        self.assertEqual(payload["layout"]["restored_from"], first["id"])
        self.assertEqual(store.list_segments(self.video_id, owner=OWNER), before)
        self.assertEqual(store.subtitle_revision(self.video_id, owner=OWNER), revision)
        status, _, text = self.get_text(self.base + "/captions?layout=active")
        self.assertEqual(status, 200)
        self.assert_language(text, "original")


class SubtitlePersistenceContracts(StoreTestCase):
    def setUp(self):
        super().setUp()
        self.video_id = store.create_video("store contract", owner=OWNER)["id"]
        store.replace_segments(self.video_id, CUES, owner=OWNER)
        self.rows = store.list_segments(self.video_id, owner=OWNER)
        self.payload = {"language_mode": "bilingual", "layouts": [
            {**layout_segment(row).as_dict(), "ordinal": row["ordinal"]} for row in self.rows
        ]}
        self.saved = store.apply_subtitle_layout(self.video_id, self.payload, owner=OWNER)

    def state(self):
        with store.connect() as db:
            revisions = [tuple(row) for row in db.execute(
                "SELECT * FROM transcript_versions WHERE video_id = ?", (self.video_id,))]
        return (store.list_segments(self.video_id, owner=OWNER),
                store.list_subtitle_layouts(self.video_id, owner=OWNER),
                store.get_active_subtitle_layout(self.video_id, owner=OWNER),
                store.subtitle_revision(self.video_id, owner=OWNER), revisions)

    def test_save_and_apply_reject_forged_fields_without_any_writes(self):
        mutations = [
            ("cue_id", 99999), ("id", 99999), ("ordinal", 99999),
            ("start_ms", 1), ("end_ms", 1999), ("source_text", "forged"),
            ("translated_text", "forged"), ("source_lines", ["forged"]),
            ("translated_lines", ["forged"]), ("source_raw_lines", ["forged"]),
            ("source_breaks", [1]),
        ]
        invalid = []
        for field, value in mutations:
            payload = copy.deepcopy(self.payload)
            payload["layouts"][0][field] = value
            invalid.append((field, payload))
        for field in ("lines", "raw_lines", "text", "grapheme_breaks"):
            payload = copy.deepcopy(self.payload)
            payload["layouts"][0]["source"][field] = "forged" if field == "text" else ["forged"]
            invalid.append(("nested " + field, payload))
        payload = copy.deepcopy(self.payload)
        payload["selected_segment_ids"] = [row["id"] for row in self.rows]
        payload["layouts"].pop()
        invalid.append(("count", payload))
        payload = copy.deepcopy(self.payload)
        payload["layouts"] = [payload["layouts"][0]] * 2
        payload["selected_segment_ids"] = [self.rows[0]["id"]] * 2
        invalid.append(("duplicate selected id", payload))
        payload = copy.deepcopy(self.payload)
        payload["language_mode"] = "translated"
        invalid.append(("conflicting language", payload))
        for target in ("collection", "cue"):
            payload = copy.deepcopy(self.payload)
            nested = payload if target == "collection" else payload["layouts"][0]
            nested["layout_json"] = {"source_lines": ["forged"], "translated_lines": []}
            invalid.append(("nested layout_json " + target, payload))
        payload = copy.deepcopy(self.payload)
        payload["layout"] = copy.deepcopy(payload["layouts"][0])
        payload["layouts"][0]["source_lines"] = ["forged"]
        invalid.append(("invalid canonical cue with valid sibling alias", payload))
        for function in (store.save_subtitle_layout, store.apply_subtitle_layout):
            for label, payload in invalid:
                with self.subTest(function=function.__name__, field=label):
                    before = self.state()
                    with self.assertRaises(ValueError):
                        function(self.video_id, payload, owner=OWNER)
                    self.assertEqual(self.state(), before)

    def test_saved_apply_and_restore_reject_corrupted_layout_atomically(self):
        second = store.save_subtitle_layout(self.video_id, self.payload, owner=OWNER,
                                           activate=False, deduplicate=False)
        forged = copy.deepcopy(second["layout_json"])
        forged["layouts"][0]["source"]["raw_lines"] = ["forged"]
        with store.connect() as db:
            db.execute("UPDATE subtitle_layouts SET layout_json = ? WHERE id = ?",
                       (json.dumps(forged), second["id"]))
        for function in (store.apply_subtitle_layout, store.restore_subtitle_layout):
            before = self.state()
            with self.assertRaises(ValueError):
                function(self.video_id, layout_id=second["id"], owner=OWNER)
            self.assertEqual(self.state(), before)

    def test_canonical_layout_strips_unvalidated_alias_on_save_apply_and_restore(self):
        for key in (None, "wrapped-cues", "layouts", "layout_results", "results", "cues", "segments", "items"):
            with self.subTest(representation=key or "standalone"):
                canonical = copy.deepcopy(self.payload if key else self.payload["layouts"][0])
                if key == "wrapped-cues":
                    canonical["layouts"] = [{"layout": item} for item in canonical["layouts"]]
                elif key and key != "layouts":
                    canonical[key] = canonical.pop("layouts")
                canonical["metadata"] = {"review_note": "preserve supported metadata"}
                canonical["layout"] = {"cue_id": self.rows[0]["id"],
                                       "source_lines": ["FORGED source"]}
                saved = store.save_subtitle_layout(self.video_id, canonical, owner=OWNER,
                                                   activate=False, deduplicate=False)
                self.assertNotIn("layout", saved["layout_json"])
                self.assertEqual(saved["layout_json"]["metadata"], canonical["metadata"])
                for function in (store.apply_subtitle_layout, store.restore_subtitle_layout):
                    # Simulate a mixed-shape row persisted before this fix.
                    contaminated = copy.deepcopy(saved["layout_json"])
                    contaminated["layout"] = canonical["layout"]
                    with store.connect() as db:
                        db.execute("UPDATE subtitle_layouts SET layout_json = ? WHERE id = ?",
                                   (json.dumps(contaminated), saved["id"]))
                    before_count = len(store.list_subtitle_layouts(self.video_id, owner=OWNER))
                    result = function(self.video_id, layout_id=saved["id"], owner=OWNER)
                    self.assertNotIn("layout", result["layout_json"])
                    self.assertEqual(result["layout_json"]["metadata"], canonical["metadata"])
                    self.assertEqual(store.list_segments(self.video_id, owner=OWNER), self.rows)
                    if function is store.apply_subtitle_layout:
                        self.assertEqual(result["id"], saved["id"])
                        self.assertEqual(result["layout_revision"], saved["layout_revision"])
                        self.assertNotIn("layout", store.get_subtitle_layout(
                            self.video_id, saved["id"], owner=OWNER)["layout_json"])
                    else:
                        self.assertEqual(result["restored_from"], saved["id"])
                    self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)),
                                     before_count + int(function is store.restore_subtitle_layout))

    def test_player_language_settings_preserve_legacy_explicit_choices(self):
        for mode in MODES:
            with store.connect() as db:
                db.execute("UPDATE videos SET settings_json = ? WHERE id = ?",
                           (json.dumps({"caption_mode": mode}), self.video_id))
            settings = store.get_video(self.video_id, owner=OWNER)["settings"]
            self.assertEqual(settings["caption_language_override"],
                             mode if mode != "bilingual" else None)
            updated = store.update_settings(self.video_id, {"caption_mode": mode}, owner=OWNER)
            self.assertEqual(updated["settings"]["caption_language_override"], mode)
            updated = store.update_settings(self.video_id, {"caption_mode": "auto"}, owner=OWNER)
            self.assertIsNone(updated["settings"]["caption_language_override"])

    def test_nondefault_policy_and_manual_controls_round_trip(self):
        policy = LayoutPolicy(max_width=200, font_size=23, terms=("source phrase",))
        result = layout_segment(self.rows[0], policy, translated_manual_breaks=[2],
                                source_locked_ranges=[LockedRange(0, 6)])
        saved = store.apply_subtitle_layout(self.video_id, result, owner=OWNER)
        self.assertEqual(saved["translated_lines"], list(result.translated_lines))
        restored = store.restore_subtitle_layout(self.video_id, saved["id"], owner=OWNER)
        self.assertEqual(restored["source_lines"], saved["source_lines"])
        self.assertEqual(restored["manual_breaks"], saved["manual_breaks"])
        self.assertEqual(restored["locked_ranges"], saved["locked_ranges"])

    def test_per_cue_policies_and_protection_controls_are_reconstructable(self):
        results = [layout_segment(row, {"max_width": 90 + index * 30},
                                  source_protected_terms=[row["source_text"]],
                                  translated_manual_breaks=[2])
                   for index, row in enumerate(self.rows)]
        for payload in (results[0], {"layouts": [result.as_dict() for result in results]}):
            with self.subTest(collection=isinstance(payload, dict)):
                saved = store.apply_subtitle_layout(self.video_id, payload, owner=OWNER)
                restored = store.restore_subtitle_layout(self.video_id, saved["id"], owner=OWNER)
                actual = restored["layout_json"].get("layouts", [restored["layout_json"]])
                for item, result in zip(actual, results):
                    self.assertEqual(item["source_lines"], list(result.source_lines))
                    self.assertEqual(item["translated_lines"], list(result.translated_lines))

    def test_legacy_hash_does_not_reactivate_layout_for_replaced_cue_ids(self):
        with store.connect() as db:
            old_hash = store._subtitle_content_hash(db, self.video_id, include_identity=False)
            db.execute("UPDATE subtitle_layouts SET content_hash = ? WHERE id = ?",
                       (old_hash, self.saved["id"]))
            db.execute("UPDATE transcript_segments SET id = id + 100 WHERE video_id = ?",
                       (self.video_id,))
        before = self.state()
        store.initialize()
        self.assertEqual(self.state(), before)
        restored = store.restore_subtitle_layout(self.video_id, self.saved["id"], owner=OWNER)
        self.assertTrue(restored["conflict"])
        with store.connect() as db:
            self.assertFalse(store._subtitle_layout_hash_matches(db, self.video_id, self.saved))

    def legacy_manual_layout(self, controls, *, collection=False, mode="bilingual"):
        store.replace_segments(self.video_id, [{
            "start_ms": 0, "end_ms": 2000,
            "source_text": "甲乙丙丁戊己", "translated_text": "一二三四五六",
        }], owner=OWNER)
        row = store.list_segments(self.video_id, owner=OWNER)[0]
        result = layout_segment(row, {"max_width": 2000}, language_mode=mode,
                                source_manual_breaks=controls.get("source"),
                                translated_manual_breaks=controls.get("translated"))
        item = {**result.as_dict(), "ordinal": row["ordinal"]}
        saved = store.apply_subtitle_layout(
            self.video_id, {"layouts": [item], "layout_policy": {"max_width": 2000}}
            if collection else item, owner=OWNER,
        )
        legacy = copy.deepcopy(saved["layout_json"])
        for cue in legacy.get("layouts", [legacy]):
            for key in ("layout_policy", "layout_options", "manual_breaks", "locked_ranges"):
                cue.pop(key, None)
        if collection:
            legacy.update(selected_segment_ids=[row["id"]], selected_ordinals=[row["ordinal"]])
        else:
            legacy.pop("id", None)
            legacy.pop("ordinal", None)
        # v1.8.1 direct persistence turned language maps into key lists;
        # the HTTP collection path dropped those maps altogether.
        legacy_controls = [] if collection else list(controls)
        legacy.update(layout_policy={"max_width": 2000}, manual_breaks=legacy_controls,
                      locked_ranges=[])
        with store.connect() as db:
            old_hash = store._subtitle_content_hash(db, self.video_id, include_identity=False)
            legacy["content_hash"] = old_hash
            db.execute("UPDATE subtitle_layouts SET content_hash = ?, layout_json = ?, "
                       "manual_breaks = ? WHERE id = ?",
                       (old_hash, json.dumps(legacy), json.dumps(legacy_controls), saved["id"]))
        return store.get_subtitle_layout(self.video_id, saved["id"], owner=OWNER), result

    def test_legacy_language_manual_controls_upgrade_apply_and_restore(self):
        cases = [(mode, controls) for mode in MODES
                 for controls in ({"source": [2]}, {"translated": [3]},
                                  {"source": [2], "translated": [3]})]
        for collection in (False, True):
            for mode, controls in cases:
                with self.subTest(collection=collection, mode=mode, controls=controls):
                    legacy, result = self.legacy_manual_layout(controls, collection=collection, mode=mode)
                    before_rows = store.list_segments(self.video_id, owner=OWNER)
                    history_count = len(store.list_subtitle_layouts(self.video_id, owner=OWNER))
                    with store.connect() as db:
                        self.assertTrue(store._subtitle_layout_hash_matches(db, self.video_id, legacy))
                    video = store.get_video(self.video_id, owner=OWNER)
                    self.assertEqual(server._active_layout_for_language(video, OWNER)["id"], legacy["id"])
                    store.initialize()
                    upgraded = store.get_active_subtitle_layout(self.video_id, owner=OWNER)
                    self.assertEqual(upgraded["id"], legacy["id"])
                    self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), history_count)
                    with store.connect() as db:
                        self.assertEqual(upgraded["content_hash"], store._subtitle_content_hash(db, self.video_id))
                    applied = store.apply_subtitle_layout(self.video_id, layout_id=legacy["id"], owner=OWNER)
                    self.assertFalse(applied.get("conflict"), applied)
                    self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), history_count)
                    restored = store.restore_subtitle_layout(self.video_id, legacy["id"], owner=OWNER)
                    self.assertEqual(restored["restored_from"], legacy["id"])
                    self.assertGreater(restored["layout_revision"], upgraded["layout_revision"])
                    self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), history_count + 1)
                    for saved in (applied, restored):
                        self.assertFalse(saved.get("conflict"), saved)
                        cue = saved["layout_json"].get("layouts", [saved["layout_json"]])[0]
                        self.assertEqual(cue["source"]["raw_lines"], list(result.source.raw_lines))
                        self.assertEqual(cue["translated"]["raw_lines"], list(result.translated.raw_lines))
                    if controls.get("source") and mode != "translated":
                        self.assertEqual(result.source.raw_lines, ("甲乙", "丙丁戊己"))
                    if controls.get("translated") and mode != "original":
                        self.assertEqual(result.translated.raw_lines, ("一二三", "四五六"))
                    self.assertEqual(store.list_segments(self.video_id, owner=OWNER), before_rows)

    def test_legacy_manual_recovery_rejects_forgery_without_writes(self):
        for field, value in (("cue_id", 99999), ("ordinal", 99999), ("source_text", "forged"),
                             ("translated_text", "forged"), ("start_ms", 1), ("end_ms", 1999),
                             ("source_lines", ["forged"]), ("translated_lines", ["forged"]),
                             ("raw_lines", ["forged"]), ("source_breaks", [1]), ("count", [])):
            with self.subTest(field=field):
                legacy, _ = self.legacy_manual_layout({"source": [2], "translated": [3]}, collection=True)
                forged = copy.deepcopy(legacy["layout_json"])
                if field == "raw_lines":
                    forged["layouts"][0]["source"][field] = value
                elif field == "count":
                    forged["selected_segment_ids"] = [forged["layouts"][0]["id"]]
                    forged["layouts"] = value
                else:
                    forged["layouts"][0][field] = value
                with store.connect() as db:
                    db.execute("UPDATE subtitle_layouts SET layout_json = ? WHERE id = ?",
                               (json.dumps(forged), legacy["id"]))
                invalid = store.get_subtitle_layout(self.video_id, legacy["id"], owner=OWNER)
                before = self.state()
                with store.connect() as db:
                    self.assertFalse(store._subtitle_layout_hash_matches(db, self.video_id, invalid))
                store.initialize()
                self.assertEqual(self.state(), before)
                for function in (store.apply_subtitle_layout, store.restore_subtitle_layout):
                    self.assertTrue(function(self.video_id, layout_id=legacy["id"], owner=OWNER)["conflict"])
                    self.assertEqual(self.state(), before)

    def test_new_payloads_cannot_infer_missing_manual_controls(self):
        legacy, _ = self.legacy_manual_layout({"source": [2]})
        payload = copy.deepcopy(legacy["layout_json"])
        for key in ("content_hash", "base_subtitle_revision", "manual_breaks"):
            payload.pop(key, None)
        for function in (store.save_subtitle_layout, store.apply_subtitle_layout):
            before = self.state()
            with self.assertRaises(ValueError):
                function(self.video_id, payload, owner=OWNER)
            self.assertEqual(self.state(), before)

    def test_hash_includes_cue_identity_and_upgrades_valid_legacy_layouts(self):
        with store.connect() as db:
            old_hash = store._subtitle_content_hash(db, self.video_id, include_identity=False)
            current_hash = store._subtitle_content_hash(db, self.video_id)
            payload = copy.deepcopy(self.saved["layout_json"])
            payload["content_hash"] = old_hash
            # v1.8.1 cue results did not include reconstruction metadata.
            for item in payload["layouts"]:
                for key in ("layout_policy", "manual_breaks", "locked_ranges", "layout_options"):
                    item.pop(key, None)
            db.execute("UPDATE subtitle_layouts SET content_hash = ?, layout_json = ? WHERE id = ?",
                       (old_hash, json.dumps(payload), self.saved["id"]))
        self.assertNotEqual(old_hash, current_hash)
        store.initialize()
        upgraded = store.get_active_subtitle_layout(self.video_id, owner=OWNER)
        self.assertEqual(upgraded["id"], self.saved["id"])
        self.assertEqual(upgraded["content_hash"], current_hash)
        self.assertEqual(len(store.list_subtitle_layouts(self.video_id, owner=OWNER)), 1)
        self.assertFalse(store.restore_subtitle_layout(self.video_id, self.saved["id"], owner=OWNER).get("conflict"))
        with store.connect() as db:
            db.execute("UPDATE transcript_segments SET id = id + 100 WHERE video_id = ?", (self.video_id,))
            self.assertNotEqual(store._subtitle_content_hash(db, self.video_id), current_hash)
            self.assertEqual(store._subtitle_content_hash(db, self.video_id, include_identity=False), old_hash)
