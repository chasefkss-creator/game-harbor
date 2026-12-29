"""Read the known Fabric server distribution without running its installer or Prism."""
import hashlib
import json
import os
from pathlib import Path
import shutil
import stat
from platform_tools import java_runtime
if __package__:
    from . import managed_java
else:
    import managed_java

ROOT = Path.home() / ".local/share/game-harbor/data/minecraft"
VERSION = "26.3"
LOADER = "0.20.1"
JAVA = java_runtime(25) or java_runtime(27) or Path("/nonexistent/java25")
BUNDLE = f".fabric/server/{VERSION}-server.jar"
LAUNCHER = f".fabric/server/fabric-loader-server-{LOADER}-minecraft-{VERSION}.jar"
# The cached launcher manifest resolves exactly these seven libraries relative
# to .fabric/server. No updater, extra classpath, live config or world files.
CORE = {
    BUNDLE: "d052f14d7a173734fba553711e5b570162e2f2a313267ee31a21b975a679be64",
    LAUNCHER: "37aefee5de8005e7de686fdbf11c57c26a4eb804d17e9e0aa50d64c0dbbe7c7a",
    "libraries/org/ow2/asm/asm/9.10.1/asm-9.10.1.jar":
        "ed825d10ab1399c8c0cb669e688cf0c8c82629b4c8399b58352b68e92ca10fcb",
    "libraries/org/ow2/asm/asm-analysis/9.10.1/asm-analysis-9.10.1.jar":
        "dede75a21306b65974ecd8f87114ff6970f09fb794157a4ca09ab25c888c2bfc",
    "libraries/org/ow2/asm/asm-commons/9.10.1/asm-commons-9.10.1.jar":
        "6d0abefb7cbf972ea16edb37ec14835372505063a45f976ab7ea889ed9497895",
    "libraries/org/ow2/asm/asm-tree/9.10.1/asm-tree-9.10.1.jar":
        "3dfb0d5b6a106cd40b5b250e39935fbf2f927f4477546a5369a3ac609cf0506b",
    "libraries/org/ow2/asm/asm-util/9.10.1/asm-util-9.10.1.jar":
        "1bb99d091fba2597dc6d51193e9bbcf0d8447e7ed96bd8f0198b18152f09655c",
    "libraries/net/fabricmc/sponge-mixin/0.17.5+mixin.0.8.7/sponge-mixin-0.17.5+mixin.0.8.7.jar":
        "03f0065023bfc3045d71bfb99872451d9ad5a0800a5a0dac34ab8c7d5c134f5d",
    "libraries/net/fabricmc/fabric-loader/0.20.1/fabric-loader-0.20.1.jar":
        "d0c5a082e07410aaff9de7ab196aa6b4236002870f9ba3ad5c1260fcce5110ad",
}


def _source(path):
    if path.resolve(strict=True) != path:
        raise ValueError("A Fabric server component is linked. Check the host.")
    fd = os.open(path, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK)
    source = os.fdopen(fd, "rb")
    info = os.fstat(fd)
    if not stat.S_ISREG(info.st_mode) or info.st_uid != os.getuid() or info.st_nlink != 1:
        source.close()
        raise ValueError("A Fabric server component is unavailable.")
    return source


def inventory():
    """Only installed server JARs count. Never collect client-only mods from Prism."""
    try:
        items = {}
        for path in sorted((ROOT / "mods").glob("*.jar")):
            with _source(path) as source:
                items[path.name] = hashlib.file_digest(source, "sha256").hexdigest()
        if not items:
            raise ValueError("No installed Fabric server mods were found.")
        return items
    except OSError:
        raise ValueError("Could not read the installed Fabric server mods.") from None


def fingerprint(items):
    return hashlib.sha256(json.dumps(items, sort_keys=True).encode()).hexdigest()


def available():
    return (os.access(JAVA, os.X_OK) or managed_java.available()) and all((ROOT / path).is_file() for path in CORE)


def stage(directory, revision):
    items = inventory()
    if fingerprint(items) != revision:
        raise ValueError("The installed Fabric mods changed. Submit a fresh request.")
    files = {**CORE, **{f"mods/{name}": digest for name, digest in items.items()}}
    for path, expected in files.items():
        dest = directory / path
        dest.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
        with _source(ROOT / path) as source, dest.open("xb") as target:
            shutil.copyfileobj(source, target)
        with dest.open("rb") as staged:
            if hashlib.file_digest(staged, "sha256").hexdigest() != expected:
                raise ValueError("A staged Fabric component changed. Check the host.")
