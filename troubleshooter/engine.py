"""Launch comparisons. Only explicit user feedback can mark a run as working."""
from __future__ import annotations
import gzip
import hashlib
import io
from itertools import islice
import json
import os
from pathlib import Path
import re
import sqlite3
import stat
import time
import zlib

import steam_adapter
import faugus_adapter

ID = re.compile(r"(?:steam:[1-9][0-9]{0,18}|faugus:[A-Za-z0-9_-]{1,64})")
LOCAL_ID = re.compile(r"[A-Za-z0-9_-]{1,64}")
LOG_LIMIT = 1024 * 1024
ADAPTERS = {"steam": steam_adapter, "faugus": faugus_adapter}
READ_ERRORS = (OSError, KeyError, ValueError, TypeError, AttributeError, RuntimeError, EOFError, zlib.error)
CATEGORIES = [
    (r"VK_ERROR_OUT_OF_(?:HOST|DEVICE)_MEMORY|outofmemoryerror|out of video memory",
     "Memory pressure", "The run reported a memory allocation failure.",
     "Close memory-heavy apps and try the same profile once more."),
    (r"VK_ERROR_DEVICE_LOST|DXGI_ERROR_DEVICE_(?:REMOVED|HUNG|RESET)|failed to create vulkan instance",
     "Graphics problem", "The graphics runtime reported a device error.",
     "Try a separate profile without overlays. Restore the original options after the test."),
    (r"ModResolutionException|incompatible mods found|MixinApplyError|missing dependencies:|could not load \[.+\] because",
     "Mod conflict", "The loader reported a compatibility or dependency failure.",
     "Compare the enabled mods with the last working profile. Test changes in a separate copy."),
    (r"UnsupportedClassVersionError|compiled by a more recent version of the Java Runtime",
     "Java mismatch", "The game asked for a newer Java runtime.",
     "Check the runtime required by this game in the launcher."),
    (r"cannot open shared object file|err:module:import_dll .*not found|failed to load library",
     "Missing library", "The loader could not open a required library.",
     "Check the selected runner and verify the game files in your launcher."),
    (r"unhandled (?:page fault|exception)|segmentation fault|EXCEPTION_ACCESS_VIOLATION",
     "Game process stopped unexpectedly", "A native exception appeared in this run.",
     "Try again with the last known working runner in a separate profile."),
]
RULES = [(re.compile(rx, re.I), label, hint, action) for rx, label, hint, action in CATEGORIES]
FIELDS = (("runner", "Runner"), ("build", "Game build"), ("profile", "Mod set"),
          ("options", "Launch options"), ("prefix", "Prefix version"))


def parse_request(raw: str):
    def unique(items):
        val = dict(items)
        if len(val) != len(items):
            raise ValueError("Duplicate fields")
        return val
    if len(raw) > 512:
        raise ValueError("Oversized request")
    req = json.loads(raw, object_pairs_hook=unique)
    if (not isinstance(req, dict) or not set(req) <= {"v", "gameId", "launchId"}
            or type(req.get("v")) is not int or req["v"] != 1
            or not isinstance(req.get("gameId"), str) or not ID.fullmatch(req["gameId"])
            or ("launchId" in req and (not isinstance(req["launchId"], str)
                                      or not LOCAL_ID.fullmatch(req["launchId"])))):
        raise ValueError("Unsupported request")
    return req


def discover(home):
    games = {}
    for source, adapter in ADAPTERS.items():
        try:
            for ident, title in adapter.discover(home).items():
                if (ID.fullmatch(ident) and ident.startswith(source + ":") and isinstance(title, str)
                        and title.isprintable() and title.strip() and len(title) <= 160):
                    games[ident] = title.strip()
        except READ_ERRORS:
            continue
    return games


def clean(value):
    if (not isinstance(value, str) or not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9 ._+()#:-]{0,79}", value)
            or re.search(r"password|secret|cookie|bearer|token|api.?key|auth|latest", value, re.I)):
        return ""
    return value


