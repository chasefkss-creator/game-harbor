"""Game Harbor's worlds, guests and routes. Standalone browser host."""
from pathlib import Path
import re
import time

from access import Access, OWNER
from accounts import Accounts
from open_door import OpenDoor
from world_story import WorldStory
from dedicated import Dedicated
from friends import FriendLinks
from harbor import Harbor, VERSION
from game_night import GameNight
import share
from valheim_rooms import Rooms

ROOT = Path(__file__).resolve().parent
HOME = Path.home()/".local/share/game-harbor/data"
PAGES = {route: ROOT/name for route, name in {
    "/harbor":"web/host.html", "/art.js":"preview/art.js", "/approvals":"web/approvals.html",
    "/harbor.js":"web/harbor.js", "/valheim.js":"web/valheim.js", "/dedicated.js":"web/dedicated.js",
    "/game-night.js":"web/game-night.js", "/share.js":"web/share.js", "/play":"web/play.html",
    "/safe-copy":"web/safe-copy.html", "/story":"web/story.html", "/friends":"web/people.html", "/invite":"access.html", "/help":"connection.html", "/minecraft":"minecraft.html",
    "/games":"games.html", "/packs":"web/packs.html", "/workshop":"web/workshop.html",
    "/integrations":"web/integrations.html", "/bedrock":"bedrock.html"}.items()}
GUEST_PAGES = {"/story", "/friends", "/harbor", "/art.js", "/harbor.js", "/valheim.js", "/dedicated.js", "/game-night.js", "/share.js", "/play"}


class UnknownRoute(ValueError):
    """An owner asked for something Game Harbor does not serve."""


def saved(request):
    return dict(id="copy:"+request["id"],
                name=time.strftime("Saved %b %d, %Y at %H:%M", time.localtime(request["created"])))


