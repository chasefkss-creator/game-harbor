"""A host can let a particular friend continue one saved Minecraft world on the LAN.

An Open Door world is a chain of immutable backups. The grant points to its original
id, the head moves only along this chain. A manual Resume is always a separate copy.
No account, invitation or frontend can supply a server option to the launch path.
"""
import json
import re
import sqlite3
import time

if __package__:
    from . import fabric, game_night, runtimes, server_options
    from .access import OWNER
else:
    import fabric
    import game_night
    import runtimes
    import server_options
    from access import OWNER

GRACE = game_night.GRACE
EMPTY = 10 * 60
INTERVAL = 30
ACTIVE = ("starting", "running", "stopping")
UNAVAILABLE = "The host needs to check this save before friends can start it."
BUSY = "Another Minecraft world is open. Try again after it saves."
RESERVED = "Minecraft is reserved for Game Night. Try again afterwards."


def install(db):
    db.execute("""CREATE TABLE IF NOT EXISTS door_worlds (
        world TEXT PRIMARY KEY, head TEXT UNIQUE NOT NULL, stamp TEXT NOT NULL)""")
    db.execute("""CREATE TABLE IF NOT EXISTS door_grants (
        world TEXT NOT NULL, member TEXT NOT NULL, PRIMARY KEY(world,member))""")
    db.execute("""CREATE TABLE IF NOT EXISTS door_sessions (
        id TEXT PRIMARY KEY, world TEXT NOT NULL, member TEXT NOT NULL, stamp TEXT NOT NULL,
        ready INTEGER NOT NULL DEFAULT 0, attempted INTEGER NOT NULL DEFAULT 1)""")
    # Never assume an old interrupted launch was safe to rewind.
    if not any(r[1] == "attempted" for r in db.execute("PRAGMA table_info(door_sessions)")):
        db.execute("ALTER TABLE door_sessions ADD COLUMN attempted INTEGER NOT NULL DEFAULT 1")
    db.execute("CREATE INDEX IF NOT EXISTS door_lineage ON door_sessions(world)")


def _stamp(h, row):
    """Pin the source request, server settings and identity of the local save."""
    if (row["_trial"] or row["actor"] != OWNER or row["game"] != "minecraft" or row["status"] != "stopped"
            or not row["backup"] or row["_friend_game"] or row["modpack"] not in ("vanilla", "catalog", "fabric26")
            or not re.fullmatch("[0-9a-f]{32}", row["id"])):
        raise ValueError(UNAVAILABLE)
    directory = h.root / row["id"]
    backup, level = directory / "backup", directory / "backup/level.dat"
    try:
        if any(p.is_symlink() for p in (directory, backup, level)) or not level.is_file():
            raise ValueError(UNAVAILABLE)
        stats = [p.stat() for p in (backup, level)]
        if stats[1].st_nlink != 1:
            raise ValueError(UNAVAILABLE)
    except OSError:
        raise ValueError(UNAVAILABLE) from None
    return json.dumps([[row[f] for f in ("id", "world", "modpack", "mod_revision", "_base_version", "_mode",
                                        "_profile", "_options", "hours")],
                       [[s.st_dev, s.st_ino, s.st_size, s.st_ctime_ns] for s in stats]])


def _reserved(db):
    plan = game_night.current(db)
    if not plan or plan["status"] in game_night.CLOSED:
        return False
    if plan["status"] == "scheduled":
        return plan["starts"] <= time.time() + game_night.LEAD + GRACE
    return True


def _grant(db, world, member):
    grant = db.execute("""SELECT d.* FROM door_worlds d JOIN door_grants g USING(world)
                          WHERE d.world=? AND g.member=?""", (world, member)).fetchone()
    if not grant:
        raise PermissionError()
    return grant


