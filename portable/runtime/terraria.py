"""Local-owner Terraria host. Expose handle only via the authenticated local API."""
import atexit
import hashlib
import json
import tempfile
import terraria_install
import fcntl
import ipaddress
import os
from pathlib import Path
import re
import secrets
import socket
import subprocess
import threading
import time

NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9 _.-]{0,31}")
INSTALL = "Install the native Linux version of Terraria in Steam and verify its game files."


def libraries():
    """The steamapps folder of every Steam library, including Flatpak and Debian installs."""
    roots = set()
    for name in (".local/share/Steam", ".steam/steam", ".steam/debian-installation", ".var/app/com.valvesoftware.Steam/.local/share/Steam"):
        path = (Path.home()/name).resolve()
        roots.add(path)
        try:
            text = (path/"steamapps/libraryfolders.vdf").read_text()
        except (OSError, UnicodeError):
            continue
        for lib in re.findall(r'(?im)^\s*"path"\s+"(/[^"\n]+)"', text):
            roots.add(Path(lib).resolve())
    return [root/"steamapps" for root in sorted(roots)]


def steam_server():
    for apps in libraries():
        try:
            manifest = (apps/"appmanifest_105600.acf").read_text()
            if not all(re.search(r'(?im)^\s*"'+k+r'"\s+"'+v+r'"\s*$', manifest)
                       for k, v in (("appid", "105600"), ("installdir", "Terraria"), ("StateFlags", "4"))):
                continue
            exe = apps/"common/Terraria/TerrariaServer.bin.x86_64"
            if exe.is_file() and exe.resolve() == exe and os.access(exe, os.X_OK):
                return exe
        except (OSError, UnicodeError):
            continue
    return None


def free_port(bind):
    for port in range(7777, 7817):
        with socket.socket() as sock:
            try:
                sock.bind((bind, port))
            except OSError:
                continue
            return port
    raise ValueError("No free Terraria port on this home network. Check the connection and try again.")


def listening(pid, address, port):
    """Require a real TCP listener owned by this child, not another process on the port."""
    target = f"{int.from_bytes(socket.inet_aton(address), 'little'):08X}:{port:04X}"
    proc = Path("/proc")/str(pid)
    try:
        sockets = {"socket:["+cols[9]+"]" for line in (proc/"net/tcp").read_text().splitlines()[1:]
                   if len(cols := line.split()) >= 10 and cols[1] == target and cols[3] == "0A"}
        if sockets:
            for fd in (proc/"fd").iterdir():
                try:
                    if os.readlink(fd) in sockets:
                        return True
                except FileNotFoundError:
                    continue
    except OSError:
        pass
    return False


# auto: after a clean stop. start: whatever was on disk before a start, in case it ends badly.
KEEP = dict(auto=6, start=3)
SNAPSHOT = re.compile(r"(auto|start|manual)-([0-9]{19})-([a-f0-9]{64})\.wld")
WORLD_LIMIT = 256 << 20


def world_file(path):
    return not path.is_symlink() and path.is_file() and 0 < path.stat().st_size <= WORLD_LIMIT


def profile(body):
    name = body.get("name")
    if not isinstance(name, str) or not NAME.fullmatch(name) or name.endswith((" ", ".")):
        raise ValueError("Use 1–32 letters, digits, spaces, periods, hyphens or underscores for the world.")
    players, size, difficulty = body.get("players", 8), body.get("size", 1), body.get("difficulty", 0)
    if any(type(n) is not int for n in (players, size, difficulty)) or not (
            1 <= players <= 32 and size in (1, 2, 3) and 0 <= difficulty <= 3):
        raise ValueError("Check the player limit, size and difficulty.")
    seed, message = body.get("seed", ""), body.get("message", "")
    if not isinstance(seed, str) or not re.fullmatch(r"[A-Za-z0-9 ._-]{0,40}", seed):
        raise ValueError("Use up to 40 letters, digits, spaces, dots, underscores or hyphens for the seed.")
    if not isinstance(message, str) or not re.fullmatch(r"[\w !.,?'\-]{0,100}", message):
        raise ValueError("Check the welcome message. Use up to 100 characters and no line breaks.")
    modded, mods = body.get("modded", False), body.get("mods", "")
    if (type(modded) is not bool or not isinstance(mods, str) or
            (mods and (not modded or not re.fullmatch(r"[1-9][0-9]{0,17}(,[1-9][0-9]{0,17}){0,63}", mods)
                       or len(set(mods.split(","))) != len(mods.split(","))))):
        raise ValueError("Choose up to 64 distinct tModLoader Workshop IDs.")
    return dict(name=name, players=players, size=size, difficulty=difficulty,
                seed=seed, message=message, modded=modded, mods=mods)


