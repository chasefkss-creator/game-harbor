"""Package layouts for the setup wizard and the isolated Minecraft runner."""
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import platform_tools
import profile_session


class JavaLocations(unittest.TestCase):
    def setUp(self):
        self.base = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.root = self.base / "jvm"

    def package(self, folder, version=None, executable=True):
        home = self.root / folder
        java = home / "bin/java"
        java.parent.mkdir(parents=True)
        java.touch(mode=0o700 if executable else 0o600)
        if version is not None:
            (home / "release").write_text(f'JAVA_VERSION="{version}"\n')
        return java

    def find(self, major):
        return platform_tools.java_runtime(major, (self.base / "missing", self.root))

    def test_supported_linux_package_names(self):
        for major, folder in ((21, "java-21-openjdk-amd64"), (21, "temurin-21-jre"),
                              (21, "java-21-temurin-jre"), (21, "temurin-21-jdk"),
                              (27, "jre-27-openjdk"), (27, "java-27-openjdk-27.0.1.x86_64")):
            with self.subTest(folder=folder):
                self.root = self.base / folder
                self.assertEqual(self.package(folder), self.find(major))

    def test_fedora_release_or_versioned_alias_required_for_latest(self):
        binary = self.package("java-latest-openjdk")
        self.assertIsNone(self.find(27))
        (self.root / "jre-27-openjdk").symlink_to(binary.parent.parent)
        self.assertEqual(self.find(27), binary)
        self.assertIsNone(self.find(21))
        (self.root / "jre-27-openjdk").unlink()
        (binary.parent.parent / "release").write_text('IMPLEMENTOR="Vendor"\nJAVA_VERSION="27.0.1+6"\n')
        self.assertEqual(self.find(27), binary)
        self.assertIsNone(self.find(21))

    def test_skip_wrong_package_even_when_alias_has_requested_version(self):
        binary = self.package("java-25-openjdk")
        (self.root / "java-21-openjdk").symlink_to(binary.parent.parent)
        self.package("temurin-21-jre", "25.0.1")
        self.package("java-210-openjdk")
        self.assertIsNone(self.find(21))
        self.assertEqual(self.package("temurin-21-jdk", "21.0.4"), self.find(21))

    def test_broken_inaccessible_or_unrelated_paths_do_not_count(self):
        self.package("java-21-openjdk", executable=False)
        self.package("jre-21", "21abc")
        (self.root / "java-21").symlink_to(self.root / "java-21")
        (self.root / "temurin-21-jre").symlink_to(self.base / "outside")
        fake = self.base / "outside/bin/java"
        fake.parent.mkdir(parents=True)
        fake.touch(mode=0o700)
        self.assertIsNone(self.find(21))

    def test_sandbox_mounts_java_trust_and_policy_files_read_only(self):
        need = {"/etc/java", "/etc/java-21-openjdk", "/etc/java-latest-openjdk",
                "/etc/pki/java/cacerts", "/etc/crypto-policies/back-ends/java.config"}
        with patch.object(Path, "exists", lambda p: str(p) in need):
            args = profile_session.sandbox(self.base)
        mounts = {args[i + 2] for i, key in enumerate(args) if key == "--ro-bind"}
        self.assertTrue(need <= mounts)
        self.assertFalse({"/etc", "/etc/pki", "/etc/crypto-policies"} & mounts)
        self.assertEqual(args.count("--bind"), 1)

    def test_missing_release_has_actionable_advice(self):
        with patch.object(profile_session, "java_runtime", return_value=None):
            for game, java in (("26.3", 27), ("1.21.4", 21)):
                with self.assertRaisesRegex(ValueError, f"Temurin {java}"):
                    profile_session.java(game)
