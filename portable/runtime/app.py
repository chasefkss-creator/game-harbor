"""Game Harbor's worlds, guests and routes. Standalone browser host."""
import atexit
from contextlib import closing
import fcntl
import secrets
import json
import os
from pathlib import Path
import re
import select
import socket
import sqlite3
import subprocess
import threading
import time

from access import Access, OWNER
from terraria import Terraria
from backups import Backups
from accounts import Accounts
from open_door import OpenDoor
from world_story import WorldStory
from dedicated import Dedicated
from friends import FriendLinks
import friend_games
from harbor import Harbor, VERSION, _public
from game_night import GameNight
import share
from story_sessions import Roster
from valheim_rooms import Rooms

ROOT = Path(__file__).resolve().parent
HOME = Path.home()/".local/share/game-harbor/data"
PAGES = {route: ROOT/name for route, name in {
    "/harbor":"web/host.html", "/art.js":"preview/art.js", "/approvals":"web/approvals.html",
    "/gale.js":"web/gale.js", "/profile-check.js":"web/profile-check.js", "/troubleshoot.js":"web/troubleshoot.js",
    "/network-setup.js":"web/network-setup.js", "/harbor.js":"web/harbor.js", "/valheim.js":"web/valheim.js", "/dedicated.js":"web/dedicated.js",
    "/game-night.js":"web/game-night.js", "/share.js":"web/share.js", "/play":"web/play.html",
    "/safe-copy":"web/safe-copy.html", "/backups":"web/backups.html", "/backups.js":"web/backups.js", "/story":"web/story.html", "/friends":"web/people.html", "/invite":"access.html", "/help":"connection.html", "/minecraft":"minecraft.html",
    "/terraria":"terraria.html", "/games":"games.html", "/packs":"web/packs.html", "/workshop":"web/workshop.html",
    "/prism-library.js":"web/prism-library.js",
    "/integrations":"web/integrations.html", "/bedrock":"bedrock.html"}.items()}
GUEST_PAGES = {"/story", "/friends", "/harbor", "/art.js", "/network-setup.js", "/harbor.js", "/gale.js", "/valheim.js", "/dedicated.js", "/game-night.js", "/share.js", "/play"}


class UnknownRoute(ValueError):
    """An owner asked for something Game Harbor does not serve."""


def saved(request):
    return dict(id="copy:"+request["id"],
                name=time.strftime("Saved %b %d, %Y at %H:%M", time.localtime(request["created"])))


def invite_loader(item):
    if item.get("modpack") == "vanilla":
        return "vanilla", ""
    version = item.get("loader") or ""
    if item.get("modpack") == "fabric26":
        return "fabric", version
    family, _, number = version.partition(" ")
    if family.lower() in {"fabric", "forge", "neoforge", "quilt"} and number:
        return family.lower(), number
    # Older saved worlds may not report a family. Never guess from a title.
    return "", ""


def masked(room):
    """Keep a world's identity only. Nothing here can be dialed, approved or shown as playing."""
    return dict({k: v for k, v in room.items() if k != "Online"}, Address="", Restricted=True, Players=[])


def custom_mods(root, folder, row, item):
    """The staged mods folder of a custom modded server, or "". Reads no mods.

    The companion checks the exact loader version before offering it.
    Client-only packs name Fabric for players but run a plain Minecraft server."""
    family, version = invite_loader(item)
    mods = folder/"mods"
    if (family not in ("fabric", "forge", "neoforge", "quilt") or not version or not item["version"] or not mods.is_absolute()
            or mods.is_symlink() or not mods.is_dir()):
        return ""
    if row["modpack"] == "catalog":
        import runtimes
        try:
            _, meta = runtimes._load(root, row["mod_revision"])
        except ValueError:
            return ""
        if (meta.get("clientOnly") or meta.get("technic")
                or (family == "quilt" and (meta["version"], meta["loader"]) != runtimes.quilt_server.KEY)
                or (meta["version"], meta["loader"]) != (item["version"], item["loader"])):
            return ""
    elif row["modpack"] != "fabric26":
        return ""
    return str(mods)


