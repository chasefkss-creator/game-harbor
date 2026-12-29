"""Room-specific Linux launch files for Steam dedicated servers."""
from contextlib import closing
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import tempfile


_ZOMBOID = dict(standard='Apocalypse', relaxed='Rising', hard='Extinction')
_PENALTY = dict(standard='ItemAndEquipment', relaxed='None', hard='All')
_COMMON = dict(players=['Player limit', 1, 32, 8], xp=['XP multiplier', 0.1, 10, 1])
GAMES = {
    'zomboid': dict(name='Project Zomboid', port=16261, app='380870', exe='start-server.sh',
                    presets=list(_ZOMBOID),
                    settings=dict(_COMMON, zombies=['Zombie population', 0, 4, 0.65],
                                  day=['Hours per game day', 1, 24, 1],
                                  startMonth=['Start month (January = 1)', 1, 12, 7],
                                  saveMinutes=['Save every (minutes)', 1, 60, 5],
                                  pauseEmpty=['Pause when empty', 0, 1, 1],
                                  starterKit=['Starter kit', 0, 1, 0],
                                  multiHit=['Hit multiple zombies', 0, 1, 0],
                                  pvp=['Player vs player', 0, 1, 0]),
                    defaults=dict(standard={}, relaxed=dict(zombies=0.15, xp=2, day=2),
                                  hard=dict(zombies=1.2, xp=0.75))),
    'palworld': dict(name='Palworld', port=8211, app='2394010', exe='PalServer.sh',
                     presets=list(_PENALTY),
                     settings=dict(_COMMON, capture=['Capture rate', 0.1, 10, 1],
                                   resources=['Gathering multiplier', 0.1, 5, 1],
                                   daySpeed=['Daytime speed', 0.1, 3, 1],
                                   nightSpeed=['Night speed', 0.1, 3, 1],
                                   spawn=['Pal spawn multiplier', 0.1, 3, 1],
                                   deterioration=['Building deterioration', 0, 5, 1],
                                   bases=['Bases per guild', 1, 10, 4],
                                   raids=['Enemy raids', 0, 1, 1]),
                     defaults=dict(standard={}, relaxed=dict(xp=2, capture=2, resources=2),
                                   hard=dict(xp=0.75, capture=0.75, resources=0.75))),
}


def room_port(room):
    """The UDP port chosen for this run. Windows hosts and older rooms use the default."""
    default = GAMES[room['game']]['port']
    return default if room.get('location') == 'windows' else room.get('port', default)


def validate(room):
    game = room.get('game')
    if game not in ('zomboid', 'palworld'):
        raise ValueError('Choose a dedicated game.')
    spec = GAMES[game]
    preset = room.get('preset', 'standard')
    if preset not in spec['presets']:
        raise ValueError('Choose a listed game preset.')
    options = room.get('settings', {})
    if not isinstance(options, dict) or options.keys() - spec['settings'].keys():
        raise ValueError('Unknown game settings.')
    settings = {}
    for key, (label, low, high, default) in spec['settings'].items():
        value = options.get(key, spec['defaults'][preset].get(key, default))
        if type(value) not in (int, float) or not low <= value <= high:
            raise ValueError(f'{label} must be between {low} and {high}.')
        if key in ('players', 'day', 'startMonth', 'saveMinutes', 'pauseEmpty', 'starterKit', 'multiHit', 'pvp', 'bases', 'raids'):
            if int(value) != value:
                raise ValueError(f'{label} must be a whole number.')
            value = int(value)
        if key in options or key in ('players','xp','zombies','day','capture','resources'):
            settings[key] = value
    mods = room.get('mods', [])
    if not isinstance(mods, list) or len(mods) > 100:
        raise ValueError('Use a list of up to 100 Workshop mods.')
    if mods and game != 'zomboid':
        raise ValueError('Palworld server mods require the Windows edition.')
    normalized = []
    for mod in mods:
        if not isinstance(mod, dict) or any(not isinstance(mod.get(k, ''), str) for k in ('workshop','id','map')):
            raise ValueError('Enter a Workshop number and a Mod ID.')
        workshop, ident, folder = (mod.get(k, '').strip() for k in ('workshop','id','map'))
        ident = ident.removeprefix('\\')
        if not re.fullmatch(r'[1-9][0-9]{0,18}', workshop):
            raise ValueError('Enter a numeric Steam Workshop ID.')
        for part in [ident] + ([folder] if folder else []):
            if part in ('.', '..') or not re.fullmatch(r"[\w .,'()!+&@#\[\]-]{1,100}", part):
                raise ValueError('Use one Mod ID and optional map folder per entry.')
        if any(m['id'] == ident and m['workshop'] != workshop for m in normalized):
            raise ValueError('The same Mod ID cannot come from different Workshop items.')
        entry = dict(workshop=workshop, id=ident, map=folder)
        if entry not in normalized:
            normalized.append(entry)
    room.update(preset=preset, settings=settings, mods=normalized)


