"""Read a Prism Fabric instance locally and export references only.

Never run a mod, contact a service, copy a JAR or save into the instance.
The host route authenticates the owner and keeps inspection results private.
"""
import hashlib
from contextlib import nullcontext
import io
import json
import os
import re
import struct
import tomllib
from urllib.parse import quote, unquote
import zipfile
import zlib

if __package__:
    from . import catalog, client_packs, prism, runtimes
else:
    import catalog
    import client_packs
    import prism
    import runtimes

SIDES = ("client", "server", "both")
FO = "1KVo5zza"  # Fabulously Optimized's public Modrinth project
NAME = re.compile(r"[a-zA-Z0-9_+@() .\[\],!~-]{1,156}\.jar")
DEVICE = re.compile(r"(?:CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])", re.I)
CDN = catalog.CDN_FILE
CHANGED = "The Prism instance changed. Refresh the mod list before sharing."


def _safe(name):
    return (bool(NAME.fullmatch(name)) and not name.startswith((" ", "."))
            and not DEVICE.fullmatch(name.split(".", 1)[0].rstrip(" ")))


def _index(path):
    """Ambiguous or unreadable records provide no download authority."""
    records = {}
    try:
        with prism._directory(path / ".index") as folder:
            files = os.listdir(folder)
            if len(files) > 2048:
                raise ValueError("Too many Prism metadata files.")
            for name in files:
                if not name.endswith(".pw.toml"):
                    continue
                try:
                    raw, _ = prism._read(folder, name, 65536)
                    data = tomllib.loads(raw.decode())
                    data["_index_slug"] = name.removesuffix(".pw.toml")
                    filename = data.get("filename")
                    if isinstance(filename, str) and _safe(filename):
                        records[filename] = data if filename not in records else {}
                except (OSError, ValueError, RecursionError):
                    continue
    except FileNotFoundError:
        pass
    return records


def _source(data, hashes):
    """Accept a single Prism record only when it identifies the exact local bytes."""
    try:
        download = data["download"]
        algorithm = download["hash-format"]
        if (algorithm not in hashes or hashes[algorithm] != download["hash"].lower()):
            return {}, {}
        if download.get("mode") == "metadata:curseforge":
            ids = data["update"]["curseforge"]
            hints = dict(curseProject=ids["project-id"], curseFile=ids["file-id"])
            if all(type(v) is int and 0 < v < 2**31 for v in hints.values()):
                slug = ids.get("slug", data.get("_index_slug"))
                if isinstance(slug, str) and re.fullmatch("[a-z0-9-]{1,100}", slug):
                    hints["curseSlug"] = slug
                return data, hints
        if algorithm == "sha512" and download.get("mode") == "url":
            ids = data["update"]["modrinth"]
            match = catalog.cdn_release(download["url"].replace(" ", "%20"), ids["mod-id"], ids["version"],
                                        data.get("x-prismlauncher-version-number"))
            if match:
                leaf = unquote(match[3], errors="strict")
                if _safe(leaf):
                    source = {"url": match.string[:match.start(3)] + quote(leaf, safe="")}
                    if match[2] != ids["version"]:
                        source["release"] = ids["version"]
                    return data, source
    except (KeyError, ValueError, AttributeError, TypeError):
        pass
    return {}, {}


def _descriptor(stream):
    """Read only the top-level Fabric descriptor, with no extraction."""
    try:
        with zipfile.ZipFile(stream) as archive:
            entries = [z for z in archive.infolist() if z.filename == "fabric.mod.json"]
            if (len(entries) != 1 or entries[0].file_size > 1024**2
                    or entries[0].compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)):
                raise ValueError
            with archive.open(entries[0]) as member:
                raw = member.read(1024**2 + 1)
            if len(raw) > 1024**2:
                raise ValueError
            # Some otherwise valid mods use literal line breaks in description text.
            meta = json.loads(raw.decode("utf-8-sig"), strict=False,
                              object_pairs_hook=client_packs._unique)
            if (not isinstance(meta, dict) or not isinstance(meta.get("id"), str) or not meta["id"].strip()
                    or meta.get("environment", "*") not in ("*", "client", "server")
                    or not isinstance(meta.get("depends", {}), dict)):
                raise ValueError
            return meta
    except (zipfile.BadZipFile, RuntimeError, ValueError, RecursionError, EOFError, struct.error, zlib.error):
        raise ValueError("Each enabled mod needs one readable Fabric descriptor. Check the mods in Prism.") from None


