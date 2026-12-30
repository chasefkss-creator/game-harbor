"""Failed invitations, retry, and launch versus joined in Friends & chat, with an in-memory service."""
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
let asked='',agree=true;window.confirm=text=>{asked=text;return agree};
(async () => {
 const assert=(ok,why)=>{if(!ok)throw Error(why)};
 const flush=async()=>{for(let n=0;n<20;++n)await Promise.resolve()};
 const $=id=>document.getElementById(id);
 const room={Game:'Minecraft',Version:'1.20.1',Pack:'Vanilla',Loader:'vanilla',Address:'127.0.0.1:25565',Session:'s'};
 const relay={...room,Relay:true};
 const invite=(ID,more={})=>({ID,Room:relay,From:'pal',To:'guest',Accepted:false,Recipient:'',Until:1,...more});
 const sent=(more={})=>invite('sent',{From:'guest',To:'pal',Source:'pc',...more});
 const state={Me:{Name:'guest',Avatar:'x'},Friends:[{Name:'pal',Online:true,Avatar:'y',Minecraft:'Pal_1'}],Rooms:[room],Invites:[]};
 const requests=[];let fail='',down='',effect=()=>{};
 startCommunity(async q=>{
  requests.push(q);
  if(q.Op==='poll'){if(down)throw down}
  else{effect(q);if(fail)throw fail}
  return structuredClone(state);
 });
 await flush();
 const poll=async()=>{tick();await flush()};
 const text=id=>$(id).textContent;
 const find=(id,label)=>[...$(id).querySelectorAll('button')].find(b=>b.textContent===label&&b.offsetParent);
 const press=async(id,label)=>{const b=find(id,label);assert(b,'missing '+label);b.click();await flush()};
 const last=Op=>requests.filter(q=>q.Op===Op).at(-1);
 const count=Op=>requests.filter(q=>q.Op===Op).length;

 assert($('friendsActions').offsetWidth,'actions on desktop');
 $('paired').hidden=true;
 assert(!$('friendsActions').offsetWidth,'friend actions hidden on other tools');
 $('paired').hidden=false;
 state.Incoming=['first'];await poll();$('requestsToggle').click();
 assert(!$('requests').hidden&&text('requests').includes('first'),'first account requests');
 state.Alternate=true;state.Incoming=['second'];await poll();
 assert($('requests').hidden&&!text('requests').includes('first')&&text('requests').includes('second'),'switch resets request list');
 state.Alternate=false;state.Incoming=[];await poll();

 // Sending fails. The reason and the retry outlive the next update.
 fail='Can’t reach Game Harbor. Check your internet connection and try again.';
 await press('roster','Invite');
 await press('roster','Invite to Minecraft');
 assert(text('roster').includes(fail)&&text('roster').includes('Nothing was sent'),'reason beside the friend');
 await poll();
 assert(!text('socialAlert')&&text('roster').includes(fail)&&find('roster','Try again'),'reason vanished');
 assert(count('invite')===1,'retried without being asked');
 // A retry asks again, shows the current name and keeps the chosen route.
 state.Friends[0].Minecraft='Pal_2';await poll();
 agree=false;await press('roster','Try again');
 assert(count('invite')===1&&asked.includes('Pal_2'),'retry skipped the confirmation');
 agree=true;fail='';effect=()=>state.Invites=[sent()];
 await press('roster','Try again');
 assert(last('invite').Room.Relay===true&&last('invite').Room.Session==='s'&&last('invite').Minecraft==='Pal_2','retry request');
 assert(!text('roster').includes('Invitation problem')&&text('socialStatus')==='Invitation sent.','sent');

 // The answer is lost, but the invitation arrived.
 state.Invites=[];await poll();
 fail='Community connection interrupted.';
 await press('roster','Same Wi-Fi or Ethernet');
 assert(text('roster').includes('may already have worked')&&!text('socialStatus'),'claimed an outcome');
 await poll();
 assert(!text('roster').includes('Invitation problem')&&text('socialStatus')==='Invitation sent.','not settled');

 // An older invitation is in the way. Trying again can't help.
 state.Invites=[sent({Room:{...relay,Session:'old'}})];await poll();
 effect=()=>{};fail='Close your existing invite first.';
 await press('roster','Invite to Minecraft');
 assert(!find('roster','Try again')&&text('roster').includes('already have an open Minecraft invitation'),'existing');
 await press('roster','Show invitation');
 assert(!$('invitesPage').hidden&&$('friendsPage').hidden,'show invitation');
 $('socialTabs').children[0].click();
 await press('roster','Dismiss');
 assert(!text('roster').includes('Invitation problem'),'dismiss');
 fail='Start this game before inviting a friend.';state.Invites=[];await poll();
 await press('roster','Invite to Minecraft');
 state.Rooms=[];await poll();
 assert(text('roster').includes('no longer running')&&!find('roster','Try again'),'server stopped');

 // Accepting fails, then works.
 $('socialTabs').children[2].click();
 state.Invites=[invite('a')];await poll();
 fail='Game relay full. Leave this invitation open and try again later.';
 await press('liveInvites','Accept invite');await poll();
 assert(text('liveInvites').includes(fail)&&text('liveInvites').includes('stays open')&&!find('liveInvites','Accept invite'),'accept problem');
 fail='';effect=()=>{state.Invites=[invite('a',{Accepted:true,Recipient:'pc'})];state.Links={a:'waiting'}};
 await press('liveInvites','Try accepting again');
 assert(last('join').ID==='a'&&!text('liveInvites').includes('Game relay full'),'accepted');

 // Launching is not joining, and neither is a connection.
 const status=n=>[...$('liveInvites').children[n].querySelectorAll('[role=status]')].filter(e=>e.offsetParent&&e.textContent).map(e=>e.textContent).join('|');
 assert(status(0).startsWith('Open the game and join'),'before launch '+status(0));
 state.PrismLaunch={ID:'a',Instance:'Mine',Player:''};await poll();
 assert(status(0).includes('no game is connected right now')&&!status(0).includes('Connected through'),'launch '+status(0));
 state.PrismLaunch.Failed=true;await poll();
 assert(!status(0).includes('no game is connected right now')&&status(0).includes('exited with an error'),'failed launch');
 delete state.PrismLaunch;
 state.Invites.push(sent({Accepted:true}),{...sent({Accepted:true,Room:room}),ID:'direct'});
 state.Links={a:'ready',sent:'ready'};await poll();
 assert(status(0).includes('Check your game to finish joining')&&status(1).includes('player list'),'ready '+status(1));
 assert($('liveInvites').children[2].textContent.includes('Accepted doesn’t mean joined'),'direct invitation');

 // Only the host's own server can say that a friend joined.
 const card=$('liveInvites').children[1];
 state.Joined={sent:'absent',direct:'absent'};await poll();
 assert(status(1).includes('Pal_2 hasn’t been seen in the current player list')&&status(1).includes('server list')&&!status(1).includes('is in the game.'),'absent '+status(1));
 assert(status(2).includes('Pal_2 hasn’t been seen in the current player list')&&!status(2).includes('Accepted doesn’t mean'),'direct absent '+status(2));
 state.Joined={sent:'joined',direct:'joined'};await poll();
 assert(status(1).includes('Connected through Game Harbor.')&&status(1).includes('Your server reports the Minecraft name Pal_2 in the game.')&&!status(1).includes('player list'),'joined '+status(1));
 assert(status(2)==='Your server reports the Minecraft name Pal_2 in the game.','direct joined '+status(2));
 assert(!status(0).includes('server reports'),'guest was told something only the host knows');
 for(const code of ['waiting','offline','month']){
  state.Links={a:'ready',sent:code};await poll();
  assert(status(1)==='Your server reports the Minecraft name Pal_2 in the game.'&&!find('liveInvites','Test my connection'),'joined with relay '+code+' '+status(1));
 }
 state.Joined={sent:'ambiguous'};await poll();assert(status(1).includes('Multiple profiles'),'ambiguous');
 state.Joined={sent:'unnamed'};await poll();
 assert(status(1).includes('Ask pal to add their Minecraft Java name'),'unnamed '+status(1));
 assert(card===$('liveInvites').children[1],'the card was rebuilt');
 state.Joined={sent:'joined'};await poll();
 down='Can’t reach Game Harbor.';await poll();
 assert(!status(1).includes('server reports')&&[...card.querySelectorAll('button')].some(b=>b.textContent==='Refresh status'&&b.offsetParent),'stale join');
 assert(status(2).includes('Game Harbor will try again shortly.'),'direct stale');
 down='';await press('liveInvites','Refresh status');
 assert(status(1).includes('Minecraft name Pal_2 in the game'),'join after refresh');
 delete state.Joined;

 // Internet failures say what to do next, for each side.
 const seen=n=>[...$('liveInvites').children[n].querySelectorAll('p')].filter(e=>e.offsetParent).map(e=>e.textContent).join('|');
 for(const code of ['busy','unreachable','offline','failed','denied']){
  state.Links={a:code,sent:code};await poll();
  assert(seen(0).includes('join again from your game with the same details'),'guest steps '+code);
  assert(seen(1).includes('Game Harbor keeps trying'),'host steps '+code);
 }
 state.Links={a:'month',sent:'month'};await poll();
 assert(seen(0).includes('won’t help')&&seen(1).includes('won’t help')&&!seen(0).includes('join again from'),'month');
 state.Links={a:'waiting',sent:'waiting'};await poll();
 assert(!find('liveInvites','Refresh status')&&!seen(0).includes('won’t help'),'steps outlived the failure');

 // Refresh skips the pause that follows a failed update.
 down='Can’t reach Game Harbor.';await poll();
 assert(!status(0)&&seen(0).includes('last status is hidden'),'stale status');
 down='';const before=count('poll');await poll();
 assert(count('poll')===before,'pause expected');
 await press('liveInvites','Refresh status');
 assert(count('poll')===before+1&&status(0).startsWith('Open the game'),'refresh');

 // A busy local port can be retried in place.
 state.JoinProblems={a:'The game connection is busy on this PC. Close other games and retry.'};
 delete state.Links.a;state.Invites[0].Room={...relay,Address:''};await poll();
 const polls=count('poll');await press('liveInvites','Retry connection');
 assert(count('poll')===polls+1,'port retry');

 // The invitation was withdrawn while accepting it.
 delete state.JoinProblems;state.Invites=[invite('gone')];await poll();
 fail='That action is unavailable. Refresh and try again.';effect=()=>state.Invites=[];
 await press('liveInvites','Accept invite');await poll();
 assert(text('socialStatus').includes('no longer available')&&!text('liveInvites').includes('unavailable'),'withdrawn');
 assert(document.documentElement.scrollWidth<=innerWidth,'overflow');
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(value);
}
"""


class ConnectionAssistant(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_assistant(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path != '/friends':
                    return self.send_error(404)
                html = ('<!doctype html><button id="people"></button>'
                        '<div id="subhead"></div><section id="paired">'
                        + (SOCIAL / 'panel.html').read_text(encoding='utf8') + '</section>'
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
