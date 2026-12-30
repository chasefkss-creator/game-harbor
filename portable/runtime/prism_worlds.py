"""Single-player snapshots. Only save folders are copied, while Prism is idle."""
from contextlib import nullcontext
import gzip
import hashlib
import io
import logging
import os
from pathlib import Path
import re
import secrets
import shutil
import stat
import threading
import time
import zlib

import copies
import prism

STAMP = re.compile(r"(start|after|manual)-([0-9]{19})")
STAGE = re.compile(r"\.harbor-world-[0-9a-f]{24}")
STAGE_MARKER = b"prism-world-stage"
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9 _-]{0,39}")
LOG = logging.getLogger(__name__)
MISMATCH = "This copy no longer matches its saved checksum. Try another copy."


def base():
    return prism.BACKUPS / ".worlds"


def saved_name(name):
    return isinstance(name, str) and name and not name.startswith(".") and name.isprintable() and "/" not in name and "\\" not in name


def dirs(path):
    try:
        with prism._directory(path) as folder:
            with os.scandir(folder) as entries:
                return [e.name for e in entries if saved_name(e.name) and e.is_dir(follow_symlinks=False)]
    except FileNotFoundError:
        return []


def live_worlds(instance, *, warnings=None):
    saves = prism.world_game_folder(prism.INSTANCES / instance) / "saves"
    try:
        with prism._directory(saves) as folder:
            result = prism._files(folder, "worlds")
            if warnings is not None and result["skipped"]:
                warnings.append("Some save folders are linked or unreadable.")
            return saves, {r["name"]: r["id"] for r in result["files"]}
    except FileNotFoundError:
        return saves, {}


def listing():
    worlds = []
    live = {}
    try:
        prism.require_primary()
        profiles = dirs(prism.INSTANCES)
    except ValueError:
        profiles = []
    for instance in profiles:
        if instance.startswith(("-", "_")) or any(c in instance for c in "\\:"):
            continue
        try:
            with prism._directory(prism.INSTANCES / instance) as folder:
                values = prism._config(prism._read(folder, "instance.cfg")[0])
                live[instance] = values.get("name") or instance
        except (OSError, ValueError):
            continue
    for instance in sorted(live.keys() | set(dirs(base()))):
        try:
            saves, found = live_worlds(instance) if instance in live else (None, {})
        except (OSError, ValueError):
            saves, found = None, {}
        for world in sorted(found.keys() | set(dirs(base() / instance))):
            path = base() / instance / world
            items, sources = [], {}
            profile = dict(instance=instance, world=world)
            for key in dirs(path):
                match = STAMP.fullmatch(key)
                if match:
                    kind, at = match.groups()
                    items.append(dict(id=key, at=int(at)//10**6, bytes=copies.size(path/key), kind=kind,
                                      pinned=copies.pinned(path, key), fixed=kind == "manual"))
                    sources[key] = (path/key, profile)
            ident = hashlib.sha256(os.fsencode(instance + "\0" + world)).hexdigest()
            worlds.append(dict(game="prism", id=ident, name=world, instance=live.get(instance, instance),
                               status="" if world in found else "gone", copies=items, source=sources,
                               canBackup=world in found, profile=profile, live=saves/world if world in found else None))
    return worlds


