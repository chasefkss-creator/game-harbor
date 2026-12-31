"""Owner-only Prism client settings. Never run JARs or touch a server install."""
from contextlib import contextmanager
import base64
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import stat
import threading
import time
import tomllib
import uuid

import story_photos

_data_home = Path(os.environ.get("XDG_DATA_HOME", ""))
INSTANCES = (_data_home.resolve() if _data_home.is_absolute() else Path.home().resolve() / ".local/share") / "PrismLauncher/instances"
FLATPAK = Path.home().resolve() / ".var/app/org.prismlauncher.PrismLauncher/data/PrismLauncher"
BACKUPS = Path.home().resolve() / ".local/state/game-harbor/prism-backups"
PROC = Path("/proc")
LOCK = threading.Lock()
MEMORY = ("OverrideMemory", "MinMemAlloc", "MaxMemAlloc")
PACK_KEYS = ("ManagedPack", "ManagedPackID", "ManagedPackName", "ManagedPackType",
             "ManagedPackVersionID", "ManagedPackVersionName", "iconKey")
LOADERS = {"net.fabricmc.fabric-loader": "fabric", "net.minecraftforge": "forge",
           "net.minecraftforge.forge": "forge", "net.neoforged": "neoforge",
           "net.neoforged.neoforge": "neoforge", "org.quiltmc.quilt-loader": "quilt"}
SECTIONS = {"resources": "resourcepacks", "shaders": "shaderpacks",
            "worlds": "saves", "screenshots": "screenshots"}
REPORT = re.compile(r"crash-\d{4}-\d\d-\d\d_\d\d\.\d\d\.\d\d-(?:client|server)\.txt")
COPY_LIMIT = 1536 * 1024 * 1024
SETTINGS_ITEMS, SETTINGS_BYTES, SETTINGS_FILE = 8192, 256 << 20, 32 << 20
DIR_FLAGS = os.O_DIRECTORY | os.O_RDONLY | os.O_NOFOLLOW
READ_FLAGS = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK
CREATE_FLAGS = os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW


def _busy(*, allow_launcher=False):
    """Prism can write cached settings on exit. Ignore unrelated Java servers."""
    try:
        for proc in PROC.iterdir():
            if not proc.name.isdecimal():
                continue
            try:
                if proc.stat().st_uid != os.getuid():
                    continue
                name = (proc / "comm").read_text().strip().lower()
                if name.startswith("prismlauncher") and not allow_launcher:
                    return "Close Prism Launcher before making changes."
                if name in ("java", "javaw", "minecraft"):
                    root = str(INSTANCES) + "/"
                    if (os.readlink(proc / "cwd").startswith(root) or
                            os.fsencode(root) in (proc / "cmdline").read_bytes()):
                        return "Close Minecraft before making changes."
            except (FileNotFoundError, ProcessLookupError):
                continue
    except (OSError, UnicodeError):
        return "Could not check running games. Changes are locked."
    return ""


def _idle(*, allow_launcher=False):
    reason = _busy(allow_launcher=True) if allow_launcher else _busy()
    if reason:
        raise ValueError(reason)


@contextmanager
def _directory(path, create=False):
    """Pin the directory and refuse symlinks at every level, including mods."""
    if not path.is_absolute() or ".." in path.parts:
        raise ValueError("Invalid directory.")
    fd = os.open("/", DIR_FLAGS)
    try:
        for part in path.parts[1:]:
            if create:
                try:
                    os.mkdir(part, 0o700, dir_fd=fd)
                except FileExistsError:
                    pass
            child = os.open(part, DIR_FLAGS, dir_fd=fd)
            os.close(fd)
            fd = child
        if os.fstat(fd).st_uid != os.getuid():
            raise ValueError("Folder belongs to another account.")
        yield fd
    finally:
        os.close(fd)


def _regular(info):
    return stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and info.st_uid == os.getuid()


def _token(name, info):
    stamp = (name, info.st_dev, info.st_ino, info.st_size, info.st_mtime_ns, info.st_ctime_ns)
    return hashlib.sha256(repr(stamp).encode()).hexdigest()[:32]


def _read(directory, name, limit=1048576):
    with os.fdopen(os.open(name, READ_FLAGS, dir_fd=directory), "rb") as stream:
        info = os.fstat(stream.fileno())
        if not _regular(info) or info.st_size > limit:
            raise ValueError("Unsupported Prism file.")
        data = stream.read(limit + 1)
        if len(data) > limit:
            raise ValueError("Prism file is too large.")
        return data, info


