"""Pinned Forge installers. Only the approved session installs into a fresh sandbox."""
import hashlib
import io
from typing import NamedTuple
import os
import subprocess
import tarfile
import zipfile

if __package__:
    from . import catalog, prism, profile_session, managed_java
else:
    import catalog
    import managed_java
    import prism
    import profile_session

# (Minecraft, loader) -> Maven origin + prefix, coordinates, installer SHA256.
PINS = {
    ("1.20.1", "Forge 47.2.17"): ("maven.minecraftforge.net", "",
        "net/minecraftforge/forge/1.20.1-47.2.17",
        "4415a5cd98c6fd8b21ec2bcdeddba52fdba8e4989545770af7b2bd20544cd524"),
    ("1.21.1", "NeoForge 21.1.90"): ("maven.neoforged.net", "/releases",
        "net/neoforged/neoforge/21.1.90",
        "3e481801591ba03a23b5c84aaa51d913ae0f3b81f4b33e1d891caccfcbab0966"),
}
MAX = 16 * 1024**2


class Release(NamedTuple):
    title: str
    key: tuple[str, str]
    digest: str
    skip: frozenset[str]


# Keep identical to windows/internal/minecraft/loaders.go and client packverify.
# Magic includes a Fabric-only Friends & Foes and a dependent CTOV addon.
MAGIC = ("DrK7FwQ7", "rQYtNAVI")
REVIEWED = {
    MAGIC: Release("Magic and rituals", ("1.20.1", "Forge 47.2.17"),
        "ea44acff66e5d113c014ab02f0dcdb9154faf6e788ab3ee32b713b83eec5d6b8"
        "d007dd839d170c6880bce8c84bf4fd7291e986bcaf2359ea3ab579bac86fc1e8",
        frozenset("QdG47OkI fuuu3xnx k2ZPuTBm zV5r3pPn MPCX6s5C aC3cM3Vq p19vrgc2 2JAUNCL4 POQ2i9zu kawJN2LZ".split())),
    ("lO7bEBIc", "Mp1gCapq"): Release("Iron's Magic", ("1.21.1", "NeoForge 21.1.90"),
        "995cb4ed266b2be8a399464a9997bc084acf71814d1e3e1eefb1b27f8ac9f3c9"
        "69cea5e2c79510cd705574cd22bd2adaec6c5774326955309c337c6c7fd8110e",
        frozenset("o6qsdrrQ PtjYWJkn AANobbMI NNAgCjsB 5ZwdcRci 51shyZVL YL57xq9U".split())),
}


def reviewed(meta):
    policy = REVIEWED.get((meta.get("project"), meta.get("version")))
    if policy and meta.get("sha512") == policy.digest:
        game, label = policy.key
        if meta["minecraft"] == [game] and meta["loaders"] == [label.split()[0].lower()]:
            return policy
    return None


def select(meta):
    deps = meta["index"]["dependencies"]
    if "forge" not in deps and "neoforge" not in deps:
        return None
    policy = reviewed(meta)
    if not policy or meta.get("clientOnly"):
        raise ValueError("Hosting requires a reviewed multiplayer Forge or NeoForge release.")
    game, label = policy.key
    family, version = label.split()
    if deps != {"minecraft":game, family.lower():version}:
        raise ValueError("This pack does not match its reviewed loader.")
    return policy.key


def server_mods(mods, meta):
    excluded = reviewed(meta).skip
    result = {k:v for k,v in mods.items() if v[0].split("/")[2] not in excluded}
    if not result:
        raise ValueError("No required Forge server mods were found. No vanilla server was created.")
    return result


def installer(key):
    host, prefix, coord, digest = PINS[key]
    name, version = coord.split("/")[-2:]
    raw = catalog._read(host, f"{prefix}/{coord}/{name}-{version}-installer.jar", MAX, timeout=45)
    if hashlib.sha256(raw).hexdigest() != digest:
        raise ValueError("The official server installer failed its integrity check.")
    return raw


def _pinned_download(directory, host, path, limit, digest, timeout):
    return managed_java.cached(directory.parent, digest, limit,
                               lambda: catalog._read(host, path, limit, timeout=timeout))


def _compression(directory):
    # zlib-ng (Arch/CachyOS) emits different DEFLATE bytes than Forge's
    # required hashes. Scope standard zlib strictly to the installer process.
    try:
        raw = _pinned_download(directory, "deb.debian.org",
            "/debian/pool/main/z/zlib/zlib1g_1.3.dfsg+really1.3.1-1+deb13u1_amd64.deb",
            200000, "8c27c342230503b73dfde629642c3b352e87b554e06d60cf58772f236a305ceb", 30)
    except (OSError, ValueError):
        raise ValueError("Could not verify the Forge installer compression library. Check your connection and retry.") from None
    target = directory / ".compression"
    target.mkdir(mode=0o700)
    # The pinned Debian ar member starts with a 60-byte header.
    with tarfile.open(fileobj=io.BytesIO(raw[raw.index(b"data.tar.xz")+60:]), mode="r:xz") as arc:
        data = arc.extractfile("./usr/lib/x86_64-linux-gnu/libz.so.1.3.1").read()
        (target / "libz.so.1").write_bytes(data)


def java_args(directory, key, *, setup=False, runtime=None):
    args, java = profile_session.sandbox_java(directory, key[0], runtime)
    if setup and key[0] == "1.20.1" and os.uname().machine == "x86_64":
        _compression(directory)
        args[-1:-1] = ["--setenv", "LD_LIBRARY_PATH", "/game/.compression"]
    return args + [java, "-Djava.awt.headless=true", "-Duser.home=/game", "-Djava.net.preferIPv4Stack=true",
                   "-XX:ActiveProcessorCount=3"]


def argfile(key):
    return "libraries/" + PINS[key][2] + "/unix_args.txt"


def install(directory, key, runtime=None):
    """Run only the pinned installer, before mods or world files are exposed."""
    with prism._directory(directory) as folder:
        raw = prism._read(folder, "server.jar", MAX)[0]
    if hashlib.sha256(raw).hexdigest() != PINS[key][-1]:
        raise ValueError("The staged server installer changed.")
    with zipfile.ZipFile(io.BytesIO(raw)) as archive:
        expected = archive.read("data/unix_args.txt")
    args = java_args(directory, key, setup=True, runtime=runtime) + ["-Duser.timezone=UTC", "-Xmx1536M", "-jar", "server.jar", "--installServer"]
    try:
        with (directory / "installer.log").open("xb") as log:
            subprocess.run(args, cwd=directory, stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                           check=True, timeout=600)
        path = directory / argfile(key)
        with prism._directory(path.parent) as folder:
            if prism._read(folder, path.name, 128*1024)[0] != expected:
                raise ValueError("The official launch arguments failed verification.")
    except (OSError, subprocess.SubprocessError):
        raise ValueError("Could not install " + key[1] + ". Check the connection and installer.log, then retry.") from None


def command(directory, key, limits, runtime=None):
    if key not in PINS:
        raise ValueError("Unsupported Forge server loader.")
    return java_args(directory, key, runtime=runtime) + ["-Xms512M", limits, "@" + argfile(key)]
