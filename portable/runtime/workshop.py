"""Local owner's workshop. Never accept paths, download URLs or launch flags from guests."""
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import subprocess
import tempfile
import threading
import zipfile

from access import write
import custom_packs
import installed_mods
import mod_updates
import pack_review
import prism
import prism_diagnostics
import prism_worlds
import runtimes

MAX_EXPORT = 8 * 1024**2
LAUNCHER = "/usr/bin/prismlauncher"
JOBS = {}
LOCK = threading.Lock()


def _instance(value):
    if (not isinstance(value, str) or not 1 <= len(value) <= 255 or not value.isprintable()
            or value.startswith((".", "-", "_")) or any(c in value for c in "/\\:")):
        raise ValueError("Choose a local instance.")
    return value


def download(root, key, receipt=None):
    if not isinstance(key, str) or not runtimes.REVISION.fullmatch(key):
        raise ValueError("Choose an exported pack.")
    try:
        with prism._directory(root / "exports") as folder:
            data, _ = prism._read(folder, key + ".mrpack", MAX_EXPORT)
        if (hashlib.sha256(data).hexdigest() != key or
                (receipt and hashlib.sha512(data).hexdigest() != receipt)):
            raise ValueError()
        return data
    except (ValueError, OSError):
        raise ValueError("The export changed or is missing. Export the pack again.") from None


def _save(root, data):
    if not 0 < len(data) <= MAX_EXPORT:
        raise ValueError("This pack has too many entries.")
    key = hashlib.sha256(data).hexdigest()
    with prism._directory(root / "exports", create=True) as folder:
        temp = ".build-" + secrets.token_hex(16)
        try:
            prism._new_file(folder, temp, data)
            os.replace(temp, key + ".mrpack", src_dir_fd=folder, dst_dir_fd=folder)
        finally:
            try:
                os.unlink(temp, dir_fd=folder)
            except FileNotFoundError:
                pass
    return key


def _plan(data):
    """Only parse the manifest just produced by our exporter, never an uploaded file."""
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        index = json.loads(z.read("modrinth.index.json"))
        missing = (json.loads(z.read("game-harbor.missing.json"))
                   if "game-harbor.missing.json" in z.namelist() else [])
    game, loader = (index["dependencies"][k] for k in ("minecraft", "fabric-loader"))
    if not runtimes.MC.fullmatch(game) or not runtimes.LOADER.fullmatch(loader):
        raise ValueError("Choose a supported Minecraft Java and Fabric version.")
    server, clients, seen = {}, 0, set()
    def add(digest, size, client, host):
        nonlocal clients
        if (not re.fullmatch("[0-9a-f]{128}", digest) or digest in seen or
                type(size) is not int or not 0 < size <= runtimes.MAX_JAR or not (client or host)):
            raise ValueError("Check for duplicate or invalid mods in this profile.")
        seen.add(digest)
        clients += int(client)
        if host:
            server[digest] = size
    for f in index["files"]:
        env = f.get("env", {})
        add(f["hashes"]["sha512"], f["fileSize"], env.get("client", "required") == "required",
            env.get("server", "required") == "required")
    for f in missing:
        add(f["sha512"], f["size"], f["side"] in ("client", "both"), f["side"] in ("server", "both"))
    if len(server) > runtimes.MAX_MODS or sum(server.values()) > runtimes.MAX_TOTAL:
        raise ValueError("The server exceeds the limit of 500 mods or 1.5 GiB.")
    return game, loader, clients, server, [item["name"] for item in missing if item["side"] != "server"]


def _stage_local(name, folder, required):
    """Match hashes in the pinned instance. Ignore every path from the exported archive."""
    todo = dict(required)
    with prism._directory(prism.game_folder(prism.INSTANCES / name) / "mods") as source:
        for filename, token in prism._mods(source):
            if not todo:
                break
            if not filename.endswith(".jar"):
                continue
            with os.fdopen(os.open(filename, prism.READ_FLAGS, dir_fd=source), "rb") as handle:
                st = os.fstat(handle.fileno())
                if not prism._regular(st) or prism._token(filename, st) != token:
                    raise ValueError("The installed mods changed. Refresh your pack.")
                if st.st_size not in todo.values():
                    continue
                digest = hashlib.file_digest(handle, "sha512").hexdigest()
                if todo.get(digest) != st.st_size:
                    continue
                handle.seek(0)
                path = folder / (digest + ".jar")
                with path.open("xb") as out:
                    remaining = st.st_size
                    while remaining:
                        block = handle.read(min(remaining, 1024**2))
                        if not block:
                            raise ValueError("An installed mod changed while copying.")
                        remaining -= out.write(block)
                with path.open("rb") as check:
                    if hashlib.file_digest(check, "sha512").hexdigest() != digest:
                        raise ValueError("An installed mod changed while copying.")
                with path.open("rb") as stream:
                    descriptor = custom_packs._descriptor(stream)
                if not descriptor:
                    raise ValueError("A mod is missing its Fabric descriptor. Review the server mods.")
                if descriptor.get("environment", "*") not in ("*", "server"):
                    raise ValueError("A client mod was marked for the server. Review the mod list.")
                del todo[digest]
    if todo:
        raise ValueError("Some server mods are missing or changed. Refresh the instance first.")


