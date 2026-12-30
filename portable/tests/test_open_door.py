"""Open Door regression tests. All servers, consoles, clocks and saves are local fixtures."""
from concurrent.futures import ThreadPoolExecutor
import hashlib
import io
import json
import sqlite3
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import Mock, patch

from access import OWNER
import game_night
import harbor
import open_door

FRIEND = "1" * 16
SECOND = "2" * 16
ZERO = "There are 0 of a max of 6 players online: "
ONE = "There are 1 of a max of 6 players online: Taylor"


class Door(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        # Simulated server runs must never download Java, even on a bare PC.
        self.enterContext(patch.object(harbor, "JAVA", Path(harbor.sys.executable)))
        self.h = harbor.Harbor(self.root)
        self.h.bind = "10.12.13.14"
        self.door = open_door.OpenDoor(self.h)
        self.launch = self.enterContext(patch.object(self.h, "_launch"))
        self.enterContext(patch.object(harbor, "_check_port"))
        self.enterContext(patch.object(harbor, "_requirements", return_value=""))
        self.enterContext(patch.object(harbor.profile_session, "ready"))
        self.world = self.saved()
        self.door.grant(self.world, FRIEND, True)

    def saved(self, actor=OWNER, release="", **extra):
        row = self.h.create(actor, dict(game="minecraft", difficulty="hard", seed="123", **extra),
                            release=release)
        self.save(row["id"])
        return row["id"]

    def save(self, ident):
        backup = self.root / ident / "backup"
        backup.mkdir(parents=True)
        (backup / "level.dat").write_bytes(ident.encode())
        self.h._record(ident, "stopped", "Saved", True)

    def start(self):
        self.door.start(self.world, FRIEND)
        return self.launch.call_args.args[0]

    def row(self, ident):
        with self.h._db() as db:
            return self.h._get(db, ident)

    def test_only_granted_id_sees_or_starts_that_world_after_restart(self):
        other = self.saved()
        second_host = open_door.OpenDoor(harbor.Harbor(self.root))
        self.assertEqual(second_host.view(SECOND, False), [])
        [view] = second_host.view(FRIEND, False)
        self.assertEqual(view["id"], self.world)
        self.assertTrue(view["canStart"])
        self.assertNotIn("players", view)
        self.assertNotIn(FRIEND, json.dumps(view))
        self.assertEqual(second_host.view(None, True)[0]["players"], [FRIEND])
        for key, member in ((other, FRIEND), (self.world, SECOND), (self.world, None), (self.world, OWNER)):
            with self.subTest(key=key, member=member), self.assertRaises(PermissionError):
                second_host.start(key, member)
        self.launch.assert_not_called()
        self.door.grant(self.world, SECOND, True)
        second_host.forget(FRIEND)
        self.assertEqual(self.door.view(FRIEND, False), [])
        self.assertEqual(self.door.view(None, True)[0]["players"], [SECOND])
        self.door.grant(self.world, SECOND, False)
        self.assertEqual(second_host.view(SECOND, False), [])

    def test_never_delegates_guest_or_relay_games_or_invalid_inputs(self):
        guest = self.saved(actor="Taylor")
        relay = self.saved()
        with self.h._db() as db:
            db.execute("UPDATE requests SET _friend_game='relay' WHERE id=?", (relay,))
        self.assertEqual([r["id"] for r in self.door.view(None, True)], [self.world])
        for key, allowed in ((relay, True), (guest, True), ("bad", True), ([], True), (self.world, 1)):
            with self.subTest(key=key), self.assertRaises(ValueError):
                self.door.grant(key, SECOND, allowed)
        self.assertEqual(self.door.view(SECOND, False), [])

    def test_save_or_setting_changes_block_until_owner_review(self):
        with self.h._db() as db:
            db.execute("UPDATE requests SET _base_version='26.3' WHERE id=?", (self.world,))
        with self.assertRaises(ValueError):
            self.start()
        with self.h._db() as db:
            db.execute("UPDATE requests SET _base_version=? WHERE id=?", (harbor.VERSION, self.world))
        level = self.root / self.world / "backup/level.dat"
        level.write_bytes(b"replacement")
        with self.assertRaises(ValueError):
            self.start()
        self.assertEqual(self.door.view(FRIEND, False)[0]["status"], "unavailable")
        self.door.grant(self.world, FRIEND, False)
        level.rename(self.root / "moved")
        level.symlink_to(self.root / "moved")
        with self.assertRaises(ValueError):
            self.door.grant(self.world, FRIEND, True)
        self.launch.assert_not_called()

    def test_revoke_after_preflight_prevents_approval(self):
        create = self.h.create

        def revoke(*args, **kwargs):
            self.door.forget(FRIEND)
            return create(*args, **kwargs)
        with patch.object(self.h, "create", revoke), self.assertRaises(PermissionError):
            self.start()
        self.launch.assert_not_called()
        self.assertEqual(len(self.h.list_requests(OWNER)), 1)

    def test_racing_clicks_commit_one_start_without_interruption(self):
        def try_start(_):
            try:
                return self.start()
            except ValueError:
                return None
        with ThreadPoolExecutor(max_workers=3) as pool:
            results = list(pool.map(try_start, range(3)))
        self.assertEqual(len([r for r in results if r]), 1)
        self.launch.assert_called_once()
        with self.h._db() as db:
            self.assertEqual(db.execute("SELECT count(*) FROM door_sessions").fetchone()[0], 1)
            self.assertEqual(db.execute("SELECT count(*) FROM requests WHERE status='pending'").fetchone()[0], 0)

    def test_regular_world_is_never_replaced(self):
        key = self.h.create(OWNER, dict(game="minecraft"), direct=True)["id"]
        self.assertFalse(self.door.view(FRIEND, False)[0]["canStart"])
        with self.assertRaises(ValueError):
            self.start()
        self.assertEqual(self.row(key)["status"], "starting")
        self.launch.assert_called_once()
        open_door.verify(self.h, self.row(key))

    def test_upcoming_game_night_takes_priority(self):
        with self.h._db() as db:
            db.execute("""INSERT INTO game_night
                (slot,id,starts,world,label,version,status,message,updated,grace_until)
                VALUES(1,'night',?,'new','Night','1.21.4','scheduled','Plan',0,0)""",
                       (int(time.time()) + game_night.LEAD + 60,))
        with self.assertRaisesRegex(ValueError, "Game Night"):
            self.start()
        self.launch.assert_not_called()

    def test_follow_latest_clean_copy_retain_difficulty_and_version(self):
        self.world = self.saved(release="26.3", hours=2, players=8)
        self.door.grant(self.world, FRIEND, True)
        self.door.grant(self.world, SECOND, True)
        first = self.start()
        row = self.row(first)
        self.assertEqual((row["world"], row["actor"], row["mod_revision"], row["_friend_game"], row["hours"]),
                         ("copy:" + self.world, OWNER, "26.3", "", 2))
        self.assertEqual((harbor._settings(row)["difficulty"], harbor._settings(row)["players"],
                          harbor._settings(row)["seed"]), ("hard", 8, ""))
        open_door.verify(self.h, row)
        self.assertEqual(self.door.view(SECOND, False)[0]["status"], "starting")
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='running' WHERE id=?", (first,))
        self.assertEqual(self.door.view(SECOND, False)[0]["address"], "10.12.13.14:25576")
        self.save(first)
        self.assertNotIn(first, [r["id"] for r in self.door.view(None, True)])
        with self.assertRaises(ValueError):
            self.door.grant(first, SECOND, True)
        self.door.start(self.world, SECOND)
        self.assertEqual(self.row(self.launch.call_args.args[0])["world"], "copy:" + first)
        self.assertEqual((self.root / self.world / "backup/level.dat").read_bytes(), self.world.encode())

    def test_remove_all_then_regrant_continues_latest_after_two_sessions(self):
        first = self.start()
        self.save(first)
        second = self.start()
        self.save(second)
        self.door.grant(self.world, FRIEND, False)
        self.assertEqual(self.door.view(FRIEND, False), [])
        self.door = open_door.OpenDoor(self.h)
        self.door.grant(self.world, FRIEND, True)
        self.door.forget(FRIEND)
        self.door.grant(self.world, SECOND, True)
        self.door.start(self.world, SECOND)
        self.assertEqual(self.row(self.launch.call_args.args[0])["world"], "copy:" + second)
        self.assertTrue((self.root / first / "backup/level.dat").exists())

    def test_failed_dispatch_keeps_latest_successful_save(self):
        first = self.start()
        self.save(first)
        self.launch.side_effect = OSError()
        with self.assertRaises(ValueError):
            self.start()
        self.launch.side_effect = None
        self.assertEqual(self.row(self.start())["world"], "copy:" + first)

    def test_cancel_and_supervisor_interruption_before_java_are_retryable(self):
        key = self.start()
        self.h.stop(key, OWNER)
        self.h._worker(key, lambda: False)
        self.assertEqual(self.row(key)["status"], "stopped")
        key = self.start()
        with self.h._db() as db:
            db.execute("UPDATE requests SET _started=1 WHERE id=?", (key,))
        self.h._maintain()
        self.assertEqual(self.row(key)["status"], "failed")
        self.assertEqual(self.row(self.start())["world"], "copy:" + self.world)

    def test_failed_exec_and_permission_change_before_java_keep_save(self):
        for fail_exec in (True, False):
            key = self.start()
            directory = self.root / key
            directory.mkdir()
            if not fail_exec:
                self.door.forget(FRIEND)
            with patch.object(self.h, "_prepare", return_value=directory), \
                    patch.object(harbor.subprocess, "Popen", side_effect=FileNotFoundError()) as launch:
                self.h._worker(key, lambda: False)
                self.assertEqual(launch.called, fail_exec)
            self.assertEqual(self.row(key)["status"], "failed")
            self.door.grant(self.world, FRIEND, True)
            self.assertTrue(self.door.view(FRIEND, False)[0]["canStart"])
        self.assertEqual(self.row(self.start())["world"], "copy:" + self.world)

    def test_post_java_failure_requires_owner_to_resume_a_separate_copy(self):
        key = self.start()
        open_door.verify(self.h, self.row(key), launching=True)
        self.h._record(key, "failed", "Service interrupted", False)
        self.assertEqual(self.door.view(FRIEND, False)[0]["status"], "unavailable")
        self.assertIn("Resume world", self.door.view(None, True)[0]["message"])
        self.door.forget(FRIEND)
        with self.assertRaises(ValueError):
            self.door.grant(self.world, SECOND, True)
        self.launch.assert_called_once()
        copy = self.h.resume(self.world, OWNER, owner=True)["id"]
        self.save(copy)
        self.door.grant(copy, SECOND, True)
        self.door.start(copy, SECOND)
        self.assertEqual(self.row(self.launch.call_args.args[0])["world"], "copy:" + copy)
        self.assertEqual(self.row(key)["status"], "failed")

    def test_incomplete_backup_after_play_never_automatically_retries(self):
        key = self.start()
        open_door.verify(self.h, self.row(key), launching=True)
        self.h._record(key, "stopped", "Backup failed", False)
        with self.assertRaises(ValueError):
            self.start()
        self.assertEqual(self.door.view(FRIEND, False)[0]["status"], "unavailable")

    def test_grant_changes_during_play_keep_latest_shared_progress(self):
        key = self.start()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
        self.door.forget(FRIEND)
        self.assertEqual(self.door.view(FRIEND, False), [])
        self.door.grant(self.world, SECOND, True)
        self.save(key)
        self.door.start(self.world, SECOND)
        self.assertEqual(self.row(self.launch.call_args.args[0])["world"], "copy:" + key)

    def test_new_settings_cannot_be_smuggled_into_an_approved_world(self):
        with self.assertRaises(ValueError):
            self.h.create(OWNER, dict(game="minecraft", world="copy:"+self.world, difficulty="easy"),
                          direct=True, door=(self.world, FRIEND))
        self.launch.assert_not_called()

    def test_exact_pack_is_required(self):
        raw = json.dumps(dict(title="Den", version="26.3", loader="Fabric 0.20.1", files={"1"*128: 100},
                              launcher="2"*128, pack="3"*128, project="Pack1234", release="Cake6789")).encode()
        revision = hashlib.sha256(raw).hexdigest()
        folder = self.root / "profiles" / revision
        folder.mkdir(parents=True)
        profile = folder / "profile.json"
        profile.write_bytes(raw)
        self.world = self.saved(modpack="catalog", mod_revision=revision)
        self.door.grant(self.world, FRIEND, True)
        profile.write_text("{}")
        view = next(w for w in self.door.view(FRIEND, False) if w["id"] == self.world)
        self.assertEqual(view["status"], "unavailable")
        with self.assertRaises(ValueError):
            self.start()
        self.launch.assert_not_called()
        profile.write_bytes(raw)
        row = self.row(self.start())
        self.assertEqual((row["modpack"],row["mod_revision"]), ("catalog", revision))
        self.assertEqual(json.loads(row["_profile"])["loader"], "Fabric 0.20.1")

    def test_post_approval_change_and_failed_save_do_not_roll_back(self):
        key = self.start()
        (self.root / self.world / "backup/level.dat").unlink()
        with self.assertRaises(ValueError):
            open_door.verify(self.h, self.row(key))
        self.h._record(key, "stopped", "Save failed", False)
        self.assertEqual(self.door.view(FRIEND, False)[0]["status"], "unavailable")
        with self.assertRaises(ValueError):
            self.start()
        self.launch.assert_called_once()

    def watch(self):
        key = self.start()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
            self.assertTrue(game_night.protected(db, key))
            db.execute("UPDATE door_sessions SET ready=1 WHERE id=?", (key,))
        clock = self.enterContext(patch.object(open_door.time, "monotonic", return_value=0))
        self.proc = Mock()
        self.proc.poll.return_value = None
        self.reply = Mock(return_value=ZERO)
        self.stream = io.BytesIO()
        self.watchdog = open_door.IdleWatch()

        def check(at):
            clock.return_value = at
            return self.watchdog.check(self.h, key, self.proc, self.stream, self.reply)
        self.check = check
        return key

    def watch_until_final(self):
        key = self.watch()
        self.assertFalse(self.check(open_door.GRACE - 1))
        self.reply.assert_not_called()
        for instant in range(open_door.GRACE, open_door.GRACE + open_door.EMPTY, open_door.INTERVAL):
            self.assertFalse(self.check(instant))
        return key

    def test_quiet_world_requires_grace_then_two_fresh_final_answers(self):
        key = self.watch_until_final()
        self.reply.reset_mock()
        self.assertTrue(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertEqual(self.reply.call_count, 2)
        self.assertEqual(self.row(key)["status"], "stopping")

    def test_legacy_empty_world_still_needs_two_final_answers(self):
        key = self.watch_until_final()
        self.reply.side_effect = ["There are 0/6 players online:"] * 2
        self.assertTrue(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertEqual(self.row(key)["status"], "stopping")

    def test_game_night_handoff_requires_an_unambiguous_empty_world(self):
        key = self.watch()
        now = int(time.time())
        with self.h._db() as db:
            db.execute("""INSERT INTO game_night
                (slot,id,starts,world,label,version,status,message,updated,grace_until,previous)
                VALUES(1,'night',?,'new','Night','1.12.2','checking','Plan',?,0,?)""",
                       (now + game_night.LEAD, now, key))
        zero, busy = "There are 0/6 players online:", "There are 2/6 players online:"
        for responses in ([busy], [zero + " Alex"], ["There are 0/0 players online:"], [zero, busy], [zero, zero]):
            with self.h._db() as db:
                game_night.transition(db, "checking", "Checking", key)
            self.reply.side_effect = responses
            stopped = game_night.empty_check(self.h, key, "night", self.proc, self.stream, self.reply,
                                              retry=len(responses) == 2)
            self.assertEqual(stopped, responses == [zero, zero])
            self.assertEqual(self.row(key)["status"], "stopping" if stopped else "running")

    def test_missed_poll_ambiguous_count_or_join_resets_idle(self):
        key = self.watch()
        for step, response in enumerate((None, "", ONE, "There are 0 of a max of 6 players online: Taylor",
                                         "There are 2/6 players online:", "There are 0/6 players online: Taylor")):
            at = open_door.GRACE + step * open_door.INTERVAL * 2
            self.reply.return_value = ZERO
            self.assertFalse(self.check(at))
            self.reply.return_value = response
            self.assertFalse(self.check(at + open_door.INTERVAL))
            self.assertIsNone(self.watchdog.empty_since)
        self.reply.return_value = ZERO
        self.assertFalse(self.check(at + 2 * open_door.INTERVAL))
        self.assertFalse(self.check(at + open_door.EMPTY * 2))
        self.stream = io.BytesIO(b"Alex joined the game\n")
        self.assertFalse(self.check(at + open_door.EMPTY * 2 + open_door.INTERVAL))
        self.assertIsNone(self.watchdog.empty_since)
        self.assertEqual(self.row(key)["status"], "running")

    def test_sqlite_error_during_final_confirmation_keeps_server_running(self):
        key = self.watch_until_final()
        with patch.object(self.h, "_db", side_effect=sqlite3.DatabaseError("busy")):
            self.assertFalse(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertIsNone(self.watchdog.empty_since)
        self.assertEqual(self.row(key)["status"], "running")

    def test_game_night_reservation_prevents_competing_idle_stop(self):
        key = self.watch_until_final()
        with self.h._db() as db:
            db.execute("""INSERT INTO game_night
                (slot,id,starts,world,label,version,status,message,updated,grace_until,previous)
                VALUES(1,'night',?,'new','Night','1.21.4','checking','Plan',0,0,?)""",
                       (int(time.time())+game_night.LEAD, key))
        self.assertFalse(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertEqual(self.row(key)["status"], "running")

    def test_positive_second_reply_or_late_join_prevents_stop(self):
        key = self.watch_until_final()
        self.reply.side_effect = [ZERO, ONE]
        self.assertFalse(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertEqual(self.row(key)["status"], "running")

    def test_trailing_output_prevents_stop(self):
        key = self.watch_until_final()
        def trailing(*args, **kwargs):
            args[0].write(b"Alex joined the game\n")
            args[0].seek(0)
            return ZERO
        self.reply.side_effect = trailing
        self.assertFalse(self.check(open_door.GRACE + open_door.EMPTY))
        self.assertEqual(self.row(key)["status"], "running")

    def test_shutdown_thread_failure_is_not_a_clean_save(self):
        key = self.start()
        directory = self.root / key / "fixture"
        (directory / "world").mkdir(parents=True)
        (directory / "world/level.dat").write_bytes(b"unverified")
        proc = Mock()
        proc.poll.return_value = None
        def run_java(*args, **kwargs):
            console = kwargs["stdout"]
            console.write(b"[21:45:00] [Server thread/INFO]: Done (0.10s)\n")
            console.flush()
            def exit_java(timeout):
                console.write(b'Exception in thread "Server Shutdown Thread" ')
                console.flush()
                return 0
            proc.wait.side_effect = exit_java
            return proc
        with patch.object(harbor.subprocess, "Popen", run_java), patch.object(self.h, "_prepare", return_value=directory), \
                patch.object(harbor.time, "sleep"):
            status, message, saved = self.h._serve(self.row(key), Mock(side_effect=[False, False, True, True]))
        self.assertEqual((status, saved), ("failed", False))
        self.assertIn("shutdown error", message)
        self.assertFalse((directory / "backup").exists())

    def test_worker_only_watches_delegated_sessions_and_saves(self):
        # A simulated Java console exercises the real worker loop and final save.
        ordinary = self.saved()
        while_open = self.start()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='starting' WHERE id=?", (ordinary,))
        for key, delegated in ((ordinary, False), (while_open, True)):
            directory = self.root / key / "fixture"
            (directory / "world").mkdir(parents=True)
            (directory / "world/level.dat").write_bytes(b"new save")
            proc = Mock()
            proc.poll.return_value = None
            proc.wait.return_value = 0
            def run_java(*args, **kwargs):
                kwargs["stdout"].write(b"[21:45:00] [Server thread/INFO]: Done (0.10s)\n")
                kwargs["stdout"].flush()
                return proc
            quitting = Mock(side_effect=[False, False, True, True])
            with patch.object(harbor.subprocess, "Popen", run_java), patch.object(self.h, "_prepare", return_value=directory), \
                    patch.object(open_door, "IdleWatch") as watch, patch.object(harbor.time, "sleep"):
                watch.return_value.check.return_value = True
                status, _, saved = self.h._serve(self.row(key), quitting)
                self.assertEqual(watch.called, delegated)
                self.assertEqual(watch.return_value.check.called, delegated)
                self.assertEqual((status, saved), ("stopped", True))
                proc.stdin.write.assert_called_with(b"save-all flush\nstop\n")
                self.assertEqual((directory / "backup/level.dat").read_bytes(), b"new save")