def _approved(h, db, world, member):
    grant = _grant(db, world, member)
    if _reserved(db):
        raise ValueError(RESERVED)
    row = h._get(db, grant["head"])
    if row["status"] in ACTIVE:
        raise ValueError(BUSY)
    if _stamp(h, row) != grant["stamp"]:
        raise ValueError(UNAVAILABLE)
    return row, grant["stamp"]


def claim(h, db, permission, request):
    """Recheck the grant in the same write transaction as the actual launch."""
    world, member = permission
    row, stamp = _approved(h, db, world, member)
    expected = server_options.validate(json.loads(row["_options"]))
    expected["seed"] = ""  # The approved backup already contains its seed.
    if (request["world"] != "copy:" + row["id"] or request["actor"] != OWNER or request["_friend_game"]
            or request["game"] != "minecraft" or request["hours"] != row["hours"]
            or request["modpack"] != row["modpack"] or request["_mode"] != row["_mode"]
            or (request["mod_revision"] or request["_base_version"]) != (row["mod_revision"] or row["_base_version"])
            or server_options.validate(json.loads(request["_options"])) != expected):
        raise ValueError(UNAVAILABLE)
    db.execute("INSERT INTO door_sessions(id,world,member,stamp,attempted) VALUES (?,?,?,?,0)",
               (request["id"], world, member, stamp))
    # A failed launch, incomplete backup or unexpected host restart must never
    # cause a silent rollback to an earlier save. Only finish may seal this head.
    db.execute("UPDATE door_worlds SET head=?,stamp='' WHERE world=?", (request["id"], world))


def verify(h, row, *, launching=False):
    """Check the grant and source before staging and immediately before Java."""
    with h._db() as db:
        run = db.execute("SELECT * FROM door_sessions WHERE id=?", (row["id"],)).fetchone()
        if not run:
            return
        grant = _grant(db, run["world"], run["member"])
        if (grant["head"] != row["id"] or grant["stamp"] or not row["world"].startswith("copy:")
                or h._get(db, row["id"])["status"] != "starting"
                or _stamp(h, h._get(db, row["world"][5:])) != run["stamp"]):
            raise ValueError(UNAVAILABLE)
        if launching:
            # Commit this first. If the supervisor disappears between this write
            # and process creation, require review rather than guess about saves.
            db.execute("UPDATE door_sessions SET attempted=1 WHERE id=?", (row["id"],))


def finish(h, db, request_id):
    """Advance only a clean save. Retry the previous save only before Java ran."""
    run = db.execute("""SELECT s.* FROM door_sessions s JOIN door_worlds d ON s.id=d.head
                        WHERE d.stamp='' AND s.id=?""", (request_id,)).fetchone()
    if not run:
        return
    row = h._get(db, request_id)
    if (row["status"] in ("failed", "stopped") and not row["backup"] and not run["attempted"]
            and not run["ready"] and row["world"].startswith("copy:")):
        # Restore the exact old approval stamp. A changed source still fails
        # closed. All existing backups and the failure record remain intact.
        db.execute("UPDATE door_worlds SET head=?,stamp=? WHERE head=?",
                   (row["world"][5:], run["stamp"], request_id))
        return
    try:
        stamp = _stamp(h, row)
    except ValueError:
        return  # The host can still inspect the session and recover a copy.
    db.execute("UPDATE door_worlds SET stamp=? WHERE head=?", (stamp, request_id))


def _identity(member):
    if not isinstance(member, str) or not member or member in ("host", OWNER):
        raise PermissionError()


def _valid_world(world):
    if not isinstance(world, str) or not re.fullmatch("[0-9a-f]{32}", world):
        raise ValueError("Choose a saved Minecraft world.")


def _active(db, world, row):
    return (row["status"] in ACTIVE and row["actor"] == OWNER and not row["_friend_game"]
            and db.execute("SELECT 1 FROM door_sessions WHERE id=? AND world=?",
                           (row["id"], world)).fetchone() is not None)


