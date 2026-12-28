"""Owner-only Minecraft Java trials, using a separate copy of a completed save."""
import re
import time

from access import OWNER
from harbor import VERSION, _public, _settings
import runtimes

ID = re.compile(r"[0-9a-f]{32}")


def _source(h, db, ident):
    row = db.execute("""SELECT * FROM requests WHERE id=? AND actor=? AND game='minecraft'
                        AND status='stopped' AND backup=1 AND _trial=0 AND _friend_game=''""",
                     (ident, OWNER)).fetchone()
    if not row:
        raise ValueError("Choose a saved home-network world.")
    folder = h.root / ident / "backup"
    if any(p.is_symlink() for p in (folder.parent, folder, folder / "level.dat")) or not (folder / "level.dat").is_file():
        raise ValueError("The backup is unavailable.")
    return row


def _title(row):
    return (row["world_name"] or _public(row).get("pack_title") or "Minecraft world") + time.strftime(
        " · %b %d, %H:%M", time.localtime(row["created"])) + " · " + row["id"][:6]


def _trial(row):
    public = _public(row)
    return dict(id=row["id"], world=row["world"][5:], at=row["created"], status=row["status"],
                address=public["address"], message=row["message"], version=public["version"],
                pack=public.get("pack_title") or ("Fabric" if row["modpack"]=="fabric26" else "Vanilla"),
                readySeconds=max(0, row["_trial_ready"]-row["_started"]) if row["_trial_ready"] else None)


def listing(h):
    h._maintain()
    with h._db() as db:
        worlds = []
        for row in db.execute("""SELECT r.*,l.name AS label FROM requests r LEFT JOIN door_labels l ON l.world=r.id
                                 WHERE r.actor=? AND r.game='minecraft' AND r.status='stopped'
                                   AND r.backup=1 AND r._trial=0 AND r._friend_game=''
                                 ORDER BY r.created DESC LIMIT 100""", (OWNER,)):
            try:
                _source(h, db, row["id"])
                worlds.append(dict(id=row["id"], name=row["label"] or _title(row),
                                   version=_public(row)["version"]))
            except ValueError:
                continue
        trials = [_trial(row) for row in db.execute("""SELECT * FROM requests WHERE _trial=1
                       ORDER BY status IN ('starting','running','stopping') DESC,created DESC LIMIT 12""")]
        busy = bool(db.execute("SELECT 1 FROM requests WHERE status IN ('starting','running','stopping')").fetchone())
    profiles = runtimes.handle(h, None)["profiles"]
    return dict(worlds=worlds, packs=[{k:p[k] for k in ("revision","title","version")} for p in profiles],
                trials=trials,busy=busy)


def _selection(h, row, revision):
    if not revision:
        pack = row["modpack"]
        current = row["mod_revision"]
        if pack == "vanilla" and not current and row["_base_version"] != VERSION:
            current = row["_base_version"]
    else:
        pack, current = "catalog", revision
        selected = runtimes.profile(h.root, current)
        if selected["version"] != _public(row)["version"]:
            raise ValueError("Choose a pack for the exact Minecraft version of this save.")
    return pack, current


def _files(h, pack, revision):
    if pack == "vanilla":
        return set()
    if pack == "catalog":
        return set(runtimes._load(h.root, revision)[1]["files"])
    return None  # Legacy Fabric profiles do not retain their old mod manifest.


def handle(h, actor, body):
    if actor != OWNER:
        raise PermissionError()
    if body is None:
        return listing(h)
    action = body.get("action")
    if action == "stop" and set(body) == {"action","id"}:
        if not isinstance(body["id"], str) or not ID.fullmatch(body["id"]):
            raise ValueError("Choose a trial to stop.")
        with h._db() as db:
            if not h._get(db, body["id"])["_trial"]:
                raise PermissionError()
        h.stop(body["id"], OWNER, True)
        return listing(h)
    if (action not in ("compare","start") or set(body) != {"action","world","revision"}
            or not isinstance(body["world"],str) or not ID.fullmatch(body["world"])
            or not isinstance(body["revision"],str)
            or body["revision"] and not runtimes.REVISION.fullmatch(body["revision"])):
        raise ValueError("Choose a save and a prepared pack.")
    ident = body["world"]
    with h._db() as db:
        row = _source(h, db, ident)
        baseline = db.execute("SELECT started FROM story_sessions WHERE id=?",(ident,)).fetchone()
    pack, revision = _selection(h, row, body["revision"])
    if action == "compare":
        base = _files(h, row["modpack"], row["mod_revision"])
        candidate = _files(h, pack, revision)
        return dict(known=base is not None and candidate is not None,
                    added=len(candidate-base) if base is not None and candidate is not None else None,
                    removed=len(base-candidate) if base is not None and candidate is not None else None,
                    originalReadySeconds=max(0,baseline[0]-row["_started"]) if baseline and row["_started"] else None)
    data = _settings(row)
    data.pop("seed", None)
    data.update(game="minecraft", world="copy:"+ident, hours=1, modpack=pack)
    if pack != "vanilla":
        data["mod_revision"] = revision
    h.create(OWNER,data,direct=True,trial=True,release=revision if pack=="vanilla" else "")
    return listing(h)
