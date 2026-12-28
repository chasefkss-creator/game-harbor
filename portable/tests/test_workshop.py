"""Exercise both halves of custom preparation in a disposable household."""
import hashlib
import io
import json
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch
import zipfile

import harbor
import pack_choice
import prism
import runtimes
import share
import workshop


class Workshop(unittest.TestCase):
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

    def test_no_user_paths_or_fixed_side_override(self):
        for invalid in ("../file","-I",".hidden","a/b"):
            with self.assertRaises(ValueError):
                workshop.handle(self.h,dict(action="inspect",instance=invalid))
        item = next(i for i in self.profile["mods"] if i["file"]=="map.jar")
        self.assertEqual(self.finish("prepare",{item["id"]:"both"})["state"],"failed")
        self.launcher.assert_not_called()
        self.launch.assert_not_called()
