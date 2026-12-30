"""Read-only Prism identification. Never use matches as install or export authority."""
import hashlib
import json
import os
import struct

import catalog
import client_packs
import custom_packs
import mod_sources
import prism
import runtimes

CHANGED = "This instance changed. Refresh and check the files again."
BATCH = 50


def _fingerprint(stream, size, normalized):
    """CurseForge's whitespace-filtered MurmurHash2, seed 1, with bounded reads."""
    # The initial state needs the filtered length, counted during the SHA pass.
    mask, factor = 0xffffffff, 0x5bd1e995
    acc, tail = normalized ^ 1, b""
    stream.seek(0)
    while size:
        chunk = stream.read(min(size, 1024**2))
        if not chunk:
            raise ValueError(CHANGED)
        size -= len(chunk)
        block = tail + chunk.translate(None, b" \t\r\n")
        end = len(block) & ~3
        for word, in struct.iter_unpack("<I", memoryview(block)[:end]):
            word = word * factor & mask
            acc = ((acc * factor) ^ ((word ^ (word >> 24)) * factor)) & mask
        tail = block[end:]
    if tail:
        acc = (acc ^ int.from_bytes(tail, "little")) * factor & mask
    acc = (acc ^ (acc >> 13)) * factor & mask
    return acc ^ (acc >> 15)


def _match(source, project, release, number, via):
    return dict(state="matched", source=source, project=project, release=release, via=via,
                number=" ".join(number.split())[:100] if isinstance(number, str) else "")


def _local(record, hashes):
    if record is None:
        return dict(state="unknown")
    if not record:
        return dict(state="ambiguous")
    checked, origin = custom_packs._source(record, hashes)
    number = checked.get("x-prismlauncher-version-number")
    if "url" in origin:
        ids = checked["update"]["modrinth"]
        return _match("modrinth", ids["mod-id"], ids["version"], number, "prism")
    if "curseProject" in origin:
        return _match("curseforge", str(origin["curseProject"]), str(origin["curseFile"]), number, "prism")
    return dict(state="stale")


def _read(folder, filename, token, size, record, source):
    with os.fdopen(os.open(filename, prism.READ_FLAGS, dir_fd=folder), "rb") as stream:
        def verify():
            st = os.fstat(stream.fileno())
            if not prism._regular(st) or prism._token(filename, st) != token or st.st_size != size:
                raise ValueError(CHANGED)
        verify()
        sha1, sha512 = hashlib.sha1(usedforsecurity=False), hashlib.sha512()
        left, normalized = size, 0
        while left:
            chunk = stream.read(min(left, 1024**2))
            if not chunk:
                raise ValueError(CHANGED)
            left -= len(chunk)
            sha1.update(chunk)
            sha512.update(chunk)
            if source == "curseforge":
                normalized += len(chunk.translate(None, b" \t\r\n"))
        hashes = dict(sha1=sha1.hexdigest(), sha512=sha512.hexdigest())
        result = _local(record, hashes)
        if result["state"] != "matched" and source == "curseforge":
            hashes["fingerprint"] = _fingerprint(stream, size, normalized)
        verify()
        return result, dict(hashes, size=size)


def _modrinth(files):
    # The bulk endpoint returns one release per queried hash. Check the actual
    # file, including non-primary files, without inferring an exclusive origin.
    hashes = sorted({v["sha512"] for _, v in files})
    raw = catalog._read(catalog.API, "/v2/version_files", 12 << 20, hashes=hashes)
    page = json.loads(raw, object_pairs_hook=client_packs._unique)
    if not isinstance(page, dict) or not page.keys() <= set(hashes):
        raise ValueError
    for result, local in files:
        digest = local["sha512"]
        if digest not in page:
            continue
        row = page[digest]
        project, release = catalog._id(row["project_id"]), catalog._id(row["id"])
        if row["status"] not in ("listed", "archived"):
            continue
        hits = [f for f in row["files"] if f["hashes"].get("sha512", "").lower() == digest
                and f["hashes"].get("sha1", local["sha1"]).lower() == local["sha1"]
                and type(f["size"]) is int and f["size"] == local["size"]
                and f["filename"].lower().endswith(".jar")]
        if len(hits) == 1:
            result.update(_match("modrinth", project, release, row["version_number"], "online"))
            if row["status"] == "archived":
                result["archived"] = True
        elif hits:
            result.update(state="ambiguous")


