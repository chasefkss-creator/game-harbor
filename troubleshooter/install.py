"""Install a private desktop application, keeping history separate."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import sys

PAYLOAD = ("launch", "engine.py", "helper.py", "steam_adapter.py", "faugus_adapter.py",
           "FAUGUS-NOTICE.txt", "index.html", "app.css", "app.js", "beacon.svg")
MARKER = ".game-harbor-troubleshooter"
OWNED = "Game Harbor Troubleshooter\n"


def install(source, home):
    if sys.version_info[:2] < (3,11):
        raise ValueError("Python 3.11 or newer is required.")
    if not Path("/usr/bin/xdg-open").is_file():
        raise ValueError("Install xdg-utils to open the troubleshooter in your browser.")
    if not str(home).isprintable() or any(c in str(home) for c in '\\"$%'+chr(96)):
        raise ValueError("Home folder cannot be represented safely in a desktop shortcut.")
    base = home / ".local" / "share"
    apps = base / "applications"
    folder = base / "game-harbor-troubleshooter"
    shortcut = apps / "game-harbor-troubleshooter.desktop"
    if folder.is_symlink() or shortcut.is_symlink() or apps.is_symlink():
        raise ValueError("Unexpected link in the installation path.")
    if folder.exists() and ((folder / MARKER).is_symlink() or not (folder / MARKER).is_file()
                            or (folder / MARKER).read_text() != OWNED
                            or any(p.name not in (*PAYLOAD, MARKER) or not p.is_file()
                                   or p.is_symlink() for p in folder.iterdir())):
        raise ValueError("Installation folder has unrecognized files. Move it aside before trying again.")
    shortcut_text = f"""[Desktop Entry]
Type=Application
Name=Game Harbor Troubleshooter
Comment=Compare a failed game launch with a working one
Exec="{folder / 'launch'}"
Icon={folder / 'beacon.svg'}
Terminal=false
Categories=Game;
X-GameHarbor-Troubleshooter=true
"""
    if shortcut.exists() and (not shortcut.is_file() or "X-GameHarbor-Troubleshooter=true" not in shortcut.read_text()):
        raise ValueError("Another application already uses that shortcut.")
    apps.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=base, prefix=".troubleshooter-") as staging:
        stage = Path(staging)
        new = stage / "new"
        new.mkdir(mode=0o700)
        for name in PAYLOAD:
            item = source / name
            if item.is_symlink() or not item.is_file():
                raise ValueError("The installer is missing a required file.")
            shutil.copyfile(item, new / name)
            (new / name).chmod(0o700 if name == "launch" else 0o600)
        (new / MARKER).write_text(OWNED)
        result = subprocess.run([new / "launch", "--protocol"], capture_output=True, text=True, timeout=8)
        if result.returncode or result.stdout.strip() != "1":
            raise ValueError("The staged helper failed its startup check.")
        temp_link = stage / "shortcut.desktop"
        temp_link.write_text(shortcut_text)
        if folder.exists():
            # Retain the old version outside the temporary directory during replacement.
            backup = Path(tempfile.mkdtemp(dir=base, prefix=".troubleshooter-previous-"))
            folder.rename(backup / "files")
        else:
            backup = None
        try:
            new.rename(folder)
            temp_link.replace(shortcut)
        except OSError:
            if folder.exists() and not new.exists():
                folder.rename(new)
            if backup:
                (backup / "files").rename(folder)
            raise
        if backup:
            shutil.rmtree(backup, ignore_errors=True)


if __name__ == "__main__":
    try:
        install(Path(__file__).resolve().parent, Path.home())
    except (ValueError, OSError, subprocess.SubprocessError) as e:
        print(str(e) if isinstance(e, ValueError) else "Cannot install the helper. Check local folder access and free space.", file=sys.stderr)
        sys.exit(1)
    print("Installed. Choose Game Harbor Troubleshooter from your applications menu.")
