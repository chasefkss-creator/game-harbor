"""Review newer releases for installed mods, then apply an approved set to a copy.

Checks are read-only. Copies use the original Prism loader and verified downloads.
"""
from datetime import datetime
import json
import os
import secrets
import threading
import time

import catalog
import client_packs
import custom_packs
import installed_mods
import mod_library
import mod_sources
import prism
import runtimes

LOADERS = mod_sources.LOADERS
# Never offer a less stable channel than the installed release.
CHANNELS = dict(release=("release",), beta=("release", "beta"), alpha=("release", "beta", "alpha"))
BATCH = 50
MAX_SELECTED = 40
MAX_ITEMS = 50
MAX_BYTES = 512 << 20
LOCKED = "x-prismlauncher-lock-update"
FABRIC_API = (("modrinth", "P7dR8mSH"), ("curseforge", "306612"))
CHECKS = {}
LOCK = threading.Lock()  # Guards CHECKS.
WORK = threading.Lock()  # One update step at a time.
EXPIRED = "Check for updates again. This review expired or the instance changed."


def _post(path, hashes, **filters):
    raw = catalog._read(catalog.API, path, 12 << 20, hashes=hashes, filters=filters or None, timeout=20)
    page = json.loads(raw, object_pairs_hook=client_packs._unique)
    if not isinstance(page, dict) or not page.keys() <= set(hashes):
        raise ValueError
    return page


def _release(row, digest=None):
    """The provider fields a comparison needs. With a digest, the row must contain that file."""
    kind, number = row["version_type"], row["version_number"]
    published = datetime.fromisoformat(row["date_published"])
    if kind not in CHANNELS or not isinstance(number, str) or published.tzinfo is None:
        raise ValueError
    out = dict(project=catalog._id(row["project_id"]), release=catalog._id(row["id"]), kind=kind,
               number=" ".join(number.split())[:100], published=published, status=row["status"],
               loaders=row["loaders"], games=row["game_versions"])
    if digest:
        files = row["files"]
        main = [f for f in files if f.get("primary")] or files[:1]
        mine = [f for f in files if f["hashes"].get("sha512", "").lower() == digest]
        if not mine:
            raise ValueError
        out["primary"] = mine[0] in main
    return out


def _modrinth(files, game, loader):
    """files maps a mod ID to its SHA-512. Returns the result for each known file."""
    hashes = sorted(set(files.values()))
    current = {h: _release(row, h) for h, row in _post("/v2/version_files", hashes).items()}
    latest = {}
    for kind, channels in CHANNELS.items():
        wanted = sorted(h for h, row in current.items() if row["kind"] == kind)
        if wanted:
            latest.update(_post("/v2/version_files/update", wanted, loaders=LOADERS[loader],
                                game_versions=[game], version_types=list(channels)))
    found = {}
    for key, digest in files.items():
        old = current.get(digest)
        if not old:
            continue
        entry = dict(source="modrinth", project=old["project"], release=old["release"], target=None)
        row = dict(state="current", number=old["number"])
        if not old["primary"]:
            # An extra file of a release. Its replacement can't be told apart safely.
            row["state"] = "unchecked"
        elif digest in latest:
            new = _release(latest[digest])
            if new["release"] != old["release"]:
                fits = (new["project"] == old["project"] and new["status"] == "listed"
                        and new["kind"] in CHANNELS[old["kind"]] and game in new["games"]
                        and set(new["loaders"]) & set(LOADERS[loader]))
                if not fits:
                    row["state"] = "unchecked"  # Don't call a filtered-out answer up to date.
                elif new["published"] > old["published"]:
                    entry.update(target=new["release"], kind=new["kind"])
                    row.update(state="update", to=new["number"], type=new["kind"])
        found[key] = entry, row
    return found


def _curseforge(match, game, loader="fabric"):
    """Compare against the exact installed file. Returns None if that isn't possible."""
    project, release = match["project"], match["release"]
    try:
        old = mod_sources.resolve("curseforge", game, project, release, loader)
        reply = mod_sources.versions("curseforge", game, project, loader)
    except ValueError:
        return None
    if reply.get("message"):
        return None
    rows, since = reply["versions"], datetime.fromisoformat(old["published"])
    new = next((v for v in rows if v["type"] in CHANNELS[old["type"]] and v["release"] != release
                and datetime.fromisoformat(v["published"]) > since), None)
    if not new and len(rows) >= 50:
        return None  # An eligible file may be on a later page.
    entry = dict(source="curseforge", project=project, release=release, target=None)
    row = dict(state="current", number=match["number"])
    if new:
        entry.update(target=new["release"], kind=new["type"])
        row.update(state="update", to=new["number"], type=new["type"])
    return entry, row


