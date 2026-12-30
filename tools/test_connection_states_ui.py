"""Relay states and "Test my connection" in Friends & chat, with an in-memory service."""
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
let tick;
window.setInterval=(f,ms)=>{if(ms===4500)tick=f;return 0};
const realNow=Date.now;let skip=0;Date.now=()=>realNow()+skip;
(async () => {
 const phone=location.search==='?phone';
 const assert=(ok,why)=>{if(!ok)throw Error(why)};
 const flush=async()=>{for(let n=0;n<20;++n)await Promise.resolve()};
 const $=id=>document.getElementById(id);
 const room={Game:'Minecraft',Version:'1.20.1',Pack:'Vanilla',Loader:'vanilla',Address:'127.0.0.1:25565',Session:'s',Relay:true};
 const invite=(ID,more={})=>({ID,Room:room,From:'host',To:'guest',Accepted:true,Recipient:'pc',Until:1,...more});
 const signedOut={};
 let state=signedOut,down='',answer='signedout';
 const ops=[];
 const rpc=async q=>{
  ops.push(q.Op);
  if(q.Op==='testConnection'){if(answer==='throw')throw 'Broken';return {Connection:answer}}
  if(q.Op==='matches')return {Profiles:[{ID:'mine',Version:'1.20.1',Loader:'vanilla'}]};
  if(down)throw down;
  return structuredClone(state);
 };
 startCommunity(rpc,phone?{copy(){},save(){},state(){}}:null);
 await flush();
 const poll=async()=>{tick();await flush()};
 if(phone){
  assert($('testArea').hidden,'phone test');
  state={Me:{Name:'guest',Avatar:'x'},Invites:[invite('a')],Links:{a:'ready'}};
  await poll();
  assert(!$('liveInvites').textContent.includes('Connected'),'phone status');
  return;
 }
 const help=$('testConnection').closest('details');
 assert(!help.closest('#welcome')&&!help.closest('#signedIn'),'reachable signed in or out');
 help.open=true;
 const results={
  signedout:'Game Harbor is reachable. Sign in and test again.',
  ok:'Game Harbor is reachable. There’s room right now. Try joining.',
  backup:'Game Harbor is reachable using the backup connection. Try joining.',
  busy:'Game Harbor is busy. Try again in a minute.',
  month:'The monthly play limit has been reached. Try again next month.',
  unreachable:'Can’t reach Game Harbor. Check your internet connection and try again.',
  identity:'Game Harbor couldn’t verify the connection. Check the date and time on this PC and try again.',
  unknown:'Game Harbor is reachable. Try joining to check whether there’s room.',
  home:'Your community is reachable. Try joining.',
  homedown:'Can’t reach your community. Check that Game Harbor is open on its host’s PC.',
  throw:'Broken'
 };
 for(const code in results){
  answer=code;$('testConnection').click();
  assert($('testResult').textContent==='Checking your connection…'&&$('testConnection').disabled,'checking');
  await flush();
  assert($('testResult').textContent===results[code]&&!$('testConnection').disabled,code+' '+$('testResult').textContent);
 }
 assert(ops.filter(o=>o!=='testConnection').join()==='poll','a test caused another request');

 state={Me:{Name:'guest',Avatar:'x'},Invites:[
  invite('a'),invite('mine',{From:'guest',To:'pal',Recipient:'',Source:'pc'}),invite('new',{Accepted:false}),
  invite('lan',{Room:{...room,Relay:false}}),invite('elsewhere',{Recipient:'',Room:{...room,Address:''}})],Links:{a:'waiting',mine:'waiting'}};
 await poll();
 document.querySelectorAll('#socialTabs button')[2].click();
 const card=n=>$('liveInvites').children[n];
 const shown=n=>[...card(n).querySelectorAll('[role=status]')].filter(e=>e.offsetParent&&e.textContent).map(e=>e.textContent).join('|');
 const find=(n,label)=>[...card(n).querySelectorAll('button')].find(b=>b.textContent===label&&b.offsetParent);
 const usable=()=>assert(find(0,'Copy join details'),'join details gone');
 assert(shown(0)==='Open the game and join using the details below. Keep Game Harbor open.','waiting '+shown(0));
 assert(shown(1)==='Waiting for your friend to join. Keep the server and Game Harbor open.','host waiting');
 state.Links={a:'failed',mine:'failed'};await poll();
 assert(shown(1)==='The game connection failed. Check the server in My servers, then ask your friend to try again.','host failed');
 assert(!shown(2)&&!shown(3)&&!shown(4),'status on an invite without a link');
 usable();
 // An open profile picker survives every state change.
 find(0,'Play in Prism').click();await flush();
 const picker=card(0).querySelector('select');
 assert(picker,'picker');
 const guest={
  connecting:'Connecting through Game Harbor…',ready:'Connected through Game Harbor. Check your game to finish joining.',busy:results.busy,month:results.month,
  unreachable:results.unreachable,offline:'The server isn’t responding. Ask your friend to check that it’s running.',
  ended:'This invitation has ended. Ask your friend for a new one.',denied:results.identity,
  failed:'The game connection failed. Ask your friend to check the server, then try joining again.'
 };
 for(const code in guest){
  state.Links={a:code,mine:code};await poll();
  assert(shown(0)===guest[code],code+' '+shown(0));
  assert(!!find(0,'Test my connection')===['busy','month','unreachable','offline','failed','denied'].includes(code),'test button '+code);
  assert(picker.isConnected,'picker closed by '+code);usable();
 }
 state.Links={a:'offline',mine:'offline'};await poll();
 assert(shown(1)==='Your server isn’t responding. Check that it’s running in My servers.','host '+shown(1));
 answer='ok';find(0,'Test my connection').click();await flush();
 assert(shown(0).endsWith('|Your connection works. Wait for your friend to start the server.'),'result beside the invite');
 await poll();
 assert(shown(0).endsWith('|Your connection works. Wait for your friend to start the server.'),'an unchanged poll cleared the result');
 answer='backup';find(1,'Test my connection').click();await flush();
 assert(shown(1).endsWith('|Your connection works. Check your server in My servers.'),'host offline');
 assert(document.documentElement.scrollWidth<=innerWidth,'overflow');
 if(location.search==='?look')return;
 // Never leave "Connected" standing when it can no longer be checked.
 state.Links={a:'ready',mine:'ready'};await poll();
 assert(shown(0)===guest.ready&&shown(1)==='Connected through Game Harbor. Check the server’s player list to see whether your friend has joined.','ready '+shown(1));
 down=results.unreachable;await poll();
 assert($('socialAlert').textContent===down&&!shown(0)&&!shown(1)&&find(0,'Test my connection'),'stale '+shown(0));
 down='';skip=13000;await poll();
 assert(shown(0)===guest.ready&&!$('socialAlert').textContent&&picker.isConnected,'recovered');
 state=signedOut;await poll();
 assert(!$('liveInvites').children.length,'signed out');
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(value);
}
"""


class ConnectionStates(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_states(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.split('?')[0] != '/friends':
                    return self.send_error(404)
                html = ('<!doctype html><body style="background:#161a30"><button id="people"></button>'
                        + (SOCIAL / 'panel.html').read_text(encoding='utf8')
                        + '<script>' + (SOCIAL / 'community.js').read_text(encoding='utf8')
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
        looks = os.environ.get('HARBOR_LOOK')
        with tempfile.TemporaryDirectory() as temp:
            for query, width in [('', 390), ('', 1220), ('?phone', 390)] + ([('?look', 390), ('?look', 1000)] if looks else []):
                with self.subTest(query=query, width=width):
                    shot = Path(looks) / f'look{width}.png' if query == '?look' else Path(temp) / 'test.png'
                    subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temp,
                                    '--screenshot', str(shot), '--window-size', f'{width},1500',
                                    f'http://127.0.0.1:{server.server_port}/friends{query}'],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == '__main__':
    unittest.main()