def _tree(src, dst=None, checksum=None, progress=None, *, saved=False):
    """Inventory, copy or check the tree through pinned source handles.

    Unlike the source fingerprint, the checksum covers names and bytes only.
    Frame sorted entries as D name NUL ... E or F name NUL size NUL bytes.
    """
    before = os.fstat(src)
    digest, size = hashlib.sha256(), 0
    if dst and checksum is None:
        checksum = hashlib.sha256()
    with os.scandir(src) as entries:
        for entry in sorted(entries, key=lambda e: e.name):
            name = entry.name
            if name == "session.lock":
                if saved:
                    raise ValueError("This copy contains a Minecraft session lock. Try another copy.")
                continue
            info = entry.stat(follow_symlinks=False)
            token = prism._token(name, info)
            # The device number is useful for live identity checks, but it can
            # change when Btrfs remounts the same unchanged world.
            digest.update(repr((name, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns)).encode())
            if stat.S_ISDIR(info.st_mode) and info.st_uid == os.getuid():
                if checksum is not None:
                    checksum.update(b"D" + os.fsencode(name) + b"\0")
                child = os.open(name, prism.DIR_FLAGS, dir_fd=src)
                try:
                    if token != prism._token(name, os.fstat(child)):
                        raise ValueError("The world changed during copying.")
                    target = dst/name if dst else None
                    if target:
                        target.mkdir(mode=0o700)
                    sub, count = _tree(child, target, checksum, progress, saved=saved)
                    digest.update(sub.encode())
                    size += count
                finally:
                    os.close(child)
            elif prism._regular(info):
                size += info.st_size
                if checksum is None:
                    continue
                checksum.update(b"F" + os.fsencode(name) + b"\0" + str(info.st_size).encode() + b"\0")
                with os.fdopen(os.open(name, prism.READ_FLAGS, dir_fd=src), "rb") as reader:
                    if token != prism._token(name, os.fstat(reader.fileno())):
                        raise ValueError("The world changed during copying.")
                    with (dst/name).open("xb") if dst else nullcontext() as out:
                        remaining = info.st_size
                        while remaining:
                            chunk = reader.read(min(remaining, 1 << 20))
                            if not chunk:
                                raise ValueError("The world changed during copying.")
                            checksum.update(chunk)
                            if out:
                                out.write(chunk)
                            if progress:
                                progress(len(chunk))
                            remaining -= len(chunk)
                        if out:
                            out.flush()
                            os.fsync(out.fileno())
                    if token != prism._token(name, os.fstat(reader.fileno())):
                        raise ValueError("The world changed during copying.")
            else:
                raise ValueError("This world contains a linked or unsupported file.")
    if prism._token("", before) != prism._token("", os.fstat(src)):
        raise ValueError("The world changed during copying.")
    if checksum is not None:
        checksum.update(b"E")
    if dst:
        directory = os.open(dst, prism.DIR_FLAGS)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    return digest.hexdigest(), size


def _expected(source):
    if not STAMP.fullmatch(source.name):
        return None  # Imports from other drives have their own manifest.
    with prism._directory(source.parent) as folder:
        try:
            raw, _ = prism._read(folder, source.name+".sha256", 64)
            if not re.fullmatch(b"[0-9a-f]{64}", raw):
                raise ValueError
            return raw.decode("ascii")
        except FileNotFoundError:
            return None  # Older copies have no checksum.
        except (OSError, ValueError):
            raise ValueError("The saved checksum cannot be read. Try another copy.") from None


def _check_level(src):
    try:
        level = os.stat("level.dat", dir_fd=src, follow_symlinks=False)
        if not prism._regular(level) or not level.st_size:
            raise ValueError("This Minecraft save is incomplete.")
    except FileNotFoundError:
        raise ValueError("This Minecraft save is incomplete.") from None


def verify(source, progress, *, staged=None):
    with prism.LOCK, prism._directory(staged if staged is not None else source) as src:
        _check_level(src)
        expected = _expected(source)
        checksum = hashlib.sha256()
        before = _tree(src, checksum=checksum, progress=progress, saved=True)
        if before != _tree(src, saved=True):
            raise ValueError("The copy changed during verification. Check it again.")
        if expected is None:
            return "Basic check only. The files are readable, but there is no saved checksum to compare."
        if checksum.hexdigest() != expected:
            raise ValueError(MISMATCH)
        return "Checksum matched. The files are unchanged since backup. Open the restored world in Minecraft to check gameplay."


