"""Owner-selected mod metadata and bounded CDN transfers.

Only resolve() supplies download records. The installer must verify the staged
bytes against their expected hashes before inspecting or publishing the JAR.
"""
from datetime import datetime
import http.client
import json
import os
import re
import time
from urllib.parse import quote, unquote, urlencode, urlsplit

if __package__:
    from . import catalog, custom_packs, runtimes
else:
    import catalog
    import custom_packs
    import runtimes

_KEY = os.environ.pop("GAME_HARBOR_CURSEFORGE_KEY", "").strip()
_CF_API = "api.curseforge.com"
_CF_CDN = "edge.forgecdn.net"
_CF_SITE = "https://www.curseforge.com/minecraft/"
_MR_SITE = "https://modrinth.com/mod/"
_TYPES = ("release", "beta", "alpha")
LOADERS = dict(fabric=["fabric"], quilt=["quilt", "fabric"], forge=["forge"], neoforge=["neoforge"])
_CF_LOADERS = dict(fabric=("Fabric", 4), quilt=("Quilt", 5), forge=("Forge", 1), neoforge=("NeoForge", 6))
_BROWSER = "Open CurseForge in your browser and choose a file for this loader and Minecraft version."
_INVALID = "Choose a published mod for this loader and Minecraft version."
_BAD = (KeyError, TypeError, IndexError, AttributeError, ValueError, OverflowError)


class _BrowserOnly(ValueError):
    """The official API is unavailable. Offer its public site without using mirrors."""


def _cf_read(host, path, limit, sink=None, *, fingerprints=None):
    """Only official API and authenticated edge requests. Never follow redirects."""
    if not _KEY or not _KEY.isascii() or not _KEY.isprintable():
        raise _BrowserOnly(_BROWSER)
    headers = {"User-Agent": catalog.AGENT, "Accept-Encoding": "identity", "x-api-key": _KEY}
    body = None
    if fingerprints is not None:
        if (host != _CF_API or path != "/v1/fingerprints/432" or sink is not None
                or not 1 <= len(fingerprints) <= 50
                or not all(type(n) is int and 0 <= n < 2**32 for n in fingerprints)):
            raise ValueError("Invalid CurseForge fingerprint request.")
        headers["Content-Type"] = headers["Accept"] = "application/json"
        body = json.dumps(dict(fingerprints=fingerprints)).encode()
    elif host == _CF_API and sink is None and path.startswith("/v1/mods/"):
        headers["Accept"] = "application/json"
    elif host != _CF_CDN or sink is None or not path.startswith("/files/"):
        raise ValueError(_BROWSER)
    conn = http.client.HTTPSConnection(host, timeout=10)
    try:
        deadline = time.monotonic() + (900 if sink else 12)
        conn.request("POST" if body else "GET", path, body=body, headers=headers)
        response = conn.getresponse()
        if response.status != 200 or (response.length is not None and response.length > limit):
            raise _BrowserOnly(_BROWSER)
        raw = bytearray()
        while chunk := response.read1(min(128 * 1024, limit + 1)):
            limit -= len(chunk)
            if limit < 0 or time.monotonic() > deadline:
                raise _BrowserOnly(_BROWSER)
            if sink is None:
                raw.extend(chunk)
            else:
                sink.write(chunk)
        if body and headers["x-api-key"].encode() in raw:
            raise _BrowserOnly(_BROWSER)
        return raw
    except (OSError, http.client.HTTPException, UnicodeError):
        raise _BrowserOnly(_BROWSER) from None
    finally:
        conn.close()


def _cf(path, **params):
    query = "?" + urlencode(params) if params else ""
    raw = _cf_read(_CF_API, "/v1/mods/" + path + query, 8 * 1024**2)
    try:
        if _KEY and _KEY.encode() in raw:
            raise ValueError
        return json.loads(raw)["data"]
    except (ValueError, TypeError, KeyError, RecursionError):
        raise _BrowserOnly(_BROWSER) from None


def _provider(source, game):
    if source not in ("modrinth", "curseforge") or not isinstance(game, str) or not runtimes.MC.fullmatch(game):
        raise ValueError("Choose Modrinth or CurseForge and a supported Minecraft version.")


def _id(source, value):
    if source == "modrinth":
        return catalog._id(value)
    if (isinstance(value, str) and re.fullmatch("[1-9][0-9]{0,9}", value) and int(value) < 2**31):
        return value
    raise ValueError("Choose a CurseForge project and file from the catalog.")


def _cf_id(value):
    if type(value) is not int:
        raise ValueError(_INVALID)
    return _id("curseforge", str(value))


