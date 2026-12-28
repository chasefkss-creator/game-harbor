"""Mojang release discovery, owner-requested download and offline staging."""
from contextlib import contextmanager
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import threading
import time

if __package__:
    from . import catalog, prism, runtimes
else:
    import catalog, prism, runtimes

META = "piston-meta.mojang.com"
DATA = "piston-data.mojang.com"
INDEX = "/mc/game/version_manifest_v2.json"
CACHE = "minecraft-versions"
MAX_JAR = 128 * 1024**2
MAX_JSON = 2 * 1024**2
TTL = 6 * 3600
INSTALL = threading.Lock()
VERIFIED = {}
INVALID = (ValueError, KeyError, TypeError, AttributeError, RecursionError)


def _version(value):
    if not isinstance(value, str) or not runtimes.MC.fullmatch(value):
        raise ValueError("Choose a supported stable Minecraft release.")
    return value


def _newest(items):
    return sorted(items, key=lambda name: tuple(map(int, name.split("."))), reverse=True)


def _read(host, path, limit, sink=None):
    # catalog._read uses direct HTTPS, no redirects, and a bounded transfer.
    # Callers construct all paths locally. No received URL is ever followed.
    try:
        return catalog._read(host, path, limit, sink=sink, timeout=15)
    except ValueError:
        raise ValueError("Could not download from Mojang. Check the connection and try again.") from None


@contextmanager
def _publish(folder, name):
    temp = "." + secrets.token_hex(16) + ".part"
    fd = os.open(temp, os.O_RDWR | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o600, dir_fd=folder)
    try:
        with os.fdopen(fd, "w+b") as f:
            yield f
            f.flush()
            os.fsync(f.fileno())
        os.replace(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
    finally:
        try:
            os.unlink(temp, dir_fd=folder)
        except FileNotFoundError:
            pass


def _metadata_path(version, digest):
    if not isinstance(digest, str) or not re.fullmatch("[0-9a-f]{40}", digest):
        raise ValueError()
    return f"/v1/packages/{digest}/{version}.json"


def _parse_index(raw):
    result = {}
    try:
        for entry in json.loads(raw)["versions"]:
            version = entry["id"]
            if entry["type"] != "release" or not runtimes.MC.fullmatch(version):
                continue
            expected = "https://" + META + _metadata_path(version, entry["sha1"])
            if entry["url"] != expected or version in result:
                raise ValueError()
            result[version] = entry["sha1"]
        if not result:
            raise ValueError()
    except INVALID:
        raise ValueError("Mojang’s Minecraft release list could not be verified.") from None
    return result


def _index(root):
    with prism._directory(Path(root) / CACHE, create=True) as folder:
        try:
            raw, info = prism._read(folder, "manifest.json", MAX_JSON)
            old = _parse_index(raw)
            if 0 <= time.time() - info.st_mtime < TTL:
                return old
        except (OSError, ValueError):
            old = None
        try:
            raw = _read(META, INDEX, MAX_JSON)
        except ValueError:
            if old:
                return old
            raise
        result = _parse_index(raw)
        with _publish(folder, "manifest.json") as out:
            out.write(raw)
        return result


def releases(root):
    """Stable supported versions, newest first. Use the previous list when offline."""
    try:
        return _newest(_index(root))
    except OSError:
        raise ValueError("The Minecraft release cache is unavailable.") from None


def _server(root, version):
    digest = _index(root).get(version)
    if not digest:
        raise ValueError("Choose a stable Minecraft version from Mojang’s release list.")
    raw = _read(META, _metadata_path(version, digest), MAX_JSON)
    try:
        # Mojang publishes SHA-1 for both the descriptor and the server download.
        if hashlib.sha1(raw).hexdigest() != digest:
            raise ValueError()
        details = json.loads(raw)
        major = details["javaVersion"]["majorVersion"]
        server = details["downloads"]["server"]
        size, sha1 = server["size"], server["sha1"]
        if (details["id"] != version or details["type"] != "release"
                or type(major) is not int or not 1 <= major <= (27 if version.startswith("26.") else 21)
                or type(size) is not int or not 0 < size <= MAX_JAR
                or not re.fullmatch("[0-9a-f]{40}", sha1)
                or server["url"] != f"https://{DATA}/v1/objects/{sha1}/server.jar"):
            raise ValueError()
        return size, sha1
    except INVALID:
        raise ValueError("Mojang’s Minecraft server metadata could not be verified.") from None


def _receipt(folder, version):
    try:
        data = json.loads(prism._read(folder, "verified.json", 1024)[0])
        size, digest = data["size"], data["sha512"]
        if (data["version"] != version or type(size) is not int or not 0 < size <= MAX_JAR
                or not re.fullmatch("[0-9a-f]{128}", digest)):
            raise ValueError()
        return size, digest
    except INVALID:
        raise ValueError("The Minecraft download record changed. Download the version again.") from None


def _valid(folder, version):
    try:
        size, expected = _receipt(folder, version)
        with os.fdopen(os.open("server.jar", prism.READ_FLAGS, dir_fd=folder), "rb") as jar:
            st = os.fstat(jar.fileno())
            if not prism._regular(st) or st.st_size != size:
                return False
            # Status polls need not rehash unchanged 60 MB files. Staging
            # independently hashes the bytes copied into the new session.
            key = (st.st_dev, prism._token(version, st), expected)
            if VERIFIED.get(version) != key:
                if hashlib.file_digest(jar, "sha512").hexdigest() != expected:
                    return False
                VERIFIED[version] = key
        return True
    except (OSError, ValueError):
        return False


def cached(root):
    """Only complete, verified downloads. Never call the network here."""
    cache = Path(root) / CACHE
    found = []
    try:
        with prism._directory(cache) as folder:
            names = os.listdir(folder)
    except (OSError, ValueError):
        return []
    for name in names:
        if runtimes.MC.fullmatch(name):
            try:
                with prism._directory(cache / name) as folder:
                    if _valid(folder, name):
                        found.append(name)
            except (OSError, ValueError):
                continue
    return _newest(found)


def install(root, version):
    """Download only Mojang's server JAR. No launch, EULA or world changes."""
    path = Path(root) / CACHE / _version(version)
    try:
        with INSTALL, prism._directory(path, create=True) as folder:
            if _valid(folder, version):
                return path / "server.jar"
            size, sha1 = _server(root, version)
            with _publish(folder, "server.jar") as jar:
                _read(DATA, f"/v1/objects/{sha1}/server.jar", size, sink=jar)
                if jar.tell() != size:
                    raise ValueError("The Minecraft server download has the wrong size.")
                jar.seek(0)
                if hashlib.file_digest(jar, "sha1").hexdigest() != sha1:
                    raise ValueError("The Minecraft server download failed Mojang’s checksum.")
                jar.seek(0)
                digest = hashlib.file_digest(jar, "sha512").hexdigest()
            with _publish(folder, "verified.json") as receipt:
                receipt.write(json.dumps(dict(version=version, size=size, sha512=digest)).encode())
            return path / "server.jar"
    except OSError:
        raise ValueError("Could not save the Minecraft download. Check free space and cache access.") from None


def stage(root, version, directory):
    """Copy and verify offline. Never overwrite an existing session file."""
    source = Path(root) / CACHE / _version(version)
    dest = Path(directory)
    try:
        with prism._directory(source) as src, prism._directory(dest, create=True) as out:
            size, digest = _receipt(src, version)
            runtimes._copy(src, out, "server.jar", digest, size)
        return dest / "server.jar"
    except OSError:
        raise ValueError("Minecraft files are missing or the session directory is not empty.") from None
