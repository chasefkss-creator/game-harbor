"""Review installed Fabric mods and add a checked selection to a new profile."""
from contextlib import contextmanager
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import tempfile
import threading
import time

import custom_packs
import mod_sources
import prism
import runtimes
import workshop

DOWNLOADS = Path.home()/"Downloads"
PLANS = {}
LOCK = threading.Lock()
MAX_FILES = 20
FIELDS = dict(search={"source","query"}, versions={"source","project"},
              plan={"source","project","release"}, downloads=set(), local={"id"},
              add={"plan","name","confirm"})


def _files():
    try:
        with prism._directory(DOWNLOADS) as folder:
            rows = []
            with os.scandir(folder) as entries:
                for entry in entries:
                    if not custom_packs._safe(entry.name):
                        continue
                    st = entry.stat(follow_symlinks=False)
                    if prism._regular(st) and 0 < st.st_size <= runtimes.MAX_JAR:
                        rows.append((st.st_mtime_ns, dict(id=prism._token(entry.name,st),
                                                           file=entry.name, size=st.st_size)))
            return [v for _,v in sorted(rows,key=lambda item:-item[0])[:100]]
    except OSError:
        return []


@contextmanager
def _local(row):
    with prism._directory(DOWNLOADS) as folder, os.fdopen(os.open(
            row["file"],prism.READ_FLAGS,dir_fd=folder),"rb") as stream:
        def verify():
            st = os.fstat(stream.fileno())
            if not prism._regular(st) or prism._token(row["file"],st) != row["id"]:
                raise ValueError("The file in Downloads changed. Choose it again.")
        verify()
        yield stream
        verify()


def _hashes(stream):
    sha1 = hashlib.sha1(usedforsecurity=False)
    sha512 = hashlib.sha512()
    stream.seek(0)
    while block := stream.read(1024**2):
        sha1.update(block)
        sha512.update(block)
    return sha1.hexdigest(), sha512.hexdigest()


def _check_version(mod, game):
    # A declarative numeric constraint is often enough to reject a wrong file.
    # Unknown predicates always remain for Fabric to evaluate.
    required = mod.get("depends", {}).get("minecraft")
    def test(term):
        m = re.fullmatch(r"(>=|<=|=|>|<)?(\d+(?:\.\d+){1,3})(\.[xX*])?",term)
        if not m:
            return None
        op, value, wildcard = m.groups()
        parts = tuple(map(int,value.split(".")))
        actual = tuple(map(int,game.split(".")))
        if wildcard:
            return actual[:len(parts)] == parts if not op else None
        parts += (0,)*(4-len(parts))
        actual += (0,)*(4-len(actual))
        return {None:actual==parts,"=":actual==parts,"<":actual<parts,">":actual>parts,
                "<=":actual<=parts,">=":actual>=parts}[op]
    rules = required if isinstance(required,list) else [required]
    if rules and all(isinstance(r,str) and any(test(t) is False for t in r.split()) for r in rules):
        raise ValueError("This mod requires a different Minecraft version. Choose a file for "+game+".")


def _known(details):
    projects = {}
    for hashes, info, descriptor in details.values():
        if "curseProject" in info:
            projects[("curseforge",str(info["curseProject"]))] = str(info["curseFile"])
        if "url" in info:
            match = custom_packs.CDN.fullmatch(info["url"])
            if match:
                projects[("modrinth",match[1])] = info.get("release", match[2])
    return projects


