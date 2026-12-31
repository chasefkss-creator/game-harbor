"""Exercise the workshop in Firefox with local fake API and clipboard objects."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import os
from pathlib import Path
import queue
import shutil
import subprocess
import tempfile
import threading
import unittest

RUNTIME = Path(__file__).resolve().parents[1] / 'portable/runtime'
PAGE = RUNTIME / 'web/workshop.html'
FIXTURE = r"""
const calls = [];
const cfg = 'a'.repeat(32), revision = 'b'.repeat(64), profile = 'c'.repeat(64);
const code = 'GH2.' + 'e'.repeat(128), url = '/export/' + 'd'.repeat(64) + '.mrpack';
const mods = [
  {id:'mod1', name:'<img> Core', file:'core.jar',version:'1.5', enabled:true},
  {id:'mod2', name:'Better grass', file:'better-grass.jar',version:'2.0', enabled:true},
  {id:'mod3', name:'Fast lighting', file:'fast.jar',version:'3.0', enabled:false}
];
const instance = {id:'hills', name:'My hills', minecraft:'26.3', loader:'fabric',loader_version:'0.20.1',
  revision:cfg, inventoryRevision:'f'.repeat(64), playRevision:'f'.repeat(64), lastPlayed:1735700400000, playTime:8190, minimum:'512', maximum:'4096', override:false, mods};
const listing = {instances:[{...instance, id:'old', name:'Old world',loader:'forge',lastPlayed:0},instance],
  skipped:1,locked:''};
