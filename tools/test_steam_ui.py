"""Headless dedicated-server draft checks. No Steam or dedicated service connection."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

WEB = Path(__file__).resolve().parents[1] / 'portable/runtime/web'
FIXTURE = r"""
const $ = id=>document.getElementById(id);
const duration = n=>n+' hours';
let state={owner:true};
const game = id=>({id,installed:true,presets:['normal','hard'],settings:{}});
const feed={owner:true,rooms:[],games:[game('zomboid'),game('palworld')]};
const collection='https://steamcommunity.com/sharedfiles/filedetails/?id=123456789';
const sample={
  items:[
    {workshop:'123',title:'Better skies <img>',url:'javascript:bad()',ids:['Clouds41','Clouds42','SkyLib'],
      maps:['Sky Town','Rain City'],warnings:['Check dependencies.']},
    {workshop:'456',title:'Streets',ids:['bad|separator'],maps:[],warnings:['<iframe>']}
  ],warnings:['Mixed versions. Confirm Build 42 compatibility.']
};
let later;
const calls=[];
async function api(path,body) {
  calls.push({path,body});
  if(path==='/api/dedicated' && !body) return feed;
  if(path!=='/api/steam-workshop') throw Error('Unexpected action.');
  if(body.input==='78') return new Promise(resolve=>later=()=>resolve(sample));
  if(body.input==='99') return {...sample,items:[{...sample.items[0],workshop:'bad'}]};
  if(body.input!==collection && body.input!=='123') throw Error('Paste a Workshop ID.');
  return sample;
}
"""

CHECK = r"""
(async()=>{
  const assert=(ok,why)=>{if(!ok)throw Error(why)};
  const flush=async()=>{for(let i=0;i<20;i++)await Promise.resolve()};
  const click=async id=>{$(id).click();await flush()};
  const type=(el,value)=>{el.value=value;el.dispatchEvent(new Event('input',{bubbles:true}))};
  const fits=()=>assert(document.documentElement.scrollWidth<=innerWidth,'overflow');
  const show=async id=>{dedicatedPanel.show(id);await flush()};
  const fields=$('dsSteamInput'),apply=$('dsSteamApply'),list=$('dsSteamList'),draft=$('dsMods'),error=$('dsSteamError');
  const review=async input=>{type(fields,input);await click('dsSteamReview')};
  const picks=()=>list.querySelectorAll('input[type=checkbox]');
  await show('zomboid');
  $('dsWorkshop').open=true;
  assert(!$('dsSteam').hidden && !$('dsWorkshop').hidden,'owner tools');
  assert($('dsSteam').querySelector('a').href==='https://steamcommunity.com/workshop/browse/?appid=108600','browser link');
  type(draft,'789 | Original | My map');
  $('dsPreset').value='hard';
  await review('bad');
  assert(error.textContent.includes('Workshop ID') && !list.children.length,'invalid input');
  await review('99');
  assert(error.textContent.includes('invalid Workshop') && !list.children.length,'bad response');
  await review('78');
  type(fields,collection);
  later();
  await flush();
  assert(!$('dsSteamReview').disabled && $('dsSteamResults').hidden,'discard delayed review');
  const enter=new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true});
  assert(!fields.dispatchEvent(enter),'review Enter intercepted');
  await flush();
  assert(calls.at(-1).body.input===collection && Object.keys(calls.at(-1).body).length===1,'review only');
  assert(list.children.length===2 && picks().length===5 && apply.disabled && !list.querySelector('input:checked'),'all opt in');
  assert(!list.querySelector('img,iframe') && list.querySelector('a').href.startsWith('https://steamcommunity.com/'),'safe titles');
  assert(list.textContent.includes('dependencies') && list.textContent.includes('invalid') &&
    $('dsSteamWarnings').textContent.includes('Build 42'),'warnings');
  assert(draft.value==='789 | Original | My map','review preserves draft');
  fits();
  picks()[1].click();
  picks()[2].click();
  picks()[4].click();
  type(list.querySelector('.steamMap'),'Sky Town');
  type(list.querySelector('.steamId'),'Cannot|Parse');
  await click('dsSteamApply');
  assert(draft.value==='789 | Original | My map' && error.textContent.includes('456'),'atomic validation');
  type(list.querySelector('.steamId'),'Original');
  await click('dsSteamApply');
  assert(error.textContent.includes('different Workshop'),'same ID across different items');
  type(list.querySelector('.steamId'),'Streets');
  await click('dsSteamApply');
  const wanted='789 | Original | My map\n123 | Clouds42 | Sky Town\n123 | SkyLib\n456 | Streets';
  assert(draft.value===wanted && $('dsPreview').textContent.includes('4 Workshop') && $('dsPreset').value==='hard','rows and preset');
  fits();
  await review('123');
  picks()[2].click();
  await click('dsSteamApply');
  assert(error.textContent.includes('already') && draft.value===wanted,'duplicate row');
  await click('dsSteamCancel');
  await click('dsHud');
  await click('dsHud');
  assert(draft.value.endsWith(wanted) && draft.value.split('\n').length===6,'HUD entries preserved once');
  const full=Array.from({length:100},(_,i)=>(1000+i)+' | Mod'+i).join('\n');
  type(draft,full);
  await review('123');
  picks()[1].click();
  await click('dsSteamApply');
  assert(error.textContent.includes('100') && draft.value===full,'100 entries max');
  state.owner=false;
  await click('dsRetry');
  assert($('dsSteam').hidden && !list.children.length,'owner only');
  const n=calls.length;
  await review('123');
  assert(n===calls.length,'no guest requests');
  state.owner=true;
  await click('dsRetry');
  await review('78');
  await show('palworld');
  later();
  await flush();
  assert($('dsWorkshop').hidden && !list.children.length,'stale game');
  assert(!calls.some(c=>c.body?.action),'no server actions');
  await show('zomboid');
  $('dsWorkshop').open=true;
  await review(collection);
  fits();
})().then(()=>report('ok'),err=>report(String(err)+' at '+err.lineNumber));
function report(verdict) {
  const xhr=new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(verdict);
}
"""


class SteamBrowser(unittest.TestCase):
    def page(self):
        source = (WEB / 'host.html').read_text()
        style = source.split('<style>', 1)[1].split('</style>', 1)[0]
        panel = '<section id="dedicated"' + source.split('<section id="dedicated"', 1)[1].split('</section>', 1)[0] + '</section>'
        script = (WEB / 'dedicated.js').read_text()
        html = (f'<!doctype html><style>{style}</style><main id="create" class="settings">{panel}</main>'
                f'<script>{FIXTURE}\n{script}\n{CHECK}</script>')
        return html

    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_steam(self):
        results = queue.Queue()
        page = self.page

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path != '/steam':
                    return self.send_error(404)
                html = page()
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
                                    f'http://127.0.0.1:{server.server_port}/steam'],
                                   env=dict(os.environ, HOME=temporary, TMPDIR=temporary),
                                   timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == "__main__":
    unittest.main()