def _sweep(folder, *, retired=False):
    """Clean up interrupted jobs without following links or guessing folder ownership."""
    cutoff = time.time() - 48*60*60
    try:
        with os.scandir(folder) as entries:
            for entry in entries:
                stage = STAGE.fullmatch(entry.name)
                old_backup = retired and entry.name.startswith(".retired-") and STAMP.fullmatch(entry.name[9:])
                if not (stage or old_backup):
                    continue
                try:
                    info = entry.stat(follow_symlinks=False)
                    if not stat.S_ISDIR(info.st_mode) or info.st_uid != os.getuid() or info.st_mtime > cutoff:
                        continue
                    if stage:
                        child = os.open(entry.name, prism.DIR_FLAGS, dir_fd=folder)
                        try:
                            marker, _ = prism._read(child, ".stage", len(STAGE_MARKER))
                            if marker != STAGE_MARKER:
                                continue
                        finally:
                            os.close(child)
                    shutil.rmtree(entry.name, dir_fd=folder)
                except (OSError, ValueError):
                    continue
    except OSError:
        pass


def _publish(source, parent, name, guard=prism._idle, *, fingerprint="", size=None, backup=False):
    # The staging directory itself cannot be mistaken for a world.
    with prism._directory(source) as src, prism._directory(parent, create=True) as target:
        _check_level(src)
        expected = None if backup else _expected(source)
        if size is None:
            fingerprint, size = _tree(src)
        _sweep(target, retired=backup)
        space = os.fstatvfs(target)
        if space.f_bavail * space.f_frsize < size + (64 << 20):
            raise ValueError("There is not enough free space to copy this world.")
        stage = ".harbor-world-" + secrets.token_hex(12)
        os.mkdir(stage, 0o700, dir_fd=target)
        try:
            stage_fd = os.open(stage, prism.DIR_FLAGS, dir_fd=target)
            try:
                prism._new_file(stage_fd, ".stage", STAGE_MARKER)
                os.mkdir("world", 0o700, dir_fd=stage_fd)
                pinned_path = Path(f"/proc/self/fd/{stage_fd}") / "world"
                checksum = hashlib.sha256()
                copied, _ = _tree(src, pinned_path, checksum, saved=expected is not None)
                if copied != fingerprint or _tree(src)[0] != fingerprint:
                    raise ValueError("The world changed during copying.")
                if expected is not None and checksum.hexdigest() != expected:
                    raise ValueError(MISMATCH)
                guard()
                if any(n.casefold() == name.casefold() for n in os.listdir(target)):
                    raise ValueError("Choose a new save folder name.")
                # Reserving the name makes even an empty existing save a conflict.
                if backup:
                    prism._new_file(target, name+".sha256", checksum.hexdigest().encode())
                try:
                    os.mkdir(name, 0o700, dir_fd=target)
                    try:
                        os.rename("world", name, src_dir_fd=stage_fd, dst_dir_fd=target)
                    except BaseException:
                        os.rmdir(name, dir_fd=target)
                        raise
                except BaseException:
                    if backup:
                        os.unlink(name+".sha256", dir_fd=target)
                    raise
                os.fsync(target)
            finally:
                os.close(stage_fd)
        finally:
            shutil.rmtree(stage, dir_fd=target, ignore_errors=True)


def _retire(folder, old):
    hidden = folder/(".retired-" + old)
    try:
        (folder/old).rename(hidden)
        shutil.rmtree(hidden)
        (folder/(old+".source")).unlink(missing_ok=True)
        (folder/(old+".sha256")).unlink(missing_ok=True)
    except OSError:
        LOG.warning("Could not finish removing an old Prism backup.")


