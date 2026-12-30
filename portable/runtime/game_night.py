"""One Minecraft night, its RSVPs and a short conversation in Harbor's own database."""
import json
import re
import secrets
import sqlite3
import time

if __package__:
    from . import friend_games, remote_games, runtimes
    from .access import OWNER, PUBLIC
    from .share import addresses
else:
    import friend_games, remote_games, runtimes
    from access import OWNER, PUBLIC
    from share import addresses

LEAD = 10 * 60
TRIAL_BUFFER = 15 * 60
GRACE = 20 * 60
CHECK_TIMEOUT = 25
CLOSED = {"skipped", "cancelled", "failed", "ended"}
HISTORY = 80
# Minecraft 1.12.2 reports N/M and prints the names on a separate line.
# A positive count alone always vetoes stopping the current world.
PLAYER_LIST = re.compile(r"There are ([0-9]+)(?: of a max of |/)[1-9][0-9]* players online: ?([A-Za-z0-9_,. ]*)")


def empty_list(count):
    return bool(count and count[1] == "0" and not count[2].strip())


def install(db):
    db.execute("""CREATE TABLE IF NOT EXISTS game_night (
        slot INTEGER PRIMARY KEY CHECK(slot=1), id TEXT UNIQUE NOT NULL,
        starts INTEGER NOT NULL, world TEXT NOT NULL, label TEXT NOT NULL, version TEXT NOT NULL,
        status TEXT NOT NULL, message TEXT NOT NULL, updated INTEGER NOT NULL,
        previous TEXT, grace_until INTEGER NOT NULL)""")
    columns = {column[1] for column in db.execute("PRAGMA table_info(game_night)")}
    for name, spec in (("retry_at", "INTEGER NOT NULL DEFAULT 0"),
                       ("instant", "INTEGER NOT NULL DEFAULT 0"),
                       ("pack", "TEXT NOT NULL DEFAULT ''"),
                       ("route", "TEXT NOT NULL DEFAULT ''")):
        if name not in columns:
            db.execute(f"ALTER TABLE game_night ADD COLUMN {name} {spec}")
    db.execute("""CREATE TABLE IF NOT EXISTS night_people (
        member TEXT PRIMARY KEY, answer TEXT NOT NULL DEFAULT '', seen INTEGER NOT NULL DEFAULT 0)""")
    db.execute("""CREATE TABLE IF NOT EXISTS night_messages (
        id INTEGER PRIMARY KEY AUTOINCREMENT, member TEXT, author TEXT NOT NULL,
        text TEXT NOT NULL, at INTEGER NOT NULL)""")


def current(db):
    return db.execute("SELECT * FROM game_night WHERE slot=1").fetchone()


def say(db, text, member=None, author="Game Harbor"):
    db.execute("INSERT INTO night_messages(member,author,text,at) VALUES (?,?,?,?)",
               (member, author, text, int(time.time())))
    db.execute("DELETE FROM night_messages WHERE id <= (SELECT max(id) FROM night_messages) - ?", (HISTORY,))


def transition(db, status, message, previous=None, *, announce=True):
    db.execute("""UPDATE game_night SET status=?,message=?,updated=?,previous=? WHERE slot=1""",
               (status, message, int(time.time()), previous))
    if announce:
        say(db, message)


def protected(db, request_id):
    """Startup protection is independent of the ordinary session timer or manual stop."""
    if db.execute("SELECT 1 FROM door_sessions WHERE id=? AND (ready=0 OR ready>?)",
                  (request_id, time.time() - GRACE)).fetchone():
        return True
    return db.execute("""SELECT 1 FROM game_night WHERE id=? AND status IN ('firing','live')
                         AND grace_until>?""", (request_id, time.time())).fetchone() is not None


