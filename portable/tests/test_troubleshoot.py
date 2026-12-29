"""The optional helper is installed on the owner's PC only."""
import http.client
import ipaddress
import json
import os
from pathlib import Path
import subprocess
import tempfile
import threading
from types import SimpleNamespace
import unittest
from unittest.mock import patch, Mock

import host
import troubleshoot


class LocalHelp(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.home = Path(tmp.name)
        self.enterContext(patch.object(Path,"home",return_value=self.home))
        self.folder = self.home/".local/share/game-harbor-troubleshooter"
        self.launch = self.folder/"launch"

    def helper(self, probe="1", code=0):
        self.folder.mkdir(parents=True,exist_ok=True)
        (self.folder/".game-harbor-troubleshooter").write_text("Game Harbor Troubleshooter\n")
        for name in ("helper.py","engine.py","steam_adapter.py","faugus_adapter.py"):
            (self.folder/name).write_text("")
        self.launch.write_text(f"""#!/bin/sh
if [ "$1" = --protocol ]; then
 echo {probe}
 exit 0
fi
if [ "$1" != --request ]; then exit 2; fi
echo "$2" > result
if [ "$KDE_SESSION_VERSION" = 6 ] && [ "$KDE_FULL_SESSION" = true ]; then echo ready > plasma; fi
if [ -n "$PRIVATE_TEST_VALUE" ]; then echo unsafe > exposed; fi
exit {code}
""")
        for path in self.folder.iterdir():
            path.chmod(0o700 if path == self.launch else 0o600)
        self.folder.chmod(0o700)

    def test_local_only_ids_and_environment(self):
        self.helper()
        self.assertTrue(troubleshoot.handle(None)["available"])
        self.assertFalse((self.folder/"result").exists())
        with patch.dict(os.environ,PRIVATE_TEST_VALUE="test",KDE_SESSION_VERSION="6",KDE_FULL_SESSION="true"):
            for game, ident in troubleshoot.GAMES.items():
                result = troubleshoot.handle(dict(action="open",game=game))
                self.assertTrue(result["ok"])
                self.assertEqual(json.loads((self.folder/"result").read_text()),dict(v=1,gameId=ident))
                self.assertFalse((self.folder/"exposed").exists())
                self.assertTrue((self.folder/"plasma").is_file())

    def test_rejects_arbitrary_payload_before_probing(self):
        with patch.object(troubleshoot,"_open") as start:
            for body in [{}, [], dict(game="valheim"), dict(action="open",game="minecraft"),
                         dict(action="open", game="zomboid", invite="extra"),
                         dict(action="open", game=[]), dict(action="open",game="steam:892970"),
                         dict(action="open",game="terraria", path="/tmp/tool"),
                         dict(action="open",game="terraria;command")]:
                with self.assertRaises(ValueError):
                    troubleshoot.handle(body)
            start.assert_not_called()

    def test_missing_outdated_timeout_crash_and_symlink(self):
        action = dict(action="open",game="valheim")
        self.assertFalse(troubleshoot.handle(None)["available"])
        self.assertFalse(troubleshoot.handle(action)["ok"])
        self.helper(probe="2")
        self.assertFalse(troubleshoot.handle(action)["ok"])
        self.assertFalse((self.folder/"result").exists())
        self.helper(code=1)
        self.assertFalse(troubleshoot.handle(action)["ok"])
        with patch("troubleshoot.subprocess.run", side_effect=subprocess.TimeoutExpired("probe",1)):
            self.assertFalse(troubleshoot.handle(None)["available"])
            self.assertFalse(troubleshoot.handle(action)["ok"])
        self.launch.chmod(0o777)
        self.assertFalse(troubleshoot.handle(None)["available"])
        self.launch.chmod(0o700)
        other = self.folder/"other"
        self.launch.rename(other)
        self.launch.symlink_to(other)
        self.assertFalse(troubleshoot.handle(None)["available"])

    def test_authorized_local_browser_only(self):
        owner = host.Owner()
        key = owner.redeem(owner.issue())
        app = SimpleNamespace(access=SimpleNamespace(identify=lambda *_:"visitor"))
        app.api = Mock(side_effect=PermissionError())
        app.community = SimpleNamespace(compare_profile=Mock(return_value={}))
        def run(local, method, cookie, same_origin=True, path="/api/troubleshoot"):
            net = ipaddress.ip_network("127.0.0.1/32")
            with host.endpoint(("127.0.0.1",0),net,"test",app,owner if local else None) as server:
                server.timeout=2
                worker=threading.Thread(target=server.handle_request)
                worker.start()
                conn=http.client.HTTPConnection(server.authority,timeout=3)
                try:
                    headers={"Origin":"http://"+server.authority if same_origin else "https://invalid.invalid",
                             "Content-Type":"application/json","Cookie":cookie}
                    data=json.dumps(dict(action="open",game="valheim")) if method=="POST" else None
                    conn.request(method,path,data,headers)
                    reply=conn.getresponse()
                    reply.read()
                    return reply.status
                finally:
                    conn.close()
                    worker.join()
        with patch.object(troubleshoot,"_open",return_value=True) as start:
            for method in ["GET","POST"]:
                self.assertEqual(run(False,method,"gh_guest=guest"),403)
                self.assertEqual(run(True,method,"gh_owner=expired"),401)
                self.assertEqual(run(False,method,"gh_guest=guest",path="/api/profile-check"),403)
                self.assertEqual(run(True,method,"gh_owner=expired",path="/api/profile-check"),401)
            for asset in ["/profile-check.js", "/troubleshoot.js"]:
                self.assertEqual(run(False,"GET","gh_guest=guest",path=asset),403)
                self.assertEqual(run(True,"GET","gh_owner=expired",path=asset),401)
            self.assertEqual(run(True,"POST","gh_owner="+key,False,path="/api/profile-check"),403)
            self.assertEqual(run(True,"GET","gh_owner="+key,path="/api/profile-check"),403)
            app.community.compare_profile.assert_not_called()
            app.api.assert_not_called()
            self.assertEqual(run(True,"POST","gh_owner="+key,False),403)
            start.assert_not_called()
            self.assertEqual(run(True,"GET","gh_owner="+key),200)
            self.assertEqual(run(True,"POST","gh_owner="+key),200)
            self.assertEqual(start.call_count,2)
            start.assert_called_with("valheim")
