"""Loopback Firefox checks for World Story. All example worlds and players are fixtures."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

PAGE = Path(__file__).resolve().parents[1] / 'portable/runtime/web/story.html'
MOCK = r"""
const scenario = location.search;
const A='a'.repeat(32), B='b'.repeat(32), C='c'.repeat(32);
const worlds=[{id:A,name:'Pine Cove',version:'26.3',shared:true,pending:1},
              {id:B,name:'<img src=fake>'+'X'.repeat(95),version:'1.21.4',shared:false}];
const memory = {kind:'memory',id:C,caption:'<img src=fake> First campfire!',at:1831923200,
                author:'Morgan',mine:false,photo:'',visibility:'pending'};
const session = {kind:'session',id:B,at:1831915400,ended:1831920800,seconds:5400,
  players:3,peak:2,names:['Sam','Morgan','Jamie'],partial:false,live:false,saved:true,version:'26.3',
  milestones:[{title:'Stone Age',player:'Jamie'},{title:'Getting an Upgrade',player:'Morgan'}],milestoneCount:2};
const stats = {sessions:7,seconds:29010,peak:3,milestones:11,partial:false};
const owner=scenario!=='?guest';
const calls=[];
let sharing=true, removed=false, added=false;
function snapshot(b) {
  const selected=b?.world || A;
  const preview=!!b?.preview;
  const host=owner&&!preview;
  const info={...session};
  if (!host) {
    info.milestones=session.milestones.map(({title})=>({title}));
    delete info.names;
  }
  let entries=[info];
  if (!removed && !preview) entries.unshift({...memory,mine:!host});
  if (b?.pending) entries=entries.filter(e=>e.visibility==='pending');
  if (added) entries.unshift({...added});
  if (b?.before) entries=[{...info,id:'d'.repeat(32),at:session.at-86400,ended:session.ended-86400}];
  return {owner:host,me:host?'Host':'Morgan',preview,worlds:host?worlds:[worlds[0]],selected,
    story:{shared:selected===A&&sharing,access:host?['Morgan','Jamie']:undefined,stats,entries,
       pending:host&&!removed&&memory.visibility==='pending'?1:0,next:b?.before||b?.pending?null:7}};
}
window.fetch=async (url, options)=>{
  if (url!=='/api/story') throw Error('Unexpected request');
  const b=options.body && JSON.parse(options.body);
  if (b) calls.push(b);
  if (b?.action==='sharing') sharing=b.allow;
  if (b?.action==='publish') memory.visibility=b.allow?'shared':'pending';
  if (b?.action==='remove') removed=true;
  if (b?.action==='add') added={...memory,caption:b.caption,id:A,mine:true,visibility:b.share?owner?'shared':'pending':'private'};
  if (scenario==='?empty') return {ok:true,json:async()=>({owner,worlds:[],selected:'',story:null})};
  return {ok:true,json:async()=>snapshot(b)};
};
if (scenario==='?guest') history.replaceState(null,'',location.search+'#world='+A);
"""

CHECK = r"""
(async()=>{
  const id=key=>document.getElementById(key);
  const content=()=>document.body.innerText;
  const last=()=>calls.at(-1);
  const assert=(ok,reason)=>{if(!ok)throw Error(reason);};
  const flush=async()=>{for(let i=0;i<36;i++)await Promise.resolve();};
  const modal=()=>id('modal').open;
  const fits=()=>{
    assert(document.documentElement.scrollWidth<=innerWidth,'page overflow');
    if (modal()) assert(id('modal').scrollWidth<=id('modal').clientWidth+1,'modal overflow');
    assert(!id('error').textContent,id('error').textContent);
  };
  const click=async label=>{
    const root=modal()?id('modal'):document;
    const target=Array.from(root.querySelectorAll('button')).find(button=>button.textContent===label||button.getAttribute('aria-label')===label);
    assert(target,'missing '+label);
    target.click();
    await flush();
    fits();
  };
  await flush();
  fits();
  if(scenario==='?empty'){
    assert(content().includes('Your first world')&&id('layout').hidden,'empty state');
    return;
  }
  assert(!document.querySelector('img'),'HTML escaped');
  assert(id('stats').textContent.includes('8h 3m'),'hosted duration');
  if(scenario==='?guest'){
    assert(last().action==='view'&&last().world===A,'direct story link');
    assert(!content().includes('Sharing')&&!content().includes('Jamie'),'guest privacy');
    await click('Add memory');
    id('caption').value=' Evening walk ';
    await click('Send for review');
    assert(modal()&&last().action==='view'&&id('dialogError').textContent,'consent required');
    id('share').checked=true;
    await click('Send for review');
    assert(last().action==='add'&&last().share&&last().caption==='Evening walk','guest submission');
    await click('Delete');
    assert(last().action!=='remove','delete needs approval');
    await click('Delete memory');
    assert(last().action==='remove'&&last().id===A,'guest delete');
    return;
  }
  assert(content().includes('Jamie')&&content().includes('In review'),'host details');
  await click('Sharing');
  await click('Preview as friend');
  assert(last().preview&&content().includes('Exit preview'),'preview');
  assert(!content().includes('Jamie')&&!content().includes('In review')&&!content().includes('Add memory'),'restricted preview');
  await click('Load more');
  assert(last().before===7&&last().preview&&id('more').hidden,'preview paging');
  await click('Exit preview');
  await click('Review (1)');
  assert(last().pending&&!id('feed').textContent.includes('Stone Age'),'review filter');
  await click('Approve memory');
  assert(last().pending,'approval prompt');
  await click('Approve memory');
  assert(last().action==='publish'&&last().id===C&&last().allow,'approve memory');
  await click('Return to review');
  await click('Return to review');
  assert(last().action==='publish'&&!last().allow,'return to review');
  await click('Sharing');
  await click('Stop sharing');
  assert(!last().allow&&last().action==='sharing','disable sharing');
  await click('Sharing');
  await click('Share story');
  assert(last().allow&&last().action==='sharing','enable sharing');
  await click('Add memory');
  assert(!id('share').checked,'private by default');
  await click('Save memory');
  assert(modal()&&id('dialogError').textContent,'reject blank');
  id('caption').value=' The second camp ';
  const source=document.createElement('canvas');
  source.width=1920;source.height=1080;
  source.getContext('2d').fillRect(0,0,900,600);
  const png=Uint8Array.from(atob(source.toDataURL().split(',')[1]),c=>c.charCodeAt(0));
  // Keep decoding deterministic before Firefox's headless screenshot. Canvas encoding is real.
  source.close=()=>{};
  window.createImageBitmap=async()=>source;
  Object.defineProperty(id('photo'),'files',{value:[{type:'image/png',size:png.length,arrayBuffer:async()=>png.buffer}]});
  id('photo').dispatchEvent(new Event('change'));
  await flush();
  assert(document.querySelector('canvas').width===1280,'resize');
  id('zoom').value='200';
  id('zoom').dispatchEvent(new Event('input'));
  assert(document.querySelector('canvas').width===960,'crop');
  fits();
  await click('Save memory');
  assert(!modal()&&last().action==='add'&&!last().share&&last().photo.startsWith('data:image/png;base64,'),'image transfer');
  assert(last().caption==='The second camp'&&last().world===A,'trim caption');
  await click('Sessions');
  assert(!id('feed').textContent.includes('second camp'),'filter sessions');
  await click('Memories');
  assert(!id('feed').textContent.includes('Player details'),'filter memories');
  await click('Choose world');
  id('world').value=B;
  await click('Open story');
  assert(last().world===B&&id('title').textContent===worlds[1].name,'switch world');
  assert(!document.querySelector('img'),'world name escaped');
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
  const xhr=new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(value);
}
"""
class StoryBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_story(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.split('?')[0] != '/story':
                    return self.send_error(404)
                html = PAGE.read_text().replace('<script>', f'<script>{MOCK}</script><script>', 1)
                html = html.replace('</body>', f'<script>{CHECK}</script></body>')
                self.send_response(200)
                self.send_header('Content-Type','text/html; charset=utf-8')
                self.send_header('Content-Security-Policy', "default-src 'self' 'unsafe-inline'; img-src 'self' data:")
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
            for query, width in [('',320), ('?guest',390), ('?empty',320), ('',1220)]:
                with self.subTest(query=query, width=width):
                    subprocess.run(['firefox','--headless','--no-remote','--profile',temp,
                                    '--screenshot',str(Path(temp)/'test.png'),
                                    '--window-size',f'{width},1050',
                                    f'http://127.0.0.1:{server.server_port}/story{query}'],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == '__main__':
    unittest.main()
