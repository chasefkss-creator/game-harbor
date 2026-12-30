"""Read-only review of a managed Modrinth pack, plus a loader check for any instance.

Compares two verified pack archives and the installed mods. Nothing is extracted,
installed or run. The player makes the reviewed change to a copy in Prism.
"""
from datetime import datetime
import hashlib
import os
import tempfile
import threading
import zipfile
import zlib

import catalog
import installed_mods
import mod_sources
import mod_updates
import prism
import runtimes

ACTIONS = dict(packversions={"revision", "confirm"}, packcompare={"revision", "target", "confirm"},
               loadercheck={"revision"})
LOADER_KEYS = {"fabric-loader": "fabric", "quilt-loader": "quilt", "forge": "forge", "neoforge": "neoforge"}
ACCEPTS = dict(fabric={"Fabric"}, quilt={"Quilt", "Fabric"}, forge={"Forge", "Legacy Forge"}, neoforge={"NeoForge"})
# NeoForge shared Forge's descriptor filename on these versions, so it proves nothing.
SHARED_DESCRIPTOR = ("1.20.1", "1.20.2", "1.20.3", "1.20.4")
MAX_VERSIONS = 25
MAX_SHOWN = 200
WORK = threading.Lock()


def _profile(name, revision):
    profile = prism._instance(name)
    if profile["inventoryRevision"] != revision:
        raise ValueError(installed_mods.CHANGED)
    if profile["loader"] not in ACCEPTS:
        raise ValueError("This check needs a Fabric, Quilt, Forge or NeoForge instance.")
    return profile


def _managed(name):
    with prism._directory(prism.INSTANCES / name) as folder:
        cfg = prism._config(prism._read(folder, "instance.cfg")[0])
    project, release = cfg.get("ManagedPackID", ""), cfg.get("ManagedPackVersionID", "")
    if (cfg.get("ManagedPack") != "true" or cfg.get("ManagedPackType") != "modrinth"
            or not catalog.ID.fullmatch(project) or not catalog.ID.fullmatch(release)):
        raise ValueError("Prism has no Modrinth pack record for this instance. Check other packs in Prism.")
    return project, release, installed_mods._label(cfg.get("ManagedPackName", ""))


def _releases(project, release, loader):
    """The installed release, then newer ones for this loader on an equally stable channel."""
    rows = []
    for raw in catalog._api("project/" + project + "/version", include_changelog="false"):
        try:
            row = catalog._release(project, raw)
            row["when"] = datetime.fromisoformat(row["published"])
            if row["when"].tzinfo is None or row["type"] not in mod_updates.CHANNELS:
                continue
            rows.append(row)
        except (KeyError, TypeError, ValueError, AttributeError):
            continue
    old = next((r for r in rows if r["version"] == release), None)
    if not old:
        raise ValueError("Modrinth no longer lists the installed pack version. Review this pack in Prism.")
    newer = [r for r in rows if r["when"] > old["when"] and loader in r["loaders"]
             and r["type"] in mod_updates.CHANNELS[old["type"]]]
    return old, sorted(newer, key=lambda r: r["when"], reverse=True)[:MAX_VERSIONS]


def _contents(meta):
    """Download one pack to a private temporary file, verify it and list what it ships."""
    with tempfile.NamedTemporaryFile(prefix="harbor-pack-") as stream:
        catalog._read(catalog.CDN, meta["path"], meta["size"], sink=stream, timeout=15)
        stream.flush()
        index = catalog._verify(stream, meta)
        found = [(LOADER_KEYS[k], v) for k, v in index["dependencies"].items() if k in LOADER_KEYS]
        if len(found) != 1 or found[0][0] not in meta["loaders"] or not isinstance(found[0][1], str):
            raise ValueError("The pack’s loader doesn’t match its Modrinth listing.")
        files = {}
        with zipfile.ZipFile(stream) as archive:
            for prefix in ("overrides/", "client-overrides/"):
                for item in archive.infolist():
                    path = item.filename.removeprefix(prefix)
                    if item.is_dir() or path == item.filename:
                        continue
                    digest = f"{item.CRC:08x}:{item.file_size}"
                    if _jar(path):
                        with archive.open(item) as jar:
                            digest = hashlib.file_digest(jar, "sha512").hexdigest()
                    files[path] = dict(digest=digest, project="", optional=False)
    for entry in index["files"]:
        side = (entry.get("env") or {}).get("client", "required")
        if side == "unsupported":
            continue
        match = catalog.CDN_FILE.fullmatch(entry["downloads"][0])
        files[entry["path"]] = dict(digest=entry["hashes"]["sha512"].lower(), project=match[1] if match else "",
                                    optional=side == "optional")
    return dict(minecraft=index["dependencies"]["minecraft"], family=found[0][0],
                loader=installed_mods._label(found[0][1]), files=files)


def _jar(path):
    """The filename of a JAR directly inside mods/, without .disabled."""
    folder, _, name = path.partition("/")
    name = name.removesuffix(".disabled")
    return name if folder == "mods" and "/" not in name and name.lower().endswith(".jar") else ""


def _group(items):
    items = sorted(items, key=lambda i: (i["from"] if isinstance(i, dict) else i).casefold())
    return dict(items=items[:MAX_SHOWN], total=len(items))


def _changes(old, new):
    changed = [{"from": p, "to": p} for p in old.keys() & new.keys() if old[p]["digest"] != new[p]["digest"]]
    removed, added = old.keys() - new.keys(), new.keys() - old.keys()
    # A new filename for the same project is an update. Only pair it when that is unambiguous.
    for project in {old[p]["project"] for p in removed} - {""}:
        before = [p for p in removed if old[p]["project"] == project]
        after = [p for p in added if new[p]["project"] == project]
        if len(before) == len(after) == 1:
            changed.append({"from": before[0], "to": after[0]})
            removed, added = removed - {before[0]}, added - {after[0]}
    return dict(changed=_group(changed), added=_group(added), removed=_group(removed))


