"""Standalone Game Harbor. One owner browser on loopback, paired guests on the selected LAN."""
import contextlib
import errno
import fcntl
import hashlib
from http.cookies import SimpleCookie
from http.server import ThreadingHTTPServer
from html import escape
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import struct
import sqlite3
import sys
import threading
import time
from urllib.parse import urlsplit
import webbrowser

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import account_portal
import story_photos
from discord_login import DiscordLogin
import integrations  # Remove optional provider key from the child process environment.
from access import OWNER, MAX_AGE, write
from app import GameHarbor, HOME, PAGES, GUEST_PAGES, UnknownRoute, minecraft_rooms
import harbor
import home_network
import minecraft_versions
import managed_java
import remote_games
from web import Page

PORT = 8798
ALTERNATE_PORT = 8808
BASE = HOME.parent
PREPARE = threading.Lock()
# Keep a separate lane for owner actions. Photo loading and uploads must not
# prevent an owner from turning sharing off. Limits are global and per browser.
STORY_SLOTS = threading.Condition()
STORY_LIMITS = {"upload":(2,1), "photo":(12,6), "page":(8,3)}
STORY_ACTIVE = {}


@contextlib.contextmanager
def story_slot(local, key, lane):
    total, per_browser = STORY_LIMITS[lane]
    group = (local, lane)
    browser = (local, lane, key)
    with STORY_SLOTS:
        free = STORY_SLOTS.wait_for(lambda: STORY_ACTIVE.get(group,0) < total
                                    and STORY_ACTIVE.get(browser,0) < per_browser, timeout=2)
        if free:
            for tag in (group,browser):
                STORY_ACTIVE[tag] = STORY_ACTIVE.get(tag,0) + 1
    try:
        yield free
    finally:
        if free:
            with STORY_SLOTS:
                for tag in (group,browser):
                    STORY_ACTIVE[tag] -= 1
                    if not STORY_ACTIVE[tag]:
                        del STORY_ACTIVE[tag]
                STORY_SLOTS.notify_all()


class Owner:
    def __init__(self):
        self.lock = threading.Lock()
        self.secret = self.session = ""
        self.expires = 0
        self.invite = ""

    def issue(self, invite=""):
        with self.lock:
            self.invite = invite
            self.secret = secrets.token_urlsafe(32)
            self.expires = time.monotonic() + 120
            return self.secret

    def redeem(self, token):
        return self.login(token)[0]

    def login(self, token):
        with self.lock:
            if (not self.secret or time.monotonic() >= self.expires or not isinstance(token, str)
                    or not secrets.compare_digest(token.encode(), self.secret.encode())):
                raise ValueError("This link expired. Press Enter in the host window for a new one.")
            self.secret = ""
            self.session = secrets.token_urlsafe(32)
            invite, self.invite = self.invite, ""
            return self.session, invite

    def valid(self, key):
        return bool(self.session and secrets.compare_digest(key.encode(), self.session.encode()))


def prepare_minecraft(body):
    if body is None:
        return dict(java=os.access(harbor.JAVA, os.X_OK), automatic=managed_java.available(),
                    version=harbor.VERSION,
                    eula=harbor.eula_accepted(),
                    ready=not harbor._requirements(os.environ.get("GAME_HARBOR_BIND", "")))
    if set(body) == {"accept", "profilesOnly"} and body["accept"] is True and body["profilesOnly"] is True:
        with PREPARE:
            harbor.EULA.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
            write(harbor.EULA, "eula=true\n")
            return prepare_minecraft(None)
    if set(body) != {"accept"} or body["accept"] is not True:
        raise ValueError("Read and accept the Minecraft EULA before setting up the server.")
    with PREPARE:
        if not os.access(harbor.JAVA, os.X_OK):
            managed_java.prepare(HOME / "harbor", 21)
        path = minecraft_versions.install(HOME / "harbor", harbor.VERSION)
        with path.open("rb") as source:
            if hashlib.file_digest(source, "sha256").hexdigest() != harbor.JAR_SHA256:
                raise ValueError("The server file did not match the expected version.")
        harbor.JAR.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        # The download cache requires a single link per file for validation.
        tmp = harbor.JAR.with_name(secrets.token_hex(16))
        try:
            with path.open("rb") as source, tmp.open("xb") as dest:
                shutil.copyfileobj(source, dest)
            os.replace(tmp, harbor.JAR)
        finally:
            tmp.unlink(missing_ok=True)
        write(harbor.EULA, "eula=true\n")
        return prepare_minecraft(None)


