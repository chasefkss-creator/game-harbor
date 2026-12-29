"""Install just the verified Linux dedicated server from Terraria.org, separate from saves."""
import hashlib
import os
from pathlib import Path
import shutil
import tempfile
import time
import urllib.request
import zipfile

URL = "https://terraria.org/api/download/pc-dedicated-server/terraria-server-1462.zip"
SIZE = 57392259
SHA = "51a1f96c9f2c781cfaa28bd2467d4d11427fad3da90c3e6d21984ba6278deb80"
FILES = {
    "FNA.dll": "46d201f59ce6c3827414b2c2c5141c218acabda605b02e564d73ca2efb2a3171",
    "FNA.dll.config": "c935003d1bb00b56935a136562bc91333b0629eff1adaf1aef118a5da778a3f9",
    "I18N.dll": "d87308179b69ca7879f890278bd2c54d429fc32126fb83dd1d1fecf9847e5172",
    "I18N.West.dll": "e9054516fe6d75f376f7091b406001404b2ef54d2e52941431ecf54888c68e6c",
    "lib64/libcrypto.so.1.1": "bf99926de2ce739d3fdccc4a551d97d64aac6e968589aaad9dc4ac8d143b519a",
    "lib64/libFAudio.so.0": "7e2f405fa612d34db9f5531d9fdfd5ff65a84da39700d6040bf326e63a9c1cdf",
    "lib64/libFNA3D.so.0": "a3df551e838ad8a5c148c225962346949950474e7615170103c340d203d314e3",
    "lib64/libGNS_Wrapper.so": "c433dd7376a83fc87fdbcf0172ab50ea13cfcf34375f726bfb56e5dccf16f39d",
    "lib64/libprotobuf.so.3.15.3.0": "5702c33208afeddfa93bbf5eb0b29a1b2ea57c50f8c678a3ac87a35e2e44a36e",
    "lib64/libSDL3.so.0": "c7c192a674ce1baf39283614b62a1c414100f6c0ae4a9760c520ac88a630f4da",
    "lib64/libssl.so.1.1": "5ca16b9d9251a5d2c5d14db43ebbd81eab9799043a63a548aec75fb6b505c4f2",
    "Mono.Posix.dll": "27efd3467eb9cd8f1736969a386521cdde7c562292dfc3660e5e17af84e0658d",
    "Mono.Security.dll": "816a336c0e8c4f49292e7e81d630e4018f1034ccf5ce4e3c7e55e6bc420cf585",
    "monoconfig": "f2f24b821dc39d7f7385c33091f07640448fa3e5fe78930aa80d19378243d960",
    "monomachineconfig": "886e0013595a43c089ed1a9bf4c4ab46ba5e926dfd99d57a2fde0a117b57ab96",
    "mscorlib.dll": "f3c572c4368aab5bab4ca6bd83d0eecf4027ff153b0149b6b3c3571a59a17984",
    "OpenNAT.dll": "cde962c2ce8e04fcdb3b7b06a152d1b49444b04bc8c4f42e75e1f446bd89b744",
    "System.Configuration.dll": "d4b87c89820a983a9d7a1203ad659da3cc97fc307f5e0802e8217a3b4ba0dfb3",
    "System.Core.dll": "1c8ecd6347d8cbd7b2426a6d70fa13801cba46f1a1ac1060565b633caa56af46",
    "System.Data.dll": "a7bafac3416fee9ff71040105a7f7daefd929b9b25db58c94495e5590676d051",
    "System.dll": "b186cc07d7dc6dbabf1bf2c268d72223d57ee5228400e3e2acbd428fc03e8cdf",
    "System.Drawing.dll": "ac8a0902494a1fed2911032d7cca37d8d37954d3b551933d38ad30333c7d05d8",
    "System.Numerics.dll": "9d7feded918a419a44ba265f7434fb43a2560db3763c10479b34155e8aa30d77",
    "System.Runtime.Serialization.dll": "109de79302a2d2a32fba7fa04fc912ed7d0e4e941c813f091d6b505e490eef89",
    "System.Security.dll": "b44a83de4277a22d9f18ba2114ae1c6fbf698a606ba8dfc2bee3d604218be33f",
    "System.Windows.Forms.dll": "0c850cd1d5343599a1c3cb2751e280903fb3668c29ef0aed93e3d84c453beecf",
    "System.Windows.Forms.dll.config": "1536fb20d79c218611d7019f2c79cc23c62f353f3858b2ee69732ccabb39b10c",
    "System.Xml.dll": "3cc6358058255df27898684cef88a527f86b471bc4d79e03e0f8dc25ecdf5e39",
    "System.Xml.Linq.dll": "291f5a1e50a73682ecf2ea40747422840c10c8974cd81575b5821acceaf73d52",
    "Terraria.png": "01f3a5049d72efcc23a55df97e54fd219bcaa983ee18f9b6f7d063894029a48b",
    "TerrariaServer.bin.x86_64": "0e69e1b66b01f2e9308324a538e850a4bd3987b8da362cd0acab2e9fbcae0811",
    "TerrariaServer.exe": "669088427736c62fa8162b010584e3d09a00c8a0d1ddbc70b7eff2094fc2af97",
    "WindowsBase.dll": "d4db491de06752ee77e2d2090a086bd4b79c7987efdcd9373ed4272df85edbbf"
}
SERVER = "TerrariaServer.bin.x86_64"


