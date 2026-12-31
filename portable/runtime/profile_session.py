"""Run an approved Modrinth profile with only its own game directory writable."""
import functools
import os
from pathlib import Path
import subprocess
import tempfile
from platform_tools import java_runtime

if __package__:
    from . import managed_java
else:
    import managed_java

BWRAP = "/usr/bin/bwrap"
BLOCKED = ("This Linux system blocks the sandbox Game Harbor uses for this Minecraft version. "
           "Allow bubblewrap to create user namespaces, for example with its AppArmor profile on Ubuntu, then try again.")


@functools.cache
def _probe():
    """Start the real sandbox once. An installed bwrap can still be refused by the system."""
    with tempfile.TemporaryDirectory() as directory:
        subprocess.run(sandbox(directory) + ["/usr/bin/true"], check=True, timeout=15, stdin=subprocess.DEVNULL,
                       stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


def allowed():
    try:
        _probe()  # A failure is not cached, so a fix takes effect without a restart.
    except (OSError, subprocess.SubprocessError):
        return False
    return True


def major_for(version):
    if version in ("1.12.2", "1.16.5"):
        return 8
    return 25 if version.startswith("26.") else 17 if version == "1.20.1" else 21


def installed(version):
    major = major_for(version)
    found = java_runtime(major)
    # Earlier Game Harbor releases used the distribution's Java 27 for 26.x.
    if found is None and major == 25:
        found = java_runtime(27)
    return found


def java(version):
    executable = installed(version)
    if executable is None:
        major = major_for(version)
        raise ValueError(f"Install OpenJDK {major} or Temurin {major} on the host for this release.")
    return str(executable)


def ready(meta):
    # A guest request, catalog preview or scheduled-game check never provisions Java.
    if not os.access(BWRAP, os.X_OK):
        raise ValueError("Install bubblewrap on the host to run this Minecraft profile.")
    if not managed_java.available():
        java(meta["version"])
    if not allowed():
        raise ValueError(BLOCKED)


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
                 "/etc/java8-openjdk", "/etc/java-8-openjdk", "/etc/java17-openjdk", "/etc/java-17-openjdk",
                 "/etc/java21-openjdk", "/etc/java-21-openjdk", "/etc/java-27-openjdk",
                 "/etc/java25-openjdk", "/etc/java-25-openjdk", "/etc/java27-openjdk", "/etc/java-latest-openjdk",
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


def sandbox_java(directory, version, runtime=None):
    args = sandbox(directory)
    binary = Path(runtime or java(version))
    if not binary.is_relative_to("/usr/lib") and not binary.is_relative_to("/usr/lib64"):
        # The worker's temporary JRE is outside the writable game directory.
        args[-1:-1] = ["--ro-bind", str(binary.parent.parent), "/temurin"]
        return args, "/temurin/bin/java"
    return args, str(binary)


def command(directory, version, limits, runtime=None, *, launch=None):
    args, binary = sandbox_java(directory, version, runtime)
    return args + [
        binary, "-Xms512M", limits, "-XX:ActiveProcessorCount=3",
        "-Djava.net.preferIPv4Stack=true", "-Duser.home=/game", "-Djava.awt.headless=true"] + (launch or ["-jar", "server.jar"])