def workshop_files():
    result = {}
    for apps in libraries():
        base = apps/"workshop/content/1281930"
        if not base.is_dir() or base.resolve() != base:
            continue
        for path in base.iterdir():
            if not re.fullmatch(r"[1-9][0-9]{0,17}", path.name) or path.is_symlink() or not path.is_dir():
                continue
            for folder in [path] + [v for v in path.iterdir() if not v.is_symlink() and v.is_dir()][:31]:
                for f in folder.glob("*.tmod"):
                    if world_file(f):
                        result[path.name] = f.stem
                        break
            if len(result) >= 500:
                return result
    return result


def snapshots(folder):
    if folder.is_symlink() or not folder.is_dir():
        return []
    return sorted((p.name for p in folder.iterdir() if SNAPSHOT.fullmatch(p.name) and world_file(p)),
                  key=lambda n: n.split("-")[1], reverse=True)


def copy_world(src, dest, kind):
    if not world_file(src):
        raise ValueError("Choose a saved Terraria world or backup.")
    folder = dest if kind != "restore" else dest.parent
    if folder.is_symlink() or folder.resolve() != folder.absolute():
        raise ValueError("Choose a local backup folder without links.")
    folder.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=folder) as tmp:
        digest, size = hashlib.sha256(), 0
        with os.fdopen(os.open(src, os.O_RDONLY | os.O_NOFOLLOW), "rb") as source:
            while chunk := source.read(1024*1024):
                size += len(chunk)
                if size > WORLD_LIMIT:
                    raise ValueError("This Terraria save is too large.")
                digest.update(chunk)
                tmp.write(chunk)
        tmp.flush()
        os.fsync(tmp.fileno())
        if kind == "restore":
            if not size or digest.hexdigest() != SNAPSHOT.fullmatch(src.name)[3]:
                raise ValueError("This backup changed. Choose a different backup.")
        else:
            newest = next(iter(snapshots(folder)), "")
            if kind in KEEP and newest and SNAPSHOT.fullmatch(newest)[3] == digest.hexdigest():
                if kind == "auto" and newest.startswith("start-"):
                    # The server loaded it and shut down cleanly, so it is a good save after all.
                    better = newest.replace("start-", "auto-", 1)
                    kept = (folder/(newest+".pinned")).is_file()
                    if kept:  # Pin the new name first, so an interruption never leaves it unprotected.
                        (folder/(better+".pinned")).touch(mode=0o600)
                    os.rename(folder/newest, folder/better)
                    if kept:
                        (folder/(newest+".pinned")).unlink()
                return  # Another copy of the same save would only push older ones out.
            dest = folder/f"{kind}-{time.time_ns()}-{digest.hexdigest()}.wld"
        os.link(tmp.name, dest)  # Atomic creation, never overwrite a world.
    if kind in KEEP:
        for old in [n for n in snapshots(folder) if n.startswith(kind+"-") and not (folder/(n+".pinned")).is_file()][KEEP[kind]:]:
            (folder/old).unlink()


