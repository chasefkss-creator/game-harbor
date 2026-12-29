"""Prepare pinned, side-by-side Valheim profiles. Never launch or edit stable."""
import argparse
import hashlib
import grp
import pwd
from http.client import HTTPSConnection
import io
import json
import os
from pathlib import Path
import re
import shutil
import stat
import tempfile
import zipfile

if __package__:
    from . import valheim
else:
    import valheim

ROOT = Path.home()/'.local/share/game-harbor/data/harbor'
# BepInEx hash checked against denikson's Thunderstore download and second CDN.
# Bedtime matches the author's GitHub releases/tags/v1.1.0 asset SHA-256 too.
LOADER = ('denikson', 'BepInExPack_Valheim', '5.4.2360',
          '6bca77b1016acfe0ffaebb6534c84b12ae8d12e5a96abbf59ec6e4526204fc6f')
BEDTIME = ('AugusDogus', 'Bedtime', '1.1.0',
           '520ab17b6aee690ce80d0c8def4e88c89fef5e0dbdc1767a2cf5416c67d391db')
REPAIR = ('Azumatt','AzuAreaRepair','1.1.7','b083528d5ed45d6bd564ec2ef63a3ba99b951b745ad14c53d90da8a140ebea0f')
BOXES = ('Azumatt','AzuCraftyBoxes','1.8.19','5a191f9cf8a10dea8fe8dcc150cfa89a632a0d3c57cd8b3c134c34fda663084d')
PACKS = {'repair': ('Village upkeep', (REPAIR,)),
         'builder': ('Builders', (REPAIR, BOXES))}
MAX = 4 * 1024**2


def _sources(pins):
    return [dict(author=author, name=name, version=version, sha256=digest)
            for author, name, version, digest in pins]


# SHA-256 of the installed binaries extracted from the pinned server packages.
# Config files change at runtime, so they deliberately do not participate.
SERVER_PLUGINS = {
    'Bedtime': '8f009912be9148a945b84a740dd8fffb969ea9e5df16b77826c1f23865d874e3',
    'AzuAreaRepair': '4db91b5bbc1fc22bbbf5da17f390f84e42fd0e5f2d72e0b91e8b384d50bdbc6f',
    'AzuCraftyBoxes': 'ddd6a5bac7f6d41a46eddf06b62ae41b68704a210e8f45b31e496cd5245bb8a2',
}
SERVER_LOADER = 'd6c3c6f065c5e2b734dd2bf3220e506625c2ec31b253e61aab44f36d57385da3'


def _server_matches(manifest, plugins):
    folder = manifest.parent
    try:
        if (manifest.resolve() != manifest.absolute() or not manifest.is_file()
                or manifest.stat().st_size > 16384
                or json.loads(manifest.read_text()) != _sources((LOADER, *plugins))):
            return False
        loader = hashlib.sha256()
        actual = {}
        for base in ('BepInEx', 'doorstop_libs'):
            tree = folder/base
            if tree.is_symlink() or not tree.is_dir():
                return False
            for path in sorted(tree.rglob('*'), key=lambda p: p.as_posix()):
                if path.is_symlink():
                    return False
                if path.suffix.lower() not in ('.dll', '.so'):
                    continue
                info = path.stat()
                if not stat.S_ISREG(info.st_mode) or info.st_size > MAX:
                    return False
                digest = valheim._digest(path, info.st_ino, info.st_ctime_ns, info.st_size)
                rel = path.relative_to(folder).as_posix()
                if rel.startswith('BepInEx/plugins/'):
                    if path.stem in actual:
                        return False
                    actual[path.stem] = digest.hex()
                else:
                    # Ordered relative filenames and binary SHA-256 bytes.
                    loader.update(rel.encode() + b'\0' + digest)
        return (loader.hexdigest() == SERVER_LOADER and
                actual == {pin[1]: SERVER_PLUGINS[pin[1]] for pin in plugins})
    except (OSError, ValueError, RuntimeError):
        return False


def _build(label):
    match=re.search(r' build ([0-9]{1,20})',label)
    return match[1] if match else ''


def _private_group():
    """Allow a private primary group only, never a shared 'users' group."""
    try:
        user=pwd.getpwuid(os.getuid())
        group=grp.getgrgid(user.pw_gid)
        if (group.gr_name==user.pw_name and set(group.gr_mem)<={user.pw_name}
                and not any(p.pw_gid==user.pw_gid and p.pw_uid!=user.pw_uid for p in pwd.getpwall())):
            return user.pw_gid
    except (KeyError,OSError):
        pass
    return None


