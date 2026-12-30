"""Exercise a game-only Minecraft launch. No service, Java or external network required."""
from concurrent.futures import ThreadPoolExecutor
import fcntl
import hashlib
import json
import os
from pathlib import Path
import tempfile
import time
import unittest
from unittest.mock import patch
import uuid

import friend_games
from access import OWNER
from app import GameHarbor
from game_night import current
import harbor
import remote_games
import workshop


class PlayNow(unittest.TestCase):
    def setUp(self):
        self.root = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, GAME_HARBOR_BIND='10.1.2.3',
                                    GAME_HARBOR_SUBNET='10.1.2.0/24',
                                    HARBOR_MINECRAFT_RELAY="island.example.org",
                                    HARBOR_MINECRAFT_PLAYERS="Alex,Jamie"))
        self.app = GameHarbor(self.root)
        self.app.access.lan = "http://10.1.2.3:8798"
        self.h = self.app.harbor
        self.n = self.h.nights
        self.launch = self.enterContext(patch.object(self.h, "_launch"))
        self.enterContext(patch.object(harbor, "_requirements", return_value=""))
        self.port = self.enterContext(patch.object(harbor, "_check_port"))
        self.relay = self.action(None)["relay"]
        self.body = dict(action="play_now", world="new", relay=self.relay)

    def action(self, body):
        return self.n.handle(OWNER, "local", "", body)

    def plan(self):
        with self.h._db() as db:
            return dict(current(db))

    def test_endpoint_formats(self):
        for name in ("island.example.org", "island.example.org:30001", "8.8.8.8:33333"):
            self.assertEqual(remote_games.validated(dict(minecraft=name, players="Jamie"))
                             ["HARBOR_MINECRAFT_RELAY"], name)
        for name in ("8.8.8.8", "localhost", "a.local", "127.0.0.1:25678",
                     "abc.example.org:", "x.test:70000", "x.test:0", "https://x.test", "x.test\nfoo"):
            with self.subTest(name=name), self.assertRaises(ValueError):
                remote_games.validated(dict(minecraft=name, players="Jamie"))
        for game in ("zomboid", "palworld"):
            with self.assertRaises(ValueError):
                remote_games.validated({game: "island.example.org"})

    def pack_fixture(self):
        manifest = dict(title="Moon cabin", version="1.21.5", loader="Fabric 0.16.12",
                        files={"1"*128: 100}, launcher="2"*128, pack="3"*128,
                        project="Pack1234", release="Cake6789")
        encoded = json.dumps(manifest).encode()
        revision = hashlib.sha256(encoded).hexdigest()
        folder = self.h.root / "profiles" / revision
        folder.mkdir(parents=True)
        (folder / "profile.json").write_bytes(encoded)
        return revision

    def test_nondefault_pack_and_loader_follow_the_world_and_invite(self):
        rev = self.pack_fixture()
        selection = self.action(None)["worlds"][-1]
        self.assertEqual((selection["id"],selection["version"],selection["loader"]),
                         ("pack:"+rev,"1.21.5","Fabric 0.16.12"))
        key = self.action(self.body | {"world":selection["id"]})["night"]["id"]
        with patch.object(harbor.profile_session, "ready") as java:
            self.n.tick()
            self.assertEqual(java.call_args.args[0]["version"], "1.21.5")
        with self.h._db() as db:
            row = self.h._get(db, key)
            self.assertEqual((row["modpack"],row["mod_revision"],row["world"]), ("catalog",rev,"new"))
            self.assertEqual(json.loads(row["_profile"])["loader"], "Fabric 0.16.12")
            db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
        self.n.tick()
        with (self.h.root/"active.lock").open("a") as lock, patch.object(friend_games,"verified",return_value=True):
            fcntl.flock(lock,fcntl.LOCK_EX)
            invite = self.app.friends.handle(OWNER,"local","",dict(game="minecraft",id=key))["invite"]
            self.assertIn("1.21.5",invite)
            self.assertIn("Fabric 0.16.12",invite)
            self.assertIn("modrinth.com/modpack/Pack1234/version/Cake6789",invite)
            self.assertIn("GH1.Pack1234.Cake6789.1.21.5.0.16.12."+"3"*128,invite)
            self.assertIn("Friends & chat", invite)
            self.assertLess(invite.index("Accept & check pack"), invite.index("Install & join"))
            self.assertLess(invite.index("Install & join"), invite.index("manual setup"))
            self.assertNotIn("attached .mrpack", invite)
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='stopped', backup=1 WHERE id=?", (key,))
        saved = self.h.root / key / "backup"
        saved.mkdir(parents=True)
        (saved/"level.dat").write_bytes(b"test")
        self.n.tick()
        chosen = next(w for w in self.action(None)["worlds"] if w["id"] == "copy:"+key)
        self.assertEqual(chosen["pack"],rev)
        self.action(self.body | {"world":chosen["id"]})
        with patch.object(harbor.profile_session, "ready"):
            self.n.tick()
        with self.h._db() as db:
            row = self.h._get(db, current(db)["id"])
            self.assertEqual((row["mod_revision"], row["world"]), (rev, "copy:"+key))

    def test_modified_profile_never_falls_back_to_vanilla(self):
        rev = self.pack_fixture()
        self.action(self.body | {"world":"pack:" + rev})
        (self.h.root / "profiles" / rev / "profile.json").write_text("{}")
        self.n.tick()
        self.assertEqual(self.plan()["status"],"failed")
        self.launch.assert_not_called()

    def test_custom_invite_sends_only_receipt_keeps_file_on_owner(self):
        payload = b"synthetic test export"
        root = self.h.root
        digest = hashlib.sha512(payload).hexdigest()
        export = workshop._save(root, payload)
        raw = json.dumps(dict(title="Custom pack",version="26.3",loader="Fabric 0.20.1",
                              files={"a"*128:42},launcher="b"*128,custom=export,pack=digest)).encode()
        revision = hashlib.sha256(raw).hexdigest()
        folder = root/"profiles"/revision
        folder.mkdir(parents=True)
        (folder/"profile.json").write_bytes(raw)
        plan = self.action(self.body | {"world":"pack:"+revision})["night"]
        key = plan["id"]
        self.assertEqual(plan["syncCode"], "GH2."+digest)
        self.assertEqual(plan["packFile"], "/export/"+export+".mrpack")
        with patch.object(harbor.profile_session,"ready"):
            self.n.tick()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
        self.n.tick()
        with (root/"active.lock").open("a") as lock, patch.object(friend_games,"verified",return_value=True):
            fcntl.flock(lock,fcntl.LOCK_EX)
            info = self.app.friends.handle(OWNER,"local","",dict(game="minecraft",id=key))
            self.assertEqual(info["packFile"],plan["packFile"])
            self.assertIn(plan["syncCode"],info["invite"])
            self.assertIn("attached .mrpack",info["invite"])
            self.assertIn("Pack Helper", info["invite"])
            self.assertNotIn("Install & join", info["invite"])
            for private in ("/export/","10.1.2.3","Alex","Jamie",revision):
                self.assertNotIn(private,info["invite"])

    def test_missing_profile_disables_backup_and_default_version_stays_pinned(self):
        key = self.action(self.body)["night"]["id"]
        self.n.tick()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='stopped',backup=1 WHERE id=?", (key,))
            db.execute("UPDATE game_night SET status='ended'")
        backup = self.h.root/key/"backup"
        backup.mkdir(parents=True)
        (backup/"level.dat").write_bytes(b"test")
        with patch.object(self.n,"version","26.3"):
            choice = self.action(None)["worlds"][1]
            self.assertEqual(choice["version"],"1.21.4")
        with self.h._db() as db:
            db.execute("UPDATE requests SET modpack='catalog',mod_revision=? WHERE id=?", ("c"*64,key))
        choice = self.action(None)["worlds"][1]
        self.assertTrue(choice["disabled"])
        with self.assertRaisesRegex(ValueError,"unavailable"):
            self.action(self.body | {"world": choice["id"]})

    def test_scheduled_pack_is_home_only_without_explicit_online_choice(self):
        rev = self.pack_fixture()
        start = int(time.time()) + 900
        plan = self.action(dict(action="schedule", starts=start,world="pack:"+rev))["night"]
        with self.h._db() as db:
            announcement = db.execute("SELECT text FROM night_messages ORDER BY id DESC LIMIT 1").fetchone()[0]
            self.assertIn("Moon cabin", announcement)
            self.assertIn("Fabric 0.16.12", announcement)
            self.assertIn("modrinth.com/modpack/Pack1234/version/Cake6789", announcement)
        invite = self.app.access.invite("Friend", True)
        key, _ = self.app.access.redeem(dict(token=invite["link"].split("#")[1]), "guest")
        self.n.handle("Friend", "guest", key, dict(action="rsvp",id=plan["id"],choice="in"))
        with patch.object(harbor.profile_session, "ready"), patch("game_night.time.time", return_value=start - 590):
            self.n.tick()
        with self.h._db() as db:
            row = self.h._get(db, plan["id"])
            self.assertEqual((row["mod_revision"],row["_friend_game"]), (rev,""))
        self.launch.assert_called_once()

    def test_approval_required(self):
        with self.assertRaises(PermissionError):
            self.n.handle(OWNER, "guest", "", self.body)
        with self.assertRaises(ValueError):
            self.action(self.body | {"relay":dict(self.relay, players="Alex,Jamie,Sam")})
        os.environ.pop("HARBOR_MINECRAFT_RELAY")
        self.assertIsNone(self.action(None)["relay"])
        with self.assertRaises(ValueError):
            self.action(self.body)
        self.launch.assert_not_called()

    def test_clicks_and_ticks_are_idempotent(self):
        with ThreadPoolExecutor(max_workers=3) as pool:
            ids = list(pool.map(lambda _: self.action(self.body)["night"]["id"], range(3)))
            self.assertEqual(len(set(ids)), 1)
            list(pool.map(lambda _: self.n.tick(), range(3)))
        self.launch.assert_called_once()
        self.assertEqual(self.plan()["status"], "firing")
        self.assertEqual(self.launch.call_args.args[0], ids[0])
        self.assertEqual(self.port.call_args.args, ("10.1.2.3", 25577))
        with self.h._db() as db:
            row = self.h._get(db, ids[0])
            self.assertEqual(row["status"], "starting")
            self.assertEqual(row["_friend_game"], friend_games.minecraft_config())
        self.assertEqual(self.action(self.body)["night"]["id"], ids[0])

    def test_preserves_scheduled_plan_and_rsvp_requirement(self):
        start = int(time.time()) + 1200
        scheduled = self.action(dict(action="schedule", starts=start, world="new"))["night"]
        with self.assertRaisesRegex(ValueError, "already planned"):
            self.action(self.body)
        self.assertEqual(self.plan()["id"], scheduled["id"])
        self.assertEqual(self.plan()["route"], "")
        with patch("game_night.time.time", return_value=start - 590):
            self.n.tick()
        self.assertEqual(self.plan()["status"], "skipped")
        self.launch.assert_not_called()

    def test_guest_cannot_open_or_start_private_session(self):
        invite = self.app.access.invite("Friend", True)
        key, _ = self.app.access.redeem(dict(token=invite["link"].split("#")[1]), "guest")
        for body in (None, self.body):
            with self.assertRaises(PermissionError):
                self.n.handle("Friend", "guest", key, body)
        response = self.action(self.body)["night"]
        self.assertEqual((response["link"], response["links"]), ("", []))
        self.assertNotIn(self.relay["address"], json.dumps(response))
        self.assertIsNone(self.n.view("Friend", "guest", key))
        with self.assertRaises(PermissionError):
            self.n.handle("Friend", "guest", key, dict(action="read", id=response["id"]))
        self.action(dict(action="cancel", id=response["id"]))
        self.n.tick()
        self.launch.assert_not_called()

    def test_changed_players_block_before_approval(self):
        self.action(self.body)
        dispatch = self.h.create
        def changed(*args, **kwargs):
            os.environ["HARBOR_MINECRAFT_PLAYERS"] = "Alex,Jamie,Pat"
            return dispatch(*args, **kwargs)
        with patch.object(self.h, "create", side_effect=changed):
            self.n.tick()
        self.assertEqual(self.plan()["status"], "failed")
        self.launch.assert_not_called()
        with self.h._db() as db:
            self.assertEqual(db.execute("SELECT count(*) FROM requests").fetchone()[0], 0)

    def test_pending_restart_blocks_outdated_route(self):
        self.n.settings_path = self.root / "games.json"
        self.n.settings_path.write_text(json.dumps(dict(minecraft="new.example.org", players="Pat")))
        self.assertIn("reopen", self.action(None)["relayError"])
        with self.assertRaisesRegex(ValueError, "reopen"):
            self.action(self.body)

    def test_preexisting_world_wins_even_after_click(self):
        self.action(self.body)
        with self.h._db() as db:
            db.execute("INSERT INTO requests(id,status) VALUES (?, 'running')", ("a"*32,))
        self.n.tick()
        self.assertEqual(self.plan()["status"], "skipped")
        with self.assertRaisesRegex(ValueError, "stop"):
            self.action(self.body)
        with self.h._db() as db:
            self.assertEqual(self.h._get(db, "a"*32)["status"], "running")
        self.launch.assert_not_called()

    def test_stale_launch_and_abandoned_claim_never_retried(self):
        self.action(self.body)
        with patch("game_night.time.time", return_value=time.time() + 90):
            self.n.tick()
        self.assertEqual(self.plan()["status"], "skipped")
        self.action(self.body)
        with self.h._db() as db:
            db.execute("UPDATE game_night SET status='firing', updated=0")
        self.n.tick()
        self.assertEqual(self.plan()["status"], "failed")
        self.launch.assert_not_called()

    def test_builtin_launch_has_no_static_endpoint(self):
        settings = remote_games.validated(dict(minecraft="Game Harbor", players="Alex,Jamie"))
        with patch.dict(os.environ, settings):
            route = self.action(None)["relay"]
            self.assertEqual(route["address"], "Game Harbor")
            key = self.action(self.body | {"relay": route})["night"]["id"]
            self.n.tick()
            with self.h._db() as db:
                config = self.h._get(db, key)["_friend_game"]
            self.assertEqual(friend_games.approved_players(config), ["Alex", "Jamie"])
            self.assertIsNone(friend_games.minecraft_session(self.h.root, key))

    def test_invite_requires_live_supervisor_and_matching_names(self):
        key = self.action(self.body)["night"]["id"]
        self.n.tick()
        with self.h._db() as db:
            db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
        self.n.tick()
        path = self.h.root / key
        path.mkdir()
        (path / "server.properties").write_text(
            "server-port=25577\nonline-mode=true\nwhite-list=true\nenforce-whitelist=true\n")
        def check():
            return self.app.friends.handle(OWNER, "local", "", dict(game="minecraft", id=key))
        with (self.h.root/"active.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            self.assertFalse(check()["ready"])
            (path/"whitelist.json").write_text(json.dumps([
                dict(name=n, uuid=str(uuid.uuid4())) for n in ("Alex","Jamie")]))
            result = check()
            self.assertTrue(result["ready"])
            self.assertEqual(result["gameAddress"], "island.example.org")
            self.assertIn("island.example.org\n", result["invite"])
            for private in ("10.1.2.", "Alex", "Jamie", "/play", "25577", "None"):
                self.assertNotIn(private, result["invite"])
            with self.h._db() as db:
                db.execute("UPDATE requests SET status='stopping' WHERE id=?", (key,))
            state = self.n.view(OWNER, "local", "")
            self.assertEqual(state["status"], "closing")
            self.assertFalse(state["online"] or state["address"] or check()["ready"])
            with self.h._db() as db:
                db.execute("UPDATE requests SET status='running' WHERE id=?", (key,))
            (path/"whitelist.json").write_text("[]")
            self.assertFalse(check()["ready"])
        self.assertFalse(check()["ready"])

