"""Exercise both halves of custom preparation in a disposable household."""
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch
import zipfile
import zlib

import app
import harbor
import pack_choice
import prism
import runtimes
import share
import story_photos
import workshop


class Workshop(unittest.TestCase):
    def test_favourites_survive_reopen_and_preserve_invalid_data(self):
        def star(name, on):
            return workshop.handle(self.h, dict(action="favourite", instance=name, enabled=on))
        star("Home", True)
        star("Weekend", True)
        star("Home", False)
        self.assertEqual(workshop.handle(harbor.Harbor(self.h.root), None)["favourites"], ["Weekend"])
        file = self.h.root / "prism-favourites.json"
        file.write_text("{broken")
        self.assertIsNone(workshop.handle(self.h, None)["favourites"])
        with self.assertRaises(ValueError):
            star("Other", True)
        self.assertEqual(file.read_text(), "{broken")

    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.h = harbor.Harbor(root/"host")
        self.h.bind = "10.4.3.2"
        self.enterContext(patch.object(prism, "INSTANCES", root/"instances"))
        self.enterContext(patch.object(prism, "BACKUPS", root/"backups"))
        self.enterContext(patch.object(prism, "_busy", return_value=""))
        self.enterContext(patch.object(workshop, "JOBS", {}))
        self.launcher = self.enterContext(patch.object(runtimes, "_launcher", return_value=b"test launcher"))
        self.launch = self.enterContext(patch.object(self.h, "_launch"))
        self.enterContext(patch.object(harbor, "_requirements", return_value=""))
        self.enterContext(patch.object(harbor, "_check_port"))
        self.enterContext(patch.object(harbor.profile_session, "ready"))
        self.enterContext(patch.object(harbor.shutil, "disk_usage")).return_value.free = 10 * 2**30
        self.name = "Test profile"
        self.path = prism.INSTANCES/self.name
        self.mods = self.path/"minecraft"/"mods"
        self.mods.mkdir(parents=True)
        (self.path/"instance.cfg").write_text("[General]\nname=Local World\n")
        (self.path/"mmc-pack.json").write_text(json.dumps({"formatVersion":1,"components":[
            dict(uid="net.minecraft", version="26.3"), dict(uid="net.fabricmc.fabric-loader", version="0.20.1")]}))
        for name, side in (("map","client"),("game","*"),("server","server"),("off","*")):
            with zipfile.ZipFile(self.mods/(name+".jar"+(".disabled" if name=="off" else "")), "w") as z:
                z.writestr("fabric.mod.json",json.dumps(dict(id=name, environment=side,version="1.0",schemaVersion=1)))
        self.profile = self.call("inspect")
        self.rev = self.profile["revision"]

    def call(self, action, **kwargs):
        return workshop.handle(self.h, dict(action=action, instance=self.name, **kwargs))

    def finish(self, action, sides=None):
        job = self.call(action, revision=self.rev, sides=sides or {})
        for _ in range(400):
            data = workshop.handle(self.h,dict(action="status", **job))
            if data["state"] != "preparing":
                return data
            time.sleep(.01)
        self.fail("Worker did not return")

    def test_custom_pack_preparation_and_receipt(self):
        game = next(i for i in self.profile["mods"] if i["file"] == "game.jar")
        sides = {game["id"]: "both"}
        a,b = self.finish("export",sides), self.finish("prepare",sides)
        self.assertCountEqual(a["missing"], ["map.jar","game.jar"])
        self.assertEqual((a["state"],b["state"]),("ready","ready"),(a,b))
        self.assertEqual((a["version"],a["loader"],a["serverMods"],a["clientMods"]),("26.3","Fabric 0.20.1",2,2))
        self.assertEqual((a["url"],a["syncCode"]),(b["url"],b["syncCode"]))
        self.assertFalse(a["revision"])
        key = Path(b["url"]).stem
        raw = workshop.download(self.h.root, key)
        self.assertEqual("GH2."+hashlib.sha512(raw).hexdigest(),b["syncCode"])
        with zipfile.ZipFile(io.BytesIO(raw)) as z:
            self.assertEqual(sorted(z.namelist()), ["game-harbor.missing.json", "modrinth.index.json"])
            self.assertNotIn(b"off.jar",z.read("game-harbor.missing.json"))
        ready = pack_choice.review(self.h,b["revision"])
        self.assertEqual(ready["url"],a["url"])
        self.launcher.assert_called_once_with("26.3","0.20.1")
        self.launch.assert_not_called()
        row = pack_choice.handle(self.h,dict(action="start",revision=b["revision"]))
        self.launch.assert_called_once()
        self.assertIn(a["syncCode"],share.minecraft_text("10.4.3.2",row["syncCode"]))
        dest = self.path/"test-session"
        dest.mkdir()
        runtimes.stage(self.h.root,b["revision"],dest)
        self.assertEqual({m.read_bytes() for m in (dest/"mods").iterdir()},
                         {(self.mods/n).read_bytes() for n in ("game.jar","server.jar")})
        (self.h.root/"exports"/(key+".mrpack")).write_bytes(b"changed")
        with self.assertRaisesRegex(ValueError,"changed"):
            pack_choice.review(self.h,b["revision"])

    def test_mod_toggle_needs_consent_and_invalidates_snapshot(self):
        item = next(i for i in self.profile["mods"] if i["file"]=="game.jar")
        cfg = workshop.handle(self.h,None)["instances"][0]["revision"]
        body = dict(revision=cfg,mod=item["id"],enabled=False)
        with self.assertRaises(ValueError):
            self.call("mod",**body)
        self.assertTrue(self.call("mod",confirm=True,**body)["ok"])
        self.assertTrue((self.mods/"game.jar.disabled").is_file())
        self.assertEqual(self.finish("prepare")["state"],"failed")
        self.launcher.assert_not_called()

    def test_launch_consent_version_and_no_arguments(self):
        with patch.object(workshop.subprocess,"Popen") as process:
            with self.assertRaises(ValueError):
                self.call("play",revision=self.rev)
            with self.assertRaises(ValueError):
                self.call("play",confirm=True,revision=self.rev,options="unsafe")
            with self.assertRaises(ValueError):
                self.call("play",confirm=True,revision="a"*64)
            process.assert_not_called()
            self.assertTrue(self.call("play",revision=self.rev,confirm=True)["ok"])
            self.assertEqual(process.call_args.args[0],[workshop.LAUNCHER,"-l",self.name])

    def test_play_without_backup_requires_explicit_confirmation(self):
        with patch.object(prism, "_busy", return_value="Close Prism first."), patch.object(workshop.subprocess, "Popen") as process:
            with self.assertRaisesRegex(ValueError, "Prism backup unavailable"):
                self.call("play", revision=self.rev, confirm=True)
            with self.assertRaises(ValueError):
                self.call("play", revision=self.rev, skipBackup=True)
            process.assert_not_called()
            self.assertTrue(self.call("play", revision=self.rev, confirm=True, skipBackup=True)["ok"])
            process.assert_called_once()

    def test_no_user_paths_or_fixed_side_override(self):
        for invalid in ("../file","-I",".hidden","a/b"):
            with self.assertRaises(ValueError):
                workshop.handle(self.h,dict(action="inspect",instance=invalid))
        item = next(i for i in self.profile["mods"] if i["file"]=="map.jar")
        self.assertEqual(self.finish("prepare",{item["id"]:"both"})["state"],"failed")
        self.launcher.assert_not_called()
        self.launch.assert_not_called()

    def test_prism_history_memory_and_other_loaders(self):
        cfg = self.path/"instance.cfg"
        before = (b"[General]\r\n; keep this\r\nname=Hills\r\nlastLaunchTime=1700000000123\r\n"
                  b"totalTimePlayed=3723\r\nUnknown=keep\\nthis\r\n[UI]\r\nMaxMemAlloc=7\r\n")
        cfg.write_bytes(before)
        manifest = self.path/"mmc-pack.json"
        manifest.write_text(json.dumps(dict(components=[dict(uid="net.minecraft",version="1.21"),
            dict(uid="net.fabricmc.fabric-loader", version="0.1",disabled=True),
            dict(uid="net.neoforged.neoforge",version="21.1")])))
        item = prism.listing()["instances"][0]
        self.assertEqual((item["lastPlayed"], item["playTime"], item["loader"]), (1700000000123,3723,"neoforge"))
        self.assertNotIn("Unknown", json.dumps(item))
        with patch.object(workshop.subprocess, "Popen") as process:
            self.call("play", confirm=True, revision=item["playRevision"])
            self.assertEqual(process.call_args.args[0], [workshop.LAUNCHER,"-l",self.name])
            (self.mods/"new.jar").write_bytes(b"new")
            with self.assertRaises(ValueError):
                self.call("play", confirm=True, revision=item["playRevision"])
            self.assertEqual(process.call_count, 1)
        self.call("memory", revision=item["revision"], confirm=True, override=True, minimum=512, maximum=4096)
        self.assertEqual(cfg.read_bytes(),before.replace(b"[UI]",b"OverrideMemory=true\r\nMinMemAlloc=512\r\nMaxMemAlloc=4096\r\n[UI]"))

    def test_prism_packs_backups_locks_and_conflicts(self):
        rev = prism.listing()["instances"][0]["revision"]
        for section, folder in (("resources","resourcepacks"),("shaders","shaderpacks")):
            packs = self.mods.parent/folder
            packs.mkdir()
            original = packs/"Night sky.zip"
            original.write_bytes(b"keep")
            hidden = packs/(original.name+".disabled")
            (packs/"link.zip").symlink_to(original)
            (packs/"options.txt").write_text("ignored")
            def select():
                result = self.call("files",section=section)
                self.assertEqual(result["skipped"], 1)
                self.assertEqual(len(result["files"]), 1)
                return result["files"][0]
            row = select()
            change = dict(section=section, file=row["id"], revision=rev, confirm=True, enabled=False)
            for invalid in (dict(confirm=False), dict(file=original.name), dict(section="worlds"),
                            dict(revision="old"), dict(path="other")):
                with self.assertRaises(ValueError):
                    self.call("pack", **(change | invalid))
            with patch.object(prism, "_busy", side_effect=["","Running"]):
                with self.assertRaisesRegex(ValueError, "Running"):
                    self.call("pack", **change)
            self.assertTrue(original.exists())
            hidden.write_bytes(b"other")
            with self.assertRaises(ValueError):
                self.call("pack", **change)
            self.assertEqual(hidden.read_bytes(),b"other")
            hidden.unlink()
            change["file"] = select()["id"]
            self.call("pack", **change)
            self.assertEqual(hidden.read_bytes(),b"keep")
            self.assertFalse(select()["enabled"])
            self.assertTrue(any(f.read_bytes()==b"keep" for f in prism.BACKUPS.rglob(original.name)))
            change.update(file=select()["id"],enabled=True)
            hidden.write_bytes(b"changed")
            with self.assertRaises(ValueError):
                self.call("pack", **change)
            self.call("pack", **(change | dict(file=select()["id"])))
            self.assertEqual(original.read_bytes(),b"changed")

    def test_prism_read_only_previews_and_worlds(self):
        game = self.mods.parent
        game.rename(self.path/".minecraft")
        game = self.path/".minecraft"
        saves = game/"saves"
        (saves/"First").mkdir(parents=True)
        (saves/"First/level.dat").write_bytes(b"private world")
        (saves/"Incomplete").mkdir()
        (saves/"Alias").symlink_to(saves/"First")
        (saves/"Incomplete/level.dat").symlink_to(saves/"First/level.dat")
        self.assertEqual([f["name"] for f in self.call("files",section="worlds")["files"]], ["First"])
        chunk = story_photos._chunk
        png = (story_photos.SIGNATURE + chunk(b"IHDR", bytes.fromhex("00000001000000010802000000"))
               + chunk(b"tEXt",b"private") + chunk(b"IDAT", zlib.compress(bytes(4))) + chunk(b"IEND",b""))
        shots = game/"screenshots"
        shots.mkdir()
        pic = shots/"Dawn.png"
        pic.write_bytes(png)
        (shots/"link.png").symlink_to(pic)
        (shots/"bad.png").write_text("<svg>")
        os.link(shots/"bad.png",shots/"hard.png")
        files = self.call("files", section="screenshots")["files"]
        self.assertEqual([f["name"] for f in files], ["Dawn.png"])
        image = self.call("picture",file=files[0]["id"])
        self.assertNotIn(b"private",base64.b64decode(image["png"]))
        icons = prism.INSTANCES.parent/"icons"
        icons.mkdir()
        (icons/"custom.png").write_bytes(png)
        cfg = self.path/"instance.cfg"
        cfg.write_text("[General]\niconKey=custom\n")
        self.assertEqual(self.call("icon"),image)
        cfg.write_text("[General]\niconKey=../icons/custom\n")
        self.assertEqual(self.call("icon"),{"png":""})
        pic.write_bytes(b"changed")
        for file in (files[0]["id"],pic.name,"../other"):
            with self.assertRaises(ValueError):
                self.call("picture",file=file)
        (game/"shaderpacks").symlink_to(shots)
        for section in ("shaders","../mods","logs",None):
            with self.assertRaises(ValueError):
                self.call("files",section=section)
        self.assertEqual((saves/"First/level.dat").read_bytes(),b"private world")

    def test_prism_owner_only(self):
        self.harbor = self.h
        for actor, scope in (("guest","guest"),("guest","local"),(app.OWNER,"relay")):
            with self.assertRaises(PermissionError):
                app.GameHarbor.api(self,"/api/workshop",actor,dict(action="files", instance=self.name,
                                    section="worlds"),scope,"")

    def test_skip_prelaunch_retry_still_watches_readable_worlds(self):
        with patch.object(prism,"_busy",return_value=""), patch.object(workshop.subprocess,"Popen"), \
             patch.object(workshop.prism_worlds,"after_play") as watch:
            self.assertTrue(self.call("play", revision=self.rev, confirm=True, skipBackup=True)["ok"])
            watch.assert_called_once()
            self.assertIsInstance(watch.call_args.args[2],dict)

class HostedJoin(unittest.TestCase):
    def test_server_owns_the_address_and_release(self):
        from types import SimpleNamespace
        h = SimpleNamespace(root=Path("/unused"))
        room = dict(Session="GT1.0123456789abcdef.hexxit-ii.1.6.1", Address="192.168.0.2:25565")
        with patch.object(app, "minecraft_rooms", return_value=[room]) as rooms, patch.object(workshop, "_start_packhub") as start:
            workshop.handle(h, dict(action="joinHosted", server="live"))
            rooms.assert_called_once_with(h, required_id="live")
            _, request, get_address = start.call_args.args
            self.assertEqual((request["Project"], request["Version"]), ("hexxit-ii", "1.6.1"))
            self.assertEqual(get_address(), room["Address"])
            room["Address"] = "192.168.0.2:25566"
            with self.assertRaises(ValueError):
                get_address()
            room["Session"] = "unverified"
            with self.assertRaises(ValueError):
                workshop.handle(h, dict(action="joinHosted", server="live"))
            with self.assertRaises(ValueError):
                workshop.handle(h, dict(action="joinHosted", server="live", address="other"))
            start.assert_called_once()
