"""Inspect Prism mods locally and export references for Fabric only.

Never run a mod, contact a service, copy a JAR or save into the instance.
The host route authenticates the owner and keeps inspection results private.
"""
import hashlib
from contextlib import nullcontext
import io
import json
import os
import re
import stat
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


class _JarReader:
    """Bound ZIP directory work before ZipFile materialises its entry list."""
    def __init__(self, stream):
        self.remaining = 4 << 20
        self.stream = stream
        self.seek, self.tell, self.seekable = stream.seek, stream.tell, stream.seekable

    def read(self, n=-1):
        if n > self.remaining:
            raise ValueError
        data = self.stream.read(self.remaining + 1 if n < 0 else n)
        self.remaining -= len(data)
        if self.remaining < 0:
            raise ValueError
        return data


_DESCRIPTORS = {"fabric": "fabric.mod.json", "quilt": "quilt.mod.json",
                "forge": "META-INF/mods.toml", "neoforge": "META-INF/neoforge.mods.toml"}


def _maven_range(rule):
    """Translate a single numeric Maven range to a conjunction for mod_library._judge."""
    if not isinstance(rule, str):
        raise ValueError
    if re.fullmatch(r"\[[0-9.]+\]", rule):
        return "=" + rule[1:-1]
    match = re.fullmatch(r"(\[|\()([0-9.]*)\s*,\s*([0-9.]*)(\]|\))", rule)
    if not match:
        return "*" if not rule else None  # Other ranges are left to the loader.
    left, lower, upper, right = match.groups()
    terms = []
    if lower:
        terms.append((">=" if left == "[" else ">") + lower)
    if upper:
        terms.append(("<=" if right == "]" else "<") + upper)
    return " ".join(terms) or "*"


def _forge_descriptor(text):
    # Never infer which ID to replace in a multi-mod file.
    if sum(text.count(c) for c in "[{.") > 1024:
        raise ValueError
    data = tomllib.loads(text)
    mod, = data["mods"]
    ident = mod["modId"]
    meta = dict(id=ident, version=mod.get("version"), depends={}, breaks={})
    deps = data.get("dependencies", {}).get(ident, [])
    if not isinstance(deps, list):
        raise ValueError
    for dep in deps:
        kind = dep.get("type", "required" if dep.get("mandatory", True) else "optional")
        if kind not in ("required", "optional", "discouraged", "incompatible"):
            raise ValueError
        if kind in ("optional", "discouraged") or dep.get("side") == "SERVER":
            continue
        key = "breaks" if kind == "incompatible" else "depends"
        other = dep["modId"]
        if not isinstance(other, str) or other in meta[key]:
            raise ValueError
        meta[key][other] = _maven_range(dep.get("versionRange", ""))
    return meta


def _quilt_descriptor(data):
    mod = data["quilt_loader"]
    meta = dict(id=mod["id"], version=mod.get("version"),
                environment=data.get("minecraft", {}).get("environment", "*"))
    for key in ("depends", "breaks"):
        meta[key] = {}
        deps = mod.get(key, [])
        if not isinstance(deps, list):
            raise ValueError
        for dep in deps:
            if isinstance(dep, str):
                dep = dict(id=dep)
            if isinstance(dep, list) or dep.get("optional") or "unless" in dep:
                continue  # Leave conditional and alternative groups to Quilt.
            other = dep["id"]
            if not isinstance(other, str) or other in meta[key]:
                raise ValueError
            meta[key][other] = dep.get("versions", "*")
    return meta


