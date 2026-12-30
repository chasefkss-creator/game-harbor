"""Temporary worlds only. No Steam games or Workshop code run in CI."""
import json
import secrets
from pathlib import Path
import sys
import tempfile
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1]/"runtime"))
import terraria


class Profiles(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.home = Path(root.name)
        self.game = terraria.Terraria(self.home)
        self.enterContext(patch.object(terraria, "steam_server", return_value=None))
        self.p = dict(name="Island", new=True, seed="42", players=5, message="Welcome", action="profile")

    def action(self, **params):
        return self.game.handle("192.168.1.22", params or None)

    def test_offline_profile_and_copy(self):
        dummy = secrets.token_hex(8)
        data = self.action(**self.p, password=dummy)
        self.assertFalse(data["installed"])
        self.assertNotIn(dummy, json.dumps(data))
        self.assertNotIn(dummy, (self.game.base/"Island.profile.json").read_text())
        self.game = terraria.Terraria(self.home)
        self.assertEqual(self.action()["profiles"][0]["players"], 5)
        self.action(**dict(self.p, new=False, players=7))
        with self.assertRaises(ValueError):
            self.action(**dict(self.p, new=False, seed="99"))
        world = self.game.base/"Island.wld"
        world.write_bytes(b"original")
        snap = self.action(action="backup", name="Island")["profiles"][0]["backups"][0]
        world.write_bytes(b"newer")
        request = dict(action="restore", name="Island", backup=snap, copyName="Copy")
        self.action(**request)
        self.assertEqual((self.game.base/"Copy.wld").read_bytes(), b"original")
        self.assertEqual(world.read_bytes(), b"newer")
        with self.assertRaises(ValueError):
            self.action(**request)
        (self.game.base/"snapshots"/"Island"/snap).write_bytes(b"tampered")
        with self.assertRaises(ValueError):
            self.action(**dict(request, copyName="Other"))
        self.assertFalse((self.game.base/"Other.wld").exists())

    def test_missing_world_is_never_regenerated(self):
        self.action(**self.p)
        saved = self.game.base/"Island.profile.json"
        draft = saved.read_bytes()
        request = dict(self.p, new=False, action="start")
        # A one-time draft can start. Its permission is consumed before launch.
        self.game._save_profile(request, starting=True)
        with patch.object(terraria, "steam_server", return_value=self.home/"fake"), \
                patch.object(terraria, "free_port", return_value=7777), \
                patch.object(terraria.subprocess, "Popen") as spawn:
            with self.assertRaisesRegex(ValueError, "missing"):
                self.action(**dict(request, pendingCreation=True))
            saved.write_text(json.dumps(self.p))
            with self.assertRaisesRegex(ValueError, "missing"):
                self.action(**request)
            saved.write_bytes(draft)
            native = self.game.base/"Island.wld.bak"
            native.write_bytes(b"history")
            with self.assertRaisesRegex(ValueError, "missing"):
                self.action(**request)
            native.unlink()
            world = self.game.base/"Island.wld"
            world.write_bytes(b"original")
            self.action(action="backup",name="Island")
            world.unlink()
            with self.assertRaisesRegex(ValueError, "missing"):
                self.action(**request)
            saved.unlink()
            with self.assertRaisesRegex(ValueError, "missing"):
                self.action(**dict(request, new=True))
            snap = self.action()["profiles"][0]["backups"][0]
            self.action(action="restore",name="Island",backup=snap,copyName="Recovered")
            self.assertEqual((self.game.base/"Recovered.wld").read_bytes(), b"original")
            spawn.assert_not_called()

    def test_invalid_and_modded(self):
        for bad in (dict(name="../x"),dict(seed="0\nport=1234"),dict(message="x\nupnp=1"),
                    dict(mods="32"), dict(modded=True,mods="../bad"), dict(modded=True,mods="4,4")):
            with self.assertRaises(ValueError):
                self.action(**dict(self.p, **bad))
        mod = dict(self.p, modded=True, mods="123,456")
        self.action(**mod)
        with self.assertRaisesRegex(ValueError, "Host & Play"):
            self.action(**dict(mod, action="start", new=False))
        with self.assertRaises(ValueError):
            self.action(**dict(self.p,new=False))
        apps = self.home/"steamapps"
        root = apps/"workshop/content/1281930"
        folder = root/"123/2025.12"
        folder.mkdir(parents=True)
        (folder/"Foo.tmod").write_bytes(b"not executable")
        (root/"456").symlink_to(folder, target_is_directory=True)
        with patch.object(terraria, "libraries", return_value=[apps]):
            self.assertEqual(self.action(action="workshop"), {"123":"Foo"})

    def test_legacy_save_and_symlink(self):
        self.game.base.mkdir()
        world = self.game.base/"Legacy.wld"
        world.write_bytes(b"legacy")
        self.assertTrue(self.action()["profiles"][0]["generated"])
        self.action(action="profile", name="Legacy", new=False)
        folder = self.game.base/"snapshots/Legacy"
        def save(kind, text):
            world.write_bytes(text.encode())
            terraria.copy_world(world, folder, kind)
        def kinds():
            names = [n.split("-")[0] for n in self.action()["profiles"][0]["backups"]]
            return {k: names.count(k) for k in names}
        for n in range(9):
            save("auto", f"session{n}")
            save("auto", f"session{n}")  # Unchanged, so no second copy.
        self.assertEqual(kinds(), dict(auto=6))
        for n in range(9):
            save("start", f"crash{n}")  # Failed starts never push out good saves.
        self.assertEqual(kinds(), dict(auto=6, start=3))
        save("auto", "crash8")  # It loaded and stopped cleanly after all.
        self.assertEqual(kinds()["start"], 2)
        self.assertEqual((folder/terraria.snapshots(folder)[0]).read_text(), "crash8")
        (self.game.base/"Link.wld").symlink_to(world)
        with self.assertRaises(ValueError):
            self.action(action="backup",name="Link")


if __name__ == "__main__":
    unittest.main()
