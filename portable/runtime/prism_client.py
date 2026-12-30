"""Local, read-only Prism client settings. Never run the configured Java path."""
import re

import prism


def _general(raw):
    settings = {}
    for line in raw.decode().splitlines():
        line = line.strip()
        if line.startswith("[") and line != "[General]":
            break
        key, sep, value = line.partition("=")
        if sep:
            settings[key.strip()] = value.strip().strip('"')
    return settings


def runtime(raw):
    try:
        with prism._directory(prism.INSTANCES.parent) as folder:
            defaults = _general(prism._read(folder, "prismlauncher.cfg")[0])
    except (OSError, ValueError):
        defaults = {}
    local = _general(raw)

    def selected(key):
        return local if local.get(key) == "true" else defaults

    java = selected("OverrideJavaLocation")
    memory = selected("OverrideMemory")
    args = selected("OverrideJavaArgs").get("JvmArgs", "")
    commands = selected("OverrideCommands")
    version = re.fullmatch(r"(?:1\.)?([1-9][0-9]?)(?:[._+-][0-9A-Za-z._+-]+)?", java.get("JavaVersion", ""))
    arch = (java.get("JavaRealArchitecture") or java.get("JavaArchitecture", "")).lower()

    def mib(field):
        value = memory.get(field, "")
        return int(value) if re.fullmatch("[1-9][0-9]{0,6}", value) else 0

    return dict(override=java is local, memoryOverride=memory is local,
                major=int(version[1]) if version else 0,
                bits=64 if arch in ("64", "x86_64", "amd64", "aarch64", "arm64", "x64") else
                     32 if arch in ("32", "x86", "i386", "i686") else 0,
                minimum=mib("MinMemAlloc"), maximum=mib("MaxMemAlloc"),
                heapFlags=bool(re.search(r"(?:^|\s)-X(?:ms|mx)", args)),
                hooks=any(commands.get(key) for key in
                          ("PreLoadCommand", "PreLaunchCommand", "WrapperCommand", "PostExitCommand")),
                automatic=defaults.get("AutomaticJavaSwitch") == "true" or java.get("AutomaticJava") == "true",
                pinned=defaults.get("PinnedJavaPaths", "") not in ("", "{}"))
