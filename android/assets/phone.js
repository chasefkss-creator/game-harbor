'use strict';
const $=id=>document.getElementById(id);
const games=['Minecraft','Valheim','Project Zomboid','Palworld','Terraria'];
const node=(tag,text='',cls='')=>{const e=document.createElement(tag);e.textContent=text;e.className=cls;return e};
const btn=(label,click,cls='')=>{const b=node('button',label,cls);b.onclick=click;return b};
const dialogs=[$('invitation'),$('editor')];
const pending=new Map();
let sequence=0,signedIn=false,editing=-1,queuedPage='',selectedTab='friends';
function rpc(request){
  return new Promise((resolve,reject)=>{
    const id=++sequence;
    const body=JSON.stringify(request);
    if(body.length>16384){reject('Use a shorter message or code.');return}
    const timer=setTimeout(()=>{
      if(pending.delete(id))reject('No response yet. Check your connection and activity before trying again.');
    },35000);
    pending.set(id,{resolve,reject,timer});
    try{Harbor.request(id,body)}catch(error){pending.delete(id);clearTimeout(timer);reject(error)}
  });
}
function reply(id,body){
  const q=pending.get(id);if(!q)return;
  pending.delete(id);clearTimeout(q.timer);
  try{const s=JSON.parse(body);if(s.error)q.reject(s.error);else q.resolve(s.result)}
  catch{q.reject('The community did not respond. Please try again.')}
}
function scene(game){
  const index=games.indexOf(game);
  if(index===2||index===3){
    const svg=document.createElementNS('http://www.w3.org/2000/svg','svg');
    const use=document.createElementNS(svg.namespaceURI,'use');
    use.setAttribute('href',index===2?'#zomboidScene':'#palworldScene');
    svg.setAttribute('viewBox','0 0 300 164');
    svg.setAttribute('preserveAspectRatio','xMidYMid slice');
    svg.append(use);return svg;
  }
  const art=node('canvas');
  landscape(art,index===4?2:index===1?1:0);
  return art;
}
for(const game of games){
  $('game').add(new Option(game,game));
  const card=btn('',()=>edit({Game:game}),'picture');
  card.append(scene(game),node('strong',game));$('games').append(card);
}
const favoriteList=()=>JSON.parse(Harbor.library());
function change(records){
  if(!Harbor.save(JSON.stringify(records)))return false;
  renderServers();return true;
}
function renderServers(){
  const records=favoriteList(), area=$('bookmarks');
  area.replaceChildren();
  $('start').hidden=!!records.length;
  if(records.length)area.append(node('h2','Saved on this phone'));
  records.forEach((r,id)=>{
    const c=node('article','','card');
    const label=node('div','','label');
    const text=node('div');text.append(node('strong',r.Name),node('small',[r.Game,r.Version,r.Pack].filter(Boolean).join(' · ')));
    label.append(scene(r.Game),text);
    const row=node('div','','actions');
    const detail=[r.Name,r.Game,r.Version,r.Pack,r.Address].filter(Boolean).join(' · ');
    row.append(btn('Copy address',()=>Harbor.copy(r.Address,false),'primary'),btn('Share',()=>Harbor.share(detail)),
      btn('Edit',()=>edit(r,id),'link'),btn('Remove',()=>{
        if(confirm('Remove this address from your phone?'))change(records.filter((_,i)=>i!==id));
      },'link'));
    c.append(label,node('p',r.Address,'address'),row);area.append(c);
  });
}
function edit(r={},index=-1){
  editing=index;
  $('title').textContent=index<0?'Save a server':'Edit server';
  for(const key of ['Game','Name','Address','Version','Pack'])$(key.toLowerCase()).value=r[key]||(key==='Game'?games[0]:'');
  $('warning').textContent='';
  $('editor').showModal();
}
$('store').onclick=()=>{
  const r={};
  for(const k of ['Game','Name','Address','Version','Pack'])r[k]=$(k.toLowerCase()).value.trim();
  if(!r.Name)r.Name=r.Game;
  if(!games.includes(r.Game)||!r.Address||/[#\/\s]/.test(r.Address)||/^GH[127]\b/i.test(r.Address)||/^127\.|^localhost\b/i.test(r.Address)){
    $('warning').textContent='Enter the game address or join code. Keep private links and relay addresses on the original device.';return;
  }
  const all=favoriteList();
  if(editing<0)all.unshift(r);else all[editing]=r;
  if(!change(all)){$('warning').textContent='Remove an older address to free up space.';return}
  $('editor').close();page('servers');
};
$('dismiss').onclick=()=>$('editor').close();
$('new').onclick=()=>edit();
function renderHosts(){
  const hosts=JSON.parse(Harbor.hosts());
  $('recentSection').hidden=!hosts.length;
  $('recent').replaceChildren(...hosts.map(h=>btn(h.label+'  ↗',()=>Harbor.open(h.url),'host')));
}
$('clear').onclick=()=>{
  if(confirm('Clear the recent host list? To sign out, use the host page in your browser.')){Harbor.clearHosts();renderHosts()}
};
function showInvitation(url=''){
  if($('editor').open)$('editor').close();
  $('url').value=url;
  if(!$('invitation').open)$('invitation').showModal();
}
function openedHost(){$('invitation').close();renderHosts()}
$('add').onclick=()=>showInvitation();
$('cancel').onclick=()=>$('invitation').close();
$('invitation').onclose=()=>$('url').value='';
$('open').onclick=()=>Harbor.open($('url').value.trim());
$('useAccount').onclick=()=>{$('invitation').close();page('friends')};
function highlight(id){
  for(const b of $('tabs').children){
    if(b.id===id)b.setAttribute('aria-current','page');else b.removeAttribute('aria-current');
  }
}
function page(id){
  const home=id==='servers';
  $('home').hidden=!home;$('community').hidden=home;
  $('socialSecret').replaceChildren();
  queuedPage=id==='inbox'?'invites':'';
  if(!home&&signedIn)account.navigate(queuedPage||(['messages','profile'].includes(selectedTab)?selectedTab:'friends'));
  highlight(home?'servers':id==='inbox'?'inbox':'communityNav');
  if(home){renderServers();renderHosts()}
  window.scrollTo(0,0);
}
function goBack(){
  const open=dialogs.find(d=>d.open);
  if(open){open.close();return true}
  if($('home').hidden){page('servers');return true}
  return false;
}
$('servers').onclick=()=>page('servers');
$('communityNav').onclick=()=>page('friends');
$('inbox').onclick=()=>page('inbox');
$('connect').onclick=()=>{page('friends');$('signCode').focus()};
$('hostCommunity').hidden=$('restartHost').hidden=true;
$('forgetLogin').textContent='Clear login from this phone';
$('welcome').querySelector('p').textContent='Use your Windows or Linux account, or join a community with a new username.';
const registration=$('register').closest('.card');
registration.querySelector('p').textContent='Choose a username to join online. A one-use friend code adds the person who shared it.';
$('welcome').append(registration);
$('communityTitle').hidden=true;
const account=startCommunity(rpc,{
  copy:(text,secret)=>Harbor.copy(text,secret),
  save:(name,r)=>edit({...r,Name:name+' · '+r.Game}),
  state:(s,tab)=>{
    signedIn=!!s.Me?.Name;selectedTab=tab;
    $('user').textContent=s.Me?.Name||'';
    $('linkTip').hidden=signedIn;
    const count=(s.Invites||[]).filter(i=>!i.Accepted&&i.To===s.Me?.Name).length;
    $('count').textContent=String(count);$('count').hidden=!count;
    if($('home').hidden&&signedIn){
      if(queuedPage&&tab!=='invites'){queuedPage='';queueMicrotask(()=>account.navigate('invites'))}
      else {queuedPage='';highlight(tab==='invites'?'inbox':'communityNav')}
    }
  }
});
function refreshHome(){renderHosts();account.refresh()}
renderServers();renderHosts();
