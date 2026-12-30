// Offline UI wiring check. Execute the dashboard's own pack and submit handlers.
const assert = require('node:assert/strict');
const vm = require('node:vm');
const html = require('node:fs').readFileSync(require('node:path').join(__dirname,'../portable/runtime/web/host.html'),'utf8');
for (const script of html.matchAll(/<script>([\s\S]*?)<\/script>/g)) new vm.Script(script[1]);
const values = {};
const $ = id => values[id] ||= {
  querySelectorAll:()=>[], dataset:{}, value:'', children:[], classList:{remove(){},contains(){return false}},
  addEventListener(name, listener) {this[name] = listener;},
  replaceChildren(...items) {this.children=items; this.value=items[0]?.value || '';},
};
const revision = 'a'.repeat(64);
let profiles = [{title:'Fabulously Optimized',version:'26.3',state:'ready',loader:'Fabric',clientOnly:true,revision}];
const reads = [], actions = [], navigation=[];
const env = vm.createContext({
  $, document:{querySelector:$,body:{hasAttribute(){return false;}}}, window:{addEventListener(){}},
  MutationObserver:class {observe(){}},
  Option:class {constructor(label,value) {this.label=label;this.value=value;}},
  location:{assign: href=>navigation.push(href)}, isDedicatedGame:()=>false, gameName:{},
  worldChoices:{new:'Fresh',creative:'Creative'}, when:()=>'', updateSettings(){},
  api:async url=>{reads.push(url);return url==='/api/packs'?{profiles}:{versions:['26.3','1.21.4']};},
  send:(_,url,body)=>{assert.equal(url,'/api/harbor');actions.push(JSON.parse(JSON.stringify(body)));},
  serverSettings:()=>({hours:2,seed:'Coast',players:6})
});
const section=(a,b)=>html.slice(html.indexOf(a),html.indexOf(b,html.indexOf(a)));
vm.runInContext(section('let state, selected','function renderGames()')+
                section("$('submit').onclick =", "$('serverControlList').onclick ="),env);
const saved = {actor:'Host',game:'minecraft',backup:true,status:'stopped',version:'26.3'};
const select = owner=>{
  env.input={owner,directStart:owner,actor:'Host',games:[{id:'minecraft',version:'1.21.5',available:true}],
    requests:[{...saved,id:'plain',modpack:'vanilla'},{...saved,id:'pack',modpack:'catalog',mod_revision:revision}]};
  vm.runInContext("state=input; selectGame('minecraft')",env);
};
const change=(id,value)=>{$(id).value=value;$(id).onchange();};
const tick=()=>new Promise(resolve=>setImmediate(resolve));
(async()=>{
  select(false);
  assert.equal(reads.length,0);
  assert.equal($('packPicker').hidden,true);
  assert.equal($('launchAction').textContent, 'Send request');
  select(true);
  await tick();
  assert.equal($('modpack').children[1].value,revision);
  $('world').value='creative';
  change('javaVersion','1.21.4');
  $('submit').onclick();
  assert.equal(actions[0].version,'1.21.4');
  change('modpack',revision);
  select(true);
  assert.equal($('javaVersion').value,'26.3');
  assert.equal($('javaVersion').disabled,true);
  assert.equal($('launchAction').textContent, 'Start vanilla server');
  assert.equal($('mcQuick').hidden,true);
  assert.deepEqual($('world').children.map(o=>o.value),['new','creative','copy:pack']);
  $('submit').onclick();
  assert.deepEqual(actions[1],{game:'minecraft',world:'creative',hours:2,seed:'Coast',players:6,modpack:'catalog',mod_revision:revision});
  for(const action of ['browse','mods']) change('modpack',action);
  assert.deepEqual(navigation,['/packs','/workshop']);
  assert.equal($('modpack').value,revision);
  profiles=[];
  vm.runInContext("refreshPacks()",env);
  await tick();
  assert.equal($('submit').disabled,true);
  $('submit').onclick();
  assert.equal(actions.length,2);
  change('modpack','');
  assert.equal($('javaVersion').value,'1.21.4');
  $('world').value='copy:plain';
  $('world').change();
  assert.equal($('javaVersion').value,'26.3');
  assert.equal($('mcQuick').hidden,true);
  $('submit').onclick();
  assert.ok(!('version' in actions[2]));
  select(false);
  assert.equal($('modpack').children.length,0);
  $('submit').onclick();
  assert.ok(!('version' in actions[3]) && !('modpack' in actions[3]));
  console.log('Dashboard pack controls passed.');
})().catch(e=>{console.error(e);process.exitCode=1;});
