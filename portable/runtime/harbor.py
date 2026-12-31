"""Local Game Harbor requests. Only the authenticated owner route may call decide()."""
from contextlib import closing, contextmanager
import errno
import fcntl
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import socket
import sqlite3
import subprocess
import sys
import time

if __package__:
    from .access import OWNER
    from . import story_sessions, managed_java, server_health
    from . import friend_games, game_night, open_door, copies, fabric, harbor_vault, runtimes, profile_session, server_options
else:
    if __name__ == "__main__" and sys.flags.isolated:
        sys.path.insert(0, str(Path(__file__).resolve().parent))
    from access import OWNER
    import copies
    import friend_games
    import game_night
    import open_door
    import story_sessions
    import server_health
    import managed_java
    import fabric
    import harbor_vault
    import runtimes
    import profile_session
    import server_options

vault_worlds = harbor_vault.worlds

# Default vanilla cache. The existing server, live worlds and port stay separate.
MC = Path.home() / ".local/share/game-harbor/data/minecraft"
VERSION = "1.21.4"
JAR = MC / "cache" / f"mojang_{VERSION}.jar"
JAR_SHA256 = "1066970b09e9c671844572291c4a871cc1ac2b85838bf7004fa0e778e10f1358"
EULA = MC / "eula.txt"
from platform_tools import java21
JAVA = java21() or Path("/nonexistent/java21")
SYSTEMD_RUN = "/usr/bin/systemd-run"
PORT = 25576
RAM_GB = 4
PLAYERS = 6
REQUEST_TTL = 3600
START_TIMEOUT = 180
# A large or modded world can take minutes to save. The unit limits leave room
# for the stop command, a SIGTERM to Java and the backup copy.
STOP_TIMEOUT = 180
TERM_TIMEOUT = 30
UNIT_STOP_TIMEOUT = STOP_TIMEOUT + TERM_TIMEOUT + 90
POLL = 1
ACTIVE = "('starting','running','stopping')"
MODES = ("new", "creative", "flat")
LAN_NETWORKS = [ipaddress.ip_network(s) for s in ("192.168.0.0/16", "10.0.0.0/8", "172.16.0.0/12")]
COMMANDS = {
    "players": "list", "ticks": "tick query", "save": "save-all flush",
    "day": "time set day", "night": "time set night",
    "clear": "weather clear", "rain": "weather rain",
}
PLAYER_COMMANDS = {
    "op": "op", "deop": "deop", "kick": "kick", "creative": "gamemode creative",
    "survival": "gamemode survival", "adventure": "gamemode adventure", "spectator": "gamemode spectator",
}
RESPONSES = {
    "players": game_night.PLAYER_LIST,
    "save": r"Saved the (?:game|world)\.?",
    "day": r"Set (?:the time to \d+|minecraft:overworld to time marker minecraft:day)",
    "night": r"Set (?:the time to \d+|minecraft:overworld to time marker minecraft:night)",
    "clear": r"Set the weather to clear", "rain": r"Set the weather to rain",
    "op": r"Made [A-Za-z0-9_]+ a server operator",
    "deop": r"Made [A-Za-z0-9_]+ no longer a server operator",
    "kick": r"Kicked [A-Za-z0-9_]+(?:: Kicked by an operator)?",
}
CONSOLE_REPLY = re.compile(
    r"\[[\d:]+\] \[Server thread/INFO\]"
    r"(?: \[(?:minecraft/|net\.minecraft\.server\.(?:dedicated\.)?)(?:DedicatedServer|MinecraftServer)/?\])?: (.+)")


def read_reply(stream, action, *, guard_join=False):
    """Match known server replies only. Chat, addresses and arbitrary logs stay private."""
    deadline = time.monotonic() + 2.5
    buf = b""
    ticks = []
    while time.monotonic() < deadline:
        lines = (buf + stream.read(8192)).split(b"\n")
        buf = lines.pop()[-2048:]
        if guard_join and (buf or any(b"joined the game" in raw for raw in lines)):
            return ""  # Even a join batched with the empty list must prevent a handoff.
        player_reply = None
        for raw in lines:
            line = raw.decode("utf-8", "replace").strip()
            match = CONSOLE_REPLY.fullmatch(line)
            if not match:
                # Vanilla includes the average as a continuation of the target-rate line.
                if action == "ticks" and ticks and ticks[-1].startswith("Target tick rate:"):
                    average = re.fullmatch(r"(Average time per tick: [\d.]+ms)(?: \(Target: [\d.]+ms\))?", line)
                    if average:
                        ticks.append(average[1])
                continue
            # Fabric 26.3 emits console responses as "System chat: ...".
            payload = match[1].removeprefix("System chat: ")
            if player_reply and player_reply.startswith("There are 0/"):
                # Legacy names follow on a second line. A zero followed by
                # nonempty server output cannot authorize an automatic stop.
                return ""
            if guard_join and action == "players" and payload.startswith("There are "):
                # Multiple replies (including a delayed list), or an unfamiliar
                # player format, cannot establish that the world is empty.
                if player_reply is not None or len(payload) > 500 or not game_night.PLAYER_LIST.fullmatch(payload):
                    return ""
                player_reply = payload
                continue
            if action == "ticks" and not payload.startswith(("<", "System chat:")):
                ticks.extend(re.findall(r"(?:Target tick rate: [\d.]+ per second|"
                                        r"Average time per tick: [\d.]+ms|P95: [\d.]+ms)", payload))
                if any(t.startswith("P95:") for t in ticks):
                    return " · ".join(ticks)[:500]
            elif action in RESPONSES and re.fullmatch(RESPONSES[action], payload):
                return payload[:500]
            elif action in PLAYER_COMMANDS and re.fullmatch(
                    r"Set [A-Za-z0-9_]{1,16}'s game mode to (?:Creative|Adventure|Spectator|Survival) Mode", payload):
                return payload[:500]
        if player_reply is not None:
            return player_reply
        time.sleep(.1)
    if guard_join:
        return None  # A clean timeout, distinct from evidence of a join.
    return " · ".join(ticks)[:500] or "Command sent. Minecraft hasn’t confirmed it yet."


def _literal(directory, action, uuid, name):
    if isinstance(action, str) and action in COMMANDS and uuid is None and name is None:
        return COMMANDS[action]
    if not isinstance(action, str) or action not in PLAYER_COMMANDS:
        raise ValueError("Unknown server command.")
    if (not isinstance(name, str) or not re.fullmatch(r"[A-Za-z0-9_]{1,16}", name)
            or not isinstance(uuid, str) or not re.fullmatch(r"[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}", uuid)):
        raise ValueError("Choose a listed player.")
    cache = directory / "usercache.json"
    try:
        players = json.loads(cache.read_text()) if cache.is_file() and not cache.is_symlink() else []
    except (OSError, ValueError):
        players = []
    if isinstance(players, list):
        matches = [p for p in players if isinstance(p, dict)
                   and (p.get("uuid") == uuid or str(p.get("name", "")).lower() == name.lower())]
        if len(matches) == 1 and matches[0].get("uuid") == uuid and matches[0].get("name") == name:
            return PLAYER_COMMANDS[action] + " " + name
    raise ValueError("The player list changed. Refresh before retrying.")