def _text(s, limit=128):
    if not isinstance(s, str):
        raise ValueError(_INVALID)
    return " ".join(s.split())[:limit]


def _contains(items, key):
    return isinstance(items, list) and key in items


def _project(source, info, search=False):
    if source == "modrinth":
        if info["project_type"] != "mod" or (not search and info["status"] != "approved"):
            raise ValueError(_INVALID)
        project = _id(source, info["project_id" if search else "id"])
        title, slug = _text(info["title"]), info["slug"]
        if not re.fullmatch(r"[A-Za-z0-9_-]{1,100}", slug):
            raise ValueError(_INVALID)
        url = _MR_SITE + project
    else:
        if (info["gameId"] != 432 or info["classId"] != 6 or info["status"] != 4
                or info["isAvailable"] is not True):
            raise ValueError(_INVALID)
        project = _cf_id(info["id"])
        title, slug = _text(info["name"]), info["slug"]
        if not re.fullmatch("[a-z0-9-]{1,100}", slug):
            raise ValueError(_INVALID)
        url = _CF_SITE + "mc-mods/" + slug
    if not title:
        raise ValueError(_INVALID)
    return dict(project=project, title=title, url=url, source=source, slug=slug)


def search(source, game, query):
    _provider(source, game)
    if not isinstance(query, str) or not query.isprintable():
        raise ValueError("Enter a mod name or leave the search empty.")
    query = query.strip()[:60]
    results = []
    if source == "modrinth":
        url = "https://modrinth.com/mods?" + urlencode(dict(q=query, v=game, g="categories:fabric"))
        facets = [["project_type:mod"], ["categories:fabric"], ["versions:" + game]]
        page = catalog._api("search", query=query, facets=json.dumps(facets), limit=catalog.LIMIT,
                            index="relevance" if query else "downloads")
        hits = page.get("hits") if isinstance(page, dict) else None
    else:
        url = _CF_SITE + "search?" + urlencode({"class": "mc-mods", "version": game,
                                              "gameVersionTypeId": 4, "search": query})
        try:
            sort = {} if query else dict(sortField=2, sortOrder="desc")
            hits = _cf("search", gameId=432, classId=6, gameVersion=game, modLoaderType=4,
                       searchFilter=query, pageSize=catalog.LIMIT, **sort)
        except _BrowserOnly:
            return dict(results=[], url=url, message=_BROWSER)
    if not isinstance(hits, list):
        raise ValueError("The catalog could not load these results.")
    for hit in hits[:catalog.LIMIT]:
        try:
            item = _project(source, hit, True)
            if source == "modrinth":
                if not _contains(hit["categories"], "fabric") or not _contains(hit["versions"], game):
                    continue
                author, description = hit["author"], hit["description"]
            else:
                author, description = ", ".join(a["name"] for a in hit["authors"][:3]), hit["summary"]
            results.append(dict(project=item["project"], title=item["title"], url=item["url"],
                                author=_text(author), description=_text(description, 300)))
        except _BAD:
            continue
    return dict(results=results, url=url, message="")


def _cdn(source, project, release, name, url, number=None):
    """Bind provider, file ID and decoded basename. Never guess a missing URL."""
    if not isinstance(name, str) or not custom_packs._safe(name) or not isinstance(url, str):
        return ""
    if source == "modrinth":
        match = catalog.cdn_release(url, project, release, number)
        if not match:
            return ""
        prefix = url[:match.start(3)]
    else:
        match = re.fullmatch(r"https://([a-z.]+)/files/([0-9]{1,7})/([0-9]{1,3})/([^/?#\\]+)", url)
        if (not match or match[1] != _CF_CDN
                or (int(match[2]), int(match[3])) != divmod(int(release), 1000)):
            return ""
        prefix = url[:match.start(4)]
    try:
        if unquote(url[len(prefix):], errors="strict") != name:
            return ""
    except UnicodeError:
        return ""
    return prefix + quote(name, safe="")


def _matches(info, row, game, loader):
    if info["source"] == "modrinth":
        return (row["project_id"] == info["project"] and row["status"] == "listed"
                and any(_contains(row["loaders"], family) for family in LOADERS[loader])
                and _contains(row["game_versions"], game))
    return (_cf_id(row["modId"]) == info["project"] and row["gameId"] == 432
            and row["isAvailable"] is True and row["fileStatus"] in (4, 10)
            and not row.get("isEarlyAccessContent") and not row.get("isServerPack")
            and _contains(row["gameVersions"], game)
            and any(_contains(row["gameVersions"], _CF_LOADERS[family][0]) for family in LOADERS[loader]))