def _write(path, text):
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(dir=path.parent, mode='w', encoding='utf8', delete=False) as tmp:
        tmp.write(text)
    os.replace(tmp.name, path)


def private_home(read, write):
    """systemd-run options that hide the home folder except for these paths.

    Game servers run mods other people wrote. An empty home and runtime directory
    keep keys, saved logins and the desktop session out of their reach.
    """
    options = ['-p', 'ProtectHome=tmpfs']
    for kind, paths in (('BindReadOnlyPaths', read), ('BindPaths', write)):
        for path in paths:
            # The real folder, then the name the server knows it by if a link differs.
            names = dict.fromkeys((str(Path(path).resolve()), os.path.abspath(path)))
            if any(c in name for name in names for c in ':\\"\'%') or not all(map(str.isprintable, names)):
                raise ValueError('Move Game Harbor to a folder without special characters.')
            # systemd splits this value at spaces unless each path is quoted.
            entry = ':'.join(f'"{name}"' if ' ' in name else name for name in names)
            options += ['-p', f'{kind}={entry}']
    return options


def _engine(server, world, spec):
    # The Steam install remains pristine. Workshop content belongs to this room's
    # engine cache and can be downloaded again after a dedicated server update.
    engine = world.parent / 'engine'
    manifest = server / 'steamapps' / f"appmanifest_{spec['app']}.acf"
    revision = str((manifest if manifest.is_file() else server / spec['exe']).stat().st_mtime_ns)
    marker = engine / '.harbor-version'
    if engine.exists() and not marker.is_file():
        raise ValueError('Unrecognized room engine directory. Its files were left untouched.')
    if not marker.is_file() or marker.read_text() != revision or not (engine / spec['exe']).is_file():
        with tempfile.TemporaryDirectory(dir=world.parent) as folder:
            staging, old = Path(folder) / 'new', Path(folder) / 'old'
            staging.mkdir(mode=0o700)
            sources = [p for p in server.iterdir() if p.name != 'steamapps']
            subprocess.run(['cp', '-a', '--reflink=auto', '--', *sources, staging], check=True)
            # Keep any files shipped in Pal/Saved separate from actual room saves.
            bundled = Path(staging) / 'Pal/Saved'
            if spec is GAMES['palworld'] and bundled.exists():
                bundled.rename(Path(staging) / 'bundled-saved')
            _write(Path(staging) / marker.name, revision)
            # Swap whole folders, so an interruption never leaves half an engine.
            if engine.exists():
                os.rename(engine, old)
            os.rename(staging, engine)
    return engine


ZOMBOID_SAVE = Path('Saves/Multiplayer/harbor')
ZOMBOID_DATABASES = {
    ZOMBOID_SAVE / 'players.db': 'SELECT world, username, steamid, playerIndex, data FROM networkPlayers LIMIT 0',
    Path('db/harbor.db'): 'SELECT world, username, steamid, password FROM whitelist LIMIT 0',
}
ZOMBOID_FILES = (ZOMBOID_SAVE / 'WorldDictionary.bin', Path('Server/harbor.ini'), *ZOMBOID_DATABASES)


def has_zomboid_files(world):
    return all(not p.is_symlink() and p.is_file() and p.stat().st_size
               for p in (world / path for path in ZOMBOID_FILES))