def _read_mod(folder, row, data, optimized):
    name = row["file"]
    with os.fdopen(os.open(name, prism.READ_FLAGS, dir_fd=folder), "rb") as stream:
        info = os.fstat(stream.fileno())
        if not prism._regular(info) or prism._token(name, info) != row["id"]:
            raise ValueError(CHANGED)
        if not 0 < info.st_size <= runtimes.MAX_JAR:
            raise ValueError("An enabled mod is empty or exceeds 256 MiB.")
        sha512, sha1 = hashlib.sha512(), hashlib.sha1(usedforsecurity=False)
        while chunk := stream.read(1024**2):
            sha512.update(chunk)
            sha1.update(chunk)
        descriptor = _descriptor(stream)
        if prism._token(name, os.fstat(stream.fileno())) != row["id"]:
            raise ValueError(CHANGED)
    hashes = {"sha512": sha512.hexdigest(), "sha1": sha1.hexdigest()}
    record, source = _source(data, hashes)
    env, hint = descriptor.get("environment", "*"), record.get("side")
    base = optimized and record.get("x-prismlauncher-lock-update") is True
    # Never send a client-only mod to a dedicated server, even by override.
    if env == "server" and hint == "client":
        raise ValueError("A server mod has conflicting client metadata. Check its source in Prism.")
    if env == "client" or hint == "client":
        side, fixed = "client", True
    elif env == "server":
        side, fixed = "server", True
    else:
        # An unknown source is included in the manual list. Only send it to
        # the host if required by another mod or selected explicitly.
        side, fixed = ("client" if base or hint not in SIDES else hint), False
    row.update(side=side, fixed=fixed, sharedDependency=False, size=info.st_size,
               sha512=hashes["sha512"], available="url" in source)
    return hashes, source, descriptor


def _assign(rows, details, sides):
    """Include required libraries from a client preset when extras need them."""
    providers = {}
    duplicate = False
    seen = set()
    for row in rows:
        if not row["enabled"]:
            continue
        key = row["id"]
        meta = details[key][2]
        mod_id = meta.get("id")
        if isinstance(mod_id, str) and mod_id:
            if mod_id in providers:
                duplicate = True
            providers[mod_id] = row
        for value in (row["file"].casefold(), row["sha512"]):
            duplicate |= value in seen
            seen.add(value)
        if key in sides:
            if row["fixed"] and row["side"] != sides[key]:
                raise ValueError("This mod requires its original game side.")
            row["side"] = sides[key]

    # Real IDs take precedence over aliases. Shared aliases are not duplicates.
    for row in rows:
        if row["enabled"]:
            aliases = details[row["id"]][2].get("provides")
            if isinstance(aliases, list):
                for alias in aliases:
                    if isinstance(alias, str) and alias.strip():
                        providers.setdefault(alias, row)

    conflict = ""
    for side in ("client", "server"):
        queue = [row for row in rows if row["enabled"] and row["side"] in (side, "both")]
        for row in queue:
            for name in details[row["id"]][2].get("depends", {}):
                # Fabric API bundles the individual fabric-* libraries.
                dep = providers.get(name)
                if dep is None and name.startswith("fabric-"):
                    dep = providers.get("fabric-api")
                if not dep or dep["side"] in (side, "both"):
                    continue  # Built-ins and libraries bundled inside another JAR may have no row.
                if dep["fixed"] or dep["id"] in sides:
                    conflict = f"{row['file']} needs {dep['file']} on the {side}. Review their sides."
                    continue
                dep.update(side="both", sharedDependency=True)
                queue.append(dep)
    return duplicate, conflict


