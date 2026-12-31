"""The CurseForge key reaches the real companion process through an unnamed socket only."""
import json
from pathlib import Path
import sys
import tempfile
from types import SimpleNamespace
import unittest
from unittest.mock import patch

from app import Community
import mod_sources

KEY = "synthetic-key-for-tests"
NEXT = "another-synthetic-key"

# Stands in for the companion. Each line on stdin asks for the key once.
HELPER = r'''
import json, os, socket, sys
args = sys.argv[1:]
keys = socket.socket(fileno=int(args[args.index("--curse-key") + 1]))
seen = []
def ask():
    keys.sendall(b"K")
    size = int.from_bytes(keys.recv(2, socket.MSG_WAITALL), "big")
    seen.append(keys.recv(size, socket.MSG_WAITALL).decode() if size else "")
    with open(os.path.join(args[args.index("--data") + 1], "seen.tmp"), "w") as out:
        json.dump(dict(seen=seen, argv=sys.argv, env=dict(os.environ)), out)
    os.replace(out.name, out.name[:-3] + "json")
ask()
print(json.dumps(dict(url="http://127.0.0.1:1234/#" + "A" * 26)), flush=True)
for line in sys.stdin:
    if "Receipt" in line:
        ask()
'''


class CurseChannel(unittest.TestCase):
    def test_live_key_without_environment_or_arguments(self):
        folder = Path(self.enterContext(tempfile.TemporaryDirectory()))
        binary = folder/"companion"
        binary.write_text(f"#!{sys.executable} -I\n{HELPER}")
        binary.chmod(0o700)
        client = Community(SimpleNamespace(harbor=None), folder)
        client.BINARY = binary
        self.enterContext(patch.object(client, "report", return_value=dict(IP="", Rooms=[])))
        self.enterContext(patch.object(mod_sources, "_KEY", KEY))
        self.addCleanup(client.stop)

        def wait(count):
            for _ in range(200):
                try:
                    found = json.loads((folder/"seen.json").read_text())
                except FileNotFoundError:
                    found = dict(seen=[])
                if len(found["seen"]) >= count:
                    return found
                client.ending.wait(.02)
            self.fail("The companion did not get an answer.")

        client.open()
        first = wait(1)
        self.assertEqual(first["seen"], [KEY])
        self.assertNotIn(KEY, json.dumps([first["argv"], first["env"]]))
        self.assertFalse([name for name in first["env"] if "CURSE" in name.upper()])
        for count, value in enumerate((NEXT, "", "not ascii é"), 2):
            mod_sources._KEY = value
            client.offer_invite("test")
            self.assertEqual(wait(count)["seen"][-1], value if value.isascii() else "")
        for path in folder.iterdir():
            if path.name != "seen.json":
                self.assertNotIn(KEY.encode(), path.read_bytes())


if __name__ == "__main__":
    unittest.main()
