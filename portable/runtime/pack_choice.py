"""Owner-only pack browsing and Fabric server preparation. Preparation and launching are separate decisions.

The host route must authorize the local owner before calling handle(). A Modrinth
version ID selects the download. Only a verified local revision can start a world.
"""
from access import OWNER
import catalog
import client_packs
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
        elif "fabric" not in release["loaders"]:
            reason = "Game Harbor can only prepare Fabric packs for hosting."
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
