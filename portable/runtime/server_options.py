"""Validated Game Harbor session options. Network, EULA and command access stay host-controlled."""
import re

DEFAULTS = dict(difficulty="easy", players=6, view_distance=8, simulation_distance=6,
                ram_gb=4, pvp=True, monsters=True, seed="")
KEYS = set(DEFAULTS)
HOURS = (0, 1, 2, 4)


def choices():
    return dict(difficulty=["peaceful", "easy", "normal", "hard"], players=[2, 4, 6, 8, 10, 12],
                view_distance=[6, 8, 10, 12], simulation_distance=[4, 6, 8, 10],
                ram_gb=[3, 4, 6, 8], hours=list(HOURS))


def validate(data):
    """Return only session settings. Duration is checked by the request handler."""
    if not isinstance(data, dict):
        raise ValueError("Choose server settings.")
    valid = choices()
    result = {}
    for key, default in DEFAULTS.items():
        value = data.get(key, default)
        if type(value) is not type(default) or (key in valid and value not in valid[key]):
            raise ValueError(f"Choose a valid {key.replace('_', ' ')} setting.")
        result[key] = value
    # No control characters, property separators or backslash line continuations.
    if not re.fullmatch(r"[\w .+-]{0,64}", result["seed"]):
        raise ValueError("Use up to 64 letters, numbers, spaces, periods, plus signs, underscores or hyphens for the seed.")
    return result


def submitted(data):
    """Keep pack requests compatible with existing clients that omit settings."""
    hours = data.get("hours")
    if type(hours) is not int or hours not in HOURS:
        raise ValueError("Choose 1, 2 or 4 hours, or leave the server running until stopped.")
    settings = validate(data)
    return {key:value for key,value in settings.items() if key in data}


def properties(settings, *, legacy=False):
    """Include the legacy PvP and monster properties for pre-1.21.9 servers."""
    s = validate(settings)
    difficulty = choices()["difficulty"].index(s["difficulty"]) if legacy else s["difficulty"]
    return (f"max-players={s['players']}\n"
            f"difficulty={difficulty}\n"
            f"view-distance={s['view_distance']}\n"
            f"simulation-distance={s['simulation_distance']}\n"
            f"pvp={str(s['pvp']).lower()}\n"
            f"spawn-monsters={str(s['monsters']).lower()}\n"
            f"level-seed={s['seed']}\n")


def gamerules(settings, version):
    """Apply after startup on releases that replaced three server properties."""
    s = validate(settings)
    if not isinstance(version, str) or not re.fullmatch(r"[0-9]{1,3}(?:[.][0-9]{1,3}){1,2}", version):
        raise ValueError("Choose a supported Minecraft release.")
    release = tuple(map(int, version.split(".")))
    if release < (1, 21, 9):
        return []
    if release < (1, 21, 11):
        pvp, monsters, blocks = "pvp", "spawnMonsters", "commandBlocksEnabled"
    else:
        pvp, monsters, blocks = "minecraft:pvp", "minecraft:spawn_monsters", "minecraft:command_blocks_work"
    return [f"gamerule {blocks} false",
            f"gamerule {pvp} {str(s['pvp']).lower()}",
            f"gamerule {monsters} {str(s['monsters']).lower()}"]