class GameHarbor:
    def __init__(self, home):
        home.mkdir(parents=True,exist_ok=True,mode=0o700)
        self.access = Access(home)
        self.harbor = Harbor(home/"harbor")
        self.harbor.nights = GameNight(self.harbor, self.access, VERSION)
        self.harbor.door = OpenDoor(self.harbor)
        self.accounts = Accounts(self)
        self.story = WorldStory(self)
        self.valheim = Rooms(self.harbor.root)
        self.dedicated = Dedicated(self.harbor.root, self.guest_of)
        self.friends = FriendLinks(self)

    def guest_of(self, device):
        """The guest an app installation was paired for, including installations that have ended."""
        return next((d.get("parent") for d in list(self.access.devices.values()) if d["id"]==device), None)

    def direct_start(self, actor, scope, token):
        if scope != "guest" or actor == OWNER or self.access.identify(token, scope) != actor:
            return False
        with self.access.lock:
            device = self.access.devices.get(token, {})
            parent = device.get("parent")
            return bool(parent and self.dedicated._direct_start(parent, device['id']))

    def other_requests(self):
        """Waiting Valheim, Zomboid and Palworld requests, listed beside Minecraft's in Approvals."""
        rows = self.valheim.pending()
        with self.access.lock:
            names = {d.get("parent",d.get("id")):d["actor"] for d in self.access.devices.values()}
        for r in self.dedicated.pending():
            rows.append(dict(id=r["id"], game=r["game"], actor=names.get(r["creator"],"A friend"),
                             world_name=r["name"], hours=r["hours"], network=r["network"],
                             mods=[m.get("id") or m.get("workshop") for m in r["mods"]],
                             status="pending", created=r["updated"]))
        return rows

    def decide(self, actor, key, approve):
        row = next((r for r in self.other_requests() if r["id"] == key), None)
        if not row:
            return self.harbor.decide(key, approve)
        games = self.valheim if row["game"] == "valheim" else self.dedicated
        rooms = games.handle(actor, "owner", True, self.harbor.bind,
                             dict(action="approve" if approve else "decline", id=key))["rooms"]
        after = next((r for r in rooms if r["id"] == key), None)
        if not after:
            return dict(row, status="declined", message="The host declined this request.")
        return dict(row, status=after["status"], message=after.get("message",""))

    def api(self, path, actor, body, scope, token, peer=None):
        post = body is not None
        owner = actor == OWNER
        h = self.harbor
        if path == "/api/safe-copy":
            if not owner or scope != "local":
                raise PermissionError()
            import safe_copy
            return safe_copy.handle(h, actor, body)
        if path == "/api/story":
            return self.story.handle(actor, scope, token, body)
        if path == '/api/dedicated-host':
            if owner or scope != 'guest' or not post or not peer:
                raise PermissionError()
            with self.access.lock:
                device = self.access.devices.get(token, {})
                if device.get('actor') != actor or not device.get('parent'):
                    raise PermissionError()
                device_id = device['id']
            return self.dedicated.host(actor, device_id, peer, body)
        if path == "/api/game-night":
            return h.nights.handle(actor, scope, token, body)
        if path == '/api/friend-link':
            return self.friends.handle(actor, scope, token, body)
        if path == '/api/share':
            return share.handle(self, actor, scope, token, body if post else None)
        if path in ("/api/valheim","/api/valheim-host","/api/dedicated","/api/active-servers"):
            identity="owner" if owner else None
            native_device = None
            if not owner:
                with self.access.lock:
                    device=self.access.devices.get(token,{})
                    if device.get("actor")==actor:
                        identity=device.get("parent",device.get("id"))
                        if scope == 'guest' and device.get('parent'):
                            native_device = device['id']
            if path=="/api/active-servers":
                import harbor_lan
                return harbor_lan.overview(self,actor,owner=owner,identity=identity,device=native_device,
                                           lan_only=False,body=body)
            if path=="/api/valheim-host":
                if owner or scope!="guest" or not post:
                    raise PermissionError()
                return self.valheim.host(actor,identity,body)
            if path=="/api/dedicated":
                data = self.dedicated.handle(actor,identity,owner,h.bind,body,native_device=native_device)
            else:
                data = self.valheim.handle(actor,identity,owner,h.bind,body,direct=self.direct_start(actor,scope,token))
            if owner:
                share.annotate(self, data['rooms'])
            return data
        if path == '/api/minecraft-versions':
            import minecraft_versions
            if not post:
                return dict(versions=minecraft_versions.releases(h.root),owner=owner)
            if set(body) != {'action','version'} or body['action']!='start':
                raise ValueError('Select a Minecraft release.')
            return h.quick_vanilla(actor,body['version'],owner or self.direct_start(actor,scope,token))
        if path == "/api/harbor":
            if post:
                if body.get("modpack","vanilla") != "vanilla":
                    raise ValueError("Use the pack compatibility screen first.")
                return h.create(actor, body, direct=self.direct_start(actor,scope,token))
            requests = h.list_requests(actor,owner)
            if owner:
                share.annotate(self, requests)
            night = h.nights.view(actor, scope, token)
            return dict(**h.catalog(), requests=requests, actor=actor, owner=owner,
                        night=night, invited=not owner and self.accounts.pulse(token, night),
                        directStart=self.direct_start(actor,scope,token),
                        new_players=0)
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/stop", path)
        if m and post:
            return h.stop(m[1], actor, owner)
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/resume", path)
        if m and post:
            return h.resume(m[1], actor, owner, direct=self.direct_start(actor,scope,token))
        if not owner:
            raise PermissionError()
        if path == "/api/integrations":
            if scope != "local":
                raise PermissionError()
            import integrations
            return integrations.handle(body)
        if path == "/api/steam-workshop":
            if scope != "local" or not post:
                raise PermissionError()
            import steam_workshop
            return steam_workshop.handle(body)
        if path == "/api/mods":
            if scope != "local" or not post:
                raise PermissionError()
            import mod_library
            return mod_library.handle(h, body)
        if path == "/api/workshop":
            if scope != "local":
                raise PermissionError()
            import workshop
            return workshop.handle(h, body)
        if path == "/api/packs":
            if scope != "local":
                raise PermissionError()
            import pack_choice
            return pack_choice.handle(h, body)
        if path == "/api/approvals" and not post:
            requests = h.list_requests(actor, True)
            return dict(requests=requests+self.other_requests(), new_players=0, releases=[])
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/decide", path)
        if m and post and type(body.get("approve")) is bool:
            return self.decide(actor, m[1], body["approve"])
        if path == "/api/access" and not post:
            return self.access.listing(scope,token)
        if path == "/api/invite" and post:
            if "id" in body:
                return self.access.invite_back(body["id"], body.get("local") is True)
            return self.access.invite(body.get("name"), body.get("local") is True)
        if path == "/api/revoke" and post:
            return self.access.revoke(body.get("id"))
        if path.startswith("/api/harbor/"):
            raise ValueError("Unknown operation.")
        raise UnknownRoute("Unknown operation.")
