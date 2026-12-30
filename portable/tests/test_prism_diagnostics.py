"""Disposable, offline Prism launches. No real profiles, games or accounts."""
import json
import os
from pathlib import Path
import tempfile
import time
from types import SimpleNamespace
import unittest
import zipfile
from unittest.mock import patch

import prism
import prism_diagnostics as detective
import workshop


JAVA = "Caused by: java.lang.UnsupportedClassVersionError: Main"
HEAP = "java.lang.OutOfMemoryError: Java heap space"
DISK = "java.io.IOException: No space left on device"
FLAG = "VM Arguments: -XX:+HeapDumpOnOutOfMemoryError"
PRIVATE = "SECRET_PLAYER_valuetest"


class Replay(unittest.TestCase):
    def test_new_crash_or_stop_supersedes_clean_exit(self):
        for line, expected in [("Process crashed.", "unknown"),
                               ("Process crashed with exitcode 1.", "unknown"),
                               ("Process was killed by user.", "interrupted"),
                               ("Process exited with code -1073741510.", "interrupted")]:
            raw = ("Process exited with code 0.\n[Launcher] " + line).encode()
            self.assertEqual(detective._analyse({"launcher": (1, raw)})[0], expected)

    def test_review_cases_and_holdout(self):
        for text, expected in [
            ("Caused by: java.util.zip.ZipException: zip END header not found", "archive"),
            ("Invalid or corrupt jarfile private.jar", "archive"),
            ("java.nio.channels.OverlappingFileLockException", "lock"),
            ("Failed to lock world private", "lock"),
            ("Failed loading config file private", "config"),
            ("Unrecognized VM option bad", "arguments"),
            ("Failed to load registries due to above errors", "registry"),
            ("[CHAT] Failed to lock world private", "unknown"),
            ("A description of Invalid or corrupt jarfile", "unknown"),
            (FLAG, "unknown"), (FLAG + "\n" + JAVA, "java"), (DISK, "disk"),
            ("Missing or unsupported mandatory dependencies:", "dependencies"),
            ("DuplicateModsFoundException: Duplicate mods found", "duplicate"),
            ("java.lang.OutOfMemoryError: unable to create native thread", "threads"),
            (HEAP, "heap"), ("Process exited with code 137", "interrupted"),
            ("[CHAT] OutOfMemoryError", "unknown"), ("Incompatible mods found!", "conflict"),
            ("java.lang.NullPointerException: Initializing game\n    at org.embeddedt.vintagefix.stitcher.TurboStitcher.getSlots(TurboStitcher.java:156)", "vintagefix"),
            ("VK_ERROR_DEVICE_LOST", "graphics"),
            (JAVA + "\nProcess exited with code 1\nProcess exited with code 0", "success"),
            ("Something went wrong", "unknown"), ("-XX:+ExitOnOutOfMemoryError", "unknown"),
            ("-XX:+CrashOnOutOfMemoryError", "unknown"),
            (JAVA + "\n[Launcher] Process exited with code 1\n[Launcher] Process exited with code 0", "success"),
            ("Could not reserve enough space for 4194304KB object heap", "reserve"),
            ("Process exited with code 143", "interrupted"),
            ("Could not find or load main class Main", "launch"),
            ("[CHAT] No space left on device\n" + JAVA, "java"), ("EXCEPTION_ACCESS_VIOLATION", "native"),
            ("[Render thread/WARN]: " + HEAP, "unknown"),
            ('Example: "' + JAVA + '"', "unknown"),
            ("[Render thread/INFO]: [CHAT] " + JAVA, "unknown"),
            ("VK_ERROR_OUT_OF_DEVICE_MEMORY", "vram"),
            ("[12:00:00] [main/ERROR]: " + JAVA, "java"),
            ("[Launcher] Process was killed.", "interrupted"),
            ("Process exited with code -9", "interrupted"),
            ("11:52:30.003 [Launcher] Process exited with code -15", "interrupted"),
            ("Process ended with exit code 0", "success"),
            ('Exception in thread "main" ' + HEAP, "heap"),
            ("java.nio.file.AccessDeniedException: " + PRIVATE, "access"),
            ("java.lang.OutOfMemoryError: Metaspace", "memory"),
            ("- Mod 'Map' (map) requires any version of Library, which is missing!", "dependencies"),
        ]:
            with self.subTest(text=text):
                state, found, previous = detective._analyse({"log": (1, text.encode())})
                self.assertEqual(found[0]["code"] if found else state, expected)
                self.assertEqual(previous, expected == "success" and "code 1" in text)

    def test_rank_and_conflicting_evidence(self):
        state, found, _ = detective._analyse({
            "report": (2, ("Incompatible mods found!\n" + JAVA).encode()),
            "log": (1, (HEAP + "\n" + JAVA).encode()),
        })
        self.assertEqual(state, "found")
        self.assertEqual(found[0], dict(code="java", confidence="high", source="report"))
        self.assertEqual(len({f["code"] for f in found}), len(found))
        self.assertEqual(detective._analyse({"log": (3, HEAP.encode()),
                                             "launcher": (1, b"Process exited with code 0")})[:2],
                         ("unknown", []))
        for other in [{"jvm": (3, b"# SIGSEGV (0xb)")}, {"launcher": (1, b"Process exited with code 0")}]:
            self.assertEqual(detective._analyse({"report": (2, HEAP.encode()), **other})[:2], ("unknown", []))