def _local(name, profile, files):
    """How the installed mods differ from the release Prism recorded."""
    base = {_jar(p).casefold(): dict(e, file=_jar(p), off=p.endswith(".disabled"))
            for p, e in files.items() if _jar(p)}
    added, changed, off, seen = [], [], [], set()
    if profile["mods"]:
        with prism._directory(prism.game_folder(prism.INSTANCES / name) / "mods") as folder:
            remaining = runtimes.MAX_TOTAL
            for row in profile["mods"]:
                key = row["file"].casefold()
                seen.add(key)
                if key not in base:
                    added.append(row["file"])
                    continue
                filename = row["file"] + ("" if row["enabled"] else ".disabled")
                size = os.stat(filename, dir_fd=folder, follow_symlinks=False).st_size
                remaining -= size
                if size > runtimes.MAX_JAR or remaining < 0:
                    raise ValueError("The installed mods exceed 256 MiB per file or 1.5 GiB in total.")
                _, local = installed_mods._read(folder, filename, row["id"], size, None, "local")
                if local["sha512"] != base[key]["digest"]:
                    changed.append(row["file"])
                elif not row["enabled"] and not base[key]["off"] and not base[key]["optional"]:
                    off.append(row["file"])
    missing = [e["file"] for key, e in base.items() if key not in seen and not e["optional"]]
    return dict(added=_group(added), changed=_group(changed), off=_group(off), missing=_group(missing))


def _compare(name, revision, target):
    profile = _profile(name, revision)
    if profile["linked"]:
        raise ValueError("Some mods are links or unreadable. Fix them in Prism before comparing.")
    project, release, title = _managed(name)
    old, newer = _releases(project, release, profile["loader"])
    new = next((r for r in newer if r["version"] == target), None)
    if not new:
        raise ValueError("Choose a newer version from the list.")
    if not catalog.DOWNLOAD.acquire(blocking=False):
        raise ValueError("A pack is downloading. Try again shortly.")
    try:
        before, after = _contents(old), _contents(new)
    finally:
        catalog.DOWNLOAD.release()
    if before["family"] != profile["loader"] or after["family"] != profile["loader"]:
        raise ValueError("This version uses a different mod loader. Add it as a separate instance in Prism.")
    def split(files, mods):
        return {p: e for p, e in files.items() if p.startswith("mods/") is mods}
    result = dict(title=title, number=[old["number"], new["number"]],
                  minecraft=[before["minecraft"], after["minecraft"]], loader=[before["loader"], after["loader"]],
                  edited=(profile["minecraft"], profile["loader_version"]) != (before["minecraft"], before["loader"]),
                  mods=_changes(split(before["files"], True), split(after["files"], True)),
                  files=_changes(split(before["files"], False), split(after["files"], False)),
                  local=_local(name, profile, before["files"]))
    _profile(name, revision)
    return result


def _loaders(name, revision):
    profile, wrong, unknown, checked = _profile(name, revision), [], [], 0
    accepts, enabled = ACCEPTS[profile["loader"]], [m for m in profile["mods"] if m["enabled"]]
    if enabled:
        with prism._directory(prism.game_folder(prism.INSTANCES / name) / "mods") as folder:
            for row in enabled:
                with os.fdopen(os.open(row["file"], prism.READ_FLAGS, dir_fd=folder), "rb") as stream:
                    info = os.fstat(stream.fileno())
                    if not prism._regular(info) or prism._token(row["file"], info) != row["id"]:
                        raise ValueError(installed_mods.CHANGED)
                    found = {d["loader"] for d in installed_mods._descriptors(stream)}
                checked += 1
                shared = (profile["loader"] == "neoforge" and "Forge" in found
                          and profile["minecraft"] in SHARED_DESCRIPTOR)
                if not found or shared and not found & accepts:
                    unknown.append(row["file"])
                elif not found & accepts:
                    wrong.append(dict(file=row["file"], loaders=sorted(found)))
    _profile(name, revision)
    return dict(checked=checked, wrong=wrong, unknown=unknown, linked=profile["linked"])


def handle(name, body):
    action = body["action"]
    if (set(body) != {"action", "instance"} | ACTIONS[action] or not isinstance(body["revision"], str)
            or "confirm" in ACTIONS[action] and body["confirm"] is not True):
        raise ValueError("Confirm the pack check first.")
    if not WORK.acquire(blocking=False):
        raise ValueError("Wait for the current pack check to finish.")
    try:
        if action == "loadercheck":
            return _loaders(name, body["revision"])
        if action == "packcompare":
            return _compare(name, body["revision"], catalog._id(body["target"]))
        profile = _profile(name, body["revision"])
        project, release, title = _managed(name)
        old, newer = _releases(project, release, profile["loader"])
        return dict(title=title, number=old["number"], versions=[
            dict(version=r["version"], number=r["number"], type=r["type"], minecraft=r["minecraft"], size=r["size"])
            for r in newer])
    except (*mod_sources._BAD, OSError, RecursionError, RuntimeError, zipfile.BadZipFile, zlib.error) as error:
        # Keep our own plain messages. Hide provider and filesystem internals.
        if type(error) is ValueError and str(error):
            raise
        raise ValueError("Couldn’t finish the pack check. Refresh and try again later.") from None
    finally:
        WORK.release()