class OpenDoor:
    """The account layer verifies the owner and trusted friend before calling."""

    def __init__(self, harbor):
        self.h = harbor

    def grant(self, world_id, member, allow):
        _identity(member)
        _valid_world(world_id)
        if type(allow) is not bool:
            raise ValueError("Choose whether this friend may start the world.")
        with self.h._db() as db:
            if not allow:
                db.execute("DELETE FROM door_grants WHERE world=? AND member=?", (world_id, member))
                # Grants may all expire. The shared save and its lineage stay put.
                return
            door = db.execute("SELECT * FROM door_worlds WHERE world=?", (world_id,)).fetchone()
            if door:
                row = self.h._get(db, door["head"])
                if not _active(db, world_id, row) and _stamp(self.h, row) != door["stamp"]:
                    raise ValueError(UNAVAILABLE)
            else:
                if db.execute("""SELECT 1 FROM door_sessions s JOIN door_worlds d ON s.world=d.world
                                 WHERE s.id=?""", (world_id,)).fetchone():
                    raise ValueError("Choose the shared world instead.")
                stamp = _stamp(self.h, self.h._get(db, world_id))
                db.execute("INSERT INTO door_worlds VALUES (?,?,?)", (world_id, world_id, stamp))
            db.execute("INSERT OR IGNORE INTO door_grants VALUES (?,?)", (world_id, member))

    def forget(self, member):
        _identity(member)
        with self.h._db() as db:
            db.execute("DELETE FROM door_grants WHERE member=?", (member,))

    def start(self, world_id, member):
        _identity(member)
        _valid_world(world_id)
        with self.h._db() as db:
            row, _ = _approved(self.h, db, world_id, member)
        # Existing create() pins the original version, checks the exact modpack,
        # applies host resource limits and refuses to replace a live server.
        data = server_options.validate(json.loads(row["_options"]))
        del data["seed"]
        data.update(game="minecraft", world="copy:" + row["id"], modpack=row["modpack"], hours=row["hours"])
        if row["modpack"] != "vanilla":
            data["mod_revision"] = row["mod_revision"]
        result = self.h.create(OWNER, data, direct=True, door=(world_id, member))
        if result["status"] == "failed":
            raise ValueError("Minecraft did not start. Refresh Open Door to check whether you can retry.")
        return "Starting Minecraft. The join address will appear here when it’s ready."

    def view(self, member, owner):
        if not owner:
            _identity(member)
        with self.h._db() as db:
            busy = db.execute("SELECT 1 FROM requests WHERE status IN ('starting','running','stopping')").fetchone()
            reserved = _reserved(db)
            worlds = []
            rows = db.execute("""SELECT r.id AS origin, r.created AS original_time, d.stamp,
                                         coalesce(d.head,r.id) AS latest
                                  FROM requests r LEFT JOIN door_worlds d ON d.world=r.id
                                  WHERE (d.world IS NOT NULL AND (? OR EXISTS (
                                         SELECT 1 FROM door_grants g WHERE g.world=r.id AND g.member=?)))
                                     OR (? AND d.world IS NULL AND r.actor=? AND r.game='minecraft'
                                         AND r._trial=0 AND r.status='stopped' AND r.backup=1 AND r._friend_game=''
                                         AND NOT EXISTS (SELECT 1 FROM door_sessions s JOIN door_worlds w
                                                         ON w.world=s.world WHERE s.id=r.id))
                                  ORDER BY d.world IS NOT NULL DESC, r.created DESC, r.id""",
                              (bool(owner), member, bool(owner), OWNER))
            for item in rows:
                origin = item["origin"]
                result = dict(id=origin, name="Saved world · " + origin[:6], version="", status="unavailable",
                              canStart=False, address="", message=UNAVAILABLE)
                if owner:
                    result["players"] = [g[0] for g in db.execute(
                        "SELECT member FROM door_grants WHERE world=? ORDER BY member", (origin,))]
                try:
                    row = self.h._get(db, item["latest"])
                    status = row["status"]
                    if status in ACTIVE:
                        if not _active(db, origin, row) or item["stamp"] != "":
                            raise ValueError(UNAVAILABLE)
                    else:
                        stamp = _stamp(self.h, row)
                        if item["stamp"] is not None and stamp != item["stamp"]:
                            raise ValueError(UNAVAILABLE)
                    title = {"new": "Survival", "creative": "Creative", "flat": "Flat"}.get(row["_mode"], "World")
                    version = row["mod_revision"] or row["_base_version"]
                    if row["modpack"] == "catalog":
                        meta = json.loads(row["_profile"])
                        if status not in ACTIVE:
                            meta = runtimes.profile(self.h.root, row["mod_revision"])
                        version, title = meta["version"], meta["title"]
                    elif row["modpack"] == "fabric26":
                        version, title = fabric.VERSION, "Fabric"
                    saved = time.strftime("%b %d, %Y · %H:%M", time.localtime(item["original_time"]))
                    result.update(name=f"{title} · {saved} · {origin[:6]}", version=version, status=status)
                    if status in ACTIVE:
                        result.update(message=row["message"], address=self.h.night_address(row))
                    elif reserved or busy:
                        result.update(message=RESERVED if reserved else BUSY)
                    else:
                        result.update(message="Ready to start on the home network.", canStart=not owner)
                except (ValueError, KeyError, TypeError):
                    if item["stamp"] is None:
                        continue
                    if owner:
                        result["message"] = ("Sharing is paused. In Harbor → Requests, choose Resume world on "
                                             "a known good save. Check it, save and stop it, then share the new copy here.")
                worlds.append(result)
            return worlds


