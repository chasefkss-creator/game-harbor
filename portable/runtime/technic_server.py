"""Two reviewed Technic dedicated server archives, separate from client installations."""
import hashlib
import os
import shutil
import stat
from typing import NamedTuple
import zipfile

if __package__:
    from . import catalog, forge_server, prism
else:
    import catalog
    import forge_server
    import prism

KEY = ("1.12.2", "Forge 14.23.5.2860")
LAUNCHER = "forge-1.12.2-14.23.5.2860.jar"
MINECRAFT = "minecraft_server.1.12.2.jar"


class Server(NamedTuple):
    title: str
    release: str
    page: str
    path: str
    size: int
    digest: str

    @property
    def label(self):
        return f"{self.title} · {self.release}"


# Official Technic serverPackUrl downloads. Neither client Solder packages nor
# a URL from a request, a saved profile or a live catalog may replace them.
SERVERS = {
    "tekkit-2": Server("Tekkit 2", "1.2.6", "https://www.technicpack.net/modpack/tekkit-2.1935271",
        "/Technic/servers/tekkit-2/Tekkit-2_Server_v1.2.6.zip", 216099224,
        "e9f0c0d99bdb9721f26923ac9c8578d072a4d0724270f2be279fda7a405510f9"
        "d53de56e8a204b3a59eeab490ff87ebe5c7a7b9b05773b9ef85bd7fcd169fb74"),
    "hexxit-ii": Server("Hexxit II", "1.6.1", "https://www.technicpack.net/modpack/hexxit-ii.896745",
        "/Technic/servers/hexxit-2/Hexxit-II_Server_v1.6.1.zip", 271398686,
        "d5a6e596a2a9fbd96f76161a4aac55177edc9e01ca049e1f27d2dd27a82b9912"
        "59e6b0ca34d6714ef62aa2d859233639423a70d07109ed19d16f8eb853cddbc1"),
}


def offers():
    return [dict(project=slug, title=pin.title, release=pin.release, version=KEY[0], loader=KEY[1])
            for slug, pin in SERVERS.items()]


def manifest(project, files):
    pin = SERVERS[project]
    return dict(technic=True, project=project, release=pin.release, pack=pin.digest,
                title=pin.label, version=KEY[0], loader=KEY[1], files=files)


def _members(archive):
    selected, seen, total = {}, set(), 0
    for entry in archive.infolist():
        name = entry.orig_filename.removesuffix("/")
        total += entry.file_size
        if (not catalog._relative(name) or name.casefold() in seen or entry.flag_bits & 1
                or stat.S_IFMT(entry.external_attr >> 16) not in (0, stat.S_IFDIR, stat.S_IFREG)
                or entry.file_size > 256 * 1024**2 or total > 512 * 1024**2 or len(seen) >= 4096):
            raise ValueError("Unsafe or oversized Technic server archive.")
        seen.add(name.casefold())
        if entry.is_dir():
            continue
        # Only game data and the two fixed launch components. CraftTweaker
        # recipe files stay with their mods. Never copy host scripts or settings.
        if (name in (LAUNCHER, MINECRAFT) or name.startswith(("config/", "asm/", "structures/", "patchouli_books/"))
                or name.startswith(("mods/", "libraries/")) and name.endswith(".jar")
                or name.startswith("scripts/") and name.endswith(".zs")):
            if name.lower().endswith((".sh", ".bat", ".cmd", ".ps1", ".exe")):
                raise ValueError("Unexpected executable in the Technic server data.")
            selected[name] = entry
    if (LAUNCHER not in selected or MINECRAFT not in selected
            or not any(n.startswith("mods/") for n in selected)
            or not any(n.startswith("libraries/") for n in selected)):
        raise ValueError("The Technic server archive is incomplete.")
    return selected


def download(folder, project, update):
    pin = SERVERS[project]
    update(title=pin.label, version=KEY[0], loader=KEY[1],
           message=f"Downloading the official {pin.title} server…")
    with (folder / "server.zip").open("x+b") as stream:
        try:
            catalog._read("servers.technicpack.net", pin.path, pin.size, sink=stream, timeout=30)
        except ValueError:
            raise ValueError("Could not download the official Technic server pack. Check your connection and retry.") from None
        update(message="Verifying the Technic server pack…")
        stream.seek(0)
        if os.fstat(stream.fileno()).st_size != pin.size or hashlib.file_digest(stream, "sha512").hexdigest() != pin.digest:
            raise ValueError("The Technic server pack does not match the reviewed release.")
        files = {}
        with zipfile.ZipFile(stream) as archive:
            for name, entry in _members(archive).items():
                if name.startswith("mods/"):
                    with archive.open(entry) as source:
                        files[hashlib.file_digest(source, "sha512").hexdigest()] = entry.file_size
    return manifest(project, files)


def install(directory):
    """Called only after staging a freshly verified private copy of the ZIP."""
    path = directory / "server.zip"
    try:
        with zipfile.ZipFile(path) as archive:
            for name, entry in _members(archive).items():
                target = directory / name
                with prism._directory(target.parent, create=True) as parent:
                    fd = os.open(target.name, prism.CREATE_FLAGS, 0o600, dir_fd=parent)
                    with os.fdopen(fd, "wb") as out, archive.open(entry) as src:
                        shutil.copyfileobj(src, out)
    finally:
        path.unlink()
    forge_server._legacy_logging(directory)


def command(directory, limits, runtime):
    return forge_server.java_args(directory, KEY, runtime=runtime) + ["-Xms512M", limits, "-jar", LAUNCHER]
