"""Headless Bedrock invite checks. Only loopback hosts the page and receives the verdict."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

PAGE = Path(__file__).resolve().parents[1] / 'portable/runtime/bedrock.html'
CHECK = r"""
(async () => {
  const get = id => document.getElementById(id);
  const assert = (ok, why) => { if (!ok) throw Error(why); };
  const type = (id, value) => {
    get(id).value = value;
    get(id).dispatchEvent(new Event('input'));
  };
  const fits = () => assert(document.documentElement.scrollWidth <= innerWidth, 'overflow');
  let copied;
  Object.defineProperty(navigator, 'clipboard', {value:{writeText: async s => copied=s}});
  const copy = get('copy');
  assert(!copy.disabled && get('port').value === '19132', 'default game port');
  copy.click();
  await Promise.resolve();
  assert(copied.includes('10.15.22.127') && copied.includes('Add Server'), 'LAN message');
  fits();
  get('setup').open = true;
  fits();
  document.querySelector('input[value=away]').click();
  assert(copy.disabled && !get('address').value && !get('port').value, 'home details carried over');
  type('port', '19132');
  for (const value of ['127.0.0.1','10.0.0.1','192.168.1.5','172.16.2.3','100.72.4.1',
    'game.local','game.home','bad/name','https://server.example.org','game.example.org:19132',
    'me@example.org','224.0.0.1','127.0.0.1:8798','127.1','<input>']) {
    type('address', value);
    assert(copy.disabled, value);
  }
  type('address', 'game.example.org');
  for (const value of ['0','65536','8798','19abc','1.2']) {
    type('port', value);
    assert(copy.disabled, 'port '+value);
  }
  type('port','25576');
  assert(!copy.disabled,'a public Bedrock port can coincide with another local service');
  type('port','31042');
  copy.click();
  await Promise.resolve();
  assert(copied.includes('game.example.org\nPort: 31042') && !copied.includes('10.15.') && !copied.includes('/'), 'away message');
  navigator.clipboard.writeText = async () => {throw Error('denied');};
  copy.click();
  await Promise.resolve();
  assert(!get('manual').hidden && get('manual').value === copied, 'manual fallback');
  fits();
  document.querySelector('input[value=home]').click();
  assert(get('manual').hidden && !get('manual').value && !get('message').textContent.includes('example.org'), 'away leak');
  type('address','game.example.org');
  assert(copy.disabled,'public in LAN');
  assert(!performance.getEntriesByType('resource').length,'unexpected resources');
})().then(()=>report('ok'),err=>report(String(err)));
function report(verdict) {
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(verdict);
}
"""


class BedrockBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_invitation(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path != '/bedrock':
                    return self.send_error(404)
                html = PAGE.read_text().replace("__HOME_ADDRESS__", '10.15.22.127')
                html = html.replace("</body>", f"<script>{CHECK}</script></body>")
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Security-Policy", "default-src 'self' 'unsafe-inline'")
                self.end_headers()
                self.wfile.write(html.encode())

            def do_POST(self):
                if self.path != '/result':
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as temporary:
            for width in (320, 390, 1220):
                with self.subTest(width=width):
                    subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temporary,
                                    '--screenshot', str(Path(temporary) / 'test.png'),
                                    '--window-size', f'{width},930',
                                    f'http://127.0.0.1:{server.server_port}/bedrock'],
                                   env=dict(os.environ, HOME=temporary, TMPDIR=temporary),
                                   timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == "__main__":
    unittest.main()

