"""Read-only Prism checks with the dashboard modal and a mocked, reviewed invite."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

ROOT = Path(__file__).resolve().parents[1] / "windows"
SOCIAL = ROOT / "internal/social"
HOST = ROOT / "cmd/harbor"

HELPERS = r"""
function report(value){
 const xhr=new XMLHttpRequest();
 xhr.open('POST','/result',false);xhr.send(value);
}
window.onerror=(msg,src,line)=>report(msg+' @ '+line);
window.setInterval=()=>0;
const el=id=>document.getElementById(id);
const expect=(ok,why)=>{if(!ok)throw Error(why)};
const wait=async predicate=>{
 for(let i=0;i<100;i++){
  if(predicate())return;
  await new Promise(resolve=>setTimeout(resolve,10));
 }
 throw Error('Timed out: '+predicate);
};
function chooseProfile(select,id){
 select.value=id;select.dispatchEvent(new Event('change'));
}
function attach(input,name,bytes){
 const dt=new DataTransfer();
 dt.items.add(new File([bytes],name));
 input.files=dt.files;input.dispatchEvent(new Event('change'));
}
function fits(box){
 for(const node of [box,...box.querySelectorAll('.pcPair,.pcBody,.pcFiles,li')])
  expect(node.scrollWidth<=node.clientWidth+1,'overflow '+node.className+' '+node.scrollWidth+'/'+node.clientWidth);
}
"""

CHECK = HELPERS + r"""
const a={ID:'opaque-1',Pack:'<img src=x> Personal pack',Version:'1.20.1',Loader:'forge',LoaderVersion:'47.3.0'};
const b={ID:'opaque-2',Pack:'New profile',Version:'1.21',Loader:'fabric',LoaderVersion:'0.16'};
const required={...b,Pack:'Forest Trails 1.4'};
const choose={Profiles:[a,b],State:'choose'};
const difference={Required:required,Selected:a,State:'mismatch',Checked:2,Note:'Choose another profile.',
 Issues:['Different loader.'],Files:[
  {Name:'missing.jar',Status:'missing',Side:'required'},
  {Name:'<img> changed.jar',Status:'changed',Side:'client-only'},
  {Name:'extra.jar',Status:'unknown',Side:'unknown'},
  {Name:'optional.jar',Status:'optional',Side:'optional'},
  {Name:'locked.jar',Status:'unknown',Side:'required'},
  {Name:'a'.repeat(180)+'.jar',Status:'match',Side:'required'}
 ]};
const same={Required:required,Selected:{...b,VerifiedRelease:true},State:'match',Checked:1,Files:[
 {Name:'match.jar',Status:'match',Side:'required'}
]};
let calls=[],answer,respond;
async function communityRequest(data,action){
 expect(action==='profileCheck','wrong route');
 calls.push(data);
 if(answer==='pending')return new Promise(resolve=>respond=resolve);
 if(answer==='error')throw 'Choose another .mrpack.';
 return answer||(data.Profile?difference:choose);
}
const room={Game:'Minecraft',Pack:'Forest Trails',Version:'1.21',Address:'127.0.0.1:25565',Relay:true,
 Session:'GP1.'+'a'.repeat(16)+'.'+'b'.repeat(16)+'.'+'c'.repeat(24)};