class Handler(Page):
    def identity_headers(self, cookie=None):
        if cookie is not None:
            lifetime = "" if self.server.local else f" Max-Age={MAX_AGE if cookie else 0};"
            self.send_header("Set-Cookie", f"{self.cookie_name}={cookie};{lifetime} Path=/; HttpOnly; SameSite=Strict")

    def page(self, path):
        s = self.server
        data = PAGES[path].read_bytes()
        if path.endswith(".js"):
            return self.send(data, "text/javascript")
        data = data.replace(b"__PC_NAME__", escape(s.pc).encode()).replace(
            b"__HOME_ADDRESS__", s.app.harbor.bind.encode())
        data = data.replace(b"__HOME_SUBNET__", str(s.app.home_subnet).encode())
        return self.send(data.replace(b"__GUEST_PORT__", str(getattr(s.app, "guest_port", PORT)).encode()),
                         "text/html")

    def serve(self, post):
        s = self.server
        app = s.app
        local = s.local
        if not local and getattr(app, "home_paused", False):
            raise PermissionError
        if self.headers.get_all("Host") != [s.authority] or ipaddress.ip_address(self.client_address[0]) not in s.network:
            raise PermissionError
        if any(header in self.headers for header in ("Forwarded","X-Forwarded-Host","X-Forwarded-Proto","X-Forwarded-For")):
            raise PermissionError
        if self.headers.get("Sec-Fetch-Site") == "cross-site" and self.headers.get("Sec-Fetch-Mode") != "navigate":
            raise PermissionError
        path = urlsplit(self.path).path
        self.cookie_name = "gh_owner" if local else "gh_guest"
        cookie = SimpleCookie(self.headers.get("Cookie", "")).get(self.cookie_name)
        key = cookie.value if cookie else ""
        actor = (OWNER if s.owner.valid(key) else None) if local else app.access.identify(key, "guest")
        if path == "/api/story" or path.startswith("/api/story/"):
            if not actor:
                return self.send({"error":"Open your invitation again."}, code=401)
            scope = "local" if local else "guest"
            photo = re.fullmatch(r"/api/story/photo/([0-9a-f]{32})", path)
            if (not photo and path != "/api/story") or (post and photo):
                return self.send({"error":"Page not found."}, code=404)
            large = post and int(self.headers.get("Content-Length","0")) > 32768
            lane = "upload" if large else "photo" if photo else "page"
            with story_slot(local, key, lane) as free:
                if not free:
                    return self.send({"error":"World Story is busy. Try again shortly."},code=429)
                try:
                    if photo:
                        data = app.story.photo(actor, scope, key, photo[1])
                        return self.send(data, "image/png", charset=False)
                    body = None
                    if post:
                        self.connection.settimeout(10)
                        limit = 32768
                        if large and (local or app.story.can_upload(actor, key)):
                            limit += story_photos.MAX_URL
                        body = account_portal.request_body(self, "http://" + s.authority, limit=limit)
                    if local and not s.owner.valid(key):
                        raise PermissionError
                    data = app.api(path, actor, body, scope, key)
                    return self.send(data, cookie=key if not local and app.access.renew(key,"guest") else None)
                except PermissionError:
                    return self.send({"error":"This story is private or no longer shared with you."}, code=403)
        body = None
        if post:
            limit = 32768
            if path == "/api/profile-check" and local and actor == OWNER:
                limit = 5700000
                self.connection.settimeout(15)
            body = account_portal.request_body(self, "http://" + s.authority, limit=limit)
            if path == "/api/open" and local:
                session, invite = s.owner.login(body.get("token"))
                response = {"ok": True}
                if invite:
                    try:
                        response["review"] = app.community.offer_invite(invite)
                    except (ValueError, OSError):
                        response["review"] = ""
                return self.send(response, cookie=session)
            if path == "/api/pair" and not local and set(body) == {"token"}:
                token, _ = app.access.redeem(body, "guest")
                return self.send({"owner": False}, cookie=token)
        if not post:
            if path == "/open" and local:
                return self.send((ROOT / "open.html").read_bytes(), "text/html")
            if path == "/play" or (path == "/friends" and not local):
                return self.page(path)
            if path == "/":
                path = "/harbor"
            if path == "/join" or (not actor and path == "/harbor"):
                return self.page("/invite")
        if path == "/api/people" and (not local or actor == OWNER):
            reply = app.accounts.handle("local" if local else "guest", key, body)
            refreshed = reply.session
            if refreshed is None and not local and app.access.renew(key, "guest"):
                refreshed = key
            return self.send(reply.data, cookie=refreshed)
        if not actor:
            return self.send({"error": "Open a fresh invitation."}, code=401)
        export = re.fullmatch(r"/export/([a-f0-9]{64})[.]mrpack", path)
        if export:
            if post or not local or actor != OWNER:
                raise PermissionError
            import workshop
            key = export[1]
            return self.send(workshop.download(app.harbor.root, key), "application/octet-stream",
                             download=f"Game-Harbor-{key[:8]}.mrpack")
        if not post and path in PAGES:
            if not local and path not in GUEST_PAGES:
                raise PermissionError
            return self.page(path)
        if not path.startswith("/api/"):
            return self.send({"error": "Page not found."}, code=404)
        if path == "/api/prepare-minecraft" and local:
            return self.send(prepare_minecraft(body))
        if path == "/api/profile-check":
            if not local or actor != OWNER or not post:
                raise PermissionError
            return self.send(app.community.compare_profile(body))
        if path == "/api/troubleshoot":
            if not local or actor != OWNER:
                raise PermissionError
            from troubleshoot import handle
            return self.send(handle(body if post else None))
        if path == "/api/game-addresses" and local:
            return self.send(remote_games.settings(BASE / "games.json", body))
        if path == "/api/invite" and (not local or not post or body.get("local") is not True):
            raise PermissionError
        if path in ("/api/valheim-host", "/api/dedicated-host", "/api/windows"):
            raise PermissionError
        if (post and getattr(app, "home_paused", False)
                and (path in ("/api/harbor", "/api/invite", "/api/minecraft-versions")
                     or path.endswith("/resume") or path.endswith("/decide") and body.get("approve")
                     or path in ("/api/dedicated", "/api/valheim", "/api/terraria", "/api/packs")
                     and body.get("action") in ("approve", "start", "create", "resume", "upgrade"))):
            raise ValueError("Home sharing is paused. Reconnect or choose a trusted network in Game Harbor Setup.")
        try:
            data = app.api(path, actor, body, "local" if local else "guest", key, peer=self.client_address[0])
        except UnknownRoute:
            return self.send({"error": "Unknown Game Harbor action."}, code=404)
        self.send(data, cookie=key if not local and app.access.renew(key, "guest") else None)


