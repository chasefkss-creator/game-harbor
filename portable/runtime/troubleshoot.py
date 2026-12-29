"""Optional owner-only handoff. Never pass invite data or launcher options."""
import json
import os
from pathlib import Path
import stat
import subprocess
import threading
from types import MappingProxyType

GAMES = MappingProxyType({"valheim": "steam:892970", "zomboid": "steam:108600",
                          "palworld": "steam:1623730", "terraria": "steam:105600"})
UNAVAILABLE = "Couldn’t open the troubleshooter. Open it from Applications or reinstall the Linux helper."
SESSION = ("DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "DBUS_SESSION_BUS_ADDRESS",
           "XDG_RUNTIME_DIR", "XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "KDE_SESSION_VERSION",
           "KDE_FULL_SESSION", "LANG", "LC_ALL")
PROBE_TIMEOUT = 1.5


def _launcher(home):
    folder = home / ".local/share/game-harbor-troubleshooter"
    marker = folder / ".game-harbor-troubleshooter"
    launch = folder / "launch"
    # Require the private installed copy. Do not search the working folder,
    # PATH, a server profile, or a caller-provided directory.
    for path in (folder, marker, launch, folder/"helper.py", folder/"engine.py",
                 folder/"steam_adapter.py", folder/"faugus_adapter.py"):
        info = path.lstat()
        expected = stat.S_ISDIR if path == folder else stat.S_ISREG
        if not expected(info.st_mode) or info.st_uid != os.getuid() or info.st_mode & 0o022:
            return None
    if (not os.access(launch, os.X_OK) or marker.stat().st_size > 64
            or marker.read_bytes() != b"Game Harbor Troubleshooter\n"):
        return None
    return launch


def _open(game):
    home = Path.home()
    launch = _launcher(home)
    if not launch:
        return False
    env = {name:os.environ[name] for name in SESSION if name in os.environ}
    env.update(PATH="/usr/bin:/bin", HOME=str(home))
    opts = dict(cwd=launch.parent, stdin=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                env=env, start_new_session=True)
    probe = subprocess.run([launch, "--protocol"], stdout=subprocess.PIPE, timeout=PROBE_TIMEOUT, **opts)
    if probe.returncode or probe.stdout.strip() != b"1":
        return False
    if not game:
        return True
    request = json.dumps({"v":1, "gameId":GAMES[game]}, separators=(",",":"))
    child = subprocess.Popen([launch, "--request", request], stdout=subprocess.DEVNULL, **opts)
    try:
        return child.wait(timeout=.6) == 0
    except subprocess.TimeoutExpired:
        threading.Thread(target=child.wait, daemon=True).start()
        return True


def handle(body):
    if body is not None and (not isinstance(body, dict) or set(body) != {"action","game"}
            or body.get("action") != "open" or not isinstance(body.get("game"), str)
            or body["game"] not in GAMES):
        raise ValueError("Choose a supported game on this PC.")
    try:
        ok = _open(body["game"] if body is not None else None)
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        ok = False
    if body is None:
        return dict(available=ok)
    message = "Opening in your browser. If no tab appears, open Game Harbor Troubleshooter from Applications."
    return dict(ok=ok, message=message if ok else UNAVAILABLE)
