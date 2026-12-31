"""Owner-only Modrinth catalog. Verify an archive without installing or running it.

POST /api/catalog uses action search, versions, save or add. The service owns
authorization. Only the add action opens Prism's import UI on the host PC.
Server setup can call verified_pack(project, version) to get (Path, metadata).
"""
import base64
from concurrent.futures import ThreadPoolExecutor, wait
from functools import lru_cache
import hashlib
import http.client
import json
import os
from pathlib import Path
import re
import secrets
import stat
import subprocess
import threading
import time
from urllib.parse import unquote, urlencode, urlsplit
import zipfile
import zlib

if __package__:
    from . import prism
else:
    import prism

DOWNLOADS = Path.home() / "Downloads/Game Harbor"
API = "api.modrinth.com"
CDN = "cdn.modrinth.com"
AGENT = "GameHarbor/0.3 (Linux desktop modpack catalog)"
LOADERS = ("fabric", "forge", "neoforge", "quilt")
LIMIT = 12
MAX_PACK = 256 * 1024 * 1024
ID = re.compile(r"[A-Za-z0-9]{8}")
# Early Modrinth files used the numeric display version, e.g. 1.1.1%2B1.17.
# Only a plus may be percent-encoded in this component. IDs used in API calls
# and invitations remain exactly eight alphanumeric characters.
LEGACY_NUMBER = r"[0-9]{1,10}(?:[.][0-9]{1,10}){1,6}(?:(?:[+]|%2[Bb])[0-9]{1,10}(?:[.][0-9]{1,10}){0,6})?"
CDN_FILE = re.compile(r"https://cdn[.]modrinth[.]com/data/([A-Za-z0-9]{8})/versions/([A-Za-z0-9]{8}|"
                      + LEGACY_NUMBER + r")/([^/?#\\\s]+)")
ICONS = ThreadPoolExecutor(6, thread_name_prefix="catalog-icon")
DOWNLOAD = threading.Lock()


def _read(host, path, limit, *, sink=None, timeout=8, hashes=None, filters=None):
    """Use HTTPS directly. A redirect cannot select a new download host."""
    headers = {"User-Agent": AGENT, "Accept-Encoding": "identity"}
    body = None
    if hashes is not None:
        endpoint = "/v2/version_files" + ("" if filters is None else "/update")
        if (host != API or path != endpoint or sink is not None or not 1 <= len(hashes) <= 50
                or not all(re.fullmatch("[0-9a-f]{128}", value) for value in hashes)):
            raise ValueError("Invalid Modrinth checksum request.")
        headers["Content-Type"] = "application/json"
        body = json.dumps(dict(filters or {}, hashes=hashes, algorithm="sha512")).encode()
    conn = http.client.HTTPSConnection(host, timeout=timeout)
    deadline = time.monotonic() + (900 if sink else timeout)
    try:
        conn.request("POST" if body else "GET", path, body=body, headers=headers)
        response = conn.getresponse()
        if response.status == 429:
            raise ValueError("Modrinth is busy. Wait a minute and try again.")
        if response.status != 200:
            raise ValueError("Modrinth could not provide this item. Refresh and try again.")
        if response.length is not None and response.length > limit:
            raise ValueError("The Modrinth response exceeded the size limit.")
        result = bytearray()
        while chunk := response.read(min(limit+1, 128*1024)):
            limit -= len(chunk)
            if limit < 0 or time.monotonic() > deadline:
                raise ValueError("Modrinth transfer exceeded its size or time limit.")
            if sink:
                sink.write(chunk)
            else:
                result.extend(chunk)
        return bytes(result)
    except (http.client.HTTPException, OSError):
        raise ValueError("Could not reach Modrinth. Check the connection and try again.") from None
    finally:
        conn.close()


def _api(path, **params):
    query = "?" + urlencode(params) if params else ""
    try:
        return json.loads(_read(API, "/v2/" + path + query, 12*1024*1024))
    except (UnicodeError, json.JSONDecodeError, RecursionError):
        raise ValueError("Modrinth returned invalid catalog data.") from None