def _open_database(path, scratch):
    """Open a save database for checking, without ever changing the save.

    A server that died mid-write leaves a journal, which SQLite must apply before
    the file can be read. Do that on a copy. The game repairs the original itself.
    """
    sidecars = [path.with_name(path.name + end) for end in ('-journal', '-wal')]
    if any(p.is_file() and p.stat().st_size for p in sidecars):
        for source in (path, *sidecars):
            if source.is_symlink():
                raise ValueError(f'Unsafe Zomboid {path.name}. Check the original save.')
            if source.is_file():
                shutil.copyfile(source, Path(scratch) / source.name)
        return sqlite3.connect(Path(scratch) / path.name)
    return sqlite3.connect(path.absolute().as_uri() + '?mode=ro', uri=True)


def check_zomboid_save(world):
    # Build 42 creates both databases even before the first player joins.
    # Only inspect offline copies or worlds before starting their server.
    ini = world / 'Server/harbor.ini'
    if not has_zomboid_files(world):
        raise ValueError('Incomplete Zomboid save. Check the world, player database and server account files.')
    settings = ini.read_text().splitlines()
    for key in ('ResetID', 'ServerPlayerID'):
        if not any(line.startswith(key + '=') and line.partition('=')[2].strip() for line in settings):
            raise ValueError(f'Missing Zomboid {key}. Check the original server settings.')
    for path, query in ZOMBOID_DATABASES.items():
        try:
            with (tempfile.TemporaryDirectory(dir=world.parent) as scratch,
                  closing(_open_database(world / path, scratch)) as db):
                db.execute(query)
                if db.execute('PRAGMA quick_check(1)').fetchone() != ('ok',):
                    raise ValueError(f'Damaged Zomboid {path.name}. Check the original save.')
        except sqlite3.Error as exc:
            raise ValueError(f'Cannot read Zomboid {path.name}. Check the original save.') from exc


def _zomboid(engine, world, room):
    save = world / ZOMBOID_SAVE
    if any((save / name).exists() for name in ('WorldDictionary.bin', 'players.db', 'map_t.bin')):
        check_zomboid_save(world)
    settings = room['settings']
    mods = room['mods']
    maps = [m['map'] for m in mods if m['map']]
    options = dict(PublicName=room['name'], Password=room['password'], Public='false',
                   DefaultPort=room_port(room), UDPPort=room_port(room) + 1, UPnP='false', PVP='false',
                   MaxPlayers=settings['players'], PauseEmpty='true', SaveWorldEveryMinutes=5,
                   RCONPassword='', WorkshopItems=';'.join(dict.fromkeys(m['workshop'] for m in mods)),
                   Mods=';'.join(dict.fromkeys('\\' + m['id'] for m in mods)),
                   Map=';'.join(dict.fromkeys([*maps, 'Muldraugh, KY'])))
    for key, field in (('pvp','PVP'),('pauseEmpty','PauseEmpty')):
        if key in settings:
            options[field] = str(bool(settings[key])).lower()
    options['SaveWorldEveryMinutes'] = settings.get('saveMinutes', 5)
    ini = world / 'Server' / 'harbor.ini'
    # Keep the generated ResetID, ServerPlayerID and unrelated server options.
    lines = ini.read_text().splitlines() if ini.exists() else []
    lines = [line for line in lines if line.partition('=')[0].strip() not in options]
    lines.extend(f'{key}={value}' for key, value in options.items())
    _write(ini, '\n'.join(lines) + '\n')

    preset = _ZOMBOID[room['preset']]
    template = engine / 'media/lua/shared/Sandbox' / (preset + '.lua')
    day = settings['day']
    population = settings['zombies']
    # Build 42's DayLength enum includes a 90-minute entry after 1 hour.
    fields = dict(DayLength=day + (2 if day == 1 else 3), Global=settings['xp'],
                  PopulationMultiplier=population,
                  Zombies=1 + sum(population < x for x in (2.5, 1.6, 1.2, 0.65, 0.15)))
    for key, field in (('startMonth','StartMonth'),('starterKit','StarterKit'),('multiHit','MultiHitZombies')):
        if key in settings:
            fields[field] = settings[key] if key == 'startMonth' else str(bool(settings[key])).lower()
    if template.is_file():
        lua = re.sub(r'^\s*return\s*\{', 'SandboxVars = {', template.read_text(), count=1)
        lua = re.sub(r'\bVersion\s*=', 'VERSION =', lua, count=1)
        for key, value in fields.items():
            lua, count = re.subn(rf'(?m)^(\s*{key}\s*=\s*)[^,\n]+', rf'\g<1>{value}', lua)
            if count != 1:
                raise ValueError(f'Unexpected Project Zomboid preset field: {key}.')
    else:
        raise ValueError('Reinstall the Build 42 server to restore its sandbox presets.')
    _write(ini.with_name('harbor_SandboxVars.lua'), lua)
    # Worker supplies the initial administrator password on stdin. Passing
    # -adminpassword would also write that credential into the server log.
    return [str(engine / 'start-server.sh'), '-cachedir=' + str(world), '-servername', 'harbor']


