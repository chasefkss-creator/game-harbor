"""Review Fabric additions and install verified mod selections into new profiles."""
from contextlib import contextmanager, suppress
import fcntl
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import tempfile
import threading
import time
import tomllib

import custom_packs
import mod_sources
import prism
import runtimes
import workshop

DOWNLOADS = Path.home()/"Downloads"
PLANS = {}
LOCK = threading.Lock()
MAX_FILES = 20
CACHE_BYTES, CACHE_FILES = 512 << 20, 256
CACHE_ENTRY = re.compile(r"[0-9a-f]{64}\.(jar|part)")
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


def _cache_key(item):
    # Never use a filename, URL or credential supplied by a provider as a path.
    identity = "/".join(item[k] for k in ("source", "project", "release", "sha1", "sha512"))
    return hashlib.sha256(identity.encode()).hexdigest()


def _copy_exact(stream, out, size):
    stream.seek(0)
    while size:
        data = stream.read(min(size, 1 << 20))
        if not data or out.write(data) != len(data):
            raise ValueError("Incomplete mod file.")
        size -= len(data)


def _reuse(cache, item, out):
    mod_sources.download_target(item)
    if item["source"] == "curseforge" and not mod_sources._KEY:
        return False
    try:
        with prism._directory(cache) as folder, os.fdopen(os.open(
                _cache_key(item) + ".jar", prism.READ_FLAGS, dir_fd=folder), "rb") as jar:
            st = os.fstat(jar.fileno())
            if not prism._regular(st) or st.st_size != item["size"]:
                return False
            _copy_exact(jar, out, st.st_size)
            if _matches(item, _hashes(out)):
                return True
    except (OSError, ValueError):
        pass
    # A partially copied or corrupt entry must not prefix the fresh transfer.
    out.seek(0)
    out.truncate()
    return False


def _matches(item, hashes):
    return hashes[0] == item["sha1"] and (not item["sha512"] or hashes[1] == item["sha512"])


def _make_room(folder, name, size):
    entries = []
    with os.scandir(folder) as files:
        for i, entry in enumerate(files):
            if i >= 2 * CACHE_FILES:
                return False
            if not CACHE_ENTRY.fullmatch(entry.name):
                continue
            st = entry.stat(follow_symlinks=False)
            if not prism._regular(st):
                if entry.name == name:
                    return False
                continue
            if entry.name.endswith(".part") or entry.name == name:
                os.unlink(entry.name, dir_fd=folder)
            else:
                entries.append((st.st_mtime_ns, entry.name, st.st_size))
                size += st.st_size
    entries.sort(reverse=True)
    while len(entries) >= CACHE_FILES or size > CACHE_BYTES:
        _, old, length = entries.pop()
        os.unlink(old, dir_fd=folder)
        size -= length
    return True


def _remember(cache, item, jar):
    """Keep verified bytes independently. Cache failures never cancel a copy."""
    size = item["size"]
    if size > CACHE_BYTES:
        return
    name, part = _cache_key(item) + ".jar", secrets.token_hex(32) + ".part"
    try:
        with prism._directory(cache, create=True) as folder:
            fcntl.flock(folder, fcntl.LOCK_EX | fcntl.LOCK_NB)
            # Leave room for both stages of a full copy and Prism's reserve.
            if (shutil.disk_usage(folder).free < size + 2 * runtimes.MAX_TOTAL + (1 << 30)
                    or not _make_room(folder, name, size)):
                return
            fd = os.open(part, prism.CREATE_FLAGS, 0o600, dir_fd=folder)
            try:
                with os.fdopen(fd, "wb") as out:
                    _copy_exact(jar, out, size)
                    out.flush()
                    os.fsync(out.fileno())
                os.rename(part, name, src_dir_fd=folder, dst_dir_fd=folder)
            finally:
                with suppress(FileNotFoundError):
                    os.unlink(part, dir_fd=folder)
    except (OSError, ValueError):
        pass


