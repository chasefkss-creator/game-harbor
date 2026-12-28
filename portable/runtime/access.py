"""Pairing for the owner's phones and invited guests. Only the service that owns pairing.json may use this."""
import json
import os
import secrets
import tempfile
import threading
import time

DOMAIN = "localhost"
PUBLIC = ""
OWNER = "Host"
MAX_AGE = 30 * 86400


def write(path, text):
    with tempfile.NamedTemporaryFile(dir=path.parent, mode="w", delete=False) as f:
        f.write(text)
        f.flush()
        os.fsync(f.fileno())
    os.replace(f.name, path)


class Access:
    def __init__(self, home):
        self.path = home/"pairing.json"
        self.lock = threading.RLock()
        self.code = None
        self.pending = {}
        self.downloads = {}
        self.devices = json.loads(self.path.read_text()) if self.path.exists() else {}
        self.lan = ""

    def save(self):
        write(self.path, json.dumps(self.devices))

    def pair_code(self):
        with self.lock:
            code = f"{secrets.randbelow(100000000):08d}"
            self.code = [code, time.time()+300, 5]
            return dict(code=code)

    def invite(self, name, local):
        if not isinstance(name, str) or not 1 <= len(name.strip()) <= 35 or not name.isprintable():
            raise ValueError("Enter a short name for this player.")
        name = name.strip()
        with self.lock:
            if name.casefold() == OWNER.casefold() or any(d["actor"].casefold()==name.casefold() for d in self.devices.values()):
                raise ValueError("Pick a new name for this guest. For a returning guest, choose Invite back under Past guests.")
            return self._link(name, local)

    def _away(self):
        # Guests without a current pairing. Their worlds belong to the reserved ID.
        return {d["id"]:d for d in self.devices.values()
                if d["actor"]!=OWNER and "parent" not in d and d["expires"]<=time.time()}

    def invite_back(self, ident, local):
        """The owner picks a past guest, who gets back the same ID and worlds."""
        with self.lock:
            guest = self._away().get(ident) if isinstance(ident, str) else None
            if not guest:
                raise ValueError("Choose a guest from Past guests.")
            return self._link(guest["actor"], local, ident)

    def _link(self, name, local, ident=None):
        if not local or not self.lan:
            raise ValueError("Home network invites are unavailable.")
        self.pending = {k:v for k,v in self.pending.items() if v[1]>time.time() and v[0].casefold()!=name.casefold()}
        key = secrets.token_urlsafe(32)
        self.pending[key] = (name, time.time()+900, local, ident)
        return dict(link=(self.lan if local else PUBLIC)+"/join#"+key)

    def issue(self, actor, scope, *, browser=None, ident=None):
        with self.lock:
            token = secrets.token_urlsafe(32)
            # A returning guest's new pairing replaces the old one.
            self.devices = {k:d for k,d in self.devices.items()
                            if (d["actor"]!=OWNER or d["expires"]>time.time()) and d["id"]!=ident}
            self.devices[token] = dict(actor=actor, scope=scope, id=ident or secrets.token_hex(8), expires=int(time.time())+MAX_AGE)
            if browser:
                self.devices[token].update(parent=browser["id"],expires=browser["expires"])
            self.save()
            return token

    def redeem(self, data, scope):
        with self.lock:
            actor = ident = None
            if scope == "remote" and self.code and self.code[1] > time.time() and self.code[2] > 0:
                if "code" in data:
                    self.code[2] -= 1
                    if data.get("code") == self.code[0]:
                        actor = OWNER
                        self.code = None
            token = data.get("token")
            if scope=="guest" and isinstance(token,str) and token in self.downloads:
                parent, deadline = self.downloads.pop(token)
                actor = self.identify(parent,scope)
                if not actor or deadline <= time.time():
                    raise ValueError("Download a fresh installer in Game Harbor.")
                return self.issue(actor,scope,browser=self.devices[parent]),actor
            if isinstance(token, str) and token in self.pending:
                name, expires, local, back = self.pending[token]
                if expires > time.time() and scope == ("guest" if local else "remote"):
                    actor, ident = name, back
                    del self.pending[token]
            if actor is None:
                raise ValueError("Invalid or expired pairing. Get a fresh code or invitation.")
            return self.issue(actor, scope, ident=ident), actor

    def identify(self, token, scope):
        with self.lock:
            d = self.devices.get(token)
            if d and d["scope"] == scope and d["expires"] > time.time():
                if scope != "guest" or d["actor"] != OWNER:
                    return d["actor"]

    def renew(self, token, scope):
        """Keep an active guest paired. At most once a day, so ordinary polling does not write."""
        with self.lock:
            actor = self.identify(token, scope)
            if not actor or actor == OWNER or self.devices[token]["expires"] > time.time()+MAX_AGE-86400:
                return False
            self.devices[token]["expires"] = int(time.time())+MAX_AGE
            self.save()
            return True

    def listing(self, scope, current):
        with self.lock:
            return dict(local=scope=="local", lan=bool(self.lan), address=PUBLIC,
                        devices=[dict(d,current=k==current) for k,d in self.devices.items()
                                 if d["expires"] > time.time() and d["scope"]!="local"],
                        away=[dict(id=k,actor=d["actor"],revoked=not d["expires"]) for k,d in self._away().items()])

    def revoke(self, ident):
        with self.lock:
            for token, d in list(self.devices.items()):
                if d["id"] == ident and d["scope"]!="local":
                    # Reserve this identity so future guests cannot inherit old worlds.
                    self.devices[token]["expires"] = 0
                    for session in self.devices.values():
                        if session.get("parent")==ident:
                            session["expires"]=0
                    self.save()
                    return dict(ok=True)
            raise ValueError("Device is no longer paired.")
