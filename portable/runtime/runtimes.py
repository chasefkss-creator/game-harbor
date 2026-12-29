"""Prepare a private, content-addressed modpack profile for owner review.

No extraction of pack overrides, mod execution, EULA changes or access to live
servers. Only Harbor's approved-session path calls stage() to make a copy.
"""
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import tempfile
import threading
import time
from urllib.parse import unquote
import zipfile

if __package__:
    from . import catalog, prism, server_options, forge_server
else:
    import catalog
    import forge_server
    import prism
    import server_options

MC = re.compile(r"(?:1\.20\.[56]|1\.21(?:\.[1-9][0-9]?)?|26\.[1-9][0-9]?(?:\.[1-9][0-9]?)?)")
LOADER = re.compile(r"0\.[0-9]{1,3}\.[0-9]{1,3}")
REVISION = re.compile("[a-f0-9]{64}")
MAX_MODS = 500
MAX_JAR = 256 * 1024**2
MAX_TOTAL = 1536 * 1024**2
JOBS = {}
LOCK = threading.Lock()

# Fabric's server endpoint injects install.properties. Pin all other members
# to Maven net.fabricmc:fabric-installer:2.0.1:server, archive SHA-256
# 3f7b2e123f870cb909cc948df338f8e5d2afb3865f335949d0b52444aa17716d.
INSTALLER = "bf3803b5b9c3d2b9ce9858d30702d758bcb8d6d57b0eed0290e0dbe447491a77"


def _launcher(game, loader):
    if not MC.fullmatch(game) or not LOADER.fullmatch(loader):
        raise ValueError("Unsupported Fabric server version.")
    try:
        raw = catalog._read("meta.fabricmc.net",
                            f"/v2/versions/loader/{game}/{loader}/2.0.1/server/jar", 1024**2)
    except ValueError:
        raise ValueError("Fabric could not supply this server launcher. Try another version.") from None
    expected = f"fabric-loader-version={loader}\ngame-version={game}".encode()
    digest = hashlib.sha256()
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        names = archive.namelist()
        if (len(names) != len(set(names)) or sum(z.file_size for z in archive.infolist()) > 4*1024**2
                or archive.read("install.properties") != expected):
            raise ValueError("The Fabric launcher version could not be verified.")
        for name in sorted(names):
            if name != "install.properties":
                digest.update(name.encode() + b"\0" + hashlib.sha256(archive.read(name)).digest())
    if digest.hexdigest() != INSTALLER:
        raise ValueError("The Fabric launcher failed the installer integrity check.")
    return raw


def _plan(meta):
    index = meta["index"]
    deps = index["dependencies"]
    game, loader = deps.get("minecraft"), deps.get("fabric-loader")
    key = forge_server.select(meta)
    if key:
        game, loader = key
    elif (not isinstance(game, str) or not MC.fullmatch(game) or game not in meta["minecraft"]
            or not isinstance(loader, str) or not LOADER.fullmatch(loader) or "fabric" not in meta["loaders"]
            or any(k in deps for k in ("forge","neoforge","quilt-loader"))):
        raise ValueError("Choose a Fabric modpack for Minecraft 1.20.5–1.21.x or 26.x.")
    if meta.get("clientOnly") is True:
        return game, loader, {}
    if meta.get("environment") in ("client_only", "singleplayer_only", "client_only_server_optional"):
        raise ValueError("This version is for clients. Choose a pack that supports dedicated servers.")
    mods, total = {}, 0
    client_mod = False
    for entry in index["files"]:
        # A disabled JAR, shader or resource pack is never a server mod, even
        # when an exporter labels every indexed file as required on both sides.
        path = entry["path"]
        if not path.startswith("mods/") or not path.endswith(".jar"):
            continue
        env = entry.get("env", {})
        if not isinstance(env, dict) or any(
                key not in ("client", "server") or value not in ("required", "optional", "unsupported")
                for key, value in env.items()):
            raise ValueError("A mod has invalid client or server requirements.")
        # An omitted side is required. Only explicit exclusions may skip a JAR.
        if env.get("server", "required") != "required":
            if env.get("client", "required") == "required":
                client_mod = True
            continue
        if not re.fullmatch(r"mods/[^/\\:]+[.]jar", path):
            raise ValueError("A required server mod uses an unsupported nested folder.")
        url = next((u[len("https://"+catalog.CDN):] for u in entry["downloads"]
                    if u.endswith(".jar") and not u.endswith("/.jar")
                    and (catalog.CDN_FILE.fullmatch(u) or
                         (key == forge_server.LEGACY and forge_server.CRAZY_CDN.fullmatch(u)))), None)
        if not url or not url.isascii() or any(c in unquote(url.split("/")[-1]) for c in "/\\%\x00"):
            raise ValueError("A required server mod lacks a direct Modrinth CDN download.")
        size, digest = entry["fileSize"], entry["hashes"]["sha512"].lower()
        if (type(size) is not int or not 0 < size <= MAX_JAR or not re.fullmatch("[0-9a-f]{128}", digest)
                or digest in mods):
            raise ValueError("A required mod is duplicated, oversized or missing its SHA-512 checksum.")
        total += size
        mods[digest] = (url, size)
        if total > MAX_TOTAL or len(mods) > MAX_MODS:
            raise ValueError("The server exceeds the limit of 500 mods or 1.5 GiB.")
    if key:
        mods = forge_server.server_mods(mods, meta)
    if not mods and not client_mod:
        raise ValueError("This pack has no required server mod JARs on Modrinth.")
    return game, loader, mods