def _check_version(mod, game):
    # A declarative numeric constraint is often enough to reject a wrong file.
    # Unknown predicates remain for the instance's loader to evaluate.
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
    breaks = mod.get("breaks")
    if ((rules and all(isinstance(r,str) and any(test(t) is False for t in r.split()) for r in rules))
            or (isinstance(breaks, dict) and _judge(breaks.get("minecraft"), game) is True)):
        raise ValueError("This mod requires a different Minecraft version. Choose a file for "+game+".")


def _number(text):
    """A plain release number, ignoring build metadata. Other formats are left to the loader."""
    match = re.fullmatch(r"(\d+(?:\.\d+){0,5})(?:\+\S*)?", text) if isinstance(text, str) else None
    if not match:
        return None
    parts = tuple(map(int, match[1].split(".")))
    return parts + (0,)*(6-len(parts))


def _term(term, actual):
    if term == "*":
        return True
    match = re.fullmatch(r"(>=|<=|=|>|<|~|\^)?(\d+(?:\.\d+){0,5})(\.[xX*])?(?:\+\S*)?", term)
    if not match:
        return None
    op, value, wildcard = match.groups()
    parts = tuple(map(int, value.split(".")))
    if wildcard:
        return None if op else actual[:len(parts)] == parts
    parts += (0,)*(6-len(parts))
    if op in ("~", "^"):
        same = 2 if op == "~" else 1
        return actual >= parts and actual[:same] == parts[:same]
    return {None: actual == parts, "=": actual == parts, "<": actual < parts, ">": actual > parts,
            "<=": actual <= parts, ">=": actual >= parts}[op]


def _judge(rules, version):
    """True or False only when the version rule can be evaluated unambiguously."""
    actual = _number(version)
    rules = rules if isinstance(rules, list) else [rules]
    if actual is None or not rules or not all(isinstance(r, str) and r.split() for r in rules):
        return None
    answers = []
    for rule in rules:
        terms = [_term(t, actual) for t in rule.split()]
        answers.append(False if False in terms else None if None in terms else True)
    return True if True in answers else None if None in answers else False


def _check_set(kept, added, loader, family="fabric"):
    """Refuse definite conflicts that involve a new JAR. The loader judges everything else."""
    mods = [*kept, *added]
    versions = {d["id"]: d.get("version") for d in mods}
    versions[{"fabric": "fabricloader", "quilt": "quilt_loader"}.get(family, family)] = loader
    new = {d["id"] for d in added}
    for mod in mods:
        if family in ("forge", "neoforge") and mod["id"] in new:
            other = "forge" if family == "neoforge" else "neoforge"
            if other in mod.get("depends", {}):
                raise ValueError(f"{mod['id']} requires a different mod loader. Check the file in Prism.")
        for field, broken in (("depends", False), ("breaks", True)):
            rules = mod.get(field)
            for other, rule in (rules.items() if isinstance(rules, dict) else ()):
                if (other == "minecraft" or other not in versions or (mod["id"] not in new and other not in new)
                        or _judge(rule, versions[other]) is not broken):
                    continue
                raise ValueError(f"{mod['id']} doesn’t work with {other} {versions[other]}. "
                                 "Change your selection, or update these in Prism.")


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


def _dependency_review(items, kept):
    """Check every declared incompatibility before approval. Bound only the visual summary."""
    files = dict(kept)
    for item in items:
        if item["source"] != "local":
            files[item["source"], item["project"]] = item["release"], item["file"]
    releases = {(source, release): file for (source, _), (release, file) in files.items()}
    links = []
    for item in items:
        source = item["source"]
        for dep in item.get("conflicts", []):
            project, pin = dep["project"], dep["release"]
            if project:
                release, other = files.get((source, project), ("", ""))
                if pin and release != pin:
                    continue
            else:
                other = releases.get((source, pin))
            if other:
                raise ValueError(f"{item['file']} is marked incompatible with {other}. Choose a different release.")
        if item["manual"]:
            continue
        for dep in item.get("dependencies", []):
            if len(links) >= 300:
                break
            key = source, dep["project"]
            # Fabric API aliases and exact hash matches can bypass a provider lookup.
            target = files[key][1] if key in files else "/".join(key)
            links.append(dict(parent=item["file"], target=target, pin=dep["release"], kept=key in kept))
    return links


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
            if rid:
                # A later exact requirement rules out reusing an arbitrary installed version.
                items[pid]["reuseInstalled"] = False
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


