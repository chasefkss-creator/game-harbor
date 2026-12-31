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
 const actions=[],guestCalls=[];let last,outage=false,guestFixture={Guest:{}};
 const configs=[{File:"modmenu.json",JSON:'{"compact_list":true}'}];
 const delta={Configs:configs,Reuse:1,ReuseBytes:123,Updates:[{Profile:'Earlier',Extras:{Resources:{Count:2,Bytes:256},Shaders:{Count:1,Bytes:64},Memory:{minimum:512,maximum:4096}},At:1,Runtime:'Minecraft 1.21.1',Removed:['mods/<img>.jar'],Same:1}]};
 const compareEarlier=root=>{
  const picker=[...root.querySelectorAll('select')].find(e=>e.options[1]?.value==='Earlier');
  assert(picker&&!picker.value&&!root.textContent.includes('Removed 1'),'choose earlier setup explicitly');
  picker.value='Earlier';picker.dispatchEvent(new Event('change'));
  const choices=[...root.querySelectorAll('input[type=checkbox]')];
  assert(choices.length===3&&choices.every(c=>!c.checked)&&root.textContent.includes('512–4096 MiB'),'review available copy choices');
  choices[0].click();choices[2].click();
  assert(root.textContent.includes('compact_list')&&root.textContent.includes('Removed 1')&&root.textContent.includes('No new mod downloads expected')&&!root.querySelector('img'),'safe mod changes');
 };
 const ui=startCommunity(async request=>{
  actions.push(request.Op);last=request;
  if(request.Op.endsWith('GuestPack')){guestCalls.push(request);return structuredClone(guestFixture)}
  if(outage&&request.Op==='poll')throw 'offline';
  if(request.Op==='statusDirect')return {Direct:{State:'ready',Approval:'local',Player:'Solo'}};
  if(request.Op==='versionsDirect')return {LocalVersions:['1.21.4','26.4.1']};
  if(request.Op==='read')state.Threads[0].Unread.guest=0;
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
  if(request.Op==='matches')return {Profiles:profiles,NeedPrism:state.NeedPrism};
  if(request.Op==='syncProfiles')return {CurseAvailable:state.SyncManual,Profiles:[{ID:'prism-1',Pack:'Working',Version:'1.21.1',Loader:'fabric',LoaderVersion:'0.16.14'}]};
  if(request.Op==='gameStatus')return {Connection:'online',PlayerCount:'2 / 8 players'};
  if(request.Op==='play')state.PrismLaunch={ID:request.ID,Instance:request.Name,Player:request.PrismPlayer};
  if(request.Op==='join')state.Invites.find(i=>i.ID===request.ID).Accepted=true;
  if(request.Op==='reviewPack'&&request.ID==='custom28')state.PackJob={ID:'custom28',State:'review',Custom:true,Title:'Custom Fabric pack',Version:'1.21.1',Loader:'fabric',LoaderVersion:'0.16.14',Total:1,Bytes:123,Paths:['mods/demo.jar'],Approval:'approved-custom'};
  else if(request.Op==='reviewPack'&&request.ID==='gt1')state.PackJob={ID:'gt1',State:'review',Title:'Tekkit 2',Version:'1.2.6',
    Loader:'forge',LoaderVersion:'14.23.5.2860',Approval:'approved-local-check',Paths:['mods/a.jar','config/<img>'],Total:2,Bytes:500};
  else if(request.Op==='reviewPack')state.PackJob=request.ID==='crazy'
   ?{ID:'crazy',State:'manual',Note:'Import the original Crazy Craft release into Prism Launcher.',
     ManualURL:'https://modrinth.com/modpack/XwZZEnUI/version/3GU7BA0G'}
   :{ID:request.ID,State:'review',...forge,Total:4,Bytes:128,Title:'Release',Version:'1',Approval:'review-local'};
  return structuredClone(state);
 });
 await flush();
 const el=id=>document.getElementById(id);
 const originals=state.Invites;
 state.Invites=[invite('test',{Relay:true,World:'<img src=x>'}),{...invite('sent',{}),From:'guest',To:'host'},{...invite('expired',{}),Until:5}];
 state.Friends=[{Name:'Ash',Avatar:'x'},{Name:'Theo',Avatar:'x',Online:true}];
 state.Incoming=['Mira'];state.Outgoing=['River'];
 state.Threads=[
  {ID:'dm',Members:['guest','Theo'],Unread:{guest:2},Messages:[{From:'Theo',Text:'<img>',At:2}]},
  {ID:'crew',Title:'Weekend crew',Members:['guest','Theo','Ash'],Unread:{},Messages:[{From:'Ash',Text:'hello',At:1}]}];
 ui.refresh();await flush();
 const board=el('friendBoard'),roster=el('roster');
 assert(board.offsetWidth&&board.scrollWidth<=board.clientWidth,'friends fit panel');
 assert(el('onlineCount').textContent==='1 online'&&roster.firstChild.textContent.includes('Chat · 2'),'online first and unread');
 assert(!board.querySelector('img')&&el('recentChats').firstChild.textContent.includes('Theo'),'plain text, newest first');
 assert(!roster.textContent.includes('Mute'),'friend actions collapsed');
 const savedRooms=state.Rooms;
 state.SupportsSync=true;
 state.Rooms=[{...room,CustomSync:true,Loader:'fabric',LoaderVersion:'0.16.14',Version:'1.21.1'}];
 ui.refresh();await flush();
 roster.querySelector('[aria-label="Invite for Theo"]').click();
 const hostAction=label=>[...roster.querySelectorAll('button')].find(b=>b.textContent===label);
 assert(hostAction('Check server mods')&&hostAction('Invite without mod setup'),'manual option and scan');
 hostAction('Check server mods').click();await flush();
 assert(last.Op==='prepareSync'&&last.Room.Session===room.Session&&!last.Room.Address,'scan bound to current session');
 state.SyncHost={State:'checking',Session:room.Session};ui.refresh();await flush();
 assert(hostAction('Cancel check')&&!hostAction('Invite to Minecraft'),'wait for host verification');
 state.SyncHost={State:'review',Session:room.Session,Approval:'proof',Required:2,Optional:1,ServerOnly:3};ui.refresh();await flush();
 assert(roster.textContent.includes('3 server-only mods excluded')&&board.scrollWidth<=board.clientWidth+1,'scan summary fits');
 hostAction('Invite to Minecraft').click();await flush();
 assert(last.Op==='invite'&&last.SyncApproval==='proof'&&last.Target==='Theo','send reviewed pack');
 delete state.SyncHost;ui.refresh();await flush();
 hostAction('Use my working client profile').click();await flush();
 assert(last.Op==='syncProfiles'&&last.Room.Session===room.Session&&roster.querySelector('select').options.length===1,'matching profiles only');
 assert(!hostAction('Compare with CurseForge too'),'no manual choice on old service');
 hostAction('Compare with server').click();await flush();
 assert(last.Op==='prepareSync'&&!last.UseCurse&&last.Name==='prism-1'&&last.Room.Session===room.Session,'opaque profile choice');
 state.SyncManual=true;
 hostAction('Use my working client profile').click();await flush();
 window.confirm=text=>{asked=text;return false};
 hostAction('Compare with CurseForge too').click();await flush();
 assert(last.Op==='syncProfiles'&&asked.includes('fingerprints')&&asked.includes('CurseForge')&&asked.includes('by hand'),'declining profile fingerprint check sends nothing');
 window.confirm=()=>true;
 hostAction('Compare with CurseForge too').click();await flush();
 assert(last.Op==='prepareSync'&&last.Name==='prism-1'&&last.UseCurse&&!last.Key,'profile opt-in without failed server scan or UI key');
 delete state.SyncManual;
 state.SyncHost={State:'additions',Session:room.Session,Approval:'pick',Profile:'Working',Configs:configs,Additions:[
  {ID:'0',Name:'library.jar',Side:'required',Needed:true},{ID:'1',Name:'<img src=x>.jar',Side:'optional'},{Name:'homemade.jar',Note:'Not found on Modrinth.'},{ID:'3',Name:'zoom-6001.jar',Manual:true}]};
 ui.refresh();await flush();
 const ticks=()=>[...roster.querySelectorAll('input[type=checkbox]')];
 assert(ticks().length===4&&!ticks()[3].checked&&roster.textContent.includes('compact_list')&&ticks()[0].checked&&!ticks()[1].checked&&!roster.querySelector('img')&&roster.textContent.includes('Not included · 1'),'personal mods are not preselected');
 assert(!ticks()[2].checked&&ticks()[2].parentElement.textContent.includes('CurseForge · Each player downloads by hand'),'manual addition requires a choice');
 assert(!hostAction('Invite to Minecraft'),'review additions before invitation');
 ticks()[2].click();ticks()[3].click();state.Alerts=1;ui.refresh();await flush();
 assert(ticks()[2].checked,'choices survive a refresh');delete state.Alerts;
 hostAction('Review invitation').click();await flush();
 assert(last.Op==='selectSync'&&last.SyncApproval==='pick'&&last.SyncAdditions.join()==='0,3'&&last.SyncConfigs.join()==='modmenu.json','explicit additions');
 state.SyncHost={State:'review',Session:room.Session,Approval:'proof2',Required:2,Optional:1,ServerOnly:0,Added:2};ui.refresh();await flush();
 assert(roster.textContent.includes('2 added from your Prism profile'),'added summary');
 state.SyncHost={State:'failed',Session:room.Session,CurseAvailable:true,Issues:[
  {Name:'<img>.jar',Reason:'Manual file',Page:'javascript:void(0)'},{Name:'test.jar',Reason:'Publisher',Page:'https://www.curseforge.com/minecraft/mc-mods/test/files/42'}]};
 ui.refresh();await flush();
 assert(!roster.querySelector('img')&&roster.querySelectorAll('a').length===1&&!hostAction('Invite to Minecraft'),'safe provider diagnostics');
 hostAction('Check with CurseForge too').click();await flush();
 assert(last.Op==='inspectCurse'&&!last.Key,'explicit fallback, no key in UI');
 state.SyncManual=true;state.SyncHost.CanManual=true;ui.refresh();await flush();
 assert(hostAction('Share with manual downloads'),'server-only check supports manual files');
 state.SyncHost.ManualNeedsProfile=true;ui.refresh();await flush();
 assert(!hostAction('Share with manual downloads'),'missing dependency requires a profile');
 hostAction('Add mods from my client profile first').click();await flush();
 hostAction('Compare with server').click();await flush();
 assert(last.Op==='prepareManual'&&last.Name==='prism-1'&&!last.Key,'manual profile check uses local key and opaque selection');
 delete state.SyncManual;delete state.SyncHost.CanManual;delete state.SyncHost.ManualNeedsProfile;
 state.Rooms[0].Loader='forge';state.Rooms[0].LoaderVersion='47.2.17';
 ui.refresh();await flush();
 assert(!hostAction('Check mods again'),'old hub must not offer Forge sync');
 state.SyncLoaders=['forge'];ui.refresh();await flush();
 assert(hostAction('Check mods again')&&roster.textContent.includes('Forge 47.2.17'),'advertised loader');
 state.SyncLoaders=['fabric','neoforge'];
 Object.assign(state.Rooms[0],{Loader:'neoforge',LoaderVersion:'21.4.121',Version:'1.21.4'});
 ui.refresh();await flush();
 assert(!hostAction('Check mods again')&&hostAction('Invite to Minecraft'),'older NeoForge service keeps manual invite');
 state.SyncPolicyVersion=2;ui.refresh();await flush();
 assert(hostAction('Check mods again'),'newer service accepts NeoForge 21.4');
 delete state.SyncPolicyVersion;
 delete state.SyncLoaders;
 state.Rooms=savedRooms;delete state.SyncHost;delete state.SupportsSync;ui.refresh();await flush();
 roster.lastChild.querySelector('.moreFriend').click();
 assert(['Mute','Block','Remove','Invite'].every(label=>roster.lastChild.textContent.includes(label)),'offline invite and management');
 const search=q=>{el('friendSearch').value=q;el('friendSearch').dispatchEvent(new Event('input'))};
 search('THE');assert(roster.childElementCount===1&&roster.textContent.includes('Theo'),'search friends');
 search('crew');assert(roster.childElementCount===1&&roster.textContent.includes('Weekend crew'),'search groups');
 search('');
 el('requestsToggle').click();
 assert(!el('requests').hidden&&el('requestCount').textContent==='1'&&el('requests').textContent.includes('Waiting for River'),'incoming and outgoing requests');
 el('addFriend').click();assert(document.activeElement===el('lookup'),'add by username');
 el('newGroup').click();assert(el('groupForm').open&&document.activeElement===el('groupName'),'new group form');
 ui.navigate('friends');el('recentChats').firstChild.click();await flush();
 assert(last.Op==='read'&&last.ID==='dm'&&!el('messagesPage').hidden,'recent chat read');
 ui.navigate('friends');
 assert(el('friendGames').childElementCount===1,'current incoming only');
 el('friendGames').querySelector('button').click();
 assert(!el('gameDetail').hidden&&el('selectedGame').textContent.includes('host')&&last.Op==='read','review without accepting');
 el('backToGames').click();
 state.Friends=[];state.Incoming=[];state.Outgoing=[];state.Threads=[];
 const tiles=()=>el('gameGrid').children;
 assert(!el('joinPage').hidden&&tiles().length===1&&!el('gameGrid').querySelector('img'),'joinable games only');
 const check=[...el('gameGrid').querySelectorAll('button')].find(b=>b.textContent==='Check players');
 check.click();await flush();assert(el('gameGrid').textContent.includes('2 / 8 players')&&last.ID==='test','verified players');
 tiles()[0].querySelector('button').click();
 assert(!el('gameDetail').hidden&&el('selectedGame').textContent.includes('host'),'existing join flow');
 el('backToGames').click();el('showDiscord').click();
 const valid='https://boof.life/play/#v1/'+'a'.repeat(26)+'.play.boof.life/1.12.2/tekkit-2';
 for(const bad of [valid+'?extra',valid.replace('boof.life/','boof.life.evil/'),valid.replace('tekkit-2','custom')]){
   el('discordURL').value=bad;el('checkDiscord').click();assert(!el('linkResult').querySelector('button'),'untrusted input');
 }
 const priorCalls=actions.length;
 el('discordURL').value=valid;el('checkDiscord').click();
 assert(!el('discordURL').value&&el('linkResult').textContent.includes('Tekkit 2 1.2.6')&&actions.length===priorCalls,'local review only');
 el('linkResult').lastChild.click();
 {
 // A v3 link needs no account and installs only after a separate approval.
 const token='b'.repeat(26),v3='https://boof.life/play/#v3/'+'a'.repeat(26)+'.play.boof.life/1.21.1/'+token;
 const box=el('linkResult').nextElementSibling,press=async label=>{const b=[...box.querySelectorAll('button')].find(b=>b.textContent===label);assert(b,'Missing '+label);b.click();await flush();await flush()};
 const calls=actions.length;
 for(const bad of [v3+'a',v3.replace(token,'custom'),v3.replace('boof.life/play','evil.example/play')]){
  el('discordURL').value=bad;el('checkDiscord').click();await flush();assert(actions.length===calls&&!box.childElementCount,'bad guest link');
 }
 guestFixture={Guest:{State:'open',ReviewID:'review-1',Version:'1.21.1',Loader:'fabric',LoaderVersion:'0.16.14',Address:'a.play.boof.life:25566',Until:Date.now()/1000+600}};
 const offer=el('linkBox').previousElementSibling;
 ui.offerInvite(v3+'?next=bad');assert(!offer.childElementCount,'invalid desktop offer');
 ui.offerInvite(valid);
 assert(offer.textContent.includes('Tekkit 2')&&actions.length===calls,'local technic offer');
 offer.querySelector('button').click();
 assert(el('linkResult').textContent.includes('Tekkit 2 1.2.6')&&!offer.childElementCount,'technic review');
 ui.offerInvite(v3.replace('#v3/','#v2/').replace(token,'vanilla'));
 assert(offer.textContent.includes('Vanilla'),'vanilla offer');
 offer.querySelectorAll('button')[1].click();assert(!offer.childElementCount,'dismiss offer');
 ui.offerInvite(v3);await flush();
 assert(offer.textContent.includes('1.21.1')&&!document.body.innerHTML.includes(token)&&!el('discordURL').value&&actions.length===calls,'offer read private token before review');
 offer.querySelector('button').click();await flush();await flush();
 assert(last.Op==='openGuestPack'&&last.Text===v3&&!el('discordURL').value&&!box.textContent.includes(token),'open guest link');
 assert(!actions.includes('reviewGuestPack'),'no automatic fetch');
 guestFixture={...guestFixture,PackJob:{State:'review',Total:1,Bytes:123,Paths:['mods/<img>.jar'],Approval:'guest-ok',UpdateKey:'stable-review',...delta}};
 await press('Check required mods');
 assert(actions.includes('reviewGuestPack')&&!box.querySelector('img')&&box.textContent.includes('Fabric 0.16.14'),'guest review');
 compareEarlier(box);
 const required={ID:'file-1',Page:'https://www.curseforge.com/minecraft/mc-mods/demo/files/42',Size:123,Ready:false};
 Object.assign(guestFixture.PackJob,{Manual:[required],ManualKey:'manual-check',Approval:'',UpdateKey:'stable-review'});
 await press('Cancel');
 assert(![...box.querySelectorAll('button')].some(b=>b.textContent==='Update & join'),'manual files block installation');
 await press('Find in Downloads');
 assert(last.Op==='supplyGuestPack'&&last.ID==='review-1'&&last.Key==='manual-check'&&last.Name==='file-1'&&!last.Text,'manual check bound to review');
 const pathInput=box.querySelector('input[aria-label^="Full path"]');
 pathInput.value='/home/player/Downloads/demo.jar';await press('Check this file');
 assert(last.Op==='supplyGuestPack'&&last.Text==='/home/player/Downloads/demo.jar','explicit manual file');
 guestFixture.PackJob.Manual=[{...required,Ready:true}];guestFixture.PackJob.Approval='guest-ok';
 await press('Cancel');
 box.querySelector('input:not([type=checkbox])').value='Sam_01';await press('Update & join');
 const install=guestCalls.find(q=>q.Op==='installGuestPack');
 assert(install?.ID==='review-1'&&install?.Key==='guest-ok'&&install.PrismPlayer==='Sam_01'&&!install.Room&&install.Carry.Profile==='Earlier'&&install.Carry.Resources&&install.Carry.Memory&&!install.Carry.Shaders&&install.ManualOK,'guest approval');
 guestFixture={Guest:{State:'ended',Note:'Link ended.'}};
 await press('Cancel');
 assert(box.textContent.includes('Link ended.')&&!box.querySelector('input'),'revoked guest link');
 guestFixture={Guest:{}};await press('Clear link');assert(!box.childElementCount,'cleared');
 }
 state.Invites=[];ui.refresh();await flush();
 assert(!tiles().length&&el('gameIntro').textContent.includes('No current'),'closed invite removed');
 state.Invites=originals;ui.navigate('friends');ui.refresh();await flush();
 const choice=document.getElementById('playerChoice');
 assert(choice.hidden,'standard build hides local link trial');
 state.PlayerReview={};ui.refresh();await flush();
 choice.querySelector('button').click();await flush();
 assert(last.Op==='reviewPlayer'&&!last.Minecraft,'profile comes from Microsoft');
 state.PlayerReview={Candidate:'Player_1',Approval:'review-only'};ui.refresh();await flush();
 assert(choice.textContent.includes('guest')&&choice.textContent.includes('Player_1'),'show both identities');
 choice.querySelector('button').click();await flush();
 assert(last.Op==='confirmPlayer'&&last.Key==='review-only'&&!last.Name&&!last.UUID,'only return local confirmation');
 state.PlayerReview={Name:'Player_1'};ui.refresh();await flush();
 choice.querySelector('button').click();await flush();
 assert(last.Op==='clearPlayer','allow clearing the player');
 delete state.PlayerReview;ui.refresh();await flush();
 const sharing=label=>[...document.querySelectorAll('#socialFriends button')].find(b=>b.textContent===label);
 assert(!actions.includes('findLAN'),'no automatic discovery');
 sharing('Find my open world').click();await flush();
 assert(!document.querySelector('#socialFriends img'),'world version is plain text');
 sharing('Use <img> · port 44444').click();await flush();
 assert(sharing('Stop sharing this world') && !actions.includes('sharePublicMinecraft'),'no automatic address');
 sharing('Stop sharing this world').click();await flush();
 assert(sharing('Find my open world'),'removed selection');
 const guidance=()=>document.querySelector('#socialFriends').textContent;
 assert(guidance().includes('No router changes needed')&&!guidance().includes('No pack link'),'published pack sharing');
 const packURL=state.GuestPackURL;
 delete state.GuestPackURL;ui.refresh();await flush();
 assert(guidance().includes('No pack link'),'missing pack guidance');
 state.MinecraftSharing=false;ui.refresh();await flush();
 assert(guidance().includes('Guest addresses are unavailable')&&!sharing('Create join address'),'guest fallback');
 state.MinecraftSharing=true;state.GuestPackURL=packURL;ui.refresh();await flush();
 sharing('Create join address').click();await flush();
 assert(sharing('Copy address')&&document.querySelector('#socialFriends').textContent.includes('sample.play.example.org'),'shared address');
 let copied='';
 const priorCopy=document.execCommand;
 document.execCommand=op=>{copied=document.body.lastElementChild.value;return op==='copy'};
 sharing('Copy guest invite').click();await flush();
 document.execCommand=priorCopy;
 assert(['Minecraft Java 1.16.5','Forge 36.2.39',state.GuestPackURL,'No Game Harbor account','sample.play.example.org','Expires'].every(v=>copied.includes(v))&&!copied.includes(room.Address),'guest instructions or privacy');
 const savedWorld=state.Rooms[0], savedAddress=state.MinecraftAddress;
 state.Rooms[0]={...savedWorld,Pack:'Tekkit 2 · 1.2.6',LoaderVersion:'14.23.5.2860',Version:'1.12.2'};
 state.GuestSession=savedWorld.Session;
 delete state.GuestPackURL;
 state.MinecraftAddress='a'.repeat(26)+'.play.boof.life';
 state.GuestCheck={State:'checking'};ui.refresh();await flush();
 assert(sharing('Copy Discord link')?.disabled,'wait for relay test');
 state.GuestCheck={State:'ok',At:Date.now()/1000};ui.refresh();await flush();
 document.execCommand=op=>{copied=document.body.lastElementChild.value;return op==='copy'};
 sharing('Copy Discord link').click();document.execCommand=priorCopy;
 assert(copied==='https://boof.life/play/#v1/'+state.MinecraftAddress+'/1.12.2/tekkit-2','one-time Discord URL');
 const privateAddress=state.MinecraftAddress;
 state.Public=true;state.MinecraftAddress=privateAddress+':25566';ui.refresh();await flush();
 assert(!sharing('Copy guest link')?.disabled,'verified Toronto guest link');
 document.execCommand=()=>{copied=document.body.lastElementChild.value;return true};
 sharing('Copy guest link').click();document.execCommand=priorCopy;
 assert(copied==='https://boof.life/play/#v2/'+privateAddress+'/1.12.2/tekkit-2','Toronto guest URL '+copied);
 delete state.Public;state.MinecraftAddress=privateAddress;ui.refresh();await flush();

 {
 // Hosts choose mod setup explicitly, and only after reviewing the scan.
 const before=state.Rooms[0];
 state.Rooms[0]={...room,CustomSync:true,Loader:'fabric',LoaderVersion:'0.16.14',Version:'1.21.1'};
 state.SupportsSync=true;state.MinecraftAddress='';ui.refresh();await flush();
 assert(sharing('Create join address')&&!sharing('Check server mods'),'old service keeps address only');
 state.GuestSync=true;state.Rooms[0].Version='1.20.4';ui.refresh();await flush();
 assert(sharing('Create join address')&&!sharing('Check server mods'),'early Fabric needs newer guest service');
 state.SyncPolicyVersion=2;ui.refresh();await flush();
 assert(sharing('Check server mods'),'updated service supports early Fabric');
 delete state.SyncPolicyVersion;state.Rooms[0].Version='1.21.1';ui.refresh();await flush();
 assert(sharing('Create address only')&&!sharing('Create address with mod setup'),'scan before setup');
 sharing('Check server mods').click();await flush();assert(last.Op==='prepareSync','guest scan');
 state.SyncHost={State:'review',Session:room.Session,Approval:'guest-proof',Required:2,Optional:0,ServerOnly:1};ui.refresh();await flush();
 let asked='';window.confirm=text=>{asked=text;return false};
 const calls=actions.length;sharing('Create address with mod setup').click();await flush();
 assert(actions.length===calls&&asked.includes('inspect the required mods'),'explain before sharing');
 window.confirm=()=>true;sharing('Create address with mod setup').click();await flush();
 assert(last.SyncApproval==='guest-proof'&&!last.Permanent&&last.Room.Session===room.Session,'bound approval');
 const v3='https://boof.life/play/#v3/'+privateAddress+'/1.21.1/'+'b'.repeat(26);
 state.MinecraftAddress=privateAddress+':25566';state.GuestSetup=v3;state.GuestCheck={State:'ok',At:Date.now()/1000};ui.refresh();await flush();
 document.execCommand=()=>{copied=document.body.lastElementChild.value;return true};
 sharing('Copy guest link with mod setup').click();document.execCommand=priorCopy;
 assert(copied===v3,'v3 link');
 state.GuestSession='other';ui.refresh();await flush();
 assert(!sharing('Copy guest link with mod setup'),'setup link for another session');
 state.GuestSession=savedWorld.Session;state.Rooms[0]=before;state.MinecraftAddress=privateAddress;
 delete state.GuestSetup;delete state.GuestSync;delete state.SupportsSync;delete state.SyncHost;ui.refresh();await flush();
 }
 state.PermanentAddress=state.MinecraftAddress;ui.refresh();await flush();
 assert(!sharing('Copy Discord link'),'permanent address leaked');
 delete state.PermanentAddress;state.GuestSession='other';ui.refresh();await flush();
 assert(!sharing('Copy Discord link'),'mismatched session');
 state.Rooms[0]=savedWorld;state.MinecraftAddress=savedAddress;state.GuestPackURL=packURL;
 delete state.GuestCheck;delete state.GuestSession;ui.refresh();await flush();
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
 state.Rooms.push({Game:'Project Zomboid',Session:'home',Address:'192.168.1.5:16261'});
 state.HomeSessions=['home'];
 state.Friends=[{Name:'pal',Online:true,Avatar:'x'}];await press('Create join address');await press('Stop sharing');
 await press('Invite');
 assert(!has('Invite to Project Zomboid') && has('Invite to Project Zomboid at home'),'home game cannot use relay');
 await press('Invite to Project Zomboid at home');
 assert(last.Op==='invite' && last.Room.Session==='home' && last.Room.Relay===false,'home address only');
 state.Rooms.pop();state.HomeSessions=[];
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
 state.Threads=[{ID:'qa',Members:['guest','tester'],Unread:{guest:1},Messages:[{From:'tester',Text:'test',At:1}]}];
 ui.refresh();await flush();
 document.querySelectorAll('#socialTabs button')[1].click();
 document.querySelector('#threads button').click();await flush();
 let focus=false;
 Object.defineProperty(document,'hasFocus',{value:()=>focus,configurable:true});
 state.Threads[0].Unread.guest=1;
 state.Threads[0].Messages.push({From:'tester',Text:'follow-up',At:2});
 ui.refresh();await flush();
 assert(state.Threads[0].Unread.guest===1,'background chat remains unread');
 document.querySelector('#socialSecret').textContent='fixture recovery code';
 focus=true;ui.refresh();await flush();
 assert(document.querySelector('#socialSecret').textContent==='fixture recovery code','automatic read preserves recovery code');
 assert(state.Threads[0].Unread.guest===0,'visible active chat updates unread count');
 delete document.hasFocus;
 state.Devices=[{ID:'self',Label:'Desktop (this device)'},{ID:'phone',Label:'Other phone'}];
 state.Blocked=['<blocked>'];
 ui.refresh();await flush();ui.navigate('profile');
 assert(!el('profilePage').hidden&&el('accountName').textContent==='guest','account identity');
 assert(!el('socialSecret').textContent,'navigation hides recovery codes');
 assert(el('deviceList').querySelectorAll('button').length===1,'remote device only');
 assert(el('privacy').textContent.includes('<blocked>')&&!el('privacy').querySelector('blocked'),'plain text blocked list');
 el('hidePreviews').click();ui.navigate('friends');
 assert(!el('recentChats').textContent.includes('follow-up')&&el('recentChats').textContent.includes('Message hidden'),'hide previews');
 ui.navigate('profile');el('hidePreviews').click();
 const editing=document.querySelector('#mcName');
 editing.value='Unsaved';editing.dispatchEvent(new Event('input'));
 assert(!el('undoPerson').hidden,'discard available');
 el('undoPerson').click();assert(editing.value!=='Unsaved'&&el('undoPerson').hidden,'restore saved profile');
 document.querySelector('#savePerson').click();
 editing.value='LatestEdit';editing.dispatchEvent(new Event('input'));await flush();
 assert(editing.value==='LatestEdit','profile edits during save survive');
 editing.value=state.Me.Minecraft||'';document.querySelector('#savePerson').click();await flush();
 document.querySelectorAll('#socialTabs button')[2].click();
 const card=n=>document.querySelector('#liveInvites').children[n];
 const button=(n,title)=>[...card(n).querySelectorAll('button')].find(b=>b.textContent===title);
 const click=async(n,title)=>{assert(button(n,title),'Missing '+title);button(n,title).click();await flush()};
 const player=n=>card(n).querySelector('input[placeholder="Prism default"]');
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
 assert(player(0)?.value===''&&!player(1)&&!player(4),'optional local player');
 player(0).value='--server';await click(0,'Launch and join');
 assert(!actions.includes('play')&&!player(0).validity.valid,'invalid player');
 player(0).value='Sam_01';answer=false;await click(0,'Launch and join');
 assert(question.includes('Sam_01')&&!actions.includes('play'),'confirm player before launch');
 answer=true;await click(0,'Launch and join');
 assert(last.Op==='play'&&last.Name==='right'&&last.PrismPlayer==='Sam_01'&&!last.Room&&!last.Minecraft,'local launch request');
 assert(['Launch requested','Sam_01','right','Confirm the connection in Minecraft'].every(v=>card(0).textContent.includes(v)),'request without join confirmation');
 state.PrismLaunch.Failed=true;ui.refresh();await flush();
 assert(card(0).textContent.includes('exited with an error')&&!card(2).textContent.includes('Sam_01'),'launcher error scoped to invitation');
 assert(!button(1,'Play in Prism')&&button(1,'Copy join details')&&card(1).textContent.includes('does not specify'),'legacy custom');
 assert(document.getElementById('directPlay').hidden&&!button(2,'Join in Game Harbor'),'default build preserves Prism');
 state.Direct={};ui.refresh();await flush();
 const directPanel=document.querySelector('#directPlay'),priorVersion=document.querySelector('#directPrevious');
 directPanel.open=true;await directPanel.ontoggle();
 assert(priorVersion.options.length===3,'older vanilla saves offered on this PC');
 priorVersion.value='1.21.4';priorVersion.onchange();
 document.querySelector('#directSignIn').click();await flush();
 assert(last.Op==='startDirect'&&last.Name==='1.21.4','reopen prior vanilla version');
 priorVersion.value='';priorVersion.onchange();
 assert(document.querySelector('#directVersion').value==='','clear back to latest');
 assert(button(2,'Join in Game Harbor')&&!button(1,'Join in Game Harbor'),'only known vanilla invite');
 await click(2,'Join in Game Harbor');
 assert(last.Op==='startDirect'&&last.ID==='vanilla'&&!last.Room&&!last.Name,'join uses local invitation only');
 state.Direct={State:'ready',Player:'Sam',Host:'host',Approval:'one-use'};
 ui.refresh();await flush();
 const approve=document.querySelector('#directActions button');
 assert(approve.textContent==='Join as Sam','review player before joining');
 approve.click();await flush();
 assert(last.Op==='confirmDirect'&&last.Key==='one-use','confirm local approval');
 state.Direct={State:'done',Note:'Minecraft declined sign-in.'};ui.refresh();await flush();
 assert(document.querySelector('#directNote').textContent.includes('declined')&&button(2,'Play in Prism'),'Prism available after denial');
 delete state.Direct;ui.refresh();await flush();
 await click(2,'Play in Prism');
 assert(options(2)==='plain'&&card(2).textContent.includes('Vanilla Minecraft'),'vanilla');
 await click(2,'Launch and join');
 assert(last.Op==='play'&&last.Name==='plain'&&last.PrismPlayer===''&&card(2).textContent.includes('Prism’s default player'),'blank keeps Prism default');
 assert(!button(4,'Play in Prism')&&button(4,'Check matching pack'),'review first');
 await click(3,'Accept & check pack');
 assert(actions.at(-1)==='reviewPack'&&button(3,'Install & join'),'published review');
 profiles.shift();
 await click(3,'Play in Prism');
 assert(!options(3)&&card(3).textContent.includes('No profile from this exact release'),'no receipt');
 profiles.unshift(received);
 await click(3,'Play in Prism');
 assert(options(3)==='right'&&card(3).textContent.includes('files may have changed'),'release receipt and caveat');
 assert(card(3).querySelectorAll('input[placeholder="Prism default"]').length===1,'one player for both choices');
 player(3).value='email@example.org';await click(3,'Install & join');
 assert(!actions.includes('installPack'),'invalid name blocks install');
 player(3).value='Alex_02';await click(3,'Install & join');
 assert(last.Op==='installPack'&&last.PrismPlayer==='Alex_02'&&last.Key==='review-local'&&!last.Minecraft,'explicit install and local player');
 const oldJob=state.PackJob;
 state.PackJob={...oldJob,Previous:'right',Check:{Matches:true}};
 ui.refresh();await flush();
 assert(button(3,'Verify & join')&&card(3).textContent.includes('launch settings match')&&!button(3,'Repair & join'),'matching pack');
 const approvals=actions.filter(op=>op==='installPack').length;
 state.PackJob={...oldJob,Previous:'right',Check:{Matches:false,Differences:2,Details:['Missing · one.jar','Extra · <img src=x>.jar']},Approval:'repair-reviewed'};
 ui.refresh();await flush();
 assert(button(3,'Repair & join')&&!button(3,'Install & join')&&card(3).textContent.includes('Pack mismatch in right')
   &&card(3).textContent.includes('Missing · one.jar')&&!card(3).querySelector('img')&&card(3).textContent.includes('separate Prism profile')
   &&button(3,'Copy join details')&&actions.filter(op=>op==='installPack').length===approvals,'safe mismatch review before repair');
 await click(3,'Repair & join');
 assert(last.Op==='installPack'&&last.Key==='repair-reviewed'&&!last.Name&&!last.Check,'repair uses only local approval');
 state.PackJob={...oldJob,Saved:2};
 ui.refresh();await flush();
 assert(button(3,'Resume & join')&&card(3).textContent.includes('Verified saved downloads · 2 of 4'),'show recovery');
 await click(3,'Resume & join');
 assert(last.Op==='installPack'&&last.Key==='review-local','fresh approval to resume');
 state.Direct={};state.PackJob={...oldJob,Loader:'fabric',LoaderVersion:'0.16.14',DirectDigest:'local-review'};
 ui.refresh();await flush();
 const memory=card(3).querySelector('select');memory.value='6';
 await click(3,'Install & join in Game Harbor');
 assert(last.Op==='startDirect'&&last.ID==='published'&&last.MemoryGB===6&&last.Key==='local-review','approved Fabric memory limit');
 state.Direct={State:'preparing',InviteID:'published',Note:'Preparing pack'};
 ui.refresh();await flush();
 assert(!button(3,'Install & join')&&!button(3,'Play in Prism')&&!button(3,'Install & join in Game Harbor'),'no second launcher during direct download');
 await click(3,'Cancel launch');
 assert(last.Op==='cancelDirect'&&last.ID==='published','cancel direct pack');
 delete state.Direct;state.PackJob=oldJob;ui.refresh();await flush();
 await click(10,'Check matching pack');
 assert(button(10,'Copy exact Modrinth release link')&&button(10,'Copy join details')
   &&card(10).querySelector('details').open&&!button(10,'Install & join'),'Crazy Craft manual import and direct join');
 // A missing Technic client goes to the local workshop. The host cannot
 // select an arbitrary project, trigger a download or launch the result.
 const paired={Version:'1.12.2',Loader:'forge',LoaderVersion:'14.23.5.2860'};
 state.Invites.push(invite('tek',{...paired,Pack:'Tekkit 2 · 1.2.6'},false),
  invite('hex',{...paired,Pack:'Hexxit II 1.6.1'}),invite('changed',{...paired,Pack:'Tekkit 2 1.2.7'}));
 profiles.push({...paired,ID:'Unmarked'},{...paired,ID:'Hex',Technic:'hexxit-ii@1.6.1'});
 state.WorkshopPort=39654;ui.refresh();await flush();
 assert(!button(11,'Play in Prism')&&card(13).textContent.includes('Manual setup'),'check exact supported build');
 await click(11,'Accept invite');
 assert(last.Op==='join'&&!card(11).querySelector('a'),'acceptance does not start setup');
 state.NeedPrism=true;
 await click(11,'Play in Prism');
 assert(card(11).querySelector('a').href==='https://prismlauncher.org/download/','missing Prism');
 state.NeedPrism=false;
 await click(11,'Play in Prism');
 const go=card(11).querySelector('a');
 assert(!options(11)&&go.href==='http://127.0.0.1:39654/workshop#guest-pack=tekkit-2@1.2.6'
  &&go.target==='_blank'&&go.rel.includes('noreferrer'),'Linux link contains only the exact client release');
 await click(12,'Play in Prism');
 assert(options(12)==='Hex'&&!card(12).querySelector('a'),'same Forge version needs matching Technic receipt');
 const hub=document.createElement('details'),open=document.createElement('button'),requests=[];
 open.id='openPrism';let opened=false,changed=true;
 open.onclick=()=>opened=true;document.body.append(open,hub);
 window.harborPackHub(hub,async q=>{
  requests.push(q);
  if(q.Op==='review')return {review:{Game:'1.12.2',Loader:'forge',LoaderVersion:changed?'other':paired.LoaderVersion,
    Files:1,Size:1000,Token:'d'.repeat(64),Warnings:['Trust warning'],Paths:['mods/a.jar']}};
  if(q.Op==='install')return {instance:'Tek'};
  throw Error('Unexpected request');
 },async id=>profiles.push({...paired,ID:id,Technic:'tekkit-2@1.2.6'}),()=>assert(false,'unconfirmed play'),()=>assert(false,'unexpected server setup'));
 assert(!window.harborShowInvitedPack('tekkit-2@1.2.7')&&!hub.open,'unknown release');
 delete state.WorkshopPort;ui.refresh();await flush();
 await click(11,'Play in Prism');await click(11,'Set up Tekkit 2 1.2.6');
 const findInHub=label=>[...hub.querySelectorAll('button')].find(b=>!b.hidden&&b.textContent===label);
 const review=findInHub('Review Tekkit 2 1.2.6');
 assert(opened&&hub.open&&review&&!findInHub('Review Hexxit II 1.6.1')&&!requests.length,'Windows handoff preselects without downloading');
 review.click();await flush();
 assert(!findInHub('Install new instance')&&hub.textContent.includes('no longer matches'),'updated loader stops setup');
 changed=false;review.click();await flush();
 const install=findInHub('Install new instance');
 assert(install&&hub.textContent.includes('Trust warning')&&!findInHub('Set up a server'),'visible local review');
 answer=false;install.click();await flush();
 assert(requests.length===2,'cancelled install');
 answer=true;install.click();await flush();
 assert(requests.length===3&&requests.every(q=>q.Source==='technic'&&q.Project==='tekkit-2'&&q.Version==='1.2.6')&&
  requests[2].Op==='install'&&requests[2].Token==='d'.repeat(64)&&hub.textContent.includes('Return to Friends')&&last.Op==='matches','token-bound install without launch');
 await click(11,'Play in Prism');
 assert(options(11)==='Tek'&&!button(11,'Set up Tekkit 2 1.2.6'),'fresh check after install');
 await click(11,'Launch and join');
 assert(last.Op==='play'&&last.Name==='Tek'&&last.ID==='tek'&&!last.Room,'separate local launch confirmation');
 const Session='GT1.'+'a'.repeat(16)+'.tekkit-2.1.2.6';
 state.Invites.push(invite('gt1',{...paired,Pack:'Tekkit 2 · 1.2.6',Session},false),
  invite('mismatch',{...paired,Pack:'Hexxit II 1.6.1',Session},false));
 ui.refresh();await flush();
 assert(!button(15,'Accept & check pack')&&card(15).textContent.includes('Manual setup'),'mismatched scanned pack blocked');
 await click(14,'Accept & check pack');
 assert(last.Op==='reviewPack'&&last.ID==='gt1'&&button(14,'Install & join')&&!button(14,'Play in Prism')&&
  card(14).textContent.includes('mods/a.jar')&&!card(14).querySelector('img')&&card(14).textContent.includes('on Technic'),'inline client review on acceptance');
 player(14).value='Sam_01';await click(14,'Install & join');
 assert(last.Op==='installPack'&&last.ID==='gt1'&&last.PrismPlayer==='Sam_01'&&last.Key==='approved-local-check'&&!last.Room,'one explicit approval for reviewed release');
 state.PackJob.Previous='verified';ui.refresh();await flush();
 assert(!button(14,'Install & join')&&button(14,'Launch and join')&&card(14).textContent.includes('installed mods match'),'verified profile requires no install');
 state.Invites.push({...invite('custom28',{Loader:'fabric',LoaderVersion:'0.16.14',Version:'1.21.1'},false),CustomDigest:'a'.repeat(128)});
 ui.refresh();await flush();
 assert(card(16).textContent.includes('Custom Fabric pack from host'),'custom disclosure');
 await click(16,'Accept & check pack');
 assert(last.Op==='reviewPack'&&last.ID==='custom28'&&button(16,'Install & join')&&!button(16,'Play in Prism')&&card(16).textContent.includes('mods/demo.jar'),'custom invite review gate');
 Object.assign(state.PackJob,delta);ui.refresh();await flush();compareEarlier(card(16));
 await click(16,'Update & join');
 assert(last.Op==='installPack'&&last.Key==='approved-custom'&&last.ID==='custom28'&&last.Carry.Profile==='Earlier'&&last.Carry.Resources&&last.Carry.Memory&&!last.Carry.Shaders,'local guest approval');
 state.Direct={State:'preparing'};ui.refresh();await flush();
 outage=true;ui.refresh();await flush();
 assert(last.Op==='statusDirect'&&document.querySelector('#directActions button').textContent==='Play as Solo','solo approval during outage');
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
                        + '<script>' + (SOCIAL.parents[1] / 'cmd/harbor/prism-library.js').read_text(encoding='utf8') + '</script>'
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