def _profile(name, revision):
    profile = prism._instance(name)
    if profile["inventoryRevision"] != revision:
        raise ValueError(installed_mods.CHANGED)
    if profile["loader"] not in LOADERS or not runtimes.MC.fullmatch(profile["minecraft"]):
        raise ValueError("Update checks need a Fabric, Quilt, Forge or NeoForge instance on a supported version.")
    return profile


def _saved(check_id, name, revision):
    """A copy of one check's results, only for the instance and contents it looked at."""
    with LOCK:
        saved = CHECKS.get(check_id) if isinstance(check_id, str) else None
        if not saved or saved["expires"] < time.monotonic() or saved["at"] != (name, revision):
            raise ValueError(EXPIRED)
        return dict(saved["entries"])


def check(name, body):
    ids, revision, check_id = body["ids"], body["revision"], body.get("check", "")
    profile = _profile(name, revision)
    enabled = {m["id"]: m for m in profile["mods"] if m["enabled"]}
    if (not isinstance(ids, list) or not 1 <= len(ids) <= BATCH or not all(isinstance(i, str) for i in ids)
            or len(set(ids)) != len(ids) or not set(ids) <= enabled.keys()):
        raise ValueError("Refresh this instance and check for updates again.")
    if check_id != "":
        _saved(check_id, name, revision)
    mods = prism.game_folder(prism.INSTANCES / name) / "mods"
    try:
        records = custom_packs._index(mods)
    except (OSError, ValueError):
        records = {}
    results, hashed, curse, locked, entries = {}, {}, {}, set(), {}
    with prism._directory(mods) as folder:
        # One budget for the whole profile in stable order, however it is batched.
        remaining, sizes = runtimes.MAX_TOTAL, {}
        for mod in sorted(enabled.values(), key=lambda m: m["file"]):
            size = os.stat(mod["file"], dir_fd=folder, follow_symlinks=False).st_size
            if 0 < size <= min(runtimes.MAX_JAR, remaining):
                remaining -= size
                sizes[mod["id"]] = size
        for key in ids:
            filename = enabled[key]["file"]
            if key not in sizes:
                results[key] = dict(state="skipped")
                continue
            record = records.get(filename)
            match, local = installed_mods._read(folder, filename, key, sizes[key], record, "local")
            if record is not None and (not record or record.get(LOCKED) is True):
                locked.add(key)
            if match.get("source") == "curseforge":
                curse[key] = match
            else:
                hashed[key] = local["sha512"]
    game, loader = profile["minecraft"], profile["loader"]
    found = _modrinth(hashed, game, loader) if hashed else {}
    for key, match in curse.items():
        answer = _curseforge(match, game, loader) if mod_sources._KEY else None
        if answer:
            found[key] = answer
        else:
            results[key] = dict(state="unchecked")
            # Its identity still matters when resolving other mods' requirements.
            entries[key] = dict(source="curseforge", project=match["project"], release=match["release"], target=None)
    for key in ids:
        if key in found:
            entry, results[key] = found[key]
            entries[key] = entry
            if key in locked and entry["target"]:
                entry["target"] = None
                results[key]["state"] = "locked"
        results.setdefault(key, dict(state="unknown"))["id"] = key
    try:
        with prism._directory(prism.INSTANCES / name) as folder:
            raw, _ = prism._read(folder, "mmc-pack.json", client_packs.MAX_BYTES)
        versions = custom_packs._update_versions(raw)
        can_apply = not profile["linked"] and versions == (game, loader, profile["loader_version"])
    except (OSError, ValueError):
        can_apply = False
    _profile(name, revision)
    with LOCK:
        now = time.monotonic()
        for old in [k for k, v in CHECKS.items() if v["expires"] < now]:
            del CHECKS[old]
        if check_id == "":
            while len(CHECKS) >= 8:
                CHECKS.pop(next(iter(CHECKS)))
            check_id = secrets.token_hex(16)
            CHECKS[check_id] = dict(at=(name, revision), expires=now + 900, entries={})
        elif check_id not in CHECKS:
            raise ValueError(EXPIRED)
        saved = CHECKS[check_id]["entries"]
        for key in ids:
            saved.pop(key, None)
            if key in entries:
                saved[key] = dict(entries[key], file=enabled[key]["file"])
    return dict(updates=[results[key] for key in ids], apply=can_apply, check=check_id)