def _side(project, version):
    env = version.get("environment")
    if env in ("singleplayer_only", "client_only", "client_only_server_optional"):
        return "client"
    if env in ("server_only", "server_only_client_optional", "dedicated_server_only"):
        return "server"
    if project.get("server_side") == "unsupported":
        return "client"
    if project.get("client_side") == "unsupported":
        return "server"
    return "both"


def _record(info, raw, row, game, loader):
    """One release, one exact game version and one primary JAR."""
    if not _matches(info, row, game, loader):
        raise ValueError(_INVALID)
    source, project = info["source"], info["project"]
    if source == "modrinth":
        release = _id(source, row["id"])
        files = row["files"]
        if not isinstance(files, list) or any(type(f.get("primary")) is not bool for f in files):
            raise ValueError(_INVALID)
        # The Modrinth v2 specification uses the first file if no primary is flagged.
        primary, = [f for f in files if f["primary"]] or files[:1]
        filename, size = primary["filename"], primary["size"]
        sha1, sha512 = primary["hashes"]["sha1"].lower(), primary["hashes"]["sha512"].lower()
        if not re.fullmatch("[a-f0-9]{40}", sha1) or not re.fullmatch("[a-f0-9]{128}", sha512):
            raise ValueError(_INVALID)
        address = _cdn(source, project, release, filename, primary["url"], row["version_number"])
        if not address:
            # Unsupported older display versions remain manual only.
            number = row["version_number"]
            if not re.fullmatch("[A-Za-z0-9_+-][A-Za-z0-9_.+-]{0,99}", number):
                raise ValueError(_INVALID)
            prefix = f"https://{catalog.CDN}/data/{project}/versions/{quote(number, safe='')}/"
            leaf = primary["url"].removeprefix(prefix)
            if (not primary["url"].startswith(prefix) or not custom_packs._safe(filename)
                    or not re.fullmatch(r"[^/?#\\\s]+", leaf)
                    or unquote(leaf, errors="strict") != filename):
                raise ValueError(_INVALID)
        url = info["url"] + "/version/" + release
        name, number = _text(row["name"]), _text(row["version_number"])
        kind, published, side = row["version_type"], row["date_published"], _side(raw, row)
    else:
        release = _cf_id(row["id"])
        filename, size = row["fileName"], row["fileLength"]
        hashes = [h.get("value") for h in row.get("hashes") or [] if h.get("algo") == 1]
        sha1 = (hashes[0].lower() if len(hashes) == 1 and isinstance(hashes[0], str)
                and re.fullmatch("[0-9a-fA-F]{40}", hashes[0]) else "")
        sha512 = address = ""
        if raw.get("allowModDistribution") is True and sha1:
            address = _cdn(source, project, release, filename, row.get("downloadUrl"))
        url = info["url"] + "/files/" + release
        name = number = _text(row["displayName"])
        level = row["releaseType"]
        if type(level) is not int or not 1 <= level <= 3:
            raise ValueError(_INVALID)
        kind, published, side = _TYPES[level-1], row["fileDate"], "both"
    if (kind not in _TYPES or type(size) is not int or not 0 < size <= runtimes.MAX_JAR
            or not custom_packs._safe(filename) or not isinstance(published, str)
            or len(published) > 48 or datetime.fromisoformat(published).tzinfo is None):
        raise ValueError(_INVALID)
    return dict(info, release=release, name=name, number=number, type=kind, published=published,
                url=url, file=filename, size=size, sha1=sha1, sha512=sha512, side=side,
                download=address, manual=not address)


def _metadata(source, project):
    raw = catalog._api("project/" + project) if source == "modrinth" else _cf(project)
    try:
        info = _project(source, raw)
        if info["project"] != project:
            raise ValueError
        return info, raw
    except _BAD:
        raise ValueError(_INVALID) from None


def versions(source, game, project, loader="fabric"):
    _provider(source, game)
    _id(source, project)
    if loader not in LOADERS:
        raise ValueError(_INVALID)
    try:
        info, raw = _metadata(source, project)
        if source == "modrinth":
            rows = catalog._api("project/" + project + "/version", loaders=json.dumps(LOADERS[loader]),
                                game_versions=json.dumps([game]), include_changelog="false")
        else:
            rows = []
            for family in LOADERS[loader]:
                page = _cf(project + "/files", gameVersion=game, modLoaderType=_CF_LOADERS[family][1], pageSize=50)
                if not isinstance(page, list):
                    raise ValueError(_INVALID)
                rows.extend(page)
    except _BrowserOnly:
        return dict(versions=[], message=_BROWSER, url=_CF_SITE + "search?class=mc-mods")
    if not isinstance(rows, list):
        raise ValueError(_INVALID)
    found, seen = [], set()
    for row in rows:
        try:
            item = _record(info, raw, row, game, loader)
            # CurseForge can list the same file under both Quilt and Fabric.
            if source == "curseforge" and item["release"] in seen:
                continue
            seen.add(item["release"])
            found.append({k: item[k] for k in ("release", "name", "number", "type", "published", "url", "manual")})
        except _BAD:
            continue
    found.sort(key=lambda item: datetime.fromisoformat(item["published"]), reverse=True)
    return dict(versions=found[:50])


