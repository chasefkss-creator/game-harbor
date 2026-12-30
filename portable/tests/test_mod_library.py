"""My Mods owner actions against throwaway Prism and Downloads directories."""
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch
import zipfile

import custom_packs
import mod_library as library
import mod_sources
import prism


MR, CF, GAME = "modrinth", "curseforge", "26.3"
STAMP = "2026-10-01T20:01:00Z"


def jar(mod_id="demo", game="26.3", **extra):
    data = io.BytesIO()
    with zipfile.ZipFile(data, "w", zipfile.ZIP_DEFLATED) as z:
        descriptor = dict(id=mod_id, version="1.0", depends={"minecraft": game}, **extra)
        z.writestr("fabric.mod.json", json.dumps(descriptor))
    return data.getvalue()


def sha1(data):
    return hashlib.sha1(data, usedforsecurity=False).hexdigest()


class Library(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.host = SimpleNamespace(root=root / "host")
        self.instances, self.downloads = root / "instances", root / "Downloads"
        self.enterContext(patch.object(prism, "INSTANCES", self.instances))
        self.enterContext(patch.object(prism, "BACKUPS", root / "backups"))
        self.enterContext(patch.object(library, "DOWNLOADS", self.downloads))
        self.enterContext(patch.object(library, "PLANS", {}))
        self.enterContext(patch.object(mod_sources, "_KEY", ""))
        self.enterContext(patch("socket.socket", side_effect=AssertionError("offline only")))
        self.idle = self.enterContext(patch.object(prism, "_idle"))
        self.enterContext(patch.object(prism.shutil, "disk_usage", return_value=SimpleNamespace(free=2**38)))
        self.downloads.mkdir()
        self.original = self.instances / "Starter"
        self.original.mkdir(parents=True)
        self.mods = self.original / "minecraft/mods"
        (self.original / "instance.cfg").write_text(
            "[General]\nname=Private name\nPreLaunchCommand=private\nnotes=private notes\n")
        self.manifest = self.original / "mmc-pack.json"
        self.manifest.write_text(json.dumps({"components": [
            {"uid": "net.minecraft", "version": GAME},
            {"uid": "net.fabricmc.fabric-loader", "version": "0.20.1"}]}))
        self.payload = jar()
        self.revision = custom_packs.inspect_instance("Starter")["revision"]

    def call(self, action, **fields):
        body = dict(action=action, instance="Starter", revision=self.revision)
        body.update(fields)
        return library.handle(self.host, body)

    def add(self, result, name="New Profile", confirm=True):
        return self.call("add", name=name, plan=result["plan"], confirm=confirm)

    def local(self, data=None):
        (self.downloads / "demo.jar").write_bytes(self.payload if data is None else data)
        row, = self.call("downloads")["files"]
        return self.call("local", id=row["id"])

    def snapshot(self):
        return {str(f.relative_to(self.original)): f.read_bytes() for f in self.original.rglob("*") if f.is_file()}

    def original_only(self):
        self.assertEqual(list(self.instances.iterdir()), [self.original])

    def modrinth(self, environment="client_only"):
        # Exercise real resolution, transport checks and metadata creation, with no HTTP.
        info = dict(id="Project1", slug="demo", title='Demo "Mod"', status="approved", project_type="mod")
        file = dict(primary=True, size=len(self.payload), filename="demo.jar",
                    url="https://cdn.modrinth.com/data/Project1/versions/Release1/demo.jar",
                    hashes=dict(sha1=sha1(self.payload), sha512=hashlib.sha512(self.payload).hexdigest()))
        release = dict(id="Release1", project_id="Project1", loaders=["fabric"], game_versions=[GAME],
                       status="listed", name="Demo", version_number="1", version_type="release",
                       date_published=STAMP, files=[file], environment=environment,
                       dependencies=[])
        records = {"project/Project1": info, "project/Project1/version": [release], "version/Release1": release}
        self.enterContext(patch.object(mod_sources.catalog, "_api", side_effect=lambda k, **kw: records[k]))
        return self.enterContext(patch.object(mod_sources.catalog, "_read",
                                               side_effect=lambda *a, **kw: kw["sink"].write(self.payload)))

    def curseforge(self, allowed=True):
        project = dict(id=321, name="Demo", slug="demo-mod", classId=6, gameId=432, status=4,
                       isAvailable=True, allowModDistribution=allowed)
        file = dict(id=1234056, modId=321, gameId=432, isAvailable=True, fileStatus=4,
                    fileName="demo.jar", fileLength=len(self.payload), displayName="Demo",
                    hashes=[dict(algo=1, value=sha1(self.payload))], gameVersions=["Fabric", GAME],
                    releaseType=1, fileDate=STAMP, dependencies=[],
                    downloadUrl="https://edge.forgecdn.net/files/1234/56/demo.jar")
        records = {"321": project, "321/files": [file], "321/files/1234056": file}
        self.enterContext(patch.object(mod_sources, "_cf", side_effect=lambda k, **kw: records[k]))
        return self.enterContext(patch.object(mod_sources, "_cf_read",
                                               side_effect=lambda *a, **kw: kw["sink"].write(self.payload)))

    def test_empty_instance_and_keyless_browser_to_downloads(self):
        profile = custom_packs.inspect_instance("Starter")
        self.assertEqual(profile["mods"], [])
        self.assertFalse(self.mods.exists())
        with self.assertRaises(ValueError):
            custom_packs.export("Starter", self.revision)
        result = self.call("search", source=CF, query="Example")
        self.assertEqual(result["results"], [])
        self.assertIn("browser", result["message"])
        previous = self.snapshot()
        plan = self.local()
        self.assertIn("Local file", plan["message"])
        self.assertNotIn(str(self.downloads), repr(plan))
        self.original_only()
        self.assertEqual(self.add(plan), {"ok": True, "instance": "New Profile"})
        installed = self.instances / "New Profile"
        self.assertEqual((installed / "minecraft/mods/demo.jar").read_bytes(), self.payload)
        self.assertNotIn("private", (installed / "instance.cfg").read_text().lower())
        self.assertEqual(previous, self.snapshot())
        self.assertFalse(self.mods.exists())
        self.assertEqual((self.downloads / "demo.jar").read_bytes(), self.payload)
        self.assertEqual(self.idle.call_count, 2)

    def test_modrinth_new_profile_reexports_exact_reference(self):
        transport = self.modrinth()
        release, = self.call("versions", source=MR, project="Project1")["versions"]
        plan = self.call("plan", source=MR, project="Project1", release=release["release"])
        transport.assert_not_called()
        self.assertNotIn("cdn.modrinth.com", repr(plan))
        self.assertNotIn("sha1", repr(plan))
        self.add(plan)
        transport.assert_called_once()
        profile, details = custom_packs._inspect("New Profile", {})
        row, = profile["mods"]
        self.assertEqual(row["name"], 'Demo "Mod"')
        self.assertEqual(row["side"], "client")
        self.assertTrue(row["available"])
        self.assertEqual(library._known(details), {(MR, "Project1"): "Release1"})
        raw, missing = custom_packs.export("New Profile", profile["revision"])
        self.assertEqual(missing, [])
        with zipfile.ZipFile(io.BytesIO(raw)) as package:
            file, = json.loads(package.read("modrinth.index.json"))["files"]
            self.assertEqual(file["hashes"]["sha512"], hashlib.sha512(self.payload).hexdigest())
            self.assertEqual(file["env"]["server"], "unsupported")

    def test_reuse_checks_contents_and_never_links_a_profile_to_the_cache(self):
        get = self.modrinth()
        def add(name):
            self.add(self.call("plan", source=MR, project="Project1", release="Release1"), name)
            installed = self.instances / name / "minecraft/mods/demo.jar"
            self.assertEqual(installed.read_bytes(), self.payload)
            self.assertEqual(installed.stat().st_nlink, 1)
        cache = self.host.root / "mod-downloads"
        add("One")
        entry, = cache.iterdir()
        add("Two")
        get.assert_called_once()
        for n, payload in enumerate((b"short", b"x"*len(self.payload))):
            entry.write_bytes(payload)
            add("Repair " + str(n))
            self.assertEqual(entry.read_bytes(), self.payload)
        self.assertEqual(get.call_count, 3)
        target = self.downloads / "external.jar"
        target.write_bytes(self.payload)
        entry.unlink()
        entry.symlink_to(target)
        add("Symlink")
        self.assertTrue(entry.is_symlink())
        entry.unlink()
        entry.hardlink_to(target)
        add("Hardlink")
        self.assertEqual(target.stat().st_nlink, 2)
        self.assertEqual(get.call_count, 5)
        self.assertEqual(target.read_bytes(), self.payload)
        self.assertEqual((self.instances / "One/minecraft/mods/demo.jar").read_bytes(), self.payload)

    def test_cache_limits_and_interrupted_writes(self):
        get = self.modrinth()
        def add(name):
            self.add(self.call("plan", source=MR, project="Project1", release="Release1"), name)
        cache = self.host.root / "mod-downloads"
        cache.mkdir(parents=True)
        stray = cache / "other.jar"
        stray.write_bytes(b"other")
        partial = cache / ("a"*64 + ".part")
        partial.write_bytes(b"partial")
        old = cache / ("b"*64 + ".jar")
        old.write_bytes(b"older")
        with patch.object(library, "CACHE_BYTES", len(self.payload)):
            add("First")
        self.assertFalse(old.exists())
        self.assertFalse(partial.exists())
        self.assertEqual(stray.read_bytes(), b"other")
        entry, = [f for f in cache.iterdir() if f != stray]
        entry.unlink()
        real = os.rename
        def interrupted(src, *args, **kwargs):
            if str(src).endswith(".part"):
                raise OSError("out of space")
            return real(src, *args, **kwargs)
        with patch.object(os, "rename", side_effect=interrupted):
            add("Second")
        self.assertEqual(list(cache.iterdir()), [stray])
        cache.rename(cache.with_name("old"))
        cache.symlink_to(self.downloads, target_is_directory=True)
        add("Third")
        self.assertEqual(list(self.downloads.iterdir()), [])
        self.assertEqual(get.call_count, 3)

    def test_cached_curseforge_jar_still_needs_an_automatic_release(self):
        self.enterContext(patch.object(mod_sources, "_KEY", "test"))
        get = self.curseforge()
        def plan():
            return self.call("plan", source=CF, project="321", release="1234056")
        self.add(plan(), "First")
        self.add(plan(), "Second")
        get.assert_called_once()
        self.curseforge(False)
        with self.assertRaises(ValueError):
            self.add(plan(), "Manual")
        self.assertFalse((self.instances / "Manual").exists())

    def test_curseforge_redistribution_requires_separate_copy(self):
        transport = self.curseforge()
        release, = self.call("versions", source=CF, project="321")["versions"]
        self.assertFalse(release["manual"])
        plan = self.call("plan", source=CF, project="321", release=release["release"])
        transport.assert_not_called()
        self.add(plan)
        transport.assert_called_once()
        profile, details = custom_packs._inspect("New Profile", {})
        self.assertEqual(library._known(details), {(CF, "321"): "1234056"})
        raw, missing = custom_packs.export("New Profile", profile["revision"])
        self.assertEqual(missing, ["demo.jar"])
        with zipfile.ZipFile(io.BytesIO(raw)) as package:
            row, = json.loads(package.read("game-harbor.missing.json"))
            self.assertEqual(row["curseSlug"], "demo-mod")
            self.assertEqual(row["curseProject"], 321)
            self.assertEqual(row["curseFile"], 1234056)
            self.assertNotIn("download", row)

    def test_manual_file_has_author_link_and_no_approved_plan(self):
        transport = self.curseforge(False)
        plan = self.call("plan", source=CF, project="321", release="1234056")
        row, = plan["mods"]
        self.assertTrue(row["manual"])
        self.assertEqual(row["url"], "https://www.curseforge.com/minecraft/mc-mods/demo-mod/files/1234056")
        self.assertNotIn(plan["plan"], library.PLANS)
        with self.assertRaises(ValueError):
            self.add(plan)
        transport.assert_not_called()
        self.original_only()

    def test_only_regular_top_level_downloads_are_eligible(self):
        path = self.downloads / "demo.jar"
        path.write_bytes(self.payload)
        for name in ("CON.jar", ".secret.jar", "note.txt", "bad?.jar"):
            (self.downloads / name).write_bytes(b"ignored")
        (self.downloads / "zero.jar").touch()
        (self.downloads / "alias.jar").symlink_to(path)
        (self.downloads / "folder.jar").mkdir()
        os.mkfifo(self.downloads / "pipe.jar")
        row, = self.call("downloads")["files"]
        self.assertEqual(set(row), {"file", "size", "id"})
        self.assertEqual(row["file"], "demo.jar")
        with self.assertRaises(ValueError):
            self.call("local", id="../demo.jar")
        path.write_bytes(jar("changed"))
        with self.assertRaises(ValueError):
            self.call("local", id=row["id"])
        with self.assertRaises(ValueError):
            self.call("local", id=row["id"], file="demo.jar")
        self.original_only()

    def test_wrong_game_bad_jar_and_duplicate_are_rejected(self):
        for data in (b"invalid", jar(game="1.21.4"), jar(game="<26.3"), jar(game=">26.3")):
            with self.assertRaises(ValueError):
                self.local(data)
        self.mods.mkdir(parents=True)
        (self.mods / "old.jar").write_bytes(self.payload)
        self.revision = custom_packs.inspect_instance("Starter")["revision"]
        with self.assertRaisesRegex(ValueError, "already enabled"):
            self.local()
        with self.assertRaisesRegex(ValueError, "filename"):
            (self.mods / "DEMO.jar").write_bytes(jar("other"))
            self.revision = custom_packs.inspect_instance("Starter")["revision"]
            self.local(jar("another"))
        self.original_only()

    def test_stale_confirmation_replay_scope_and_expiry(self):
        plan = self.local()
        with self.assertRaises(ValueError):
            self.add(plan, confirm=False)
        self.assertIn(plan["plan"], library.PLANS)
        with patch.object(self.host, "root", self.instances):
            with self.assertRaises(ValueError):
                self.add(plan)
        plan = self.local()
        with patch.object(library.time, "monotonic", return_value=10**12):
            with self.assertRaises(ValueError):
                self.add(plan)
        plan = self.local()
        self.manifest.write_text(self.manifest.read_text() + " ")
        with self.assertRaisesRegex(ValueError, "changed"):
            self.add(plan)
        self.revision = custom_packs.inspect_instance("Starter")["revision"]
        with self.assertRaisesRegex(ValueError, "expired"):
            self.add(plan)
        self.original_only()
        plan = self.local()
        self.add(plan)
        with self.assertRaisesRegex(ValueError, "expired"):
            self.add(plan, name="Replay")
        self.assertFalse((self.instances / "Replay").exists())

    def test_replace_local_after_review_or_start_prism_during_copy(self):
        plan = self.local()
        path = self.downloads / "demo.jar"
        path.write_bytes(jar("other"))
        with self.assertRaisesRegex(ValueError, "changed"):
            self.add(plan)
        self.original_only()
        plan = self.local()
        self.idle.side_effect = [None, ValueError("Prism started")]
        with self.assertRaisesRegex(ValueError, "Prism started"):
            self.add(plan)
        self.original_only()

    def test_original_and_staging_safe_on_wrong_hash_or_disk_error(self):
        self.mods.mkdir(parents=True)
        (self.mods / "base.jar").write_bytes(jar("base"))
        (self.mods / "disabled.jar.disabled").write_bytes(jar("disabled"))
        (self.mods.parent / "options.txt").write_text("private")
        self.revision = custom_packs.inspect_instance("Starter")["revision"]
        previous = self.snapshot()
        transfer = self.modrinth()
        for mode in ("hash", "disk", "short"):
            def fail(*args, **kwargs):
                if mode == "disk":
                    raise OSError("full")
                kwargs["sink"].write(b"x" * (len(self.payload) if mode == "hash" else 1))
            transfer.side_effect = fail
            plan = self.call("plan", source=MR, project="Project1", release="Release1")
            with self.assertRaises(ValueError):
                self.add(plan)
            self.assertEqual(previous, self.snapshot())
            self.original_only()
            self.assertNotIn(plan["plan"], library.PLANS)
        self.add(self.local())
        location = self.instances / "New Profile/minecraft"
        self.assertEqual((location / "mods/base.jar").read_bytes(), (self.mods / "base.jar").read_bytes())
        self.assertFalse((location / "mods/disabled.jar.disabled").exists())
        self.assertFalse((location / "options.txt").exists())
        self.assertEqual(previous, self.snapshot())

    def test_source_changes_during_transfer_cancel_publication(self):
        transfer = self.modrinth()
        plan = self.call("plan", source=MR, project="Project1", release="Release1")
        def change(*args, **kwargs):
            self.mods.mkdir(parents=True)
            (self.mods / "other.jar").write_bytes(jar("other"))
            kwargs["sink"].write(self.payload)
        transfer.side_effect = change
        with self.assertRaisesRegex(ValueError, "changed"):
            self.add(plan)
        self.original_only()

    def test_duplicate_extend_callback_receives_only_stage_and_cleanup_on_failure(self):
        self.mods.mkdir(parents=True)
        (self.mods / "base.jar").write_bytes(jar("base"))
        previous = self.snapshot()
        def cancel(stage):
            self.assertEqual(stage.parent.parent.parent, self.instances)
            self.assertTrue(stage.parent.parent.name.startswith(".harbor-copy-"))
            self.assertNotEqual(stage, self.mods)
            (stage / "base.jar").write_bytes(b"stage only")
            raise ValueError("cancel copy")
        with prism._directory(self.original) as fd:
            with self.assertRaisesRegex(ValueError, "cancel copy"):
                prism._duplicate("Starter", fd, (self.original / "instance.cfg").read_bytes(), "Test", extend=cancel)
        self.assertEqual(self.snapshot(), previous)
        self.original_only()

    def test_local_jar_conflict_declared_by_installed_mod_blocks_review(self):
        self.mods.mkdir(parents=True)
        (self.mods / "base.jar").write_bytes(jar("base", breaks={"demo": ">=1"}))
        self.revision = custom_packs.inspect_instance("Starter")["revision"]
        with self.assertRaisesRegex(ValueError, "base doesn’t work with demo"):
            self.local()
        self.assertFalse(library.PLANS)
        self.original_only()

    def test_dependency_graph_cycle_stable_preference_and_installed_match(self):
        library._check_version({"depends":{"minecraft":">=1.21.0"}},"1.21")
        with self.assertRaises(ValueError):
            library._check_version({"depends":{"minecraft":">1.21"}},"1.21.0")
        def resolve(source, game, pid, rid):
            deps = ([dict(project="Library1", release=""), dict(project="Library1", release="Release2")]
                    if pid == "Project1" else [dict(project="Project1", release="Release1")])
            return dict(source=source, project=pid, release=rid, file=pid + ".jar", size=1, manual=False,
                        sha1="a"*40, sha512="b"*128, dependencies=deps)
        stable = {"versions": [dict(release="Preview1", type="beta"), dict(release="Release2", type="release")]}
        installed = {"id": ({}, dict(url="https://cdn.modrinth.com/data/Library1/versions/Release2/lib.jar"), {})}
        with patch.object(mod_sources, "resolve", side_effect=resolve) as lookup, \
             patch.object(mod_sources, "versions", return_value=stable) as versions:
            rows = library._resolve(MR, GAME, "Project1", "Release1", {})
            self.assertFalse(rows[1]["reuseInstalled"])  # The second edge pins the exact release.
            self.assertEqual([r["release"] for r in rows], ["Release1", "Release2"])
            self.assertEqual(lookup.call_count, 2)
            versions.assert_called_once_with(MR, GAME, "Library1")
            self.assertEqual(len(library._resolve(MR, GAME, "Project1", "Release1", installed)), 1)
            with self.assertRaisesRegex(ValueError, "already enabled"):
                library._resolve(MR, GAME, "Library1", "Release2", installed)
            versions.return_value = {"versions": [dict(release="Preview1", type="beta")]}
            with self.assertRaisesRegex(ValueError, "no stable"):
                library._resolve(MR, GAME, "Project1", "Release1", {})
            versions.return_value = {"versions": [dict(release="Release3", type="release")]}
            with self.assertRaisesRegex(ValueError, "different versions"):
                library._resolve(MR, GAME, "Project1", "Release1", {})

    def test_conflicting_catalog_and_descriptor_sides_cancel_copy(self):
        for listed, actual in (("client_only", "server"), ("dedicated_server_only", "client")):
            with self.subTest(listed=listed):
                self.payload = jar(environment=actual)
                transfer = self.modrinth(environment=listed)
                plan = self.call("plan", source=MR, project="Project1", release="Release1")
                with self.assertRaises(ValueError):
                    self.add(plan)
                transfer.assert_called_once()
                self.original_only()

    def test_cross_catalog_duplicate_id_rolls_back(self):
        self.mods.mkdir(parents=True)
        (self.mods / "other.jar").write_bytes(self.payload)
        self.revision = custom_packs.inspect_instance("Starter")["revision"]
        transport = self.curseforge()
        plan = self.call("plan", source=CF, project="321", release="1234056")
        with self.assertRaisesRegex(ValueError, "duplicates"):
            self.add(plan)
        transport.assert_called_once()
        self.original_only()