def snapshot(instance, source, kind, guard=prism._idle):
    folder = base() / instance / source.name
    with prism._directory(source) as src:
        fingerprint, size = _tree(src)
    keys = sorted((key for key in dirs(folder) if STAMP.fullmatch(key)), key=lambda key: key.split("-", 1)[1], reverse=True)
    same_kind = [key for key in keys if key.startswith(kind + "-")]
    if same_kind and kind != "manual":
        with prism._directory(folder) as target:
            try:
                previous, _ = prism._read(target, same_kind[0]+".source", 128)
                if previous.decode("ascii", errors="replace") == fingerprint:
                    return
            except (OSError, ValueError):
                pass
    key = f"{kind}-{time.time_ns()}"
    _publish(source, folder, key, guard, fingerprint=fingerprint, size=size, backup=True)
    try:
        with prism._directory(folder) as target:
            prism._new_file(target, key+".source", fingerprint.encode())
    except OSError:
        LOG.warning("Could not record the source of a Prism backup.")

    if kind != "manual":
        # Keep a starting point through repeated crashes until a later play
        # session produces a fresh after-play copy.
        last_after = next((k.split("-", 1)[1] for k in keys if k.startswith("after-")), "")
        since_after = [k for k in [key, *same_kind] if k.split("-", 1)[1] > last_after]
        anchor = since_after[-1] if kind == "start" and since_after else None
        unpinned = [old for old in [key, *same_kind] if old != anchor and not copies.pinned(folder, old)]
        for old in unpinned[3:]:
            _retire(folder, old)


def manual(world):
    with prism.LOCK:
        prism._idle()
        if world["live"] is None:
            raise ValueError("This world is no longer available.")
        snapshot(world["profile"]["instance"], world["live"], "manual")
    return "Saved a copy of " + world["name"] + "."


def pin(path, on):
    if not prism.LOCK.acquire(blocking=False):
        raise ValueError("Wait for the current Prism operation to finish.")
    try:
        _set_pin(path, on)
    finally:
        prism.LOCK.release()


def _set_pin(path, on):
    with prism._directory(path.parent) as folder:
        marker = path.name + ".pinned"
        if not on:
            try:
                os.unlink(marker, dir_fd=folder)
            except FileNotFoundError:
                pass
            return
        if path.is_symlink() or not path.is_dir():
            raise ValueError("This copy is no longer available.")
        if not copies.pinned(path.parent, path.name) and len(list(path.parent.glob("*.pinned"))) >= copies.MAX_PINNED:
            raise ValueError("Unpin a copy first. Each world can keep up to 10 pinned saves.")
        try:
            fd = os.open(marker, prism.CREATE_FLAGS, 0o600, dir_fd=folder)
        except FileExistsError:
            if not prism._regular(os.stat(marker, dir_fd=folder, follow_symlinks=False)):
                raise ValueError("This copy has an invalid pin.")
        else:
            os.close(fd)


def _level_title(path, *, version=False):
    """Read Data.LevelName or Data.Version.Name from a bounded gzip NBT stream. Never edit a save."""
    try:
        with prism._directory(path) as folder:
            raw, _ = prism._read(folder, "level.dat", 2 << 20)
        with gzip.GzipFile(fileobj=io.BytesIO(raw)) as stream:
            data = stream.read((8 << 20) + 1)
        if len(data) > 8 << 20:
            return ""
        pos, budget = 0, 100_000

        def take(n):
            nonlocal pos
            if pos+n > len(data):
                raise ValueError
            pos += n
            return data[pos-n:pos]

        def number(n):
            return int.from_bytes(take(n), "big")

        def string():
            return take(number(2))

        def visit(tag, depth, section=""):
            nonlocal budget
            budget -= 1
            if budget < 0 or depth > 32:
                raise ValueError
            if 1 <= tag <= 6:
                take((1, 2, 4, 8, 4, 8)[tag-1])
            elif tag in (7, 11, 12):
                take(number(4) * {7: 1, 11: 4, 12: 8}[tag])
            elif tag == 8:
                string()
            elif tag == 9:
                item, count = number(1), number(4)
                if count > budget:
                    raise ValueError
                for _ in range(count):
                    visit(item, depth+1)
            elif tag == 10:
                while kind := number(1):
                    key = string()
                    if kind == 8 and ((section == "version" and key == b"Name") or
                                      (not version and section == "data" and key == b"LevelName")):
                        return string().decode("utf-8")
                    child = "data" if depth == 0 and key == b"Data" else ""
                    if version and section == "data" and key == b"Version":
                        child = "version"
                    title = visit(kind, depth+1, child)
                    if title:
                        return title
            else:
                raise ValueError

        if number(1) == 10:
            string()
            title = visit(10, 0)
            if title and len(title) <= 256 and title.isprintable():
                return title
    except (OSError, EOFError, ValueError, zlib.error):
        pass
    return ""


