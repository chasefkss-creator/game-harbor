"""Owner-only CurseForge configuration. Never return key material to any browser."""
import os
from pathlib import Path
import re
import secrets
import stat
import threading

import mod_sources
import prism

FOLDER = Path.home()/".config"/"game-harbor"
FILE = "curseforge.key"
LOCK = threading.Lock()
SOURCE = "environment" if mod_sources._KEY else ""
FORMAT = re.compile(r"[!-~]{1,512}")


def _protected(fd):
    if stat.S_IMODE(os.fstat(fd).st_mode) & 0o077:
        raise ValueError("The Game Harbor configuration folder must be private to your Linux user.")


def load():
    global SOURCE
    if SOURCE == "environment":
        return
    mod_sources._KEY, SOURCE = "", ""
    try:
        with prism._directory(FOLDER) as folder:
            _protected(folder)
            raw, st = prism._read(folder,FILE,514)
            key = raw.decode("ascii").removesuffix("\n").removesuffix("\r")
            if stat.S_IMODE(st.st_mode) != 0o600 or not FORMAT.fullmatch(key):
                raise ValueError()
            mod_sources._KEY, SOURCE = key, "saved"
    except FileNotFoundError:
        pass
    except (ValueError,OSError):
        SOURCE = "unavailable"


def handle(body):
    global SOURCE
    with LOCK:
        if body is not None:
            if SOURCE == "environment":
                raise ValueError("Remove the host environment setting and reopen Harbor to manage a saved key.")
            if not isinstance(body,dict) or body.get("confirm") is not True:
                raise ValueError("Confirm this provider change.")
            if body == dict(action="remove",confirm=True):
                try:
                    with prism._directory(FOLDER) as folder:
                        os.unlink(FILE,dir_fd=folder)
                except FileNotFoundError:
                    pass
                except OSError:
                    raise ValueError("Could not remove the saved provider setting.") from None
                mod_sources._KEY, SOURCE = "", ""
            elif body.get("action") == "save" and set(body)=={"action","key","confirm"}:
                key = body["key"]
                if not isinstance(key,str) or not FORMAT.fullmatch(key):
                    raise ValueError("Use the unmodified CurseForge developer key on a single line.")
                temp = ".key-"+secrets.token_hex(12)
                try:
                    with prism._directory(FOLDER,create=True) as folder:
                        _protected(folder)
                        try:
                            prism._new_file(folder,temp,key.encode("ascii"))
                            os.replace(temp,FILE,src_dir_fd=folder,dst_dir_fd=folder)
                            os.fsync(folder)
                        finally:
                            try:
                                os.unlink(temp, dir_fd=folder)
                            except FileNotFoundError:
                                pass
                except OSError:
                    raise ValueError("Could not save the provider setting. Check your private folder.") from None
                mod_sources._KEY, SOURCE = key, "saved"
            else:
                raise ValueError("Choose a provider setting.")
        return dict(curseforge=SOURCE or "off")
