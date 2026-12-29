"""Offline browser test of the actual modpack UI, with a simulated /api/packs."""
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

try:
    from PIL import Image
except ImportError:
    Image = None

RUNTIME = Path(__file__).resolve().parents[1] / "portable" / "runtime"
FIXTURE = r"""
const calls = [], pack = {project:'pack1234', title:'Harbor Adventures', author:'Sam', loaders:['fabric'], minecraft:['1.21.1','1.21.4']};
const forge = {project:'IiVeusYY', title:'DreamcraftRPG', author:'Sam', loaders:['forge'], minecraft:['1.20.1']};
const profile = {revision:'f'.repeat(64), title:pack.title+' · 2.1.0', state:'ready',
  message:'42 required server mods verified. Optional mods and custom configs are omitted.',
  version:'1.21.4',loader:'Fabric 0.16.10',project:pack.project,release:'ver12345'};
let copied, advance, fail;
Object.defineProperty(navigator,'clipboard',{value:{writeText:async text => copied=text}});
window.fetch = async (url, options) => {
  if (url !== '/api/packs') throw Error('Unexpected network request');
  const data = JSON.parse(options.body || '{}');
  calls.push(data);
  const respond = obj => ({ok:true, json:async () => obj});
  switch(data.action) {
    case undefined:return respond({profiles:[]});
    case 'search':return respond(data.query==='dreamcraft' ? {results:[forge],broadened:true} : {results:[pack]});
    case 'download':return respond({message:'Verified and saved.',filename:'dream.mrpack'});
    case 'versions':
      if(data.project===forge.project) return respond({versions:[{...forge, version:'oGMvaNza', number:'1.0.1',
        type:'release', published:'2026-04-20', environment:'client_only', size:154088960, hostingIssue:'Requires Fabric.'}]});
      return respond({versions:['beta','release'].map((type,i) => ({
      project:pack.project,version:i?profile.release:'beta2345',number:i?'2.1.0':'2.2.0',
      type, published:'2026-09-12', loaders:pack.loaders, size:123456, hostingIssue:'', minecraft:['1.21.1','1.21.4']}))});
    case 'prepare':return respond({job:'active'});
    case 'status':
      if(fail) return respond({state:'failed',message:'Try a different release.'});
      return respond(advance?profile:{state:'preparing',message:'Checking files…',title:pack.title});
    case 'start':return respond({status:'starting',message:'Starting a new world.'});
    default:throw Error('Unexpected action');
  }
};
const delay = window.setTimeout;
window.setTimeout = (fn,ms) => { if(ms===1200) advance=fn; else return delay(fn,ms); };
"""
CHECK = r"""
(async()=>{
  const el = id => document.getElementById(id);
  const assert = condition => { if (!condition) throw Error('Unexpected UI state'); };
  const flush = async () => { for(let i=0;i<25;i++) await Promise.resolve(); };
  const fits = () => assert(document.documentElement.scrollWidth <= innerWidth+1);
  const click = async button => {button.click();await flush();fits();};
  await flush();
  fits();
  assert(!el('filterGame').value && !el('filterLoader').value && !el('filterLoader').closest('details').open);
  el('query').value='dreamcraft';
  el('filterGame').value='26.3';
  el('filterLoader').value='fabric';
  await click(el('find'));
  assert(calls.at(-1).minecraft==='26.3' && calls.at(-1).loader==='fabric');
  assert(el('results').textContent.includes('Showing all versions') && el('results').textContent.includes('Forge'));
  await click(el('results').querySelector('button'));
  assert(el('prepare').hidden && !el('download').hidden && el('published').textContent.includes('1.20.1'));
  assert(el('official').href==='https://modrinth.com/modpack/IiVeusYY/versions');
  await click(el('download'));
  assert(calls.at(-1).version==='oGMvaNza' && el('status').textContent.includes('dream.mrpack'));
  assert(!calls.find(call=>call.action==='prepare'));
  await click(el('back'));
  el('search').reset();
  await click(el('find'));
  assert(calls.at(-1).minecraft==='' && calls.at(-1).loader==='');
  await click(el('results').querySelector('button'));
  assert(document.querySelectorAll('#releasePanel select').length === 1 && el('release').value===profile.release);
  assert(el('published').textContent.includes('1.21.1') && el('download').hidden && !el('prepare').hidden);
  fail=true;
  await click(el('prepare'));
  assert(el('error').textContent.includes('different release') && !el('prepare').disabled);
  fail=false;
  await click(el('prepare'));
  assert(!el('working').hidden && el('status').textContent.includes('Checking files'));
  const prep = calls.find(call=>call.action==='prepare');
  assert(prep.version===profile.release && prep.project===pack.project && Object.keys(prep).length===3);
  advance();await flush();fits();
  assert(!el('profile').hidden && el('minecraft').innerText==='1.21.4' && el('loader').innerText===profile.loader);
  assert(el('configure').getAttribute('href')==='/harbor#configure='+profile.revision);
  assert(el('online').getAttribute('href')==='/harbor#play-now='+profile.revision);
  await click(el('copy'));
  assert(copied.includes('https://modrinth.com/modpack/pack1234/version/ver12345') &&
         copied.includes('1.21.4') && !copied.includes('1.21.1') && !copied.includes(profile.revision));
  navigator.clipboard.writeText = async () => { throw Error('clipboard disabled'); };
  await click(el('copy'));
  assert(!el('manual').hidden && el('manual').value === copied);
  assert(!calls.find(call=>call.action==='start'));
  await click(el('start'));
  assert(calls.at(-1).action==='start' && calls.at(-1).revision===profile.revision && !el('started').hidden);
  await click(el('back'));
  await click(el('profiles').querySelector('button'));
  // A test-only marker confirms all async assertions completed before Firefox captured the page.
  const pass = document.createElement('div');
  pass.style.cssText='position:fixed;inset:0 auto auto 0;width:6px;height:6px;background:#00ff00';
  document.body.append(pass);
})();
"""


def fixture(check=CHECK):
    page = (RUNTIME / "web/packs.html").read_text()
    art = (RUNTIME / "preview/art.js").read_text()
    page = page.replace('<script src="/art.js"></script>',f'<script>{art}\n{FIXTURE}</script>')
    page = page.replace('<head>', '''<head><meta http-equiv="Content-Security-Policy"
        content="default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data:">''')
    return page.replace("</body>",f"<script>{check}</script></body>")


@unittest.skipUnless(shutil.which("firefox") and Image, "Firefox and Pillow required")
class Browser(unittest.TestCase):
    def test_pack_first(self):
        with tempfile.TemporaryDirectory(dir=RUNTIME.parents[1]) as temp:
            root = Path(temp)
            page, image = root / "packs.html", root / "page.png"
            page.write_text(fixture())
            for width in (390,1220):
                with self.subTest(width=width):
                    subprocess.run(["firefox","--headless","--no-remote","--profile",temp,
                                    "--screenshot",str(image),"--window-size",f"{width},1024",page.as_uri()],
                                   env=dict(os.environ,HOME=temp,TMPDIR=temp), timeout=30,check=True)
                    with Image.open(image) as shot:
                        self.assertEqual(shot.getpixel((2,2))[:3],(0,255,0))


if __name__ == "__main__":
    unittest.main()
