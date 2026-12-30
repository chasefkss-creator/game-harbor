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


class Windows(browser.SteamBrowser):
    def page(self):
        html=(WIN/'host.html').read_text().split('</head>')[-1]
        scripts='\n'.join((WIN/file).read_text() for file in
                          ['dashboard.js','settings.js','dedicated.js','valheim.js','terraria.js'])
        return html+'<script>'+COMMON+r"""
function landscape(){}
function visit(){document.getElementById('editor').hidden=false}
let installed=false, created, saved;
const pack={Name:'Vanilla',Game:'1.21'};
window.harborRequest=async (_,q)=>{
 const arg=q.Players?.startsWith('{')?JSON.parse(q.Players):{};
 switch(q.Action){
 case 'library':return {versions:[{Version:'1.21',Java:21}],network:{Address:'127.0.0.1'},worlds:created?[created]:[],
   packs:[{Name:'Vanilla'}],defaults:{Mode:'survival',Players:6},generated:{}};
 case 'create':calls.push(q);return created={ID:'fresh',Pack:pack,Name:q.Name};
 case 'start':calls.push(q);throw Error('Test launch failed');
 case 'terraria':
   if(q.ID==='start'){
    calls.push({new:!arg.Profile.ID,modded:arg.Profile.Modded,name:arg.Profile.Name,players:arg.Profile.Players,password:arg.Password});
    return {ID:'new',Active:true};
   }
   return {installed,profiles:[{Name:'Coral Cove',ID:'old'}],state:calls.length?
     {ID:'new',Name:'Coral Cove 2',Active:true,Ready:true,Address:'127.0.0.1:7777'}:{}};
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
"""+scripts+r"""
(async()=>{
 await load('');
 selectGame('minecraft');
 el('mcQuickNames').value='MyPlayer';
 await click('mcRecommended');
 assert(!calls.length,'no EULA consent');
 el('mcQuickAccept').click();
 await click('mcRecommended');
 assert(calls.length===2 && calls[0].Pack===0 && calls[0].Options.Mode==='survival' && calls[1].ID==='fresh' &&
   calls[1].Accepted && !calls[1].Anyone && calls[1].Players==='MyPlayer','new allowlisted world');
 assert(el('notice').textContent.includes('Test launch failed') && !el('mcQuickAccept').checked,'failed start');
 calls.length=0;
 initTerraria();
 selectGame('terraria');
"""+TERRA+r"""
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
        script=html[html.index('let state, selected'):html.index('function renderGames()')]
        script+=html[html.index("$('mcRecommended').onclick"):html.index("$('serverControlList').onclick")]
        return html.split('<script src=')[0]+'<script>'+COMMON+r"""
const el=id=>document.getElementById(id), $=el;
const gameName={},worldChoices={new:'New'},isDedicatedGame=()=>false;
function updateSettings(){}
function send(b,u,p){calls.push(p)}
async function api(){return {profiles:[],versions:[]}}
"""+script+r"""
(async()=>{
 state={owner:true,directStart:true,requests:[],games:[{id:'minecraft',version:'1.21',available:false}]};
 selectGame('minecraft');
 await click('mcRecommended');
 assert(!calls.length && !el('setUpJava').hidden,'missing EULA or install');
 state.games[0].available=true;
 selectGame('minecraft');
 packRevision='modded';
 javaRelease='other';
 await click('mcRecommended');
 assert(calls.length===1 && calls[0].world==='new' && !calls[0].modpack && !calls[0].version,'default vanilla');
 state.owner=false;
 selectGame('minecraft');
 assert(el('mcQuick').hidden,'owner only');
"""+END


if __name__=='__main__':
    unittest.main()
