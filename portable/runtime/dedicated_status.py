"""Read public population and Build 42 version from our local Zomboid server."""
import re
import socket
import time

_HEADER = b'\xff' * 4
_QUERY = _HEADER + b'TSource Engine Query\0'


def parse_zomboid(reply, name):
    if not reply.startswith(_HEADER + b'I') or len(reply) < 6:
        return {}
    fields = reply[6:].split(b'\0', 4)
    if len(fields) != 5 or fields[0] != name.encode() or fields[2] != b'zomboid':
        return {}
    # After the four strings come the 16-bit app ID, population, limit,
    # bot count, server type, environment, visibility, VAC and Steam version.
    data = fields[4]
    if len(data) < 10 or not data[3] or data[2] > data[3]:
        return {}
    info = {'playerCount': data[2]}
    # The Steam version is a placeholder. The actual build is a keyword.
    _, _, extra = data[9:].partition(b'\0')
    if extra and extra[0] & 0x20:
        offset = 1 + (2 if extra[0] & 0x80 else 0) + (8 if extra[0] & 0x10 else 0)
        if extra[0] & 0x40:
            end = extra.find(b'\0', offset + 2)
            if end == -1:
                return info
            offset = end + 1
        keywords = extra[offset:].partition(b'\0')[0]
        version = re.search(rb'(?:^|;)VERSION:(\d+(?:\.\d+){1,3})(?:;|$)', keywords)
        if version:
            info['gameVersion'] = version[1].decode('ascii')
    return info


class ZomboidStatus:
    def __init__(self):
        self.cached = {}
        self.room = None
        self.until = 0

    def read(self, room, port):
        key = (room['id'], room['invite'])
        now = time.monotonic()
        if self.room == key and now < self.until:
            return self.cached
        self.room, self.until, self.cached = key, now + 3, {}
        try:
            with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as client:
                client.settimeout(0.08)
                client.connect(('127.0.0.1', port))
                client.send(_QUERY)
                reply = client.recv(4096)
                if len(reply) == 9 and reply.startswith(_HEADER + b'A'):
                    client.send(_QUERY + reply[5:])
                    reply = client.recv(4096)
                self.cached = parse_zomboid(reply, room['name'])
        except OSError:
            pass
        return self.cached
