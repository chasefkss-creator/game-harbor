"""No Steam, Faugus or personal launcher directories are opened in these tests."""
from __future__ import annotations
import gzip
import http.client
import json
import os
from pathlib import Path
import re
import shutil
from urllib.parse import unquote, urlsplit
import subprocess
import tempfile
from concurrent.futures import ThreadPoolExecutor
import time
import unittest
import unittest.mock

import engine
import helper
import install
import steam_adapter

STEAM = "steam:892970"
TEST_GAME = "Harbor test"
FAUGUS_TITLE = "Offline test"


def put(path, text):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text)


def seed(home):
    steam = home / ".local/share/Steam"
    apps = steam / "steamapps"
    (apps / "common/Valheim").mkdir(parents=True)
    put(apps / "appmanifest_892970.acf", '"appid" "892970"\n"name" "' + TEST_GAME +
        '"\n"installdir" "Valheim"\n"buildid" "1234"\n')
    put(steam / "userdata/111/config/localconfig.vdf",
        '"892970"\n{\n"LaunchOptions" "-Vulkan password=HIDDEN %command%"\n}')
    faugus = home / ".local/share/faugus-launcher"
    put(faugus / "games.json", json.dumps([dict(title=FAUGUS_TITLE, gameid="harbor",
        runner="Proton-GE Latest", gamemode=True, launch_options="HIDDEN")]))
    return home/"steam-892970.log", faugus/"logs/harbor/umu.log"


