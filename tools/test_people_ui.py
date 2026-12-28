"""Exercise Friends with an in-memory API, including narrow screens and explicit handoffs."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

PAGE = Path(__file__).resolve().parents[1] / 'portable/runtime/web/people.html'
MOCK = r"""
const friend = {id:'a',name:'Alex',account:true,trusted:true,visible:false,discord:'',favorites:[],active:true};
const world = {id:'w',name:'Survival · Summer camp',version:'26.3',status:'stopped',canStart:true,
  address:'',message:'Ready to start.',players:[]};
const night = {id:'b'.repeat(32),label:'Saturday Minecraft',starts:1900000000,status:'scheduled'};
const link = 'http://10.1.2.3:8798/friends#join='+'z'.repeat(43);
const scenario = location.search, calls = [];
let copied = '';
const data = {owner:true,remote:false,discordEnabled:false,discordUrl:'',me:{name:'Host'},invited:false,night,
  people:[friend,{...friend,name:'<img src=fake>'+'W'.repeat(20),id:'c',trusted:false,account:false}],
  worlds:[world]};
Object.defineProperty(navigator,'clipboard',{value:{writeText:async s => copied=s}});
window.fetch = async (path, options) => {
  if (path!=='/api/people') throw Error(path);
  let payload = data;
  if (options.body) {
    const b = JSON.parse(options.body);
    calls.push(b);
    payload={ok:true};
    if (b.action==='invite') payload={link};
    if (b.action==='accept') data.me={...friend,account:false,trusted:false};
    if (b.action==='save') data.me={...friend};
    if (b.action==='start') Object.assign(world,{canStart:false,status:'running',address:'10.1.2.3:25565'});
    if (b.action==='move') payload={name:'Alex',code:'001234',url:link.replace('join=', 'connect=')};
    if (b.action==='confirm') data.confirmation=null;
    if (b.action==='bridge') data.me={...friend};
    if (b.action==='grant') world.players=b.allow?[b.id]:[];
    if (b.action==='label') Object.assign(world,{label:b.name,name:b.name||'Survival'});
  }
  return {ok:true,json:async()=>payload};
};
if (scenario==='?accept'||location.search==='?bridge') {
  data.me=null;
  data.owner=false;
  history.replaceState(null,'',location.search+'#'+(location.search==='?bridge'?'connect':'join')+'='+'z'.repeat(43));
}
if (scenario==='?discord') {
  Object.assign(data,{owner:false,remote:true,me:friend,night:null,
    confirmation:{link:true,name:'discord.example',confirmation:'fixture'}});
}
"""
CHECK = r"""
(async () => {
  const byId = id => document.getElementById(id);
  const assert = (ok, why) => { if (!ok) throw Error(why); };
  const flush = async () => {for(let n=0;n<24;n++)await Promise.resolve();};
  const last = () => calls.at(-1);
  const fits = () => {
    assert(!byId('dialogError').textContent && !byId('error').textContent, byId('dialogError').textContent+byId('error').textContent);
    assert(document.documentElement.scrollWidth<=innerWidth,'page overflow');
    if (byId('modal').open) assert(byId('modal').scrollWidth<=byId('modal').clientWidth+1,'modal overflow');
  };
  const click = async (label) => {
    const root = byId('modal').open ? byId('modal') : document;
    const b = Array.from(root.querySelectorAll('button')).find(b=>b.textContent===label || b.getAttribute('aria-label')===label);
    assert(b,'button missing '+label);
    b.click();
    await flush();
    fits();
  };
  await flush();
  fits();
  if (scenario==='?bridge') {
    assert(!location.hash && !calls.length,'no automatic transfer');
    byId('code').value='001234';
    await click('Continue');
    assert(last().action==='bridge' && last().code==='001234','leading zeroes');
  } else if (scenario==='?accept') {
    assert(!location.hash && !calls.length,'no automatic guest pairing');
    await click('Accept invite');
    assert(last().action==='accept' && last().token==='z'.repeat(43),'redeem');
    await click('Save account');
    assert(last().action==='accept','explicit consent');
    data.invited=true;
    await click('Save account');
    assert(last().action==='save','profile upgrade');
    assert(document.querySelector('#tonight a').getAttribute('href')==='/play#night='+night.id,'correct RSVP');
    await click('Your account');
    await click('Switch devices');
    await click('Copy private link');
    assert(last().action==='move' && copied===link.replace('join=', 'connect=') && !copied.includes('001234'),'separate code');
    await click('Close');
    await click('Add to favourites · '+world.name);
    assert(last().action==='favorite' && last().world==='w' && last().allow,'favourite');
    await click('Start world');
    assert(last().action==='start' && last().world==='w','launch');
    await click('Copy address');
    assert(copied===world.address,'copy game address');
  } else if (scenario==='?discord') {
    assert(byId('back').hidden && !byId('panels').childElementCount,'remote portal isolation');
    assert(document.body.textContent.includes('discord.example') && byId('lead').textContent.includes('Alex'),'link names');
    assert(!calls.length,'no automatic linking');
    await click('Link accounts');
    assert(last().action==='confirm' && last().confirmation==='fixture','confirm identity');
  } else {
    assert(!document.querySelector('img'),'untrusted text');
    await click('Invite a friend');
    byId('guestName').value='Morgan';
    await click('Create invite');
    assert(last().action==='invite' && last().name==='Morgan','invite name');
    await click('Copy for Discord');
    assert(copied.endsWith(link) && !copied.includes(location.host),'copy pairing link only');
    await click('Close');
    await click('Invite Alex to Game Night');
    await click('Send invite');
    assert(last().night===night.id && last().id==='a','notify by ID');
    await click('Name world');
    byId('worldLabel').value=' Island ';
    await click('Save name');
    assert(last().action==='label' && last().world==='w' && last().name==='Island','set label');
    await click('Rename');
    assert(byId('worldLabel').value==='Island','preload existing name');
    byId('worldLabel').value='';
    await click('Save name');
    assert(last().action==='label' && last().name==='','clear label');
    Object.assign(world,{status:'running',canStart:false});
    await click('Refresh');
    await click('Choose players');
    await click('Allow Alex');
    assert(last().action==='label','must confirm permission');
    await click('Allow starts');
    assert(last().world==='w' && last().id==='a' && last().allow,'grant');
    Object.assign(world,{status:'unavailable',message:'Check this save.'});
    data.people[1].trusted=true;
    await click('Refresh');
    await click('Review access');
    assert(!byId('contents').textContent.includes('Allow'),'no new grants for unavailable worlds');
    await click('Remove Alex');
    await click('Remove permission');
    assert(last().world==='w' && last().id==='a' && !last().allow,'withdraw permission for unavailable save');
    await click('Manage Alex');
    await click('Remove trust');
    await click('Remove trust');
    assert(last().action==='trust' && !last().allow,'revoke trust');
  }
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(value);
}
"""


class FriendsBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_people(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.split('?')[0] != '/friends':
                    return self.send_error(404)
                html = PAGE.read_text().replace('<script>', f'<script>{MOCK}</script><script>', 1)
                html = html.replace('</body>', f'<script>{CHECK}</script></body>')
                self.send_response(200)
                self.send_header('Content-Type','text/html; charset=utf-8')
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
            for query, width in [('', 320), ('?accept', 390), ('?bridge', 320), ('?discord', 1220)]:
                with self.subTest(query=query, width=width):
                    subprocess.run(['firefox','--headless','--no-remote','--profile',temp,
                                    '--screenshot',str(Path(temp)/'test.png'),
                                    '--window-size',f'{width},1050',
                                    f'http://127.0.0.1:{server.server_port}/friends{query}'],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == '__main__':
    unittest.main()