const invite={ID:'abc',Room:room,From:'host',To:'guest',Recipient:'pc',Accepted:true};
const requests=[];
const rpc=async q=>{
 requests.push(q);
 if(q.Op==='poll')return {Me:{Name:'guest',Avatar:'x'},Invites:[invite,{...invite,ID:'other'}],
   PackJob:{ID:'abc',State:'review',Title:'Forest Trails',Version:'1.4',Loader:'fabric',LoaderVersion:'0.16',Bytes:123,Total:1}};
 if(q.Op==='compareInvite')return {Comparison:q.Name?same:choose};
 throw Error('Unexpected operation '+q.Op);
};
(async()=>{
 showMods('inspect');
 const box=el('profileCheck'),find=q=>box.querySelector(q);
 const toggle=find('summary'),select=find('select'),file=find('input'),status=find('[role=status]');
 const [check,refresh,remove]=box.querySelectorAll('button');
 expect(toggle.offsetWidth&&toggle.textContent==='Check a Prism profile','standalone summary hidden');
 expect(!calls.length,'eager scan');
 toggle.click();await wait(()=>select.options.length===3);
 expect(!select.value&&check.disabled&&calls.length===1&&calls[0].Profile==='','list only');
 chooseProfile(select,a.ID);
 expect(calls.length===1,'scan before explicit check');
 check.click();await wait(()=>status.textContent==='Profile overview');
 expect(!calls[1].Archive&&!box.querySelector('img'),'profile only');
 attach(file,'file.jar','x');expect(check.disabled,'non-pack');
 attach(file,'empty.mrpack','');expect(check.disabled,'empty file');
 attach(file,'large.mrpack',new Uint8Array(4*1024*1024+1));
 expect(check.disabled&&calls.length===2&&status.textContent.includes('4 MB'),'oversized file');
 attach(file,'test.MRPACK',new Uint8Array([0,127,255]));
 check.click();await wait(()=>status.dataset.result==='mismatch');
 expect(calls[2].Profile===a.ID&&calls[2].Archive==='AH//','archive encoding');
 expect(!box.querySelector('img')&&!box.textContent.includes(a.ID),'unsafe profile text');
 for(const text of ['Forest Trails 1.4','Minecraft 1.20.1','Fabric 0.16','Forge 47.3.0','Missing required files','Changed files',
  'Unlisted mods','Optional files skipped','Matching files','Could not check','Required on your PC only','<img> changed.jar','publisher']){
  expect(box.textContent.includes(text),'missing '+text);
 }
 for(const group of box.querySelectorAll('.pcFiles'))group.open=true;
 fits(box);
 remove.click();expect(!file.files.length&&!find('.pcFiles'),'file removal retained evidence');
 answer='error';check.click();await wait(()=>status.dataset.result==='error');
 expect(!check.disabled&&status.textContent.includes('.mrpack'),'retry after error');
 answer='pending';check.click();expect(check.disabled,'duplicate check allowed');
 chooseProfile(select,b.ID);respond(difference);await Promise.resolve();
 expect(!find('.pcFiles'),'response after switching profile');
 check.click();answer=choose;refresh.click();await wait(()=>!refresh.disabled);
 respond(difference);await Promise.resolve();
 expect(!find('.pcFiles')&&!select.value,'response after refresh');
 chooseProfile(select,b.ID);answer='pending';check.click();
 toggle.click();await wait(()=>!select.options.length);
 respond(difference);await Promise.resolve();
 expect(!find('.pcFiles'),'response after close');
 answer={Profiles:null,Note:'No Prism profiles found.'};
 toggle.click();await wait(()=>status.textContent.includes('No Prism'));
 expect(check.disabled&&!refresh.disabled,'empty list');
 answer=choose;refresh.click();await wait(()=>select.options.length===3);
 showMods('packs');await wait(()=>!find('details').open);
 showMods('prism');toggle.click();await wait(()=>select.options.length===3);
 el('modCentre').close();await wait(()=>!select.options.length);
 expect(!find('details').open,'modal left personal details open');

 startCommunity(rpc);
 await wait(()=>document.querySelectorAll('#socialTabs button').length>=3);
 document.querySelectorAll('#socialTabs button')[2].click();
 const panels=document.querySelectorAll('#liveInvites .ghCheck');
 expect(panels.length===1&&requests.length===1,'only reviewed invite, no eager call');
 const panel=panels[0],summary=panel.querySelector('summary'),picker=panel.querySelector('select');
 expect(summary.offsetWidth&&summary.textContent==='Compare my mods'&&!panel.querySelector('input'),'invite options');
 summary.click();await wait(()=>picker.options.length===3);
 chooseProfile(picker,b.ID);
 panel.querySelector('.go').click();
 await wait(()=>panel.querySelector('[data-result=match]'));
 expect(panel.textContent.includes('install record')&&panel.textContent.includes('Required by invitation'),'release and requirement');
 expect(requests.length===3&&requests.slice(1).every(q=>q.ID==='abc'&&q.Op==='compareInvite'&&Object.keys(q).length===3)
    &&requests[1].Name===''&&requests[2].Name===b.ID,'unexpected invite request');
 fits(panel);
})().then(()=>report('ok'),e=>report(String(e)));
"""


def html():
    host = (HOST / 'host.html').read_text(encoding='utf8')
    style = host.split('<style>', 1)[1].split('</style>', 1)[0]
    dialog = host[host.index('<dialog id="modCentre"'):]
    scripts = [path.read_text(encoding='utf8') for path in (
        SOCIAL / 'profile-check.js', SOCIAL / 'community.js', HOST / 'navigation.js')]
    return ('<!doctype html><style>' + style + '</style><body><main><button id="people"></button>'
            + (SOCIAL / 'panel.html').read_text(encoding='utf8') + '</main>'
            + dialog.split('</dialog>', 1)[0] + '</dialog><script>'
            + '\n;'.join(scripts + [CHECK]) + '</script>').encode()


def workshop():
    page = (ROOT.parent / 'portable/runtime/web/workshop.html').read_text(encoding='utf8')
    check = (SOCIAL / 'profile-check.js').read_text(encoding='utf8')
    # Use the actual workshop startup and fetch wrapper with in-memory owner replies.
    script = r"""
