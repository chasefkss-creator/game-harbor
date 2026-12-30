import errno
import importlib.util
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from types import SimpleNamespace
from unittest import mock

import app
import harbor
import prism
import profile_session
import valheim

PORTABLE = Path(__file__).resolve().parents[1]


class Folder(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name).resolve()


class InviteWorkshop(unittest.TestCase):
    def test_invite_shares_prism_lock_and_rechecks_idle(self):
        guard, child = socket.socketpair()
        child.settimeout(2)
        with mock.patch.object(prism, "require_primary"), mock.patch.object(prism, "_idle") as idle:
            thread = threading.Thread(target=app.Community._prism_guard, args=(guard,), daemon=True)
            thread.start()
            with child:
                with prism.LOCK:
                    child.sendall(b"C")
                    self.assertEqual(child.recv(1), b"0")
                child.sendall(b"C")
                self.assertEqual(child.recv(1), b"1")
                self.assertTrue(prism.LOCK.locked())
                idle.side_effect = ValueError("busy")
                child.sendall(b"C")
                self.assertEqual(child.recv(1), b"0")
                child.sendall(b"R")
            thread.join(timeout=2)
            self.assertFalse(thread.is_alive())
            self.assertFalse(prism.LOCK.locked())


class Sandbox(Folder):
    def setUp(self):
        super().setUp()
        profile_session._probe.cache_clear()
        self.addCleanup(profile_session._probe.cache_clear)

    def test_blocked_system_is_explained_and_rechecked(self):
        refused = subprocess.CalledProcessError(1, "bwrap")
        with mock.patch.object(profile_session.subprocess, "run", side_effect=refused) as run, \
                mock.patch.object(profile_session.os, "access", return_value=True), \
                mock.patch.object(profile_session, "java", return_value="/usr/bin/java"):
            for _ in range(2):
                with self.assertRaisesRegex(ValueError, "blocks the sandbox"):
                    profile_session.ready({"version": "1.21.4"})
            self.assertEqual(run.call_count, 2)
            run.side_effect = None
            profile_session.ready({"version": "1.21.4"})
            profile_session.ready({"version": "1.21.4"})
            self.assertEqual(run.call_count, 3)


class Installer(Folder):
    def setUp(self):
        super().setUp()
        spec = importlib.util.spec_from_file_location("harbor_install", PORTABLE / "install.py")
        self.install = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.install)
        self.install.BASE = self.root

    def test_java17_setup_check_prefers_installed_and_never_downloads(self):
        with (mock.patch.object(self.install.home_network, "discover", return_value=[]),
              mock.patch("profile_session.allowed", return_value=True),
              mock.patch("platform_tools.java_runtime") as runtime,
              mock.patch("managed_java.available") as automatic,
              mock.patch("managed_java._fetch") as fetch):
            for local, supported, message in ((True, False, "Java 17 found"),
                                               (False, True, "prepares Java 17"),
                                               (False, False, "Install OpenJDK 17")):
                runtime.side_effect = lambda major: "/usr/bin/java" if local and major == 17 else None
                automatic.return_value = supported
                row = next(r for r in self.install.inspect()["checks"] if "1.20.1" in r["label"])
                self.assertIn("Magic and rituals", row["label"])
                self.assertEqual(row["ok"], local or supported)
                self.assertIn(message, row["detail"])
            fetch.assert_not_called()

    def test_only_its_own_unfinished_files_are_accepted(self):
        (self.root / ".lock").touch()
        (self.root / ("a1" * 12)).mkdir()
        launcher = self.root / "Game Harbor"
        launcher.write_bytes(b"#!/bin/sh\n" + self.install.MARK.encode())
        self.assertTrue(self.install.unfinished())
        launcher.write_bytes(b"#!/bin/sh\n# something else")
        self.assertFalse(self.install.unfinished())
        launcher.unlink()
        (self.root / "data").mkdir()
        self.assertFalse(self.install.unfinished())


