"""Game Harbor per-user installer. Run with python3 -I install.py."""
import contextlib
import fcntl
import hashlib
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path, PurePosixPath
import re
import secrets
import shutil
import subprocess
import sys
import tempfile
import time
import webbrowser

SOURCE = Path(__file__).resolve().parent
RUNTIME = SOURCE / "runtime" if (SOURCE / "runtime").is_dir() else SOURCE
sys.path.insert(0, str(RUNTIME))
import home_network

BASE = Path.home() / ".local/share/game-harbor"
MENU = Path.home() / ".local/share/applications/game-harbor-local.desktop"
NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9 _-]{0,31}")
MARK = "# Game Harbor personal installer v1"
RELEASE = re.compile("[0-9a-f]{24}")
RESOURCES = ("install.py", "setup.html", "files.json")
RECENT = 12
UNVERIFIED = ("That saved version is missing files or has changed, so Game Harbor did not switch to it. "
              "Choose another version or install a fresh download. Your worlds and settings are unchanged.")


def config():
    path = BASE / "settings.json"
    if path.is_symlink() or BASE.is_symlink():
        raise ValueError("Choose a regular local installation folder.")
    if not path.exists():
        return {}
    try:
        data = json.loads(path.read_text())
        if not isinstance(data, dict) or data.get("format") != "game-harbor-1":
            raise ValueError
        return data
    except (OSError, ValueError):
        raise ValueError("Existing settings are unreadable. Back up the Game Harbor folder before proceeding.") from None


def inspect():
    current = config()
    nets = home_network.discover()
    saved = current.get("network", {}).get("id")
    has_saved = any(net["id"] == saved for net in nets)
    options = []
    for net in nets:
        info = {key: net[key] for key in ("id", "label", "address", "subnet", "recommended")}
        if has_saved:
            info["recommended"] = info["id"] == saved
        options.append(info)
    from platform_tools import java21, java_runtime, steamcmd
    support = os.access("/usr/bin/systemd-run", os.X_OK) and bool(os.getenv("XDG_RUNTIME_DIR"))
    from profile_session import allowed
    sandbox = os.access("/usr/bin/bwrap", os.X_OK)
    sandbox_ok = sandbox and allowed()
    java = bool(java21())
    from managed_java import available
    automatic = available()
    java17 = bool(java_runtime(17))
    recent_java = bool(java_runtime(25) or java_runtime(27))
    return dict(name=current.get("name", "Game PC"), networks=options, installed=bool(current),
                location=str(BASE), checks=[
                    dict(label="Hosting on Linux", ok=support,
                         detail="Systemd tools found." if support else "Hosting games requires a desktop session with systemd."),
                    dict(label="Minecraft Java", ok=java or automatic, detail="Java 21 found." if java else
                         "Game Harbor prepares Java when you set up Minecraft." if automatic else
                         "Install OpenJDK 21 or Eclipse Temurin 21 to host Minecraft."),
                    dict(label="Other Minecraft releases", ok=sandbox_ok,
                         detail="Bubblewrap works." if sandbox_ok else
                         "Bubblewrap is installed, but this system blocks it. Allow it to create user namespaces, "
                         "for example with its AppArmor profile on Ubuntu." if sandbox else
                         "Install bubblewrap to run a version you select separately."),
                    dict(label="Minecraft 1.20.1 · Magic and rituals", ok=java17 or automatic,
                         detail="Java 17 found." if java17 else
                         "Game Harbor prepares Java 17 when you host this version. Stay online for first setup." if automatic else
                         "Install OpenJDK 17 or Eclipse Temurin 17 to host this version."),
                    dict(label="Minecraft 26.x", ok=recent_java or automatic,
                         detail="Compatible Java found." if recent_java else
                         "Game Harbor prepares Java 25 if you host a 26.x world." if automatic else
                         "Use OpenJDK 25 or Temurin 25 for 26.x."),
                    dict(label="Project Zomboid and Palworld", ok=bool(steamcmd()),
                         detail="SteamCMD found." if steamcmd() else "Install SteamCMD before setting up these games.")])


def atomic(path, data, mode=0o600):
    if path.is_symlink():
        raise ValueError("An installation file points outside its folder. No changes were made to it.")
    with tempfile.NamedTemporaryFile(dir=path.parent, delete=False) as f:
        temp = Path(f.name)
        try:
            f.write(data)
            f.flush()
            os.fchmod(f.fileno(), mode)
            os.fsync(f.fileno())
            os.replace(temp, path)
        finally:
            temp.unlink(missing_ok=True)


