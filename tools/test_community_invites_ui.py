"""Exercise the shared Minecraft invitation UI with local-only Prism fixtures."""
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
(async () => {
 const assert=(ok,reason)=>{if(!ok)throw Error(reason)};
 const flush=async()=>{for(let n=0;n<10;++n)await Promise.resolve()};
 const room={Game:'Minecraft',Version:'1.20.1',Pack:'Custom pack',Address:'127.0.0.1:25565',Session:'legacy'};
 const invite=(ID,changes,Accepted=true)=>({ID,Room:{...room,...changes},From:'host',To:'guest',Accepted,Recipient:true});
 const pin='GP1.'+'a'.repeat(16)+'.'+'b'.repeat(16)+'.'+'c'.repeat(24);
 const forge={Loader:'forge',LoaderVersion:'47.2.17'};
 const state={Me:{Name:'guest',Avatar:'x'},Invites:[
  invite('manual',forge,false),invite('legacy',{}),invite('vanilla',{Pack:'Vanilla'}),
  invite('published',{Session:pin},false),invite('pending',{Session:pin}),
  invite('pz',{Game:'Project Zomboid',World:'Safe house',Pack:'Steam Workshop',Workshop:'123,456',Address:'127.0.0.1:16261'}),
  invite('val',{Game:'Valheim',World:'Forest',Requirements:'Use Builder',Address:'Join code 123456'}),
  invite('terr',{Game:'Terraria',World:'Moon',Address:'127.0.0.1:7777'}),
  invite('pal',{Game:'Palworld',World:'Island',Address:'127.0.0.1:8211'}),
  invite('busy',{Game:'Palworld',World:'Guest',Address:'',Relay:true}),
  invite('crazy',{Version:'1.16.5',Pack:'Crazy Craft',Session:pin})
 ]};
 state.JoinProblems={busy:'Game port busy.'};
 const received={ID:'right',Version:room.Version,...forge,VerifiedRelease:true};
 const profiles=[received,{...received,ID:'manual',VerifiedRelease:false},
  {...received,ID:'fabric',Loader:'fabric'},{...received,ID:'wrong',LoaderVersion:'47.2.18'},
  {...received,ID:'old',Version:'1.19'},{ID:'plain',Version:room.Version,Loader:'vanilla'}];
 const actions=[];
 startCommunity(async request=>{
  actions.push(request.Op);
  if(request.Op==='checkSteam')return {SteamStatus:'Found 1 of 2 Workshop folders.'};
  if(request.Op==='matches')return {Profiles:profiles};
  if(request.Op==='join')state.Invites.find(i=>i.ID===request.ID).Accepted=true;
  if(request.Op==='reviewPack')state.PackJob=request.ID==='crazy'
   ?{ID:'crazy',State:'manual',Note:'Import the original Crazy Craft release into Prism Launcher.',
     ManualURL:'https://modrinth.com/modpack/XwZZEnUI/version/3GU7BA0G'}
   :{ID:request.ID,State:'review',...forge,Total:4,Bytes:128,Title:'Release',Version:'1'};
  return structuredClone(state);
 });
 await flush();
 document.querySelectorAll('#socialTabs button')[2].click();
 const card=n=>document.querySelector('#liveInvites').children[n];
 const button=(n,title)=>[...card(n).querySelectorAll('button')].find(b=>b.textContent===title);
 const click=async(n,title)=>{assert(button(n,title),'Missing '+title);button(n,title).click();await flush()};
 const options=n=>[...card(n).querySelectorAll('option')].map(o=>o.value).join(',');
 assert(card(0).textContent.includes('Manual setup required')&&card(0).textContent.includes('Forge 47.2.17'),'manual warning before acceptance');
 assert(button(5,'Copy IP')&&button(5,'Copy port')&&button(5,'Copy Workshop IDs')&&card(5).textContent.includes('Safe house'),'Workshop details');
 await click(5,'Check this PC');
 assert(card(5).textContent.includes('1 of 2 Workshop folders')&&!actions.includes('openSteamGame'),'local check only');
 assert(button(6,'Copy join code')&&card(6).textContent.includes('Use Builder'),'Crossplay code');
 assert(button(7,'Copy port')&&button(7,'Copy IP')&&button(7,'Open Terraria'),'Terraria');
 assert(button(8,'Copy join details')&&button(8,'Open Palworld'),'Palworld');
 assert(!button(9,'Copy join details')&&!button(9,'Open Palworld')&&card(9).textContent.includes('Game port busy.'),'busy error');
 await click(0,'Accept invite');
 assert(card(0).textContent.includes('No automatic pack')&&!actions.includes('reviewPack'),'manual warning after acceptance');
 await click(0,'Play in Prism');
 assert(options(0)==='right,manual'&&card(0).querySelector('option').text.includes('Forge 47.2.17'),'manual loader filter');
 assert(!button(1,'Play in Prism')&&button(1,'Copy join details')&&card(1).textContent.includes('does not specify'),'legacy custom');
 await click(2,'Play in Prism');
 assert(options(2)==='plain'&&card(2).textContent.includes('Vanilla Minecraft'),'vanilla');
 assert(!button(4,'Play in Prism')&&button(4,'Check matching pack'),'review first');
 await click(3,'Accept & check pack');
 assert(actions.at(-1)==='reviewPack'&&button(3,'Install & join'),'published review');
 profiles.shift();
 await click(3,'Play in Prism');
 assert(!options(3)&&card(3).textContent.includes('No profile from this exact release'),'no receipt');
 profiles.unshift(received);
 await click(3,'Play in Prism');
 assert(options(3)==='right'&&card(3).textContent.includes('files may have changed'),'release receipt and caveat');
 await click(3,'Install & join');
 assert(actions.at(-1)==='installPack','explicit install');
 await click(10,'Check matching pack');
 assert(button(10,'Copy exact Modrinth release link')&&button(10,'Copy join details')
   &&card(10).querySelector('details').open&&!button(10,'Install & join'),'Crazy Craft manual import and direct join');
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(value);
}
"""


class CommunityInvitesBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_invitations(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path.split('?')[0] != '/friends':
                    return self.send_error(404)
                html = ('<!doctype html><button id="people"></button>'
                        + (SOCIAL / 'panel.html').read_text(encoding='utf8')
                        + '<script>' + (SOCIAL / 'community.js').read_text(encoding='utf8')
                        + '</script><script>' + CHECK + '</script>')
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
            for width in (390, 1220):
                with self.subTest(width=width):
                    subprocess.run(['firefox','--headless','--no-remote','--profile',temp,
                                    '--screenshot',str(Path(temp)/'test.png'),
                                    '--window-size',f'{width},1050',
                                    f'http://127.0.0.1:{server.server_port}/friends'],
                                   env=dict(os.environ, HOME=temp, TMPDIR=temp), timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == '__main__':
    unittest.main()
