"""Owner-only Prism diagnostics. No log lines or settings leave this reader."""
from collections import deque
import hashlib
import json
import os
import re
import secrets
import threading
import time

import prism
import prism_client

ACTIONS = ("diagnose", "watch", "clearwatch", "working", "clearbaseline", "detectstatus", "clientruntime", "liveevents")
FIELDS = ("minecraft", "loader", "java", "memory", "mods")
LOCK = threading.Lock()
SAMPLE = 256 << 10
JVM = re.compile(r"hs_err_pid[0-9]+\.log")
DAY = 86400000

# Match the diagnostic at the start of a message or exception detail. In
# particular, never treat an arbitrary substring in a JVM argument as an error.
RULES = (
    ("archive", r"ZipException: (?:zip END header not found|invalid (?:LOC|CEN|END) header|zip file is empty|invalid entry CRC)|Invalid or corrupt jarfile\b"),
    ("lock", r"(?:OverlappingFileLockException|SessionLockException|AlreadyLockedException)\b|Failed to lock world\b|The process cannot access the file because it is being used by another process\b"),
    ("config", r"ConfigLoadingException\b|Failed (?:to load|loading) config file\b|MalformedJsonException\b"),
    ("arguments", r"Unrecognized VM option\b|Improperly specified VM option\b|Invalid initial heap size\b|Initial heap size set to a larger value than the maximum heap size\b"),
    ("registry", r"Failed to load registries due to above errors\b|Errors in currently selected datapacks prevented the world from loading\b"),
    ("java", r"UnsupportedClassVersionError\b|Unsupported class file major version\b|"
             r"Mod .{1,256} requires .{0,128}of 'Java' \(java\)"),
    ("reserve", r"Could not reserve enough space\b|Invalid maximum heap size\b"),
    ("threads", r"(?:OutOfMemoryError: )?unable to create native thread\b|"
                r"OutOfMemoryError: unable to create new native thread\b"),
    ("vram", r"(?:OutOfMemoryError: )?(?:out of (?:video|device) memory|VK_ERROR_OUT_OF_DEVICE_MEMORY|"
             r"GL_OUT_OF_MEMORY|out of graphics memory)\b"),
    ("heap", r"OutOfMemoryError: (?:Java heap space|GC overhead limit exceeded|"
             r"Requested array size exceeds VM limit)\b"),
    ("memory", r"OutOfMemoryError\b|Native memory allocation\b|"
               r"There is insufficient memory for the Java Runtime\b"),
    ("disk", r"No space left on device\b|There is not enough space on the disk\b|Disk quota exceeded\b"),
    ("access", r"AccessDeniedException\b|Permission denied\b|Access is denied\b"),
    ("duplicate", r"DuplicateMods?(?:Found)?Exception\b|Duplicate mods? (?:found|id)\b|"
                  r"Duplicate versions for mod\b"),
    ("dependencies", r"Missing (?:or unsupported )?mandatory dependencies\b|MissingModsException\b|"
                     r"(?:Incompatible mods found! )?Mod .{1,512} requires .{1,512}(?:which is missing|is not installed)"),
    ("conflict", r"Incompatible mods found!|ModResolutionException\b|MixinApplyError\b|"
                 r"Mixin apply failed\b|MixinTransformerError\b|InvalidMixinException\b|"
                 r"InjectionError\b|NoSuchMethodError\b|NoClassDefFoundError\b|ModLoadingException\b"),
    ("vintagefix", r"at org\.embeddedt\.vintagefix\.stitcher\.TurboStitcher\.getSlots\("),
    ("graphics", r"GLFW error 6554[23]\b|VK_ERROR_DEVICE_LOST\b|Failed to (?:create window|initialize OpenGL)\b"),
    ("native", r"EXCEPTION_ACCESS_VIOLATION\b|SIG(?:SEGV|BUS|ILL|ABRT)\b|"
               r"A fatal error has been detected by the Java Runtime Environment"),
    ("launch", r"Could not find or load main class\b|Could not create the Java Virtual Machine\b"),
)
PATTERNS = [(code, re.compile(pattern, re.I)) for code, pattern in RULES]
PREFIX = re.compile(r"^(?:\d\d:\d\d:\d\d(?:\.\d+)?\s*)?(?:\[[^\]]{1,128}\]\s*){1,6}:?\s*")
IGNORE = re.compile(r"\[(?:[^\]]{0,80}/)?(?:chat|system chat|warn(?:ing)?|info|debug|trace)\]", re.I)
EXIT = re.compile(r"Process (?:exited with code|ended with exit code) (-?\d{1,12})\.?$", re.I)
EXCEPTION = re.compile(r"^(?:[\w$]+\.)*([\w$]+(?:Exception|Error))(?::\s*(.*))?$")
GENERIC = ("conflict", "launch", "memory")
PRIORITY = {"report": 4, "jvm": 4, "log": 2, "launcher": 1}
INTERRUPTED = (130, 137, 143, -9, -15, -1073741510)