def info(home, game):
    if not ID.fullmatch(game):
        raise ValueError("Invalid game ID")
    raw = ADAPTERS[game.split(":")[0]].inspect_game(home, game)
    meta = {k:clean(raw.get(k)) for k, _ in FIELDS if k != "options"}
    options = raw.get("options", [])
    meta["options"] = ", ".join(sorted(set(filter(None, (clean(v) for v in options[:12])))))
    return meta, raw.get("logs", [])


def read_log(path: Path, home: Path):
    """Bound both compressed input and decoded bytes. Never follow a log symlink."""
    if not isinstance(path, Path) or not path.is_absolute() or not path.resolve().is_relative_to(home.resolve()):
        return None
    with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
        meta = os.fstat(f.fileno())
        if not stat.S_ISREG(meta.st_mode) or not meta.st_size:
            return None
        if path.suffix == ".gz":
            if meta.st_size > LOG_LIMIT:
                return None
            with gzip.GzipFile(fileobj=io.BytesIO(f.read(LOG_LIMIT))) as archive:
                sample = archive.read(LOG_LIMIT + 1)
                if len(sample) > LOG_LIMIT:
                    return None
            head, length = sample[:4096], len(sample)
        else:
            length = meta.st_size
            head = f.read(4096)
            f.seek(max(0, length - LOG_LIMIT))
            sample = f.read(LOG_LIMIT)
        return meta.st_ino, meta.st_mtime_ns, length, head, sample


def observe(home, paths):
    result = []
    for path in islice(paths, 8):
        try:
            row = read_log(path, home)
            if row:
                result.append(row)
        except READ_ERRORS:
            continue
    return result


def stamp(row):
    _, _, size, head, data = row
    return size, hashlib.sha256(head + data).digest()


def baseline(rows):
    # No raw bytes are retained across a launch.
    return [(r[0], stamp(r), hashlib.sha256(r[3]).digest(),
             hashlib.sha256(r[4][-256:]).digest()) for r in rows]


def running_version(data):
    match = re.search(rb"(?im)^Proton:\s*(?:[0-9]{8,12}\s+)?([a-z0-9._+-]*proton[a-z0-9._+-]*[0-9][a-z0-9._+-]*)\s*$",
                      data[:4096])
    return clean(match[1].decode("ascii")) if match else ""


def evidence(rows, previous, started_ns):
    findings, seen, runner, changed = set(), set(), "", False
    for row in sorted(rows, key=lambda r:r[1], reverse=True):
        inode, modified, size, head, sample = row
        sig = stamp(row)
        if modified < started_ns or sig in seen or any(sig == item[1] for item in previous):
            continue
        seen.add(sig)
        # Appended logs contain earlier sessions too. Check the old tail at
        # the boundary before trusting an offset after a truncate or rotation.
        fresh = sample
        appended = False
        for source, (length, _), start, tail in previous:
            if source != inode or size <= length:
                continue
            pos = len(sample) - (size - length)
            if pos <= 0:
                break  # entire bounded tail is new
            if pos >= min(256, length) and hashlib.sha256(sample[max(0,pos-256):pos]).digest() == tail:
                fresh = sample[pos:]
                appended = True
            elif hashlib.sha256(head).digest() == start:
                fresh = sample[pos:]
                appended = True
            break
        changed = True
        if not appended:
            runner = runner or running_version(head)
        for raw in fresh.splitlines():
            if len(raw) > 4096 or b"[chat]" in raw.lower():
                continue
            line = raw.decode(errors="replace")
            for regex, label, _, _ in RULES:
                if regex.search(line):
                    findings.add(label)
    return [k for _, k, *_ in RULES if k in findings], runner, changed


def explain(current, previous):
    diffs = []
    if previous:
        for key, name in FIELDS:
            before, after = previous[key], current[key]
            if before and after and before != after:
                diffs.append((name, before, after))
    if current["worked"]:
        title, reason, step = (
            "Working run saved",
            "You confirmed you reached gameplay. This is now the comparison point for this title.",
            "If a later run fails, check it here to see what changed.")
    elif current["findings"]:
        _, title, reason, step = next(r for r in RULES if r[1] == current["findings"][0])
        title = "Possible cause · " + title
        reason += " Other causes are still possible."
    elif diffs:
        title, reason, step = (
            "A setting or version changed",
            "The difference may be unrelated to the problem.",
            "Try the earlier setup in a disposable copy. Keep the original profile and saves.")
    else:
        title = "No clear cause yet"
        reason = "No matching failure was found." if current["logs"] else "No fresh supported logs were available."
        step = "Enable logging in the launcher, then start a new check here before playing."
    return dict(title=title, reason=reason, step=step, changed=diffs)


