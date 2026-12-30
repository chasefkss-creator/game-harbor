"""Local, owner-approved worlds. One independent systemd worker per running game."""
import contextlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import signal
import stat
import subprocess
import sys
import tempfile
import threading
import time

HERE = Path(__file__).resolve().parent
if __name__ == '__main__':
    sys.path.insert(0, str(HERE))
import copies
import dedicated_games as games
from dedicated_status import ZomboidStatus
from dedicated_hosts import WindowsHosts
from valheim import _same, _write, free_port

ACTIVE = {'starting', 'running', 'stopping'}
# A large or modded world can take minutes to save. The unit limit leaves room for
# Palworld's autosave wait, the save, a SIGTERM and the backup copy.
SAVE_TIMEOUT = 180
TERM_TIMEOUT = 30
UNIT_STOP_TIMEOUT = 65 + SAVE_TIMEOUT + TERM_TIMEOUT + 90
REQUEST_TTL = 3600  # As for Minecraft and Valheim requests.
BACKUP_LIMITS = (6, 12, 24)
STOP_MINUTES = (0, 15, 30, 60, 120)
ID = re.compile('[0-9a-f]{32}')
NAME = re.compile('[a-zA-Z0-9_][a-zA-Z0-9 _-]{0,39}')

DIRECT_MODS = [dict(workshop='3508537032', id='NeatUI_Framework'),
               dict(workshop='3451167732', id='ModernStatus')]

def read(path):
    return json.loads(path.read_text()) if path.exists() else {}

def discard_request(folder):
    """Forget a request that never ran. Only its two records are removed, never a world."""
    for name in ('room.json','status.json'):
        (folder/name).unlink(missing_ok=True)
    with contextlib.suppress(OSError):
        folder.rmdir()

def copy_world(source, target, game):
    if source.is_symlink() or any(p.is_symlink() for p in source.rglob('*')):
        raise ValueError('Cannot copy a world containing links.')
    if target.exists():
        raise ValueError('Destination already exists.')
    with tempfile.TemporaryDirectory(dir=target.parent) as tmp:
        stage = Path(tmp)/'copy'
        subprocess.run(['/usr/bin/cp','-a','--reflink=auto','--',source,stage],check=True)
        if game=='zomboid':
            games.check_zomboid_save(stage)
        stage.rename(target)

def has_save(data,game):
    if data.is_symlink():
        return False
    if game=='zomboid':
        return games.has_zomboid_files(data)
    elif game=='palworld':
        files=data.glob('Saved/SaveGames/*/*/Level.sav')
    else:
        return False
    return any(not p.is_symlink() and p.is_file() and p.stat().st_size>0 for p in files)

def wait_for_pal_save(world,proc,timeout=65):
    # No remote admin listener. Wait for a fresh automatic save to settle
    # before sending the Linux shutdown signal. Never wait indefinitely.
    requested=time.time_ns()
    deadline=time.monotonic()+timeout
    previous=None
    while time.monotonic()<deadline and proc.poll() is None:
        try:
            files=[p.stat() for p in world.glob('Saved/SaveGames/*/*/Level.sav') if not p.is_symlink()]
        except FileNotFoundError:
            files=[]
        current=max(((s.st_mtime_ns,s.st_size) for s in files if s.st_size),default=None)
        if current and current[0]>=requested and previous==current:
            return True
        previous=current
        time.sleep(1)
    return False

def backup_limit(folder):
    """Missing settings use the original limit. Unreadable settings suspend rotation."""
    path = folder/'retention.json'
    try:
        info = path.lstat()
    except FileNotFoundError:
        return BACKUP_LIMITS[0]
    except OSError:
        return None
    if not stat.S_ISREG(info.st_mode) or info.st_size > 128:
        return None
    try:
        keep = json.loads(path.read_text())
    except (OSError, ValueError):
        return None
    return keep if type(keep) is int and keep in BACKUP_LIMITS else None