def _config(data, changes=None):
    # Preserve unrelated Qt settings, escaped values, ordering and line endings.
    lines = data.decode("utf-8").splitlines(keepends=True)
    if not lines or lines[0].strip() != "[General]":
        raise ValueError("Unrecognized instance settings.")
    newline = "\r\n" if lines[0].endswith("\r\n") else "\n"
    values = {}
    end = len(lines)
    for i, line in enumerate(lines[1:], 1):
        if line.strip().startswith("["):
            end = i
            break
        key, sep, value = line.strip().partition("=")
        if sep and key in (*MEMORY, *PACK_KEYS, "name", "InstanceType", "lastLaunchTime", "totalTimePlayed"):
            if key in values:
                raise ValueError("Duplicate Prism setting.")
            values[key] = value
            if changes and key in changes:
                lines[i] = f"{key}={changes[key]}{newline}"
    if changes is None:
        return values
    if not lines[end - 1].endswith("\n"):
        lines[end - 1] += newline
    lines[end:end] = [f"{key}={value}{newline}" for key, value in changes.items() if key not in values]
    return "".join(lines).encode()


def _metadata(path):
    result = {}
    try:
        with _directory(path / ".index") as directory:
            names = os.listdir(directory)
            if len(names) > 2048:
                return result
            for name in names:
                if not name.endswith(".pw.toml"):
                    continue
                try:
                    data, _ = _read(directory, name, 65536)
                    entry = tomllib.loads(data.decode())
                    values = [entry.get(k, "") for k in ("filename", "name", "x-prismlauncher-version-number")]
                    if all(isinstance(v, str) for v in values):
                        result[values[0]] = values[1][:150], values[2][:80]
                except (OSError, ValueError, RecursionError):
                    continue
    except (OSError, ValueError):
        pass
    return result


def _mods(directory, names=None):
    for name in os.listdir(directory) if names is None else names:
        if not name.endswith((".jar", ".jar.disabled")) or not name.isprintable():
            continue
        try:
            info = os.stat(name, dir_fd=directory, follow_symlinks=False)
        except FileNotFoundError:
            continue
        if _regular(info):
            yield name, _token(name, info)


def _version(directory):
    try:
        raw, info = _read(directory, "mmc-pack.json", 2 << 20)
        components = json.loads(raw)["components"]
        parts = []
        minecraft = loader = loader_version = ""
        for c in components:
            if c.get("disabled"):
                continue
            if c["uid"] == "net.minecraft":
                minecraft = c["version"]
                parts.insert(0, "Minecraft " + minecraft)
            if c["uid"] in LOADERS:
                if loader and LOADERS[c["uid"]] == "fabric":
                    continue
                loader = LOADERS[c["uid"]]
                loader_version = str(c["version"])
                parts.append(str(c.get("cachedName", loader.title())) + " " + loader_version)
        return dict(version=" · ".join(parts), minecraft=minecraft, loader=loader,
                    loader_version=loader_version, manifest=_token("mmc-pack.json", info))
    except (OSError, ValueError, TypeError, KeyError, AttributeError, RecursionError):
        return dict(version="", minecraft="", loader="", loader_version="")


def game_folder(instance):
    """Find the instance game directory."""
    hidden, plain = instance / ".minecraft", instance / "minecraft"
    return hidden if os.path.lexists(hidden) else plain


def world_game_folder(instance):
    if os.path.lexists(instance / "minecraft") and os.path.lexists(instance / ".minecraft"):
        raise ValueError("This profile has two game folders. Keep one before using its backups.")
    return game_folder(instance)


def _number(value):
    return int(value) if re.fullmatch("[0-9]{1,14}", value) else 0


def crash_at(instance, last_launch, now=None):
    """Crash reports are identified by name and timestamp. Never open them."""
    launched = last_launch if last_launch >= 10**11 else last_launch * 1000
    now = int(time.time() * 1000) if now is None else now
    if not 0 < launched <= now:
        return 0
    latest = 0
    try:
        game = world_game_folder(instance)
        with _directory(game / "crash-reports") as folder, os.scandir(folder) as entries:
            for entry in entries:
                if REPORT.fullmatch(entry.name):
                    info = entry.stat(follow_symlinks=False)
                    stamp = info.st_mtime_ns // 10**6
                    if _regular(info) and launched <= stamp <= now:
                        latest = max(latest, stamp)
    except (OSError, ValueError):
        pass
    return latest