def _descriptor(stream, family="fabric", *, server=False):
    """Require one bounded top-level descriptor for the active loader. Never extract."""
    try:
        with zipfile.ZipFile(_JarReader(stream)) as archive:
            if len(archive.infolist()) > 32768:
                raise ValueError
            filename = _DESCRIPTORS[family]
            if family == "quilt" and filename not in archive.namelist():
                filename = _DESCRIPTORS["fabric"]
            entry, = [z for z in archive.infolist() if z.filename == filename]
            if (entry.orig_filename != filename or entry.flag_bits & 1
                    or max(entry.file_size, entry.compress_size) > 1024**2
                    or stat.S_IFMT(entry.external_attr >> 16) not in (0, stat.S_IFREG)
                    or entry.compress_type not in (zipfile.ZIP_STORED, zipfile.ZIP_DEFLATED)):
                raise ValueError
            with archive.open(entry) as member:
                raw = member.read(1024**2 + 1)
            if len(raw) != entry.file_size:
                raise ValueError
            text = raw.decode("utf-8-sig")
            if family in ("forge", "neoforge"):
                meta = _forge_descriptor(text)
            elif filename == _DESCRIPTORS["quilt"]:
                data = json.loads(text, object_pairs_hook=client_packs._unique)
                if server and (type(data.get("schema_version")) is not int or data["schema_version"] != 1):
                    raise ValueError
                meta = _quilt_descriptor(data)
                if meta["environment"] == "dedicated_server":
                    meta["environment"] = "server"
            else:
                # Some Fabric mods use literal line breaks in description text.
                meta = json.loads(text, strict=False, object_pairs_hook=client_packs._unique)
            if (not isinstance(meta, dict) or not isinstance(meta.get("id"), str) or not meta["id"].strip()
                    or family != "fabric" and not re.fullmatch("[a-z][a-z0-9_-]{0,63}", meta["id"])
                    or meta.get("environment", "*") not in ("*", "client", "server")
                    or not isinstance(meta.get("depends", {}), dict)):
                raise ValueError
            return meta
    except (zipfile.BadZipFile, RuntimeError, ValueError, KeyError, TypeError, AttributeError,
            OverflowError, EOFError, struct.error, zlib.error):
        label = {"quilt": "Quilt or Fabric", "neoforge": "NeoForge"}.get(family, family.title())
        raise ValueError(f"Each enabled mod needs one readable {label} descriptor with a single mod ID. "
                         "Check the mods in Prism.") from None


def _read_mod(folder, row, data, optimized, family):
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
        descriptor = _descriptor(stream, family)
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


def _update_versions(raw):
    """Copies keep the entire manifest. Accept just one known loader and its standard components."""
    try:
        pack = json.loads(raw.decode(), object_pairs_hook=client_packs._unique)
        parts = pack["components"]
        if (not isinstance(parts, list) or type(pack.get("formatVersion", 1)) is not int
                or pack.get("formatVersion", 1) != 1):
            raise ValueError
        uid, = [part["uid"] for part in parts if part["uid"] in prism.LOADERS]
        family = prism.LOADERS[uid]
        if family == "fabric":
            game, version = client_packs._versions(raw)
            return game, family, version.removeprefix("Fabric ")
        allowed = {client_packs.MINECRAFT, uid, "org.lwjgl", "org.lwjgl3"}
        if family == "quilt":
            allowed.add(client_packs.INTERMEDIARY)
        versions = {}
        for part in parts:
            key = part["uid"]
            if key not in allowed or key in versions or part.get("disabled", False) is not False:
                raise ValueError
            versions[key] = part.get("version")
        game, version = versions[client_packs.MINECRAFT], versions[uid]
        if (not runtimes.MC.fullmatch(game) or versions.get(client_packs.INTERMEDIARY, game) != game
                or not re.fullmatch(r"[0-9]{1,4}(?:\.[0-9]{1,5}){1,4}(?:-[A-Za-z0-9.-]{1,32})?", version)):
            raise ValueError
        return game, family, version
    except (KeyError, ValueError, TypeError, AttributeError, RecursionError):
        raise ValueError("Update copies need a supported instance with one mod loader. Check it in Prism.") from None


def _inspect(name, sides, *, updates=False):
    if (not isinstance(name, str) or not name or not name.isprintable() or name.startswith(".")
            or len(name) > 255 or any(c in name for c in "/\\:")):
        raise ValueError("Choose a local Prism instance.")
    path = prism.INSTANCES / name
    mods = prism.game_folder(path) / "mods"
    try:
        with prism._directory(path) as folder:
            cfg, config_stat = prism._read(folder, "instance.cfg")
            raw, manifest_stat = prism._read(folder, "mmc-pack.json", client_packs.MAX_BYTES)
            if updates:
                game, family, loader = _update_versions(raw)
            else:
                game, loader = client_packs._versions(raw)
                family = "fabric"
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
                raise ValueError("Remove linked mods and use simple, portable .jar filenames.")
            for row in rows:
                if not row["enabled"]:
                    row.update(side="client", fixed=True, available=False, sharedDependency=False)
                    continue
                record = records.get(row["file"], {})
                if updates:
                    # An ambiguous index may hide a lock on either record.
                    row["locked"] = (row["file"] in records and not record
                                     or record.get("x-prismlauncher-lock-update") is True)
                details[row["id"]] = _read_mod(folder, row, record, optimized, family)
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
        profile = dict(name=name, minecraft=game, loader=loader.removeprefix("Fabric "),
                       revision=revision, mods=rows, duplicate=duplicate, conflict=conflict)
        if updates:
            if duplicate:
                raise ValueError("Two enabled mods have the same ID, name or contents. Review them in Prism.")
            profile["family"] = family
        return profile, details
    except (OSError, KeyError, TypeError, AttributeError, RecursionError, UnicodeError):
        if updates:
            raise ValueError("Choose an available instance with readable mods in Prism.") from None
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