def minecraft_rooms(harbor, address=None, roster=None, *, required_id=None):
    """The running home-network Minecraft world, or []. Raises when its state cannot be read.

    With a roster, Online lists the joined players when the server's console can tell."""
    if address is None:
        address = harbor.bind
    with closing(sqlite3.connect((harbor.root/"harbor.sqlite").as_uri()+"?mode=ro", uri=True, timeout=.5)) as db:
        db.row_factory = sqlite3.Row
        row = db.execute("""SELECT * FROM requests WHERE status='running' AND game='minecraft' AND _trial=0
                            AND _bind=? AND (expires=0 OR expires>?)""", (address, time.time())).fetchone()
    if not row or not address or (required_id is not None and row["id"] != required_id):
        return []
    # A stale row is not a running server. Its supervisor holds this lock throughout.
    with (harbor.root/"active.lock").open("rb") as lock:
        try:
            fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
            return []
        except BlockingIOError:
            pass
    item = _public(row)
    folder = harbor.root/row["id"]
    props, allowed = folder/"server.properties", folder/"whitelist.json"
    if props.is_symlink() or allowed.is_symlink():
        raise ValueError("Unexpected server settings.")
    settings = props.read_text().splitlines()
    mode = [line for line in settings if line.startswith("white-list=")]
    if mode not in (["white-list=true"], ["white-list=false"]):
        raise ValueError("Unknown player restrictions.")
    restricted = mode == ["white-list=true"]
    players = [str(entry["name"]) for entry in json.loads(allowed.read_text())] if restricted else []
    config = row["_friend_game"]
    verified = bool(restricted and config and friend_games.verified(folder, friend_games.approved_players(config)))
    if not restricted and not config and row["actor"] == OWNER:
        required = {"online-mode": "true", "enable-rcon": "false", "enable-query": "false",
                    "server-port": str(item["port"]), "server-ip": address, "white-list": "false"}
        verified = all([line.strip() for line in settings if line.strip().startswith(key+"=")] == [key+"="+value]
                       for key, value in required.items())
    family, loader_version = invite_loader(item)
    pack = item.get("pack_title") or ("Vanilla" if family == "vanilla" else item["loader"])
    room = dict(Game="Minecraft", Session=row["id"], Version=item["version"], Address=item["address"],
                Loader=family, LoaderVersion=loader_version, SyncCode=item.get("syncCode", ""), Pack=pack.encode()[:120].decode(errors="ignore"), Restricted=restricted, Players=players,
                Verified=verified)
    hint = None
    if row["modpack"] == "catalog" and (room["SyncCode"].startswith("GH1.") or
            (family, loader_version, room["Version"]) == ("forge", "14.23.5.2860", "1.12.2")):
        import runtimes
        hint = runtimes.verified_invite(harbor.root, folder, row["mod_revision"], row["id"],
                                        room["Version"], item["loader"])
        if hint:
            room["Session"], room["SyncCode"] = hint
        else:
            room.update(SyncCode="", Pack="Modified or unverified pack - check mods with host")
    # The companion scans this folder when the host sends an invitation. The path
    # goes through its private pipe only, never to a browser or a guest.
    if not hint:
        mods = custom_mods(harbor.root, folder, row, item)
        if mods:
            room["ModsDir"] = mods
    # Without Mojang's check a name proves nothing.
    if roster and [line.strip() for line in settings if line.strip().startswith("online-mode=")] == ["online-mode=true"]:
        online = roster.read(folder/"console.log")
        if online is not None:
            room["Online"] = online
    return [room]


