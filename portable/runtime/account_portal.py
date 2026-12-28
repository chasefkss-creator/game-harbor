"""Narrow optional HTTPS proxy target. Never delegate requests to the host router."""
from http.cookies import SimpleCookie
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
from urllib.parse import urlsplit

from web import Page


def request_body(request, origin, *, limit=32768):
    headers = request.headers
    if (headers.get_all("Origin") != [origin] or headers.get_content_type() != "application/json"
            or headers.get("Transfer-Encoding") or len(headers.get_all("Content-Length", [])) != 1):
        raise PermissionError
    length = int(headers["Content-Length"])
    if not 1 <= length <= limit:
        raise ValueError("Invalid request size.")
    try:
        body = json.loads(request.rfile.read(length))
    except (ValueError, RecursionError):
        raise ValueError("Invalid JSON.") from None
    if not isinstance(body, dict):
        raise ValueError("Expected an object.")
    return body


class Portal(Page):
    def identity_headers(self, cookie=None):
        if cookie is None:
            return
        for name, value, age, same in (("gh_profile", cookie.session, 900, "Strict"),
                                       ("gh_discord", cookie.nonce, 300, "Lax")):
            if value is not None:
                self.send_header("Set-Cookie", f"__Host-{name}={value}; Secure; HttpOnly; "
                                 f"SameSite={same}; Path=/; Max-Age={age if value else 0}")

    def serve(self, post):
        accounts = self.server.accounts
        provider = accounts.links.provider
        if (not provider or self.client_address[0] != "127.0.0.1"
                or self.headers.get_all("Host") != [provider.origin[8:]]
                or self.headers.get_all("X-Forwarded-Proto") != ["https"]):
            raise PermissionError
        uri = urlsplit(self.path)
        cookies = SimpleCookie(self.headers.get("Cookie", ""))
        session = cookies.get("__Host-gh_profile")
        proof = cookies.get("__Host-gh_discord")
        nonce = proof.value if proof else ""
        if not post and uri.path == "/discord/callback":
            try:
                provider.callback(uri.query, nonce)
            except ValueError:
                return self.send('<!doctype html><meta charset="utf-8"><title>Game Harbor</title>'
                                 '<p>Sign-in expired or was cancelled. <a href="/friends">Return to Friends</a></p>',
                                 "text/html", 400)
            # Lose the query before showing a confirmation screen. Never reflect a return URL.
            self.send_response(303)
            self.send_header("Location", "/friends")
            self.send_header("Referrer-Policy", "no-referrer")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
        if not post and uri.path in ("/", "/friends"):
            return self.send(self.server.page, "text/html")
        if uri.path != "/api/people":
            return self.send(dict(error="Page not found."), code=404)
        body = request_body(self, provider.origin) if post else None
        reply = accounts.handle("portal", session.value if session else "", body, nonce)
        self.send(reply.data, cookie=reply)


def endpoint(accounts, port=8799):
    if not accounts.links.provider:
        raise ValueError("Configure Discord sign-in first.")
    page = (Path(__file__).resolve().parent / "web" / "people.html").read_bytes()
    server = ThreadingHTTPServer(("127.0.0.1", port), Portal)
    server.accounts, server.page = accounts, page
    return server
