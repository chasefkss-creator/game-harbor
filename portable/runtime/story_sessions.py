"""World Story's private, best-effort record of a supervised Minecraft session.

A session begins at Harbor's ready signal. The separate reader gets only the
current run's open console file, never a file selected by a user or a historic
log. No command, chat, address, path or unrecognized line is retained.
"""
from contextlib import closing, suppress
import json
import os
import re
import sqlite3
import stat
import time

if __package__:
    from .access import OWNER
else:
    from access import OWNER

MAX_BYTES = 16 * 1024 * 1024
MAX_LINES = 150000
MAX_LINE = 2048
MAX_PLAYERS = 128
MAX_AWARDS = 128
MAX_DETAILS = 96 * 1024
READY_TRIES = 6
FINISH_TRIES = 8
# Only these exact vanilla labels can use otherwise filtered punctuation.
VANILLA_TITLES = frozenset(("Minecraft: Trial(s) Edition", "Caves & Cliffs", 'Not Quite "Nine" Lives'))
NAME = re.compile(r"[A-Za-z0-9_]{1,16}")
PREFIX = re.compile(rb"\[[0-2]\d:[0-5]\d:[0-5]\d\] \[Server thread/INFO\]: (.+)")
READY = re.compile(rb"Done \([0-9]+(?:\.[0-9]+)?s\).*")
EVENT = re.compile(rb"(?:System chat: )?([A-Za-z0-9_]{1,16}) (joined the game|left the game|"
                   rb"has (?:made the advancement|reached the goal|completed the challenge) \[([^\[\]]+)\])")
# Keep ordinary words, punctuation and ellipses. In particular, reject markup,
# links, path separators and dots between words or digits.
TITLE = re.compile(r"[\w '’!?,…\-\.]{1,80}")
DOTTED = re.compile(r"\w\.\w")


def install(db):
    db.execute("""CREATE TABLE IF NOT EXISTS story_sessions (
        id TEXT PRIMARY KEY, started INTEGER NOT NULL, ended INTEGER NOT NULL DEFAULT 0,
        partial INTEGER NOT NULL DEFAULT 1, players INTEGER NOT NULL DEFAULT 0,
        peak INTEGER NOT NULL DEFAULT 0, seconds INTEGER NOT NULL DEFAULT 0,
        milestones INTEGER NOT NULL DEFAULT 0, details TEXT NOT NULL DEFAULT '{}')""")


def _title(value):
    if not isinstance(value, str):
        return False
    return value in VANILLA_TITLES or (TITLE.fullmatch(value) and value == value.strip()
            and any(c.isalpha() for c in value) and not DOTTED.search(value))


def detail(db, request_id):
    """For owner use only. Validate even stored data and return only permitted fields."""
    missing = dict(players=[], milestones=[], partial=True)
    try:
        row = db.execute("""SELECT partial, details FROM story_sessions
                            WHERE id=? AND length(CAST(details AS BLOB))<=?""",
                         (request_id, MAX_DETAILS)).fetchone()
        if not row:
            return missing
        data = json.loads(row[1])
        players, milestones = data["players"], data["milestones"]
        if (not isinstance(players, list) or len(players) > MAX_PLAYERS
                or any(not isinstance(name, str) or not NAME.fullmatch(name) for name in players)
                or not isinstance(milestones, list) or len(milestones) > MAX_AWARDS):
            return missing
        clean = []
        for award in milestones:
            if award["player"] not in players or not _title(award["title"]):
                return missing
            clean.append(dict(player=award["player"], title=award["title"]))
        return dict(players=players, milestones=clean, partial=bool(row[0]))
    except (sqlite3.Error, KeyError, TypeError, ValueError, RecursionError):
        return missing


