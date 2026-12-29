"""Read-only Faugus Launcher adapter for the Harbor compatibility helper (#834).

Original code; no Faugus source is copied or imported. Field names and log layout
follow faugus-launcher revision 804e464711b7f7ebc36ed3d3ad63caeed4671069 (MIT).

Remaining uncertainty:
* Not yet executed against a live Faugus install; written from partial excerpts.
* Log folders are assumed to be logs/<gameid>. Upstream uses $LOG_DIR or "default";
  the shared "default" folder is never returned, as its owner cannot be proven.
* A relocated XDG_DATA_HOME is not followed; only the two standard roots are read.
* A missing, oversized or malformed games.json looks the same as "no games".
"""
from __future__ import annotations

import hashlib
import json
import os
import re
import stat
import unicodedata
from itertools import islice
from pathlib import Path

__all__ = ["discover", "inspect_game"]

_FLATPAK = (".var", "app", "io.github.Faugus.faugus-launcher", "data")
_ROOTS = {"native": (".local", "share"), "flatpak": _FLATPAK}
_MAX_JSON, _MAX_GAMES, _MAX_LOG_ENTRIES = 4 * 1024 * 1024, 2000, 256
_ID = re.compile(r"faugus:[A-Za-z0-9_-]{1,64}")
_FOLDER = re.compile(r"[A-Za-z0-9][A-Za-z0-9._-]{0,127}")
_LABEL = re.compile(r"[A-Za-z0-9][A-Za-z0-9 ._+()-]{0,63}")
_LOG = re.compile(r"(?:umu|proton|steam-[A-Za-z0-9_-]{1,64})\.log")
_DIR_FLAGS = os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC
_FILE_FLAGS = os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK | os.O_CLOEXEC
_OPTIONS = {
    "mangohud": "mangohud", "gamemode": "gamemode", "sdl_enabled": "sdl",
    "wayland": "wayland", "wow64": "wow64", "optiscaler": "optiscaler",
    "no_sleep": "no-sleep", "discord_rpc": "discord-rpc",
    "addapp_enabled": "additional-app", "lossless_enabled": "lossless-scaling",
}


def _open_dir(home: Path, parts: tuple[str, ...]) -> int:
    """Open a directory below the trusted home, refusing symlinks at every step."""
    fd = os.open(home, _DIR_FLAGS)
    for part in parts:
        try:
            child = os.open(part, _DIR_FLAGS | os.O_NOFOLLOW, dir_fd=fd)
        finally:
            os.close(fd)
        fd = child
    return fd


def _read(home: Path, parts: tuple[str, ...], limit: int) -> bytes:
    """Return a regular file's bytes, or b"" if absent, unsafe or over the limit."""
    try:
        parent = _open_dir(home, parts[:-1])
        try:
            fd = os.open(parts[-1], _FILE_FLAGS, dir_fd=parent)
        finally:
            os.close(parent)
        try:
            if not stat.S_ISREG(os.fstat(fd).st_mode):
                return b""
            with os.fdopen(fd, "rb", closefd=False) as handle:
                data = handle.read(limit + 1)
        finally:
            os.close(fd)
    except OSError:
        return b""
    return data if len(data) <= limit else b""


def _clean(value: object) -> str:
    """Drop control, bidi and surrogate characters, collapse spaces, cap length."""
    text = " ".join(value[:1024].split()) if isinstance(value, str) else ""
    return "".join(c for c in text if unicodedata.category(c)[0] != "C")[:120].strip()


def _games(home: Path) -> dict[str, tuple[str, dict]]:
    """Map opaque IDs to (source, entry), dropping ambiguous duplicate game IDs."""
    if not isinstance(home, Path) or not home.is_absolute() or ".." in home.parts:
        raise ValueError("home must be an absolute Path without '..'")
    found: dict[str, tuple[str, dict]] = {}
    duplicates: set[str] = set()
    for source, root in _ROOTS.items():
        try:
            data = json.loads(_read(home, (*root, "faugus-launcher", "games.json"), _MAX_JSON))
        except (ValueError, RecursionError):
            continue
        for entry in data if isinstance(data, list) and len(data) <= _MAX_GAMES else []:
            raw = entry.get("gameid") if isinstance(entry, dict) else None
            if not isinstance(raw, str) or not 0 < len(raw) <= 256:
                continue
            seed = f"{source}\0{raw}".encode("utf-8", "backslashreplace")
            key = "faugus:" + hashlib.sha256(seed).hexdigest()[:32]
            if key in found:
                duplicates.add(key)
            found[key] = (source, entry)
    return {key: item for key, item in found.items() if key not in duplicates}