let releaseList, payloads=[];
window.fetch=async(url,options)=>{
 if(url==='/api/workshop')return Response.json({instances:[]});
 if(url!=='/api/profile-check'||options.method!=='POST')throw Error('Unexpected request');
 const q=JSON.parse(options.body);
 payloads.push(q);
 const profile={ID:'linux-1',Pack:'Cozy farm (Flatpak)',Version:'1.21',Loader:'fabric',LoaderVersion:'0.16'};
 if(!q.Profile)return new Promise(resolve=>releaseList=()=>resolve(Response.json({Profiles:[profile]})));
 return Response.json({Selected:profile,State:'unknown',Files:[{Name:'extra.jar',Status:'unknown',Side:'unknown'}]});
};
window.addEventListener('load',async()=>{
 try{
  const box=document.getElementById('profileCheck'),pick=box.querySelector('select');
  const toggle=box.querySelector('summary');
  expect(toggle.offsetWidth&&!payloads.length,'workshop check hidden or automatic');
  toggle.click();await wait(()=>releaseList);
  expect(box.querySelector('input').disabled,'file selector enabled during discovery');
  releaseList();await wait(()=>pick.options.length===2);
  chooseProfile(pick,'linux-1');
  box.querySelector('.go').click();
  await wait(()=>box.textContent.includes('extra.jar'));
  expect(box.textContent.includes('Flatpak')&&JSON.stringify(payloads)==='[{"Profile":""},{"Profile":"linux-1"}]','profile route');
  fits(box);report('ok');
 }catch(e){report(String(e))}
});
"""
    return (page.replace('<script src="/art.js"></script>', '')
            .replace('<script src="/prism-library.js"></script>',
                     '<script>' + (HOST / 'prism-library.js').read_text() + '</script>')
            .replace('<script src="/profile-check.js"></script>',
                     '<script>' + check + '\n;' + HELPERS + script + '</script>')).encode()


def prism():
    host = (HOST / 'host.html').read_text()
    dialog = host[host.index('<dialog id="modCentre"'):].split('</dialog>', 1)[0] + '</dialog>'
    scripts = [(HOST / file).read_text() for file in ('prism-library.js', 'prism.js', 'navigation.js')]
    script = HELPERS + r"""