def _resolve(game, selected, installed, loader):
    """Choose the approved releases, then whatever they require. Exact pins win.

    Pins found along the way can change what gets chosen, and so what else is required.
    Start over with them until they stop changing, so nothing obsolete stays behind.
    """
    loaded, pins = {}, {}

    def load(key, release):
        if (key, release) not in loaded:
            item = mod_sources.resolve(key[0], game, key[1], release, loader)
            if (item["source"], item["project"], item["release"]) != (*key, release):
                raise ValueError("The provider returned a different file.")
            loaded[key, release] = item
        return loaded[key, release]

    for _ in range(8):
        chosen, found, held, queue, conflict = {}, {}, [], [], ""

        def take(key, release, why):
            chosen[key] = dict(load(key, release), why=why)
            queue.append(key)
            if len(chosen) > MAX_ITEMS:
                raise ValueError(f"This needs over {MAX_ITEMS} downloads. Select fewer updates.")

        def pinned(key, release, why, title):
            try:
                take(key, release, why)
            except ValueError:
                raise ValueError(f"{title} needs a specific version of another mod that doesn’t fit "
                                 f"Minecraft {game}. Deselect it.") from None

        for entry in selected:
            key = entry["source"], entry["project"]
            release, by = pins.get(key, (entry["target"], ""))
            if installed.get(key, (None,))[0] == release:
                held.append(f"{load(key, entry['target'])['title']} stays as it is, because {by} needs that version.")
                continue
            take(key, release, "" if release == entry["target"] else "Needed by " + by)
        while queue:
            key = queue.pop(0)
            item = chosen[key]
            if item["manual"]:
                continue
            title = item["title"]
            for dep in item["dependencies"]:
                other, pin = (key[0], dep["project"]), dep["release"]
                old = installed.get(other, (None,))[0]
                if pin:
                    first = found.setdefault(other, (pin, title))
                    if first[0] != pin:
                        conflict = f"{first[1]} and {title} need different versions of the same mod. Deselect one."
                    release = pins.get(other, (pin,))[0]
                    if other not in chosen and old != release:
                        pinned(other, release, ("Needed by " if old else "New, needed by ") + title, title)
                elif other not in chosen and old is None:
                    if other in FABRIC_API and any(k in installed or k in chosen or k in pins for k in FABRIC_API):
                        continue
                    release = pins.get(other, (None,))[0]
                    if not release:
                        releases = mod_sources.versions(other[0], game, other[1], loader)["versions"]
                        release = next((v["release"] for v in releases if v["type"] == "release"), None)
                    if not release:
                        raise ValueError(f"{title} needs a mod with no stable release for this version. Deselect it.")
                    take(other, release, "New, needed by " + title)
        if {k: v[0] for k, v in found.items()} == {k: v[0] for k, v in pins.items()}:
            if conflict:
                raise ValueError(conflict)
            return chosen, held, set(pins)
        pins = found
    raise ValueError("These updates need conflicting versions. Select fewer of them.")