def payload(source=None):
    """Read and check the program files here, or in a saved release folder."""
    # Never pick up generated output, a pairing file or a world from the source tree.
    runtime = source or RUNTIME
    manifest = json.loads(((source or SOURCE) / "files.json").read_text())
    if not isinstance(manifest, dict) or not {"host.py", "app.py", "access.py", "connection.html", "access.html", "home_network.py", "web/host.html", "preview/art.js"} <= manifest.keys():
        raise ValueError("Download and extract the full Game Harbor folder first.")
    files = {}
    for name, digest in manifest.items():
        if name != "harbor-community-client" and not re.fullmatch(r"(?:(?:web|preview)/)?[A-Za-z0-9_-]+\.(?:py|html|js)", name):
            raise ValueError("Unexpected file in the installer.")
        src = runtime / PurePosixPath(name)
        if src.is_symlink() or not src.is_file() or src.resolve() != src:
            raise ValueError("Some files are missing. Extract the complete folder and try again.")
        data = src.read_bytes()
        if hashlib.sha256(data).hexdigest() != digest:
            raise ValueError("An installer file changed. Extract a fresh copy and try again.")
        files[name] = data
    return files


def menu_path(setup=False):
    return MENU.with_name("game-harbor-local-setup.desktop") if setup else MENU