class Logbook:
    """Keep only short local observations. No command lines, paths or launch IDs on disk."""
    def __init__(self, home):
        self.home = home
        self.games = discover(home)
        self.pending = {}
        folder = home / ".local" / "state" / "game-harbor-troubleshooter"
        folder.mkdir(mode=0o700, parents=True, exist_ok=True)
        if folder.is_symlink() or folder.stat().st_uid != os.getuid():
            raise OSError("Cannot open local state")
        folder.chmod(0o700)
        file = folder / "checks.sqlite"
        if file.is_symlink() or (file.exists() and not file.is_file()):
            raise OSError("Invalid local state")
        self.db = sqlite3.connect(file, timeout=2)
        self.db.execute("PRAGMA secure_delete = ON")
        self.db.execute("CREATE TABLE IF NOT EXISTS checks(game TEXT, report TEXT)")
        self.db.execute("CREATE TABLE IF NOT EXISTS settings(key TEXT PRIMARY KEY, value INTEGER)")

    def active_logs(self):
        value = self.db.execute("SELECT value FROM settings WHERE key = 'logs'").fetchone()
        return value is None or bool(value[0])

    def settings(self, enabled):
        if type(enabled) is not bool:
            raise ValueError("Invalid preference")
        with self.db:
            self.db.execute("INSERT OR REPLACE INTO settings VALUES ('logs',?)", (enabled,))
        self.pending.clear()

    def clear(self, game=None):
        with self.db:
            if game is None:
                self.db.execute("DELETE FROM checks")
                self.pending.clear()
            else:
                self.db.execute("DELETE FROM checks WHERE game=?", (game,))
                self.pending.pop(game, None)

    def history(self, game):
        saved = [json.loads(row[0]) for row in self.db.execute(
            "SELECT report FROM checks WHERE game=? ORDER BY rowid DESC LIMIT 20", (game,))]
        if not saved:
            return None
        last = saved[0]
        previous = next((r for r in saved[1:] if r["worked"]), None)
        return dict(last=last, reference=previous, diagnosis=explain(last, previous), count=len(saved))

    def start(self, game):
        if game not in self.games:
            raise ValueError("Unknown title")
        meta, logs = info(self.home, game)
        markers = baseline(observe(self.home, logs)) if self.active_logs() else []
        self.pending.clear()
        self.pending[game] = (time.time_ns(), markers, meta, self.active_logs())

    def finish(self, game, worked):
        if game not in self.pending or type(worked) is not bool:
            raise ValueError("Check expired")
        started, markers, meta, enabled = self.pending[game]
        current, paths = info(self.home, game)
        observed = observe(self.home, paths) if enabled and self.active_logs() else []
        labels, runner, fresh = evidence(observed, markers, started)
        if runner:
            meta["runner"] = runner
        elif current["runner"] and not meta["runner"]:
            meta["runner"] = current["runner"]
        meta = dict(meta, worked=worked, at=int(time.time()), findings=labels, logs=fresh)
        with self.db:
            self.db.execute("INSERT INTO checks VALUES(?,?)", (game, json.dumps(meta)))
            # Keep the last confirmed good comparison even after a long run
            # of failures. This transaction sees at most 20 old checks plus ours.
            rows = self.db.execute("SELECT rowid, report FROM checks WHERE game=? ORDER BY rowid DESC",
                                   (game,)).fetchall()
            if len(rows) > 20:
                keep = [row[0] for row in rows[:20]]
                good = next((rid for rid, report in rows[1:] if json.loads(report)["worked"]), None)
                if good is not None and good not in keep:
                    keep[-1] = good
                self.db.executemany("DELETE FROM checks WHERE rowid=?",
                                    [(rid,) for rid, _ in rows if rid not in keep])
        self.pending.pop(game)
        return self.history(game)
