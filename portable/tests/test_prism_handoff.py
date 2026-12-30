"""User-controlled Prism handoffs with a fake executable."""
from pathlib import Path
from types import SimpleNamespace
import tempfile
import unittest
from unittest.mock import patch

import workshop


class Handoff(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.app = SimpleNamespace(root=self.home)
        self.enterContext(patch.object(workshop, "IMPORT_DIR", self.home))
        self.proc = self.enterContext(patch.object(workshop.subprocess, "Popen"))

    def handoff(self, **kwargs):
        return workshop.handle(self.app, dict(action="handoff", confirm=True, **kwargs))

    def test_only_reviewed_files(self):
        pack = self.home/"New Pack.mrpack"
        pack.write_bytes(b"pack")
        (self.home/"linked.zip").symlink_to(pack)
        (self.home/"other.exe").write_bytes(b"binary")
        item, = workshop.handle(self.app, {"action": "imports"})["files"]
        self.assertEqual(item["file"], pack.name)
        self.handoff(file=item["id"])
        self.assertEqual(self.proc.call_args.args[0], [workshop.LAUNCHER, "--import", str(pack)])
        pack.write_bytes(b"changed")
        with self.assertRaises(ValueError):
            self.handoff(file=item["id"])
        self.assertEqual(self.proc.call_count, 1)

    def test_no_launch_flags_or_arbitrary_urls(self):
        for args in (dict(instance="../outside"), dict(slug="x?other"), dict(project="1",release="--launch"),
                     dict(file="/tmp/other.jar"), dict(url="https://example.org"),dict(section="catalog", args="bad")):
            with self.assertRaises(ValueError):
                self.handoff(**args)
        with self.assertRaises(ValueError):
            workshop.handle(self.app, dict(action="handoff", slug="pack"))
        self.proc.assert_not_called()
        self.handoff(slug="test-pack")
        self.assertEqual(self.proc.call_args.args[0][1:], ["--import", "modrinth://modpack/test-pack"])
        self.handoff(project="123", release="456")
        self.assertEqual(self.proc.call_args.args[0][1:], ["--import", "curseforge://install?addonId=123&fileId=456"])

    def test_flatpak_forwards_only_selected_file(self):
        path = self.home / "Pack.zip"
        path.write_bytes(b"pack")
        row, = workshop.handle(self.app, {"action":"imports"})["files"]
        with patch.object(workshop, "LAUNCHER", "/does-not-exist"), patch.object(workshop.prism, "FLATPAK", self.home):
            self.handoff(file=row["id"])
        self.assertEqual(self.proc.call_args.args[0], ["/usr/bin/flatpak", "run", "--file-forwarding",
                         "org.prismlauncher.PrismLauncher", "--import", "@@", str(path), "@@"])

    def test_editor_never_launches_game(self):
        with patch.object(workshop.prism,"primary_editor_id",return_value="Local Pack"):
            self.handoff(instance="Local Pack")
        self.assertEqual(self.proc.call_args.args[0], [workshop.LAUNCHER, "--show", "Local Pack"])
        with patch.object(workshop.prism,"resolve_library",return_value=("Other",True)):
            self.handoff(ref="opaque")
        self.assertEqual(self.proc.call_args.args[0], ["/usr/bin/flatpak","run","org.prismlauncher.PrismLauncher","--show","Other"])