def _id(value):
    if not isinstance(value, str) or not ID.fullmatch(value):
        raise ValueError("Select a Modrinth project and version from the catalog.")
    return value


def _filters(body):
    loader, game = body.get("loader", ""), body.get("minecraft", "")
    if loader not in ("", *LOADERS):
        raise ValueError("Choose a supported mod loader.")
    if not isinstance(game, str) or not re.fullmatch(r"[0-9A-Za-z._+-]{0,40}", game):
        raise ValueError("Check the Minecraft version.")
    return loader, game


@lru_cache(maxsize=192)
def _icon(path):
    image = _read(CDN, path, 96*1024, timeout=2)
    if image[:4] == b"RIFF" and image[8:12] == b"WEBP":
        kind = "webp"
    elif image.startswith(b"\x89PNG\r\n\x1a\n"):
        kind = "png"
    elif image.startswith(b"\xff\xd8\xff"):
        kind = "jpeg"
    else:
        return ""
    return "data:image/" + kind + ";base64," + base64.b64encode(image).decode("ascii")


def _search(body):
    loader, game = _filters(body)
    query, offset = body.get("query", ""), body.get("offset", 0)
    if not isinstance(query, str) or len(query) > 120 or not query.isprintable():
        raise ValueError("Search with up to 120 characters.")
    if type(offset) is not int or not 0 <= offset <= 10000:
        raise ValueError("Choose a valid results page.")
    facets = [["project_type:modpack"]]
    if loader:
        facets.append(["categories:" + loader])
    if game:
        facets.append(["versions:" + game])
    page = _api("search", query=query.strip(), facets=json.dumps(facets), offset=offset,
                limit=LIMIT, index="relevance" if query.strip() else "downloads")
    results, icons = [], {}
    for hit in page["hits"][:LIMIT]:
        if hit.get("project_type") != "modpack" or (body.get("server") and hit.get("server_side") == "unsupported"):
            continue
        project = _id(hit["project_id"])
        item = dict(project=project, title=hit["title"], author=hit["author"],
                    description=hit["description"], downloads=hit["downloads"],
                    loaders=[v for v in LOADERS if v in hit["categories"]],
                    minecraft=hit.get("versions") or [], icon="",
                    url="https://modrinth.com/modpack/" + project)
        results.append(item)
        url = hit.get("icon_url") or ""
        if re.fullmatch(rf"https://cdn[.]modrinth[.]com/data/{project}/[A-Za-z0-9_-]+[.](?:webp|png|jpe?g)", url):
            icons[ICONS.submit(_icon, urlsplit(url).path)] = item
    if icons:
        done, pending = wait(icons, timeout=1.5)
        for future in pending:
            future.cancel()
        for future in done:
            if future.exception() is None:
                icons[future]["icon"] = future.result()
    return dict(results=results, total=page["total_hits"], offset=offset, limit=LIMIT)


def cdn_release(url, project, release, number):
    """Check the official URL against independently supplied release metadata."""
    match = CDN_FILE.fullmatch(url)
    if not match or match[1] != project or not ID.fullmatch(release):
        return None
    if match[2] == release or (re.fullmatch(LEGACY_NUMBER, match[2]) and unquote(match[2]) == number):
        return match
    return None


def _release(project, release):
    version = _id(release["id"])
    if release["project_id"] != project or release["status"] != "listed":
        raise ValueError("Choose a published version of this project.")
    files = [f for f in release["files"] if f.get("primary") is True and f["filename"].endswith(".mrpack")]
    if len(files) != 1:
        raise ValueError("This version has no primary Modrinth pack.")
    file = files[0]
    name, size, digest = file["filename"], file["size"], file["hashes"]["sha512"]
    url = file["url"]
    match = cdn_release(url, project, version, release["version_number"])
    if (not match or unquote(match[3], errors="strict") != name or not name.isprintable()
            or any(c in name for c in "/\\%") or not re.fullmatch("[0-9a-fA-F]{128}", digest)
            or type(size) is not int or not 0 < size <= MAX_PACK):
        raise ValueError("The pack URL, size or checksum is invalid.")
    return dict(project=project, version=version, number=release["version_number"],
                environment=release.get("environment", "unknown"),
                name=release["name"], type=release["version_type"], published=release["date_published"],
                minecraft=release["game_versions"], loaders=release["loaders"], size=size,
                sha512=digest.lower(), path=urlsplit(url).path)


