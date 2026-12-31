"""Run the actual static invitation page inside a local Firefox test frame."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

PAGE = Path(__file__).with_name("join") / "index.html"
HOST = "abcdefghijklmnopqrstuvwxyz.play.boof.life"
TEST = r"""
const frame = document.querySelector('iframe');
const assert = (yes, reason) => { if (!yes) throw Error(reason) };
async function verify() {
  const w = frame.contentWindow, d = frame.contentDocument, el = id => d.getElementById(id);
  const host = 'abcdefghijklmnopqrstuvwxyz.play.boof.life';
  const next = hash => {
    w.history.replaceState(null, '', '/play/' + hash);
    w.dispatchEvent(new HashChangeEvent('hashchange'));
  };
  const valid = '#v1/'+host+'/1.12.2/tekkit-2';
  const launches=[];
  w.openDesktop=fragment=>launches.push(fragment);
  const open = hash => {
    assert(!el('openHarbor').disabled && !launches.length,'unexpected automatic launch');
    el('openHarbor').click();
    assert(launches.length===1 && launches.pop()===hash,'desktop handoff');
  };
  open(valid);
  const check = (address, pack) => {
    assert(!el('invite').hidden && el('invalid').hidden, 'valid invite hidden');
    assert(el('hostname').value === address && el('hostname').readOnly, 'wrong address');
    assert(el('pack').textContent === pack && el('review').textContent === 'Review '+pack, 'wrong release');
    assert(d.documentElement.scrollWidth <= d.documentElement.clientWidth, 'page overflow');
    assert(el('hostname').scrollHeight <= el('hostname').clientHeight+1, 'hostname clipped');
  };
  check(host, 'Tekkit 2 1.2.6');
  assert(!w.performance.getEntriesByType('resource').length, 'page loaded extra resources');
  assert([...d.querySelectorAll('a')].every(a => a.href === 'https://boof.life/downloads/'), 'download destination');
  assert(el('setupInstructions').hidden, 'mod setup only for v3');
  const steps = [...d.querySelectorAll('#invite ol li')].map(li => li.textContent);
  assert(steps.length === 4 && steps[0].includes('Prism Launcher') && steps[0].includes('Open Prism once') &&
    d.querySelector('#invite ol li a') === d.querySelector('a') && steps[1].includes('Skip to step 4') &&
    steps[1].includes('World tools → Prism instances → Find & install modpacks') &&
    steps[3].includes('Direct Connection'), 'fresh PC steps');
  assert(d.querySelector('meta[name=referrer]').content === 'no-referrer', 'referrer policy');
  let copied = '';
  Object.defineProperty(w.navigator, 'clipboard', {value:{writeText:async value=>{copied=value}}});
  el('copy').click();
  for (let i=0; i<5; i++) await Promise.resolve();
  assert(copied === host && el('feedback').textContent.includes('copied'), 'clipboard');
  for (const bad of ['', '#', '?key=test'+valid, valid.replace('v1','v3'), valid+'/', valid+'?next=elsewhere',
    valid.replace('tekkit-2','vanilla'), valid.replace('1.12.2','1.20.1'), valid.replace('abc','ab'),
    valid.replace('abc','abcd'), valid.replace('abc','ab8'), valid.replace('abc','ab0'), valid.replace('abc','ABC'),
    valid.replace(host,'permanent.play.boof.life'), valid.replace(host,'localhost'), valid.replace(host,'192.168.0.2'),
    valid.replace(host,host+':25565'), valid.replace(host,host+'.example.org'), valid.replace(host,host+'@example.org'),
    valid.replace('play.', 'play%2e'), valid.replace('tekkit-2', '%3Cimg%20src=x%3E')]) {
    next(bad);
    el('openHarbor').click();
    assert(!launches.length && el('openHarbor').disabled && !el('openHarbor').onclick,'invalid handoff');
    assert(el('invite').hidden && !el('invalid').hidden && !el('hostname').value && !el('feedback').textContent, 'accepted '+bad);
  }
  next('#v2/'+host+'/1.21.1/vanilla');
  open('#v2/'+host+'/1.21.1/vanilla');
  assert(!el('invite').hidden && el('hostname').value===host+':25566' && !el('directInstructions').hidden,'Toronto vanilla');
  next('#v2/'+host+'/1.12.2/tekkit-2');
  check(host+':25566', 'Tekkit 2 1.2.6');
  next('#v2/'+host+'/1.21.1/tekkit-2');
  assert(el('invite').hidden,'wrong Technic version');
  const token = 'token234567'.padEnd(26,'a'), setup = '#v3/'+host+'/1.21.1/'+token;
  next(setup);
  open(setup);
  assert(!el('invite').hidden && el('hostname').value===host+':25566' && !el('setupInstructions').hidden &&
    el('directInstructions').hidden && el('technicInstructions').hidden && el('gameVersion').textContent.includes('1.21.1'),'mod setup');
  assert(!d.body.innerText.includes(token) && d.documentElement.scrollWidth <= d.documentElement.clientWidth,'token shown or overflow');
  el('copyLink').click();
  for (let i=0; i<5; i++) await Promise.resolve();
  assert(copied === 'https://boof.life/play/'+setup, 'complete link');
  assert(!w.performance.getEntriesByType('resource').length, 'preview redeemed the invite');
  for (const bad of [setup+'a', setup.slice(0,-1), setup+'/x', setup.replace(token,token.toUpperCase()), setup.replace('1.21.1','latest'), setup.replace(host,'example.org'), '?a=1'+setup]) {
    next(bad);
    el('openHarbor').click();
    assert(!launches.length && el('openHarbor').disabled && !el('openHarbor').onclick,'invalid handoff');
    assert(el('invite').hidden && !el('hostname').value && el('setupInstructions').hidden, 'accepted '+bad);
  }
  const other = '234567'.repeat(4)+'23.play.boof.life';
  next('#v1/'+other+'/1.12.2/hexxit-ii');
  check(other, 'Hexxit II 1.6.1');
  w.navigator.clipboard.writeText = async () => {throw Error('blocked')};
  el('copy').click();
  for (let i=0; i<5; i++) await Promise.resolve();
  assert(el('hostname').selectionStart === 0 && el('hostname').selectionEnd === other.length &&
    el('feedback').textContent.includes('selected'), 'manual copy');
}
function report(text) {
  const request = new XMLHttpRequest();
  request.open('POST','/result',false);
  request.send(text);
}
window.addEventListener('load',()=>verify().then(()=>report('ok'),e=>report(String(e))));
"""


class InvitePage(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_static_page(self):
        results = queue.Queue()
        requests = []

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path == "/":
                    html = ('<!doctype html><style>body{margin:0}iframe{width:100%;height:1300px;border:0}</style>'
                            f'<iframe src="/play/#v1/{HOST}/1.12.2/tekkit-2"></iframe>'
                            f'<script>{TEST}</script>').encode()
                elif self.path == "/play/":
                    html = PAGE.read_bytes()
                elif self.path == "/favicon.ico":
                    self.send_response(204)
                    self.end_headers()
                    return
                else:
                    requests.append(self.path)
                    return self.send_error(404)
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.end_headers()
                self.wfile.write(html)

            def do_POST(self):
                if self.path != "/result":
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers["Content-Length"])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(("127.0.0.1", 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as temp:
            for width in (320, 390, 1220):
                with self.subTest(width=width):
                    subprocess.run(["firefox", "--headless", "--no-remote", "--profile", temp,
                                    "--screenshot", str(Path(temp) / "test.png"),
                                    "--window-size", f"{width},1350", f"http://127.0.0.1:{server.server_port}/"],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), "ok")
                    self.assertEqual(requests, [])


if __name__ == "__main__":
    unittest.main()
