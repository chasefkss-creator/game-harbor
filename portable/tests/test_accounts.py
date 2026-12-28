"""Loopback end-to-end checks for guest, account, host and the optional HTTPS bridge."""
import contextlib
from http.client import HTTPConnection
import ipaddress
import json
import os
from pathlib import Path
import tempfile
import threading
import time
import unittest
from unittest.mock import patch
from urllib.parse import urlsplit, parse_qs, urlencode

import account_portal
import discord_login
import harbor
import host
from access import OWNER


class AccountHarness(unittest.TestCase):
    def setUp(self):
        self.home = Path(self.enterContext(tempfile.TemporaryDirectory()))
        self.enterContext(patch.dict(os.environ, GAME_HARBOR_BIND="10.15.2.7", GAME_HARBOR_SUBNET="10.15.2.0/24"))
        self.app = host.GameHarbor(self.home)
        self.h = self.app.harbor
        self.launch = self.enterContext(patch.object(self.h, "_launch"))
        self.enterContext(patch.object(harbor, "_check_port"))
        self.enterContext(patch.object(harbor, "_requirements", return_value=""))
        self.enterContext(patch.object(harbor.profile_session, "ready"))
        self.owner = host.Owner()
        net = ipaddress.ip_network("127.0.0.1/32")
        self.admin, self.guest = [self.start(host.endpoint(("127.0.0.1",0), net, "Den", self.app, owner))
                                  for owner in (self.owner, None)]
        self.app.access.lan = "http://" + self.guest.authority
        self.owner_cookie = "gh_owner=" + self.owner.redeem(self.owner.issue())
        self.remote = None

    def start(self, server):
        self.enterContext(server)
        threading.Thread(target=server.serve_forever, kwargs={"poll_interval":0.01}, daemon=True).start()
        self.addCleanup(server.shutdown)
        return server

    def enable(self):
        self.provider = discord_login.DiscordLogin("https://friends.example.org", "123456789123456789")
        self.app.accounts.links.provider = self.provider
        self.remote = self.start(account_portal.endpoint(self.app.accounts, 0))

    def request(self, server, body=None, cookie="", path="/api/people", expect=200, **override):
        headers = {"Content-Type":"application/json", "Cookie":cookie}
        if server is self.remote:
            headers.update(Host=self.provider.origin[8:], Origin=self.provider.origin,
                           **{"X-Forwarded-Proto":"https"})
        else:
            headers.update(Origin="http://" + server.authority)
        with contextlib.closing(HTTPConnection(*server.server_address, timeout=5)) as client:
            client.request("POST" if body is not None else "GET", path,
                           None if body is None else json.dumps(body), headers | override)
            response = client.getresponse()
            raw = response.read().decode()
            self.assertEqual(response.status, expect, (path,raw[:160]))
            self.cookies = response.headers.get_all("Set-Cookie", [])
            self.location = response.getheader("Location")
            return json.loads(raw) if response.getheader("Content-Type","").startswith("application/json") else raw

    def cookie(self, name="gh_guest"):
        return next(c.split(";")[0] for c in self.cookies if c.startswith(name + "="))

    def owner_call(self, body=None, **kwargs):
        return self.request(self.admin, body, self.owner_cookie, **kwargs)

    def invite(self, name):
        link = self.owner_call(dict(action="invite", name=name))["link"]
        self.assertTrue(link.startswith(self.app.access.lan + "/friends#join="))
        return dict(action="accept", token=urlsplit(link).fragment.split("=")[1])

    def pair(self, name="Jamie", saved=True):
        self.request(self.guest, self.invite(name))
        key = self.cookie()
        self.assertIn("HttpOnly", self.cookies[0])
        if saved:
            self.request(self.guest, dict(action="save"), key)
            key = self.cookie()
        return key, self.request(self.guest, cookie=key)["me"]["id"]

    def world(self):
        row = self.h.create(OWNER, dict(game="minecraft"))
        saved = self.h.root / row["id"] / "backup"
        saved.mkdir(parents=True)
        (saved / "level.dat").write_bytes(b"test save")
        self.h._record(row["id"], "stopped", "Saved", True)
        return row["id"]

