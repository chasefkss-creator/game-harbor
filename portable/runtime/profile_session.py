"""Run an approved Modrinth Fabric profile with only its own game directory writable."""
import os
from pathlib import Path
from platform_tools import java_runtime

BWRAP = "/usr/bin/bwrap"


def java(version):
    major = 27 if version.startswith("26.") else 21
    executable = java_runtime(major)
    if executable is None:
        raise ValueError(f"Install OpenJDK {major} or Temurin {major} on the host for this release.")
    return str(executable)


def ready(meta):
    if not all(os.access(exe, os.X_OK) for exe in (BWRAP, java(meta["version"]))):
        raise ValueError("Game Harbor needs bubblewrap and the matching Java runtime for this profile.")


def sandbox(directory):
    # Fabric and Minecraft need network access for dependencies, online-mode
    # authentication and LAN play. Never expose desktop sockets or home directories.
    args = [BWRAP, "--die-with-parent", "--new-session", "--unshare-all", "--unshare-user", "--share-net",
            "--disable-userns", "--cap-drop", "ALL", "--clearenv", "--setenv", "HOME", "/game",
            "--setenv", "LANG", "C.UTF-8", "--setenv", "PATH", "/usr/bin",
            "--proc", "/proc", "--dev", "/dev", "--tmpfs", "/tmp",
            "--symlink", "usr/bin", "/bin"]
    # Fedora uses /etc/java and a system Java policy. Bind only the trust
    # store and policy file Java uses, never the whole PKI directory.
    for path in ("/usr/bin", "/usr/lib", "/usr/share", "/etc/java", "/etc/java-openjdk",
                 "/etc/java21-openjdk", "/etc/java-21-openjdk", "/etc/java-27-openjdk",
                 "/etc/java27-openjdk", "/etc/java-latest-openjdk",
                 "/etc/ssl/certs/java/cacerts", "/etc/pki/java/cacerts",
                 "/etc/pki/ca-trust/extracted/java/cacerts", "/etc/crypto-policies/back-ends/java.config",
                 "/etc/hosts", "/etc/resolv.conf", "/etc/localtime"):
        if Path(path).exists():
            args += ["--ro-bind", str(Path(path).resolve()), path]
    for path in (Path("/usr/lib64"), Path("/lib"), Path("/lib64")):
        if path.is_symlink():
            args += ["--symlink", os.readlink(path), str(path)]
        elif path.is_dir():
            args += ["--ro-bind", str(path), str(path)]
    return args + ["--bind", str(directory), "/game", "--chdir", "/game", "--"]


def command(directory, version, limits):
    return sandbox(directory) + [
        java(version), "-Xms512M", limits, "-XX:ActiveProcessorCount=3",
        "-Djava.net.preferIPv4Stack=true", "-Duser.home=/game", "-Djava.awt.headless=true",
        "-jar", "server.jar"]
