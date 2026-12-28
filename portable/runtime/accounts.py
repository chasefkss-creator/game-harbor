"""Optional saved profiles inside one Harbor. Access.lock protects session and account changes.

An account is an upgrade to an invited browser, never an owner or game login.
Only the local owner can add friends or give a specific save to a trusted one.
"""
import time

from access import OWNER
from account_links import AccountLinks, Reply, locate, roots, ok
from game_night import CLOSED, current


def person(device, *, owner=False, online=False):
    profile = device.get("profile", {})
    return dict(id=device["id"], name=device["actor"], account="profile" in device,
                trusted=owner and profile.get("trusted", False), online=online,
                active=device["expires"] > time.time() if owner else online)


def me(device, remote=False):
    profile = device.get("profile", {})
    return dict(person(device, owner=True), visible=profile.get("visible", False),
                discord=profile.get("discord", ""), favorites=[] if remote else profile.get("favorites", []))


def validate(body, *args):
    if (set(body) != {"action", *args} or
            any(type(body[k]) is not (bool if k == "allow" else str) for k in args)):
        raise ValueError("Check your selection and try again.")


class Accounts:
    def __init__(self, app):
        self.access = app.access
        self.h = app.harbor
        self.links = AccountLinks(self.access)
        self.seen = {}
        self.last_start = {}
        self.access.on_end = self.forget
        with self.h._db() as db:
            db.execute("CREATE TABLE IF NOT EXISTS door_labels(world TEXT PRIMARY KEY, name TEXT NOT NULL)")

    def forget(self, member):
        self.h.door.forget(member)
        self.links.end(member)
        self.seen.pop(member, None)
        self.last_start.pop(member, None)

    def _guest(self, token):
        device = self.access.devices.get(token)
        if device and "parent" not in device and self.access.identify(token, "guest"):
            return device

    def pulse(self, token, night=None):
        """Home screen poll. Online is an opt-in signal, separate from pairing."""
        with self.access.lock:
            device = self._guest(token)
            if device and device.get("profile", {}).get("visible"):
                self.seen[device["id"]] = time.monotonic()
            return bool(device and night and night["status"] not in CLOSED and not night.get("mine")
                        and device.get("invited") == night["id"])

    def _night(self, member):
        with self.h._db() as db:
            plan = current(db)
            if not plan or plan["instant"] or plan["status"] in CLOSED:
                return None, False
            answer = db.execute("SELECT answer FROM night_people WHERE member=?", (member,)).fetchone()
            return {k:plan[k] for k in ("id", "label", "starts", "status")}, bool(answer and answer[0])

    def _view(self, owner, remote, token, device, nonce):
        provider = self.links.provider
        result = dict(owner=owner, remote=remote, discordEnabled=bool(provider),
                      discordUrl=provider.origin + "/friends" if provider else "",
                      me=me(device, remote) if device else None, confirmation=None,
                      people=[], worlds=[], night=None, invited=False)
        if remote:
            preview = provider.preview(nonce)
            if preview and not preview["link"]:
                discord_id = provider.pending_id(nonce)
                if discord_id:
                    preview["harbor"] = next((d["actor"] for _, d in roots(self.access)
                                              if d.get("profile", {}).get("discordId") == discord_id), "")
            result["confirmation"] = preview
            return Reply(result)
        if owner:
            result["me"] = me(dict(id="host", actor=OWNER, profile={}, expires=float("inf")))
        elif not device:
            return Reply(result)
        else:
            self.pulse(token)
        member = result["me"]["id"]
        if owner or "profile" in device:
            for _, other in roots(self.access):
                visible = other.get("profile", {}).get("visible")
                active = other["expires"] > time.time()
                if other["id"] == member or not (owner or (visible and active)):
                    continue
                online = bool(visible and active and time.monotonic()-self.seen.get(other["id"], -180) < 90)
                result["people"].append(person(other, owner=owner, online=online))
            result["people"].sort(key=lambda p: (not p["online"], p["name"].casefold()))
        night, answered = self._night(member)
        result["night"] = night
        result["invited"] = bool(night and device and not answered and device.get("invited") == night["id"])
        if owner or result["me"]["trusted"]:
            result["worlds"] = self.h.door.view(member, owner)
            with self.h._db() as db:
                labels = dict(db.execute("SELECT world, name FROM door_labels"))
                shared = {row[0] for row in db.execute("SELECT world FROM story_shares")}
            for world in result["worlds"]:
                world["story"] = owner or world["id"] in shared
                if owner:
                    world["storyShared"] = world["id"] in shared
                label = labels.get(world["id"], "")
                if owner:
                    world["label"] = label
                if label:
                    world["name"] = label
        return Reply(result)

    def _owner(self, body):
        action = body.get("action")
        if action == "invite":
            if "id" in body:
                validate(body, "id")
                invite = self.access.invite_back(body["id"], True)
            else:
                validate(body, "name")
                invite = self.access.invite(body["name"], True)
            return Reply(dict(link=invite["link"].replace("/join#", "/friends#join=")))
        if action == "label":
            validate(body, "world", "name")
            name, key = body["name"].strip(), body["world"]
            if len(name) > 40 or not name.isprintable():
                raise ValueError("Use a short name up to 40 characters.")
            if not any(row["id"] == key for row in self.h.door.view("host", True)):
                raise ValueError("Choose a saved Minecraft world.")
            with self.h._db() as db:
                if name:
                    if any(row[0].casefold() == name.casefold() for row in
                           db.execute("SELECT name FROM door_labels WHERE world<>?", (key,))):
                        raise ValueError("Choose a different name so friends can tell the worlds apart.")
                    db.execute("INSERT OR REPLACE INTO door_labels VALUES (?,?)", (key, name))
                else:
                    db.execute("DELETE FROM door_labels WHERE world=?", (key,))
            return ok("World name updated.")
        token, d = locate(self.access, body.get("id"))
        if not d:
            raise ValueError("Choose an invited player.")
        member = d["id"]
        if action == "revoke":
            validate(body, "id")
            self.access.revoke(member)
            return ok("Access removed. All Open Door permissions for this friend are closed.")
        active = d["expires"] > time.time()
        if action == "notify":
            validate(body, "id", "night")
            night, _ = self._night(member)
            if not active or not night or night["id"] != body["night"]:
                raise ValueError("Check the current Game Night and your friend's pairing.")
            self.access.update(token, dict(d, invited=night["id"]))
            return ok("Invitation saved in Game Harbor.")
        if "profile" not in d:
            raise ValueError("Ask this friend to save a profile first.")
        profile = d["profile"]
        if action == "trust":
            validate(body, "id", "allow")
            if body["allow"] and not active:
                raise ValueError("Invite this friend back before granting access.")
            if not body["allow"] or not profile.get("trusted"):
                self.h.door.forget(member)
            self.access.update(token, dict(d, profile=dict(profile, trusted=body["allow"])))
            return ok("Choose which worlds this friend can start." if body["allow"]
                      else "All Open Door permissions removed.")
        if action == "grant":
            validate(body, "id", "world", "allow")
            if body["allow"] and not (active and profile.get("trusted")):
                raise ValueError("Trust a friend with a current pairing first.")
            self.h.door.grant(body["world"], member, body["allow"])
            return ok("World permission updated.")
        raise PermissionError

    def _guest_action(self, token, device, body):
        action, member = body.get("action"), device["id"]
        if action == "logout":
            validate(body)
            self.links.end(member)
            self.seen.pop(member, None)
            self.access.update(token, dict(device, expires=1))
            return ok(session="")
        if action == "save":
            validate(body)
            if "profile" in device:
                raise ValueError("You already have a saved account here.")
            self.forget(member)
            session = self.access.update(token, dict(device, profile={}), rotate=True)
            return ok("Profile saved on this host.", session=session)
        if "profile" not in device:
            raise PermissionError
        profile = device["profile"].copy()
        if action in ("connect", "move"):
            validate(body)
            return self.links.transfer(action, token, device)
        if action == "delete":
            validate(body)
            self.forget(member)
            guest = device.copy()
            del guest["profile"]
            return ok("Profile removed. You are a guest again.",
                      session=self.access.update(token, guest, rotate=True))
        if action == "unlink":
            validate(body)
            self.links.end(member)
            profile.pop("discordId", None)
            profile.pop("discord", None)
        elif action == "visibility":
            validate(body, "allow")
            profile["visible"] = body["allow"]
            self.seen.pop(member, None)
        elif action == "favorite":
            validate(body, "world", "allow")
            favorites = set(profile.get("favorites", []))
            if body["allow"]:
                if not profile.get("trusted") or not any(row["id"] == body["world"]
                                                         for row in self.h.door.view(member, False)):
                    raise PermissionError
                favorites.add(body["world"])
            else:
                favorites.discard(body["world"])
            profile["favorites"] = sorted(favorites)
        elif action == "start":
            validate(body, "world")
            if not profile.get("trusted"):
                raise PermissionError
            now = time.monotonic()
            if now - self.last_start.get(member, -30) < 10:
                raise ValueError("Wait a few seconds before trying again.")
            message = self.h.door.start(body["world"], member)
            self.last_start[member] = now
            return ok(message)
        else:
            raise PermissionError
        self.access.update(token, dict(device, profile=profile))
        return ok()

    def handle(self, scope, key, body=None, nonce=""):
        """The owner scope is supplied only after owner-cookie verification on loopback."""
        with self.access.lock:
            owner, remote = scope == "local", scope == "portal"
            if remote:
                if not self.links.provider:
                    raise PermissionError
                token, device = self.links.identity(key)
            elif owner or scope == "guest":
                token, device = key, None if owner else self._guest(key)
            else:
                raise PermissionError
            if body is None:
                return self._view(owner, remote, token, device, nonce)
            if not isinstance(body, dict) or not isinstance(body.get("action"), str):
                raise ValueError("Choose an action.")
            if owner:
                return self._owner(body)
            if body["action"] == "bridge":
                validate(body, "token", "code")
                return self.links.accept(remote, device, body["token"], body["code"])
            if remote:
                return self.links.portal(key, nonce, token, device, body)
            if body["action"] == "accept":
                validate(body, "token")
                if device:
                    raise ValueError("Sign out before accepting a different invitation.")
                session, _ = self.access.redeem(body, "guest")
                return ok(session=session)
            if not device:
                raise PermissionError
            return self._guest_action(token, device, body)