def _review(entry):
    if __package__:
        from . import forge_server
    else:
        import forge_server
    policy = forge_server.reviewed(entry)
    if policy:
        entry["requires"] = policy.key[1]
        entry["reviewedTitle"] = policy.title
    elif (entry["project"], entry["version"]) in forge_server.REVIEWED:
        entry["unverified"] = True


def _versions(body):
    project = _id(body.get("project"))
    loader, game = _filters(body)
    params = dict(include_changelog="false")
    if loader:
        params["loaders"] = json.dumps([loader])
    if game:
        params["game_versions"] = json.dumps([game])
    entries = []
    for raw in _api("project/" + project + "/version", **params):
        try:
            entry = _release(project, raw)
        except (KeyError, TypeError, ValueError, AttributeError):
            continue
        if (not loader or loader in entry["loaders"]) and (not game or game in entry["minecraft"]):
            _review(entry)
            del entry["path"], entry["sha512"]
            entries.append(entry)
    entries.sort(key=lambda entry: entry["published"], reverse=True)
    return dict(versions=entries)


def _relative(path):
    return (isinstance(path, str) and path.isprintable() and "\\" not in path and ":" not in path
            and all(part not in ("", ".", "..") for part in path.split("/")))


def _manifest(stream, meta):
    """Inspect the index and paths only. Never extract or follow archive links."""
    with zipfile.ZipFile(stream) as archive:
        seen, total = set(), 0
        for item in archive.infolist():
            name = item.orig_filename.removesuffix("/")
            total += item.file_size
            kind = stat.S_IFMT(item.external_attr >> 16)
            if (not _relative(name) or name in seen or kind not in (0, stat.S_IFDIR, stat.S_IFREG)
                    or total > 2**30 or len(seen) >= 20000 or item.flag_bits & 1):
                raise ValueError("The modpack contains unsafe or oversized archive entries.")
            seen.add(name)
        if archive.getinfo("modrinth.index.json").file_size > 8*1024*1024:
            raise ValueError("The modpack index is too large.")
        index = json.loads(archive.read("modrinth.index.json").decode("utf-8"))
    if (index["formatVersion"] != 1 or index["game"] != "minecraft"
            or index["dependencies"]["minecraft"] not in meta["minecraft"]
            or not isinstance(index["files"], list) or len(index["files"]) > 10000):
        raise ValueError("The Modrinth pack index does not match this Minecraft version.")
    destinations = set()
    for entry in index["files"]:
        path = entry["path"]
        if (not _relative(path) or path in destinations or type(entry["fileSize"]) is not int
                or entry["fileSize"] < 0 or not re.fullmatch("[0-9a-fA-F]{128}", entry["hashes"]["sha512"])
                or not isinstance(entry["downloads"], list) or not entry["downloads"]):
            raise ValueError("The modpack has an invalid file entry.")
        destinations.add(path)
        for url in entry["downloads"]:
            target = urlsplit(url)
            if (target.scheme != "https" or target.netloc not in (CDN,"github.com","raw.githubusercontent.com","gitlab.com")
                    or not _relative(unquote(target.path[1:])) or "\\" in url):
                raise ValueError("The modpack references an unsupported download source.")
    return index


def _verify(stream, meta):
    stream.seek(0)
    info = os.fstat(stream.fileno())
    if (not prism._regular(info) or info.st_size != meta["size"]
            or hashlib.file_digest(stream, "sha512").hexdigest() != meta["sha512"]):
        raise ValueError("The pack failed verification. Check the file in Downloads/Game Harbor.")
    try:
        return _manifest(stream, meta)
    except (KeyError, UnicodeError, json.JSONDecodeError, RecursionError, TypeError, AttributeError,
            zipfile.BadZipFile, NotImplementedError, zlib.error):
        raise ValueError("This archive has an invalid Modrinth pack index.") from None


