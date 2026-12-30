"""Every saved world and its copies on one page. Owner only, on this PC.

Each game keeps its copies in its own way. This module only lists them in one
shape, then hands each action back to the game that owns the world. The page
sends names of copies, never paths.
"""
from contextlib import nullcontext
import errno
import hashlib
import io
import json
import os
from pathlib import Path, PurePosixPath
import re
import secrets
import shutil
import stat
import tempfile
import threading
import time

from access import OWNER
import copies
import prism_worlds
import dedicated
import dedicated_games
import harbor
import server_options
import terraria
import valheim
import workshop

FOLDER = "Game Harbor Backups"
RECORD = "harbor-copy.json"
KINDS = {"good", "start", "manual", "unsure", "old"}
# Real storage a person could plug in. Never a system or network mount.
FILESYSTEMS = {"ext2", "ext3", "ext4", "btrfs", "xfs", "f2fs", "vfat", "exfat", "ntfs", "ntfs3", "fuseblk", "zfs"}
SPARE = 64 << 20
ID = re.compile("[0-9a-f]{32}")
CHECK = "Check it before relying on it"  # Part of the message on any session whose save is in doubt.
DAMAGED = "This copy is damaged or incomplete, so it was not used. Try another one."
GONE = "That saved copy is no longer available. Refresh the list and choose again."
UNREADABLE = "The settings in this copy cannot be read, so it was not used."
UNREAD = "Could not read this copy. Check the drive and try again."
MISSING = (errno.ENOENT, errno.ELOOP, errno.ENOTDIR, errno.ENXIO)  # Gone, or replaced by a link or device.


def mounts():
    """(device, folder, filesystem, writable) for each mount. Replaced in tests."""
    rows = []
    for line in Path("/proc/self/mountinfo").read_text().splitlines():
        before, _, after = line.partition(" - ")
        fields, (kind, device, *_) = before.split(), after.split()
        folder = re.sub(r"\\([0-7]{3})", lambda m: chr(int(m[1], 8)), fields[4])
        rows.append((device, folder, kind, "ro" not in fields[5].split(",")))
    return rows


def disks(device):
    """The physical disks behind a partition or an encrypted volume."""
    block = Path("/sys/class/block")/Path(os.path.realpath(device)).name
    if not block.exists():
        return {device}
    below = [p.name for p in (block/"slaves").iterdir()] if (block/"slaves").is_dir() else []
    if below:
        return set().union(*(disks("/dev/"+name) for name in below))
    real = block.resolve()
    return {real.parent.name if (real/"partition").exists() else real.name}


def drives(root):
    """Drives other than the one holding the worlds. A copy there would be lost with them."""
    rows = mounts()
    home = max((r for r in rows if Path(root).is_relative_to(r[1])), key=lambda r: len(r[1]), default=None)
    own = disks(home[0]) if home else set()
    found, seen = [], set()
    for device, folder, kind, writable in rows:
        path = Path(folder)
        if (kind not in FILESYSTEMS or not writable or device in seen or path == Path("/")
                or path.parts[1:2] in (("boot",), ("efi",), ("etc",), ("usr",), ("var",))
                or not os.access(path, os.W_OK | os.X_OK) or disks(device) & own):
            continue
        try:
            free = shutil.disk_usage(path).free
        except OSError:
            continue
        seen.add(device)
        found.append(dict(id=folder, label=path.name, free=free))
    return found


def _record(folder):
    """The description beside a copy on another drive, or None."""
    path = folder/RECORD
    try:
        if folder.is_symlink() or path.is_symlink() or not path.is_file() or path.stat().st_size > 64 << 20:
            return None
        raw = json.loads(path.read_text())
        if (raw["Format"] != 1 or not all(isinstance(raw[k], str) for k in ("App", "Game", "World", "Kind"))
                or type(raw["At"]) is not int or type(raw["Bytes"]) is not int
                or not isinstance(raw["Profile"], dict) or not isinstance(raw["Files"], dict) or not raw["Files"]):
            return None
        return raw
    except (OSError, ValueError, KeyError, TypeError):
        return None


def _inside(folder, parts):
    """Open a regular file below folder without following a link at any step."""
    here = os.open(folder, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        for part in parts[:-1]:
            below = os.open(part, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=here)
            os.close(here)
            here = below
        file = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=here)
    finally:
        os.close(here)
    if not stat.S_ISREG(os.fstat(file).st_mode):
        os.close(file)
        raise ValueError(DAMAGED)
    return os.fdopen(file, "rb")


SECRET = re.compile(rb"(?im)^([ \t]*[a-z0-9_]*(?:password|token)[a-z0-9_]*[ \t]*=)[^\r\n]*")


