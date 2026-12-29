"""Package layouts for the setup wizard and the isolated Minecraft runner."""
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

import hashlib
import io
import tarfile
import threading
import time

import managed_java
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
            for game, java in (("26.3", 25), ("1.21.4", 21), ("1.20.1", 17)):
                with self.assertRaisesRegex(ValueError, f"Temurin {java}"):
                    profile_session.java(game)


class ManagedJava(unittest.TestCase):
    def setUp(self):
        self.base = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.enterContext(patch.object(managed_java, "available", return_value=True))
        self.fetch = self.enterContext(patch.object(managed_java, "_fetch"))
        self.enterContext(patch.dict(managed_java.PINS, {}))

    def fixture(self, major, extra=None):
        buf = io.BytesIO()
        with tarfile.open(fileobj=buf, mode="w:gz") as archive:
            member = tarfile.TarInfo(f"jdk-{major}.0.1+2-jre/bin/java")
            data = b"test only"
            member.mode = 0o755
            member.size = len(data)
            archive.addfile(member, io.BytesIO(data))
            if extra:
                archive.addfile(extra)
        body = buf.getvalue()
        digest = hashlib.sha256(body).hexdigest()
        managed_java.PINS[major] = (f"{major}.0.1", 2, len(body), digest)
        self.fetch.return_value = body
        return self.base/"runtime-cache"/(digest + ".bin")

    def test_three_runtime_families_and_cold_restart(self):
        for version,major in (("1.20.1",17),("1.21.1",21),("26.3",25)):
            self.assertEqual(profile_session.major_for(version), major)
            cache = self.fixture(major)
            self.fetch.reset_mock()
            with managed_java.runtime(self.base,major,None) as java:
                self.assertEqual(java.read_bytes(), b"test only")
                args, command = profile_session.sandbox_java(self.base/"world",version,java)
                self.assertEqual(command, "/temurin/bin/java")
                idx = args.index("/temurin")
                self.assertEqual(args[idx-2:idx], ["--ro-bind",str(java.parent.parent)])
                java.write_bytes(b"changes to extracted content")
            self.assertFalse(java.exists())
            with managed_java.runtime(self.base,major,None) as other:
                self.assertEqual(other.read_bytes(), b"test only")
            self.fetch.assert_called_once_with(major,None)
            self.assertEqual(cache.stat().st_mode & 0o777,0o600)
            cache.write_bytes(b"invalid")
            managed_java.prepare(self.base,major)
            self.assertEqual(self.fetch.call_count,2)

    def test_missing_parent_folders_created_before_network_request(self):
        self.fixture(21)
        root = self.base/"new"/"data"/"harbor"
        def check_parent(*_):
            self.assertTrue((root/"runtime-cache").is_dir())
            return self.fetch.return_value
        self.fetch.side_effect = check_parent
        managed_java.prepare(root,21)
        self.assertTrue(list((root/"runtime-cache").glob("*.bin")))

    def test_exact_pin_and_safe_archive_paths(self):
        path = self.fixture(17)
        with self.assertRaisesRegex(ValueError,"verify Java 17"):
            self.fetch.return_value = self.fetch.return_value + b"x"
            managed_java.prepare(self.base,17)
        self.assertFalse(path.exists())
        link = tarfile.TarInfo("jdk-17.0.1+2-jre/jump")
        link.type = tarfile.SYMTYPE
        link.linkname = "../../outside"
        for extra in [link, tarfile.TarInfo("jdk-17.0.1+2-jre/../oops")]:
            self.fixture(17,extra)
            with self.assertRaisesRegex(ValueError,"prepare Java 17"):
                with managed_java.runtime(self.base,17,None):
                    self.fail("unsafe archive staged")
        self.assertFalse((self.base/"runtime-cache"/"oops").exists())

    def test_local_runtime_wins_and_requests_do_not_install(self):
        with patch.object(profile_session, "java_runtime", side_effect=lambda m: Path("/usr/lib/jvm/java-27/bin/java") if m == 27 else None):
            local = profile_session.installed("26.3")
            with managed_java.runtime(self.base,25,local) as existing:
                self.assertEqual(existing,Path("/usr/lib/jvm/java-27/bin/java"))
            with patch.object(profile_session.os, "access", return_value=True), patch.object(profile_session, "allowed", return_value=True):
                profile_session.ready({"version":"1.21.1"})
        self.fetch.assert_not_called()
        self.assertFalse((self.base/"runtime-cache").exists())

    def test_reject_unexpected_redirect(self):
        redirect = managed_java._AssetRedirect()
        for url in ("http://release-assets.githubusercontent.com/file",
                    "https://release-assets.githubusercontent.com.example.invalid/file"):
            with self.assertRaises(ValueError):
                redirect.redirect_request(None,None,302,"",{},url)


class RuntimeDeadline(unittest.TestCase):
    def test_trickle_cannot_extend_total_download_time(self):
        closed = threading.Event()
        with patch.object(managed_java,"build_opener") as opener, \
                patch.object(managed_java,"DOWNLOAD_SECONDS",.15):
            session = opener.return_value.open.return_value
            response = session.__enter__.return_value
            response.status = 200
            def slow_chunk(_):
                time.sleep(.01)
                return b"a"
            response.read1.side_effect = slow_chunk
            session.__exit__.side_effect = lambda *_: closed.set()
            with self.assertRaises(TimeoutError):
                managed_java._fetch(21)
            self.assertTrue(closed.wait(2))
            response.read.assert_not_called()
            self.assertGreater(response.read1.call_count, 1)

    def test_cancellation_during_blocked_read_stops_waiting(self):
        release, entered, closed = threading.Event(), threading.Event(), threading.Event()
        def read(_):
            entered.set()
            release.wait(3)
            return b"x"
        with patch.object(managed_java,"build_opener") as opener:
            session = opener.return_value.open.return_value
            response = session.__enter__.return_value
            response.status = 200
            response.read1.side_effect = read
            session.__exit__.side_effect = lambda *_: closed.set()
            try:
                with self.assertRaises(managed_java.Cancelled):
                    managed_java._fetch(17, entered.is_set)
                self.assertFalse(closed.is_set())
            finally:
                release.set()
            self.assertTrue(closed.wait(2))
            response.read1.assert_called_once()