def empty_check(harbor, request_id, plan_id, proc, stream, read_reply, *, retry=False):
    """Only the supervisor that owns Java may act on a new list reply.

    Never trust the owner's last console reply, poll stale player counts, or wait
    until the next 10-second service tick to stop a world players might join.
    """
    # Skip old console history only on the first check. A delayed positive
    # count or join received during the wait must still veto this handoff.
    if not retry:
        stream.seek(0, 2)
    # A late answer to a timed-out list can arrive just after the retry.
    # Confirm a tentative zero with another list, without seeking past joins.
    for _ in range(2 if retry else 1):
        proc.stdin.write(b"list\n")
        proc.stdin.flush()
        reply = read_reply(stream, "players", guard_join=True)
        count = PLAYER_LIST.fullmatch(reply or "")
        if not empty_list(count):
            break
    with harbor._db() as db:
        plan = current(db)
        if (not plan or plan["id"] != plan_id or plan["previous"] != request_id or
                plan["status"] != "checking" or harbor._get(db, request_id)["status"] != "running"):
            return False
        now = int(time.time())
        uncertain = (protected(db, request_id) or now - plan["updated"] > CHECK_TIMEOUT or
                     now >= plan["starts"] or stream.read(8192) or proc.poll() is not None)
        # Only a clean timeout may be retried. Never retry a join, a positive
        # player count, a partial reply or a late/ambiguous check.
        if reply is None and not uncertain and now + 15 < plan["starts"]:
            db.execute("""UPDATE game_night SET retry_at=?,updated=?,message=? WHERE id=?""",
                       (now + 10, now, "Waiting for the player count. Trying again shortly.", plan_id))
            return False
        if uncertain or not count:
            transition(db, "skipped", "Could not confirm an empty world. The current server was left alone.")
            return False
        if not empty_list(count):
            transition(db, "skipped", "Someone is playing. The current server was left alone.")
            return False
        db.execute("UPDATE requests SET status='stopping',message='Saving before Game Night.' WHERE id=?",
                   (request_id,))
        transition(db, "saving", "Saving the empty world before Game Night.", request_id, announce=False)
        return True


