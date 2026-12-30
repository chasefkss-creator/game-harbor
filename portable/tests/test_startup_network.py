"""The one-shot connection check used when the dashboard opens."""
import json
from pathlib import Path
import subprocess
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from access import OWNER
from app import Community, GameHarbor


class StartupNetwork(unittest.TestCase):
    def setUp(self):
        self.client = Community(SimpleNamespace(harbor=None), Path("/nonexistent/social"))
        self.enterContext(patch.object(Community, "available", return_value=True))
        self.helper = self.enterContext(patch("app.subprocess.run"))
        self.popen = self.enterContext(patch("app.subprocess.Popen"))

    def answer(self, value):
        self.helper.return_value = SimpleNamespace(stdout=json.dumps(value).encode())

    def start(self):
        return self.client.handle({"action": "startup"})

    def test_fixed_command_and_reply(self):
        self.answer({"Connection": "backup", "Public": True, "Token": "secret"})
        self.assertEqual(self.start(), {"Connection": "backup", "Public": True})
        call = self.helper.call_args
        self.assertEqual(call.args[0], [str(Community.BINARY), "--startup-network", "-data", "/nonexistent/social"])
        self.assertEqual(call.kwargs["env"], {})
        self.assertEqual(call.kwargs["stdin"], subprocess.DEVNULL)
        self.assertEqual(call.kwargs["timeout"], 15)
        self.popen.assert_not_called()
        self.assertIsNone(self.client.proc)

    def test_failures(self):
        for value in [[], {}, {"Connection": "ok"}, {"Connection": "odd", "Public": True},
                      {"Connection": [], "Public": True}, {"Connection": "ok", "Public": 1}]:
            self.answer(value)
            with self.subTest(value), self.assertRaisesRegex(ValueError, "Couldn"):
                self.start()
        self.answer({"error": "Unable to read the community login."})
        with self.assertRaisesRegex(ValueError, "Unable to read"):
            self.start()
        for error in [subprocess.TimeoutExpired("x", 15), subprocess.CalledProcessError(1, "x"), OSError()]:
            self.helper.side_effect = error
            with self.assertRaisesRegex(ValueError, "Couldn"):
                self.start()
        # Every failure gave its place back.
        self.helper.side_effect = None
        self.answer({"Connection": "ok", "Public": True})
        self.assertEqual(self.start()["Connection"], "ok")

    def test_limits(self):
        with Community._startups, Community._startups, self.assertRaisesRegex(ValueError, "already checking"):
            self.start()
        with self.assertRaisesRegex(ValueError, "Choose open"):
            self.client.handle({"action": "startup", "data": "/tmp"})
        with patch.object(Community, "available", return_value=False), \
                self.assertRaisesRegex(ValueError, "not installed"):
            self.start()
        self.helper.assert_not_called()

    def test_local_owner_only(self):
        self.answer({"Connection": "home", "Public": False})
        parent = GameHarbor.__new__(GameHarbor)
        parent.harbor, parent.community = SimpleNamespace(), self.client
        body = {"action": "startup"}
        for actor, scope in [("guest", "guest"), ("guest", "local"), (OWNER, "guest")]:
            with self.subTest(actor=actor, scope=scope), self.assertRaises(PermissionError):
                parent.api("/api/community", actor, body, scope, "")
        self.helper.assert_not_called()
        self.assertEqual(parent.api("/api/community", OWNER, body, "local", ""),
                         {"Connection": "home", "Public": False})


if __name__ == "__main__":
    unittest.main()