class Steam(Folder):
    def test_server_in_a_second_library(self):
        home, second = self.root / "home", self.root / "games"
        (home / ".local/share/Steam/steamapps").mkdir(parents=True)
        (home / ".local/share/Steam/steamapps/libraryfolders.vdf").write_text(f'"libraryfolders"\n{{\n "path" "{second}"\n}}\n')
        server = second / "steamapps/common/Valheim dedicated server"
        server.mkdir(parents=True)
        (server / valheim.EXE).write_bytes(b"server")
        (second / "steamapps/appmanifest_896660.acf").write_text("")
        with mock.patch.object(Path, "home", return_value=home):
            self.assertEqual(valheim.steam_server(), server)
        # The worker has no import path and no view of the library list.
        code = "import runpy,sys; print(runpy.run_path(sys.argv[1])['steam_server']())"
        out = subprocess.run([sys.executable, "-I", "-B", "-c", code, valheim.__file__], text=True, capture_output=True,
                             env={"HOME": "/nonexistent", "HARBOR_VALHEIM_SERVER": str(server)}, check=True).stdout
        self.assertEqual(out.strip(), str(server))


class ValheimDisk(Folder):
    def test_full_disk_does_not_end_the_game(self):
        runtime = valheim.Runtime(self.root)
        run, room = "a" * 24, dict(id="room", profile="p")
        runtime.state.write_text(json.dumps(dict(id="room", run=run, status="starting", message="", code="",
                                                 expires=0, updated=0, port=2456)))
        (runtime.base / (run + ".json")).write_text(json.dumps(room))
        server = ("import signal,sys,time\nsignal.signal(signal.SIGINT,lambda *_:sys.exit(0))\n"
                  "print('Game server connected',flush=True)\ntime.sleep(60)")
        real, full, backups = valheim._write, [], []

        def write(path, data):
            if data.get("status") == "running":
                full.append(1)
                (runtime.base / (run + ".stop")).touch()
                raise OSError(errno.ENOSPC, "full")
            real(path, data)
        old = {s: signal.getsignal(s) for s in (signal.SIGTERM, signal.SIGINT)}
        self.addCleanup(lambda: [signal.signal(s, h) for s, h in old.items()])
        with mock.patch.object(valheim, "_write", write), \
                mock.patch.object(valheim, "_validate", side_effect=lambda r: r), \
                mock.patch.object(runtime, "_find", return_value=(self.root, None)), \
                mock.patch.object(valheim, "_command", return_value=([sys.executable, "-c", server], dict(os.environ))), \
                mock.patch.object(valheim, "_backup", side_effect=lambda *a, proven: backups.append(proven)):
            valheim._worker(runtime, run)
        self.assertTrue(full)
        self.assertEqual(backups, [False, True])  # The final backup still ran.
        self.assertEqual(json.loads(runtime.state.read_text())["status"], "stopped")


class PrismFolder(Folder):
    def test_uses_the_folder_prism_uses(self):
        self.assertEqual(prism.game_folder(self.root).name, "minecraft")
        (self.root / "minecraft").mkdir()
        self.assertEqual(prism.game_folder(self.root).name, "minecraft")
        (self.root / ".minecraft").mkdir()
        self.assertEqual(prism.game_folder(self.root).name, ".minecraft")

    def test_copy_keeps_mods_from_hidden_folder(self):
        self.root = self.root / "instances"
        pack = self.root / "Pack"
        (pack / ".minecraft/mods").mkdir(parents=True)
        (pack / ".minecraft/mods/demo.jar").write_bytes(b"mod")
        (pack / "instance.cfg").write_text("[General]\nInstanceType=OneSix\nname=Pack\n")
        (pack / "mmc-pack.json").write_text(json.dumps(dict(formatVersion=1, components=[
            dict(uid="net.minecraft", version="1.21.4"), dict(uid="net.fabricmc.fabric-loader", version="0.16.9")])))
        with mock.patch.object(prism, "INSTANCES", self.root), mock.patch.object(prism, "_busy", return_value=""):
            item = prism._instance("Pack")
            self.assertEqual([m["file"] for m in item["mods"]], ["demo.jar"])
            prism.handle(dict(confirm=True, instance="Pack", action="duplicate", name="Second", revision=item["revision"]))
            self.assertEqual([m["file"] for m in prism._instance("Second")["mods"]], ["demo.jar"])