class Terraria:
    def __init__(self, root):
        self.base = root/"terraria"
        self.lock = threading.RLock()
        self.proc = None
        self.state = "stopped"
        self.name = self.message = self.address = self.session = ""
        self.started = 0
        self.installing, self.install_status = False, ""
        atexit.register(self.close)

    def rooms(self, bind):
        with self.lock:
            if (self.state == "running" and bind == self.address and self.proc is not None
                    and self.proc.poll() is None and listening(self.proc.pid, bind, self.port)):
                return [dict(Game="Terraria", Pack="Vanilla", World=self.name, Session=self.session, Address=f"{bind}:{self.port}")]
            return []

    def _folder(self):
        self.base.mkdir(mode=0o700, exist_ok=True)
        if self.base.is_symlink() or any(c in str(self.base) for c in ("\n", "\r", "=")):
            raise ValueError("Check the Terraria save folder.")

    def _profiles(self):
        result = {}
        if self.base.is_dir() and not self.base.is_symlink():
            for path in self.base.glob("*.profile.json"):
                if not path.is_symlink() and path.is_file() and path.stat().st_size < 8192:
                    raw = json.loads(path.read_text())
                    if not isinstance(raw, dict) or path.name != str(raw.get("name"))+".profile.json":
                        raise ValueError("Check your Terraria profiles.")
                    p = profile(raw)
                    p["pendingCreation"] = raw.get("pendingCreation") is True
                    result[p["name"]] = p
        return result

    def _write(self, p):
        with tempfile.NamedTemporaryFile(mode="w", dir=self.base, delete=False) as tmp:
            json.dump(p, tmp)
            tmp.flush()
            os.fsync(tmp.fileno())
        try:
            os.replace(tmp.name, self.base/(p["name"]+".profile.json"))
        finally:
            Path(tmp.name).unlink(missing_ok=True)

    def _has_history(self, name):
        # Native recovery files and snapshots predate the profile marker.
        folder = self.base/"snapshots"
        return (folder.is_symlink() or os.path.lexists(folder/name)
                or any(self.base.glob(name+".wld.*")))

    def _save_profile(self, body, starting=False):
        p = profile(body)
        name = p["name"]
        prior = self._profiles().get(name)
        world = self.base/(name+".wld")
        if world.is_symlink() or (world.exists() and not world_file(world)):
            raise ValueError("Check the existing Terraria save before continuing.")
        if type(body.get("new")) is not bool or body["new"] == bool(prior or world.exists()):
            raise ValueError("Select a saved world or choose an unused name.")
        if prior and any(prior[k] != p[k] for k in ("seed", "modded", "size", "difficulty")):
            raise ValueError("Use a new profile to change the world type, seed, size or difficulty.")
        if world.exists() and p["modded"]:
            raise ValueError("Choose a new profile for tModLoader.")
        # Do not infer a new world from an absent save. Only drafts created here
        # have permission, consumed before the first launch even if it crashes.
        create = not world.exists() and not p["modded"]
        if create and (self._has_history(name) or (prior and not prior["pendingCreation"])):
            raise ValueError("This save is missing. Restore a backup or choose a new world name.")
        p["pendingCreation"] = create and not starting
        self._write(p)
        return p

    def _manage(self, body):
        if self.proc is not None:
            raise ValueError("Stop the active server first.")
        self._folder()
        with os.fdopen(os.open(self.base/"active.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600), "r+b") as guard:
            fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
            if body["action"] == "profile":
                return self._save_profile(body)["name"]
            name = profile(body)["name"]
            folder = self.base/"snapshots"/name
            if body["action"] == "backup":
                copy_world(self.base/(name+".wld"), folder, "manual")
                if (self.base/(name+".open")).is_file():
                    (folder/(snapshots(folder)[0]+".unsure")).touch(mode=0o600)
                return name
            backup = body.get("backup", "")
            old = self._profiles().get(name, profile({"name":name}))
            if (not isinstance(backup, str) or not SNAPSHOT.fullmatch(backup) or old["modded"]
                    or folder.resolve() != folder.absolute()):
                raise ValueError("Choose a backup.")
            p = profile(dict(old, name=body.get("copyName")))
            target = self.base/(p["name"]+".wld")
            if target.is_symlink() or target.exists() or self._has_history(p["name"]) or p["name"] in self._profiles():
                raise ValueError("Give the restored copy a new name.")
            copy_world(folder/backup, target, "restore")
            self._write(p)
            return p["name"]

    def _install(self):
        try:
            terraria_install.install(self.base)
            result = "Dedicated server installed."
        except (OSError, ValueError) as error:
            result = str(error)
        except Exception:
            result = "Installation failed. Check your network and disk space."
        with self.lock:
            self.installing, self.install_status = False, result

    def handle(self, bind, body):
        with self.lock:
            selected = ""
            if body is not None:
                if body == {"action":"workshop"}:
                    return workshop_files()
                if body == {"action":"install"}:
                    if self.proc or self.installing:
                        raise ValueError("Wait for the current task first.")
                    self._folder()
                    self.installing, self.install_status = True, "Installing the dedicated server…"
                    threading.Thread(target=self._install, daemon=True).start()
                elif body == {"action": "stop"}:
                    self._stop()
                elif body == {"action": "save"} and self.state == "running":
                    self._command(b"save\n")
                    self.message = "Save requested."
                elif isinstance(body, dict) and body.get("action") in ("profile","backup","restore"):
                    try:
                        selected = self._manage(body)
                    except BlockingIOError:
                        raise ValueError("Another window is hosting Terraria.") from None
                elif isinstance(body, dict) and body.get("action") == "start":
                    self._start(bind, body)
                    selected = self.name
                else:
                    raise ValueError("Choose an available Terraria action.")
            entries = []
            if self.base.is_dir() and not self.base.is_symlink():
                entries = sorted((p.stem for p in self.base.glob("*.wld") if NAME.fullmatch(p.stem)
                                  and world_file(p)), key=str.casefold)
            saved = self._profiles()
            for name in entries:
                saved.setdefault(name, profile(dict(name=name)))
            folder = self.base/"snapshots"
            if folder.is_dir() and not folder.is_symlink() and not self.base.is_symlink():
                for child in folder.iterdir():
                    if NAME.fullmatch(child.name) and not child.name.endswith((".", " ")) and snapshots(child):
                        saved.setdefault(child.name, profile(dict(name=child.name)))
            for name, item in saved.items():
                item["generated"] = name in entries
                item["backups"] = snapshots(self.base/"snapshots"/name) if not (self.base/"snapshots").is_symlink() else []
            rooms = self.rooms(bind)
            return dict(status=self.state, name=self.name, worlds=entries, message=self.message,
                        profiles=sorted(saved.values(),key=lambda p:p["name"].casefold()),selected=selected,
                        installed=bool(steam_server() or terraria_install.installed(self.base)), started=self.started,
                        installing=self.installing, installStatus=self.install_status,
                        endpoint=rooms[0]["Address"] if rooms else "")

    def _start(self, bind, body):
        if self.proc is not None:
            raise ValueError("Stop the active Terraria server first.")
        try:
            ip = ipaddress.IPv4Address(bind)
            if not any(ip in ipaddress.ip_network(net) for net in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")):
                raise ValueError
        except (ValueError, TypeError):
            raise ValueError("Choose a home network in Game Harbor first.") from None
        p = profile(body)
        if p["modded"] or self.installing:
            raise ValueError("Use Host & Play in tModLoader for mods. Wait for any installation to finish.")
        name, password = p["name"], body.get("password", "")
        players, size, difficulty = p["players"], p["size"], p["difficulty"]
        if not isinstance(password, str) or not re.fullmatch(r"[A-Za-z0-9_!@.+-]{0,64}", password):
            raise ValueError("Use up to 64 letters, digits or _ ! @ . + - for the password.")
        self._folder()
        exe = steam_server() or terraria_install.installed(self.base)
        if not exe:
            raise ValueError(INSTALL)
        world = self.base/(name+".wld")
        port = free_port(bind)
        lines = [f"world={world}", f"port={port}", f"maxplayers={players}", "upnp=0", f"password={password}"]
        if p["message"]:
            lines.append("motd="+p["message"])
        # Anonymous configuration avoids persisting a password or putting it on the command line.
        try:
            with os.fdopen(os.memfd_create("terraria-config"), "wb") as cfg, os.fdopen(
                    os.open(self.base/"active.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600), "r+b") as guard:
                fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
                new_world = not world.exists()
                if new_world:
                    lines += [f"autocreate={size}", f"worldname={name}", f"difficulty={difficulty}"]
                    if p["seed"]:
                        lines.append("seed="+p["seed"])
                self._save_profile(body, starting=True)
                if not new_world:
                    copy_world(world, self.base/"snapshots"/name, "start")
                cfg.write(("\n".join(lines)+"\n").encode())
                cfg.seek(0)
                env = dict(PATH="/usr/bin:/bin", HOME=str(self.base), LANG="C.UTF-8", TERM="xterm",
                           LD_LIBRARY_PATH=str(exe.parent/"lib64")+":"+str(exe.parent))
                # A crash or a power cut leaves this behind. A clean stop removes it.
                marker = self.base/(name+".open")
                interrupted = marker.exists()
                marker.touch(mode=0o600)
                try:
                    proc = subprocess.Popen([exe, "-config", f"/proc/self/fd/{cfg.fileno()}", "-ip", bind, "-noupnp"],
                                          cwd=exe.parent, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
                                          stderr=subprocess.STDOUT, env=env, start_new_session=True,
                                          pass_fds=(cfg.fileno(), guard.fileno()))
                except OSError:
                    if not interrupted:
                        marker.unlink(missing_ok=True)
                    raise
        except BlockingIOError:
            raise ValueError("Another Game Harbor session is already hosting Terraria.") from None
        except OSError:
            raise ValueError("Terraria could not start. "+INSTALL) from None
        self.proc, self.name, self.address, self.port = proc, name, bind, port
        self.state, self.message = "starting", "Preparing the world. A new world may take several minutes."
        self.session, self.started = secrets.token_hex(16), 0
        threading.Thread(target=self._watch, args=(proc, world), daemon=True).start()

    def _watch(self, proc, world):
        deadline = time.monotonic()+600
        while proc.poll() is None:
            with self.lock:
                if self.state == "starting":
                    if listening(proc.pid, self.address, self.port):
                        self.started = int(time.time())
                        self.state, self.message = "running", "Choose Multiplayer → Join via IP in Terraria."
                    elif time.monotonic() > deadline:
                        self._stop()
                        self.message = "Startup timed out. Check the Steam installation and world."
            time.sleep(.6)
        with self.lock:
            proc.stdin.close()
            if self.state == "stopping" and proc.returncode == 0 and world.is_file() and world.stat().st_size:
                self.state, self.message = "stopped", "Server stopped. World saved and backed up."
                world.with_suffix(".open").unlink(missing_ok=True)
                try:
                    copy_world(world, self.base/"snapshots"/world.stem, "auto")
                except (OSError, ValueError):
                    self.message = "Server stopped. World saved, but the backup failed. Check free disk space."
            else:
                self.state, self.message = "failed", "Terraria closed unexpectedly. Check the world and Steam installation."
            self.proc = None

    def _command(self, text):
        try:
            self.proc.stdin.write(text)
            self.proc.stdin.flush()
        except (OSError, ValueError):
            raise ValueError("The server console closed. Check the server status.") from None

    def _stop(self):
        if self.proc is not None and self.state != "stopping":
            self._command(b"exit\n")
            self.state, self.message = "stopping", "Saving and stopping…"

    def close(self):
        with self.lock:
            proc = self.proc
            if not proc:
                return
            try:
                self._stop()
            except ValueError:
                return
        try:
            proc.wait(timeout=90)
        except subprocess.TimeoutExpired:
            pass