def _relations(source, row):
    entries = row["dependencies"]
    if not isinstance(entries, list) or len(entries) > 500:
        raise ValueError(_INVALID)
    result, conflicts, missing = [], [], set()
    for dep in entries:
        if source == "modrinth":
            incompatible = dep["dependency_type"] == "incompatible"
            if not incompatible and dep["dependency_type"] != "required":
                continue
            release = _id(source, dep["version_id"]) if dep.get("version_id") is not None else ""
            if incompatible and not release and dep.get("project_id") is None:
                continue  # File-only references cannot identify a provider project.
            if release and dep.get("project_id") is None:
                project = ""
                if not incompatible:
                    missing.add(release)
            else:
                project = _id(source, dep["project_id"])
        else:
            incompatible = dep["relationType"] == 5
            if not incompatible and dep["relationType"] != 3:
                continue
            project, release = _cf_id(dep["modId"]), ""
        target = conflicts if incompatible else result
        target.append(dict(project=project, release=release))
    if missing:
        # Resolve nullable project IDs in one request. The installer then
        # revalidates the full matching release when following each dependency.
        if len(missing) > 20:
            raise ValueError(_INVALID)
        rows = catalog._api("versions", ids=json.dumps(sorted(missing)))
        projects = {_id(source, v["id"]): _id(source, v["project_id"]) for v in rows}
        if len(rows) != len(missing) or projects.keys() != missing:
            raise ValueError(_INVALID)
        for dep in result:
            if not dep["project"]:
                dep["project"] = projects[dep["release"]]
    return result, conflicts


def resolve(source, game, project, release, loader="fabric"):
    _provider(source, game)
    _id(source, project)
    _id(source, release)
    if loader not in LOADERS:
        raise ValueError(_INVALID)
    info, raw = _metadata(source, project)
    row = catalog._api("version/" + release) if source == "modrinth" else _cf(project + "/files/" + release)
    try:
        item = _record(info, raw, row, game, loader)
        if item["release"] != release:
            raise ValueError
        item["dependencies"], item["conflicts"] = _relations(source, row)
        return item
    except _BAD:
        raise ValueError(_INVALID) from None


class _Transfer:
    def __init__(self, sink, size):
        self.sink, self.remaining = sink, size

    def write(self, chunk):
        if len(chunk) > self.remaining or self.sink.write(chunk) != len(chunk):
            raise ValueError("The mod could not be saved in full.")
        self.remaining -= len(chunk)


def download_target(item):
    """Validate the current approval before either a cache lookup or a transfer."""
    if not isinstance(item, dict) or item.get("manual") is not False:
        raise ValueError("Use the official project page to get this file.")
    source = item.get("source")
    if source not in ("modrinth", "curseforge"):
        raise ValueError(_INVALID)
    project, release = _id(source, item.get("project")), _id(source, item.get("release"))
    url = _cdn(source, project, release, item.get("file"), item.get("download"), item.get("number"))
    size = item.get("size")
    if (not url or url != item["download"] or type(size) is not int or not 0 < size <= runtimes.MAX_JAR
            or not isinstance(item.get("sha1"), str) or not re.fullmatch("[a-f0-9]{40}", item["sha1"])
            or source == "modrinth" and (not isinstance(item.get("sha512"), str)
                                         or not re.fullmatch("[a-f0-9]{128}", item["sha512"]))):
        raise ValueError(_INVALID)
    return urlsplit(url)


def download(item, sink):
    """Stream a resolved record only to the installer's temporary file."""
    target = download_target(item)
    size = item["size"]
    transfer = _Transfer(sink, size)
    if item["source"] == "modrinth":
        catalog._read(catalog.CDN, target.path, size, sink=transfer, timeout=15)
    else:
        _cf_read(target.hostname, target.path, size, sink=transfer)
    if transfer.remaining:
        raise ValueError("The download was incomplete. Open the official page or try again.")
