"""Offline owner flows with synthetic archives. No service, game or Prism is launched."""
import hashlib
import io
import json
from pathlib import Path
import sys
import tempfile
import threading
import time
import unittest
from unittest.mock import ANY, Mock, patch
import zipfile

import catalog
import client_packs
import forge_server
import harbor
import minecraft_versions
import pack_choice
import profile_session
import quilt_server
import runtimes
import share
import technic_server
from access import OWNER

PROJECT = "Pack0123"
VERSION = "Ver12345"
PREPARE = dict(action="prepare", project=PROJECT, version=VERSION)
PREFIX = f"/data/{PROJECT}/versions/{VERSION}/"


def archive(files):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w") as z:
        for name, value in files.items():
            z.writestr(name, value)
    return data.getvalue()


def sha512(data):
    return hashlib.sha512(data).hexdigest()


class PackChoice(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.h = harbor.Harbor(self.root)
        self.h.bind = "10.0.0.5"
        self.enterContext(patch.object(catalog, "DOWNLOADS", self.root / "downloads"))
        self.enterContext(patch.object(runtimes, "JOBS", {}))
        self.enterContext(patch.multiple(harbor, EULA=self.root / "eula.txt", SYSTEMD_RUN=sys.executable))
        self.enterContext(patch.object(harbor, "_check_port"))
        self.enterContext(patch.object(harbor.shutil, "disk_usage")).return_value.free = 10 * 2**30
        self.ready = self.enterContext(patch.object(profile_session, "ready"))
        self.launch = self.enterContext(patch.object(self.h, "_launch"))
        self.api = self.enterContext(patch.object(catalog, "_api", side_effect=self.metadata))
        self.transfer = self.enterContext(patch.object(catalog, "_read", side_effect=self.fetch))
        self.launcher = archive({"install.properties": b"fabric-loader-version=0.16.10\ngame-version=1.21.4",
                                 "stub": b"fixture"})
        pin = hashlib.sha256(b"stub\0" + hashlib.sha256(b"fixture").digest()).hexdigest()
        self.enterContext(patch.object(runtimes, "INSTALLER", pin))
        self.info = dict(id=PROJECT, title="Lighthouse", slug="lighthouse", project_type="modpack", status="approved")
        self.mod = archive({"fabric.mod.json": json.dumps({"id":"example", "environment":"*"})})
        self.index = dict(formatVersion=1, game="minecraft",
                          dependencies={"minecraft":"1.21.4", "fabric-loader":"0.16.10"},
                          files=[dict(path="mods/test.jar", fileSize=len(self.mod),
                                      hashes=dict(sha512=sha512(self.mod)),
                                      downloads=["https://cdn.modrinth.com" + PREFIX + "test.jar"])])
        self.release = dict(id=VERSION, project_id=PROJECT, name="A release", version_number="1.0",
                            status="listed", version_type="release", date_published="2026-10-01",
                            game_versions=["1.21.5", "1.21.4"], loaders=["fabric"])
        self.make_pack()

    def make_pack(self):
        self.pack = archive({"modrinth.index.json": json.dumps(self.index)})
        self.release["files"] = [dict(primary=True, filename="pack.mrpack", size=len(self.pack),
                                       hashes=dict(sha512=sha512(self.pack)),
                                       url="https://cdn.modrinth.com" + PREFIX + "pack.mrpack")]

    def metadata(self, path, **params):
        return {"project/" + PROJECT: self.info, "version/" + VERSION: self.release}[path]

    def fetch(self, host, path, limit, **kwargs):
        if host == "meta.fabricmc.net" and path == "/v2/versions/loader/1.21.4/0.16.10/2.0.1/server/jar":
            return self.launcher
        self.assertEqual(host, "cdn.modrinth.com")
        kwargs["sink"].write({PREFIX+"pack.mrpack": self.pack, PREFIX+"test.jar": self.mod}[path])
        return b""

    def finish(self, job):
        for _ in range(300):
            data = pack_choice.handle(self.h, dict(action="status", **job))
            if data["state"] != "preparing":
                return data
            time.sleep(.01)
        self.fail("Preparation did not finish.")

    def prepare(self):
        data = self.finish(pack_choice.handle(self.h, PREPARE))
        self.assertEqual(data["state"], "ready", data)
        return data

    def test_quilt_server_import_stage_and_invite(self):
        from app import custom_mods, invite_loader
        self.release.update(game_versions=["1.21.1"], loaders=["quilt"])
        self.index["dependencies"] = {"minecraft": "1.21.1", "quilt-loader": "0.27.1"}
        def add(name, side):
            data = archive({"quilt.mod.json": json.dumps(dict(schema_version=1,
                           quilt_loader=dict(id=name), minecraft=dict(environment=side)))})
            self.index["files"].append(dict(path=f"mods/{name}.jar", fileSize=len(data),
                                      hashes=dict(sha512=sha512(data)),
                                      downloads=["https://cdn.modrinth.com" + PREFIX + name + ".jar"]))
            return data

        server, client = add("world", "dedicated_server"), add("visual", "client")
        self.make_pack()
        with patch.object(catalog, "_api", return_value=[self.release, dict(self.release, game_versions=["1.21.4"]),
                                                          dict(self.release, environment="client_only")]):
            versions = pack_choice.handle(self.h, dict(action="versions", project=PROJECT))["versions"]
            self.assertEqual([bool(v["hostingIssue"]) for v in versions], [False, True, True])

        lib = b"verified Quilt"
        digest = hashlib.sha256(lib).hexdigest()
        self.enterContext(patch.multiple(quilt_server, LIBRARIES=(("maven.quiltmc.org", "/loader.jar", digest, len(lib)),),
                                         PINS=(("loader.jar", digest, len(lib)),),
                                         SERVER=("server.jar", hashlib.sha256(b"minecraft").hexdigest(), 9)))
        def fetch(host, path, limit, **kw):
            if host == "maven.quiltmc.org":
                self.assertEqual(path, "/loader.jar")
                return lib
            for name, data in (("world", server), ("visual", client)):
                if path == PREFIX + name + ".jar":
                    kw["sink"].write(data)
                    return
            return self.fetch(host, path, limit, **kw)
        self.transfer.side_effect = fetch
        result = self.prepare()
        self.assertEqual((result["version"], result["loader"]), quilt_server.KEY)
        self.assertFalse(result["syncCode"])
        self.launch.assert_not_called()
        revision = result["revision"]
        self.assertEqual(invite_loader(dict(result, modpack="catalog")), ("quilt", "0.27.1"))
        cache = self.root / minecraft_versions.CACHE / "1.21.1"
        cache.mkdir(parents=True)
        (cache / "server.jar").write_bytes(b"minecraft")
        (cache / "verified.json").write_text(json.dumps(dict(version="1.21.1", size=9, sha512=sha512(b"minecraft"))))
        game = self.root / "game"
        runtimes.stage(self.root, revision, game)
        self.assertEqual((game / "loader.jar").read_bytes(), lib)
        self.assertEqual((game / "server.jar").read_bytes(), b"minecraft")
        self.assertEqual({f.read_bytes() for f in (game / "mods").iterdir()}, {self.mod, server})
        row = dict(modpack="catalog", mod_revision=revision)
        self.assertEqual(custom_mods(self.root, game, row, dict(result, modpack="catalog")), str(game / "mods"))
        args = profile_session.command(game, "1.21.1", "-Xmx1G", "/usr/lib/jvm/21/bin/java",
                                       launch=quilt_server.arguments())
        self.assertEqual(args[-3:], ["-cp", "loader.jar:server.jar", quilt_server.MAIN])
        bad = self.root / "profiles" / revision / "loader.jar"
        bad.write_bytes(b"x"*len(lib))
        with self.assertRaisesRegex(ValueError, "verification"):
            runtimes.stage(self.root, revision, self.root / "damaged")
        self.assertEqual(self.prepare()["revision"], revision)
        self.assertEqual(bad.read_bytes(), lib)

    def test_quilt_pins_and_rejections(self):
        self.assertEqual(len(quilt_server.PINS), 11)
        self.assertEqual(len({k for k, _, _ in quilt_server.PINS}), 11)
        self.assertTrue(all(host in {"maven.quiltmc.org", "maven.fabricmc.net"}
                            for host, *_ in quilt_server.LIBRARIES))
        with patch.object(catalog, "_read", return_value=b"wrong"), self.assertRaisesRegex(ValueError, "failed verification"):
            quilt_server.download(self.root)
        meta = dict(loaders=["quilt"], minecraft=["1.21.1"], index=self.index)
        for deps in ({"minecraft": "1.21.1", "quilt-loader": "0.27.2"},
                     {"minecraft": "1.21.4", "quilt-loader": "0.27.1"},
                     {"minecraft": "1.21.1", "quilt-loader": "0.27.1", "fabric-loader": "0.16.14"}):
            self.index["dependencies"] = deps
            with self.assertRaisesRegex(ValueError, "Quilt"):
                runtimes._plan(meta)
        self.mod = archive({"quilt.mod.json": '{"quilt_loader":{"id":"demo"}}', "fabric.mod.json": '{"id":"demo"}'})
        with self.assertRaisesRegex(ValueError, "Quilt"):
            runtimes._download(self.root, sha512(self.mod), PREFIX+"test.jar", len(self.mod), quilt=True)

    def test_search_all_loaders_and_versions_without_downloads(self):
        self.api.side_effect = None
        hit = dict(project_id=PROJECT, title="Pack", author="Creator", description="Sample",
                   project_type="modpack", downloads=14, categories=["fabric"], versions=["1.21.4", "1.16"])
        self.api.return_value = dict(hits=[hit, dict(hit, server_side="unsupported"),
                                           dict(hit, categories=["neoforge"]), dict(hit, versions=["1.16"])],
                                     total_hits=4)
        hits = pack_choice.handle(self.h, dict(action="search", query=""))["results"]
        self.assertEqual(len(hits), 4)
        self.assertEqual(hits[2]["loaders"], ["neoforge"])
        self.assertEqual(hits[3]["minecraft"], ["1.16"])
        self.assertEqual(self.api.call_args.kwargs["index"], "downloads")
        self.assertEqual(json.loads(self.api.call_args.kwargs["facets"]), [["project_type:modpack"]])
        self.api.return_value = [self.release, dict(self.release, environment="client_only"),
                                 dict(self.release, game_versions=["1.19"]), dict(self.release, loaders=["quilt"])]
        releases = pack_choice.handle(self.h, dict(action="versions", project=PROJECT))["versions"]
        self.assertEqual([bool(r["hostingIssue"]) for r in releases], [False, False, True, True])
        self.assertNotIn("path", releases[0])
        self.transfer.assert_not_called()

    def test_search_broadens_empty_filters_only(self):
        hit = dict(project_id=PROJECT, title="DreamcraftRPG", author="Creator", description="Sample",
                   project_type="modpack", downloads=14, categories=["forge"], versions=["1.20.1"])
        self.api.side_effect = [dict(hits=[], total_hits=0), dict(hits=[hit], total_hits=1)]
        data = pack_choice.handle(self.h, dict(action="search", query="dreamcraft", loader="fabric", minecraft="26.3"))
        self.assertTrue(data["broadened"])
        self.assertEqual(data["results"][0]["title"], "DreamcraftRPG")
        first, second = [call.kwargs for call in self.api.call_args_list]
        self.assertIn(["versions:26.3"], json.loads(first["facets"]))
        self.assertIn(["categories:fabric"], json.loads(first["facets"]))
        self.assertEqual(json.loads(second["facets"]), [["project_type:modpack"]])
        self.assertEqual(second["query"], "dreamcraft")
        self.transfer.assert_not_called()

    def test_download_only_verifies_without_creating_a_profile_or_running(self):
        self.release.update(loaders=["forge"], environment="client_only")
        self.index["dependencies"] = {"minecraft":"1.21.4", "forge":"53.0.0"}
        self.make_pack()
        body = dict(action="download", project=PROJECT, version=VERSION)
        saved = catalog.DOWNLOADS / pack_choice.handle(self.h, body)["filename"]
        self.assertEqual(saved.read_bytes(), self.pack)
        self.assertEqual(pack_choice.handle(self.h, None)["profiles"], [])
        saved.write_bytes(b"corrupt")
        with self.assertRaises(ValueError):
            pack_choice.handle(self.h, body)
        self.launch.assert_not_called()

    def _forge_profile(self, game, label):
        family, version = label.split()
        self.release.update(loaders=[family.lower()], game_versions=[game], environment="client_and_server")
        self.index["dependencies"] = {"minecraft":game, family.lower():version}
        self.mod = archive({"META-INF/mods.toml":b"fixture"})
        self.index["files"][0].update(fileSize=len(self.mod), hashes=dict(sha512=sha512(self.mod)))
        self.index["files"].append(dict(path="mods/client.jar", fileSize=12, hashes={"sha512":"c"*128},
            downloads=["https://cdn.modrinth.com/data/Client01/versions/Abcd1234/client.jar"]))
        self.make_pack()

        policy = forge_server.Release("Pinned title", (game,label), sha512(self.pack), frozenset({"Client01"}))
        self.enterContext(patch.dict(forge_server.REVIEWED, {(PROJECT,VERSION):policy}))

        def api(path, **kwargs):
            if path.endswith("/version"):
                return [self.release]
            return self.metadata(path)
        self.api.side_effect = api
        info, = pack_choice.handle(self.h, dict(action="versions", project=PROJECT))["versions"]
        self.assertEqual(info["requires"], label)
        self.assertEqual(info["reviewedTitle"], "Pinned title")
        self.assertFalse(info["hostingIssue"])
        # A download made before server support was added can be prepared later.
        pack_choice.handle(self.h, dict(PREPARE, action="download"))
        saved, = pack_choice.handle(self.h,None)["downloads"]
        self.assertEqual((saved["project"], saved["release"]), (PROJECT,VERSION))
        with patch.object(forge_server, "installer", return_value=b"verified installer") as installer:
            ready = self.prepare()
        installer.assert_called_once_with((game,label))
        self.assertEqual(ready["syncCode"], f"GH1.{PROJECT}.{VERSION}.{game}.{version}.{sha512(self.pack)}")
        self.assertEqual((ready["version"],ready["loader"]), (game,label))
        self.assertFalse(ready.get("clientOnly"))
        self.assertEqual(pack_choice.handle(self.h,None), {"profiles":[ready]})
        directory = self.root / "session"
        directory.mkdir()
        with patch.object(forge_server, "install") as install:
            runtimes.stage(self.root, ready["revision"], directory)
        install.assert_called_once_with(directory, (game,label), runtime=None)
        self.assertEqual([f.read_bytes() for f in (directory/"mods").iterdir()], [self.mod])
        with patch.object(forge_server, "java_args", return_value=["java"]):
            command = forge_server.command(directory, (game,label), "-Xmx3G")
        self.assertTrue(command[-1].startswith("@libraries/net/"))
        self.assertTrue(command[-1].endswith("/unix_args.txt"))
        self.assertNotIn("-jar", command)
        self.launch.assert_not_called()

    def test_pinned_download_cache_verified_across_sessions(self):
        good = b"official file"
        key = hashlib.sha256(good).hexdigest()
        self.transfer.side_effect = None
        self.transfer.return_value = good
        def fetch(world):
            return forge_server._pinned_download(self.root/world, "example.invalid", "/file", 64, key, 20)
        self.assertEqual(fetch("first"),good)
        self.assertEqual(fetch("second"),good)
        self.transfer.assert_called_once()
        item = self.root/"runtime-cache"/(key + ".bin")
        item.write_bytes(b"damaged")
        self.transfer.return_value = b"bad"
        with self.assertRaisesRegex(ValueError,"did not match"):
            fetch("third")
        item.unlink()
        original = self.root/"unrelated"
        original.write_bytes(good)
        item.symlink_to(original)
        self.transfer.return_value = good
        self.assertEqual(fetch("fourth"),good)
        self.assertEqual(self.transfer.call_count,3)
        self.assertFalse(item.is_symlink())
        self.assertEqual(original.read_bytes(),good)

    def test_forge_download_recovery(self):
        self._forge_profile("1.20.1", "Forge 47.2.17")

    def test_neoforge_download_recovery(self):
        self._forge_profile("1.21.1", "NeoForge 21.1.90")

    def test_forge_no_vanilla_or_unpinned_installer(self):
        key = ("1.20.1", "Forge 47.2.17")
        self.transfer.side_effect = None
        self.transfer.return_value = b"modified"
        with self.assertRaisesRegex(ValueError, "integrity"):
            forge_server.installer(key)
        with patch.object(forge_server.subprocess, "run") as run:
            (self.root/"server.jar").write_bytes(b"untrusted")
            with self.assertRaisesRegex(ValueError, "installer changed"):
                forge_server.install(self.root,key)
            run.assert_not_called()
        self.index["dependencies"] = {"minecraft":"1.20.1", "forge":"47.2.18"}
        meta = dict(index=self.index, minecraft=["1.20.1"], loaders=["forge"])
        with self.assertRaisesRegex(ValueError, "Hosting requires"):
            runtimes._plan(meta)
        self.index["dependencies"]["forge"] = "47.2.17"
        with self.assertRaisesRegex(ValueError, "Hosting requires"):
            runtimes._plan(meta)
        meta.update(project=forge_server.MAGIC[0],version=forge_server.MAGIC[1],
                    sha512=forge_server.REVIEWED[forge_server.MAGIC].digest)
        self.index["files"][0]["downloads"][0] = self.index["files"][0]["downloads"][0].replace(PROJECT,"POQ2i9zu")
        with self.assertRaisesRegex(ValueError, "No required Forge"):
            runtimes._plan(meta)
        self.api.assert_not_called()
        self.launch.assert_not_called()

    def test_unreviewed_same_loader_and_modified_archive_are_download_only(self):
        self.release.update(loaders=["forge"], game_versions=["1.20.1"])
        self.api.side_effect = None
        self.api.return_value = [self.release]
        for pins in ({}, {(PROJECT,VERSION):forge_server.REVIEWED[forge_server.MAGIC]}):
            with patch.dict(forge_server.REVIEWED,pins):
                release, = pack_choice.handle(self.h,dict(action="versions",project=PROJECT))["versions"]
                self.assertTrue(release["hostingIssue"])
                self.assertNotIn("requires",release)
                self.assertNotIn("sha512",release)
                with patch.object(catalog,"_api",side_effect=self.metadata), self.assertRaises(ValueError):
                    catalog.verified_pack(PROJECT,VERSION)
        self.transfer.assert_not_called()

    def test_technic_server_preparation_approval_and_resume(self):
        from app import GameHarbor
        from types import SimpleNamespace
        def packs(body=None, actor=OWNER, scope="local"):
            return GameHarbor.api(SimpleNamespace(harbor=self.h), "/api/packs", actor, body, scope, "")
        self.assertEqual([(p["project"], p["release"]) for p in packs()["technic"]],
                         [("tekkit-2", "1.2.6"), ("hexxit-ii", "1.6.1")])
        body = dict(action="prepare", project="tekkit-2", version="1.2.6")
        for actor, scope in [("Guest", "guest"), (OWNER, "guest")]:
            with self.assertRaises(PermissionError):
                packs(body, actor, scope)
        for extra in [dict(version="1.2.7"), dict(url="https://example.invalid/"), dict(project="other-pack")]:
            with self.assertRaises(ValueError):
                packs(dict(body, **extra))
        self.transfer.assert_not_called()
        raw = archive({technic_server.LAUNCHER:b"forge", technic_server.MINECRAFT:b"minecraft",
                       "libraries/lib.jar":b"lib", "mods/a.jar":b"a", "mods/1.12.2/b.jar":b"b", "config/mod.cfg":b"config",
                       "scripts/recipes.zs":b"recipe", "server.properties":b"online-mode=false",
                       "LaunchServer.sh":b"bad", "RestoreBackup.bat":b"bad", "world/level.dat":b"bad"})
        pin = technic_server.SERVERS["tekkit-2"]._replace(size=len(raw), digest=sha512(raw))
        self.enterContext(patch.dict(technic_server.SERVERS, {"tekkit-2": pin}))
        def fetch(host, path, limit, *, sink, timeout):
            self.assertEqual((host, path, limit), ("servers.technicpack.net", pin.path, len(raw)))
            sink.write(raw)
        self.transfer.side_effect = fetch
        ready = self.finish(packs(body))
        self.assertEqual(ready["state"], "ready", ready)
        self.assertEqual(ready["title"], "Tekkit 2 · 1.2.6")
        self.assertEqual(ready["url"], pin.page)
        self.assertEqual(ready["syncCode"], "")
        self.assertEqual(packs()["profiles"], [ready])
        self.assertEqual(profile_session.major_for(ready["version"]), 8)
        self.assertNotIn(technic_server.KEY, forge_server.PINS)
        self.assertIsNone(runtimes.MC.fullmatch(ready["version"]))
        start = dict(action="start", revision=ready["revision"])
        with self.assertRaisesRegex(ValueError, "EULA"):
            packs(start)
        self.launch.assert_not_called()
        harbor.EULA.write_text("eula=true\n")
        row = packs(start)
        self.assertEqual(row["pack_title"], ready["title"])
        self.assertIn(pin.page, share.minecraft_text("10.0.0.5", "", row["pack_title"]))
        with self.h._db() as db, patch.object(forge_server, "_legacy_logging") as logging:
            target = self.h._prepare(self.h._get(db, row["id"]))
            logging.assert_called_once_with(target)
            db.execute("UPDATE requests SET status='stopped',backup=1 WHERE id=?", (row["id"],))
        self.assertEqual((target / "mods/1.12.2/b.jar").read_bytes(), b"b")
        self.assertEqual((target / "scripts/recipes.zs").read_bytes(), b"recipe")
        self.assertEqual((target / "config/mod.cfg").read_bytes(), b"config")
        for name in ("LaunchServer.sh", "RestoreBackup.bat", "world", "server.zip"):
            self.assertFalse((target / name).exists())
        settings = (target / "server.properties").read_text().splitlines()
        for line in ("online-mode=true", "enable-query=false", "difficulty=1", "gamemode=0", "level-type=default"):
            self.assertIn(line, settings)
        self.assertNotIn("online-mode=false", settings)
        args = technic_server.command(target, "-Xmx3G", "/usr/lib/jvm/bin/java")
        self.assertEqual(args[-3:], ["-Xmx3G", "-jar", technic_server.LAUNCHER])
        (target / "backup").mkdir()
        (target / "backup/level.dat").write_bytes(b"saved")
        resumed = self.h.resume(row["id"], OWNER, owner=True)
        self.assertEqual(resumed["mod_revision"], ready["revision"])
        self.assertEqual(resumed["world"], "copy:" + row["id"])
        self.api.assert_not_called()
        self.transfer.assert_called_once()
        cached = self.root / "profiles" / ready["revision"] / "server.zip"
        cached.write_bytes(b"x" * len(raw))
        with self.assertRaises(ValueError):
            runtimes.stage(self.root, ready["revision"], self.root)
        self.assertEqual(self.finish(packs(body)), ready)
        self.assertEqual(cached.read_bytes(), raw)

    def test_worker_uses_the_installations_home(self):
        with patch.object(harbor.subprocess, "run") as run:
            harbor.Harbor._launch(Mock(root=Path("/test")), "a"*32, 0, 6)
        command = run.call_args.args[0]
        self.assertIn(f"--setenv=HOME={Path.home()}", command)
        self.assertIn("-B", command)

    def test_technic_startup_budget_does_not_change_other_profiles(self):
        harbor.EULA.write_text("eula=true\n")
        key = pack_choice.handle(self.h, dict(action="start", revision=self.prepare()["revision"]))["id"]
        with self.h._db() as db:
            row = dict(self.h._get(db, key))
        for loader, elapsed, status in [("Fabric 0.16.10", 181, "failed"),
                                        ("Forge 14.23.5.2860", 299, "stopped"),
                                        ("Forge 14.23.5.2860", 300, "failed")]:
            with self.h._db() as db:
                db.execute("UPDATE requests SET status='starting' WHERE id=?", (key,))
            profile = dict(title="Fixture", version="1.12.2" if loader.startswith("Forge") else "1.21.4",
                           loader=loader)
            row.update(modpack="catalog", _profile=json.dumps(profile))
            directory = self.root / str(elapsed)
            directory.mkdir()
            proc = Mock()
            proc.poll.return_value = None
            proc.wait.return_value = 0
            with patch.object(self.h, "_prepare", return_value=directory), \
                    patch.object(harbor.subprocess, "Popen", return_value=proc), \
                    patch.object(harbor, "time", wraps=time) as clock:
                clock.monotonic.side_effect = [0, elapsed]
                result = self.h._serve_java(row, Mock(side_effect=[False, True]), None, "/usr/lib/jvm/bin/java")
            self.assertEqual(result[0], status, result)

    def test_technic_rejects_unverified_bytes_and_unsafe_entries(self):
        self.transfer.side_effect = lambda *args, **kwargs: kwargs["sink"].write(b"unverified")
        result = self.finish(pack_choice.handle(self.h, dict(action="prepare", project="hexxit-ii", version="1.6.1")))
        self.assertEqual(result["state"], "failed")
        self.assertFalse(self.h.prepared_packs())
        link = zipfile.ZipInfo("config/link")
        link.external_attr = 0o120777 << 16
        for name in ("../escape", "/absolute", "config/../outside", "mods/a\\b.jar", link, "MODS/A.jar"):
            raw = archive({technic_server.LAUNCHER:b"forge", technic_server.MINECRAFT:b"game",
                           "mods/a.jar":b"mod", name:b"unsafe"})
            with zipfile.ZipFile(io.BytesIO(raw)) as z, self.assertRaisesRegex(ValueError, "Unsafe"):
                technic_server._members(z)

    def test_host_dropdown_pack_options(self):
        from app import GameHarbor
        from types import SimpleNamespace
        host = SimpleNamespace(harbor=self.h)
        def submit(body, actor=OWNER, scope="local"):
            return GameHarbor.api(host, "/api/harbor", actor, body, scope, "")
        ready = self.prepare()
        body = dict(game="minecraft", world="new", hours=2, modpack="catalog", mod_revision=ready["revision"])
        for actor, scope in [("Guest", "guest"), (OWNER, "guest"), ("Guest", "local")]:
            with self.assertRaises(PermissionError):
                submit(body, actor, scope)
        with self.assertRaises(ValueError):
            submit(dict(body, mod_revision="0"*64))
        with self.assertRaises(ValueError):
            submit(dict(body, version="1.21.4"))
        self.launch.assert_not_called()
        harbor.EULA.write_text("eula=true"+chr(10))
        row = submit(body)
        self.assertEqual((row["mod_revision"], row["hours"]), (ready["revision"], 2))
        self.launch.assert_called_once()

    def test_default_and_copy_start_for_owner_only(self):
        from app import GameHarbor
        from types import SimpleNamespace
        host = SimpleNamespace(harbor=self.h, direct_start=lambda *_:False)
        def submit(world, actor=OWNER, scope="local"):
            return GameHarbor.api(host, "/api/harbor", actor, dict(game="minecraft", world=world), scope, "")
        with patch.object(harbor, "_requirements", return_value=""):
            guest = submit("new", "Guest", "guest")
            self.assertEqual(guest["status"], "pending")
            self.launch.assert_not_called()
            row = submit("new")
            self.assertEqual(row["status"], "starting")
            self.launch.assert_called_once()
            with self.h._db() as db:
                db.execute("UPDATE requests SET status='stopped',backup=1 WHERE id=?", (row["id"],))
            backup = self.root/row["id"]/"backup"
            backup.mkdir(parents=True)
            (backup/"level.dat").write_bytes(b"save")
            copy = submit("copy:" + row["id"])
            self.assertEqual(copy["status"], "starting")
            self.assertEqual(self.launch.call_count,2)

    def test_only_approved_workers_stage_the_world_runtime(self):
        from contextlib import nullcontext
        def request_row(item):
            with self.h._db() as db:
                return self.h._get(db, item["id"])

        with patch.object(harbor,"_requirements",return_value=""), \
                patch.object(harbor,"JAVA",self.root/"missing-java"), \
                patch.object(profile_session,"installed",return_value=None), \
                patch.object(harbor.managed_java,"runtime",return_value=nullcontext(self.root/"bin/java")) as runtime, \
                patch.object(self.h,"_serve_java") as start:
            guest = self.h.create("Pat",dict(game="minecraft"))
            with self.assertRaisesRegex(ValueError,"Approve"):
                self.h._serve(request_row(guest),lambda:False)
            runtime.assert_not_called()
            start.assert_not_called()
            self.h.decide(guest["id"],True)
            self.h._serve(request_row(guest),lambda:False)
            runtime.assert_called_once_with(self.root,21,None,cancelled=ANY)
            start.assert_called_once()
            self.h._record(guest["id"],"stopped","Done",False)
            row = self.h.create(OWNER,dict(game="minecraft"),release="26.3",direct=True)
            self.h._serve(request_row(row),lambda:False)
            runtime.assert_called_with(self.root,25,None,cancelled=ANY)
            self.h._record(row["id"],"stopped","Done",True)
            backup = self.root/row["id"]/"backup"
            backup.mkdir(parents=True)
            (backup/"level.dat").write_bytes(b"saved level")
            resumed = self.h.resume(row["id"],OWNER,owner=True)
            self.h._serve(request_row(resumed),lambda:False)
            runtime.assert_called_with(self.root,25,None,cancelled=ANY)
            self.assertEqual(runtime.call_count,3)
            self.assertEqual(start.call_count,3)

    def test_stop_during_java_download_never_stages_or_launches_world(self):
        closed = threading.Event()
        with patch.object(harbor,"_requirements",return_value=""), \
                patch.object(harbor,"JAVA",self.root/"missing-java"), \
                patch.object(harbor.managed_java,"available",return_value=True), \
                patch.object(harbor.managed_java,"build_opener") as opener, \
                patch.object(self.h,"_serve_java") as start:
            row = self.h.create(OWNER,dict(game="minecraft"),direct=True)
            session = opener.return_value.open.return_value
            response = session.__enter__.return_value
            session.__exit__.side_effect = lambda *_: closed.set()
            response.status = 200
            def stop(_):
                if response.read1.call_count == 1:
                    self.h.stop(row["id"],OWNER)
                    return b"partial"
                return b""
            response.read1.side_effect = stop
            self.h._worker(row["id"],lambda:False)
            self.assertTrue(closed.wait(2))
            start.assert_not_called()
            self.assertEqual(list((self.root/"runtime-cache").iterdir()), [])
            with self.h._db() as db:
                status = self.h._get(db,row["id"])["status"]
            self.assertEqual(status,"stopped")

    def test_world_timer_can_expire_while_downloading_java(self):
        with patch.object(harbor,"_requirements",return_value=""), \
                patch.object(harbor,"JAVA",self.root/"missing-java"), \
                patch.object(harbor.managed_java,"available",return_value=True), \
                patch.object(harbor.managed_java,"_fetch") as fetch, \
                patch.object(self.h,"_serve_java") as start:
            row = self.h.create(OWNER,dict(game="minecraft", hours=1),direct=True)
            def expire(major,cancelled):
                self.assertFalse(cancelled())
                with patch.object(harbor.time,"time",return_value=row["expires"]):
                    self.assertTrue(cancelled())
                    raise harbor.managed_java.Cancelled()
            fetch.side_effect = expire
            self.h._worker(row["id"],lambda:False)
            fetch.assert_called_once()
            start.assert_not_called()
            with self.h._db() as db:
                self.assertEqual(self.h._get(db,row["id"])["status"],"stopped")

    def test_host_dropdown_java_options(self):
        from app import GameHarbor
        from types import SimpleNamespace
        host = SimpleNamespace(harbor=self.h)
        def submit(body, actor=OWNER, scope="local"):
            return GameHarbor.api(host, "/api/harbor", actor, body, scope, "")
        body = dict(game="minecraft", world="creative", hours=1, version="1.21.4")
        with self.assertRaises(PermissionError):
            submit(body, "Guest", "guest")
        with self.assertRaises(ValueError):
            submit(dict(body, world="copy:"+"1"*32))
        harbor.EULA.write_text("eula=true"+chr(10))
        with patch.object(minecraft_versions, "releases", return_value=["1.21.4"]):
            with self.assertRaises(ValueError):
                submit(dict(body, version="invalid"))
            row = submit(body)
        self.assertEqual((row["version"], row["world"], row["hours"]), ("1.21.4", "creative", 1))
        self.launch.assert_called_once()

    def test_running_catalog_world_publishes_exact_invite_receipt(self):
        import app
        import fcntl
        import host
        import os
        from types import SimpleNamespace
        from unittest.mock import MagicMock
        ready = self.prepare()
        harbor.EULA.write_text("eula=true\n")
        item = pack_choice.handle(self.h, dict(action="start", revision=ready["revision"]))
        with self.h._db() as db:
            self.h._prepare(self.h._get(db, item["id"]))
            db.execute("UPDATE requests SET status='running' WHERE id=?", (item["id"],))
        directory = self.root/item["id"]
        properties = (directory/"server.properties").read_text()
        net = dict(address=self.h.bind, subnet="10.0.0.0/24")
        games = SimpleNamespace(harbor=self.h, access=SimpleNamespace(), terraria=MagicMock(),
                                valheim=MagicMock(), dedicated=MagicMock())
        games.terraria.rooms.return_value = []
        community = app.Community(games, self.root/"social")
        with (self.root/"active.lock").open("ab") as lock, patch.dict(os.environ, {}):
            fcntl.flock(lock, fcntl.LOCK_EX)
            room, = app.minecraft_rooms(self.h)
            self.assertTrue(room["Verified"])
            self.assertFalse(room["Restricted"])
            for untrusted in ("white-list=false\n", properties.replace("online-mode=true", "online-mode=false"),
                              properties.replace("enable-rcon=false", "enable-rcon=true")):
                (directory/"server.properties").write_text(untrusted)
                self.assertFalse(app.minecraft_rooms(self.h)[0]["Verified"])
            (directory/"server.properties").write_text(properties)
            # An unmodified release keeps its pin. A changed one becomes custom.
            self.assertNotIn("ModsDir", room)
            extra = directory/"mods/extra.jar"
            extra.write_bytes(b"extra")
            for _ in range(2):
                changed, = app.minecraft_rooms(self.h)
                self.assertEqual(changed["ModsDir"], str(directory/"mods"))
                self.assertEqual((changed["Session"], changed["SyncCode"]), (item["id"], ""))
                self.assertEqual((changed["Loader"], changed["LoaderVersion"]), ("fabric", "0.16.10"))
            extra.unlink()
            host.home_state(games, net)
            before = community.report()
            self.assertEqual(before, dict(IP=net["address"], Rooms=[room]))
            console = directory / "console.log"
            console.write_bytes(b"[12:00:00] [Server thread/INFO]: Done (1.0s)!\n"
                                b"[12:00:01] [Server thread/INFO]: Sam joined the game\n")
            self.assertEqual(community.report()["Rooms"][0]["Online"], ["Sam"])
            (directory/"server.properties").write_text(properties.replace("online-mode=true", "online-mode=false"))
            self.assertNotIn("Online", community.report()["Rooms"][0])
            (directory/"server.properties").write_text(properties)
            console.unlink()
            host.home_state(games, None)
            self.assertEqual(self.h.bind, "")
            for _ in range(2):
                report = community.report()
                self.assertEqual(report["IP"], "")
                paused, = report["Rooms"]
                self.assertEqual(paused, dict(room, Address="", Restricted=True, Players=[]))
            host.home_state(games, net)
            self.assertEqual(community.report(), before)
            host.home_state(games, None)
        # A stopped session must disappear even if its database row still says running.
        self.assertEqual(community.report(), dict(IP="", Rooms=[]))
        self.assertEqual(room["SyncCode"], f"GH1.{PROJECT}.{VERSION}.1.21.4.0.16.10.{sha512(self.pack)}")
        self.assertEqual(room["Version"], "1.21.4")

    def test_prepare_resolves_archive_and_launch_requires_explicit_confirmation(self):
        ready = self.prepare()
        self.assertEqual((ready["version"], ready["loader"]), ("1.21.4", "Fabric 0.16.10"))
        self.assertEqual(ready["url"], f"https://modrinth.com/modpack/{PROJECT}/version/{VERSION}")
        self.assertIn("omitted", ready["message"])
        self.assertEqual(pack_choice.handle(self.h, None), {"profiles":[ready]})
        self.launch.assert_not_called()
        self.api.reset_mock()
        self.transfer.reset_mock()
        start = dict(action="start", revision=ready["revision"])
        with self.assertRaisesRegex(ValueError, "EULA"):
            pack_choice.handle(self.h, start)
        harbor.EULA.write_text("eula=true\n")
        with patch.object(profile_session, "ready", side_effect=ValueError("Missing Java")), \
                self.assertRaisesRegex(ValueError, "Missing Java"):
            pack_choice.handle(self.h, start)
        self.launch.assert_not_called()
        row = pack_choice.handle(self.h, start)
        self.assertEqual((row["actor"], row["status"], row["world"], row["modpack"]),
                         (OWNER, "starting", "new", "catalog"))
        for field in ("version", "loader"):
            self.assertEqual(row[field], ready[field])
        self.assertEqual(row["mod_revision"], ready["revision"])
        with self.assertRaises(ValueError):
            pack_choice.handle(self.h, start)
        self.launch.assert_called_once()
        with self.h._db() as db:
            self.h._prepare(self.h._get(db, row["id"]))
        self.assertEqual((self.root / row["id"] / "server.jar").read_bytes(), self.launcher)
        self.api.assert_not_called()
        self.transfer.assert_not_called()

    def test_busy_job_survives_a_refresh_in_its_own_root(self):
        stop = threading.Event()
        self.api.side_effect = lambda path: (stop.wait(2), self.metadata(path))[1]
        job = pack_choice.handle(self.h, PREPARE)
        try:
            self.assertEqual(pack_choice.handle(self.h, None)["job"], job["job"])
            other = harbor.Harbor(self.root / "second")
            self.assertEqual(pack_choice.handle(other, None), {"profiles":[]})
            with self.assertRaises(ValueError):
                pack_choice.handle(other, dict(action="status", **job))
        finally:
            stop.set()
        self.assertEqual(self.finish(job)["state"], "ready")
        self.assertNotIn("job", pack_choice.handle(self.h, None))

    def test_reject_singleplayer_and_wrong_release_before_downloading(self):
        for obj, data in ((self.release, dict(loaders=["forge"])),
                          (self.release, dict(id="Wrong123")), (self.release, dict(environment="singleplayer_only"))):
            with patch.dict(obj, data):
                self.assertEqual(self.finish(pack_choice.handle(self.h, PREPARE))["state"], "failed")
        self.transfer.assert_not_called()
        self.launch.assert_not_called()

    def test_installed_client_pack_matches_26_without_copying_mods(self):
        self.info["server_side"] = "unsupported"
        self.release.update(environment="client_only", game_versions=["26.3"])
        self.index["dependencies"] = {"minecraft":"26.3", "fabric-loader":"0.20.1"}
        self.make_pack()
        instance = dict(project=PROJECT,release=VERSION,version="26.3",loader="Fabric 0.20.1",id="f"*64)
        command = dict(action="prepare_installed",id=instance["id"])
        with patch.object(client_packs, "installed",return_value=[]), self.assertRaises(ValueError):
            pack_choice.handle(self.h, command)
        self.api.assert_not_called()
        with patch.object(client_packs, "installed",return_value=[instance]):
            self.assertEqual(pack_choice.handle(self.h,dict(action="installed"))["instances"],[instance])
            with patch.dict(instance,version="26.4.1"):
                self.assertEqual(self.finish(pack_choice.handle(self.h, command))["state"],"failed")
            ready = self.finish(pack_choice.handle(self.h, command))
        self.assertTrue(ready["clientOnly"])
        self.assertEqual(ready["syncCode"], f"GH1.{PROJECT}.{VERSION}.26.3.0.20.1.{sha512(self.pack)}")
        folder = self.root / "profiles" / ready["revision"]
        self.assertEqual([p.name for p in folder.iterdir()],["profile.json"])
        harbor.EULA.write_text("eula=true\n")
        row = pack_choice.handle(self.h,dict(action="start",revision=ready["revision"]))
        row.update(status="running",address="10.0.0.5:25576")
        share.annotate(None, [row])
        self.assertIn(ready["syncCode"],row["share"])
        with patch.object(minecraft_versions, "install") as install, patch.object(minecraft_versions, "stage") as stage:
            runtimes.stage(self.root,ready["revision"],self.root/"game")
            install.assert_called_once_with(self.root, "26.3")
            stage.assert_called_once_with(self.root, "26.3",self.root/"game")

    def test_mixed_modrinth_pack_stages_only_verified_server_files(self):
        # Synthetic equivalent of Ultimate Vanilla+ 26.4.1.2. No publisher files.
        self.index["dependencies"] = {"minecraft":"26.4.1", "fabric-loader":"0.20.1"}
        self.release.update(game_versions=["26.4.1"])
        source = self.index["files"][0]
        source["env"] = {"client":"required"}  # An omitted server side is required.
        for path in ("mods/chat.jar.disabled", "resourcepacks/sky.zip", "shaderpacks/night.zip",
                     "mods/client.jar", "mods/optional.jar"):
            side = {"mods/client.jar":"unsupported", "mods/optional.jar":"optional"}.get(path, "required")
            self.index["files"].append(dict(source, path=path, env=dict(client="required",server=side)))
        client = archive({"fabric.mod.json": '{"id":"water","environment":"client"}'})
        self.index["files"].append(dict(path="mods/water.jar", downloads=["https://cdn.modrinth.com"+PREFIX+"water.jar"],
             fileSize=len(client), hashes={"sha512": sha512(client)}, env=dict(client="required",server="required")))
        self.pack = archive({"modrinth.index.json": json.dumps(self.index),
                             "overrides/config/settings.toml": b"unused",
                             "overrides/shaderpacks/Shader.zip.txt": b"unused",
                             "overrides/options.txt": b"unused"})
        self.release["files"][0].update(size=len(self.pack), hashes={"sha512":sha512(self.pack)})
        def fetch(host, path, limit, **kwargs):
            if path == PREFIX+"water.jar":
                kwargs["sink"].write(client)
                return b""
            return self.fetch(host, path, limit, **kwargs)
        self.transfer.side_effect = fetch
        with patch.object(runtimes, "_launcher", return_value=self.launcher) as launcher:
            ready = self.prepare()
        launcher.assert_called_once_with("26.4.1", "0.20.1")
        self.assertEqual(ready["version"], "26.4.1")
        target = self.root / "session"
        target.mkdir()
        runtimes.stage(self.root, ready["revision"], target)
        self.assertEqual({p.name for p in target.iterdir()}, {"server.jar", "mods"})
        self.assertEqual([p.read_bytes() for p in (target/"mods").iterdir()], [self.mod])
        self.assertEqual(self.transfer.call_count, 3)  # Pack and two candidates.
        self.launch.assert_not_called()

    def test_unmarked_client_pack_matches_vanilla(self):
        self.index["files"][0]["env"] = dict(client="required",server="unsupported")
        self.make_pack()
        with patch.object(runtimes, "_launcher") as launcher:
            ready = self.prepare()
            launcher.assert_not_called()
        self.assertTrue(ready["clientOnly"])
        self.assertEqual(self.transfer.call_count, 1)
        self.assertEqual([p.name for p in (self.root/"profiles"/ready["revision"]).iterdir()], ["profile.json"])

    def test_verified_client_descriptor_beats_required_server_hint(self):
        self.mod = archive({"fabric.mod.json": '{"id":"water","environment":"client"}'})
        self.index["files"][0].update(fileSize=len(self.mod), hashes=dict(sha512=sha512(self.mod)),
                                      env=dict(client="required",server="required"))
        self.make_pack()
        with patch.object(runtimes, "_launcher") as launcher:
            ready = self.prepare()
            launcher.assert_not_called()
        self.assertTrue(ready["clientOnly"])
        self.assertEqual(self.transfer.call_count, 2)
        self.assertEqual([p.name for p in (self.root/"profiles"/ready["revision"]).iterdir()], ["profile.json"])

    def test_ambiguous_client_descriptor_cannot_trigger_vanilla_fallback(self):
        self.mod = archive({"fabric.mod.json": '{"id":"bad","environment":"*","environment":"client"}'})
        self.index["files"][0].update(fileSize=len(self.mod), hashes=dict(sha512=sha512(self.mod)))
        self.make_pack()
        result = self.finish(pack_choice.handle(self.h, PREPARE))
        self.assertEqual(result["state"], "failed")
        self.assertIn("Fabric mod descriptor", result["message"])
        data = pack_choice.handle(self.h, None)
        self.assertEqual(data["profiles"], [])
        self.assertEqual(data["downloads"][0]["release"], VERSION)
        self.launch.assert_not_called()

    def test_no_vanilla_fallback_on_invalid_required_mod(self):
        source = self.index["files"][0]
        for row in (dict(source, env={"server":"not_supported"}), dict(source,path="mods/nested/server.jar"),
                    dict(source,hashes={"sha512":"a"*128}), dict(source,path="mods/foo.jar.disabled")):
            with tempfile.TemporaryDirectory() as temp, patch.object(catalog, "DOWNLOADS", Path(temp).resolve()):
                self.index["files"] = [row]
                self.make_pack()
                self.assertEqual(self.finish(pack_choice.handle(self.h, PREPARE))["state"], "failed")
        self.assertEqual(pack_choice.handle(self.h, None), {"profiles":[]})
        self.launch.assert_not_called()

    def test_archive_version_and_loader_must_match(self):
        for deps in ({"minecraft":"1.20.5"}, {"quilt-loader":"0.25.4"}, {"fabric-loader":"bad"}):
            with patch.dict(self.index["dependencies"], deps), tempfile.TemporaryDirectory() as temp, \
                    patch.object(catalog, "DOWNLOADS", Path(temp).resolve()):
                self.make_pack()
                self.assertEqual(self.finish(pack_choice.handle(self.h, PREPARE))["state"], "failed")
        self.assertEqual(pack_choice.handle(self.h, None)["profiles"], [])
        self.launch.assert_not_called()

    def test_forged_fields_absent_revision_and_tampered_metadata(self):
        for body in ([], {}, dict(action=[]), dict(action="add"), dict(PREPARE, command="other"),
                     dict(action="search", query="", loader="unknown"), dict(action="download", project=PROJECT, version=VERSION, url="other"), dict(action="start", revision="0"*64),
                     dict(action="start", revision="../test"), dict(action="start", revision="a"*64, owner=True)):
            with self.assertRaises(ValueError):
                pack_choice.handle(self.h, body)
        self.api.assert_not_called()
        revision = self.prepare()["revision"]
        (self.root / "profiles" / revision / "profile.json").write_text("{}")
        with self.assertRaises(ValueError):
            pack_choice.handle(self.h, dict(action="start", revision=revision))
        self.launch.assert_not_called()

class InviteFiles(unittest.TestCase):
    def test_real_files_control_invite_setup(self):
        import os
        with tempfile.TemporaryDirectory() as root:
            folder = Path(root)
            mods = folder / "mods"
            mods.mkdir()
            jar = mods / "a.jar"
            jar.write_bytes(b"mod")
            record = hashlib.sha256(b"mod").hexdigest() + "  mods/a.jar\n"
            pin = hashlib.sha256(record.encode()).hexdigest()
            meta = dict(version="1.12.2", loader="Forge 14.23.5.2860", project="tekkit-2",
                        release="1.2.6", technic=True)
            def scan():
                return runtimes.verified_invite(folder, folder, "rev", "live", meta["version"], meta["loader"])
            with patch.object(runtimes, "_load", return_value=(None, meta)), patch.dict(
                    runtimes._TECHNIC_MODS, {"tekkit-2": {pin}}):
                self.assertTrue(scan()[0].endswith(".tekkit-2.1.2.6"))
                old = jar.stat()
                jar.write_bytes(b"bad")
                os.utime(jar, ns=(old.st_atime_ns, old.st_mtime_ns))
                self.assertIsNone(scan())
                jar.write_bytes(b"mod")
                extra = mods / "nested"
                extra.mkdir()
                (extra / "more.jar").write_bytes(b"extra")
                self.assertIsNone(scan())
                (extra / "more.jar").unlink()
                (extra / "link").symlink_to(jar)
                self.assertIsNone(scan())
                (extra / "link").unlink()
                digest = hashlib.sha512(b"mod").hexdigest()
                jar.rename(mods / (digest + ".jar"))
                meta.update(technic=False, project="1234abcd", release="abcd1234", pack="d"*128,
                            loader="Fabric 0.16.14", files={digest: 3})
                self.assertTrue(scan()[1].startswith("GH1.1234abcd.abcd1234."))
                (mods / "mod_list.json").write_bytes(b"{}")
                self.assertIsNone(scan())