def private(game, rel):
    """Files that can hold passwords, addresses or chat. Harbor writes them again at every
    start, or the game does not need them, so they stay on this PC."""
    parts = [p.lower() for p in rel.parts]
    if game == "palworld" and parts[0] == "saved":
        return len(parts) > 1 and parts[1] in ("config", "logs", "crashes")
    return game == "zomboid" and (parts[0] == "logs" or len(parts) == 1 and parts[0].endswith(".txt"))


def _checked(reader, target, progress):
    """Copy one open file and return its size and hash."""
    digest, size = hashlib.sha256(), 0
    with reader, open(target, "xb") if target else nullcontext() as writer:
        while chunk := reader.read(1 << 20):
            digest.update(chunk)
            if writer:
                writer.write(chunk)
            size += len(chunk)
            progress(len(chunk))
        if writer:
            writer.flush()
            os.fsync(writer.fileno())
    return dict(Size=size, Hash=digest.hexdigest())


def _sync(path):
    """Flush one file, or the names in one folder, so a power cut cannot undo it."""
    here = os.open(path, os.O_RDONLY | os.O_NOFOLLOW)
    try:
        os.fsync(here)
    except OSError as error:
        if error.errno not in (errno.EINVAL, errno.ENOTSUP):  # Some drives cannot flush a folder.
            raise
    finally:
        os.close(here)


def _flush(root, *, files):
    def fail(error):
        raise error
    for folder, _, names in os.walk(root, topdown=False, onerror=fail):
        for name in names if files else ():
            _sync(Path(folder)/name)
        _sync(folder)


def _parts(key):
    """The steps to a listed file. Only the plain form that an export writes is accepted."""
    rel = PurePosixPath(key)
    if rel.is_absolute() or not rel.parts or ".." in rel.parts or "\0" in key or rel.as_posix() != key:
        raise ValueError("This copy lists an unsafe file, so it was not used.")
    return rel.parts


def _preflight(folder, record):
    """Find missing, resized or unsafe files before anything is read or copied."""
    total = 0
    for key, want in record["Files"].items():
        parts = _parts(key)
        try:
            with _inside(folder, ("data", *parts)) as file:
                size = os.fstat(file.fileno()).st_size
        except OSError as error:
            raise ValueError(DAMAGED if error.errno in MISSING else UNREAD) from None
        if not isinstance(want, dict) or want.get("Size") != size:
            raise ValueError(DAMAGED)
        total += size
    if total != record["Bytes"]:
        raise ValueError(DAMAGED)


def _minecraft_name(name):
    if not re.fullmatch(r"[\w .'()-]{1,60}", name):
        raise ValueError("Use a name of 1 to 60 letters, numbers or spaces.")


def _minecraft_profile(raw):
    """Server settings from a copy on another drive, checked before use."""
    try:
        if (raw["modpack"] not in ("vanilla", "fabric26", "catalog") or raw["hours"] not in server_options.choices()["hours"]
                or not all(isinstance(raw[k], str) for k in ("mod_revision", "_options", "_profile", "_base_version"))
                or not re.fullmatch("[0-9A-Za-z._-]{0,128}", raw["mod_revision"])
                or not re.fullmatch("[0-9A-Za-z._-]{1,32}", raw["_base_version"])):
            raise ValueError
        options = json.dumps(server_options.validate(json.loads(raw["_options"])))
        meta = {}
        if raw["modpack"] == "catalog":
            meta = {k: v for k, v in json.loads(raw["_profile"]).items() if k in ("title", "version", "loader", "syncCode")}
            if not {"title", "version", "loader"} <= meta.keys() or not all(isinstance(v, str) and len(v) <= 400 for v in meta.values()):
                raise ValueError
    except (KeyError, TypeError, ValueError, AttributeError):
        raise ValueError(UNREADABLE) from None
    return dict(hours=raw["hours"], modpack=raw["modpack"], mod_revision=raw["mod_revision"], _options=options,
                _profile=json.dumps(meta) if meta else "", _base_version=raw["_base_version"], _mode=raw.get("_mode"))


