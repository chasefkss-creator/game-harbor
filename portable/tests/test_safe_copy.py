"""Safe Copy exercises real local routes and staged copies with Java simulated."""
import hashlib
import time
from unittest.mock import patch

import harbor
from test_accounts import AccountHarness


class SafeCopy(AccountHarness):
    def setup_source(self):
        ident = self.world()
        source = self.h.root / ident / "backup"
        (source/"region").mkdir()
        (source/"region/r.1.1.mca").write_bytes(b"original")
        return ident, source

    def call(self, action=None, ident=None, revision="", expect=200):
        body = dict(action=action,world=ident,revision=revision) if action else None
        return self.owner_call(body,path="/api/safe-copy",expect=expect)

    def test_trial_stages_copy_and_only_listens_on_the_host(self):
        ident, source = self.setup_source()
        results = self.call("start",ident)
        [trial] = results["trials"]
        self.assertEqual(trial["status"],"starting")
        self.assertNotEqual(trial["id"],ident)
        with self.h._db() as db:
            row = self.h._get(db,trial["id"])
            self.assertEqual(row["_bind"],"127.0.0.1")
            self.assertEqual(row["world"],"copy:"+ident)
            self.assertEqual(row["hours"],1)
        jar, eula = self.home/"jar", self.home/"eula"
        jar.write_bytes(b"fixture jar")
        eula.write_text("eula=true\n")
        with patch.multiple(harbor,JAR=jar,EULA=eula,JAR_SHA256=hashlib.sha256(jar.read_bytes()).hexdigest()):
            folder = self.h._prepare(row)
        self.assertIn("server-ip=127.0.0.1", (folder/"server.properties").read_text())
        staged = folder/"world/region/r.1.1.mca"
        self.assertEqual(staged.read_bytes(),b"original")
        staged.write_bytes(b"changed")
        self.assertEqual((source/"region/r.1.1.mca").read_bytes(),b"original")
        self.call("start",ident,expect=400)
        self.assertEqual(self.launch.call_count,1)
        self.owner_call(dict(action="schedule",world="new",starts=int(time.time())+1800),
                        path="/api/game-night",expect=400)
        self.owner_call(dict(action="stop",id=trial["id"]),path="/api/safe-copy")

    def test_trial_backups_stay_out_of_hosting_and_guest_routes(self):
        ident, _ = self.setup_source()
        trial = self.call("start",ident)["trials"][0]["id"]
        (self.h.root / trial / "backup").mkdir(parents=True)
        (self.h.root / trial / "backup/level.dat").write_bytes(b"trial")
        self.h._record(trial,"stopped","Saved",True)
        self.assertEqual([r["id"] for r in self.call()["worlds"]],[ident])
        self.assertEqual([r["id"] for r in self.h.list_requests("Host",True)],[ident])
        self.assertEqual([r["id"] for r in self.app.story.handle("Host","local","",None)["worlds"]],[ident])
        self.call("start",trial,expect=400)
        self.assertTrue(all(w["id"]!=trial for w in self.h.door.view("host",True)))
        self.owner_call({},path=f"/api/harbor/{trial}/resume",expect=403)
        self.request(self.guest, cookie=self.pair()[0],path="/api/safe-copy",expect=403)

    def test_prepared_pack_must_match_and_game_night_gets_priority(self):
        ident, _ = self.setup_source()
        self.assertEqual(self.call("compare",ident)["added"],0)
        with patch("safe_copy.runtimes.profile", return_value=dict(version="26.3")):
            self.call("start",ident,"a"*64,expect=400)
        self.owner_call(dict(action="schedule",world="new",starts=int(time.time())+1800),path="/api/game-night")
        self.call("start",ident,expect=400)
        self.launch.assert_not_called()
