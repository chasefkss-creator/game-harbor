"""Copies of Zomboid and Palworld worlds around crashes. No server runs here."""
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest import mock

import copies
import dedicated


class DedicatedBackups(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.host = dedicated.Dedicated(self.root)
        self.id = "a"*32
        self.folder = self.root/"dedicated/palworld/rooms"/self.id
        self.folder.mkdir()
        row = dict(game="palworld", creator="Host", network="lan", hours=0, preset="standard", settings={}, mods=[],
                   admin="x", password="", members=[], invite="", name="Pals")
        dedicated._write(self.folder/"room.json", row)
        self.level = self.folder/"world/Saved/SaveGames/0/GUID/Level.sav"
        self.level.parent.mkdir(parents=True)

    def save(self, text):
        self.level.write_text(text)

    def status(self, status):
        dedicated.write_status(self.folder, status, "")

    def act(self, **body):
        return next(r for r in self.host.handle("Host", "Host", True, "192.168.1.2", body or None)["rooms"]
                    if r["id"] == self.id)

    def test_failed_starts_never_push_out_good_saves(self):
        for n in range(8):
            self.save(f"good {n}")
            dedicated.backup(self.folder)
        for n in range(8):
            self.save(f"crash {n}")
            dedicated.backup_before_start(self.folder, "palworld")
            dedicated.backup_before_start(self.folder, "palworld")  # Unchanged, so no second copy.
        self.status("stopped")
        rows = self.act()["copies"]
        self.assertEqual([r["unproven"] for r in rows], [True]*6+[False]*6)
        base = self.folder/"backups"
        self.assertEqual((base/rows[6]["id"]/self.level.relative_to(self.folder/"world")).read_text(), "good 7")
        self.assertEqual(len(list(base.glob("*.unproven"))), 6)

    def test_clean_stop_confirms_the_copy_made_before_it(self):
        self.save("world")
        dedicated.backup_before_start(self.folder, "palworld")
        dedicated.backup(self.folder)
        self.status("stopped")
        self.assertEqual([r["unproven"] for r in self.act()["copies"]], [False])

    def test_manual_backup_and_restore_after_a_crash(self):
        self.save("crashed")
        self.status("failed")
        row = self.act(action="backup", id=self.id)
        self.assertEqual([r["unproven"] for r in row["copies"]], [True])
        self.act(action="restore", id=self.id, backup=row["backups"][0], name="Again")
        restored = [p for p in self.folder.parent.iterdir() if p != self.folder]
        self.assertEqual((restored[0]/"world"/self.level.relative_to(self.folder/"world")).read_text(), "crashed")

    def test_a_full_disk_stops_the_start_and_leaves_nothing_half_made(self):
        self.save("world")
        for error in (OSError(28, "full"), subprocess.CalledProcessError(1, "cp")):
            with mock.patch.object(dedicated, "copy_world", side_effect=error), self.assertRaisesRegex(ValueError, "not started"):
                dedicated.backup_before_start(self.folder, "palworld")
        self.assertEqual(list((self.folder/"backups").iterdir()), [])

    def test_a_new_world_has_nothing_to_copy(self):
        dedicated.backup_before_start(self.folder, "palworld")
        self.assertFalse((self.folder/"backups").exists())
        self.save("pinned")
        key = dedicated.backup(self.folder, proven=False)
        copies.pin(self.folder/"backups", key, True)
        for n in range(8):
            self.save(str(n))
            dedicated.backup(self.folder, proven=False)
        self.assertTrue((self.folder/"backups"/key).is_dir())


if __name__ == "__main__":
    unittest.main()
