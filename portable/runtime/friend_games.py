"""Host-configured relay endpoints and the opt-in Minecraft Game Night allowlist."""
from contextlib import closing
import fcntl
import ipaddress
import json
import os
import re
import sqlite3
import time
import uuid

if __package__:
    from .access import DOMAIN
    from .share import pack_steps
else:
    from access import DOMAIN
    from share import pack_steps

MINECRAFT_PORT = 25577
BUILTIN = "Game Harbor"  # A launch mode, never a server address.


def public_name(host):
    # No lookup. Only a host-provided endpoint is ever used, never a room address.
    return (len(host) <= 253 and host != DOMAIN.split(':')[0]
            and not host.endswith(('.local', '.lan', '.home', '.internal', '.localhost', '.arpa'))
            and re.fullmatch(r'(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}', host))


def relay(value):
    host, _, port = value.lower().partition(':')
    if not re.fullmatch('[1-9][0-9]{0,4}', port) or int(port) > 65535:
        return None
    if not public_name(host):
        try:
            ip = ipaddress.IPv4Address(host)
        except ValueError:
            return None
        if not ip.is_global or ip.is_multicast or ip.is_reserved:
            return None
    return host, int(port)


def minecraft_endpoint(value):
    """A Java relay can publish a DNS name whose SRV record supplies the port."""
    if ':' not in value and public_name(value.lower()):
        return value.lower(), None
    return relay(value)


def players(value):
    names = [name.strip(' ') for name in value.split(',')]
    if (any(not re.fullmatch('[A-Za-z0-9_]{3,16}', name) for name in names)
            or len({name.lower() for name in names}) != len(names)):
        raise ValueError('Check the Minecraft Java names on the Game Night player list.')
    return names


def minecraft_config():
    """Capture both settings at approval. The worker has a different environment."""
    address = os.getenv('HARBOR_MINECRAFT_RELAY', '')
    names = os.getenv('HARBOR_MINECRAFT_PLAYERS', '')
    if not address or not names:
        return ''
    if address != BUILTIN and not minecraft_endpoint(address):
        raise ValueError('Check the Minecraft game relay address.')
    return json.dumps([address, ','.join(players(names))])


def approved_players(config):
    if not config:
        return []
    address, names = json.loads(config)
    if address != BUILTIN and not minecraft_endpoint(address):
        raise ValueError('Invalid Minecraft game relay.')
    return players(names)


def verified(directory, names):
    """Only accept the exact Java accounts returned by the server's own name lookup."""
    path = directory / 'whitelist.json'
    props = directory / 'server.properties'
    if path.is_symlink() or props.is_symlink():
        return False
    try:
        settings = props.read_text().splitlines()
        for key, expected in (('online-mode', 'true'), ('white-list', 'true'),
                              ('enforce-whitelist', 'true'), ('server-port', str(MINECRAFT_PORT))):
            if [line for line in settings if line.startswith(key + '=')] != [f'{key}={expected}']:
                return False
        entries = json.loads(path.read_text())
        if not names or not isinstance(entries, list) or len(entries) != len(names):
            return False
        ids = {uuid.UUID(entry['uuid']) for entry in entries}
        return (len(ids) == len(names) and all(item.int for item in ids) and
                {entry['name'].lower() for entry in entries} == {name.lower() for name in names})
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        return False


def minecraft_session(root, key):
    """Read only the selected approved run. Even a stale 'running' row needs a live supervisor."""
    try:
        config = minecraft_config()
        if not config or json.loads(config)[0] == BUILTIN:
            return None
        with closing(sqlite3.connect((root / 'harbor.sqlite').as_uri() + '?mode=ro', uri=True, timeout=.5)) as db:
            row = db.execute("""SELECT r._started,n.version,n.pack FROM requests r JOIN game_night n ON r.id=n.id
                                WHERE r.id=? AND r._friend_game=? AND r.game='minecraft'
                                AND ((r.modpack='vanilla' AND n.pack='') OR
                                     (r.modpack='catalog' AND n.pack=r.mod_revision AND n.pack!=''))
                                AND r.status='running' AND n.status='live' AND (r.expires=0 OR r.expires>?)""",
                             (key, config, time.time())).fetchone()
        if not row or not verified(root / key, approved_players(config)):
            return None
        with (root / 'active.lock').open('rb') as lock:
            try:
                fcntl.flock(lock, fcntl.LOCK_SH | fcntl.LOCK_NB)
                return None  # No exclusive worker lock.
            except BlockingIOError:
                pass
        host, port = minecraft_endpoint(json.loads(config)[0])
        started, version, pack = row
        if not re.fullmatch(r'[0-9]{1,3}(?:\.[0-9]{1,4}){1,3}', version):
            return None
        steps, attachment = [], ""
        if pack:
            if __package__:
                from . import runtimes
            else:
                import runtimes
            _, meta = runtimes._load(root, pack)
            if version != meta["version"]:
                return None
            sync = runtimes.sync_code(meta)
            if meta.get("technic"):
                pin = runtimes.technic_server.SERVERS[meta["project"]]
                steps.append(f"Install {meta['title']} from Technic for {meta['loader']} · {pin.page}")
            elif "custom" in meta:
                steps.append(f"Use the attached .mrpack for {meta['loader']}.")
                attachment = f"/export/{meta['custom']}.mrpack"
            else:
                url = f"https://modrinth.com/modpack/{meta['project']}/version/{meta['release']}"
                steps.append(f"Matching pack for {meta['loader']} · {url}")
            if sync:
                steps.extend([pack_steps(sync), sync])
        return started, dict(game='minecraft', title='Minecraft Java', address=host, port=port, packFile=attachment,
                             code='', password='', version=version, steps=steps + [
                                 f'Open Minecraft Java {version} with the account your host added.',
                                 'Choose Multiplayer → Direct Connection.',
                                 'Paste the address exactly as shown and choose Join Server.'])
    except (OSError, ValueError, sqlite3.Error):
        return None