def _prepare(root, name, revision, game, loader, server, key, receipt, missing):
    profiles = root / "profiles"
    with prism._directory(profiles, create=True):
        pass
    if shutil.disk_usage(profiles).free < sum(server.values()) + 512 * 1024**2:
        raise ValueError("Free space on the host before preparing the server.")
    launcher = runtimes._launcher(game, loader) if server else b""
    with tempfile.TemporaryDirectory(dir=profiles, prefix=".custom-") as temp:
        folder = Path(temp)
        manifest = dict(title="Custom pack · " + key[:8], version=game, loader="Fabric " + loader,
                        launcher="", custom=key, pack=receipt, files=server, missing=missing)
        if server:
            (folder / "server.jar").write_bytes(launcher)
            (folder / "mods").mkdir(mode=0o700)
            _stage_local(name, folder / "mods", server)
            manifest["launcher"] = hashlib.sha512(launcher).hexdigest()
        else:
            manifest["clientOnly"] = True
        encoded = json.dumps(manifest, sort_keys=True, separators=(",", ":")).encode()
        if len(encoded) > 128 * 1024:
            raise ValueError("This pack has too many mod references.")
        if custom_packs.inspect_instance(name)["revision"] != revision:
            raise ValueError("This profile changed during preparation. Refresh it and try again.")
        (folder / "profile.json").write_bytes(encoded)
        return runtimes._publish(root, folder, encoded, manifest, len(launcher))["revision"]


def _worker(root, key, body):
    def update(**fields):
        with LOCK:
            JOBS[key][1].update(fields)
    try:
        name, revision = body["instance"], body["revision"]
        data, _ = custom_packs.export(name, revision, body["sides"])
        game, loader, clients, server, missing = _plan(data)
        export = _save(root, data)
        receipt = hashlib.sha512(data).hexdigest()
        profile = ""
        if body["action"] == "prepare":
            update(message="Checking the server mods and matching Minecraft…")
            profile = _prepare(root, name, revision, game, loader, server, export, receipt, missing)
        update(state="ready", url=f"/export/{export}.mrpack", version=game, loader="Fabric " + loader,
               syncCode="GH2." + receipt, missing=missing, revision=profile,
               serverMods=len(server), clientMods=clients,
               message="Server profile ready." if profile else "Your pack is ready to share.")
    except Exception as e:
        update(state="failed", message=str(e) if type(e) is ValueError else
               "Could not verify the selected mods. Check disk space, file access and the pack.")


def _favourites(root, change=None):
    # The owner dashboard's loopback port can change on every start.
    path = root / "prism-favourites.json"
    with LOCK:
        try:
            if path.is_symlink() or path.stat().st_size > 512 * 1024:
                raise ValueError
            ids = json.loads(path.read_text())
            if not isinstance(ids, list) or len(ids) > 256:
                raise ValueError
            for value in ids:
                _instance(value)
        except FileNotFoundError:
            ids = []
        except (OSError, ValueError, RecursionError):
            if change is None:
                return None
            raise ValueError("Unable to read saved Prism favourites.") from None
        if change:
            name, enabled = change
            if enabled and name not in ids:
                if len(ids) >= 256:
                    raise ValueError("Remove a favourite before adding another.")
                ids.append(name)
            if not enabled and name in ids:
                ids.remove(name)
            write(path, json.dumps(ids, ensure_ascii=False))
        return ids


# Pass only fixed launcher actions. Prism chooses the target for imports.
IMPORT_NAME = re.compile(r"(?i)[a-z0-9_+@()\[\]!-][a-z0-9_+@() .\[\],!~-]{0,155}\.(?:zip|mrpack|jar)")
IMPORT_DIR = Path.home().resolve() / "Downloads"


