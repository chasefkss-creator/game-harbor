"""One owner-approved Valheim dedicated process, independent of the HTTP service.

Use an installed Linux Steam dedicated server or trusted self-contained copies
in valheim/profiles/<version-or-pack>. No uploaded executables or shell scripts.
"""
import contextlib
import filecmp
import functools
import hashlib
import json
import os
from pathlib import Path
import re
import secrets
import shutil
import socket
import signal
import stat
import subprocess
import sys
import tempfile
import threading
import time

try:
    import copies
except ModuleNotFoundError:  # The worker runs isolated, without this folder on its path.
    sys.path.insert(0,str(Path(__file__).resolve().parent))
    import copies

EXE = 'valheim_server.x86_64'
PORT = 2456
ACTIVE = ('starting','running','stopping')
ID = re.compile(r'[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}')
LOCK = threading.RLock()
# Dedicated server Steam build IDs are separate from the versions shown in Valheim.
GAME_VERSIONS = {'27032955': '1.0.32', '26266951': '1.0.21'}


def steam_server():
    """Find the dedicated server in any Steam library on this PC."""
    chosen = os.environ.get('HARBOR_VALHEIM_SERVER')
    if chosen:
        return Path(chosen)  # The isolated worker cannot see Steam's library list.
    from terraria import libraries
    folders = [apps/'common/Valheim dedicated server' for apps in libraries()
               if (apps/'appmanifest_896660.acf').is_file()]
    return next((p for p in folders if (p/EXE).is_file()),
                Path.home()/'.local/share/Steam/steamapps/common/Valheim dedicated server')


def _write(path, data):
    with tempfile.NamedTemporaryFile('w', dir=path.parent, delete=False) as f:
        try:
            json.dump(data, f)
            f.flush()
            os.fsync(f.fileno())
            os.replace(f.name, path)
        except BaseException:
            Path(f.name).unlink(missing_ok=True)
            raise


@functools.lru_cache(maxsize=4096)
def _digest(path, inode, ctime, size):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').digest()


def _profile(path, label):
    if not os.access(path/EXE, os.X_OK) or not (path/EXE).is_file() or path.is_symlink():
        return
    preloader = path/'BepInEx/core/BepInEx.Preloader.dll'
    door = next((p for p in (path/'libdoorstop.so',path/'doorstop_libs/libdoorstop_x64.so') if p.is_file()), None)
    if (path/'BepInEx').exists() and not (preloader.is_file() and door):
        return
    manifest=path/'steamapps/appmanifest_896660.acf'
    build = None
    if manifest.is_file() and not manifest.is_symlink():
        match=re.search(r'"buildid"\s+"(\d+)"',manifest.read_text(errors='replace'),re.I)
        if match:
            build = match[1]
            label+=' build '+build
    digest = hashlib.sha256(label.encode())
    mods = []
    for p in sorted(path.rglob('*')):
        if p.is_symlink():
            return
        if p.suffix.lower() not in ('.dll','.so','.x86_64') and '.so.' not in p.name and p.name!='globalgamemanagers':
            continue
        info = p.stat()
        if not stat.S_ISREG(info.st_mode) or info.st_uid not in (0, os.getuid()) or info.st_mode & 0o002:
            return
        rel = p.relative_to(path)
        digest.update(os.fsencode(rel) + b'\0' + _digest(p,info.st_ino,info.st_ctime_ns,info.st_size))
        if rel.parts[:2] == ('BepInEx','plugins') and p.suffix.lower()=='.dll':
            mods.append(p.stem)
    profile = dict(id=digest.hexdigest(), label=label+(' · BepInEx' if preloader.is_file() else ' · Vanilla'),
                   mods=mods)
    if build in GAME_VERSIONS:
        profile['gameVersion'] = GAME_VERSIONS[build]
    return profile, path, door if preloader.is_file() else None


def settings(room):
    preset = room.get('preset','')
    interval = room.get('saveInterval',1800)
    backups = room.get('autoBackups',4)
    if (preset not in ('','normal','casual','easy','hard','hardcore','immersive','hammer')
            or type(interval) is not int or interval not in (300,600,900,1800)
            or type(backups) is not int or backups not in (2,4,8,12)):
        raise ValueError('Choose a Valheim preset, save interval and backup count from the list.')
    return dict(preset=preset,saveInterval=interval,autoBackups=backups)