def _extend(path, rows, game, details, family="fabric"):
    cache = path.parent / "mod-downloads"
    installed = {desc["id"] for _,_,desc in details.values()}
    seen = set(installed)
    added = []
    with prism._directory(path) as dest, prism._directory(path/".index",create=True) as index:
        for item in rows:
            filename = item["file"]
            flags = (prism.CREATE_FLAGS & ~os.O_WRONLY) | os.O_RDWR
            fd = os.open(filename, flags, 0o600, dir_fd=dest)
            reused = False
            with os.fdopen(fd, "w+b") as out:
                if item["source"] == "local":
                    with _local(item) as stream:
                        _copy_exact(stream, out, item["size"])
                else:
                    reused = _reuse(cache, item, out)
                    if not reused:
                        mod_sources.download(item,out)
                out.flush()
                os.fsync(out.fileno())
            with os.fdopen(os.open(filename,prism.READ_FLAGS,dir_fd=dest),"rb") as jar:
                st = os.fstat(jar.fileno())
                if not prism._regular(st) or st.st_size != item["size"]:
                    raise ValueError("A download was incomplete. The new profile was discarded.")
                sha1, sha512 = _hashes(jar)
                if not _matches(item, (sha1, sha512)):
                    raise ValueError("A file did not match its checksum. The new profile was discarded.")
                mod = custom_packs._descriptor(jar, family)
                if not reused and item["source"] != "local":
                    _remember(cache, item, jar)
            _check_version(mod,game)
            if (item.get("side"),mod.get("environment")) in (("client","server"),("server","client")):
                raise ValueError("The mod conflicts with its published client or server settings. Choose a different release.")
            if mod["id"] in installed and item.get("reuseInstalled"):
                os.unlink(filename,dir_fd=dest)
                continue
            if mod["id"] in seen:
                raise ValueError("This selection duplicates an installed mod. Turn off the older copy first.")
            seen.add(mod["id"])
            added.append((item,mod,sha1))
            if item["source"] != "local":
                record = "harbor-" + sha512[:32] + ".pw.toml"
                prism._new_file(index, record, _metadata(item,sha512))
    return added


def _verify(path, expected):
    """The unpublished copy must hold exactly the reviewed JARs, byte for byte."""
    with prism._directory(path) as folder:
        if {n for n in os.listdir(folder) if n.lower().endswith(".jar")} != expected.keys():
            raise ValueError("The new profile didn’t match the review and was discarded.")
        for filename, sha1 in expected.items():
            with os.fdopen(os.open(filename,prism.READ_FLAGS,dir_fd=folder),"rb") as jar:
                if not prism._regular(os.fstat(jar.fileno())) or _hashes(jar)[0] != sha1:
                    raise ValueError("A file did not match the review. The new profile was discarded.")


def _remove(path, drop):
    """Only ever called on the unpublished copy."""
    with prism._directory(path) as folder:
        for filename in drop:
            os.unlink(filename,dir_fd=folder)
    if not (path/".index").exists():
        return
    with prism._directory(path/".index") as index:
        for record in os.listdir(index):
            if tomllib.loads(prism._read(index,record,65536)[0].decode()).get("filename") in drop:
                os.unlink(record,dir_fd=index)


