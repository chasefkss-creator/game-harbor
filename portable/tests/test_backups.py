"""The Backups page: every game in one list, restores, pins and copies on another drive."""
import json
from pathlib import Path
import time
from unittest import mock

import backups
import copies
import dedicated
import terraria
import valheim
from test_accounts import AccountHarness


class Backups(AccountHarness):
    def setUp(self):
        super().setUp()
        self.drive = self.home/"usb stick"
        self.drive.mkdir()
        self.enterContext(mock.patch.object(backups, "drives", lambda root: [
            dict(id=str(self.drive), label="usb stick", free=1 << 40)]))

    def call(self, action="list", expect=200, **body):
        return self.owner_call(dict(action=action, **body), path="/api/backups", expect=expect)

    def job(self, action, **body):
        self.call(action, **body)
        for _ in range(300):
            job = self.call("job")
            if not job["busy"]:
                return job
            time.sleep(.01)
        self.fail("job did not finish")

    def worlds(self, game):
        data = self.call()
        self.assertEqual(data["warnings"], [])
        return [w for w in data["worlds"] if w["game"] == game]

    def palworld(self):
        folder = self.app.dedicated.root/"palworld/rooms"/("a"*32)
        level = folder/"world/Saved/SaveGames/0/GUID/Level.sav"
        level.parent.mkdir(parents=True)
        level.write_text("pals")
        config = folder/"world/Saved/Config/LinuxServer/PalWorldSettings.ini"
        config.parent.mkdir(parents=True)
        config.write_text('AdminPassword="private-admin"')
        dedicated._write(folder/"room.json", dict(game="palworld", creator="owner", network="lan", hours=0, preset="standard",
            settings={}, mods=[], admin="private-admin", password="private", members=["private-member"], invite="ABCDEF123456", name="Pals"))
        dedicated.write_status(folder, "stopped", "")
        dedicated.backup(folder)
        return folder

    def valheim(self):
        rooms, key = self.app.valheim, "b"*32
        saves = rooms.runtime.base/"rooms"/key/"saves/worlds_local"
        saves.mkdir(parents=True)
        (saves/"Harbor.db").write_text("vikings")
        (saves/"Harbor.fwl").write_text("meta")
        valheim._backup(saves.parent, saves.parent.parent/"backups")
        valheim._write(rooms.file, {key: dict(id=key, name="Vikings", creator="owner", actor="Host", location="local", network="lan",
            profile="steam", hours=0, mods=[], status="stopped", expires=0, password="private", members=["private-member"], invite="", code="", message="")})

    def terraria(self):
        t = self.app.terraria
        t._folder()
        (t.base/"Diggers.wld").write_text("diggers")
        t._write(terraria.profile(dict(name="Diggers")))
        terraria.copy_world(t.base/"Diggers.wld", t.base/"snapshots/Diggers", "auto")

    def minecraft(self):
        first = self.world()
        (self.h.root/first/"backup/level.dat").write_text("blocks")
        return first

    def test_every_game_restores_here_and_from_another_drive(self):
        self.minecraft(), self.palworld(), self.valheim(), self.terraria()
        for game, text in dict(minecraft="blocks", palworld="pals", valheim="vikings", terraria="diggers").items():
            with self.subTest(game=game):
                [world] = self.worlds(game)
                [copy] = world["copies"]
                self.assertEqual((copy["kind"], world["status"]), ("good", ""))
                self.assertGreaterEqual(copy["bytes"], len(text))
                self.assertLess(abs(world["lastGood"]/1000-time.time()), 60)
                chosen = dict(game=game, world=world["id"], copy=copy["id"])
                self.assertEqual(self.job("export", drive=str(self.drive), **chosen)["error"], "")
                self.assertEqual(self.job("restore", name="Restored here", **chosen)["error"], "")
                [saved] = (self.drive/backups.FOLDER).glob(game+" *")
                self.assertEqual([p for p in saved.rglob("*") if p.is_file() and b"private" in p.read_bytes()], [])
                [row] = [c for c in self.call("drives")["copies"] if c["game"] == game]
                self.assertTrue(row["usable"])
                source = dict(drive=row["drive"], folder=row["folder"])
                self.assertEqual(self.job("import", name="From the drive", **source)["error"], "")
                names = {w["name"]: w for w in self.worlds(game)}
                self.assertEqual(len(names), 3, names)
                self.assertLessEqual({"Restored here", "From the drive"}, names.keys())
                live = sum(p.is_file() and p.read_bytes() == text.encode() for p in self.h.root.rglob("*") if not p.is_symlink())
                self.assertEqual(live, 3 if game == "minecraft" else 4)
                # One changed byte must stop the copy from being used.
                [item] = [p for p in (saved/"data").rglob("*") if p.is_file() and p.read_text() == text]
                item.write_text(text.upper())
                self.assertIn("damaged", self.job("import", name="Damaged", **source)["error"])
                self.assertEqual(len(self.worlds(game)), 3)
        self.assertEqual(list(self.h.root.glob(".import-*")), [])
        self.assertEqual(list((self.drive/backups.FOLDER).glob(".*")), [])

    def test_restored_minecraft_world_can_be_resumed(self):
        first = self.minecraft()
        self.job("restore", game="minecraft", world=first, copy=first, name="Again")
        [new] = [w for w in self.worlds("minecraft") if w["name"] == "Again"]
        started = self.h.resume(new["id"], "Host", True, direct=True)
        self.assertEqual(started["world"], "copy:"+new["id"])
        [again] = [w for w in self.worlds("minecraft") if w["name"] == "Again"]
        self.assertEqual(again["status"], "running")  # Its next session belongs to the same world.

    def test_minecraft_sessions_are_one_world(self):
        first = self.minecraft()
        with self.h._db() as db:
            db.execute("UPDATE requests SET created=created-100 WHERE id=?", (first,))
        second = self.h.resume(first, "Host", True, direct=True)["id"]
        self.h._record(second, "failed", "Crashed", False)
        [world] = self.worlds("minecraft")
        self.assertEqual((world["id"], world["status"], len(world["copies"])), (first, "crashed", 1))

    def test_crash_and_pins(self):
        folder = self.palworld()
        level = folder/"world/Saved/SaveGames/0/GUID/Level.sav"
        level.write_text("after a crash")
        dedicated.write_status(folder, "failed", "")
        dedicated.backup_before_start(folder, "palworld")
        [world] = self.worlds("palworld")
        self.assertEqual((world["status"], [c["kind"] for c in world["copies"]]), ("crashed", ["start", "good"]))
        self.assertEqual(world["lastGood"], world["copies"][1]["at"])
        pin = dict(game="palworld", world=world["id"], copy=world["copies"][1]["id"])
        self.call("pin", pinned=True, **pin)
        self.assertTrue(copies.pinned(folder/"backups", pin["copy"]))
        self.call("pin", pinned=False, **pin)
        self.assertFalse(copies.pinned(folder/"backups", pin["copy"]))
        self.terraria()
        base = self.app.terraria.base
        [world] = self.worlds("terraria")
        self.call("pin", pinned=True, game="terraria", world="Diggers", copy=world["copies"][0]["id"])
        (base/"Diggers.open").touch()
        for n in range(8):
            (base/"Diggers.wld").write_text(f"dug {n}")
            terraria.copy_world(base/"Diggers.wld", base/"snapshots/Diggers", "auto")
        [world] = self.worlds("terraria")
        self.assertEqual((world["status"], len(world["copies"]), world["copies"][-1]["pinned"]), ("crashed", 7, True))
        self.app.terraria.handle("192.168.1.2", dict(action="backup", name="Diggers"))
        self.assertEqual(self.worlds("terraria")[0]["copies"][0]["kind"], "unsure")

    def test_a_pin_made_during_clean_up_wins(self):
        folder = self.palworld()
        base, level = folder/"backups", folder/"world/Saved/SaveGames/0/GUID/Level.sav"
        [first] = [p.name for p in base.iterdir() if p.name.isdecimal()]
        move = Path.rename

        def pin_first(path, target):
            move(path, target)
            if path == base/first:
                copies.marker(base, first).touch()
        with mock.patch.object(Path, "rename", pin_first):
            for n in range(7):
                level.write_text(f"new {n}")
                dedicated.backup(folder)
        self.assertTrue((base/first).is_dir())

    def test_copies_made_by_hand_are_never_cleaned_up(self):
        folder = self.palworld()
        level = folder/"world/Saved/SaveGames/0/GUID/Level.sav"
        level.write_text("by hand")
        self.owner_call(dict(action="backup", id=folder.name), path="/api/dedicated")
        for n in range(9):
            level.write_text(f"new {n}")
            dedicated.backup(folder)
        [world] = self.worlds("palworld")
        self.assertEqual([(c["kind"], c["fixed"]) for c in world["copies"]], [("good", False)]*6+[("manual", True)])

    def test_doubtful_minecraft_copies_stay_doubtful(self):
        first = self.minecraft()
        self.h._record(first, "stopped", "Recovered a copy of the last saved world. "+backups.CHECK+".", True)
        chosen = dict(game="minecraft", world=first, copy=first)
        self.job("restore", name="Again", **chosen)
        self.job("export", drive=str(self.drive), **chosen)
        [row] = self.call("drives")["copies"]
        self.job("import", drive=row["drive"], folder=row["folder"], name="Drive")
        for world in self.worlds("minecraft"):
            self.assertEqual((world["lastGood"], world["copies"][0]["kind"]), (0, "unsure"), world)

    def test_private_settings_are_blanked(self):
        text = backups.SECRET.sub(rb"\1", b"PublicName=Mine\r\nPassword=x1\r\nRCONPassword=x2\nDiscordToken=x3\nResetID=5\n")
        self.assertEqual(text, b"PublicName=Mine\r\nPassword=\r\nRCONPassword=\nDiscordToken=\nResetID=5\n")

    def test_only_the_owner_on_this_pc(self):
        self.request(self.guest, dict(action="list"), self.pair()[0], path="/api/backups", expect=403)
        self.request(self.guest, cookie=self.pair("Sam")[0], path="/api/backups", expect=403)

    def test_bad_requests_and_unsafe_drives(self):
        first = self.minecraft()
        chosen = dict(game="minecraft", world=first, copy=first)
        for body in (dict(chosen, action="restore", name=" "), dict(chosen, action="pin", pinned=True), dict(chosen, action="export", drive="/"),
                     dict(chosen, action="restore", copy="../x", name="X"), dict(action="import", drive=str(self.drive), folder="..", name="X"),
                     dict(action="import", drive=str(self.drive), folder="a/b", name="X"), dict(action="erase")):
            with self.subTest(body=body):
                self.owner_call(body, path="/api/backups", expect=400)
        folder = self.drive/backups.FOLDER/"bad"
        (folder/"data").mkdir(parents=True)
        (self.home/"secret").write_text("x")
        (folder/"data/link").symlink_to(self.home/"secret")
        record = dict(Format=1, App="linux", Game="minecraft", World="Bad", Kind="good", At=1, Bytes=1, Profile={})
        real = self.home/"elsewhere"
        real.mkdir()
        (real/"level.dat").write_text("x")
        (folder/"data/dir").symlink_to(real)
        for name, word in (("dir/level.dat", "damaged"), ("../../out", "unsafe"), ("/etc/x", "unsafe"), ("link", "damaged")):
            (folder/backups.RECORD).write_text(json.dumps(dict(record, Files={name: dict(Size=1, Hash="x")})))
            self.assertIn(word, self.job("import", drive=str(self.drive), folder="bad", name="Bad")["error"])
        (folder/backups.RECORD).write_text(json.dumps(dict(record, App="windows", Files={"a": dict(Size=1, Hash="x")})))
        self.call("import", drive=str(self.drive), folder="bad", name="Bad", expect=400)


class Drives(AccountHarness):
    def test_only_other_disks_are_offered(self):
        usb, same, locked = (self.home/n for n in ("usb", "same", "locked"))
        for p in (usb, same, locked):
            p.mkdir()
        rows = [("/dev/a1", "/", "btrfs", True), ("/dev/a2", str(same), "ext4", True), ("/dev/b1", str(usb), "vfat", True),
                ("/dev/c1", str(locked), "ext4", False), ("tmpfs", "/tmp", "tmpfs", True), ("/dev/d1", "/boot", "vfat", True)]
        with mock.patch.object(backups, "mounts", lambda: rows), mock.patch.object(backups, "disks", lambda d: {d[:-1]}):
            self.assertEqual([d["id"] for d in backups.drives(self.h.root)], [str(usb)])
        self.assertTrue(all(len(row) == 4 for row in backups.mounts()))  # The real list on this PC can be read.
        self.assertIsInstance(backups.drives(self.h.root), list)