def _instance(name):
    path = INSTANCES / name
    with _directory(path) as directory:
        raw, info = _read(directory, "instance.cfg")
        cfg = _config(raw)
        version = _version(directory)
    mods, linked = [], 0
    try:
        with _directory(game_folder(path) / "mods") as directory:
            metadata = _metadata(game_folder(path) / "mods")
            names = [n for n in os.listdir(directory) if n.lower().endswith((".jar", ".jar.disabled"))]
            for filename, token in _mods(directory, names):
                jar = filename.removesuffix(".disabled")
                title, release = metadata.get(jar, ("", ""))
                mods.append(dict(id=token, file=jar, name=title or jar[:-4],
                                 version=release, enabled=filename == jar))
            linked = len(names) - len(mods)
    except FileNotFoundError:
        pass
    revision = _token("instance.cfg", info)
    snapshot = [name, revision, version.pop("manifest", ""), sorted(m["id"] for m in mods)]
    inventory = hashlib.sha256(json.dumps(snapshot).encode()).hexdigest()
    playable = version["minecraft"] and not linked and cfg.get("InstanceType", "OneSix") == "OneSix"
    last_played = _number(cfg.get("lastLaunchTime", ""))
    return dict(id=name, name=cfg.get("name") or name, **version,
                lastPlayed=last_played, crashAt=crash_at(path, last_played), playTime=_number(cfg.get("totalTimePlayed", "")),
                hasIcon=bool(cfg.get("iconKey")), hasNotes=_has_notes(raw), linked=linked,
                inventoryRevision=inventory, playRevision=inventory if playable else "",
                revision=revision, override=cfg.get("OverrideMemory") == "true",
                minimum=cfg.get("MinMemAlloc", ""), maximum=cfg.get("MaxMemAlloc", ""),
                mods=sorted(mods, key=lambda m: m["name"].casefold()))


def _has_notes(raw):
    return bool(re.search(rb"(?mi)^notes=[^\r\n]+", raw))


def _library_dirs(base):
    """Read Prism's ordered roots without creating missing folders."""
    try:
        with _directory(base) as folder:
            raw, _ = _read(folder, "prismlauncher.cfg")
    except FileNotFoundError:
        return [base / "instances"]
    settings = {}
    for line in raw.decode().splitlines():
        key, _, value = line.partition("=")
        if key.strip() in ("InstanceDir", "AdditionalInstanceDirs"):
            settings[key.strip()] = value.strip().strip('"')
    roots = [settings.get("InstanceDir") or "instances"]
    extra = settings.get("AdditionalInstanceDirs")
    if extra:
        try:
            # QSettings escapes the JSON quotes, even for a single root.
            if r'\"' in extra and not extra.lstrip(' [').startswith('"'):
                extra = json.loads('"' + extra + '"')
            values = json.loads(extra)
            if isinstance(values, list):
                roots.extend(v for v in values[:64] if isinstance(v, str) and v)
        except (ValueError, RecursionError):
            pass
    def normalize(value):
        path = Path(os.path.normpath(base / value))
        home = Path.home()
        return home.resolve() / path.relative_to(home) if path.is_relative_to(home) else path
    return list(dict.fromkeys(normalize(value) for value in roots))


def _groups(base, primary):
    for path in (base, primary):
        try:
            with _directory(path) as folder:
                raw, _ = _read(folder, "instgroups.json")
            data = json.loads(raw)
            if str(data.get("formatVersion", 1)) != "1":
                break
            return {name: group[:120] for group, row in data["groups"].items()
                    if group.isprintable() and isinstance(row.get("instances"), list)
                    for name in row["instances"] if isinstance(name, str)}
        except FileNotFoundError:
            continue
        except (KeyError, AttributeError, TypeError, ValueError, OSError, RecursionError):
            break
    return {}


def require_primary():
    try:
        if _library_dirs(INSTANCES.parent)[0] == INSTANCES:
            return
    except (ValueError, OSError):
        pass
    raise ValueError("Prism’s primary folder changed. Refresh the library and use Open in Prism.")


def primary_editor_id(name):
    require_primary()
    if (isinstance(name, str) and name.isprintable() and not name.startswith((".", "-", "_"))
            and not any(c in name for c in "/\\:")):
        try:
            with _directory(INSTANCES / name) as folder:
                _config(_read(folder, "instance.cfg")[0])
            return name
        except (OSError, ValueError):
            pass
    raise ValueError("Refresh and select an available Prism profile.")


