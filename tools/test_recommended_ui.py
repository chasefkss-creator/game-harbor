"""Run dashboard handlers against in-memory hosts. No game, download or Steam call."""
import unittest
import test_steam_ui as browser

WIN = browser.WEB.parents[2] / 'windows/cmd/harbor'
COMMON = r"""
function verdict(v){
 const req=new XMLHttpRequest();req.open("POST","/result",false);req.send(v);
}
window.onerror=(msg,src,line)=>verdict(msg+' @ '+line);
const assert=(v,s)=>{if(!v)throw Error(s)};
const flush=async()=>{for(let i=0;i<50;i++)await Promise.resolve()};
const click=async id=>{el(id).click();await flush()};
const calls=[];
"""
MOCK_CLIENTS = r"""
window.harborServerPacks=[{id:'tekkit-2',name:'Tekkit 2',version:'1.2.6'},{id:'hexxit-ii',name:'Hexxit II',version:'1.6.1'}];
"""
END = "})().then(()=>verdict('ok'),e=>verdict(String(e)+' @ '+e.lineNumber));</script>"

TERRA = r"""
 await flush();
 assert(el('terraRecommended').disabled,'missing server');
 installed=true;
 await click('terraRefresh');
 el('terraType').value='mods';
 el('terraWorld').selectedIndex=1;
 await click('terraRecommended');
 const body=calls.at(-1);
 assert(body.new && !body.modded && body.name==='Coral Cove 2' && body.players===8 && body.password.length===20,'fresh Terraria');
 assert(!el('terraCopy').hidden && el('tools').querySelector('code').textContent===body.password,'private session password and invite');
"""

class Terraria(browser.SteamBrowser):
    def page(self):
        html=(browser.WEB.parent/'terraria.html').read_text().split("import('/troubleshoot.js')")[0]
        return html.replace('<script>', '<script>'+COMMON+r"""
let installed=false;
window.fetch=async (_,opts)=>{
 if(opts.body)calls.push(JSON.parse(opts.body));
 const running=calls.length>0;
 return {ok:true,json:async()=>({installed,profiles:[{name:'Coral Cove'}],name:running?'Coral Cove 2':'',
 status:running?'running':'stopped', endpoint:running?'127.0.0.1:7777':''})};
};
""")+'\n(async()=>{'+TERRA+END


def windows_scripts():
    return '\n'.join((WIN/file).read_text() for file in
                     ['dashboard.js','settings.js','dedicated.js','valheim.js','terraria.js','nights.js'])


def minecraft_scripts(html):
    return (html[html.index('let state, selected'):html.index('function renderGames()')] +
            html[html.index("$('mcRecommended').onclick"):html.index("$('serverControlList').onclick")])


