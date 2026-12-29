"""Local-owner Terraria host. Expose handle only via the authenticated local API."""
import atexit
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


class Terraria:
    def __init__(self, root):
        self.base = root/"terraria"
        self.lock = threading.RLock()
        self.proc = None
        self.state = "stopped"
        self.name = self.message = self.address = self.session = ""
        self.started = 0
        atexit.register(self.close)

    def rooms(self, bind):
        with self.lock:
            if (self.state == "running" and bind == self.address and self.proc is not None
                    and self.proc.poll() is None and listening(self.proc.pid, bind, self.port)):
                return [dict(Game="Terraria", Session=self.session, Address=f"{bind}:{self.port}")]
            return []

    def handle(self, bind, body):
        with self.lock:
            if body is not None:
                if body == {"action": "stop"}:
                    self._stop()
                elif body == {"action": "save"} and self.state == "running":
                    self._command(b"save\n")
                    self.message = "Save requested."
                elif isinstance(body, dict) and body.get("action") == "start":
                    self._start(bind, body)
                else:
                    raise ValueError("Choose an available Terraria action.")
            entries = []
            if self.base.is_dir() and not self.base.is_symlink():
                entries = sorted((p.stem for p in self.base.glob("*.wld") if NAME.fullmatch(p.stem)
                                  and p.is_file() and not p.is_symlink() and p.stat().st_size), key=str.casefold)
            rooms = self.rooms(bind)
            return dict(status=self.state, name=self.name, worlds=entries, message=self.message,
                        installed=bool(steam_server()), started=self.started,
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
        name, password = body.get("name"), body.get("password", "")
        players, size, difficulty = body.get("players", 8), body.get("size", 1), body.get("difficulty", 0)
        if not isinstance(name, str) or not NAME.fullmatch(name) or name.endswith((" ", ".")):
            raise ValueError("Use 1–32 letters, digits, spaces, periods, hyphens or underscores for the world.")
        if not isinstance(password, str) or not re.fullmatch(r"[A-Za-z0-9_!@.+-]{0,64}", password):
            raise ValueError("Use up to 64 letters, digits or _ ! @ . + - for the password.")
        if any(type(n) is not int for n in (players, size, difficulty)) or not (
                1 <= players <= 32 and size in (1, 2, 3) and 0 <= difficulty <= 3):
            raise ValueError("Check the player limit, size and difficulty.")
        exe = steam_server()
        if not exe:
            raise ValueError(INSTALL)
        self.base.mkdir(mode=0o700, exist_ok=True)
        if self.base.is_symlink() or "\n" in str(self.base) or "\r" in str(self.base):
            raise ValueError("Check the Terraria save folder.")
        world = self.base/(name+".wld")
        if world.is_symlink() or (world.exists() and (not world.is_file() or not world.stat().st_size)):
            raise ValueError("Check the existing Terraria save before continuing.")
        if type(body.get("new")) is not bool or body["new"] == world.exists():
            raise ValueError("Choose a saved world to resume or enter a new world name.")
        port = free_port(bind)
        lines = [f"world={world}", f"port={port}", f"maxplayers={players}", "upnp=0", f"password={password}"]
        if body["new"]:
            lines += [f"autocreate={size}", f"worldname={name}", f"difficulty={difficulty}"]
        # Anonymous configuration avoids persisting a password or putting it on the command line.
        try:
            with os.fdopen(os.memfd_create("terraria-config"), "wb") as cfg, os.fdopen(
                    os.open(self.base/"active.lock", os.O_CREAT | os.O_RDWR | os.O_NOFOLLOW, 0o600), "r+b") as guard:
                fcntl.flock(guard, fcntl.LOCK_EX | fcntl.LOCK_NB)
                cfg.write(("\n".join(lines)+"\n").encode())
                cfg.seek(0)
                env = dict(PATH="/usr/bin:/bin", HOME=str(self.base), LANG="C.UTF-8", TERM="xterm",
                           LD_LIBRARY_PATH=str(exe.parent/"lib64")+":"+str(exe.parent))
                proc = subprocess.Popen([exe, "-config", f"/proc/self/fd/{cfg.fileno()}", "-ip", bind, "-noupnp"],
                                        cwd=exe.parent, stdin=subprocess.PIPE, stdout=subprocess.DEVNULL,
                                        stderr=subprocess.STDOUT, env=env, start_new_session=True,
                                        pass_fds=(cfg.fileno(), guard.fileno()))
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
                self.state, self.message = "stopped", "Server stopped. World saved."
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
