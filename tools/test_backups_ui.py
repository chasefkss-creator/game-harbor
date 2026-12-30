"""The Backups page in a real browser, on both apps' markup. No saves or drives are touched."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

BASE = Path(__file__).resolve().parents[1]
WEB = BASE/'portable/runtime/web'
WIN = BASE/'windows/cmd/harbor'

MOCK = r"""
const calls=[], now=Date.now(), hour=36e5;
const copy=(id,ago,kind,extra={})=>({id,at:now-ago*hour,bytes:34e6,kind,pinned:false,fixed:false,...extra});
let worlds=[
 {game:'valheim',id:'v',name:'<img> Longhouse',status:'',lastGood:now-3*hour,copies:[copy('v2',3,'good'),copy('v1',30,'good',{pinned:true})]},
 {game:'zomboid',id:'z',retention:6,separateStarts:true,name:'Muldraugh',status:'crashed',lastGood:now-50*hour,copies:[copy('z2',1,'start'),copy('z1',50,'good')]},
 {game:'minecraft',id:'m',name:'Family world',status:'running',lastGood:now-9*hour,copies:[copy('m1',9,'manual',{fixed:true,bytes:2.4e9})]},
 {game:'terraria',id:'t',name:'New dig',status:'',lastGood:0,copies:[]},
 {game:'prism',id:'p',name:'Solo World',instance:'Prism Pack',canBackup:true,copies:[copy('p1',1,'after')]}];
if(scenario==='?empty')worlds=[];
let job={busy:false,message:'',error:'',done:0,total:0}, polls=0, fail='';
const drives=scenario==='?empty'?{drives:[],copies:[]}:{drives:[{id:'E',label:'USB stick (E:)',free:64e9},{id:'F',label:'Tiny (F:)',free:1e6}],
 copies:[{drive:'E',folder:'a',game:'valheim',world:'Longhouse',kind:'good',at:now-80*hour,bytes:33e6,usable:true},
  {drive:'E',folder:'b',game:'palworld',world:'Elsewhere',kind:'good',at:now-90*hour,bytes:33e6,usable:false}],unreadable:1};