def _enabled(value: object) -> bool:
    """Accept booleans and string flags such as "MANGOHUD=1"; never expose the value."""
    if isinstance(value, str):
        return value.rpartition("=")[2].strip().lower() not in {"", "0", "false", "no", "off", "none"}
    return value is True or (type(value) is int and value == 1)


def _build(home: Path, source: str, runner: str) -> str:
    """Read a pinned runner's version file; aliases, system and conflicting tools give ""."""
    if not runner or "latest" in runner.lower():
        return ""
    builds = set()
    for root in {_ROOTS[source], _ROOTS["native"]}:
        path = (*root, "Steam", "compatibilitytools.d", runner, "version")
        words = _read(home, path, 512).decode("utf-8", "replace").split()
        if 1 <= len(words) <= 2 and _LABEL.fullmatch(words[-1]):
            builds.add(words[-1])
    return builds.pop() if len(builds) == 1 else ""


def _logs(home: Path, source: str, folder: str) -> list[Path]:
    """List existing regular logs without reading them; reopen with O_NOFOLLOW."""
    if not _FOLDER.fullmatch(folder) or folder == "default":
        return []
    parts = (*_ROOTS[source], "faugus-launcher", "logs", folder)
    try:
        fd = _open_dir(home, parts)
        try:
            with os.scandir(fd) as entries:
                names = [e.name for e in islice(entries, _MAX_LOG_ENTRIES)
                         if _LOG.fullmatch(e.name) and e.is_file(follow_symlinks=False)]
        finally:
            os.close(fd)
    except OSError:
        return []
    return [home.joinpath(*parts, name) for name in sorted(names)]


def discover(home: Path) -> dict[str, str]:
    """Return {full ID: sanitized title}. IDs change if Faugus changes the gameid."""
    def title(entry):
        value = _clean(entry.get("title"))
        if not value or re.search(r"[/\\]|://|(?:token|secret|password|key)\s*[:=]", value, re.I):
            return "Faugus game"
        return value
    return {key: title(entry)
            for key, (_, entry) in _games(home).items()}


def inspect_game(home: Path, game_id: str) -> dict[str, object]:
    """Describe current settings. The log reader checks for an actual launch.

    Game builds are unknown here. A configured runner can differ from the one used.
    for "Latest" aliases only the launch log can prove it. Profile is always empty, as
    no mod profile field is known. Raises ValueError for malformed or unknown IDs.
    """
    if not isinstance(game_id, str) or not _ID.fullmatch(game_id):
        raise ValueError("malformed Faugus game ID")
    item = _games(home).get(game_id)
    if item is None:
        raise ValueError("unknown Faugus game ID")
    source, entry = item
    runner = entry.get("runner")
    runner = runner if isinstance(runner, str) and _LABEL.fullmatch(runner) else ""
    if not re.fullmatch(r"(?:ge[- ]?proton|proton|wine|dw[- ]?proton|linux-native|umu-)[- ._a-z0-9()+]*", runner, re.I):
        runner = ""
    installed = _build(home, source, runner)
    if installed and re.fullmatch(r"(?:ge[- ]?proton|proton|wine|dw[- ]?proton|umu-)[-._a-z0-9]+", installed, re.I):
        runner = installed
    if "latest" in runner.lower():
        runner = ""
    options = [label for key, label in _OPTIONS.items() if _enabled(entry.get(key))]
    if runner == "Linux-Native" and _enabled(entry.get("disable_umu")):
        options.append("umu-disabled")
    return {"runner": runner, "build": "", "profile": "",
            "options": options, "logs": _logs(home, source, entry["gameid"])}