def backup(folder, proven=True, manual=False):
    """Copy a changed world. proven means a server loaded it and then shut down cleanly.

    Each kind has its own allowance, so failed starts cannot rotate out good backups.
    """
    base = folder/'backups'
    base.mkdir(exist_ok=True)
    data = folder/'world'
    game = read(folder/'room.json')['game']
    if not has_save(data,game):
        raise ValueError('No saved world yet.')
    # Copying an unchanged world again would only push older saves out.
    newest = max((p.name for p in base.iterdir() if p.name.isdecimal()), default='')
    links = any(p.is_symlink() for p in data.rglob('*'))  # copy_world refuses these below.
    if newest and not links and _same(data, base/newest):
        if proven:
            copies.unproven(base, newest).unlink(missing_ok=True)
        if manual:
            copies.manual(base, newest).touch(mode=0o600)
        return newest
    key = str(time.time_ns())
    if not proven:
        copies.unproven(base, key).touch(mode=0o600)
    if manual:
        copies.manual(base, key).touch(mode=0o600)
    try:
        copy_world(data, base/key, game)
    except BaseException:
        copies.unproven(base, key).unlink(missing_ok=True)
        copies.manual(base, key).unlink(missing_ok=True)
        raise
    keep = backup_limit(folder)
    if keep is None:
        return key
    # Pinned and manual saves stay outside both allowances.
    spare = sorted(p for p in base.iterdir() if p.name.isdecimal() and not copies.pinned(base, p.name)
                   and not copies.manual(base, p.name).exists())
    doubtful = [p for p in spare if copies.unproven(base, p.name).exists()]
    for old in [p for p in spare if p not in doubtful][:-keep]+doubtful[:-keep]:
        copies.retire(base, old.name)
    return key

def backup_before_start(folder, game):
    """Keep what is on disk before a server touches it. After a crash, it is the only copy."""
    if not has_save(folder/'world', game):
        return
    try:
        backup(folder, proven=False)
    except (OSError, subprocess.SubprocessError):
        raise ValueError('Could not back up this world, so it was not started. Check free disk space.') from None
    except ValueError:
        pass  # A world that cannot be copied is damaged or has links. The checks before a start decide.

def install(root,game):
    spec = games.GAMES[game]
    base = root/game
    from platform_tools import steamcmd
    script = steamcmd()
    if script is None:
        raise ValueError('Install SteamCMD with the Linux software manager on the host, then try again.')
    target=base/'server'
    with (base/'install.log').open('wb') as log:
        subprocess.run([script,'+force_install_dir',target,'+login','anonymous','+app_update',
                        str(spec['app']),'+quit'],stdin=subprocess.DEVNULL,stdout=log,
                       stderr=subprocess.STDOUT,timeout=3600,check=True)
    if not (target/spec['exe']).is_file():
        raise ValueError('Incomplete SteamCMD installation.')

