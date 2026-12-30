import tempfile
import time
import unittest
from pathlib import Path
from unittest.mock import patch

import harbor
import harbor_lan
import server_health as health
from test_accounts import AccountHarness


class Sampling(unittest.TestCase):
    def test_shutdown_error_without_newline_ignores_chat(self):
        with tempfile.TemporaryFile() as stream:
            marker = b'Exception in thread "Server Shutdown Thread"'
            stream.write(b"[12:01:01] [Server thread/INFO]: <Alex> " + marker + b"\n")
            stream.write(b"[12:01:02] [Server Shutdown Thread/INFO] [minecraft/MinecraftServer]: Stopping server\n")
            stream.flush()
            self.assertFalse(health.shutdown_exception(stream))
            stream.write(marker + b" ")
            stream.flush()
            self.assertTrue(health.shutdown_exception(stream))

    def test_counters_lag_and_console_privacy(self):
        with tempfile.TemporaryDirectory() as folder, tempfile.TemporaryFile() as stream:
            unit = Path(folder)
            with patch.object(health, "_service", return_value=unit):
                monitor = health.Monitor("id", unit, 1)
            (unit / "memory.current").write_text("1073741824")
            (unit / "cpu.stat").write_text("usage_usec 1000000\n")
            stream.write(b"[12:01:01] [Server thread/INFO]: <Alex> Can't keep up! java.lang.OutOfMemoryError\n")
            stream.flush()
            first = monitor.sample(stream, 1)
            self.assertIsNone(first[3])
            self.assertFalse(first[-1])
            self.assertEqual(health.crash_hint(stream), "")
            self.assertIsNone(monitor.sample(stream, 4))
            (unit / "memory.stat").write_text("inactive_file 536870912\n")
            (unit / "cpu.stat").write_text("usage_usec 7500000\n")
            stream.write(b"[12:01:12] [Server thread/WARN]: Can't keep up!\njava.lang.OutOfMemoryError: private data\n")
            stream.seek(0)
            second = monitor.sample(stream, 6)
            self.assertEqual(second[2:5], (5, 130, 2**29))
            self.assertTrue(second[-1])
            self.assertFalse(monitor.sample(stream, 66)[-1])
            self.assertIn("RAM", health.crash_hint(stream))
            self.assertNotIn("private", health.crash_hint(stream))
            self.assertEqual(stream.tell(), 0)


class Dashboard(AccountHarness):
    def test_only_current_local_owner_sees_metrics(self):
        row = self.h.create("Guest", dict(game="minecraft"), direct=True)
        ident = row["id"]
        with self.h._db() as db:
            health.publish(db, (ident, int(time.time()), 6, 175, 4<<30, 0, True))
        def card(**kwargs):
            return harbor_lan.overview(self.app, "Guest", **kwargs)["servers"][0]
        self.assertNotIn("health", card())
        self.assertNotIn("health", card(owner=False, lan_only=False, identity="guest"))
        report = card(lan_only=False)["health"]
        self.assertEqual(len(report["warnings"]), 3)
        self.assertEqual(report["cpu"], 175)
        self.assertEqual(report["budget"], row["ram_gb"])
        self.assertIsNone(health.current(self.h, "another", 4))
        with self.h._db() as db:
            db.execute("UPDATE server_health SET sampled=0")
        self.assertIsNone(card(lan_only=False)["health"])

class LegacyStop(unittest.TestCase):
    def test_paired_stop_disconnects_before_final_flush(self):
        from unittest.mock import Mock, call
        for disconnect in ([], ["Alex", "bad\nstop", "@a"]):
            proc = Mock()
            proc.poll.return_value = None
            proc.wait.return_value = 0
            with patch("harbor.time.sleep") as delay:
                self.assertTrue(harbor._finish(proc, disconnect=disconnect))
            commands = [call(b"save-all flush\nstop\n")]
            if disconnect:
                commands.insert(0, call(b"kick Alex Server is saving and closing.\n"))
                delay.assert_called_once_with(2)
            else:
                delay.assert_not_called()
            self.assertEqual(proc.stdin.write.call_args_list, commands)
            proc.stdin.close.assert_called_once()