def _messages(raw):
    for line in raw.decode("utf-8", "replace").splitlines():
        if len(line) > 4096 or IGNORE.search(line):
            continue
        msg = PREFIX.sub("", line.strip()).lstrip("# ").removeprefix("Error: ").removeprefix("- ")
        if re.fullmatch(r"Process crashed(?: with exitcode -?\d{1,12})?\.?", msg, re.I):
            # Prism distinguishes a crash from a normal exit even if the code is zero.
            yield "exit", -1
            continue
        exit_code = EXIT.fullmatch(msg)
        if exit_code or msg.lower() in ("process was killed by user.", "process was killed by user",
                                        "process was killed.", "process was killed"):
            yield "exit", int(exit_code[1]) if exit_code else 143
            continue
        cause = msg.startswith("Caused by: ")
        msg = re.sub(r'^Exception in thread "[^"]+" ', "", msg.removeprefix("Caused by: "))
        exc = EXCEPTION.fullmatch(msg)
        if exc:
            msg = exc[1] + ": " + (exc[2] or "")
            details = exc[2] or ""
        else:
            details = ""
        for code, pattern in PATTERNS:
            if pattern.match(msg) or (details and pattern.match(details)):
                yield code, cause
                break


def _attempt(raw):
    """Keep the last attempt and whether an earlier recorded attempt failed."""
    previous = False
    codes, last = [], None
    for code, value in _messages(raw):
        if last is not None:
            previous |= last != 0
            codes, last = [], None
        if code == "exit":
            last = value
        elif value:  # Deepest cause first.
            if code in codes:
                codes.remove(code)
            codes.insert(0, code)
        elif code not in codes:
            codes.append(code)
    return codes, last, previous


def _analyse(samples, repeated=()):
    latest_exit, ranked, evidence, previous = None, {}, {}, False
    for source, (stamp, raw) in samples.items():
        codes, last, prior_failure = _attempt(raw)
        previous |= prior_failure
        if last is not None and (latest_exit is None or stamp >= latest_exit[0]):
            latest_exit = stamp, last
        if codes or source in ("report", "jvm"):
            evidence[source] = stamp
        for i, code in enumerate(codes):
            score = PRIORITY[source] + int(i == 0) - 4 * (code in GENERIC) - 2 * (code in repeated)
            if code not in ranked or score > ranked[code][0]:
                ranked[code] = score, source
    if latest_exit:
        stamp, status = latest_exit
        if status == 0:
            if any(ts > stamp for ts in evidence.values()):
                return "unknown", [], previous
            return "success", [], previous or any(k in evidence for k in ("report", "jvm"))
    if latest_exit and latest_exit[1] in INTERRUPTED:
        best = max(ranked, key=lambda code: ranked[code][0], default=None)
        if not best or best in GENERIC or best in repeated:
            return "interrupted", [], previous
    if not ranked:
        return "unknown", [], previous
    ordered = sorted(ranked, key=lambda code: -ranked[code][0])
    top = ranked[ordered[0]][0]
    if len({src for score, src in ranked.values() if score == top}) > 1:
        return "unknown", [], previous
    findings = [dict(code=code, source=ranked[code][1],
                     confidence="medium" if code in GENERIC or code in repeated else "high")
                for code in ordered[:3]]
    return "found", findings, previous


