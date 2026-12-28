"""Local, synthetic Prism metadata only. No games or network needed."""
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import client_packs
import prism


class ClientPacks(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.instances = self.home / "instances"
        self.enterContext(patch.object(prism, "INSTANCES", self.instances))
        self.cfg = ("[General]\nInstanceType=OneSix\nManagedPack=true\nManagedPackType=modrinth\n"
                    "ManagedPackID=Pack0001\nManagedPackVersionID=Test0001\nManagedPackName=Sea Breeze\n"
                    "ManagedPackVersionName=3.2 for 1.21.4\nname=Private name\nnotes=Private notes\n")
        self.components = [dict(uid="net.minecraft", version="26.3"),
                           dict(uid="net.fabricmc.intermediary", version="26.3"),
                           dict(uid="net.fabricmc.fabric-loader", version="0.20.1")]

    def write(self, folder="Example", config=None, components=None):
        root = self.instances / folder
        root.mkdir(exist_ok=True, parents=True)
        (root / "instance.cfg").write_text(self.cfg if config is None else config)
        (root / "mmc-pack.json").write_text(json.dumps(
            dict(formatVersion=1, components=self.components if components is None else components)))
        return root

    def test_selected_values_are_exact_stable_and_minimal(self):
        self.assertEqual(client_packs.installed(), [])
        path = self.write()
        before = {p: p.read_bytes() for p in path.iterdir()}
        first, = client_packs.installed()
        self.write("Duplicate")
        self.assertEqual(client_packs.installed(), [first])
        self.assertEqual(before, {p: p.read_bytes() for p in path.iterdir()})
        self.assertRegex(first["id"], r"^[0-9a-f]{64}$")
        self.assertEqual(first, dict(id=first["id"], title="Sea Breeze", version="26.3",
                                     loader="Fabric 0.20.1", project="Pack0001", release="Test0001"))

    def test_changed_selection_requires_fresh_id(self):
        self.write()
        original = client_packs.installed()[0]["id"]
        for value in ("Pack0001", "Test0001", "Sea Breeze"):
            self.write(config=self.cfg.replace(value, "Change01"))
            self.assertNotEqual(original, client_packs.installed()[0]["id"])
        self.write(components=[self.components[0], dict(uid=client_packs.FABRIC, version="0.18.1")])
        self.assertNotEqual(original, client_packs.installed()[0]["id"])
        self.write(components=[dict(uid=client_packs.MINECRAFT, version="1.21.4"), self.components[2]])
        self.assertNotEqual(original, client_packs.installed()[0]["id"])

    def test_folder_label_is_fallback_and_sort_is_stable(self):
        self.write("Sunny", self.cfg.replace("Sea Breeze", ""))
        self.write("Other", self.cfg.replace("Sea Breeze", "azure"))
        self.assertEqual([p["title"] for p in client_packs.installed()], ["azure", "Sunny"])

    def test_unmanaged_wrong_loader_ambiguous_or_malformed(self):
        for index, cfg in enumerate([self.cfg.replace("true", "false"), self.cfg.replace("modrinth", "other"),
                                     self.cfg.replace("Pack0001", "not-an-id"), self.cfg.replace("Test0001", ""),
                                     self.cfg + "ManagedPackID=Another1\n", self.cfg + "[General]\n",
                                     self.cfg.replace("Sea Breeze", "notes/private"), self.cfg * 400]):
            self.write("Cfg" + str(index), config=cfg)
        for index, components in enumerate([
                [], self.components[:1], self.components + [self.components[0]],
                self.components + [dict(uid="net.minecraftforge", version="123")],
                self.components + [dict(uid="unrecognized.custom.loader", version="0.1")],
                [self.components[0], dict(self.components[2], disabled=True)],
                [dict(self.components[0], version="1.21.4"), *self.components[1:]],
                [dict(self.components[0], version=26.3), self.components[2]],
                [self.components[0], dict(self.components[2], version="release")], [None]]):
            self.write("Bad" + str(index), components=components)
        for i, raw in enumerate((b'bad', b'\xff', b'[' * 1500, b'{"x":1,"x":2}')):
            (self.write("BadJson"+str(i)) / "mmc-pack.json").write_bytes(raw)
        self.assertEqual(client_packs.installed(), [])

    def test_no_symlinks_hardlinks_or_pipes(self):
        elsewhere = self.write("Original")
        elsewhere = elsewhere.rename(self.home / "other")
        (self.instances / "Link").symlink_to(elsewhere)
        linked = self.write("Linked") / "instance.cfg"
        linked.unlink()
        linked.symlink_to(elsewhere / "instance.cfg")
        hard = self.write("Hardlink") / "mmc-pack.json"
        hard.unlink()
        os.link(elsewhere / "mmc-pack.json", hard)
        pipe = self.write("Pipe") / "instance.cfg"
        pipe.unlink()
        os.mkfifo(pipe)
        self.assertEqual(client_packs.installed(), [])
        self.write("Normal")
        self.instances.rename(self.home / "backup")
        self.instances.symlink_to(self.home / "backup")
        self.assertEqual(client_packs.installed(), [])

    def test_scan_is_bounded(self):
        for name in ("North", "South", "West"):
            self.write(name, self.cfg.replace("Sea Breeze", name))
        with patch.object(client_packs, "MAX_ENTRIES", 2):
            self.assertEqual(len(client_packs.installed()), 2)