class Worlds(Folder):
    def test_old_worlds_stay_listed(self):
        h = harbor.Harbor(self.root)
        with h._db() as db:
            columns = {r["name"]: r for r in db.execute("PRAGMA table_info(requests)")}
            def add(key, backup):
                row = {n: "" if "CHAR" in c["type"].upper() or "TEXT" in c["type"].upper() else 0
                       for n, c in columns.items() if c["notnull"] and c["dflt_value"] is None}
                row.update(id=key, actor=harbor.OWNER, game="minecraft", status="stopped", backup=backup)
                db.execute(f"INSERT INTO requests({','.join(row)}) VALUES({','.join('?' * len(row))})", tuple(row.values()))
            add("oldworld", 1)
            for i in range(130):
                add(f"request{i}", 0)
        rows = [r["id"] for r in h.list_requests(harbor.OWNER, True)]
        self.assertIn("oldworld", rows)
        self.assertEqual(len(rows), 101)


class CommunityRooms(unittest.TestCase):
    def test_unreadable_whitelist_only_keeps_identity(self):
        val, games = mock.Mock(), mock.Mock()
        val.handle.return_value = dict(rooms=[dict(status="running", name="Lake", id="a", code="123456")])
        games.handle.return_value = dict(rooms=[])
        parent = SimpleNamespace(harbor=SimpleNamespace(bind="192.168.1.2"),valheim=val,dedicated=games,
                                 terraria=SimpleNamespace(rooms=lambda _: []))
        c = app.Community(parent,Path("/nonexistent"))
        room = dict(Game="Minecraft", Session="test", Address="192.168.1.2:25565", SyncCode="pin",
                    Restricted=True, Players=["test"])
        with mock.patch.object(app,"minecraft_rooms",side_effect=[[room],ValueError(),ValueError(),[]]), \
                mock.patch.object(app.time,"monotonic",return_value=1) as clock:
            original, first = c.rooms()
            stale, second = c.rooms()
            self.assertEqual(first,second)
            self.assertEqual(stale,dict(original,Address="",Players=[]))
            val.handle.return_value["rooms"][0]["code"]="999999"
            clock.return_value=310
            third, = c.rooms()
            self.assertNotEqual(first["Session"],third["Session"])
            self.assertEqual(c.rooms(),[third])

    def test_faults_and_private_room_metadata(self):
        val, games = mock.Mock(), mock.Mock()
        val.handle.return_value = dict(rooms=[dict(status="running", name="Mist", id="a", code="123456",
                                                   guestHint="Use Repair", clientPack="repair")])
        games.handle.return_value = dict(rooms=[None, dict(status="running", game="zomboid", id="b",
            address="192.168.1.2:16261", mods=[dict(workshop="123"),dict(workshop="123")],
            network="online", session="run", password="x"*20, admin="x"*30)])
        parent = SimpleNamespace(harbor=SimpleNamespace(bind="192.168.1.2"),valheim=val,dedicated=games,
                                 terraria=SimpleNamespace(rooms=mock.Mock(side_effect=OSError())))
        with mock.patch.object(app,"minecraft_rooms",side_effect=ValueError()):
            report = app.Community(parent,Path("/nonexistent")).report()
        a,b = report["Rooms"]
        self.assertEqual((a["Address"],a["Pack"],a["World"]),("Join code 123456","Repair","Mist"))
        self.assertEqual(b["Workshop"],"123")
        self.assertTrue(b["Protected"])
        self.assertEqual(b["Session"],"run")
        self.assertNotIn("x"*20,str(report))

    def test_network_pause_masks_cached_rooms_and_old_addresses_expire(self):
        address = "192.168.1.2"
        room = dict(status="running", game="palworld", id="s", address=address + ":8211")
        empty, games = mock.Mock(), mock.Mock()
        empty.handle.return_value = dict(rooms=[])
        games.handle.return_value = dict(rooms=[room])
        parent = SimpleNamespace(harbor=SimpleNamespace(bind=address), valheim=empty, dedicated=games,
                                 room_bind=address, terraria=SimpleNamespace(rooms=lambda _: []))
        community = app.Community(parent, Path("/nonexistent"))
        with mock.patch.object(app, "minecraft_rooms", return_value=[]), mock.patch.object(app.time, "monotonic", return_value=1) as clock:
            active = community.report()
            self.assertEqual(active["Rooms"][0]["Address"], room["address"])
            self.assertFalse(active["Rooms"][0]["Protected"])
            games.handle.side_effect = OSError("busy")
            parent.home_paused = True
            paused = community.report()
            self.assertEqual(paused["IP"], "")
            self.assertEqual(paused["Rooms"][0]["Session"], "s")
            self.assertEqual(paused["Rooms"][0]["Address"], "")
            self.assertTrue(paused["Rooms"][0]["Restricted"])
            parent.home_paused = False
            cached = community.report()
            self.assertTrue(cached["Rooms"][0].pop("Stale"))
            self.assertEqual(cached, active)
            parent.harbor.bind = parent.room_bind = "192.168.2.9"
            self.assertEqual(community.rooms(), [])
            parent.harbor.bind = parent.room_bind = address
            clock.return_value = 302
            self.assertEqual(community.rooms(), [])

    def test_unreadable_state_keeps_the_last_worlds(self):
        room = dict(status="running", game="palworld", id="s", address="192.168.1.2:8211")
        empty, games = mock.Mock(), mock.Mock()
        empty.handle.return_value = dict(rooms=[])
        games.handle.side_effect = [dict(rooms=[room]), OSError("busy"), dict(rooms=[])]
        parent = SimpleNamespace(harbor=SimpleNamespace(bind="192.168.1.2"), valheim=empty, dedicated=games,
                                 terraria=SimpleNamespace(rooms=lambda _: []))
        community = app.Community(parent, Path("/nonexistent"))
        with mock.patch.object(app, "minecraft_rooms", return_value=[]):
            self.assertEqual([len(community.rooms()) for _ in range(3)], [1, 1, 0])


