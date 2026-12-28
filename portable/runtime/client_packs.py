"""Opt-in local Prism metadata for matching vanilla versions, never server approval."""
import hashlib
import itertools
import json
import os

if __package__:
    from . import catalog, prism, runtimes
else:
    import catalog
    import prism
    import runtimes

MAX_ENTRIES = 128
MAX_BYTES = 65536
MINECRAFT = "net.minecraft"
FABRIC = "net.fabricmc.fabric-loader"
INTERMEDIARY = "net.fabricmc.intermediary"
COMPONENTS = {MINECRAFT, FABRIC, INTERMEDIARY, "org.lwjgl3", "org.lwjgl"}


def _unique(pairs):
    obj = dict(pairs)
    if len(pairs) != len(obj):
        raise ValueError("Duplicate metadata key.")
    return obj


def _versions(raw):
    manifest = json.loads(raw.decode(), object_pairs_hook=_unique)
    fmt = manifest.get("formatVersion", 1)
    components = manifest["components"]
    if type(fmt) is not int or fmt != 1 or not isinstance(components, list):
        raise ValueError
    versions = {}
    for component in components:
        uid = component["uid"]
        if uid not in COMPONENTS or uid in versions or component.get("disabled", False) is not False:
            raise ValueError
        versions[uid] = component.get("version")
    game, loader = versions[MINECRAFT], versions[FABRIC]
    if (not runtimes.MC.fullmatch(game) or not runtimes.LOADER.fullmatch(loader)
            or versions.get(INTERMEDIARY, game) != game):
        raise ValueError
    return game, "Fabric " + loader


def _instance(folder, label):
    raw, config_stat = prism._read(folder, "instance.cfg", MAX_BYTES)
    if sum(line.strip() == b"[General]" for line in raw.splitlines()) != 1:
        raise ValueError
    cfg = prism._config(raw)
    if (cfg.get("InstanceType", "OneSix") != "OneSix" or cfg.get("ManagedPack") != "true"
            or cfg.get("ManagedPackType") != "modrinth"):
        raise ValueError
    project = catalog._id(cfg["ManagedPackID"])
    release = catalog._id(cfg["ManagedPackVersionID"])
    title = cfg.get("ManagedPackName", "").strip() or label
    if (not 1 <= len(title) <= 120 or not title.isprintable()
            or any(c in title for c in "/\\<>@")):
        raise ValueError
    raw, manifest_stat = prism._read(folder, "mmc-pack.json", MAX_BYTES)
    version, loader = _versions(raw)
    for name, before in (("instance.cfg", config_stat), ("mmc-pack.json", manifest_stat)):
        after = os.stat(name, dir_fd=folder, follow_symlinks=False)
        if prism._token(name, before) != prism._token(name, after):
            raise ValueError  # Prism was saving a different selection.
    pack = dict(title=title, version=version, loader=loader, project=project, release=release)
    pack["id"] = hashlib.sha256(json.dumps(pack, sort_keys=True).encode()).hexdigest()
    return pack


def installed():
    """List distinct pack selections, without exposing files, paths or launch preferences."""
    packs = {}
    try:
        with prism._directory(prism.INSTANCES) as root, os.scandir(root) as entries:
            for entry in itertools.islice(entries, MAX_ENTRIES):
                if entry.name.startswith(".") or not entry.name.isprintable():
                    continue
                try:
                    folder = os.open(entry.name, prism.DIR_FLAGS, dir_fd=root)
                    try:
                        if os.fstat(folder).st_uid == os.getuid():
                            pack = _instance(folder, entry.name)
                            packs[pack["id"]] = pack
                    finally:
                        os.close(folder)
                except (OSError, ValueError, KeyError, TypeError, AttributeError, RecursionError):
                    continue
    except (OSError, ValueError):
        return []
    return sorted(packs.values(), key=lambda pack: (pack["title"].casefold(), pack["id"]))

