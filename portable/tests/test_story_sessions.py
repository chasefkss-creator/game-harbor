"""Session summaries on simulated servers. No actual game, account or network required."""
from contextlib import contextmanager, nullcontext
import fcntl
import json
import os
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import Mock, patch

import harbor
from access import OWNER
import story_sessions as stories


def info(message):
    return f"[23:45:56] [Server thread/INFO]: {message}\n".encode()


READY = info('Done (1.000s)! For help, type "help"')
NORMAL = (READY + info("Alex joined the game") + info("Sam_2 joined the game")
          + info("Alex has made the advancement [Stone Age]") + info("Sam_2 left the game")
          + info("System chat: Alex has reached the goal [Sky’s the Limit]")
          + info("Alex left the game") + info("alex joined the game")
          + info("Alex has completed the challenge [How Did We Get Here?]")
          + info("Alex has made the advancement [Stone Age]"))


class StorySessions(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        # Simulated server runs must never download Java, even on a bare PC.
        self.enterContext(patch.object(harbor, "JAVA", Path(harbor.sys.executable)))
        self.h = harbor.Harbor(self.root)
        self.h.bind = "10.1.2.3"
        self.enterContext(patch.object(self.h, "_launch"))
        self.enterContext(patch.object(harbor, "_requirements", return_value=""))
        self.enterContext(patch.object(harbor, "_check_port"))
        self.enterContext(patch.object(harbor.time, "sleep"))

    def row(self, ident):
        with self.h._db() as db:
            return self.h._get(db, ident)

    def story(self, ident):
        with self.h._db() as db:
            return db.execute("SELECT * FROM story_sessions WHERE id=?", (ident,)).fetchone()

    def detail(self, ident):
        with self.h._db() as db:
            return stories.detail(db, ident)

    def run_server(self, lines=NORMAL, actor=OWNER, stopped=True, *, polls=1, key=None):
        key = key or self.h.create(actor, dict(game="minecraft"), direct=True)["id"]
        directory = self.root / key
        (directory / "world").mkdir(parents=True)
        (directory / "world/level.dat").write_bytes(b"saved")
        proc = Mock()
        proc.poll.return_value = None
        proc.wait.return_value = 0 if stopped else 1

        def run_java(*args, **kwargs):
            kwargs["stdout"].write(lines)
            kwargs["stdout"].flush()
            return proc

        quitting = Mock(side_effect=[False] * (polls + 1) + [True])
        with patch.object(harbor.subprocess, "Popen", side_effect=run_java), \
                patch.object(self.h, "_prepare", return_value=directory):
            self.h._worker(key, quitting)
        return key

    def test_worker_records_only_after_ready_and_finishes_after_backup_unlock(self):
        original = stories._Summary.read

        def check_after_save(summary, fd):
            with (self.root / "active.lock").open("a") as lock:
                fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                with self.h._db() as db:
                    saved = db.execute("SELECT id FROM requests WHERE status='stopped' AND backup=1").fetchone()
                    self.assertEqual((self.root/saved[0]/"backup/level.dat").read_bytes(), b"saved")
            original(summary, fd)

        with patch.object(stories._Summary, "read", check_after_save), patch.object(stories, "time") as clock:
            clock.time.side_effect = [5000, 4900]  # A wall clock adjustment must not affect duration.
            clock.monotonic.side_effect = [12.8, 138.1]
            key = self.run_server()
        row = self.story(key)
        self.assertEqual((row["started"], row["ended"], row["seconds"]), (5000, 4900, 125))
        self.assertEqual((row["players"], row["peak"], row["milestones"], row["partial"]), (2,2,3,0))
        self.assertEqual(self.detail(key), dict(players=["Alex","Sam_2"],partial=False,milestones=[
            dict(player="Alex",title="Stone Age"), dict(player="Alex",title="Sky’s the Limit"),
            dict(player="Alex",title="How Did We Get Here?")]))
        with patch.object(stories._Summary, "read", side_effect=AssertionError("No replay")):
            self.h = harbor.Harbor(self.root)
            self.assertEqual(self.detail(key)["players"], ["Alex","Sam_2"])

    def test_worker_records_loader_failure_without_private_details(self):
        key = self.h.create(OWNER, dict(game="minecraft"), direct=True)["id"]
        error = ValueError("Could not install Forge 47.2.17. Private file personal.ini.")
        with patch.object(self.h, "_serve", side_effect=error), patch("builtins.print") as log:
            self.h._worker(key, lambda:False)
        row = self.row(key)
        self.assertEqual(row["status"], "failed")
        self.assertIn("installer.log", row["message"])
        self.assertNotIn("personal.ini", row["message"])
        self.assertIn(key, log.call_args.args[0])

    def test_unsuccessful_launch_guest_and_relay_never_read_logs(self):
        with patch.object(stories._Summary, "read", side_effect=AssertionError("Unexpected console access")):
            self.assertIsNone(self.story(self.run_server(b"Loading...\n")))
            self.assertIsNone(self.story(self.run_server(actor="Sam")))
            with stories.Session(self.root) as story:
                for game, route in (("minecraft", "configured"), ("valheim", "")):
                    story.ready(dict(id="fake", actor=OWNER, game=game, _friend_game=route))
                self.assertIsNone(story.ident)

    def test_known_vanilla_titles_accept_exact_punctuation_without_looser_filter(self):
        titles = ["Minecraft: Trial(s) Edition", "Caves & Cliffs", 'Not Quite "Nine" Lives']
        lines = READY + info("Alex joined the game")
        for title in titles + ["Not: allowed", "Caves & Cliffs!", "example.org", "server/secret"]:
            lines += info(f"Alex has made the advancement [{title}]")
        data = self.detail(self.run_server(lines))
        self.assertEqual([event["title"] for event in data["milestones"]],titles)
        self.assertFalse(data["partial"])

    def test_ready_retry_arms_open_door_only_after_commit(self):
        source = self.run_server()
        door = harbor.open_door.OpenDoor(self.h)
        door.grant(source,"trusted",True)
        door.start(source,"trusted")
        key = self.h._launch.call_args.args[0]
        original = self.h._db
        commits = []

        @contextmanager
        def busy():
            with original() as db:
                yield db
                if self.h._get(db,key)["status"] == "running":
                    self.assertGreater(db.execute("SELECT ready FROM door_sessions WHERE id=?", (key,)).fetchone()[0],0)
                    commits.append(len(commits))
                    if len(commits) in (1,3):
                        raise sqlite3.OperationalError("Ready or control commit was busy")

        with patch.object(self.h,"_db",busy), patch.object(harbor.open_door,"IdleWatch") as idle:
            idle.return_value.check.return_value = False
            self.run_server(key=key,polls=4)
        self.assertEqual(len(commits),4)
        idle.assert_called_once()
        self.assertEqual(idle.return_value.check.call_count,2)
        idle.return_value.reset.assert_called_once()
        self.assertEqual(self.row(key)["backup"],1)
        self.assertEqual(self.story(key)["players"],2)

    def test_story_writes_retry_independently_and_retain_the_original_clock(self):
        calls = []
        original = stories.Session._write

        def busy(session, timeout, result=None):
            with self.h._db() as db:
                row = self.h._get(db,session.ident)
                self.assertEqual(row["status"],"running" if timeout == 0 else "stopped")
            calls.append(timeout)
            if calls.count(timeout) < 3:
                raise sqlite3.OperationalError("locked")
            return original(session,timeout,result)

        with patch.object(stories.Session,"_write",busy), patch.object(stories,"time") as clock:
            clock.time.side_effect = [5000,5012]
            clock.monotonic.side_effect = [100,112]
            key = self.run_server(polls=5)
        self.assertEqual(calls, [0,0,0,0.25,0.25,0.25])
        row = self.story(key)
        self.assertEqual((row["started"],row["ended"],row["seconds"],row["players"]),(5000,5012,12,2))

    def test_lock_outlasting_active_retries_does_not_lose_final_summary_or_world(self):
        original = stories.Session._write

        def busy(session, timeout, result=None):
            if not timeout:
                raise sqlite3.OperationalError("locked")
            return original(session,timeout,result)

        with patch.object(stories.Session,"_write",busy):
            key = self.run_server(polls=stories.READY_TRIES+3)
        self.assertEqual(self.story(key)["players"],2)
        with patch.object(stories.Session,"_write",side_effect=sqlite3.OperationalError("locked")) as blocked:
            key = self.run_server(polls=stories.READY_TRIES+3)
        self.assertEqual(blocked.call_count,stories.READY_TRIES+stories.FINISH_TRIES)
        self.assertIsNone(self.story(key))
        self.assertEqual(self.row(key)["backup"],1)

    def test_no_chat_addresses_spoofed_events_or_pre_ready_attendance(self):
        lines = (info("Early joined the game") + READY
                 + info("Alex joined the game")
                 + info("<Alex> Sam joined the game")
                 + info("System chat: <Alex> Sam has completed the challenge [Stone Age]")
                 + info("Alex[/10.22.33.44:25576] logged in with entity id 1234")
                 + info("Sam has made the advancement [Wrong Player]")
                 + info("Alex has made the advancement [https://example.org]")
                 + info("Alex has made the advancement [example.org]")
                 + info("Alex has made the advancement [hazard/level.dat]")
                 + info("Alex has made the advancement [10.22.33.44]")
                 + info("Alex has made the advancement [Normal] then chat")
                 + info("Alex has made the advancement [Stone Age]").replace(b"Server thread", b"Netty")
                 + info("Alex has reached the goal [Bad label]").replace(b"Bad", b"\xff")
                 + info("Alex has completed the challenge [Diamonds!]")
                 + info("Alex left the game")
                 + info("Alex has made the advancement [After Leaving]"))
        key = self.run_server(lines)
        self.assertEqual(json.loads(self.story(key)["details"]),
                         dict(players=["Alex"], milestones=[dict(player="Alex",title="Diamonds!")]))
        self.assertTrue(self.detail(key)["partial"])

    def test_reader_uses_pinned_file_without_seeking_existing_console(self):
        log = self.root/"log"
        log.write_bytes(NORMAL)
        with log.open("rb") as stream:
            stream.read(16)
            cursor = os.lseek(stream.fileno(),0,1)
            log.rename(self.root/"old")
            log.write_bytes(READY + info("Wrong joined the game"))
            summary = stories._Summary()
            summary.read(stream.fileno())
            self.assertEqual(list(summary.players.values()), ["Alex","Sam_2"])
            self.assertEqual(os.lseek(stream.fileno(),0,1),cursor)
            self.assertEqual(stream.read(),NORMAL[16:])

    def test_caps_and_partial_fragments(self):
        cuts = (
            (dict(MAX_BYTES=len(READY)+10), NORMAL, 0,0),
            (dict(MAX_LINES=2), NORMAL,1,0),
            (dict(MAX_PLAYERS=1), NORMAL,1,3),
            (dict(MAX_AWARDS=1), NORMAL,2,1),
            ({}, READY + b"x"*65536 + info("Sam joined the game"),0,0),
            ({}, READY + info("Sam joined the game")[:-1],0,0),
            ({}, b"Unrecognized format Done (0.1s)\n" + info("Sam joined the game"),0,0))
        for limits, lines, players, milestones in cuts:
            cap = patch.multiple(stories, **limits) if limits else nullcontext()
            with self.subTest(limits=limits), cap:
                key = self.run_server(lines)
                row = self.story(key)
                self.assertEqual((row["players"],row["milestones"],row["partial"]), (players,milestones,1))

    def test_mod_startup_noise_does_not_consume_the_next_complete_event(self):
        noise = b"z"*196608
        lines = noise + b"\n" + READY + noise + info("Wrong joined the game") + info("Alex joined the game")
        key = self.run_server(lines)
        self.assertEqual(self.detail(key),dict(players=["Alex"],milestones=[],partial=True))

    def test_read_failure_keeps_world_saved(self):
        with patch.object(stories.os, "pread", side_effect=OSError("unavailable")):
            key = self.run_server()
        self.assertEqual(self.row(key)["backup"], 1)
        self.assertGreater(self.story(key)["ended"],0)
        self.assertEqual(self.detail(key), dict(players=[],milestones=[],partial=True))

    def test_database_failure_and_abrupt_stop_never_invent_play_time(self):
        connect = sqlite3.connect
        def blocked(path, **kwargs):
            if kwargs.get("uri") and kwargs["timeout"] > 0:
                raise sqlite3.OperationalError("busy")
            return connect(path, **kwargs)
        with patch.object(stories.sqlite3, "connect", side_effect=blocked):
            key = self.run_server()
        self.assertEqual(self.row(key)["backup"], 1)
        crashed = self.run_server(stopped=False)
        for ident in (key, crashed):
            data = self.story(ident)
            self.assertEqual((data["ended"],data["seconds"],data["partial"]),(0,0,1))
        with self.h._db() as db:
            db.execute("DROP TABLE story_sessions")
        lost = self.run_server()
        self.assertEqual(self.row(lost)["backup"],1)

    def test_corrupt_records_are_not_returned(self):
        key = self.run_server()
        for record in ("invalid", "!"*100000,
                       json.dumps(dict(players=["invalid/name"],milestones=[])),
                       json.dumps(dict(players=["Alex"],milestones=[dict(player="Sam",title="Stone Age")])),
                       json.dumps(dict(players=["Alex"],milestones=[dict(player="Alex",title="example.org")]))):
            with self.h._db() as db:
                db.execute("UPDATE story_sessions SET details=? WHERE id=?", (record,key))
            self.assertEqual(self.detail(key),dict(players=[],milestones=[],partial=True))