def _inspect(name, sides):
    if (not isinstance(name, str) or not name or not name.isprintable() or name.startswith(".")
            or len(name) > 255 or any(c in name for c in "/\\:")):
        raise ValueError("Choose a local Prism instance.")
    path = prism.INSTANCES / name
    mods = prism.game_folder(path) / "mods"
    try:
        with prism._directory(path) as folder:
            cfg, config_stat = prism._read(folder, "instance.cfg")
            raw, manifest_stat = prism._read(folder, "mmc-pack.json", client_packs.MAX_BYTES)
            game, loader = client_packs._versions(raw)
            settings = prism._config(cfg)
        optimized = (settings.get("ManagedPackID") == FO and settings.get("ManagedPackType") == "modrinth")
        records = _index(mods)
        instance = prism._instance(name)
        if instance["revision"] != prism._token("instance.cfg", config_stat):
            raise ValueError(CHANGED)
        rows = sorted(instance["mods"], key=lambda m: (m["file"], m["enabled"]))
        details, total = {}, 0
        with (prism._directory(mods) if os.path.lexists(mods) else nullcontext()) as folder:
            files = {f for f in os.listdir(folder) if f.lower().endswith((".jar", ".jar.disabled"))} if folder is not None else set()
            expected = {r["file"] + ("" if r["enabled"] else ".disabled") for r in rows}
            if files != expected or any(not _safe(r["file"]) for r in rows):
                raise ValueError("Remove linked mods and use simple, portable .jar filenames before sharing.")
            for row in rows:
                if not row["enabled"]:
                    row.update(side="client", fixed=True, available=False, sharedDependency=False)
                    continue
                details[row["id"]] = _read_mod(folder, row, records.get(row["file"], {}), optimized)
                total += row["size"]
                if len(details) > runtimes.MAX_MODS or total > runtimes.MAX_TOTAL:
                    raise ValueError("Limit the selection to 500 enabled mods and 1.5 GiB.")
        if not sides.keys() <= details.keys():
            raise ValueError(CHANGED)
        # Include the local identity, version metadata and source hints. This
        # snapshot stays on the host and never becomes the exported version ID.
        snapshot = [name, instance["revision"], prism._token("mmc-pack.json", manifest_stat),
                    rows, [(key, value[1]) for key, value in details.items()]]
        revision = hashlib.sha256(json.dumps(snapshot, sort_keys=True).encode()).hexdigest()
        duplicate, conflict = _assign(rows, details, sides)
        return dict(name=name, minecraft=game, loader=loader.removeprefix("Fabric "),
                    revision=revision, mods=rows, duplicate=duplicate, conflict=conflict), details
    except (OSError, KeyError, TypeError, AttributeError, RecursionError, UnicodeError):
        raise ValueError("Choose an available Fabric instance with readable mods in Prism.") from None


def inspect_instance(name):
    return _inspect(name, {})[0]


def _json(obj):
    return json.dumps(obj, sort_keys=True, separators=(",", ":")).encode()


def export(name, revision, sides=None):
    """Export only portable references. Unavailable files need a separate copy."""
    if sides is None:
        sides = {}
    if not isinstance(sides, dict) or any(side not in SIDES for side in sides.values()):
        raise ValueError("Choose client, server or both for each enabled mod.")
    pack, details = _inspect(name, sides)
    if pack["revision"] != revision:
        raise ValueError(CHANGED)
    if not details:
        raise ValueError("Enable at least one mod to make a pack.")
    if pack["duplicate"]:
        raise ValueError("Disable duplicate copies of the same mod in Prism and try again.")
    if pack["conflict"]:
        raise ValueError(pack["conflict"])
    missing, files = [], []
    for mod in pack["mods"]:
        if not mod["enabled"]:
            continue
        hashes, info, _ = details[mod["id"]]
        side = mod["side"]
        if "url" not in info:
            missing.append(dict(name=mod["file"], side=side, size=mod["size"], sha512=mod["sha512"], **info))
            continue
        env = {k: "required" if side in (k, "both") else "unsupported" for k in ("client", "server")}
        files.append(dict(path="mods/" + mod["file"], hashes=hashes, env=env, fileSize=mod["size"],
                          downloads=[info["url"]]))
    if inspect_instance(name)["revision"] != revision:
        raise ValueError(CHANGED)
    deps = {"minecraft": pack["minecraft"], "fabric-loader": pack["loader"]}
    version = hashlib.sha256(_json([deps, files, missing])).hexdigest()[:16]
    index = dict(formatVersion=1, game="minecraft", name="Game Harbor", versionId=version,
                 dependencies=deps, files=files)
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        z.writestr(zipfile.ZipInfo("modrinth.index.json"), _json(index), zipfile.ZIP_DEFLATED)
        if missing:
            z.writestr(zipfile.ZipInfo("game-harbor.missing.json"), _json(missing), zipfile.ZIP_DEFLATED)
    if out.tell() > 1024**2:
        raise ValueError("This pack index is too large to share.")
    return out.getvalue(), [item["name"] for item in missing]