class GameNight:
    def __init__(self, harbor, access, version):
        self.h = harbor
        self.access = access
        self.version = version
        self._busy_launch = None
        self.settings_path = None

    def _route(self):
        """Only compare settings here. Changing the running configuration requires a restart."""
        config = friend_games.minecraft_config()
        if self.settings_path is not None:
            saved = remote_games.validated(remote_games.load(self.settings_path))
            address = saved.get("HARBOR_MINECRAFT_RELAY")
            expected = json.dumps([address, saved["HARBOR_MINECRAFT_PLAYERS"]]) if address else ""
            if expected != config:
                raise ValueError("Game addresses changed. Close and reopen Harbor before playing online.")
        return config

    def launch_config(self, plan):
        if plan["instant"] and not plan["route"]:
            raise ValueError("Set up your Minecraft relay and player list first.")
        if plan["route"] and plan["route"] != self._route():
            raise ValueError("The game address or player list changed. Check Game addresses and try again.")
        return plan["route"]

    def _options(self, db):
        # Details stay on the owner's private browser. They are never in a chat or guest response.
        options = dict(worlds=self._worlds(db), relay=None, relayError="")
        try:
            config = self._route()
            if config:
                address, names = json.loads(config)
                options["relay"] = dict(address=address, players=names)
        except (ValueError, OSError) as err:
            options["relayError"] = str(err) if isinstance(err, ValueError) else "Check the saved game addresses."
        return options

    def _members(self):
        # Native app and browser both use the original invitation identity.
        with self.access.lock:
            return {d.get("parent", d["id"]): d["actor"] for d in self.access.devices.values()
                    if d["actor"] != OWNER and d["expires"] > time.time()}

    def _member(self, actor, scope, token):
        if actor == OWNER:
            return "host"
        with self.access.lock:
            if self.access.identify(token, scope) != actor or not actor:
                raise PermissionError()
            d = self.access.devices[token]
            return d.get("parent", d["id"])

    def _worlds(self, db):
        choices = [dict(id="new", label="New survival world", version=self.version)]
        profiles = {p["revision"]: p for p in self.h.prepared_packs()}
        for r in db.execute("""SELECT id,created,modpack,mod_revision,_mode,_base_version FROM requests
                                WHERE actor=? AND game='minecraft' AND modpack IN ('vanilla','catalog')
                                AND _trial=0 AND status='stopped' AND backup=1 ORDER BY created DESC""", (OWNER,)):
            directory = self.h.root / r["id"] / "backup"
            level = directory / "level.dat"
            if directory.parent.is_symlink() or directory.is_symlink() or level.is_symlink() or not level.is_file():
                continue
            saved = time.strftime("%b %d, %Y · %H:%M", time.localtime(r["created"]))
            if r["modpack"] == "catalog":
                pack = profiles.get(r["mod_revision"])
                if pack:
                    choices.append(dict(id="copy:" + r["id"], label=f"{pack['title']} · {saved} · {r['id'][:6]}",
                                        version=pack["version"], loader=pack["loader"], pack=pack["revision"],
                                        url=pack["url"], custom=pack.get("custom", False)))
                else:
                    choices.append(dict(id="copy:" + r["id"], disabled=True, version="",
                                        label=f"{saved} · {r['id'][:6]} · Prepare the missing pack again"))
                continue
            mode = {"new": "Survival", "flat": "Flat", "creative": "Creative"}.get(r["_mode"], "World")
            choices.append(dict(id="copy:" + r["id"], label=f"{mode} copy · {saved} · {r['id'][:6]}",
                                version=r["mod_revision"] or r["_base_version"]))
        for pack in profiles.values():
            choices.append(dict(id="pack:" + pack["revision"], label="New · " + pack["title"],
                                version=pack["version"], loader=pack["loader"], pack=pack["revision"],
                                url=pack["url"], custom=pack.get("custom", False)))
        return choices

    def _schedule(self, db, body):
        instant = body["action"] == "play_now"
        fields = {"action", "world", "relay"} if instant else {"action", "starts", "world"}
        if set(body) not in (fields, fields | {"relay"}):
            raise ValueError("Choose a Minecraft world and a time.")
        starts = int(time.time()) if instant else body["starts"]
        if not instant and (type(starts) is not int or not time.time() + LEAD < starts < 253402300800):
            raise ValueError("Choose a time more than 10 minutes away so friends can RSVP.")
        if not instant:
            trial = db.execute("""SELECT max(expires) FROM requests
                                WHERE _trial=1 AND status IN ('starting','running','stopping')""").fetchone()[0]
            if trial is not None and starts <= max(trial,time.time()) + LEAD + TRIAL_BUFFER:
                raise ValueError("Choose a later time or save and stop the Safe Copy trial first.")
        route = ""
        if "relay" in body:
            route = self._route()
            if not route:
                raise ValueError("Open Game addresses and add a Minecraft relay and approved player names first.")
            address, players = json.loads(route)
            if body["relay"] != dict(address=address, players=players):
                raise ValueError("The address or player list changed. Reopen the planner to review it.")
        old = current(db)
        if old and old["status"] not in CLOSED:
            if instant and old["instant"] and old["world"] == body["world"] and old["route"] == route:
                return
            raise ValueError("A Game Night is already planned.")
        if instant and db.execute("SELECT 1 FROM requests WHERE status IN ('starting','running','stopping')").fetchone():
            raise ValueError("Save and stop the current Minecraft world first. Play now won’t interrupt it.")
        world = next((w for w in self._worlds(db) if w["id"] == body["world"]), None)
        if not world or world.get("disabled"):
            raise ValueError("That world is unavailable. Choose another backup or a new world.")
        db.execute("DELETE FROM night_people")
        db.execute("DELETE FROM night_messages")
        db.execute("""INSERT OR REPLACE INTO game_night
            (slot,id,starts,world,label,version,status,message,updated,grace_until,instant,route,pack)
            VALUES (1,?,?,?,?,?,?,?,?,?,?,?,?)""",
                   (secrets.token_hex(16), starts, world["id"], world["label"], world["version"],
                    "queued" if instant else "scheduled",
                    "Checking the world and player list…" if instant else
                    "One friend needs to be in 10 minutes before the start.", int(time.time()), starts + GRACE,
                    int(instant), route, world.get("pack", "")))
        if not instant:
            say(db, f"{OWNER} scheduled Minecraft Java {world['version']} on Linux. Who’s in?")
            if world.get("pack"):
                source = "Ask the host for the custom pack and code." if world["custom"] else world["url"]
                say(db, f"{world['label']} · {world['loader']} · {source}")

    def _act(self, db, member, actor, body):
        action = body.get("action")
        if action in ("schedule", "play_now", "cancel") and actor != OWNER:
            raise PermissionError()
        if action in ("schedule", "play_now"):
            self._schedule(db, body)
            return
        plan = current(db)
        if not plan or body.get("id") != plan["id"]:
            raise ValueError("This plan changed. Reopen Game Night.")
        fields = set(body) - {"id", "action"}
        if plan["instant"]:
            if actor != OWNER:
                raise PermissionError()
            if action == "cancel" and not fields and plan["status"] == "queued":
                transition(db, "cancelled", "Start cancelled.", announce=False)
                return
            raise ValueError("Use Active servers to save and stop a world that has started.")
        if action == "read" and fields <= {"through"}:
            through = body.get("through", 0)
            if type(through) is not int or through < 0:
                raise ValueError("Invalid message number.")
            if through:
                db.execute("""INSERT INTO night_people(member,seen)
                              VALUES (?,min(?,(SELECT max(id) FROM night_messages)))
                              ON CONFLICT(member) DO UPDATE SET seen=max(seen,excluded.seen)""",
                           (member, min(through, 2**63 - 1)))
            return
        if plan["status"] in CLOSED:
            raise ValueError("This Game Night is over.")
        if action == "send" and fields == {"text"}:
            raw = body["text"]
            if not isinstance(raw, str) or not 1 <= len(raw.strip()) <= 500 or not raw.strip().isprintable():
                raise ValueError("Write a message of up to 500 characters on one line.")
            recent = db.execute("SELECT count(*) FROM night_messages WHERE member=? AND at>?",
                                (member, time.time()-10)).fetchone()[0]
            if recent >= 8:
                raise ValueError("Wait a moment before sending more messages.")
            say(db, raw.strip(), member, actor)
            return
        if plan["status"] != "scheduled" or time.time() >= plan["starts"] - LEAD:
            raise ValueError("The server check has started. RSVPs are closed.")
        if action == "cancel" and not fields:
            transition(db, "cancelled", f"{OWNER} cancelled this Game Night.")
        elif action == "rsvp" and fields == {"choice"} and body["choice"] in ("in", "maybe", ""):
            if actor == OWNER:
                raise PermissionError()
            db.execute("""INSERT INTO night_people(member,answer) VALUES (?,?)
                          ON CONFLICT(member) DO UPDATE SET answer=excluded.answer""", (member, body["choice"]))
        else:
            raise ValueError("Choose a Game Night action.")

    def _destinations(self, member, scope):
        # The host is copying for the invitees, not for the host's own browser.
        # Native guests validate their exact paired host; never offer them another origin.
        with self.access.lock:
            if member == "host":
                return addresses(self.access)
            base = PUBLIC if scope == "remote" else self.access.lan or PUBLIC
            return [("", base)]

    def _view(self, db, member, destinations, people, scope):
        plan = current(db)
        if not plan or (plan["instant"] and member != "host"):
            return None
        votes = {r["member"]: r["answer"] for r in db.execute("SELECT member,answer FROM night_people")
                 if r["member"] in people}
        def names(answer):
            return sorted((people[key] for key, value in votes.items() if value == answer), key=str.casefold)
        unread = db.execute("""SELECT count(*) FROM night_messages WHERE member IS NOT ? AND
                              id > coalesce((SELECT seen FROM night_people WHERE member=?),0)""",
                            (member, member)).fetchone()[0]
        address, online = "", False
        status, message = plan["status"], plan["message"]
        if plan["status"] == "live":
            row = self.h._get(db, plan["id"])
            online = bool(row["_friend_game"]) and row["status"] == "running"
            if row["status"] != "running":
                status, message = "closing", "Saving and closing this world."
            elif scope == "remote" and member != "host":
                message = ("Ask the host for the game address." if online else
                           "This world is on the home network only. You can still chat here.")
            elif row["status"] == "running" and (member == "host" or votes.get(member) == "in"):
                address = self.h.night_address(row)
        links = [] if plan["instant"] else [dict(label=label or ("Away" if base == PUBLIC else "At home"),
                      link=base + "/play#night=" + plan["id"]) for label, base in destinations]
        sync, attachment = "", ""
        if plan["pack"] and status not in CLOSED:
            try:
                _, meta = runtimes._load(self.h.root, plan["pack"])
                sync = runtimes.sync_code(meta)
                if member == "host" and scope == "local" and "custom" in meta:
                    attachment = f"/export/{meta['custom']}.mrpack"
            except ValueError:
                pass  # Don't give out a replacement code for a damaged profile.
        return dict(id=plan["id"], starts=plan["starts"], status=status, label=plan["label"],
                    syncCode=sync, packFile=attachment,
                    version=plan["version"], going=names("in"), maybe=names("maybe"), unread=unread,
                    mine=votes.get(member, ""), message=message, address=address,
                    link=links[0]["link"] if links else "", links=links, online=online,
                    instant=bool(plan["instant"]), approvedOnly=bool(plan["route"]),
                    builtin=bool(plan["route"] and json.loads(plan["route"])[0] == friend_games.BUILTIN))

    def view(self, actor, scope, token):
        member = self._member(actor, scope, token)
        destinations = self._destinations(member, scope)
        people = self._members()
        with self.h._db() as db:
            return self._view(db, member, destinations, people, scope)

    def handle(self, actor, scope, token, body):
        member = self._member(actor, scope, token)
        destinations = self._destinations(member, scope)
        if body is None:
            if actor != OWNER or scope != "local":
                raise PermissionError()
            with self.h._db() as db:
                return self._options(db)
        if not isinstance(body, dict):
            raise ValueError("Choose a Game Night action.")
        if body.get("action") in ("schedule", "play_now") and scope != "local":
            raise PermissionError()
        people = self._members()
        with self.h._db() as db:
            self._act(db, member, actor, body)
            messages = [dict(id=r["id"], author=r["author"], text=r["text"], at=r["at"],
                             mine=r["member"] == member, system=r["member"] is None)
                        for r in db.execute("SELECT * FROM night_messages ORDER BY id")]
            return dict(night=self._view(db, member, destinations, people, scope), messages=messages)

    def _advance(self, db, plan, people, now):
        state, ident = plan["status"], plan["id"]
        if state in CLOSED or now < plan["starts"] - LEAD:
            return
        if state in ("firing", "live"):
            request = db.execute("SELECT * FROM requests WHERE id=?", (ident,)).fetchone()
            if not request:
                # The claim committed but the process died before request creation.
                # A second supervisor must not guess whether Java launched.
                retry = " Try Play now again." if plan["instant"] else " Plan another night."
                if self._busy_launch == ident:
                    transition(db, "failed", "Harbor was busy. The world could not be started." + retry)
                elif now - plan["updated"] >= 60:
                    transition(db, "failed", "Harbor was interrupted before starting Minecraft." + retry)
            elif request["status"] == "running" and state != "live":
                notice = ("Minecraft is live for approved players. Ask the host for the game address."
                          if request["_friend_game"] else
                          "Minecraft is live. Copy the address in Game Night to join on the home network.")
                transition(db, "live", notice)
            elif request["status"] in ("failed", "stopped", "cancelled", "declined", "expired"):
                if state == "live":
                    transition(db, "ended", "The server has closed. Thanks for playing!")
                else:
                    transition(db, "failed", "Minecraft did not start. " + request["message"])
            return
        if now >= plan["starts"] + 60 or (plan["instant"] and now < plan["starts"]):
            transition(db, "skipped", "The start window passed. No late server was started.")
            return
        going = any(row[0] in people for row in db.execute("SELECT member FROM night_people WHERE answer='in'"))
        if not plan["instant"] and not going:
            transition(db, "skipped", "No friends confirmed in time. The server did not start.")
            return
        if state == "checking":
            if now >= plan["starts"] or now - plan["updated"] > CHECK_TIMEOUT:
                transition(db, "skipped", "Could not verify the player count. The current server was left alone.")
            return
        if state == "saving":
            before = self.h._get(db, plan["previous"])
            if before["status"] == "stopping":
                return
            if before["status"] != "stopped" or not before["backup"]:
                transition(db, "failed", "The old world did not finish saving. Check the backup before hosting.")
                return
        active = db.execute("""SELECT * FROM requests WHERE status IN ('starting','running','stopping')""").fetchone()
        if active and (state != "scheduled" or active["status"] != "running"
                       or plan["pack"] or active["_trial"] or active["modpack"] != "vanilla"):
            transition(db, "skipped", "Another Minecraft session is active. It was left alone.")
            return
        # Do not retire a healthy session if we already know its replacement cannot start.
        revision = ""
        if plan["world"] != "new":
            source = next((item for item in self._worlds(db) if item["id"] == plan["world"]), None)
            if (not source or source.get("disabled") or source["version"] != plan["version"] or
                    source.get("pack", "") != plan["pack"]):
                raise ValueError("The world or its modpack changed. Choose it again.")
            if not plan["pack"]:
                revision = self.h._get(db, plan["world"][5:])["mod_revision"]
                if not revision and source["version"] != self.version:
                    revision = source["version"]
        self.h.check_night_requirements(revision, online=bool(self.launch_config(plan)), pack=plan["pack"])
        if state == "scheduled":
            minutes = max(0, (plan["starts"] - now + 59) // 60)
            say(db, f"Game Night starts in {minutes} min. Preparing Minecraft." if minutes else
                "Game Night is starting. Preparing Minecraft.")
        if active:
            transition(db, "checking", "Checking for players on the current server.", active["id"], announce=False)
            return
        transition(db, "firing", "Starting Minecraft on Linux…", announce=False)
        options = dict(game="minecraft", world=plan["world"])
        if plan["pack"]:
            options.update(modpack="catalog", mod_revision=plan["pack"])
            if plan["world"].startswith("pack:"):
                options["world"] = "new"
        return ident, options

    def tick(self):
        people = self._members()
        with self.h._db() as db:
            plan = current(db)
            if not plan:
                return
            try:
                launch = self._advance(db, plan, people, int(time.time()))
            except ValueError as err:
                transition(db, "failed", "Could not start. " + str(err))
                return
            except OSError:
                transition(db, "failed", "Could not check the host or saved world. Check the PC.")
                return
        if not launch:
            return
        ident, options = launch
        try:
            result = self.h.create(OWNER, options, night_id=ident)
            if result["status"] != "failed":
                return
            reason = result["message"]
        except ValueError as err:
            reason = str(err)
        except sqlite3.OperationalError:
            # The write lock can still be held. Reconcile on the next available
            # tick. A committed request always wins, even if its reply was lost.
            self._busy_launch = ident
            return
        except OSError:
            reason = "Check the Minecraft files and the host PC."
        with self.h._db() as db:
            plan = current(db)
            if plan and plan["id"] == ident and plan["status"] == "firing":
                transition(db, "failed", "Could not start. " + reason)
