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