def _libraries(*, resolving=False):
    # Extra folders never enter the editable list. Their IDs are meaningful only
    # within the owning installation and may be shadowed by an earlier folder.
    for base, flatpak in ((INSTANCES.parent, False), (FLATPAK, True)):
        try:
            with _directory(base):
                pass
            roots = _library_dirs(base)
        except (OSError, ValueError):
            continue
        groups = _groups(base, roots[0])
        seen = set()
        uncertain = False
        for index, path in enumerate(roots):
            editable = not flatpak and not index and path == INSTANCES
            kind = "Primary" if path == base / "instances" else "Custom primary"
            label = ("Flatpak" if flatpak else "Native") + " · " + (f"Additional {index}" if index else kind)
            rows = []
            library = dict(label=label, profiles=rows, available=False, skipped=0)
            try:
                with _directory(path) as folder:
                    names = sorted(os.listdir(folder), key=str.casefold)
                library["available"] = True
            except FileNotFoundError:
                names = []
            except (OSError, ValueError):
                uncertain, names = True, []
            for name in names:
                if name.startswith((".", "-", "_")) or not name.isprintable() or any(c in name for c in "\\:"):
                    continue
                try:
                    if stat.S_ISREG((path / name).lstat().st_mode):
                        continue
                    with _directory(path / name) as child:
                        os.stat("instance.cfg", dir_fd=child, follow_symlinks=False)
                except FileNotFoundError:
                    continue
                except (OSError, ValueError):
                    pass  # A linked or unreadable profile may still claim this ID.
                shadowed = name in seen
                seen.add(name)
                if editable and resolving:
                    continue
                try:
                    if editable:
                        row = _instance(name)
                    else:
                        with _directory(path / name) as folder:
                            raw, info = _read(folder, "instance.cfg")
                            cfg = _config(raw)
                            version = _version(folder)
                        token = _token(str(path / name), info)
                        ref = hashlib.sha256((str(base) + token).encode()).hexdigest()
                        row = dict(id=name, name=cfg.get("name") or name, minecraft=version["minecraft"],
                                   loader=version["loader"], hasNotes=_has_notes(raw), shadowed=shadowed,
                                   ref="" if shadowed or uncertain else ref)
                    row.update(group="" if shadowed else groups.get(name, ""), library=label)
                    rows.append(row)
                except (OSError, ValueError):
                    library["skipped"] += 1
            yield library, editable, flatpak


def resolve_library(ref):
    if isinstance(ref, str) and re.fullmatch("[0-9a-f]{64}", ref):
        for library, editable, flatpak in _libraries(resolving=True):
            if not editable:
                for row in library["profiles"]:
                    if row["ref"] == ref:
                        return row["id"], flatpak
    raise ValueError("This library changed or the profile is shadowed. Refresh and select it again.")


def listing():
    instances, libraries, skipped = [], [], 0
    locked = "Prism’s default instances folder isn’t available."
    for library, editable, _ in _libraries():
        skipped += library["skipped"]
        if editable and library["available"]:
            instances = library["profiles"]
            locked = _busy()
        else:
            libraries.append(library)
    return dict(instances=instances, skipped=skipped, locked=locked, libraries=libraries)


def _png(folder, name, token=None):
    # Keep only still-image data. Drop text, embedded profiles and other metadata.
    raw, info = _read(folder, name, (12 << 20) if token else (256 << 10))
    if token and _token(name, info) != token:
        raise ValueError
    parts = story_photos._parts(raw)
    kind, header = next(parts)
    if kind != b"IHDR" or len(header) != 13:
        raise ValueError
    width, height = int.from_bytes(header[:4]), int.from_bytes(header[4:8])
    limit = 8192 if token else 512
    if not (0 < width <= limit and 0 < height <= limit and width * height <= 16 << 20):
        raise ValueError
    image = [story_photos.SIGNATURE, story_photos._chunk(kind, bytes(header))]
    pixels = False
    for kind, data in parts:
        if kind == b"IDAT" and data:
            pixels = True
        if kind in (b"PLTE", b"tRNS", b"IDAT", b"IEND"):
            image.append(story_photos._chunk(kind, bytes(data)))
    if not pixels:
        raise ValueError
    return dict(png=base64.b64encode(b"".join(image)).decode())


