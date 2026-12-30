import io
from pathlib import Path
import tempfile
from types import SimpleNamespace
import unittest
from unittest import mock

import app
import harbor
import story_sessions
from story_sessions import Roster

READY = b"[20:00:00] [Server thread/INFO]: Done (3.1s)! For help, type \"help\"\n"


def line(text):
    return b"[20:01:00] [Server thread/INFO]: " + text + b"\n"


class LivePlayers(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.log = Path(temp.name)/"console.log"
        self.roster = Roster()

    def add(self, data):
        with self.log.open("ab") as out:
            out.write(data)
        return self.roster.read(self.log)

    def test_follows_joins_and_leaves(self):
        self.assertIsNone(self.roster.read(self.log))
        self.assertIsNone(self.add(b"[20:00:00] [Server thread/INFO]: Starting\n"))
        self.assertEqual(self.add(READY), [])
        self.assertEqual(self.add(line(b"Sam_1 joined the game")[:-9]), [])
        self.assertEqual(self.add(b"the game\n"), ["Sam_1"])
        self.assertEqual(self.add(b"[12Nov2026 20:04:01.123] [Server thread/INFO] "
                                  b"[net.minecraft.server.MinecraftServer/]: Alex joined the game\r\n"), ["Alex", "Sam_1"])
        self.assertEqual(self.add(line(b"SAM_1 left the game")), ["Alex"])
        self.assertEqual(self.add(line(b"System chat: New_1 (formerly known as Old_1) joined the game")), ["Alex", "New_1"])
        self.assertEqual(self.add(line(b"There are 0 of a max of 6 players online: ")), [])

    def test_full_list_reconciles_missed_events(self):
        self.add(READY + line(b"Sam joined the game"))
        def report(text):
            return self.add(line(b"System chat: There are " + text))
        self.assertEqual(report(b"1 of a max of 8 players online: Alex"), ["Alex"])
        for bad in (b"2 of a max of 8 players online: Alex", b"2 of a max of 8 players online: Sam, SAM",
                    b"0 of a max of 8 players online: Alex", b"1 of a max of 8 players online: [Blue] Alex"):
            self.assertIsNone(report(bad))
        self.assertEqual(report(b"2 of a max of 8 players online: Sam, Alex"), ["Alex", "Sam"])

    def test_forge_112_two_line_player_list(self):
        prefix = b"[09:08:46] [Server thread/INFO] [minecraft/DedicatedServer]: "
        count = prefix + b"There are 2/6 players online:\r\n"
        names = prefix + b"Sam_1, Alex\r\n"
        self.assertEqual(self.add(prefix + b"Done (1.2s)!\n"), [])
        self.assertIsNone(self.add(count))
        self.assertIsNone(self.add(b"[09:08:46] [Netty IO/INFO]: other\n" + names[:-3]))
        self.assertEqual(self.add(names[-3:]), ["Alex", "Sam_1"])
        self.assertEqual(self.add(prefix + b"<Sam_1> There are 0/6 players online:\n"), ["Alex", "Sam_1"])
        for invalid in (b"Sam_1", b"[Red] Alex, Sam_1", b"Sam_1, SAM_1"):
            self.assertIsNone(self.add(count + prefix + invalid + b"\n"))
        self.assertEqual(self.add(prefix + b"There are 0/6 players online:\n" + prefix + b"\n"), [])

    def test_player_command_and_guard_accept_forge_but_reject_ambiguous_replies(self):
        for logger in (b"minecraft/DedicatedServer", b"net.minecraft.server.dedicated.DedicatedServer"):
            prefix = b"[09:08:46] [Server thread/INFO] [" + logger + b"]: "
            zero = prefix + b"There are 0/6 players online:\r\n"
            busy = prefix + b"There are 2/6 players online:\r\n" + prefix + b"Sam, Alex\r\n"
            self.assertEqual(harbor.read_reply(io.BytesIO(busy), "players"), "There are 2/6 players online:")
            def guarded(data):
                return harbor.read_reply(io.BytesIO(data), "players", guard_join=True)
            self.assertEqual(guarded(zero), "There are 0/6 players online:")
            self.assertEqual(guarded(busy), "There are 2/6 players online:")
            for uncertain in (zero + busy, zero + zero, zero + prefix + b"Alex\n", zero + prefix + b"Alex joined the game\n",
                              zero + b"partial", prefix + b"There are 0/0 players online:\n"):
                self.assertEqual(guarded(uncertain), "")
            with mock.patch.object(harbor.time, "monotonic", side_effect=[0, 0, 3]), mock.patch.object(harbor.time, "sleep"):
                self.assertIsNone(guarded(prefix + b"<Alex> There are 0/6 players online:\n"))
        self.assertEqual(guarded(line(b"System chat: There are 0 of a max of 6 players online: ")),
                         "There are 0 of a max of 6 players online:")

    def test_account_events_ignore_team_decoration(self):
        self.add(READY)
        self.add(line(b"Sam[/127.0.0.1:4000] logged in with entity id 123 at (0, 60, 0)"))
        self.assertEqual(self.add(line(b"[Red] Sam joined the game")), ["Sam"])
        self.assertEqual(self.add(line(b"<Alex> Sam lost connection: bye")), ["Sam"])
        self.assertEqual(self.add(line(b"Sam lost connection: Disconnected")), [])
        self.assertEqual(self.add(line(b"[Red] Sam left the game")), [])

    def test_console_must_be_a_regular_file(self):
        import os
        os.mkfifo(self.log)
        self.assertIsNone(self.roster.read(self.log))

    def test_chat_cannot_imitate_a_join(self):
        self.add(READY)
        for text in (b"<Alex> Sam_1 joined the game", b"[Not Secure] <Alex> Sam_1 joined the game",
                     b"[Server] Sam_1 joined the game", b"* Alex Sam_1 joined the game",
                     b"<Alex> [20:01:00] [Server thread/INFO]: Sam_1 joined the game",
                     b"Sam_1 joined the game today"):
            with self.subTest(text):
                self.assertEqual(self.add(line(text)), [])
        # Nor can the end of an oversized line, however it is read.
        self.assertEqual(self.add(b"x" * 70000), [])
        self.assertEqual(self.add(line(b"Sam_1 joined the game")), [])
        self.assertEqual(self.add(line(b"Sam_1 joined the game")), ["Sam_1"])

    def test_new_or_shortened_console_starts_over(self):
        self.assertEqual(self.add(READY + line(b"Sam_1 joined the game")), ["Sam_1"])
        self.log.write_bytes(READY + line(b"LongerName joined the game"))
        self.assertEqual(self.roster.read(self.log), ["LongerName"])
        self.log.write_bytes(READY)
        self.assertEqual(self.roster.read(self.log), [])
        self.add(line(b"Sam_1 joined the game"))
        other = self.log.with_name("other.log")
        other.write_bytes(b"[20:00:00] [Server thread/INFO]: Starting\n" * 10)
        self.assertIsNone(self.roster.read(other))
        link = self.log.with_name("link.log")
        link.symlink_to(self.log)
        self.assertIsNone(self.roster.read(link))

    def test_unknown_until_a_long_console_is_read(self):
        self.log.write_bytes(READY + line(b"Sam_1 joined the game"))
        with mock.patch.object(story_sessions, "MAX_BYTES", 90):
            self.assertIsNone(self.roster.read(self.log))
            self.assertEqual(self.roster.read(self.log), ["Sam_1"])

    def test_names_are_not_cached_or_reported_while_paused(self):
        empty = mock.Mock()
        empty.handle.return_value = dict(rooms=[])
        parent = SimpleNamespace(harbor=SimpleNamespace(bind="192.168.1.2"), valheim=empty, dedicated=empty,
                                 terraria=SimpleNamespace(rooms=lambda _: []))
        community = app.Community(parent, Path("/nonexistent"))
        room = dict(Game="Minecraft", Session="s", Address="192.168.1.2:25565", Restricted=True,
                    Players=["Sam_1"], Online=["Sam_1"])
        with mock.patch.object(app, "minecraft_rooms", side_effect=[[room], ValueError(), [room]]):
            self.assertEqual(community.report()["Rooms"][0]["Online"], ["Sam_1"])
            self.assertNotIn("Sam_1", str(community.report()))
            parent.home_paused = True
            self.assertNotIn("Sam_1", str(community.report()))


if __name__ == "__main__":
    unittest.main()
