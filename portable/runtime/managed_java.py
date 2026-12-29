"""Verified Eclipse Temurin JREs for approved Linux x64 server sessions."""
from contextlib import contextmanager
import hashlib
import http.client
import io
import os
from pathlib import Path
import queue
import secrets
import shutil
import tarfile
import tempfile
import threading
import time
from urllib.parse import urlsplit
from urllib.request import build_opener, HTTPRedirectHandler, ProxyHandler, Request

if __package__:
    from . import prism
else:
    import prism


# Checksums and file lengths from the Adoptium GitHub release assets and
# their corresponding .sha256.txt files. Never select a mutable latest URL.
PINS = {
    8: ("8u514", 1, 41870390, "b3e38dc60261a548fe83d297bf6faf7880f1b84f7d48e5741f3c6f3c3021cd4d"),
    17: ("17.0.21.1", 2, 46737725, "5a092a0bc21de4c3d855480edd7945be9cfe157b38cdb84dac280511893bb009"),
    21: ("21.0.13.1", 2, 52190567, "18f44fab9065217f3ba61d0eef8a7b5f3c3713aa7293001b0d4ac10ede3850f0"),
    25: ("25.0.5.1", 2, 61751939, "2edef9e4f81ec5ee426d023336d4cfbd7b4644e99884e7a73a6a867b70b17acf"),
}


def available():
    return os.uname().machine == "x86_64"