def _files(folder, section):
    rows, skipped = [], 0
    pack = section in ("resources", "shaders")
    with os.scandir(folder) as entries:
        for i, entry in enumerate(entries):
            if i >= 2048:
                raise ValueError("Too many files in this folder. Keep up to 2,048.")
            name = entry.name
            if name.startswith(".") or not name.isprintable():
                continue
            if pack and not name.lower().endswith((".zip", ".zip.disabled")):
                continue
            if section == "screenshots" and not name.lower().endswith(".png"):
                continue
            try:
                info = entry.stat(follow_symlinks=False)
                if section == "worlds" and stat.S_ISDIR(info.st_mode):
                    child = os.open(name, DIR_FLAGS, dir_fd=folder)
                    try:
                        if os.fstat(child).st_uid != os.getuid():
                            raise ValueError
                        info = os.stat("level.dat", dir_fd=child, follow_symlinks=False)
                    finally:
                        os.close(child)
                elif section == "worlds" and not stat.S_ISLNK(info.st_mode):
                    continue
                if not _regular(info) or (pack and info.st_size > 256 << 20):
                    raise ValueError
            except FileNotFoundError:
                continue
            except (ValueError, OSError):
                skipped += 1
                continue
            rows.append(dict(id=_token(name, info), name=name, size=info.st_size,
                             modified=int(info.st_mtime), enabled=not (pack and name.lower().endswith(".disabled"))))
    return dict(files=rows, skipped=skipped)


def browse(instance, action, body):
    path = INSTANCES / instance
    try:
        with _directory(path) as folder:
            cfg = _config(_read(folder, "instance.cfg")[0])
    except (ValueError, OSError):
        raise ValueError("Choose an available Prism instance.") from None
    try:
        if action == "icon":
            key = cfg.get("iconKey", "")
            if not re.fullmatch("[a-zA-Z0-9][a-zA-Z0-9 _+-]{0,99}", key):
                return dict(png="")
            with _directory(INSTANCES.parent / "icons") as icons:
                return _png(icons, key + ".png")
        section = "screenshots" if action == "picture" else body["section"]
        if not isinstance(section, str) or section not in SECTIONS:
            raise ValueError
        with _directory(game_folder(path) / SECTIONS[section]) as folder:
            result = _files(folder, section)
            if action == "files":
                return result
            for row in result["files"]:
                if row["id"] == body["file"]:
                    return _png(folder, row["name"], row["id"])
    except FileNotFoundError:
        if action == "files":
            return dict(files=[], skipped=0)
    except (ValueError, OSError):
        pass
    if action == "icon":
        return dict(png="")
    if action == "picture":
        raise ValueError("Couldn’t preview this PNG. Refresh and choose a screenshot up to 12 MiB.")
    raise ValueError("Can’t read this folder. Check for links, permissions or more than 2,048 files.")


def _backup(instance, filename, original, token):
    # Save only the affected file, outside the launcher and server trees.
    stamp = time.strftime("%Y%m%d-%H%M%S") + "-" + secrets.token_hex(5)
    with _directory(BACKUPS / instance / stamp, create=True) as directory:
        with os.fdopen(os.open(filename, CREATE_FLAGS, 0o600, dir_fd=directory), "wb") as target:
            while chunk := original.read(1024 * 1024):
                target.write(chunk)
            target.flush()
            os.fsync(target.fileno())
        os.fsync(directory)
    if _token(filename, os.fstat(original.fileno())) != token:
        raise ValueError("File changed while saving the backup. Refresh and retry.")
    return stamp


def _commit(directory, instance, filename, token, destination=None, content=None):
    # Recheck both launcher activity and the exact file after copying.
    with os.fdopen(os.open(filename, READ_FLAGS, dir_fd=directory), "rb") as original:
        info = os.fstat(original.fileno())
        if not _regular(info) or _token(filename, info) != token:
            raise ValueError("File changed. Refresh before editing.")
        fcntl.flock(original, fcntl.LOCK_EX | fcntl.LOCK_NB)
        saved = _backup(instance, filename, original, token)
        _idle()
        current = os.stat(filename, dir_fd=directory, follow_symlinks=False)
        if _token(filename, current) != token:
            raise ValueError("File changed. Refresh before editing.")
        if destination:
            # Link first to ensure an existing file or symlink is never overwritten.
            os.link(filename, destination, src_dir_fd=directory, dst_dir_fd=directory, follow_symlinks=False)
            try:
                os.unlink(filename, dir_fd=directory)
            except OSError:
                os.unlink(destination, dir_fd=directory)
                raise
        else:
            temp = ".harbor-" + secrets.token_hex(12)
            with os.fdopen(os.open(temp, CREATE_FLAGS, 0o600, dir_fd=directory), "wb") as output:
                try:
                    output.write(content)
                    output.flush()
                    os.fchmod(output.fileno(), info.st_mode & 0o777)
                    os.fsync(output.fileno())
                    os.replace(temp, filename, src_dir_fd=directory, dst_dir_fd=directory)
                finally:
                    try:
                        os.unlink(temp, dir_fd=directory)
                    except FileNotFoundError:
                        pass
        os.fsync(directory)
        return saved


