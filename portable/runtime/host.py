"""Standalone Game Harbor. One owner browser on loopback, paired guests on the selected LAN."""
import contextlib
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
import sqlite3
import sys
import threading
import time
from urllib.parse import urlsplit
import webbrowser

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import integrations  # Remove optional provider key from the child process environment.
from access import OWNER, MAX_AGE, write
from app import GameHarbor, HOME, PAGES, GUEST_PAGES, UnknownRoute
import harbor
import home_network
import minecraft_versions
import remote_games
from web import Page

PORT = 8798
BASE = HOME.parent
PREPARE = threading.Lock()


class Owner:
    def __init__(self):
        self.lock = threading.Lock()
        self.secret = self.session = ""
        self.expires = 0

    def issue(self):
        with self.lock:
            self.secret = secrets.token_urlsafe(32)
            self.expires = time.monotonic() + 120
            return self.secret

    def redeem(self, token):
        with self.lock:
            if (not self.secret or time.monotonic() >= self.expires or not isinstance(token, str)
                    or not secrets.compare_digest(token.encode(), self.secret.encode())):
                raise ValueError("This link expired. Press Enter in the host window for a new one.")
            self.secret = ""
            self.session = secrets.token_urlsafe(32)
            return self.session

    def valid(self, key):
        return bool(self.session and secrets.compare_digest(key.encode(), self.session.encode()))


def prepare_minecraft(body):
    if body is None:
        return dict(java=os.access(harbor.JAVA, os.X_OK), version=harbor.VERSION,
                    ready=not harbor._requirements(os.environ.get("GAME_HARBOR_BIND", "")))
    if set(body) != {"accept"} or body["accept"] is not True:
        raise ValueError("Read and accept the Minecraft EULA before setting up the server.")
    if not os.access(harbor.JAVA, os.X_OK):
        raise ValueError("Install OpenJDK 21 first, then reopen Game Harbor.")
    with PREPARE:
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
        if cookie:
            lifetime = "" if self.server.local else f" Max-Age={MAX_AGE};"
            self.send_header("Set-Cookie", f"{self.cookie_name}={cookie};{lifetime} Path=/; HttpOnly; SameSite=Strict")

    def page(self, path):
        s = self.server
        data = PAGES[path].read_bytes()
        if path.endswith(".js"):
            return self.send(data, "text/javascript")
        data = data.replace(b"__PC_NAME__", escape(s.pc).encode()).replace(
            b"__HOME_ADDRESS__", s.app.harbor.bind.encode())
        return self.send(data.replace(b"__HOME_SUBNET__", str(s.app.home_subnet).encode()), "text/html")

    def serve(self, post):
        s = self.server
        app = s.app
        local = s.local
        if self.headers.get_all("Host") != [s.authority] or ipaddress.ip_address(self.client_address[0]) not in s.network:
            raise PermissionError
        if self.headers.get("Sec-Fetch-Site") == "cross-site" and self.headers.get("Sec-Fetch-Mode") != "navigate":
            raise PermissionError
        path = urlsplit(self.path).path
        self.cookie_name = "gh_owner" if local else "gh_guest"
        cookie = SimpleCookie(self.headers.get("Cookie", "")).get(self.cookie_name)
        key = cookie.value if cookie else ""
        actor = (OWNER if s.owner.valid(key) else None) if local else app.access.identify(key, "guest")
        body = None
        if post:
            if self.headers.get_all("Origin") != ["http://" + s.authority] or self.headers.get_content_type() != "application/json":
                raise PermissionError
            length = int(self.headers.get("Content-Length", "0"))
            if not 1 <= length <= 32768:
                raise ValueError("Invalid request size.")
            body = json.loads(self.rfile.read(length))
            if not isinstance(body, dict):
                raise ValueError("Expected an object.")
            if path == "/api/open" and local:
                return self.send({"ok": True}, cookie=s.owner.redeem(body.get("token")))
            if path == "/api/pair" and not local and set(body) == {"token"}:
                token, _ = app.access.redeem(body, "guest")
                return self.send({"owner": False}, cookie=token)
        if not post:
            if path == "/open" and local:
                return self.send((ROOT / "open.html").read_bytes(), "text/html")
            if path == "/play":
                return self.page(path)
            if path == "/":
                path = "/harbor"
            if path == "/join" or (not actor and path == "/harbor"):
                return self.page("/invite")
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
        if path == "/api/game-addresses" and local:
            return self.send(remote_games.settings(BASE / "games.json", body))
        if path == "/api/invite" and (not local or not post or body.get("local") is not True):
            raise PermissionError
        if path in ("/api/valheim-host", "/api/dedicated-host", "/api/windows"):
            raise PermissionError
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