def endpoint(address, network, name, app, owner=None):
    s = ThreadingHTTPServer(address, Handler)
    s.local = owner is not None
    if not hasattr(app, "home_subnet"):
        app.home_subnet = os.environ.get("GAME_HARBOR_SUBNET", "")
    s.network, s.pc, s.app, s.owner = network, name, app, owner
    s.authority = f"{s.server_address[0]}:{s.server_port}"
    return s


def guest_endpoint(net, name, app, port=None):
    """Keep the guest address on the selected home interface."""
    subnet = ipaddress.ip_network(net["subnet"])
    if port is not None:
        return endpoint((net["address"], port), subnet, name, app)
    try:
        return endpoint((net["address"], PORT), subnet, name, app)
    except OSError as err:
        if err.errno != errno.EADDRINUSE:
            raise
    return endpoint((net["address"], ALTERNATE_PORT), subnet, name, app)



# This protocol changes only the scheme of a boof.life invitation. No decoding,
# URL normalization, shell commands, other authorities or extra arguments.
DESKTOP_INVITE = re.compile(
    r"gameharbor://boof\.life/play/#(?:"
    r"v[12]/[a-z2-7]{26}\.play\.boof\.life/1\.12\.2/(?:tekkit-2|hexxit-ii)|"
    r"v2/[a-z2-7]{26}\.play\.boof\.life/[0-9]{1,3}(?:\.[0-9]{1,3}){1,2}/(?:modded|vanilla)|"
    r"v3/[a-z2-7]{26}\.play\.boof\.life/[0-9]{1,3}(?:\.[0-9]{1,3}){1,2}/[a-z2-7]{26})"
)