def plan(root, name, body):
    ids, revision = body["ids"], body["revision"]
    entries = _saved(body["check"], name, revision)
    if (not isinstance(ids, list) or not 1 <= len(ids) <= MAX_SELECTED or not all(isinstance(i, str) for i in ids)
            or len(set(ids)) != len(ids) or any(not entries.get(i, {}).get("target") for i in ids)):
        raise ValueError(f"Select 1–{MAX_SELECTED} available updates.")
    _profile(name, revision)
    profile, details = custom_packs._inspect(name, {}, updates=True)
    game = profile["minecraft"]
    rows = {m["id"]: m for m in profile["mods"] if m["enabled"]}
    if not set(ids) <= rows.keys():
        raise ValueError(EXPIRED)
    owners = {}  # project -> the installed files that belong to it, with their release
    for key, detail in details.items():
        for found, release in mod_library._known({key: detail}).items():
            owners.setdefault(found, {})[key] = release
    for key, entry in entries.items():
        if key in rows:
            owners.setdefault((entry["source"], entry["project"]), {})[key] = entry["release"]
    installed = {found: next((release, key) for key, release in mine.items()) for found, mine in owners.items()}
    chosen, held, pinned = _resolve(game, [entries[i] for i in ids], installed, profile["family"])
    items, drop, shown = list(chosen.values()), set(), []
    for found, item in chosen.items():
        mine = owners.get(found, {})
        if len(mine) > 1:
            raise ValueError(f"Two installed files belong to {item['title']}. Update it in Prism.")
        previous = rows[next(iter(mine))] if mine else None
        old = previous["file"] if previous else ""
        if previous and previous["locked"]:
            raise ValueError(f"{item['title']} is locked in Prism, but these updates need to change it. "
                             "Deselect the mod that needs it.")
        # An exact requirement is never met by some other copy of the same mod.
        item["reuseInstalled"] = not old and found not in pinned
        item["replaces"] = old
        if old:
            drop.add(old)
        shown.append(dict(title=item["title"], file=item["file"], old=old, number=item["number"],
                          type=item["type"], why=item["why"], size=item["size"], manual=item["manual"]))
    for i in ids:
        # A stable offer must not turn into a beta between the check and this review.
        item = chosen.get((entries[i]["source"], entries[i]["project"]))
        if item and item["release"] == entries[i]["target"] and item["type"] != entries[i]["kind"]:
            raise ValueError(EXPIRED)
    if not drop:
        raise ValueError(" ".join(held) or EXPIRED)
    kept = [m for m in rows.values() if m["file"] not in drop]
    names = {m["file"].casefold() for m in kept}
    new = {i["file"].casefold() for i in items}
    if names & new or len(new) != len(items):
        raise ValueError("A filename is already in use. Check the selected mods.")
    size = sum(i["size"] for i in items)
    if size > MAX_BYTES:
        raise ValueError("Update up to 512 MB of mods at a time.")
    if len(kept) + len(items) > runtimes.MAX_MODS or size + sum(m["size"] for m in kept) > runtimes.MAX_TOTAL:
        raise ValueError("Use up to 500 mods and 1.5 GiB per profile.")
    checked = _profile(name, revision)  # Everything above must describe the instance that was checked.
    links = mod_library._dependency_review(items, {
        project: (release, rows[key]["file"]) for project, (release, key) in installed.items()
        if rows[key]["file"] not in drop})
    token, summary = "", {}
    message = ("The copy gets your enabled mods, mod settings and game options. "
               "Worlds and turned-off mods stay in the original.")
    if any(i["manual"] for i in items):
        message = "Some authors require a separate download. Deselect those, or update them from their pages."
    else:
        packs, summary = prism._review_packs(name)
        token = secrets.token_hex(32)
        with mod_library.LOCK:
            while len(mod_library.PLANS) >= 32:
                mod_library.PLANS.pop(next(iter(mod_library.PLANS)))
            mod_library.PLANS[token] = (root, name, profile["revision"], time.monotonic() + 600, items, drop, packs)
    memory = prism._review_memory(checked["override"], checked["minimum"], checked["maximum"])
    return dict(plan=token, message=" ".join([*held, message]), mods=shown, dependencies=links, packs=summary, memory=memory)


def _apply(root, name, body):
    # Look before inspecting: hashing a whole profile for a bad approval is wasted work.
    with mod_library.LOCK:
        saved = mod_library.PLANS.get(body["plan"]) if isinstance(body["plan"], str) else None
    if not saved or saved[:2] != (root, name) or not saved[5]:
        raise ValueError(EXPIRED)
    profile, details = custom_packs._inspect(name, {}, updates=True)
    return mod_library._add(root, name, profile, details, body, update=True)


def handle(root, name, body):
    action = body["action"]
    fields = dict(updates={"revision", "ids", "confirm"}, updateplan={"revision", "ids", "check", "confirm"},
                  updatecopy={"plan", "name", "confirm"})[action]
    given = set(body) - {"action", "instance"}
    if action == "updates":
        given.discard("check")  # Absent or empty starts a new check.
    if action == "updatecopy":
        for key in ("resources", "shaders", "copyMemory"):
            if not isinstance(body.get(key, False), bool):
                raise ValueError("Choose which packs to copy.")
            given.discard(key)
    if given != fields or "instance" not in body or body["confirm"] is not True:
        raise ValueError("Confirm the update step first.")
    if action != "updatecopy" and not isinstance(body["revision"], str):
        raise ValueError(EXPIRED)
    if not WORK.acquire(blocking=False):
        raise ValueError("Wait for the current update step to finish.")
    try:
        if action == "updates":
            return check(name, body)
        if action == "updateplan":
            return plan(root, name, body)
        return _apply(root, name, body)
    except (*mod_sources._BAD, OSError, RecursionError) as error:
        # Keep our own plain messages. Hide provider and filesystem internals.
        if type(error) is ValueError and str(error):
            raise
        raise ValueError("Couldn’t finish the update check. Refresh and try again later.") from None
    finally:
        WORK.release()
