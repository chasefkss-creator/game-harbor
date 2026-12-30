"""Exercise the Prism profile library on both launchers in Firefox with a fake host."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parents[1]
HOST = ROOT / 'windows/cmd/harbor'
PAGE = ROOT / 'portable/runtime/web/workshop.html'

SETUP = r"""
function report(value){
 const xhr=new XMLHttpRequest();
 xhr.open('POST','/result',false);xhr.send(value);
}
window.onerror=(msg,src,line)=>report(msg+' @ '+line);
const expect=(ok,why)=>{if(!ok)throw Error(why)};
const wait=async(predicate,why)=>{
 for(let i=0;i<300;i++){
  if(predicate())return;
  await new Promise(resolve=>setTimeout(resolve,10));
 }
 throw Error('Timed out: '+(why||predicate));
};
const mode=location.search.slice(1);
let savedIds=mode?null:['gone','A'];
function change(id,enabled){
 if(mode==='blocked')throw Error('Read only');
 const ids=new Set(savedIds||[]);
 if(enabled)ids.add(id);else ids.delete(id);
 savedIds=[...ids];
 return {favourites:savedIds};
}
const profile=(id,name,lastPlayed)=>({id,name,lastPlayed,minecraft:'1.20.1',loader:'forge',playTime:0,
 revision:'r'+id,playRevision:'r'+id,inventoryRevision:'r'+id,mods:[],linked:0});
const diagnosis={state:'found',findings:[{code:'heap',source:'report',confidence:'high'},{code:'archive',source:'log'},{code:'PRIVATE',source:'jvm'}]};
const host={profiles:[profile('A','Hills',1700000000),profile('B','<img> Other',1735700400000),profile('C','Never',0)],
 launches:[],fail:false,matches:{},lookups:[],failLookup:false};