def _new_file(directory, name, data):
    with os.fdopen(os.open(name, CREATE_FLAGS, 0o600, dir_fd=directory), "wb") as out:
        out.write(data)
        out.flush()
        os.fsync(out.fileno())


def _copy_mods(source, destination):
    """Copy enabled local jars and their Prism index entries, without following links."""
    enabled = {}
    with _directory(destination, create=True) as dest:
        if not source.exists():
            return
        with _directory(source) as src:
            total = 0
            for name, token in _mods(src):
                if not name.endswith(".jar"):
                    continue
                info = os.stat(name, dir_fd=src, follow_symlinks=False)
                total += info.st_size
                if len(enabled) >= 512 or total > COPY_LIMIT:
                    raise ValueError("The enabled mods exceed 512 files or 1.5 GiB.")
                enabled[name] = token
            if shutil.disk_usage(dest).free < total + 1024**3:
                raise ValueError("Free more space on the host PC before copying.")
            if len(os.listdir(src)) > 2048:
                raise ValueError("Too many files in the mods folder.")
            for name, token in enabled.items():
                with os.fdopen(os.open(name, READ_FLAGS, dir_fd=src), "rb") as jar:
                    info = os.fstat(jar.fileno())
                    if _token(name, info) != token or not _regular(info):
                        raise ValueError("A mod changed during the copy.")
                    with os.fdopen(os.open(name, CREATE_FLAGS, 0o600, dir_fd=dest), "wb") as out:
                        remaining = info.st_size
                        while remaining:
                            chunk = jar.read(min(remaining, 1024 * 1024))
                            if not chunk:
                                raise ValueError("A mod changed during the copy.")
                            out.write(chunk)
                            remaining -= len(chunk)
                        out.flush()
                        os.fsync(out.fileno())
                    if _token(name, os.fstat(jar.fileno())) != token:
                        raise ValueError("A mod changed during the copy.")
            if enabled != {name: token for name, token in _mods(src) if name.endswith(".jar")}:
                raise ValueError("Mod selection changed. Refresh and try again.")
    if (source / ".index").exists():
        with _directory(source / ".index") as src, _directory(destination / ".index", create=True) as dest:
            entries = os.listdir(src)
            if len(entries) > 1024:
                raise ValueError("Too many mod metadata files.")
            for name in entries:
                if not name.endswith(".pw.toml") or not name.isprintable():
                    continue
                try:
                    raw, _ = _read(src, name, 65536)
                    filename = tomllib.loads(raw.decode()).get("filename")
                except (OSError, ValueError):
                    continue
                if isinstance(filename, str) and filename in enabled:
                    _new_file(dest, name, raw)


def _review_packs(instance):
    """Only offer visible library ZIPs. Keep names and file tokens on the host."""
    game = game_folder(INSTANCES / instance)
    packs, summary = {}, {}
    for section in ("resources", "shaders"):
        try:
            with _directory(game / SECTIONS[section]) as folder:
                listing = _files(folder, section)
        except FileNotFoundError:
            continue
        except (OSError, ValueError):
            summary[section] = dict(unavailable=True)
            continue
        files = [row for row in listing["files"] if row["enabled"] and row["size"]]
        size = sum(row["size"] for row in files)
        if len(files) > 512 or size > 1 << 30:
            summary[section] = dict(unavailable=True)
            continue
        skipped = listing["skipped"] + len(listing["files"]) - len(files)
        summary[section] = dict(count=len(files), size=size, skipped=skipped)
        if files:
            packs[section] = files
    return packs, summary


def _copy_packs(source, destination, packs):
    """Stream just the reviewed files to the unpublished copy, without extracting."""
    total = sum(row["size"] for files in packs.values() for row in files)
    if total and shutil.disk_usage(destination).free < total + (1 << 30):
        raise ValueError("Free more space or leave the packs in the original.")
    changed = "A pack changed. Review the update again."
    for section, files in packs.items():
        directory = SECTIONS[section]
        with _directory(source / directory) as src, _directory(destination / directory, create=True) as dest:
            for row in files:
                name = row["name"]
                with os.fdopen(os.open(name, READ_FLAGS, dir_fd=src), "rb") as stream:
                    info = os.fstat(stream.fileno())
                    if not _regular(info) or _token(name, info) != row["id"]:
                        raise ValueError(changed)
                    with os.fdopen(os.open(name, CREATE_FLAGS, 0o600, dir_fd=dest), "wb") as out:
                        remaining = row["size"]
                        while remaining:
                            data = stream.read(min(remaining, 1 << 20))
                            if not data:
                                raise ValueError(changed)
                            out.write(data)
                            remaining -= len(data)
                        out.flush()
                        os.fsync(out.fileno())
                    if _token(name, os.fstat(stream.fileno())) != row["id"]:
                        raise ValueError(changed)


