"""Server-authored Discord invite text, copied by the host. No messaging service."""
import time

if __package__:
    from .access import OWNER, PUBLIC
else:
    from access import OWNER, PUBLIC

GAMES = {'valheim': 'Valheim', 'zomboid': 'Project Zomboid', 'palworld': 'Palworld', 'minecraft': 'Minecraft'}


def addresses(access):
    """Game Harbor addresses that friends who currently have access can open."""
    scopes = {d['scope'] for d in list(access.devices.values())
              if d['actor'] != OWNER and d['expires'] > time.time()}
    found = []
    if 'guest' in scopes and access.lan:
        found.append(('At home', access.lan))
    if 'remote' in scopes:
        found.append(('Away', PUBLIC))
    return found or [('', access.lan or PUBLIC)]


def world_text(access, game, name, code, network=''):
    """The message for a running world, ready to paste into a chat such as Discord."""
    # Never let a world name ping a channel or embed a link in copied text.
    name = ' '.join(str(name or 'World').split())[:40]
    if any(mark in name.lower() for mark in ('@', '<', '>', '://', 'www.', 'discord.gg/', '](')):
        name = 'World'
    lines = [f'“{name}” ({GAMES[game]}) is up.']
    links = addresses(access)
    if network == 'lan':
        links = links[:1]  # The home address first, when there is one.
    for where, base in links:
        label = f'Join ({where.lower()})' if len(links) > 1 else 'Join'
        lines.append(f'{label}: {base}/play#{game}.{code}')
    if network == 'lan':
        lines.append('Playable on the home network only.')
    lines.append(f'Game Harbor code: {code}')
    return '\n'.join(lines)


def pack_steps(sync):
    """A copied link or address is separate from a Friends & chat invitation."""
    if sync.startswith("GH1."):
        return ("For automatic setup, ask the host for a Friends & chat invite. On your gaming PC, "
                "open Invitations → Accept & check pack. Review it and choose Install & join only if you trust it. "
                "For manual setup, paste the code below into Game Harbor Pack Helper.")
    return ("Custom pack. Paste the code below into Game Harbor Pack Helper and select the attached .mrpack. "
            "Review it before importing.")


def minecraft_text(address, sync="", pack=""):
    steps = f"{pack_steps(sync)}\n{sync}\n" if sync else ""
    if not sync and pack:
        if __package__:
            from . import technic_server
        else:
            import technic_server
        for pin in technic_server.SERVERS.values():
            if pack == pin.label:
                steps = f"Install {pack} from Technic and launch that profile.\n{pin.page}\n"
                break
    return f'Minecraft is up on the home network.\n{steps}In Minecraft Java, choose Multiplayer → Direct Connection.\nServer address: {address}'


def annotate(app, rows):
    """Put the ready-made message on each running world, so one tap can copy it."""
    for row in rows:
        game = row.get('game', 'valheim')
        if row.get('status') != 'running':
            continue
        if game == 'minecraft':
            if row.get('address'):
                row['share'] = minecraft_text(row['address'], row.get('syncCode', ''), row.get('pack_title', ''))
        elif game in GAMES and row.get('invite'):
            row['share'] = world_text(app.access, game, row.get('name'), row['invite'], row.get('network'))


def message(app, scope, token, game, ident):
    if game == 'minecraft':
        rows = app.api('/api/harbor', OWNER, None, scope, token)['requests']
    elif game in GAMES:
        rows = app.api('/api/valheim' if game == 'valheim' else '/api/dedicated', OWNER, None, scope, token)['rooms']
    else:
        rows = []
    for row in rows:
        if row['id'] == ident and row.get('game', 'valheim') == game and row.get('share'):
            return row['share']
    raise ValueError('Start the world first, then invite friends.')


def handle(app, actor, scope, token, body):
    """Old clients can preview or copy. Never forward recipients or message text."""
    if actor != OWNER:
        raise PermissionError()
    if body is None:
        return dict(chats=[])
    if not isinstance(body, dict) or set(body) != {"game", "id"} or not isinstance(body["game"], str):
        raise ValueError("Use Copy Discord invite in Game Harbor.")
    return dict(message=message(app, scope, token, body["game"], body["id"]))
