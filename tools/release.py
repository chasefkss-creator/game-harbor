"""Build and test the portable Linux alpha locally, with Python 3.11 or newer.

After reviewing runtime changes run with --refresh-manifest. The default build
reads portable/ without writing to it. Optional GAME_HARBOR_PRIVATE_TERMS names
a local text file outside the project with one extra prohibited string per line.
"""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
from zipfile import ZipFile, ZipInfo

ROOT = Path(__file__).resolve().parents[1]
FOLDER = "Game-Harbor-Setup"
ARCHIVE = "Game-Harbor-Lighthouse-Preview-28-linux-x64.zip"
LAUNCHER = "Install Game Harbor.sh"
# Explicit approvals, independent of the generated integrity manifest.
RUNTIME = """
access.html access.py account_links.py account_portal.py accounts.py app.py catalog.py connection.html copies.py
dedicated.py dedicated_games.py dedicated_hosts.py dedicated_status.py
terraria.py terraria_install.py terraria.html fabric.py friend_games.py friends.py game_night.py games.html harbor.py
harbor_releases.py harbor_lan.py harbor_vault.py home_network.py host.py minecraft.html
managed_java.py minecraft_versions.py open.html platform_tools.py preview/art.js prism.py prism_assets.py prism_client.py prism_diagnostics.py prism_worlds.py
profile_session.py forge_server.py quilt_server.py technic_server.py remote_games.py runtimes.py server_health.py server_options.py share.py
valheim.py valheim_mods.py valheim_rooms.py web.py web/approvals.html
troubleshoot.py web/troubleshoot.js web/network-setup.js web/profile-check.js web/gale.js
web/dedicated.js web/game-night.js web/harbor.js web/host.html web/play.html
web/share.js web/valheim.js pack_choice.py web/packs.html bedrock.html client_packs.py
web/workshop.html web/prism-library.js custom_packs.py workshop.py installed_mods.py mod_library.py mod_sources.py mod_updates.py pack_review.py steam_workshop.py
web/integrations.html integrations.py web/people.html open_door.py discord_login.py
web/story.html world_story.py story_photos.py story_sessions.py safe_copy.py web/safe-copy.html
backups.py web/backups.html web/backups.js
""".split()
REQUIRED = {
    LAUNCHER, "install.py", "setup.html", "README.md", "Connection guide.md", "Discord sign-in.md",
    "tests/test_home_network.py", "tests/test_portable.py",
    *("runtime/" + name for name in RUNTIME),
}
# Heuristics, not a substitute for reviewing the payload and its licenses.
PRIVATE = re.compile(
    r"/home/|/Users/|[A-Z]:[\\/]Users[\\/]|/\.cache/|\.ts\.net\b|"
    r"[\w.+-]+@[\w.-]+\.[a-z]{2,}\b|PRIVATE KEY|gh[pousr]_\w+|github_pat_\w+|"
    r"discord(?:app)?\.com/api/(?:v\d+/)?webhooks/\d+|/(?:join|open)#[\w-]{16,}|"
    r"""(?<!\w)(["']?)(?:secret|password|api_key|token)\1\s*[:=]\s*["'][^"'\n]{8,}["']""",
    re.IGNORECASE,
)


def snapshot(source, terms=()):
    """Read each regular file once. Package exactly the bytes checked here."""
    if source.is_symlink() or not source.is_dir():
        raise ValueError("Expected a regular portable/ directory")
    files = {}
    for path in sorted(source.rglob("*")):
        name = path.relative_to(source).as_posix()
        if path.is_symlink():
            raise ValueError(f"Symlink in portable/ at {name}")
        if path.is_dir():
            continue
        if not path.is_file() or not (name in REQUIRED or name == "files.json"
                                      or re.fullmatch(r"tests/test_[a-z0-9_]+\.py", name)):
            raise ValueError(f"Unreviewed file in portable/ at {name}")
        data = path.read_bytes()
        text = data.decode("utf-8")
        if "\0" in text or PRIVATE.search(text) or any(t in (name + "\n" + text).casefold() for t in terms):
            raise ValueError(f"Possible private or binary data in {name}")
        if name.endswith(".py"):
            compile(text, name, "exec")
        files[name] = data
    missing = REQUIRED.difference(files)
    if missing:
        raise ValueError("Missing files in portable/ " + ", ".join(sorted(missing)))
    return files


def manifest(files):
    hashes = {name: hashlib.sha256(files["runtime/" + name]).hexdigest()
              for name in sorted(RUNTIME, key=Path)}
    return (json.dumps(hashes, indent=2) + "\n").encode()