def _validate(room):
    if not isinstance(room,dict) or not isinstance(room.get('id'),str) or not ID.fullmatch(room['id']):
        raise ValueError('Invalid Valheim room.')
    for key,low,high in [('name',1,48),('password',5,64)]:
        value = room.get(key)
        if key=="password" and value=="" and room.get("network")=="lan":
            continue
        if (not isinstance(value,str) or not low<=len(value)<=high or not value.isprintable()
                or value.startswith('-') or value.strip()!=value):
            raise ValueError('Invalid Valheim '+key+'.')
    if room['password'] and room['password'].casefold() in room['name'].casefold():
        raise ValueError('Keep the password out of the server name.')
    if type(room.get('hours')) is not int or room['hours'] not in (0,1,2,4):
        raise ValueError('Choose until stopped or 1, 2 or 4 hours.')
    if room.get('network') not in ('lan','crossplay'):
        raise ValueError('Choose LAN or Crossplay.')
    return {k:room[k] for k in ('id','name','password','hours','network','profile') if k in room} | settings(room)


def free_port(default, count=1, tries=20):
    """The first of count consecutive free UDP ports, trying the game's defaults first."""
    for first in range(default,default+count*tries,count):
        try:
            for port in range(first,first+count):
                with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as sock:
                    sock.bind(('',port))
        except OSError:
            continue
        return first
    last=default+count*tries-1
    raise ValueError(f'UDP port {default} is in use.' if last==default else
                     f'No free UDP ports between {default} and {last}.')