def _add(root, name, profile, details, body, *, update=False):
    token = body["plan"]
    if not isinstance(token,str) or body["confirm"] is not True:
        raise ValueError("Review and approve your new profile.")
    with LOCK:
        saved = PLANS.pop(token,None)
    # An approval only works for the kind of change that was reviewed.
    if (not saved or saved[:3] != (root,name,profile["revision"]) or time.monotonic()>saved[3]
            or bool(saved[5]) is not update):
        raise ValueError("This selection expired or changed. Review it again.")
    rows, drop = saved[4], saved[5]
    packs = {}
    if update:
        for section in ("resources", "shaders"):
            if body.get(section) is True:
                if section not in saved[6]:
                    raise ValueError("Review the available packs again.")
                packs[section] = saved[6][section]
    # Replaced JARs stay in the original and are left out of the copy.
    files = {m["id"]: m["file"] for m in profile["mods"]}
    replaced = {files[key]: value[2]["id"] for key, value in details.items() if files[key] in drop}
    details = {key: value for key, value in details.items() if files[key] not in drop}
    # No launcher lock during network access. Unverified bytes never enter a profile.
    with prism._directory(root,create=True):
        pass
    with tempfile.TemporaryDirectory(dir=root,prefix=".mod-download-") as tmp:
        family = profile["family"] if update else "fabric"
        added = _extend(Path(tmp),rows,profile["minecraft"],details,family)
        if drop:
            for item, mod, _ in added:
                if item["replaces"] and mod["id"] != replaced[item["replaces"]]:
                    raise ValueError(f"{item['file']} is a different mod from {item['replaces']}. Update it in Prism.")
        _check_set([value[2] for value in details.values()],[mod for _,mod,_ in added],profile["loader"],family)
        expected = {files[key]: value[0]["sha1"] for key, value in details.items()}
        expected.update({item["file"]: sha1 for item, _, sha1 in added})
        skipped = 0
        def extend(path):
            nonlocal skipped
            if drop:
                # Updates keep how the instance is set up. Adding mods starts fresh.
                _remove(path,drop)
                game = prism.game_folder(prism.INSTANCES/name)
                skipped = prism._copy_settings(game,path.parent)
            prism._copy_mods(Path(tmp),path)
            if packs:
                prism._copy_packs(game,path.parent,packs)
            _verify(path,expected)
            if custom_packs._inspect(name, {}, updates=update)[0]["revision"] != profile["revision"]:
                raise ValueError(custom_packs.CHANGED)
        with prism.LOCK, prism._directory(prism.INSTANCES/name) as source:
            prism._idle()
            fcntl.flock(source,fcntl.LOCK_EX|fcntl.LOCK_NB)
            if custom_packs._inspect(name, {}, updates=update)[0]["revision"] != profile["revision"]:
                raise ValueError(custom_packs.CHANGED)
            raw, _ = prism._read(source,"instance.cfg")
            result = prism._duplicate(name,source,raw,body["name"],extend=extend,copy_memory=update and body.get("copyMemory") is True)
    return dict(ok=True, instance=result["instance"], **({"skipped": skipped, "copiedPacks": sum(map(len,packs.values()))} if drop else {}))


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
        _check_set([value[2] for value in details.values()], [mod], profile["loader"])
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
    names = {m["id"]: m["file"] for m in profile["mods"]}
    kept = {project: (release, names[key]) for key, detail in details.items()
            for project, release in _known({key: detail}).items()}
    links = _dependency_review(items, kept)
    token = secrets.token_hex(32)
    if any(i["manual"] for i in items):
        message = "The author or provider requires a separate download. Use the file page and choose the JAR from Downloads."
    else:
        with LOCK:
            while len(PLANS)>=32:
                PLANS.pop(next(iter(PLANS)))
            PLANS[token] = (h.root,name,profile["revision"],time.monotonic()+600,items,set())
    return dict(plan=token, message=message, dependencies=links,
                mods=[{k:row[k] for k in ("title","file","url","manual","size")} for row in items])
