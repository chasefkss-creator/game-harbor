"""Run with python3 -B tools/test_connection_ui.py. Firefox, local fixtures and no relay."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

RUNTIME = Path(__file__).resolve().parents[1] / "portable" / "runtime"
ADDRESS = "10.15.22.127"

# Both pages run as shipped, with only the address service and OS clipboard simulated.
FIXTURE = r"""
const lookup = s => document.querySelector(s);
const assert = (ok, why) => { if (!ok) throw Error(why); };
const fits = () => assert(document.documentElement.scrollWidth <= window.innerWidth, 'overflow');
const report = error => {
  const request = new XMLHttpRequest();
  request.open('POST', '/result', false);
  request.send(JSON.stringify(error || 'ok'));
};
window.onerror = message => report(message);
const writes = [];
let copied;
Object.defineProperty(navigator, 'clipboard', {value:{writeText: async s => copied=s}});
window.fetch = async (url, opts) => {
  assert(url === '/api/game-addresses', 'unexpected API');
  if (!opts.body) return {ok:true, json:async()=>({palworld:'play.example.org:8211'})};
  writes.push(JSON.parse(opts.body));
  return {ok:true, json:async()=>({saved:true})};
};
"""
CHECK = r"""
(async () => {
  const type = (sel, value) => {
    lookup(sel).value = value;
    lookup(sel).dispatchEvent(new Event('input', {bubbles:true}));
  };
  const click = selector => lookup(selector).click();
  const save = async () => {
    click('#save');
    await Promise.resolve();
    await Promise.resolve();
  };
  const host = '#minecraft .host';
  if (location.pathname === '/help') {
    assert(lookup('#address').textContent === '10.15.22.127:25576', 'ordinary home port');
    click('#away');
    assert(lookup('#minecraftSetup').getAttribute('href') === '/games#minecraft', 'guide link');
    assert(!lookup('#minecraftSetup').hidden && !lookup('#minecraft').hidden, 'guide hidden');
    assert(lookup('#target').textContent.includes('25577'), 'second port for tunnel');
    fits();
  } else {
    await Promise.resolve();
    await Promise.resolve();
    assert(lookup('#relay').open && !lookup('#editor').disabled, 'load the walkthrough');
    fits();
    click('[data-copy=localIp]');
    assert(copied === '10.15.22.127', 'must use selected LAN address');
    click('[data-copy=localPort]');
    assert(copied === '25577', 'wrong port');
    navigator.clipboard.writeText = async () => {throw Error('disabled')};
    click('[data-copy=localIp]');
    await Promise.resolve();
    assert(getSelection().toString() === '10.15.22.127', 'manual copy fallback');
    type('#players','Alex, Jamie');
    for (const address of ['127.0.0.1:8798','10.15.22.127:25577','local.lan','8.8.8.8',
                            'https://play.example.org','play.example.org:65536','play.example.org:']) {
      type(host,address);
      await save();
      assert(lookup(host).getAttribute('aria-invalid') === 'true' && !writes.length, address);
    }
    type(host, 'survival.example.org');
    for (const names of ['Alex,alex','Alex,','No space','Jo','']) {
      type('#players', names);
      await save();
      assert(lookup('#players').getAttribute('aria-invalid') === 'true' && !writes.length, names);
    }
    type('#players','Alex, Jamie');
    await save();
    assert(writes[0].minecraft === 'survival.example.org' && writes[0].players === 'Alex,Jamie', 'DNS-only address');
    type(host, 'survival.example.org:31042');
    await save();
    assert(writes[1].minecraft === 'survival.example.org:31042', 'explicit public port');
    click('#minecraft .remove');
    click('#minecraft .remove');
    assert(lookup('#save').disabled, 'undo');
    click('#minecraft .remove');
    await save();
    assert(JSON.stringify(writes[2]) === '{"palworld":"play.example.org:8211"}', 'unrelated settings');
    fits();
  }
  report();
})().catch(err=>report(String(err)));
"""


class Browser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_minecraft_setup(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                page = {"/games": "games.html", "/help": "connection.html"}.get(self.path)
                if not page:
                    return self.send_error(404)
                html = (RUNTIME / page).read_text().replace("__HOME_ADDRESS__", ADDRESS)
                html = html.replace("<head>", f"<head><script>{FIXTURE}</script>")
                html = html.replace("</body>", f"<script>{CHECK}</script></body>")
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.end_headers()
                self.wfile.write(html.encode())

            def do_POST(self):
                if self.path != '/result':
                    return self.send_error(404)
                results.put(json.loads(self.rfile.read(int(self.headers['Content-Length']))))
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as temporary:
            for page in ('help', 'games'):
                for width in (390, 1220):
                    with self.subTest(page=page, width=width):
                        subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temporary,
                                        '--screenshot', str(Path(temporary) / 'test.png'),
                                        '--window-size', f'{width},930',
                                        f'http://127.0.0.1:{server.server_port}/{page}#minecraft' if page == 'games'
                                        else f'http://127.0.0.1:{server.server_port}/{page}'],
                                       env=dict(os.environ, HOME=temporary, TMPDIR=temporary),
                                       timeout=30, check=True)
                        self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == "__main__":
    unittest.main()