def quilt_candidate(meta):
    # Release tags are only a hint. Check the exact loader in the archive.
    return ("quilt" in meta["loaders"] and "1.21.1" in meta["minecraft"]
            and not meta.get("clientOnly") and meta.get("environment") not in
            ("singleplayer_only", "client_only", "client_only_server_optional"))


def verified_pack(project, version, *, server=True, match_client=False):
    """Resolve both IDs from Modrinth and recheck even an already saved file."""
    _id(project)
    _id(version)
    try:
        info = _api("project/" + project)
        if (info["project_type"] != "modpack" or info["id"] != project or info["status"] != "approved"):
            raise ValueError("Select a public Modrinth modpack.")
        meta = _release(project, _api("version/" + version))
        if meta["version"] != version:
            raise ValueError("Modrinth returned a different version.")
        meta["clientOnly"] = (info.get("server_side") == "unsupported" or
                              meta["environment"] in ("client_only", "client_only_server_optional"))
        _review(meta)
        if server and (not isinstance(meta["loaders"], list)
                       or not isinstance(meta["minecraft"], list)
                       or meta.get("unverified") or ("fabric" not in meta["loaders"] and not meta.get("requires")
                           and not quilt_candidate(meta))
                       or meta["environment"] == "singleplayer_only" or
                       (meta["clientOnly"] and not match_client)):
            raise ValueError("Choose a supported multiplayer Fabric, Quilt, Forge or NeoForge release.")
        meta["title"] = meta.get("reviewedTitle") or info["title"]
        path = meta.pop("path")
        slug = re.sub("[^A-Za-z0-9_-]+", "-", info["slug"])[:64]
        filename = meta["filename"] = f"{slug}-{project}-{version}.mrpack"
    except (TypeError, AttributeError, KeyError):
        raise ValueError("The selected release is incomplete. Choose another version.") from None

    if not DOWNLOAD.acquire(blocking=False):
        raise ValueError("A pack is downloading. Try again shortly.")
    try:
        with prism._directory(DOWNLOADS, create=True) as folder:
            try:
                saved = os.open(filename, prism.READ_FLAGS, dir_fd=folder)
            except FileNotFoundError:
                temp = "." + secrets.token_hex(16) + ".part"
                fd = os.open(temp, os.O_CREAT | os.O_EXCL | os.O_RDWR | os.O_NOFOLLOW, 0o600, dir_fd=folder)
                try:
                    with os.fdopen(fd, "w+b") as stream:
                        _read(CDN, path, meta["size"], sink=stream, timeout=15)
                        meta["index"] = _verify(stream, meta)
                    os.link(temp, filename, src_dir_fd=folder, dst_dir_fd=folder, follow_symlinks=False)
                finally:
                    os.unlink(temp, dir_fd=folder)
            else:
                with os.fdopen(saved, "rb") as stream:
                    meta["index"] = _verify(stream, meta)
        return DOWNLOADS / filename, meta
    except OSError:
        raise ValueError("Check the Downloads/Game Harbor folder and available disk space.") from None
    finally:
        DOWNLOAD.release()


def handle(body):
    if not isinstance(body, dict):
        raise ValueError("Choose a catalog action.")
    action = body.get("action")
    try:
        if action == "search":
            return _search(body)
        if action == "versions":
            return _versions(body)
    except (KeyError, TypeError, AttributeError):
        raise ValueError("Modrinth returned incomplete catalog data.") from None
    if action not in ("add", "save"):
        raise ValueError("Choose a catalog action.")
    path, meta = verified_pack(body.get("project"), body.get("version"), server=False)
    message = "Verified and saved in Downloads/Game Harbor."
    if action == "add":
        try:
            subprocess.run(["/usr/bin/systemd-run", "--user", "--collect", "--quiet", "--service-type=exec",
                            "--", "/usr/bin/prismlauncher", "-I", str(path)],
                           check=True, timeout=6, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        except (OSError, subprocess.SubprocessError):
            raise ValueError("Saved in Downloads/Game Harbor. Open the .mrpack in Prism Launcher on the PC.") from None
        message = "Confirm the import in Prism Launcher on the PC. Minecraft will stay closed."
    return dict(message=message, filename=meta["filename"])