def restore(source, profile, name):
    if not NAME.fullmatch(name):
        raise ValueError("Use 1–40 letters, numbers, spaces, underscores or hyphens for the save folder.")
    with prism.LOCK:
        prism._idle()
        instance = profile.get("instance")
        if not saved_name(instance):
            raise ValueError("This copy does not identify a Prism instance.")
        prism.require_primary()
        path = prism.INSTANCES / instance
        try:
            with prism._directory(path) as folder:
                prism._read(folder, "instance.cfg")
            game = prism.world_game_folder(path)
            with prism._directory(game):
                pass
        except FileNotFoundError:
            raise ValueError(f"Set up the {instance} instance in Prism before restoring this save.") from None
        _publish(source, game/"saves", name)
        # A successful restore remains usable even without a launchable profile.
        try:
            current = prism._instance(instance)
            _, worlds = live_worlds(instance)
            if current["playRevision"] and name in worlds:
                return dict(id=secrets.token_hex(16), instance=instance, label=current["name"], folder=name,
                            token=worlds[name], revision=current["playRevision"], title=_level_title(game/"saves"/name))
        except (OSError, ValueError):
            pass


def before_play(instance):
    prism._idle()
    failures = []
    saves, worlds = live_worlds(instance, warnings=failures)
    for world in worlds:
        try:
            snapshot(instance, saves/world, "start")
        except (OSError, ValueError) as error:
            reason = str(error) if isinstance(error, ValueError) else "Check file access and free disk space."
            prism._idle()
            failures.append(f"Could not copy {world}. {reason}")
    if failures:
        raise ValueError(" ".join(failures[:3]) + (f" And {len(failures)-3} more." if len(failures)>3 else ""))
    return worlds


def finish_play(instance, before, baseline):
    path = prism.INSTANCES / instance
    try:
        with prism._directory(path) as folder:
            settings = prism._config(prism._read(folder, "instance.cfg")[0])
    except (OSError, ValueError):
        return False
    launched = prism._number(settings.get("lastLaunchTime", ""))
    played = prism._number(settings.get("totalTimePlayed", ""))
    if launched <= before["lastPlayed"] or played <= before["playTime"] or prism._busy(allow_launcher=True):
        return False
    if prism.crash_at(path, launched):
        return False

    def guard():
        prism._idle(allow_launcher=True)
        with prism._directory(path) as folder:
            current = prism._config(prism._read(folder, "instance.cfg")[0])
        if settings.get("lastLaunchTime") != current.get("lastLaunchTime") or prism.crash_at(path, launched):
            raise ValueError("The Prism session changed during copying.")

    saves, worlds = live_worlds(instance)
    for world, token in worlds.items():
        if baseline.get(world) != token:
            try:
                snapshot(instance, saves/world, "after", guard)
            except (OSError, ValueError):
                LOG.warning("Could not save a Prism world after play.")
    return True


def after_play(instance, before, baseline, process):
    def finish():
        deadline = time.monotonic() + 24*60*60
        try:
            while time.monotonic() < deadline:
                state = process.poll()
                if state is not None and state != 0:
                    return
                with prism.LOCK:
                    if finish_play(instance, before, baseline):
                        return
                if state is not None:
                    deadline = min(deadline, time.monotonic() + 60)
                time.sleep(2)
        except (OSError, ValueError):
            LOG.warning("Could not save a Prism world after play.")
        finally:
            process.wait()
    threading.Thread(target=finish, daemon=True).start()