def _imports():
    rows = []
    with prism._directory(IMPORT_DIR) as folder:
        for name in os.listdir(folder):
            if not IMPORT_NAME.fullmatch(name):
                continue
            try:
                info = os.stat(name, dir_fd=folder, follow_symlinks=False)
            except OSError:
                continue
            if prism._regular(info) and 0 < info.st_size <= 512 << 20:
                rows.append((info.st_mtime_ns, dict(file=name, size=info.st_size, id=prism._token(name, info))))
    rows.sort(key=lambda item: item[0], reverse=True)
    return [row for _, row in rows[:100]]


def _handoff(body):
    if body == {"action": "imports"}:
        return dict(files=_imports())
    if body.get("confirm") is not True:
        raise ValueError("Confirm before opening Prism.")
    data = {k: v for k, v in body.items() if k not in ("action", "confirm")}
    if not all(isinstance(v, str) for v in data.values()):
        raise ValueError("Choose a Prism action.")
    program = [LAUNCHER]
    if set(data) == {"instance"}:
        args = ["--show", _instance(prism.primary_editor_id(_instance(data["instance"])))]
    elif set(data) == {"ref"}:
        ident, flatpak = prism.resolve_library(data["ref"])
        if flatpak:
            program = ["/usr/bin/flatpak", "run", "org.prismlauncher.PrismLauncher"]
        args = ["--show", _instance(ident)]
    elif set(data) == {"file"}:
        selected = next((r for r in _imports() if r["id"] == data["file"]), None)
        if not selected:
            raise ValueError("File changed. Refresh Downloads and choose it again.")
        args = ["--import", str(IMPORT_DIR / selected["file"])]
    elif set(data) == {"slug"} and re.fullmatch("[A-Za-z0-9_-]{1,64}", data["slug"]):
        args = ["--import", "modrinth://modpack/" + data["slug"]]
    elif set(data) == {"project", "release"} and all(re.fullmatch("[1-9][0-9]{0,8}", v) for v in data.values()):
        args = ["--import", "curseforge://install?addonId=" + data["project"] + "&fileId=" + data["release"]]
    elif data == {"section": "catalog"}:
        args = ["--show-window"]
    else:
        raise ValueError("Choose an import file, Modrinth slug or numeric CurseForge IDs.")
    if (not ({"ref", "instance"} & data.keys()) and not os.access(LAUNCHER, os.X_OK)
            and prism.FLATPAK.is_dir()):
        # Forward only the file that was explicitly selected, never the whole folder.
        program = ["/usr/bin/flatpak", "run"]
        if "file" in data:
            program.append("--file-forwarding")
            args = ["--import", "@@", args[1], "@@"]
        program.append("org.prismlauncher.PrismLauncher")
    process = subprocess.Popen(program + args, cwd=Path.home(), start_new_session=True,
                               stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    threading.Thread(target=process.wait, daemon=True).start()
    return dict(requested=True)


def _hosted(h, server):
    from app import minecraft_rooms
    import technic_server
    if isinstance(server, str) and server:
        for room in minecraft_rooms(h, required_id=server):
            for offer in technic_server.offers():
                suffix = "." + offer["project"] + "." + offer["release"]
                if room["Session"].startswith("GT1.") and room["Session"].endswith(suffix):
                    return room["Session"], room["Address"], offer
    raise ValueError("Check that this server is still running with the original pack.")


def _join_hosted(h, server):
    session, address, offer = _hosted(h, server)

    def destination():
        if _hosted(h, server)[:2] != (session, address):
            raise ValueError("The server changed. Choose Join my server again.")
        return address

    request = dict(Source="technic", Op="review", Project=offer["project"],
                   Version=offer["release"], Confirm=True)
    return _start_packhub(h.root, request, destination)


def _packhub_worker(job, request, destination=None):
    import mod_sources

    def update(**kw):
        with LOCK:
            JOBS[job][1].update(kw)

    try:
        launcher = Path(__file__).resolve().parent / "harbor-community-client"
        if not launcher.is_file() or launcher.is_symlink():
            raise ValueError("Install the bundled Linux community client to browse and install modpacks.")
        installing = request["Op"] == "install"
        if installing and not prism.LOCK.acquire(blocking=False):
            raise ValueError("Finish the other Prism operation first.")
        try:
            if installing:
                prism.require_primary()
                prism._idle()
            data = dict(Request=request, Hosted=bool(destination), Instances=str(prism.INSTANCES), Downloads=str(IMPORT_DIR),
                        Key=mod_sources._KEY if request["Source"] in ("curseforge", "local", "ftb") else "")
            env = {k: os.environ[k] for k in ("HOME", "XDG_DATA_HOME", "XDG_CONFIG_HOME") if k in os.environ}
            with subprocess.Popen([str(launcher), "--pack-hub"], cwd=launcher.parent, env=env,
                                  stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL) as process:
                process.stdin.write(json.dumps(data).encode() + b"\n")
                process.stdin.flush()
                result = None
                for line in process.stdout:
                    item = json.loads(line)
                    if item.get("checkIdle"):
                        idle = False
                        try:
                            prism.require_primary()
                            prism._idle()
                            idle = installing and data["Instances"] == str(prism.INSTANCES)
                        finally:
                            process.stdin.write(json.dumps(idle).encode() + b"\n")
                            process.stdin.flush()
                    elif "progress" in item:
                        update(progress=item["progress"])
                    else:
                        result = item
                if process.wait() or not isinstance(result, dict):
                    raise ValueError("The modpack helper stopped. Check the installed version and retry.")
            if result.get("error"):
                raise ValueError(result["error"])
            if destination:
                name = _instance(result.get("profile"))
                update(progress="Starting Minecraft…")
                play(name, prism._instance(name)["playRevision"], destination=destination)
                result = dict(launched=True)
            update(state="done", result=result)
        finally:
            if installing:
                prism.LOCK.release()
    except ValueError as error:
        update(state="failed", message=str(error) or "Check the pack and try again.")
    except Exception:
        update(state="failed", message="Could not complete the modpack request. Check the helper and Downloads.")


def _start_packhub(root, request, destination=None):
    if (not isinstance(request, dict) or request.get("Confirm") is not True
            or request.get("Op") not in ("search", "versions", "review", "install")
            or request.get("Source") not in ("local", "modrinth", "curseforge", "atlauncher", "technic", "ftb")
            or set(request) - {"Source","Op","Project","Version","Query","Options","SkipIntro","Token","Target","Confirm","Reuse"}
            or len(json.dumps(request)) > 6000):
        raise ValueError("Review the modpack request.")
    job = secrets.token_hex(16)
    with LOCK:
        if any(row["state"] == "preparing" for _, row in JOBS.values()):
            raise ValueError("One pack is already being checked.")
        while len(JOBS) >= 32:
            JOBS.pop(next(iter(JOBS)))
        JOBS[job] = (root, dict(state="preparing"))
    threading.Thread(target=_packhub_worker, args=(job, request, destination), daemon=True).start()
    return dict(job=job)


def handle(h, body):
    if body is None:
        return dict(prism.listing(), favourites=_favourites(h.root))
    if not isinstance(body, dict):
        raise ValueError("Select an action.")
    action, root = body.get("action"), h.root
    if action == "joinHosted" and set(body) == {"action", "server"}:
        return _join_hosted(h, body["server"])
    if action == "packhub":
        return _start_packhub(root, body.get("pack"))
    if action in ("assetsearch", "assetreview", "assetsave"):
        import prism_assets
        return prism_assets.handle(body)
    if action in ("handoff", "imports"):
        try:
            return _handoff(body)
        except OSError:
            raise ValueError("Check Downloads and your Prism installation on this PC.") from None
    if action == "status":
        job = body.get("job")
        with LOCK:
            if not isinstance(job, str) or job not in JOBS or JOBS[job][0] != root:
                raise ValueError("This job has expired. Review your pack again.")
            return JOBS[job][1].copy()
    name = _instance(body.get("instance"))
    if action == "favourite" and set(body) == {"action", "instance", "enabled"} and type(body["enabled"]) is bool:
        return dict(favourites=_favourites(root, (name, body["enabled"])))
    if action in prism_diagnostics.ACTIONS and set(body) == {"action", "instance"}:
        return prism_diagnostics.handle(root, name, action)
    if action == "identify":
        return installed_mods.identify(name, body)
    if action in ("updates", "updateplan", "updatecopy"):
        return mod_updates.handle(h.root, name, body)
    if action in ("packversions", "packcompare", "loadercheck"):
        return pack_review.handle(name, body)
    if action in ("files", "picture", "icon", "pack"):
        fields = {"files": {"section"}, "picture": {"file"}, "icon": set(),
                  "pack": {"section", "file", "revision", "enabled", "confirm"}}
        if set(body) != {"instance", "action"} | fields[action]:
            raise ValueError("Check your Prism selection and try again.")
        if action != "pack":
            return prism.browse(name, action, body)
    if action in ("mod", "memory", "duplicate", "pack"):
        with LOCK:
            if any(row["state"] == "preparing" for _, row in JOBS.values()):
                raise ValueError("Wait for the pack to finish before editing.")
            prism.handle(body)
        return dict(ok=True)
    if action == "inspect":
        return custom_packs.inspect_instance(name)
    rev = body.get("revision")
    if not isinstance(rev, str) or not runtimes.REVISION.fullmatch(rev):
        raise ValueError("Refresh this profile to check its mods.")
    if action == "play" and body.get("confirm") is True and (set(body) == {"instance","action","revision","confirm"} or
                                                         (set(body) == {"instance","action","revision","confirm","skipBackup"}
                                                          and body["skipBackup"] is True)):
        play(name, rev, skip_backup=body.get("skipBackup", False))
        return dict(ok=True)
    if action not in ("prepare", "export") or set(body) != {"action", "instance", "revision", "sides"}:
        raise ValueError("Choose a workshop action.")
    sides = body["sides"]
    if not isinstance(sides, dict) or any(v not in ("both","client","server") for v in sides.values()):
        raise ValueError("Choose where each mod runs.")
    job = secrets.token_hex(16)
    with LOCK:
        if any(row["state"] == "preparing" for _, row in JOBS.values()):
            raise ValueError("One pack is already being checked.")
        while len(JOBS) >= 32:
            JOBS.pop(next(iter(JOBS)))
        JOBS[job] = (root, dict(state="preparing", message="Matching enabled mods to published releases…"))
    threading.Thread(target=_worker, args=(root, job, body), daemon=True).start()
    return dict(job=job)


def play(name, rev, *, skip_backup=False, restored=None, quick=False, destination=None):
    _instance(name)
    if not prism.LOCK.acquire(blocking=False):
        raise ValueError("Wait for the current Prism operation to finish before playing.")
    try:
        prism.require_primary()
        try:
            current = prism._instance(name)
        except (OSError, ValueError):
            raise ValueError("Choose an available Prism instance.") from None
        # Keep the full Fabric review when available. Other loaders have
        # no export manifest, so pin their config, components and mod files.
        launch_revision = current["playRevision"]
        if launch_revision and launch_revision != rev and current["loader"] == "fabric":
            launch_revision = custom_packs.inspect_instance(name)["revision"]
        if not launch_revision or launch_revision != rev:
            raise ValueError("The profile changed. Review the mods again before playing.")
        baseline = None
        if skip_backup:
            # Consent skips the pre-launch copy only. Keep watching readable saves.
            try:
                prism._idle()
                _, baseline = prism_worlds.live_worlds(name)
            except (OSError, ValueError):
                pass
        else:
            try:
                baseline = prism_worlds.before_play(name)
            except ValueError as error:
                raise ValueError(f"Prism backup unavailable. {error}") from None
            except OSError:
                raise ValueError("Prism backup unavailable. Check for linked folders, disk space or file access.") from None
        args = [LAUNCHER, "-l", name]
        if restored:
            folder = restored["folder"]
            _, live = prism_worlds.live_worlds(name)
            if (not prism_worlds.NAME.fullmatch(folder) or not baseline or
                    baseline.get(folder) != restored["token"] or live.get(folder) != restored["token"] or
                    prism._instance(name)["playRevision"] != rev):
                raise ValueError("The restored world or profile changed. Review it in Prism before playing.")
            prism._idle()
            if quick:
                args = [LAUNCHER, "--launch", name, "--world", folder]
        prism.primary_editor_id(name)
        if prism._instance(name)["playRevision"] != current["playRevision"]:
            raise ValueError("The profile changed. Refresh and review before playing.")
        if destination:
            args.extend(["--server", destination()])
        try:
            process = subprocess.Popen(args, cwd=Path.home(), start_new_session=True,
                                       stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                                       stderr=subprocess.DEVNULL)
        except OSError:
            raise ValueError("Install native Prism Launcher to sign in and play on this PC.") from None
        if baseline is not None:
            prism_worlds.after_play(name, current, baseline, process)
        else:
            threading.Thread(target=process.wait, daemon=True).start()
    finally:
        prism.LOCK.release()