def _download(folder, digest, url, size, forge=False):
    # Never use filenames from a modpack as filesystem paths.
    path = folder / (digest + ".jar")
    with path.open("x+b") as f:
        catalog._read(catalog.CDN, url, size, sink=f, timeout=15)
        f.seek(0)
        if os.fstat(f.fileno()).st_size != size or hashlib.file_digest(f, "sha512").hexdigest() != digest:
            raise ValueError("A required server mod failed download verification.")
        if forge:
            with zipfile.ZipFile(f) as archive:
                if not ({"META-INF/mods.toml", "META-INF/neoforge.mods.toml", "META-INF/MANIFEST.MF"} & set(archive.namelist())):
                    raise ValueError("A required Forge mod has no recognized metadata.")
            return True
        # Use the same bounded, unambiguous Fabric descriptor as local Prism exports.
        if __package__:
            from . import custom_packs
        else:
            import custom_packs
        try:
            mod = custom_packs._descriptor(f)
        except ValueError:
            raise ValueError("A required JAR does not have a supported Fabric mod descriptor.") from None
    if mod.get("environment") == "client":
        path.unlink()
        return False
    return True


def _component_ok(folder, name, digest, size):
    with os.fdopen(os.open(name, prism.READ_FLAGS, dir_fd=folder), "rb") as source:
        info = os.fstat(source.fileno())
        return (prism._regular(info) and info.st_size == size
                and hashlib.file_digest(source, "sha512").hexdigest() == digest)


def _crazy_mods(path, folder, files):
    # Only top-level embedded JARs from the exact publisher archive enter the host.
    policy = forge_server.REVIEWED[forge_server.CRAZY]
    with path.open("rb") as stream:
        if hashlib.file_digest(stream, "sha512").hexdigest() != policy.digest:
            raise ValueError("The Crazy Craft archive changed. Download it again.")
        with zipfile.ZipFile(stream) as archive:
            members = [entry for entry in archive.infolist()
                       if re.fullmatch(r"overrides/mods/[^/\\:]+[.]jar", entry.filename)]
            if len(members) != 54 or any(not 0 < entry.file_size <= MAX_JAR for entry in members):
                raise ValueError("The embedded Crazy Craft server mods changed.")
            if sum(files.values()) + sum(entry.file_size for entry in members) > MAX_TOTAL:
                raise ValueError("The server exceeds the download limit of 1.5 GiB.")
            for entry in members:
                with archive.open(entry) as source:
                    digest = hashlib.file_digest(source, "sha512").hexdigest()
                if digest in files:
                    raise ValueError("The pack contains a duplicate server mod.")
                with archive.open(entry) as source, (folder / (digest + ".jar")).open("xb") as target:
                    shutil.copyfileobj(source, target)
                files[digest] = entry.file_size


