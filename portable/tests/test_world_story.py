"""Real loopback host, guest and portal routes. No game, real network, profile or account."""
import contextlib
from http.client import HTTPConnection
import json
from random import Random
import time
from unittest.mock import patch
import zlib

from access import OWNER
import host
import story_photos
import world_story
from test_accounts import AccountHarness
import test_story_photos as png


class Story(AccountHarness):
    def setUp(self):
        super().setUp()
        self.world_id = self.world()
        self.alex, self.member = self.pair("Alex")
        self.robin, self.second = self.pair("Robin")
        self.owner_call(dict(action="trust",id=self.member,allow=True))
        self.owner_call(dict(action="trust",id=self.second,allow=True))
        self.grant(self.member)
        self.owner_call(dict(action="label",world=self.world_id,name="Pine Cove"))

    def grant(self, member, allow=True, world=None):
        self.owner_call(dict(action="grant",world=world or self.world_id,id=member,allow=allow))

    def story(self, cookie=None, action=None, expect=200, **fields):
        data = None if action is None else dict({"action":action,"world":self.world_id}, **fields)
        return self.request(self.admin if cookie is None else self.guest,data,
                            self.owner_cookie if cookie is None else cookie, "/api/story",expect)

    def add(self, caption, key=None, share=False, photo="", expect=200):
        data = self.story(key, "add", caption=caption, share=share, photo=photo, expect=expect)
        if expect == 200:
            return next(row for row in data["story"]["entries"] if row.get("caption")==caption)

    def publish(self, entry, allow=True):
        self.story(None,"publish",id=entry["id"],allow=allow)

    def session(self, ident=None, at=1700000000, finished=True):
        ident = ident or self.world_id
        info = dict(players=["PlayerOne","NightOwl"],milestones=[
            dict(player="PlayerOne",title="Stone Age"),dict(player="NightOwl",title="Secret modded award")])
        with self.h._db() as db:
            db.execute("""INSERT INTO story_sessions(id,started,ended,seconds,partial,players,peak,milestones,details)
                       VALUES (?,?,?,?,?,?,?,?,?)""",(ident,at,at+991 if finished else 0,
                       990 if finished else 0,int(not finished),2,2,2,json.dumps(info)))

    def photo(self, path, cookie=None, expect=200):
        s = self.admin if cookie is None else self.guest
        with contextlib.closing(HTTPConnection(*s.server_address,timeout=4)) as client:
            client.request("GET",path,headers={"Cookie":self.owner_cookie if cookie is None else cookie})
            res = client.getresponse()
            data = res.read()
            self.assertEqual(res.status,expect)
            if expect == 200:
                self.assertEqual(res.getheader("Cache-Control"),"no-store")
                self.assertEqual(res.getheader("Content-Type"),"image/png")
                self.assertEqual(res.getheader("X-Content-Type-Options"),"nosniff")
                self.assertTrue(data.startswith(png.SIG))
                return data

    def test_world_selector_private_by_default(self):
        self.assertIn("World Story", self.owner_call(path="/story"))
        self.request(self.guest, path="/story", expect=401)
        self.story("",expect=401)
        self.assertEqual(self.story()["story"]["entries"],[])
        self.assertFalse(self.story()["story"]["shared"])
        for cookie in (self.alex,self.robin,self.pair("Casey",False)[0]):
            self.assertEqual(self.story(cookie)["worlds"],[])
            self.story(cookie,"view",expect=403)
            self.story(cookie,"sharing",allow=True,expect=403)
        self.assertFalse(self.request(self.guest,cookie=self.alex)["worlds"][0]["story"])
        self.grant(self.member,False)
        self.story(None,"sharing",allow=True,expect=400)
        self.enable()
        self.request(self.remote,path="/api/story",expect=404)
        self.request(self.remote,path="/story",expect=404)

    def test_owner_only_names_preview_matches_guest(self):
        self.session()
        self.add("Private coordinates")
        owner = self.story()["story"]
        self.assertEqual(owner["stats"],dict(sessions=1,seconds=990,peak=2,milestones=2,partial=False))
        self.assertEqual(owner["entries"][-1]["names"],["PlayerOne","NightOwl"])
        preview = self.story(None,"view",preview=True)
        self.assertFalse(preview["owner"])
        self.assertNotIn("pending",preview["worlds"][0])
        self.story(None,"sharing",allow=True)
        guest = self.story(self.alex)
        self.assertEqual(guest["story"]["entries"],preview["story"]["entries"])
        self.assertEqual(guest["story"]["entries"][0]["milestones"],[{"title":"Stone Age"}])
        for term in ["NightOwl","PlayerOne","Secret modded award","Private coordinates","access","pending"]:
            self.assertNotIn(term,json.dumps(guest))
        self.assertTrue(self.request(self.guest,cookie=self.alex)["worlds"][0]["story"])
        self.story(self.robin,"view",expect=403)
        for option in (dict(pending=True),dict(preview=True)):
            self.story(self.alex,"view",expect=403,**option)

    def test_access_rechecked_for_old_image_urls(self):
        source = png.url(png.START+png.chunk(b"tEXt",b"device\x00example")+png.DATA+png.END)
        private = self.add("Keepsake",photo=source)
        self.assertNotIn(b"device",self.photo(private["photo"]))
        self.story(None,"sharing",allow=True)
        self.photo(private["photo"],self.alex,403)
        self.publish(private)
        self.photo(private["photo"],self.alex)
        self.photo(private["photo"],self.robin,403)
        self.publish(private,False)
        self.photo(private["photo"],self.alex,403)
        self.publish(private)
        self.story(None,"sharing",allow=False)
        self.photo(private["photo"],self.alex,403)
        self.story(None,"sharing",allow=True)
        self.grant(self.member, False)
        self.photo(private["photo"],self.alex,403)
        self.grant(self.member)
        self.assertFalse(self.story()["story"]["shared"])
        self.story(None,"sharing",allow=True)
        self.owner_call(dict(action="revoke",id=self.member))
        self.photo(private["photo"],self.alex,401)
        self.photo(private["photo"])
        self.story(None,"remove",id=private["id"])
        self.photo(private["photo"],expect=403)

    def test_guest_moderation_and_withdrawal(self):
        self.grant(self.second)
        self.story(None,"sharing",allow=True)
        guest = self.add("New base",self.alex,True,png.url(png.GOOD))
        self.assertTrue(guest["mine"])
        self.assertEqual(guest["visibility"],"pending")
        self.assertNotIn("New base",json.dumps(self.story(self.robin)))
        self.assertNotIn("New base",json.dumps(self.story(None,"view",preview=True)))
        self.photo(guest["photo"],self.alex)
        self.photo(guest["photo"],self.robin,403)
        self.story(self.alex,"publish",id=guest["id"],allow=True,expect=403)
        self.story(self.robin,"remove",id=guest["id"],expect=403)
        pending = self.story(None,"view",pending=True)["story"]
        self.assertEqual(pending["pending"],1)
        self.assertFalse(pending["entries"][0]["mine"])
        self.publish(guest)
        self.photo(guest["photo"],self.robin)
        self.assertIn("New base",json.dumps(self.story(self.robin)))
        self.publish(guest,False)
        self.photo(guest["photo"],self.robin,403)
        self.story(self.alex,"remove",id=guest["id"])
        self.assertFalse(self.story()["story"]["entries"])
        self.add("Not published",self.alex,True)
        self.owner_call(dict(action="trust",id=self.member,allow=False))
        self.assertEqual(self.story()["story"]["pending"],0)
        self.assertEqual(self.story()["story"]["access"],["Robin"])

    def test_cross_world_and_recheck_after_upload(self):
        second = self.world()
        self.grant(self.second, world=second)
        self.story(None,"sharing",allow=True,world=second)
        self.story(None,"sharing",allow=True)
        item = self.add("Island",share=True,photo=png.url(png.GOOD))
        self.story(None,"remove",world=second,id=item["id"],expect=403)
        self.photo(item["photo"],self.robin,403)
        self.story(self.alex,"view",world=second,expect=403)
        def withdraw(photo):
            self.app.access.revoke(self.member)
            return png.GOOD
        with patch.object(story_photos,"clean",side_effect=withdraw):
            self.add("Changed permissions",self.alex,True,png.url(png.GOOD),403)
        self.assertNotIn("Changed permissions",json.dumps(self.story()))

    def test_image_transport_and_limits(self):
        self.story(None,"sharing",allow=True)
        image = png.url(png.SIG+png.header(200,100)+png.chunk(b"IDAT",zlib.compress(
            b"".join(b"\0"+Random(n).randbytes(800) for n in range(100))))+png.END)
        self.assertGreater(len(image),32768)
        self.request(self.guest,dict(action="save",file=image),self.alex,expect=400)
        self.add("Not invited",self.robin,True,image,400)
        self.add("Shared",self.alex,True,image)
        self.add("Empty file",photo="data:image/jpeg;base64,a",expect=400)
        self.add(" ",expect=400)
        self.add("A"*401,expect=400)
        self.add("bad\u0000value",expect=400)
        self.add("spoof",self.alex,False,expect=403)
        self.story(None,"add",caption="Invalid",share=1,photo="",expect=400)
        self.story(None,"add",caption="Invalid",share=True,photo="",author="Someone else",expect=400)
        with patch.object(world_story,"MAX_STORAGE",1):
            self.add("Too large",photo=image,expect=400)
        with patch.object(world_story,"MAX_PENDING",1):
            self.add("Wait for review",self.alex,True,expect=400)

    def test_cursor_same_second_new_items_no_duplicates(self):
        self.story(None,"sharing",allow=True)
        with patch.object(world_story,"PAGE_SIZE",3), patch("world_story.time.time",return_value=int(time.time())):
            for i in range(6):
                self.story(None,"add",caption=str(i),share=True,photo="")
            self.add("private")
            first = self.story(self.alex)["story"]
            self.assertEqual([e["caption"] for e in first["entries"]], ["5","4","3"])
            self.add("Newer post",share=True)
            self.assertIsInstance(first["next"],int)
            nextpage = self.story(self.alex,"view",before=first["next"])["story"]
            self.assertIsNone(nextpage["next"])
            self.assertEqual({e["caption"] for e in first["entries"]+nextpage["entries"]},set("012345"))
            self.story(self.alex,"view",before=False,expect=400)
            self.story(None,"remove",id=first["entries"][-1]["id"])
            self.story(self.alex,"view",before=first["next"],expect=400)

    def test_shared_sessions_follow_open_door_manual_copy_stays_separate(self):
        self.session()
        self.story(None,"sharing",allow=True)
        self.h.door.start(self.world_id,self.member)
        child = self.launch.call_args.args[0]
        self.session(child,at=1700003000)
        backup=self.h.root/child/"backup"
        backup.mkdir(parents=True)
        (backup/"level.dat").write_bytes(b"new clean backup")
        self.h._record(child,"stopped","Saved",True)
        self.owner_call(dict(action="label",world=self.world_id,name="New name"))
        self.assertEqual(self.story(self.alex)["story"]["stats"]["sessions"],2)
        self.assertEqual(self.story(self.alex)["worlds"][0]["name"],"New name")
        self.h.resume(child,OWNER,owner=True)
        branch = self.launch.call_args.args[0]
        self.assertNotEqual(branch,child)
        self.session(branch,at=1700005000,finished=False)
        new_story = self.story(None,"view",world=branch)["story"]
        self.assertEqual(new_story["previous"]["id"],self.world_id)
        self.assertEqual(new_story["stats"]["sessions"],1)
        self.assertTrue(new_story["stats"]["partial"])
        self.assertEqual(new_story["stats"]["seconds"],0)
        self.story(self.alex,"view",world=branch,expect=403)
        self.assertEqual(len(self.story(self.alex)["worlds"]),1)

    def test_slow_guests_never_consume_owner_capacity(self):
        self.story(None,"sharing",allow=True)
        photo = self.add("Bridge",share=True,photo=png.url(png.GOOD))
        with contextlib.ExitStack() as gate:
            for lane, (total,per_person) in host.STORY_LIMITS.items():
                for n in range(total):
                    self.assertTrue(gate.enter_context(host.story_slot(False,str(n//per_person),lane)))
            self.photo(photo["photo"])
            self.story(None,"sharing",allow=False)
            self.assertFalse(self.story()["story"]["shared"])
        # A response can reach this client just before the handler exits its slot.
        with host.STORY_SLOTS:
            self.assertTrue(host.STORY_SLOTS.wait_for(lambda: not host.STORY_ACTIVE, timeout=2),
                            host.STORY_ACTIVE)

    def test_captions_keep_emoji_but_reject_direction_controls(self):
        self.assertEqual(world_story._caption("  New\xa0pets 🐾 👨‍👩‍👧  "), "New pets 🐾 👨‍👩‍👧")
        self.add("abc\u202efake", expect=400)

    def test_pending_limit_is_per_world(self):
        second = self.world()
        self.grant(self.member,world=second)
        self.story(None,"sharing",allow=True)
        self.story(None,"sharing",allow=True,world=second)
        with patch.object(world_story,"MAX_PENDING",1):
            first=self.add("Please review",self.alex,True)
            self.add("No more",self.alex,True,expect=400)
            self.story(None,"sharing",allow=False)
            self.story(self.alex,"add",world=second,caption="In a second world",photo="",share=True)
            self.story(None,"sharing",allow=True)
            self.publish(first)
            self.publish(first,False)
            self.add("New submission",self.alex,True)
            self.assertEqual(self.story(None,"view")["story"]["pending"],2)

    def test_world_grants_are_idempotent_and_preview_has_no_private_cards(self):
        self.story(None,"sharing",allow=True)
        self.add("Submit for approval",self.alex,True)
        self.grant(self.member)
        self.assertEqual(self.story(None,"view")["story"]["pending"],1)
        self.assertTrue(self.story(None,"view")["story"]["shared"])
        self.add("Shared already",share=True)
        self.add("Private")
        self.story(None,"sharing",allow=False)
        preview = self.story(None,"view",preview=True)["story"]
        self.assertEqual([item["caption"] for item in preview["entries"]],["Shared already"])
        self.assertNotIn("pending",preview)
        self.assertNotIn("access",preview)
        self.assertNotIn("previous",preview)
        self.assertFalse(self.story(self.alex)["worlds"])

    def test_private_drafts_persist_restart_exclude_guest_and_relay(self):
        self.add("Stored note")
        guest, away = self.world(), self.world()
        with self.h._db() as db:
            db.execute("UPDATE requests SET actor='Other guest' WHERE id=?",(guest,))
            db.execute("UPDATE requests SET _friend_game='external' WHERE id=?",(away,))
        self.session(away)
        self.session(guest)
        restarted = host.GameHarbor(self.home)
        result = restarted.api("/api/story",OWNER,None,"local","")
        self.assertEqual([w["id"] for w in result["worlds"]],[self.world_id])
        self.assertEqual(result["story"]["entries"][0]["caption"],"Stored note")
