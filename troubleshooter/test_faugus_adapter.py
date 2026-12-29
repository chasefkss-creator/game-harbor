"""Exercise local Faugus metadata without a launcher or a real library."""
import json
from pathlib import Path
import os
import tempfile
import unittest

import faugus_adapter as adapter


class Faugus(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name)
        self.native = self.home/".local/share/faugus-launcher"
        self.flatpak = self.home/".var/app/io.github.Faugus.faugus-launcher/data/faugus-launcher"
        self.title = dict(gameid="sample",title="Evening voyage", runner="GE-Proton10-2",
                          launch_options="-debug HIDDEN", prefix="/private/HIDDEN",
                          mangohud="MANGOHUD=1",sdl_enabled=False,env=dict(PRIVATE="HIDDEN"))

    def write(self, root, *items):
        root.mkdir(parents=True,exist_ok=True)
        (root/"games.json").write_text(json.dumps(items))

    def test_isolated_installations_and_resolved_build(self):
        self.write(self.native,self.title)
        self.write(self.flatpak,dict(self.title,title="Flatpak title",runner="Proton-GE Latest"))
        catalog=adapter.discover(self.home)
        self.assertEqual(len(catalog),2)
        native,flat=sorted(catalog,key=catalog.get)
        for ident in catalog:
            self.assertRegex(ident,r"^faugus:[0-9a-f]{32}$")
            self.assertNotIn("sample",ident)
        pin=self.native.parent/"Steam/compatibilitytools.d/GE-Proton10-2/version"
        pin.parent.mkdir(parents=True)
        pin.write_text("1700000123 GE-Proton10-2-hotfix\n")
        report=adapter.inspect_game(self.home,native)
        self.assertEqual(report["runner"],"GE-Proton10-2-hotfix")
        self.assertEqual(report["options"],["mangohud"])
        self.assertNotIn("HIDDEN",str(report))
        self.assertEqual(adapter.inspect_game(self.home,flat)["runner"],"")
        self.assertEqual(catalog,adapter.discover(self.home))

    def test_unknown_duplicate_malformed_and_hostile_ids(self):
        self.write(self.native,self.title,self.title,None,{"bad":"record"})
        self.assertFalse(adapter.discover(self.home))
        self.write(self.native,dict(self.title,gameid="../path",title="/home/HIDDEN",runner="sh /private/HIDDEN"))
        key,=adapter.discover(self.home)
        self.assertEqual(adapter.discover(self.home)[key],"Faugus game")
        self.assertEqual(adapter.inspect_game(self.home,key)["logs"],[])
        self.assertEqual(adapter.inspect_game(self.home,key)["runner"],"")
        for bad in ["faugus:../path","faugus:sample","steam:42","/bin/sh",None]:
            with self.assertRaises(ValueError):
                adapter.inspect_game(self.home,bad)
        config=self.native/"games.json"
        config.write_text("invalid")
        self.assertFalse(adapter.discover(self.home))
        config.write_text(" "*(4*1024*1024)+json.dumps([self.title]))
        self.assertFalse(adapter.discover(self.home))

    def test_never_reads_links_or_unrelated_logs(self):
        self.write(self.native,self.title)
        folder=self.native/"logs/sample"
        folder.mkdir(parents=True)
        expected=folder/"umu.log"
        expected.write_text("ok")
        (folder/"unrelated.log").write_text("ignore")
        (folder/"proton.log").symlink_to(expected)
        os.mkfifo(folder/"steam-42.log")
        key,=adapter.discover(self.home)
        self.assertEqual(adapter.inspect_game(self.home,key)["logs"],[expected])
        moved=self.home/"moved"
        folder.rename(moved)
        folder.symlink_to(moved,target_is_directory=True)
        self.assertEqual(adapter.inspect_game(self.home,key)["logs"],[])
        config=self.native/"games.json"
        original=self.home/"real.json"
        config.rename(original)
        config.symlink_to(original)
        self.assertEqual(adapter.discover(self.home),{})