def _intact(target, encoded, manifest, launcher_size):
    """Compare against today's verified download, never the cached file list."""
    try:
        with prism._directory(target) as folder:
            if prism._read(folder, "profile.json", 128 * 1024)[0] != encoded:
                return False
            if manifest.get("clientOnly"):
                return True
            if not _component_ok(folder, "server.jar", manifest["launcher"], launcher_size):
                return False
            with prism._directory(target / "mods") as mods:
                return all(_component_ok(mods, digest + ".jar", digest, size)
                           for digest, size in manifest["files"].items())
    except (OSError, ValueError):
        return False


def _publish(root, folder, encoded, manifest, launcher_size):
    """Replace only the selected cache entry. Running worlds own separate copies."""
    revision = hashlib.sha256(encoded).hexdigest()
    profiles = root / "profiles"
    with prism._directory(profiles) as parent:
        def move(src, dst):
            os.rename(src, dst, src_dir_fd=parent, dst_dir_fd=parent)

        try:
            os.stat(revision, dir_fd=parent, follow_symlinks=False)
        except FileNotFoundError:
            move(folder.name, revision)
            return profile(root, revision)
        if _intact(profiles / revision, encoded, manifest, launcher_size):
            return profile(root, revision)

        # Move the old entry itself, including a broken link, without following it.
        # Keep it outside TemporaryDirectory so even a failed rollback preserves
        # the original. Hidden names never appear in the prepared-profile list.
        old = ".damaged-" + revision + "-" + secrets.token_hex(8)
        move(revision, old)
        installed = False
        try:
            move(folder.name, revision)
            installed = True
            return profile(root, revision)
        except Exception:
            if installed:
                move(revision, folder.name)
            move(old, revision)
            raise


def _prepare(root, project, version, update, expected=None):
    archive, meta = catalog.verified_pack(project, version, match_client=True)
    game, loader, mods = _plan(meta)
    key = forge_server.select(meta)
    label = key[1] if key else "Fabric " + loader
    if expected and (game, label) != expected:
        raise ValueError("The published pack differs from the installed Minecraft or loader version. Pick a release manually.")
    client_only = not mods
    title = (meta["title"] + " · " + meta["number"])[:180]
    update(title=title, version=game, loader=label,
           message="Matching Minecraft…" if client_only else "Checking required server mods…")
    profiles = root / "profiles"
    with prism._directory(profiles, create=True):
        pass
    if shutil.disk_usage(profiles).free < sum(size for _, size in mods.values()) + 512*1024**2:
        raise ValueError("Free more space on the PC before preparing this pack.")
    with tempfile.TemporaryDirectory(dir=profiles, prefix=".prepare-") as tmp:
        folder = Path(tmp)
        if not client_only:
            (folder / "mods").mkdir(mode=0o700)
        files = {}
        deadline = time.monotonic() + 900
        for i, (digest, (path, size)) in enumerate(mods.items(), 1):
            if time.monotonic() > deadline:
                raise ValueError("Preparation timed out. Check the connection and try again.")
            update(message=f"Verifying required server mods · {i} of {len(mods)}")
            if _download(folder / "mods", digest, path, size, forge=bool(key)):
                files[digest] = size
        if key == forge_server.LEGACY:
            update(message="Verifying embedded Crazy Craft server mods…")
            _crazy_mods(archive, folder / "mods", files)
        # Some releases mark client-only JARs as required on both sides. Only
        # a verified client descriptor returns False. Bad downloads still fail.
        if mods and not files:
            (folder / "mods").rmdir()
            client_only = True
        launcher = b""
        if not client_only:
            update(message="Verifying " + label + "…")
            launcher = forge_server.installer(key) if key else _launcher(game, loader)
            (folder / "server.jar").write_bytes(launcher)
        manifest = dict(title=title, version=game, loader=label, files=files,
                        project=project, release=version, pack=meta["sha512"],
                        launcher="" if client_only else hashlib.sha512(launcher).hexdigest())
        if client_only:
            manifest["clientOnly"] = True
        encoded = json.dumps(manifest, sort_keys=True, separators=(",", ":")).encode()
        (folder / "profile.json").write_bytes(encoded)
        return _publish(root, folder, encoded, manifest, len(launcher))


