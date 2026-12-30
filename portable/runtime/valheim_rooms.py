"""Paired Valheim rooms. Never send a world password in the public catalog."""
import json
import logging
import re
import secrets
import shutil
import threading
import time
import copies
import valheim
import valheim_mods

class Rooms:
    def __init__(self, root):
        self.runtime = valheim.Runtime(root)
        self.file = self.runtime.base/'directory.json'
        self.lock = threading.Lock()
        self.inventory = []
        self.offers = {}
        self.refresh = 0
        self.mod_install = None

    def host(self,actor,identity,b):
        """One voluntary Windows session. The host gets no general Forge permissions."""
        if not actor or not identity or not isinstance(b,dict):
            raise PermissionError()
        with self.lock:
            now=int(time.time())
            op=b.get('action')
            if op=='offer':
                if any(h['identity']==identity and h['last']>now-90 and
                       (h.get('room') or h['until']>now) for h in self.offers.values()):
                    raise ValueError('This PC has already offered to host.')
                key=secrets.token_hex(16)
                self.offers[key]=dict(identity=identity,actor=actor,last=now,until=now+900,
                                      resumes=b.get('resume') is True)
                return dict(id=key)
            key=b.get('id')
            h=self.offers.get(key) if isinstance(key,str) else None
            if not h or h['identity']!=identity or h['last']<=now-90:
                return dict(status='expired')
            h['last']=now
            if not h.get('room'):
                if now>=h['until'] or op!='poll':
                    del self.offers[key]
                    return dict(status='expired')
                return dict(status='pending')
            rooms=json.loads(self.file.read_text())
            r=rooms.get(h['room'])
            if not r or r['status'] not in valheim.ACTIVE:
                return dict(status='expired')
            if op=='report':
                status=b.get('status')
                code=b.get('code','')
                if status not in ('starting','running','failed','stopped') or not isinstance(code,str):
                    raise ValueError('Invalid host update.')
                if code and not re.fullmatch('[0-9]{6}',code):
                    raise ValueError('Invalid join code.')
                if status in ('failed','stopped'):
                    r.update(status=status,code='',password='',members=[],invite='',expires=0,
                             message='Saved on '+h['actor']+'’s PC.' if status=='stopped' else
                             'The Windows session ended early. Check that PC before resuming.')
                    valheim._write(self.file,rooms)
                    del self.offers[key]
                    return dict(status='expired')
                if r['status']!='stopping' and (r['status']!=status or r['code']!=code):
                    r.update(status=status,code=code,message='Windows host · '+h['actor'])
                    if status=='running':
                        r['played']=True
                    valheim._write(self.file,rooms)
            elif op!='poll':
                raise ValueError('Invalid host operation.')
            if r['status']=='stopping' or (r['expires'] and now>=r['expires']):
                return dict(status='stop')
            return dict(status='approved',room=dict({k:r[k] for k in ('id','name','hours','password')},
                                                     resume=bool(h.get('resuming'))))

    def capabilities(self):
        # This is the only runtime context sent to the planner. No player details.
        with self.lock:
            return dict(installed=[dict(label=p['label'][:80],mods=p['mods'][:12]) for p in self.runtime.profiles()[:10]],
                        linux=['LAN','online crossplay','until stopped','1/2/4 hour timer','resume saved world',
                                 'owner approval for guest requests','private invite to retrieve join details'],
                        windows='Windows client must offer and confirm a session. Owner selects a paired host. Vanilla crossplay only.',
                        online_windows_offers=sum(h['last']>time.time()-20 and not h.get('room') and
                                                  h['until']>time.time() for h in self.offers.values()),
                        external='Share a running server by crossplay code. No VPS provisioning.',
                        verification='Setup and inventory only. Player connections not verified.')

    def pending(self):
        """Requests still waiting for the owner, for the Approvals page."""
        with self.lock:
            rooms=json.loads(self.file.read_text()) if self.file.exists() else {}
            waiting={k:r for k,r in rooms.items() if r['status']=='pending' and r['expires']>time.time()}
            if not waiting:
                return []
            profiles={p['id']:p for p in self.runtime.profiles()}
        rows=[]
        for key,r in waiting.items():
            profile=profiles.get(r['profile'],{})
            rows.append(dict(id=key,game='valheim',actor=r['actor'],world_name=r['name'],hours=r['hours'],
                             network=r['network'],setup=profile.get('label','Original profile unavailable'),
                             mods=profile.get('mods',[]),status='pending',created=r['expires']-3600))
        return rows

    def handle(self,actor,identity,owner,address,body=None,*,direct=False):
        if not identity or not actor:
            raise PermissionError()
        with self.lock:
            rooms=json.loads(self.file.read_text()) if self.file.exists() else {}
            old=json.dumps(rooms)
            now=int(time.time())
            if time.monotonic() >= self.refresh:
                self.inventory=sorted(self.runtime.profiles(),key=lambda p:not p['label'].startswith('stable build '))
                self.refresh=time.monotonic()+30
            state=self.runtime.tick() or {}
            self.offers={k:v for k,v in self.offers.items() if v['last']>now-90 and (v.get('room') or v['until']>now)}
            for key,r in list(rooms.items()):
                if r['location']=='windows':
                    if not any(h.get('room')==key for h in self.offers.values()):
                        if not r.get('played'):
                            del rooms[key]  # Nobody could join, so there is no world to keep.
                        elif r['status'] in valheim.ACTIVE:
                            r.update(status='failed',code='',password='',members=[],invite='',expires=0,
                                     message='Windows host disconnected. Check that PC before resuming.')
                    continue
                if r['location']!='local':
                    if r['expires']<=now:
                        del rooms[key]
                elif r['status']=='pending' and r['expires']<=now:
                    del rooms[key]
                elif r['status'] in valheim.ACTIVE:
                    if state.get('id')==key:
                        self._sync(r,state)
                    else:
                        r.update(status='failed',message='Session no longer active.')
            joined=None
            if body is not None:
                joined=self._action(actor,identity,owner,address,body,rooms,now,state,direct=direct)
            if json.dumps(rooms)!=old:
                valheim._write(self.file,rooms)
            catalog=valheim_mods.catalog(self.runtime.base.parent,self.inventory)
            visible=[]
            for r in reversed(list(rooms.values())):
                hosted=r['location']=='windows' and any(h.get('room')==r['id'] and h['identity']==identity for h in self.offers.values())
                manager=owner or identity==r['creator'] or hosted
                live=r['status']=='running'
                if not manager and not (live and identity in r['members']):
                    continue
                row={k:v for k,v in r.items() if k not in ('creator','members','password','invite','code','hostIdentity')}
                row.update(hosted=hosted,invite=r['invite'] if live and manager else '',
                           code=r['code'] if live else '',password=r['password'] if live else '',
                           address=f"{address}:{r.get('port',valheim.PORT)}" if live and r['network']=='lan' and address else '')
                if live and r['location']=='local':
                    selected=next((p for p in self.inventory if p['id']==r['profile']),{})
                    row['gameVersion']=selected.get('gameVersion','')
                    row['guestHint']='Confirm the matching mods with the host.' if r.get('mods') else 'No player mods required.'
                    for entry in catalog:
                        if r['profile'] in entry['profileIds']:
                            row['clientPack']=entry.get('clientPack','vanilla')
                            plugins=valheim_mods.PACKS.get(row['clientPack'],('',()))[1]
                            row['guestHint']=('Use BepInExPack_Valheim '+valheim_mods.LOADER[2]+' with '+
                                ', '.join(pin[1]+' '+pin[2] for pin in plugins)+' on each PC.' if plugins else 'No player mods required.')
                    if any(p['id']==r['profile'] and not p['mods'] for p in self.inventory):
                        row['clientPack']='vanilla'
                if owner and r['location']=='windows' and r['status'] in ('stopped','failed'):
                    row['resumeHost']=next((k for k in self.offers if self._can_resume(r,k,now)),'')
                if owner and r['location']=='local':
                    base=self.runtime.base/'rooms'/r['id']/'backups'
                    if r['status'] in ('stopped','failed'):
                        match=next((m for m in catalog if r['profile'] in m['profileIds']),None)
                        if match and match['profileId']!=r['profile']:
                            row['updatePack']=match['id']
                            row['updateReady']=bool(match['profileId'])
                    row['copies']=[dict(c,unproven=(base/(c['id']+'.unproven')).exists())
                                   for c in copies.describe(base,self._stamps(base))]
                visible.append(row)
            hosts=[dict(id=k,actor=h['actor']) for k,h in self.offers.items()
                   if owner and h['last']>now-20 and not h.get('room')]
            return dict(joined=joined,actor=actor,owner=owner,hosts=hosts,profiles=self.inventory,rooms=visible,directStart=direct,
                        modCatalog=catalog,
                        modInstall=dict(self.mod_install) if owner and self.mod_install else None,
                        busy=any(r['location']=='local' and r['status'] in valheim.ACTIVE for r in rooms.values())
                        or (state.get('status') in valheim.ACTIVE and state.get('id') not in rooms))

    def _can_resume(self,r,key,now):
        """The same guest is offering, on an app that can reopen a save. That PC checks it has one."""
        h=self.offers.get(key) if isinstance(key,str) else None
        return bool(h and h.get('resumes') and not h.get('room') and now-h['last']<20
                    and h['identity']==r.get('hostIdentity'))

    @staticmethod
    def _sync(r,state):
        for k in ('status','expires','message','code'):
            r[k]=state[k]
        r['port']=state.get('port',valheim.PORT)  # Sessions from before the port search used the default.

    def _action(self,actor,identity,owner,address,b,rooms,now,state,*,direct=False):
        op=b.get('action')
        if op=='install_mod':
            if not owner:
                raise PermissionError()
            self._install_mod(b)
            return
        if op=='join':
            invite=b.get('invite')
            if isinstance(invite,str) and re.fullmatch('[0-9A-F]{12}',invite):
                for r in rooms.values():
                    if r['status']=='running' and secrets.compare_digest(r['invite'],invite):
                        if identity not in r['members']:
                            r['members'].append(identity)
                        return r['id']
            raise ValueError('No active world matches this invite.')
        if op in ('edit','save'):
            if not owner:
                raise PermissionError()
            editing=op=='edit'
            key=b.get('id')
            if editing and (not isinstance(key,str) or key not in rooms or rooms[key]['location']!='local'
                            or rooms[key]['status'] not in ('stopped','failed')):
                raise ValueError('Stop this world before editing its settings.')
            if not editing and len(rooms)>=200:
                raise ValueError('Room directory full.')
            name=b.get('name')
            if not isinstance(name,str) or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9 _-]{0,39}',name.strip()):
                raise ValueError('Choose a short server name with letters, numbers, spaces, underscores or hyphens.')
            profile=next((p for p in self.inventory if p['id']==b.get('profile')),None)
            if not profile or (editing and profile['id']!=rooms[key]['profile']):
                raise ValueError('Keep this world on its original profile or create a new world.')
            if not editing:
                key=secrets.token_hex(16)
            room=dict(rooms[key]) if editing else dict(id=key,creator=identity,actor=actor,location='local')
            room.update(name=name.strip(),profile=profile['id'],mods=profile['mods'],network=b.get('network'),
                        hours=b.get('hours'),status='stopped',expires=0,password='',members=[],invite='',code='',
                        message='Profile saved. Resume to start this world.',**valheim.settings(b))
            valheim._validate(dict(room,password='' if room['network']=='lan' else secrets.token_hex(8)))
            rooms[key]=room
            return
        if op in ('start','share'):
            if len(rooms)>=200:
                raise ValueError('Room directory full.')
            name=b.get('name')
            if not isinstance(name,str) or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9 _-]{0,39}',name.strip()):
                raise ValueError('Choose a short server name starting with a letter, number or underscore.')
            r=dict(name=name.strip(),creator=identity,actor=actor,id=secrets.token_hex(16),
                   members=[],invite=secrets.token_hex(6).upper(),message='',code='',location='local')
            if op=='share':
                if sum(x['creator']==identity and x['location'] in ('windows_external','external') for x in rooms.values())>=5:
                    raise ValueError('Remove a listing before sharing another server.')
                code=b.get('code')
                if not isinstance(code,str) or not re.fullmatch('[0-9]{6}',code) or b.get('location') not in ('windows_external','external'):
                    raise ValueError('Enter a six-digit crossplay code and choose a host.')
                for k,limit in [('label',90),('password',64)]:
                    v=b.get(k,'')
                    if not isinstance(v,str) or len(v)>limit or not v.isprintable():
                        raise ValueError('Check your server details.')
                    r[k]=v
                r.update(status='running',location=b['location'],network='crossplay',profile='',hours=0,
                         code=code,expires=now+86400,message='Shared by a player. Listing expires in 24 hours.')
                rooms[r['id']]=r
                return
            if b.get('host'):
                if not owner:
                    raise PermissionError()
                host=b['host']
                h=self.offers.get(host) if isinstance(host,str) else None
                if not h or h.get('room') or now-h['last']>=20:
                    raise ValueError('Windows host no longer available.')
                hours=b.get('hours')
                if type(hours)!=int or hours not in (0,1,2,4):
                    raise ValueError('Invalid session duration.')
                r.update(location='windows',profile='',network='crossplay',password=secrets.token_hex(8),
                         status='starting',hours=hours,expires=now+3600*hours if hours else 0,
                         hostIdentity=h['identity'],
                         message='Waiting for local confirmation on '+h['actor'])
                h['room']=r['id']
                rooms[r['id']]=r
                return
            if owner:
                r.update(valheim.settings(b))
                b={k:v for k,v in b.items() if k not in ('preset','saveInterval','autoBackups')}
            if set(b)!={'action','profile','hours','name','network'}:
                raise ValueError('Check your hosting options.')
            if b['profile'] not in [p['id'] for p in self.inventory]:
                raise ValueError('Choose an installed Valheim profile.')
            r.update(status='pending',expires=now+3600,profile=b['profile'],hours=b['hours'],
                     network=b['network'],password='' if b['network']=='lan' else secrets.token_hex(8))
            valheim._validate(r)
            if not owner and not direct:
                if any(x['status']=='pending' and x['creator']==identity for x in rooms.values()):
                    raise ValueError('You already have a pending request.')
                rooms[r['id']]=r
                return
        else:
            key=b.get('id')
            if not isinstance(key,str) or key not in rooms:
                raise ValueError('Room unavailable.')
            r=rooms[key]
            if op=='stop':
                hosting = r['location']=='windows' and any(h.get('room')==key and
                          h['identity']==identity for h in self.offers.values())
                if not owner and identity!=r['creator'] and not hosting:
                    raise PermissionError()
                if r['status']=='pending':
                    del rooms[key]  # Withdrawn by the player who asked.
                    return
                if r['location']=='windows':
                    if r['status'] not in valheim.ACTIVE:
                        raise ValueError('Refresh the active world.')
                    r.update(status='stopping',message='Waiting for Windows to save and stop.')
                    return
                if r['location']!='local':
                    del rooms[key]
                    return
                if state.get('id')!=key or state['status'] not in ('running','starting'):
                    raise ValueError('Refresh the active world.')
                self._sync(r,self.runtime.stop())
                return
            if not owner:
                raise PermissionError()
            if op=='backup':
                if r['location']!='local' or r['status'] not in ('stopped','failed'):
                    raise ValueError('Stop the server before backing up.')
                folder=self.runtime.base/'rooms'/key
                if folder.resolve()!=folder or not (folder/'saves').is_dir() or not any((folder/'saves').iterdir()):
                    raise ValueError('Start and save this world first.')
                valheim._backup(folder/'saves',folder/'backups',proven=False,manual=True)
                return
            if op in ('pin','unpin','restore'):
                if r['location']!='local':
                    raise ValueError('This world is not stored on Linux.')
                base=self.runtime.base/'rooms'/r['id']/'backups'
                if op=='restore':
                    return self._restore(r,base,b,rooms)
                copies.pin(base,b.get('backup'),op=='pin')
                return
            if op=='resume' and r['location']=='windows':
                if r['status'] not in ('stopped','failed') or not self._can_resume(r,b.get('host'),now):
                    raise ValueError('Offer Valheim hosting from the original Windows PC to resume this world.')
                h=self.offers[b['host']]
                r.update(invite=secrets.token_hex(6).upper(),members=[],code='',password=secrets.token_hex(8),
                         status='starting',expires=now+3600*r['hours'] if r['hours'] else 0,
                         message='Waiting for local confirmation on '+h['actor'])
                h.update(room=key,resuming=True)
                return
            if op=='update_pack':
                if (b.get('trustMods') is not True or r['location']!='local' or r['status'] not in ('stopped','failed')
                        or state.get('status') in valheim.ACTIVE):
                    raise ValueError('Stop the server and confirm the selected modpack before updating.')
                catalog=valheim_mods.catalog(self.runtime.base.parent,self.runtime.profiles())
                pack=next((m for m in catalog if m['id']==b.get('mod') and r['profile'] in m['profileIds']),None)
                if not pack or not pack['profileId'] or pack['profileId']==r['profile']:
                    raise ValueError('Prepare the updated version of the same modpack first.')
                folder=self.runtime.base/'rooms'/r['id']
                base=folder/'backups'
                if folder.resolve()!=folder or not (folder/'saves').is_dir():
                    raise ValueError('Start and save this world before making an updated copy.')
                valheim._backup(folder/'saves',base,proven=False)
                stamps=self._stamps(base)
                if not stamps or not valheim._same(folder/'saves',base/stamps[0]):
                    raise ValueError('Could not verify the backup. The original world is unchanged.')
                copies.pin(base,stamps[0],True)
                new=self._restore(r,base,dict(name=r['name'][:30]+' updated',backup=stamps[0]),rooms)
                rooms[new].update(profile=pack['profileId'],message='Updated copy ready. The original world and pinned backup are unchanged.')
                return
            if op=='upgrade':
                return self._upgrade(r,rooms,address,state)
            if op=='decline' and r['status']=='pending':
                del rooms[key]
                return
            if not ((op=='approve' and r['status']=='pending') or
                    (op=='resume' and r['status'] in ('stopped','failed'))):
                raise ValueError('Refresh the world before continuing.')
        if r['network']=='lan' and not address:
            raise ValueError('Home network unavailable.')
        if state.get('status') in valheim.ACTIVE:
            raise ValueError('Stop the current Valheim world first.')
        self._launch(r,rooms)

    def _launch(self,r,rooms):
        r.update(invite=secrets.token_hex(6).upper(),members=[],password='' if r['network']=='lan' else secrets.token_hex(8))
        self._sync(r,self.runtime.start(r))
        # Remembered so that a modded world is never offered the plain Steam server later.
        r['mods']=next((p['mods'] for p in self.inventory if p['id']==r['profile']),r.get('mods',[]))
        rooms[r['id']]=r

    def _upgrade(self,r,rooms,address,state):
        """Move a world whose server version is gone onto the current Steam server, keeping a pinned save."""
        installed={p['id']:p for p in self.inventory}
        target=next((p for p in self.inventory if p.get('steam') and not p['mods']),None)
        if (r['location']!='local' or r['status'] not in ('stopped','failed') or r['profile'] in installed
                or r.get('mods') or not target):
            raise ValueError('This world cannot move to the updated server.')
        if r['network']=='lan' and not address:
            raise ValueError('Home network unavailable.')
        if state.get('status') in valheim.ACTIVE:
            raise ValueError('Stop the current Valheim world first.')
        folder=self.runtime.base/'rooms'/r['id']
        backups=folder/'backups'
        try:
            valheim._backup(folder/'saves',backups,proven=False)
        except OSError:
            raise ValueError('Could not back up this world, so it was not moved. Check free space on the host.') from None
        stamps=self._stamps(backups)
        if stamps:
            copies.pin(backups,stamps[0],True)
        self._launch(dict(r,profile=target['id']),rooms)

    @staticmethod
    def _stamps(base):
        if not base.is_dir() or base.is_symlink():
            return []
        return sorted((p.name for p in base.iterdir() if p.name.isdecimal() and p.is_dir() and not p.is_symlink()),
                      reverse=True)

    def _restore(self,source,base,b,rooms):
        """Bring a backup back as a new stopped world. The original is not touched."""
        if len(rooms)>=200:
            raise ValueError('Room directory full.')
        name=b.get('name')
        if not isinstance(name,str) or not re.fullmatch('[A-Za-z0-9_][A-Za-z0-9 _-]{0,39}',name.strip()):
            raise ValueError('Choose a short server name starting with a letter, number or underscore.')
        stamp=b.get('backup')
        if stamp not in self._stamps(base):
            raise ValueError('Backup unavailable.')
        saved=base/stamp
        if any(p.is_symlink() for p in saved.rglob('*')):
            raise ValueError('Unsafe world archive.')
        key=secrets.token_hex(16)
        folder=self.runtime.base/'rooms'/key
        folder.mkdir(mode=0o700,parents=True)
        try:
            shutil.copytree(saved,folder/'saves')
        except OSError:
            shutil.rmtree(folder,ignore_errors=True)
            raise ValueError('Could not copy that backup. Check free space on the host.') from None
        rooms[key]=dict({k:source[k] for k in ('actor','creator','location','network','profile','hours','mods','preset','saveInterval','autoBackups') if k in source},
                        id=key,name=name.strip(),status='stopped',expires=0,password='',members=[],invite='',
                        code='',message='Restored copy ready.')
        return key

    def _install_mod(self, request):
        mod_id = request.get('mod')
        catalog = valheim_mods.catalog(self.runtime.base.parent, self.inventory)
        mod = next((item for item in catalog if item['id'] == mod_id), None)
        if request.get('trustMods') is not True:
            raise ValueError('Confirm that you trust the selected Valheim mods.')
        if set(request) != {'action', 'mod', 'trustMods'} or mod is None:
            raise ValueError('Choose a mod from the Valheim catalog.')
        if self.mod_install and self.mod_install['status'] == 'installing':
            return
        if mod['profileId']:
            self.mod_install = dict(mod=mod_id, status='ready', message=f"{mod['name']} is installed.")
            return
        self.mod_install = dict(mod=mod_id, status='installing', message=f"Preparing {mod['name']} on Linux.")
        try:
            threading.Thread(target=self._install_worker, args=(mod_id, mod['name']), daemon=True).start()
        except RuntimeError:
            self.mod_install = dict(mod=mod_id, status='failed', message='Could not start the mod installation.')

    def _install_worker(self, mod_id, name):
        try:
            valheim_mods.install(self.runtime.base.parent, mod_id)
        except ValueError as exc:
            result = dict(status='failed', message=str(exc))
        except Exception:
            logging.exception('Valheim mod installation failed for %s', mod_id)
            result = dict(status='failed', message='Could not install the mod. Check the Game Harbor service log.')
        else:
            result = dict(status='ready', message=f'{name} is installed.')
        with self.lock:
            self.refresh = 0
            self.mod_install = dict(mod=mod_id, **result)