class Backups:
    def __init__(self, app):
        self.app = app
        self.lock = threading.Lock()
        self.job = dict(id=0, busy=False, message="", error="", done=0, total=0)

    # Lists. Each world keeps `source`, which stays on this PC, for the actions below.

    def _minecraft(self):
        h = self.app.harbor
        h._maintain()
        with h._db() as db:
            rows = {r["id"]: r for r in db.execute("SELECT * FROM requests WHERE game='minecraft' AND _trial=0 ORDER BY created")}
            labels = dict(db.execute("SELECT world,name FROM door_labels"))
        groups = {}
        for row in rows.values():
            # Each session is a copy of the one before it. Follow them back to the first.
            first, seen = row, set()
            while (first["world"] or "").startswith("copy:") and first["world"][5:] in rows and first["id"] not in seen:
                seen.add(first["id"])
                first = rows[first["world"][5:]]
            groups.setdefault(first["id"], []).append(row)
        worlds = []
        for first, sessions in groups.items():
            rows_ = [r for r in sessions if r["status"] in ("starting", "running", "stopping", "stopped", "failed")]
            last = next((r for r in reversed(rows_) if r["status"] != "stopped" or r["backup"] or h._recoverable(r["id"])), None)
            if not last:
                continue  # Never got as far as a world.
            name = next((labels[r["id"]] for r in reversed(rows_) if r["id"] in labels), "") or next(
                (r["world_name"] for r in reversed(rows_) if r["world_name"]), "") or (
                harbor._public(last).get("pack_title") or "Minecraft")+time.strftime(" %b %d", time.localtime(rows[first]["created"]))
            item = dict(game="minecraft", id=first, name=name, copies=[], source={},
                        status="running" if last["status"] in ("starting", "running", "stopping") else
                        "crashed" if last["status"] == "failed" else "")
            for row in rows_:
                folder = h.root/row["id"]/"backup"
                if not row["backup"] or folder.is_symlink() or not (folder/"level.dat").is_file():
                    continue
                salvaged = CHECK in (row["message"] or "")
                item["copies"].append(dict(id=row["id"], at=int((folder/"level.dat").stat().st_mtime*1000), bytes=copies.size(folder),
                                           kind="unsure" if salvaged else "good", pinned=False, fixed=True))
                item["source"][row["id"]] = (folder, row)
                if salvaged and row is last and not row["message"].startswith("Restored"):
                    item["status"] = "crashed"
            worlds.append(item)
        return worlds

    def _dedicated(self, wanted):
        data = self.app.dedicated.handle(OWNER, "owner", True, self.app.harbor.bind)
        for row in data["rooms"]:
            if row["game"] == wanted and row.get("location") != "windows" and row["status"] != "pending":
                folder = self.app.dedicated.root/wanted/"rooms"/row["id"]
                item = self._room(wanted, row, folder/"backups")
                item.update(retention=dedicated.backup_limit(folder), separateStarts=True)
                yield item

    def _valheim(self):
        data = self.app.valheim.handle(OWNER, "owner", True, self.app.harbor.bind)
        for row in data["rooms"]:
            if row["location"] == "local" and row["status"] != "pending":
                yield self._room("valheim", row, self.app.valheim.runtime.base/"rooms"/row["id"]/"backups")

    @staticmethod
    def _room(game, row, base):
        return dict(game=game, id=row["id"], name=row["name"],
                    status="running" if row["status"] in ("starting", "running", "stopping") else
                    "crashed" if row["status"] == "failed" else "",
                    source={c["id"]: (base/c["id"], row) for c in row["copies"]},
                    copies=[Backups._copy(base, c) for c in row["copies"]])

    @staticmethod
    def _copy(base, c):
        manual = copies.manual(base, c["id"]).exists()
        kind = ("unsure" if manual else "start") if c["unproven"] else "manual" if manual else "good"
        return dict(id=c["id"], at=int(c["id"])//10**6, bytes=c["bytes"], pinned=c["pinned"], kind=kind, fixed=manual)

    def _terraria(self):
        t = self.app.terraria
        data = t.handle(self.app.harbor.bind, None)
        for row in data["profiles"]:
            if row["modded"]:
                continue
            base = t.base/"snapshots"/row["name"]
            running = data["name"] == row["name"] and data["status"] in ("starting", "running", "stopping")
            item = dict(game="terraria", id=row["name"], name=row["name"], copies=[], source={},
                        status="running" if running else "crashed" if (t.base/(row["name"]+".open")).is_file() else "")
            for key in row["backups"]:
                kind, stamp, _ = key[:-4].split("-")
                unsure = (base/(key+".unsure")).is_file()
                item["copies"].append(dict(id=key, at=int(stamp)//10**6, bytes=(base/key).stat().st_size,
                                           kind="good" if kind == "auto" else "unsure" if unsure else kind,
                                           pinned=(base/(key+".pinned")).is_file(), fixed=kind == "manual"))
                item["source"][key] = (base/key, row)
            yield item

    def _worlds(self, game):
        rows = list(self._minecraft() if game == "minecraft" else self._valheim() if game == "valheim"
                    else self._terraria() if game == "terraria" else prism_worlds.listing() if game == "prism" else self._dedicated(game))
        for world in rows:
            world["copies"].sort(key=lambda c: c["at"], reverse=True)
            world["lastGood"] = next((c["at"] for c in world["copies"] if c["kind"] not in ("start", "unsure", "after")), 0)
        return rows

    def listing(self):
        worlds, warnings = [], []
        for game, label in (("minecraft", "Minecraft"), ("prism", "Prism singleplayer"), ("valheim", "Valheim"), ("zomboid", "Project Zomboid"),
                            ("palworld", "Palworld"), ("terraria", "Terraria")):
            try:
                worlds += [{k: v for k, v in w.items() if k not in ("source", "profile", "live")} for w in self._worlds(game)]
            except (OSError, ValueError, KeyError, TypeError):
                warnings.append(f"Could not read the {label} saves. Their files are still on this PC.")
        return dict(worlds=worlds, warnings=warnings, job=self.status())

    def _find(self, body):
        game, world, copy = (body.get(k) for k in ("game", "world", "copy"))
        if game not in ("minecraft", "prism", "valheim", "zomboid", "palworld", "terraria"):
            raise ValueError("Choose a game.")
        item = next((w for w in self._worlds(game) if w["id"] == world), None)
        chosen = next((c for c in item["copies"] if c["id"] == copy), None) if item else None
        if not chosen:
            raise ValueError(GONE)
        return item, chosen, *item["source"][copy]

    # One copy job at a time, beside the page, because a large world can take minutes.

    def status(self):
        with self.lock:
            return dict(self.job)

    def _progress(self, size):
        with self.lock:
            self.job["done"] += size

    def _start(self, message, total, work, *, restored=None):
        with self.lock:
            if self.job["busy"]:
                raise ValueError("Wait for the current copy to finish.")
            if restored and self.job.get("restored") != restored:
                raise ValueError("The restore result has expired.")
            self.job = dict(id=self.job["id"]+1, busy=True, message=message, error="", done=0, total=total)
            if restored:
                self.job["restored"] = restored

        def run():
            result = dict(message="", error="Could not finish. Check the drive and free disk space.")
            try:
                result = dict(message=work(), error="")
            except (ValueError, PermissionError) as error:
                result = dict(message="", error=str(error) or result["error"])
            except Exception:
                pass
            finally:
                with self.lock:
                    self.job.update(result, busy=False)
        threading.Thread(target=run, daemon=True).start()

    def handle(self, body):
        if body is None:
            return self.listing()
        action = body.get("action")
        if action == "list":
            return self.listing()
        if action == "job":
            return self.status()
        if action == "drives":
            return self._drive_copies()
        name = body.get("name", "")
        if not isinstance(name, str) or len(name) > 60 or action in ("restore", "import") and not name.strip():
            raise ValueError("Give the restored world a name.")
        name = name.strip()
        if action == "check":
            folder, record = self._open(body)
            self._start(f"Checking {record['World']}…", record["Bytes"], lambda: self._check(folder, record))
        elif action == "import":
            folder, record = self._open(body)
            self._start(f"Bringing back {record['World']}…", record["Bytes"], lambda: self._import(folder, record, name))
        elif action == "play":
            target = self.status().get("restored")
            if (not target or set(body) != {"action", "world", "confirm", "quick"} or
                    body["world"] != target["id"] or body["confirm"] is not True or type(body["quick"]) is not bool):
                raise ValueError("Confirm the restored world before playing.")

            def launch():
                workshop.play(target["instance"], target["revision"], restored=target, quick=body["quick"])
                return f"Launch requested from Prism. If Minecraft shows the menu, choose Singleplayer and the folder “{target['folder']}”."

            self._start("Backing up worlds before play…", 0, launch, restored=target)
        elif action == "manual":
            world = next((w for w in self._worlds("prism") if w["id"] == body.get("world") and w["canBackup"]), None)
            if not world or body.get("game") != "prism":
                raise ValueError("Choose an available Prism world.")
            self._start(f"Backing up {world['name']}…", 0, lambda: prism_worlds.manual(world))
        elif action == "retention":
            game, keep = body.get("game"), body.get("retention")
            if game not in ("zomboid", "palworld") or type(keep) is not int or keep not in dedicated.BACKUP_LIMITS:
                raise ValueError("Choose a listed backup limit for a local server.")
            host = self.app.dedicated
            with host.lock:
                world = next((w for w in self._dedicated(game) if w["id"] == body.get("world")), None)
                if not world:
                    raise ValueError("Choose a world on this PC.")
                dedicated._write(host.root/game/"rooms"/world["id"]/"retention.json", keep)
        elif action == "pin":
            self._pin(*self._find(body), body.get("pinned"))
        elif action in ("serverPlan", "serverCopy"):
            if body.get("game") != "prism":
                raise ValueError("Choose a Prism singleplayer backup.")
            world, copy, path, _ = self._find(body)
            version, plans = self._server_plans(path)
            if action == "serverPlan":
                return dict(version=version, choices=[dict(id=k, label=v[0]) for k, v in plans.items()])
            selection = body.get("template")
            if (body.get("confirm") is not True or body.get("version") != version or
                    not isinstance(selection, str) or selection not in plans):
                raise ValueError("Review the matching server settings again.")
            _minecraft_name(name)
            self._start(f"Copying {world['name']} to a new server…", 0,
                        lambda: self._server_copy(path, copy["bytes"], version, plans[selection][1], name))
        elif action == "verify":
            if body.get("game") != "prism" or set(body) != {"action", "game", "world", "copy"}:
                raise ValueError("Choose a Prism singleplayer copy.")
            world, copy, path, _ = self._find(body)
            self._start(f"Checking {world['name']}…", copy["bytes"], lambda: prism_worlds.verify(path, self._progress))
        elif action == "restore":
            world, copy, path, row = self._find(body)
            self._start(f"Restoring {world['name']}…", 0, lambda: self._restore(world, copy, path, row, name))
        elif action == "export":
            found = self._find(body)
            drive = self._drive(body.get("drive"))
            self._start(f"Saving {found[0]['name']} to {drive['label']}…", found[1]["bytes"], lambda: self._export(*found, drive))
        else:
            raise ValueError("Choose a supported action.")
        return self.status()

    def _pin(self, world, copy, path, row, on):
        if type(on) is not bool:
            raise ValueError("Choose whether to keep this copy.")
        if copy["fixed"]:
            raise ValueError("This copy is always kept.")
        if world["game"] == "prism":
            prism_worlds.pin(path, on)
        elif world["game"] != "terraria":
            copies.pin(path.parent, copy["id"], on)
        elif not on:
            path.with_name(path.name+".pinned").unlink(missing_ok=True)
        elif sum(c["pinned"] for c in world["copies"] if c is not copy) >= copies.MAX_PINNED:
            raise ValueError(f"Each world can keep up to {copies.MAX_PINNED} saves forever. Stop keeping another one first.")
        else:
            with self.app.terraria.lock:  # Held while it cleans up.
                if not path.is_file():
                    raise ValueError(GONE)
                path.with_name(path.name+".pinned").touch(mode=0o600)

    def _restore(self, world, copy, path, row, name):
        bind = self.app.harbor.bind
        if world["game"] == "minecraft":
            self._place_minecraft(dict(row), path, name, copy["kind"])
        elif world["game"] == "prism":
            self._restore_prism(path, row, name)
        elif world["game"] == "terraria":
            self.app.terraria.handle(bind, dict(action="restore", name=world["id"], backup=copy["id"], copyName=name))
        else:
            host = self.app.valheim if world["game"] == "valheim" else self.app.dedicated
            host.handle(OWNER, "owner", True, bind, dict(action="restore", id=world["id"], backup=copy["id"], name=name))
        return f"Restored as {name}. The original world was not changed."

    def _server_plans(self, source):
        version = prism_worlds._level_title(source, version=True)
        if not version or not re.fullmatch(r"[0-9]+(?:[.][0-9]+){1,2}", version):
            raise ValueError("Could not read a release version from level.dat. Save the world in its original version and back it up again.")
        choices = {}
        if harbor.runtimes.MC.fullmatch(version):
            choices["vanilla"] = ("Vanilla · no gameplay mods", dict(
                modpack="vanilla", mod_revision="" if version == harbor.VERSION else version,
                _base_version=version, _profile="", _options=json.dumps(server_options.DEFAULTS), hours=0))
        for world in self._worlds("minecraft"):
            if not world["copies"]:
                continue
            row = world["source"][world["copies"][0]["id"]][1]
            if row["modpack"] == "vanilla":
                continue
            info = harbor._public(row)
            if info["version"] == version:
                label = info.get("pack_title") or "Fabric"
                plan = {k: row[k] for k in ("modpack", "mod_revision", "_base_version", "_profile")}
                plan.update(hours=0, _options=json.dumps(server_options.DEFAULTS))
                choices[row["id"]] = (label + " · from " + world["name"], plan)
        return version, choices

    def _server_copy(self, source, size, version, plan, name):
        root = self.app.harbor.root
        if shutil.disk_usage(root).free < 2*size+SPARE:
            raise ValueError("There is not enough free space to copy this world.")
        with tempfile.TemporaryDirectory(prefix=".import-", dir=root) as temp:
            folder = Path(temp)
            with prism_worlds.prism.LOCK:
                if not prism_worlds._expected(source):
                    raise ValueError("Make a fresh backup with a checksum first.")
                prism_worlds._publish(source, folder, "save", guard=lambda: None)
            if prism_worlds._level_title(folder/"save", version=True) != version:
                raise ValueError("The world version changed. Review the copy again.")
            self._place_minecraft(plan, folder/"save", name, "manual")
        return f"Created {name} for Minecraft {version}. Open Servers and choose this saved world to start it. Your singleplayer save is unchanged."

    def _place_minecraft(self, row, source, name, kind):
        """A new stopped world that starts from this copy."""
        _minecraft_name(name)
        h = self.app.harbor
        ident = secrets.token_hex(16)
        folder = h.root/ident
        # Only remove the destination on rollback if this job published it.
        published = False
        if os.path.lexists(folder):
            raise ValueError("A world already uses this location. Try restoring again.")
        stage = Path(tempfile.mkdtemp(prefix=".import-", dir=h.root))
        try:
            harbor._copy_world(source, stage/"backup")
            _flush(stage, files=True)  # The list must never name a world that a power cut could empty.
            stage.rename(folder)
            published = True
            _sync(h.root)
            mode = row.get("_mode") if row.get("_mode") in harbor.MODES else "new"
            row.update(id=ident, game="minecraft", actor=OWNER, world=mode, _mode=mode, world_name=name, created=int(time.time()),
                       expires=0, status="stopped", message="Restored copy ready."+("" if kind in ("good", "manual") else " "+CHECK+"."), backup=1, _bind=h.bind, _started=0,
                       _friend_game="", _trial=0, _trial_ready=0)
            row.pop("_game_port", None)
            with h._db() as db:
                known = {r["name"] for r in db.execute("PRAGMA table_info(requests)")}
                keys = [k for k in row if k in known]
                db.execute(f"INSERT INTO requests ({','.join(keys)}) VALUES ({','.join('?'*len(keys))})", [row[k] for k in keys])
        except BaseException:
            shutil.rmtree(folder if published else stage, ignore_errors=True)
            raise

    # Copies on another drive.

    def _drive(self, key):
        found = next((d for d in drives(self.app.harbor.root) if d["id"] == key), None)
        if not found:
            raise ValueError("That drive is not connected. Plug it in, open it in your file manager and refresh.")
        return found

    def _drive_copies(self):
        found, rows, unreadable = drives(self.app.harbor.root), [], 0
        for drive in found:
            parent = Path(drive["id"])/FOLDER
            if parent.is_symlink() or not parent.is_dir():
                continue
            for folder in parent.iterdir():
                record = None if folder.name.startswith(".") else _record(folder)
                if record:
                    rows.append(dict(drive=drive["id"], folder=folder.name, game=record["Game"], world=record["World"],
                                     kind=record["Kind"], at=record["At"], bytes=record["Bytes"], usable=record["App"] == "linux"))
                elif not folder.name.startswith(".") and folder.is_dir():
                    unreadable += 1
        return dict(drives=found, copies=sorted(rows, key=lambda r: r["at"], reverse=True), unreadable=unreadable)

    def _open(self, body):
        drive, name = self._drive(body.get("drive")), body.get("folder")
        if not isinstance(name, str) or not name or name.startswith(".") or "/" in name or "\0" in name:
            raise ValueError("Choose a copy.")
        folder = Path(drive["id"])/FOLDER/name
        record = _record(folder)
        if not record or folder.parent.is_symlink():
            raise ValueError("This copy cannot be read. Check the drive and refresh.")
        if record["App"] != "linux":
            raise ValueError("This copy was made by Game Harbor on Windows. Bring it back there.")
        return folder, record

    def _profile(self, game, row):
        """Settings needed to use the world again. Never a password, invite or player."""
        if game == "minecraft":
            return {k: row[k] for k in ("hours", "modpack", "mod_revision", "_options", "_profile", "_base_version", "_mode")}
        if game == "prism":
            return {"instance": row["instance"]}
        if game == "terraria":
            return terraria.profile(row)
        keys = ("network", "profile", "hours", "mods", "preset", "saveInterval", "autoBackups") if game == "valheim" else (
            "network", "hours", "preset", "settings", "mods")
        return {k: row[k] for k in keys if k in row}

    def _export(self, world, copy, path, row, drive):
        if drive["free"] < copy["bytes"]+SPARE:
            raise ValueError(f"There is not enough free space on {drive['label']}.")
        parent = Path(drive["id"])/FOLDER
        try:
            parent.mkdir(mode=0o700, exist_ok=True)
            if parent.is_symlink():
                raise OSError
            stage = Path(tempfile.mkdtemp(prefix=".partial-", dir=parent))
            try:
                data, files, seen = stage/"data", {}, 0
                data.mkdir()
                if world["game"] == "terraria":
                    files["harbor.wld"] = _checked(open(path, "rb"), data/"harbor.wld", self._progress)
                    seen = files["harbor.wld"]["Size"]
                else:
                    for item in sorted(path.rglob("*")):
                        rel = item.relative_to(path)
                        if item.is_symlink() or not (item.is_file() or item.is_dir()):
                            raise ValueError("This copy contains links, so it was not saved to the drive.")
                        if item.is_dir():
                            if not private(world["game"], rel/"x"):
                                (data/rel).mkdir()
                            continue
                        seen += item.stat().st_size
                        if private(world["game"], rel):
                            continue
                        reader = open(item, "rb")
                        if world["game"] == "zomboid" and rel.parts[0] == "Server" and rel.suffix == ".ini":
                            with reader:
                                reader = io.BytesIO(SECRET.sub(rb"\1", reader.read()))
                        files[rel.as_posix()] = _checked(reader, data/rel, self._progress)
                if not files or seen != copy["bytes"]:
                    raise ValueError(GONE)  # Clean-up removed it while it was being read.
                if world["game"] == "prism":
                    # Check the actual exported bytes against the original backup.
                    prism_worlds.verify(path, None, staged=data)
                record = dict(Format=1, App="linux", Game=world["game"], World=world["name"], Kind=copy["kind"], At=copy["at"],
                              Bytes=sum(f["Size"] for f in files.values()), Profile=self._profile(world["game"], row), Files=files)
                with open(stage/RECORD, "x") as out:
                    json.dump(record, out)
                    out.flush()
                    os.fsync(out.fileno())
                title = " ".join(re.sub("[^A-Za-z0-9 _-]+", " ", world["name"]).split())
                stamp = time.strftime("%Y-%m-%d %H%M", time.localtime(copy["at"]/1000))
                _flush(stage, files=False)  # Its files are already flushed.
                stage.rename(parent/" ".join(f"{world['game']} {title} {stamp} {secrets.token_hex(3)}".split()))
                _sync(parent)
            finally:
                shutil.rmtree(stage, ignore_errors=True)
        except OSError:
            raise ValueError(f"Could not finish the copy on {drive['label']}. Check that it is connected and has free space.") from None
        return f"Saved {world['name']} to {drive['label']}."

    def _ready(self, folder, record):
        """Everything that can be ruled out quickly. Returns the step that adds the world."""
        _preflight(folder, record)
        place = getattr(self, "_import_"+record["Game"], None) if record["Game"] in (
            "minecraft", "prism", "valheim", "terraria") else self._import_dedicated if record["Game"] in dedicated_games.GAMES else None
        if not place:
            raise ValueError(UNREADABLE)
        if record["Game"] == "minecraft":
            if "level.dat" not in record["Files"]:
                raise ValueError(DAMAGED)
            _minecraft_profile(record["Profile"])
        return place

    def _check(self, folder, record):
        """Read a whole copy and compare it with its record. Nothing is written."""
        self._ready(folder, record)
        for key, want in record["Files"].items():
            try:
                got = _checked(_inside(folder, ("data", *_parts(key))), None, self._progress)
            except OSError as error:
                raise ValueError(DAMAGED if error.errno in MISSING else UNREAD) from None
            if got != want:
                raise ValueError(DAMAGED)
        return ("Check passed. Every file matches its saved checksum" +
                (" and the server settings can be read" if record["Game"] == "minecraft" else "") + ". No world was created.")

    def _import(self, folder, record, name):
        """Check every file against the record before any world is created."""
        root = self.app.harbor.root
        if record["Game"] == "minecraft":
            _minecraft_name(name)
        place = self._ready(folder, record)
        # Minecraft worlds are copied once more here before the checked files are removed.
        if shutil.disk_usage(root).free < record["Bytes"]*(2 if record["Game"] == "minecraft" else 1)+SPARE:
            raise ValueError("There is not enough free space on this PC to bring this world back.")
        stage = Path(tempfile.mkdtemp(prefix=".import-", dir=root))
        try:
            world = stage/"1"  # Named like one of our own copies.
            world.mkdir()
            for key, want in record["Files"].items():
                parts = _parts(key)
                target = world.joinpath(*parts)
                try:
                    target.parent.mkdir(parents=True, exist_ok=True)
                    got = _checked(_inside(folder, ("data", *parts)), target, self._progress)
                except OSError as error:
                    if error.errno in MISSING:
                        raise ValueError(DAMAGED) from None
                    raise ValueError("Could not copy the world to this PC. Check the drive and free disk space.") from None
                if got != want:
                    raise ValueError(DAMAGED)
            place(record, world, name)
        finally:
            shutil.rmtree(stage, ignore_errors=True)
        return f"Brought back as {name}. The copy on your drive was not changed."

    def _import_prism(self, record, world, name):
        self._restore_prism(world, record["Profile"], name)

    def _restore_prism(self, source, profile, name):
        target = prism_worlds.restore(source, profile, name)
        if target:
            with self.lock:
                self.job["restored"] = target

    def _import_minecraft(self, record, world, name):
        self._place_minecraft(_minecraft_profile(record["Profile"]), world, name, record["Kind"])

    def _import_terraria(self, record, world, name):
        t = self.app.terraria
        try:
            p = terraria.profile(dict(record["Profile"], name=name))
        except (TypeError, KeyError):
            raise ValueError(UNREADABLE) from None
        if p["modded"]:
            raise ValueError(UNREADABLE)
        with t.lock:
            t._folder()
            target = t.base/(name+".wld")
            if os.path.lexists(target) or t._has_history(name) or name in t._profiles():
                raise ValueError("Give the restored copy a new name.")
            if not terraria.world_file(world/"harbor.wld"):
                raise ValueError(DAMAGED)
            # The import folder is on the same disk, and its files are already flushed.
            t._write(p)
            try:
                os.link(world/"harbor.wld", target)  # Appears whole, and never replaces a world.
            except OSError:
                (t.base/(name+".profile.json")).unlink(missing_ok=True)
                raise

    def _import_valheim(self, record, world, name):
        rooms = self.app.valheim
        raw = record["Profile"]
        source = {k: raw[k] for k in ("network", "profile", "hours", "mods", "preset", "saveInterval", "autoBackups") if k in raw}
        try:
            mods = source.setdefault("mods", [])
            if not isinstance(source["profile"], str) or not isinstance(mods, list) or not all(isinstance(m, str) for m in mods):
                raise ValueError
            valheim._validate(dict(source, id="0"*32, name="Harbor", password="" if source["network"] == "lan" else "x"*16))
        except (KeyError, TypeError, ValueError):
            raise ValueError(UNREADABLE) from None
        saves = [world/n for n in ("worlds_local", "worlds")]
        if not any((s/"Harbor.db").is_file() and (s/"Harbor.fwl").is_file() or any(
                all(ok.with_name(ok.name[:-2]+end).is_file() for end in ("db2", "fwl2", "chunks"))
                for ok in (s/"Harbor").glob("_main.*.ok")) for s in saves):
            raise ValueError(DAMAGED)
        with rooms.lock:
            directory = json.loads(rooms.file.read_text()) if rooms.file.exists() else {}
            rooms._restore(dict(source, actor=OWNER, creator="owner", location="local"), world.parent, dict(name=name, backup=world.name), directory)
            valheim._write(rooms.file, directory)

    def _import_dedicated(self, record, world, name):
        host, game, raw = self.app.dedicated, record["Game"], record["Profile"]
        row = dict({k: raw[k] for k in ("network", "hours", "preset", "settings", "mods") if k in raw}, game=game, creator="owner",
                   admin=secrets.token_hex(14), password="", members=[], invite="", name=name)
        try:
            if row["network"] not in ("lan", "online") or type(row["hours"]) is not int or row["hours"] not in (0, 1, 2, 4):
                raise ValueError
            dedicated_games.validate(row)
        except (KeyError, TypeError, ValueError):
            raise ValueError(UNREADABLE) from None
        if not dedicated.NAME.fullmatch(name):
            raise ValueError("Choose a world name of 1–40 letters, numbers, spaces, dashes or underscores.")
        if not dedicated.has_save(world, game):
            raise ValueError(DAMAGED)
        with host.lock:
            folder = host.root/game/"rooms"/secrets.token_hex(16)
            folder.mkdir(mode=0o700, parents=True)
            try:
                dedicated.copy_world(world, folder/"world", game)
                dedicated.write_status(folder, "stopped", "Restored copy ready.")
                dedicated._write(folder/"room.json", dict(row, id=folder.name))
            except BaseException:
                shutil.rmtree(folder, ignore_errors=True)
                raise