def _lan_address():
    """Select a single local IPv4 address. Never fall back to a wildcard."""
    address = os.getenv("GAME_HARBOR_BIND", "")
    subnet = os.getenv("GAME_HARBOR_SUBNET", "")
    try:
        net = ipaddress.IPv4Network(subnet)
        if ipaddress.IPv4Address(address) in net and any(net.subnet_of(r) for r in LAN_NETWORKS):
            return address
    except ValueError:
        pass
    return ""


def _startup_error(err):
    # Guests can see this status. Do not copy paths, commands or raw exceptions into it.
    if isinstance(err, OSError):
        if err.errno in (errno.ENOSPC, errno.EDQUOT):
            return "The host is out of space. Free disk space and retry."
        if isinstance(err, PermissionError):
            return "Game Harbor cannot access the server files. Check their permissions on the host."
        return "Check the host’s server files, Java installation and free disk space."
    if isinstance(err, sqlite3.Error):
        return "The host could not update the world list. Check disk space and try again."
    if isinstance(err, subprocess.SubprocessError):
        return "The game process failed. Check the server log and installed Java version."
    reason = str(err)
    if reason.startswith(("Could not install Forge ", "Could not install NeoForge ")):
        return "The mod loader could not be installed. Check the host connection and installer.log."
    if "compression library" in reason:
        return "Could not verify the Forge compression library. Check the host connection."
    major = re.search(r"(?:Java|OpenJDK|Temurin) (8|17|21|25)\b", reason)
    if major:
        return f"Could not prepare Java {major[1]}. Check the host connection and free space or install Temurin {major[1]}."
    if "port" in reason.lower() and "unavailable" in reason:
        return "The Minecraft port is unavailable. Stop the other server and retry."
    if "connection" in reason or "download" in reason:
        return "A server download failed. Check the host connection and try again."
    return "Check the selected pack, Minecraft version and server files on the host."


def _requirements(bind, pack="vanilla"):
    if not bind:
        return "Connect the host PC to the home network."
    if not os.access(SYSTEMD_RUN, os.X_OK):
        return "The local service manager is required."
    if pack == "fabric26":
        if not fabric.available():
            return "The cached Minecraft 26.3 Fabric server is incomplete."
    elif pack not in ("catalog","release"):
        if not os.access(JAVA, os.X_OK) and not managed_java.available():
            return "Install OpenJDK 21 on the host PC."
        if not JAR.is_file() or JAR.is_symlink():
            return "Ask the host to open Set up Minecraft and download the default server."
    if not eula_accepted():
        return "Read and accept the Minecraft EULA in Set up Minecraft."
    return ""


def eula_accepted():
    try:
        lines = EULA.read_text().splitlines() if not EULA.is_symlink() else []
    except (OSError, UnicodeError):
        return False
    return [s.strip() for s in lines if s.strip() and not s.lstrip().startswith("#")] == ["eula=true"]


def _check_port(bind, port=None):
    port = PORT if port is None else port
    try:
        with socket.socket() as sock:
            # As Java does: a just-closed server's connections must not hold the port.
            sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            sock.bind((bind, port))
    except OSError:
        raise ValueError(f"LAN port {port} is unavailable on the host PC.") from None


def _copy_world(source, target):
    """Reject links, special files and incomplete saves. Never merge directories."""
    def check(folder, names):
        for name in names:
            p = Path(folder) / name
            if p.is_symlink() or not (p.is_file() or p.is_dir()):
                raise ValueError("Unsafe file in saved world.")
        return []

    if source.is_symlink() or not (source / "level.dat").is_file():
        raise ValueError("The saved world is incomplete.")
    shutil.copytree(source, target, ignore=check)


def _settings(row):
    return server_options.validate(json.loads(row["_options"]))


def _free_game_port(bind):
    for port in (PORT, *range(25578, 25629)):
        try:
            _check_port(bind, port)
            return port
        except ValueError:
            continue
    raise ValueError("No free Minecraft port on the selected home network.")


def _session_port(row):
    if row["_friend_game"]:
        return friend_games.MINECRAFT_PORT
    return (row["_game_port"] if "_game_port" in row.keys() else None) or PORT


def _check_session_port(row):
    if row["_friend_game"]:
        _check_port(row["_bind"], friend_games.MINECRAFT_PORT)
    else:
        _check_port(row["_bind"], _session_port(row))


def _public(row):
    port = _session_port(row)
    result = {k: row[k] for k in row.keys() if not k.startswith("_")}
    modded = row["modpack"] == "fabric26"
    result.update(version=fabric.VERSION if modded else row["_base_version"], loader=fabric.LOADER if modded else "",
                  **_settings(row),
                  port=port, backup=bool(row["backup"]),
                  address=f"{row['_bind']}:{port}" if row["status"] == "running" else "")
    if row["modpack"] == "vanilla" and row["mod_revision"]:
        result["version"] = row["mod_revision"]
    if row["modpack"] == "catalog":
        meta = json.loads(row["_profile"])
        result.update(pack_title=meta["title"], version=meta["version"], loader=meta["loader"])
        if meta.get("syncCode"):
            result["syncCode"] = meta["syncCode"]
    return result


def _with_size(root, item):
    if item["backup"]:
        item["backupBytes"] = copies.size(root / item["id"] / "backup")
    return item


