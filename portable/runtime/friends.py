"""One-game invitations. The optional public listener has no Harbor or Forge routes."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import re
import secrets
import threading
import time

from access import OWNER
import friend_games
from friend_games import public_name, relay
from share import GAMES

PORT = 8801
LIFETIME = 2 * 3600
PAGE = Path(__file__).resolve().parent / 'web/friend.html'
UNAVAILABLE = 'This invite has ended. Ask the host for a new one.'


def result(reason, *, invite='', link='', expires=0, revoked=False, steps=()):
    return dict(ready=bool(invite), invite=invite, link=link, reason=reason,
                steps=list(steps), expires=expires, revoked=revoked)


def instructions(game, row, endpoint):
    if game == 'valheim':
        if row.get('location') not in ('local', 'windows'):
            return 'Start a Valheim world in Game Harbor to share a live session. A pasted listing cannot be checked.'
        if row.get('network') != 'crossplay':
            return 'This world is home only. Start a Valheim world with Crossplay to invite friends online.'
        if not re.fullmatch('[0-9]{6}', row.get('code', '')):
            return 'Valheim is still getting a join code. Try again when the six digits appear.'
        steps = ['In Valheim, select your character and open Join Game → Add Server.',
                 'Enter the six-digit join code, then use the game password when asked.']
        if row.get('mods') and row.get('clientPack') != 'vanilla':
            steps.insert(0, 'Ask the host which mods you need before starting Valheim.')
        return steps
    if row.get('network') != 'online' or row.get('location', 'local') != 'local':
        return f'This world is home only. Start an Online {GAMES[game]} world on the home server with a game relay.'
    if not endpoint:
        ports = '16261 and 16262' if game == 'zomboid' else '8211'
        return (f'Set up a UDP game relay for {GAMES[game]} on {ports} and add its public address to Harbor. '
                'An Online password alone cannot connect friends outside your home.')
    if game == 'zomboid':
        steps = ['Open Multiplayer → Favorites → Add Server.',
                 'Enter the address and port separately. Put the game password in Server Password.',
                 'Save and connect. Use your existing character account or choose Add New Account.']
        if row.get('mods'):
            steps.append('Use Build 42. Review the Workshop items when joining and install the required mods in Steam.')
        return steps
    return ['Open Join Multiplayer Game in Palworld.',
            'Enter the address and port together at the bottom of the screen.',
            'Enable the password option and connect using the game password.']


class FriendLinks:
    def __init__(self, app):
        self.app = app
        self.relays = {game: relay(os.getenv(f'HARBOR_{game.upper()}_RELAY', ''))
                       for game in ('zomboid', 'palworld')}
        self.origin = ''
        self.lock = threading.Lock()
        self.tickets = {}

    def start(self, port=PORT):
        origin = os.getenv('HARBOR_FRIEND_ORIGIN', '').lower().removesuffix('/')
        if not origin:
            return None
        if not origin.startswith('https://') or not public_name(origin[8:]):
            raise ValueError('Use a dedicated public HTTPS host for friend links.')
        page = PAGE.read_bytes()
        server = ThreadingHTTPServer(('127.0.0.1', port), JoinPage)
        server.origin, server.page, server.resolve = origin, page, self.resolve
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.origin = origin
        return server

    def handle(self, actor, scope, token, body):
        if actor != OWNER or scope not in ('local', 'remote'):
            raise PermissionError()
        if (not isinstance(body, dict) or set(body) not in ({'game', 'id'}, {'game', 'id', 'action'})
                or body.get('action', 'create') not in ('create', 'revoke')
                or not isinstance(body['game'], str) or body['game'] not in GAMES
                or not isinstance(body['id'], str) or not re.fullmatch('[0-9a-f]{32}', body['id'])):
            raise ValueError('Choose a running world to invite friends.')
        game, key = body['game'], body['id']
        if body.get('action') == 'revoke':
            with self.lock:
                self.tickets.pop((game, key), None)
            if game == 'minecraft':
                return result('Link closed. Players who already know the address can still join if approved.',
                              revoked=True)
            return result('Link closed. Stop the world to disconnect players and change the password on restart.',
                          revoked=True)
        if game == 'minecraft':
            current = friend_games.minecraft_session(self.app.harbor.root, key)
            if not current:
                return result('Harbor could not confirm this world and its player list. Check Game Night and '
                              'Game addresses. Use Play now for friends outside your home.')
            session, info = current
            response = self.invite(key, session, info, 0)
            if scope == "local" and info.get("packFile"):
                response["packFile"] = info["packFile"]
            return response
        path = '/api/valheim' if game == 'valheim' else '/api/dedicated'
        listing = self.app.api(path, actor, None, scope, token)
        row = next((r for r in listing['rooms'] if r['id'] == key and r.get('game', 'valheim') == game), None)
        if not row or row.get('status') != 'running':
            return result('Start the world first, then invite friends once it is running.')
        endpoint = self.relays.get(game)
        steps = instructions(game, row, endpoint)
        if isinstance(steps, str):
            return result(steps)
        version = row.get('gameVersion', '')
        if game == 'valheim':
            version = next((p.get('gameVersion', '') for p in listing['profiles']
                            if p['id'] == row['profile']), '')
        address, port = endpoint or ('', 0)
        info = dict(game=game, title=GAMES[game], address=address, port=port, code=row.get('code', ''),
                    version=version, steps=steps)
        if not row.get('invite') or not self.live(key, row['invite'], info):
            return result('This session is ending or no longer responding. Check the world and try again.')
        return self.invite(key, row['invite'], info, row.get('expires'))

    def invite(self, key, session, info, deadline):
        game, version, steps = info['game'], info['version'], info['steps']
        address, port = info['address'], info['port']
        title = GAMES[game]
        if version and re.fullmatch(r'[0-9]{1,3}(?:\.[0-9]{1,4}){1,3}', version):
            title += f' {version}'
        if not self.origin:
            if game == 'valheim':
                target = f"Join code {info['code']}"
            elif game == 'zomboid':
                target = f'Address {address} · Port {port}'
            elif game == 'minecraft' and port is None:
                target = address
            else:
                target = f'{address}:{port}'
            invite = '\n'.join([f'Join me in {title}!', target, *steps])
            if game == 'minecraft':
                return dict(result('Minecraft is running and your player list is verified.',
                                   invite=invite, steps=steps),
                            gameAddress=target, version=version)
            invite += '\nI’ll send the game password separately.'
            return result('Send this in Discord, then share the game password separately in private.',
                          invite=invite, steps=steps)
        with self.lock:
            now = int(time.time())
            self.tickets = {pair: item for pair, item in self.tickets.items() if item[1] > now}
            pair = (game, key)
            saved = self.tickets.get(pair)
            if not saved or saved[2] != session or saved[3]['code'] != info['code']:
                expires = min(now + LIFETIME, int(deadline or now + LIFETIME))
                self.tickets[pair] = (secrets.token_urlsafe(32), expires, session, info)
            ticket, expires, _, _ = self.tickets[pair]
        link = f'{self.origin}/#{ticket}'
        invite = f'[Join {GAMES[game]}]({link})\nOpen in your browser for the steps. Keep this link private.'
        if game == 'minecraft':
            receipt = next((step for step in steps if step.startswith(('GH1.', 'GH2.'))), None)
            if receipt:
                attachment = ' and select the attached .mrpack' if receipt.startswith('GH2.') else ''
                invite += f'\nPaste this message into Game Harbor Pack Helper{attachment}.\n{receipt}'
        reason = ('Only players on your Game Night list can join.' if game == 'minecraft' else
                  'Send privately. Anyone with this link can see this game’s password.')
        return result(reason, invite=invite, link=link, expires=expires, steps=steps)

    def live(self, key, session, info):
        """Read only the selected session. No owner API, process checks or network calls from /join."""
        game = info['game']
        now = time.time()
        if game == 'minecraft':
            current = friend_games.minecraft_session(self.app.harbor.root, key)
            return info if current == (session, info) else None
        if game == 'valheim':
            rooms = self.app.valheim
            with rooms.lock:
                row = json.loads(rooms.file.read_text()).get(key, {})
                if row.get('location') == 'local':
                    state = rooms.runtime.status() or {}
                    if (state.get('id') != key or state.get('status') != 'running'
                            or state.get('updated', 0) <= now - 90
                            or (rooms.runtime.base / (state['run'] + '.stop')).exists()):
                        return None
                    row.update(state)
                elif row.get('location') != 'windows' or not any(
                        h.get('room') == key and h['last'] > now - 90 for h in rooms.offers.values()):
                    return None
                if row.get('network') != 'crossplay' or row.get('code') != info['code']:
                    return None
        else:
            dedicated = self.app.dedicated
            with dedicated.lock:
                folder = dedicated.root / game / 'rooms' / key
                row = json.loads((folder / 'room.json').read_text())
                row.update(json.loads((folder / 'status.json').read_text()))
                if (row.get('network') != 'online' or row.get('location', 'local') != 'local'
                        or row.get('game') != game or row.get('updated', 0) <= now - 90
                        or (folder / 'stop').exists()):
                    return None
        if (row.get('id') == key and row.get('invite') == session and row.get('status') == 'running'
                and (not row.get('expires') or row['expires'] > now) and row.get('password')):
            return dict(info, password=row['password'])

    def resolve(self, ticket):
        if not isinstance(ticket, str) or not re.fullmatch('[a-zA-Z0-9_-]{43}', ticket):
            return None
        with self.lock:
            for pair, (secret, expires, session, info) in self.tickets.items():
                if secrets.compare_digest(ticket, secret):
                    try:
                        details = self.live(pair[1], session, info) if expires > time.time() else None
                    except (ValueError, OSError, KeyError, TypeError):
                        details = None
                    if not details:
                        del self.tickets[pair]
                    if details and 'packFile' in details:
                        return {k:v for k,v in details.items() if k != 'packFile'}
                    return details


class JoinPage(BaseHTTPRequestHandler):
    timeout = 5

    def log_message(self, *args):
        pass  # Do not log request targets, bodies, or errors with user input.

    def reply(self, status, value):
        html = isinstance(value, bytes)
        data = value if html else json.dumps(value).encode()
        self.send_response(status)
        self.send_header('Content-Type', ('text/html' if html else 'application/json') + '; charset=utf-8')
        self.send_header('Content-Length', str(len(data)))
        self.send_header('Cache-Control', 'no-store')
        self.send_header('Referrer-Policy', 'no-referrer')
        self.send_header('X-Content-Type-Options', 'nosniff')
        self.send_header('Content-Security-Policy', "default-src 'none'; script-src 'unsafe-inline'; "
                         "style-src 'unsafe-inline'; connect-src 'self'; base-uri 'none'; "
                         "form-action 'none'; frame-ancestors 'none'")
        self.end_headers()
        self.wfile.write(data)

    def send_error(self, code, *args):
        self.close_connection = True
        self.reply(code, dict(error='Invalid request.'))

    def do_GET(self):
        if self.path != '/' or self.headers.get_all('Host') != [self.server.origin[8:]]:
            return self.send_error(404)
        self.reply(200, self.server.page)

    def do_POST(self):
        if self.path != '/join':
            return self.send_error(404)
        if (self.headers.get_all('Host') != [self.server.origin[8:]]
                or self.headers.get_all('Origin') != [self.server.origin]):
            return self.send_error(403)
        lengths = self.headers.get_all('Content-Length', [])
        if ('Transfer-Encoding' in self.headers or len(lengths) != 1
                or not re.fullmatch('[1-9][0-9]{0,2}', lengths[0]) or int(lengths[0]) > 256
                or self.headers.get_content_type() != 'application/json'):
            return self.send_error(400)
        try:
            body = json.loads(self.rfile.read(int(lengths[0])))
        except ValueError:
            return self.send_error(400)
        if not isinstance(body, dict) or set(body) != {'ticket'}:
            return self.send_error(400)
        details = self.server.resolve(body['ticket'])
        if not details:
            return self.reply(410, dict(error=UNAVAILABLE))
        self.reply(200, details)