class _Summary:
    def __init__(self):
        self.players = {}
        self.online = set()
        self.peak = 0
        self.awards = {}
        self.ready = self.partial = False

    def line(self, raw):
        match = PREFIX.fullmatch(raw.removesuffix(b"\r"))
        if not match:
            return
        if not self.ready:
            self.ready = bool(READY.fullmatch(match[1]))
            return
        event = EVENT.fullmatch(match[1])
        if not event:
            return
        # Filtered mod titles are deliberately omitted. They say nothing
        # about whether the server observed the rest of the session.
        if event[3]:
            title = event[3].decode("utf-8", "replace")
            if not _title(title):
                return
        name = event[1].decode("ascii")
        key = name.lower()
        if event[2] == b"joined the game":
            if key not in self.players and len(self.players) >= MAX_PLAYERS:
                self.partial = True
                return
            self.players.setdefault(key, name)
            self.online.add(key)
            self.peak = max(self.peak, len(self.online))
        elif key not in self.online:
            self.partial = True  # Never infer an attendee from a stray milestone or leave.
        elif event[2] == b"left the game":
            self.online.remove(key)
        else:
            if len(self.awards) >= MAX_AWARDS:
                self.partial = True
                return
            player = self.players[key]
            self.awards[player, title] = dict(player=player, title=title)

    def read(self, fd):
        # pread never changes the supervisor's file position, even on a dup.
        # Limit bytes, lines and each pending line independently of Java's output.
        size = os.fstat(fd).st_size
        self.partial = size > MAX_BYTES
        offset = count = 0
        tail = b""
        skipping = False
        while offset < min(size, MAX_BYTES):
            block = os.pread(fd, min(65536, min(size, MAX_BYTES) - offset), offset)
            if not block:
                self.partial = True
                return
            offset += len(block)
            if skipping:
                # Never mistake a suffix of a giant mod startup line for
                # a complete event, even across multiple read boundaries.
                _, newline, block = block.partition(b"\n")
                if not newline:
                    continue
                skipping = False
            lines = (tail + block).split(b"\n")
            tail = lines.pop()
            for line in lines:
                count += 1
                if count > MAX_LINES:
                    self.partial = True
                    return
                if len(line) > MAX_LINE:
                    self.partial = True
                    continue
                self.line(line)
            if len(tail) > MAX_LINE:
                self.partial = skipping = True
                tail = b""
        if tail or not self.ready:
            self.partial = True


# Forge adds a logger name after the thread. The whole line must match, so chat,
# /say and /me cannot imitate a join.
LIVE = re.compile(rb"\[[^\]]{1,40}\] \[Server thread/INFO\](?: \[[^\]]{1,120}\])?: (?:System chat: )?(.+)")
PRESENCE = re.compile(rb"([A-Za-z0-9_]{1,16})(?: \(formerly known as [A-Za-z0-9_]{1,16}\))? (joined|left) the game")
# Only capture the account name. Display names may acquire team prefixes.
ACCOUNT = re.compile(rb"([A-Za-z0-9_]{1,16})(?:\[[^\]]+\] (logged in with entity id) -?\d+ at .+| lost connection:.*)")
LISTED = re.compile(rb"There are (\d+) of a max of \d+ players online(?:: *(.*))?")
LEGACY_LIST = re.compile(rb"There are ([0-9]+)/[1-9][0-9]* players online: *")


class Roster:
    """Who is in a running world now. Reads only what its console added since the last call.

    Names stay in memory. None means unknown, which is not the same as empty."""
    def __init__(self):
        self._reset(None)

    def clear(self):
        self._reset(None)

    def _reset(self, source):
        self.source = source
        self.offset = 0
        self.tail = b""
        self.checkpoint = b""
        self.skipping = self.ready = self.uncertain = False
        self.legacy_count = None
        self.online = {}

    def read(self, path):
        try:
            fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_CLOEXEC | os.O_NONBLOCK)
        except OSError:
            return None
        try:
            info = os.fstat(fd)
            if not stat.S_ISREG(info.st_mode):
                return None
            source = (str(path), info.st_dev, info.st_ino)
            # A truncated console can grow past the last offset between reads.
            mark = self.checkpoint
            if (source != self.source or info.st_size < self.offset or
                    (mark and os.pread(fd, len(mark), self.offset - len(mark)) != mark)):
                self._reset(source)
            end = min(info.st_size, self.offset + MAX_BYTES)
            while self.offset < end:
                block = os.pread(fd, min(65536, end - self.offset), self.offset)
                if not block:
                    break
                self.offset += len(block)
                self.checkpoint = (self.checkpoint + block[-128:])[-128:]
                self._add(block)
            if self.offset < info.st_size or not self.ready or self.uncertain:
                return None
            return sorted(self.online.values())
        except OSError:
            self._reset(None)
            return None
        finally:
            os.close(fd)

    def _add(self, block):
        if self.skipping:
            _, newline, block = block.partition(b"\n")
            if not newline:
                return
            self.skipping = False
        lines = (self.tail + block).split(b"\n")
        self.tail = lines.pop()
        for line in lines:
            if len(line) <= MAX_LINE:
                self._line(line.removesuffix(b"\r"))
            else:
                self.legacy_count = None
        if len(self.tail) > MAX_LINE:
            self.skipping, self.tail = True, b""
            self.legacy_count = None

    def _listed(self, count, raw_names):
        # A complete list can repair a missed or mod-formatted join or leave.
        names = [part.strip() for part in raw_names.split(b",")] if raw_names.strip() else []
        self.uncertain = (count != str(len(names)).encode()
                          or len(set(name.lower() for name in names)) != len(names)
                          or any(not re.fullmatch(rb"[A-Za-z0-9_]{1,16}", name) for name in names))
        self.online = {} if self.uncertain else {n.lower().decode(): n.decode() for n in names}

    def _line(self, raw):
        match = LIVE.fullmatch(raw)
        if not match:
            return
        pending, self.legacy_count = self.legacy_count, None
        if not self.ready:
            self.ready = bool(READY.fullmatch(match[1]))
        elif legacy := LEGACY_LIST.fullmatch(match[1]):
            # 1.12.2 sends the names as a second INFO message. Until it arrives,
            # a nonzero count without identities must not look like an empty room.
            self._listed(legacy[1], b"")
            if legacy[1] != b"0":
                self.legacy_count = legacy[1]
        elif listing := LISTED.fullmatch(match[1]):
            self._listed(listing[1], listing[2] or b"")
        elif pending:
            self._listed(pending, match[1])
        elif event := ACCOUNT.fullmatch(match[1]) or PRESENCE.fullmatch(match[1]):
            name = event[1].decode("ascii")
            if event[2] in (b"joined", b"logged in with entity id"):
                self.online[name.lower()] = name
            else:
                self.online.pop(name.lower(), None)


