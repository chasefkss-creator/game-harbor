"""Active worlds shared by Game Harbor and the LAN-only Game Harbor panel."""
import hashlib
import json
import re
import secrets
import time

import share
import server_health

ACTIVE = ('starting', 'running', 'stopping')
KINDS = ('minecraft','valheim','dedicated')
_KEY = secrets.token_bytes(32)


def ticket(kind, row):
    # A world can be resumed under the same ID. Bind the button to this run.
    value = json.dumps([kind,row.get('id'),row.get('invite')]).encode()
    return hashlib.blake2s(value,key=_KEY,digest_size=16).hexdigest()


def card(kind, game, name, row, address, mods=None, version=None):
    result = dict(kind=kind,id=ticket(kind,row),roomId=row.get('id',''),game=game,name=name,status=row['status'],
                  canStop=row['status'] in ('starting','running'),
                  host=row.get('hostName') or 'Linux',
                  expires=int(row.get('expires') or 0),
                  address=address if row['status'] == 'running' else '')
    if mods is not None:
        result['mods'] = mods
    if version:
        result['gameVersion'] = version
    if kind == 'minecraft' and row.get('syncCode'):
        result['syncCode'] = row['syncCode']
    if kind == 'minecraft' and row.get('pack_title'):
        result['pack_title'] = row['pack_title']
    if type(row.get('playerCount')) is int:
        result['playerCount'] = row['playerCount']
    return result


def overview(app, actor, *, owner=True, identity='owner', device=None, lan_only=True, body=None):
    if body is not None:
        if (not isinstance(body,dict) or set(body) != {'action','kind','id'} or
                body['action'] != 'stop' or body['kind'] not in KINDS or
                not isinstance(body['id'],str) or not re.fullmatch('[0-9a-f]{32}',body['id'])):
            raise ValueError('Select an active server to stop.')
    if not identity or (lan_only and not owner):
        raise PermissionError()
    servers = []
    requested = False

    def include(item, stop, game, code='', network=''):
        nonlocal requested
        if owner and not lan_only and item['status']=='running':
            if game=='minecraft' and item.get('address'):
                item['share']=share.minecraft_text(item['address'],item.get('syncCode', ''),item.get('pack_title', ''))
            elif code:
                item['share']=share.world_text(app.access,game,item['name'],code,network)
        if body and item['id']==body['id'] and item['kind']==body['kind'] and not requested:
            if item['canStop']:
                stop()
            item.update(status='stopping',canStop=False,address='')
            item.pop('share',None)
            requested=True
        servers.append(item)

    harbor = app.harbor
    for row in harbor.list_requests(actor,owner):
        if row['status'] in ACTIVE and (owner or row['actor']==actor):
            item = card('minecraft','Minecraft Java',row.get('world_name') or 'Minecraft',
                        row,row['address'],version=row.get('version'))
            if owner and not lan_only and body is None and row['status'] != 'stopping':
                item['health'] = server_health.current(harbor, row['id'], row['ram_gb'])
            include(item, lambda: harbor.stop(row['id'], actor, owner), 'minecraft')

    rooms=app.valheim
    with rooms.lock:
        state=rooms.runtime.tick() or {}
        saved=json.loads(rooms.file.read_text()) if rooms.file.exists() else {}
        for key,row in saved.items():
            if lan_only and row['network']!='lan':
                continue
            current=dict(row,id=key)
            host=None
            if row['location']=='local':
                if key!=state.get('id'):
                    continue
                current.update(state)
            elif row['location']=='windows':
                host=next((h for h in rooms.offers.values()
                           if h.get('room')==key and time.time()-h['last']<90),None)
                if not host:
                    continue
                current['hostName']=host['actor']
            else:
                continue  # A shared code is not a managed server.
            if current['status'] not in ACTIVE or not (owner or row['creator']==identity or
                                                      (host and host['identity']==identity)):
                continue
            mods=next((len(p['mods']) for p in rooms.inventory if p['id']==row['profile']),None)
            address=f'{harbor.bind}:2456' if harbor.bind and row['network']=='lan' else ''
            def stop_valheim():
                rooms._action(actor,identity,owner,harbor.bind,dict(action='stop',id=key),
                              saved,int(time.time()),state)
                import valheim
                valheim._write(rooms.file,saved)
            include(card('valheim','Valheim',row['name'],current,address,mods),stop_valheim,
                    'valheim',current.get('invite',''),row['network'])

    dedicated = app.dedicated
    with dedicated.lock:
        catalog = dedicated.handle(actor,identity,owner,harbor.bind,native_device=device,
                                   managed_only=True)
        names = {game['id']: game['name'] for game in catalog['games']}
        for row in catalog['rooms']:
            if row['status'] not in ACTIVE or (lan_only and row['network']!='lan'):
                continue
            item=card('dedicated',names[row['game']],row['name'],row,row['address'],
                      len(row['mods']),row.get('gameVersion'))
            item['id']=row.get('stopTicket',item['id'])
            include(item,lambda: dedicated.handle(actor,identity,owner,harbor.bind,
                    dict(action='stop',id=row['id']),native_device=device,managed_only=True),
                    row['game'],row.get('invite',''),row['network'])
    if body and not requested:
        raise ValueError('That session is no longer available. Refresh the server list.')
    servers.sort(key=lambda s: (s['status'] != 'starting', s['game'], s['name']))
    return {'servers': servers}
