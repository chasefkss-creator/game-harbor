"""Optional, explicit public game endpoints. These settings never publish the dashboard."""
import json
import os
if __package__:
    from .access import write
    from .friend_games import BUILTIN, minecraft_endpoint, players, relay
else:
    from access import write
    from friend_games import BUILTIN, minecraft_endpoint, players, relay


def load(path):
    if not path.exists():
        return {}
    error = "Check the optional public game addresses in games.json or move that file out to return to home play."
    if path.is_symlink() or path.stat().st_size > 4096:
        raise ValueError(error)
    try:
        values = json.loads(path.read_text())
    except ValueError:
        raise ValueError(error) from None
    return values


def validated(values):
    error = "Enter a public game address and port. For Minecraft, also enter approved player names."
    if len(json.dumps(values)) > 4096:
        raise ValueError("The address list is too long.")
    keys = {"minecraft", "players", "zomboid", "palworld"}
    if not isinstance(values, dict) or not values.keys() <= keys or bool("minecraft" in values) != bool("players" in values):
        raise ValueError(error)
    selected = {}
    for game in keys.intersection(values) - {"players"}:
        endpoint = values[game]
        parse = minecraft_endpoint if game == "minecraft" else relay
        builtin = game == "minecraft" and endpoint == BUILTIN
        if not isinstance(endpoint, str) or (not builtin and not parse(endpoint)):
            raise ValueError(error)
        selected["HARBOR_" + game.upper() + "_RELAY"] = endpoint
    if "players" in values:
        if not isinstance(values["players"], str):
            raise ValueError(error)
        selected["HARBOR_MINECRAFT_PLAYERS"] = ",".join(players(values["players"]))
    return selected


def configure(path):
    os.environ.update(validated(load(path)))


def settings(path, body):
    if body is None:
        values = load(path)
        validated(values)
        return values
    validated(body)
    write(path, json.dumps(body))
    return dict(saved=True)