class Accounts(AccountHarness):
    def test_owner_boundary_and_one_use_guest(self):
        self.request(self.admin, expect=401)
        self.request(self.guest, cookie=self.owner_cookie, path="/friends")
        self.assertIsNone(self.request(self.guest, cookie=self.owner_cookie)["me"])
        self.owner_call(dict(action="invite", name="Ｈｏｓｔ"), expect=400)
        invitation = self.invite("Sam")
        self.request(self.guest, invitation, Origin="https://other.example.org", expect=403)
        self.request(self.guest, invitation)
        guest = self.cookie()
        self.request(self.guest, invitation, expect=400)
        self.assertFalse(self.request(self.guest, cookie=guest)["me"]["account"])
        self.request(self.guest, dict(action="invite",name="Lee"),guest,expect=403)
        self.request(self.guest, dict(action="start",world="other"),guest,expect=403)
        self.request(self.guest, dict(action="save",trusted=True),guest,expect=400)
        self.request(self.guest, dict(action="save"),guest)
        key = self.cookie()
        self.assertNotEqual(guest, key)
        self.assertIsNone(self.request(self.guest,cookie=guest)["me"])
        self.assertFalse(self.request(self.guest,cookie=key)["me"]["visible"])
        self.assertNotIn("profile",json.dumps(self.owner_call(path="/api/access")))
        self.assertEqual(self.app.access.path.stat().st_mode & 0o777,0o600)

    def test_privacy_direct_invite_and_rsvp(self):
        key, member = self.pair()
        peer, _ = self.pair("Taylor")
        self.assertEqual(self.request(self.guest,cookie=peer)["people"],[])
        self.request(self.guest,dict(action="visibility",allow=True),key)
        self.request(self.guest,cookie=key)
        [p] = self.request(self.guest,cookie=peer)["people"]
        self.assertTrue(p["online"])
        self.assertEqual(p["name"],"Jamie")
        self.app.accounts.seen[member] -= 100
        self.assertFalse(self.request(self.guest,cookie=peer)["people"][0]["online"])
        self.request(self.guest,dict(action="visibility",allow=False),key)
        self.assertFalse(self.request(self.guest,cookie=peer)["people"])
        plan = self.owner_call(dict(action="schedule",starts=int(time.time())+3600,world="new"),
                               path="/api/game-night")["night"]
        notify = dict(action="notify",id=member,night=plan["id"])
        self.owner_call(dict(notify,night="changed"),expect=400)
        self.owner_call(notify)
        self.assertTrue(self.request(self.guest,cookie=key,path="/api/harbor")["invited"])
        self.assertFalse(self.request(self.guest,cookie=peer)["invited"])
        self.request(self.guest,dict(action="rsvp",id=plan["id"],choice="in"),key,path="/api/game-night")
        self.assertFalse(self.request(self.guest,cookie=key)["invited"])

    def test_persistent_grant_favorite_and_start_only(self):
        key, member = self.pair()
        other, _ = self.pair("Taylor")
        world = self.world()
        grant = dict(action="grant",world=world,id=member,allow=True)
        start = dict(action="start",world=world)
        self.owner_call(grant,expect=400)
        self.request(self.guest,grant,key,expect=403)
        self.owner_call(dict(action="trust",id=member,allow=True))
        self.request(self.guest,start,key,expect=403)
        self.owner_call(grant)
        self.request(self.guest,dict(start,action="favorite",allow=True),key)
        recovered = host.GameHarbor(self.home).accounts.handle("guest",key.split("=")[1]).data
        self.assertEqual(recovered["me"]["favorites"],[world])
        self.assertTrue(recovered["worlds"][0]["canStart"])
        self.assertEqual(self.request(self.guest,cookie=other)["worlds"],[])
        self.request(self.guest,dict(start,hours=3),key,expect=400)
        self.request(self.guest,start,other,expect=403)
        self.request(self.guest,start,key)
        self.launch.assert_called_once()
        current = self.launch.call_args.args[0]
        self.request(self.guest,{},key,path="/api/harbor/"+current+"/stop",expect=403)
        self.owner_call(dict(action="trust",id=member,allow=False))
        self.assertEqual(self.h.door.view(member,False),[])
        self.request(self.guest,start,key,expect=403)
        self.request(self.guest,dict(action="delete"),key)
        guest = self.cookie()
        self.assertFalse(self.request(self.guest,cookie=guest)["me"]["account"])
        self.assertTrue((self.h.root/world/"backup/level.dat").exists())

    def test_owner_names_shared_world_without_touching_save(self):
        key, member = self.pair()
        world, other = self.world(), self.world()
        label = dict(action="label",world=world,name="Our island")
        self.request(self.guest,label,key,expect=403)
        self.owner_call(dict(label,name="x"*41),expect=400)
        self.owner_call(label)
        self.owner_call(dict(label,world=other,name="OUR ISLAND"),expect=400)
        self.assertNotIn("Our island", json.dumps(self.request(self.guest,cookie=key)))
        self.owner_call(dict(action="trust",id=member,allow=True))
        self.owner_call(dict(action="grant",world=world,id=member,allow=True))
        self.assertEqual(self.request(self.guest,cookie=key)["worlds"][0]["name"],"Our island")
        self.owner_call(dict(label,name=""))
        self.assertNotIn("Our island",json.dumps(self.request(self.guest,cookie=key)))
        self.assertEqual((self.h.root/world/"backup/level.dat").read_bytes(),b"test save")

    def test_logout_invite_back_no_inherited_grants(self):
        key, member = self.pair()
        self.owner_call(dict(action="trust",id=member,allow=True))
        self.owner_call(dict(action="grant",id=member,world=self.world(),allow=True))
        self.request(self.guest,dict(action="logout"),key)
        self.assertIn("Max-Age=0",self.cookies[0])
        self.assertIsNone(self.request(self.guest,cookie=key)["me"])
        def again():
            link = self.owner_call(dict(action="invite",id=member))["link"]
            return dict(action="accept",token=link.split("join=")[1])
        first = again()
        self.request(self.guest,first)
        active = self.cookie()
        me = self.request(self.guest,cookie=active)["me"]
        self.assertEqual(me["id"],member)
        self.assertFalse(me["trusted"])
        self.assertFalse(self.h.door.view(member,False))
        self.request(self.guest,dict(action="logout"),active)
        pending = again()
        self.owner_call(dict(action="revoke",id=member))
        self.request(self.guest,pending,expect=400)
        self.owner_call(dict(action="invite",name="Jamie"),expect=400)

    def bridge(self, server, key, action):
        data = self.request(server, dict(action=action),key)
        return dict(action="bridge",token=data["url"].split("connect=")[1],code=data["code"])

    def test_move_without_discord_requires_separate_code_and_rotates(self):
        key, member = self.pair()
        self.request(self.guest,dict(action="connect"),key,expect=403)
        ticket = self.bridge(self.guest,key,"move")
        for _ in range(5):
            self.request(self.guest,dict(ticket,code="invalid"),expect=400)
        self.request(self.guest,ticket,expect=400)
        ticket = self.bridge(self.guest,key,"move")
        self.request(self.guest,ticket)
        new = self.cookie()
        self.assertEqual(self.request(self.guest,cookie=new)["me"]["id"],member)
        self.assertIsNone(self.request(self.guest,cookie=key)["me"])
        self.request(self.guest,ticket,expect=400)
        later = self.bridge(self.guest,new,"move")
        with patch('account_links.time.monotonic', return_value=time.monotonic()+121):
            self.request(self.guest,later,expect=400)

    def test_optional_portal_has_no_game_access(self):
        self.enable()
        self.request(self.remote,path="/friends")
        for path in ("/api/harbor","/api/open","/api/access","/api/invite","/api/mods","/api/revoke","/harbor","/play"):
            self.request(self.remote,{},self.owner_cookie,path=path,expect=404)
        self.request(self.remote,Host="localhost",expect=403)
        self.request(self.remote,expect=403,**{"X-Forwarded-Proto":"http"})
        self.owner_call(expect=403,**{"X-Forwarded-Proto":"https"})
        self.request(self.remote,dict(action="discord"),Origin="https://other.example.org",expect=403)
        self.request(self.remote,dict(action="trust",allow=True),self.owner_cookie,expect=403)
        key,_ = self.pair()
        self.assertIsNone(self.request(self.remote,cookie=key)["me"])
        self.request(self.remote,self.invite("Lee"),expect=403)
        self.request(self.remote,dict(action="start",world="other"),key,expect=403)

    def oauth(self, key="", identity="123456789123456789"):
        url = self.request(self.remote,dict(action="discord"),key)["url"]
        nonce = self.cookie("__Host-gh_discord")
        self.assertIn("Secure", self.cookies[0])
        self.assertIn("SameSite=Lax", self.cookies[0])
        state = parse_qs(urlsplit(url).query)["state"][0]
        query = urlencode(dict(state=state,code="test",iss="https://discord.com"))
        with patch.object(discord_login,"_identity",return_value=(identity,"fish")):
            self.request(self.remote,cookie=nonce,path="/discord/callback?"+query,expect=303)
        self.assertEqual(self.location,"/friends")
        cookies = "; ".join(filter(None,[key,nonce]))
        preview = self.request(self.remote,cookie=cookies)["confirmation"]
        self.assertNotIn(identity,json.dumps(preview))
        return cookies,dict(action="confirm",confirmation=preview["confirmation"])

    def test_discord_link_sign_in_and_return_to_lan(self):
        self.enable()
        key, member = self.pair()
        bridge = self.bridge(self.guest,key,"connect")
        self.request(self.guest,bridge,expect=400)
        self.request(self.remote,bridge)
        remote = self.cookie("__Host-gh_profile")
        cookie, confirm = self.oauth(remote)
        self.request(self.remote,confirm,cookie)
        portal = self.cookie("__Host-gh_profile")
        self.assertEqual(self.request(self.guest,cookie=key)["me"]["discord"],"fish")
        self.assertNotIn("fish",json.dumps(self.owner_call()))
        self.assertIsNone(self.request(self.remote,cookie=remote)["me"])
        self.request(self.remote,dict(action="logout"),portal)
        self.request(self.guest,dict(action="logout"),key)
        cookie,confirm = self.oauth()
        self.assertEqual(self.request(self.remote,cookie=cookie)["confirmation"]["harbor"],"Jamie")
        self.request(self.remote,confirm,cookie)
        authenticated = self.cookie("__Host-gh_profile")
        self.assertIn("SameSite=Strict",self.cookies[0])
        self.assertEqual(self.request(self.remote,cookie=authenticated)["worlds"],[])
        ticket = self.bridge(self.remote,authenticated,"home")
        self.request(self.guest,ticket)
        new = self.cookie()
        self.assertEqual(self.request(self.guest,cookie=new)["me"]["id"],member)
        self.request(self.guest,ticket,expect=400)
        self.request(self.guest,dict(action="unlink"),new)
        cookie,confirm = self.oauth()
        self.request(self.remote,confirm,cookie,expect=400)

    def test_legacy_revoke_cancels_pending_discord_and_open_door(self):
        self.enable()
        key, member = self.pair()
        self.owner_call(dict(action="trust",id=member,allow=True))
        self.owner_call(dict(action="grant",world=self.world(),id=member,allow=True))
        self.request(self.remote,self.bridge(self.guest,key,"connect"))
        remote = self.cookie("__Host-gh_profile")
        cookie, confirm = self.oauth(remote)
        other = self.bridge(self.guest,key,"move")
        self.owner_call(dict(id=member),path="/api/revoke")
        self.request(self.remote,confirm,cookie,expect=400)
        self.request(self.guest,other,expect=400)
        self.assertEqual(self.h.door.view(member,False),[])
        self.assertIsNone(self.request(self.guest,cookie=key)["me"])

    def test_native_logout_and_handoff_expire_children(self):
        for name, action in (("Switch", "move"), ("Sign out", "logout")):
            cookie, member = self.pair(name)
            access = self.app.access
            key = cookie.split("=")[1]
            parent = access.devices[key]
            child = access.issue(name, "guest", browser=parent)
            access.devices[key]["expires"] = int(time.time()) + 7200
            access.devices[child]["expires"] = int(time.time()) + 600
            self.assertTrue(access.renew(child, "guest"))
            self.assertEqual(access.devices[child]["expires"], access.devices[key]["expires"])
            if action == "logout":
                self.request(self.guest,dict(action="logout"),cookie)
            else:
                self.request(self.guest,self.bridge(self.guest,cookie,action))
            self.assertIsNone(access.identify(child,"guest"))
            self.assertFalse(access.renew(child,"guest"))
            self.assertIsNone(host.GameHarbor(self.home).access.identify(child,"guest"))

    def test_failed_save_cannot_change_authority(self):
        key, member = self.pair()
        with patch("access.write", side_effect=OSError):
            with self.assertRaises(OSError):
                self.app.accounts.handle("local","",dict(action="trust",id=member,allow=True))
        self.assertFalse(self.request(self.guest,cookie=key)["me"]["trusted"])