def catalog(root, profiles):
    """Keep old builds identifiable while selecting the current Steam build."""
    base=next((p for p in profiles if p.get('steam') and not p['mods']),None)
    if not base:
        base=next((p for p in profiles if p['label'].split(' ')[0]=='stable' and not p['mods']),None)
    wanted=_build(base['label']) if base else ''
    rows=[dict(id='bedtime', name=BEDTIME[1], version=BEDTIME[2], author=BEDTIME[0],
               scope='server', description='Shows who is in bed while keeping default sleep rules.')]
    for key,(title,plugins) in PACKS.items():
        client=', '.join(p[1]+' '+p[2] for p in plugins)
        rows.append(dict(id=key,name=title,scope='both',clientPack=key,
                         description='Bedtime on server. Install on each PC: '+client+'.',
                         components=[p[1] for p in plugins]))
    for row in rows:
        prefix='stable-'+row['id']
        plugins=(BEDTIME,*PACKS.get(row['id'],('',()))[1])
        row.update(profilePrefix=prefix,profileId='',profileIds=[])
        for profile in profiles:
            folder=profile['label'].split(' ')[0]
            if not re.fullmatch(re.escape(prefix)+r'(?:-v[0-9]{1,20})?',folder):
                continue
            if sorted(profile['mods'])!=sorted(pin[1] for pin in plugins):
                continue
            if not _server_matches(Path(root)/'valheim/profiles'/folder/'mod-sources.json',plugins):
                continue
            row['profileIds'].append(profile['id'])
            if not wanted or _build(profile['label'])==wanted:
                row['profileId']=profile['id']
        row['needsUpdate']=bool(row['profileIds'] and wanted and not row['profileId'])
    return rows


def install(root, mod):
    if mod in PACKS:
        return prepare(root,True,mod)
    if mod != 'bedtime':
        raise ValueError('Choose a mod from the Valheim catalog.')
    return prepare(root, bedtime=True)


def download(pin):
    if pin not in (LOADER, BEDTIME, REPAIR, BOXES):
        raise ValueError('Unknown release.')
    conn = HTTPSConnection('ccdn.thunderstore.io', timeout=25)
    try:
        conn.request('GET', '/live/repository/packages/'+'-'.join(pin[:3])+'.zip')
        with conn.getresponse() as response:
            if response.status != 200:
                raise ValueError(f'Thunderstore returned {response.status}.')
            return response.read(MAX + 1)
    finally:
        conn.close()


def payload(pin, raw):
    if len(raw)>MAX or hashlib.sha256(raw).hexdigest()!=pin[3]:
        raise ValueError('Package digest mismatch.')
    files = {}
    with zipfile.ZipFile(io.BytesIO(raw)) as z:
        entries = z.infolist()
        if len(entries)>128 or sum(i.file_size for i in entries)>MAX:
            raise ValueError('Package exceeds extraction limits.')
        seen = set()
        for item in entries:
            name = item.filename
            if (item.orig_filename!=name or not re.fullmatch(r'[a-zA-Z0-9_.\-/]+',name)
                    or any(x in ('','.','..') for x in name.removesuffix('/').split('/'))
                    or stat.S_IFMT(item.external_attr>>16) not in (0,stat.S_IFREG,stat.S_IFDIR)
                    or name.casefold() in seen or item.flag_bits&1):
                raise ValueError('Unsafe package member.')
            seen.add(name.casefold())
            if item.is_dir():
                continue
            prefix = 'BepInExPack_Valheim/'
            target = None
            if pin[1] == LOADER[1] and name.startswith(prefix):
                rel = name[len(prefix):]
                if (rel in ('BepInEx/config/BepInEx.cfg','doorstop_libs/libdoorstop_x64.so')
                    or re.fullmatch(r'BepInEx/core/[\w.]+\.dll',rel)):
                    target = rel
            if pin[1] == BEDTIME[1] and name in ('plugins/Bedtime.dll','LICENSE.md'):
                target = 'BepInEx/plugins/Bedtime/'+Path(name).name
            if pin in (REPAIR,BOXES) and name==pin[1]+'.dll':
                target = 'BepInEx/plugins/'+name
            if target:
                files[target] = z.read(item)
        manifest = json.loads(z.read('manifest.json'))
        if manifest.get('name')!=pin[1] or manifest.get('version_number')!=pin[2]:
            raise ValueError('Unexpected package manifest.')
    required = ({'BepInEx/core/BepInEx.Preloader.dll','BepInEx/core/BepInEx.dll',
                 'doorstop_libs/libdoorstop_x64.so','BepInEx/config/BepInEx.cfg'}
                if pin[1]==LOADER[1] else {'BepInEx/plugins/Bedtime/Bedtime.dll'} if pin==BEDTIME else {'BepInEx/plugins/'+pin[1]+'.dll'})
    if not required.issubset(files):
        raise ValueError('Missing required Linux files.')
    return files