def review_address():
    # Abstract socket avoids stale files after a crash and Unix path limits.
    return b"\0game-harbor." + hashlib.sha256(os.fsencode(BASE) + str(os.getuid()).encode()).hexdigest().encode()


def same_user(peer):
    credentials = peer.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize("iII"))
    return struct.unpack("iII", credentials)[1] == os.getuid()


def forward_invite(uri):
    try:
        with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as peer:
            peer.settimeout(5)
            peer.connect(review_address())
            if not same_user(peer):
                return False
            peer.sendall(uri.encode("ascii"))
            return peer.recv(1) == b"1"
    except OSError:
        return False


def listen_invites(listener, server):
    while True:
        try:
            peer, _ = listener.accept()
        except OSError:
            return
        with peer, contextlib.suppress(OSError, UnicodeError):
            peer.settimeout(3)
            if same_user(peer):
                uri = peer.recv(161).decode("ascii")
                if DESKTOP_INVITE.fullmatch(uri):
                    open_owner(server, uri)
                    peer.sendall(b"1")


def open_owner(server, invite=""):
    url = "http://" + server.authority + "/open#" + server.owner.issue(invite)
    if not invite:
        print("Your private owner link expires in two minutes. Keep it on this PC.\n" + url, flush=True)
    webbrowser.open(url)


def home_state(app, net):
    # Drop the old address before accepting new launches. Never use a wildcard
    # or silently move the guest server to a different home.
    if not net:
        app.home_paused = True
        app.access.lan = ""
    app.harbor.bind = net["address"] if net else ""
    app.home_subnet = net["subnet"] if net else ""
    if net:
        # Remember only a validated binding for identifying still-running games.
        # A pause keeps their IDs alive, never a connection target.
        app.room_bind = app.harbor.bind
        app.home_paused = False
    os.environ.update(GAME_HARBOR_BIND=app.harbor.bind, GAME_HARBOR_SUBNET=app.home_subnet)