def _resolve(source, game, project, release, details):
    installed = _known(details)
    hashes = {h[k] for h,_,_ in details.values() for k in ("sha1","sha512") if h.get(k)}
    enabled = {desc.get("id") for _,_,desc in details.values()}
    items = {}
    def visit(pid, rid, top=False):
        if not isinstance(pid,str) or not pid or not isinstance(rid,str):
            raise ValueError("A dependency has no project ID. Review the author's instructions.")
        existing = installed.get((source,pid))
        if existing:
            if top or (rid and existing != rid):
                raise ValueError("A version of this mod is already enabled. Use a copy with it turned off.")
            return
        if pid in items:
            if rid and items[pid]["release"] != rid:
                raise ValueError("Two mods need different versions of a dependency.")
            return
        if len(items) >= MAX_FILES:
            raise ValueError("This selection needs over 20 files. Install a smaller group first.")
        pinned = bool(rid)
        if not top and not pinned and "fabric-api" in enabled and (source,pid) in (
                ("modrinth","P7dR8mSH"), ("curseforge","306612")):
            return
        if not rid:
            choices = mod_sources.versions(source,game,pid)["versions"]
            rid = next((v["release"] for v in choices if v["type"]=="release"),None)
            if not rid:
                raise ValueError("A required dependency has no stable matching file. Review it separately.")
        item = mod_sources.resolve(source,game,pid,rid)
        if not top and (item.get("sha512") in hashes or item.get("sha1") in hashes):
            return
        item["reuseInstalled"] = not top and not pinned
        if (item["source"] != source or item["project"] != pid or item["release"] != rid
                or not custom_packs._safe(item["file"]) or not 0 < item["size"] <= runtimes.MAX_JAR):
            raise ValueError("The provider returned a different or unsupported file.")
        if not item["manual"] and (not re.fullmatch("[a-f0-9]{40}",item["sha1"]) or
               (source=="modrinth" and not re.fullmatch("[a-f0-9]{128}",item["sha512"]))):
            raise ValueError("Missing checksums. Use the author's download page.")
        items[pid] = item
        if not item["manual"]:
            for dep in item["dependencies"]:
                visit(dep["project"],dep["release"])
    if not release:
        raise ValueError("Pick a release first.")
    visit(project,release,True)
    return list(items.values())


def _metadata(item, sha512):
    # Keep enough of Prism's public packwiz record for a later portable export.
    # Strings are JSON quoted, also valid TOML basic strings.
    quote = lambda v: json.dumps(v, ensure_ascii=False)
    title = item["title"][:150]
    side = item["side"] if item["side"] in custom_packs.SIDES else "client"
    lines = ["name = "+quote(title), "filename = "+quote(item["file"]), "side = "+quote(side),
             "x-prismlauncher-version-number = "+quote(str(item.get("number") or item["release"])[:80]),
             "x-prismlauncher-lock-update = false", "[download]"]
    if item["source"] == "modrinth":
        lines += ['hash-format = "sha512"', "hash = "+quote(sha512), 'mode = "url"',
                  "url = "+quote(item["download"]), "[update.modrinth]",
                  "mod-id = "+quote(item["project"]), "version = "+quote(item["release"])]
    else:
        lines += ['hash-format = "sha1"', "hash = "+quote(item["sha1"]), 'mode = "metadata:curseforge"',
                  'url = ""', "[update.curseforge]", "project-id = "+str(int(item["project"])),
                  "file-id = "+str(int(item["release"])), "slug = "+quote(item.get("slug") or "")]
    return ("\n".join(lines)+"\n").encode()


def _extend(path, rows, game, details):
    installed = {desc["id"] for _,_,desc in details.values()}
    seen = set(installed)
    with prism._directory(path) as dest, prism._directory(path/".index",create=True) as index:
        for item in rows:
            filename = item["file"]
            fd = os.open(filename,prism.CREATE_FLAGS,0o600,dir_fd=dest)
            with os.fdopen(fd,"wb") as out:
                if item["source"] == "local":
                    with _local(item) as stream:
                        remaining = item["size"]
                        while remaining:
                            data = stream.read(min(remaining,1024**2))
                            if not data:
                                raise ValueError("Local mod changed. Choose it again.")
                            remaining -= out.write(data)
                else:
                    mod_sources.download(item,out)
                out.flush()
                os.fsync(out.fileno())
            with os.fdopen(os.open(filename,prism.READ_FLAGS,dir_fd=dest),"rb") as jar:
                st = os.fstat(jar.fileno())
                if not prism._regular(st) or st.st_size != item["size"]:
                    raise ValueError("A download was incomplete. The new profile was discarded.")
                sha1, sha512 = _hashes(jar)
                if item["sha1"] != sha1 or (item["sha512"] and item["sha512"] != sha512):
                    raise ValueError("A file did not match its checksum. The new profile was discarded.")
                mod = custom_packs._descriptor(jar)
            _check_version(mod,game)
            if (item.get("side"),mod.get("environment")) in (("client","server"),("server","client")):
                raise ValueError("The mod conflicts with its published client or server settings. Choose a different release.")
            if mod["id"] in installed and item.get("reuseInstalled"):
                os.unlink(filename,dir_fd=dest)
                continue
            if mod["id"] in seen:
                raise ValueError("This selection duplicates an installed mod. Turn off the older copy first.")
            seen.add(mod["id"])
            if item["source"] != "local":
                record = "harbor-" + sha512[:32] + ".pw.toml"
                prism._new_file(index, record, _metadata(item,sha512))


