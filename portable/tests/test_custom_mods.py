from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import app
import runtimes


class CustomMods(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()
        self.folder = self.root/"world"
        (self.folder/"mods").mkdir(parents=True)

    def find(self, modpack="catalog", version="1.21.4", loader="Fabric 0.16.10", /, **meta):
        row = dict(modpack=modpack, mod_revision="a"*64)
        item = dict(modpack=modpack, version=version, loader=loader)
        profile = dict(dict(version=version, loader=loader), **meta)
        with patch.object(runtimes, "_load", return_value=(self.root, profile)):
            return app.custom_mods(self.root, self.folder, row, item)

    def test_custom_fabric_servers(self):
        mods = str(self.folder/"mods")
        self.assertEqual(self.find(custom="b"*64), mods)
        self.assertEqual(self.find("fabric26", "26.3", "0.20.1"), mods)

    def test_custom_forge_servers(self):
        mods = str(self.folder/"mods")
        self.assertEqual(self.find("catalog", "1.20.1", "Forge 47.2.17"), mods)
        self.assertEqual(self.find("catalog", "1.21.1", "NeoForge 21.1.90"), mods)
        self.assertEqual(self.find("catalog", "1.12.2", "Forge 14.23.5.2860", technic="tekkit-2@1.2.6"), "")

    def test_other_servers(self):
        for args, meta in (((), dict(clientOnly=True)), ((), dict(clientOnly=True, custom="b"*64)),
                           ((), dict(version="1.21.5")), ((), dict(loader="Fabric 0.16.9")),
                           (("vanilla", "26.3", ""), {}), (("catalog", "1.20.1", "Quilt 0.27.1"), {}),
                           (("catalog", "1.21.4", "0.16.10"), {})):
            with self.subTest(args=args, meta=meta):
                self.assertEqual(self.find(*args, **meta), "")

    def test_unreadable_profile_or_linked_folder(self):
        row = dict(modpack="catalog", mod_revision="a"*64)
        item = dict(modpack="catalog", version="1.21.4", loader="Fabric 0.16.10")
        with patch.object(runtimes, "_load", side_effect=ValueError()):
            self.assertEqual(app.custom_mods(self.root, self.folder, row, item), "")
        (self.folder/"mods").rename(self.root/"elsewhere")
        self.assertEqual(self.find(), "")
        (self.folder/"mods").symlink_to(self.root/"elsewhere")
        self.assertEqual(self.find(), "")


if __name__ == "__main__":
    unittest.main()