class Windows(browser.SteamBrowser):
    def page(self):
        html=(WIN/'host.html').read_text().split('</head>')[-1]
        return html+'<script>'+COMMON+MOCK_CLIENTS+r"""
function landscape(){}
function visit(){document.getElementById('editor').hidden=false}
let pendingRuntime="", installed=false, created, saved, nightURL="";
const firewallReviews=[];
const pack={Name:'Vanilla',Game:'1.21'};
const modded={Name:'Adventure',Game:'1.20.1',Loader:'0.16.0'};
const technic={Name:'Tekkit 2 1.2.6',Game:'1.12.2',LoaderFamily:'forge',Loader:'14.23.5.2860'};
const packs=[{Name:'Vanilla'},modded,technic];
let failClient=true;
window.prepareMatchingClient=async (slug,progress)=>{
 calls.push({slug});progress('Checking instance');
 if(failClient)throw Error('Test client failure');
 return 'Test instance';
};
window.harborRequest=async (_,q)=>{
 const arg=q.Players?.startsWith('{')?JSON.parse(q.Players):{};
 switch(q.Action){
 case 'library':return {versions:[{Version:'1.21',Java:21},{Version:'1.20.1',Java:17}],network:{Address:'127.0.0.1'},worlds:created?[created]:[],
   packs,packVersions:[{Version:'1.12.2',Java:8}],defaults:{Mode:'survival',Players:6},generated:{}};
 case 'create':calls.push(q);return created={ID:'fresh',Pack:q.Pack?packs[q.Pack]:pack,Name:q.Name};
 case 'start':calls.push(q);throw Error('Test launch failed');
 case 'reviewFirewall':firewallReviews.push(q);return;
 case 'nights':return {url:nightURL,plans:[]};
 case 'installTerraria': pendingRuntime='';return {Done:true};
 case 'terraria':
   if(q.ID==='start'){
    calls.push({new:!arg.Profile.ID,modded:arg.Profile.Modded,name:arg.Profile.Name,players:arg.Profile.Players,password:arg.Password});
    return {ID:'new',Active:true};
   }
   return {installed,missingRuntime:pendingRuntime,profiles:[{Name:'Coral Cove',ID:'old'}],state:calls.length?
     {ID:'new',Name:'Coral Cove 2',Active:true,Ready:true,Address:'192.168.1.23:7777'}:{}};
 case 'valheim':
   if(q.ID==='list')return {installed,profiles:[{ID:'old',Name:'Viking Retreat',Network:'crossplay',ModPack:'builder'},...(saved?[saved]:[])]};
   if(q.ID==='backups')return [];
   if(q.ID==='status')return {Status:'Stopped'};
   calls.push(arg);
   if(q.ID==='save')return saved={...arg.Profile,ID:'new'};
   return {};
 default:return {};
 }
};
"""+windows_scripts()+r"""
(async()=>{
 await load('');
 selectGame('minecraft');
 el('mcQuickNames').value='MyPlayer';
 await click('mcRecommended');
 assert(!calls.length,'no EULA consent');
 el('mcQuickAccept').click();
 el('version').value='1.20.1';el('version').onchange();
 assert(el('mcQuick').hidden && !el('mcQuickAccept').checked,'custom version clears vanilla shortcut');
 el('pack').selectedIndex=1;el('pack').onchange();
 assert(el('mcQuick').hidden && el('submit').textContent==='Create with this pack','selected pack action');
 el('mcQuickAccept').checked=true;
 await el('mcRecommended').onclick();
 assert(!calls.length,'stale vanilla action blocked');
 el('name').value='Adventure world';
 await click('submit');
 assert(calls.length===1 && calls[0].Pack===1 && calls[0].Version==='1.20.1','create selected pack');
 assert(el('mcQuick').hidden && !el('access').hidden && el('submit').textContent==='Start server','review saved world access');
 calls.length=0;
 await load('');
 assert(!el('mcQuick').hidden,'vanilla quick start restored');
 el('mcQuickAccept').click();
 await click('mcRecommended');
 assert(calls.length===2 && calls[0].Pack===0 && calls[0].Options.Mode==='survival' && calls[1].ID==='fresh' &&
   calls[1].Accepted && !calls[1].Anyone && calls[1].Players==='MyPlayer','new allowlisted world');
 assert(el('notice').textContent.includes('Test launch failed') && !el('mcQuickAccept').checked,'failed start');
 calls.length=0;
 await load('');
 el('mcQuickNames').value='';
 el('mcQuickJoinMode').value='anyone';
 el('mcQuickJoinMode').onchange();
 assert(el('mcQuickPlayerList').hidden,'hide list for open access');
 el('mcQuickAccept').click();
 await click('mcRecommended');
 assert(calls.length===2 && calls[1].Anyone && calls[1].Players==='','open access without Java names');
 el('mcQuickJoinMode').value='list';
 el('mcQuickJoinMode').onchange();

 calls.length=0;
 await window.hostReviewedPack('hexxit-ii');
 assert(el('submit').disabled && el('mcQuick').hidden && el('pack').selectedIndex===-1,'missing server cannot become vanilla');
 await window.hostReviewedPack('tekkit-2');
 assert(!calls.length && el('version').value==='1.12.2' && el('pack').selectedIndex===2 && !el('access').hidden,'review only');
 el('players').value='Friend_1';
 await click('accepted');
 await click('submit');
 assert(!calls.length,'explicit mod trust required');
 await click('technicTrust');
 await click('submit');
 assert(calls.length===1 && calls[0].slug==='tekkit-2' && el('notice').textContent.includes('Test client failure'),'client failure blocks server');
 failClient=false;
 await click('submit');
 assert(calls.length===4 && calls[2].Pack===2 && calls[3].Action==='start' && calls[3].Accepted && calls[3].Players==='Friend_1','install and start selected server');
 assert(el('technicPlayers').textContent.includes('Tekkit 2 1.2.6') && !el('accepted').checked,'exact release and renewed consent');
 calls.length=0;
 initTerraria();
 selectGame('terraria');
 await flush();
 installed=true;pendingRuntime='Missing XNA';
 await click('terraRefresh');
 assert(!el('terraGet').hidden&&el('terraGet').textContent.includes('Repair')&&el('terraStart').disabled,'missing XNA repair');
 await click('terraGet');
 assert(el('terraGet').hidden&&!el('terraStart').disabled,'server repaired');
 installed=false;
 await click('terraRefresh');
"""+TERRA+r"""
 const review=el('terraCopy').nextElementSibling;
 assert(review.textContent==='Review firewall'&&!review.hidden&&!firewallReviews.length,'review offered without prompting');
 review.click();await flush();
 assert(JSON.stringify(firewallReviews)==='[{"Action":"reviewFirewall"}]','explicit review without page-supplied rule fields');
 await initNights();
 assert(!el('lanReload').nextElementSibling,'paused Game Night');
 nightURL='http://192.168.1.23:18881';
 await click('lanReload');
 const nightReview=el('lanReload').nextElementSibling;
 assert(nightReview.textContent==='Review firewall'&&firewallReviews.length===1,'enabled Game Night');
 nightReview.click();await flush();
 nightURL='';await click('lanReload');
 assert(nightReview.hidden&&firewallReviews.length===2,'Game Night review only on request');
 const copy=el('copy');
 inviteButton(copy,'Valheim','Join code 123456');
 assert(!copy.invite.nextElementSibling.textContent.includes('firewall'),'crossplay excluded');
 inviteButton(copy,'Valheim','192.168.1.23:2458');
 const lanReview=copy.invite.nextElementSibling;
 assert(lanReview.textContent==='Review firewall'&&!lanReview.hidden,'LAN game review');
 inviteButton(copy,'Valheim','');
 assert(lanReview.hidden&&firewallReviews.length===2,'stopped game');
 calls.length=0;
 selectGame('valheim');
 await flush();
 el('valheimPanel').querySelector('[data-recommended]').click();
 await flush();
 assert(calls.length===2 && !calls[0].Profile.ID && calls[0].Profile.Name==='Viking Retreat 2' &&
   calls[1].Profile.ID==='new' && !calls[1].Profile.ModPack && calls[1].Profile.Network==='lan','new vanilla Valheim');
"""+END