class Terminal(Folder):
    def test_closing_the_terminal_saves_terraria(self):
        """Run the real dashboard loop with a stand-in server, then hang up."""
        saved = self.root / "saved"
        code = f"""
import contextlib, subprocess, sys, threading
from pathlib import Path
from types import SimpleNamespace
from unittest import mock
import host, terraria
game = terraria.Terraria(Path({str(self.root)!r}))
game.proc = subprocess.Popen([sys.executable, '-c',
    'import sys\\nfor line in sys.stdin:\\n if line.strip()=="exit": open({json.dumps(str(saved))},"w").close(); break'],
    stdin=subprocess.PIPE, start_new_session=True)
game.state = 'running'
class Server:
    authority, server_port = 'x', 1
    def __enter__(self): return self
    def __exit__(self, *_): pass
    serve_forever = shutdown = lambda self: None
bind = SimpleNamespace(bind='192.168.1.2', nights=SimpleNamespace())
fake = SimpleNamespace(harbor=bind, access=SimpleNamespace(), accounts=SimpleNamespace(links=SimpleNamespace()))
net = dict(address='192.168.1.2', subnet='192.168.1.0/24')
with mock.patch.multiple(host, GameHarbor=lambda _: fake, endpoint=lambda *a: Server(), guest_endpoint=lambda *a: Server(),
        open_owner=lambda _: print('ready', flush=True), DiscordLogin=SimpleNamespace(load=lambda: None)), \\
     mock.patch.object(host.home_network, 'restore', return_value=net), mock.patch.object(host.remote_games, 'configure'):
    host.run(dict(network=net, name='PC'))
"""
        env = dict(os.environ, PYTHONPATH=str(PORTABLE / "runtime"))
        proc = subprocess.Popen([sys.executable, "-B", "-c", code], stdout=subprocess.PIPE, stdin=subprocess.DEVNULL, text=True, env=env)
        self.addCleanup(proc.stdout.close)
        for line in proc.stdout:
            if line.strip() == "ready":
                break
        proc.send_signal(signal.SIGHUP)
        self.assertEqual(proc.wait(timeout=20), 0)
        self.assertTrue(saved.exists(), "Terraria was left running without a save")


if __name__ == "__main__":
    unittest.main()