class Dedicated:
    def _direct_start(self, identity, device):
        # Provision the native installation and its paired guest together.
        # Never trust the display name, a LAN address or a client-supplied flag.
        if not device:
            return False
        try:
            allowed = read(self.root/'direct-start.json')
            return isinstance(allowed,dict) and allowed.get(device) == identity
        except (OSError, ValueError):
            return False

    def __init__(self,root,guest=None):
        self.root=Path(root)/'dedicated'
        self.lock=threading.RLock()
        self.installing=None
        self.messages={}
        self.zomboid_status = ZomboidStatus()
        self.windows = WindowsHosts(guest)
        for game in games.GAMES:
            (self.root/game/'rooms').mkdir(mode=0o700,parents=True,exist_ok=True)

    def _install(self,game):
        updating=(self.root/game/'server'/games.GAMES[game]['exe']).is_file()
        try:
            install(self.root,game)
            note='Server is up to date.' if updating else 'Server installed.'
        except ValueError as err:
            note=str(err)
        except (OSError,subprocess.SubprocessError):
            note='Installation failed. Check SteamCMD and disk space, then retry.'
        with self.lock:
            self.messages[game]=note
            self.installing=None

    def _remote_status(self, row, status, message, expires=0):
        folder = self.root / row['game'] / 'rooms' / row['id']
        if status == 'running' and row.get('played') is False:
            _write(folder/'room.json',dict(read(folder/'room.json'),played=True))
        write_status(folder,status,message,expires)

    def host(self, actor, device, address, body):
        if not device or not isinstance(body,dict):
            raise PermissionError()
        with self.lock:
            rooms = {r['id']: r for r in self._rooms()}
            return self.windows.exchange(actor,device,address,body,rooms,self._remote_status)

    def _rooms(self):
        self.windows.prune()
        for path in self.root.glob('*/rooms/*/room.json'):
            if not ID.fullmatch(path.parent.name):
                continue
            row=dict(read(path),id=path.parent.name)
            state=dict(status='failed',message='This world was not set up completely.',updated=0,expires=0,players=[])
            state.update(read(path.parent/'status.json'))
            if state.get('status') == 'pending' and time.time()-state['updated'] >= REQUEST_TTL:
                discard_request(path.parent)
                continue
            if row.get('location') == 'windows' and state.get('status') in ACTIVE:
                if not self.windows.assigned(row):
                    self._remote_status(row,'failed','Windows host disconnected. Check that PC before resuming.')
                    state = read(path.parent/'status.json')
                elif state.get('expires') and time.time() >= state['expires'] and state['status'] == 'running':
                    self._remote_status(row,'stopping','Time is up. Waiting for Windows to save.')
                    state = read(path.parent/'status.json')
            elif state.get('status') in ACTIVE and time.time()-state['updated']>90:
                ended=subprocess.run(['systemctl','--user','is-active','--quiet',unit(row)]).returncode
                latest=read(path.parent/'status.json')
                if state!={**state,**latest}:
                    state.update(latest)  # The worker reported while we looked.
                elif ended:
                    state.update(status='failed',message='Worker stopped. Check the server log.')
                    _write(path.parent/'status.json',state)
            yield row|state

    def pending(self):
        """Requests still waiting for the owner, for the Approvals page."""
        with self.lock:
            return [r for r in self._rooms() if r['status']=='pending']

    def handle(self,actor,identity,owner,address,body=None,*,native_device=None,managed_only=False):
        if not identity:
            raise PermissionError()
        with self.lock:
            rooms={r['id']:r for r in self._rooms()}
            joined=''
            direct = not owner and self._direct_start(identity,native_device)
            if body is not None:
                joined=self._change(identity,owner,address,body,rooms,native_device,direct) or ''
                rooms={r['id']:r for r in self._rooms()}
            visible=[]
            for row in rooms.values():
                live=row['status']=='running'
                manager=owner or row['creator']==identity
                # The PC actually running this world can play without asking
                # the owner for its own invite. Other installs still need one.
                hosting = native_device and row.get('hostDevice') == native_device
                if managed_only and (not (hosting or manager) or row['status'] not in ACTIVE):
                    continue
                if not manager and not hosting and not (live and identity in row['members']):
                    continue
                port=games.room_port(row)
                folder=self.root/row['game']/'rooms'/row['id']
                item={k:v for k,v in row.items() if k not in ('admin','creator','members','password','invite','hostDevice','hostAddress','createdOn')}
                remote = row.get('location') == 'windows'
                if not owner or remote or not live:
                    item.pop('timerToken', None)
                item['editable'] = bool(owner and not remote and not row.get('createdOn'))
                if direct and not remote and manager and row.get('createdOn') == native_device:
                    item['canManage'] = True
                if managed_only:
                    from harbor_lan import ticket
                    item['stopTicket'] = ticket('dedicated',row)
                endpoint = row['hostAddress'] if remote else address
                item.update(address=f"{endpoint}:{port}" if live and endpoint else '',
                    invite=row['invite'] if live and manager else '',password=row['password'] if live else '',
                    backups=sorted((p.name for p in (folder/'backups').glob('*')
                                    if p.name.isdecimal() and has_save(p,row['game'])),reverse=True) if owner else [])
                if owner:
                    item['copies'] = [dict(c, unproven=copies.unproven(folder/'backups', c['id']).exists())
                                      for c in copies.describe(folder/'backups', item['backups'])]
                if remote and owner and row['status'] in ('stopped','failed'):
                    item['resumeHost'] = next(iter(sorted(
                        (offers := self.windows.available(row['game'],row['hostDevice'])),
                        key=lambda key: offers[key].device != row['hostDevice'])), '')
                if live and not remote and row['game'] == 'zomboid':
                    item.update(self.zomboid_status.read(row, port))
                visible.append(item)
            catalog=[dict(id=g, name=s['name'],port=s['port'],settings=s['settings'],presets=s['presets'],defaults=s['defaults'],
                       installed=(self.root/g/'server'/s['exe']).is_file() and self.installing!=g,
                       installing=self.installing==g,message=self.messages.get(g,'')) for g,s in games.GAMES.items()]
            if direct:
                for game in catalog:
                    game['busy'] = any(r['game']==game['id'] and r['status'] in ACTIVE
                                       and r.get('location')!='windows' for r in rooms.values())
            return dict(owner=owner,rooms=visible,games=catalog,joined=joined,directStart=direct,
                        hosts=self.windows.listing() if owner else [])

    def _change(self,identity,owner,address,b,rooms,native_device=None,direct=False):
        if not isinstance(b,dict):
            raise ValueError('Invalid request.')
        action=b.get('action')
        if 'directStart' in b and not (direct and b['directStart'] is True and action=='start'):
            raise PermissionError()
        if 'host' in b and (not owner or action not in ('start','resume')):
            raise PermissionError()
        if action=='join':
            code=b.get('invite')
            if isinstance(code,str) and re.fullmatch('[A-F0-9]{12}',code):
                for row in rooms.values():
                    if row['status']=='running' and secrets.compare_digest(code,row['invite']):
                        if identity not in row['members']:
                            path=self.root/row['game']/'rooms'/row['id']/'room.json'
                            data=read(path)
                            data['members'].append(identity)
                            _write(path,data)
                        return row['id']
            raise ValueError('Check the invite and make sure the world is running.')
        if not owner and action=='stop':
            target = rooms.get(b['id']) if isinstance(b.get('id'),str) else None
            if not target or not (target['creator']==identity or
                                  native_device and native_device==target.get('hostDevice')):
                raise PermissionError()
        elif not owner and action=='resume' and direct:
            target = rooms.get(b['id']) if isinstance(b.get('id'),str) else None
            if (not target or target['creator'] != identity or target.get('createdOn') != native_device
                    or target.get('location') == 'windows'):
                raise PermissionError()
        elif not owner and action!='start':
            raise PermissionError()
        if action in ('install','start','profile'):
            game=b.get('game')
            if not isinstance(game,str) or game not in games.GAMES:
                raise ValueError('Choose a game.')
            spec=games.GAMES[game]
            if action=='install':
                if self.installing or any(r['game']==game and r['status'] in ACTIVE for r in rooms.values()):
                    raise ValueError('Another operation is active.')
                self.installing=game
                updating=(self.root/game/'server'/spec['exe']).is_file()
                self.messages[game]=('Updating' if updating else 'Installing')+' with SteamCMD…'
                threading.Thread(target=self._install,args=(game,),daemon=True).start()
                return
            hours=b.get('hours',0)
            if type(hours)!=int or hours not in (0,1,2,4) or b.get('network','lan') not in ('lan','online'):
                raise ValueError('Check duration and network.')
            if not owner and not direct and any(r['creator']==identity and r['status']=='pending' for r in rooms.values()):
                raise ValueError('A request is already waiting for approval.')
            row=dict(game=game,creator=identity,network=b.get('network','lan'),hours=hours,
                     preset=b.get('preset',spec['presets'][0]),settings=b.get('settings',{}),mods=b.get('mods',[]),
                     admin=secrets.token_hex(14),password='',members=[],invite='')
            games.validate(row)
            if action == 'profile':
                name = b.get('name')
                if not isinstance(name, str) or not NAME.fullmatch(name.strip()):
                    raise ValueError('Choose a valid name for this world.')
                key = b.get('id', '')
                if not isinstance(key, str) or any(r['game'] == game and r['id'] != key and
                        r['name'].casefold() == name.strip().casefold() for r in rooms.values()):
                    raise ValueError('Choose another name for this profile.')
                target = self.root / game / 'rooms'
                if key:
                    current = rooms.get(key)
                    if (not current or current['game'] != game or current.get('location') == 'windows'
                            or current['status'] not in ('stopped', 'failed') or current.get('createdOn')):
                        raise ValueError('Choose a stopped world on this PC.')
                    folder = target / key
                    original = read(folder / 'room.json')
                    for field in ('settings','hours','mods','preset','network'):
                        original[field] = row[field]
                    row = original
                else:
                    key = secrets.token_hex(16)
                    folder = target / key
                    folder.mkdir(mode=0o700)
                    write_status(folder, 'stopped', 'Profile saved. Start this world when ready.')
                row.update(id=key, name=name.strip())
                _write(folder / 'room.json', row)
                return
            if direct:
                if row['mods'] and (game != 'zomboid' or b.get('mods') != DIRECT_MODS):
                    raise ValueError('Choose the supported mod pack or no mods.')
                row['createdOn'] = native_device
        else:
            key=b.get('id')
            if not isinstance(key,str) or key not in rooms:
                raise ValueError('Choose a world.')
            current=rooms[key]
            game=current['game']
            folder=self.root/game/'rooms'/key
            row=read(folder/'room.json')
            state=current['status']
            if row.get('location') == 'windows':
                if action == 'stop' and state in ('starting','running'):
                    self._remote_status(row,'stopping','Waiting for Windows to save and stop.')
                    return
                if action != 'resume' or not b.get('host'):
                    raise ValueError('Offer hosting from the original Windows PC to resume this world.')
            elif 'host' in b:
                raise ValueError('This world is stored on Linux.')
            if action=='stop' and state=='pending':
                discard_request(folder)  # Withdrawn by the player who asked.
                return
            if action=='timer':
                token = current.get('timerToken')
                minutes = b.get('minutes')
                if (state != 'running' or not token or b.get('timerToken') != token
                        or (folder/'stop').exists() or (folder/'timer.json').exists()):
                    raise ValueError('Refresh the running world before changing its timer.')
                if type(minutes) is not int or minutes not in STOP_MINUTES:
                    raise ValueError('Choose a listed stop time or cancel the timer.')
                _write(folder/'timer.json', dict(token=token, minutes=minutes))
                return
            if action in ('stop','save'):
                if state not in (('starting','running') if action=='stop' else ('running',)):
                    raise ValueError('Refresh the world first.')
                if action=='save' and game!='zomboid':
                    raise ValueError('Stop Palworld to save and back up.')
                (folder/action).touch()
                return
            if action=='decline' and state=='pending':
                discard_request(folder)
                return
            if action in ('pin','unpin'):
                # Owner only: the permission check above lets nobody else this far.
                copies.pin(folder/'backups', b.get('backup'), action=='pin')
                return
            if action=='backup' and state in ('stopped','failed'):
                backup(folder, proven=state=='stopped', manual=True)
                return
            if action=='restore':
                stamp=b.get('backup')
                if not isinstance(stamp,str) or not re.fullmatch('[0-9]{15,21}',stamp):
                    raise ValueError('Choose a backup.')
                original=folder/'backups'/stamp
                if not has_save(original,game):
                    raise ValueError('Backup unavailable.')
                row.update(members=[],invite='',password='',creator=identity)
                row.pop('createdOn',None)
                row.pop('port',None)
            elif not (action=='approve' and state=='pending' or action=='resume' and state in ('stopped','failed')):
                raise ValueError('Refresh the world before trying that action.')
        base=self.root/game
        spec=games.GAMES[game]
        if action in ('start','restore'):
            name=b.get('name')
            if not isinstance(name,str) or not NAME.fullmatch(name.strip()):
                raise ValueError('Choose a world name of 1–40 letters, numbers, spaces, dashes or underscores.')
            row.update(id=secrets.token_hex(16),name=name.strip())
            if direct and any(r.get('createdOn')==native_device and r['game']==game
                              and r['name'].casefold()==row['name'].casefold() for r in rooms.values()):
                raise ValueError('Choose a new name or resume this saved world.')
            folder=base/'rooms'/row['id']
            if action=='restore' or (not owner and not direct):
                folder.mkdir(mode=0o700)
                if action=='restore':
                    try:
                        copy_world(original,folder/'world',game)
                    except Exception:
                        folder.rmdir()
                        raise
                write_status(folder,'stopped' if owner else 'pending','Restored copy ready.' if owner else 'Waiting for approval.')
                _write(folder/'room.json',row)
                return
        if 'host' in b:
            host = self.windows.select(b['host'],row,action=='resume')
            resume = action=='resume' and row.get('played') is not False
            if action=='resume' and not resume:
                # Declined, missed or failed before anyone could play. That PC has no save to
                # resume and may hold an empty folder with this ID, so start under a new one.
                row['id'] = secrets.token_hex(16)
                folder = folder.rename(folder.with_name(row['id']))
            elif action=='start':
                row['played'] = False
            folder.mkdir(mode=0o700,exist_ok=True)
            write_status(folder,'starting','Waiting for confirmation on Windows…')
            _write(folder/'room.json',row)
            host.room, host.phase, host.resume = row['id'], 'approved', resume
            return
        # A relay may keep forwarding the same ports after the previous online world closes.
        if game in ('zomboid', 'palworld') and row.get('network') != 'online' and os.getenv(f'HARBOR_{game.upper()}_RELAY'):
            raise ValueError(f"The {spec['name']} relay could expose this home world without a password. "
                             "Choose an Online world, or turn off the relay and clear its setting in Game Harbor.")
        if self.installing==game or not (base/'server'/spec['exe']).is_file():
            raise ValueError('Install the server first.')
        if not address or any(r['game']==game and r['status'] in ACTIVE and
                              r.get('location')!='windows' for r in rooms.values()):
            raise ValueError('Check the home network and stop the active world for this game first.')
        # A relay forwards to the default ports, so a world behind one cannot move.
        relayed=bool(os.getenv(f'HARBOR_{game.upper()}_RELAY'))
        # Reserve a gameplay pair for Zomboid, or gameplay and Steam query
        # ports for PalServer. The latter must not conflict with other games.
        row['port']=free_port(spec['port'],2,1 if relayed else 20)
        folder.mkdir(mode=0o700,exist_ok=True)
        for flag in ('stop','save','timer.json'):
            (folder/flag).unlink(missing_ok=True)
        row.update(session=secrets.token_hex(16),invite=secrets.token_hex(6).upper(),members=[],password=secrets.token_hex(8) if row['network']=='online' else '')
        # Status first: a world without one would be unreadable after an interruption.
        write_status(folder,'starting','Preparing the world…')
        _write(folder/'room.json',row)
        try:
            subprocess.run(['/usr/bin/systemd-run','--user','--collect','--quiet','--service-type=exec','--unit='+unit(row),
                '-p','UMask=0077','-p','NoNewPrivileges=yes','-p','PrivateTmp=yes','-p','ProtectSystem=strict',
                *games.private_home([HERE,base/'server'],[folder]),'-p',f'TimeoutStopSec={UNIT_STOP_TIMEOUT}s','-p','KillMode=mixed',
                '/usr/bin/python3','-I',str(Path(__file__).resolve()),str(folder)],check=True)
        except (OSError,subprocess.SubprocessError):
            write_status(folder,'failed','Could not start the host worker.')
            raise ValueError('Could not start the host worker.') from None

