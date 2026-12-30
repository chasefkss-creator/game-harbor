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
 state.Rooms=[{...room,Version:'1.16.5',Loader:'forge',LoaderVersion:'36.2.39',Pack:'Crazy Craft'}];
 state.Rooms.push({Game:'Valheim',Session:'vh',Address:'Join code 123456'});
 state.GuestGames=['Terraria','Palworld','Project Zomboid'].map((Game,i)=>({Game,Session:'g'+i,Address:'192.168.1.5:9999'}));
 state.LANEnabled=true;
 state.MinecraftSharing=true;state.ShareSession=room.Session;
 state.GuestUntil=Date.now()/1000+7200;
 state.GuestPackURL='https://modrinth.com/modpack/XwZZEnUI/version/3GU7BA0G';
 window.confirm=()=>true;
 state.JoinProblems={busy:'Game port busy.'};
 const received={ID:'right',Version:room.Version,...forge,VerifiedRelease:true};
 const profiles=[received,{...received,ID:'manual',VerifiedRelease:false},
  {...received,ID:'fabric',Loader:'fabric'},{...received,ID:'wrong',LoaderVersion:'47.2.18'},
  {...received,ID:'old',Version:'1.19'},{ID:'plain',Version:room.Version,Loader:'vanilla'}];
 let custom=null,asked='';
 const servers=[
  {PID:8,Process:'FactoryServer',Game:'Satisfactory',Same:true,Ports:[{Proto:'tcp',Port:7777,Hint:true},{Proto:'udp',Port:7777,Hint:true},
   {Proto:'tcp',Port:8888,Hint:true},{Proto:'udp',Port:9000},{Proto:'udp',Port:9001},{Proto:'tcp',Port:25575,Refused:'This port is commonly a game’s admin controls.'}]},
  {PID:0,Ports:[{Proto:'udp',Port:19132}]},
  {PID:9,Process:'<img src=x onerror=alert(1)>',Ports:[{Proto:'tcp',Port:5000}]},
  {PID:10,Process:'postgres',Ports:[{Proto:'tcp',Port:5432,Refused:'This port is commonly a database.'}]}];
 const actions=[];let last;
 const ui=startCommunity(async request=>{
  actions.push(request.Op);last=request;
  if(request.Op==='claimName')state.PermanentAddress=request.Name+'.play.example.org';
  if(request.Op==='releaseName')state.PermanentAddress='';
  if(request.Op==='claimPort')state.PermanentPort='192.0.2.1:32000';
  if(request.Op==='releasePort')state.PermanentPort='';
  if(['shareMinecraft','sharePublicMinecraft'].includes(request.Op)&&request.Room.Session===room.Session)state.MinecraftAddress=request.Permanent?state.PermanentAddress:'sample.play.example.org';
  if(request.Op==='shareGame'){state.GuestSession=request.Room.Session;state.GuestAddress=request.Permanent?state.PermanentPort:'192.0.2.1:31000';state.GuestName=request.Permanent?'chase.play.example.org:32000':''}
  if(request.Op==='findLAN'){
   state.LANSearched=true;
   state.LANChoices=[{ID:'local',Version:'<img>',Port:44444}];
  }
  if(request.Op==='selectLAN'){
   assert(request.ID==='local' && !request.Room,'opaque selection only');
   state.LANSession=state.Rooms[0].Session;
  }
  if(request.Op==='stopLAN')state.LANSession='';
  if(request.Op==='testGuest')state.GuestCheck={State:'checking'};
  if(request.Op==='findServers')return {LocalServers:servers};
  if(request.Op==='shareCustom'){custom=request.Custom;state.Custom={Name:custom.Name,Process:'FactoryServer',Game:'Satisfactory',IP:'192.0.2.1',
   Page:'http://192.0.2.1:32031/join/SECRETPATH',Until:state.GuestUntil,Ports:custom.Ports.map(p=>({...p,Public:p.Port===7777?32004:32005}))}}
  if(request.Op==='stopSharing'){delete state.GuestCheck;delete state.Custom;state.GuestAddress='';state.GuestSession='';state.MinecraftAddress='';state.GuestAnyone=true}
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
 const sharing=label=>[...document.querySelectorAll('#socialFriends button')].find(b=>b.textContent===label);
 assert(!actions.includes('findLAN'),'no automatic discovery');
 sharing('Find my open world').click();await flush();
 assert(!document.querySelector('#socialFriends img'),'world version is plain text');
 sharing('Use <img> · port 44444').click();await flush();
 assert(sharing('Stop sharing this world') && !actions.includes('sharePublicMinecraft'),'no automatic address');
 sharing('Stop sharing this world').click();await flush();
 assert(sharing('Find my open world'),'removed selection');
 sharing('Create join address').click();await flush();
 assert(sharing('Copy address')&&document.querySelector('#socialFriends').textContent.includes('sample.play.example.org'),'shared address');
 let copied='';
 const priorCopy=document.execCommand;
 document.execCommand=op=>{copied=document.body.lastElementChild.value;return op==='copy'};
 sharing('Copy guest invite').click();await flush();
 document.execCommand=priorCopy;
 assert(['Minecraft Java 1.16.5','Forge 36.2.39',state.GuestPackURL,'No Game Harbor account','sample.play.example.org','Expires'].every(v=>copied.includes(v))&&!copied.includes(room.Address),'guest instructions or privacy');
 // The app's own test of the address. Refresh through the page's poll handle.
 const guest=()=>document.querySelector('#socialFriends').textContent;
 const checked=async v=>{state.GuestCheck=v;ui.refresh();await flush()};
 assert(!sharing('Test again')||sharing('Test again').hidden,'no result from an older app');
 const plain=sharing('Copy guest invite');
 document.querySelector('#socialFriends details').open=true;
 await checked({State:'checking'});
 assert(sharing('Copy anyway')===plain&&!plain.disabled&&plain.className!=='go'&&sharing('Test again').disabled,'copy while checking');
 assert(guest().includes('Testing this address')&&guest().includes('A friend’s network is still untested.'),'checking text');
 const At=Date.now()/1000|0;
 await checked({State:'ok',At});
 assert(sharing('Copy guest invite')===plain&&plain.className==='go'&&!sharing('Copy anyway'),'copy after success');
 assert(guest().includes('Your game answered through the relay.')&&guest().includes('Tested from your PC')&&guest().includes('A friend’s network is still untested.'),'success text');
 assert(document.querySelector('#socialFriends details').open,'preview closed by a result');
 for(const [Reason,words] of Object.entries({dns:'DNS record',blocked:'allow TCP on that port',relay:'create a new address',server:'My servers',world:'different server',later:'The test failed.'})){
  await checked({State:'failed',Reason,At});
  assert(sharing('Copy anyway')&&!sharing('Copy guest invite')&&!sharing('Copy anyway').disabled&&guest().includes(words)&&guest().includes('still untested'),'failure '+Reason);
 }
 for(const [v,words] of [[{State:'reachable'},'can’t confirm'],[{State:'unverified'},'Ask a friend to try it'],[{State:'unverified',Reason:'full'},'no room to test'],[{State:'new'},'couldn’t confirm']]){
  await checked({...v,At});
  assert(sharing('Copy guest invite')&&guest().includes(words)&&!guest().includes('Your game answered'),'honest '+v.State);
 }
 sharing('Test again').click();await flush();
 assert(actions.at(-1)==='testGuest'&&sharing('Test again').disabled&&guest().includes('Testing this address'),'test again');
 sharing('Stop sharing').click();await flush();
 assert(!guest().includes('Testing this address')&&!sharing('Test again'),'result outlived the address');
 assert(sharing('Create join address')&&!sharing('Stop sharing'),'revoked');
 assert(document.querySelector('#socialFriends').textContent.includes('Anyone with the address can join.'),'show open access');
 sharing('Create join address').click();await flush();
 assert(actions.at(-1)==='sharePublicMinecraft'&&!document.querySelector('#socialFriends').textContent.includes('Only approved Java accounts'),'explicit public sharing');
 sharing('Stop sharing').click();await flush();
 assert(sharing('Copy Valheim invite'),'Valheim crossplay invite');
 for(const game of ['Terraria','Palworld','Project Zomboid']){
  sharing('Share '+game).click();await flush();
  const msg=document.querySelector('#socialFriends').textContent;
  assert(sharing('Copy guest invite')&&msg.includes('192.0.2.1')&&!msg.includes('192.168.1.5')&&msg.includes('31000'),'guest route '+game);
  assert(msg.includes('http://192.0.2.1:31000/join')===(game!=='Terraria'),'network confirmation '+game);
  await checked({State:'failed',Reason:'blocked',At});
  assert(sharing('Copy anyway')&&guest().includes('TCP and UDP')===(game!=='Terraria'),'blocked '+game);
  sharing('Stop sharing').click();await flush();
 }
 {
 // Share another game: hidden without guest ports, then find, choose, confirm, copy, stop.
 const friends=document.querySelector('#socialFriends'),refresh=async()=>{document.querySelector('#savePerson').click();await flush()};
 assert(!sharing('Find servers'),'hidden without guest ports');
 state.GuestPorts=true;state.Mappings={Max:4,First:32000,Last:32030};await refresh();
 sharing('Find servers').click();await flush();
 const pick=friends.querySelector('select[aria-label=Program]'),labels=()=>[...friends.querySelectorAll('label')];
 const tick=text=>labels().find(l=>l.textContent.trim()===text)?.querySelector('input');
 assert(pick.options.length===3&&!friends.querySelector('img')&&pick.options[2].text.includes('<img'),'choices as text');
 assert(tick('TCP 7777').checked&&tick('UDP 7777').checked&&tick('TCP 8888').checked&&!tick('UDP 9000').checked&&!tick('TCP 25575'),'suggested ports');
 assert(friends.textContent.includes('admin controls')&&friends.textContent.includes('-Port=32002')&&friends.textContent.includes('Not tested'),'honest hints');
 const nameBox=friends.querySelector('input[aria-label="Name for the invite"]');
 nameBox.value='';sharing('Share').click();await flush();
 assert(!custom&&friends.textContent.includes('Enter a name'),'name required');
 nameBox.value='Our factory';nameBox.focus();state.Alerts=1;await refresh();
 assert(nameBox.isConnected&&nameBox.value==='Our factory','form survives a refresh');
 tick('UDP 9000').click();tick('UDP 9001').click();sharing('Share').click();await flush();
 assert(!custom&&friends.textContent.includes('between one and four'),'port limit');
 tick('UDP 9000').click();tick('UDP 9001').click();
 window.confirm=text=>{asked=text;return false};sharing('Share').click();await flush();
 assert(!custom&&asked.includes('FactoryServer')&&asked.includes('TCP 7777, UDP 7777, TCP 8888')&&asked.includes('Anyone with the invite'),'explicit confirmation');
 pick.value='1';pick.onchange();friends.querySelector('input[aria-label="Name for the invite"]').value='x';sharing('Share').click();await flush();
 assert(!custom&&asked.includes('can’t tell which program'),'unknown program warning');
 pick.value='0';pick.onchange();friends.querySelector('input[aria-label="Name for the invite"]').value='Our factory';
 window.confirm=()=>true;sharing('Share').click();await flush();
 assert(custom?.Confirm===true&&custom.Unknown===false&&custom.Same===true&&custom.PID===8&&custom.Ports.length===3&&!('IP' in custom),'share request');
 document.execCommand=op=>{copied=document.body.lastElementChild.value;return op==='copy'};
 sharing('Copy guest invite').click();await flush();document.execCommand=priorCopy;
 assert(['Our factory','192.0.2.1','Port 32004 · TCP and UDP','Port 32005 · TCP','/join/SECRETPATH','not encrypted','Expires'].every(v=>copied.includes(v))&&!copied.includes('FactoryServer'),'custom invite');
 assert(!sharing('Share Terraria')&&!sharing('Create join address')&&!sharing('Find servers'),'one share at a time');
 sharing('Stop sharing').click();await flush();
 assert(sharing('Find servers')&&sharing('Share Terraria'),'custom share stopped');
 state.GuestPorts=false;state.Alerts=0;await refresh();
 assert(!sharing('Find servers'),'hidden again');
 }
 // Permanent addresses stay hidden until the service offers them.
 const friends=()=>document.querySelector('#friendsPage');
 const press=async label=>{const b=[...friends().querySelectorAll('button')].find(b=>b.textContent===label);assert(b,'Missing '+label);b.click();await flush()};
 const has=label=>[...friends().querySelectorAll('button')].some(b=>b.textContent===label);
 const nameField=()=>friends().querySelector('[aria-label="Permanent address name"]');
 assert(!friends().textContent.includes('permanent address')&&!nameField(),'hidden on older services');
 state.PermanentDomain='play.example.org';
 await press('Create join address');await press('Stop sharing');
 assert(nameField()&&friends().textContent.includes('.play.example.org')&&!has('Reserve a port'),'claim form without guest ports');
 nameField().value='Chase';const typed=nameField();
 state.Friends=[{Name:'pal',Avatar:'x'}];await press('Create join address');await press('Stop sharing');
 assert(nameField()===typed&&typed.value==='Chase','typing survives updates');
 await press('Claim address');
 assert(last.Op==='claimName'&&last.Name==='chase'&&friends().textContent.includes('chase.play.example.org'),'claim');
 let question='',answer=true;window.confirm=text=>{question=text;return answer};
 assert(has('Create one-time address')&&friends().textContent.includes('one-time address is more private'),'both choices explained');
 await press('Use chase.play.example.org');
 assert(last.Permanent===true&&last.Op==='sharePublicMinecraft'&&question.includes('guessed or passed on')&&question.includes('next time as well'),'permanent consent');
 document.execCommand=op=>{copied=document.body.lastElementChild.value;return op==='copy'};
 await press('Copy guest invite');
 assert(copied.includes('chase.play.example.org')&&copied.includes('same address next time'),'permanent invite');
 await press('Stop sharing');await press('Create one-time address');
 assert(!('Permanent' in last)&&!question.includes('guessed')&&state.MinecraftAddress==='sample.play.example.org','one-time choice');
 await press('Stop sharing');
 state.GuestAnyone=false;state.GuestPorts=true;state.Friends=[];
 await press('Create one-time address');await press('Stop sharing');
 state.GuestAnyone=false;await press('Reserve a port');
 assert(last.Op==='claimPort'&&friends().textContent.includes('192.0.2.1:32000'),'reserved port');
 await press('Share Terraria on your permanent port');
 assert(last.Permanent===true&&question.includes('same port next time'),'permanent port consent');
 await press('Copy guest invite');
 assert(copied.includes('IP 192.0.2.1 · Port 32000')&&copied.includes('chase.play.example.org:32000')&&copied.indexOf('Port 32000')<copied.indexOf('chase.play'),'IP form first');
 document.execCommand=priorCopy;
 await press('Stop sharing');await press('Use a temporary port');
 assert(!('Permanent' in last)&&friends().textContent.includes('31000')&&!friends().textContent.includes('accepts names'),'temporary port');
 await press('Stop sharing');
 answer=false;await press('Release address');
 assert(last.Op!=='releaseName'&&question.includes('disconnected')&&question.includes('30 days'),'release needs confirmation');
 nameField().value='other';await press('Change address');
 assert(last.Op!=='claimName'&&question.includes('will stop working'),'change needs confirmation');
 answer=true;await press('Change address');
 assert(last.Op==='claimName'&&last.Name==='other'&&friends().textContent.includes('other.play.example.org'),'change');
 await press('Release port');assert(last.Op==='releasePort'&&has('Reserve a port'),'port released');
 await press('Release address');assert(last.Op==='releaseName'&&has('Claim address'),'released');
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
