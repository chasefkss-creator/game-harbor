"""Owner-only pack browsing and server preparation. Preparation and launching are separate decisions.

The host route must authorize the local owner before calling handle(). A Modrinth
version ID selects the download. Only a verified local revision can start a world.
"""
import itertools
import os
import re

from access import OWNER
import catalog
import client_packs
import forge_server
import prism
import runtimes

_FIELDS = {"search": {"query"}, "versions": {"project"}, "download": {"project", "version"}, "prepare": {"project", "version"},
           "installed": set(), "prepare_installed": {"id"}, "status": {"job"}, "start": {"revision"}}


def _catalog(body):
    data = catalog.handle(body)
    if body["action"] == "search":
        if not data["results"] and (body.get("loader") or body.get("minecraft")):
            data = catalog.handle(dict(action="search", query=body["query"]))
            data["broadened"] = True
        return data

    # Metadata is only a hint. Preparation still checks the actual archive.
    for release in data["versions"]:
        if not isinstance(release["loaders"], list) or not isinstance(release["minecraft"], list):
            raise ValueError("Modrinth returned incomplete release information.")
        if release["environment"] == "singleplayer_only":
            reason = "This release is for single-player games only."
        elif release.get("unverified"):
            reason = "This file no longer matches the reviewed release."
        elif "fabric" not in release["loaders"]:
            if catalog.quilt_candidate(release):
                reason = ""
            elif "quilt" in release["loaders"] and not release.get("requires"):
                reason = "Quilt hosting requires a multiplayer pack for Minecraft 1.21.1 with Quilt Loader 0.27.1."
            elif release.get("requires") and release["environment"] not in ("client_only", "client_only_server_optional"):
                reason = ""
            else:
                reason = "This release is download only. Game Harbor hosts only reviewed Forge and NeoForge releases."
        elif not any(isinstance(v, str) and runtimes.MC.fullmatch(v) for v in release["minecraft"]):
            reason = "Game Harbor cannot host this Minecraft version."
        else:
            reason = ""
        release["hostingIssue"] = reason
    return data


def _source(h, row):
    # The link is built only from the identity in the content-addressed
    # manifest. Never take a URL, launch argument or file path from a client.
    _, meta = runtimes._load(h.root, row["revision"])
    if meta.get("technic"):
        pin = runtimes.technic_server.SERVERS[meta["project"]]
        return dict(row, project=meta["project"], release=pin.release, syncCode="", url=pin.page)
    if "custom" in meta:
        import workshop
        workshop.download(h.root, meta["custom"], meta["pack"])
        return dict(row, syncCode=runtimes.sync_code(meta), url=f"/export/{meta['custom']}.mrpack",
                    missing=meta.get("missing", []))
    project = catalog._id(meta.get("project"))
    release = catalog._id(meta.get("release"))
    return dict(row, project=project, release=release, syncCode=runtimes.sync_code(meta),
                url=f"https://modrinth.com/modpack/{project}/version/{release}")


def review(h, revision):
    """Resolve the exact prepared profile without touching Prism or the network."""
    return _source(h, runtimes.profile(h.root, revision))


def _downloads(profiles):
    """Discover local candidates without trusting or unpacking their contents.

    Filenames are hints only. Preparing rechecks both IDs and all bytes against
    the selected public Modrinth release, exactly as for a new download.
    """
    seen = {(row.get("project"), row.get("release")) for row in profiles}
    found = []
    try:
        with prism._directory(catalog.DOWNLOADS) as folder, os.scandir(folder) as entries:
            for entry in itertools.islice(entries, 1024):
                match = re.fullmatch(r"([A-Za-z0-9_-]{1,64})-([A-Za-z0-9]{8})-([A-Za-z0-9]{8})[.]mrpack", entry.name)
                if not match or (match[2], match[3]) in seen:
                    continue
                try:
                    info = entry.stat(follow_symlinks=False)
                except OSError:
                    continue
                if not prism._regular(info) or not 0 < info.st_size <= catalog.MAX_PACK:
                    continue
                title = re.sub("[-_]+", " ", match[1]).strip().title()
                # Legacy slugs differ from the current project names, notably
                # magic-n-dungeons. Labels never select a release or loader.
                policy = forge_server.REVIEWED.get((match[2], match[3]))
                if policy:
                    title = policy.title
                found.append(dict(title=title or match[2], project=match[2], release=match[3]))
                seen.add((match[2], match[3]))
    except (ValueError, OSError):
        pass
    return sorted(found, key=lambda row: row["title"])


def handle(h, body):
    if body is None:
        # Capture the active job before listing. If it completes during this
        # request, status still returns the final result after a page reload.
        with runtimes.LOCK:
            active = next((job for job, (root, row) in runtimes.JOBS.items()
                           if root == h.root and row["state"] == "preparing"), None)
        result = {"profiles": []}
        if active:
            result["job"] = active
        for row in runtimes.handle(h, None)["profiles"]:
            try:
                result["profiles"].append(_source(h, row))
            except ValueError:
                continue  # A missing or invalid source cannot be shared or started.
        downloads = _downloads(result["profiles"])
        if downloads:
            result["downloads"] = downloads
        return result

    action = body.get("action") if isinstance(body, dict) else None
    fields = set(body) if isinstance(body, dict) else set()
    if action == "search":
        fields -= {"loader", "minecraft"}
    if not isinstance(action, str) or action not in _FIELDS or fields != _FIELDS[action] | {"action"}:
        raise ValueError("Choose a modpack action and try again.")
    if action in ("search", "versions"):
        return _catalog(body)
    if action == "download":
        return catalog.handle(dict(body, action="save"))
    if action == "installed":
        return dict(instances=client_packs.installed())
    if action == "prepare_installed":
        selected = next((p for p in client_packs.installed() if p["id"] == body["id"]), None)
        if not selected:
            raise ValueError("This Prism profile changed. Look for installed packs again.")
        return runtimes.handle(h, dict(action="prepare", project=selected["project"], version=selected["release"],
                                       expected=(selected["version"], selected["loader"])))
    if action in ("prepare", "status"):
        data = runtimes.handle(h, body)
        return _source(h, data) if data.get("state") == "ready" else data

    profile = review(h, body["revision"])
    # Harbor.create checks EULA, runtime, sandbox, availability and the
    # selected profile again. The supervisor rechecks all bytes before Java.
    return h.create(OWNER, dict(game="minecraft", modpack="catalog", mod_revision=profile["revision"],
                                world="new", hours=0), direct=True)