def unit(row):
    return 'game-harbor-local-'+row['game']+'.service'

def write_status(folder,status,message,expires=0,players=None,*,timer_token=None):
    state = dict(status=status,message=message,updated=int(time.time()),expires=expires,players=players or [])
    if timer_token and status == 'running':
        state['timerToken'] = timer_token
    _write(folder/'status.json',state)

def take_timer(folder, token):
    """Only accept a request for the current worker and current deadline."""
    path = folder/'timer.json'
    try:
        if not path.is_file():
            return None
        try:
            if path.is_symlink() or path.stat().st_size > 256:
                return None
            request = read(path)
        finally:
            path.unlink()
    except (OSError, ValueError):
        return None  # A bad command must never stop a running world.
    if isinstance(request, dict) and request.get('token') == token:
        minutes = request.get('minutes')
        if type(minutes) is int and minutes in STOP_MINUTES:
            return minutes
    return None

def track_mods(pending,line):
    match=re.match(r'^LOG\s*:\s*Mod\s+[^>]*> loading (.+)$',line.rstrip())
    if match:
        pending.discard(match[1])

def finish(proc, send):
    """End a server after a problem. Ask it to save first, and wait for all of it.

    proc is the game's launch script. It dies at once on a signal, while the game
    itself may still be saving, so wait for its whole process group.
    """
    def gone(seconds):
        deadline = time.monotonic()+seconds
        while True:
            proc.poll()
            try:
                os.killpg(proc.pid,0)
            except ProcessLookupError:
                proc.wait()
                return True
            if time.monotonic()>=deadline:
                return False
            time.sleep(.2)
    if send is not None:
        with contextlib.suppress(OSError,ValueError):
            send('stop')
            if gone(SAVE_TIMEOUT):
                return
    for sig,seconds in ((signal.SIGTERM,TERM_TIMEOUT),(signal.SIGKILL,10)):
        with contextlib.suppress(ProcessLookupError):
            os.killpg(proc.pid,sig)
        if gone(seconds):
            return

