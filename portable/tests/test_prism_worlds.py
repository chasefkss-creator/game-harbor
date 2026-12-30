import gzip
import os
from pathlib import Path
import tempfile
from types import SimpleNamespace
import time
import unittest
from unittest.mock import patch

import backups
import prism
import prism_worlds


class PrismWorlds(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.object(prism, "INSTANCES", root/"instances"))
        self.enterContext(patch.object(prism, "BACKUPS", root/"backups"))
        self.running = self.enterContext(patch.object(prism, "_busy", return_value=""))
        self.config = prism.INSTANCES/"Pack"/"instance.cfg"
        self.game = self.config.parent/"minecraft"
        self.world = self.game/"saves"/"Mine"
        (self.world/"region").mkdir(parents=True)
        self.write_history(0, 0)
        (self.world/"level.dat").write_bytes(b"world")
        (self.world/"region"/"r.0.0.mca").write_bytes(b"before")
        (self.world/"session.lock").write_bytes(b"lock")

    def write_history(self, launched, played):
        self.config.write_text(f"[General]\nname=Pack\nlastLaunchTime={launched}\ntotalTimePlayed={played}\n")

    def test_snapshot_restore_retention(self):
        baseline = prism_worlds.before_play("Pack")
        listed = prism_worlds.listing()[0]
        path, profile = next(iter(listed["source"].values()))
        self.assertFalse((path/"session.lock").exists())
        prism_worlds.pin(path, True)
        prism_worlds.before_play("Pack")
        self.assertEqual(len(prism_worlds.listing()[0]["copies"]), 1)
        for n in range(5):
            (self.world/"region"/"r.0.0.mca").write_bytes(b"before"+bytes(n))
            prism_worlds.before_play("Pack")
        self.assertEqual(len(prism_worlds.listing()[0]["copies"]), 4)

        self.write_history(int(time.time() * 1000), 20)
        (self.world/"level.dat").write_bytes(b"updated")
        (self.world/"region"/"r.0.0.mca").write_bytes(b"after")
        self.running.side_effect = lambda *, allow_launcher=False: "" if allow_launcher else "Prism open"
        self.assertTrue(prism_worlds.finish_play("Pack", dict(lastPlayed=0, playTime=0), baseline))
        self.assertEqual({row["kind"] for row in prism_worlds.listing()[0]["copies"]}, {"start", "after"})
        self.running.side_effect = None
        prism_worlds.restore(path, profile, "Mine Restored")
        restored = self.world.with_name("Mine Restored")
        self.assertEqual((restored/"region"/"r.0.0.mca").read_bytes(), b"before")
        self.assertEqual((self.world/"region"/"r.0.0.mca").read_bytes(), b"after")
        with self.assertRaisesRegex(ValueError, "new save folder"):
            prism_worlds.restore(path, profile, "mine restored")

    def test_verify_copy_and_restore_check_bytes(self):
        prism_worlds.manual(prism_worlds.listing()[0])
        world, = prism_worlds.listing()
        copy, = world["copies"]
        path, profile = world["source"][copy["id"]]
        app = backups.Backups(SimpleNamespace())
        request = dict(action="verify", game="prism", world=world["id"], copy=copy["id"])

        def verify():
            app.handle(request)
            for _ in range(300):
                job = app.status()
                if not job["busy"]:
                    return job
                time.sleep(.01)
            self.fail("Verification timed out")

        for bad in (dict(game="valheim"), dict(copy="../other"), dict(path=str(path))):
            with self.assertRaises(ValueError):
                app.handle(request | bad)
        job = verify()
        self.assertIn("Checksum matched", job["message"])
        self.assertEqual(job["done"], 11)
        region = path/"region"/"r.0.0.mca"
        region.write_bytes(b"edited")
        disk = self.world.parent/"disk"
        disk.mkdir()
        with self.assertRaisesRegex(ValueError, "checksum"):
            app._export(world, copy, path, profile, dict(id=str(disk), free=1 << 30))
        self.assertFalse(list((disk/backups.FOLDER).iterdir()))
        self.assertIn("checksum", verify()["error"])
        with self.assertRaisesRegex(ValueError, "checksum"):
            prism_worlds.restore(path, profile, "Unsafe")
        self.assertFalse(self.world.with_name("Unsafe").exists())
        self.assertFalse(list(self.world.parent.glob(".harbor-world-*")))
        self.assertEqual(region.read_bytes(), b"edited")
        self.assertEqual((self.world/"region"/region.name).read_bytes(), b"before")
        region.unlink()
        self.assertIn("checksum", verify()["error"])
        region.symlink_to(self.config)
        self.assertIn("linked", verify()["error"])

    def test_export_checks_staged_bytes_even_if_source_is_intact(self):
        prism_worlds.manual(prism_worlds.listing()[0])
        world, = prism_worlds.listing()
        copy, = world["copies"]
        path, profile = world["source"][copy["id"]]
        disk = self.world.parent/"disk"
        disk.mkdir()
        checked = backups._checked

        def damage(reader, target, progress):
            record = checked(reader, target, progress)
            if target.name == "level.dat":
                target.write_bytes(b"other")
            return record

        with patch.object(backups, "_checked", damage), self.assertRaisesRegex(ValueError, "checksum"):
            backups.Backups(SimpleNamespace())._export(world, copy, path, profile, dict(id=str(disk), free=1 << 30))
        self.assertFalse(list((disk/backups.FOLDER).iterdir()))
        self.assertIn("Checksum matched", prism_worlds.verify(path, None))

    def test_legacy_and_unreadable_checksums(self):
        prism_worlds.before_play("Pack")
        world, = prism_worlds.listing()
        path, profile = next(iter(world["source"].values()))
        checksum = path.with_suffix(".sha256")
        checksum.write_bytes(b"a"*65)
        with self.assertRaisesRegex(ValueError, "checksum cannot be read"):
            prism_worlds.verify(path, None)
        checksum.unlink()
        checksum.symlink_to(self.config)
        with self.assertRaisesRegex(ValueError, "checksum cannot be read"):
            prism_worlds.restore(path, profile, "Linked")
        checksum.unlink()
        self.assertIn("Basic check only", prism_worlds.verify(path, None))
        self.assertFalse(checksum.exists())
        prism_worlds.restore(path, profile, "Older")
        self.assertEqual((self.world.with_name("Older")/"level.dat").read_bytes(), b"world")
        (path/"level.dat").unlink()
        with self.assertRaisesRegex(ValueError, "incomplete"):
            prism_worlds.verify(path, None)

    def test_repeated_failed_sessions_keep_the_first_copy(self):
        base = prism_worlds.base()/"Pack"/"Mine"
        prism_worlds.before_play("Pack")
        saved, = prism_worlds.dirs(base)
        for n in range(5):
            (self.world/"level.dat").write_bytes(bytes(n+1))
            prism_worlds.before_play("Pack")
        self.assertEqual((base/saved/"level.dat").read_bytes(), b"world")
        self.assertEqual(len(prism_worlds.dirs(base)), 4)
        self.assertEqual(len(list(base.glob("*.sha256"))), 4)
        self.assertFalse(list(base.glob(".retired-*")))

    def test_crash_metadata_and_link_rejection(self):
        reports = self.game/"crash-reports"
        reports.mkdir()
        report = reports/"crash-2026-12-29_17.00.00-client.txt"
        report.write_text("private")
        now = int(time.time() * 1000)
        os.utime(report, ns=((now-1000)*10**6, (now-1000)*10**6))
        self.assertEqual(prism.crash_at(self.config.parent, now-2000, now), now-1000)
        self.assertEqual(prism.crash_at(self.config.parent, now-500, now), 0)
        baseline = prism_worlds.before_play("Pack")
        self.write_history(now-2000, 10)
        (self.world/"level.dat").write_bytes(b"unconfirmed")
        self.assertFalse(prism_worlds.finish_play("Pack", dict(lastPlayed=0, playTime=0), baseline))
        self.assertEqual([c["kind"] for c in prism_worlds.listing()[0]["copies"]], ["start"])
        (self.world/"linked").symlink_to(report)
        with self.assertRaisesRegex(ValueError, "linked or unsupported"):
            prism_worlds.before_play("Pack")
        listed = prism_worlds.listing()[0]
        self.assertEqual([c["kind"] for c in listed["copies"]], ["start"])
        self.assertFalse(any(prism_worlds.base().rglob(".harbor-world-*")))

    def test_copy_on_another_drive(self):
        root = prism.INSTANCES.parent
        drive = root/"drive"
        drive.mkdir()
        host = root/"host"
        host.mkdir()
        app = backups.Backups(SimpleNamespace(harbor=SimpleNamespace(root=host)))
        prism_worlds.before_play("Pack")
        world = prism_worlds.listing()[0]
        item, = world["copies"]
        path, profile = world["source"][item["id"]]
        app._export(world, item, path, profile, dict(id=str(drive), label="Test disk", free=2**30))
        exported, = (drive/backups.FOLDER).iterdir()
        record = backups._record(exported)
        self.assertEqual(record["Profile"], {"instance": "Pack"})
        app._import(exported, record, "Restored from drive")
        self.assertEqual((self.world.with_name("Restored from drive")/"level.dat").read_bytes(), b"world")

    def test_one_bad_world_does_not_block_healthy_backups(self):
        bad = self.world.with_name("Broken")
        bad.mkdir()
        (bad/"level.dat").write_bytes(b"")
        self.world.with_name("Linked").symlink_to(self.world)
        with self.assertRaisesRegex(ValueError, "Broken"):
            prism_worlds.before_play("Pack")
        copies = [p for p in (prism_worlds.base()/"Pack"/"Mine").glob("start-*") if p.is_dir()]
        self.assertEqual(len(copies), 1)
        self.assertEqual((copies[0]/"level.dat").read_bytes(), b"world")
        with prism.LOCK, self.assertRaisesRegex(ValueError, "Wait"):
            prism_worlds.pin(copies[0], True)

    def test_play_restored_world(self):
        (self.config.parent/"mmc-pack.json").write_text('{"components":[{"uid":"net.minecraft","version":"26.3"}]}')
        raw = gzip.compress(b"\x0a\0\0\x0a\0\x04Data\x03\0\x01n\0\0\0\x01\x08\0\x09LevelName\0\x04Home\0\0")
        (self.world/"level.dat").write_bytes(raw)
        prism_worlds.before_play("Pack")
        item, = prism_worlds.listing()
        app = backups.Backups(SimpleNamespace(harbor=SimpleNamespace(bind="localhost")))

        def run(**args):
            app.handle(args)
            for _ in range(300):
                job = app.status()
                if not job["busy"]:
                    return job
                time.sleep(.01)
            self.fail("Backup job timed out")

        with patch("workshop.subprocess.Popen") as launch, patch.object(prism_worlds, "after_play") as watch:
            result = run(action="restore", game="prism", world=item["id"], copy=item["copies"][0]["id"], name="Different folder")
            self.assertEqual(result["error"], "")
            target = result["restored"]
            self.assertEqual(target["title"], "Home")
            self.assertEqual(target["folder"], "Different folder")
            play = dict(action="play", world=target["id"], quick=True, confirm=True)
            for bad in (dict(confirm=False), dict(world="Mine"), dict(skipBackup=True)):
                with self.assertRaises(ValueError):
                    app.handle(play | bad)
            self.running.return_value = "Prism open"
            self.assertIn("Prism open", run(**play)["error"])
            launch.assert_not_called()
            self.running.return_value = ""
            self.assertIn("Launch requested", run(**play)["message"])
            self.assertEqual(launch.call_args.args[0][1:], ["--launch", "Pack", "--world", "Different folder"])
            self.assertIn("Different folder", watch.call_args.args[2])
            self.assertTrue(any((prism_worlds.base()/"Pack"/"Different folder").glob("start-*/level.dat")))
            self.assertEqual(run(**(play | dict(quick=False)))["error"], "")
            self.assertEqual(launch.call_args.args[0][1:], ["-l", "Pack"])
            restored = self.world.with_name("Different folder")/"level.dat"
            self.assertEqual(restored.read_bytes(), raw)
            restored.write_bytes(b"changed")
            self.assertIn("changed", run(**play)["error"])
            self.assertEqual(launch.call_count, 2)
