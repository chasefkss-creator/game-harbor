"""Owner-initiated Modrinth ZIP downloads. Never unpack or modify a profile."""
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import threading
from urllib.parse import unquote

import zipfile
import custom_packs
import catalog
import prism

DOWNLOADS = Path.home().resolve() / "Downloads"
LOCK = threading.Lock()
LOADERS = {"resourcepack": ("minecraft",), "shader": ("iris", "optifine", "canvas", "vanilla", "vanilla-shader"),
           "datapack": ("datapack",)}
LIMIT = 128 << 20


def release(project, kind, game):
    rows = catalog._api("project/" + project + "/version", game_versions=json.dumps([game]), include_changelog="false")
    for v in sorted(rows, key=lambda r: r["date_published"], reverse=True):
        if (v["project_id"] != project or v["status"] != "listed" or v["version_type"] != "release"
                or game not in v["game_versions"] or not set(LOADERS[kind]).intersection(v["loaders"])):
            continue
        files = [f for f in v["files"] if f["primary"]]
        if len(files) != 1:
            continue
        f = files[0]
        version = catalog._id(v["id"])
        link = catalog.cdn_release(f["url"], project, version, v["version_number"])
        sha = f["hashes"]["sha512"].lower()
        if (not link or unquote(link[3]) != f["filename"] or not f["filename"].lower().endswith(".zip")
                or any(c in f["filename"] for c in "/\\%\x00") or not re.fullmatch("[a-f0-9]{128}", sha)
                or type(f["size"]) is not int or not 0 < f["size"] <= LIMIT):
            continue
        return dict(file=f["filename"], version=version, size=f["size"], sha=sha, loaders=v["loaders"]), link[0]
    raise ValueError("No compatible stable primary ZIP under 128 MiB. Check this project in Prism.")


def save(folder, meta, url, dest):
    temp = ".harbor-" + secrets.token_hex(12) + ".part"
    fd = os.open(temp, os.O_RDWR | os.O_CREAT | os.O_EXCL, 0o600, dir_fd=folder)
    try:
        with os.fdopen(fd, "w+b") as stream:
            catalog._read(catalog.CDN, url[len("https://" + catalog.CDN):], meta["size"], sink=stream)
            size = stream.tell()
            stream.seek(0)
            if (size != meta["size"] or stream.read(4) != b"PK\x03\x04"):
                raise ValueError("The download was incomplete or not a ZIP.")
            stream.seek(0)
            if hashlib.file_digest(stream, "sha512").hexdigest() != meta["sha"]:
                raise ValueError("Checksum mismatch. The download was discarded.")
            try:
                with zipfile.ZipFile(custom_packs._JarReader(stream)) as archive:
                    if not archive.filelist:
                        raise ValueError
            except (ValueError, zipfile.BadZipFile, NotImplementedError):
                raise ValueError("Invalid or oversized ZIP directory. The download was discarded.") from None
        os.link(temp, dest, src_dir_fd=folder, dst_dir_fd=folder)
    finally:
        os.unlink(temp, dir_fd=folder)


def handle(body):
    kind, game = body.get("section"), body.get("game")
    if (not isinstance(kind, str) or kind not in LOADERS or not isinstance(game, str)
            or not re.fullmatch("[A-Za-z0-9._+-]{1,40}", game) or body.get("confirm") is not True):
        raise ValueError("Choose a content type and Minecraft version.")
    if not LOCK.acquire(blocking=False):
        raise ValueError("Wait for the current resource request to finish.")
    try:
        if body["action"] == "assetsearch":
            query = body.get("name")
            if not isinstance(query, str) or len(query) > 100 or not query.isprintable():
                raise ValueError("Use a shorter search.")
            facets = [["project_type:" + kind], ["versions:" + game]]
            rows = catalog._api("search", facets=json.dumps(facets), query=query.strip(), limit=10)["hits"]
            return dict(hits=[dict(project=catalog._id(r["project_id"]), title=r["title"][:100],
                                   author=r["author"][:80]) for r in rows[:10]])
        project = catalog._id(body.get("project"))
        meta, url = release(project, kind, game)
        if body["action"] == "assetreview":
            return meta
        if meta["sha"] != body.get("plan") or meta["version"] != body.get("release"):
            raise ValueError("Release changed. Review again.")
        dest = f'{kind}-{project}-{meta["version"]}.zip'
        with prism._directory(DOWNLOADS, create=True) as folder:
            save(folder, meta, url, dest)
        return dict(saved=dest)
    except FileExistsError:
        raise ValueError("That file already exists in Downloads. Nothing was replaced.") from None
    except (OSError, KeyError, AttributeError, TypeError, IndexError):
        raise ValueError("Check Modrinth and your Downloads folder, then retry.") from None
    finally:
        LOCK.release()