class Minecraft(browser.SteamBrowser):
    def page(self):
        html=(browser.WEB/'host.html').read_text()
        return html.split('<script src=')[0]+'<script>'+COMMON+MOCK_CLIENTS+r"""
const el=id=>document.getElementById(id), $=el;
const gameName={},worldChoices={new:'New',creative:'Creative'},isDedicatedGame=()=>false;
function updateSettings(){}
function serverSettings(){return {hours:0}}
function send(b,u,p){calls.push(p)}
const offer={project:'hexxit-ii',title:'Hexxit II',release:'1.6.1',version:'1.12.2',loader:'Forge 14.23.5.2860'};
const steps=[];
let wrongRelease=true;
window.prepareMatchingClient=async (slug,progress)=>{steps.push(slug);progress('Checking client');return 'Prism instance'};
async function api(url,body){
 if(body){
  steps.push(body.action || 'eula');
  if(url==='/api/prepare-minecraft')return {eula:body.accept && body.profilesOnly};
  if(body.action==='prepare')return {job:body.project==='hexxit-ii' && body.version==='1.6.1'?'ok':''};
  if(body.action==='status')return {...offer,state:'ready',technic:true,revision:'b'.repeat(64),release:wrongRelease?'1.0':offer.release};
  throw Error('Unexpected request');
 }
 return {technic:[offer],profiles:[{title:'Adventure',revision:'modded',version:'1.20.1',state:'ready',loader:'Fabric'}],versions:['1.21','1.20.1']}}
"""+minecraft_scripts(html)+r"""
(async()=>{
 state={owner:true,directStart:true,requests:[],games:[{id:'minecraft',version:'1.21',available:false}]};
 selectGame('minecraft');
 await click('mcRecommended');
 assert(!calls.length && !el('setUpJava').hidden,'missing EULA or install');
 state.games[0].available=true;
 selectGame('minecraft');
 await click('mcRecommended');
 assert(!el('mcQuick').hidden && calls.length===1 && calls[0].world==='new' && !calls[0].modpack && !calls[0].version,'default vanilla');
 const change=(id,value)=>{el(id).value=value;el(id).dispatchEvent(new Event('change'))};
 change('world','creative');
 assert(el('mcQuick').hidden,'custom world');
 change('world','new');
 change('hours','2');
 assert(el('mcQuick').hidden,'custom duration');
 change('hours','0');
 change('javaVersion','1.20.1');
 assert(el('mcQuick').hidden,'custom release');
 change('javaVersion','1.21');
 assert(!el('mcQuick').hidden,'vanilla quick start restored');
 change('modpack','modded');
 assert(el('mcQuick').hidden && el('launchAction').textContent==='Start with this pack','selected pack action');
 await click('mcRecommended');
 assert(calls.length===1,'stale vanilla action blocked');
 await click('submit');
 assert(calls.length===2 && calls[1].modpack==='catalog' && calls[1].mod_revision==='modded','selected pack started');
 location.hash='host-pack=tekkit-2';resumeSetup();await flush();
 assert(el('submit').disabled && el('mcQuick').hidden,'unavailable server blocked');
 location.hash='host-pack=hexxit-ii';resumeSetup();await flush();
 assert(el('javaVersion').value==='1.12.2' && !el('technicReview').hidden && el('submit').disabled,'review exact server');
 await click('technicTrust');await click('submit');
 assert(!steps.length,'no download without EULA');
 await click('technicTerms');await click('submit');
 assert(steps.join(',')==='eula,hexxit-ii,prepare,status' && calls.length===2,'mismatched revision blocked');
 wrongRelease=false;await click('submit');
 assert(calls.length===3 && calls[2].modpack==='catalog' && calls[2].mod_revision==='b'.repeat(64),'selected revision used after verification');
 assert(el('technicPlayers').textContent.includes('Hexxit II 1.6.1'),'exact guest release');
 state.owner=false;
 selectGame('minecraft');
 assert(el('mcQuick').hidden,'owner only');
"""+END