class Harbor:
    vault_worlds = staticmethod(vault_worlds)

    def __init__(self, root: Path):
        self.root = Path(root).resolve()
        self.root.mkdir(parents=True, mode=0o700, exist_ok=True)
        self.bind = _lan_address()
        self.nights = None
        with self._db() as db:
            db.execute("""CREATE TABLE IF NOT EXISTS requests (
                id TEXT PRIMARY KEY, game TEXT, actor TEXT, world TEXT, hours INTEGER,
                created INTEGER, expires INTEGER, status TEXT, message TEXT,
                backup INTEGER DEFAULT 0, _mode TEXT, _bind TEXT, _started INTEGER DEFAULT 0
            )""")
            db.execute("""CREATE TABLE IF NOT EXISTS controls (
                id TEXT PRIMARY KEY, action TEXT, uuid TEXT, name TEXT, queued INTEGER, reply TEXT
            )""")
            game_night.install(db)
            open_door.install(db)
            story_sessions.install(db)
            server_health.install(db)
            columns = {r["name"] for r in db.execute("PRAGMA table_info(requests)")}
            if "_game_port" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _game_port INTEGER")
            if "modpack" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN modpack TEXT NOT NULL DEFAULT 'vanilla'")
            if "mod_revision" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN mod_revision TEXT NOT NULL DEFAULT ''")
            if "world_name" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN world_name TEXT NOT NULL DEFAULT ''")
            if "_options" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _options TEXT NOT NULL DEFAULT '{}'")
            if "_friend_game" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _friend_game TEXT NOT NULL DEFAULT ''")
            if "_profile" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _profile TEXT NOT NULL DEFAULT ''")
            if "_trial" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _trial INTEGER NOT NULL DEFAULT 0")
            if "_trial_ready" not in columns:
                db.execute("ALTER TABLE requests ADD COLUMN _trial_ready INTEGER NOT NULL DEFAULT 0")
            if "_base_version" not in columns:
                # Earlier builds used 1.21.4 whenever mod_revision was empty.
                db.execute("ALTER TABLE requests ADD COLUMN _base_version TEXT NOT NULL DEFAULT '1.21.4'")

    @contextmanager
    def _db(self):
        with closing(sqlite3.connect(self.root / "harbor.sqlite", timeout=5)) as db, db:
            db.row_factory = sqlite3.Row
            db.execute("BEGIN IMMEDIATE")
            yield db

    @staticmethod
    def _get(db, id):
        if not isinstance(id, str) or not re.fullmatch("[0-9a-f]{32}", id):
            raise ValueError("Request not found.")
        row = db.execute("SELECT * FROM requests WHERE id=?", (id,)).fetchone()
        if not row:
            raise ValueError("Request not found.")
        return row

    def catalog(self):
        reason = _requirements(self.bind)
        games = [dict(id="minecraft", name="Minecraft Java", version=VERSION, available=not reason,
                      reason=reason, profileReady=not _requirements(self.bind, "catalog"),
                      ram_gb=RAM_GB, players=PLAYERS, port=PORT)]
        games.append(dict(id="valheim",name="Valheim",available=False,version="",
                          reason="Use Valheim worlds in Game Harbor for dedicated hosting.",setup="/api/valheim"))
        settings = server_options.choices()
        return dict(games=games, worlds=list(MODES), hours=settings["hours"], settings=settings)

    @staticmethod
    def night_address(row):
        return _public(row)["address"]

    def prepared_packs(self):
        if __package__:
            from . import pack_choice
        else:
            import pack_choice
        return pack_choice.handle(self, None)["profiles"]

    def check_night_requirements(self, selected, online=False, pack=""):
        if online:
            _check_port(self.bind, friend_games.MINECRAFT_PORT)
        # A chosen release can equal VERSION and still require a different runtime.
        if selected and not runtimes.MC.fullmatch(selected):
            raise ValueError("The backup specifies an unsupported Minecraft version.")
        reason = _requirements(self.bind, "catalog" if pack else "release" if selected else "vanilla")
        if reason:
            raise ValueError(reason)
        if selected:
            profile_session.ready({"version":selected})
        if pack:
            profile_session.ready(runtimes.profile(self.root, pack))
        if shutil.disk_usage(self.root).free < 4 * 2**30:
            raise ValueError("Free at least 4 GB on the host PC first.")

    def tick(self):
        # Only the service timer drives the scheduler. Reads and console commands
        # may refresh ordinary request state, but must never trigger a launch.
        self._maintain()
        if self.nights:
            self.nights.tick()

    def _maintain(self):
        now = int(time.time())
        interrupted = ""
        with self._db() as db:
            db.execute("""UPDATE requests SET status='expired', message='Approval window expired.'
                          WHERE status='pending' AND expires<=?""", (now,))
            db.execute("""UPDATE requests SET status='stopping', message='Time is up. Saving the world.'
                          WHERE status IN ('starting','running') AND hours>0 AND expires<=?""", (now,))
            # The supervisor holds the file lock for its entire lifetime.
            # Recover after abrupt exits or a reboot, without trusting a stale PID.
            row = db.execute(f"SELECT id FROM requests WHERE status IN {ACTIVE} AND _started<=?",
                             (now - 60,)).fetchone()
            if row:
                with (self.root / "active.lock").open("a") as lock:
                    try:
                        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
                    except BlockingIOError:
                        return
                    db.execute("""UPDATE requests SET status='failed', message='Hosting was interrupted.'
                                  WHERE id=?""", (row["id"],))
                    interrupted = row["id"]
                    open_door.finish(self, db, interrupted)
        if interrupted and _was_ready(self.root / interrupted / "console.log"):
            self._salvage(interrupted)

    def _recoverable(self, id):
        """A world that a server ran. A half-staged copy has no console log."""
        directory = self.root / id
        return (directory / "console.log").is_file() and (directory / "world/level.dat").is_file()

    def _recover(self, id, message):
        """Copy an ended session's world into its backup. The original is only read."""
        directory = self.root / id
        with (self.root / "recover.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX)
            if not (directory / "backup").is_dir():
                if not self._recoverable(id):
                    raise ValueError("This session has no saved world to recover.")
                shutil.rmtree(directory / "backup.partial", ignore_errors=True)
                _copy_world(directory / "world", directory / "backup.partial")
                (directory / "backup.partial").rename(directory / "backup")
        with self._db() as db:
            db.execute("""UPDATE requests SET status='stopped',backup=1,message=?
                          WHERE id=? AND status IN ('failed','stopped') AND backup=0""", (message, id))

    def _salvage(self, id, hint=""):
        """After a playable world ends badly, make a copy of it selectable on every client."""
        try:
            self._recover(id, "Minecraft stopped unexpectedly. A copy of the last saved world "
                              "is available. Check it before relying on it." + hint)
        except (OSError, ValueError, sqlite3.Error):
            pass  # The session stays failed. Resume world can retry.

    def resume(self, id, actor, owner=False, direct=False):
        """Start a copy of an ended world, for its player or the owner. The original stays as it is."""
        self._maintain()
        with self._db() as db:
            row = self._get(db, id)
        if row["_trial"] or (not owner and row["actor"] != actor):
            raise PermissionError("This save is unavailable through normal hosting.")
        if row["status"] not in ("stopped", "failed"):
            raise ValueError("This session cannot be resumed.")
        if not row["backup"]:
            try:
                self._recover(id, "Recovered a copy of the last saved world. Check it before relying on it.")
            except OSError:
                raise ValueError("Could not copy the world. Check free space and the session folder.") from None
        options = _settings(row)
        del options["seed"]
        pack = row["modpack"]
        options.update(game=row["game"], world="copy:" + id, hours=row["hours"], modpack=pack)
        if pack != "vanilla":
            options["mod_revision"] = row["mod_revision"]
        return self.request_world(row["actor"], options, owner=owner,
                                  direct=direct if pack == "vanilla" else
                                  (pack == "fabric26" or row["actor"] != OWNER) and (owner or direct))

    def list_requests(self, actor: str, owner: bool = False):
        self._maintain()
        with self._db() as db:
            rows = db.execute(f"""SELECT * FROM requests WHERE _trial=0 AND (actor=? OR ?)
                                  ORDER BY status IN {ACTIVE} DESC, status='pending' DESC,
                                           rowid DESC""", (actor, owner)).fetchall()
            result = []
            for position, row in enumerate(rows):
                recoverable = (row["status"] in ("stopped", "failed") and not row["backup"]
                               and self._recoverable(row["id"]))
                # Limit old requests, never a world that can still be played.
                if position >= 100 and not row["backup"] and not recoverable:
                    continue
                item = _with_size(self.root, _public(row))
                if recoverable:
                    item["recoverable"] = True
                result.append(item)
            if owner:
                for row in result:
                    if row["status"] == "running":
                        last = db.execute("SELECT action,reply FROM controls WHERE id=?", (row["id"],)).fetchone()
                        if last:
                            row.update(last_command=last["action"], reply=last["reply"] or "Command queued for Game Harbor.")
            return result

    def command(self, id, action):
        """Called only by the owner console. Guests have no command route."""
        if not isinstance(action, str) or action not in COMMANDS:
            raise ValueError("Choose a supported server command.")
        return self._queue(id, action, None, None)

    def player_command(self, id, uuid, name, action):
        if not isinstance(action, str) or action not in PLAYER_COMMANDS:
            raise ValueError("Choose a supported player command.")
        return self._queue(id, action, uuid, name)

    def _queue(self, id, action, uuid, name):
        self._maintain()
        with self._db() as db:
            row = self._get(db, id)
            if row["status"] != "running" or (row["hours"] and time.time() >= row["expires"]):
                raise ValueError("Select a running Game Harbor server.")
            if db.execute("SELECT 1 FROM controls WHERE id=? AND reply IS NULL", (id,)).fetchone():
                raise ValueError("Wait for the current command to finish.")
            _literal(self.root / id, action, uuid, name)
            db.execute("INSERT OR REPLACE INTO controls VALUES (?,?,?,?,?,NULL)",
                       (id, action, uuid, name, int(time.time())))
            return dict(_public(row), last_command=action, reply="Command queued for Game Harbor.")

    def _forward(self, id, control, proc, stream):
        action = control["action"]
        if time.time() - control["queued"] > 8:
            reply = "Command expired. Check the server before retrying."
        else:
            try:
                command = _literal(self.root / id, action, control["uuid"], control["name"])
            except ValueError:
                reply = "Player or command changed. Refresh and try again."
            else:
                stream.seek(0, 2)
                proc.stdin.write((command + "\n").encode("ascii"))
                proc.stdin.flush()
                reply = read_reply(stream, action)
        try:
            with self._db() as db:
                db.execute("UPDATE controls SET reply=? WHERE id=?", (reply, id))
        except sqlite3.OperationalError:
            return reply  # Saved by the next poll, so the command is not sent twice.

    def quick_vanilla(self, actor, version, owner, *, options=None):
        if __package__:
            from . import minecraft_versions
        else:
            import minecraft_versions
        if (not isinstance(version,str) or not runtimes.MC.fullmatch(version)
                or version not in minecraft_versions.releases(self.root)):
            raise ValueError("Choose a supported Minecraft release.")
        profile_session.ready({"version":version})
        if options is not None:
            if not owner or actor != OWNER:
                raise PermissionError()
            return self.create(actor, options, release=version, direct=True)
        return self.request_world(actor, dict(game="minecraft",world="new",hours=0),
                                  owner=owner,release=version)

    def request_world(self, actor, options, *, owner=False, release="", direct=False):
        """Dispatch the owner's explicit quick start, or queue a guest request."""
        request = self.create(actor,options,release=release,immediate=owner,direct=direct)
        if not owner or direct:
            return request
        try:
            return self.decide(request["id"],True)
        except (ValueError, OSError):
            with self._db() as db:
                db.execute("UPDATE requests SET status='cancelled',message='Quick start cancelled.' "
                           "WHERE id=? AND status='pending'",(request["id"],))
            raise

    def prism_profiles(self):
        """Expose only the reviewed server manifest needed to match a local Prism instance."""
        result = []
        try:
            rows = runtimes.handle(self, None)["profiles"]
        except (OSError, ValueError, KeyError, TypeError, AttributeError):
            return result
        for row in rows:
            try:
                revision = row["revision"]
                _, meta = runtimes._load(self.root, revision)
                if not all(re.fullmatch(r"[A-Za-z0-9]{8}", meta[k]) for k in ("project","release")):
                    continue
                required = {"Server-mod-" + digest[:12] + ".jar": digest for digest in meta["files"]}
                if not required or len(required) != len(meta["files"]):
                    continue
                result.append(dict(project=meta["project"], release=meta["release"], revision=revision,
                                   minecraft=meta["version"], loader=meta["loader"].split()[-1],
                                   required=required))
            except (OSError, ValueError, KeyError, TypeError, AttributeError):
                continue
        return result

    def create(self, actor: str, data: dict, *, release="", immediate=False, direct=False, night_id=None, door=None, trial=False):
        if not isinstance(actor, str) or not actor.strip() or len(actor) > 128 or not actor.isprintable():
            raise ValueError("A paired account is required.")
        if not isinstance(data, dict) or set(data) - {"game", "world", "hours", "modpack", "mod_revision"} - server_options.KEYS:
            raise ValueError("Unknown hosting option.")
        game = data.get("game")
        pack = data.get("modpack", "vanilla")
        if game != "minecraft" or pack not in ("vanilla", "fabric26", "catalog"):
            raise ValueError("Choose a supported game and modpack.")
        if pack != "vanilla" and actor != OWNER and not direct:
            raise PermissionError("Only Host can request a Fabric pack.")
        # Copies inherit the original release. Never open a newer save with
        # the default (potentially older) Minecraft installation.
        world = data.get('world','new')
        if trial and (actor != OWNER or not direct or night_id is not None or door is not None
                      or not isinstance(world, str) or not re.fullmatch("copy:[a-f0-9]{32}", world)):
            raise PermissionError()
        bind = "127.0.0.1" if trial else self.bind
        if pack == 'vanilla' and isinstance(world,str) and re.fullmatch('copy:[a-f0-9]{32}',world):
            with self._db() as db:
                previous = db.execute("SELECT mod_revision,_base_version FROM requests WHERE id=? AND actor=? "
                                      "AND modpack='vanilla' AND backup=1 AND status='stopped'",
                                      (world[5:],actor)).fetchone()
            if previous and (previous['mod_revision'] or previous['_base_version'] != VERSION):
                release = previous['mod_revision'] or previous['_base_version']
                if not runtimes.MC.fullmatch(release):
                    raise ValueError("The backup specifies an unsupported Minecraft version.")
                profile_session.ready({"version":release})
        if direct and pack == "catalog":
            if world not in MODES and not (isinstance(world,str) and re.fullmatch("copy:[0-9a-f]{32}", world)):
                raise ValueError("Choose a fresh world or your own backup for this prepared server pack.")
            allowed = self.prepared_packs() if actor == OWNER else self.prism_profiles()
            if not any(row["revision"] == data.get("mod_revision") for row in allowed):
                raise ValueError("The prepared server pack changed. Check the pack again.")
        reason = _requirements(bind, "release" if release else pack)
        if reason:
            raise ValueError(reason)
        revision = fabric.fingerprint(fabric.inventory()) if pack == "fabric26" else release
        profile = ""
        if pack == "catalog":
            revision = data.get("mod_revision")
            meta = runtimes.profile(self.root, revision)
            profile_session.ready(meta)
            receipt = runtimes.sync_code(runtimes._load(self.root, revision)[1])
            profile = json.dumps(dict(title=meta["title"], version=meta["version"],
                                      loader=meta["loader"], syncCode=receipt))
        if data.get("mod_revision", revision) != revision:
            raise ValueError("The installed Fabric mods changed. Refresh the pack check.")
        world, hours = data.get("world", "new"), data.get("hours", 0)
        if type(hours) is not int or hours not in server_options.choices()["hours"]:
            raise ValueError("Choose Run until stopped or a timer of 1, 2 or 4 hours.")
        settings = server_options.validate(data)
        if settings["seed"] and world not in MODES:
            raise ValueError("A saved world already has a seed. Clear the seed to continue.")
        if not isinstance(world, str):
            raise ValueError("Choose a Game Harbor world.")
        world_name = ""
        if re.fullmatch("vault:[0-9a-f]{64}", world):
            if pack != "fabric26" or actor != OWNER:
                raise ValueError("Only the host’s Fabric sessions can use Save Vault worlds.")
            world_name, _ = harbor_vault.lookup(world)
        elif world not in MODES and not re.fullmatch("copy:[0-9a-f]{32}", world):
            raise ValueError("Choose a Game Harbor world.")
        self._maintain()
        with self._db() as db:
            if night_id is not None:
                plan = game_night.current(db)
                if (not plan or actor != OWNER or plan["id"] != night_id or plan["status"] != "firing"
                        or (plan["world"] != world and not
                            (world == "new" and plan["pack"] and plan["world"] == "pack:" + plan["pack"]))):
                    raise ValueError("Game Night is no longer ready to launch.")
                if plan["pack"]:
                    if pack != "catalog" or revision != plan["pack"] or meta["version"] != plan["version"]:
                        raise ValueError("The selected modpack changed. Choose the world again.")
                elif pack != "vanilla" or (revision or VERSION) != plan["version"]:
                    raise ValueError("The selected Minecraft version changed.")
            if (immediate or direct or night_id is not None) and db.execute(f"SELECT 1 FROM requests WHERE status IN {ACTIVE}").fetchone():
                raise ValueError("Stop the active Minecraft server before starting another.")
            count, own = db.execute("""SELECT count(*),sum(actor=?) FROM requests
                                       WHERE status='pending'""", (actor,)).fetchone()
            if night_id is None and (own or count >= 16):
                raise ValueError("Wait for the pending request or cancel it first.")
            mode = "new" if world_name else world
            if world.startswith("copy:"):
                source = db.execute("""SELECT * FROM requests WHERE id=? AND actor=? AND game=?
                                       AND _trial=0 AND status='stopped' AND backup=1
                                       AND (? OR (modpack=? AND (mod_revision=? OR
                                            (modpack='vanilla' AND mod_revision='' AND _base_version=?))))""",
                                    (world[5:], actor, game, trial, pack, revision, revision or VERSION)).fetchone()
                if not source or not (self.root / world[5:] / "backup" / "level.dat").is_file():
                    raise ValueError("That backup is unavailable.")
                if trial:
                    if pack == "fabric26" and source["mod_revision"] != revision:
                        raise ValueError("The original Fabric mods changed. Choose a prepared pack for this save.")
                    if source["_friend_game"]:
                        raise ValueError("Choose a home-network save.")
                    version = meta["version"] if pack == "catalog" else fabric.VERSION if pack == "fabric26" else release or VERSION
                    if _public(source)["version"] != version:
                        raise ValueError("Choose a pack for the exact Minecraft version of this save.")
                    plan = game_night.current(db)
                    if plan and plan["status"] not in game_night.CLOSED and plan["starts"] <= time.time()+3600+game_night.LEAD+game_night.TRIAL_BUFFER:
                        raise ValueError("Game Night is due soon. Run this trial after it ends.")
                mode = source["_mode"]
            id, now = night_id or secrets.token_hex(16), int(time.time())
            db.execute("""INSERT INTO requests (id,game,actor,world,hours,created,expires,status,message,
                          _mode,_bind,modpack,mod_revision,world_name,_profile,_options,_base_version,_trial)
                          VALUES (?,?,?,?,?,?,?,'pending','Waiting for the host to approve.',?,?,?,?,?,?,?,?,?)""",
                       (id, game, actor, world, hours, now, now + REQUEST_TTL, mode, bind, pack, revision, world_name, profile, json.dumps(settings),VERSION,int(trial)))
            request = _public(self._get(db, id))
            if trial:
                ram_gb = self._approve(db, self._get(db, id))
            elif door is not None:
                open_door.claim(self, db, door, self._get(db, id))
                ram_gb = self._approve(db, self._get(db, id))
            elif night_id is not None:
                # The owner approved a specific route and player list. A settings
                # change between claiming and dispatching must never widen access.
                config = self.nights.launch_config(plan)
                db.execute("UPDATE requests SET _friend_game=? WHERE id=?", (config, id))
                # No user-visible pending request or opportunity for a second approval.
                ram_gb = self._approve(db, self._get(db, id))
        if night_id is not None or door is not None or trial:
            return self._dispatch(id, hours, ram_gb)
        if not direct:
            return request
        try:
            return self.decide(id, True)
        except Exception:
            with self._db() as db:
                db.execute("UPDATE requests SET status='cancelled',message='Could not start this world.' WHERE id=? AND status='pending'",(id,))
            raise

    def decide(self, id: str, approve: bool):
        if type(approve) is not bool:
            raise ValueError("Choose approve or decline.")
        self._maintain()
        with self._db() as db:
            row = self._get(db, id)
            if row["status"] != "pending" or row["expires"] <= time.time():
                raise ValueError("This request is no longer pending.")
            if not approve:
                db.execute("UPDATE requests SET status='declined',message='The host declined this request.' WHERE id=?", (id,))
                return _public(self._get(db, id))
            ram_gb = self._approve(db, row)
        return self._dispatch(id, row["hours"], ram_gb)

    def _approve(self, db, row):
        id = row["id"]
        if db.execute(f"SELECT 1 FROM requests WHERE status IN {ACTIVE}").fetchone():
            raise ValueError("Stop the active Game Harbor server first.")
        selected = row["modpack"] == "vanilla" and row["mod_revision"]
        reason = _requirements(row["_bind"], "release" if selected else row["modpack"])
        if reason:
            raise ValueError(reason)
        if selected:
            profile_session.ready({"version":selected})
        if row["modpack"] == "fabric26" and fabric.fingerprint(fabric.inventory()) != row["mod_revision"]:
            raise ValueError("The Fabric pack changed. Submit a fresh request.")
        if row["modpack"] == "catalog":
            profile_session.ready(runtimes.profile(self.root, row["mod_revision"]))
        if row["world"].startswith("vault:"):
            harbor_vault.lookup(row["world"])
        if row["_friend_game"]:
            _check_session_port(row)
        else:
            db.execute("UPDATE requests SET _game_port=? WHERE id=?", (_free_game_port(row["_bind"]), id))
        if shutil.disk_usage(self.root).free < 4 * 2**30:
            raise ValueError("Free at least 4 GB on the host PC first.")
        ram_gb = _settings(row)["ram_gb"]
        start = int(time.time())
        db.execute("""UPDATE requests SET status='starting',message='Approved. Starting Minecraft.',
                      _started=?,expires=? WHERE id=?""", (start, start + row["hours"] * 3600 if row["hours"] else 0, id))
        return ram_gb

    def _dispatch(self, id, hours, ram_gb):
        # Commit approval before dispatch. A second tap cannot start a second service.
        try:
            self._launch(id, hours, ram_gb)
        except (OSError, subprocess.SubprocessError):
            with self._db() as db:
                if db.execute("""UPDATE requests SET status='failed',message='Could not start the hosting service.'
                                 WHERE id=? AND status='starting'""", (id,)).rowcount:
                    open_door.finish(self, db, id)
        with self._db() as db:
            return _public(self._get(db, id))

    def _launch(self, id, hours, ram_gb):
        subprocess.run([
            SYSTEMD_RUN, "--user", "--quiet", "--collect", "--service-type=exec",
            # The user manager may have a different HOME than this installation.
            f"--setenv=HOME={Path.home()}",
            "--unit=game-harbor-local-" + id, f"--property=MemoryMax={ram_gb}G",
            "--property=CPUQuota=300%", "--property=TasksMax=512", "--property=Nice=5",
            "--property=UMask=0077", "--property=NoNewPrivileges=yes",
            "--property=ProtectSystem=strict", "--property=ProtectHome=read-only",
            f"--property=ReadWritePaths={self.root}", "--property=PrivateTmp=yes",
            "--property=KillMode=mixed", f"--property=TimeoutStopSec={UNIT_STOP_TIMEOUT}s",
            *([f"--property=RuntimeMaxSec={hours * 3600 + UNIT_STOP_TIMEOUT}s"] if hours else []),
            "/usr/bin/python3", "-I", "-B", str(Path(__file__).resolve()), "--worker", str(self.root), id
        ], timeout=10, check=True, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def stop(self, id: str, actor: str, owner: bool = False):
        self._maintain()
        with self._db() as db:
            row = self._get(db, id)
            if not owner and row["actor"] != actor:
                raise PermissionError("This server belongs to a different account.")
            if row["status"] == "pending":
                db.execute("UPDATE requests SET status='cancelled',message='Request cancelled.' WHERE id=?", (id,))
            elif row["status"] in ("starting", "running"):
                db.execute("UPDATE requests SET status='stopping',message='Saving and stopping the world. Mods can take a minute to close.' WHERE id=?", (id,))
            elif row["status"] != "stopping":
                raise ValueError("This request is already closed.")
            return _public(self._get(db, id))

    def shutdown(self):
        """Long-running worlds have their own service and survive Forge reloads."""
        with self._db() as db:
            db.execute("""UPDATE requests SET status='stopping',message='the host PC is ending the session.'
                          WHERE status IN ('starting','running')""")

    def _prepare(self, row, runtime=None):
        directory = self.root / row["id"]
        directory.mkdir(mode=0o700)
        selected = row["modpack"] == "vanilla" and row["mod_revision"]
        reason = _requirements(row["_bind"], "release" if selected else row["modpack"])
        if reason:
            raise ValueError(reason)
        # Stage a private copy and check the exact bits that Java will run.
        if selected:
            if row["status"]!="starting" or not runtimes.MC.fullmatch(selected):
                raise ValueError("Approve a supported version before staging.")
            if __package__:
                from . import minecraft_versions
            else:
                import minecraft_versions
            minecraft_versions.install(self.root,selected)
            minecraft_versions.stage(self.root,selected,directory)
        elif row["modpack"] == "fabric26":
            fabric.stage(directory, row["mod_revision"])
        elif row["modpack"] == "catalog":
            # Only decide() reaches starting: the host's approval, or a direct start of a pack Host prepared.
            if row["status"] != "starting":
                raise ValueError("The server pack must be approved before staging.")
            runtimes.stage(self.root, row["mod_revision"], directory, runtime=runtime)
        else:
            jar = directory / "server.jar"
            shutil.copyfile(JAR, jar)
            with jar.open("rb") as source:
                if hashlib.file_digest(source, "sha256").hexdigest() != JAR_SHA256:
                    raise ValueError("The cached Minecraft server has changed.")
        shutil.copyfile(EULA, directory / "eula.txt")
        if row["world"].startswith("copy:"):
            original = self.root / row["world"][5:]
            if any(path.is_symlink() for path in (original, original/"backup", original/"backup/level.dat")):
                raise ValueError("The saved world is unavailable.")
            if row["_trial"] and shutil.disk_usage(self.root).free < 2 * copies.size(original / "backup") + 4 * 2**30:
                raise ValueError("Free space for the trial and its backup first.")
            open_door.verify(self, row)
            _copy_world(self.root / row["world"][5:] / "backup", directory / "world")
        elif row["world"].startswith("vault:"):
            if row["modpack"] != "fabric26" or row["actor"] != OWNER or row["status"] != "starting":
                raise ValueError("This Save Vault request was not approved.")
            harbor_vault.stage(row["world"], directory)
        mode = row["_mode"]
        remote = bool(row["_friend_game"])
        port = _session_port(row)
        access = "white-list=true\nenforce-whitelist=true" if remote else "white-list=false"
        legacy = row["modpack"] == "catalog" and json.loads(row["_profile"])["version"] == "1.12.2"
        gamemode = "survival" if mode == "new" else "creative"
        level_type = "minecraft\\:" + ("flat" if mode == "flat" else "normal")
        if legacy:
            gamemode = "0" if mode == "new" else "1"
            level_type = "flat" if mode == "flat" else "default"
        (directory / "server.properties").write_text(
            f"server-ip={row['_bind']}\nserver-port={port}\n"
            f"{server_options.properties(_settings(row), legacy=legacy)}"
            f"gamemode={gamemode}\nlevel-type={level_type}\n"
            "level-name=world\nonline-mode=true\nenforce-secure-profile=true\n"
            "enable-rcon=false\nenable-query=false\nenable-command-block=false\n"
            f"spawn-protection=0\n{access}\n"
            "motd=Game Harbor\n")
        return directory

    def _worker(self, id, quitting):
        with story_sessions.Session(self.root) as story, (self.root / "active.lock").open("a") as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            with self._db() as db:
                row = self._get(db, id)
                if row["status"] == "stopping":
                    db.execute("UPDATE requests SET status='stopped',message='Launch cancelled.' WHERE id=?", (id,))
                    open_door.finish(self, db, id)
                    return
                if row["status"] != "starting":
                    return
            self._played = False
            self._crash_hint = ""
            try:
                status, message, backup = self._serve(row, quitting, story)
            except (OSError, ValueError, subprocess.SubprocessError, sqlite3.Error) as err:
                status, message, backup = "failed", _startup_error(err), False
                print(f"Minecraft session {id} failed ({type(err).__name__}). {message}", file=sys.stderr)
            self._record(id, status, message, backup)
        if status == "failed" and self._played:
            self._salvage(id, self._crash_hint)

    def _record(self, id, status, message, backup):
        for attempt in range(12):
            try:
                with self._db() as db:
                    db.execute("""UPDATE requests SET status=?,message=?,backup=? WHERE id=?""",
                               (status, message, backup, id))
                    open_door.finish(self, db, id)
                return
            except sqlite3.OperationalError:
                if attempt == 11:
                    raise
                time.sleep(POLL)

    def _serve(self, row, quitting, story=None):
        # Only this approved worker can stage a missing runtime. Inspecting a
        # pack, sending a request and polling a server never reach this point.
        if row["status"] != "starting":
            raise ValueError("Approve the world before preparing Java.")
        selected = row["modpack"] == "vanilla" and row["mod_revision"]
        reason = _requirements(row["_bind"], "release" if selected else row["modpack"])
        if reason:
            raise ValueError(reason)
        version = _public(row)["version"]
        if row["modpack"] == "vanilla" and not selected:
            local = JAVA if os.access(JAVA, os.X_OK) else None
        else:
            local = profile_session.installed(version)

        def cancelled():
            if quitting() or (row["hours"] and row["expires"] <= time.time()):
                return True
            with self._db() as db:
                return self._get(db, row["id"])["status"] != "starting"

        if not local:
            open_door.verify(self, row)
        try:
            with managed_java.runtime(self.root, profile_session.major_for(version), local,
                                      cancelled=cancelled) as runtime:
                if not local:
                    if cancelled():
                        return "stopped", "Launch cancelled.", False
                    open_door.verify(self, row)
                return self._serve_java(row, quitting, story, runtime)
        except managed_java.Cancelled:
            return "stopped", "Launch cancelled.", False

    def _serve_java(self, row, quitting, story, runtime):
        directory = self._prepare(row, runtime=runtime)
        started = time.monotonic()
        health = server_health.Monitor(row["id"], directory, started)
        remaining = min(row["hours"] * 3600, row["expires"] - time.time()) if row["hours"] else float("inf")
        settings = _settings(row)
        limits = f"-Xmx{settings['ram_gb'] - 1}G"
        rules = server_options.gamerules(settings, _public(row)["version"])
        with self._db() as db:
            if quitting() or remaining <= 0 or self._get(db, row["id"])["status"] != "starting":
                return "stopped", "Launch cancelled.", False
        _check_session_port(row)
        names = friend_games.approved_players(row["_friend_game"])
        log = directory / "console.log"
        env = {"HOME": str(directory), "PATH": "/usr/bin", "LANG": "C.UTF-8"}
        modded = row["modpack"] == "fabric26"
        legacy_pair = False
        startup_timeout = START_TIMEOUT
        args = [runtime, "-Xms512M", limits, "-XX:ActiveProcessorCount=3",
                "-Djava.net.preferIPv4Stack=true", "-Duser.home=" + str(directory)]
        if row["modpack"]=="vanilla" and row["mod_revision"]:
            args = profile_session.command(directory,row["mod_revision"],limits,runtime)
        elif row["modpack"] == "catalog":
            profile = json.loads(row["_profile"])
            if (profile["version"], profile["loader"]) == runtimes.technic_server.KEY:
                # Initial Forge 1.12 mod discovery and world generation can be slow.
                legacy_pair = True
                startup_timeout = 300
                args = runtimes.technic_server.command(directory, limits, runtime)
            elif (profile["version"], profile["loader"]) == runtimes.quilt_server.KEY:
                args = profile_session.command(directory, profile["version"], limits, runtime,
                                               launch=runtimes.quilt_server.arguments())
            elif profile["loader"].startswith("Fabric "):
                args = profile_session.command(directory, profile["version"], limits, runtime)
            else:
                args = runtimes.forge_server.command(directory, (profile["version"], profile["loader"]), limits, runtime)
        elif modded:
            args += ["-Dfabric.gameJarPath=" + fabric.BUNDLE, "-jar", fabric.LAUNCHER]
        else:
            args += ["-jar", "server.jar"]
        with log.open("xb") as out, log.open("rb") as stream:
            open_door.verify(self, row, launching=True)
            try:
                proc = subprocess.Popen([*args, "nogui"], cwd=directory, env=env,
                                        stdin=subprocess.PIPE, stdout=out, stderr=subprocess.STDOUT)
            except (OSError, ValueError):
                # Popen failed before we got a running child. Other failures,
                # including any crash after exec, require the host's review.
                with self._db() as db:
                    db.execute("UPDATE door_sessions SET attempted=0 WHERE id=? AND ready=0", (row["id"],))
                raise
            initialized = ready = timed_out = saving = False
            tail = b""
            idle = None
            unsaved = None
            try:
                while proc.poll() is None:
                    elapsed = time.monotonic() - started
                    timed_out = not ready and elapsed >= startup_timeout
                    if quitting() or timed_out or elapsed >= remaining or (row["hours"] and time.time() >= row["expires"]):
                        break
                    sample = health.sample(stream, time.monotonic())
                    control = plan = None
                    try:
                        with self._db() as db:
                            if self._get(db, row["id"])["status"] not in ("starting", "running"):
                                break
                            server_health.publish(db, sample)
                            if not initialized:
                                tail = tail[-8:] + stream.read(256 * 1024)
                            if not initialized and b"Done (" in tail:
                                if rules:
                                    for rule in rules:
                                        proc.stdin.write((rule+"\n").encode("ascii"))
                                    proc.stdin.flush()
                                if names:
                                    for name in names:
                                        proc.stdin.write(f"whitelist add {name}\n".encode("ascii"))
                                    proc.stdin.flush()
                                initialized = True
                            activating = initialized and not ready and (not names or friend_games.verified(directory, names))
                            if activating:
                                if row["_trial"]:
                                    db.execute("UPDATE requests SET _trial_ready=? WHERE id=?",
                                               (int(time.time()), row["id"]))
                                delegated = db.execute("UPDATE door_sessions SET ready=? WHERE id=?",
                                                       (int(time.time()), row["id"])).rowcount
                            if ready or activating:
                                db.execute("""UPDATE requests SET status='running',message='Ready to join on the home network.'
                                              WHERE id=? AND status='starting'""", (row["id"],))
                                if unsaved is not None:
                                    db.execute("UPDATE controls SET reply=? WHERE id=?", (unsaved, row["id"]))
                                control = db.execute("SELECT * FROM controls WHERE id=? AND reply IS NULL",
                                                     (row["id"],)).fetchone()
                                if not control:
                                    plan = db.execute("""SELECT id,retry_at FROM game_night
                                        WHERE previous=? AND status='checking' AND retry_at<=?""",
                                        (row["id"], int(time.time()))).fetchone()
                    except sqlite3.OperationalError:
                        # A failed Ready commit must retry the full transition.
                        # Never run the idle check with an uncertain control state.
                        if idle:
                            idle.reset()
                        time.sleep(POLL)
                        continue
                    unsaved = None
                    if activating:
                        ready = self._played = True
                        if delegated:
                            idle = open_door.IdleWatch()
                        if story is not None and not row["_trial"]:
                            story.ready(row)
                    if ready and story is not None:
                        story.poll()
                    if idle and (control or plan):
                        idle.reset()
                    if control:
                        unsaved = self._forward(row["id"], control, proc, stream)
                    elif plan:
                        try:
                            if game_night.empty_check(self, row["id"], plan["id"], proc, stream, read_reply,
                                                      retry=bool(plan["retry_at"])):
                                saving = True
                                break
                        except sqlite3.OperationalError:
                            pass  # Busy or uncertain means keep playing and recheck on the next poll.
                    elif idle and idle.check(self, row["id"], proc, stream, read_reply):
                        saving = True
                        break
                    time.sleep(POLL)
                else:
                    # An operator's /stop ends Java normally. A crash can exit 0 too.
                    if not (ready and proc.returncode == 0
                            and not any((directory / "crash-reports").glob("*.txt"))):
                        self._crash_hint = server_health.crash_hint(stream)
                        return "failed", "Minecraft exited unexpectedly. Check the host log." + self._crash_hint, False
                # A final empty check already committed the stopping status. Send
                # save/stop immediately, without waiting for another database lock.
                if not saving:
                    try:
                        with self._db() as db:
                            db.execute("UPDATE requests SET status='stopping',message='Saving and stopping the world. Mods can take a minute to close.' WHERE id=?",
                                       (row["id"],))
                    except sqlite3.OperationalError:
                        pass  # Saving matters more than the label.
            finally:
                # Java can crash while stopping and still report success.
                online = story_sessions.Roster().read(log) if legacy_pair and ready else []
                clean = _finish(proc, disconnect=online or []) and not any((directory / "crash-reports").glob("*.txt"))
            if server_health.shutdown_exception(stream):
                self._crash_hint = " Java reported a shutdown error. Have players disconnect before the next stop."
                return "failed", "Check the last save." + self._crash_hint, False
            if ready and clean and story is not None:
                story.stop(stream)
        if timed_out and names and initialized:
            return "failed", "Could not verify all Game Night players. Check their Minecraft Java names.", False
        if timed_out:
            return "failed", "Minecraft took too long to start.", False
        if not clean:
            return "failed", "Minecraft did not shut down cleanly. Check the host log.", False
        if not ready:
            return "stopped", "Stopped during startup.", False
        try:
            # Copy only after the final save and the closing of all region files.
            _copy_world(directory / "world", directory / "backup.partial")
            (directory / "backup.partial").rename(directory / "backup")
        except (OSError, ValueError):
            shutil.rmtree(directory / "backup.partial", ignore_errors=True)
            return "stopped", "World saved locally. Backup failed. Check free disk space.", False
        return "stopped", "World saved and backed up.", True


def _was_ready(log):
    tail = b""
    try:
        with log.open("rb") as source:
            while block := source.read(2**20):
                if b"Done (" in tail + block:
                    return True
                tail = block[-8:]
    except OSError:
        pass
    return False


def _descendants(pid):
    parents = {}
    for path in Path("/proc").glob("[0-9]*/stat"):
        try:
            parents[int(path.parent.name)] = int(path.read_text(errors="replace").rsplit(")", 1)[1].split()[1])
        except (OSError, ValueError, IndexError):
            pass
    found = [pid]
    for parent in found:
        found.extend(child for child, above in parents.items() if above == parent)
    return found[1:]


def _terminate(proc):
    """SIGTERM Java so it saves. Signalling bubblewrap would SIGKILL Java through --die-with-parent."""
    targets = _descendants(proc.pid)
    if proc.args[0] != profile_session.BWRAP:
        targets.append(proc.pid)
    for pid in targets:
        try:
            os.kill(pid, signal.SIGTERM)
        except ProcessLookupError:
            pass


def _finish(proc, *, disconnect=()):
    try:
        if proc.poll() is None:
            players = [p for p in disconnect if re.fullmatch(r"[A-Za-z0-9_]{1,16}", p)]
            if players:
                # Legacy Forge can tear down player handlers while saving.
                # Give the server time to process leaves before the final flush.
                for player in players:
                    proc.stdin.write(f"kick {player} Server is saving and closing.\n".encode("ascii"))
                proc.stdin.flush()
                time.sleep(2)
            proc.stdin.write(b"save-all flush\nstop\n")
            proc.stdin.flush()
        return proc.wait(timeout=STOP_TIMEOUT) == 0
    except (OSError, subprocess.TimeoutExpired):
        _terminate(proc)
        try:
            proc.wait(timeout=TERM_TIMEOUT)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
        return False
    finally:
        proc.stdin.close()


if __name__ == "__main__" and len(sys.argv) == 4 and sys.argv[1] == "--worker":
    import threading
    ending = threading.Event()
    signal.signal(signal.SIGTERM, lambda *_: ending.set())
    Harbor(Path(sys.argv[2]))._worker(sys.argv[3], ending.is_set)