class Runtime:
    def __init__(self, root):
        self.base = Path(root).resolve()/'valheim'
        self.base.mkdir(mode=0o700, parents=True, exist_ok=True)
        if self.base.is_symlink():
            raise ValueError('Unsafe Valheim directory.')
        self.state = self.base/'status.json'

    def _inventory(self):
        label='Steam'
        steam=steam_server()
        manifest=steam.parents[1]/'appmanifest_896660.acf'
        if manifest.is_file():
            match=re.search(r'"buildid"\s+"(\d+)"',manifest.read_text(errors='replace'),re.I)
            if match:
                label+=' build '+match[1]
        candidates=[(steam,label)]
        profiles=self.base/'profiles'
        if profiles.is_dir() and not profiles.is_symlink():
            candidates.extend((p,p.name) for p in sorted(profiles.iterdir())
                              if re.fullmatch(r'[\w][\w .-]{0,63}',p.name) and p.is_dir())
        for path,label in candidates:
            try:
                item=_profile(path,label)
            except OSError:
                continue
            if item:
                if path==steam:
                    item[0]['steam']=True  # Steam updates this one in place.
                yield item

    def profiles(self):
        return [p for p,_,_ in self._inventory()]

    def _find(self, key):
        for profile,path,door in self._inventory():
            if profile['id']==key:
                return path,door
        raise ValueError('Valheim server version or mods changed. Refresh and select an installed profile.')

    def status(self):
        try:
            return json.loads(self.state.read_text())
        except FileNotFoundError:
            return None

    def start(self, room):
        room=_validate(room)
        with LOCK:
            if (self.tick() or {}).get('status') in ACTIVE:
                raise ValueError('A Valheim session is already active.')
            self._find(room.get('profile'))
            port=free_port(PORT,2)
            from dedicated_games import private_home  # The isolated worker below never needs it.
            server=steam_server()
            steam=(p for p in (server,server.parents[1]/'appmanifest_896660.acf') if p.exists())
            # Refuses an unusable path before any session state is written.
            hidden=private_home([Path(__file__).resolve().parent,*steam],[self.base])
            run=secrets.token_hex(12)
            hours=room['hours']
            now=int(time.time())
            state=dict(id=room['id'],status='starting',message='Starting Valheim.',code='',
                       expires=now+3600*hours if hours else 0,run=run,updated=now,port=port)
            request=self.base/(run+'.json')
            _write(request,room)
            _write(self.state,state)
            try:
                args=['/usr/bin/systemd-run','--user','--quiet','--collect','--service-type=exec',
                      '--unit=game-harbor-local-valheim','-p','UMask=0077','-p','NoNewPrivileges=yes',
                      '-p','ProtectSystem=strict','-p','PrivateTmp=yes',
                      *hidden,'-p','KillMode=mixed','-p','TimeoutStopSec=300s',
                      f'--setenv=HARBOR_VALHEIM_SERVER={server}','-p','MemoryMax=8G','-p','TasksMax=512','-p','Nice=5']
                if hours:
                    args.extend(['-p',f'RuntimeMaxSec={hours*3600+300}s'])
                subprocess.run(args+['/usr/bin/python3','-I',str(Path(__file__).resolve()),str(self.base.parent),run],
                               timeout=15,check=True,stdin=subprocess.DEVNULL,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            except (OSError,subprocess.SubprocessError):
                request.unlink(missing_ok=True)
                state.update(status='failed',message='Valheim hosting service failed to start.')
                _write(self.state,state)
            return self.status()

    def stop(self):
        with LOCK:
            s=self.status()
            if not s or s['status'] not in ACTIVE:
                raise ValueError('No active Valheim session.')
            (self.base/(s['run']+'.stop')).touch(mode=0o600)
            return dict(s,status='stopping',code='',message='Saving Valheim.')

    def tick(self):
        with LOCK:
            s=self.status()
            if s and s['status'] in ACTIVE and time.time()-s['updated']>180:
                try:
                    check=subprocess.run(['/usr/bin/systemctl','--user','is-active','game-harbor-local-valheim.service'],
                                         capture_output=True,text=True,timeout=5)
                except (OSError,subprocess.SubprocessError):
                    return s
                if check.stdout.strip() in ('inactive','failed') and self.status()==s:
                    s.update(status='failed',code='',message='The hosting process stopped unexpectedly.')
                    (self.base/(s['run']+'.json')).unlink(missing_ok=True)
                    _write(self.state,s)
            return s


def _same(world, copy):
    def files(root):
        return {p.relative_to(root) for p in root.rglob('*') if p.is_file()}
    names=files(world)
    return names==files(copy) and all(filecmp.cmp(world/n,copy/n,shallow=False) for n in names)


def _backup(world, dest, proven=True, manual=False):
    """Copy a changed world. proven means a server loaded it and then shut down cleanly.

    Each kind keeps its own six, so failed starts cannot rotate out good backups.
    """
    if not world.is_dir() or not any(world.iterdir()):
        return
    if world.is_symlink() or any(p.is_symlink() for p in world.rglob('*')):
        raise ValueError('Unsafe world archive.')
    if dest.resolve()!=dest:
        raise ValueError('Unsafe backup directory.')
    dest.mkdir(parents=True,exist_ok=True,mode=0o700)
    def kept_copies():
        return sorted(x for x in dest.iterdir() if x.name.isdigit() and x.is_dir())
    def mark(copy):
        return dest/(copy.name+'.unproven')
    previous=kept_copies()
    if previous and _same(world,previous[-1]):
        latest=previous[-1]
    else:
        latest=dest/str(time.time_ns())
        tmp=dest/('.'+latest.name)
        shutil.copytree(world,tmp)
        if not proven:
            mark(latest).touch()
        tmp.rename(latest)
    if proven:
        mark(latest).unlink(missing_ok=True)
    if manual:
        copies.manual(dest,latest.name).touch(mode=0o600)
    # Pinned saves and those made by hand stay and do not use up either set of six.
    kept=[p for p in kept_copies() if not copies.pinned(dest,p.name) and not copies.manual(dest,p.name).exists()]
    unproven=[p for p in kept if mark(p).exists()]
    for p in [p for p in kept if p not in unproven][:-6]+unproven[:-6]:
        copies.retire(dest,p.name)


def _command(path,door,world,room,port=PORT):
    args=[str(path/EXE),'-nographics','-batchmode','-name',room['name'],'-port',str(port),
          '-world','Harbor','-savedir',str(world),'-public','0','-logFile','-']
    values=settings(room)
    args.extend(['-saveinterval',str(values['saveInterval']),'-backups',str(values['autoBackups'])])
    if values['preset']:
        args.extend(['-preset',values['preset']])
    if room['password']:
        args.extend(['-password',room['password']])
    elif room['network']!='lan':
        raise ValueError('Online worlds require a password.')
    if room['network']=='crossplay':
        args.append('-crossplay')
    env=dict(PATH='/usr/bin:/bin',HOME=str(world.parent/'home'),SteamAppId='892970',
             LD_LIBRARY_PATH=str(path/'linux64')+':'+str(path),LANG='C.UTF-8')
    if door:
        env.update(LD_PRELOAD=str(door),DOORSTOP_ENABLED='1',DOORSTOP_ENABLE='TRUE',
                   DOORSTOP_TARGET_ASSEMBLY=str(path/'BepInEx/core/BepInEx.Preloader.dll'),
                   DOORSTOP_INVOKE_DLL_PATH=str(path/'BepInEx/core/BepInEx.Preloader.dll'))
    return args,env


def _worker(runtime,run):
    state=runtime.status()
    if not state or state['run']!=run:
        return
    request=runtime.base/(run+'.json')
    stop=runtime.base/(run+'.stop')
    done=threading.Event()
    ready=threading.Event()
    code=['']
    port=state.get('port',PORT)
    proc=None
    def update(status,message):
        state.update(status=status,message=message,updated=int(time.time()),code=code[0] if status=='running' else '')
        # A full disk must not end a running game. The next update tries again.
        with contextlib.suppress(OSError):
            _write(runtime.state,state)

    def read(stream):
        with stream:
            for line in stream:
                found=re.search(r'\bjoin code\s*[:=]?\s*(\d{6})\b',line,re.I)
                if found:
                    code[0]=found[1]
                if found or line.rstrip().lower().endswith('game server connected'):
                    ready.set()

    def shutdown():
        if proc and proc.poll() is None:
            proc.send_signal(signal.SIGINT)
            try:
                proc.wait(timeout=180)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
                raise ValueError('Shutdown timed out.')

    signal.signal(signal.SIGTERM, lambda *_: done.set())
    signal.signal(signal.SIGINT, lambda *_: done.set())
    try:
        room=_validate(json.loads(request.read_text()))
        request.unlink()
        path,door=runtime._find(room['profile'])
        folder=runtime.base/'rooms'/room['id']
        world=folder/'saves'
        if folder.resolve()!=folder or world.is_symlink():
            raise ValueError('Invalid world directory.')
        world.mkdir(mode=0o700,parents=True,exist_ok=True)
        (folder/'home').mkdir(mode=0o700,exist_ok=True)
        archive=folder/'backups'
        _backup(world,archive,proven=False)
        args,env=_command(path,door,world,room,port)
        proc=subprocess.Popen(args,cwd=path,env=env,stdin=subprocess.DEVNULL,stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT,text=True,encoding='utf8',errors='replace')
        threading.Thread(target=read,args=(proc.stdout,),daemon=True).start()
        deadline=time.monotonic()+300
        while not (done.is_set() or stop.exists() or (state['expires'] and time.time()>=state['expires'])):
            if proc.poll() is not None or (not ready.is_set() and time.monotonic()>deadline):
                raise ValueError('Server quit or failed to initialize.')
            if ready.is_set() and (state['status']!='running' or state['code']!=code[0]):
                update('running','Valheim is running.')
            elif time.time()-state['updated']>30:
                update(state['status'],state['message'])
            done.wait(1)
        update('stopping','Saving Valheim.')
        shutdown()
        if proc.returncode not in (0,-signal.SIGINT):
            raise ValueError('Abnormal shutdown.')
        _backup(world,archive,proven=ready.is_set())
        saved=any(f.is_file() and f.stat().st_size>0 for f in world.rglob('*.db*'))
        update('stopped','Valheim stopped. World backed up.' if saved else 'Valheim stopped before a save appeared.')
    except Exception:
        try:
            shutdown()
        finally:
            update('failed',f'Check the server installation, mods, disk space and UDP ports {port}–{port+1}. Prior backups retained.')
    finally:
        request.unlink(missing_ok=True)
        stop.unlink(missing_ok=True)


if __name__=='__main__' and len(sys.argv)==3 and re.fullmatch('[a-f0-9]{24}',sys.argv[2]):
    _worker(Runtime(Path(sys.argv[1])),sys.argv[2])