# Real dashboard and Prism scripts. Only the transport and polling delay are simulated.
CLIENT_JOBS = r"""
const timer=window.setTimeout;
window.setTimeout=(fn,ms,...args)=>ms===350?queueMicrotask(fn):timer(fn,ms,...args);
const clientRequests=[];
let job, result, attempt=0, pollCount=0;
const startJob=request=>{
 assert(!job,'overlapping jobs');
 clientRequests.push(request);
 const {Op,Project,Version,Source,Confirm,Token,Target,Reuse}=request;
 assert(Project===slug && Version===release && Source==='technic' && Confirm===true,'wrong client release');
 if(Op==='review'){
   attempt++;
   result={review:{Game:'1.12.2',Loader:'forge',LoaderVersion:attempt===1?'14.23.5.2859':'14.23.5.2860',
                   Token:String(attempt).repeat(64)}};
 }else{
   assert(Op==='install' && Token===String(attempt).repeat(64) && Reuse===true &&
          Target===title+' '+release && request.Options==='','install with current token and exact release');
   result=attempt===2?{}:{instance:Target};
 }
 job='client-'+clientRequests.length;
 pollCount=0;
 return {job};
};
const pollJob=(id,windows)=>{
 assert(job && job===id,'wrong poll ID');
 if(++pollCount===1)return windows?{job,progress:'Checking files'}:{state:'preparing',progress:'Checking files'};
 assert(el('technicProgress').textContent.includes('Checking files'),'installer progress not displayed');
 job=null;
 return windows?result:{state:'done',result};
};
const verifyClient=async errorField=>{
 assert(!clientRequests.length && !calls.length,'review must not install');
 await el('submit').onclick();
 assert(clientRequests.length===1 && !calls.length && el(errorField).textContent.includes('requirements changed'),
   'changed Forge release must block install and server');
 await el('submit').onclick();
 assert(clientRequests.length===3 && !calls.length && el(errorField).textContent.includes('matching Prism profile'),
   'missing instance must block server');
 await el('submit').onclick();
 assert(!job && clientRequests.map(r=>r.Op).join(',')==='review,review,install,review,install',
   'each retry needs a fresh review and token');
};
"""


