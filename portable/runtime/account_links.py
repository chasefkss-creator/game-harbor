"""Short-lived browser handoffs for the optional HTTPS account service.

The HTTPS cookie and the home-network cookie never authenticate each other's
requests. A handoff also requires a separate code shown on the source page.
Called with the pairing lock held, except for Discord's network callback.
"""
from dataclasses import dataclass
from hashlib import sha256
import re
import secrets
import time


@dataclass
class Reply:
    data: dict
    session: str | None = None
    nonce: str | None = None


def ok(message="", **options):
    return Reply(dict(ok=True, message=message), **options)


def digest(value):
    return sha256(value.encode()).hexdigest()


def roots(access):
    return [(k, d) for k, d in access.devices.items()
            if d["scope"] == "guest" and "parent" not in d]


def locate(access, member):
    return next(((k, d) for k, d in roots(access) if d["id"] == member), ("", None))


@dataclass
class Transfer:
    expires: float
    member: str
    purpose: str
    source: str
    code: str
    tries: int = 5


class AccountLinks:
    def __init__(self, access):
        self.access = access
        self.provider = None
        self.sessions = {}
        self.transfers = {}

    def expire(self):
        now = time.monotonic()
        self.sessions = {k:v for k,v in self.sessions.items() if v[0] > now}
        self.transfers = {k:v for k,v in self.transfers.items() if v.expires > now}

    def end(self, member):
        self.sessions = {k:v for k,v in self.sessions.items() if v[1] != member}
        self.transfers = {k:v for k,v in self.transfers.items() if v.member != member}

    def identity(self, cookie):
        self.expire()
        session = self.sessions.get(digest(cookie))
        if session:
            token, device = locate(self.access, session[1])
            if device and "profile" in device:
                return token, device
        return "", None

    def _login(self, member):
        self.end(member)
        key = secrets.token_urlsafe(32)
        self.sessions[digest(key)] = (time.monotonic() + 900, member)
        return ok(session=key, nonce="")

    def transfer(self, purpose, key, device):
        self.expire()
        if ((purpose != "move" and not self.provider) or not self.access.lan
                or not device or "profile" not in device):
            raise PermissionError
        if purpose == "home" and not device["profile"].get("discordId"):
            raise ValueError("Link Discord before continuing at home.")
        member = device["id"]
        target = self.provider.origin if purpose == "connect" else self.access.lan
        ticket = secrets.token_urlsafe(32)
        code = f"{secrets.randbelow(1000000):06d}"
        self.transfers = {k:v for k,v in self.transfers.items() if v.member != member}
        self.transfers[digest(ticket)] = Transfer(time.monotonic()+120, member, purpose,
                                                  digest(key), digest(ticket + code))
        return Reply(dict(url=target + "/friends#connect=" + ticket, name=device["actor"], code=code))

    def accept(self, remote, current, ticket, code):
        self.expire()
        error = "Incorrect or expired code. Try again within two minutes or get a new code."
        if not isinstance(ticket, str) or not re.fullmatch(r"[A-Za-z0-9_-]{43}", ticket):
            raise ValueError(error)
        entry = self.transfers.get(digest(ticket))
        if not entry or (entry.purpose == "connect") != remote:
            raise ValueError(error)
        entry.tries -= 1
        if not entry.tries:
            self.transfers.pop(digest(ticket))
        if (not isinstance(code, str) or not re.fullmatch("[0-9]{6}", code)
                or not secrets.compare_digest(entry.code, digest(ticket + code))):
            raise ValueError(error)
        self.transfers.pop(digest(ticket), None)
        old, device = locate(self.access, entry.member)
        if not device or "profile" not in device:
            raise ValueError(error)
        if current and current["id"] != entry.member:
            raise ValueError("Sign out of this account before switching to another one.")
        if entry.purpose != "home":
            if entry.source != digest(old) or not self.access.identify(old, "guest"):
                raise ValueError(error)
            if remote:
                return self._login(entry.member)
        else:
            session = self.sessions.get(entry.source)
            if not session or session[1] != entry.member or not device["profile"].get("discordId"):
                raise ValueError(error)
        key = self.access.update(old, device, rotate=True)
        self.access.pending = {k:v for k,v in self.access.pending.items() if v[3] != entry.member}
        self.end(entry.member)
        return ok(session=key)

    def portal(self, key, nonce, token, device, body):
        """Only invoked on the optional HTTPS origin. No game or host methods here."""
        action = body.get("action")
        fields = set(body) - {"action"}
        provider = self.provider
        binding = digest(key) if device else ""
        if not fields and action == "discord":
            if device and device["profile"].get("discordId"):
                raise ValueError("Unlink the previous Discord account at home first.")
            url, proof = provider.begin(binding)
            return Reply(dict(url=url), nonce=proof)
        if not fields and action == "cancel":
            provider.cancel(nonce)
            return ok(nonce="")
        if action == "confirm" and fields == {"confirmation"}:
            ident, name = provider.confirm(nonce, binding, body["confirmation"])
            linked = next((d for _, d in roots(self.access)
                           if d.get("profile", {}).get("discordId") == ident), None)
            if device:
                if linked or device["profile"].get("discordId"):
                    raise ValueError("That account is already linked. Check your profile at home.")
                profile = dict(device["profile"], discordId=ident, discord=name)
                self.access.update(token, dict(device, profile=profile))
                return self._login(device["id"])
            if not linked:
                raise ValueError("Link Discord from your invited Game Harbor profile at home first.")
            return self._login(linked["id"])
        if not fields and action == "logout":
            provider.cancel(nonce)
            if device:
                self.end(device["id"])
            return ok(session="", nonce="")
        if not fields and action == "home":
            return self.transfer("home", key, device)
        raise PermissionError