def _curseforge(files):
    fingerprints = sorted({v["fingerprint"] for _, v in files})
    key = mod_sources._KEY
    raw = mod_sources._cf_read(mod_sources._CF_API, "/v1/fingerprints/432", 8 << 20,
                               fingerprints=fingerprints)
    rows = json.loads(raw, object_pairs_hook=client_packs._unique)["data"]["exactMatches"]
    if not isinstance(rows, list):
        raise ValueError
    for result, local in files:
        hits = []
        for row in rows:
            f = row["file"]
            if (type(f["fileFingerprint"]) is not int or f["fileFingerprint"] != local["fingerprint"]
                    or type(f["fileLength"]) is not int or f["fileLength"] != local["size"]
                    or f["gameId"] != 432 or f["modId"] != row["id"]
                    or f["isAvailable"] is not True or f["fileStatus"] not in (4, 10)
                    or f.get("isEarlyAccessContent") or f.get("isServerPack")
                    or not f["fileName"].lower().endswith(".jar")):
                continue
            # A fingerprint alone (or a partial or MD5 match) is insufficient.
            sha1 = [h["value"].lower() for h in f["hashes"] if type(h["algo"]) is int and h["algo"] == 1]
            if sha1 == [local["sha1"]]:
                if key in f["displayName"]:
                    raise ValueError
                hits.append(_match("curseforge", mod_sources._cf_id(f["modId"]),
                                   mod_sources._cf_id(f["id"]), f["displayName"], "online"))
        if len(hits) == 1:
            result.update(hits[0])
        elif hits:
            result.update(state="ambiguous")


def identify(name, body):
    ids, source = body.get("ids"), body.get("source")
    if (set(body) != {"action", "instance", "revision", "source", "ids", "confirm"}
            or source not in ("local", "modrinth", "curseforge")
            or body["confirm"] is not (source != "local")
            or not isinstance(ids, list) or not 1 <= len(ids) <= BATCH
            or not all(isinstance(i, str) for i in ids) or len(set(ids)) != len(ids)):
        raise ValueError("Choose the files and approve any online lookup.")
    keyed = bool(mod_sources._KEY)
    if source == "curseforge" and not keyed:
        raise ValueError("Set up your approved CurseForge key before checking files.")

    def current():
        profile = prism._instance(name)
        if profile["inventoryRevision"] != body["revision"]:
            raise ValueError(CHANGED)
        return profile["mods"]

    results, pending = [], []
    try:
        rows = current()
        if len(rows) > 2048 or not set(ids) <= {m["id"] for m in rows}:
            raise ValueError(CHANGED)
        mods = prism.game_folder(prism.INSTANCES / name) / "mods"
        # An unavailable index is never a reason to follow a link or skip
        # verification of the JARs themselves.
        try:
            records = custom_packs._index(mods)
        except (OSError, ValueError):
            records = {}
        with prism._directory(mods) as folder:
            # Budget the entire profile in stable order, even across UI batches.
            remaining = runtimes.MAX_TOTAL
            for row in sorted(rows, key=lambda m: (m["file"], not m["enabled"])):
                filename = row["file"] + ("" if row["enabled"] else ".disabled")
                info = os.stat(filename, dir_fd=folder, follow_symlinks=False)
                token = row["id"]
                if not prism._regular(info) or prism._token(filename, info) != token:
                    raise ValueError(CHANGED)
                size = info.st_size
                allowed = 0 < size <= min(runtimes.MAX_JAR, remaining)
                if allowed:
                    remaining -= size
                if token not in ids:
                    continue
                if not allowed:
                    results.append(dict(id=token, state="skipped"))
                    continue
                result, local = _read(folder, filename, token, size, records.get(row["file"]), source)
                result["id"] = token
                results.append(result)
                if source != "local" and result["state"] != "matched":
                    pending.append((result, local))
        if pending:
            current()
            try:
                (_modrinth if source == "modrinth" else _curseforge)(pending)
            except (*mod_sources._BAD, RecursionError, OSError):
                raise ValueError("The provider check was incomplete. Try again later.") from None
        current()
    except OSError:
        raise ValueError("Couldn’t read this instance. Refresh and check file access in Prism.") from None
    return dict(matches=results, curseforge=keyed)