def _copy_settings(source, destination):
    """Carry options.txt and config/ into an unpublished copy of a game folder.

    Links, special files and anything over the limits stay behind. Returns how many.
    """
    skipped = items = total = 0

    def copy(folder, target, name):
        nonlocal total
        with os.fdopen(os.open(name, READ_FLAGS, dir_fd=folder), "rb") as stream:
            info = os.fstat(stream.fileno())
            if not _regular(info) or info.st_size > SETTINGS_FILE or total + info.st_size > SETTINGS_BYTES:
                return False
            data = stream.read(info.st_size + 1)
            if len(data) != info.st_size:
                raise ValueError("Settings changed during the copy. Close Minecraft and try again.")
        _new_file(target, name, data)
        total += len(data)
        return True

    def walk(relative, depth):
        nonlocal skipped, items
        with _directory(source / relative) as folder, _directory(destination / relative, create=True) as target, \
                os.scandir(folder) as entries:
            for entry in entries:
                items += 1
                if items > SETTINGS_ITEMS:
                    skipped += 1
                    return  # Stop reading, however much is left.
                name, mode = entry.name, entry.stat(follow_symlinks=False).st_mode
                if stat.S_ISDIR(mode) and depth < 8:
                    walk(relative / name, depth + 1)
                elif not stat.S_ISREG(mode) or not copy(folder, target, name):
                    skipped += 1

    with _directory(source) as folder, _directory(destination, create=True) as target:
        for name, kind in (("options.txt", stat.S_ISREG), ("config", stat.S_ISDIR)):
            try:
                mode = os.stat(name, dir_fd=folder, follow_symlinks=False).st_mode
            except FileNotFoundError:
                continue
            if not kind(mode):
                skipped += 1
            elif kind is stat.S_ISDIR:
                walk(Path(name), 0)
            elif not copy(folder, target, name):
                skipped += 1
    return skipped


def _check_copy_name(name):
    require_primary()
    for path in _library_dirs(INSTANCES.parent)[1:]:
        try:
            with _directory(path) as folder:
                if any(existing.casefold() == name.casefold() for existing in os.listdir(folder)):
                    raise ValueError("That name is already in use in an additional Prism folder.")
        except FileNotFoundError:
            continue


def _review_memory(enabled, low, high):
    """Accept only the same numeric limits as the memory editor."""
    if enabled and all(re.fullmatch(r"[0-9]{1,5}", n) for n in (low, high)):
        low, high = int(low), int(high)
        if 256 <= low <= high <= 16384 and high >= 1024:
            return dict(minimum=low, maximum=high)


def _duplicate(instance, source, raw, name, *, extend=None, copy_memory=False):
    if (not isinstance(name, str) or name != name.strip() or
            not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9 _+-]{0,47}", name)):
        raise ValueError("Use 1–48 letters, numbers, spaces, plus signs, underscores or hyphens.")
    cfg = _config(raw)
    if cfg.get("InstanceType", "OneSix") != "OneSix" or not _version(source)["minecraft"]:
        raise ValueError("Choose an installed modern Minecraft instance.")
    # Never inherit launch commands, account references, notes, personal settings,
    # play history or the old UUID.
    values = dict(ConfigVersion="1.3", InstanceType="OneSix", name=name, uuid=uuid.uuid4().hex)
    if copy_memory:
        limits = _review_memory(cfg.get("OverrideMemory") == "true", cfg.get("MinMemAlloc", ""), cfg.get("MaxMemAlloc", ""))
        if not limits:
            raise ValueError("Check the memory limits in Prism and review the update again.")
        values.update(OverrideMemory="true", MinMemAlloc=limits["minimum"], MaxMemAlloc=limits["maximum"])
    for key in PACK_KEYS:
        if key in cfg and cfg[key].isprintable() and len(cfg[key]) <= 256:
            values[key] = cfg[key]
    config = "[General]\n" + "".join(f"{k}={v}\n" for k, v in values.items())
    manifest = _read(source, "mmc-pack.json")[0]
    original = INSTANCES / instance
    _check_copy_name(name)
    with _directory(INSTANCES) as root:
        if any(existing.casefold() == name.casefold() for existing in os.listdir(root)):
            raise ValueError("That instance name is already in use.")
        temp = ".harbor-copy-" + secrets.token_hex(12)
        os.mkdir(temp, 0o700, dir_fd=root)
        stage = INSTANCES / temp
        try:
            _copy_mods(game_folder(original) / "mods", stage / "minecraft/mods")
            if (original / "mrpack/modrinth.index.json").exists():
                with _directory(original / "mrpack") as src, _directory(stage / "mrpack", create=True) as dest:
                    index, _ = _read(src, "modrinth.index.json", 4 * 1024 * 1024)
                    _new_file(dest, "modrinth.index.json", index)
            with _directory(stage) as dest:
                _new_file(dest, "mmc-pack.json", manifest)
            if extend:
                extend(stage / "minecraft/mods")
            _idle()
            if (_read(source, "instance.cfg")[0] != raw or _read(source, "mmc-pack.json")[0] != manifest or
                    any(existing.casefold() == name.casefold() for existing in os.listdir(root))):
                raise ValueError("Instances changed. Refresh and try again.")
            _check_copy_name(name)
            # Written last: a copy interrupted before here is not an instance.
            with _directory(stage) as dest:
                _new_file(dest, "instance.cfg", config.encode())
            os.rename(temp, name, src_dir_fd=root, dst_dir_fd=root)
        except BaseException:
            shutil.rmtree(temp, dir_fd=root)
            raise
    return dict(created=True, instance=name)


