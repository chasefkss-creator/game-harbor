"""Exercise the Linux installer's first request with Firefox's real Origin header."""
import os
from pathlib import Path
import queue
import shutil
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import patch

sys.path.insert(0, str(Path(__file__).resolve().parents[1] / "portable"))
import install


class SetupPage(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_inspect_from_private_setup_link(self):
        server = self.enterContext(install.create_server())
        replies = queue.Queue()

        class Setup(install.Setup):
            def reply(self, code, *args, **kwargs):
                if self.command == "POST":
                    replies.put((self.path, self.headers.get("Origin"), code))
                super().reply(code, *args, **kwargs)

        server.RequestHandlerClass = Setup
        info = dict(name="Game PC", networks=[], installed=False, checks=[])
        inspect = self.enterContext(patch.object(install, "inspect", return_value=info))
        threading.Thread(target=server.serve_forever, args=(0.05,), daemon=True).start()
        self.addCleanup(server.shutdown)
        origin = "http://" + server.authority
        with tempfile.TemporaryDirectory() as temp:
            subprocess.run(["firefox", "--headless", "--no-remote", "--profile", temp,
                            "--screenshot", str(Path(temp) / "setup.png"), origin + "/#" + server.token],
                           env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
        self.assertEqual(replies.get(timeout=2), ("/api/setup", origin, 200))
        inspect.assert_called_once_with()


if __name__ == "__main__":
    unittest.main()
