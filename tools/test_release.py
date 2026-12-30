"""Regression tests for the release tool. Run python3 -B -m unittest discover -s tools."""
from hashlib import sha256
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest
from unittest.mock import patch
from zipfile import ZipFile

import release


class ReleaseTests(unittest.TestCase):
    def setUp(self):
        self.enterContext(patch.dict(os.environ, {}))
        os.environ.pop("GAME_HARBOR_PRIVATE_TERMS", None)
        root = Path(self.enterContext(tempfile.TemporaryDirectory(dir=release.ROOT)))
        self.source = root / "portable"
        shutil.copytree(release.ROOT / "portable", self.source, symlinks=True)
        self.dist = root / "dist"

    def test_shared_mod_readers_are_identical(self):
        for name in ("profile-check.js", "gale.js", "network-setup.js"):
            self.assertEqual((release.ROOT / "windows/internal/social" / name).read_bytes(),
                             (self.source / "runtime/web" / name).read_bytes())
        self.assertEqual((release.ROOT / "windows/cmd/harbor/prism-library.js").read_bytes(),
                         (self.source / "runtime/web/prism-library.js").read_bytes())
        self.assertEqual((release.ROOT / "windows/cmd/harbor/backups.js").read_bytes(),
                         (self.source / "runtime/web/backups.js").read_bytes())

    def test_no_partial_release_without_companion(self):
        os.environ.pop("HARBOR_LINUX_CLIENT", None)
        os.environ["GO_BIN"] = str(self.dist.parent / "missing-go-tool")
        with self.assertRaises(FileNotFoundError):
            release.build(self.source, self.dist)
        self.assertFalse((self.dist / release.ARCHIVE).exists())

    def test_reproducible_checked_archive(self):
        marker = self.dist.parent / "home"
        test = self.source / "tests/test_isolation.py"
        test.write_text("""import os
from pathlib import Path
import unittest

class Isolation(unittest.TestCase):
    def test_fresh_home(self):
        home = Path.home()
        self.assertNotIn('PRIVATE_MARKER', os.environ)
        self.assertEqual(home.parent, Path(os.environ["TMPDIR"]))
        (home.parents[2] / "home").write_text(str(home))
""")
        original = (self.source / "files.json").read_bytes()
        with patch.dict(os.environ, PRIVATE_MARKER="must not propagate"):
            release.build(self.source, self.dist)
        self.assertFalse(Path(marker.read_text()).exists())
        path = self.dist / release.ARCHIVE
        digest = sha256(path.read_bytes()).hexdigest()
        self.assertEqual(path.with_suffix(".zip.sha256").read_text(), f"{digest}  {path.name}\n")
        with ZipFile(path) as package:
            prefix = release.FOLDER + "/"
            self.assertIn(prefix + "tests/test_isolation.py", package.namelist())
            client = package.read(prefix + "runtime/harbor-community-client")
            self.assertIn(sha256(client).hexdigest().encode(), package.read(prefix + "files.json"))
            self.assertEqual(package.getinfo(prefix + release.LAUNCHER).external_attr >> 16, 0o100755)
            self.assertEqual(package.getinfo(prefix + "install.py").external_attr >> 16, 0o100644)
        test.chmod(0o755)
        os.utime(test, (1, 1))
        release.build(self.source, self.dist)
        self.assertEqual(sha256(path.read_bytes()).hexdigest(), digest)
        self.assertEqual((self.source / "files.json").read_bytes(), original)

    def test_refresh_is_explicit_and_separate(self):
        old = self.source / "files.json"
        previous = old.read_bytes()
        with (self.source / "runtime/host.py").open("a") as stream:
            stream.write("\n# updated\n")
        with self.assertRaisesRegex(ValueError, "refresh-manifest"):
            release.build(self.source, self.dist)
        self.assertEqual(old.read_bytes(), previous)
        release.build(self.source, self.dist, refresh=True)
        self.assertNotEqual(old.read_bytes(), previous)
        self.assertFalse(self.dist.exists())

    def test_unreviewed_files_and_links_are_rejected_even_on_refresh(self):
        for name in ["settings.json", "runtime/extra.py", "tests/snapshot.sqlite"]:
            with self.subTest(name=name):
                extra = self.source / name
                extra.touch()
                with self.assertRaisesRegex(ValueError, "Unreviewed"):
                    release.build(self.source, self.dist, refresh=True)
                extra.unlink()
        folder = self.source / "runtime/web"
        real = self.dist.parent / "other"
        folder.rename(real)
        folder.symlink_to(real)
        with self.assertRaisesRegex(ValueError, "Symlink"):
            release.snapshot(self.source)

    def test_private_data_redacted(self):
        terms = self.dist.parent / "private-terms"
        terms.write_text("UniqueName\n")
        samples = ("UnIQuEnaMe", "/home/person", "someone@example.org",
                   "PRIVATE KEY", "token='12345678'", "/join#" + "a" * 32)
        with patch.dict(os.environ, GAME_HARBOR_PRIVATE_TERMS=str(terms)):
            for sample in samples:
                with self.subTest(sample=sample):
                    (self.source / "README.md").write_text(sample)
                    with self.assertRaisesRegex(ValueError, "private") as failure:
                        release.build(self.source, self.dist)
                    self.assertNotIn(sample, str(failure.exception))

    def test_failed_tests_preserve_previous_archive(self):
        self.dist.mkdir()
        package = self.dist / release.ARCHIVE
        package.write_bytes(b"previous")
        with patch.object(subprocess, "run", side_effect=subprocess.CalledProcessError(1, "sh")):
            with self.assertRaises(subprocess.CalledProcessError):
                release.build(self.source, self.dist)
        self.assertEqual([package], list(self.dist.iterdir()))
        self.assertEqual(package.read_bytes(), b"previous")
