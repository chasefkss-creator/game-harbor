"""Isolated creator checks. No Steam installs or server processes are used."""
import os
import secrets
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import valheim
import valheim_mods
import valheim_rooms


class ValheimCreator(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.steam = self.root / "steamapps/common/Valheim dedicated server"
        self.steam.mkdir(parents=True)
        (self.steam / valheim.EXE).write_bytes(b"test fixture")
        (self.steam / valheim.EXE).chmod(0o700)
        (self.steam.parents[1] / "appmanifest_896660.acf").write_text('"buildid" "27032955"')
        self.enterContext(patch.dict(os.environ, HARBOR_VALHEIM_SERVER=str(self.steam)))
        self.rooms = valheim_rooms.Rooms(self.root)
        self.profile = self.rooms.runtime.profiles()[0]["id"]
        self.options = dict(name="Village", network="crossplay", profile=self.profile, hours=1,
                            preset="hard", saveInterval=600, autoBackups=8)

    def call(self, body=None, owner=True):
        user = "owner" if owner else "guest"
        return self.rooms.handle(user, user, owner, "192.168.1.9", body)

    def test_save_edit_backup_restore_without_starting(self):
        with self.assertRaises(PermissionError):
            self.call(dict(self.options, action="save"),False)
        for field,value in (("preset","-public"),("saveInterval",0),("autoBackups",True)):
            with self.assertRaises(ValueError):
                self.call(self.options | {"action":"save",field:value})
        room=self.call(dict(self.options,action="save"))["rooms"][0]
        key=room["id"]
        self.assertEqual(room["status"],"stopped")
        self.assertEqual(self.call(owner=False)["rooms"],[])
        world=self.rooms.runtime.base/"rooms"/key/"saves"
        world.mkdir(parents=True)
        (world/"test").write_text("original")
        room=self.call(dict(self.options,action="edit",id=key,name="After",hours=2))["rooms"][0]
        self.assertEqual((room["name"],room["hours"]),("After",2))
        with self.assertRaises(PermissionError):
            self.call(dict(action="backup",id=key),False)
        saved=self.call(dict(action="backup",id=key))["rooms"][0]["copies"][0]
        (world/"test").write_text("new")
        copy=self.call(dict(action="restore",id=key,backup=saved["id"],name="Restored"))["rooms"][0]
        self.assertNotEqual(copy["id"],key)
        self.assertEqual(copy["preset"],"hard")
        self.assertEqual((world/"test").read_text(),"new")
        self.assertEqual((world.parent.parent/copy["id"]/"saves/test").read_text(),"original")

    def test_start_and_server_settings(self):
        def fake_start(room):
            state=valheim._validate(room)
            args,_=valheim._command(self.steam,None,self.root/"world",state)
            self.assertIn("-crossplay",args)
            for key,want in [("-saveinterval","600"),("-backups","8"),("-preset","hard"),("-public","0")]:
                self.assertEqual(args[args.index(key)+1],want)
            return dict(status="running",code="123456",expires=0,message="Running")
        with patch.object(self.rooms.runtime,"start",side_effect=fake_start) as start:
            row=self.call(dict(self.options,action="start"))["rooms"][0]
            start.assert_called_once()
            self.assertEqual(row["guestHint"],"No player mods required.")
            self.assertEqual(row["clientPack"],"vanilla")
        with self.assertRaises(ValueError):
            self.call(dict(self.options,action="start"),False)

    def test_steam_umask_and_same_pack_update_preserve_world(self):
        def fake(pin,raw):
            if pin==valheim_mods.LOADER:
                return {"BepInEx/core/BepInEx.Preloader.dll":b"loader","doorstop_libs/libdoorstop_x64.so":b"door"}
            return {"BepInEx/plugins/"+pin[1]+".dll":b"file"}
        self.steam.chmod(0o775)
        (self.steam/valheim.EXE).chmod(0o775)
        self.enterContext(patch.object(valheim_mods,"payload",side_effect=fake))
        self.enterContext(patch.object(valheim_mods,"download"))
        self.enterContext(patch.object(valheim_mods,"_server_matches",return_value=True))
        with patch.object(valheim_mods,"_private_group",return_value=None):
            with self.assertRaises(ValueError):
                valheim_mods.install(self.root,"builder")
        self.enterContext(patch.object(valheim_mods,"_private_group",return_value=os.getgid()))
        old=valheim_mods.install(self.root,"builder")
        engine,_=self.rooms.runtime._find(old["id"])
        self.assertEqual((engine/valheim.EXE).stat().st_mode & 0o777,0o700)
        self.assertEqual((self.steam/valheim.EXE).stat().st_mode & 0o777,0o775)
        room=self.call(dict(self.options,action="save",profile=old["id"]))["rooms"][0]
        key=room["id"]
        orig=self.rooms.runtime.base/"rooms"/key/"saves"
        orig.mkdir(parents=True)
        (orig/"saved").write_text("original")
        (self.steam.parents[1]/"appmanifest_896660.acf").write_text('"buildid" "28123456"')
        self.rooms.refresh=0
        self.assertFalse(self.call()["rooms"][0]["updateReady"])
        with self.assertRaises(ValueError):
            self.call(dict(action="install_mod",mod="builder"))
        new=valheim_mods.install(self.root,"builder")
        self.rooms.refresh=0
        self.assertTrue(self.call()["rooms"][0]["updateReady"])
        with self.assertRaises(ValueError):
            self.call(dict(action="update_pack",id=key,mod="builder"))
        with self.assertRaises(ValueError):
            self.call(dict(action="update_pack",id=key,mod="repair",trustMods=True))
        with self.assertRaises(PermissionError):
            self.call(dict(action="update_pack",id=key,mod="builder",trustMods=True),False)
        updated,previous=self.call(dict(action="update_pack",id=key,mod="builder",trustMods=True))["rooms"]
        self.assertEqual(previous["profile"],old["id"])
        self.assertEqual(updated["profile"],new["id"])
        self.assertTrue(previous["copies"][0]["pinned"])
        self.assertEqual((orig/"saved").read_text(),"original")
        self.assertEqual((orig.parent.parent/updated["id"]/"saves/saved").read_text(),"original")

    def test_read_only_steam_input_is_staged_and_rejected_if_linked(self):
        def fixture(pin,raw):
            if pin==valheim_mods.LOADER:
                return {"BepInEx/core/BepInEx.Preloader.dll":b"loader","doorstop_libs/libdoorstop_x64.so":b"door"}
            return {"BepInEx/plugins/"+pin[1]+".dll":b"file"}
        with patch.object(valheim_mods,"payload",side_effect=fixture),patch.object(valheim_mods,"download"), \
                patch.object(valheim_mods,"_server_matches",return_value=True):
            prepared=valheim_mods.install(self.root,"builder")
            self.assertEqual(sorted(prepared["mods"]),["AzuAreaRepair","AzuCraftyBoxes","Bedtime"])
            self.assertEqual(prepared["gameVersion"],"1.0.32")
            folder,door=self.rooms.runtime._find(prepared["id"])
            self.assertTrue(folder.is_relative_to(self.rooms.runtime.base))
            cmd,env=valheim._command(folder,door,self.root/"world",
                                     dict(self.options,password=secrets.token_hex(8)))
            self.assertEqual(cmd[0],str(folder/valheim.EXE))
            self.assertEqual(env["LD_PRELOAD"],str(door))
            self.assertEqual(list(self.steam.iterdir()),[self.steam/valheim.EXE])
            (self.steam/"linked").symlink_to(self.root)
            with self.assertRaises(ValueError):
                valheim_mods.install(self.root,"repair")