class Launch(unittest.TestCase):
    def setUp(self):
        root = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.host = SimpleNamespace(root=root / "home")
        self.enterContext(patch.object(prism, "INSTANCES", root / "instances"))
        self.instance = prism.INSTANCES / PRIVATE
        self.game = self.instance / ".minecraft"
        self.log = self.game / "logs" / "latest.log"
        self.log.parent.mkdir(parents=True)
        self.report = self.game / "crash-reports" / "crash-2026-12-29_12.00.00-client.txt"
        self.report.parent.mkdir()
        self.jvm = self.game / "hs_err_pid389.log"
        self.cfg = self.instance / "instance.cfg"
        self.cfg.write_text(f"[General]\nname={PRIVATE}\nlastLaunchTime={int(time.time()) - 60}\n")
        self.manifest = self.instance / "mmc-pack.json"
        self.manifest.write_text(json.dumps(dict(components=[dict(uid="net.minecraft", version="1.20.1")])))

    def call(self, action="diagnose", name=PRIVATE, **kwargs):
        out = workshop.handle(self.host, dict(action=action, instance=name, **kwargs))
        self.assertNotIn(PRIVATE, json.dumps(out))
        return out

    def test_local_java_and_live_events(self):
        (prism.INSTANCES.parent / "prismlauncher.cfg").write_text(
            f"[General]\nJavaVersion=1.8.0_321\nJavaArchitecture=32\nMaxMemAlloc=4096\n"
            f"JvmArgs=-Xmx5G {PRIVATE}\nWrapperCommand={PRIVATE}\n")
        data = self.call("clientruntime")
        self.assertEqual((data["major"], data["bits"], data["maximum"]), (8, 32, 4096))
        self.assertTrue(data["heapFlags"] and data["hooks"])
        self.cfg.write_text(f"[General]\nOverrideJavaLocation=true\nJavaPath={PRIVATE}\nJavaVersion=21.0.6+7\n"
                            "JavaRealArchitecture=amd64\nOverrideJavaArgs=true\nOverrideCommands=true\n")
        data = self.call("clientruntime")
        self.assertEqual((data["major"], data["bits"], data["override"]), (21, 64, True))
        self.assertFalse(data["heapFlags"] or data["hooks"])
        self.cfg.write_text(f"[General]\nOverrideJavaLocation=true\nJavaVersion={PRIVATE}\n")
        self.assertEqual(self.call("clientruntime")["major"], 0)
        self.log.write_text((HEAP + " " + PRIVATE + "\n") * 36 + "[CHAT] " + JAVA + "\nProcess exited with code 0\n")
        self.assertEqual(self.call("liveevents")["logs"][0]["events"], ["heap"] * 23 + ["success"])
        self.log.unlink()
        self.log.symlink_to(self.cfg)
        self.assertEqual(self.call("liveevents"), dict(logs=[], skipped=True))

    def test_local_fabric_isolation(self):
        mods = self.game / "mods"
        mods.mkdir()
        with zipfile.ZipFile(mods / "a.jar", "w") as jar:
            jar.writestr("fabric.mod.json", json.dumps(dict(id="main", provides=["alias"], depends={"lib": PRIVATE},
                                                           suggests={"optional": "*"})))
        p = prism._instance(PRIVATE)
        result = self.call("identify", source="isolation", confirm=False, revision=p["inventoryRevision"],
                           ids=[p["mods"][0]["id"]])
        self.assertEqual(result["matches"][0]["fabric"], {"provides": ["main", "alias"], "requires": ["lib"]})

    def test_watch_only_new_bytes_and_private_state(self):
        self.assertEqual(self.call()["state"], "no-log")
        self.log.write_text(HEAP + "\n" + PRIVATE + "\n")
        self.assertTrue(self.call("watch")["watching"])
        self.assertTrue(self.call("detectstatus")["watching"])
        self.assertEqual(self.call()["state"], "unchanged")
        with self.log.open("a") as log:
            log.write("[CHAT] " + JAVA + "\n")
        self.assertEqual(self.call()["state"], "unknown")
        with self.log.open("a") as log:
            log.write(JAVA + "\n")
        self.assertEqual([r["code"] for r in self.call()["findings"]], ["java"])
        for entry in self.host.root.rglob("*.json"):
            self.assertNotIn(PRIVATE, entry.name + entry.read_text())
            self.assertEqual(entry.stat().st_mode & 0o777, 0o600)
        self.assertFalse(self.call("clearwatch")["watching"])
        self.assertFalse(list(self.host.root.rglob("*.json")))

    def test_rotation_truncation_and_rewrites_larger_than_old_file(self):
        self.log.write_text(JAVA * 8)
        self.call("watch")
        self.log.write_text(HEAP)
        self.assertEqual(self.call()["findings"][0]["code"], "heap")
        self.log.rename(self.log.with_name("old.log"))
        self.log.write_text(DISK)
        self.assertEqual(self.call()["findings"][0]["code"], "disk")
        self.call("watch")
        self.log.write_text(JAVA + "\n" + "x" * 256)
        self.assertEqual(self.call()["findings"][0]["code"], "java")

    def test_new_report_jvm_and_retry(self):
        self.call("watch")
        self.report.write_text(JAVA + "\n" + "x" * detective.SAMPLE + "\n" + HEAP)
        self.assertEqual(self.call()["findings"], [dict(code="java", confidence="high", source="report")])
        self.call("watch")
        self.jvm.write_text("# EXCEPTION_ACCESS_VIOLATION\n")
        self.assertEqual(self.call()["findings"][0]["source"], "jvm")
        (self.instance / "launcher.log").write_text("[Launcher] Process exited with code 1\n"
                                                    "[Launcher] Process exited with code 0\n")
        result = self.call()
        self.assertEqual((result["state"], result["previous"], result["findings"]), ("success", True, []))

    def test_concurrent_instances_and_age(self):
        second = prism.INSTANCES / "second"
        (second / "minecraft" / "logs").mkdir(parents=True)
        (second / "instance.cfg").write_bytes(self.cfg.read_bytes())
        self.call("watch")
        (second / "minecraft" / "logs" / "latest.log").write_text(JAVA)
        self.assertFalse(self.call(name="second")["watching"])
        self.assertEqual(self.call()["state"], "no-log")
        self.call("clearwatch")
        self.log.write_text(HEAP)
        for delta in (-120, 120):
            stamp = int(time.time()) + delta
            os.utime(self.log, (stamp, stamp))
            self.assertEqual(self.call()["state"], "no-log")

    def test_known_good_changes_and_repeat_clue(self):
        self.log.write_text(HEAP + "\nProcess exited with code 0")
        self.assertTrue(self.call("working")["baseline"])
        self.assertEqual(self.call()["changes"], [])
        (self.game / "mods").mkdir()
        (self.game / "mods" / "off.jar.disabled").touch()
        self.assertEqual(self.call()["changes"], [])
        (self.game / "mods" / (PRIVATE + "-1.2.jar")).touch()
        self.cfg.write_text(self.cfg.read_text() + f"MaxMemAlloc=2048\nJavaPath=/opt/{PRIVATE}/java\n")
        self.manifest.write_text(json.dumps(dict(components=[dict(uid="net.minecraft", version="1.21.1"),
                                                             dict(uid="net.fabricmc.fabric-loader", version="0.16")])))
        self.log.write_text(HEAP + "\n" + DISK)
        result = self.call()
        self.assertCountEqual(result["changes"], detective.FIELDS)
        self.assertEqual(result["findings"][0]["code"], "disk")
        self.assertEqual(result["findings"][1]["confidence"], "medium")
        self.assertFalse(self.call("clearbaseline")["baseline"])
        self.assertEqual(self.call()["changes"], [])

    def test_mod_release_change_and_clipped_chat(self):
        mods = self.game / "mods"
        index = mods / ".index"
        index.mkdir(parents=True)
        (mods / "mod.jar").touch()
        metadata = index / "mod.pw.toml"
        for release in ("1.0", "2.0"):
            metadata.write_text(f'filename="mod.jar"\nx-prismlauncher-version-number="{release}"\n')
            if release == "1.0":
                self.call("working")
        self.assertEqual(self.call()["changes"], ["mods"])
        self.log.write_bytes(b"[CHAT] " + (JAVA + "\n").encode().ljust(detective.SAMPLE))
        self.assertEqual(self.call()["state"], "unknown")

    def test_special_files_and_request_body(self):
        other = self.game / PRIVATE
        other.write_text(JAVA)
        for setup in (self.log.symlink_to, self.log.hardlink_to, lambda _: os.mkfifo(self.log)):
            setup(other)
            with self.assertRaises(ValueError):
                self.call("watch")
            self.assertFalse(self.call("detectstatus")["watching"])
            result = self.call()
            self.assertTrue(result["skipped"])
            self.assertFalse(result["findings"])
            self.log.unlink()
        with self.assertRaises(ValueError):
            self.call("diagnose", path=str(other))
        with self.assertRaises(ValueError):
            self.call("watch", name="../" + PRIVATE)
