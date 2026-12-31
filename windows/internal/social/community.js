function startCommunity(rpc, phone=null, getPrism=null){
 const $=id=>document.getElementById(id);
 const allowHosting=!phone&&!$('hostCommunity').hidden;
 let priorInbox, state={},page='friends',thread='',busy=false,prior,first=true,dirty=false;
 const node=(tag,text='',cls='')=>{const e=document.createElement(tag);e.textContent=text;e.className=cls;return e};
 const button=(text,fn,primary)=>{const b=node('button',text,primary?'go':'');b.type='button';b.onclick=fn;return b};
 const card=(parent,label)=>{const c=node('div','','card');c.append(node('strong',label));parent.append(c);return c};
 const row=parent=>{const r=node('div','','bar');parent.append(r);return r};
 const on=(id,f)=>$(id).onclick=f;
 const note=t=>$('socialStatus').textContent=t;
 const name=p=>p.Avatar+' '+p.Name;
 const value=id=>$(id).value.trim();
 const hideCode=()=>$('socialSecret').replaceChildren();
 function showSecret(label,code,keep=false){
   hideCode();const c=card($('socialSecret'),label);c.append(node('p',code));
   row(c).append(copy('Copy code',code),button('Hide',hideCode));
   c.scrollIntoView({block:'nearest'});
   if(!keep)setTimeout(()=>{if(c.isConnected)c.remove()},90000);
 }
 function copy(label,text){
   if(phone)return button(label,()=>phone.copy(text,label==='Copy code'));
   return button(label,()=>{const a=node('textarea');a.value=text;document.body.append(a);a.select();
    try{note(document.execCommand('copy')?'Copied.':'Select the text to copy it.')}finally{a.remove()}});
 }
 function navigate(next){if(next!==page){hideCode();focusInvite='';if(page==='join'){$('discordURL').value='';$('linkResult').replaceChildren()}}if(phone)note('');page=next;render()}
 function action(label,Op,Target,ID){return button(label,()=>run(Op,{Target,ID}))}
 function pinnedPack(room){
  return room.Game==='Minecraft'&&/^GP1[.][a-zA-Z0-9_-]{16}[.][a-zA-Z0-9]{16}[.][a-zA-Z0-9_-]{24}$/.test(room.Session);
 }
 function matchingTechnic(room){
  if(room.Game!=='Minecraft'||room.Version!=='1.12.2'||room.Loader!=='forge'||room.LoaderVersion!=='14.23.5.2860'||room.Session?.startsWith('GP1.'))return null;
  const title=room.Pack?.replace(' · ',' ');
  const pack=title==='Tekkit 2 1.2.6'?{title,slug:'tekkit-2',release:'tekkit-2@1.2.6'}:
   title==='Hexxit II 1.6.1'?{title,slug:'hexxit-ii',release:'hexxit-ii@1.6.1'}:null;
  if(room.Session?.startsWith('GT1.')){
   const pin=/^GT1[.][a-zA-Z0-9_-]{16}[.]([a-z0-9-]+)[.]([0-9.]+)$/.exec(room.Session);
   if(!pin||pack?.release!==pin[1]+'@'+pin[2])return null;
   pack.scanned=true;
  }
  return pack;
 }
 function getPrismButton(){
  if(getPrism)return button('Get Prism Launcher',()=>getPrism().catch(e=>note(String(e))),true);
  const link=node('a','Get Prism Launcher');link.href='https://prismlauncher.org/download/';
  link.target='_blank';link.rel='noopener noreferrer';return link;
 }
 function missingTechnic(box,pack,port,fromLink=false){
  const label='Set up '+pack.title;
  if(Number.isInteger(port)&&port>0&&port<=65535){
   // The Linux owner dashboard has its own session. Send only the fixed release.
   const link=node('a',label);
   link.href='http://127.0.0.1:'+port+'/workshop#guest-pack='+pack.release;
   link.target='_blank';link.rel='noopener noreferrer';box.append(link);
  }else if($('openPrism')&&window.harborShowInvitedPack){
   box.append(button(label,()=>{
    $('openPrism').click();
    if(!window.harborShowInvitedPack(pack.release))note('Finish the current modpack request, then try again.');
   },true));
  }else box.append(node('p','Open Game Harbor → Prism instances → Find & install modpacks → Technic.'));
  box.append(node('p','Choose Review '+pack.title+'. Check the files, close Prism and Minecraft, then choose Install new instance if you trust the publisher.'+(fromLink?'':' Return here and choose Play in Prism again.')));
 }
 function loaderLabel(profile){
  if(profile?.Loader==='vanilla')return 'Vanilla';
  const label=({fabric:'Fabric',forge:'Forge',neoforge:'NeoForge',quilt:'Quilt'})[profile?.Loader];
  return typeof label==='string'&&profile.LoaderVersion?label+' '+profile.LoaderVersion:'';
 }
 function prismPlayer(){
  const field=node('div'),label=node('label','Minecraft Java player (optional) '),input=node('input');
  input.placeholder='Prism default';input.autocomplete='off';input.spellcheck=false;
  label.append(input);field.append(label,node('p','Use a name signed in to Prism on this PC. This choice won’t change your Game Harbor profile or the host’s approved players.'));
  function read(){
   const name=input.value.trim();
   input.setCustomValidity(!name||/^[A-Za-z0-9_]{3,16}$/.test(name)?'':'Use 3–16 letters, numbers or underscores.');
   return input.reportValidity()?name:null;
  }
  return {field,read};
 }
 function guestGame(c,i){
  const r=i.Room;
  if(!['Valheim','Terraria','Palworld','Project Zomboid'].includes(r.Game))return;
  if(!r.Pack)c.append(node('p','Ask your host which version and mods to use.'));
  if(r.Requirements)c.append(node('p',r.Requirements));
  if(r.Workshop){
   const mods=node('details');mods.append(node('summary',r.Workshop.split(',').length+' Steam Workshop items'));
   mods.append(node('p',r.Workshop.split(',').join(', ')),copy('Copy Workshop IDs',r.Workshop));c.append(mods);
  }
  const hints={
    'Valheim':'Choose Join Game → Add server. Use the current Crossplay code when playing from another home. Ask for the server password.',
    'Project Zomboid':'In Join, enter the IP and port separately. Use the host’s build. Your player login is separate from the server password. Review Workshop items when the game prompts you.',
    'Terraria':'Choose Multiplayer → Join via IP. Select your character, then enter the IP and port. Use the same Terraria version as the host. This server uses the original game, without tModLoader.',
    'Palworld':'On PC, choose Join Multiplayer Game and enter the full address. For online games, check the password box and ask the host privately for the password.'
  };
  c.append(node('p',hints[r.Game]));
  if(phone)return;
  const message=node('p');message.setAttribute('role','status');
  const check=async(Op,b)=>{
    b.disabled=true;message.textContent='Checking Steam…';
    try{const result=await rpc({Op,ID:i.ID});message.textContent=result.SteamStatus||'Open the game from your Steam library.'}
    catch(e){message.textContent=String(e)}
    finally{b.disabled=false}
  };
  const controls=row(c);
  controls.append(button('Check this PC',e=>check('checkSteam',e.currentTarget)));
  if(i.Accepted&&r.Address&&(!r.Relay||i.Recipient))controls.append(button('Open '+r.Game,e=>check('openSteamGame',e.currentTarget)));
  c.append(message);
 }
 function joinCopies(bar,r){
  const parts=/^(\d{1,3}(?:\.\d{1,3}){3}):(\d{1,5})$/.exec(r.Address);
  const code=/^(?:Join code )?(\d{6})$/.exec(r.Address);
  if(r.Game==='Valheim'&&code)bar.append(copy('Copy join code',code[1]));
  else if(parts&&['Terraria','Project Zomboid'].includes(r.Game))bar.append(copy('Copy IP',parts[1]),copy('Copy port',parts[2]));
  else bar.append(copy('Copy join details',r.Address));
 }
 // The app reports codes. Every word a player sees is here.
 const linkText={
  connecting:'Connecting through Game Harbor…',
  waiting:'Open the game and join using the details below. Keep Game Harbor open.',
  ready:'Connected through Game Harbor. Check your game to finish joining.',
  busy:'Game Harbor is busy. Try again in a minute.',
  month:'The monthly play limit has been reached. Try again next month.',
  unreachable:'Can’t reach Game Harbor. Check your internet connection and try again.',
  offline:'The server isn’t responding. Ask your friend to check that it’s running.',
  ended:'This invitation has ended. Ask your friend for a new one.',
  failed:'The game connection failed. Ask your friend to check the server, then try joining again.',
  denied:'Game Harbor couldn’t verify the connection. Check the date and time on this PC and try again.'
 };
 // "ready" means that data crossed the relay. A server list check does that too,
 // so nothing here may claim that a player has joined.
 const launchedText='Launch requested, but no game is connected right now. Finish opening Minecraft, then join. Keep Game Harbor open.';
 const rejoin='join again from your game with the same details. You don’t need a new invitation while Game Harbor stays open.';
 const guestSteps={
  busy:'After a minute, '+rejoin,
  month:'Joining again won’t help until the limit resets. If you share a home network, ask your friend for a Same Wi-Fi or Ethernet invitation.',
  unreachable:'Once you’re back online, '+rejoin,
  denied:'After correcting the date and time, '+rejoin
 };
 const hostSteps={month:'Trying again won’t help until the limit resets. A friend on your home network can use a Same Wi-Fi or Ethernet invitation.'};
 function linkSteps(link,mine){
  if(lost)return 'Game Harbor can’t check this connection right now, so its last status is hidden.';
  return mine?hostSteps[link]||'Game Harbor keeps trying while it’s open. Your friend can use the same invitation.':
   guestSteps[link]||'When the server is running, '+rejoin;
 }
 // Advice for an invitation that could not be sent or accepted. Each key is part
 // of a message from the app or service. connection_assistant_test.go checks them.
 const inviteHelp=[
  ['Community connection interrupted','The answer was lost, so this may already have worked. Game Harbor is checking. If nothing changes, try again.'],
  ['Can’t reach Game Harbor',phone?'Nothing was sent.':'Nothing was sent. If this keeps happening, use Test my connection under Connection help.'],
  ['Cannot reach this community','Nothing was sent. Ask whoever runs this community to check that Game Harbor is open.'],
  ['couldn’t verify the connection','Nothing was sent. Check the date and time on this device first.'],
  ['Getting join details','The server is still starting. Wait until it’s ready.'],
  ['Start this game before inviting','The server has stopped. Start it before trying again.'],
  ['Minecraft name changed','Check the new name when you try again. Nothing is sent until you confirm.'],
  ['That action is unavailable','The invitation or friendship may have changed.'],
  ['The host is reconnecting','Your friend’s PC is coming back online. Ask them to keep Game Harbor open, then try again in a minute.'],
  ['Game relay full','Every connection is in use. This invitation stays open until it expires.']
 ];
 // The alert at the top goes away with the next successful update. This stays
 // beside the friend or invitation until it is resolved.
 let problem=null;
 function explain(parent){
  const advice=inviteHelp.find(([part])=>problem.error.includes(part))?.[1];
  parent.append(node('p',problem.error));
  if(advice)parent.append(node('p',advice));
 }
 // An answer can be lost after the service acted. Believe its list instead.
 function settle(s){
  if(!problem)return;
  const {Op,args,me,error}=problem;
  if(s.Me?.Name!==me){problem=null;return}
  if(Op==='join'){
   const i=(s.Invites||[]).find(i=>i.ID===args.ID);
   if(i&&!i.Accepted)return;
   problem=null;
   note(i?'Invitation accepted. Follow its steps to join the game.':'That invitation is no longer available. Ask your friend for a new one.');
  }else if(!s.Friends?.some(f=>f.Name===args.Target))problem=null;
  else if(error.includes('Community connection interrupted')&&
   s.Invites?.some(i=>i.From===me&&i.To===args.Target&&i.Room.Session===args.Room.Session)){problem=null;note('Invitation sent.')}
 }
 function sendProblem(c,friend,s,send){
  if(problem?.Op!=='invite'||problem.args.Target!==friend.Name)return;
  const {Session,Relay}=problem.args.Room,room=s.Rooms?.find(r=>r.Session===Session);
  const open=room&&s.Invites?.some(i=>i.From===problem.me&&i.To===friend.Name&&i.Room.Game===room.Game);
  c.append(node('strong','Invitation problem'));
  const bar=node('div','','bar');
  if(open){
   c.append(node('p','You already have an open '+room.Game+' invitation to '+friend.Name+'. Use it, or close it before sending another.'));
   bar.append(button('Show invitation',()=>navigate('invites')));
  }else{
   explain(c);
   if(!room)c.append(node('p','This server is no longer running.'));
   else if(room.Address)bar.append(button('Try again',()=>send(room,Relay,!problem.args.SyncApproval),true));
  }
  bar.append(button('Dismiss',()=>{problem=null;render()}));c.append(bar);
 }
 // A player asking for an update should not sit out the pause after a failure.
 const refreshNow=()=>{wait=0;run('poll')};
 const hostText={waiting:'Waiting for your friend to join. Keep the server and Game Harbor open.',ready:'Connected through Game Harbor. Check the server’s player list to see whether your friend has joined.',offline:'Your server isn’t responding. Check that it’s running in My servers.',failed:'The game connection failed. Check the server in My servers, then ask your friend to try again.',ended:'This invitation has ended.'};
 const testText={
  ok:'Game Harbor is reachable. There’s room right now. Try joining.',
  backup:'Game Harbor is reachable using the backup connection. Try joining.',
  signedout:'Game Harbor is reachable. Sign in and test again.',
  busy:linkText.busy,month:linkText.month,unreachable:linkText.unreachable,identity:linkText.denied,
  unknown:'Game Harbor is reachable. Try joining to check whether there’s room.',
  home:'Your community is reachable. Try joining.',
  homedown:'Can’t reach your community. Check that Game Harbor is open on its host’s PC.'
 };
 async function testConnection(b,out,row){
  b.disabled=true;out.textContent='Checking your connection…';
  const previous=row?.status;
  try{
   const code=(await rpc({Op:'testConnection'})).Connection;
   if(row&&row.status!==previous)return;
   const reachable=(previous==='offline'||row?.mine&&previous==='failed')&&['ok','backup','home','unknown'].includes(code);
   out.textContent=reachable?(row.mine?'Your connection works. Check your server in My servers.':'Your connection works. Wait for your friend to start the server.'):testText[code]||testText.unknown;
  }
  catch(e){if(!row||row.status===previous)out.textContent=String(e)}
  finally{b.disabled=false}
 }
 // Link states change often. Update them in place so that an open profile
 // picker survives and screen readers hear the change.
 let linkRows=[],joinRows=[],lost=false;
 // Only the host's own Minecraft server can say that a friend joined.
 function addJoin(c,i,mine){
  if(phone||!mine||!i.Accepted)return;
  const text=node('p');text.setAttribute('role','status');text.hidden=true;
  c.append(text);joinRows.push({id:i.ID,to:i.To,relay:i.Room.Relay,text});
 }
 function joinText(l){
  const who=state.Friends?.find(f=>f.Name===l.to)?.Minecraft||l.to,link=state.Links?.[l.id];
  // After a failed refresh the last answer may be wrong.
  if(lost)return l.relay?'':'Can’t check the player list right now. Game Harbor will try again shortly.';
  switch(state.Joined?.[l.id]){
   case 'ambiguous':return 'Multiple profiles list '+who+' as their Minecraft name. Ask which account they’re using.';
   case 'joined':return 'Your server reports the Minecraft name '+who+' in the game.';
   case 'absent':return who+' hasn’t been seen in the current player list.'+(!l.relay||link==='ready'?
    ' If '+l.to+' is already playing, check that this is the Minecraft account they’re using.'+(l.relay?' Checking the server list also counts as a connection.':''):'');
   case 'unnamed':return 'Ask '+l.to+' to add their Minecraft Java name to their profile. Then Game Harbor can tell you when they join.';
  }
  return l.relay?'':'Accepted doesn’t mean joined. Check your server’s player list.';
 }
 function addLink(c,i,mine){
  if(phone||!i.Accepted||!i.Room.Relay)return;
  const text=node('p'),steps=node('p'),help=node('div','','bar'),result=node('span');
  for(const e of [text,result])e.setAttribute('role','status');
  const row={id:i.ID,mine,text,steps,help,result};
  help.append(button('Refresh status',refreshNow),button('Test my connection',e=>testConnection(e.currentTarget,result,row)),result);
  c.append(text,steps,help);linkRows.push(row);
 }
 function showLinks(){
  for(const l of joinRows){
   const text=joinText(l);
   l.text.hidden=!text;
   if(l.text.textContent!==text)l.text.textContent=text;
  }
  for(const l of linkRows){
   // A friend who is in the game may have used another route. Then an idle or
   // failed relay is not a problem to solve.
   const joined=l.mine?state.Joined?.[l.id]:'',seen=state.Links?.[l.id]||'';
   const link=!lost&&joined==='joined'&&seen!=='ready'?'':seen;
   // After a failed refresh nothing here is known to be true any more.
   const launched=!l.mine&&link==='waiting'&&state.PrismLaunch?.ID===l.id&&!state.PrismLaunch.Failed;
   const text=lost?'':launched?launchedText:link==='ready'&&['joined','absent'].includes(joined)?'Connected through Game Harbor.':l.mine&&hostText[link]||linkText[link]||'';
   const status=lost?'':link;
   if(l.text.textContent!==text)l.text.textContent=text;
   if(l.status!==status)l.result.textContent='';
   l.status=status;
   const failed=!!link&&(lost||!['connecting','waiting','ready','ended'].includes(link));
   if(!failed)l.result.textContent='';
   l.help.hidden=l.steps.hidden=!failed;
   const steps=failed?linkSteps(link,l.mine):'';
   if(l.steps.textContent!==steps)l.steps.textContent=steps;
  }
 }
 // This box has text fields, so it stays outside the list that every update
 // rebuilds and changes only when the address does.
 const addressBox=node('div');let priorAddress;
 $('socialFriends').before(addressBox);
 const allGames='Terraria, Palworld and Project Zomboid';
 function permanentAddress(s){
  const show=!phone&&!!s.Me?.Name&&!!s.PermanentDomain;
  const key=show?JSON.stringify([s.Me.Name,s.PermanentDomain,s.PermanentAddress,s.PermanentPort,s.GuestPorts]):'';
  if(key===priorAddress)return;
  priorAddress=key;addressBox.replaceChildren();
  if(!show)return;
  const box=card(addressBox,'Your permanent address'),address=s.PermanentAddress;
  const live=' Players using it now will be disconnected.';
  const held=' It is held for you for 30 days. After that someone else may claim it.';
  const field=(parent,label,ask)=>{
   const bar=row(parent),input=node('input');
   input.maxLength=24;input.placeholder='Name';input.setAttribute('aria-label','Permanent address name');
   const send=()=>{const Name=input.value.trim().toLowerCase();if(Name&&ask(Name))run('claimName',{Name},'Permanent address saved.')};
   input.onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing)send()};
   bar.append(input,node('span','.'+s.PermanentDomain),button(label,send,!address));
  };
  if(address){
   box.append(node('p',address),node('p','For Minecraft Java. It works only while you share a world with it. Anyone who learns it can try it again next time.'));
   row(box).append(copy('Copy permanent address',address),button('Release address',()=>confirm('Release '+address+'?'+live+held)&&run('releaseName',{},'Permanent address released.')));
   const change=node('details');change.append(node('summary','Change name'));box.append(change);
   field(change,'Change address',n=>confirm('Change to '+n+'.'+s.PermanentDomain+'? '+address+' will stop working.'+live+held));
  }else{
   box.append(node('p','Keep the same Minecraft Java address every time you share. Use 3–24 letters, digits or hyphens. You can choose three new names in 30 days.'));
   field(box,'Claim address',()=>true);
  }
  if(!s.GuestPorts)return;
  if(s.PermanentPort){
   box.append(node('p',allGames+' · '+s.PermanentPort+'. It works only while you share a server on it.'));
   row(box).append(button('Release port',()=>confirm('Release port '+s.PermanentPort.split(':')[1]+'?'+live+held)&&run('releasePort',{},'Permanent port released.')));
  }else{
   box.append(node('p','Keep the same IP and port for '+allGames+'. Only a few are available.'));
   row(box).append(button('Reserve a port',()=>run('claimPort',{},'Permanent port reserved.')));
  }
 }
 // The app tests its own address after creating it. Update the result in place
 // so that an open preview and the keyboard position survive.
 const checkText={
  checking:'Testing this address…',
  ok:'Your game answered through the relay.',
  reachable:'The test got through, but this game can’t confirm that it answered.',
  unverified:'Game Harbor couldn’t confirm that this address works. Ask a friend to try it.',
  dns:'The address doesn’t lead to the relay. Ask whoever runs this community to check its DNS record.',
  relay:'The relay answered, but the connection didn’t reach your game. Stop sharing, create a new address and test again.',
  server:'Your game isn’t answering on this PC. Check that it has finished starting in My servers, then test again.',
  world:'A different server answered at this address. Stop sharing, create a new address and test again.',
  full:'Guests are using every connection, so there was no room to test. Test again when someone leaves.',
  failed:'The test failed. Test again, or stop sharing and create a new address.'
 };
 const blockedText=kind=>'This PC can’t reach the game port on the relay. Ask whoever runs this community to allow '+kind+' on that port in the relay’s firewall.';
 let checkUI=null;
 function guestCheck(box,invite,kind){
  const text=node('p'),scope=node('p');text.setAttribute('role','status');
  const send=copy('Copy guest invite',invite),again=button('Test again',()=>run('testGuest'));
  box.append(text,scope);
  checkUI=()=>{
   const v=state.GuestCheck,put=(e,t)=>{if(e.textContent!==t)e.textContent=t};
   text.hidden=scope.hidden=again.hidden=!v;
   const wait=v?.State==='checking',weak=wait||v?.State==='failed';
   put(send,weak?'Copy anyway':'Copy guest invite');send.className=v&&!weak?'go':'';
   again.disabled=wait;
   if(!v)return;
   put(text,v.Reason==='blocked'?blockedText(kind):checkText[v.Reason]||checkText[v.State]||checkText.unverified);
   put(scope,(wait?'This test runs from your PC.':'Tested from your PC at '+new Date(v.At*1000).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})+'.')+' A friend’s network is still untested.');
  };
  checkUI();
  return [send,again];
 }
 function guestServers(list,s){
  for(const r of s.Rooms||[]){
   if(s.HomeSessions?.includes(r.Session)){
    card(list,'Guest access · '+r.Game).append(node('p','For a password-protected game, stop the server, edit its profile, choose Online and restart it.'));
    continue;
   }
   if(r.Game!=='Valheim')continue;
   const box=card(list,'Guest access · Valheim');
   const code=/^Join code ([0-9]{6})$/.exec(r.Address)?.[1];
   if(!code){box.append(node('p','Choose Online · Crossplay when starting the server to get a guest join code.'));continue}
   const invite=['Valheim · Crossplay','Join Game → Add server → Join code '+code,
    'Ask the host for the password. No Game Harbor account needed.',r.Requirements].filter(Boolean).join('\n');
   box.append(node('p','Join code '+code+' · Send the server password separately.'));
   row(box).append(copy('Copy Valheim invite',invite),copy('Copy join code',code));
  }
  for(const r of s.GuestGames||[]){
   const box=card(list,'Guest access · '+r.Game+(r.World?' · '+r.World:''));
   const udp=r.Game!=='Terraria';
   if(s.GuestAddress&&s.GuestSession===r.Session){
    const [ip,port]=s.GuestAddress.split(':');
    const until=new Date(s.GuestUntil*1000);
    const steps=[
     [r.Game,r.Version].filter(Boolean).join(' · '),
     'No Game Harbor account needed. Ask the host for any game password separately.',
     udp?'On the gaming PC, open http://'+s.GuestAddress+'/join and choose Allow game connection. No password is needed on that page.':'',
     r.Game==='Palworld'?'Join Multiplayer Game → '+s.GuestAddress:
     (udp?'Join':'Multiplayer → Join via IP')+' · IP '+ip+' · Port '+port,
     r.Game==='Project Zomboid'?'Use a separate in-game username and password.':'',
     r.Workshop?'Steam Workshop IDs: '+r.Workshop:'',
     s.GuestName?'If the game accepts names, '+s.GuestName+' leads to the same server. This has not been tested in every game.':'',
     'Expires '+until.toUTCString()+' or when the host stops sharing.',
     s.GuestAddress===s.PermanentPort?'The host may use the same IP and port next time.':''
    ].filter(Boolean);
    for(const line of steps)box.append(node('p',line));
    const [send,again]=guestCheck(box,steps.join('\n'),udp?'TCP and UDP':'TCP');
    row(box).append(send,copy('Copy IP',ip),copy('Copy port',port),again,button('Stop sharing',()=>run('stopSharing')));
   }else if(s.GuestAddress||s.MinecraftAddress||s.Custom){
    box.append(node('p','Stop the current guest address to share this server.'));
   }else{
    box.append(node('p','Share for up to two hours. Use a game password and send it separately.'+(udp?' Guests confirm their network in a browser before joining.':' Guests join by IP and port.')));
    const share=Permanent=>confirm('Make this '+r.Game+' server reachable over the internet? Anyone with the invite can try to join. The relay can see game traffic.'+(Permanent?' They can also try the same port next time you share.':''))&&run('shareGame',{Room:{Game:r.Game,Session:r.Session},...(Permanent?{Permanent}:{})});
    if(s.PermanentPort)row(box).append(button('Share '+r.Game+' on your permanent port',()=>share(true),true),button('Use a temporary port',()=>share(false)));
    else row(box).append(button('Share '+r.Game,()=>share(false),true));
   }
  }
 }
 // Any other game server on this PC. The card outlives refreshes, so that a
 // half-finished choice stays. The app checks everything again when sharing.
 let customCard=null,customKey='',customCheck=null;
 const portName=p=>p.Proto.toUpperCase()+' '+p.Port;
 function shareAnother(list,s){
  if(!s.GuestPorts){customCard=null;return}
  const other=!!(s.GuestAddress||s.MinecraftAddress);
  const key=JSON.stringify([s.Me?.Name,s.Custom,other,s.Mappings]);
  if(customCard&&customKey===key){list.append(customCard);if(s.Custom){checkUI=customCheck;checkUI?.()}return}
  customKey=key;
  customCard=card(list,s.Custom?'Guest access · '+s.Custom.Name:'Share another game');
  if(s.Custom){customInvite(customCard,s.Custom);customCheck=checkUI}
  else if(other)customCard.append(node('p','Stop the current guest address to share another game.'));
  else chooseServer(customCard,s.Mappings);
 }
 function customInvite(box,c){
  const byPort=new Map();
  for(const p of c.Ports)byPort.set(p.Public,{local:p.Port,kinds:[...(byPort.get(p.Public)?.kinds||[]),p.Proto.toUpperCase()]});
  const ports=[...byPort].map(([n,p])=>'Port '+n+' · '+p.kinds.join(' and ')+(n===p.local?'':' · instead of the server’s '+p.local));
  const steps=[
   [c.Name,c.Game!==c.Name&&c.Game].filter(Boolean).join(' · '),
   'No Game Harbor account or app needed. Ask the host for the game version, mods and any password.',
   c.Page?'On the gaming PC, open '+c.Page+' and choose Allow game connection. The page is not encrypted. Never enter a password there.':'',
   'In the game, join by address · IP '+c.IP,...ports,
   'Expires '+new Date(c.Until*1000).toUTCString()+' or when the host stops sharing.'
  ].filter(Boolean);
  for(const line of steps)box.append(node('p',line));
  box.append(node('p','Sharing '+(c.Process||'an unknown program')+'. Keep Game Harbor open. Sharing stops if the server closes or restarts. Game Harbor has not tested this game, so try it with one friend first.'));
  const [send,again]=guestCheck(box,steps.join('\n'),[...new Set(c.Ports.map(p=>p.Proto.toUpperCase()))].join(' and '));
  row(box).append(send,copy('Copy IP',c.IP),copy('Copy port',String(c.Ports[0].Public)),again,button('Stop sharing',()=>run('stopSharing')));
 }
 function chooseServer(box,range){
  box.append(node('p','Share a game server that is already running on this PC. Guests install nothing. The address lasts up to two hours.'));
  const status=node('p'),form=node('div');status.setAttribute('role','status');
  const find=button('Find servers',async()=>{
   find.disabled=true;status.textContent='Looking for servers on this PC…';form.replaceChildren();
   try{
    const servers=((await rpc({Op:'findServers'})).LocalServers||[]).filter(v=>v.Ports.some(p=>!p.Refused));
    status.textContent=servers.length?'Choose the program that runs your game.':'No servers found. Start your game’s server, then try again.';
    if(servers.length)serverForm(form,servers,range);
   }catch(e){status.textContent=String(e)}finally{find.disabled=false}
  },true);
  row(box).append(find);box.append(status,form);
 }
 function serverForm(form,servers,range){
  const pick=node('select'),detail=node('div');pick.setAttribute('aria-label','Program');
  servers.forEach((v,n)=>pick.add(new Option([v.Game,v.Process||'Unknown program',v.Ports.filter(p=>!p.Refused).slice(0,6).map(portName).join(', ')].filter(Boolean).join(' · '),n)));
  const show=()=>{
   const v=servers[pick.value],program=v.Process||'an unknown program';
   detail.replaceChildren();
   if(!v.Process)detail.append(node('p','Game Harbor can’t tell which program this is. It may belong to another account or a container. Continue only if you know what it is.'));
   if(v.Game)detail.append(node('p','This looks like '+v.Game+'. The suggested ports come from its usual settings. Not tested with the real game.'));
   const usable=v.Ports.filter(p=>!p.Refused),boxes=[];
   const check=(parent,text,on)=>{const l=node('label'),c=node('input');c.type='checkbox';c.checked=on;l.append(c,' '+text);parent.append(l);return c};
   detail.append(node('p','Choose up to four ports your game uses. Leave out anything you don’t recognise.'));
   for(const p of usable)boxes.push([check(detail,portName(p),!!p.Hint||usable.length===1),p]);
   const refused=v.Ports.filter(p=>p.Refused);
   if(refused.length){
    const more=node('details');more.append(node('summary',refused.length===1?'1 port can’t be shared':refused.length+' ports can’t be shared'));
    for(const p of refused)more.append(node('p',portName(p)+' · '+p.Refused));
    detail.append(more);
   }
   const same=check(detail,'Guests must use the server’s own port numbers',!!v.Same);
   detail.append(node('p',range?'Some games need this. It works only when the server itself uses ports '+range.First+' to '+range.Last+'.'+(v.Game==='Satisfactory'?' Satisfactory needs it. Start the server with, for example, -Port='+(range.First+2)+' -ReliablePort='+(range.First+3)+'.':''):
    'This community’s service can’t keep port numbers. It can share one port, or two neighbouring UDP ports.'));
   const name=node('input');name.maxLength=40;name.placeholder='Name for the invite';name.setAttribute('aria-label','Name for the invite');name.value=v.Game||'';
   const problem=node('p');problem.setAttribute('role','alert');
   row(detail).append(name,button('Share',()=>{
    const Ports=boxes.filter(([c])=>c.checked).map(([,p])=>({Proto:p.Proto,Port:p.Port}));
    problem.textContent=!Ports.length||Ports.length>4?'Choose between one and four ports.':!name.value.trim()?'Enter a name for the invite.':'';
    if(problem.textContent)return;
    if(!confirm('Share '+program+' on '+Ports.map(portName).join(', ')+'?\n\nAnyone with the invite can reach it over the internet. Share only a game server, and use a game password. The relay can see its traffic.'+
     (v.Process?'':'\n\nGame Harbor can’t tell which program this is. Continue only if you know it.')))return;
    run('shareCustom',{Custom:{Name:name.value.trim(),PID:v.PID,Ports,Same:same.checked,Confirm:true,Unknown:!v.Process}});
   },true));
   detail.append(problem);
  };
  pick.onchange=show;row(form).append(pick);form.append(detail);show();
 }
 function playerChoice(s){
  const box=$('playerChoice'),p=s.PlayerReview;
  if(!box)return;
  box.replaceChildren();
  box.hidden=!!phone||!p||!s.Me?.Name;
  if(box.hidden)return;
  box.append(node('strong','Minecraft player for direct play'));
  box.append(node('p','This choice lasts until you sign out or close Game Harbor. It stays on this PC and leaves your public profile unchanged.'));
  const status=node('p',p.Note||'');status.setAttribute('role','status');
  if(p.Name)box.append(node('p','Direct play will check that you sign in as '+p.Name+'.'));
  if(p.Candidate)box.append(node('p','Use '+p.Candidate+' for the Game Harbor account '+s.Me.Name+'?'));
  box.append(status);
  const actions=row(box);
  if(p.Candidate&&p.Approval)actions.append(button('Use '+p.Candidate,()=>run('confirmPlayer',{Key:p.Approval}),true));
  if(p.Name||p.Checking||p.Candidate)actions.append(button(p.Name?'Clear choice':'Cancel',()=>run('clearPlayer')));
  else actions.append(button('Choose Minecraft player',()=>run('reviewPlayer'),true));
 }
 if(!phone && $('directPlay')){
  const panel=$('directPlay'),previous=$('directPrevious'),version=$('directVersion');
  panel.ontoggle=async()=>{
   if(!panel.open||panel.hidden)return;
   try{
    const {LocalVersions:list=[]}=await rpc({Op:'versionsDirect'});
    previous.replaceChildren(new Option('Latest release',''),...list.map(v=>new Option(v,v)));
    previous.value=version.value.trim();
    $('localVersions').hidden=!list.length;
   }catch{$('localVersions').hidden=true}
  };
  previous.onchange=()=>version.value=previous.value;
  version.oninput=()=>previous.value=version.value.trim();
 }
 function directUI(d){
  const panel=$('directPlay');
  if(!panel||phone)return;
  panel.hidden=!d;
  if(!d)return;
  const active=d.State&&d.State!=='done',buttons=$('directActions');
  $('directStart').hidden=!!active;
  $('directSignIn').onclick=()=>run('startDirect',{Name:value('directVersion')||'latest-release'});
  $('directNote').textContent=[d.Version,d.Host?'Join '+d.Host:'',d.Note].filter(Boolean).join(' · ');
  buttons.replaceChildren();
  if(d.State==='ready')buttons.append(button((d.Host?'Join':'Play')+' as '+d.Player,()=>run('confirmDirect',{Key:d.Approval}),true));
  if(['preparing','ready'].includes(d.State))buttons.append(button('Cancel',()=>run('cancelDirect',{ID:d.InviteID||''})));
 }
 // Incoming games reuse the invitation controls, including the exact same
 // pack approval, account picker and connection recovery.
 let gameKey='', focusInvite='', lastMe='', checking=false;
 const samples=new Map();
 const activeGames=()=> (state.Invites||[]).filter(i=>i.To===state.Me?.Name&&i.From!==i.To&&
   (!i.Until||i.Until*1000>Date.now())&&state.Links?.[i.ID]!=='ended');
 function openGame(i){
  if(lost||!activeGames().some(v=>v.ID===i.ID)){note('Refresh to check this invitation.');return}
  focusInvite=i.ID;render();
  $('gameDetail').scrollIntoView({block:'nearest'});
  $('backToGames').focus({preventScroll:true});
 }
 async function checkGame(i){
  if(checking)return;
  checking=true;
  const owner=state.Me?.Name;
  samples.set(i.ID,{text:'Checking…',at:Date.now()});showGames();
  try{
   const s=await rpc({Op:'gameStatus',ID:i.ID});
   if(state.Me?.Name===owner)samples.set(i.ID,{text:s.Connection==='online'?'Online':'No reply',count:s.PlayerCount,at:Date.now()});
  }catch(e){
   if(state.Me?.Name===owner)samples.set(i.ID,{text:'No reply',at:Date.now(),error:String(e)});
  }finally{checking=false;showGames()}
 }
 function showGames(){
  const me=state.Me?.Name||'', panel=$('joinPage');
  if(!panel||phone)return;
  if(lastMe!==me){
   $('gameGrid').replaceChildren();lastMe=me;focusInvite='';samples.clear();gameKey='';
   $('discordURL').value='';$('linkResult').replaceChildren();
  }
  panel.hidden=page!=='join';
  const games=me?activeGames():[];
  if(!games.some(i=>i.ID===focusInvite))focusInvite='';
  const tab=$('joinCount');
  if(tab)tab.textContent=games.length?' · '+games.length:'';
  if(panel.hidden)return;
  const detail=!!focusInvite&&!lost;
  $('gameDetail').hidden=!detail;
  $('gameGrid').hidden=detail||lost;
  $('linkBox').hidden=detail;
  $('gameIntro').textContent=lost?'Connection lost. Refresh to check your invitations.':!me?'Paste a Discord link below, or sign in to see your friends’ invitations.':
    !games.length?'No current invites. Ask a friend to invite you from a running server.':detail?'Review this invitation before connecting.':'Games your friends have invited you to.';
  $('currentGames').textContent=detail||lost||!games.length?'':'Current invites · '+games.length;
  if(detail||lost)return;
  for(const [id,sample] of samples)if(Date.now()-sample.at>=30000||!games.some(i=>i.ID===id))samples.delete(id);
  const key=checking+JSON.stringify(games.map(i=>[i,state.Links?.[i.ID],state.JoinProblems?.[i.ID],samples.get(i.ID),state.PackJob?.ID===i.ID&&state.PackJob?.Check?.Matches]));
  if(key===gameKey)return;
  gameKey=key;
  const grid=$('gameGrid');grid.replaceChildren();
  for(const i of games){
   const r=i.Room, link=state.Links?.[i.ID], sample=samples.get(i.ID);
   const checked=sample;
   const down=state.JoinProblems?.[i.ID]||['failed','offline','month','denied','busy','unreachable'].includes(link);
   const status=down?'Unavailable':checked?.text||(link==='ready'?'Connected':i.Accepted?'Accepted':'Invited');
   const tile=node('article','','gameTile'), art=node('canvas'), content=node('div','','gameBody');
   art.setAttribute('aria-hidden','true');
   if(typeof landscape==='function')landscape(art,r.Game==='Valheim'?1:(r.Game==='Minecraft'&&!r.Pack?.includes('Hexxit')?0:2));
   tile.append(art,content);grid.append(tile);
   const head=node('div','','gameLine');
   head.append(node('strong','●  '+status),node('span',down?'':checked?.count||(!i.Accepted&&i.Until?'Until '+new Date(i.Until*1000).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'}):'')));
   if(status==='Online'||status==='Connected')head.firstChild.style.color='#93e9c7';
   content.append(head,node('h3',r.World||r.Pack||i.From+'’s server'),node('p',[r.Game,r.Version,r.World&&r.Pack].filter(Boolean).join(' · ')),node('div','Hosted by '+i.From));
   const pack=i.CustomDigest||pinnedPack(r)||matchingTechnic(r)?.scanned;
   const matched=state.PackJob?.ID===i.ID&&state.PackJob?.Check?.Matches;
   const hint=down?'Check the connection or ask your host.':checked?.error||(!i.Accepted?'Review the invitation before joining.':
    matched?'Your installed mods match.':pack?'Review the required pack before playing.':'Open the invite for join details.');
   content.append(node('div',hint,'gameHint'));
   const bar=row(content);
   bar.append(button(down?'Check again':!i.Accepted?'View invite':pack&&!matched?'Review pack':'Join game',()=>{if(down)refreshNow();openGame(i)},!down),
     button('Chat',()=>run('chat',{Target:i.From})));
   if(!down&&i.Accepted&&i.Recipient&&r.Game==='Minecraft'&&r.Relay&&r.Address&&link!=='ready'){
    const check=button('Check players',()=>checkGame(i));check.disabled=checking;content.append(check);
   }
  }
 }
 // A guest link with mod setup. It needs no account, so it has its own card and
 // requests, which survive account updates and leaving this page.
 const setupLink=/^https:\/\/boof\.life\/play\/#v3\/([a-z2-7]{26}\.play\.boof\.life)\/([0-9]{1,3}(?:\.[0-9]{1,3}){1,2})\/[a-z2-7]{26}$/;
 const guestBox=node('div');$('linkResult').after(guestBox);
 let guestState=null,guestError='',offerError='',guestKey='',guestPending=0,guestWork=Promise.resolve();
 function guestCall(Op,args={}){
  const ID=guestState?.Guest?.ReviewID;
  guestPending++;
  guestWork=guestWork.then(async()=>{
   try{
    if(Op!=='openGuestPack'&&ID!==guestState?.Guest?.ReviewID)return;
    if(Op==='closeGuestPack'&&!ID)guestState=null;
    else guestState=await rpc({Op,...(Op==='openGuestPack'?{}:{ID}),...args});
    guestError='';
    if(Op!=='statusGuestPack')offerError='';
   }catch(e){
    // A background status poll for the older link must not erase the warning
    // and make its install action look like approval of the new invitation.
    if(Op==='openGuestPack'&&guestState?.Guest?.State)offerError=String(e)+' The previous invitation is still shown below.';
    else guestError=String(e);
   }finally{guestPending--}
   showGuest();
  });
 }
 // Earlier setups are only suggestions. The user picks one, because neither a
 // host's name nor a guest link proves that it was the same server.
 // Keep the two cards independent. Supplying a manual file rotates the
 // install approval, but leaves this local review and its choices intact.
 const updatePicks=new Map();
 const reviewKey=job=>job.UpdateKey||job.Approval;
 function updateSelection(job){
  const chosen=updatePicks.get(job.ID);
  if(!chosen||chosen.key!==reviewKey(job)||!chosen.groups.size)return {};
  return {Carry:{Profile:chosen.id,...Object.fromEntries([...chosen.groups].map(key=>[key,true]))}};
 }
 function updateReview(c,job,about){
  reviewConfigs(c,job);
  if(job.Reuse){
   const size=Math.max(0,job.Bytes-(job.ReuseBytes||0));
   c.append(node('p',job.Reuse+' of '+job.Total+' files verified on this PC. '+(size?'Estimated mod download · '+Math.ceil(size/1048576)+' MiB.':'No new mod downloads expected.')+' Files that change will be checked and downloaded again if needed.'));
  }
  const setups=job.Updates||[];
  if(!setups.length)return;
  let updatePick=updatePicks.get(job.ID);
  if(!updatePick||updatePick.key!==reviewKey(job)){
   updatePick={key:reviewKey(job),id:'',groups:new Set()};
   updatePicks.set(job.ID,updatePick);
  }
  const label=node('label','Compare with an earlier setup '),pick=node('select'),out=node('div');
  pick.add(new Option('Choose a setup',''));
  for(const u of setups)pick.add(new Option(new Date(u.At*1000).toLocaleString([],{dateStyle:'medium',timeStyle:'short'})+' · '+u.Runtime,u.Profile));
  label.append(pick);out.setAttribute('role','status');
  const show=()=>{
   out.replaceChildren();
   const u=setups.find(v=>v.Profile===pick.value);
   if(!u)return;
   const added=u.Added||[],removed=u.Removed||[],updated=u.Updated||[];
   out.append(node('p','Added '+added.length+' · Removed '+removed.length+' · Updated '+updated.length+' · Unchanged '+u.Same));
   if(u.RuntimeTo)out.append(node('p',u.Runtime+' → '+u.RuntimeTo));
   const name=path=>path.replace(/^mods\//,'');
   for(const [title,items] of [['Added',added.map(name)],['Removed',removed.map(name)],['Updated',updated.map(v=>v.From===v.To?name(v.To)+' (new contents)':name(v.From)+' → '+name(v.To))]]){
    if(!items.length)continue;
    const files=node('details'),list=node('ul');files.open=items.length<=12;
    files.append(node('summary',title+' · '+items.length),list);
    for(const item of items)list.append(node('li',item));
    out.append(files);
   }
   if(u.Changed)out.append(node('p',u.Changed+' mod files in that profile were changed, removed or added on this PC since it was installed. This compares the mod list you approved then.'));
   if(u.Extras){
    out.append(node('strong','Copy from this setup'));
    for(const [key,title] of [['Resources','Resource packs'],['Shaders','Shader packs'],['Memory','Custom memory limits']]){
     const value=u.Extras[key];
     if(!value)continue;
     const line=node('div'),label=node('label'),tick=node('input');
     tick.type='checkbox';tick.checked=updatePick.groups.has(key);
     tick.onchange=()=>{if(tick.checked)updatePick.groups.add(key);else updatePick.groups.delete(key)};
     const size=key==='Memory'?value.minimum+'–'+value.maximum+' MiB':value.Count+' ZIP'+(value.Count===1?'':'s')+' · '+Math.ceil(value.Bytes/1048576)+' MiB';
     label.append(tick,' ',title+' · '+size);line.append(label);out.append(line);
    }
    if(u.Extras.Resources||u.Extras.Shaders)out.append(node('p','Only visible ZIPs up to 256 MiB each are copied. Enable them in Minecraft after checking compatibility.'));
   }
   out.append(node('p','Your earlier profile '+u.Profile+' stays as it is, including its saves and settings. The new mod list uses a separate profile.'));
  };
  if(updatePick.key===reviewKey(job)&&setups.some(u=>u.Profile===updatePick.id))pick.value=updatePick.id;
  pick.onchange=()=>{updatePick.id=pick.value;updatePick.groups.clear();show()};
  c.append(label,node('p',about),out);show();
 }
 // Files whose authors only allow downloads from their own page. The browser
 // opens that page, and Game Harbor checks the exact saved file afterwards.
 function manualSummary(c,job){
  if(!job.Manual?.length)return;
  const fold=node('details');fold.append(node('summary','Each player downloads by hand · '+job.Manual.length));
  for(const m of job.Manual)fold.append(node('p',m.Name));
  c.append(fold);
 }
 function modSources(job){
  if(job.Manual?.length&&job.Manual.length===job.Total)return 'Every mod in this setup is a manual CurseForge download.';
  return job.Manual?.length?'This setup includes Modrinth releases and manual CurseForge downloads.':'These mods come from Modrinth.';
 }
 function manualFiles(c,job,supply){
  const files=job.Manual||[];
  if(!files.length)return true;
  const left=files.filter(f=>!f.Ready).length,box=node('div');
  box.append(node('strong','Download from the project page · '+(files.length-left)+' of '+files.length+' ready'));
  box.append(node('p','The host’s list names these CurseForge releases. Open each page, save that exact file, then let Game Harbor check its size and SHA-512. Verified files stay ready if you close Game Harbor.'));
  if(job.ManualNote){const note=node('p',job.ManualNote);note.setAttribute('role','alert');box.append(note)}
  for(const f of files){
   const name=(job.Paths||[]).find(p=>p.endsWith('-'+f.Page.split('/').pop()+'.jar'))||'mod';
   const item=node('div'),line=row(item);
   line.before(node('p',name.replace(/^mods\//,'')+' · '+(f.Size/1048576).toFixed(2)+' MiB · '+(f.Ready?'Verified':'Needed')+(f.Publisher?' · Matches CurseForge’s record':'')));
   if(/^https:\/\/www\.curseforge\.com\/minecraft\/mc-mods\/[a-zA-Z0-9_-]+\/files\/\d+$/.test(f.Page)){
    const link=node('a','Open project page');link.href=f.Page;link.target='_blank';link.rel='noopener noreferrer';line.append(link);
   }
   if(!f.Ready){
    line.append(button('Find in Downloads',()=>supply({Key:job.ManualKey,Name:f.ID}),true));
    const other=node('details'),path=node('input');path.setAttribute('aria-label','Full path of '+name);path.placeholder='Full path of the downloaded file';
    other.append(node('summary','Saved somewhere else'),path,button('Check this file',()=>{if(path.value.trim())supply({Key:job.ManualKey,Name:f.ID,Text:path.value.trim()})}));
    item.append(other);
   }
   box.append(item);
  }
  if(job.CurseAvailable&&files.some(f=>!f.Publisher))row(box).append(button('Check these with CurseForge',()=>{
   if(confirm('Send these project and file IDs to CurseForge with your saved key? It confirms that the publisher lists the same files.'))supply({Key:job.ManualKey,UseCurse:true});
  }));
  c.append(box);
  return !left;
 }
 const manualConsent=job=>!job.Manual?.length||confirm('Install '+job.Manual.length+' files you downloaded from their project pages? They match the host’s approved files, '+(job.Manual.every(f=>f.Publisher)?'and CurseForge lists the same files. ':'but this PC hasn’t confirmed them with CurseForge. ')+'Mods run on this PC. Continue only if you trust the host and authors.');
 function showGuest(){
  const key=JSON.stringify([guestState,guestError,offerError]);
  if(key===guestKey)return;
  guestKey=key;guestBox.replaceChildren();
  const g=guestState?.Guest,clear=()=>{guestError='';guestCall('closeGuestPack')};
  if(!g?.State&&!guestError)return;
  const c=card(guestBox,'Guest invite · mod setup');
  for(const text of [offerError,guestError])if(text){const p=node('p',text);p.setAttribute('role','alert');c.append(p)}
  if(!g?.State||g.State==='ended'){
   if(g?.Note)c.append(node('p',g.Note));
   row(c).append(button('Clear link',clear));return;
  }
  const job=guestState.PackJob,launch=guestState.PrismLaunch,unsure=g.State==='unsure';
  c.append(node('p',['Minecraft Java '+g.Version,loaderLabel(g)].filter(Boolean).join(' · ')),
   node('p','No Game Harbor account needed. Only join hosts you trust. Until '+new Date(g.Until*1000).toLocaleTimeString([],{hour:'2-digit',minute:'2-digit'})+' or when the host stops sharing.'));
  if(unsure)c.append(node('p','Can’t confirm this link right now, so nothing will start. '+g.Note));
  if(launch){
   const p=node('p',launch.Failed?'Prism exited with an error. Check your sign-in in Prism, then check the mods again.':'Launch requested in Prism · '+launch.Instance+'. Confirm the connection in Minecraft.');
   p.setAttribute('role','status');c.append(p);
  }
  const check=label=>button(label,()=>guestCall('reviewGuestPack'),true);
  if(!job){
   c.append(node('p','Get the host’s mod list, verify Modrinth releases and review any manual downloads. Nothing installs until you approve.'));
   row(c).append(check('Check required mods'));
  }else if(['checking','installing','ready'].includes(job.State)){
   const text=job.State==='checking'?(job.Manual?'Checking your downloaded file…':'Verifying the host’s mod list with Modrinth…'):job.State==='ready'?'Confirming the link, then opening Prism…':'Checking and installing files · '+job.Done+' of '+job.Total;
   const p=node('p',text);p.setAttribute('role','status');c.append(p);
   if(job.Total){const meter=node('progress');meter.max=job.Total;meter.value=job.Done;meter.setAttribute('aria-label',text);c.append(meter)}
   row(c).append(button('Cancel',()=>guestCall('cancelGuestPack')));
  }else if(job.State==='review'){
   const files=node('details'),list=node('ul');
   files.append(node('summary','Review client mods · '+job.Total+' · '+(job.Bytes/1048576).toFixed(1)+' MiB'),list);
   for(const path of job.Paths||[])list.append(node('li',path));
   c.append(files,node('p',modSources(job)+' Mods run on your PC. Continue only if you trust the host and authors. Game Harbor uses a separate Prism profile and leaves your others untouched.'));
   updateReview(c,job,'These are your recent setups from guest links. Guest links don’t say who the host is, so pick one only if you know it was this server.');
   if(job.Check&&!job.Check.Matches)c.append(node('p','Your earlier profile '+job.Previous+' no longer matches. Repair creates a separate one.'));
   if(job.Note)c.append(node('p',job.Note));
   const filesReady=manualFiles(c,job,args=>guestCall('supplyGuestPack',args));
   if(!filesReady){
    row(c).append(button('Cancel',()=>guestCall('cancelGuestPack')));
   }else if(job.NeedPrism){
    c.append(node('p','Install Prism Launcher and sign in with your Minecraft account, then return here.'));
    row(c).append(getPrismButton(),button('Check again',()=>guestCall('statusGuestPack')));
   }else{
    const player=prismPlayer();c.append(player.field);
    const go=button(job.Check?(job.Check.Matches?'Verify & join':'Repair & join'):job.Saved?'Resume & join':job.Updates?.length?'Update & join':'Install & join',()=>{
     const PrismPlayer=player.read();
     if(PrismPlayer!==null&&manualConsent(job))guestCall('installGuestPack',{Key:job.Approval,PrismPlayer,...updateSelection(job),...(job.Manual?.length?{ManualOK:true}:{})});
    },true);
    go.disabled=unsure;row(c).append(go,button('Cancel',()=>guestCall('cancelGuestPack')));
   }
  }else{
   c.append(node('p',job.Note||'Could not check these mods.'));
   row(c).append(check(job.State==='installed'?'Check mods again':'Try again'));
  }
  c.append(node('p','Joining yourself? Multiplayer → Direct Connection · '+g.Address));
  row(c).append(copy('Copy server address',g.Address),button('Clear link',clear));
 }
 if(!phone)setInterval(()=>{const state=guestState?.Guest?.State;if(!guestPending&&state&&state!=='ended')guestCall('statusGuestPack')},1500);
 function addressLinks(text){
  const match=/^https:\/\/boof\.life\/play\/#v1\/([a-z2-7]{26}\.play\.boof\.life)\/1\.12\.2\/(tekkit-2|hexxit-ii)$/.exec(text);
  const toronto=/^https:\/\/boof\.life\/play\/#v2\/([a-z2-7]{26}\.play\.boof\.life)\/([0-9]{1,3}(?:\.[0-9]{1,3}){1,2})\/(vanilla|modded|tekkit-2|hexxit-ii)$/.exec(text);
  return {match,toronto};
 }
 // A desktop launch is an offer, never consent to contact the host. Keep the
 // token out of the DOM, including the paste field and browser form history.
 const offer=node('div');$('linkBox').before(offer);
 function offerInvite(link){
  if(phone||typeof link!=='string')return;
  const {match,toronto}=addressLinks(link),setup=setupLink.exec(link);
  if(!match&&!toronto&&!setup||toronto&&toronto[2]!=='1.12.2'&&!['vanilla','modded'].includes(toronto[3]))return;
  focusInvite='';
  navigate('join');
  const host=(match||toronto||setup)[1],version=match?'1.12.2':(toronto||setup)[2];
  const name=match?.[2]||toronto?.[3];
  const kind=setup?'Host’s mod list':({'tekkit-2':'Tekkit 2','hexxit-ii':'Hexxit II',vanilla:'Vanilla',modded:'Modded'})[name];
  offer.replaceChildren();
  const c=card(offer,'Minecraft Java '+version+' · '+kind);
  c.append(node('p',host+(match?'':':25566')),node('p','Only review invitations from hosts you trust. Nothing will install or launch without your approval.'));
  const dismiss=()=>offer.replaceChildren();
  const review=button('Review invite',()=>{
    dismiss();
    $('pasteForm').hidden=false;
    readDiscord(link);
    $('linkBox').scrollIntoView({block:'nearest'});
  },true);
  row(c).append(review,button('Dismiss',dismiss));
  offer.scrollIntoView({block:'nearest'});
  c.tabIndex=-1;c.focus({preventScroll:true});
 }
 function readDiscord(offered){
  const field=$('discordURL'),out=$('linkResult');
  out.replaceChildren();
  const pasted=typeof offered==='string'?offered:field.value.trim(),setup=setupLink.exec(pasted);
  if(setup){
   field.value='';
   if(phone)out.append(node('p','Open this link in Game Harbor on your gaming PC to check the mods and join. Minecraft Java '+setup[2]),copy('Copy server address',setup[1]+':25566'));
   else guestCall('openGuestPack',{Text:pasted});
   return;
  }
  const {match,toronto}=addressLinks(pasted);
  if(!match&&!toronto){out.append(node('p','Paste the complete boof.life/play/ link, including the part after #.'));return}
  const address=toronto?toronto[1]+':25566':match[1];
  if(toronto&&['vanilla','modded'].includes(toronto[3])){
   field.value='';
   out.append(node('h3','Minecraft Java '+toronto[2]),
    node('p',toronto[3]==='modded'?'Ask the host for the exact modpack before joining.':'Use a vanilla profile with this Minecraft version.'),
    node('p','In Minecraft, choose Multiplayer → Direct Connection.'),node('p',address),
    copy('Copy server address',address),button('Clear link',()=>out.replaceChildren()));
   return;
  }
  if(toronto&&toronto[2]!=='1.12.2'){out.append(node('p','The invite has the wrong Minecraft version for this pack.'));return}
  const slug=toronto?toronto[3]:match[2];
  const pack=slug==='tekkit-2'?{title:'Tekkit 2 1.2.6',release:'tekkit-2@1.2.6'}:{title:'Hexxit II 1.6.1',release:'hexxit-ii@1.6.1'};
  field.value='';
  out.append(node('h3',pack.title),node('p','Minecraft Java 1.12.2 · Forge 14.23.5.2860 · Technic'),
   node('p','Only join hosts you trust. This link can expire and does not prove the server is online.'));
  missingTechnic(out,pack,state.WorkshopPort,true);
  out.append(node('p','Already installed? Launch this profile and use Multiplayer → Direct Connection with the address below.'),node('p',address),
   copy('Copy server address',address),button('Clear link',()=>out.replaceChildren()));
 }
 on('checkDiscord',readDiscord);
 on('refreshGames',()=>{samples.clear();gameKey='';refreshNow()});
 on('backToGames',()=>{focusInvite='';render();$('refreshGames').focus()});
 on('showDiscord',()=>{$('pasteForm').hidden=false;$('discordURL').focus()});
 $('discordURL').oninput=()=>$('linkResult').replaceChildren();
 $('discordURL').onkeydown=e=>{if(e.key==='Enter')readDiscord()};
 const chatTitle=t=>t.Title||t.Members.filter(n=>n!==state.Me.Name).join(', ')||'Archived chat';
 function readChat(t){
  if(thread!==t.ID)$('chatText').value='';
  thread=t.ID;
  if(page!=='messages')navigate('messages');
  run('read',{ID:thread});
 }
 function personIcon(label,group=false){
  const color=group?'lilac':['peach','lilac',''][label.charCodeAt(0)%3];
  const icon=node('span',group?'#':label.charAt(0).toUpperCase(),'personIcon '+color);
  icon.setAttribute('aria-hidden','true');return icon;
 }
 function chatPreview(t){
  const title=chatTitle(t),last=t.Messages?.at(-1),count=t.Unread?.[state.Me.Name];
  const b=button('',()=>readChat(t)),info=node('span','','personText');
  b.className='chatPreview';
  const prefix=last?.From===state.Me.Name?'You · ':t.Title&&last?last.From+' · ':'';
  info.append(node('strong',title),node('small',last?($('hidePreviews').checked?'Message hidden':prefix+last.Text):'Start a conversation'));
  b.append(personIcon(title,!!t.Title),info);
  if(count)b.append(node('span',count,'friendNumber'));
  return b;
 }
 function goToGames(){
  if($('joinNav'))$('joinNav').click();
  else navigate('join');
 }
 let previewExpiry=Infinity;
 function gamePreviews(){
  previewExpiry=Infinity;
  const box=$('friendGames');box.replaceChildren();
  const games=activeGames().sort((a,b)=>Number(!!a.Accepted)-Number(!!b.Accepted));
  if(lost||!games.length){box.append(node('p',lost?'Reconnect to check invitations.':'No current invitations.'));return}
  for(const i of games.slice(0,2)){
   if(i.Until)previewExpiry=Math.min(previewExpiry,i.Until*1000);
   const r=i.Room,preview=node('div','','invitePreview'),info=node('div');
   const link=state.Links?.[i.ID],down=state.JoinProblems?.[i.ID]||['failed','offline','month','denied','busy','unreachable'].includes(link);
   const status=down?'Unavailable':link==='ready'?'Connected':i.Accepted?'Accepted':'Invited';
   info.append(node('small','●　'+status,down?'':'online'),node('strong',r.World||r.Pack||i.From+'’s server'),
     node('p',[i.From+' invited you',r.Game,r.World&&r.Pack].filter(Boolean).join(' · ')));
   preview.append(info,button('View invite →',()=>{goToGames();openGame(i)},true));
   box.append(preview);
  }
 }
 let expandedFriend='',friendMode='',friendsAccount='';
 function showRoster(){
  const s=state,box=$('roster'),query=value('friendSearch').toLowerCase();
  box.replaceChildren();
  const friends=[...(s.Friends||[])].sort((a,b)=>Number(!!b.Online)-Number(!!a.Online));
  $('onlineCount').textContent=friends.filter(f=>f.Online).length+' online';
  const unread=new Map();
  for(const t of s.Threads||[])if(!t.Title&&t.Members.length===2)unread.set(chatTitle(t),t.Unread?.[s.Me.Name]);
  for(const f of friends){
   const n=f.Name;
   if(!n.toLowerCase().includes(query)&&!f.Minecraft?.toLowerCase().includes(query))continue;
   const item=node('div'),line=node('div','','personLine'),info=node('span','','personText'),actions=node('div','','friendActions');
   info.append(node('strong',n),node('small',f.Online?'● Online':'Offline',f.Online?'online':''));
   const count=unread.get(n);
   actions.append(button('Chat'+(count?' · '+count:''),()=>run('chat',{Target:n})));
   const open=expandedFriend===n?friendMode:'';
   function toggle(label,mode){
    const b=button(label,()=>{
     expandedFriend=n;friendMode=open===mode?'':mode;showRoster();
     const replacement=[...box.querySelectorAll('button')].find(btn=>btn.getAttribute('aria-label')===b.getAttribute('aria-label'));
     replacement?.focus({preventScroll:true});
    });
    b.setAttribute('aria-expanded',open===mode);
    b.setAttribute('aria-label',mode+' for '+n);
    return b;
   }
   if(s.Rooms?.length&&(f.Online||open==='Invite'))actions.append(toggle('Invite','Invite'));
   const more=toggle('•••','More actions');more.className='moreFriend';actions.append(more);
   line.append(personIcon(n),info,actions);item.append(line);box.append(item);
   if(open==='More actions'){
    const details=card(item,name(f));
    friendOptions(details,f,s);
    if(!f.Online&&s.Rooms?.length)row(details).append(toggle('Invite','Invite'));
   }
   if(open==='Invite'&&s.Rooms?.length)friendInvites(card(item,'Invite '+n),f,s);
   else if(problem?.Op==='invite'&&problem.args.Target===n)friendInvites(item,f,s,false);
  }
  if(query)for(const t of s.Threads||[])if(t.Title?.toLowerCase().includes(query))box.append(chatPreview(t));
  if(!box.childElementCount)box.append(node('p',query?'No matching friends or groups.':'Choose Add friend to connect with someone in your community.'));
 }
 function friendsHome(s){
  const count=s.Incoming?.length||0;
  $('requestCount').hidden=!count;$('requestCount').textContent=count;
  const requests=$('requests');requests.replaceChildren();
  friendRequests(requests,s);
  if(!requests.childElementCount)requests.append(node('p','No pending requests.'));
  showRoster();gamePreviews();
  const recent=$('recentChats');
  const latest=t=>t.Messages?.at(-1)?.At||0;
  const chats=[...(s.Threads||[])].sort((a,b)=>latest(b)-latest(a));
  recent.replaceChildren(...chats.slice(0,3).map(chatPreview));
  if(!chats.length)recent.append(node('p','Choose Chat beside a friend to start a conversation.'));
 }
 if(!phone){
  if($('subhead'))$('subhead').append($('friendsActions'));
  $('friendsHeading').hidden=!!$('subhead');
  $('friendBoard').hidden=false;
  $('addFriendForm').hidden=true;
  $('friendSearch').oninput=showRoster;
  on('openJoin',goToGames);
  on('requestsToggle',()=>{
   const open=$('requests').hidden;
   $('requests').hidden=!open;$('requestsToggle').setAttribute('aria-expanded',open);
   $('requestArrow').textContent=open?'↓':'→';
  });
  on('addFriend',()=>{
   const form=$('addFriendForm');form.hidden=!form.hidden;
   $('addFriend').setAttribute('aria-expanded',!form.hidden);
   if(!form.hidden)$('lookup').focus();
  });
  on('newGroup',()=>{navigate('messages');$('groupForm').open=true;$('groupName').focus()});
 }
 function friendRequests(list,s){
  for(const n of s.Incoming||[])row(card(list,n+' wants to be friends')).append(action('Accept','accept',n),action('Decline','remove',n),action('Block','block',n));
  for(const n of s.Outgoing||[])row(card(list,'Waiting for '+n)).append(action('Cancel request','remove',n));
 }
 function friendOptions(c,friend,s){
    const n=friend.Name;
    if(friend.Minecraft)c.append(node('p','Minecraft · '+friend.Minecraft));
    const actions=row(c);
    if(phone)actions.append(button('Chat',()=>run('chat',{Target:n}),true));
    actions.append(action(s.Muted?.includes(n)?'Unmute':'Mute','mute',n),
     button('Remove',()=>confirm('Remove '+n+'? You will leave shared group chats.')&&run('remove',{Target:n})),
     button('Block',()=>confirm('Block '+n+' and leave shared chats?')&&run('block',{Target:n})));
 }
 // Local host choices. Kept outside the cards so a refresh never clears them.
 let syncPicker=null,syncPicks=null;
 const syncConsent='Send enabled mod hashes to Modrinth to find exact releases? You can review the counts before sharing the client mod list.';
 async function openSyncPicker(session,manual=false){
  const mine=syncPicker={session,manual,loading:true};render();
  try{
   const result=await rpc({Op:'syncProfiles',Room:{Session:session}});
   mine.profiles=result.Profiles||[];
   mine.curse=result.CurseAvailable;
  }
  catch(e){mine.error=String(e)}
  mine.loading=false;
  if(syncPicker===mine)render();
 }
 function syncProfilePicker(c,room){
  const p=syncPicker?.session===room.Session?syncPicker:null;
  if(!p)return;
  const close=button('Cancel',()=>{syncPicker=null;render()});
  if(p.loading||p.error||!p.profiles.length){
   c.append(node('p',p.loading?'Looking for matching Prism profiles…':p.error||'No Prism profile on this PC uses Minecraft '+room.Version+' with '+loaderLabel(room)+'.'));
   row(c).append(close);return;
  }
  const label=node('label','Working Prism profile '),pick=node('select');
  for(const v of p.profiles)pick.append(new Option(v.Pack,v.ID));
  if(p.choice)pick.value=p.choice;
  pick.onchange=()=>p.choice=pick.value;
  label.append(pick);
  c.append(label,node('p','Compares enabled mods in this profile with the server. You choose what to add. Game Harbor checks supported display settings for Sodium and Mod Menu locally. Only values you select can be shared. Worlds and accounts stay private.'));
  const compare=withCurse=>{
   const prompt='Send hashes of enabled mods from the server and this profile to Modrinth? '+
    (withCurse?'For files Modrinth doesn’t recognize, send fingerprints and matching project IDs to CurseForge with your saved key. Each player downloads selected CurseForge files by hand. ':'')+
    'You choose any additions before sharing.';
   if(!pick.value||!confirm(prompt))return;
   syncPicker=null;run(p.manual?'prepareManual':'prepareSync',{Name:pick.value,Room:{Session:room.Session},...(withCurse&&!p.manual?{UseCurse:true}:{})});
  };
  const actions=row(c);
  actions.append(button('Compare with server',()=>compare(p.manual),true));
  if(!p.manual&&p.curse)actions.append(button('Compare with CurseForge too',()=>compare(true)));
  actions.append(close);
 }
 function reviewConfigs(c,job,selected){
  if(!job.Configs?.length)return;
  c.append(node('strong',selected?'Optional client settings':'Included client settings'));
  c.append(node('p',selected?'Select a file to share only the switches shown here. Include its mod too.':'New profiles start with these values. Existing profiles keep your edits.'));
  for(const cfg of job.Configs){
   const line=node('div'),path='config/'+cfg.File;
   if(selected){
    const label=node('label'),box=node('input');
    box.type='checkbox';box.checked=selected.has(cfg.File);
    box.onchange=()=>{if(box.checked)selected.add(cfg.File);else selected.delete(cfg.File)};
    label.append(box,' ',path);line.append(label);
   }else line.append(node('strong',path));
   const text=node('p',cfg.JSON);text.style.overflowWrap='anywhere';line.append(text);c.append(line);
  }
 }
 function syncAdditions(c,job){
  const mods=job.Additions||[],offered=mods.filter(m=>m.ID),other=mods.filter(m=>!m.ID);
  if(syncPicks?.key!==job.Approval)syncPicks={key:job.Approval,configs:new Set(),ids:new Set(offered.filter(m=>m.Needed).map(m=>m.ID))};
  const ids=syncPicks.ids;
  c.append(node('p',offered.length?'These mods are in '+job.Profile+' but not on the server. Choose what friends should install.':'No mods in '+job.Profile+' can be added to the server’s list.'));
  for(const m of offered){
   const label=node('label'),box=node('input');
   box.type='checkbox';box.checked=ids.has(m.ID);
   box.onchange=()=>{if(box.checked)ids.add(m.ID);else ids.delete(m.ID)};
   label.append(box,' ',m.Name+(m.Manual?' · CurseForge · Each player downloads by hand':m.Needed?' · Needed by another shared mod':m.Side==='optional'?' · Optional':''));
   const line=node('div');line.append(label);c.append(line);
  }
  if(other.length){
   const fold=node('details');fold.append(node('summary','Not included · '+other.length));
   for(const m of other)fold.append(node('p',m.Name+' · '+m.Note));
   c.append(fold);
  }
  const configs=syncPicks.configs;
  reviewConfigs(c,job,configs);
  row(c).append(button('Review invitation',()=>run('selectSync',{SyncApproval:job.Approval,SyncAdditions:[...ids],...(configs.size?{SyncConfigs:[...configs]}:{})}),true),button('Cancel check',()=>run('cancelSync')));
 }
 function failedModChecks(c,room,job,s){
  const inspect=withCurse=>{
   const prompt='Send server mod hashes to Modrinth? '+(withCurse?'For unknown files, send fingerprints to CurseForge with your saved key. ':'')+'This check won’t install or share files.';
   if(confirm(prompt))run(withCurse?'inspectCurse':'inspectMods',{Room:{Session:room.Session}});
  };
  const checks=row(c);
  checks.append(button('Check individual files',()=>inspect(false)));
  if(job.CurseAvailable)checks.append(button('Check with CurseForge too',()=>inspect(true)));
  if(job.CanManual&&s.SyncManual){
   if(!job.ManualNeedsProfile)checks.append(button('Share with manual downloads',()=>{
    if(confirm('Check these mods again with Modrinth and CurseForge using your saved key? You can review the list before inviting anyone. Each player will download these files from their project pages.'))run('prepareManual',{Room:{Session:room.Session}});
   },true));
   checks.append(button('Add mods from my client profile first',()=>openSyncPicker(room.Session,true)));
  }
  for(const issue of job.Issues||[]){
   const item=node('p');item.append(node('strong',issue.Name),node('span',' · '+issue.Reason));
   if(/^https:\/\/(?:www\.curseforge\.com\/minecraft\/mc-mods\/[a-zA-Z0-9_-]+\/files\/\d+|modrinth\.com\/mod\/[a-zA-Z0-9]+\/version\/[a-zA-Z0-9]+)$/.test(issue.Page)){
    const link=node('a',' View release');link.href=issue.Page;link.target='_blank';link.rel='noopener noreferrer';item.append(link);
   }
   c.append(item);
  }
 }
 function scanMods(room,job){
  return button(job?'Check mods again':'Check server mods',()=>{
   if(confirm('Send enabled mod hashes to Modrinth to find exact releases? You can review the counts before sharing the client mod list.'))run('prepareSync',{Room:{Session:room.Session}});
  },true);
 }
 // Mirror View.syncs. Earlier communities knew the loader names but
 // accepted a narrower set of Minecraft versions.
 function supportsModSetup(s,room){
   if(!s.SupportsSync||room.Loader&&room.Loader!=='fabric'&&!s.SyncLoaders?.includes(room.Loader))return false;
   if(s.SyncPolicyVersion>=2)return true;
   if(room.Loader==='fabric')return !/^1[.]20[.][1-4]$/.test(room.Version);
   return room.Loader!=='neoforge'||room.Version==='1.21.1';
 }
 function friendInvites(c,friend,s,showRooms=true){
   const n=friend.Name;
   const supported=room=>supportsModSetup(s,room);
   const syncFor=room=>room.CustomSync&&supported(room)&&s.SyncHost?.Session===room.Session?s.SyncHost:null;
   const send=(room,Relay,manual=false)=>{
     const job=syncFor(room);
     const sync=!manual&&job?.State==='review'&&job.Approval;
     const msg=s.LANSession && s.LANSession===room.Session?'Invite '+n+' to your open Minecraft world? Anyone with the address can join.':room.Game==='Minecraft'?'Invite '+n+' to Minecraft '+room.Version+'? On a restricted world check access for '+(friend.Minecraft||'their Java name')+'. Windows adds this player to the approved list. Verify the name before continuing.':'Send '+n+' the join details for '+room.Game+'?';
     const extra=sync?' Share the reviewed client mod list'+(job.Configs?.length?' and selected settings':'')+' with '+n+' through this community?':room.CustomSync?' Your friend will need to set up the pack manually.':'';
     if(confirm(msg+extra))run('invite',{Target:n,Room:{Session:room.Session,Relay},Minecraft:friend.Minecraft,...(sync?{SyncApproval:sync}:{})},'Invitation sent.');
   };
    if(showRooms)for(const room of s.Rooms||[]){
     if(room.CustomSync&&supported(room)&&room.Address){
      const job=syncFor(room);
      c.append(node('strong','Custom pack · Minecraft '+room.Version+' · '+loaderLabel(room)));
      if(job?.State==='additions'){syncAdditions(c,job);continue}
      if(job?.State==='review'){
       c.append(node('p',job.Required+' required and '+job.Optional+' optional client mods included. '+(job.Added?job.Added+' added from your Prism profile. ':'')+job.ServerOnly+' server-only mods excluded.'));
       reviewConfigs(c,job);
       manualSummary(c,job);
       c.append(button('Invite without mod setup',()=>send(room,!s.LocalOnly,true)));
       if(job.Editable)c.append(button('Start mod check over',()=>run('cancelSync')));
      }else{
       const actions=row(c);
       if(job?.State==='checking'){
        if(job.Restoring)actions.append(node('span','Rechecking the previous invitation on this PC…'));
        else actions.append(node('span','Checking server mods with Modrinth…'),button('Cancel check',()=>run('cancelSync')));
       }else{
        if(job?.Note)c.append(node('p',job.Note));
        if(job?.State==='failed')failedModChecks(c,room,job,s);
        actions.append(button(job?'Check mods again':'Check server mods',()=>{
         if(confirm(syncConsent))run('prepareSync',{Room:{Session:room.Session}});
        },true),button('Use my working client profile',()=>openSyncPicker(room.Session)));
        actions.append(button('Invite without mod setup',()=>send(room,!s.LocalOnly,true)));
        c.append(node('p','Review the mods and any optional settings before sharing. Your mod files stay on this PC.'));
        syncProfilePicker(c,room);
       }
       continue;
      }
     }else if(room.CustomSync&&!supported(room)){
      c.append(node('p','This community needs Preview 28 for automatic mod setup. You can still invite your friend and share the pack separately.'));
     }else if(room.Game==='Minecraft'&&room.Pack){
      c.append(node('p',room.Pack+(pinnedPack(room)||matchingTechnic(room)?' · Friends can check the matching pack from this invite.':room.Pack==='Vanilla'?'':' · No automatic pack. Share your client pack separately.')));
     }
     if(room.Game!=='Minecraft')c.append(node('p',[room.World,room.Pack,room.Version].filter(Boolean).join(' · ')));
     if(!room.Address){c.append(node('p','Getting join details…'));continue}
     if(s.HomeSessions?.includes(room.Session)){
      c.append(node('p','Home network only. Choose Online in the server profile and restart to invite friends across homes.'));
      row(c).append(button('Invite to '+room.Game+' at home',()=>send(room,false)));
      continue;
     }
     const lanValheim=room.Game==='Valheim'&&!/^(?:Join code )?\d{6}$/.test(room.Address);
     if(lanValheim)c.append(node('p','This world is on your home network. Start it with Crossplay for friends elsewhere.'));
     const bar=row(c);
     bar.append(button(lanValheim?'Invite to Valheim at home':'Invite to '+room.Game,()=>send(room,room.Game!=='Valheim'&&!s.LocalOnly),true));
     if(room.Game!=='Valheim'&&!s.LocalOnly)bar.append(button('Same Wi-Fi or Ethernet',()=>send(room,false)));
    }
    sendProblem(c,friend,s,send);
  }
 function render(){
  const s=state,me=s.Me?.Name,alerts=s.Alerts||0;
  if(!phone&&$('accountNav')&&$('pageTitle')&&$('paired')&&!$('paired').hidden){
   const tab=page==='profile'?'accountNav':page==='join'?'joinNav':'communityNav';
   $('pageTitle').textContent=tab==='accountNav'?'Account':tab==='joinNav'?'Join game':'Friends & chat';
   for(const id of ['accountNav','joinNav','communityNav']){
    if(id===tab)$(id).setAttribute('aria-current','page');else $(id).removeAttribute('aria-current');
   }
  }
  showGames();
  directUI(s.Direct);playerChoice(s);
  $('welcome').hidden=!!me;$('signedIn').hidden=!me;
  const home=!phone&&!!me&&page==='friends';
  $('friendsActions').hidden=!home;
  $('social').classList.toggle('friendsHome',home);
  $('communityTitle').hidden=home||(page==='profile'&&!!me)||(!me && !!$('communityNav'));
  const account=me?JSON.stringify([me,!!s.Alternate,!!s.LocalOnly,!!s.Public]):'';
  if(!phone&&friendsAccount!==account){
   friendsAccount=account;previewExpiry=Infinity;
   for(const id of ['requests','roster','friendGames','recentChats'])$(id).replaceChildren();
   $('groupForm').open=false;
   expandedFriend=friendMode=$('friendSearch').value=$('lookup').value=$('groupName').value=$('groupMembers').value='';
   $('addFriendForm').hidden=true;
   $('addFriend').setAttribute('aria-expanded','false');
   $('requests').hidden=true;
   $('requestsToggle').setAttribute('aria-expanded','false');
   $('requestArrow').textContent='→';
  }
  $('communityTitle').textContent=me?name(s.Me):page==='profile'?'Account':'Friends & chat';
  $('accountName').textContent=me||'';
  $('accountIcon').textContent=s.Me?.Avatar||'';
  $('accountScope').textContent=s.LocalOnly?'Home network account':s.Public?'Online account · Toronto':'Community account';
  if(!me){$('deviceList').replaceChildren();$('privacy').replaceChildren();$('mcName').value='';$('visible').checked=false;$('avatar').value='';dirty=false}
  $('people').textContent='Friends & chat'+(alerts?' ('+alerts+')':'');
  if(phone)phone.state(s,page);
  const choices=$('connectionChoice');
  choices.replaceChildren();
  $('hostCommunity').hidden=$('restartHost').hidden=!allowHosting||!!s.Alternate;
  if(s.Alternate){
   choices.append(node('strong',me?'Online community':'Join an online community'),button('Back to home account',()=>run('selectHome')));
  }else if(me){
   if(phone||s.LocalOnly||!$('startupNetwork'))choices.append(node('strong',s.LocalOnly?'Home network only':'Online community'));
   if(s.LocalOnly&&!phone)choices.append(button(s.HasAlternative?'Switch to online account':'Play across homes',()=>run('selectOnline'),true));
  }
  if(s.Public&&(!home||!$('startupNetwork')))choices.append(node('span','Toronto · public'));
  choices.hidden=!choices.childElementCount||(page==='profile'&&!!me&&!choices.querySelector('button'));
  if(s.LocalOnly&&me&&!phone)choices.append(node('p','Your home profile stays saved when you switch.'));
  $('shareFriend').hidden=!me||!s.FriendCodes;
  $('friendCode').hidden=!s.CanShare;
  $('revokeFriendCode').hidden=!s.PendingCode;
  $('originalCode').hidden=!!s.CanShare;
  permanentAddress(s);
  if(!me){priorInbox=undefined;linkRows=[];joinRows=[];$('liveInvites').replaceChildren();$('selectedGame').replaceChildren();return;}
  const invites=(s.Invites||[]).filter(i=>i.To===me&&!i.Accepted).length;
  if(!phone&&home!==($('socialTabs').parentNode===$('friendsPage'))){
   if(home)$('friendBoard').after($('socialTabs'));
   else $('friendsPage').before($('socialTabs'));
  }
  $('socialTabs').replaceChildren(...[['friends','Friends',s.Incoming?.length],['messages','Chat',s.Unread],['invites','Invitations',invites],['profile','Account'],...(!phone?[['join','Join game',activeGames().length]]:[])].map(([id,label,n])=>{
   const b=button(label+(n?' · '+n:''),()=>navigate(id));b.setAttribute('aria-pressed',page===id);
   b.hidden=home&&(id==='friends'||id==='join');
   if(home&&id==='messages')b.textContent='All chats'+(n?' · '+n:'');
   if(home&&id==='profile')b.textContent=name(s.Me)+' · Account';
   $(id+'Page').hidden=page!==id;return b;
  }));
  const typing=customCard?.contains(document.activeElement)&&document.activeElement;
  const list=$('socialFriends');list.replaceChildren();checkUI=null;
  if(!phone && s.LANEnabled){
   const box=card(list,'Minecraft Java · Open to LAN');
   const active=s.LANSession && s.Rooms?.find(r=>r.Session===s.LANSession);
   if(active){
    box.append(node('p',active.Version+' · '+active.Address+' · Anyone with the address can join. Choose Invite beside a friend. Keep your world open.'));
    row(box).append(button('Stop sharing this world',()=>run('stopLAN')));
    box.append(node('p','Stops Harbor invites and the guest address. Close the world in Minecraft to end direct LAN access.'));
   }else if(s.MinecraftAddress || s.GuestAddress || s.Custom){
    box.append(node('p','Stop the current guest address before choosing a LAN world.'));
   }else{
    box.append(node('p','In singleplayer, choose Open to LAN → Start LAN World. Match the port shown in chat.'));
    row(box).append(button('Find my open world',()=>run('findLAN')));
    if(s.LANSearched && !s.LANChoices?.length)box.append(node('p','No matching Java world answered on this PC. Check the port and try again.'));
    if(s.LANChoices?.length)box.append(node('p','Choosing a world checks Minecraft sign-in once. Anyone with the address can join. Invites and public addresses are separate steps.'));
    for(const world of s.LANChoices||[])row(box).append(button('Use '+world.Version+' · port '+world.Port,()=>run('selectLAN',{ID:world.ID}),true));
   }
  }
  if(!phone)guestServers(list,s);
  if(!phone && !s.MinecraftSharing && s.Rooms?.some(r=>r.Game==='Minecraft')){
   const help=card(list,'Invite Minecraft friends');
   help.append(node('p',s.LocalOnly?'Use Play across homes or switch to your online account to invite friends outside your home.':'Guest addresses are unavailable here. Add your friend in the same online community and choose Invite beside their name, then Invite to Minecraft.'));
  }
  if(!phone && s.MinecraftSharing){
   const world=s.Rooms?.find(r=>r.Game==='Minecraft'&&(!s.ShareSession||r.Session===s.ShareSession));
   if(world){
    const box=card(list,'Guest access · '+(world.Pack||'Minecraft Java'));
    const access=s.GuestAnyone?'Anyone with the address can join.':'Only approved Java accounts can join.';
    if(!s.MinecraftAddress && s.ShareSession)box.append(node('p','No router changes needed. Create an address, wait for the test, then copy the guest invite and send it privately.'));
    const paired=matchingTechnic(world);
    // Guests without an account can get the exact mods, but only from a
    // one-time address and a mod check that the host has just approved.
    const canSetup=!!(world.CustomSync&&s.GuestSync&&supportsModSetup(s,world));
    const modCheck=canSetup&&s.SyncHost?.Session===world.Session?s.SyncHost:null;
    const guestSetup=s.MinecraftAddress&&s.GuestSession===world.Session&&s.GuestUntil*1000>Date.now()&&setupLink.test(s.GuestSetup||'')?s.GuestSetup:'';
    if(paired)box.append(node('p','Everyone needs '+paired.title+'. On boof.life, a one-time address can be shared as a Discord link after the connection test passes.'));
    if(guestSetup)box.append(node('p','Mod setup is included. Anyone with the guest link can see the required mods. The link ends when you stop sharing, the server stops or its mods change.'));
    else if(canSetup&&s.MinecraftAddress)box.append(node('p','This address has no mod setup. To include it, stop sharing and create a new address.'));
    else if(!canSetup && !paired && !s.GuestPackURL && world.Loader!=='vanilla' && world.Pack!=='Vanilla'){
     box.append(node('p','No pack link is included. Send your friend the exact pack version or mod list separately.'));
    }
    if(s.MinecraftAddress){
     const until=new Date(s.GuestUntil*1000);
     const publicHost=s.Public&&/^([a-z2-7]{26}\.play\.boof\.life):25566$/.exec(s.MinecraftAddress);
     const version=/^[0-9]{1,3}(?:\.[0-9]{1,3}){1,2}$/.test(world.Version)?world.Version:'';
     const kind=paired?.slug||(world.Loader==='vanilla'||world.Pack==='Vanilla'?'vanilla':'modded');
     const publicLink=publicHost&&version&&s.GuestSession===world.Session&&s.GuestUntil*1000>Date.now()?
       'https://boof.life/play/#v2/'+publicHost[1]+'/'+version+'/'+kind:'';
     const discord=guestSetup||publicLink||(paired && !s.GuestPackURL && s.MinecraftAddress!==s.PermanentAddress &&
       /^[a-z2-7]{26}\.play\.boof\.life$/.test(s.MinecraftAddress) && s.GuestSession===world.Session &&
       s.GuestUntil*1000>Date.now() ? 'https://boof.life/play/#v1/'+s.MinecraftAddress+'/1.12.2/'+paired.slug : '');
     const pack=guestSetup ? 'For the exact mods, open Game Harbor → Join game → Paste invite link: '+guestSetup : paired ? 'Technic · '+paired.title+' · Use this exact release.' : s.GuestPackURL ? 'Use this exact modpack release: '+s.GuestPackURL :
       world.Loader==='vanilla'||world.Pack==='Vanilla' ? '' : 'Ask the host for the matching mods before joining.';
     const invite=[
       ['Minecraft Java '+world.Version,loaderLabel(world)].filter(Boolean).join(' · '),
       access,'Sign in to Minecraft Java. No Game Harbor account '+(guestSetup?'needed.':'or app needed.'),
       pack,'Multiplayer → Direct Connection',s.MinecraftAddress,
       'Expires '+until.toUTCString()+' or when the host stops sharing.',
       s.MinecraftAddress===s.PermanentAddress?'The host may use the same address next time.':''
     ].filter(Boolean).join('\n');
     box.append(node('p',s.MinecraftAddress),node('p','Expires '+until.toLocaleString()+'. Keep Game Harbor open. '+access));
     const preview=node('details');preview.append(node('summary','Preview guest invite'));
     for(const line of invite.split('\n'))preview.append(node('p',line));
     box.append(preview);
     const [send,again]=guestCheck(box,invite,'TCP');
     const actions=row(box);
     if(discord){
      const link=copy(guestSetup?'Copy guest link with mod setup':s.Public?'Copy guest link':'Copy Discord link',discord);
      link.onclick=((copyNow)=>()=>{if(Date.now()>=s.GuestUntil*1000){note('This invite has expired. Create a new address.');return}copyNow()})(link.onclick);
      actions.append(link);
      const update=checkUI;
      checkUI=()=>{update();link.disabled=state.GuestCheck?.State!=='ok'};
      checkUI();
     }
     actions.append(send,copy('Copy address',s.MinecraftAddress),again,button('Stop sharing',()=>run('stopSharing')));
    }else if(s.GuestAddress||s.Custom){
     box.append(node('p','Stop the current guest address to share this world.'));
    }else if(s.ShareSession){
     box.append(node('p',access+' Guests need Minecraft Java and matching mods. No Game Harbor account or app needed. Sharing lasts up to two hours.'));
     const consent=access+' Anyone with the address can check server status. The relay operator can see game traffic. Create this address?';
     const again=s.GuestAnyone?' A permanent name can be guessed or passed on. Anyone who learns it can try to join next time as well.':' A permanent name can be guessed or passed on, and works again next time you share with it.';
     const shareOp=s.GuestAnyone?'sharePublicMinecraft':'shareMinecraft';
     const share=Permanent=>confirm(consent+(Permanent?again:''))&&run(shareOp,{Room:{Session:s.ShareSession},...(Permanent?{Permanent}:{})});
     if(canSetup){
      box.append(node('strong','Include mod setup'));
      if(modCheck?.State==='review'){
       box.append(node('p',modCheck.Required+' required and '+modCheck.Optional+' optional client mods. '+modCheck.ServerOnly+' server-only mods excluded.'));
       reviewConfigs(box,modCheck);
       manualSummary(box,modCheck);
       if(modCheck.Added)box.append(node('p',modCheck.Added+' added from your Prism profile.'));
       if(modCheck.Editable)box.append(button('Start mod check over',()=>run('cancelSync')));
       row(box).append(button('Create address with mod setup',()=>confirm(consent+' The guest link includes your reviewed client mod list'+(modCheck.Configs?.length?' and selected settings':'')+'. Anyone with the link can inspect the required mods and forward it.')&&
        run(shareOp,{Room:{Session:s.ShareSession},SyncApproval:modCheck.Approval}),true));
      }else if(modCheck?.State==='additions'){
       syncAdditions(box,modCheck);
      }else if(modCheck?.State==='checking'){
       row(box).append(node('span','Checking server mods with Modrinth…'),button('Cancel check',()=>run('cancelSync')));
      }else{
       box.append(node('p',modCheck?.Note||'Check your server mods once so guests without an account can install matching ones from the link.'));
       if(modCheck?.State==='failed')failedModChecks(box,world,modCheck,s);
       row(box).append(scanMods(world,modCheck),button('Use my working client profile',()=>openSyncPicker(world.Session)));
       syncProfilePicker(box,world);
      }
      box.append(node('p','Or share only the address and send the mod list yourself.'));
     }
     if(s.PermanentAddress){
      box.append(node('p',again.trim()+' A one-time address is more private.'));
      row(box).append(button('Use '+s.PermanentAddress,()=>share(true),true),button('Create one-time address',()=>share(false)));
     }else row(box).append(button(canSetup?'Create address only':'Create join address',()=>share(false),!canSetup));
    }else box.append(node('p','Waiting for Game Harbor to verify this world’s connection and player settings.'));
   }
  }
  if(!phone)shareAnother(list,s);
  if(typing?.isConnected)typing.focus();
  if(s.Hosted){const admin=node('details');admin.append(node('summary','Manage home community'));list.append(admin);admin.append(button('Share community code',()=>run('code')),button('Replace code',()=>confirm('Invalidate the old registration code? Signed-in users keep access.')&&run('rotate')));}
  if(phone){
   friendRequests(list,s);
  if(!s.Friends?.length)list.append(node('p',s.CanShare?'Send a friend code privately to someone new, or add an existing member by username.':'Ask a friend in the same community for their username.'));
  for(const friend of s.Friends||[]){
    const n=friend.Name,c=card(list,name(friend)+(friend.Online?' · Online':''));
    friendOptions(c,friend,s);
    friendInvites(c,friend,s);
   }
  }else if(home)friendsHome(s);
  if(phone)list.append(node('p','Send a saved server address from Servers, or invite a friend from your hosting PC.'));
  else if(!s.Rooms?.length)list.append(node('p','Start a server to invite friends here.'));
  else if(!s.LocalOnly)list.append(node('p','Invite works across homes when both players use the same online community. Keep Game Harbor open. Valheim needs Crossplay for friends away from home.'));
  const chats=s.Threads||[];
  const current=chats.find(t=>t.ID===thread);
  $('threads').replaceChildren(...chats.map(t=>button(chatTitle(t)+(t.Unread[me]?' ('+t.Unread[me]+')':''),()=>readChat(t),thread===t.ID)));
  $('chatTitle').textContent=current?chatTitle(current)+' · '+current.Members.join(', '):'Select a conversation or choose Chat beside a friend.';
  $('composer').hidden=!current;
  const log=$('timeline');
  if(log.dataset.last!==JSON.stringify(current||{})){
   log.dataset.last=JSON.stringify(current||{});log.replaceChildren();
   for(const m of current?.Messages||[]){const p=node('p');p.append(node('b',m.From+'  ·  '+new Date(m.At*1000).toLocaleTimeString([], {hour:'2-digit',minute:'2-digit'})+'   '),m.Text);log.append(p)}
   log.scrollTop=log.scrollHeight;
  }
  // Keep the profile picker intact across unrelated chat and presence updates.
  // Links are left out because showLinks changes them without a rebuild.
  const selected=page==='join'?focusInvite:'';
  const inboxKey=JSON.stringify([selected,me,!!s.Direct,s.Direct?.InviteID,s.Direct?.InviteID&&s.Direct.State,s.WorkshopPort,s.PackJob,s.PrismLaunch,s.JoinProblems,problem?.Op==='join'&&problem,...(s.Invites||[]).map(i=>JSON.stringify(i)).sort()]);
  if(inboxKey!==priorInbox){
  priorInbox=inboxKey;
  $('selectedGame').replaceChildren();$('liveInvites').replaceChildren();
  const inbox=selected?$('selectedGame'):$('liveInvites');linkRows=[];joinRows=[];
  if(!s.Invites?.length)inbox.append(node('p','No game invitations yet. Keep the host server running while you join.'));
  for(const i of s.Invites||[]){
   if(selected&&i.ID!==selected)continue;
   const mine=i.From===me,r=i.Room,c=card(inbox,[r.Game,r.World,r.Version,r.Pack].filter(Boolean).join(' · '));
   c.append(node('p',(mine?'To '+i.To:'From '+i.From)+(i.Accepted?' · Accepted':' · Expires '+new Date(i.Until*1000).toLocaleTimeString())+(r.Relay?' · Game relay':'')));
   if(!mine)guestGame(c,i);
   addLink(c,i,mine);
   addJoin(c,i,mine);
   if(s.JoinProblems?.[i.ID]){
    c.append(node('p',s.JoinProblems[i.ID]));
    // Every update tries to open the local game port again.
    if(!phone)row(c).append(button('Retry connection',refreshNow));
   }
   const refused=!mine&&!i.Accepted&&problem?.Op==='join'&&problem.args.ID===i.ID;
   if(refused)explain(c);
   const technic=matchingTechnic(r);
   const custom=!!i.CustomDigest;
   const pinned=custom||pinnedPack(r)||technic?.scanned;
   const job=pinned&&s.PackJob?.ID===i.ID?s.PackJob:null;
   const vanilla=!pinned&&r.Pack==='Vanilla'&&(!r.Loader||r.Loader==='vanilla');
   // GP1 client requirements come from the reviewed release, not the host runtime.
   const reviewed=['review','installed'].includes(job?.State);
   const target=pinned?(reviewed?{Loader:job.Loader,LoaderVersion:job.LoaderVersion||(job.Loader==='fabric'?job.Fabric:'')}:null):
    vanilla?{Loader:'vanilla'}:r;
   const loader=loaderLabel(target);
   if(!mine&&r.Game==='Minecraft'&&!pinned){
    if(vanilla)c.append(node('p','Vanilla Minecraft '+r.Version+' · No mod loader required.'));
    else if(technic){
     c.append(node('strong','Technic · '+technic.title),node('p',phone?'Open this invitation on your gaming PC to set up the pack.':'Choose Play in Prism after accepting to check for this exact release. If it’s missing, you can review the client before installing.'));
    }
    else{
     c.append(node('strong','Manual setup required · No automatic pack'));
     c.append(node('p',loader?
      'Use '+loader+' for Minecraft '+r.Version+'. Ask the host for the exact pack and mods before joining. Game Harbor cannot check these files.':
      'This invite does not specify the loader and version. Ask the host for the exact pack and setup instructions. After accepting, copy the address to join manually.'));
    }
   }
   const bar=row(c);
   if(phone&&(r.Relay||pinned)&&!mine)c.append(node('p',pinned?'Open this invite in Game Harbor on your gaming PC to install the pack and play.':'Accept this game relay on the PC where you will play.'));
   else if(!mine&&!i.Accepted){
    if(pinned)c.append(node('p',custom?'Custom '+({fabric:'Fabric',forge:'Forge',neoforge:'NeoForge',quilt:'Quilt'}[r.Loader]||'modded')+' pack from '+i.From+'. Check Modrinth releases, compare local files and review any manual downloads. Nothing installs until you approve.':technic?'The host’s server scan identified '+technic.title+'. Check the published Technic archives and your Prism profiles. No mods are installed until you approve.':'Check the published pack on Modrinth. You choose whether to install it.'));
    bar.append(button(refused?'Try accepting again':pinned?'Accept & check pack':'Accept invite',()=>run('join',{ID:i.ID}),true));
   }
   if(!mine&&i.Accepted&&!(phone&&(r.Relay||pinned))){
    if(r.Address){
     const minecraft=r.Game==='Minecraft';
     const local=minecraft&&!phone&&i.Recipient&&(!r.Relay||r.Address.startsWith('127.0.0.1:'));
     const player=local&&loader?prismPlayer():null;
     const direct=local&&s.Direct?.InviteID===i.ID;
     if(direct){
      c.append(node('p','This invitation is open in the Game Harbor launcher.'));
      bar.append(button('Show launch',()=>{const p=$('directPlay');p.open=true;p.scrollIntoView({block:'nearest'})},true));
      if(['preparing','ready'].includes(s.Direct.State))bar.append(button('Cancel launch',()=>run('cancelDirect',{ID:i.ID})));
     }
     if(!direct&&local&&s.Direct&&vanilla)bar.append(button('Join in Game Harbor',()=>run('startDirect',{ID:i.ID})));
     const launch=local&&s.PrismLaunch?.ID===i.ID?s.PrismLaunch:null;
     if(launch){
      const who=launch.Player||'Prism’s default player';
      const status=node('p','Launch requested in Prism · '+launch.Instance+' · '+who+'. '+
       (launch.Failed?'Prism exited with an error. Check the player name and sign-in in Prism, then try again.':
        'Check Prism for sign-in. Confirm the connection in Minecraft and keep Game Harbor open.'));
      status.setAttribute('role','status');c.append(status);
     }
     if(!direct&&pinned&&local){
      const check=()=>run('reviewPack',{ID:i.ID});
      const cancel=()=>run('cancelPack',{ID:i.ID});
      if(!job)bar.append(button('Check matching pack',check,true));
      else if(job.State==='checking'||job.State==='installing'||job.State==='ready'){
       const text=job.State==='checking'?(custom?(job.Manual?'Checking your downloaded file…':'Verifying the host’s mod list with Modrinth…'):technic?'Checking the Technic archives and your installed mods…':'Checking the published release and local files…'):job.State==='ready'?(custom&&s.Links?.[i.ID]==='offline'?'Waiting for the host to reconnect…':'Opening Prism…'):technic&&job.Previous?'Verifying your installed mods…':'Checking and installing files · '+job.Done+' of '+job.Total;
       const status=node('p',text);status.setAttribute('role','status');c.append(status);
       if(job.Total){const meter=node('progress');meter.max=job.Total;meter.value=job.Done;meter.setAttribute('aria-label',text);c.append(meter)}
       bar.append(button('Cancel',cancel));
      }else if(job.State==='review'&&loader&&job.Loader!=='vanilla'){
       const mb=(job.Bytes/1048576).toFixed(1);
       const choice=technic?(job.Previous?'Launch and join':'Install & join'):
        job.Check?(job.Check.Matches?'Verify & join':'Repair & join'):job.Saved?'Resume & join':job.Updates?.length?'Update & join':'Install & join';
       c.append(node('p',job.Title+' · '+job.Version+(custom?' · Selected by '+i.From:technic?' on Technic':' on Modrinth')));
       c.append(node('p','Minecraft '+r.Version+' · '+loader+' · '+job.Total+' files · '+mb+' MiB'));
       if(custom){
        const files=node('details'),list=node('ul');
        files.append(node('summary','Review client mods · '+job.Total),list);
        for(const path of job.Paths||[])list.append(node('li',path));
        c.append(files,node('p',modSources(job)+' Mods run on your PC. Check the list and only continue if you trust the host and authors.'));
        updateReview(c,job,'These are your recent setups from '+i.From+'’s invitations. They may be for a different server, so pick the one you want to compare.');
       }
       if(technic){
        c.append(node('p',job.Previous?'The installed mods match the release in '+job.Previous+'. Game Harbor will check again before launching.':'No verified matching profile found. Close Prism and Minecraft. Game Harbor will create a separate profile. Allow the pack size plus 1 GiB of free space.'));
        if(job.Paths?.length){
         const files=node('details'),list=node('ul');
         files.append(node('summary','Review client files'),list);
         for(const path of job.Paths)list.append(node('li',path));
         c.append(files);
        }
        c.append(node('p','Mods and scripts run on this PC. Continue only if you trust the publisher. Prism will ask Minecraft to join '+i.From+'.'));
       }else{
        c.append(node('p',s.Direct&&job.DirectDigest?'Choose Game Harbor for a separate Fabric profile, or use Prism. Mods run on your PC. Only install packs you trust.':'Game Harbor checks for a matching copy or creates a separate Prism profile. Your other profiles stay untouched. Mods run on your PC. Only install packs you trust.'));
        if(job.Loader==='forge'||job.Loader==='neoforge')c.append(node('p','New profiles ask Minecraft to join the server. You can adjust narration in Minecraft’s Accessibility Settings.'));
        if(job.Check?.Matches){
         c.append(node('p','The required files and launch settings match in '+job.Previous+'. Game Harbor will check again and use a separate profile if anything changed.'));
        }else if(job.Check){
         c.append(node('strong',job.Check.Differences?'Pack mismatch in '+job.Previous:'Could not verify '+job.Previous));
         if(job.Check.Details?.length){
          const issues=node('details'),list=node('ul');
          issues.append(node('summary','File differences · '+job.Check.Differences),list);
          for(const item of job.Check.Details)list.append(node('li',item));
          if(job.Check.Differences>job.Check.Details.length)list.append(node('li','More differences found. Use Compare my mods for a full mod list.'));
          c.append(issues);
         }
         c.append(node('p','Repair uses a separate Prism profile. Your original mods, settings and saves stay where they are. Game Harbor reuses verified files and downloads missing or changed files as needed.'));
        }
        if(job.Saved)c.append(node('p','Verified saved downloads · '+job.Saved+' of '+job.Total+'. Game Harbor will check them again before reuse.'));
        c.append(node('p','Allow up to '+Math.max(1,Math.ceil(2*job.Bytes/1048576))+' MiB for the pack and temporary copies, plus space for Minecraft. If interrupted, check the pack again to resume. Game Harbor skips extra copies when space is low.'));
       }
       if(job.Note)c.append(node('p',job.Note));
       const filesReady=manualFiles(c,job,args=>run('supplyPack',{ID:i.ID,...args}));
       const action=row(c);
       if(s.Direct&&job.DirectDigest&&job.Loader==='fabric'){
        const memory=node('select'),memLabel=node('label','Game memory limit ');
        for(const n of [2,4,6,8])memory.add(new Option(n+' GB',n));
        memLabel.append(memory);action.append(memLabel);
        action.append(button('Install & join in Game Harbor',()=>{
         if(confirm('Install '+job.Title+' from Modrinth in a separate Game Harbor profile? Mods run on this PC. Continue only if you trust the publisher.'))run('startDirect',{ID:i.ID,Key:job.DirectDigest,MemoryGB:Number(memory.value)});
        },true));
       }
       if(job.NeedPrism){
        c.insertBefore(node('p',s.Direct&&job.DirectDigest?'To use Prism instead, install it and sign in there.':'Install Prism Launcher and sign in with your Minecraft account. Leave this invite open, then return here.'),action);
        action.append(getPrismButton());
        action.append(button('Check again',()=>run('poll')));
       }else if(filesReady){
        c.insertBefore(player.field,action);
        action.append(button(choice,()=>{
         const PrismPlayer=player.read();
         if(PrismPlayer!==null&&manualConsent(job))run('installPack',{ID:i.ID,PrismPlayer,Key:job.Approval,...updateSelection(job),...(job.Manual?.length?{ManualOK:true}:{})});
        },true));
       }
       action.append(button('Cancel',cancel));
      }else if(job.State==='manual'){
       c.append(node('p',job.Note));
       bar.append(copy('Copy exact Modrinth release link',job.ManualURL));
      }else{
       c.append(node('p',job.State==='review'?'Could not verify this pack’s loader. Ask the host for a new invite.':job.Note));
       if(job.State==='failed')bar.append(button('Try again',check));
       if(job.State==='installed')bar.append(button('Check matching pack',check));
      }
     }
     const details=pinned&&local?node('details'):c;
     if(details!==c){
      const previous=job?.State==='manual'||job?.State==='review'&&job.Previous;
      details.append(node('summary',loader&&!technic&&!custom?'Use a profile from this release or copy address':'Copy address'));
      if(previous&&!technic&&!custom)details.open=true;
      c.append(details)
     }
     details.append(node('p',(minecraft?'Minecraft Java → Multiplayer → Direct Connection · ':'Join details · ')+r.Address));
     const manual=details===c?bar:row(details);
     joinCopies(manual,r);
     if(phone)manual.append(button('Save server',()=>phone.save(i.From,r)));
     if(local&&!technic?.scanned&&(!pinned||reviewed)&&window.harborProfileCheck){
       const checkPanel=node("div");c.append(checkPanel);
       window.harborProfileCheck(checkPanel,async data=>(await rpc({Op:"compareInvite",ID:i.ID,Name:data.Profile})).Comparison,true);
     }
     if(!custom&&!direct&&local&&loader&&!technic?.scanned&&!r.Session?.startsWith('GT1.')&&(!pinned||job.Loader!=='vanilla')){
      const required=(technic?technic.title+' · ':'')+'Minecraft '+r.Version+' · '+loader;
      const feedback=node('p');feedback.setAttribute('role','status');
      const setup=node('div');
      const choose=button('Play in Prism',async()=>{
       choose.disabled=true;
       setup.replaceChildren();
       try{
        const result=await rpc({Op:'matches',ID:i.ID});
        if(!choose.isConnected)return;
        if(technic&&result.NeedPrism){
         feedback.textContent='Install Prism Launcher and sign in with your Minecraft Java account. Then choose Play in Prism again.';
         setup.append(getPrismButton());return
        }
        const profiles=(result.Profiles||[]).filter(p=>p.Version===r.Version&&p.Loader===target.Loader&&
         (p.Loader==='vanilla'||p.LoaderVersion===target.LoaderVersion)&&(!pinned||p.VerifiedRelease===true)&&(!technic||p.Technic===technic.release));
        if(!profiles.length){
         if(technic){
          feedback.textContent='No matching Prism profile found for '+required+'.';
          missingTechnic(setup,technic,s.WorkshopPort);return
         }
         const help=pinned?'No profile from this exact release was found. '+(job.State==='review'&&!job.NeedPrism?'Use the reviewed pack above or copy the address to join manually.':'Copy the address to join manually, or check the pack again in Game Harbor.'):
          'No Prism profile found for '+required+'. '+(vanilla?'Create a Vanilla profile in Prism first.':'Set up the host’s pack in Prism first.');
         feedback.textContent=help;return
        }
        const picker=node('select');picker.setAttribute('aria-label','Prism profile for '+required);
        for(const p of profiles){
         const previous=p.ID===job?.Previous;
         picker.add(new Option([previous?'Previous profile':'',p.ID,p.Pack,'Minecraft '+p.Version,loaderLabel(p),pinned?'Same release':''].filter(Boolean).join(' · '),p.ID,false,previous));
        }
        const warning=pinned?'These profiles were installed from this release. Their files may have changed. Game Harbor will check before launching. If they differ, you can review a separate repair or copy the address to join manually.':
         technic?'The install record matches. Check any local mod changes with your host.':vanilla?'Use a Vanilla profile without gameplay mods.':'Only Minecraft and the loader were checked. Confirm the pack and mods with the host.';
        feedback.remove();choose.remove();details.append(node('p',required),node('p',warning));
        if(!player.field.isConnected)manual.append(player.field);
        manual.append(picker,button('Launch and join',()=>{
         const PrismPlayer=player.read();
         if(PrismPlayer!==null&&confirm('Launch '+picker.value+' with '+required+' as '+(PrismPlayer||'Prism’s default player')+' and join '+i.From+'? '+warning+' Keep Game Harbor open.'))
          run('play',{ID:i.ID,Name:picker.value,PrismPlayer});
        },true));
       }catch(e){feedback.textContent=String(e)}finally{choose.disabled=false}
      },true);
      manual.append(choose);details.append(feedback);if(technic)details.append(setup)
     }
    }else if(!s.JoinProblems?.[i.ID])c.append(node('p','Use the device that accepted this invite and keep Game Harbor open.'));
   }
   bar.append(button('Chat',()=>run('chat',{Target:mine?i.To:i.From})),button(i.Accepted?'Close invitation':mine?'Cancel':'Decline',()=>run('close',{ID:i.ID})));
  }
  }
  showLinks();
  $('undoPerson').hidden=!dirty;
  if(!dirty){$('avatar').value=s.Me.Avatar;$('mcName').value=s.Me.Minecraft;$('visible').checked=s.Visible}
  const devices=$('deviceList');devices.replaceChildren();
  for(const d of s.Devices||[]){const b=row(devices);b.append(node('span',d.Label));if(!d.Label.endsWith('(this device)'))b.append(button('Sign out device',()=>confirm('Sign out '+d.Label+'?')&&run('unlink',{ID:d.ID})))}
  $('privacy').replaceChildren();
  if(!s.Blocked?.length)$('privacy').append(node('p','No blocked players.'));
  for(const n of s.Blocked||[])row($('privacy')).append(node('span',n),action('Unblock','unblock',n));
 }
 let queued,wait=0,sending=false;
 async function run(Op,args={},message=''){
  if(offline && !state.LocalOnly && (Op==='poll'||Op==='registerOnline'))return;
  if(Op==='say'&&sending)return;
  if(busy){if(Op!=='poll')queued=()=>run(Op,args,message);return}
  if(Op==='poll'&&Date.now()<wait)return;
  busy=true;sending=Op==='say';
  let tracked=['invite','join'].includes(Op);
  try{
   if(Op!=='poll'&&Op!=='read'){hideCode();note('')}
   let s=await rpc({Op,...args});
   if(Op==='clearPlayer'){state.PlayerReview={};playerChoice(state);return}
   if(['startDirect','confirmDirect','cancelDirect'].includes(Op)){
    state.Direct=s.Direct;render();
    const panel=$('directPlay');panel.open=true;
    if(Op==='startDirect')panel.scrollIntoView({block:'nearest'});
    return;
   }
   // From here on the invitation itself worked, whatever a pack check says.
   const had=problem;
   if(tracked){tracked=false;problem=null}
   if(!phone&&Op==='join'&&s.Invites?.some(i=>i.ID===args.ID&&i.Accepted&&i.Recipient&&(i.CustomDigest||pinnedPack(i.Room)||matchingTechnic(i.Room)?.scanned))){
     s=await rpc({Op:'reviewPack',ID:args.ID});
   }
   if(Op!=='poll'||s.Me?.Name||!signupError)signupError='';
   $('socialAlert').textContent=signupError;wait=0;
   if(s.Code){
    if(Op==='host'&&page==='friends'&&!state.Me?.Name){$('registration').value=s.Code;updateSignup();note('Community started. Choose a username below.')}
    else showSecret('Share only with people you trust',s.Code);
    return
   }
   if(s.FriendPass){
     showSecret((s.LocalOnly?'Same home only. ':'')+'Send this code privately to one friend. It adds them as a friend when they create an account. It expires in 24 hours or when replaced.',s.FriendPass);
     s.FriendPass='';$('issuerCode').value='';
   }
   if(s.Secret)showSecret(Op==='device'?'Use once on your other device within 10 minutes':'Save privately. This replaces the old recovery code.',s.Secret,Op!=='device');
   if(s.Current){page='messages';if(s.Current!==thread)$('chatText').value='';thread=s.Current}
   if(Op==='profile')dirty=value('mcName')!==args.Minecraft||value('avatar')!==args.Avatar||$('visible').checked!==args.Visible;
   if(Op==='poll'&&state.Me?.Name&&!s.Me?.Name){
    hideCode();$('timeline').replaceChildren();$('timeline').removeAttribute('data-last');
    $('chatText').value='';page='friends';dirty=false;thread='';
    note('This device was signed out. Link it again or use your recovery code.');
   }
   if(['register','registerOnline','link','recover','logout','forget','selectHome','selectOnline'].includes(Op)){
    $('newMC').value=$('issuerCode').value=$('registration').value=$('signCode').value=$('chatText').value='';dirty=false;thread='';page='friends';
    retryRoute?.();
    updateSignup();if(!s.Me?.Name){$('timeline').replaceChildren();$('timeline').removeAttribute('data-last')}
   }
   if(Op==='say'&&thread===args.ID&&value('chatText')===args.Text)$('chatText').value='';
   if(message)note(message);
   if(!first&&s.Alerts>prior){note('New activity in Friends & chat.');document.title='('+s.Alerts+') Game Harbor'}
   if(!s.Alerts)document.title='Game Harbor';
   first=false;prior=s.Alerts;
   const rest=v=>JSON.stringify(v,(k,x)=>k==='GuestCheck'?undefined:x);
   settle(s);
   const changed=lost||had!==problem||rest(state)!==rest(s);lost=false;
   state=s;if(changed||!['poll','testGuest'].includes(Op))render();else {checkUI?.();if(page==='join')showGames();else if(page==='friends'&&Date.now()>=previewExpiry)gamePreviews()}
   // A visible conversation can receive messages between clicks. Use only
   // an idle poll so a read receipt never replaces a queued user action.
   if(Op==='poll' && !queued && page==='messages' && !document.hidden && document.hasFocus() &&
      $('timeline').getClientRects().length && s.Threads?.some(t=>t.ID===thread && t.Unread?.[s.Me?.Name]>0)){
     const id=thread;
     queued=()=>{if(page==='messages' && thread===id)run('read',{ID:id})};
   }
  }catch(e){
   if(Op==='register'||Op==='registerOnline')signupError=String(e);
   $('socialAlert').textContent=String(e);if(tracked){problem={Op,args,me:state.Me?.Name,error:String(e)};render()}if(Op==='poll'){
    wait=Date.now()+12000;lost=true;showLinks();showGames();if(!phone&&page==='friends')gamePreviews();
    if(!phone&&(first||state.Direct)&&!state.Direct?.InviteID){
     try{const local=await rpc({Op:'statusDirect'});if(local.Direct&&(local.Direct.State||!state.Direct?.State)){state.Direct=local.Direct;directUI(local.Direct)}}catch{}
    }
   }}
  finally{busy=false;sending=false;if(queued){const next=queued;queued=null;next()}}
 }
 for(const icon of ['⚓','🌊','🌙','🦊','🐙','🐳','🌲','🚀'])$('avatar').add(new Option(icon,icon));
 for(const id of ['avatar','mcName','visible'])$(id).oninput=()=>{dirty=true;$('undoPerson').hidden=false};
 on('undoPerson',()=>{dirty=false;render()});
 $('hidePreviews').onchange=()=>{if(!phone&&state.Me?.Name)render()};
 $('testArea').hidden=!!phone;
 on('testConnection',()=>testConnection($('testConnection'),$('testResult')));
 on('friendCode',()=>run('friendCode'));
 on('enableShare',()=>run('friendCode',{Key:value('issuerCode')}));
 on('revokeFriendCode',()=>run('revokeFriendCode',{},'Unused friend code cancelled.'));
 on('hostCommunity',()=>run('host'));
 on('rejoin',()=>run('move',{Key:value('newEndpoint')}));on('restartHost',()=>run('host'));
 function updateSignup(){$('register').disabled=offline&&!value('registration');$('register').textContent=value('registration')?'Join with code':'Create online account'}
 $('registration').oninput=updateSignup;
 on('register',()=>run(value('registration')?'register':'registerOnline',{Name:value('handle'),Key:value('registration'),Minecraft:value('newMC')},'Account created. Save the recovery code above.'));
 on('linkDevice',()=>run('link',{Key:value('signCode'),Text:value('newEndpoint')}));
 on('recoverAccount',()=>confirm('Sign out all devices and use this recovery code?')&&run('recover',{Key:value('signCode'),Text:value('newEndpoint')},'Recovered. Save the new recovery code above.'));
 on('savePerson',()=>run('profile',{Minecraft:value('mcName'),Avatar:value('avatar'),Visible:$('visible').checked},'Profile saved.'));
 on('getDevice',()=>run('device'));on('getBackup',()=>confirm('Replace the previous recovery code? Save the new one somewhere private.')&&run('backup'));
 on('signOut',()=>confirm('Do you have a recovery code or another signed-in device? Sign out here?')&&run('logout'));
 on('forgetLogin',()=>confirm('Clear this local login? This will not revoke it on the host. You will need another device or your recovery code.')&&run('forget'));
 on('sendRequest',()=>run('request',{Target:value('lookup')}));
 on('makeGroup',()=>run('chat',{Target:value('groupMembers'),Text:value('groupName')}));
 on('sendMessage',()=>run('say',{ID:thread,Text:value('chatText')}));
 $('chatText').onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing)$('sendMessage').click()};
 // Only desktop shells supply a startup check. Keep a temporary LAN
 // fallback independent of explicit home and private-community logins.
 let offline=false, retryRoute, signupError='';
 if(!phone && $('startupNetwork') && typeof harborNetworkSetup==='function'){
   retryRoute=harborNetworkSetup($('startupNetwork'),()=>rpc({Op:'testConnection',ID:'startup'}),(code,fallback)=>{
     const retry=offline&&!fallback;
     offline=fallback;
     harborHostMode(code,fallback);
     $('register').disabled=fallback&&!value('registration');
     if(fallback){
       $('socialAlert').textContent='Online play is paused. Use the server’s home address on the same network, or check the connection again.';
     }else if(retry){
       $('socialAlert').textContent='';
       refreshNow();
     }
   });
 }
 run('poll');setInterval(()=>{if(!phone||!document.hidden)run('poll')},4500);
 if(!phone)setInterval(()=>{if(state.PlayerReview?.Checking||['preparing','starting','stopping'].includes(state.Direct?.State)||state.GuestCheck?.State==='checking'||state.SyncHost?.State==='checking'||['checking','installing','ready'].includes(state.PackJob?.State))run('poll')},1250);
 return {navigate, offerInvite, refresh:()=>run('poll')};
}
