"""Real dashboard Valheim panels, local profile fixtures, no Steam access."""
import base64
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import io
import json
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest
import zipfile

BASE = Path(__file__).resolve().parents[1]
GALE = BASE/'windows/internal/social/gale.js'
WIN = BASE/'windows/cmd/harbor'
LINUX = BASE/'portable/runtime/web'


def fixtures():
    # Gale's profileName, mods[].version and community use block-style YAML.
    profile = """profileName: '<img> My builder'
mods:
- name: denikson-BepInExPack_Valheim
  version:
    major: 5
    minor: 4
    patch: 2360
  enabled: true
  source: Thunderstore
- name: Azumatt-AzuAreaRepair
  version:
    major: 1
    minor: 1
    patch: 7
  enabled: true
  source: Thunderstore
- name: Azumatt-AzuCraftyBoxes
  version:
    major: 1
    minor: 8
    patch: 19
  enabled: true
  source: Thunderstore
community: valheim
ignoredUpdates: []
ignoredPackageUpdates: []
excludedFiles:
- mods/local/path
"""

    def zipped(body=profile, method=zipfile.ZIP_DEFLATED, path='export.r2x', extra=None):
        out = io.BytesIO()
        with zipfile.ZipFile(out, 'w', compression=method) as z:
            z.writestr(path, body)
            z.writestr("config/sample.cfg", "ignore-this-config")
            if extra:
                z.writestr(extra, profile)
        return out.getvalue()

    corrupt = zipped(method=zipfile.ZIP_STORED).replace(b'patch: 19', b'patch: 18')
    changed = profile.replace('patch: 19', 'patch: 6').replace('2360\n  enabled: true', '2360\n  enabled: false')
    changed = changed.replace('Azumatt-AzuAreaRepair', 'Stranger-AzuAreaRepair')
    false_size = bytearray(zipped('x'*320000))
    false_size[22:26] = (128).to_bytes(4, 'little')
    central = false_size.index(b'PK\x01\x02')
    false_size[central+24:central+28] = (128).to_bytes(4,'little')
    data = dict(false_size=false_size, valid=zipped(), stored=zipped(method=zipfile.ZIP_STORED), bare=profile.encode(),
                changed=changed.encode(), corrupt=corrupt, bad=zipped(path='../export.r2x'),
                duplicate=zipped(extra='EXPORT.R2X'), other=zipped(profile.replace('valheim','wronggame')),
                empty=b'profileName: None\nmods: []\ncommunity: valheim\n',
                huge=zipped('x'*400000), unexpected=zipped(profile.replace('Thunderstore','Hexium')),
                ambiguous=zipped(profile.replace('patch: 7','patch: 7\n    patch: 12')))
    return {k:base64.b64encode(data).decode() for k,data in data.items()}


FIXTURE = r"""
window.onerror=(msg,src,line)=>report(msg+" @ "+line);
const $=id=>document.getElementById(id);
const esc=s=>String(s);
const mountServerControls=()=>()=>{};
const newServerName=base=>base;
let recommended;
const calls=[];
async function call(action,data){
  calls.push(data.ID);
  if(data.ID==='list')return {installed:true,profiles:[]};
  if(data.ID==='status')return {Status:'Stopped'};
  throw Error('unexpected action');
}
const feed={
  owner:true,rooms:[],hosts:[],profiles:[
   {id:'plain',label:'stable · Vanilla',mods:[]},
   {id:'builder',label:'Builders',mods:['Bedtime','AzuAreaRepair','AzuCraftyBoxes']},
   {id:'bedtime',label:'Bedtime',mods:['Bedtime']},
   {id:'unknown',label:'Unknown',mods:['Other']}
  ],
  modCatalog:[
   {id:'builder',name:'Builders',clientPack:'builder',scope:'both',profileId:'builder'},
   {id:'bedtime',name:'Bedtime',scope:'server',profileId:'bedtime'}
  ]
};
async function api(path,body){
  calls.push(path);
  if(path==='/api/valheim'){
    recommended=body;
    return feed;
  }
  throw Error('unexpected action');
}
function report(verdict){
  const xhr=new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(verdict);
}
"""
CHECK = r"""
(async()=>{
  const assert=(ok,why)=>{if(!ok)throw Error(why)};
  if(win) await renderValheim($('valheim')); else {
    valheimPanel.show(true);
    for(let i=0;i<20;i++)await Promise.resolve();
  }
  const choose=key=>{
    const sel=$(win?'vhModPack':'vhProfile');
    sel.value=key;
    sel.onchange();
    assert(sel.value===key,'missing selection');
  };
  choose('builder');
  const panel=document.querySelector('[data-gale]');
  if(!enabled){
    assert(!panel && !$('vhStart').disabled,'server creation without manager');
    if(!win){
      $('vhNetwork').value='crossplay';
      $('vhRecommended').click();
      assert(recommended?.action==='start' && recommended.profile==='plain' && recommended.network==='lan' &&
        !recommended.id && !recommended.host && !recommended.hours,'fresh local vanilla');
    }
    return;
  }
  assert(panel && !panel.open,'collapsed initially');
  panel.open=true;
  const picker=panel.querySelector('input[type=file]');
  const out=panel.querySelector('[role=status]');
  const file=name=>{
    const bytes=Uint8Array.from(atob(fixtures[name]),c=>c.charCodeAt(0));
    const dt=new DataTransfer();
    dt.items.add(new File([bytes],name+'.r2z'));
    picker.files=dt.files;
    return picker.onchange();
  };
  for(const name of ['valid','stored','bare']){
    await file(name);
    assert(out.textContent.includes('Required versions listed and enabled'),name+' '+out.textContent);
    assert(!out.querySelector('img') && !out.textContent.includes('ignore-this-config'),'no markup, no settings');
    assert(out.textContent.includes('Server only · Bedtime 1.1.0'),'scope');
  }
  choose('bedtime');
  assert(out.textContent.includes('No player mods required'),'server-only');
  if(!win){
    choose('unknown');
    assert(out.textContent.includes('mod list is unknown'),'unrecognized server profile');
  }
  choose('builder');
  await file('changed');
  for(const text of ['Missing','Disabled','Changed','1.8.19','1.8.6','unchecked'])
    assert(out.textContent.includes(text),text+' '+out.textContent);
  assert(panel.scrollWidth<=panel.clientWidth+2,'profile comparison overflows');
  const pack=panel.querySelector('select');
  pack.value='vanilla';pack.onchange();
  assert(out.textContent.includes('No player mods required') && $(win?'vhModPack':'vhProfile').value==='builder','compare without changing the host');
  pack.value='builder';pack.onchange();
  await file('unexpected');
  assert(out.textContent.includes('Unknown source'),'provider check');
  await file('empty');
  assert(out.textContent.includes('Check 3 player mods'),'empty list');
  for(const key of ['corrupt','bad','duplicate','other','huge','false_size','ambiguous']){
    await file(key);
    assert(out.textContent.includes('Choose a Valheim profile'),key+' rejected '+out.textContent);
  }
  const first=file('valid');
  await file('changed');await first;
  assert(out.textContent.includes('Missing'),'stale read');
  const last=file('valid');
  panel.querySelectorAll('button')[1].click();
  await last;
  assert(!out.textContent,'cancel');
  assert(calls.every(key=>['status','list','/api/valheim'].includes(key)),'unexpected server request');
})().then(()=>report('ok'),e=>report(String(e)+' @ '+e.lineNumber));
"""