def worker(folder):
    row=read(folder/'room.json')
    game=row['game']
    world=folder/'world'
    stop=threading.Event()
    signal.signal(signal.SIGTERM,lambda *_:stop.set())
    proc=None
    expiry=0
    timer_token=secrets.token_hex(16)
    live=False
    asked=False
    def update(state,msg):
        try:
            write_status(folder,state,msg,expiry,timer_token=timer_token)
        except OSError:
            if not proc or proc.poll() is not None:
                raise
            # A full disk must not end a running game. The next update tries again.
    def send(action):
        cmd=games.command(game,action)
        if cmd:
            proc.stdin.write(cmd+'\n')
            proc.stdin.flush()
        else:
            os.killpg(proc.pid,signal.SIGINT)
    try:
        backup_before_start(folder,game)
        args,cwd,extra=games.prepare(folder.parents[1]/'server',world,row)
        env=dict(HOME=str(folder),PATH='/usr/bin:/bin',LANG='C.UTF-8',**extra)
        proc=subprocess.Popen(args,env=env,cwd=cwd,start_new_session=True,stdin=subprocess.PIPE,
                              stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,errors='replace')
        if game=='zomboid' and not (world/'db/harbor.db').exists():
            proc.stdin.write((row['admin']+'\n')*2)
            proc.stdin.flush()
        ready=threading.Event()
        shutdown_finished=threading.Event()
        pending={mod['id'] for mod in row['mods']}
        def listen():
            with (folder/'last.log').open('w') as log:
                for line in proc.stdout:
                    # Build 42's start-server.sh exits 0 even if Java crashed.
                    if game=='zomboid' and re.match(r'^LOG\s*:\s*General\s+[^>]*> Shutdown handling finished$',line.rstrip()):
                        shutdown_finished.set()
                    if not ready.is_set():
                        if pending:
                            track_mods(pending,line)
                        if games.ready(game,line):
                            ready.set()
                    if log.tell()<16*1024**2:
                        clean=line.replace(row['admin'],'[private]')
                        if row['password']:
                            clean=clean.replace(row['password'],'[private]')
                        log.write(clean)
                        log.flush()
        reader=threading.Thread(target=listen,daemon=True)
        reader.start()
        deadline=time.monotonic()+600
        heartbeat=0
        while proc.poll() is None:
            if ready.is_set() and not live:
                if pending:
                    asked=True
                    send('stop')
                    proc.wait(timeout=SAVE_TIMEOUT)
                    reader.join(3)
                    update('failed','Mods did not load: '+', '.join(sorted(pending)[:4])+'. Check dependencies and game version.')
                    return
                live=True
                expiry=int(time.time())+3600*row['hours'] if row['hours'] else 0
                heartbeat=0
            if live:
                minutes = take_timer(folder, timer_token)
                if minutes is not None:
                    expiry = int(time.time()) + 60 * minutes if minutes else 0
                    timer_token = secrets.token_hex(16)
                    heartbeat = 0
            if stop.is_set() or (folder/'stop').exists() or (expiry and time.time()>=expiry):
                fresh=True
                if game=='palworld' and live:
                    update('stopping','Waiting for the next Palworld autosave (up to 65 seconds)…')
                    fresh=wait_for_pal_save(world,proc)
                update('stopping','Saving and stopping…')
                asked=True
                send('stop')
                proc.wait(timeout=SAVE_TIMEOUT)
                reader.join(3)
                if not live:
                    update('failed','Stopped before startup completed.')
                elif proc.returncode not in (0,-signal.SIGINT,130):
                    update('failed','Server shutdown failed. Check the host log.')
                elif game=='zomboid' and not shutdown_finished.is_set():
                    update('failed','Zomboid shutdown was not confirmed. Check the host log. No backup created.')
                elif not has_save(world,game):
                    if game=='zomboid':
                        update('failed','Incomplete Zomboid save. Check world and account files. No backup created.')
                    else:
                        update('stopped','No world save found. Settings kept. No backup created.')
                else:
                    try:
                        backup(folder)
                    except (OSError,ValueError,subprocess.SubprocessError) as exc:
                        reason=str(exc) if type(exc) is ValueError else 'Check free disk space.'
                        update('stopped','World saved, but the backup failed. '+reason)
                        return
                    if not fresh:
                        update('stopped','No fresh autosave detected. Backed up the last save on disk.')
                    else:
                        update('stopped','Backed up the latest autosave.' if game=='palworld' else 'Stopped and backed up.')
                return
            if not live and time.monotonic()>deadline:
                raise TimeoutError('Server startup timed out.')
            if live and (folder/'save').exists():
                (folder/'save').unlink()
                send('save')
                update('running','Save requested.')
            elif time.monotonic()>=heartbeat:
                update('running' if live else 'starting','Running' if live else 'Waiting for server startup…')
                heartbeat=time.monotonic()+25
            stop.wait(1)
        raise RuntimeError('Server ended unexpectedly.')
    except Exception as exc:
        if proc and proc.poll() is None:
            update('stopping','Something went wrong. Saving and stopping…')
            finish(proc,None if asked else send)
        if type(exc) is ValueError and not live:
            detail=str(exc)  # Written for people, by the checks before a start.
        elif isinstance(exc,subprocess.TimeoutExpired):
            detail='The server did not stop in time. Its last save may be incomplete. No backup created.'
        else:
            detail=f'Host error ({type(exc).__name__}). Check the server log before retrying.'
        update('failed',detail)
        raise

if __name__=='__main__':
    worker(Path(sys.argv[1]))
