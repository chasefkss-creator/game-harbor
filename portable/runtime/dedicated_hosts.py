"""Voluntary, device-bound LAN hosting for the paired Windows app."""
from dataclasses import dataclass
import ipaddress
import secrets
import time

import dedicated_games as games

HOME_RANGES = tuple(map(ipaddress.ip_network, ('10.0.0.0/8','172.16.0.0/12','192.168.0.0/16')))


@dataclass
class Offer:
    game: str
    actor: str
    device: str
    address: str
    deadline: float
    seen: float
    room: str = ''
    phase: str = 'waiting'
    resume: bool = False


class WindowsHosts:
    """Access is serialized by Dedicated.lock. Nothing here launches a process."""
    def __init__(self, guest=None):
        self.offers = {}
        # Which guest a paired installation belongs to. Reinstalling gives the same guest a new
        # device ID. The PC itself refuses a world whose save it does not hold.
        self.guest = guest or (lambda device: None)

    def _same_guest(self, one, two):
        guest = self.guest(one)
        return bool(guest) and guest == self.guest(two)

    def prune(self):
        now = time.monotonic()
        self.offers = {key: offer for key, offer in self.offers.items()
                       if now - offer.seen < 90 and (offer.room or now < offer.deadline)}

    def available(self, game=None, device=None):
        now = time.monotonic()
        return {key: host for key, host in self.offers.items()
                if not host.room and host.seen > now - 20 and host.deadline > now
                and (game is None or host.game == game)
                and (device is None or host.device == device or self._same_guest(host.device, device))}

    def listing(self):
        return [dict(id=key, actor=host.actor, game=host.game)
                for key, host in self.available().items()]

    def open(self, actor, device, address, game):
        ip = ipaddress.ip_address(address)
        if not any(ip in net for net in HOME_RANGES):
            raise PermissionError()
        if not isinstance(game,str) or game not in games.GAMES:
            raise ValueError('Choose a supported game.')
        if any(host.device == device or (host.address == address and host.game == game)
               for host in self.offers.values()):
            raise ValueError('This PC already has an active offer.')
        key = secrets.token_hex(16)
        now = time.monotonic()
        self.offers[key] = Offer(game, actor, device, address, now + 900, now)
        return dict(id=key)

    def select(self, key, row, resume):
        device = row.get('hostDevice') if resume else None
        host = self.available(row['game'],device).get(key) if isinstance(key,str) else None
        if not host or row['network'] != 'lan':
            raise ValueError('Choose an available Windows PC on your home network.')
        row.update(location='windows', hostName=host.actor, hostDevice=host.device,
                   hostAddress=host.address, invite=secrets.token_hex(6).upper(), members=[])
        return host

    def assigned(self, row):
        return next((h for h in self.offers.values() if h.room == row['id']
                     and h.device == row['hostDevice']), None)

    def exchange(self, actor, device, address, body, rooms, update):
        op = body.get('action')
        if op == 'offer':
            return self.open(actor, device, address, body.get('game'))
        key = body.get('id')
        host = self.offers.get(key) if isinstance(key,str) else None
        if not host or host.device != device or host.address != address:
            return dict(status='expired')
        if op not in ('poll','report'):
            raise ValueError('Unknown host action.')
        host.seen = time.monotonic()
        row = rooms.get(host.room)
        status = body.get('status') if op == 'report' else None
        if status in ('stopped','failed'):
            if row:
                update(row, status, 'Windows host stopped.' if status=='stopped' else 'Check the Windows host.')
            del self.offers[key]
            return dict(status=status)
        if not host.room:
            return dict(status='waiting')
        if not row or row['status'] not in ('starting','running') or (
                row.get('expires') and time.time() >= row['expires']):
            return dict(status='stop')
        if op=='report':
            if status == 'starting' and host.phase in ('approved','starting'):
                update(row, 'starting', 'Starting on Windows…')
            elif status == 'running' and host.phase in ('starting','running'):
                if host.phase != 'running':
                    expires = int(time.time()) + row['hours'] * 3600 if row['hours'] else 0
                    update(row, 'running', 'Running on Windows.', expires)
            else:
                raise ValueError('Unexpected Windows host state.')
            host.phase = status
        if host.phase == 'approved':
            plan = {key:row[key] for key in ('id','name','network','game','hours','mods','settings',
                                              'preset','password','admin')}
            return dict(status='approved',room=dict(plan,resume=host.resume))
        return dict(status=host.phase)