def _load(root, revision):
    if not isinstance(revision, str) or not REVISION.fullmatch(revision):
        raise ValueError("Choose a prepared server profile.")
    directory = root / "profiles" / revision
    try:
        with prism._directory(directory) as folder:
            raw, _ = prism._read(folder, "profile.json", 128*1024)
        if hashlib.sha256(raw).hexdigest() != revision:
            raise ValueError()
        meta = json.loads(raw)
        files = meta["files"]
        if meta.get("clientOnly") is True:
            if files != {} or meta["launcher"] != "":
                raise ValueError()
        elif ("clientOnly" in meta or not re.fullmatch("[a-f0-9]{128}", meta["launcher"])
              or not 0 < len(files) <= MAX_MODS):
            raise ValueError()
        forge = (meta["version"], meta["loader"]) in forge_server.PINS
        policy = forge_server.REVIEWED.get((meta.get("project"), meta.get("release")))
        if forge or policy:
            if (not policy or policy.key != (meta["version"], meta["loader"])
                    or meta.get("pack") != policy.digest or meta.get("clientOnly") or "custom" in meta):
                raise ValueError()
        if ((not forge and (not MC.fullmatch(meta["version"]) or not re.fullmatch("Fabric " + LOADER.pattern, meta["loader"])))
                or any(not re.fullmatch("[a-f0-9]{128}", key) or type(n) is not int or not 0 < n <= MAX_JAR
                       for key, n in files.items()) or sum(files.values()) > MAX_TOTAL):
            raise ValueError()
        return directory, meta
    except (OSError, ValueError, KeyError, AttributeError, TypeError):
        raise ValueError("The server profile is unavailable or changed. Prepare the pack again.") from None


def sync_code(meta):
    """Pin the original public pack for a separate Prism import on each PC."""
    if not isinstance(meta.get("pack"), str) or not re.fullmatch("[0-9a-f]{128}", meta["pack"]):
        raise ValueError("The pack receipt is missing. Prepare this release again.")
    if "custom" in meta:
        if not isinstance(meta["custom"], str) or not REVISION.fullmatch(meta["custom"]):
            raise ValueError("Choose a valid custom pack.")
        return "GH2." + meta["pack"]
    project, release = (catalog._id(meta.get(k)) for k in ("project", "release"))
    return ".".join(("GH1", project, release, meta["version"], meta["loader"].split()[-1], meta["pack"]))


def profile(root, revision):
    _, meta = _load(root, revision)
    count = len(meta["files"])
    if "custom" in meta:
        return dict(state="ready", title=meta["title"], version=meta["version"], loader=meta["loader"],
                    revision=revision, clientOnly=not count, custom=True,
                    message=f"{count} server mods. Send the attached pack file and code together. "
                            "The file only contains mod references. Local settings and worlds stay private.")
    if meta.get("clientOnly"):
        return dict(state="ready", title=meta["title"], version=meta["version"], loader=meta["loader"],
                    revision=revision, clientOnly=True,
                    message=f"Client pack. Players use {meta['loader']}. The server runs plain Minecraft "
                            f"{meta['version']} with no client mods. You can also join with plain Minecraft.")
    return dict(state="ready", title=meta["title"], version=meta["version"], loader=meta["loader"],
                revision=revision, message=f"{count} required server mod{'s' if count!=1 else ''} verified. "
                "Client and optional mods, overrides, scripts and custom configs are omitted. "
                "Packs that depend on them may not work. Review before starting." +
                (" Friends & Foes is a Fabric mod in this Forge release. It and its CTOV add-on are excluded."
                 if (meta.get("project"), meta.get("release")) == forge_server.MAGIC else ""))


def _copy(source, dest, name, expected, size):
    with os.fdopen(os.open(name, prism.READ_FLAGS, dir_fd=source), "rb") as origin:
        info = os.fstat(origin.fileno())
        if not prism._regular(info) or info.st_size != size:
            raise ValueError("A downloaded server component changed.")
        flags = os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW
        temporary = "." + secrets.token_hex(12) + ".part"
        fd = os.open(temporary, flags, 0o600, dir_fd=dest)
        try:
            with os.fdopen(fd, "w+b") as target:
                remaining = size
                while remaining:
                    chunk = origin.read(min(remaining, 128*1024))
                    if not chunk:
                        raise ValueError("A server download was truncated.")
                    target.write(chunk)
                    remaining -= len(chunk)
                target.seek(0)
                if hashlib.file_digest(target, "sha512").hexdigest() != expected:
                    raise ValueError("A staged server component failed verification.")
            os.link(temporary, name, src_dir_fd=dest, dst_dir_fd=dest, follow_symlinks=False)
        finally:
            os.unlink(temporary, dir_fd=dest)