def refresh_handlers():
    # Advertise our own scheme without overriding an explicit user preference.
    with contextlib.suppress(OSError, subprocess.SubprocessError):
        subprocess.run(["/usr/bin/update-desktop-database", str(MENU.parent)], timeout=5,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def shortcut(launcher, setup=False, invites=True):
    menu = menu_path(setup)
    try:
        if menu.is_symlink() or (menu.exists() and not menu.read_text().startswith(MARK + "\n")):
            return False
        if any(c in str(launcher) for c in '\n\r"$' + chr(96) + '\\'):
            return False
        menu.parent.mkdir(parents=True, exist_ok=True)
        target = str(launcher).replace('%', '%%')
        protocol = ' %u\nMimeType=x-scheme-handler/gameharbor;' if invites and not setup else ''
        atomic(menu, (MARK + '\n[Desktop Entry]\nType=Application\nName=' + launcher.name + '\n'
                      'Comment=Host a game for friends\nTerminal=true\nCategories=Game;\n'
                      'Icon=applications-games\nExec="' + target + '"' + protocol + '\n').encode())
        if not setup:
            refresh_handlers()
        return True
    except (OSError, ValueError):
        return False


def entry(script):
    # After switching back, setup stays on the version that can switch forward again.
    choice = "settings.get('setup', settings['release'])" if script == "install.py" else "settings['release']"
    # The OS passes a URI as argv. Move it into a private pipe before starting
    # the long-lived host so it never stays in the process list.
    handoff = """if len(sys.argv)>1:
    if len(sys.argv)!=2 or len(sys.argv[1])>160 or not sys.argv[1].startswith('gameharbor://'):
        sys.exit("Invalid invitation. Use Join game in Game Harbor.")
    reader, writer = os.pipe()
    os.write(writer,os.fsencode(sys.argv[1]))
    os.close(writer)
    os.set_inheritable(reader,True)
    args.extend(['--invite-fd',str(reader)])
""" if script == "host.py" else ""
    return (f"""#!/usr/bin/python3 -I
{MARK}
import json, os, re, sys
from pathlib import Path
base = Path(__file__).resolve().parent
settings = json.loads((base / 'settings.json').read_text())
release = str({choice})
if not re.fullmatch('[0-9a-f]{{24}}', release):
    sys.exit("Use the original installer to review this installation.")
args = [sys.executable, '-I', '-B', str(base / release / '{script}')]
{handoff}os.execv(sys.executable,args)
""").encode()


def check_worlds():
    if not (BASE / "data").is_dir():
        return
    try:
        active = subprocess.run(["/usr/bin/systemctl", "--user", "list-units", "--no-legend",
                                 "--plain", "--no-pager", "--state=activating,active,reloading,deactivating",
                                 "game-harbor-local-*.service"], stdin=subprocess.DEVNULL, capture_output=True,
                                check=True, timeout=5).stdout
    except (OSError, subprocess.SubprocessError):
        raise ValueError("Could not check running worlds. Sign in to your Linux desktop before making changes.") from None
    if active.strip():
        raise ValueError("Save and stop your running worlds in Game Harbor before making changes.")


@contextlib.contextmanager
def locked():
    """Hold the lock the dashboard keeps while it is open."""
    try:
        lock = os.open(BASE / ".lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW | os.O_CLOEXEC, 0o600)
    except OSError:
        raise ValueError("Could not lock the installation folder. Check that .lock is a regular file you own.") from None
    try:
        try:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            raise ValueError("Close Game Harbor on this PC before making changes.") from None
        yield
    finally:
        os.close(lock)


def launchers():
    """Return both launcher paths, refusing links and files setup did not write."""
    paths = (BASE / "Game Harbor", BASE / "Game Harbor Setup")
    for p in paths:
        if p.is_symlink() or (p.exists() and MARK.encode() not in p.read_bytes()[:100]):
            raise ValueError("A different launcher is already in this folder.")
    return paths


def resource_hashes(folder):
    return {name: hashlib.sha256((folder / name).read_bytes()).hexdigest() for name in RESOURCES}


def stage(folder, files, source):
    for key, data in files.items():
        target = folder / key
        target.parent.mkdir(mode=0o700, exist_ok=True)
        target.write_bytes(data)
        if key == 'harbor-community-client':
            target.chmod(0o700)
    for resource in RESOURCES:
        (folder / resource).write_bytes((source / resource).read_bytes())
    (folder / ".setup-checksums").write_text(json.dumps(resource_hashes(folder)))


def saved_version(ident):
    """Return a saved release folder and its checked files. Links and changed files are refused."""
    try:
        if not isinstance(ident, str) or not RELEASE.fullmatch(ident):
            raise ValueError
        folder = BASE.resolve() / ident
        if folder.is_symlink() or not folder.is_dir() or folder.stat().st_uid != os.getuid():
            raise ValueError
        for name in RESOURCES:
            if (folder / name).is_symlink() or not (folder / name).is_file():
                raise ValueError
        # Detect accidental damage to setup and its manifest on newer installs.
        checks = folder / ".setup-checksums"
        if checks.is_symlink() or (checks.exists() and
                (not checks.is_file() or json.loads(checks.read_text()) != resource_hashes(folder))):
            raise ValueError
        if not all((folder / name).stat().st_size for name in RESOURCES):
            raise ValueError
        return folder, payload(folder)
    except (OSError, ValueError, RecursionError):
        raise ValueError(UNVERIFIED) from None


def version_label(files):
    text = files["web/host.html"].decode("utf-8", "replace")
    found = re.search(r"You[’']re running ([A-Za-z0-9][A-Za-z0-9 .()-]{0,39})\.", text)
    return found[1] if found else "Earlier version"


def saved_versions():
    """List recent, intact versions already on this PC. Nothing is downloaded or changed."""
    current = config()
    if not current:
        raise ValueError("Game Harbor is not installed for this account.")
    active = current.get("release")
    seen, label = set(), None
    try:
        folder, files = saved_version(active)
        label = version_label(files)
        seen.add((folder / "files.json").read_bytes())
    except (OSError, ValueError):
        pass  # A damaged current version is a reason to offer the others.
    folders = sorted((p for p in BASE.iterdir() if RELEASE.fullmatch(p.name) and p.name != active),
                     key=lambda p: p.lstat().st_mtime, reverse=True)
    versions, damaged = [], 0
    for path in folders[:RECENT]:
        try:
            folder, files = saved_version(path.name)
            manifest = (folder / "files.json").read_bytes()
        except (OSError, ValueError):
            damaged += 1
            continue
        if manifest not in seen:
            seen.add(manifest)
            versions.append(dict(id=path.name, label=version_label(files), saved=int(folder.stat().st_mtime)))
    return dict(current=label, versions=versions, damaged=damaged, older=max(0, len(folders) - RECENT))


def setup_release(previous):
    """Choose an intact installed setup to keep, normally the one running now."""
    running = SOURCE.name if SOURCE.parent == BASE.resolve() else None
    for ident in (running, previous.get("setup"), previous.get("release")):
        try:
            folder, _ = saved_version(ident)
            if all((folder / name).read_bytes() == (SOURCE / name).read_bytes()
                   for name in ("install.py", "setup.html")):
                return ident
        except (ValueError, OSError):
            continue
    return None


def check_backup_limits(files):
    """Older builds rotate down to six on the next save, even after a rollback."""
    if b"retention.json" in files.get("dedicated.py", b""):
        return
    try:
        for game in ("palworld", "zomboid"):
            rooms = BASE / "data" / "harbor" / "dedicated" / game / "rooms"
            if rooms.resolve() != rooms:
                raise ValueError
            try:
                entries = list(rooms.iterdir())
            except FileNotFoundError:
                continue
            for room in entries:
                if room.is_symlink():
                    raise ValueError
                if not room.is_dir():
                    continue
                limit = room / "retention.json"
                try:
                    info = limit.lstat()
                except FileNotFoundError:
                    continue
                if limit.is_symlink() or not limit.is_file() or info.st_size > 128 or limit.read_text().strip() != "6":
                    raise ValueError
    except (OSError, ValueError, RuntimeError):
        raise ValueError("This version could delete older automatic backups. "
                         "Check Palworld and Project Zomboid backup limits and save copies elsewhere "
                         "before choosing a limit of six, or choose a newer version.") from None


def switch_version(ident, confirm):
    if confirm is not True:
        raise ValueError("Confirm that you backed up your worlds before switching.")
    if not config():
        raise ValueError("Game Harbor is not installed for this account.")
    with locked():
        previous = config()
        check_worlds()
        if ident == previous.get("release"):
            raise ValueError("Game Harbor already uses that version.")
        source, files = saved_version(ident)
        check_backup_limits(files)
        launcher, setup = launchers()
        # Copy the checked bytes. Leftover or generated files in the old folder never run.
        release = secrets.token_hex(12)
        folder = BASE / release
        settings = {**previous, "release": release, "setup": setup_release(previous) or release}
        folder.mkdir(mode=0o700)
        try:
            stage(folder, files, source)
            # Both launchers also work with the previous settings if the last step fails.
            atomic(launcher, entry("host.py"), 0o700)
            atomic(setup, entry("install.py"), 0o700)
            atomic(BASE / "settings.json", (json.dumps(settings, indent=2) + "\n").encode())
        except Exception:
            shutil.rmtree(folder, ignore_errors=True)
            raise
    return dict(switched=True, version=version_label(files), launcher=str(launcher), setup=str(setup),
                shortcut=shortcut(launcher, invites=b"gameharbor:" in files["host.py"]),
                setupShortcut=shortcut(setup, True))


def remove_shortcuts(confirm):
    """Remove only the menu entries setup wrote for this folder. Everything else stays."""
    if confirm is not True:
        raise ValueError("Confirm that you want to remove the menu shortcuts.")
    if BASE.is_symlink() or not BASE.is_dir():
        raise ValueError("Game Harbor is not installed for this account.")
    removed, kept = [], []
    with locked():
        check_worlds()
        for name, setup in (("Game Harbor", False), ("Game Harbor Setup", True)):
            menu = menu_path(setup)
            if not menu.is_symlink() and not menu.exists():
                continue
            target = 'Exec="' + str(BASE / name).replace('%', '%%') + '"'
            try:
                lines = [] if menu.is_symlink() or not menu.is_file() else menu.read_text().splitlines()
            except (OSError, UnicodeError):
                lines = []
            commands = [x for x in lines if x.startswith("Exec=")]
            if lines[:1] == [MARK] and (commands == [target] or not setup and commands == [target + " %u"]):
                menu.unlink()
                if not setup:
                    refresh_handlers()
                removed.append(name)
            else:
                kept.append(name)
    return dict(shortcutsRemoved=True, removed=removed, kept=kept, location=str(BASE),
                setup=str(BASE / "Game Harbor Setup"))


def unfinished():
    """True when an interrupted first install left only its own files. It never started a world."""
    for path in BASE.iterdir():
        if path.is_symlink():
            return False
        if path.name in ("Game Harbor", "Game Harbor Setup"):
            if not path.is_file() or MARK.encode() not in path.read_bytes()[:100]:
                return False
        elif path.name != ".lock" and not (path.is_dir() and re.fullmatch("[0-9a-f]{24}", path.name)):
            return False
    return True


def install(name, network):
    if not isinstance(name, str) or not NAME.fullmatch(name.strip()):
        raise ValueError("Give your PC a short name using letters, numbers, spaces, dashes or underscores.")
    choice = home_network.select(network)
    files = payload()
    previous = config()
    if not previous and BASE.exists() and not unfinished():
        raise ValueError("That folder already contains files. Back it up before installing.")
    BASE.mkdir(mode=0o700, parents=True, exist_ok=True)
    if BASE.stat().st_uid != os.getuid():
        raise ValueError("Run setup from your own Linux account.")
    BASE.chmod(0o700)
    with locked():
        if previous != config():
            raise ValueError("Settings changed. Reopen setup to use the latest version.")
        check_worlds()
        release = secrets.token_hex(12)
        folder = BASE / release
        settings = dict(format="game-harbor-1", release=release, name=name.strip(), network=choice)
        launcher, setup = launchers()
        folder.mkdir(mode=0o700)
        try:
            stage(folder, files, SOURCE)
            home_network.restore(choice)
            # The single atomic pointer switch leaves prior releases and worlds intact.
            atomic(launcher, entry("host.py"), 0o700)
            atomic(setup, entry("install.py"), 0o700)
            atomic(BASE / "settings.json", (json.dumps(settings, indent=2) + "\n").encode())
        except Exception:
            shutil.rmtree(folder, ignore_errors=True)
            if not previous:
                launcher.unlink(missing_ok=True)
                setup.unlink(missing_ok=True)
            raise
    guide = files["connection.html"].decode("utf-8").replace("__HOME_ADDRESS__", choice["address"])
    return dict(installed=True, launcher=str(launcher), shortcut=shortcut(launcher),
                setupShortcut=shortcut(setup, True), guide=guide.replace("__HOME_SUBNET__", choice["subnet"]))


class Setup(BaseHTTPRequestHandler):
    timeout = 4
    def log_message(self, *args):
        pass

    def reply(self, code, body, mime="application/json"):
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(code)
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Type", mime + "; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Referrer-Policy", "no-referrer")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        if self.path != "/" or self.headers.get_all("Host") != [self.server.authority]:
            return self.reply(404, {})
        self.reply(200, (SOURCE / "setup.html").read_bytes(), "text/html")

    def do_POST(self):
        s = self.server
        token = self.headers.get("X-Harbor-Setup", "")
        if (self.path != "/api/setup" or self.headers.get_all("Host") != [s.authority] or
                self.headers.get_all("Origin") != ["http://" + s.authority] or
                self.headers.get_content_type() != "application/json" or s.finished or
                not secrets.compare_digest(token.encode(), s.token.encode())):
            return self.reply(403, {"error": "Reopen the setup program on this PC."})
        try:
            size = int(self.headers.get("Content-Length", "0"))
            if not 0 < size <= 2048:
                raise ValueError("Invalid request size.")
            body = json.loads(self.rfile.read(size))
            if body == {"action":"inspect"}:
                return self.reply(200, inspect())
            if body == {"action":"versions"}:
                return self.reply(200, saved_versions())
            if isinstance(body, dict) and body.get("action") in ("switch", "remove-shortcuts"):
                switching = body["action"] == "switch"
                if set(body) != ({"action", "release", "confirm"} if switching else {"action", "confirm"}):
                    raise ValueError("Review your recovery choices before continuing.")
                result = switch_version(body["release"], body["confirm"]) if switching else remove_shortcuts(body["confirm"])
                s.finished = True
                return self.reply(200, result)
            if not isinstance(body, dict) or set(body) != {"action", "name", "network"} or body["action"] != "install":
                raise ValueError("Review your setup choices before installing.")
            result = install(body["name"], body["network"])
            s.finished = True
            self.reply(200, result)
        except (OSError, ValueError, RecursionError) as err:
            self.reply(400, {"error": str(err) if type(err) is ValueError else "Check the extracted files, permissions and disk space."})


def create_server():
    s = HTTPServer(("127.0.0.1", 0), Setup)
    s.timeout = 0.5
    s.authority = "127.0.0.1:" + str(s.server_port)
    s.token = secrets.token_urlsafe(32)
    s.finished = False
    return s


def main():
    if not sys.platform.startswith("linux") or os.geteuid() == 0 or sys.version_info < (3, 11):
        raise SystemExit("Use a regular Linux desktop account with Python 3.11 or later.")
    os.umask(0o077)
    with create_server() as s:
        url = "http://" + s.authority + "/#" + s.token
        print("Setup runs only on this PC. If the browser did not open, use this private link within 15 minutes.\n" + url, flush=True)
        webbrowser.open(url)
        deadline = time.monotonic() + 900
        while not s.finished and time.monotonic() < deadline:
            s.handle_request()

if __name__ == "__main__":
    main()