class Community:
    """Runs the Friends & chat companion on request. Closing its stdin ends it, even if this process dies."""
    BINARY = ROOT/"harbor-community-client"
    MISSING = "Friends & chat is not installed. Add harbor-community-client to this Game Harbor release, then try again."

    def __init__(self, app, data):
        self.app, harbor = app, app.harbor
        self.harbor, self.data = harbor, data
        self.valheim_sessions = {}
        self.known = {}  # The last worlds each game could report.
        self.lock = threading.Lock()
        self.pipe_lock = threading.Lock()
        self.proc = self.feeder = self.ending = None
        self.url = ""

    _checks = threading.BoundedSemaphore(2)

    def compare_profile(self, body):
        """Pass local selections directly to the bundled read-only Prism reader."""
        if (not isinstance(body, dict) or set(body) - {"Profile", "Archive"}
                or not isinstance(body.get("Profile"), str) or len(body["Profile"]) > 256
                or not isinstance(body.get("Archive", ""), str)):
            raise ValueError("Choose a Prism profile.")
        data = json.dumps(body, separators=(",", ":")).encode()
        if len(data) > 5700000:
            raise ValueError("Choose a pack file up to 4 MB.")
        if not self.available():
            raise ValueError("Install the full Game Harbor desktop app to check profiles.")
        if not self._checks.acquire(blocking=False):
            raise ValueError("Two profile checks are in progress. Try again shortly.")
        try:
            env = {k:os.environ[k] for k in ("HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME") if k in os.environ}
            result = subprocess.run([str(self.BINARY), "--compare-profile"], input=data, cwd=ROOT, env=env,
                                    stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, timeout=45, check=True)
            report = json.loads(result.stdout)
            if not isinstance(report, dict):
                raise ValueError
        except (OSError, ValueError, subprocess.SubprocessError):
            raise ValueError("Couldn’t read this profile. Close the game, then try again.") from None
        finally:
            self._checks.release()
        if report.get("error"):
            raise ValueError(report["error"])
        return report

    _startups = threading.BoundedSemaphore(2)
    CONNECTIONS = frozenset({"ok", "backup", "signedout", "busy", "month", "unreachable",
                             "identity", "unknown", "home", "private"})

    def startup_network(self):
        """Ask the bundled helper once which route works. It never opens Friends & chat."""
        if not self.available():
            raise ValueError(self.MISSING)
        if not self._startups.acquire(blocking=False):
            raise ValueError("Game Harbor is already checking your connection. Try again shortly.")
        try:
            result = subprocess.run([str(self.BINARY), "--startup-network", "-data", str(self.data)],
                                    stdin=subprocess.DEVNULL, cwd=ROOT, env={}, stdout=subprocess.PIPE,
                                    stderr=subprocess.DEVNULL, timeout=15, check=True)
            report = json.loads(result.stdout)
            if not isinstance(report, dict):
                raise ValueError
            error, code, public = (report.get(k) for k in ("error", "Connection", "Public"))
            if not (isinstance(error, str) and error):
                error = ""
                if not isinstance(code, str) or code not in self.CONNECTIONS or not isinstance(public, bool):
                    raise ValueError
        except (OSError, ValueError, subprocess.SubprocessError):
            raise ValueError("Couldn’t check your connection. Try again.") from None
        finally:
            self._startups.release()
        if error:
            raise ValueError(error)
        return dict(Connection=code, Public=public)

    def available(self):
        return self.BINARY.is_file() and not self.BINARY.is_symlink() and os.access(self.BINARY, os.X_OK)

    @staticmethod
    def _prism_guard(channel):
        """Serialize invite installations with workshop writes, including on helper exit."""
        import prism
        locked = False
        with channel:
            try:
                while command := channel.recv(1):
                    if command == b"R":
                        if locked:
                            prism.LOCK.release()
                            locked = False
                        continue
                    if command != b"C":
                        break
                    locked = locked or prism.LOCK.acquire(blocking=False)
                    if locked:
                        try:
                            prism.require_primary()
                            prism._idle()
                        except (ValueError, OSError):
                            pass
                        else:
                            channel.sendall(b"1")
                            continue
                    channel.sendall(b"0")
            except OSError:
                pass
            finally:
                if locked:
                    prism.LOCK.release()

    @staticmethod
    def _curse_key(channel):
        """Answer each request with the current CurseForge key, so saving or removing it applies at once.

        This unnamed socket is the only way the key reaches the companion."""
        import mod_sources
        with channel:
            try:
                while channel.recv(1) == b"K":
                    key = mod_sources._KEY
                    raw = key.encode("ascii") if key.isascii() and len(key) <= 512 else b""
                    channel.sendall(len(raw).to_bytes(2, "big") + raw)
            except OSError:
                pass

    def handle(self, body):
        if body is None:
            proc = self.proc
            return dict(available=self.available(), running=bool(proc and proc.poll() is None))
        if body == {"action":"open"}:
            return dict(url=self.open())
        if body == {"action":"stop"}:
            self.stop()
            return dict(available=self.available(), running=False)
        if body == {"action":"startup"}:
            return self.startup_network()
        raise ValueError("Choose open or stop.")

    def open(self):
        with self.lock:
            if self.proc and self.proc.poll() is None:
                return self.url
            self._stop()
            if not self.available():
                raise ValueError(self.MISSING)
            try:
                # Prism uses the desktop session to launch an installed local profile.
                # Never forward host credentials or mod provider keys.
                session = {k: os.environ[k] for k in (
                    "HOME", "USER", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
                    "DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS"
                ) if k in os.environ}
                guard, child = socket.socketpair()
                keys, key_child = socket.socketpair()
                with child, key_child:
                    threading.Thread(target=self._prism_guard, args=(guard,), daemon=True).start()
                    threading.Thread(target=self._curse_key, args=(keys,), daemon=True).start()
                    self.proc = subprocess.Popen([self.BINARY, "--data", self.data, "--prism-guard", str(child.fileno()),
                                                  "--curse-key", str(key_child.fileno())],
                                                 pass_fds=(child.fileno(), key_child.fileno()), stdin=subprocess.PIPE,
                                                 stdout=subprocess.PIPE, cwd=ROOT, start_new_session=True,
                                                 env={"PATH":"/usr/bin", "LANG":"C.UTF-8", **session})
            except OSError:
                raise ValueError("Friends & chat could not start. Check that its program matches this PC.") from None
            atexit.unregister(self.stop)
            atexit.register(self.stop)
            self.ending = threading.Event()
            self.feeder = threading.Thread(target=self._feed, args=(self.proc.stdin, self.ending), daemon=True)
            self.feeder.start()
            try:
                self.url = self._address(self.proc.stdout)
            except (OSError, ValueError, KeyError, TypeError):
                self._stop()
                raise ValueError("Friends & chat did not start. Check the Game Harbor window and try again.") from None
            return self.url

    @staticmethod
    def _address(stream):
        with stream:
            if not select.select([stream], [], [], 8)[0]:
                raise ValueError("No reply.")
            url = json.loads(stream.readline(1024))["url"]
        if not re.fullmatch(r"http://127\.0\.0\.1:[0-9]{1,5}/#[A-Z2-7]{26,64}", url):
            raise ValueError("Unexpected address.")
        return url

    def rooms(self):
        return self.report()["Rooms"]

    def report(self, roster=None):
        roster = roster or Roster()
        # A missing session cancels its invite. While sharing is paused, look up
        # live sessions under their last trusted bind but withhold all targets.
        address = getattr(self.app, "room_bind", self.harbor.bind)
        if not address:
            roster.clear()
            return dict(IP="", Rooms=[])
        found = []
        # A broken server or whitelist must not make unrelated sessions disappear.
        # Never offer a cached Minecraft allowlist or an old Terraria port.
        for game, load in (("Minecraft", lambda: minecraft_rooms(self.harbor, address, roster)),
                           ("Terraria", lambda: self.app.terraria.rooms(address))):
            try:
                current = list(load())
            except (OSError, ValueError, KeyError, TypeError, sqlite3.Error):
                last, seen, cached = self.known.get(game, (None, 0, []))
                if last == address and time.monotonic() - seen <= 300:
                    # Retain the session and its pack pin only. No cached
                    # target can be dialed and no cached player can be approved.
                    found.extend(cached)
                continue
            if game == "Minecraft" and not current:
                roster.clear()
            self.known[game] = (address, time.monotonic(), [masked(room) for room in current])
            found.extend(current)
        for source in (self.app.valheim, self.app.dedicated):
            try:
                rows = source.handle(OWNER, OWNER, True, address)["rooms"]
                if not isinstance(rows, list):
                    raise ValueError("Unreadable room list.")
            except (OSError, ValueError, KeyError, TypeError, sqlite3.Error):
                last, seen, cached = self.known.get(source, (None, 0, []))
                if last == address and time.monotonic() - seen <= 300:
                    found += [dict(item, Stale=True) for item in cached]
                continue
            current = []
            codes = {}
            for r in rows:
                if not isinstance(r, dict) or r.get("status") != "running" or r.get("location", "local") != "local":
                    continue
                try:
                    session = r["id"]
                    world = r.get("name") or ""
                    dest = r.get("address")
                    hint = workshop = ""
                    pack = "Vanilla"
                    version = r.get("gameVersion") or ""
                    if source is self.app.valheim:
                        game = "Valheim"
                        code = r.get("code")
                        if code:
                            if not re.fullmatch(r"[0-9]{6}", code):
                                continue
                            dest = "Join code " + code
                            key = (address, session, code)
                            codes[key] = self.valheim_sessions.get(key) or secrets.token_hex(12)
                            session = codes[key]
                        hint = r.get("guestHint", "")
                        pack = {"vanilla":"Vanilla","builder":"Builder","repair":"Repair","bedtime":"Bedtime"}.get(
                            r.get("clientPack"), "" if r.get("mods") else "Vanilla")
                    else:
                        game = {"zomboid":"Project Zomboid","palworld":"Palworld"}[r["game"]]
                        # A restarted world may reuse its address. Give the companion
                        # a launch identifier, never a password or a join code.
                        session = r.get("session", session)
                        if game == "Project Zomboid":
                            version = version or "Build 42"
                            ids = list(dict.fromkeys(mod["workshop"] for mod in r.get("mods", [])))
                            if len(ids) > 100 or any(not re.fullmatch(r"[1-9][0-9]{0,18}", item) for item in ids):
                                continue
                            if ids:
                                workshop, pack = ",".join(ids), "Steam Workshop"
                    if not session or not dest or not all(isinstance(x, str) for x in (session, dest, world, hint, version)):
                        continue
                    current.append(dict(Game=game, Session=session, Address=dest, Version=version, World=world,
                                        Pack=pack, Requirements=hint, Workshop=workshop))
                    if source is self.app.dedicated:
                        current[-1]["Protected"] = (r.get("network") == "online" and
                                                   isinstance(r.get("password"), str) and bool(r["password"].strip()))
                except (KeyError, TypeError, ValueError):
                    continue
            if source is self.app.valheim:
                self.valheim_sessions = codes
            self.known[source] = (address, time.monotonic(), current)
            found += current
        if getattr(self.app, "home_paused", False) or self.harbor.bind != address:
            return dict(IP="", Rooms=[masked(room) for room in found])
        return dict(IP=address, Rooms=found)

    def _write_report(self, stream, report):
        with self.pipe_lock:
            stream.write(json.dumps(report).encode()+b"\n")
            stream.flush()

    def offer_invite(self, uri):
        # Only the private pipe carries the invitation. The browser gets a
        # short-lived lookup ID scoped to this running companion.
        url = self.open()
        receipt = secrets.token_hex(16)
        with self.lock:
            if self.url != url or not self.proc or self.proc.poll() is not None:
                raise ValueError("Reopen Game Harbor to review this invitation.")
            self._write_report(self.proc.stdin, dict(DesktopInvite=uri, Receipt=receipt))
        return url.replace("/#", "/#join-") + "." + receipt

    def _feed(self, stream, ending):
        roster = Roster()
        try:
            while True:
                try:
                    report = self.report(roster)
                except (OSError, ValueError, KeyError, TypeError, sqlite3.Error):
                    pass  # Never guess. The companion keeps its last report for a few minutes.
                else:
                    # Only the local companion sees this port. The workshop
                    # still checks the browser's owner session on every request.
                    report["WorkshopPort"] = getattr(self.app, "workshop_port", 0)
                    self._write_report(stream, report)
                if ending.wait(2):
                    break
        except OSError:
            pass  # The companion exited. The next open starts another.
        finally:
            try:
                stream.close()
            except OSError:
                pass

    def stop(self):
        with self.lock:
            self._stop()

    def _stop(self):
        if not self.proc:
            return
        self.ending.set()
        try:
            self.proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            self.proc.kill()
            self.proc.wait()
        self.feeder.join(timeout=2)
        self.proc = self.feeder = self.ending = None
        self.url = ""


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
        self.terraria = Terraria(self.harbor.root)
        self.backups = Backups(self)
        self.community = Community(self, home/"social")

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
        if path == "/api/release-notices":
            if not owner or scope != "local" or not post:
                raise PermissionError()
            import harbor_releases
            return harbor_releases.preference(h.root, body)
        if path == "/api/harbor-releases":
            if not owner or scope != "local" or body != {}:
                raise PermissionError()
            import harbor_releases
            return harbor_releases.check()
        if path == "/api/safe-copy":
            if not owner or scope != "local":
                raise PermissionError()
            import safe_copy
            return safe_copy.handle(h, actor, body)
        if path == "/api/backups":
            if not owner or scope != "local":
                raise PermissionError()
            return self.backups.handle(body)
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
                pack = body.get("modpack", "vanilla")
                if pack == "catalog" or "version" in body:
                    if not owner or scope != "local":
                        raise PermissionError()
                    if pack == "catalog" and "version" not in body:
                        import pack_choice
                        pack_choice.review(h, body.get("mod_revision"))
                        return h.create(actor, body, direct=True)
                    from harbor import MODES
                    if pack != "vanilla" or body.get("world", "new") not in MODES or "mod_revision" in body:
                        raise ValueError("Saved worlds and modpacks keep their own version.")
                    options = dict(body)
                    version = options.pop("version")
                    return h.quick_vanilla(actor, version, True, options=options)
                if pack != "vanilla":
                    raise ValueError("Use the pack compatibility screen first.")
                return h.create(actor, body, direct=(owner and scope == "local") or self.direct_start(actor,scope,token))
            requests = h.list_requests(actor,owner)
            if owner:
                share.annotate(self, requests)
            night = h.nights.view(actor, scope, token)
            return dict(**h.catalog(), requests=requests, actor=actor, owner=owner,
                        night=night, invited=not owner and self.accounts.pulse(token, night),
                        directStart=(owner and scope == "local") or self.direct_start(actor,scope,token),
                        homePaused=bool(owner and getattr(self, "home_paused", False)),
                        new_players=0)
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/stop", path)
        if m and post:
            return h.stop(m[1], actor, owner)
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/resume", path)
        if m and post:
            return h.resume(m[1], actor, owner, direct=self.direct_start(actor,scope,token))
        if not owner:
            raise PermissionError()
        if path == "/api/terraria":
            if scope != "local":
                raise PermissionError()
            return self.terraria.handle(h.bind, body)
        if path == "/api/community":
            if scope != "local":
                raise PermissionError()
            return self.community.handle(body)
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
            if not owner or scope != "local" or not post:
                raise PermissionError()
            import mod_library
            return mod_library.handle(h, body)
        if path == "/api/workshop":
            if not owner or scope != "local":
                raise PermissionError()
            import workshop
            return workshop.handle(h, body)
        if path == "/api/packs":
            if scope != "local":
                raise PermissionError()
            import pack_choice
            result = pack_choice.handle(h, body)
            if body is None:
                import technic_server
                result["technic"] = technic_server.offers()
            return result
        if path == "/api/approvals" and not post:
            requests = h.list_requests(actor, True)
            return dict(requests=requests+self.other_requests(), new_players=0, releases=[])
        m = re.fullmatch(r"/api/harbor/([0-9a-f]+)/command", path)
        if m:
            # Console actions stay on this PC. Harbor.command() holds the allowlist.
            if scope != "local" or not post:
                raise PermissionError()
            if set(body) == {"action","name"} and isinstance(body["name"], str):
                cache = h.root/m[1]/"usercache.json"
                if not cache.is_symlink() and cache.is_file():
                    for row in json.loads(cache.read_text()):
                        if row.get("name") == body["name"]:
                            return h.player_command(m[1], row.get("uuid"), body["name"], body["action"])
                raise ValueError("Enter the exact name of a player who has joined this server.")
            if set(body) != {"action"}:
                raise ValueError("Choose a supported server command.")
            return h.command(m[1], body["action"])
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
