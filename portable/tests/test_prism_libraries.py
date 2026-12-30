import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import prism


class LibraryTests(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.base = root / "native"
        self.base.mkdir()
        self.cfg = self.base / "prismlauncher.cfg"
        self.enterContext(patch.object(prism, "INSTANCES", self.base / "instances"))
        self.enterContext(patch.object(prism, "FLATPAK", root / "flatpak"))
        self.enterContext(patch.object(prism, "_busy", return_value=""))

    def profile(self, path):
        path.mkdir(parents=True)
        (path / "instance.cfg").write_text("[General]\nname=Hills\nnotes=Keep private\n")
        (path / "mmc-pack.json").write_text('{"components":[{"uid":"net.minecraft","version":"1.21"}]}')

    def test_home_alias_keeps_the_same_primary(self):
        alias = self.base.parent / "home-link"
        alias.symlink_to(self.base, target_is_directory=True)
        self.profile(prism.INSTANCES / "Hills")
        self.cfg.write_text("InstanceDir=" + str(alias / "instances"))
        with patch.object(Path, "home", return_value=alias):
            self.assertEqual(prism.primary_editor_id("Hills"), "Hills")
            self.assertEqual([row["id"] for row in prism.listing()["instances"]], ["Hills"])

    def test_empty_folder_does_not_claim_id(self):
        (prism.INSTANCES / "Hills").mkdir(parents=True)
        (prism.INSTANCES / "Lake").write_text("unrelated")
        for name in ("Hills","Lake"):
            self.profile(self.base / "extra" / name)
        self.cfg.write_text('AdditionalInstanceDirs=["extra"]')
        profiles = prism.listing()["libraries"][0]["profiles"]
        self.assertEqual([p["id"] for p in profiles if p["ref"]], ["Hills","Lake"])

    def test_order_and_groups(self):
        self.profile(prism.INSTANCES / "Hills")
        self.profile(self.base / "extra" / "Hills")
        self.profile(self.base / "extra" / "Other")
        self.profile(prism.FLATPAK / "instances" / "Hills")
        self.cfg.write_text("AdditionalInstanceDirs=" + json.dumps(json.dumps(["extra", "extra", "missing"])))
        (self.base / "instgroups.json").write_text('{"groups":{"Friends":{"instances":["Hills","Other"]}}}')
        data = prism.listing()
        self.assertNotIn("Keep private", json.dumps(data))
        self.assertNotIn(str(self.base), json.dumps(data))
        primary, = data["instances"]
        self.assertEqual(primary["group"], "Friends")
        self.assertTrue(primary["hasNotes"])
        extra, missing, flatpak = data["libraries"]
        self.assertFalse(missing["available"])
        self.assertFalse((self.base / "missing").exists())
        twin, other = extra["profiles"]
        self.assertTrue(twin["shadowed"])
        self.assertFalse(twin["ref"])
        self.assertEqual(prism.resolve_library(other["ref"]), ("Other", False))
        self.assertEqual(prism.resolve_library(flatpak["profiles"][0]["ref"]), ("Hills", True))
        with self.assertRaises(ValueError):
            prism._check_copy_name("Other")
        self.profile(prism.INSTANCES / "Other")
        with self.assertRaises(ValueError):
            prism.resolve_library(other["ref"])

    def test_custom_primary_never_falls_back_to_default(self):
        self.profile(prism.INSTANCES / "Hills")
        self.profile(self.base / "custom" / "Hills")
        self.cfg.write_text("InstanceDir=custom")
        data = prism.listing()
        self.assertFalse(data["instances"])
        with self.assertRaises(ValueError):
            prism.primary_editor_id("Hills")
        ref = data["libraries"][0]["profiles"][0]["ref"]
        self.assertEqual(prism.resolve_library(ref), ("Hills", False))
        self.cfg.write_text('AdditionalInstanceDirs=["linked"]')
        (self.base / "linked").symlink_to(self.base / "custom")
        self.assertFalse(prism.listing()["libraries"][0]["available"])
        with self.assertRaises(ValueError):
            prism.resolve_library(ref)
