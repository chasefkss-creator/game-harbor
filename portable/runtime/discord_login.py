"""Optional Discord identity check for invited guests on the HTTPS friends host.

The host owns guest sessions and all account decisions. An OAuth callback can
only stage a choice for that browser. It never issues a Harbor session.
"""
from base64 import urlsafe_b64encode
from dataclasses import dataclass
from hashlib import sha256
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import stat
import threading
import time
from urllib.parse import parse_qs, urlencode

from friend_games import public_name
import prism


ISSUER = "https://discord.com"
CALLBACK = "/discord/callback"
LIFETIME = 300
MAX_FLOWS = 128
EXPIRED = "This sign-in expired or changed. Start again in the same browser."
UNAVAILABLE = "Discord couldn't verify your account. Try again or ask for a new invitation."
CONFIG_ERROR = "Check the origin, client ID and permissions in the Game Harbor discord.json settings."


def _id(value):
    return (isinstance(value, str) and re.fullmatch(r"[1-9][0-9]{0,19}", value)
            and int(value) < 2**64)


def _request(path, origin, *, form=None, bearer=None):
    """Fixed TLS peer and endpoints. Refuse redirects and never log provider responses."""
    headers = {"User-Agent": f"DiscordBot ({origin}, 0.1) GameHarbor",
               "Accept": "application/json", "Accept-Encoding": "identity"}
    if form is not None:
        headers["Content-Type"] = "application/x-www-form-urlencoded"
    if bearer is not None:
        headers["Authorization"] = "Bearer " + bearer
    conn = http.client.HTTPSConnection("discord.com", timeout=6)
    try:
        conn.request("POST" if form else "GET", "/api/v10/" + path,
                     body=urlencode(form) if form else None, headers=headers)
        response = conn.getresponse()
        if response.status != 200:
            raise ValueError
        data = response.read(65537)
        if len(data) > 65536:
            raise ValueError
        result = json.loads(data)
        if not isinstance(result, dict):
            raise ValueError
        return result
    finally:
        conn.close()


def _identity(client_id, redirect_uri, code, verifier):
    try:
        origin = redirect_uri.removesuffix(CALLBACK)
        tokens = _request("oauth2/token", origin, form=dict(
            grant_type="authorization_code", code=code, client_id=client_id,
            redirect_uri=redirect_uri, code_verifier=verifier))
        bearer = tokens.get("access_token")
        if (str(tokens.get("token_type")).lower() != "bearer" or tokens.get("scope") != "identify"
                or not isinstance(bearer, str) or not re.fullmatch(r"[-a-zA-Z0-9._~+/]{1,2048}=*", bearer)):
            raise ValueError
        profile = _request("users/@me", origin, bearer=bearer)
        ident, name = profile.get("id"), profile.get("username")
        if (not _id(ident) or profile.get("bot") or profile.get("system") or not isinstance(name, str)
                or not 1 <= len(name) <= 64 or not name.isprintable() or not name.strip()):
            raise ValueError
        return ident, name
    except (OSError, http.client.HTTPException, ValueError, RecursionError):
        raise ValueError(UNAVAILABLE) from None


@dataclass(repr=False)
class _Flow:
    expires: float
    member: str
    state: str
    verifier: str
    ident: str = ""
    name: str = ""
    confirmation: str = ""