const inspected = {name:'My hills', minecraft:'26.3', loader:'0.20.1', revision, mods:[
  {...mods[0], id:'side1', side:'both',fixed:false,sharedDependency:true,available:false},
  {...mods[1], id:'side2', side:'client',fixed:true,available:true},
  {...mods[2], id:'side3', side:'client',fixed:true,available:false}
]};
const delay = window.setTimeout.bind(window);
let advance, copied, exporting, fail, waiting;
window.setTimeout = (fn,ms) => {if(ms===350)return queueMicrotask(fn);if(ms===1000) advance=fn;else return delay(fn,ms)};
Object.defineProperty(navigator, 'clipboard', {value:{writeText:async s=>copied=s}});
const planId = '7'.repeat(64);
let keyless=false, later, delayed=false, manual=false, finishLookup, secondOpinion=false, pinned=false;
function modReply(data,ok) {
  if (data.instance!=='hills' || data.revision!==revision) throw Error('Wrong instance or revision');
  const site = data.source==='curseforge' ? 'https://www.curseforge.com' : 'https://modrinth.com';
  if (data.action==='search') {
    const answer = keyless ? {results:[],url:site+'/search',message:'Use the official site.'} : {
      results:[
        {project:'99',title:'Clouds',author:'<img> Sky',description:'Nicer clouds.',url:site+'/project'},
        ...['javascript:alert(1)','https://modrinth.com.example.org','http://modrinth.com','https://user@modrinth.com',
          'https://example.org','https://modrinth.com:8787'].map(url=>({project:'1',title:'<iframe>',url}))
      ],url:site+'/search',message:''
    };
    if (delayed) return new Promise(resolve=>later=()=>resolve(ok(answer)));
    return ok(answer);
  }
  if (data.action==='versions' && data.project==='99') return ok({versions:[
    {release:'r1',name:'Clouds',number:'2.0',type:'release',published:'2026-09-01',url:site+'/files/1',manual}
  ]});
  if (data.action==='plan' && data.project==='99' && data.release==='r1') {
    return ok({plan:planId,dependencies:[{parent:'clouds.jar',target:'library.jar',pin:'<img> lock'}],mods:[
      {title:'Clouds',file:'clouds.jar',size:100000,url:site+'/project',manual},
      {title:'Core library',file:'library.jar',size:50000,url:site+'/library',manual:false}
    ],message:'Review dependencies before use.'});
  }
  if (data.action==='downloads') return ok({files:[{id:'token',file:'example.jar',size:2048}]});
  if (data.action==='local' && data.id==='token') return ok({plan:planId,mods:[
    {title:'Local mod',file:'example.jar',size:2048,manual:false}
  ],message:'Verify the Fabric version.'});
  if (data.action==='add' && data.confirm && data.plan===planId) {
    if (fail) return {ok:false,json:async()=>({error:'Plan expired.'})};
    listing.instances.push({...instance,id:data.name,name:data.name});
    return ok({ok:true,instance:data.name});
  }
  throw Error('Unexpected mod request');
}
const realFetch = window.fetch.bind(window);
let packOptions;
window.fetch = async (path, options) => {
  const data = JSON.parse(options.body || '{}');
  calls.push({path, ...data});
  const ok = obj=>({ok:true,json:async()=>obj});
  if (path==='/api/mods' && options.method==='POST') return modReply(data,ok);
  if (path==='/api/packs' && data.action==='start') return ok({status:'starting'});
  if (path!=='/api/workshop') throw Error('unexpected endpoint');
  if (!data.action) return ok(listing);
  if(data.action==='packhub'){packOptions=options;return ok({job:'hub-'+data.pack.Op})}
  if(data.action==='status' && data.job.startsWith('hub-'))return ok({state:'done',result:{
    search:{packs:[{ID:'p',Name:'Test <img>',Description:'<img>'}]},
    versions:{versions:[{ID:'v',Name:'Release'}]},
    review:{review:{Token:planId,Game:'1.20',Loader:'fabric',LoaderVersion:'0.16',Size:200,Files:2,
      Optional:['mods/a.jar','mods/b.jar'],Paths:['mods/a.jar','mods/b.jar']}},
    install:{instance:'hills'}
  }[data.job.slice(4)]});
  if (data.action==='assetsearch') return ok({hits:[{project:'Proj0001',title:'<img> Sky',author:'Artist'}]});
  if (data.action==='assetreview') return ok({loaders:['minecraft'],version:'Vers0001',size:128,file:'Sky.zip',sha:'d'.repeat(128)});
  if (data.action==='assetsave') return ok({saved:'resourcepack-Proj0001-Vers0001.zip'});
  if (data.action==='loadercheck') return ok({checked:1,wrong:[],unknown:['helper.jar']});
  if (data.action==='imports') return ok({files:[{id:'safe',file:'File with spaces.zip',size:11000}]});
  if (data.action==='handoff') return ok({requested:true});
  if (data.action==='inspect') return ok(inspected);
  if (data.action==='updates') {
    if (pinned) return ok({updates:data.ids.map(id=>({id,state:'locked',number:'<img> 1.5'})),apply:true});
    const rows = {mod1:{state:'update',number:'1.5',to:'<img> 2.0',type:'release'},
      mod2:{state:'update',number:'2.0',to:'3.0-beta',type:'beta'}};
    return ok({updates:data.ids.map(id=>({id,...rows[id]})),apply:['hills','old'].includes(data.instance)});
  }
  if (data.action==='updateplan') return ok({plan:planId,message:'Worlds stay in the original.',
    memory:{minimum:512,maximum:8192},packs:{resources:{count:2,size:3145728,skipped:1},shaders:{count:1,size:1048576}},
    dependencies:[{parent:'mod1-new.jar',target:'core.jar',pin:'xyz',kept:true}],mods:data.ids.map(id=>
    ({title:id,old:id+'.jar',file:id+'-new.jar',why:id==='mod2'?'Needed by <img>':'',size:1048576,manual:false}))});
  if (data.action==='updatecopy') return ok({ok:true,instance:data.name,skipped:2,copiedPacks:2});
  if (data.action==='identify') {
    const local = data.source==='local';
    const unknown = id=>({id,state:'unknown',descriptors:id==='mod3' ? [
      {loader:'Forge',modId:'bright',name:'<img> Bright',version:'2.3'},
      {loader:'Forge',modId:'helper_lib',name:'Internal helper',version:'1'}] : []});
    if (secondOpinion) {
      // CurseForge is unsure about every file; Modrinth then finds only mod2, archived.
      const matches = data.ids.map(id=>local ?
        (id==='mod1' ? {id,state:'matched',source:'modrinth',via:'prism',project:'Project1',release:'Release1'} : unknown(id)) :
        data.source==='curseforge' ? {id,state:'ambiguous'} :
        id==='mod2' ? {id,state:'matched',source:'modrinth',via:'online',project:'Project2',release:'Release2',archived:true} :
        {id,state:'unknown'});
      return ok({matches,curseforge:true});
    }
    const matches = data.ids.map(id=>id==='mod1'||!local ?
      {id,state:'matched',source:'modrinth',via:local?'prism':'online',project:'Project1',release:'Release1',number:'<img>'} :
      unknown(id));
    if (local) return ok({matches,curseforge:false});
    return new Promise(resolve=>finishLookup=()=>resolve(ok({matches,curseforge:false})));
  }
  if (data.action==='files') return ok({files:data.section==='worlds'?[]:[
    {id:'token',name:'<img> Night.zip',enabled:true,size:123456,modified:1711000000}
  ],skipped:1});
  if (data.action==='pack') return ok({ok:true});
  if (['memory','mod','duplicate','play'].includes(data.action)) {
    if (data.action==='play' && fail) return {ok:false,json:async()=>({error:'Install native Prism Launcher.'})};
    return ok({ok:true});
  }
  if (['prepare','export'].includes(data.action)) {
    exporting = data.action==='export';
    waiting = true;
    return ok({job:'f'.repeat(32)});
  }
  if (data.action==='status' && data.job==='f'.repeat(32)) {
    if (fail) return ok({state:'failed',message:'Refresh this profile.'});
    if (waiting) {
      waiting = false;
      return ok({state:'preparing',message:'Reading mods…'});
    }
    return ok({state:'ready',url,syncCode:code,missing:['core.jar'],serverMods:1,clientMods:2,
      version:'26.3',loader:'Fabric 0.20.1',revision:exporting?'':profile});
  }
  throw Error('unexpected request');
};
"""

CHECK = r"""
(async () => {
  const get = id=>document.getElementById(id);
  const assert = (ok,why)=>{if (!ok) throw Error(why);};
  const fits = ()=>assert(document.documentElement.scrollWidth<=innerWidth, 'overflow');
  const flush = async ()=>{for(let i=0;i<50;i++) await Promise.resolve();};
  const click = async id=>{get(id).click(); await flush();};
  const change = async (node,value,event='change')=>{
    node.value = value;
    node.dispatchEvent(new Event(event));
    await flush();
  };
  const rows = ()=>document.querySelectorAll('.mod');
  const select = ()=>document.querySelector('.mod select');
  const last = action=>calls.filter(c=>c.action===action).at(-1);
  await flush();
  assert(get('instance').value==='hills' && calls.length===2 && last('inspect').instance==='hills','initial load');
  const ph = key=>get('prismHandoff').querySelector('[data-h='+key+']');
  get('prismHandoff').open=true;
  const realConfirm=window.confirm;
  const hub=get('prismCatalog'), hs=hub.querySelector('select');
  hub.open=true;
  assert([...hs.options].map(x=>x.value).join(',')==='modrinth,curseforge,ftb,technic,atlauncher,local','providers');
  const hubClick=async title=>{
    const b=[...hub.querySelectorAll('button')].find(n=>n.textContent===title);
    assert(b,'missing '+title+' '+hub.textContent);b.click();await flush()
  };
  await change(hs,'ftb');
  assert(!last('packhub'),'no automatic provider request');
  await hubClick('Search');await hubClick('Show releases');await hubClick('Review files');
  assert(!hub.querySelector('img') && last('packhub').pack.Source==='ftb','safe provider results');
  hub.querySelectorAll('input[type=checkbox]')[1].click();hub.querySelectorAll('input[type=checkbox]')[2].click();fits();
  window.confirm=()=>false;await hubClick('Install new instance');
  assert(last('packhub').pack.Op==='review','declined install');
  window.confirm=()=>true;await hubClick('Install new instance');
  const installed=last('packhub').pack;
  assert(installed.Token===planId && installed.SkipIntro && installed.Options==='01' && installed.Op==='install' && hub.textContent.includes('Play Test'),'pack installation');
  await change(hs,'local');
  assert(!hub.textContent.includes('Play Test'),'clear old installation');
  hub.open=false;
  window.confirm=()=>false;ph('go').click(); await flush(); assert(!last('handoff'),'handoff cancelled');
  window.confirm=()=>true;ph('go').click(); await flush();
  assert(last('handoff').instance==='hills' && last('handoff').confirm,'editor request');
  await change(ph('kind'),'local');ph('scan').click(); await flush();fits();
  ph('go').click();await flush();assert(last('handoff').file==='safe','import uses opaque file id');
  await change(ph('kind'),'assets');assert(!last('assetsearch'),'explicit search only');
  ph('lookup').click();await flush();
  assert(!ph('hits').querySelector('img') && last('assetsearch').game==='26.3','safe asset search');
  ph('hits').querySelector('button').click();await flush();
  assert(!last('assetsave') && ph('review').textContent.includes('Sky.zip'),'review before download');
  ph('review').querySelector('button').click();await flush();fits();
  assert(last('assetsave').plan==='d'.repeat(128) && ph('review').textContent.includes('Verified'),'asset saved');
  get('prismHandoff').open=false;window.confirm=realConfirm;
  const packBox=document.querySelector('.prPack');packBox.open=true;
  [...packBox.querySelectorAll('button')].find(b=>b.textContent==='Check mod loaders').click();await flush();
  assert(packBox.textContent.includes('helper.jar') && last('loadercheck').instance==='hills','loader check');packBox.open=false;
  const panel = async key=>{document.querySelector('[data-section='+key+']').click();await flush();};
  assert(get('prismHero').textContent.includes('Last played') && get('prismHero').textContent.includes('16'),'play history');
  await panel('worlds');
  assert(get('workspace').hidden && get('prismPanels').textContent.includes('No worlds found'),'empty panel');
  await panel('resources');
  assert(!document.querySelector('.prRows img') && document.querySelector('.prRow b').textContent.includes('<img>'),'file name as text');
  const search=document.querySelector('.prFiles input');
  await change(search,'not there','input');
  assert(!document.querySelector('.prRow'),'filter packs');
  await change(search,'Night','input');
  window.confirm=()=>false;
  document.querySelector('.prRow button').click();
  assert(!last('pack'),'pack requires confirmation');
  window.confirm=()=>true;
  document.querySelector('.prRow button').click();
  await flush();
  assert(last('pack')?.confirm && last('pack').file==='token' && last('pack').revision===cfg &&
    !last('pack').enabled && last('pack').section==='resources' && !last('pack').name,'opaque file and revision');
  fits();
  await panel('mods');
  assert(rows().length===3 && !document.querySelector('.mod img'),'display mod labels as text');
  assert(rows()[1].querySelector('select').disabled && rows()[2].querySelector('select').disabled,'fixed sides');
  assert(get('needed').textContent.includes('1') && rows()[0].textContent.includes('Shared library'),'local metadata');
  fits();
  await change(get('filterBy'),'disabled');
  assert(rows().length===1 && rows()[0].textContent.includes('lighting'),'disabled filter');
  await change(get('filterBy'),'enabled');
  await change(get('search'),'Grass','input');
  assert(rows().length===1 && rows()[0].textContent.includes('grass'),'search');
  await change(get('search'),'','input');
  await change(get('filterBy'),'manual');
  assert(rows().length===1 && rows()[0].textContent.includes('Core'),'needs JAR');
  await change(get('filterBy'),'all');
  const [identify,mr,cf] = document.querySelectorAll('.prIdentify button');
  assert(!last('identify') && mr.hidden && cf.hidden,'no automatic identification');
  identify.click();
  await flush();
  assert(last('identify').source==='local' && !last('identify').confirm &&
    last('identify').ids.join(',')==='mod1,mod2,mod3' && last('identify').revision===instance.inventoryRevision,'local scan');
  assert(!mr.hidden && !mr.disabled && cf.disabled && !document.querySelector('.mod img') &&
    rows()[0].textContent.includes('Project1') && rows()[2].textContent.includes('Review manually'),'identification details');
  const hint = rows()[2].textContent;
  assert(hint.includes('Unverified JAR metadata') && hint.includes('Forge <img> Bright 2.3 (bright)') &&
    hint.includes('helper_lib') && hint.includes('fast.jar') && hint.includes('Disabled'),'unverified multi-mod labels');
  await change(get('search'),'helper_lib','input');
  assert(rows().length===1 && rows()[0].textContent.includes('Bright'),'search by declared ID');
  await change(get('search'),'','input');
  fits();
  mr.click();
  await flush();
  assert(last('identify').confirm && last('identify').source==='modrinth' &&
    last('identify').ids.join(',')==='mod2,mod3','online opt-in only for unmatched files');
  await change(get('instance'),'old');
  finishLookup();
  await flush();
  assert(!document.querySelector('.prIdentity') && mr.hidden,'discard stale lookup');
  identify.click();
  await flush();
  assert(last('identify').instance==='old' && !last('identify').confirm &&
    document.querySelector('.prIdentity'),'read-only Forge identification');
  secondOpinion = true;
  identify.click();
  await flush();
  cf.click();
  await flush();
  assert(rows()[2].textContent.includes('Ambiguous match'),'ambiguous after CurseForge');
  mr.click();
  await flush();
  assert(rows()[1].textContent.includes('Archived release') && !rows()[0].textContent.includes('Archived'),
    'label only the archived release');
  assert(rows()[2].textContent.includes('Ambiguous match') && rows()[2].textContent.includes('helper_lib'),
    'a later miss keeps the ambiguous warning and local metadata');
  secondOpinion = false;
  const updates = document.querySelector('.prUpdate'), look = updates.querySelector('button');
  const ticks = () => [...updates.querySelectorAll('input[type=checkbox]')];
  const button = text => [...updates.querySelectorAll('button')].find(b=>b.textContent===text);
  assert(!last('updates') && !updates.hidden,'no automatic update check');
  look.click();
  await flush();
  assert(last('updates').confirm && last('updates').ids.join(',')==='mod1,mod2' &&
    last('updates').revision===instance.inventoryRevision,'check enabled mods only');
  assert(ticks().length===2 && ticks().every(t=>!t.disabled) && button('Review 1 update') &&
    !updates.querySelector('img'),'Forge offers a reviewed copy');
  await change(get('instance'),'hills');
  assert(!ticks().length,'update results belong to one instance');
  look.click();
  await flush();
  assert(ticks()[0].checked && !ticks()[1].checked && button('Review 1 update'),'betas are opt-in');
  ticks()[1].click();
  assert(button('Review 2 updates'),'count the selection');
  button('Review 2 updates').click();
  await flush();
  assert(updates.querySelector('.prDependencies li').textContent.includes('Already installed'),'kept dependency');
  assert(last('updateplan').ids.join(',')==='mod1,mod2' && updates.textContent.includes('Replace mod1.jar with mod1-new.jar') &&
    updates.textContent.includes('Needed by <img>') && updates.textContent.includes('2.0 MB') &&
    !updates.querySelector('img') && !last('updatecopy'),'review before copying');
  fits();
  ticks()[1].click();
  assert(!button('Make updated copy'),'changing the selection discards the review');
  button('Review 1 update').click();
  await flush();
  const name = updates.querySelector('input[type=text]');
  assert(name.value==='My hills updated','suggest a name');
  assert(ticks().length===5 && ticks().slice(2).every(t=>!t.checked) && updates.textContent.includes('512–8192 MiB') &&
    updates.textContent.includes('2 ZIPs · 3.0 MiB') && updates.textContent.includes('1 hidden or unsupported ZIP left out'),
    'packs are opt-in with disk use and exclusions');
  ticks()[2].click();ticks()[4].click();
  button('Make updated copy').click();
  await flush();
  assert(last('updatecopy').plan===planId && last('updatecopy').name==='My hills updated' &&
    last('updatecopy').copyMemory && last('updatecopy').resources && !last('updatecopy').shaders && updates.textContent.includes('Copied 2 packs.') &&
    last('updatecopy').confirm && updates.textContent.includes('original is unchanged') &&
    updates.textContent.includes('2 settings items stayed behind'),'make the copy');
  pinned=true;
  look.click();
  await flush();
  assert(!ticks().length && updates.textContent.includes('core.jar · <img> 1.5 stays installed') &&
    !updates.querySelector('img'),'locked files are visible without selectable updates');
  pinned=false;
  fits();
  await change(get('instance'),'old');
  assert(get('draft').hidden && !get('play').disabled && get('addMods').disabled,'play without export');
  await click('play');
  assert(get('confirm').open && get('confirmTitle').textContent.includes('Old world'),'confirm other loader');
  await click('cancel');
  await change(get('instance'),'hills');
  await click('play');
  assert(!last('play') && get('confirm').open && get('confirmText').textContent.includes('trust'),'confirm play');
  fits();
  await click('cancel');
  assert(!last('play'),'cancel play');
  fail=true;
  await click('play');
  await click('proceed');
  assert(get('error').textContent.includes('Install native'),'missing Prism');
  fail=false;
  await click('play');
  await click('proceed');
  assert(last('play')?.confirm && last('play').revision===revision && last('play').instance==='hills','confirmed play');
  await click('duplicate');
  get('newName').value='Another copy';
  await click('proceed');
  assert(last('duplicate')?.name==='Another copy' && last('duplicate').revision===cfg,'duplicate');
  await click('memory');
  await click('override');
  get('minimum').value='5000';
  await click('proceed');
  assert(!last('memory') && get('dialogError').textContent,'invalid memory');
  get('minimum').value='768';
  await click('proceed');
  assert(last('memory')?.minimum===768 && last('memory').maximum===4096 && last('memory').override,'memory');
  rows()[0].querySelector('button').click();
  assert(!last('mod') && get('confirm').open,'mod confirmation');
  await click('proceed');
  assert(last('mod')?.mod==='mod1' && last('mod').enabled===false && last('mod').revision===cfg,'mod edit');
  listing.locked='Close Prism first.';
  await click('reload');
  assert(get('locked').textContent.includes('Close Prism') && get('memory').disabled &&
    get('duplicate').disabled && get('addMods').disabled && rows()[0].querySelector('button').disabled,'lock edits');
  listing.locked='';
  await click('reload');
  await change(select(),'server');
  assert(!get('needed').textContent && !rows()[0].textContent.includes('Needs JAR'),'no player JAR for server-only mod');
  await change(select(),'client');
  await click('export');
  const pack=last('export');
  assert(pack?.revision===revision && JSON.stringify(pack.sides)==='{"side1":"client"}','only explicit sides');
  assert(get('tools').disabled && !get('job').hidden && advance,'in progress');
  advance();
  await flush();
  assert(get('download').getAttribute('href')===url && get('launch').hidden && !get('ready').hidden,'export ready');
  assert(get('missing').textContent==='core.jar','missing names');
  await click('copy');
  assert(copied.includes('Pack Helper') && copied.includes('attached .mrpack') && copied.includes(code) &&
    copied.includes('JARs') && copied.includes('Prism') && !copied.includes('core.jar'),'copy');
  navigator.clipboard.writeText = async ()=>{throw Error('denied')};
  await click('copy');
  assert(!get('manual').hidden && get('manual').value===copied,'manual fallback');
  fits();
  await change(select(),'');
  assert(get('ready').hidden && !get('manual').value && !get('download').hasAttribute('href'),'stale result cleared');
  fail=true;
  await click('export');
  assert(get('jobError').textContent.includes('Refresh') && !get('tools').disabled && !get('draft').hidden,'failed job');
  fail=false;
  await click('prepare');
  assert(!last('prepare') && get('confirmText').textContent.includes('JARs'),'prepare warning');
  await click('proceed');
  assert(last('prepare')?.revision===revision && !Object.keys(last('prepare').sides).length,'auto sides omitted');
  advance();
  await flush();
  assert(!get('launch').hidden && get('online').getAttribute('href')==='/harbor#play-now='+profile,'online selection');
  fits();
  await click('start');
  assert(last('start')?.path==='/api/packs' && last('start').revision===profile && !get('started').hidden,'home start');
  assert(calls.every(c=>['/api/workshop','/api/packs'].includes(c.path)),'no external calls');
  instance.mods=[];
  inspected.mods=[];
  await click('reload');
  assert(!get('addMods').disabled && get('export').disabled && get('prepare').disabled,'fresh Fabric instance');
  instance.mods=mods;
  inspected.mods=[{...mods[0],id:'side1',side:'both'},{...mods[1],id:'side2',side:'client'}];
  inspected.conflict='Review sides.';
  await click('reload');
  assert(get('addMods').disabled && get('unavailable').textContent.includes('Review sides.'),'conflict shown');
  inspected.conflict='';
  inspected.duplicate=true;
  await click('reload');
  assert(get('addMods').disabled && get('unavailable').textContent.includes('duplicate'),'duplicate shown');
  inspected.duplicate=false;
  await click('reload');
  const fitsDialog=()=>assert(get('catalog').scrollWidth<=get('catalog').clientWidth,'dialog overflow');
  const choose = async id=>{
    get(id).querySelector('button').click();
    await flush();
  };
  const begin = async source=>{
    await click('addMods');
    assert(get('catalog').open && get('catalogHost').textContent.includes('Minecraft 26.3 · Fabric 0.20.1'),'addon context');
    await click(source);
    assert(get(source).getAttribute('aria-pressed')==='true','source selected');
    fitsDialog();
  };
  const review = async source=>{
    await begin(source);
    await change(get('query'),'  clouds  ','input');
    await click('lookup');
    assert(last('search').query==='clouds' && last('search').source===source,'search');
    assert(get('projects').querySelectorAll('a').length===1 && !get('catalog').querySelector('img,iframe'),'safe results');
    assert(get('projects').querySelector('a').rel.includes('noreferrer'),'official link privacy');
    fitsDialog();
    await choose('projects');
    assert(last('versions')?.source===source && !get('releases').hidden,'compatible releases');
    fitsDialog();
    await choose('versions');
    assert(last('plan')?.source===source && !get('review').hidden,'plan review');
    assert(get('planFiles').textContent.includes('library.jar') && get('planFiles').textContent.includes('clouds.jar'),'required files');
    const graph=get('planFiles').querySelector('.prDependencies');
    assert(graph.textContent.includes('clouds.jar requires') && graph.textContent.includes('Pinned to <img> lock') &&
      !graph.querySelector('img'),'show dependency pins safely');
    assert(get('compatibility').textContent.includes('Review dependencies'),'warning');
    fitsDialog();
  };
  const approve = async name=>{
    await change(get('profileName'),name,'input');
    assert(get('addProfile').disabled,'no consent yet');
    await click('trustFiles');
    await change(get('profileName'),'bad/name','input');
    assert(get('addProfile').disabled,'invalid name');
    await change(get('profileName'),name,'input');
    await click('addProfile');
    const added=last('add');
    assert(added?.confirm && added.plan===planId && added.name===name && !added.source && !added.url,'pinned install');
    assert(!get('catalog').open && get('instance').value===name,'new copy selected');
    await change(get('instance'),'hills');
  };
  await begin('modrinth');
  assert(!last('search'),'no automatic catalog traffic');
  delayed=true;
  await click('lookup');
  await click('catalogClose');
  await begin('curseforge');
  delayed=false;
  later();
  await flush();
  assert(!get('projects').children.length,'stale response discarded');
  keyless=true;
  await click('lookup');
  assert(last('search').query==='' && get('searchLink').querySelector('a').hostname==='www.curseforge.com' &&
    get('providerHint').textContent.includes('API key') && !get('manualAdd').hidden,'keyless fallback');
  keyless=false;
  await click('fromDownloads');
  await choose('jars');
  assert(last('local').id==='token' && !last('local').source && !last('local').file && get('reviewSource').textContent.includes('Downloads'),'local token');
  assert(!last('add'),'no premature install');
  await approve('From Downloads');
  manual=true;
  await review('curseforge');
  assert(get('createProfile').hidden && !get('manualAdd').hidden,'manual release cannot auto-install');
  await click('catalogBack');
  assert(!get('releases').hidden,'back to releases');
  await click('catalogClose');
  manual=false;
  await review('modrinth');
  await approve('Modrinth + Cloud');
  await review('curseforge');
  await approve('CurseForge-Copy');
  await review('modrinth');
  await change(get('profileName'),'Unconfirmed','input');
  await click('trustFiles');
  fail=true;
  await click('addProfile');
  assert(get('catalogError').textContent.includes('refresh') && get('addProfile').disabled,'uncertain add stops retry');
  await click('catalogClose');
  fail=false;
  assert(calls.every(c=>['/api/workshop','/api/packs','/api/mods'].includes(c.path)),'only local APIs');
  // Firefox can send Origin: null on POST with the page-wide no-referrer policy.
  // Exercise the real browser request with the workshop's own fetch settings.
  assert(packOptions && (await realFetch('/origin', packOptions)).ok,'workshop owner origin');
  await click('reload');
  window.scrollTo(0,0);
})().then(()=>report('ok'),err=>report(String(err)+' at line '+err.lineNumber));
function report(verdict) {
  const xhr = new XMLHttpRequest();
  xhr.open('POST','/result',false);
  xhr.send(verdict);
}
"""


class WorkshopBrowser(unittest.TestCase):
    @unittest.skipUnless(shutil.which("firefox"), "Firefox required")
    def test_workshop(self):
        results = queue.Queue()

        class Fixture(BaseHTTPRequestHandler):
            def log_message(self, *args):
                pass

            def do_GET(self):
                if self.path != '/workshop':
                    return self.send_error(404)
                art = (RUNTIME / 'preview/art.js').read_text()
                html = PAGE.read_text().replace('<script src="/art.js"></script>',
                                                f"<script>{art}\n{FIXTURE}</script>")
                library = (RUNTIME / 'web/prism-library.js').read_text()
                html = html.replace('<script src="/prism-library.js"></script>', f"<script>{library}</script>")
                html = html.replace("</body>", f"<script>{CHECK}</script></body>")
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Security-Policy", "default-src 'self' 'unsafe-inline'")
                self.end_headers()
                self.wfile.write(html.encode())

            def do_POST(self):
                if self.path == '/origin':
                    self.rfile.read(int(self.headers['Content-Length']))
                    expected = 'http://' + self.headers['Host']
                    self.send_response(204 if self.headers.get('Origin') == expected else 403)
                    self.end_headers()
                    return
                if self.path != '/result':
                    return self.send_error(404)
                results.put(self.rfile.read(int(self.headers['Content-Length'])).decode())
                self.send_response(204)
                self.end_headers()

        server = self.enterContext(ThreadingHTTPServer(('127.0.0.1', 0), Fixture))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.shutdown)
        with tempfile.TemporaryDirectory() as temporary:
            for width in (320, 390, 1220):
                with self.subTest(width=width):
                    subprocess.run(['firefox', '--headless', '--no-remote', '--profile', temporary,
                                    '--screenshot', str(Path(temporary) / 'test.png'),
                                    '--window-size', f'{width},930',
                                    f'http://127.0.0.1:{server.server_port}/workshop'],
                                   env=dict(os.environ, HOME=temporary, TMPDIR=temporary),
                                   timeout=30, check=True)
                    self.assertEqual(results.get(timeout=2), 'ok')


if __name__ == "__main__":
    unittest.main()