async function backend(action,fields){
  calls.push({action,...fields});
  if(action==='list')return JSON.parse(JSON.stringify({worlds,warnings:[],job}));
  if(action==='serverPlan')return {version:'1.21.4',choices:[{id:'vanilla',label:'Vanilla'},{id:'pack1',label:'My pack'}]};
  if(action==='drives')return JSON.parse(JSON.stringify(drives));
  if(action==='job'){
    if(job.busy&&++polls>1)job={...job,busy:false,message:fail?'':'Finished '+job.kind,error:fail,done:100};
    return {...job};
  }
  if(action==='retention'){worlds.find(w=>w.id===fields.world).retention=fields.retention;return {};}
  if(action==='pin'){worlds.find(w=>w.id===fields.world).copies.find(c=>c.id===fields.copy).pinned=fields.pinned;return {};}
  polls=0;job={id:(job.id||0)+1,busy:true,message:'Working on '+action,error:'',done:40,total:100,kind:action};
  if((action==='restore'&&fields.game==='prism')||action==='play')job.restored={id:'restoreKey',folder:'Copy 2',title:'<img> Home',instance:'Pack',label:'Prism Pack'};
  return {id:job.id};
}
"""
CHECK = r"""
(async()=>{
  const wait=async(test,why)=>{for(let i=0;i<120;i++){if(test())return;await new Promise(r=>realTimeout(r,25));}throw Error('timed out: '+why+' / '+state.textContent+' / '+JSON.stringify(calls.slice(-3))+' / '+root.textContent.slice(0,500));};
  const assert=(ok,why)=>{if(!ok)throw Error(why);};
  const root=document.querySelector('.bk'), dialog=document.querySelector('.bkDialog'), state=root.querySelector('.bkState');
  const find=(where,label)=>[...where.querySelectorAll('button')].find(b=>b.textContent===label);
  const click=(where,label)=>{const b=find(where,label);assert(b&&!b.disabled,'no button '+label+' '+where.textContent.slice(0,400)+' disabled='+b?.disabled);b.click();};
  const last=action=>calls.filter(c=>c.action===action).at(-1);
  const cards=()=>[...root.querySelectorAll('.bkWorld')];
  const fits=()=>assert(document.documentElement.scrollWidth<=innerWidth,'page overflow '+document.documentElement.scrollWidth+'>'+innerWidth);
  if(scenario==='?empty'){
    await wait(()=>root.textContent.includes('Your worlds will appear here'),'empty');
    click(root,'Check my drives');
    await wait(()=>root.textContent.includes('No other drive found'),'no drives');
    fits();return;
  }
  await wait(()=>cards().length===5,'worlds');
  assert(!root.querySelector('img'),'name escaped');
  const [crashed,vikings]=[cards().find(c=>c.textContent.includes('Muldraugh')),()=>cards().find(c=>c.textContent.includes('Longhouse'))];
  assert(cards()[0]===crashed&&crashed.textContent.includes('ended unexpectedly'),'crashed world first');
  assert(cards().every(c=>!c.open),'closed to begin with');
  assert(root.textContent.includes('No good save yet')&&root.textContent.includes('Running now'),'states');
  vikings().querySelector('summary').click();crashed.querySelector('summary').click();
  await wait(()=>vikings().open,'open');
  fits();
  assert(!find(vikings(),'Change limit'),'only supported games');
  click(crashed,'Change limit');
  assert(dialog.open&&find(dialog,'Keep 6 per group (current)').disabled,'current limit');
  click(dialog,'Cancel');
  assert(!last('retention'),'cancel leaves limit alone');
  click(crashed,'Change limit');click(dialog,'Keep 12 per group');
  await wait(()=>cards()[0].open&&cards()[0].textContent.includes('Keep the latest 12 per group'),'updated retention');
  assert(last('retention').world==='z'&&last('retention').game==='zomboid'&&last('retention').retention===12,'limit request');
  click(vikings(),'Keep forever');
  await wait(()=>vikings().querySelectorAll('[aria-pressed=true]').length===2&&vikings().open,'pinned and still open');
  assert(last('pin').copy==='v2'&&last('pin').pinned===true,'pin request');
  click(vikings(),'Restore as a new copy');
  const input=dialog.querySelector('input');
  assert(dialog.open&&/^[A-Za-z0-9][A-Za-z0-9 _-]{0,31}$/.test(input.value),'safe name '+input.value);
  input.value='';click(dialog,'Restore');
  assert(dialog.open&&!last('restore'),'name needed');
  input.value='Second hall';click(dialog,'Restore');
  await wait(()=>state.querySelector('progress'),'progress');
  assert(last('restore').name==='Second hall'&&last('restore').copy==='v2'&&find(root,'Refresh').disabled,'busy');
  await wait(()=>state.textContent==='Finished restore','restore done');
  assert(changes===1&&!find(root,'Play restored world'),'other pages told, no Prism action for server worlds');
  click(vikings(),'Save to another drive');
  await wait(()=>dialog.open,'drive choice');
  const picks=[...dialog.querySelectorAll('.bkPick')];
  assert(picks.length===2&&!picks[0].disabled&&picks[1].disabled,'full drive refused');
  picks[0].click();
  await wait(()=>state.textContent==='Finished export','export done');
  assert(last('export').drive==='E'&&changes===1,'export');
  assert(root.textContent.includes('Elsewhere')&&[...root.querySelectorAll('.bkDrives li button')].length===2,'other app copies only listed');
  assert(root.querySelector('.bkDrives').textContent.includes('1 folder in Game Harbor Backups could not be read'),'unreadable copy reported');
  click(root.querySelector('.bkDrives'),'Check copy');
  await wait(()=>state.textContent.includes('Longhouse')&&state.textContent.includes('Finished check')&&!find(root,'Refresh').disabled,'drive copy checked');
  assert(last('check').drive==='E'&&last('check').folder==='a'&&changes===1&&!last('import')&&!dialog.open,'check adds nothing');
  fits();
  fail='This copy is damaged.';
  click(root.querySelector('.bkDrives'),'Bring back');click(dialog,'Bring back');
  await wait(()=>state.textContent===fail&&state.classList.contains('bad'),'failure shown');
  assert(last('import').folder==='a'&&changes===1&&!find(root,'Refresh').disabled,'ready again');
  const solo=cards().find(c=>c.textContent.includes('Solo World'));
  assert(solo.textContent.includes('Prism Pack')&&solo.textContent.includes('After play'),'Prism backup shown');
  solo.querySelector('summary').click();
  assert(!find(vikings(),'Verify copy'),'server verification unavailable');
  click(solo,'Verify copy');
  await wait(()=>state.textContent.includes('Solo World')&&state.textContent.includes(fail)&&state.classList.contains('bad')&&!find(root,'Refresh').disabled,'verification failed');
  assert(last('verify').game==='prism'&&last('verify').world==='p'&&last('verify').copy==='p1','verify Prism request');
  fail='';
  click(cards().find(c=>c.textContent.includes('Solo World')),'Verify copy');
  await wait(()=>state.textContent.includes('Finished verify'),'verification done');
  assert(changes===1&&!dialog.open,'verification leaves worlds alone');
  fits();
  click(cards().find(c=>c.textContent.includes('Solo World')),'Back up now');
  await wait(()=>state.textContent==='Finished manual','manual Prism backup done');
  assert(last('manual').game==='prism'&&last('manual').world==='p','manual Prism request');
  click(cards().find(c=>c.textContent.includes('Solo World')),'Restore as a new copy');
  dialog.querySelector('input').value='Copy 2';click(dialog,'Restore');
  await wait(()=>state.textContent==='Finished restore','Prism restored');
  const result=root.querySelector('.bkRestore');
  assert(!last('play')&&result.textContent.includes('Copy 2')&&result.textContent.includes('<img> Home')&&!result.querySelector('img')&&result.textContent.includes('Singleplayer'),'folder and title, explicit play');
  click(result,'Play restored world');
  await wait(()=>state.textContent==='Finished play','play requested');
  assert(last('play').world==='restoreKey'&&last('play').quick&&last('play').confirm&&!last('play').folder,'opaque target');
  click(result,'Launch normally');
  await wait(()=>state.textContent==='Finished play'&&!find(root,'Refresh').disabled,'normal launch requested');
  assert(last('play').quick===false,'normal launch');
  click(cards().find(c=>c.textContent.includes('Solo World')),'Copy to server');
  await wait(()=>dialog.open,'server plan');
  assert(dialog.textContent.includes('1.21.4')&&!dialog.querySelector('select').value,'pack selection required');
  fits();
  click(dialog,'Cancel');
  assert(!last('serverCopy'),'cancelled');
  click(cards().find(c=>c.textContent.includes('Solo World')),'Copy to server');
  await wait(()=>dialog.open,'second plan');
  dialog.querySelector('select').value='pack1';click(dialog,'Create server copy');
  await wait(()=>state.textContent==='Finished serverCopy','server created');
  const req=last('serverCopy');
  assert(req.template==='pack1'&&req.copy==='p1'&&req.world==='p'&&req.version==='1.21.4'&&req.confirm,'server request');
  fits();
})().then(()=>report('ok'),e=>report(String(e)));
function report(value){const xhr=new XMLHttpRequest();xhr.open('POST','/result',false);xhr.send(value);}
"""
CLOCK = "const scenario=location.search,realTimeout=setTimeout.bind(window);let changes=0;window.setTimeout=(f,n,...a)=>realTimeout(f,Math.min(n||0,60),...a);"


def linux():
    page = (WEB/'backups.html').read_text()
    page = page.replace('</head>', f'<script>{CLOCK}{MOCK}window.fetch=async(url,o)=>{{const {{action,...rest}}=JSON.parse(o.body);'
                        "const v=await backend(action,rest);return{ok:true,json:async()=>v}};</script></head>")
    # The page itself has nothing else to update, so count the calls here.
    page = page.replace("  return result;\n}).load();", "  return result;\n}, () => changes++).load();")
    assert 'changes++' in page
    return page.replace('</body>', f'<script>{CHECK}</script><link rel="stylesheet" href="/hold"></body>')


def windows():
    """The real dashboard styles around the real panel."""
    page = (WIN/'host.html').read_text()
    style = page[page.index('<style>'):page.index('</style>')+8]
    script = (WIN/'backups.js').read_text()
    return (f'<!doctype html><html lang="en"><meta charset="utf-8"><meta name="viewport" content="width=device-width">{style}<body><main>'
            f'<section class="workArea" id="backupsPanel"></section></main><script>{CLOCK}{MOCK}</script><script>{script}</script>'
            f'<script>mountBackups(document.getElementById("backupsPanel"),backend,()=>changes++).load();{CHECK}</script><link rel="stylesheet" href="/hold"></body></html>')


class BackupsBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which('firefox'), 'Firefox required')
    def test_backups(self):
        results, finished = queue.Queue(), threading.Event()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                name = self.path.split('?')[0]
                if name == '/hold':  # Firefox exits once the page has loaded, so the checks finish first.
                    finished.wait(30)
                    return self.send_error(404)
                body = {'/linux': linux, '/windows': windows, '/backups.js': (WEB/'backups.js').read_text}.get(name)
                if not body:
                    return self.send_error(404)
                self.send_response(200)
                self.send_header('Content-Type', 'text/javascript' if name.endswith('.js') else 'text/html; charset=utf-8')
                self.send_header('Content-Security-Policy', "default-src 'self' 'unsafe-inline'")
                self.end_headers()
                self.wfile.write(body().encode())

            def do_POST(self):
                finished.set()
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        shots = os.environ.get('HARBOR_SHOTS')
        with tempfile.TemporaryDirectory() as temp:
            for page, query, width in [('linux', '', 360), ('linux', '', 1100), ('linux', '?empty', 360), ('windows', '', 1100), ('windows', '', 480)]:
                with self.subTest(page=page, query=query, width=width):
                    finished.clear()
                    image = Path(shots or temp)/f'{page}{query[1:]}-{width}.png'
                    subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temp, '--screenshot', str(image),
                                    f'--window-size={width},1500', f'http://127.0.0.1:{server.server_port}/{page}{query}'],
                                   check=True, capture_output=True, timeout=60)
                    self.assertEqual(results.get(timeout=5), 'ok')


if __name__ == '__main__':
    unittest.main()