def prepare(root, bedtime=False, pack=None):
    profiles = Path(root).absolute()/'valheim/profiles'
    if profiles.resolve()!=profiles:
        raise ValueError('Use a local Game Harbor profile folder without links.')
    profiles.mkdir(mode=0o700, parents=True, exist_ok=True)
    source = profiles/'stable'
    # A clean Steam install has no Game Harbor "stable" snapshot. Use its
    # installed server as read-only input and stage a separate runnable copy.
    steam = valheim.steam_server()
    from_steam = (steam/valheim.EXE).is_file()
    if from_steam:
        source = steam
    label = 'stable-bedtime' if bedtime else 'stable-moddable'
    if pack:
        label='stable-'+pack
    manifest=(source.parents[1] if from_steam else source/'steamapps')/'appmanifest_896660.acf'
    def build_id():
        if manifest.is_file() and manifest.resolve()==manifest and manifest.stat().st_size < 1048576:
            match=re.search(r'"buildid"\s+"([0-9]{1,20})"',manifest.read_text(errors='replace'),re.I)
            return match[1] if match else ''
        return ''
    build=build_id()
    if build:
        label+='-v'+build
    target = profiles/label
    if (source.resolve()!=source or not source.is_dir() or profiles.is_relative_to(source)
            or any((source/n).exists() for n in ('BepInEx','doorstop_libs','libdoorstop.so','doorstop_config.ini','winhttp.dll'))):
        raise ValueError('Install the unmodified Valheim Dedicated Server in Steam before adding mods.')
    if target.exists() or target.is_symlink():
        raise ValueError(f'{label} already exists. Existing profiles are never replaced.')
    private_gid=_private_group() if from_steam else None
    for p in [source,*source.rglob('*')]:
        info = p.lstat()
        if (not (stat.S_ISDIR(info.st_mode) or stat.S_ISREG(info.st_mode))
              or info.st_uid not in (0,os.getuid()) or info.st_mode & 0o002
              or (info.st_mode & 0o020 and (info.st_gid!=private_gid or info.st_uid!=os.getuid()))):
            raise ValueError('Stable contains unsafe ownership, permissions or links.')
    original = valheim._profile(source,'stable')
    if not original:
        raise ValueError('Stable is incomplete.')
    pins = (LOADER,BEDTIME) if bedtime else (LOADER,)
    if pack: pins += PACKS[pack][1]
    packages = [payload(pin,download(pin)) for pin in pins]
    with tempfile.TemporaryDirectory(dir=profiles,prefix='.install-') as tmp:
        stage = Path(tmp)/label
        shutil.copytree(source,stage,symlinks=True)
        for item in [stage,*stage.rglob('*')]:
            info=item.lstat()
            if stat.S_ISDIR(info.st_mode):
                item.chmod(0o700)
            elif stat.S_ISREG(info.st_mode):
                item.chmod(0o700 if info.st_mode & 0o100 else 0o600)
            else:
                raise ValueError('Unexpected link in the copied server.')
        if build_id()!=build or valheim._profile(stage,'stable')!= (original[0],stage,None):
            raise ValueError('Stable changed during preparation.')
        if from_steam and build:
            (stage/'steamapps').mkdir(mode=0o700, exist_ok=True)
            with (stage/'steamapps'/manifest.name).open('x') as out:
                out.write(f'"buildid" "{build}"')
        for files in packages:
            for rel,data in files.items():
                dest=stage/rel
                dest.parent.mkdir(mode=0o700,parents=True,exist_ok=True)
                with dest.open('xb') as f:
                    f.write(data)
                dest.chmod(0o600)
        with (stage/'mod-sources.json').open('x') as f:
            json.dump(_sources(pins),f)
        check=valheim._profile(stage,label)
        if (not check or not check[2] or sorted(check[0]['mods'])!=sorted(p[1] for p in pins[1:])
                or not _server_matches(stage/'mod-sources.json',pins[1:])):
            raise ValueError('Game Harbor did not recognize this profile.')
        if target.exists() or target.is_symlink():
            raise ValueError('Profile already exists.')
        stage.rename(target)
    return check[0]


if __name__=='__main__':
    cli=argparse.ArgumentParser(description=__doc__)
    cli.add_argument('--bedtime',action='store_true',help='Include the server-only bed counter')
    try:
        print(json.dumps(prepare(ROOT,cli.parse_args().bedtime),indent=2))
    except (ValueError,OSError,zipfile.BadZipFile) as exc:
        cli.error(str(exc))