def _digest(value):
    return hashlib.sha256(json.dumps(value, sort_keys=True).encode()).hexdigest()


def _latest(folder, pattern, now):
    newest = (0, "")
    with os.scandir(folder) as entries:
        for index, entry in enumerate(entries):
            if index >= 512:
                raise ValueError
            if pattern.fullmatch(entry.name):
                stamp = entry.stat(follow_symlinks=False).st_mtime_ns
                if stamp // 10**6 <= now:
                    newest = max(newest, (stamp, entry.name))
    return newest[1]


def _edge(fd, size):
    data = os.pread(fd, min(4096, size), max(0, size - 4096))
    if len(data) != min(4096, size):
        raise ValueError
    return hashlib.sha256(data).hexdigest()


def _read(folder, name, previous, start, now, head, snapshot):
    info = os.stat(name, dir_fd=folder, follow_symlinks=False)
    if not prism._regular(info):
        raise ValueError
    token = prism._token(name, info)
    size, stamp = info.st_size, info.st_mtime_ns // 10**6
    with os.fdopen(os.open(name, prism.READ_FLAGS, dir_fd=folder), "rb") as stream:
        fd = stream.fileno()
        if token != prism._token(name, os.fstat(fd)):
            raise ValueError
        identity = _digest([name, info.st_dev, info.st_ino])
        mark = dict(id=identity, size=size, edge=_edge(fd, size)) if snapshot else None
        data = None
        if not snapshot and start <= stamp <= now and size:
            offset = 0
            if previous and previous["id"] == identity and size >= previous["size"]:
                old = previous["size"]
                if _edge(fd, old) == previous["edge"]:
                    offset = old
            if size > offset:
                length = min(SAMPLE, size - offset)
                raw = os.pread(fd, length, offset if head else size - length)
                if len(raw) != length:
                    raise ValueError
                if not head and size - offset > SAMPLE:
                    # The clipped line may have lost its chat or warning prefix.
                    raw = raw.partition(b"\n")[2]
                data = info.st_mtime_ns, raw
        if token != prism._token(name, os.fstat(fd)):
            raise ValueError
        return mark, data


def _scan(instance, game, launch, watch, snapshot=False):
    now = time.time_ns() // 10**6
    start = max(launch, now - 7 * DAY, watch.get("start", 0))
    samples, marks, skipped = {}, {}, False
    for source, directory, target in (("report", game / "crash-reports", prism.REPORT),
                                      ("jvm", game, JVM), ("log", game / "logs", "latest.log"),
                                      ("launcher", instance, "launcher.log")):
        try:
            with prism._directory(directory) as folder:
                name = target if isinstance(target, str) else _latest(folder, target, now)
                if not name:
                    continue
                prev = watch.get("marks", {}).get(source)
                mark, sample = _read(folder, name, prev, start, now, source in ("report", "jvm"), snapshot)
                marks[source] = mark
                if sample:
                    samples[source] = sample
        except FileNotFoundError:
            pass
        except (ValueError, OSError):
            skipped = True
    return samples, marks, skipped


def _settings(raw, game, version):
    # Compare only enabled JARs. Prefer Prism’s version metadata and retain
    # the file token to catch unindexed mods and same-name replacements.
    metadata = prism._metadata(game / "mods")
    cfg = dict(line.split("=", 1) for line in raw.decode().splitlines() if "=" in line)
    mods = []
    try:
        with prism._directory(game / "mods") as folder, os.scandir(folder) as entries:
            for index, entry in enumerate(entries):
                if index >= 2048:
                    raise ValueError
                if entry.name.lower().endswith(".jar"):
                    info = entry.stat(follow_symlinks=False)
                    if not prism._regular(info):
                        raise ValueError
                    release = metadata.get(entry.name, ("", ""))[1]
                    mods.append((prism._token(entry.name, info), release))
    except FileNotFoundError:
        pass
    return dict(minecraft=_digest(version["minecraft"]),
                loader=_digest([version["loader"], version["loader_version"]]),
                java=_digest([cfg.get(k) for k in ("OverrideJava", "OverrideJavaLocation", "JavaPath", "JavaVersion")]),
                memory=_digest([cfg.get(k) for k in prism.MEMORY]), mods=_digest(sorted(mods)))