class _AssetRedirect(HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        dest = urlsplit(newurl)
        if dest.scheme != "https" or dest.netloc != "release-assets.githubusercontent.com":
            raise ValueError("Unexpected Java download location.")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


DOWNLOAD_SECONDS = 600


class Cancelled(Exception):
    """The approved world stopped or expired while waiting for Java."""


def _fetch(major, cancelled=None):
    deadline = time.monotonic() + DOWNLOAD_SECONDS
    version, build, size, _ = PINS[major]
    url = (f"https://github.com/adoptium/temurin{major}-binaries/releases/download/"
           f"jdk-{version}%2B{build}/OpenJDK{major}U-jre_x64_linux_hotspot_{version}_{build}.tar.gz")
    if major == 8:
        url = (f"https://github.com/adoptium/temurin8-binaries/releases/download/"
               f"jdk{version}-b{build:02}/OpenJDK8U-jre_x64_linux_hotspot_{version}b{build:02}.tar.gz")
    opener = build_opener(ProxyHandler({}), _AssetRedirect())
    request = Request(url, headers={"User-Agent":"GameHarbor/1.0 (Linux host runtime)"})
    # A socket timeout only limits idle time. Bound DNS, redirects and a slow
    # stream together. Only this caller may validate and publish cache data.
    result = queue.SimpleQueue()
    abort = threading.Event()

    def receive():
        try:
            with opener.open(request, timeout=15) as src:
                if src.status != 200:
                    raise ValueError("Java download failed.")
                data = bytearray()
                while len(data) <= size:
                    if abort.is_set():
                        return
                    chunk = src.read1(min(size + 1 - len(data), 128 * 1024))
                    if not chunk:
                        break
                    data.extend(chunk)
            result.put(data)
        except Exception as err:
            result.put(err)

    if cancelled and cancelled():
        raise Cancelled()
    threading.Thread(target=receive, name="Temurin download", daemon=True).start()
    try:
        while True:
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                raise TimeoutError("Java download timed out.")
            try:
                response = result.get(timeout=min(remaining, .25))
            except queue.Empty:
                if cancelled and cancelled():
                    raise Cancelled()
                continue
            if cancelled and cancelled():
                raise Cancelled()
            if time.monotonic() >= deadline:
                raise TimeoutError("Java download timed out.")
            if isinstance(response, Exception):
                raise response
            return response
    finally:
        abort.set()


def cached(root, digest, limit, fetch, *, exact=False):
    """Recheck bytes before every use. Publish only a complete verified file."""
    name = digest + ".bin"
    def valid(data):
        return ((len(data) == limit if exact else len(data) <= limit)
                and hashlib.sha256(data).hexdigest() == digest)

    # This also creates and verifies any missing parents on first-use setup.
    with prism._directory(root / "runtime-cache", create=True) as folder:
        try:
            data = prism._read(folder, name, limit)[0]
            if valid(data):
                return data
        except (OSError, ValueError):
            pass
        data = fetch()
        if not valid(data):
            raise ValueError("The runtime download did not match the expected file.")
        temp = secrets.token_hex(16) + ".part"
        fd = os.open(temp, prism.CREATE_FLAGS, 0o600, dir_fd=folder)
        try:
            with os.fdopen(fd, "wb") as stream:
                stream.write(data)
            os.replace(temp, name, src_dir_fd=folder, dst_dir_fd=folder)
        except BaseException:
            os.unlink(temp, dir_fd=folder)
            raise
        return data


def prepare(root, major, cancelled=None):
    if not available() or major not in PINS:
        raise ValueError(f"Install OpenJDK {major} on this PC.")
    _, _, size, digest = PINS[major]
    try:
        return cached(root, digest, size, lambda: _fetch(major, cancelled), exact=True)
    except (OSError, ValueError, http.client.HTTPException):
        raise ValueError(f"Could not download and verify Java {major}. Check your connection and free space, then retry.") from None


def _extract(raw, major, target):
    version, build, _, _ = PINS[major]
    prefix = f"jdk-{version}+{build}-jre"
    if major == 8:
        prefix = f"jdk{version}-b{build:02}-jre"
    total = 0
    # Extract regular files only. Temurin's duplicate legal notices are symlinks
    # to legal/java.base notices, which are retained in this private directory.
    with tarfile.open(fileobj=io.BytesIO(raw), mode="r:gz") as archive:
        for index, member in enumerate(archive):
            pieces = member.name.split("/")
            total += member.size
            if (index >= 2048 or total > 320*1024**2 or pieces[0] != prefix
                    or any(part in ("", ".", "..") for part in pieces)):
                raise ValueError("Invalid Temurin file layout.")
            dest = target.joinpath(*pieces[1:])
            if member.isdir():
                dest.mkdir(exist_ok=True, parents=True, mode=0o700)
            elif member.issym() and pieces[1:2] == ["legal"]:
                continue
            elif major == 8 and member.issym() and pieces[1:] == ["man", "ja"]:
                continue
            elif (major == 8 and member.issym() and pieces[1:] == ["lib", "amd64", "server", "libjsig.so"]
                  and member.linkname == "../libjsig.so"):
                dest.parent.mkdir(exist_ok=True, parents=True, mode=0o700)
                dest.symlink_to(member.linkname)
            elif member.isfile():
                dest.parent.mkdir(exist_ok=True, parents=True, mode=0o700)
                with archive.extractfile(member) as src, dest.open("xb") as out:
                    shutil.copyfileobj(src, out)
                dest.chmod(0o700 if member.mode & 0o111 else 0o600)
            else:
                raise ValueError("Unsupported Temurin archive entry.")
    if not (target/"bin/java").is_file() or not os.access(target/"bin/java", os.X_OK):
        raise ValueError("The private Java runtime is incomplete.")


@contextmanager
def runtime(root, major, installed, *, cancelled=None):
    """Called only by an approved server worker. Never trust unpacked cache files."""
    if installed is not None:
        yield installed
        return
    if cancelled and cancelled():
        raise Cancelled()
    raw = prepare(root, major, cancelled)
    if cancelled and cancelled():
        raise Cancelled()
    with tempfile.TemporaryDirectory(prefix=".java-", dir=root/"runtime-cache") as temp:
        target = Path(temp)
        try:
            _extract(raw, major, target)
        except (tarfile.TarError, EOFError, OSError, ValueError):
            raise ValueError(f"Could not prepare Java {major}. Check free space or install Temurin {major}.") from None
        del raw
        yield target/"bin/java"