def open_owner(server):
    url = "http://" + server.authority + "/open#" + server.owner.issue()
    print("Your private owner link expires in two minutes. Keep it on this PC.\n" + url, flush=True)
    webbrowser.open(url)


def run(settings):
    net = home_network.restore(settings["network"])
    os.environ.update(GAME_HARBOR_BIND=net["address"], GAME_HARBOR_SUBNET=net["subnet"])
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
    if app.harbor.bind != net["address"]:
        raise ValueError("The PC address changed. Run setup again.")
    stopped = threading.Event()
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, lambda *_: stopped.set())
    with contextlib.ExitStack() as stack:
        local = stack.enter_context(endpoint(("127.0.0.1", 0), ipaddress.ip_network("127.0.0.1/32"), name, app, Owner()))
        guest = stack.enter_context(endpoint((net["address"], PORT), ipaddress.ip_network(net["subnet"]), name, app))
        app.access.lan = "http://" + guest.authority
        for server in (local, guest):
            threading.Thread(target=server.serve_forever, daemon=True).start()
            stack.callback(server.shutdown)
        print("Keep this window open for invitations and Game Night. Press Enter for a fresh owner link.\n"
              "Closing the dashboard leaves active worlds running. Save and stop them in Game Harbor before updating.\n"
              "Press Ctrl+C to close the dashboard.")
        open_owner(local)
        def reopen():
            for _ in sys.stdin:
                if stopped.is_set():
                    break
                open_owner(local)
        if sys.stdin.isatty():
            threading.Thread(target=reopen, daemon=True).start()
        while not stopped.wait(10):
            try:
                home_network.restore(net)
            except ValueError:
                # Close LAN access while disconnected. Never follow a changed network.
                guest.shutdown()
                guest.server_close()
                app.access.lan = ""
                print("Home network interrupted. The local dashboard stays open. Reconnecting…", flush=True)
                while True:
                    if stopped.wait(5):
                        return
                    try:
                        home_network.restore(net)
                        guest = stack.enter_context(endpoint((net["address"], PORT), ipaddress.ip_network(net["subnet"]), name, app))
                    except ValueError:
                        if any(link["interface"] == net["interface"] and link["id"] != net["id"]
                               for link in home_network.discover()):
                            raise ValueError("Your network changed. Reopen Game Harbor Setup to select it again.") from None
                        continue
                    except OSError:
                        continue
                    app.access.lan = "http://" + guest.authority
                    threading.Thread(target=guest.serve_forever, daemon=True).start()
                    stack.callback(guest.shutdown)
                    break
            try:
                app.harbor.tick()
            except (OSError, sqlite3.Error):
                print("Game Harbor is busy. Checking the worlds again shortly.")


def main():
    os.umask(0o077)
    integrations.load()
    try:
        with (BASE / ".lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            settings = json.loads((BASE / "settings.json").read_text())
            if settings.get("release") != ROOT.name:
                raise ValueError("Reopen Game Harbor from your apps menu.")
            run(settings)
    except BlockingIOError:
        print("Game Harbor is already open. Press Enter in its terminal to reopen the dashboard.")
    except (ValueError, OSError, KeyError, TypeError) as err:
        print(str(err) if type(err) is ValueError else "Unable to open the saved network. Check your connection and port 8798, then reopen setup.")
    else:
        return
    if sys.stdin.isatty():
        input("Press Enter to close.")

if __name__ == "__main__":
    main()
