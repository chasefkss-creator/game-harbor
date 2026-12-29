"""Game Harbor Troubleshooter, an independent, offline desktop tool."""
from __future__ import annotations
from contextlib import contextmanager
import json
import tempfile
import os
from pathlib import Path
import secrets
import sqlite3
import subprocess
import sys
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

ROOT = Path(__file__).resolve().parent
sys.path.insert(0, str(ROOT))
import engine

FILES = {"/": ("index.html", "text/html"), "/app.js": ("app.js", "text/javascript"),
         "/app.css": ("app.css", "text/css"), "/beacon.svg": ("beacon.svg", "image/svg+xml")}


def act(book, request, initial):
    if not isinstance(request, dict):
        raise ValueError()
    op = request.get("op")
    if op == "open":
        return dict(games=book.games, initial=initial, logging=book.active_logs())
    if op == "logging":
        book.settings(request.get("value"))
        return dict(logging=book.active_logs())
    if op == "forget":
        book.clear()
        return {}
    game = request.get("game")
    if not isinstance(game, str) or game not in book.games:
        raise ValueError()
    if op == "start":
        book.start(game)
    elif op == "cancel":
        book.pending.pop(game, None)
    elif op == "finish":
        book.finish(game, request.get("worked"))
    elif op == "clear":
        book.clear(game)
    elif op != "review":
        raise ValueError()
    return dict(history=book.history(game), pending=game in book.pending)


def application(book, initial):
    assets = {route:(mime, (ROOT / path).read_bytes()) for route, (path, mime) in FILES.items()}

    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def setup(self):
            self.request.settimeout(3)
            super().setup()

        def reply(self, data, mime="application/json", code=200):
            body = data if isinstance(data, bytes) else json.dumps(data).encode()
            self.send_response(code)
            self.send_header("Content-Type", mime + "; charset=utf-8")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("X-Content-Type-Options", "nosniff")
            self.send_header("Content-Security-Policy",
                             "default-src 'self'; object-src 'none'; base-uri 'none'; "
                             "frame-ancestors 'none'; form-action 'none'")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            if self.headers.get("Host") != self.server.address or self.path not in assets:
                return self.reply({}, code=404)
            mime, body = assets[self.path]
            self.reply(body, mime)

        def do_POST(self):
            if (self.path != "/check" or self.headers.get("Host") != self.server.address
                    or self.headers.get("Origin") != "http://" + self.server.address
                    or self.headers.get("Content-Type") != "application/json"
                    or not secrets.compare_digest(self.headers.get("X-Check", "").encode(), self.server.token.encode())):
                return self.reply({}, code=403)
            try:
                count = int(self.headers.get("Content-Length", 0))
                if count < 1 or count > 512:
                    raise ValueError()
                data = json.loads(self.rfile.read(count))
                if data == {"op":"exit"}:
                    self.server.running = False
                    return self.reply({})
                self.server.claimed = True
                self.server.last = time.monotonic()
                if data == {"op":"alive"}:
                    return self.reply({})
                result = act(book, data, initial)
            except (*engine.READ_ERRORS, sqlite3.Error):
                return self.reply({"error":"Couldn’t read this game or its history. Reopen the helper to refresh."}, code=400)
            self.reply(result)

    server = HTTPServer(("127.0.0.1", 0), Handler)
    server.address = "127.0.0.1:" + str(server.server_port)
    server.token = secrets.token_urlsafe(32)
    server.running = True
    server.claimed = False
    server.last = time.monotonic()
    server.timeout = 1
    return server


@contextmanager
def launch_page(server, home):
    """Only expose a temporary file URI to the opener's process list."""
    state = home / ".local/state/game-harbor-troubleshooter"
    with tempfile.TemporaryDirectory(dir=state) as folder:
        page = Path(folder) / "launch.html"
        # Both address and token are generated locally using URL-safe characters.
        link = "http://" + server.address + "/#" + server.token
        with os.fdopen(os.open(page, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600), "w") as output:
            output.write('<!doctype html><meta name="referrer" content="no-referrer">'
                         '<meta http-equiv="refresh" content="0;url=' + link + '">')
        yield page


def main(args):
    if args == ["--protocol"]:
        if not all((ROOT / name).is_file() for name, _ in FILES.values()):
            return 2
        print("1")
        return 0
    req = {}
    if args:
        if len(args) != 2 or args[0] not in ("--request", "--check"):
            return 2
        try:
            req = engine.parse_request(args[1])
        except (ValueError, RecursionError):
            print("Unsupported local request.", file=sys.stderr)
            return 2
    home = Path.home()
    game = req.get("gameId", "")
    if args and args[0] == "--check":
        if game not in engine.discover(home):
            print('{"available":false}')
            return 3
        facts, _ = engine.info(home, game)
        print(json.dumps(dict(available=True, **facts)))
        return 0

    os.umask(0o077)
    book = engine.Logbook(home)
    with application(book, game) as server, launch_page(server, home) as page:
        browser = subprocess.Popen(["/usr/bin/xdg-open", page.as_uri()], stdin=subprocess.DEVNULL,
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        while server.running and time.monotonic() - server.last < 240:
            if browser.poll() and not server.claimed:
                print("Open the helper from the graphical desktop.", file=sys.stderr)
                return 1
            server.handle_request()
            if page and server.claimed:
                page.unlink(missing_ok=True)
                page = None
    book.db.close()
    return 0


if __name__ == "__main__":
    try:
        sys.exit(main(sys.argv[1:]))
    except (*engine.READ_ERRORS, sqlite3.Error):
        print("Cannot open the local helper. Check that the files are installed and your home folder is writable.", file=sys.stderr)
        sys.exit(1)