// Both hosts accept 1-50 file IDs, and only a local lookup may skip approval.
function identify(instance,revision,source,ids,confirm){
 if(source==='isolation'&&!confirm)return {matches:ids.map(id=>({id,fabric:{provides:[id==='B5'?'lib':'main'],requires:id==='B0'?['lib']:[]}}))};
 if(source!=='local'||confirm!==false||revision!=='r'+instance||!ids.length||ids.length>50)throw Error('Bad lookup');
 host.lookups.push(ids.length);
 return {matches:ids.map(id=>({id,state:'unknown',...host.matches[id]})),curseforge:false};
}
"""

LINUX = r"""
window.fetch=async(url,options)=>{
 if(url!=='/api/workshop')throw Error('Unexpected request');
 const q=JSON.parse(options.body||'{}');
 if(q.action==='clientruntime')return Response.json({major:8,bits:32,maximum:4096,hooks:true});
 if(q.action==='liveevents')return Response.json({logs:[{source:'log',modified:Date.now(),events:['heap','PRIVATE']}]});
 if(q.action==='diagnose')return Response.json(diagnosis);
 if(q.action==='detectstatus')return Response.json({state:'ready'});
 if(q.action==='favourite')return Response.json(change(q.instance,q.enabled));
 if(!q.action)return Response.json({libraries:host.libraries,favourites:savedIds,instances:host.profiles,skipped:0,locked:''});
 if(q.action==='identify')return host.failLookup?Response.json({error:'Profile changed.'},{status:409}):
  Response.json(identify(q.instance,q.revision,q.source,q.ids,q.confirm));
 if(q.action==='play'){
  host.launches.push({id:q.instance,revision:q.revision,confirm:q.confirm});
  return host.fail?Response.json({error:'Prism did not open.'},{status:409}):Response.json({ok:true});
 }
 throw Error('Unexpected action '+q.action);
};
const get=id=>document.getElementById(id);
const ui={
 start(){},
 box:()=>get('profileLibrary'),
 picker:()=>get('instance'),
 idle:()=>!get('tools').disabled,
 alert:()=>get('error').textContent,
 status:()=>get('feedback').textContent,
 asked:()=>get('confirm').open,
 answer:yes=>get(yes?'proceed':'cancel').click(),
 prepare(){},
};
"""

WINDOWS = r"""
const el=id=>document.getElementById(id);
let accept=false,prompts=0;
window.confirm=()=>{prompts++;return accept};
async function call(action,{ID,Players}={}){
 if(action==='getPrism'){host.prismPages=(host.prismPages||0)+1;return null}
 const q=JSON.parse(Players);
 if(ID==='leftovers')return {games:[{label:'Running',blocked:'Open window'},
  {label:'Tekkit 2 <img>',program:'javaw.exe',pid:42,id:'opaque'}]};
 if(ID==='endleftover'){
  expect(action==='prismTools'&&q.Confirm===true&&q.Check==='opaque'&&Object.keys(q).length===2,'send only the confirmed ticket');
  return {message:'Cancelled. No game was closed.'};
 }
 if(ID==='packhub'){
  const item={ID:'item',Name:'Test release'};
  const review={Game:'1.20',Files:1,Loader:'Fabric',Size:200,Paths:['mods/example.jar'],Token:'a'.repeat(64)};
  if(!q.pack.Confirm)throw 'No pack confirmation';
  return {search:{packs:[item]},versions:{versions:[item]},review:{review},install:{instance:'B'}}[q.pack.Op];
 }
 if(ID==='clientruntime')return {major:8,bits:32,maximum:4096,hooks:true};
 if(ID==='liveevents')return {logs:[{source:'log',modified:Date.now(),events:['heap','PRIVATE']}]};
 if(ID==='diagnose')return diagnosis;
 if(ID==='detectstatus')return {state:'ready'};
 if(ID==='favourite')return change(q.Instance,q.Enabled);
 if(ID==='list')return {libraries:host.libraries,favourites:savedIds,profiles:host.profiles.map(p=>({...p})),skipped:0};
 if(ID==='inspect'){
  const found=host.profiles.find(p=>p.id===q.Instance);
  if(!found)throw 'Profile not found.';
  return {profile:found,revision:found.revision,mods:found.mods,linked:found.linked,locked:''};
 }
 if(ID==='identify'){
  if(host.failLookup)throw 'Profile changed.';
  return identify(q.Instance??q.instance,q.Revision??q.revision,q.Source??q.source,q.IDs??q.ids,q.Confirm??q.confirm);
 }
 if(ID==='launch'){
  host.launches.push({id:q.Instance,revision:q.Revision,confirm:q.Confirm});
  if(host.fail)throw 'Prism did not open.';
  return {};
 }
 throw 'Unexpected action '+ID;
}
const find=q=>el('prismTools').querySelector(q);
const ui={
 start(){initPrismTools();showMods('prism')},
 box:()=>find('[data-part=library]'),
 picker:()=>find('[data-field=instance]'),
 idle:()=>!ui.picker().disabled,
 alert:()=>find('[data-part=all] > [role=alert]').textContent,
 status:()=>find('[data-part=all] > [role=status]').textContent,
 asked:()=>prompts>0,
 // confirm() blocks, so the answer has to be chosen before Play is selected.
 prepare(yes){accept=yes;prompts=0},
 answer(){},
};
"""

CHECK = r"""
(async()=>{
 // A PC that has never opened Prism, such as one set up from an invite link.
 if(mode==='new'){
  host.profiles=[];
  ui.start();
  const root=document.getElementById('prismTools'),get=root.querySelector('[data-do=getprism]');
  await wait(()=>!get.hidden&&!get.disabled&&ui.status().includes('open it once'),'Prism setup offered');
  expect(ui.status().includes('Find & install modpacks')&&!ui.alert(),'new PC guidance');
  expect(root.querySelector('[data-part=catalog] summary').getClientRects().length,'modpack installer reachable');
  get.click();
  await wait(()=>host.prismPages===1&&!get.disabled,'Prism download page');
  return;
 }
 ui.start();
 const box=ui.box(),rows=()=>[...box.querySelectorAll('.plRow')];
 const ids=()=>rows().map(row=>row.dataset.id).join();
 const button=(id,act)=>rows().find(row=>row.dataset.id===id).querySelector('[data-act='+act+']');
 const view=name=>box.querySelector('[data-view='+name+']').click();
 const search=box.querySelector('input');
 const find=text=>{search.value=text;search.dispatchEvent(new Event('input'))};
 const saved=()=>savedIds;
 const settled=()=>wait(ui.idle,'host stayed busy');
 await wait(()=>rows().length===3&&ui.idle(),'library did not load');
 if(location.pathname==='/windows'){
  const panel=document.querySelector('#prismTools [data-recovery]');
  panel.querySelector('button').click();
  await wait(()=>panel.textContent.includes('Tekkit 2'),'missing hidden client');
  const [open,hidden]=panel.querySelectorAll('div.panel');
  expect(open.textContent.includes('Open window')&&!open.querySelector('button')&&!panel.querySelector('img'),'visible game and safe labels');
  const end=[...hidden.querySelectorAll('button')].find(b=>b.textContent.includes('Force quit'));
  end.click();
  await wait(()=>panel.textContent.includes('Cancelled.'),'missing cancellation result');
  expect(!panel.querySelector('div.panel'),'consumed game choices cleared');
 }
 expect(!box.querySelector('img')&&box.textContent.includes('<img> Other'),'names are text');
 expect(box.scrollWidth<=box.clientWidth+1,'overflow');
 if(location.hash){
  const panel=document.getElementById('prismCatalog');
  const choices=[...panel.querySelectorAll('[data-pack=pairs] button')].filter(b=>!b.hidden);
  expect(panel.open&&panel.querySelector('[data-pack=source]').value==='technic'&&choices.length===1&&
    choices[0].textContent==='Review Hexxit II 1.6.1'&&!panel.querySelector('[data-pack=review]').childElementCount,
    'Linux guest link opens only the requested review choice');
 }

 if(mode){
  expect(ids()==='B,A,C'&&box.textContent.includes('couldn’t be read'),'unreadable storage is reported');
  button('C','star').click();await new Promise(r=>setTimeout(r,30));
  expect(ids()==='C,B,A'&&button('C','star').getAttribute('aria-pressed')==='true','favourite works in this window');
  if(mode==='blocked')expect(box.textContent.includes('can’t be saved'),'no false save');
  else expect(saved().join()==='C'&&!box.textContent.includes('couldn’t be read'),'damaged storage recovers');
  return;
 }

 const hub=document.querySelector('#prismTools [data-part=catalog]');
 if(hub){
  hub.open=true;
  ui.prepare(true);
  for(const title of ['Search','Show releases','Review files','Install new instance','Play Test release']){
   const btn=()=>[...hub.querySelectorAll('button')].find(b=>b.textContent===title&&!b.disabled);
   await wait(btn,'missing '+title);
   if(title.startsWith('Play'))break;
   btn().click();
  }
  expect(ui.picker().value==='B'&&!host.launches.length,'selected new pack without launch');
  hub.open=false;
 }
 expect(ids()==='A,B,C','favourites first, then recent');
 expect(box.textContent.includes('1 favourite isn’t available'),'missing favourite');
 view('recent');expect(ids()==='B,A','recent uses Prism launch times');
 find('other');expect(ids()==='B','search by name');
 find('nothing');expect(!rows().length&&box.textContent.includes('No profiles match'),'no matches');
 find('');view('favourites');expect(ids()==='A','favourites');
 view('all');
 button('B','star').focus();button('B','star').click();await new Promise(r=>setTimeout(r,30));
 expect(ids()==='B,A,C'&&saved().join()==='gone,A,B','favourite saved, missing one kept');
 expect(document.activeElement===button('B','star'),'keyboard focus kept');
 [...box.querySelectorAll('button')].find(b=>b.textContent.startsWith('Forget')).click();await wait(()=>saved().length===2);
 expect(saved().join()==='A,B'&&!box.textContent.includes('isn’t available'),'forget missing');

 button('A','select').click();await settled();
 expect(ui.picker().value==='A'&&rows().find(r=>r.dataset.id==='A').getAttribute('aria-current')==='true','select');
 expect(!host.launches.length,'select never launches');

 ui.prepare(false);button('B','play').click();await settled();
 expect(ui.asked()&&ui.picker().value==='B','play asks first');
 ui.answer(false);
 expect(!host.launches.length&&!ui.status().includes('Sent'),'cancel does not launch');

 ui.prepare(true);button('B','play').click();await settled();
 ui.answer(true);await settled();
 expect(JSON.stringify(host.launches)==='[{"id":"B","revision":"rB","confirm":true}]','confirmed launch');
 expect(ui.status()==='Sent to Prism Launcher.','sent');

 host.fail=true;
 ui.prepare(true);button('A','play').click();await settled();
 ui.answer(true);await settled();
 expect(host.launches.length===2&&ui.alert().includes('did not open')&&!ui.status().includes('Sent'),'failure is not success');
 host.fail=false;

 host.profiles.find(p=>p.id==='A').linked=1;
 host.profiles.find(p=>p.id==='A').playRevision='';
 ui.prepare(true);button('A','play').click();await settled();
 expect(ui.alert().includes('can’t be played')&&!ui.asked()&&host.launches.length===2,'unplayable profile');

 host.profiles=host.profiles.filter(p=>p.id!=='C');
 ui.prepare(true);button('C','play').click();await settled();
 expect(ui.alert().includes('no longer available')&&!ui.asked()&&host.launches.length===2,'stale profile never launches a fallback');
 expect(ids()==='B,A','stale row removed');

 const panel=box.querySelector('.plCompare'),[first,second]=panel.querySelectorAll('select');
 const result=panel.querySelector('[role=status]'),go=panel.querySelector('button');
 const choose=(picker,id)=>{picker.value=id;picker.dispatchEvent(new Event('change'))};
 const compare=async()=>{go.click();await settled();await new Promise(r=>setTimeout(r,30))};
 const group=title=>{
  const heading=[...panel.querySelectorAll('h3')].find(h=>h.textContent.startsWith(title));
  return heading?heading.nextElementSibling.textContent:'';
 };
 panel.open=true;
 expect(!panel.hidden&&first.value!==second.value,'two different profiles offered');
 choose(first,'A');choose(second,'A');await compare();
 expect(result.textContent.includes('two different')&&!host.lookups.length,'same profile refused');

 const add=(id,key,file,match={},enabled=true,name=file.slice(0,-4),version='')=>{
  host.profiles.find(p=>p.id===id).mods.push({id:id+key,file,name,version,enabled,size:1});
  host.matches[id+key]=match;
 };
 const record=(project,release,number)=>({state:'matched',source:'modrinth',project,release,number,via:'prism'});
 const jar=(modId,version)=>({state:'unknown',descriptors:[{loader:'Forge',modId,name:modId,version}]});
 add('A','1','sodium-5.jar',record('p1','r5','0.5'),true,'Sodium');
 add('B','1','sodium-6.jar',record('p1','r6','0.6'),true,'Sodium');
 add('A','2','same.jar',record('p2','r1','1.0'));add('B','2','renamed.jar',record('p2','r1','1.0'));
 add('A','3','lithium-old.jar',jar('lithium','2.0'));add('B','3','lithium-new.jar',jar('lithium','2.1'));
 add('A','4','<img src=x>.jar');add('B','4','right.jar');
 add('A','5','switched.jar');add('B','5','switched.jar',{},false);
 add('A','6','mystery.jar');add('B','6','mystery.jar');
 add('A','7','twin-1.jar',jar('twin','1'));add('A','8','twin-2.jar',jar('twin','2'));add('B','7','twin-3.jar',jar('twin','3'));
 // The record for this file failed its check, so the recorded version is not evidence.
 add('A','9','stale.jar',{state:'stale'},true,'Stale','9.9');add('B','9','stale.jar',{state:'stale'},true,'Stale','9.9');
 // Matching names and version labels alone do not establish shared identity.
 add('A','weak','unrelated-a.jar',{descriptors:[{loader:'Forge',name:'Example',modId:'one',version:'1'}]});
 add('B','weak','unrelated-b.jar',{descriptors:[{loader:'Forge',name:'Example',modId:'two',version:'1'}]});
 add('A','multi','multi.jar',{descriptors:[{loader:'Forge',name:'Multi',modId:'forge_id',version:'1'}]});
 add('B','multi','multi.jar',{descriptors:[{loader:'Fabric',name:'Multi',modId:'fabric-id',version:'1'}]});
 add('A','n1','namesake-a.jar',record('p8','r1','1'),true,'Namesake');add('B','n1','namesake-b.jar',record('p9','r1','1'),true,'Namesake');
 for(let i=0;i<60;i++){add('A','b'+i,'bulk'+i+'.jar',record('b'+i,'r','1'));add('B','b'+i,'bulk'+i+'.jar',record('b'+i,'r','1'))}
 host.profiles.find(p=>p.id==='B').minecraft='1.21.1';
 choose(second,'B');await compare();
 const changed=group('Different versions');
 expect(changed.includes('Hills: 0.5')&&changed.includes('<img> Other: 0.6')&&changed.includes('lithium-new.jar')&&!changed.includes('same'),'versions: '+changed);
 expect(group('Only in Hills').includes('<img src=x>')&&group('Only in Hills').includes('Turned off in <img> Other')&&
  group('Only in Hills').includes('namesake-a')&&!group('Only in Hills').includes('twin'),'only in first: '+group('Only in Hills'));
 expect(group('Only in <img> Other').includes('right.jar')&&group('Only in <img> Other').includes('namesake-b')&&
  !group('Only in <img> Other').includes('switched'),'only in second');
 const check=group('Check manually');
 expect(check.includes('mystery')&&check.includes('twin-1')&&check.includes('twin-3')&&check.includes('stale')&&!check.includes('9.9'),'unproven: '+check);
 expect(group('Only in Hills').includes('unrelated-a.jar')&&group('Only in <img> Other').includes('unrelated-b.jar'),'unverified namesakes');
 expect(check.includes('multi.jar'),'different loaders require review');
 expect(result.textContent==='9 differences · 6 to check · 61 with the same version','summary: '+result.textContent);
 expect(panel.textContent.includes('1.21.1')&&panel.textContent.includes('1 linked or unreadable mod was left out'),'context');
 expect(host.lookups.length===4&&host.lookups[0]===50&&!panel.querySelector('img'),'batched, text only');
 expect(document.activeElement===result&&box.scrollWidth<=box.clientWidth+1&&host.launches.length===2,'focus, layout, read-only');

 host.failLookup=true;await compare();
 expect(ui.alert().includes('Profile changed')&&!result.textContent&&!panel.querySelector('h3'),'failure shows no partial result');
 host.failLookup=false;await compare();
 expect(panel.querySelector('h3')&&!ui.alert(),'retry');
 button('B','select').click();await settled();
 expect(!panel.querySelector('h3')&&!result.textContent&&first.value==='A'&&second.value==='B','reread profile clears old result, keeps choices');

 // Isolate a mod in a disposable copy. The wizard only reads the inspected mod list.
 const source=host.profiles.find(p=>p.id==='B'),longName='d'.repeat(180)+'.jar';
 source.mods=['<img>.jar','a.jar','b.jar','c.jar',longName,'library.jar','off.jar'].map((file,i)=>
   ({id:'B'+i,file,name:file,size:1,enabled:i!==6}));
 source.loader='fabric';
 const original=JSON.stringify(source.mods);
 const guide=()=>document.querySelector('.prIsolation');
 const openGuide=async()=>{
  document.querySelector('[data-section=detective]').click();
  await wait(guide);
  guide().open=true;
 };
 const press=text=>[...guide().querySelectorAll('button')].find(b=>b.textContent===text).click();
 const off=()=>[...guide().querySelectorAll('li')].map(item=>item.textContent).join();
 button('B','select').click();await settled();
 const java=document.querySelector('.prClient');
 java.open=true;
 await wait(()=>java.textContent.includes('Last recorded Java 8'));
 expect(java.textContent.includes('Recommended 21')&&java.textContent.includes('Custom launch commands'),'Java check');
 await openGuide();
 const live=document.querySelector('.prLive');
 live.open=true;
 await wait(()=>live.textContent.includes('Java heap exhausted'));
 expect(!live.textContent.includes('PRIVATE'),'live redaction');
 live.open=false;
 press('Keep required libraries on');
 await wait(()=>guide().textContent.includes('Keeping 1 required'));
 press('Select all');
 expect(guide().querySelector('input:disabled:not(:checked)'),'required mod kept');
 const checks=[...guide().querySelectorAll('input')];
 expect(checks.length===6&&!guide().querySelector('img')&&!guide().textContent.includes('off.jar'),'only enabled files as text');
 press('Clear selection');
 expect(guide().querySelector('button:disabled'),'empty selection');
 checks.slice(0,5).forEach(c=>c.click());
 press('My copy has the same crash');
 expect(off()==='<img>.jar,a.jar,b.jar'&&document.activeElement.textContent.includes('Test 1'),'first half and focus');
 document.querySelector('[data-detect=diagnose]').click();
 await wait(()=>document.querySelector('.prDetective textarea'));
 expect(!document.querySelector('.prDetective textarea').value.includes('.jar')&&off()==='<img>.jar,a.jar,b.jar','private summary, guide kept');
 const repair=label=>[...document.querySelectorAll('.prEvidence button')].find(b=>b.textContent===label);
 expect(repair('Review installed mods')&&!document.querySelector('.prEvidence').textContent.includes('PRIVATE'),'archive repair and private evidence');
 java.open=false;repair('Check Java and memory').click();
 expect(java.open,'open local runtime checks');
 repair('Review memory settings').click();
 if(location.pathname==='/linux'){
  expect(document.querySelector('#confirm').open&&!document.querySelector('#memoryFields').hidden,'Linux memory confirmation');
  document.querySelector('#cancel').click();
 }else{
  const mem=document.querySelector('[data-form="memory"]');
  expect(mem.closest('details').open&&document.activeElement===mem.elements.override,'Windows memory review');
 }
 press('Different error or missing dependency');
 expect(off()==='<img>.jar,a.jar,b.jar'&&guide().textContent.includes('Test inconclusive'),'unrelated error');
 press('Same crash');expect(off()==='c.jar','other half');
 press('Back');expect(off()==='<img>.jar,a.jar,b.jar','undo');
 press('Crash stopped');expect(off()==='<img>.jar,a.jar','suspect group');
 press('Same crash');expect(off()==='b.jar','single suspect');
 press('Crash stopped');expect(guide().textContent.includes('Possible contributor'),'possible cause');
 press('Back');press('Same crash');
 expect(guide().textContent.includes('No single mod isolated'),'inconsistent evidence');
 press('Start over');press('My copy has the same crash');press('Same crash');press('Same crash');
 expect(off()===longName&&guide().scrollWidth<=guide().clientWidth+1,'long name fits');
 expect(JSON.stringify(source.mods)===original&&host.launches.length===2,'guide is read only');
 button('A','select').click();await settled();
 await openGuide();
 expect(guide().textContent.includes('linked or unreadable')&&!guide().querySelector('input,li'),'linked files and stale guide');

 let opened;
 window.harborOpenPrismEditor=(id,ref)=>opened=[id,ref];
 host.libraries=[{label:'Additional 1',available:true,profiles:[
  {id:'A',name:'Shadowed',shadowed:true},{id:'D',name:'Extra',ref:'opaque',group:'<img> Group'}]}];
 button('A','select').click();await settled();
 find('additional 1');
 expect(rows().length===2&&!box.querySelector('img'),'search secondary library');
 expect(rows().find(r=>r.textContent.includes('Shadowed')).querySelector('button')===null,'shadowed ID has no actions');
 const groups=box.querySelector('select[aria-label="Filter by Prism group"]');
 groups.value='<img> Group';groups.dispatchEvent(new Event('change'));
 expect(rows().length===1&&rows()[0].querySelectorAll('button').length===1,'group filter and read-only actions');
 rows()[0].querySelector('button').click();
 expect(opened.join()===',opaque','editor receives only the opaque reference');

})().then(()=>report('ok'),error=>report(String(error)+' @ '+error.lineNumber));
"""


def linux():
    page = PAGE.read_text(encoding='utf8')
    library = (PAGE.parent / 'prism-library.js').read_text(encoding='utf8')
    return (page.replace('<script src="/art.js"></script>', '')
            .replace('<script src="/prism-library.js"></script>', f'<script>{library}\n;{SETUP}{LINUX}</script>')
            .replace('<script src="/profile-check.js"></script>', '')
            .replace('</body>', f'<script>{CHECK}</script></body>')).encode()


def windows():
    page = (HOST / 'host.html').read_text(encoding='utf8')
    dialog = page[page.index('<dialog id="modCentre"'):].split('</dialog>', 1)[0] + '</dialog>'
    scripts = [(HOST / name).read_text(encoding='utf8') for name in ('prism-library.js', 'prism.js', 'navigation.js')]
    recovery = (HOST / 'prism_recovery_windows.go').read_text(encoding='utf8')
    scripts.append(recovery.split('const prismRecoveryJS = `', 1)[1].split('`', 1)[0])
    head = page[:page.index('</head>')].replace("default-src 'none';", "default-src 'none'; connect-src 'self';")
    # The checks get their own scope because both parts name a helper "find".
    return (head + '</head><body>' + dialog + '<script>'
            + '\n;'.join([SETUP + WINDOWS, *scripts, CHECK]) + '</script></body></html>').encode()


def shared(path):
    text = path.read_text(encoding='utf8')
    return text[text.index('// BEGIN profile library.'):text.index('// END profile library.')]


class PrismLibrary(unittest.TestCase):
    def test_same_library(self):
        self.assertEqual(shared(PAGE), shared(HOST / 'prism.js'))

    @unittest.skipUnless(shutil.which('firefox'), 'Firefox required')
    def test_browser(self):
        pages, results = {'/linux': linux(), '/windows': windows()}, queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                page = pages.get(self.path.split('?')[0])
                if page is None:
                    return self.send_error(404)
                self.send_response(200)
                self.send_header('Content-Type', 'text/html; charset=utf-8')
                self.send_header('Content-Security-Policy', "default-src 'self' 'unsafe-inline'; img-src 'self' data:")
                self.end_headers()
                self.wfile.write(page)

            def do_POST(self):
                if self.path != '/result':
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        for page in pages:
            for query, width in (('', 320), ('', 1220), ('?blocked', 390), ('?damaged', 390), ('?new', 390)):
                if page == '/linux' and query == '?new':
                    continue
                if page == '/linux' and width == 320:
                    query += '#guest-pack=hexxit-ii@1.6.1'
                with self.subTest(page=page, query=query, width=width), tempfile.TemporaryDirectory() as work:
                    with subprocess.Popen(['firefox', '--headless', '--no-remote', '--profile', work,
                                           '--width', str(width), '--height', '930',
                                           f'http://127.0.0.1:{server.server_port}{page}{query}'],
                                          stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                          env=dict(os.environ, HOME=work, TMPDIR=work)) as process:
                        try:
                            self.assertEqual(results.get(timeout=20), 'ok')
                        finally:
                            process.terminate()
                            try:
                                process.wait(timeout=5)
                            except subprocess.TimeoutExpired:
                                process.kill()


if __name__ == '__main__':
    unittest.main()
