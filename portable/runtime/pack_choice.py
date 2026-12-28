"""Owner-only Fabric pack selection. Preparation and launching are separate decisions.

The host route must authorize the local owner before calling handle(). A Modrinth
version ID selects the download. Only a verified local revision can start a world.
"""
from access import OWNER
import catalog
import client_packs
import runtimes

_FIELDS = {"search": {"query"}, "versions": {"project"}, "prepare": {"project", "version"},
           "installed": set(), "prepare_installed": {"id"}, "status": {"job"}, "start": {"revision"}}


def _catalog(body):
    # Catalog tags are a browsing aid. The verified .mrpack index ultimately
    # supplies the exact Minecraft and Fabric versions, even on multi-version hits.
    data = catalog.handle(dict(body, loader="fabric"))
    key = "results" if body["action"] == "search" else "versions"
    found = []
    for item in data[key]:
        if (not isinstance(item["loaders"], list) or "fabric" not in item["loaders"]
                or not isinstance(item["minecraft"], list)
                or item.get("environment") == "singleplayer_only"):
            continue
        versions = [v for v in item["minecraft"] if isinstance(v, str) and runtimes.MC.fullmatch(v)]
        if versions:
            found.append(dict(item, minecraft=versions, loaders=["fabric"]))
    return {key: found}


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
    if not isinstance(action, str) or action not in _FIELDS or set(body) != _FIELDS[action] | {"action"}:
        raise ValueError("Choose a modpack action and try again.")
    if action in ("search", "versions"):
        return _catalog(body)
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