class PairedWindows(browser.SteamBrowser):
    def page(self):
        html=(WIN/'host.html').read_text().split('</head>')[-1]
        return html+'<script>'+COMMON+(WIN/'prism-library.js').read_text()+CLIENT_JOBS+r"""
const slug='tekkit-2',title='Tekkit 2',release='1.2.6';
const pack={Name:title+' '+release,Game:'1.12.2',LoaderFamily:'forge',Loader:'14.23.5.2860'};
function landscape(){}
function visit(){document.getElementById('editor').hidden=false}
let created,joinID='running-session';
window.harborRequest=async (key,q)=>{
 assert(key==='SESSION_KEY','dashboard session');
 if(q.Action==='prismTools'){
   const args=JSON.parse(q.Players);
   if(q.ID==='packhub')return startJob(args.pack);
   if(q.ID==='poll')return pollJob(args.Job,true);
 }
 if(q.Action==='library')return {versions:[{Version:'1.21',Java:21}],network:{Address:'192.168.1.2'},
   packs:[{Name:'Vanilla'},pack],packVersions:[{Version:'1.12.2',Java:8}],worlds:created?[created]:[],
   defaults:{Mode:'survival',RAM:4},generated:{}};
 if(q.Action==='create'){calls.push(q);return created={ID:'new',Pack:pack,Name:q.Name}}
 if(q.Action==='start'){calls.push(q);return {}}
 if(q.Action==='status')return {state:'running',version:pack.Game,address:'192.168.1.2:25565',joinID,joinPack:pack.Name};
 if(q.Action==='joinMyServer'){calls.push(q);return {requested:true}}
 throw Error('Unexpected RPC '+q.Action);
};
"""+windows_scripts()+r"""
(async()=>{
 await load('');
 el('pack').selectedIndex=1;el('pack').onchange();
 assert(el('RAM').value==='6','recommended RAM from picker');
 el('RAM').value='4';el('RAM').dispatchEvent(new Event('change'));
 el('pack').selectedIndex=0;el('pack').onchange();
 el('pack').selectedIndex=1;el('pack').onchange();
 assert(el('RAM').value==='4','preserve explicit RAM choice');
 await window.hostReviewedPack(slug);
 assert(el('RAM').value==='6','recommended RAM from workshop');
 el('players').value='Alex, Friend';
 el('RAM').value='8';
 await click('accepted');await click('technicTrust');
 await verifyClient('notice');
 assert(calls.length===2 && calls[0].Action==='create' && calls[0].Pack===1 && calls[0].Options.RAM===8 &&
        calls[1].Action==='start' && calls[1].Accepted && calls[1].ID==='new' && calls[1].Players==='Alex, Friend',
        'only start the configured server after client installation');
 assert(!el('mcOnline').hidden && el('livePack').textContent.includes(pack.Name),'running pack invitation');
 assert(!el('joinMyServer').hidden,'host join offered');
 await click('joinMyServer');
 assert(calls.length===3 && calls[2].ID===joinID && calls[2].Action==='joinMyServer' &&
        Object.keys(calls[2]).length===2 && el('joinMyServerStatus').textContent.includes('launch requested'),
        'join passes only current session, no profile or address');
 joinID=''; await refresh();
 assert(el('joinMyServer').hidden&&!el('joinMyServerStatus').textContent,'unverified server cannot join');
"""+END