def firewall_ports(app, address):
    """Only local listeners, matched against the ports each launcher allocates."""
    import dedicated_games
    import valheim
    if app.home_paused or app.harbor.bind != address or app.access.lan != f"http://{address}:{app.guest_port}":
        raise ValueError("Home sharing is paused.")
    ports = []
    if app.guest_port in (PORT, ALTERNATE_PORT):
        ports.append(("Game Night and guest invitations", "tcp", app.guest_port))

    def port(endpoint, allowed):
        if isinstance(endpoint, str) and endpoint.startswith(address + ":"):
            text = endpoint[len(address)+1:]
            if re.fullmatch("[1-9][0-9]{3,4}", text) and int(text) in allowed:
                return int(text)

    for room in minecraft_rooms(app.harbor, address):
        # Both ordinary games and Game Night bind to the selected home IP.
        number = port(room["Address"], range(harbor.PORT, 25629))
        if number:
            ports.append(("Minecraft Java", "tcp", number))
    for room in app.terraria.rooms(address):
        number = port(room["Address"], range(7777, 7817))
        if number:
            ports.append(("Terraria", "tcp", number))
    for source in (app.valheim, app.dedicated):
        for row in source.handle(OWNER, OWNER, True, address)["rooms"]:
            if (row.get("location", "local") != "local" or row.get("network") != "lan"
                    or row.get("status") != "running"):
                continue
            if source is app.valheim:
                name, base = "Valheim", valheim.PORT
            elif row.get("game") in dedicated_games.GAMES:
                game = dedicated_games.GAMES[row["game"]]
                name, base = game["name"], game["port"]
            else:
                continue
            number = port(row.get("address"), range(base, base+40, 2))
            if number:
                ports.append((name, "udp", number))
                # Palworld's adjacent port is for Steam queries, not direct joins.
                if source is app.valheim or row.get("game") == "zomboid":
                    ports.append((name, "udp", number+1))
    return ports


def run(settings, invite="", listener=None):
    saved = settings["network"]
    try:
        net = home_network.restore(saved)
    except ValueError:
        net = None
    os.environ.update(GAME_HARBOR_BIND=net["address"] if net else "",
                      GAME_HARBOR_SUBNET=net["subnet"] if net else "")
    # Existing desktop settings from other apps must never opt this profile into remote hosting.
    for key in ("HARBOR_FRIEND_ORIGIN", "HARBOR_ZOMBOID_RELAY", "HARBOR_PALWORLD_RELAY",
                "HARBOR_MINECRAFT_RELAY", "HARBOR_MINECRAFT_PLAYERS"):
        os.environ.pop(key, None)
    remote_games.configure(BASE / "games.json")
    name = settings["name"]
    if not isinstance(name, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9 _-]{0,31}", name):
        raise ValueError("Reopen setup to choose a PC name.")
    app = GameHarbor(HOME)
    app.harbor.nights.settings_path = BASE / "games.json"
    if net and app.harbor.bind != net["address"]:
        raise ValueError("The PC address changed. Run Game Harbor Setup again.")
    home_state(app, net)
    stopped = threading.Event()
    # Closing the terminal sends SIGHUP. Shut down normally so Terraria can save.
    for sig in (signal.SIGTERM, signal.SIGINT, signal.SIGHUP):
        signal.signal(sig, lambda *_: stopped.set())
    with contextlib.ExitStack() as stack:
        local = stack.enter_context(endpoint(("127.0.0.1", 0), ipaddress.ip_network("127.0.0.1/32"), name, app, Owner()))
        app.workshop_port = local.server_port
        guest = None
        servers = [local]
        if net:
            try:
                guest = stack.enter_context(guest_endpoint(net, name, app))
            except OSError:
                home_state(app, None)
            else:
                app.guest_port = guest.server_port
                app.access.lan = "http://" + guest.authority
                servers.append(guest)
        if not guest:
            print("Home sharing paused. Reconnect or close the app and open Game Harbor Setup.", flush=True)
        try:
            provider = DiscordLogin.load()
            if provider:
                app.accounts.links.provider = provider
                servers.append(stack.enter_context(account_portal.endpoint(app.accounts)))
                print("Discord sign-in is enabled for the configured HTTPS proxy.")
        except (ValueError, OSError):
            app.accounts.links.provider = None
            print("Discord sign-in is off. Check discord.json and the local proxy port. Guest invitations still work.")
        for server in servers:
            threading.Thread(target=server.serve_forever, daemon=True).start()
            stack.callback(server.shutdown)
        print("Keep this window open for invitations and Game Night. Press Enter for a fresh owner link.\n"
              "Can’t join at home? Type network to check local game ports, or firewall to review LAN rules.\n"
              "Closing this terminal saves and stops Terraria. Other servers may keep running.\n"
              "Save and stop them in Game Harbor before updating.\n"
              "Press Ctrl+C to close the dashboard.")
        if invite:
            open_owner(local, invite)
        else:
            open_owner(local)
        if listener is not None:
            threading.Thread(target=listen_invites, args=(listener, local), daemon=True).start()
        def reopen():
            for line in sys.stdin:
                if stopped.is_set():
                    break
                if line.strip().casefold() == "network":
                    try:
                        home_network.check_listeners(saved, lambda address: firewall_ports(app, address))
                    except (OSError, ValueError, KeyError, TypeError, sqlite3.Error):
                        print("Check the selected home network and turn on sharing before retrying.", flush=True)
                elif line.strip().casefold() == "firewall":
                    try:
                        home_network.review_firewall(saved, lambda address: firewall_ports(app, address), stopped)
                    except (EOFError, OSError, ValueError, KeyError, TypeError, sqlite3.Error):
                        print("Could not finish the firewall check. Verify your network and running servers.", flush=True)
                elif not line.strip():
                    open_owner(local)
        if sys.stdin.isatty():
            threading.Thread(target=reopen, daemon=True).start()
        while not stopped.wait(10 if guest else 5):
            try:
                current = home_network.restore(saved)
            except ValueError:
                if guest:
                    home_state(app, None)
                    guest.shutdown()
                    guest.server_close()
                    guest = None
                    print("Home sharing paused. Reconnect or close the app and open Game Harbor Setup.", flush=True)
                continue
            if not guest:
                try:
                    guest = stack.enter_context(guest_endpoint(current, name, app, getattr(app, "guest_port", None)))
                except OSError:
                    continue
                home_state(app, current)
                app.guest_port = guest.server_port
                app.access.lan = "http://" + guest.authority
                threading.Thread(target=guest.serve_forever, daemon=True).start()
                stack.callback(guest.shutdown)
            try:
                app.harbor.tick()
            except (OSError, sqlite3.Error):
                print("Game Harbor is busy. Checking the worlds again shortly.")


