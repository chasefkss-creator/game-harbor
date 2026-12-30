"""Desktop startup with simulated public service responses and no network access."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

SOCIAL = Path(__file__).resolve().parents[1] / 'windows/internal/social'
CHECK = r"""
window.setInterval=()=>0;
(async()=>{
 const $=id=>document.getElementById(id);
 const assert=(ok,why)=>{if(!ok)throw Error(why)};
 const flush=async()=>{for(let n=0;n<20;n++)await Promise.resolve()};
 const mount=$('startupNetwork');
 const requests=[];
 let code='signedout';
 const panel=startCommunity(async q=>{
   requests.push(q);
   if(q.Op==='testConnection'){
     assert(q.ID==='startup','expected startup probe');
     return {Connection:code,Public:true};
   }
   if(q.Op==='registerOnline')throw 'This network has created 5 accounts in the last 24 hours.';
   if(q.Op!=='poll')throw Error('unexpected '+q.Op);
   return {};
 });
 await flush();
 const dialog=document.querySelector('.harborWarning');
 const chip=mount.querySelector('button');
 const [dismiss,retry]=dialog.querySelectorAll('button');
 const change=async c=>{code=c;if(!dialog.open)chip.click();retry.click();await flush()};
 assert(chip.textContent==='Online'&&!dialog.open&&!$('hostLogin').disabled,'first run online');
 assert(requests.length===2,'unexpected action');
 $('register').click();await flush();await panel.refresh();
 assert($('socialAlert').textContent.includes('5 accounts')&&!dialog.open,'signup limit is not a network error');
 await change('backup');
 assert(chip.textContent==='Limited connection'&&!dialog.open&&!$('register').disabled,'backup');
 await change('unreachable');
 assert(dialog.open&&dialog.textContent.includes('firewall')&&chip.textContent==='LAN only','popup');
 assert($('hostLogin').disabled&&$('hostGuest').classList.contains('primary')&&$('register').disabled,'LAN fallback');
 assert(dialog.getBoundingClientRect().width<=innerWidth,'narrow popup');
 dismiss.click();assert(!dialog.open&&$('hostLogin').disabled,'retain fallback');
 await change('ok');
 assert(!dialog.open&&!$('register').disabled&&!$('hostLogin').disabled&&chip.textContent==='Online','retry');
 for(const code of ['busy','month','unknown']){
   await change(code);assert(chip.textContent==='Service unavailable'&&!dialog.open&&!$('hostLogin').disabled,'service '+code);
 }
 await change('identity');assert(dialog.open&&dialog.textContent.includes('certificate')&&$('register').disabled,'identity');
 await change('home');assert(!dialog.open&&chip.textContent==='LAN only'&&!$('hostLogin').disabled,'explicit home');
 await change('private');assert(chip.textContent==='Private community','private');
 await change('unreachable');
 assert(requests.every(q=>['registerOnline','poll','testConnection'].includes(q.Op)),'unexpected account change');
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
 const xhr=new XMLHttpRequest();
 xhr.open('POST','/result',false);xhr.send(value);
}
"""


class StartupNetwork(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_startup(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path != '/friends':
                    return self.send_error(404)
                html = ('<!doctype html><button id="people"></button>'
                        '<div hidden id="startupNetwork"></div><div><p>Play with friends</p>'
                        '<button id="hostLogin"></button><button id="hostGuest"></button></div>'
                        + (SOCIAL / 'panel.html').read_text(encoding='utf8')
                        + '<script>' + (SOCIAL / 'network-setup.js').read_text() + (SOCIAL / 'community.js').read_text(encoding='utf8')
                        + '</script><script>' + CHECK + '</script>')
                self.send_response(200)
                self.send_header('Content-Type', 'text/html; charset=utf-8')
                self.send_header('Content-Security-Policy', "default-src 'self' 'unsafe-inline'")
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
        with tempfile.TemporaryDirectory() as temp:
            for width in (390, 1220):
                with self.subTest(width=width):
                    subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temp,
                                    '--screenshot', str(Path(temp) / 'test.png'), '--window-size', f'{width},1500',
                                    f'http://127.0.0.1:{server.server_port}/friends'],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == '__main__':
    unittest.main()