def _add(root, name, profile, details, body):
    token = body["plan"]
    if not isinstance(token,str) or body["confirm"] is not True:
        raise ValueError("Review and approve your new profile.")
    with LOCK:
        saved = PLANS.pop(token,None)
    if not saved or saved[:3] != (root,name,profile["revision"]) or time.monotonic()>saved[3]:
        raise ValueError("This selection expired or changed. Review it again.")
    rows = saved[4]
    # No launcher lock during network access. Unverified bytes never enter a profile.
    with prism._directory(root,create=True):
        pass
    with tempfile.TemporaryDirectory(dir=root,prefix=".mod-download-") as tmp:
        _extend(Path(tmp),rows,profile["minecraft"],details)
        def extend(path):
            prism._copy_mods(Path(tmp),path)
            if custom_packs.inspect_instance(name)["revision"] != profile["revision"]:
                raise ValueError(custom_packs.CHANGED)
        with prism.LOCK, prism._directory(prism.INSTANCES/name) as source:
            prism._idle()
            fcntl.flock(source,fcntl.LOCK_EX|fcntl.LOCK_NB)
            if custom_packs.inspect_instance(name)["revision"] != profile["revision"]:
                raise ValueError(custom_packs.CHANGED)
            raw, _ = prism._read(source,"instance.cfg")
            result = prism._duplicate(name,source,raw,body["name"],extend=extend)
    return dict(ok=True, instance=result["instance"])


def handle(h, body):
    action = body.get("action") if isinstance(body,dict) else None
    if (not isinstance(action,str) or action not in FIELDS or
            set(body) != ({"instance","revision","action"} | FIELDS[action])):
        raise ValueError("Choose a mod action.")
    name = workshop._instance(body["instance"])
    profile, details = custom_packs._inspect(name, {})
    if profile["revision"] != body["revision"]:
        raise ValueError(custom_packs.CHANGED)
    game, source = profile["minecraft"], body.get("source")
    if "source" in body and source not in ("modrinth","curseforge"):
        raise ValueError("Choose Modrinth or CurseForge.")
    if action == "search":
        return mod_sources.search(source,game,body["query"])
    if action == "versions":
        return mod_sources.versions(source,game,body["project"])
    if action == "downloads":
        return dict(files=_files())
    if action == "add":
        try:
            return _add(h.root,name,profile,details,body)
        except OSError:
            raise ValueError("Could not create the profile. Check running games, permissions and free space.") from None
    if action == "local":
        item = next((f for f in _files() if f["id"] == body["id"]),None)
        if not item:
            raise ValueError("Choose an available mod from Downloads.")
        with _local(item) as stream:
            mod = custom_packs._descriptor(stream)
            _check_version(mod,game)
            sha1, sha512 = _hashes(stream)
        if any(mod["id"] == desc["id"] for _,_,desc in details.values()):
            raise ValueError("This mod is already enabled in the profile.")
        items = [dict(item,source="local",title=mod["id"],sha1=sha1,sha512=sha512,manual=False,url="")]
        message = "Local file. Check the author, version and required dependencies yourself before playing."
    else:
        items = _resolve(source,game,body["project"],body["release"],details)
        message = "Harbor reuses installed libraries when no exact release is required. Check the authors’ notes before playing."
    existing = {m["file"].casefold() for m in profile["mods"] if m["enabled"]}
    new = {m["file"].casefold() for m in items}
    if existing & new or len(new) != len(items):
        raise ValueError("A filename is already in use. Check the selected mods.")
    if (len(existing)+len(new)>runtimes.MAX_MODS or sum(i["size"] for i in items)+
            sum(i["size"] for i in profile["mods"] if i["enabled"])>runtimes.MAX_TOTAL):
        raise ValueError("Use up to 500 mods and 1.5 GiB per profile.")
    token = secrets.token_hex(32)
    if any(i["manual"] for i in items):
        message = "The author or provider requires a separate download. Use the file page and choose the JAR from Downloads."
    else:
        with LOCK:
            while len(PLANS)>=32:
                PLANS.pop(next(iter(PLANS)))
            PLANS[token] = (h.root,name,profile["revision"],time.monotonic()+600,items)
    return dict(plan=token, message=message,
                mods=[{k:row[k] for k in ("title","file","url","manual","size")} for row in items])
