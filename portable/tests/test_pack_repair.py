"""Re-preparing a damaged, immutable Fabric cache. No network or game launches."""
import hashlib
import io
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch
import zipfile

import runtimes


class Repair(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.profiles = self.root / "profiles"
        stream = io.BytesIO()
        with zipfile.ZipFile(stream, "w") as z:
            z.writestr("fabric.mod.json", '{"id":"demo","environment":"*"}')
        self.mod = stream.getvalue()
        self.digest = hashlib.sha512(self.mod).hexdigest()
        url = "https://cdn.modrinth.com/data/Pack0123/versions/Ver12345/mod.jar"
        entry = dict(path="mods/demo.jar", downloads=[url], fileSize=len(self.mod),
                     hashes={"sha512": self.digest})
        meta = dict(title="Test", number="1", minecraft=["1.21.4"], loaders=["fabric"],
                    sha512="a"*128, index=dict(files=[entry], dependencies={
                        "minecraft": "1.21.4", "fabric-loader": "0.16.10"}))
        self.enterContext(patch.object(runtimes.catalog, "verified_pack", return_value=(None, meta)))
        self.enterContext(patch.object(runtimes, "_launcher", return_value=b"example"))
        self.enterContext(patch.object(runtimes.shutil, "disk_usage")).return_value.free = 2**32
        self.fetch = self.enterContext(patch.object(runtimes.catalog, "_read",
                                      side_effect=lambda *a, sink, **k: sink.write(self.mod)))
        self.ready = self.prepare()
        self.revision = self.ready["revision"]
        self.target = self.profiles / self.revision
        self.modpath = self.target / "mods" / (self.digest + ".jar")

    def prepare(self):
        return runtimes._prepare(self.root, "Pack0123", "Ver12345", lambda **kw: None)

    def test_healthy_profile_untouched(self):
        paths = [self.target, self.modpath, self.target / "profile.json", self.target / "server.jar"]
        before = [p.stat().st_ino for p in paths]
        self.assertEqual(self.prepare(), self.ready)
        self.assertEqual([p.stat().st_ino for p in paths], before)
        self.assertEqual(list(self.profiles.iterdir()), [self.target])

    def test_bad_receipt_launcher_and_mod_replaced_with_staging_proof(self):
        for path in [self.target / "profile.json", self.target / "server.jar", self.modpath]:
            original = path.read_bytes()
            path.write_bytes(b"x" * len(original))
            self.assertEqual(self.prepare(), self.ready)
            self.assertEqual(path.read_bytes(), original)
        self.modpath.unlink()
        self.assertEqual(self.prepare(), self.ready)
        session = self.root / "session"
        session.mkdir()
        runtimes.stage(self.root, self.revision, session)
        self.assertEqual((session / "mods" / self.modpath.name).read_bytes(), self.mod)
        self.assertEqual((session / "server.jar").read_bytes(), b"example")

    def test_linked_components_and_profile_never_modify_worlds(self):
        world = self.root / "world"
        world.mkdir()
        level = world / "level.dat"
        level.write_bytes(b"saved")
        self.modpath.unlink()
        self.modpath.symlink_to(level)
        self.assertEqual(self.prepare(), self.ready)
        self.assertFalse(self.modpath.is_symlink())
        self.target.rename(self.root / "original")
        self.target.symlink_to(world)
        self.assertEqual(self.prepare(), self.ready)
        self.assertFalse(self.target.is_symlink())
        self.assertEqual(list(world.iterdir()), [level])
        self.assertEqual(level.read_bytes(), b"saved")

    def test_staging_failure_keeps_old_profile(self):
        self.modpath.write_bytes(b"keep this copy")
        self.fetch.side_effect = ValueError("interrupted")
        with self.assertRaises(ValueError):
            self.prepare()
        self.assertEqual(self.modpath.read_bytes(), b"keep this copy")
        self.assertEqual(list(self.profiles.iterdir()), [self.target])

    def test_failed_replacement_and_failed_final_read_restore_original(self):
        rename = os.rename
        def interrupt(src, dst, **kw):
            if src.startswith(".prepare-") and dst == self.revision:
                raise OSError("disk error")
            return rename(src, dst, **kw)
        self.modpath.write_bytes(b"old")
        for failure in (patch.object(os, "rename", side_effect=interrupt),
                        patch.object(runtimes, "profile", side_effect=ValueError("read failed"))):
            with failure, self.assertRaises((OSError, ValueError)):
                self.prepare()
            self.assertEqual(self.modpath.read_bytes(), b"old")
            self.assertEqual(list(self.profiles.iterdir()), [self.target])
