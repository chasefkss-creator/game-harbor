"""Request handling shared by the Game Harbor and Forge services."""
from http.cookies import CookieError
from http.server import BaseHTTPRequestHandler
import json
import traceback

CHUNK = 256 << 10


class Page(BaseHTTPRequestHandler):
    timeout = 15
    voice_allowed = False
    name = "Game Harbor"

    def log_message(self,*args):
        pass

    def identity_headers(self, cookie=None):
        """Only the service that owns the pairings sets cookies."""

    def send(self, data, mime="application/json", code=200, *, cookie=None, preview=False, download=None, charset=True):
        if isinstance(data,dict):
            data = json.dumps(data)
        if isinstance(data,str):
            data = data.encode()
        self.send_response(code)
        self.send_header("Content-Type", mime+("; charset=utf-8" if charset and not download else ""))
        self.send_header("Content-Length", str(len(data)))
        self.send_header("Cache-Control", "no-store")
        self.send_header("X-Content-Type-Options", "nosniff")
        self.send_header("Referrer-Policy", "no-referrer")
        mic = "(self)" if self.voice_allowed else "()"
        self.send_header("Permissions-Policy",f"camera=(), microphone={mic}, geolocation=(), usb=()")
        if preview=='web_game':
            csp = ("default-src 'none'; script-src 'self' 'unsafe-inline' 'wasm-unsafe-eval'; "
                   "style-src 'unsafe-inline'; img-src 'self' data: blob:; "
                   "connect-src 'self'; worker-src 'self' blob:; "
                   "frame-ancestors 'none'; object-src 'none'; form-action 'none'; base-uri 'none'")
        elif preview=='draft':
            csp = "sandbox; default-src 'none'; style-src 'unsafe-inline'; img-src data:; frame-ancestors 'self'; form-action 'none'; base-uri 'none'"
        elif preview:
            csp = "sandbox allow-scripts; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; frame-ancestors 'self'; form-action 'none'; base-uri 'none'"
        else:
            csp = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'self'; object-src 'none'; base-uri 'none'; form-action 'self'; worker-src 'none'"
        self.send_header("Content-Security-Policy", csp)
        self.identity_headers(cookie)
        if download:
            self.send_header("Content-Disposition",'attachment; filename="'+download+'"')
        self.end_headers()
        view = memoryview(data)
        for start in range(0,len(view),CHUNK):  # The timeout applies to each write.
            self.wfile.write(view[start:start+CHUNK])

    def respond(self, post):
        try:
            self.serve(post)
        except PermissionError:
            self.send(dict(error="Owner access required."),code=403)
        except (ConnectionError,TimeoutError):
            pass
        except (ValueError,CookieError) as e:
            self.send(dict(error=str(e) if type(e) is ValueError else "Invalid request."),code=400)
        except Exception:
            traceback.print_exc()
            self.send(dict(error=self.name+" couldn’t complete this operation."),code=500)

    def do_GET(self):
        self.respond(False)

    def do_POST(self):
        self.respond(True)