def stage(root, revision, directory, runtime=None):
    """Populate a fresh session directory with only verified bytes. Never launch."""
    source, meta = _load(root, revision)
    if meta.get("clientOnly"):
        if __package__:
            from . import minecraft_versions
        else:
            import minecraft_versions
        minecraft_versions.install(root, meta["version"])
        minecraft_versions.stage(root, meta["version"], directory)
        return
    key = (meta["version"], meta["loader"])
    forge = key in forge_server.PINS
    try:
        with prism._directory(directory) as dest, prism._directory(source) as src:
            size = os.stat("server.jar", dir_fd=src, follow_symlinks=False).st_size
            if size > (forge_server.MAX if forge else 1024**2):
                raise ValueError("The server launcher changed.")
            _copy(src, dest, "server.jar", meta["launcher"], size)
            if forge:
                forge_server.install(directory, key, runtime=runtime)
            os.mkdir("mods", mode=0o700, dir_fd=dest)
            with prism._directory(source/"mods") as mods, prism._directory(directory/"mods") as out:
                for digest, size in meta["files"].items():
                    _copy(mods, out, digest+".jar", digest, size)
    except OSError:
        raise ValueError("Server profile files are missing or changed. Prepare the pack again.") from None


def _worker(root, job, project, version, expected=None):
    def update(**data):
        with LOCK:
            JOBS[job][1].update(data)
    try:
        update(**_prepare(root, project, version, update, expected))
    except ValueError as exc:
        update(state="failed", message=str(exc) if type(exc) is ValueError else "The pack metadata is invalid.")
    except Exception:
        update(state="failed", message="Could not verify the modpack files. Check the pack and available disk space.")


def handle(h, body):
    root = h.root
    if body is None:
        profiles = []
        try:
            with prism._directory(root / "profiles") as folder:
                names = sorted(os.listdir(folder))
        except FileNotFoundError:
            names = []
        except OSError:
            raise ValueError("Check the server profiles directory.") from None
        for name in names:
            if REVISION.fullmatch(name):
                try:
                    profiles.append(profile(root, name))
                except ValueError:
                    continue
        return dict(profiles=sorted(profiles, key=lambda p:p["title"].casefold()))
    if not isinstance(body, dict):
        raise ValueError("Choose a server operation.")
    action = body.get("action")
    if action == "prepare":
        project, version = catalog._id(body.get("project")), catalog._id(body.get("version"))
        job = secrets.token_hex(16)
        with LOCK:
            if any(state["state"] == "preparing" for _, state in JOBS.values()):
                raise ValueError("A pack is already being prepared. Check its progress first.")
            while len(JOBS) >= 60:
                JOBS.pop(next(iter(JOBS)))
            JOBS[job] = (root, dict(state="preparing", revision="", title="Modrinth pack",
                                   version="", loader="", message="Verifying the Modrinth pack…"))
        threading.Thread(target=_worker, args=(root,job,project,version,body.get("expected")), daemon=True).start()
        return dict(job=job)
    if action == "status":
        job = body.get("job")
        with LOCK:
            if not isinstance(job,str) or job not in JOBS or JOBS[job][0] != root:
                raise ValueError("This job is no longer available. Refresh the prepared profiles.")
            return JOBS[job][1].copy()
    if action == "request":
        rev, world, hours = body.get("revision"), body.get("world"), body.get("hours")
        if world not in ("new","creative","flat"):
            raise ValueError("Choose a new world.")
        settings = server_options.submitted(body)
        profile(root,rev)
        from access import OWNER
        return h.create(OWNER, dict(game="minecraft",modpack="catalog",mod_revision=rev,
                                      world=world,hours=hours,**settings))
    raise ValueError("Choose a server operation.")