class Direct(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args, **kwargs):
        return None


def _checked(root):
    try:
        if root.is_symlink() or not root.is_dir() or root.resolve() != root:
            return False
        if {p.relative_to(root).as_posix() for p in root.rglob("*")} != set(FILES) | {"lib64"}:
            return False
        if (root/"lib64").is_symlink():
            return False
        for name, digest in FILES.items():
            path = root/name
            if path.is_symlink() or not path.is_file() or path.stat().st_size > 30 << 20:
                return False
            with path.open("rb") as stream:
                if hashlib.file_digest(stream, "sha256").hexdigest() != digest:
                    return False
        return os.access(root/SERVER,os.X_OK)
    except OSError:
        return False


def installed(base):
    path = Path(base)/"server-1462"
    return path/SERVER if _checked(path) else None


def _download(dest):
    req = urllib.request.Request(URL, headers={"User-Agent":"GameHarbor/1.0 (+https://github.com/chasefkss-creator/game-harbor)"})
    with urllib.request.build_opener(Direct).open(req, timeout=30) as response, dest.open("xb") as out:
        end = time.monotonic()+600
        while out.tell() <= SIZE and time.monotonic()<end:
            chunk = response.read1(131072)
            if not chunk:
                return
            out.write(chunk)
        raise ValueError("Terraria download interrupted. Check your connection and try again.")


def install(base):
    base = Path(base)
    current = installed(base)
    if current:
        return current
    try:
        if not base.is_absolute() or base.resolve()!=base:
            raise ValueError("Choose a local folder for Terraria.")
        base.mkdir(mode=0o700,parents=True,exist_ok=True)
        if os.path.lexists(base/"server-1462"):
            raise ValueError("Terraria server files changed. Move the server-1462 folder aside and retry. Worlds stay separate.")
        with tempfile.TemporaryDirectory(dir=base,prefix=".setup-") as tmp:
            tmp = Path(tmp)
            archive = tmp/"server.zip"
            _download(archive)
            with archive.open("rb") as stream:
                if archive.stat().st_size!=SIZE or hashlib.file_digest(stream,"sha256").hexdigest()!=SHA:
                    raise ValueError("The Terraria server download did not pass verification. Retry or verify Terraria in Steam.")
            root = tmp/"server"
            root.mkdir(mode=0o700)
            (root/"lib64").mkdir(mode=0o700)
            with zipfile.ZipFile(archive) as z:
                for path in FILES:
                    with z.open("1462/Linux/"+path) as src, (root/path).open("xb") as dst:
                        shutil.copyfileobj(src,dst)
            (root/SERVER).chmod(0o700)
            if not _checked(root):
                raise ValueError("Server files could not be verified. Try again.")
            root.rename(base/"server-1462")
        return base/"server-1462"/SERVER
    except (OSError,KeyError,zipfile.BadZipFile) as exc:
        raise ValueError("Check internet access and free space. You can also install Terraria from Steam.") from exc