def _edit(instance, body):
    path = INSTANCES / instance
    with _directory(path) as folder:
        fcntl.flock(folder, fcntl.LOCK_EX | fcntl.LOCK_NB)
        raw, info = _read(folder, "instance.cfg")
        if _token("instance.cfg", info) != body.get("revision"):
            raise ValueError("Instance changed. Refresh before editing.")
        if body.get("action") == "duplicate":
            return _duplicate(instance, folder, raw, body.get("name"))
        if body.get("action") == "memory" and type(body.get("override")) is bool:
            changes = {"OverrideMemory": "false"}
            if body["override"]:
                low, high = body.get("minimum"), body.get("maximum")
                if type(low) is not int or type(high) is not int or not 256 <= low <= high <= 16384 or high < 1024:
                    raise ValueError("Use 256–16384 MiB with a maximum of at least 1024 MiB and minimum ≤ maximum.")
                changes = dict(OverrideMemory="true", MinMemAlloc=low, MaxMemAlloc=high)
            content = _config(raw, changes)
            if raw == content:
                raise ValueError("Memory settings are unchanged.")
            return _commit(folder, instance, "instance.cfg", body["revision"], content=content)
        if body.get("action") == "mod" and type(body.get("enabled")) is bool:
            with _directory(game_folder(path) / "mods") as mods:
                for filename, token in _mods(mods):
                    if token != body.get("mod"):
                        continue
                    jar = filename.removesuffix(".disabled")
                    target = jar if body["enabled"] else jar + ".disabled"
                    if filename == target:
                        raise ValueError("Mod already has that setting.")
                    return _commit(mods, instance, filename, token, destination=target)
                raise ValueError("Mod changed or missing. Refresh before editing.")
        if body.get("action") == "pack" and type(body.get("enabled")) is bool:
            section = body["section"]
            if section not in ("resources", "shaders"):
                raise ValueError("Choose a resource pack or shader.")
            with _directory(game_folder(path) / SECTIONS[section]) as packs:
                for row in _files(packs, section)["files"]:
                    if row["id"] == body["file"] and row["enabled"] != body["enabled"]:
                        name = row["name"]
                        target = name[:-len(".disabled")] if body["enabled"] else name + ".disabled"
                        return _commit(packs, instance, name, row["id"], destination=target)
            raise ValueError("This pack changed. Refresh and try again.")
        raise ValueError("Unknown Prism change.")


def handle(body):
    if not isinstance(body, dict) or body.get("confirm") is not True:
        raise ValueError("Confirm the change first.")
    name = body.get("instance")
    if (not isinstance(name, str) or not name or not name.isprintable() or name.startswith(".")
            or "/" in name or "\\" in name):
        raise ValueError("Choose a Prism instance.")
    if not LOCK.acquire(blocking=False):
        raise ValueError("Wait for the current Prism operation to finish.")
    try:
        _idle()
        require_primary()
        try:
            saved = _edit(name, body)
        except FileExistsError:
            raise ValueError("Destination already exists. Nothing was replaced.") from None
        except OSError:
            raise ValueError("Check Prism file access, available space and running games. Refresh before retrying.") from None
        return saved if isinstance(saved, dict) else dict(backup=saved)
    finally:
        LOCK.release()
