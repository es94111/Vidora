"""The updater only talks to fakes here; never connect to a Docker socket."""

import copy
import http.client
import io
import json
import os
import shutil
import socket
import threading
import unittest
import uuid
from pathlib import Path
from unittest import mock
from urllib.parse import parse_qs, urlsplit

from vidora import docker_updater as updater


OLD_CONTAINER = "a" * 64
NEW_CONTAINER = "b" * 64
OLD_IMAGE = "sha256:" + "1" * 64
NEW_IMAGE = "sha256:" + "2" * 64
OTHER_IMAGE = "sha256:" + "3" * 64
TOKEN = "test_updater_token_with_at_least_32_characters"
SECRET = "database-key-must-never-be-returned"


def image_fixture(identifier, version):
    return {"Id": identifier, "Os": "linux", "Architecture": "amd64", "Variant": "",
            "Config": {"Env": ["VIDORA_VERSION=" + version, "VIDORA_BUILD_COMMIT=" + version + "-commit"],
                       "Labels": {"org.opencontainers.image.version": "main"}},
            "RepoTags": ["es94111/vidora:latest"],
            "RepoDigests": ["es94111/vidora@" + identifier]}


def container_fixture():
    return {
        "Id": OLD_CONTAINER, "Name": "/vidora", "Image": OLD_IMAGE,
        "Config": {
            "Image": "es94111/vidora:latest", "Hostname": "deployment-host", "Domainname": "",
            "User": "vidora", "WorkingDir": "/app", "Cmd": ["python", "run.py"], "Entrypoint": None,
            "Env": ["VIDORA_DATA_DIR=/data", "VIDORA_DATABASE_KEY=" + SECRET,
                    "VIDORA_SESSION_SECRET=session-secret", "VIDORA_VERSION=1.0.0",
                    "VIDORA_BUILD_COMMIT=old-commit", "VIDORA_PORT=8000"],
            "Healthcheck": {"Test": ["CMD", "python", "health.py"], "Interval": 1000000000,
                            "Timeout": 5000000000, "Retries": 3, "StartPeriod": 1000000000},
            "Labels": {"com.docker.compose.project": "vidora", "com.docker.compose.service": "web",
                       "com.docker.compose.config-hash": "compose-hash", "custom": "retained"},
            "Volumes": {"/data": {}}, "ExposedPorts": {"8000/tcp": {}}, "StopSignal": "SIGTERM",
            "StopTimeout": 30, "Tty": False, "OpenStdin": False, "OnBuild": ["ignored"]},
        "HostConfig": {
            "Binds": ["/srv/vidora:/data:rw"], "NetworkMode": "webnet",
            "PortBindings": {"8000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "8000"}]},
            "RestartPolicy": {"Name": "unless-stopped", "MaximumRetryCount": 0},
            "AutoRemove": False, "ReadonlyRootfs": True, "CapDrop": ["ALL"],
            "SecurityOpt": ["no-new-privileges:true"], "Memory": 1073741824, "NanoCpus": 1000000000,
            "ExtraHosts": ["example:127.0.0.2"], "Tmpfs": {"/run": "rw,noexec,size=16m"},
            "LogConfig": {"Type": "json-file", "Config": {"max-size": "10m"}},
            "MaskedPaths": ["/proc/keys"], "ReadonlyPaths": ["/proc/sys"], "UnknownComputed": "strip"},
        "Mounts": [{"Type": "bind", "Source": "/srv/vidora", "Destination": "/data", "RW": True,
                    "Propagation": "rprivate"}],
        "NetworkSettings": {"Networks": {
            "webnet": {"IPAMConfig": {"IPv4Address": "172.22.0.10", "IPv6Address": "fd00::10"},
                       "Aliases": ["vidora", "web", OLD_CONTAINER[:12]], "NetworkID": "computed-network",
                       "EndpointID": "computed-endpoint", "Gateway": "172.22.0.1", "IPAddress": "172.22.0.10",
                       "IPPrefixLen": 16, "MacAddress": "02:42:ac:16:00:0a",
                       "DNSNames": ["computed-name"], "DriverOpts": {"example": "value"}},
            "private": {"IPAMConfig": None, "Aliases": ["web-private"], "Gateway": "172.23.0.1",
                        "IPAddress": "172.23.0.10"}}},
        "State": {"Running": True, "Status": "running", "Paused": False, "Restarting": False,
                  "Dead": False, "Health": {"Status": "healthy"}},
    }


class FakeEngine:
    def __init__(self):
        self.original = container_fixture()
        self.containers = {OLD_CONTAINER: copy.deepcopy(self.original)}
        self.images = {OLD_IMAGE: image_fixture(OLD_IMAGE, "1.0.0"), NEW_IMAGE: image_fixture(NEW_IMAGE, "2.0.0")}
        self.latest_id = NEW_IMAGE
        self.calls = []
        self.failures = set()
        self.new_health = ["starting", "healthy"]
        self.old_health = ["healthy"]
        self.pull_started = threading.Event()
        self.pull_release = None
        self.created_specification = None
        self.created_platform = None
        self.on_pull = None
        self.single_network_create_only = False

    def _call(self, name, *args):
        self.calls.append((name,) + args)
        if name in self.failures or (args and name + ":" + str(args[0]) in self.failures):
            raise updater.EngineError(500)

    def _resolve(self, identifier):
        for container in self.containers.values():
            if identifier in {container["Id"], container["Name"].lstrip("/")}:
                return container
        raise updater.EngineError(404)

    def inspect_container(self, identifier):
        self._call("inspect_container", identifier)
        container = self._resolve(identifier)
        if container["State"]["Running"]:
            statuses = self.new_health if container["Id"] == NEW_CONTAINER else self.old_health
            if statuses:
                health = statuses[0]
                if len(statuses) > 1:
                    statuses.pop(0)
                container["State"]["Health"] = {"Status": health}
                if health == "exited":
                    container["State"].update(Running=False, Status="exited")
                self.calls.append(("health", container["Id"], health))
        return copy.deepcopy(container)

    def inspect_image(self, identifier):
        self._call("inspect_image", identifier)
        if not identifier.startswith("sha256:"):
            identifier = self.latest_id
        if identifier not in self.images:
            raise updater.EngineError(404)
        return copy.deepcopy(self.images[identifier])

    def pull_image(self, image, platform):
        self._call("pull", image, platform)
        self.pull_started.set()
        if self.pull_release is not None and not self.pull_release.wait(5):
            raise updater.EngineError()
        if self.on_pull:
            self.on_pull()

    def stop_container(self, identifier, timeout=30):
        self._call("stop", identifier, timeout)
        self._resolve(identifier)["State"].update(Running=False, Status="exited")

    def rename_container(self, identifier, name):
        self._call("rename", identifier, name)
        if any(c["Name"] == "/" + name and c["Id"] != identifier for c in self.containers.values()):
            raise updater.EngineError(409)
        self._resolve(identifier)["Name"] = "/" + name

    def create_container(self, name, specification, platform):
        self._call("create", name)
        if self.single_network_create_only and len(specification.get("NetworkingConfig", {}).get("EndpointsConfig", {})) > 1:
            raise updater.EngineError(400)
        self.created_specification = copy.deepcopy(specification)
        self.created_platform = platform
        container = copy.deepcopy(self.original)
        container.update(Id=NEW_CONTAINER, Name="/" + name, Image=specification["Image"])
        container["Config"] = {key: copy.deepcopy(value) for key, value in specification.items()
                               if key not in {"HostConfig", "NetworkingConfig"}}
        container["HostConfig"] = copy.deepcopy(specification["HostConfig"])
        container["NetworkSettings"] = {"Networks": copy.deepcopy(specification.get(
            "NetworkingConfig", {}).get("EndpointsConfig", {}))}
        container["State"].update(Running=False, Status="created")
        self.containers[NEW_CONTAINER] = container
        return NEW_CONTAINER

    def start_container(self, identifier):
        self._call("start", identifier)
        self._resolve(identifier)["State"].update(Running=True, Status="running")

    def remove_container(self, identifier, force=False):
        self._call("remove", identifier, force)
        container = self._resolve(identifier)
        if container["State"]["Running"] and not force:
            raise updater.EngineError(409)
        del self.containers[container["Id"]]

    def disconnect_network(self, network, identifier):
        self._call("disconnect", network, identifier)
        self._resolve(identifier)["NetworkSettings"]["Networks"].pop(network, None)

    def connect_network(self, network, identifier, endpoint):
        self._call("connect", network, identifier, copy.deepcopy(endpoint))
        self._resolve(identifier)["NetworkSettings"]["Networks"][network] = copy.deepcopy(endpoint)


class UpdaterTestCase(unittest.TestCase):
    def setUp(self):
        self.root = Path(__file__).resolve().parents[1] / (".test-docker-updater-" + uuid.uuid4().hex)
        self.root.mkdir(mode=0o700)
        self.addCleanup(shutil.rmtree, self.root)
        self.engine = FakeEngine()
        self.settings = updater.Settings(token=TOKEN, state_dir=str(self.root), self_hostname="updater-only")
        self.service = self.make_service()

    def make_service(self, **kwargs):
        return updater.Updater(self.settings, self.engine, sleep=lambda seconds: None, **kwargs)

    def finish(self, service=None):
        service = service or self.service
        if service._thread:
            service._thread.join(3)
            self.assertFalse(service._thread.is_alive(), "updater worker did not finish")
        return service.status()

    def check(self):
        response = self.service.begin_check()
        self.assertEqual(response["phase"], "checking")
        return self.finish()

    def update(self):
        self.service.begin_update(NEW_IMAGE)
        return self.finish()

    def assert_untouched(self):
        self.assertFalse(any(call[0] in {"stop", "rename", "create", "remove", "disconnect", "connect", "start"}
                             for call in self.engine.calls))
        self.assertEqual(self.engine.containers[OLD_CONTAINER]["Name"], "/vidora")
        self.assertTrue(self.engine.containers[OLD_CONTAINER]["State"]["Running"])

    def assert_rolled_back(self):
        status = self.service.status()
        self.assertEqual(status["phase"], "rolled_back", status)
        self.assertFalse(status["can_update"])
        self.assertNotIn(NEW_CONTAINER, self.engine.containers)
        old = self.engine.containers[OLD_CONTAINER]
        self.assertEqual(old["Name"], "/vidora")
        self.assertTrue(old["State"]["Running"])
        self.assertEqual(set(old["NetworkSettings"]["Networks"]), {"webnet", "private"})
        self.assertEqual(old["NetworkSettings"]["Networks"]["webnet"]["IPAMConfig"]["IPv4Address"], "172.22.0.10")
        self.assertNotIn(("remove", OLD_CONTAINER, False), self.engine.calls)


class ConfigurationTests(unittest.TestCase):
    def test_token_is_required_strict_and_not_in_repr(self):
        for token in ("", "short", "a" * 31, "a" * 257, "a" * 32 + "\n", "a" * 32 + ":"):
            with self.subTest(token_length=len(token)), self.assertRaises(ValueError):
                updater.Settings(token=token)
        self.assertNotIn(TOKEN, repr(updater.Settings(token=TOKEN)))
        with mock.patch.dict(os.environ, {}, clear=True), self.assertRaises(ValueError):
            updater.Settings.from_environment()

    def test_explicit_tag_and_registry_port(self):
        self.assertEqual(updater.split_image("registry.example:5000/team/vidora:latest"),
                         ("registry.example:5000/team/vidora", "latest"))
        for image in ("vidora", "registry.example:5000/team/vidora", "x@sha256:123", "x:latest;cmd",
                      "https://registry/team:latest", "../vidora:latest", "UPPER/repo:latest", "x:latest\n"):
            with self.subTest(image=image), self.assertRaises(ValueError):
                updater.split_image(image)

    def test_image_version_prefers_release_environment_over_main_label(self):
        image = image_fixture(NEW_IMAGE, "1.2.3")
        self.assertEqual(updater.image_version(image), "1.2.3")
        image["Config"]["Env"] = ["VIDORA_VERSION="]
        self.assertEqual(updater.image_version(image), "main")
        image["Config"]["Labels"] = {}
        self.assertIsNone(updater.image_version(image))

    def test_platform_includes_variant(self):
        image = image_fixture(NEW_IMAGE, "2")
        image.update(Architecture="arm", Variant="v7")
        self.assertEqual(updater.image_platform(image), "linux/arm/v7")


class OperationTests(UpdaterTestCase):
    def test_check_equal_images_compares_ids_and_never_stops_container(self):
        self.engine.latest_id = OLD_IMAGE
        status = self.check()
        self.assertEqual(status["phase"], "current")
        self.assertFalse(status["can_update"])
        self.assertEqual(status["current_image_id"], OLD_IMAGE)
        self.assertEqual(status["latest_image_id"], OLD_IMAGE)
        self.assertEqual(status["current_version"], "1.0.0")
        self.assertTrue(status["checked_at"].endswith("Z"))
        self.assert_untouched()

    def test_check_different_image_is_available_with_no_private_fields(self):
        status = self.check()
        self.assertEqual(status["phase"], "available")
        self.assertTrue(status["can_update"])
        self.assertEqual(status["latest_image_id"], NEW_IMAGE)
        self.assertEqual(status["latest_version"], "2.0.0")
        self.assertEqual(set(status), set(updater.empty_status()))
        self.assertNotIn(SECRET, json.dumps(status))
        self.assertNotIn("Config", json.dumps(status))
        self.assert_untouched()

    def test_state_is_saved_before_worker_and_concurrent_requests_conflict(self):
        self.engine.pull_release = threading.Event()
        try:
            initial = self.service.begin_check()
            self.assertTrue(self.engine.pull_started.wait(1))
            saved = json.loads((self.root / "status.json").read_text())
            self.assertEqual(initial["operation_id"], saved["status"]["operation_id"])
            self.assertEqual(saved["status"]["phase"], "checking")
            for method in (self.service.begin_check, lambda: self.service.begin_update(NEW_IMAGE)):
                with self.assertRaises(updater.RequestFailure) as raised:
                    method()
                self.assertEqual(raised.exception.status, 409)
            self.assertEqual(self.service.status()["phase"], "checking")
        finally:
            self.engine.pull_release.set()
            self.finish()

    def test_pull_failure_does_not_stop_or_rename_and_does_not_leak_errors(self):
        self.engine.failures.add("pull")
        status = self.check()
        self.assertEqual(status["phase"], "failed")
        self.assertIn("無法下載", status["message"])
        self.assertNotIn(SECRET, json.dumps(status))
        self.assert_untouched()

    def test_update_requires_a_current_check_and_expected_image(self):
        for expected in (None, NEW_IMAGE, "latest"):
            with self.assertRaises(updater.RequestFailure):
                self.service.begin_update(expected)
        self.check()
        with self.assertRaises(updater.RequestFailure) as raised:
            self.service.begin_update(OTHER_IMAGE)
        self.assertEqual(raised.exception.status, 409)
        self.assert_untouched()

    def test_changed_local_tag_or_target_settings_fail_before_downtime(self):
        self.check()
        self.engine.latest_id = OLD_IMAGE
        self.assertEqual(self.update()["phase"], "failed")
        self.assert_untouched()
        self.engine.latest_id = NEW_IMAGE
        self.check()
        self.engine.containers[OLD_CONTAINER]["HostConfig"]["Memory"] = 1234
        self.assertEqual(self.update()["phase"], "failed")
        self.assert_untouched()

    def test_target_replaced_during_pull_invalidates_check(self):
        self.engine.on_pull = lambda: self.engine.containers[OLD_CONTAINER].update(Image=NEW_IMAGE)
        status = self.check()
        self.assertEqual(status["phase"], "failed")
        self.assertFalse(status["can_update"])
        self.assert_untouched()

    def test_invalid_target_and_unsupported_states_are_rejected_before_stop(self):
        mutations = [
            lambda c: c["State"].update(Paused=True),
            lambda c: c["State"].update(Running=False, Status="exited"),
            lambda c: c["HostConfig"].update(NetworkMode="container:someone"),
            lambda c: c["HostConfig"].update(AutoRemove=True),
            lambda c: c["HostConfig"].update(VolumesFrom=["other"]),
            lambda c: c["Config"].update(Cmd=["python", "-m", "vidora.docker_updater"]),
            lambda c: c["Config"].update(Healthcheck={"Test": ["NONE"]}),
            lambda c: c["Config"]["Labels"].update({"com.docker.swarm.service.name": "web"}),
        ]
        for mutate in mutations:
            with self.subTest(mutation=mutate):
                self.engine.containers[OLD_CONTAINER] = container_fixture()
                mutate(self.engine.containers[OLD_CONTAINER])
                original_state = copy.deepcopy(self.engine.containers[OLD_CONTAINER])
                self.assertEqual(self.check()["phase"], "failed")
                self.assertFalse(any(call[0] in {"stop", "rename", "create", "remove", "disconnect", "connect", "start"}
                                     for call in self.engine.calls))
                self.assertEqual(self.engine.containers[OLD_CONTAINER], original_state)

    def test_wrong_repository_and_self_container_are_rejected(self):
        container = self.engine.containers[OLD_CONTAINER]
        container["Config"]["Image"] = "other/repo:latest"
        self.engine.images[OLD_IMAGE]["RepoTags"] = ["other/repo:latest"]
        self.engine.images[OLD_IMAGE]["RepoDigests"] = []
        self.assertEqual(self.check()["phase"], "failed")
        self.assert_untouched()
        settings = updater.Settings(token=TOKEN, state_dir=str(self.root), self_hostname=OLD_CONTAINER[:12])
        service = updater.Updater(settings, self.engine, sleep=lambda seconds: None)
        service.begin_check()
        self.assertEqual(self.finish(service)["phase"], "failed")
        self.assert_untouched()

    def test_no_persistent_or_readonly_or_tmpfs_data_is_rejected(self):
        for mounts in ([], [{"Type": "tmpfs", "Destination": "/data", "RW": True}],
                       [{"Type": "bind", "Source": "/data", "Destination": "/data", "RW": False}],
                       [{"Type": "bind", "Source": "/data", "Destination": "/other", "RW": True}]):
            with self.subTest(mounts=mounts):
                self.engine.containers[OLD_CONTAINER]["Mounts"] = mounts
                self.assertEqual(self.check()["phase"], "failed")
                self.assert_untouched()

    def test_changed_data_mount_after_check_fails_before_stop(self):
        self.check()
        self.engine.containers[OLD_CONTAINER]["Mounts"] = []
        self.assertEqual(self.update()["phase"], "failed")
        self.assert_untouched()

    def test_success_preserves_settings_and_waits_healthy_before_removing_backup(self):
        self.check()
        status = self.update()
        self.assertEqual(status["phase"], "succeeded", status)
        self.assertEqual(status["current_image_id"], NEW_IMAGE)
        self.assertEqual(status["current_version"], "2.0.0")
        self.assertNotIn(OLD_CONTAINER, self.engine.containers)
        self.assertEqual(sum(call[0] == "pull" for call in self.engine.calls), 1, "update must not repull")
        specification = self.engine.created_specification
        self.assertEqual(specification["Image"], NEW_IMAGE)
        for key in ("Cmd", "Entrypoint", "User", "WorkingDir", "Healthcheck", "StopSignal", "StopTimeout", "Volumes"):
            self.assertEqual(specification[key], self.engine.original["Config"][key])
        for key, value in self.engine.original["Config"]["Labels"].items():
            self.assertEqual(specification["Labels"][key], value)
        self.assertEqual(specification["Labels"][updater.OPERATION_LABEL], status["operation_id"])
        host = specification["HostConfig"]
        for key in ("Binds", "PortBindings", "RestartPolicy", "CapDrop", "SecurityOpt", "ReadonlyRootfs",
                    "ExtraHosts", "Tmpfs", "Memory", "NanoCpus", "LogConfig"):
            self.assertEqual(host[key], self.engine.original["HostConfig"][key])
        self.assertNotIn("UnknownComputed", host)
        self.assertNotIn("OnBuild", specification)
        self.assertEqual(set(specification["NetworkingConfig"]["EndpointsConfig"]), {"webnet"})
        networks = self.engine.containers[NEW_CONTAINER]["NetworkSettings"]["Networks"]
        self.assertEqual(networks["webnet"]["Aliases"], ["vidora", "web"])
        self.assertEqual(networks["webnet"]["IPAMConfig"], {"IPv4Address": "172.22.0.10", "IPv6Address": "fd00::10"})
        self.assertEqual(networks["private"]["Aliases"], ["web-private"])
        self.assertFalse(set(networks["webnet"]) & {"Gateway", "IPAddress", "NetworkID", "EndpointID", "MacAddress", "DNSNames"})
        healthy_index = self.engine.calls.index(("health", NEW_CONTAINER, "healthy"))
        removed_index = self.engine.calls.index(("remove", OLD_CONTAINER, False))
        self.assertLess(healthy_index, removed_index)
        self.assertTrue(any(call == ("health", NEW_CONTAINER, "starting") for call in self.engine.calls))
        self.assertEqual(self.engine.created_platform, "linux/amd64")
        created_index = self.engine.calls.index(("create", "vidora"))
        for network in ("webnet", "private"):
            self.assertLess(self.engine.calls.index(("disconnect", network, OLD_CONTAINER)), created_index)
        self.assertIn(("pull", "es94111/vidora:latest", "linux/amd64"), self.engine.calls)
        self.assertNotIn(SECRET, json.dumps(status))
        self.assertNotIn(SECRET, (self.root / "status.json").read_text())

    def test_older_engine_attaches_secondary_network_before_start_and_honors_grace_period(self):
        self.engine.single_network_create_only = True
        self.engine.containers[OLD_CONTAINER]["Config"]["StopTimeout"] = 60
        self.check()
        self.assertEqual(self.update()["phase"], "succeeded")
        connected = ("connect", "private", NEW_CONTAINER, {"IPAMConfig": None, "Aliases": ["web-private"]})
        self.assertIn(connected, self.engine.calls)
        self.assertLess(self.engine.calls.index(connected), self.engine.calls.index(("start", NEW_CONTAINER)))
        self.assertIn(("stop", OLD_CONTAINER, 60), self.engine.calls)

    def test_primary_network_selected_by_id_is_attached_during_creation(self):
        self.engine.single_network_create_only = True
        old = self.engine.containers[OLD_CONTAINER]
        old["HostConfig"]["NetworkMode"] = "d" * 64
        old["NetworkSettings"]["Networks"]["private"]["NetworkID"] = "d" * 64
        self.check()
        self.assertEqual(self.update()["phase"], "succeeded")
        self.assertEqual(set(self.engine.created_specification["NetworkingConfig"]["EndpointsConfig"]), {"private"})
        self.assertEqual(set(self.engine.containers[NEW_CONTAINER]["NetworkSettings"]["Networks"]), {"webnet", "private"})

    def test_secondary_network_failure_restores_original_networks(self):
        self.check()
        connect = self.engine.connect_network

        def fail_replacement(network, identifier, endpoint):
            if identifier == NEW_CONTAINER:
                raise updater.EngineError(500)
            return connect(network, identifier, endpoint)

        self.engine.connect_network = fail_replacement
        self.update()
        self.assert_rolled_back()

    def test_cleanup_failure_does_not_roll_back_a_committed_healthy_container(self):
        self.check()
        self.engine.failures.add("remove:" + OLD_CONTAINER)
        status = self.update()
        self.assertEqual(status["phase"], "succeeded", status)
        self.assertEqual(status["current_image_id"], NEW_IMAGE)
        self.assertIn("清理未確認", status["message"])
        self.assertTrue(self.engine.containers[NEW_CONTAINER]["State"]["Running"])
        self.assertFalse(self.engine.containers[OLD_CONTAINER]["State"]["Running"])
        self.assertNotIn(("stop", NEW_CONTAINER, 10), self.engine.calls)
        self.assertFalse(self.service._blocked)
        self.assertIsNone(json.loads((self.root / "status.json").read_text())["transaction"])

    def test_cleanup_does_not_delete_a_backup_changed_by_an_operator(self):
        self.check()
        stage = self.service._stage

        def renamed_backup(value):
            stage(value)
            if value == "healthy":
                self.engine.containers[OLD_CONTAINER]["Name"] = "/operator-retained"

        self.service._stage = renamed_backup
        status = self.update()
        self.assertEqual(status["phase"], "succeeded", status)
        self.assertIn("清理未確認", status["message"])
        self.assertNotIn(("remove", OLD_CONTAINER, False), self.engine.calls)
        self.assertTrue(self.engine.containers[NEW_CONTAINER]["State"]["Running"])

    def test_lost_backup_delete_response_keeps_healthy_replacement_available(self):
        self.check()
        remove = self.engine.remove_container

        def lost_response(identifier, force=False):
            remove(identifier, force=force)
            raise updater.EngineError()

        self.engine.remove_container = lost_response
        self.assertEqual(self.update()["phase"], "succeeded")
        self.assertNotIn(OLD_CONTAINER, self.engine.containers)
        self.assertTrue(self.engine.containers[NEW_CONTAINER]["State"]["Running"])
        self.assertFalse(self.service._blocked)

    def test_followup_check_recognizes_pinned_image_by_repository_digest(self):
        self.check()
        self.update()
        self.engine.images[NEW_IMAGE]["RepoTags"] = []
        self.engine.images[OTHER_IMAGE] = image_fixture(OTHER_IMAGE, "3.0.0")
        self.engine.latest_id = OTHER_IMAGE
        status = self.check()
        self.assertEqual(status["phase"], "available")
        self.assertEqual(status["current_image_id"], NEW_IMAGE)
        self.assertEqual(status["latest_image_id"], OTHER_IMAGE)

    def test_image_owned_version_and_commit_are_refreshed_not_deployment_secrets(self):
        self.check()
        self.update()
        old_env = dict(entry.split("=", 1) for entry in self.engine.original["Config"]["Env"])
        new_env = dict(entry.split("=", 1) for entry in self.engine.created_specification["Env"])
        self.assertEqual(new_env["VIDORA_VERSION"], "2.0.0")
        self.assertEqual(new_env["VIDORA_BUILD_COMMIT"], "2.0.0-commit")
        for key in old_env.keys() - {"VIDORA_VERSION", "VIDORA_BUILD_COMMIT"}:
            self.assertEqual(old_env[key], new_env[key])

    def test_missing_new_image_metadata_drops_old_inherited_values(self):
        self.engine.images[NEW_IMAGE]["Config"]["Env"] = ["UNRELATED=do-not-copy"]
        self.check()
        self.update()
        env = self.engine.created_specification["Env"]
        self.assertFalse(any(entry.startswith(("VIDORA_VERSION=", "VIDORA_BUILD_COMMIT=", "UNRELATED=")) for entry in env))
        self.assertIn("VIDORA_DATABASE_KEY=" + SECRET, env)

    def test_named_volume_and_anonymous_volume_actual_name_are_preserved(self):
        for name, binding in (("vidora_data", "vidora_data:/data:rw"), ("9" * 64, "/data"),
                              ("8" * 64, "/data:rw"), ("7" * 64, None)):
            with self.subTest(name=name, binding=binding):
                container = container_fixture()
                container["Mounts"] = [{"Type": "volume", "Name": name, "Source": "/var/lib/docker/volumes/" + name,
                                        "Destination": "/data", "RW": True}]
                container["HostConfig"]["Binds"] = [binding] if binding else []
                specification = updater.replacement_specification(container, NEW_IMAGE, str(uuid.uuid4()))
                host = specification["HostConfig"]
                if binding:
                    self.assertEqual(host["Binds"], [name + ":/data:rw"] if binding != "/data" else [name + ":/data"])
                else:
                    self.assertEqual(host["Mounts"], [{"Type": "volume", "Source": name, "Target": "/data", "ReadOnly": False}])
                self.assertNotIn("/var/lib/docker", json.dumps(host))

    def test_explicit_volume_mount_retains_options_and_reuses_existing_volume(self):
        container = container_fixture()
        container["HostConfig"]["Binds"] = []
        container["HostConfig"]["Mounts"] = [{"Type": "volume", "Source": "", "Target": "/data", "ReadOnly": False,
                                               "VolumeOptions": {"NoCopy": True, "DriverConfig": {"Name": "local"}},
                                               "Computed": "strip"}]
        container["Mounts"] = [{"Type": "volume", "Name": "existing-anonymous", "Destination": "/data", "RW": True}]
        spec = updater.replacement_specification(container, NEW_IMAGE, str(uuid.uuid4()))
        mount = spec["HostConfig"]["Mounts"][0]
        self.assertEqual(mount["Source"], "existing-anonymous")
        self.assertEqual(mount["VolumeOptions"], {"NoCopy": True, "DriverConfig": {"Name": "local"}})
        self.assertNotIn("Computed", mount)

    def test_persistent_ancestor_bind_mount_is_allowed(self):
        container = container_fixture()
        container["Config"]["Env"].append("OTHER=value")
        container["Config"]["Env"][0] = "VIDORA_DATA_DIR=/data/vidora"
        updater.replacement_specification(container, NEW_IMAGE, str(uuid.uuid4()))

    def test_architecture_is_pulled_and_checked_without_using_host_architecture(self):
        for image in self.engine.images.values():
            image.update(Architecture="arm", Variant="v7")
        self.check()
        self.update()
        self.assertIn(("pull", "es94111/vidora:latest", "linux/arm/v7"), self.engine.calls)
        self.assertEqual(self.engine.created_platform, "linux/arm/v7")

    def test_wrong_pulled_platform_is_rejected(self):
        self.engine.images[NEW_IMAGE]["Architecture"] = "arm64"
        self.assertEqual(self.check()["phase"], "failed")
        self.assert_untouched()

    def test_healthcheck_failure_and_create_and_start_failure_restore_original(self):
        for failure in ("health", "create", "start:" + NEW_CONTAINER, "disconnect:webnet", "disconnect:private", "rename:" + OLD_CONTAINER):
            with self.subTest(failure=failure):
                self.engine = FakeEngine()
                self.service.engine = self.engine
                self.check()
                if failure == "health":
                    self.engine.new_health = ["unhealthy"]
                else:
                    self.engine.failures.add(failure)
                self.update()
                self.assert_rolled_back()

    def test_health_timeout_rolls_back(self):
        self.check()
        self.engine.new_health = ["starting"]
        ticks = iter([0, updater.HEALTH_TIMEOUT + 1, 0])
        self.service._monotonic = lambda: next(ticks, 0)
        self.update()
        self.assert_rolled_back()

    def test_exited_replacement_rolls_back(self):
        self.check()
        self.engine.new_health = ["exited"]
        self.update()
        self.assert_rolled_back()

    def test_unhealthy_original_after_rollback_is_not_reported_as_restored(self):
        self.check()
        self.engine.new_health = ["unhealthy"]
        original_start = self.engine.start_container

        def start(identifier):
            original_start(identifier)
            if identifier == OLD_CONTAINER:
                self.engine.old_health = ["unhealthy"]

        self.engine.start_container = start
        status = self.update()
        self.assertEqual(status["phase"], "failed")
        self.assertIn("管理者", status["message"])
        self.assertNotIn("已還原", status["message"])

    def test_lost_create_response_rolls_back_owned_replacement(self):
        self.check()
        original_create = self.engine.create_container

        def create(*args, **kwargs):
            original_create(*args, **kwargs)
            raise updater.EngineError()

        self.engine.create_container = create
        self.update()
        self.assert_rolled_back()

    def test_rollback_failure_reports_operator_action_and_blocks_more_operations(self):
        self.check()
        self.engine.new_health = ["unhealthy"]
        self.engine.failures.add("start:" + OLD_CONTAINER)
        status = self.update()
        self.assertEqual(status["phase"], "failed")
        self.assertIn("管理者", status["message"])
        self.assertNotIn("已還原", status["message"])
        self.assertFalse(status["can_update"])
        self.assertIn(OLD_CONTAINER, self.engine.containers)
        with self.assertRaises(updater.RequestFailure) as raised:
            self.service.begin_check()
        self.assertEqual(raised.exception.status, 503)
        saved = json.loads((self.root / "status.json").read_text())
        self.assertTrue(saved["recovery_required"])
        self.assertIsNotNone(saved["transaction"])
        self.assertNotIn(SECRET, json.dumps(saved))

    def test_another_container_claiming_the_name_is_not_deleted_during_rollback(self):
        self.check()
        original_create = self.engine.create_container

        def interrupted_create(*args, **kwargs):
            original_create(*args, **kwargs)
            self.engine.containers[NEW_CONTAINER]["Config"]["Labels"].pop(updater.OPERATION_LABEL)
            raise updater.EngineError()

        self.engine.create_container = interrupted_create
        status = self.update()
        self.assertEqual(status["phase"], "failed")
        self.assertIn(NEW_CONTAINER, self.engine.containers)
        self.assertFalse(any(call[0] == "remove" for call in self.engine.calls))


class PersistenceTests(UpdaterTestCase):
    def test_status_is_atomic_private_and_available_check_survives_restart(self):
        status = self.check()
        state = self.root / "status.json"
        self.assertEqual(state.stat().st_mode & 0o777, 0o600)
        self.assertEqual(list(self.root.glob(".status-*")), [])
        restored = self.make_service()
        self.assertEqual(restored.status(), status)
        restored.begin_update(NEW_IMAGE)
        self.assertEqual(self.finish(restored)["phase"], "succeeded")

    def test_interrupted_check_is_not_left_running_forever(self):
        saved = json.loads((self.root / "status.json").read_text())
        saved["status"].update(phase="checking", operation_id=str(uuid.uuid4()))
        (self.root / "status.json").write_text(json.dumps(saved))
        restored = self.make_service()
        self.assertEqual(restored.status()["phase"], "failed")
        self.assertIn("中斷", restored.status()["message"])
        restored.begin_check()
        self.assertEqual(self.finish(restored)["phase"], "available")

    def interrupted_transaction(self, stage="started", new_id=NEW_CONTAINER):
        operation_id = str(uuid.uuid4())
        transaction = {"operation_id": operation_id, "old_id": OLD_CONTAINER, "old_image_id": OLD_IMAGE,
                       "image_id": NEW_IMAGE, "original_name": "vidora",
                       "backup_name": "vidora-vidora-backup-" + operation_id.replace("-", ""),
                       "new_id": new_id, "endpoints": updater.network_endpoints(self.engine.original), "stage": stage}
        old = self.engine.containers[OLD_CONTAINER]
        old["Name"] = "/" + transaction["backup_name"]
        old["State"].update(Running=False, Status="exited")
        old["NetworkSettings"]["Networks"] = {}
        specification = updater.replacement_specification(self.engine.original, NEW_IMAGE, operation_id)
        self.engine.create_container("vidora", specification, platform="linux/amd64")
        self.engine.start_container(NEW_CONTAINER)
        saved = json.loads((self.root / "status.json").read_text())
        saved["status"].update(phase="restarting", operation_id=operation_id, latest_image_id=NEW_IMAGE, latest_version="2.0.0")
        saved["transaction"] = transaction
        (self.root / "status.json").write_text(json.dumps(saved))
        return transaction

    def test_interrupted_update_restores_backup_and_networks(self):
        self.interrupted_transaction()
        self.service = self.make_service()
        self.finish()
        self.assert_rolled_back()
        self.assertIsNone(json.loads((self.root / "status.json").read_text())["transaction"])

    def test_lost_create_response_is_recovered_by_operation_label(self):
        self.interrupted_transaction(stage="detached", new_id=None)
        self.service = self.make_service()
        self.finish()
        self.assert_rolled_back()

    def test_restart_after_healthy_commit_finishes_cleanup_not_rollback(self):
        self.interrupted_transaction(stage="healthy")
        self.engine.new_health = ["healthy"]
        restored = self.make_service()
        status = self.finish(restored)
        self.assertEqual(status["phase"], "succeeded")
        self.assertEqual(status["current_image_id"], NEW_IMAGE)
        self.assertNotIn(OLD_CONTAINER, self.engine.containers)
        self.assertIn(NEW_CONTAINER, self.engine.containers)

    def test_restart_after_backup_removal_finishes_committed_update(self):
        self.interrupted_transaction(stage="healthy")
        del self.engine.containers[OLD_CONTAINER]
        self.engine.new_health = ["healthy"]
        restored = self.make_service()
        self.assertEqual(self.finish(restored)["phase"], "succeeded")

    def test_recovered_healthy_commit_does_not_roll_back_on_cleanup_error(self):
        self.interrupted_transaction(stage="healthy")
        self.engine.new_health = ["healthy"]
        self.engine.failures.add("remove:" + OLD_CONTAINER)
        restored = self.make_service()
        status = self.finish(restored)
        self.assertEqual(status["phase"], "succeeded", status)
        self.assertTrue(self.engine.containers[NEW_CONTAINER]["State"]["Running"])
        self.assertIn(OLD_CONTAINER, self.engine.containers)
        self.assertFalse(restored._blocked)

    def test_missing_backup_reports_failed_recovery_honestly(self):
        self.interrupted_transaction()
        del self.engine.containers[OLD_CONTAINER]
        restored = self.make_service()
        status = self.finish(restored)
        self.assertEqual(status["phase"], "failed")
        self.assertIn("管理者", status["message"])
        self.assertIn(NEW_CONTAINER, self.engine.containers)

    def test_corrupt_state_blocks_updates_without_docker_access(self):
        (self.root / "status.json").write_text("{corrupt")
        self.engine.calls.clear()
        restored = self.make_service()
        self.assertEqual(restored.status()["phase"], "failed")
        with self.assertRaises(updater.RequestFailure):
            restored.begin_check()
        self.assertEqual(self.engine.calls, [])

    def test_invalid_saved_confirmation_is_not_advertised_as_updatable(self):
        self.check()
        saved = json.loads((self.root / "status.json").read_text())
        saved["checked"]["container_id"] = "not-a-container-id"
        (self.root / "status.json").write_text(json.dumps(saved))
        restored = self.make_service()
        self.assertEqual(restored.status()["phase"], "failed")
        self.assertFalse(restored.status()["can_update"])
        with self.assertRaises(updater.RequestFailure):
            restored.begin_update(NEW_IMAGE)

    def test_state_storage_failure_prevents_downtime(self):
        self.check()
        with mock.patch.object(self.service, "_save", side_effect=OSError("secret filesystem path")):
            with self.assertRaises(updater.RequestFailure):
                self.service.begin_update(NEW_IMAGE)
        self.assert_untouched()
        self.assertNotIn("secret filesystem path", json.dumps(self.service.status()))


class HTTPTests(UpdaterTestCase):
    def setUp(self):
        super().setUp()
        self.http_server = updater.UpdaterHTTPServer(("127.0.0.1", 0), self.service)
        self.http_thread = threading.Thread(target=self.http_server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True)
        self.http_thread.start()
        self.addCleanup(self.close_server)

    def close_server(self):
        self.http_server.shutdown()
        self.http_server.server_close()
        self.http_thread.join(2)

    def request(self, method, path, payload=None, *, headers=None, authenticate=True):
        connection = http.client.HTTPConnection(*self.http_server.server_address, timeout=2)
        self.addCleanup(connection.close)
        request_headers = {"Content-Type": "application/json"}
        if authenticate:
            request_headers["Authorization"] = "Bearer " + TOKEN
        request_headers.update(headers or {})
        body = json.dumps(payload).encode() if payload is not None else None
        connection.request(method, path, body, request_headers)
        response = connection.getresponse()
        data = json.loads(response.read()) if method != "HEAD" else None
        self.assertEqual(response.getheader("Cache-Control"), "no-store")
        self.assertTrue(response.getheader("Content-Type").startswith("application/json"))
        return response.status, data

    def raw(self, method, path, headers, body=b""):
        connection = socket.create_connection(self.http_server.server_address, timeout=2)
        self.addCleanup(connection.close)
        lines = [method + " " + path + " HTTP/1.1", "Host: updater:8080", "Authorization: Bearer " + TOKEN] + headers
        connection.sendall(("\r\n".join(lines) + "\r\n\r\n").encode() + body)
        response = http.client.HTTPResponse(connection)
        response.begin()
        data = json.loads(response.read())
        self.assertEqual(response.getheader("Cache-Control"), "no-store")
        return response.status, data

    def test_all_routes_and_methods_require_authentication(self):
        for method, route in (("GET", "/status"), ("POST", "/check"), ("POST", "/update"),
                              ("OPTIONS", "/check"), ("GET", "/unknown"), ("CUSTOM", "/status")):
            with self.subTest(method=method, route=route):
                code, _ = self.request(method, route, {}, authenticate=False)
                self.assertEqual(code, 401)
        self.assert_untouched()

    def test_wrong_and_duplicate_authorization_rejected_and_not_logged(self):
        with mock.patch.object(updater.UpdaterRequestHandler, "log_message") as log:
            code, data = self.request("GET", "/status", headers={"Authorization": "Bearer wrong"})
            self.assertEqual(code, 401)
            self.assertNotIn(TOKEN, json.dumps(data))
            self.assertNotIn(TOKEN, str(log.call_args_list))
        code, _ = self.raw("GET", "/status", ["Authorization: Bearer " + TOKEN])
        self.assertEqual(code, 401)

    def test_status_shape_and_no_store(self):
        code, status = self.request("GET", "/status")
        self.assertEqual(code, 200)
        self.assertEqual(set(status), set(updater.empty_status()))
        self.assertNotIn(TOKEN, json.dumps(status))

    def test_check_does_not_block_http_and_conflicts_while_pull_running(self):
        self.engine.pull_release = threading.Event()
        try:
            code, status = self.request("POST", "/check", {})
            self.assertEqual(code, 202)
            self.assertEqual(status["phase"], "checking")
            self.assertTrue(self.engine.pull_started.wait(1))
            self.assertEqual(self.request("GET", "/status")[0], 200)
            self.assertEqual(self.request("POST", "/check", {})[0], 409)
            self.assertEqual(self.request("POST", "/update", {"confirm": "UPDATE", "expected_image_id": NEW_IMAGE})[0], 409)
        finally:
            self.engine.pull_release.set()
            self.finish()

    def test_exact_routes_and_methods_only(self):
        for method, path, code in (("POST", "/status", 405), ("GET", "/check", 405),
                                   ("DELETE", "/update", 405), ("OPTIONS", "/status", 405),
                                   ("GET", "/status?x=1", 404), ("GET", "/status/", 404)):
            with self.subTest(method=method, path=path):
                self.assertEqual(self.request(method, path, {})[0], code)

    def test_origin_and_malformed_host_are_rejected(self):
        for origin in ("https://evil.example", "null", ""):
            self.assertEqual(self.request("POST", "/check", {}, headers={"Origin": origin})[0], 403)
        self.assertEqual(self.request("POST", "/check", {}, headers={"Host": "bad@host"})[0], 400)
        self.assertEqual(self.raw("POST", "/check", ["Host: second", "Content-Length: 2", "Content-Type: application/json"], b"{}")[0], 400)
        self.assert_untouched()

    def test_body_encoding_length_and_content_type_are_strict(self):
        cases = [
            (["Content-Type: application/json"], b"", 411),
            (["Content-Length: -1", "Content-Type: application/json"], b"", 400),
            (["Content-Length: +2", "Content-Type: application/json"], b"{}", 400),
            (["Content-Length: 2", "Content-Length: 2", "Content-Type: application/json"], b"{}", 400),
            (["Content-Length: 8193", "Content-Type: application/json"], b"", 413),
            (["Content-Length: 2", "Content-Type: text/plain"], b"{}", 415),
            (["Content-Length: 2", "Content-Type: application/json", "Transfer-Encoding: chunked"], b"{}", 400),
            (["Content-Length: 2", "Content-Type: application/json", "Content-Encoding: gzip"], b"{}", 400),
        ]
        for headers, body, expected in cases:
            with self.subTest(headers=headers):
                self.assertEqual(self.raw("POST", "/check", headers, body)[0], expected)
        for body in (b"[]", b"null", b"{bad}", b'{"a":NaN}', b'{"a":1,"a":2}', b"\xff", b""):
            with self.subTest(body=body):
                headers = ["Content-Type: application/json", "Content-Length: " + str(len(body))]
                self.assertEqual(self.raw("POST", "/check", headers, body)[0], 400)
        self.assert_untouched()

    def test_payload_cannot_override_target_image_or_commands(self):
        for payload in ({"image": "other:latest"}, {"target": "database"}, {"command": "echo unsafe"},
                        {"socket": "/another.sock"}):
            self.assertEqual(self.request("POST", "/check", payload)[0], 400)
        self.check()
        for payload in ({}, {"expected_image_id": NEW_IMAGE}, {"confirm": "update", "expected_image_id": NEW_IMAGE},
                        {"confirm": "UPDATE", "expected_image_id": "latest"},
                        {"confirm": "UPDATE", "expected_image_id": NEW_IMAGE, "image": "other:latest"}):
            self.assertEqual(self.request("POST", "/update", payload)[0], 400)
        self.assertEqual(self.request("POST", "/update", {"confirm": "UPDATE", "expected_image_id": OTHER_IMAGE})[0], 409)
        self.assert_untouched()

    def test_update_returns_same_public_shape(self):
        self.check()
        code, status = self.request("POST", "/update", {"confirm": "UPDATE", "expected_image_id": NEW_IMAGE})
        self.assertEqual(code, 202)
        self.assertEqual(set(status), set(updater.empty_status()))
        self.assertEqual(status["phase"], "updating")
        self.assertNotIn("transaction", status)
        self.assertEqual(self.finish()["phase"], "succeeded")


class FakeResponse(io.BytesIO):
    def __init__(self, body=b"", status=200):
        super().__init__(body)
        self.status = status


class FakeConnection:
    def __init__(self, response):
        self.response = response
        self.requests = []
        self.closed = False

    def request(self, *args, **kwargs):
        self.requests.append((args, kwargs))

    def getresponse(self):
        return self.response

    def close(self):
        self.closed = True


class EngineClientTests(unittest.TestCase):
    def engine_with(self, body, status=200, api_version="1.45"):
        engine = updater.DockerEngine("/not-a-real-socket")
        version = FakeConnection(FakeResponse(json.dumps({"ApiVersion": api_version}).encode()))
        operation = FakeConnection(FakeResponse(body, status))
        engine._connection = mock.Mock(side_effect=[version, operation, operation])
        return engine, operation

    def test_pull_stream_and_registry_port_and_platform_query(self):
        engine, connection = self.engine_with(b'{"status":"Downloading"}\n{"status":"Done"}\n')
        engine.pull_image("registry.example:5000/team/vidora:latest", platform="linux/amd64")
        args, _ = connection.requests[0]
        self.assertEqual(args[0], "POST")
        path = urlsplit(args[1])
        self.assertEqual(path.path, "/v1.45/images/create")
        self.assertEqual(parse_qs(path.query), {"fromImage": ["registry.example:5000/team/vidora"],
                                              "tag": ["latest"], "platform": ["linux/amd64"]})
        self.assertEqual(engine._connection.call_args_list,
                         [mock.call(timeout=30), mock.call(timeout=300)])
        self.assertTrue(connection.closed)

    def test_pull_error_detail_and_malformed_or_oversize_stream_fail_safely(self):
        for body in (b"", b'{"error":"secret registry failure"}\n', b'{"errorDetail":{"message":"secret"}}\n',
                     b'[]\n', b'{bad}\n', b"x" * (updater.MAX_PULL_LINE + 1)):
            with self.subTest(prefix=body[:20]):
                engine, connection = self.engine_with(body)
                with self.assertRaises(updater.EngineError) as raised:
                    engine.pull_image("es94111/vidora:latest", platform="linux/amd64")
                self.assertNotIn("secret", str(raised.exception))
                self.assertTrue(connection.closed)

    def test_error_response_never_returns_daemon_payload(self):
        engine, connection = self.engine_with(b'{"message":"secret host details"}', 500)
        with self.assertRaises(updater.EngineError) as raised:
            engine.inspect_container("vidora")
        self.assertEqual(raised.exception.status, 500)
        self.assertNotIn("secret", str(raised.exception))
        self.assertTrue(connection.closed)

    def test_json_responses_are_bounded(self):
        engine, _ = self.engine_with(b" " * (updater.MAX_RESPONSE + 1))
        with self.assertRaises(updater.EngineError):
            engine.inspect_image(NEW_IMAGE)

    def test_remove_never_deletes_volumes_and_create_pins_platform(self):
        engine, connection = self.engine_with(b"", 204)
        engine.remove_container(OLD_CONTAINER, force=True)
        args, _ = connection.requests[0]
        self.assertEqual(parse_qs(urlsplit(args[1]).query), {"v": ["false"], "force": ["true"]})
        engine, connection = self.engine_with(json.dumps({"Id": NEW_CONTAINER}).encode(), 201)
        self.assertEqual(engine.create_container("vidora", {"Image": NEW_IMAGE}, platform="linux/arm/v7"), NEW_CONTAINER)
        args, _ = connection.requests[0]
        self.assertEqual(parse_qs(urlsplit(args[1]).query), {"name": ["vidora"], "platform": ["linux/arm/v7"]})

    def test_unix_connection_uses_timeout_and_closes_on_failure(self):
        with mock.patch.object(updater.socket, "socket") as factory:
            connection = updater.UnixHTTPConnection("/fake/docker.sock", timeout=37)
            connection.connect()
            factory.assert_called_once_with(socket.AF_UNIX, socket.SOCK_STREAM)
            factory.return_value.settimeout.assert_called_once_with(37)
            factory.return_value.connect.assert_called_once_with("/fake/docker.sock")
            connection.close()
        with mock.patch.object(updater.socket, "socket") as factory:
            factory.return_value.connect.side_effect = OSError("secret path")
            with self.assertRaises(OSError):
                updater.UnixHTTPConnection("/fake/docker.sock").connect()
            factory.return_value.close.assert_called_once()

    def test_startup_failure_is_safe_and_does_not_connect_to_docker(self):
        with mock.patch.dict(os.environ, {}, clear=True), mock.patch("sys.stderr", new_callable=io.StringIO) as stderr, \
                mock.patch.object(updater.UnixHTTPConnection, "connect") as connect:
            self.assertEqual(updater.main(), 1)
            self.assertNotIn("VIDORA_UPDATER_TOKEN", stderr.getvalue())
            connect.assert_not_called()


class ApiVersionNegotiationTests(unittest.TestCase):
    def engine(self, api_version):
        engine = updater.DockerEngine("/not-a-real-socket")
        version = FakeConnection(FakeResponse(json.dumps({"ApiVersion": api_version}).encode()))
        operation = FakeConnection(FakeResponse(b"{}"))
        engine._connection = mock.Mock(side_effect=[version, operation, operation])
        return engine, version, operation

    def test_older_daemon_uses_its_api_version_and_negotiates_once(self):
        engine, version, operation = self.engine("1.43")
        engine.inspect_container("vidora")
        engine.inspect_image(NEW_IMAGE)
        self.assertEqual(version.requests[0][0], ("GET", "/version"))
        self.assertEqual(operation.requests[0][0][1], "/v1.43/containers/vidora/json")
        self.assertTrue(operation.requests[1][0][1].startswith("/v1.43/images/"))
        self.assertEqual(len(version.requests), 1)
        self.assertEqual(engine._connection.call_count, 3)
        self.assertEqual(engine._api_version, (1, 43))

    def test_newer_daemon_is_capped_at_the_highest_supported_version(self):
        engine, _, operation = self.engine("1.51")
        engine.inspect_container("vidora")
        self.assertEqual(operation.requests[0][0][1], "/v1.45/containers/vidora/json")

    def test_daemons_below_the_minimum_are_rejected_safely(self):
        for api_version in ("1.40", "1.24"):
            with self.subTest(api_version=api_version):
                engine, _, _ = self.engine(api_version)
                with self.assertRaises(updater.UnsupportedEngine) as raised:
                    engine.inspect_container("vidora")
                self.assertIn("20.10", str(raised.exception))
                self.assertIsNone(engine._api_version)

    def test_malformed_version_responses_fail_safely(self):
        for body in (b"", b"[]", b"{bad}", b'{"ApiVersion": 1.45}', b'{"ApiVersion": "v1.43"}',
                     b'{"ApiVersion": "1.43"} trailing'):
            with self.subTest(body=body):
                engine = updater.DockerEngine("/not-a-real-socket")
                engine._connection = mock.Mock(return_value=FakeConnection(FakeResponse(body)))
                with self.assertRaises(updater.EngineError):
                    engine.inspect_container("vidora")
                self.assertIsNone(engine._api_version)

    def test_version_endpoint_errors_and_socket_failures_stay_generic(self):
        engine = updater.DockerEngine("/not-a-real-socket")
        engine._connection = mock.Mock(return_value=FakeConnection(
            FakeResponse(b'{"message":"secret daemon detail"}', 500)))
        with self.assertRaises(updater.EngineError) as raised:
            engine.inspect_container("vidora")
        self.assertEqual(raised.exception.status, 500)
        self.assertNotIn("secret", str(raised.exception))
        engine = updater.DockerEngine("/not-a-real-socket")
        engine._connection = mock.Mock(side_effect=OSError("secret socket path"))
        with self.assertRaises(updater.EngineError) as raised:
            engine.inspect_container("vidora")
        self.assertNotIn("secret", str(raised.exception))


class UnsupportedEngineTests(UpdaterTestCase):
    def test_check_reports_the_version_requirement_instead_of_a_generic_failure(self):
        def ancient(identifier):
            raise updater.UnsupportedEngine()

        self.engine.inspect_container = ancient
        status = self.check()
        self.assertEqual(status["phase"], "failed")
        self.assertIn("20.10", status["message"])
        self.assertFalse(status["can_update"])
        self.assert_untouched()


if __name__ == "__main__":
    unittest.main()
