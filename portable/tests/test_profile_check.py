"""Smoke-test the actual packaged local reader in a disposable Prism home."""
import base64
import hashlib
import io
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile

from app import Community


class LocalProfile(unittest.TestCase):
    def setUp(self):
        self.client = Community.__new__(Community)
        home = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, {"HOME": str(home), "XDG_DATA_HOME": str(home)}))
        self.root = home / "PrismLauncher/instances/Test"

    def test_fixed_desktop_command(self):
        with patch.object(self.client, "available", return_value=True), patch("app.subprocess.run") as run:
            for invalid in [None, {"Profile": 1}, {"Profile":"", "Path":"example"}, {"Archive":""}]:
                with self.assertRaises(ValueError):
                    self.client.compare_profile(invalid)
            run.assert_not_called()
            run.side_effect = subprocess.TimeoutExpired("check", 45)
            with self.assertRaisesRegex(ValueError, "Couldn"):
                self.client.compare_profile({"Profile":""})
            self.assertEqual(run.call_args.args[0], [str(Community.BINARY), "--compare-profile"])
            self.assertNotIn("PATH", run.call_args.kwargs["env"])

    @unittest.skipUnless(Community.BINARY.is_file(), "requires the bundled client")
    def test_packaged_comparison(self):
        # Setup grants execute permission only to the installed copy.
        import sys
        self.enterContext(patch.object(sys, "path", [str(Path(__file__).resolve().parents[1]), *sys.path]))
        import install
        home = Path.home()
        base = home / ".local/share/game-harbor"
        self.enterContext(patch.object(install, "BASE", base))
        self.enterContext(patch.object(install, "MENU", home / "apps/game.desktop"))
        network = dict(id="a"*64, interface="test", address="10.15.2.7",
                       subnet="10.15.2.0/24", label="Ethernet", recommended=True)
        with patch.object(install.home_network, "select", return_value=network), patch.object(install.home_network, "restore", return_value=network):
            install.install("Test PC", "test")
        self.client.BINARY = base / install.config()["release"] / "harbor-community-client"
        self.assertTrue(self.client.available())
        mods = self.root / ".minecraft/mods"
        (mods / ".index").mkdir(parents=True)
        (self.root / "instance.cfg").write_text("name=Example")
        (self.root / "mmc-pack.json").write_text(json.dumps({"components":[
            {"uid":"net.minecraft","version":"1.20.1"}, {"uid":"net.minecraftforge","version":"47.2.17"}]}))
        original = b"sample data only"
        mod = mods / "sample.jar"
        mod.write_bytes(original)
        listing = self.client.compare_profile({"Profile":""})
        self.assertEqual(len(listing["Profiles"]), 1)
        self.assertNotIn(str(self.root), json.dumps(listing))
        manifest = {"formatVersion":1, "name":"Example", "versionId":"1.0", "game":"minecraft",
                    "dependencies":{"minecraft":"1.20.1","forge":"47.2.17"},
                    "files":[{"path":"mods/sample.jar", "fileSize":len(original),
                              "hashes":{"sha512":hashlib.sha512(original).hexdigest(),
                                        "sha1":hashlib.sha1(original).hexdigest()}}]}
        blob = io.BytesIO()
        with ZipFile(blob,"w") as bundle:
            bundle.writestr("modrinth.index.json", json.dumps(manifest))
        request = dict(Profile=listing["Profiles"][0]["ID"], Archive=base64.b64encode(blob.getvalue()).decode())
        match = self.client.compare_profile(request)
        self.assertEqual(match["State"], "match", match)
        mod.write_bytes(original[::-1])
        changed = self.client.compare_profile(request)
        self.assertEqual(changed["State"], "mismatch")
        self.assertEqual(changed["Files"][0]["Status"], "changed")
        self.assertEqual(mod.read_bytes(), original[::-1])