class Session:
    """Worker-local. A crash leaves ended=0 and partial=1, never an invented finish."""
    def __init__(self, root):
        self.root = root
        self.ident = self.fd = None
        self.started = self.ended = self.seconds = 0
        self.attempts = 0
        self.inserted = False

    def __enter__(self):
        return self

    def ready(self, row):
        # Only called after Harbor has committed Ready and the idle guard.
        if row["actor"] != OWNER or row["game"] != "minecraft" or row["_friend_game"]:
            return
        self.ident = row["id"]
        self.started = int(time.time())
        self.clock = time.monotonic()

    def poll(self):
        """One nonwaiting story write per poll. Never delay server control on a lock."""
        if self.ident and not self.inserted and self.attempts < READY_TRIES:
            self.attempts += 1
            with suppress(sqlite3.Error):
                self._write(0)

    def _write(self, timeout, result=None):
        uri = (self.root / "harbor.sqlite").as_uri() + "?mode=rw"
        with closing(sqlite3.connect(uri, uri=True, timeout=timeout)) as db, db:
            if not self.inserted:
                if not db.execute("INSERT OR IGNORE INTO story_sessions(id,started) VALUES (?,?)",
                                  (self.ident, self.started)).rowcount:
                    return
            if result is not None:
                db.execute("""UPDATE story_sessions SET ended=?, seconds=?, partial=?, players=?, peak=?,
                           milestones=?, details=? WHERE id=? AND started=? AND ended=0""",
                           (*result, self.ident, self.started))
        self.inserted = True

    def stop(self, stream):
        if self.ident is None:
            return
        self.ended = int(time.time())
        self.seconds = max(0, int(time.monotonic() - self.clock))
        with suppress(OSError, ValueError):
            self.fd = os.dup(stream.fileno())

    def __exit__(self, *_):
        # After world copy, status commit and active.lock release. If the log
        # or database is unavailable, keep the game save and fail incomplete.
        if self.ident is None or (not self.ended and self.inserted):
            return
        result = self._summary() if self.ended else None
        for attempt in range(FINISH_TRIES):
            try:
                self._write(0.25, result)
                return
            except sqlite3.OperationalError:
                if attempt + 1 < FINISH_TRIES:
                    time.sleep(0.1)
            except sqlite3.Error:
                return

    def _summary(self):
        summary = _Summary()
        try:
            if self.fd is None:
                summary.partial = True
            else:
                summary.read(self.fd)
        except (OSError, ValueError):
            summary.partial = True
        finally:
            if self.fd is not None:
                with suppress(OSError):
                    os.close(self.fd)
        data = json.dumps(dict(players=list(summary.players.values()), milestones=list(summary.awards.values())),
                          ensure_ascii=False, separators=(",", ":"))
        return (self.ended, self.seconds, summary.partial, len(summary.players), summary.peak,
                len(summary.awards), data)