def mode(name):
    return stat.S_IFREG | (0o755 if name == LAUNCHER else 0o644)


def archive(files, target):
    # ZipInfo gives every entry the same 1980 timestamp. Stored entries avoid
    # compressor version differences.
    with ZipFile(target, "x") as out:
        for name in sorted(files):
            info = ZipInfo(FOLDER + "/" + name)
            info.create_system = 3
            info.external_attr = mode(name) << 16
            out.writestr(info, files[name])


def test_archive(target, files, work):
    root = work / FOLDER
    with ZipFile(target) as package:
        if package.namelist() != [FOLDER + "/" + name for name in sorted(files)]:
            raise ValueError("Unexpected archive contents")
        for name, data in files.items():
            entry = package.getinfo(FOLDER + "/" + name)
            if entry.external_attr >> 16 != mode(name):
                raise ValueError(f"Wrong file type or permissions for {name}")
            extracted = Path(package.extract(entry, work))
            if extracted.read_bytes() != data:
                raise ValueError(f"Extracted contents changed for {name}")
            # zipfile.extract doesn't restore Linux execute bits.
            extracted.chmod(stat.S_IMODE(entry.external_attr >> 16))
    if not os.access(root / LAUNCHER, os.X_OK):
        raise ValueError("Extracted launcher is not executable")
    home = work / "home"
    home.mkdir(mode=0o700)
    env = dict(HOME=str(home), TMPDIR=str(work), PATH="/usr/bin:/bin",
               BROWSER="/bin/true", PYTHONPATH=str(root / "runtime"))
    subprocess.run(["/bin/sh", "-n", LAUNCHER], cwd=root, env=env, check=True)
    subprocess.run([sys.executable, "-s", "-B", "-m", "unittest", "discover", "-s", "tests", "-v"],
                   cwd=root, env=env, check=True, timeout=180)


def build(source, dist, *, refresh=False):
    blocklist = os.environ.get("GAME_HARBOR_PRIVATE_TERMS")
    lines = Path(blocklist).read_text(encoding="utf-8").splitlines() if blocklist else []
    files = snapshot(source, [line.strip().casefold() for line in lines if line.strip()])
    expected = manifest(files)
    if refresh:
        with tempfile.NamedTemporaryFile(dir=source, delete=False) as tmp:
            tmp.write(expected)
        Path(tmp.name).replace(source / "files.json")
        print(f"Refreshed files.json for {len(RUNTIME)} runtime files")
        return
    if files.get("files.json") != expected:
        raise ValueError("Stale or missing files.json. Review changes and run with --refresh-manifest.")
    companion = os.environ.get("HARBOR_LINUX_CLIENT")
    if companion:
        data = Path(companion).read_bytes()
    else:
        go = os.environ.get("GO_BIN", "go")
        with tempfile.TemporaryDirectory() as tmp:
            out = Path(tmp) / "harbor-community-client"
            env = dict(os.environ, CGO_ENABLED="0", GOOS="linux", GOARCH="amd64")
            subprocess.run([go, "build", "-trimpath", "-buildvcs=false", "-o", str(out),
                            "./cmd/linuxcommunity"], cwd=ROOT / "windows", env=env, check=True)
            data = out.read_bytes()
    if not data.startswith(b"\x7fELF\x02") or data[18:20] != b"\x3e\x00":
        raise ValueError("Build an x86-64 Linux community client first.")
    files["runtime/harbor-community-client"] = data
    checks = json.loads(expected)
    checks["harbor-community-client"] = hashlib.sha256(data).hexdigest()
    files["files.json"] = (json.dumps(checks, indent=2) + "\n").encode()
    dist.mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(dir=dist) as folder:
        work = Path(folder)
        target = work / ARCHIVE
        archive(files, target)
        test_archive(target, files, work)
        digest = hashlib.sha256(target.read_bytes()).hexdigest()
        checksum = work / (ARCHIVE + ".sha256")
        checksum.write_text(f"{digest}  {ARCHIVE}\n", encoding="ascii")
        target.replace(dist / ARCHIVE)
        checksum.replace(dist / checksum.name)
        print(f"Verified {len(files)} files in {dist / ARCHIVE}\nSHA256 {digest}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--refresh-manifest", action="store_true",
                        help="rewrite portable/files.json only, without building")
    try:
        build(ROOT / "portable", ROOT / "dist", refresh=parser.parse_args().refresh_manifest)
    except (ValueError, OSError, SyntaxError, subprocess.SubprocessError) as err:
        sys.exit(f"Release check failed. {err}")
