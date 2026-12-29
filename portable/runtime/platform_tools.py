"""Find installed server tools without running any binaries during setup."""
import os
import re
import shutil
from pathlib import Path


def steamcmd():
    """Prefer a distribution package, then the user's unpacked SteamCMD."""
    for command in ("steamcmd", "steamcmd.sh"):
        system = shutil.which(command, path="/usr/bin:/usr/games:/usr/local/bin:/usr/local/games")
        if system:
            return Path(system)
    for base in (Path.home() / "Steam", Path.home() / ".local/share/SteamCMD",
                 Path.home() / ".local/share/game-harbor/data/harbor/valheim/steamcmd"):
        script = base / "steamcmd.sh"
        if script.is_file() and os.access(script, os.X_OK):
            return script
    return None


_JAVA_NAME = re.compile(r"(?:java|jre|jdk|temurin)-(\d+)(?:[-.].*)?$")


def _matches_java(home, major, alias):
    """Prefer the package's release file. Some distributions omit it."""
    release = home / "release"
    if not release.exists():
        # A versionless alias such as java-latest-openjdk is never enough.
        # Fedora's versioned jre link can point at java-latest-openjdk.
        named = _JAVA_NAME.fullmatch(home.name) or _JAVA_NAME.fullmatch(alias)
        return not release.is_symlink() and named is not None and named[1] == str(major)
    if not release.is_file() or release.stat().st_size > 65536:
        return False
    versions = re.findall(r'^JAVA_VERSION=(.*)$', release.read_text(encoding="utf-8"), re.M)
    if major == 8 and len(versions) == 1 and re.fullmatch(r'"1\.8\.0(?:_[0-9]+)?"', versions[0]):
        return True
    return len(versions) == 1 and re.fullmatch(rf'"{major}(?:[.+-][^"]+)?"', versions[0]) is not None


def java_runtime(major, roots=(Path("/usr/lib/jvm"), Path("/usr/lib64/jvm"))):
    """Search system packages only, never PATH, JAVA_HOME or a user-supplied binary."""
    for path in roots:
        try:
            root = path.resolve(strict=True)
            homes = sorted(root.iterdir(), key=lambda item: (item.name != f"java-{major}-openjdk", item.name))
        except (OSError, RuntimeError):
            continue
        for home in homes:
            named = _JAVA_NAME.fullmatch(home.name)
            if named and named[1] != str(major):
                continue
            if not named and home.name not in ("default", "default-runtime", "default-java",
                                               "java-latest-openjdk", "jre-latest-openjdk"):
                continue
            try:
                java = (home / "bin/java").resolve(strict=True)
                if not java.is_relative_to(root) or not java.is_file() or not os.access(java, os.X_OK):
                    continue
                target = java.parent.parent
                if java.parent.name != "bin" or not _matches_java(target, major, home.name):
                    continue
                return java
            except (OSError, RuntimeError, UnicodeError):
                continue
    return None


def java21():
    return java_runtime(21)