class PairedLinux(browser.SteamBrowser):
    def page(self):
        html=(browser.WEB/'host.html').read_text()
        actions=(browser.WEB/'harbor.js').read_text()
        api=actions[actions.index('async function api('):actions.index('function watch(')]
        prism=(browser.WEB/'prism-library.js').read_text()
        return html.split('<script src=')[0]+'<script>'+COMMON+prism+api+CLIENT_JOBS+r"""
const slug='hexxit-ii',title='Hexxit II',release='1.6.1';
const offer={project:slug,title,release,version:'1.12.2',loader:'Forge 14.23.5.2860'};
const el=id=>document.getElementById(id), $=el;
const gameName={},worldChoices={new:'New',creative:'Creative'},isDedicatedGame=()=>false;
function updateSettings(){}
el('serverSettings').innerHTML='<select id="ram_gb"><option>4</option><option>6</option></select>';
function serverSettings(){return {hours:2,ram_gb:Number(el('ram_gb').value)}}
function send(button,path,body){return api(path,body)}
window.fetch=async (path,opts)=>{
 const body=opts.body && JSON.parse(opts.body);
 const ok=value=>({ok:true,json:async()=>value});
 if(!body && path==='/api/packs')return ok({profiles:[],technic:[offer]});
 if(!body && path==='/api/minecraft-versions')return ok({versions:['1.21']});
 assert(opts.method==='POST','POST required');
 if(path==='/api/prepare-minecraft')return ok({eula:body.accept && body.profilesOnly});
 if(path==='/api/workshop'){
   if(body.action==='packhub')return ok(startJob(body.pack));
   if(body.action==='status')return ok(pollJob(body.job,false));
 }
 calls.push({path,body});
 if(path==='/api/packs' && body.action==='prepare')return ok({job:'server'});
 if(path==='/api/packs' && body.action==='status' && body.job==='server')
   return ok({...offer,state:'ready',technic:true,revision:'a'.repeat(64)});
 if(path==='/api/harbor')return ok({status:'starting'});
 throw Error('Unexpected HTTP request '+path);
};
"""+minecraft_scripts(html)+r"""
(async()=>{
 state={owner:true,directStart:true,requests:[],games:[{id:'minecraft',version:'1.21',available:false}]};
 location.hash='host-pack='+slug;resumeSetup();await flush();
 el('world').value='creative';
 await click('technicTerms');await click('technicTrust');
 await verifyClient('technicProgress');
 assert(calls.length===3 && calls[0].body.project===slug && calls[0].body.version===release &&
        calls[2].path==='/api/harbor' && calls[2].body.mod_revision==='a'.repeat(64) &&
        calls[2].body.world==='creative' && calls[2].body.ram_gb===6,'start exact server with world settings');
"""+END


class InviteRoute(browser.SteamBrowser):
    def page(self):
        html=(browser.WEB/'host.html').read_text().split('<script src=')[0]
        actions=(browser.WEB/'harbor.js').read_text()
        return html+'<script>'+COMMON+actions[actions.index('function inviteActions('):actions.index('function mountQuickServer(')]+r"""
const el=id=>document.getElementById(id), $=el, esc=String;
const state={owner:true},statusText={running:'Running',starting:'Starting'};
const server={id:'test',kind:'minecraft',game:'Minecraft',name:'Adventure',host:'Our PC',roomId:'room',share:true,status:'running'};
async function api(){return {servers:[server]}}
(async()=>{
 el('loading').hidden=true;
 const render=mountActiveServers();await flush();
 const list=el('activeServerList');
 const online=()=>list.querySelector('a[href="/games#community"].primary');
 assert(online() && !list.querySelector('[data-away]'),'online action goes to Friends & chat');
 const copy=list.querySelector('[data-invite]');
 assert(copy.textContent.includes('home network'),'home address labeled');
 let route;
 window.harborShare=(button,game,record,room)=>route=[button,game,record,room];
 copy.click();
 assert(route[0]===copy && route[1]==='minecraft' && route[2]===server && route[3]==='room','home invite uses active room');
 assert(document.documentElement.scrollWidth<=innerWidth,'active server overflow');
 state.owner=false;render();
 assert(!online()&&!list.querySelector('[data-invite]'),'non-owner controls');
 state.owner=true;server.status='starting';render();
 assert(!online(),'starting world cannot be shared');
 server.status='running';server.kind='terraria';render();
 assert(!online() && list.querySelector('[data-away]'),'unrelated server keeps its sharing controls');
"""+END


if __name__=='__main__':
    unittest.main()
