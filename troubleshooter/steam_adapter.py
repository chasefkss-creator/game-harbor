"""Local Steam detection. Never parse a launch string as instructions."""
from __future__ import annotations

import hashlib
from itertools import islice
import os
from pathlib import Path
import re
import stat


def read_file(path: Path, limit: int = 1024 * 1024) -> str:
    """Avoid blocking on special files and discard truncated configuration."""
    try:
        with os.fdopen(os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
            if not stat.S_ISREG(os.fstat(f.fileno()).st_mode):
                return ""
            data = f.read(limit + 1)
        return data.decode("utf-8", errors="replace") if len(data) <= limit else ""
    except OSError:
        return ""


def libraries(home: Path):
    seen = set()
    for base in (".local/share/Steam", ".steam/steam", ".var/app/com.valvesoftware.Steam/.local/share/Steam",
                 "snap/steam/common/.local/share/Steam"):
        try:
            root = (home / base).resolve(strict=True)
        except (OSError, RuntimeError):
            continue
        primary = root / "steamapps"
        config = read_file(primary / "libraryfolders.vdf")
        paths = re.findall(r'(?im)^\s*"path"\s+"([^"\n\r]{1,1024})"', config)
        for library in [root, *map(Path, paths[:32])]:
            if not library.is_absolute() or ".." in library.parts:
                continue
            apps = library / "steamapps"
            if apps not in seen:
                seen.add(apps)
                yield root, apps


def installed(home: Path):
    for root, apps in libraries(home):
        try:
            for file in islice(apps.glob("appmanifest_*.acf"), 4096):
                match = re.fullmatch(r"appmanifest_([1-9][0-9]{0,18})\.acf", file.name)
                if not match:
                    continue
                data = read_file(file, 256 * 1024)
                fields = {k.lower(): v for k, v in re.findall(
                    r'(?im)^\s*"(appid|name|buildid|installdir)"\s+"([^"\n\r]{1,180})"', data)}
                ident = match[1]
                folder = fields.get("installdir", "")
                title = fields.get("name", "")
                if (fields.get("appid") != ident or not title.isprintable()
                        or re.match(r"^(?:Steam Linux Runtime|Steamworks Common Redistributables|Proton(?: |$))", title)
                        or not re.fullmatch(r"[^/\\\r\n]+", folder) or folder in (".", "..")):
                    continue
                install = apps / "common" / folder
                if not install.is_dir():
                    continue
                yield ident, title, fields.get("buildid", ""), install, root, apps
        except OSError:
            continue


def discover(home: Path):
    return {"steam:" + app: name[:100] for app, name, *_ in installed(home)}


_VDF_TOKEN = re.compile(r'\s+|//[^\r\n]*|[{}]|"(?:[^"\\]|\\.){0,65536}"')


def app_options(data: str, app: str) -> str | None:
    """Read only direct LaunchOptions in an app block, never a sibling or cloud setting."""
    if len(data) > 2 * 1024 * 1024:
        return None
    keys = []
    key = target = options = None
    found = False
    pos = int(data.startswith("\ufeff"))
    for _ in range(250_000):
        if pos == len(data):
            return (options or "") if found and not keys and key is None else None
        token = _VDF_TOKEN.match(data, pos)
        if not token:
            return None
        value = token[0]
        pos = token.end()
        if value[0].isspace() or value.startswith("//"):
            continue
        if value == "{":
            if key is None or len(keys) >= 64:
                return None
            if key == app and (not keys or keys[-1] == "apps"):
                if found:
                    return None
                found, target = True, len(keys) + 1
            keys.append(key)
            key = None
        elif value == "}":
            if not keys or key is not None:
                return None
            if len(keys) == target:
                target = None
            keys.pop()
        elif key is None:
            key = value[1:-1].lower()
        else:
            if len(keys) == target and key == "launchoptions":
                if options is not None or len(value) > 4098:
                    return None
                options = value[1:-1]
            key = None
    return None


def launch_options(root: Path, app: str) -> list[str]:
    # Do not guess which account launched the title if choices conflict.
    choices = []
    for path in islice((root / "userdata").glob("*/config/localconfig.vdf"), 16):
        data = read_file(path, 2 * 1024 * 1024)
        setting = app_options(data, app)
        if setting is None:
            continue
        flags = set(setting.lower().split())
        safe = {"-vulkan": "Vulkan", "-force-vulkan": "Vulkan", "-dx11": "DirectX 11",
                "-dx12": "DirectX 12", "-windowed": "Windowed", "-safe": "Safe mode",
                "proton_use_wined3d=1": "WineD3D", "proton_log=1": "Proton logging",
                "gamemoderun": "GameMode", "mangohud": "MangoHud"}
        choices.append(sorted({safe[flag] for flag in flags if flag in safe}) or ["No recognized flags"])
    return choices[0] if choices and all(c == choices[0] for c in choices) else []


def plugins(install: Path) -> str:
    # A change hint for Valheim. Never compare by path or disclose plugin names.
    folder = install / "BepInEx" / "plugins"
    try:
        if folder.is_symlink() or folder.parent.is_symlink() or install.is_symlink() or not folder.is_dir():
            return ""
        digests, budget = [], 64 * 1024 * 1024
        pending, scanned = [folder], 0
        while pending:
            entry = pending.pop()
            if entry.is_symlink():
                return ""
            if entry.is_dir():
                for child in entry.iterdir():
                    scanned += 1
                    if scanned > 1024:
                        return ""
                    pending.append(child)
                continue
            if entry.suffix.lower() != ".dll":
                continue
            if len(digests) >= 128:
                return ""
            with os.fdopen(os.open(entry, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
                meta = os.fstat(f.fileno())
                if not stat.S_ISREG(meta.st_mode) or meta.st_size > min(budget, 16 * 1024 * 1024):
                    return ""
                data = f.read(meta.st_size + 1)
                if len(data) != meta.st_size:
                    return ""
                budget -= len(data)
                digests.append(hashlib.sha256(data).digest())
        mark = hashlib.sha256(b"".join(sorted(digests))).hexdigest()[:12]
        return f"BepInEx {len(digests)} plugin{'s' if len(digests)!=1 else ''} {mark}"
    except OSError:
        return ""


def inspect_game(home: Path, game_id: str):
    for app, _, build, install, root, apps in installed(home):
        if "steam:" + app != game_id:
            continue
        version = read_file(apps / "compatdata" / app / "version", 2048)
        # A prefix may survive a switch to native. Don't infer active Proton.
        prefix = version.splitlines()[0].strip() if version else ""
        if not re.fullmatch(r"[0-9][\w.-]{0,32}", prefix):
            prefix = ""
        logs = [home / f"steam-{app}.log", home / f"steam-{app}.log.gz"]
        if app == "892970":
            logs.extend((home / ".config/unity3d/IronGate/Valheim/Player.log",
                         home / ".config/unity3d/IronGate/Valheim/Player-prev.log"))
        return dict(runner="", build=build if build.isdigit() else "",
                    profile=plugins(install) if app == "892970" else "",
                    prefix=prefix, options=launch_options(root, app), logs=logs)
    raise ValueError("Game unavailable")
