"""The desktop URL is untrusted. Only a local, explicit review may use it."""
from contextlib import closing
import fcntl
from http.client import HTTPConnection
from io import BytesIO
import ipaddress
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile
import threading
import unittest
from unittest.mock import MagicMock, patch

PROJECT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(PROJECT))
import install
import host

SITE = "gameharbor://boof.life/play/#"
ADDRESS = "abcdefghijklmnopqrstuvwxyz.play.boof.life"
TOKEN = "b"*26
LINK = SITE + "v3/" + ADDRESS + "/1.21.1/" + TOKEN


class DesktopInvites(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory())).resolve()
        self.base = self.home / ".local/share/game-harbor"
        self.enterContext(patch.object(host, "BASE", self.base))
        self.launcher = self.base / "Game Harbor"
        release = "a"*24
        folder = self.base / release
        folder.mkdir(parents=True)
        (self.base / "settings.json").write_text(json.dumps(dict(release=release)))
        self.launcher.write_bytes(install.entry("host.py"))
        self.launcher.chmod(0o700)
        # Use the real launcher, startup validation, lock and forwarding with
        # a stand-in dashboard. Never open the user's browser or LAN listener.
        (folder / "host.py").write_text(f"""
import sys
from pathlib import Path
sys.path.insert(0,{str(PROJECT / 'runtime')!r})
import host
host.ROOT = Path(__file__).parent
def check(settings, uri, listener):
    assert uri == {LINK!r} and listener and uri not in sys.argv
    print('Ready')
host.run = check
host.main()
""")

    def launch(self, *args):
        result = subprocess.run([self.launcher, *args], env=dict(HOME=str(self.home), PATH="/usr/bin"),
                                capture_output=True, text=True, timeout=10)
        self.assertNotIn(TOKEN, result.stdout + result.stderr)
        return result.stdout.strip()

    def test_cold_launch_and_registration(self):
        with patch.object(install, "MENU", self.home/"review.desktop"), patch.object(install, "refresh_handlers"):
            self.assertTrue(install.shortcut(self.launcher))
            text = install.MENU.read_text()
            self.assertIn(f'Exec="{self.launcher}" %u\n', text)
            self.assertIn("MimeType=x-scheme-handler/gameharbor;", text)
            self.assertTrue(install.shortcut(self.base/"Game Harbor Setup", True))
            self.assertNotIn("%u", install.menu_path(True).read_text())
        self.assertEqual(self.launch(LINK), "Ready")
        self.assertNotEqual(self.launch(LINK, LINK), "Ready")
        self.assertIn("Invalid invitation", self.launch(LINK + "?redirect"))

    def test_running_instance(self):
        server = MagicMock(authority="127.0.0.1:32123", owner=host.Owner())
        listener = self.enterContext(socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET))
        listener.bind(host.review_address())
        listener.listen(4)
        lock = self.enterContext((self.base/".lock").open("a"))
        fcntl.flock(lock, fcntl.LOCK_EX)
        with patch.object(host.webbrowser, "open") as opened:
            threading.Thread(target=host.listen_invites, args=(listener, server), daemon=True).start()
            self.assertFalse(host.forward_invite(LINK+"/"))
            opened.assert_not_called()
            self.assertEqual(self.launch(LINK), "")
            opened.assert_called_once()
            url = opened.call_args.args[0]
            self.assertNotIn(TOKEN, url)
            self.assertTrue(url.startswith("http://127.0.0.1:32123/open#"))
            self.assertEqual(server.owner.login(url.split("#")[1])[1], LINK)
            listener.shutdown(socket.SHUT_RDWR)

    def test_formats(self):
        for path in ["v1/"+ADDRESS+"/1.12.2/tekkit-2", "v2/"+ADDRESS+"/1.12.2/hexxit-ii",
                     "v2/"+ADDRESS+"/1.21/vanilla", "v2/"+ADDRESS+"/1.21.1/modded", LINK[len(SITE):]]:
            self.assertTrue(host.DESKTOP_INVITE.fullmatch(SITE+path))
        for bad in [LINK+"\n", LINK+"/", LINK[:-1], LINK.replace("boof.life/", "boof.life.example/"),
                    LINK.replace(ADDRESS, "127.0.0.1"), LINK.replace(".play.", "%2eplay."),
                    SITE+"v2/"+ADDRESS+"/1.21.1/tekkit-2", SITE+"v1/"+ADDRESS+"/1.12.2/vanilla"]:
            self.assertIsNone(host.DESKTOP_INVITE.fullmatch(bad))

    def test_owner_only_private_pipe(self):
        owner = host.Owner()
        app = host.GameHarbor(self.home/"data")
        c = app.community
        c.url = "http://127.0.0.1:43210/#" + "A"*26
        c.proc = MagicMock(stdin=BytesIO())
        c.proc.poll.return_value = None
        server = self.enterContext(host.endpoint(("127.0.0.1", 0), ipaddress.ip_network("127.0.0.1/32"), "PC", app, owner))
        threading.Thread(target=server.serve_forever, kwargs={"poll_interval":0.01}, daemon=True).start()
        self.addCleanup(server.shutdown)
        def claim(key):
            with closing(HTTPConnection(*server.server_address, timeout=4)) as conn:
                conn.request("POST", "/api/open", json.dumps(dict(token=key)),
                             {"Content-Type":"application/json","Origin":"http://"+server.authority})
                result = conn.getresponse()
                return result.status, result.read().decode()
        key = owner.issue(LINK)
        self.assertEqual(claim("invalid")[0], 400)
        self.assertFalse(c.proc.stdin.getvalue())
        status, response = claim(key)
        self.assertEqual(status, 200)
        self.assertNotIn(TOKEN, response)
        packet = json.loads(c.proc.stdin.getvalue())
        self.assertEqual(packet["DesktopInvite"], LINK)
        self.assertEqual(json.loads(response)["review"], c.url.replace("/#", "/#join-")+"."+packet["Receipt"])
        self.assertEqual(claim(key)[0], 400)
