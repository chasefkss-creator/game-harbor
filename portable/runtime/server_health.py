"""Local Minecraft service counters. Never send console text to the dashboard."""
import os
from pathlib import Path
import re
import shutil
import sqlite3
import time

LAG = re.compile(rb"(?m)^\[[\d:]+\] \[Server thread/WARN\](?: \[[^\]\n]+\])?: Can't keep up!")
ERRORS = (
    (b"No space left on device", "Free space on the world drive before restarting."),
    (b"java.lang.OutOfMemoryError", "Java ran out of memory. Close other apps and review the server RAM setting."),
    (b"java.net.BindException", "Check the host network and close any other server using this port."),
    (b"java.lang.UnsupportedClassVersionError", "Check the Java version required by the server and its mods."),
    (b"Incompatible mods found", "Check the mod loader, mod versions and required dependencies."),
)


def _tail(stream, offset=0):
    # The command reader shares this descriptor. Never move its cursor.
    try:
        fd = stream.fileno()
        end = os.fstat(fd).st_size
        start = max(0, end - 65536, offset if offset <= end else 0)
        return os.pread(fd, end - start, start), end
    except (OSError, ValueError, AttributeError):
        return b"", offset


def crash_hint(stream):
    tail, _ = _tail(stream)
    for line in reversed(tail.splitlines()):
        if b"/INFO]" in line or b"[CHAT]" in line:
            continue
        for marker, hint in ERRORS:
            if marker in line:
                return " " + hint
    return ""


def shutdown_exception(stream):
    # Java can exit 0 with just this stderr prefix, no newline or crash report.
    tail, end = _tail(stream)
    if end > len(tail):
        tail = tail.partition(b"\n")[2]  # Skip a potentially truncated chat line.
    return any(line.startswith(b'Exception in thread "Server Shutdown Thread"')
               for line in tail.split(b"\n"))


def _service(ident):
    # Java can run inside bubblewrap. Read the entire transient unit, including
    # the supervisor, only if this worker belongs to that exact unit.
    try:
        for line in Path("/proc/self/cgroup").read_text().splitlines():
            if line.startswith("0::/"):
                path = Path(line[4:])
                if ".." not in path.parts and path.name == f"game-harbor-local-{ident}.service":
                    return Path("/sys/fs/cgroup") / path
    except (OSError, ValueError):
        pass


def _counter(path, key=None):
    try:
        text = path.read_text()
        if key:
            text = dict(line.split() for line in text.splitlines())[key]
        return max(0, int(text))
    except (OSError, KeyError, ValueError):
        return None


class Monitor:
    def __init__(self, ident, folder, start):
        self.ident = ident
        self.folder = folder
        self.unit = _service(ident)
        self.start = self.next = start
        self.previous = self.last_lag = None
        self.offset = 0
        self.partial = b""

    def sample(self, stream, now):
        if now < self.next:
            return
        self.next = now + 5
        data, self.offset = _tail(stream, self.offset)
        data = self.partial + data if data else b""
        # Retain only an incomplete line, so a quiet server can clear a warning.
        if data:
            self.partial = data.rsplit(b"\n", 1)[-1][-256:]
        if LAG.search(data):
            self.last_lag = now
        lag = self.last_lag is not None and now - self.last_lag < 60
        cpu = ram = disk = None
        if self.unit:
            ram = _counter(self.unit / "memory.current")
            inactive = _counter(self.unit / "memory.stat", "inactive_file")
            if ram is not None and inactive is not None:
                ram = max(0, ram - inactive)
            total = _counter(self.unit / "cpu.stat", "usage_usec")
            if total is not None:
                if self.previous:
                    stamp, baseline = self.previous
                    if total >= baseline:
                        cpu = round((total - baseline) / (now - stamp) / 10000)
                self.previous = now, total
        try:
            disk = shutil.disk_usage(self.folder).free
        except OSError:
            pass
        return (self.ident, int(time.time()), int(now - self.start), cpu, ram, disk, lag)


def install(db):
    # Only one Minecraft service can run at a time. Retain one sample at most.
    db.execute("""CREATE TABLE IF NOT EXISTS server_health (
        slot INTEGER PRIMARY KEY, id TEXT, sampled INTEGER, uptime INTEGER,
        cpu INTEGER, ram INTEGER, disk INTEGER, lag INTEGER)""")


def publish(db, sample):
    if sample:
        try:
            db.execute("INSERT OR REPLACE INTO server_health VALUES (1,?,?,?,?,?,?,?)", sample)
        except sqlite3.Error:
            pass  # Optional telemetry must never prevent a console command.


def current(harbor, ident, ram_gb):
    try:
        with harbor._db() as db:
            row = db.execute("SELECT * FROM server_health WHERE id=?", (ident,)).fetchone()
    except sqlite3.Error:
        return
    if not row or not 0 <= time.time() - row["sampled"] < 20:
        return
    warnings = []
    if row["disk"] is not None and row["disk"] < 4 * 2**30:
        warnings.append("Low disk space. Free space on the world drive for saves and backups.")
    if row["ram"] is not None and row["ram"] >= ram_gb * 2**30 * .9:
        warnings.append("Near the service memory limit. If lag persists, review server RAM.")
    if row["lag"]:
        warnings.append("Minecraft fell behind in the last minute. If this repeats, lower simulation distance.")
    return dict(uptime=row["uptime"], cpu=row["cpu"], ram=row["ram"], disk=row["disk"],
                budget=ram_gb, warnings=warnings)