def _load(root, key):
    try:
        with prism._directory(root / "prism-diagnostics") as folder:
            return json.loads(prism._read(folder, key, 16384)[0])
    except FileNotFoundError:
        return {}


def _save(root, key, state):
    with prism._directory(root / "prism-diagnostics", create=True) as folder:
        if not state:
            try:
                os.unlink(key, dir_fd=folder)
            except FileNotFoundError:
                pass
            return
        temp = ".save-" + secrets.token_hex(12)
        try:
            prism._new_file(folder, temp, json.dumps(state).encode())
            os.replace(temp, key, src_dir_fd=folder, dst_dir_fd=folder)
        finally:
            try:
                os.unlink(temp, dir_fd=folder)
            except FileNotFoundError:
                pass


def _live(instance):
    game = prism.world_game_folder(instance)
    now = time.time_ns() // 10**6
    results, skipped = [], False
    for source, directory, name in (("log", game / "logs", "latest.log"), ("launcher", instance, "launcher.log")):
        try:
            with prism._directory(directory) as folder:
                _, sample = _read(folder, name, None, 0, now, False, False)
            if sample:
                events = deque(maxlen=24)
                for code, value in _messages(sample[1]):
                    if code == "exit":
                        code = "success" if value == 0 else "interrupted" if value in INTERRUPTED else "failed"
                    events.append(code)
                results.append(dict(source=source, modified=sample[0] // 10**6, events=list(events)))
        except FileNotFoundError:
            pass
        except (ValueError, OSError):
            skipped = True
    return dict(logs=results, skipped=skipped)


def _handle(root, name, action):
    instance = prism.INSTANCES / name
    with prism._directory(instance) as folder:
        raw = prism._read(folder, "instance.cfg")[0]
        if action == "clientruntime":
            return prism_client.runtime(raw)
        if action == "liveevents":
            return _live(instance)
        launch = prism._number(prism._config(raw).get("lastLaunchTime", ""))
        if launch < 10**11:
            launch *= 1000
        info = os.fstat(folder)
        key = _digest([name, info.st_dev, info.st_ino]) + ".json"
        state = _load(root, key)
        watch, good = state.get("watch", {}), state.get("good", {})
        if action == "working" or (action == "diagnose" and good):
            version = prism._version(folder)
    game = prism.world_game_folder(instance)
    result = dict(state="ready", skipped=False, previous=False, findings=[], changes=[])
    if action in ("clearwatch", "clearbaseline"):
        state.pop("watch" if action == "clearwatch" else "good", None)
    elif action == "watch":
        start = time.time_ns() // 10**6
        _, marks, skipped = _scan(instance, game, launch, {}, snapshot=True)
        if skipped:
            raise ValueError  # Preserve any existing watch when the starting snapshot is incomplete.
        state["watch"] = dict(start=start, id=secrets.token_hex(12), marks=marks)
    elif action in ("working", "diagnose"):
        samples, present, skipped = _scan(instance, game, launch, watch)
        result["skipped"] = skipped
        if action == "working":
            clues = {code for _, data in samples.values() for code in _attempt(data)[0]}
            state["good"] = dict(settings=_settings(raw, game, version), clues=sorted(clues))
        else:
            if samples:
                result["state"], result["findings"], result["previous"] = _analyse(samples, good.get("clues", []))
            else:
                result["state"] = "unchanged" if present and watch else "no-log"
            if good:
                try:
                    current = _settings(raw, game, version)
                    result["changes"] = [k for k in FIELDS if good["settings"][k] != current[k]]
                except (OSError, ValueError):
                    result["skipped"] = True
    if action not in ("diagnose", "detectstatus"):
        _save(root, key, state)
    return dict(result, watching="watch" in state, baseline="good" in state)


def handle(root, name, action):
    with LOCK:
        try:
            return _handle(root, name, action)
        except (OSError, ValueError, KeyError, TypeError, OverflowError, AttributeError, RecursionError):
            raise ValueError("Couldn’t check this profile. Refresh Prism and check for linked or unreadable files.") from None