def main():
    os.umask(0o077)
    invite = ""
    if len(sys.argv) > 1:
        if len(sys.argv) == 3 and sys.argv[1] == "--invite-fd":
            with contextlib.suppress(OSError, ValueError, OverflowError):
                with os.fdopen(int(sys.argv[2]), "rb") as source:
                    invite = source.read(161).decode("ascii")
        if not DESKTOP_INVITE.fullmatch(invite):
            print("Invalid invitation. Copy the full private link and choose Join game → Paste invite link.")
            return
    integrations.load()
    try:
        with (BASE / ".lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            settings = json.loads((BASE / "settings.json").read_text())
            if settings.get("release") != ROOT.name:
                raise ValueError("Reopen Game Harbor from your apps menu.")
            with socket.socket(socket.AF_UNIX, socket.SOCK_SEQPACKET) as listener:
                try:
                    listener.bind(review_address())
                    listener.listen(4)
                except OSError:
                    run(settings, invite)
                else:
                    run(settings, invite, listener)
    except BlockingIOError:
        if invite:
            if forward_invite(invite):
                return
            print("Could not forward the invite. Choose Join game → Paste invite link.")
        print("Game Harbor is already open. Press Enter in its terminal to reopen the dashboard.")
    except (ValueError, OSError, KeyError, TypeError) as err:
        print(str(err) if type(err) is ValueError else "Unable to open the saved network. Check your connection and ports 8798 and 8808, then reopen setup.")
    else:
        return
    if sys.stdin.isatty():
        input("Press Enter to close.")

if __name__ == "__main__":
    main()