class Helper(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name)
        self.log, self.umu = seed(self.home)
        self.book = engine.Logbook(self.home)
        self.addCleanup(self.book.db.close)
        self.faugus, = (k for k in self.book.games if k.startswith("faugus:"))

    def test_protocol(self):
        valid = dict(v=1, gameId=STEAM, launchId="run-03")
        self.assertEqual(engine.parse_request(json.dumps(valid)), valid)
        for bad in [dict(valid, v=True),dict(valid, v=0),dict(valid, v=1.0),dict(valid, launchId="../a"),
                    dict(valid, gameId="steam:13;sh"),dict(valid,url="http://localhost"),
                    dict(valid, gameId="faugus:../../run"),dict(valid, launchId=""),dict(cmd="app"),
                    dict(valid,gameId="https://example.org/"), [valid]]:
            with self.assertRaises(ValueError):
                engine.parse_request(json.dumps(bad))
        with self.assertRaises(ValueError):
            engine.parse_request('{"v":1,"v":1,"gameId":"steam:3"}')
        with self.assertRaises(ValueError):
            self.book.start("steam:2")

    def test_confirmed_baseline_and_new_runner(self):
        self.assertEqual(self.book.games[STEAM], TEST_GAME)
        self.assertEqual(self.book.games[self.faugus], FAUGUS_TITLE)
        for game, file in [(STEAM,self.log), (self.faugus,self.umu)]:
            self.book.start(game)
            time.sleep(.01)
            put(file,"Proton: 1747000000 GE-Proton10-5\nReached menu\n")
            good = self.book.finish(game, True)
            self.assertEqual(good["last"]["runner"], "GE-Proton10-5")
            self.book.start(game)
            time.sleep(.01)
            put(file, "Proton: 1747000001 GE-Proton10-6\n[Chat] OutOfMemoryError\n"
                      "VK_ERROR_DEVICE_LOST at /home/somebody/HIDDEN --password=HIDDEN\n")
            bad = self.book.finish(game, False)
            self.assertEqual(bad["reference"], good["last"])
            self.assertEqual(bad["last"]["findings"], ["Graphics problem"])
            self.assertIn(("Runner", "GE-Proton10-5", "GE-Proton10-6"), bad["diagnosis"]["changed"])
            self.assertNotIn("HIDDEN", str(bad))
            self.assertNotIn("somebody", str(bad))
            self.assertIn("Vulkan" if game == STEAM else "gamemode", bad["last"]["options"])
            self.assertEqual(self.book.history(game), bad)
        self.book.clear(STEAM)
        self.assertIsNone(self.book.history(STEAM))
        self.assertTrue(self.book.history(self.faugus))
        self.book.clear()
        self.assertIsNone(self.book.history(self.faugus))

    def test_steam_nested_options(self):
        root = self.home / ".local/share/Steam"
        settings = root / "userdata/111/config/localconfig.vdf"
        data = r'''
            "UserLocalConfigStore" { "Software" { "Valve" { "Steam" { "Apps" {
                "892969" { "LaunchOptions" "-dx11" }
                "892970" {
                    "cloud" { "LaunchOptions" "-safe" "escaped" "\"}{" }
                    // cloud backup
                    "LaunchOptions" "-Vulkan HIDDEN={secret} -windowed %command%"
                    "autocloud" { "enabled" "1" }
                }
                "892971" { "LaunchOptions" "-dx12" }
            } } } } }
        '''
        put(settings, data)
        self.assertEqual(steam_adapter.launch_options(root, "892970"), ["Vulkan","Windowed"])
        for invalid in (data.rstrip()[:-1], data * 2, '"deep"{' * 65 + data + '}' * 65,
                        data.replace("-Vulkan", "x" * 5000), data + (" " * (2 * 1024 * 1024))):
            self.assertIsNone(steam_adapter.app_options(invalid, "892970"))
        put(root / "userdata/222/config/localconfig.vdf", data.replace("-Vulkan", "-dx11"))
        self.assertEqual(steam_adapter.launch_options(root, "892970"), [])

    def test_steam_plugin_fingerprint(self):
        plugins = self.home / ".local/share/Steam/steamapps/common/Valheim/BepInEx/plugins/sub"
        plugin = plugins / "HIDDEN.dll"
        put(plugin, "aaa")
        when = plugin.stat()
        first = engine.info(self.home, STEAM)[0]["profile"]
        self.assertIn("1 plugin",first)
        self.assertNotIn("HIDDEN",first)
        put(plugin, "bbb")
        os.utime(plugin,ns=(when.st_atime_ns,when.st_mtime_ns))
        self.assertNotEqual(engine.info(self.home, STEAM)[0]["profile"], first)
        (plugins / "alias.dll").symlink_to(plugin)
        self.assertEqual(engine.info(self.home, STEAM)[0]["profile"], "")
        self.assertEqual(plugin.read_text(), "bbb")

    def test_no_stale_failures(self):
        put(self.umu,"OutOfMemoryError\n")
        self.book.start(self.faugus)
        time.sleep(.01)
        with self.umu.open("a") as out:
            out.write("User cancelled\n")
        report = self.book.finish(self.faugus, False)
        self.assertTrue(report["last"]["logs"])
        self.assertEqual(report["last"]["findings"], [])
        self.book.start(self.faugus)
        self.assertFalse(self.book.finish(self.faugus, False)["last"]["logs"])
        put(self.log,"VK_ERROR_DEVICE_LOST\n")
        self.book.start(STEAM)
        time.sleep(.01)
        Path(str(self.log)+".gz").write_bytes(gzip.compress(self.log.read_bytes()))
        self.log.unlink()
        self.assertFalse(self.book.finish(STEAM, False)["last"]["logs"])

    def test_settings_and_retention(self):
        self.book.settings(False)
        self.book.start(STEAM)
        put(self.log, "VK_ERROR_DEVICE_LOST\n")
        known = self.book.finish(STEAM, True)["last"]
        self.assertFalse(known["logs"])
        for _ in range(23):
            self.book.start(STEAM)
            self.book.finish(STEAM, False)
        history = self.book.history(STEAM)
        self.assertEqual(history["count"], 20)
        self.assertEqual(history["reference"], known)
        self.book.start(STEAM)
        with unittest.mock.patch.object(engine.time, "time", return_value=2000000000):
            newer = self.book.finish(STEAM, True)["last"]
        self.book.start(STEAM)
        self.assertEqual(self.book.finish(STEAM, False)["reference"], newer)
        self.book.clear(STEAM)
        self.assertIsNone(self.book.history(STEAM))
        self.book.start(STEAM)
        self.book.settings(True)
        with self.assertRaises(ValueError):
            self.book.finish(STEAM, True)

    def test_bounded_and_private(self):
        put(self.log,"Incompatible mods found\n" + ("z" * (engine.LOG_LIMIT+4096)))
        self.assertEqual(len(engine.read_log(self.log, self.home)[-1]),engine.LOG_LIMIT)
        compressed = self.log.with_suffix(".gz")
        compressed.write_bytes(gzip.compress(self.log.read_bytes()))
        self.assertIsNone(engine.read_log(compressed, self.home))
        link = self.log.with_name("fake")
        link.symlink_to(self.log)
        pipe = self.home/"blocked"
        os.mkfifo(pipe)
        self.assertFalse(engine.observe(self.home, [link, pipe, Path("/etc/hosts")]))
        self.assertFalse(engine.clean("GE-Proton Latest"))
        self.assertFalse(engine.clean("HIDDEN/credentials"))

    def test_loopback_session(self):
        with helper.application(self.book, STEAM) as server:
            with ThreadPoolExecutor(max_workers=1) as pool:
                def send(origin, token):
                    conn = http.client.HTTPConnection(server.address,timeout=4)
                    conn.request("POST","/check",'{"op":"open"}',{"Origin":origin,
                        "Content-Type":"application/json","X-Check":token})
                    response = conn.getresponse()
                    result = response.status, response.read()
                    conn.close()
                    return result
                def query(origin, token):
                    work = pool.submit(send, origin, token)
                    server.handle_request()
                    return work.result(timeout=5)
                origin = "http://"+server.address
                self.assertEqual(query("https://example.org",server.token)[0],403)
                self.assertEqual(query(origin,"wrong")[0],403)
                status, data = query(origin,server.token)
                self.assertEqual(status,200)
                self.assertEqual(json.loads(data)["initial"],STEAM)

    def test_private_desktop_launch(self):
        install.install(Path(__file__).resolve().parent, self.home)
        stub = self.home / "browser"
        stub.write_text('#!/bin/sh\nprintf "%s" "$1" > "$HOME/address"\n')
        stub.chmod(0o700)
        env = dict(HOME=str(self.home), PATH="/usr/bin:/bin", BROWSER=str(stub), USER="harbortest")
        exe = self.home / ".local/share/game-harbor-troubleshooter/launch"
        req = json.dumps(dict(v=1, gameId=STEAM, launchId="qa-01"))
        proc = subprocess.Popen([exe, "--request", req], env=env)
        try:
            address = self.home / "address"
            for _ in range(80):
                if address.exists() and address.stat().st_size:
                    break
                time.sleep(.05)
            argv = address.read_text()
            page = Path(unquote(urlsplit(argv).path))
            self.assertEqual(page.stat().st_mode & 0o777, 0o600)
            self.assertEqual(page.parent.stat().st_mode & 0o777, 0o700)
            u = urlsplit(re.search(r'url=(http://[^"]+)', page.read_text())[1])
            self.assertNotIn(u.fragment, argv)
            for op in ("open", "exit"):
                conn = http.client.HTTPConnection(u.netloc, timeout=5)
                conn.request("POST", "/check", json.dumps(dict(op=op)), {"Origin":"http://"+u.netloc,
                             "X-Check":u.fragment, "Content-Type":"application/json"})
                response = conn.getresponse()
                self.assertEqual(response.status, 200)
                data = json.loads(response.read())
                conn.close()
                if op == "open":
                    self.assertEqual(data["initial"], STEAM)
                    for _ in range(40):
                        if not page.exists():
                            break
                        time.sleep(.025)
                    self.assertFalse(page.exists())
            self.assertEqual(proc.wait(timeout=6), 0)
            self.assertFalse(page.parent.exists())
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=5)

    def test_install_and_reinstall(self):
        root = Path(__file__).resolve().parent
        home = self.home/"private home"
        for _ in range(2):
            install.install(root,home)
        base = home/".local/share"
        launcher = base/"game-harbor-troubleshooter/launch"
        self.assertEqual(subprocess.check_output([launcher,"--protocol"]).strip(), b"1")
        self.assertEqual(subprocess.run([launcher,"--check",json.dumps(dict(v=1,gameId=STEAM))],
                         env={**os.environ, "HOME":str(home)},capture_output=True).returncode,3)
        if shutil.which("desktop-file-validate"):
            subprocess.run(["desktop-file-validate",base/"applications/game-harbor-troubleshooter.desktop"],check=True)
        put(launcher.parent/"personal.txt","preserve")
        with self.assertRaises(ValueError):
            install.install(root,home)
        self.assertEqual((launcher.parent/"personal.txt").read_text(),"preserve")