def _palworld(engine, world, room):
    saved = world / 'Saved'
    saved.mkdir(mode=0o700, exist_ok=True)
    link = engine / 'Pal/Saved'
    if link.is_symlink():
        link.unlink()
    link.parent.mkdir(exist_ok=True)
    link.symlink_to(saved, target_is_directory=True)
    settings = room['settings']
    options = dict(ServerName=f'"{room["name"]}"', ServerPassword=f'"{room["password"]}"',
                   AdminPassword=f'"{room["admin"]}"', ServerPlayerMaxNum=settings['players'],
                   PublicPort=room_port(room), RCONEnabled='False', RESTAPIEnabled='False',
                   bIsPvP='False', bAutoResetGuildNoOnlinePlayers='False',
                   DeathPenalty=_PENALTY[room['preset']], ExpRate=settings['xp'],
                   PalCaptureRate=settings['capture'], CollectionDropRate=settings['resources'])
    for key, field in (('daySpeed','DayTimeSpeedRate'), ('nightSpeed','NightTimeSpeedRate'),
                       ('spawn','PalSpawnNumRate'), ('deterioration','BuildObjectDeteriorationDamageRate'),
                       ('bases','BaseCampMaxNumInGuild')):
        if key in settings:
            options[field] = settings[key]
    if 'raids' in settings:
        options['bEnableInvaderEnemy'] = str(bool(settings['raids']))
    template = (engine / 'DefaultPalWorldSettings.ini').read_text(encoding='utf-8-sig')
    match = re.search(r'(?m)^OptionSettings=\((.*)\)\s*$', template)
    if not match:
        raise ValueError('Palworld default configuration is missing OptionSettings.')
    body = match[1]
    for key, value in options.items():
        body, count = re.subn(rf'(^|,)\s*{key}=(?:"[^"]*"|[^,]*)',
                              lambda m: f'{m[1]}{key}={value}', body)
        if not count:
            body += f',{key}={value}'
    _write(saved / 'Config/LinuxServer/PalWorldSettings.ini',
           '[/Script/Pal.PalGameWorldSettings]\nOptionSettings=(' + body + ')\n')
    return [str(engine / 'PalServer.sh'), f'-port={room_port(room)}', f'-QueryPort={room_port(room) + 1}', '-NoMods', '-log']


def prepare(server: Path, world: Path, room):
    validate(room)
    for key in ('name', 'password', 'admin'):
        value = room.get(key)
        if key == 'password' and room.get('network') == 'lan' and value == '':
            continue
        if not isinstance(value, str) or not value or not value.isprintable() or any(c in value for c in '"\\'):
            raise ValueError('Invalid dedicated server name or credentials.')
    world = world.resolve()
    world.mkdir(mode=0o700, parents=True, exist_ok=True)
    engine = _engine(server.resolve(), world, GAMES[room['game']])
    adapter = _zomboid if room['game'] == 'zomboid' else _palworld
    return adapter(engine, world, room), engine, {}


def ready(game, line):
    if game == 'zomboid':
        return '*** SERVER STARTED ***' in line
    return game == 'palworld' and ('Running Palworld dedicated server on' in line or
                                   'Game Server Started' in line)


def command(game, action):
    if game == 'zomboid':
        return {'save': 'save', 'stop': 'quit'}.get(action, '')
    return ''  # Worker sends SIGINT to the Palworld process group.