class IdleWatch:
    """Called only by the Java supervisor for an Open Door session."""

    def __init__(self):
        self.next_check = time.monotonic() + GRACE
        self.empty_since = None

    def reset(self):
        # A console command can consume evidence of a join, so restart the clock.
        self.empty_since = None

    def check(self, harbor, request_id, proc, stream, read_reply):
        now = time.monotonic()
        if now < self.next_check:
            return False
        if now - self.next_check > INTERVAL:
            self.reset()
        self.next_check = now + INTERVAL
        try:
            return self._poll(harbor, request_id, proc, stream, read_reply, now)
        except (sqlite3.Error, OSError, ValueError):
            self.reset()
            return False

    def _poll(self, harbor, request_id, proc, stream, read_reply, now):
        # Never carry the timer through a join between polls, even if the player
        # left before "list". Large or incomplete batches count as uncertainty.
        if self.empty_since is not None:
            recent = stream.read(65536)
            if (len(recent) == 65536 or b"joined the game" in recent or b"There are " in recent
                    or (recent and not recent.endswith(b"\n"))):
                self.reset()
                return False
        else:
            stream.seek(0, 2)
        final = self.empty_since is not None and now - self.empty_since >= EMPTY
        for _ in range(2 if final else 1):
            proc.stdin.write(b"list\n")
            proc.stdin.flush()
            reply = read_reply(stream, "players", guard_join=True)
            if not re.fullmatch(r"There are 0 of a max of [1-9]\d* players online: *", reply or ""):
                self.reset()
                return False
        if not final:
            if self.empty_since is None:
                self.empty_since = now
            return False
        self.reset()
        with harbor._db() as db:
            if (harbor._get(db, request_id)["status"] != "running" or game_night.protected(db, request_id)
                    or not db.execute("SELECT 1 FROM door_sessions WHERE id=?", (request_id,)).fetchone()
                    or db.execute("SELECT 1 FROM game_night WHERE previous=? AND status='checking'",
                                  (request_id,)).fetchone()
                    or db.execute("SELECT 1 FROM controls WHERE id=? AND reply IS NULL", (request_id,)).fetchone()
                    or proc.poll() is not None or time.monotonic() - now > 6 or stream.read(8192)):
                return False
            db.execute("UPDATE requests SET status='stopping',message='World empty. Saving progress.' WHERE id=?",
                       (request_id,))
            return True