const instance={name:'Hills',id:'A',minecraft:'1.21',loader:'NeoForge 21.1',lastPlayed:1700000000,playTime:3661};
const other={...instance,name:'Other',id:'B',lastPlayed:0};
let calls=[],late,locked='',accept=false,enabled=false,watching=false,baseline=false,delay=false;
window.confirm=()=>accept;
const picture=document.createElement('canvas').toDataURL().split(',')[1];
const file={name:'Dawn.png',id:'opaque',enabled:true,modified:1643511111,size:2131};
async function call(action,{ID,Players}){
 const fields=JSON.parse(Players);
 calls.push({ID,...fields});
 expect(action==='prismTools','unexpected bridge');
 if(ID==='list')return {profiles:[other,instance]};
 if(ID==='inspect')return {profile:fields.Instance==='A'?instance:other,revision:'abc',locked,
   mods:[{id:'m1',name:'Test',file:'test.jar',size:42,enabled}]};
 if(['watch','clearwatch','detectstatus','working','clearbaseline','diagnose'].includes(ID)){
  if(ID==='watch'||ID==='clearwatch')watching=ID==='watch';
  if(ID==='working'||ID==='clearbaseline')baseline=ID==='working';
  const data={watching,baseline,state:'ready'};
  if(ID==='diagnose'){
   Object.assign(data,{state:'found',changes:['mods','secret'],skipped:true,
    findings:[{code:'java',confidence:'high',source:'report',raw:'secret'},{code:'secret',source:'log'}]});
   if(delay)return new Promise(resolve=>late=()=>resolve(data));
  }
  return data;
 }
 if(ID==='updates')return {updates:[{id:'m1',state:'update',number:'1.0',to:'1.1',type:'release'}],apply:false};
 if(ID==='identify')return {matches:[enabled ? {id:'m1',state:'unknown',
   descriptors:[{loader:'NeoForge',modId:'neo_test',name:'<img> Example',version:'1.5'}]} :
   {id:'m1',state:'matched',source:'curseforge',via:'prism',project:'123',release:'456'}]};
 if(ID==='files'){
  if(fields.section==='worlds')return new Promise(resolve=>late=()=>resolve({files:[{...file,name:'Other world'}]}));
  if(fields.section==='screenshots')return {files:[file]};
  return {files:[{...file,name:'<img>'+'x'.repeat(160)+'.zip'}]};
 }
 if(ID==='picture')return {png:picture};
 if(ID==='pack'||ID==='launch')return {};
 throw Error('Unexpected call');
}
(async()=>{
 initPrismTools();
 showMods('prism');
 const panel=el('prismTools'),find=q=>panel.querySelector(q),tab=section=>find('[data-section='+section+']');
 const pick=find('select'),dialog=el('modCentre');
 await wait(()=>find('.prHero').offsetWidth&&!pick.disabled);
 expect(pick.value==='A'&&find('.prHero').textContent.includes('Last played')&&find('.prHero').textContent.includes('NeoForge'),'recent instance');
 expect(!calls.some(c=>c.ID==='files'||c.ID==='identify'),'eager reads');
 const detect=key=>find('[data-detect='+key+']');
 tab('detective').click();
 await wait(()=>detect('watch'));
 expect(!calls.some(c=>c.ID==='diagnose'),'automatic log check');
 detect('working').click();await wait(()=>detect('clearbaseline'));
 detect('watch').click();await wait(()=>detect('clearwatch'));
 detect('diagnose').click();await wait(()=>find('.prDetective textarea'));
 const summary=find('.prDetective textarea').value;
 expect(summary.includes('Java version mismatch')&&summary.includes('High confidence')&&summary.includes('Enabled mods')
   &&summary.includes('incomplete')&&!summary.includes('secret')&&!summary.includes('Hills'),'private summary');
 find('.prDetective details').open=true;
 [...find('.prEvidence').querySelectorAll('button')].find(b=>b.textContent==='Set up a test copy').click();
 expect(document.activeElement===find('[data-form=copy] input')&&!calls.some(c=>c.ID==='duplicate'),'copy review only');
 find('[data-form=copy]').closest('details').open=false;
 fits(dialog);
 detect('clearwatch').click();await wait(()=>detect('watch'));
 detect('clearbaseline').click();await wait(()=>detect('working')&&!detect('clearbaseline'));
 delay=true;detect('diagnose').click();await wait(()=>late);
 chooseProfile(pick,'B');await wait(()=>!pick.disabled&&find('.prHero').textContent.includes('Other'));
 late();late=null;await Promise.resolve();
 expect(!find('.prDetective textarea')&&find('.prDetective').hidden,'late diagnosis');
 chooseProfile(pick,'A');await wait(()=>!pick.disabled&&find('.prHero').textContent.includes('Hills'));
 find('.prIdentify button').click();
 await wait(()=>find('.prIdentity'));
 const lookup=calls.at(-1);
 expect(lookup.ID==='identify'&&lookup.instance==='A'&&lookup.revision==='abc'&&lookup.source==='local'&&
   !lookup.confirm&&lookup.ids.join()==='m1'&&find('.prIdentity').textContent.includes('CurseForge')&&
   find('.prIdentity').textContent.includes('456'),'identify disabled NeoForge mod');
 const updates=find('.prUpdate'),look=updates.querySelector('button');
 look.click();
 expect(updates.textContent.includes('No enabled mods')&&!calls.some(c=>c.ID==='updates'),'nothing to check');
 enabled=true;
 chooseProfile(pick,'B');
 await wait(()=>!pick.disabled&&find('.prHero').textContent.includes('Other'));
 chooseProfile(pick,'A');
 await wait(()=>!pick.disabled&&find('.prHero').textContent.includes('Hills'));
 find('.prIdentify button').click();
 await wait(()=>find('.prIdentity'));
 expect(find('.prIdentity').textContent.includes('Unverified JAR metadata · NeoForge <img> Example 1.5 (neo_test)') &&
   !find('.prIdentity img') && !panel.querySelectorAll('.prIdentify button')[1].hidden,'offline descriptor hint');
 look.click();
 await wait(()=>updates.querySelector('input[type=checkbox]'));
 const asked=calls.at(-1);
 expect(asked.ID==='updates'&&asked.instance==='A'&&asked.revision==='abc'&&asked.confirm&&asked.ids.join()==='m1'&&
   updates.textContent.includes('1.0')&&updates.textContent.includes('can only be checked')&&updates.querySelector('input').disabled,'check-only response on unsupported profile');
 fits(dialog);
 fits(dialog);
 const launch=find('[data-do=launch]');
 launch.click();
 expect(!calls.some(c=>c.ID==='launch'),'launched without consent');
 accept=true;
 launch.click();
 await wait(()=>!launch.disabled);
 expect(calls.at(-1).ID==='launch'&&calls.at(-1).Revision==='abc'&&calls.at(-1).Confirm,'launch confirmation');
 tab('worlds').click();
 tab('screenshots').click();
 await wait(()=>find('.prRow button'));
 late();
 find('.prRow button').click();
 await wait(()=>find('.prViewer img'));
 expect(document.activeElement.textContent==='Close preview'&&calls.at(-1).file==='opaque','preview ID and focus');
 find('.prViewer button').click();
 expect(!find('.prViewer img')&&document.activeElement.textContent==='Preview','close preview');
 tab('shaders').click();
 await wait(()=>find('.prRow button'));
 expect(!find('.prRow img')&&find('.prRow b').textContent.startsWith('<img>'),'filename injection');
 fits(dialog);
 fits(find('.prRows'));
 find('.prRow button').click();
 await wait(()=>calls.some(c=>c.ID==='pack')&&!pick.disabled);
 const q=calls.find(c=>c.ID==='pack');
 expect(q.confirm&&q.instance==='A'&&q.section==='shaders'&&q.file==='opaque'&&!q.enabled,'save');
 locked='Close Prism first.';
 chooseProfile(pick,'B');
 await wait(()=>!pick.disabled&&find('.prHero').textContent.includes('Other'));
 expect(tab('mods').getAttribute('aria-pressed')==='true','stale tab');
 expect(!find('.prIdentity')&&!find('.prIdentify button').disabled,'clear identities and allow read-only checks');
 tab('resources').click();
 await wait(()=>find('.prRow button'));
 expect(find('.prRow button').disabled&&find('[data-form=memory] button').disabled,'lock');
 fits(dialog);
 report('ok');
})().catch(e=>report(String(e)+' '+e.lineNumber));
"""
    return (host[:host.index('</head>')].replace("default-src 'none';", "default-src 'none'; connect-src 'self';")
            + '</head><body>' + dialog + '<script>' + '\n;'.join(scripts + [script]) + '</script>').encode()


class ProfileCheck(unittest.TestCase):
    @unittest.skipUnless(shutil.which('firefox'), 'Firefox required')
    def test_browser(self):
        pages, results = {'/check': html(), '/workshop': workshop(), '/prism': prism()}, queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path not in pages:
                    return self.send_error(404)
                self.send_response(200)
                self.send_header('Content-Type', 'text/html; charset=utf-8')
                self.send_header('Content-Security-Policy', "default-src 'self' 'unsafe-inline'; img-src 'self' data:")
                self.end_headers()
                self.wfile.write(pages[self.path])

            def do_POST(self):
                if self.path != '/result':
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        for url, width in (('/check', 390), ('/check', 1220), ('/workshop', 390), ('/workshop', 1220),
                           ('/prism', 320), ('/prism', 1220)):
            with self.subTest(url=url, width=width), tempfile.TemporaryDirectory() as work:
                # Allow real file reads and asynchronous details events to complete.
                with subprocess.Popen(['firefox', '--headless', '--no-remote', '--profile', work,
                                       '--width', str(width), '--height', '930',
                                       f'http://127.0.0.1:{server.server_port}{url}'],
                                      stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                                      env=dict(os.environ, HOME=work, TMPDIR=work)) as process:
                    try:
                        self.assertEqual(results.get(timeout=15), 'ok')
                    finally:
                        process.terminate()
                        try:
                            process.wait(timeout=5)
                        except subprocess.TimeoutExpired:
                            process.kill()


if __name__ == '__main__':
    unittest.main()