class DiscordLogin:
    def __init__(self, origin, client_id):
        if (not isinstance(origin, str) or not origin.startswith("https://")
                or not public_name(origin[8:]) or not _id(client_id)):
            raise ValueError(CONFIG_ERROR)
        self.origin, self.client_id = origin, client_id
        self.redirect_uri = origin + CALLBACK
        self.lock = threading.Lock()
        self.flows = {}
        self.exchanges = threading.BoundedSemaphore(4)

    @classmethod
    def load(cls):
        """Called explicitly at startup. No secret, environment setting or public default."""
        try:
            with prism._directory(Path.home() / ".config/game-harbor") as directory:
                raw, info = prism._read(directory, "discord.json", 2048)
                if (stat.S_IMODE(os.fstat(directory).st_mode) != 0o700
                        or stat.S_IMODE(info.st_mode) != 0o600):
                    raise ValueError
            settings = json.loads(raw)
            if not isinstance(settings, dict) or set(settings) != {"origin", "client_id"}:
                raise ValueError
            return cls(**settings)
        except FileNotFoundError:
            return None
        except (OSError, ValueError, RecursionError):
            raise ValueError(CONFIG_ERROR) from None

    def _expire(self):
        now = time.monotonic()
        for nonce, entry in list(self.flows.items()):
            if entry.expires <= now:
                del self.flows[nonce]

    def begin(self, member=""):
        """Bind to the server-selected profile, or the signed-out browser for sign-in."""
        if not isinstance(member, str):
            raise ValueError(EXPIRED)
        nonce, state, verifier = (secrets.token_urlsafe(32) for _ in range(3))
        challenge = urlsafe_b64encode(sha256(verifier.encode("ascii")).digest()).rstrip(b"=").decode("ascii")
        with self.lock:
            self._expire()
            if (len(self.flows) >= MAX_FLOWS or nonce in self.flows or len({nonce, state, verifier}) != 3
                    or any(entry.state == state for entry in self.flows.values())):
                raise ValueError("Discord sign-in is busy. Please try again in a few minutes.")
            self.flows[nonce] = _Flow(time.monotonic() + LIFETIME, member, state, verifier)
        url = ISSUER + "/oauth2/authorize?" + urlencode(dict(
            response_type="code", scope="identify", prompt="consent", client_id=self.client_id,
            redirect_uri=self.redirect_uri, state=state, code_challenge=challenge, code_challenge_method="S256"))
        return url, nonce

    def callback(self, query, cookie_nonce):
        """Consume a matching state once. Do provider I/O outside the lock."""
        if not isinstance(query, str) or len(query) > 4096 or not isinstance(cookie_nonce, str):
            raise ValueError(EXPIRED)
        try:
            params = parse_qs(query, keep_blank_values=True, strict_parsing=True, max_num_fields=12)
        except ValueError:
            raise ValueError(EXPIRED) from None
        with self.lock:
            self._expire()
            flow = self.flows.get(cookie_nonce)
            if not flow or not flow.state or params.get("state") != [flow.state]:
                raise ValueError(EXPIRED)
            # Reserve a single exchange. Cancellation can still remove the flow while we wait.
            verifier = flow.verifier
            flow.state = flow.verifier = ""
            codes = params.get("code", [])
            if ("error" in params or params.get("iss") != [ISSUER] or len(codes) != 1
                    or not re.fullmatch(r"[A-Za-z0-9._~-]{1,512}", codes[0])):
                del self.flows[cookie_nonce]
                raise ValueError("Discord sign-in was cancelled or invalid. Please try again.")
            if not self.exchanges.acquire(blocking=False):
                del self.flows[cookie_nonce]
                raise ValueError(UNAVAILABLE)
        try:
            ident, name = _identity(self.client_id, self.redirect_uri, codes[0], verifier)
            with self.lock:
                if self.flows.get(cookie_nonce) is not flow or flow.expires <= time.monotonic():
                    raise ValueError(EXPIRED)
                flow.ident, flow.name, flow.confirmation = ident, name, secrets.token_urlsafe(32)
        finally:
            self.exchanges.release()
            with self.lock:
                if self.flows.get(cookie_nonce) is flow and not flow.ident:
                    del self.flows[cookie_nonce]

    def cancel(self, cookie_nonce):
        with self.lock:
            self.flows.pop(cookie_nonce, None)

    def pending_id(self, cookie_nonce):
        """Server-side lookup only. A pending identity confers no account privileges."""
        with self.lock:
            self._expire()
            item = self.flows.get(cookie_nonce)
            return item.ident if item and item.ident else None

    def preview(self, cookie_nonce):
        """Show the identity before linking or signing in. Keep the stable ID on the server."""
        with self.lock:
            self._expire()
            item = self.flows.get(cookie_nonce)
            if item and item.ident:
                return dict(name=item.name, link=bool(item.member), confirmation=item.confirmation)
            return None

    def confirm(self, cookie_nonce, member, confirmation):
        """Reject changed sessions and stale tabs. The caller rechecks revocation before granting access."""
        with self.lock:
            self._expire()
            item = self.flows.pop(cookie_nonce, None)
            if not item or not item.ident or item.member != member or item.confirmation != confirmation:
                raise ValueError(EXPIRED)
            return item.ident, item.name