def html(win, enabled=True):
    folder = WIN if win else LINUX
    source = (folder/'host.html').read_text(encoding='utf-8')
    style = source.split('<style>',1)[1].split('</style>',1)[0]
    panel = '<section id="valheim"></section>' if win else (
        '<section id="valheim"'+source.split('<section id="valheim"',1)[1].split(
            '<section id="dedicated"',1)[0]).replace('id="valheim" hidden','id="valheim"')
    return (f'<!doctype html><meta charset="utf-8"><style>{style}</style>'
            f'<main id="create" class="settings">{panel}</main><script>'
            f'const win={json.dumps(win)},enabled={json.dumps(enabled)},fixtures={json.dumps(fixtures())};\n{FIXTURE}\n'
            f'{GALE.read_text(encoding="utf-8") if enabled else ""}\n{(folder/"valheim.js").read_text(encoding="utf-8")}'
            f'\n{CHECK}</script>')


class GaleProfile(unittest.TestCase):
    def test_pins(self):
        src = GALE.read_text(encoding='utf-8')
        for file in [WIN/'valheim_mods_windows.go', LINUX.parent/'valheim_mods.py']:
            data = file.read_text(encoding='utf-8').replace("'",'"').replace(' ','')
            for owner,mod,version in [('denikson','BepInExPack_Valheim','5.4.2360'),
                                      ('AugusDogus','Bedtime','1.1.0'),('Azumatt','AzuAreaRepair','1.1.7'),
                                      ('Azumatt','AzuCraftyBoxes','1.8.19')]:
                self.assertIn(f'"{owner}","{mod}","{version}"',data)
                self.assertIn(f'"{owner}-{mod}","{version}"',src)

    @unittest.skipUnless(shutil.which('firefox'), 'Firefox required')
    def test_browser(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self,*args):
                pass

            def do_GET(self):
                if self.path not in ('/win','/linux','/win-off','/linux-off'):
                    return self.send_error(404)
                body = html(self.path.startswith('/win'),not self.path.endswith('-off'))
                self.send_response(200)
                self.send_header('Content-Type','text/html; charset=utf-8')
                self.send_header('Content-Security-Policy',"default-src 'self' 'unsafe-inline'")
                self.end_headers()
                self.wfile.write(body.encode())

            def do_POST(self):
                if self.path!='/result':
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server=self.enterContext(ThreadingHTTPServer(('127.0.0.1',0),Fixture))
        threading.Thread(target=server.serve_forever,daemon=True).start()
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as work:
            for platform,width in [('win',320),('linux',390),('linux',1280),('win',1280),('linux-off',390),('win-off',390)]:
                with self.subTest(platform=platform,width=width):
                    # A screenshot-only process may quit before the browser finishes
                    # decompressing the final fixture. Wait for the page's own verdict.
                    with subprocess.Popen(['firefox','--headless','--no-remote','--profile',work,
                                           '--width',str(width),'--height','930',
                                           f'http://127.0.0.1:{server.server_port}/{platform}'],
                                          stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,
                                          env=dict(os.environ,HOME=work,TMPDIR=work)) as process:
                        try:
                            self.assertEqual(results.get(timeout=12),'ok')
                        finally:
                            process.terminate()
                            try:
                                process.wait(timeout=5)
                            except subprocess.TimeoutExpired:
                                process.kill()


if __name__=='__main__':
    unittest.main()
