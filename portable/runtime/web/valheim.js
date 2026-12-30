// Valheim uses its own room feed. Poll only while the player has that game open.
window.valheimPanel = (() => {
  let data, visible=false, reading=false, sending=false, serial=0, timer, lastView='';
  const roomList=$('vhRooms'), create=$('vhCreate'), join=$('vhJoin');
  let pendingMod=null, lastMods='', editing='';
  const controls=document.createElement('div');
  controls.hidden=true;
  controls.innerHTML='<details><summary>World rules &amp; automatic saves</summary>'+
    '<label>Preset<select id="vhPreset"><option value="">Keep world rules</option>'+
    ['Normal','Casual','Easy','Hard','Hardcore','Immersive','Hammer'].map(label=>'<option value="'+label.toLowerCase()+'">'+label+'</option>').join('')+
    '</select></label><small>A preset replaces this world’s current modifiers on each start.</small>'+
    '<label>Save every<select id="vhSaveInterval">'+[5,10,15,30].map(n=>'<option value="'+n*60+'" '+(n===30?'selected':'')+'>'+n+' minutes</option>').join('')+'</select></label>'+
    '<label>Automatic backups<select id="vhAutoBackups"><option>2</option><option selected>4</option><option>8</option><option>12</option></select></label></details>'+
    '<div class="vh-row"><button id="vhSaveProfile" type="button">Save profile</button><button type="button" id="vhCancelEdit" hidden>Cancel edit</button></div>';
  create.insertBefore(controls,$('vhStart'));
  function worldOptions(){
    return {name:$('vhName').value.trim(),profile:$('vhProfile').value,hours:Number($('vhHours').value),network:$('vhNetwork').value,
      ...(data.owner && !$('vhHost').value ? {preset:$('vhPreset').value,saveInterval:Number($('vhSaveInterval').value),autoBackups:Number($('vhAutoBackups').value)}:{})};
  }
  function editWorld(room){
    editing=room?.id || '';
    $('vhName').value=room?.name || '';
    $('vhHost').value='';
    $('vhNetwork').value=room?.network || 'lan';
    $('vhHours').value=room?.hours || 0;
    if(room)$('vhProfile').value=room.profile;
    $('vhPreset').value=room?.preset || '';
    $('vhSaveInterval').value=room?.saveInterval || 1800;
    $('vhAutoBackups').value=room?.autoBackups || 4;
    $('vhNetwork').onchange();
    syncControls();
    if(room)$('vhName').focus();
  }
  $('vhCancelEdit').onclick=()=>editWorld();
  $('vhSaveProfile').onclick=()=>update({action:editing?'edit':'save',...(editing?{id:editing}:{}),...worldOptions()});
  const compareGale=window.harborGale?.($('vhModPanel'));
  const catalog=()=>Array.isArray(data.modCatalog) ? data.modCatalog : [];
  const desktop=typeof window.harborDesktop?.setupValheim==='function';
  const playerPack=key=>key==='builder' || key==='repair';
  const clientAction=key=>key==='vanilla'?'Restore vanilla on this PC':'Set up this PC';
  function setupClient(key){
    if(!desktop || sending || (!playerPack(key) && key!=='vanilla'))return;
    window.harborDesktop.setupValheim(key);
  }
  const modScope=mod=>({server:'Server only',both:'Server and players',client:'Players only'})[mod.scope] || 'Scope unknown';
  function installedProfile(mod){
    if(Object.hasOwn(mod,'profileId'))return data.profiles.find(p=>p.id && p.id===mod.profileId);
    // Earlier listings may give a profile name without a verified profile ID.
    return data.profiles.find(p=>p.label.split(' ')[0]===mod.profilePrefix &&
      p.mods?.length===1 && p.mods[0]===mod.name);
  }
  function playerInstructions(key){
    if(!playerPack(key))return '';
    const packages=[['denikson','BepInExPack_Valheim','5.4.2360'],['Azumatt','AzuAreaRepair','1.1.7']];
    if(key==='builder')packages.push(['Azumatt','AzuCraftyBoxes','1.8.19']);
    const links=packages.map(([owner,name,version])=>'<li><a target="_blank" rel="noopener noreferrer" href="https://thunderstore.io/c/valheim/p/'+owner+'/'+name+'/'+version+'/">'+name+' '+version+'</a></li>').join('');
    return '<details data-section="mods"><summary>Set up player mods</summary>'+
      '<p>On each playing PC, make a separate Valheim profile in your mod manager. Review and install these versions from Thunderstore, then launch Valheim from that profile.</p>'+
      '<ul>'+links+'</ul><small>Bedtime runs on the server. Console players may be unable to use these mods.</small></details>';
  }
  function modSummary(profile){
    const pack=catalog().find(m=>m.profileId===profile.id && playerPack(m.clientPack));
    if(pack)return pack.name+' · '+pack.description;
    return profile.mods.map(name=>{
      const mod=catalog().find(m=>m.profileId===profile.id && m.name===name);
      return mod ? name+' '+mod.version+' \u00b7 '+modScope(mod) : name+' (version and scope unknown)';
    }).join(', ');
  }
  function renderMods(win){
    const select=$('vhProfile'), chosen=data.profiles.find(p=>p.id===select.value);
    const base=vanillaProfile();
    const items=catalog();
    const operation=data.owner ? data.modInstall : null;
    const view=JSON.stringify([win,select.value,sending,data.owner,data.profiles,data.modCatalog,operation]);
    if(view===lastMods)return;
    lastMods=view;
    const status=$('vhModStatus'), hint=$('vhModHint'), options=$('vhModChoices');
    const mods=chosen?.mods || [];
    const manifest=items.find(m=>chosen?.id && (m.profileId===chosen.id || m.profileIds?.includes(chosen.id)));
    compareGale?.(win || chosen && Array.isArray(chosen.mods) && !mods.length ? 'vanilla' :
      manifest?.id || 'unknown');
    const button=(parent,label,callback)=>{
      const el=document.createElement('button');
      el.type='button';
      el.textContent=label;
      el.disabled=sending;
      el.onclick=callback;
      parent.append(el);
    };
    const choose=profile=>{
      select.value=profile.id;
      select.onchange();
      select.focus({preventScroll:true});
    };
    $('vhMods').textContent=win ? 'Vanilla only' : !chosen ? 'No profile' :
      mods.length ? mods.join(', ') : 'No mods selected';
    status.textContent=win ? '' : operation?.message || (operation?.status==='installing' ?
      'Installing on Linux\u2026' : operation?.status==='failed' ? 'Installation failed.' : '');
    status.hidden=!status.textContent;
    status.classList.toggle('failed',operation?.status==='failed');
    options.replaceChildren();
    hint.textContent='';
    if(win){
      hint.textContent='Paired Windows offers use vanilla. For mods, create a world in the host PC’s own Game Harbor app.';
    } else {
      // Without a catalog, offer only the already installed Bedtime profile.
      // Do not claim a version or install anything on an older server.
      const choices=Array.isArray(data.modCatalog) ? items : [
        {name:'Bedtime',profilePrefix:'stable-bedtime'}
      ].filter(installedProfile);
      const active=choices.find(m=>installedProfile(m)===chosen && chosen);
      if(mods.length && !active?.profileId)hint.textContent=modSummary(chosen)+'. ';
      if(!choices.length)hint.textContent+='Mod installation is unavailable. Choose an installed server profile.';
      else if(!active && (!base || chosen!==base)){
        hint.textContent+=base ? 'Choose the stable profile to add mods. Other versions stay separate.' :
          'Install the unmodified Valheim Dedicated Server from Steam before adding mods.';
        if(base)button(options,base.steam?'Use Steam server':'Switch to stable',()=>choose(base));
      } else {
        const build=p=>p?.label.match(/ build (\d+)/)?.[1] || '';
        for(const mod of choices){
          const profile=installedProfile(mod), selected=profile && profile===chosen;
          const card=document.createElement('article');
          const title=document.createElement('div');
          title.className='vh-row';
          const name=document.createElement('strong'), scope=document.createElement('span');
          name.textContent=mod.name;
          if(mod.version){
            const version=document.createElement('span');
            version.className='vh-version';
            version.textContent=' '+mod.version+(mod.author?' by '+mod.author:'');
            name.append(version);
          }
          scope.className='vh-scope';
          scope.textContent=modScope(mod);
          title.append(name,scope);
          card.append(title);
          const note=message=>{
            const info=document.createElement('small');
            info.textContent=message;
            card.append(info);
          };
          if(mod.description)note(mod.description);
          if(playerPack(mod.clientPack)){
            const guide=document.createElement('div');
            guide.innerHTML=playerInstructions(mod.clientPack);
            card.append(guide);
          }
          const actions=document.createElement('div');
          actions.className='vh-row';
          if(selected){
            note(mod.scope==='server' ? 'Selected. Players can join without installing this mod.' :
              'Selected. Set up each player’s PC before launching Valheim.');
            if(base && build(profile)===build(base))button(actions,'Use vanilla',()=>choose(base));
          } else if(profile){
            if(build(profile)===build(base))button(actions,'Use '+mod.name,()=>choose(profile));
            else note('This mod uses another game build. Choose its server profile directly.');
          } else if(!data.owner){
            note('Ask the owner to install this mod on Linux.');
          } else if(operation?.status!=='installing' && mod.id && base){
            note('Installs a separate stable profile. Existing worlds stay unchanged.');
            button(actions,'Install on Linux',()=>{
              if(sending || !confirm('Install '+mod.name+' and BepInEx in a separate server copy? Only continue if you trust these third-party mods. Steam files stay unchanged.'))return;
              pendingMod={id:mod.id,profile:select.value};
              update({action:'install_mod',mod:mod.id,trustMods:true});
            });
          }
          if(desktop && playerPack(mod.clientPack) && (!profile || build(profile)===build(base)))
            button(actions,clientAction(mod.clientPack),()=>setupClient(mod.clientPack));
          card.append(actions);
          options.append(card);
        }
      }
    }
    if(desktop)button(options,clientAction('vanilla'),()=>setupClient('vanilla'));
    if(!win && chosen?.gameVersion){
      hint.textContent+=(hint.textContent?' ':'')+'Players need Valheim '+chosen.gameVersion+'.';
    }
    hint.hidden=!hint.textContent;
  }
  const say = message => { $('vhResult').textContent=message; };
  let actionProblem=false; // A background refresh must not hide why an action failed.
  function problem(message='',polling=false) {
    actionProblem=!!message && !polling;
    $('vhProblem').textContent=message;
    $('vhProblem').hidden=!message;
  }
  function vanillaProfile(){
    return data.profiles.find(p=>p.id && !p.mods?.length && p.label.endsWith(' · Vanilla') &&
      (p.steam || /^stable(?: build \d+)? · Vanilla$/.test(p.label)));
  }
  let lastRecommended='';
  function newName(){
    let name='Viking Retreat', n=1;
    while(data.rooms.some(r=>r.name?.toLowerCase()===name.toLowerCase()))name='Viking Retreat '+(++n);
    return name;
  }
  $('vhRecommended').onclick=()=>{
    if(!data?.owner || $('vhRecommended').disabled || $('vhQuick').hidden || !vanillaProfile())return;
    lastRecommended=newName();
    update({action:'start',name:lastRecommended,profile:vanillaProfile().id,hours:0,network:'lan',preset:'',saveInterval:1800,autoBackups:4});
  };
  function syncControls(){
    if(!data)return;
    const win=!!$('vhHost').value;
    const missing=!win && !data.profiles.length;
    $('vhNetwork').disabled=win;
    $('vhProfile').closest('label').hidden=win;
    renderMods(win);
    const installingHere=!!pendingMod && data.modInstall?.status==='installing';
    if(win){$('vhNetwork').value='crossplay';$('vhNetwork').onchange();}

    const base=vanillaProfile(), live=data.rooms.find(r=>r.location==='local' && ['starting','running','stopping'].includes(r.status));
    const failed=data.rooms.find(r=>r.name===lastRecommended && r.status==='failed');
    $('vhQuick').hidden=!data.owner || win || !!editing;
    $('vhRecommended').disabled=sending || !base || !!data.busy || !!live || installingHere;
    $('vhQuick').querySelector('h2').textContent=live ? 'Current server' : 'New world on this PC';
    $('vhQuick').querySelector('p').hidden=!!live;
    $('vhRecommended').hidden = !!live;
    $('vhInviteStep').hidden = live?.status !== 'running';
    $('vhInviteStep').onclick = () => {
      const card = [...$('vhRooms').querySelectorAll('article')].find(a=>a.dataset.id===live.id);
      card?.scrollIntoView({block:'center'});
      card?.querySelector('[data-invite],summary')?.focus({preventScroll:true});
    };
    $('vhQuickNote').textContent=live ? live.name+' · '+(live.status==='running'?'Running. Open Your worlds to copy an invite.':live.message || live.status) :
      failed ? 'Could not start '+failed.name+'. '+(failed.message || 'Check Your worlds below.') :
      data.busy || installingHere ? 'Wait for the current operation to finish.' : base ? newName()+' · '+base.label :
      'Install vanilla Valheim Dedicated Server in Steam → Library → Tools first.';
    $('vhStart').disabled=(win && !data.hosts?.some(h=>h.id===$('vhHost').value)) || sending || missing || (!win && (data.busy || installingHere));
    $('vhHint').textContent=win ? 'Approve a private vanilla server. The Windows user must confirm locally.' : missing ? 'On Linux, install Valheim Dedicated Server from Steam → Library → Tools. Available profiles appear here automatically.' :
      installingHere ? 'Wait for the mod to finish or choose another profile.' :
      data.busy ? 'A server is already active on this host.' :
      data.owner ? 'Your world stays saved after the server stops.' : 'The owner will review your request before hosting.';
    controls.hidden=!data.owner || win;
    $('vhSaveProfile').disabled=missing || sending || installingHere;
    $('vhSaveProfile').textContent=editing?'Save changes':'Save profile';
    $('vhCancelEdit').hidden=!editing;
    $('vhStart').hidden=!!editing;
    $('vhModPanel').hidden=!!editing;
    $('vhHost').disabled=!!editing;
    $('vhProfile').disabled=missing || win || !!editing;
    if(editing)$('vhHint').textContent='Editing a saved world. Save changes, then resume it under Your worlds.';
    $('vhJoinButton').disabled=$('vhShareButton').disabled=sending;
    roomList.querySelectorAll('[data-action]').forEach(b=>b.disabled=sending);
  }
  $('vhHost').onchange=()=>{pendingMod=null;syncControls();};
  $('vhNetwork').onchange=()=>{
    $('vhNetworkNote').textContent=$('vhNetwork').value==='crossplay' ?
      'Once the server is running, choose Friends away to share a private Discord invite.' :
      'For friends away, choose Online · Crossplay. Home games have no password. Keep port forwarding off.';
  };
  $('vhProfile').onchange=()=>{pendingMod=null;syncControls();};
  const control = (action,label) => '<button data-action="'+action+'" class="vh-'+action+'">'+label+'</button>';
  function copyField(field,label,value) {
    return value ? '<div class="vh-row"><span>'+label+'</span><code>'+esc(value)+'</code><button data-copy="'+field+'">Copy '+label.toLowerCase()+'</button></div>' : '';
  }
  function savedCopies(room) {
    if(!data.owner || !room.copies?.length)return '';
    return '<details data-section="saves"><summary>Saved copies ('+room.copies.length+')</summary>'+
      '<p>Restore brings a copy back as a new stopped world. A pinned save is never cleaned up.</p>'+
      '<label>Saved copy<select class="vh-save">'+room.copies.map((copy,index)=>
        '<option value="'+esc(copy.id)+'"'+(copy.pinned?' data-pinned':'')+'>'+esc(copyLabel(copy,index===0))+'</option>').join('')+
      '</select></label><label>Name for a restored world<input class="vh-copy-name" maxlength="40" autocomplete="off"></label>'+
      '<div class="vh-row">'+control('restore','Restore copy')+control('pin',room.copies[0].pinned?'Unpin save':'Pin save')+'</div></details>';
  }
  function pinLabel(card) {
    const chosen=card.querySelector('.vh-save')?.selectedOptions[0];
    if(chosen)card.querySelector('[data-action="pin"]').textContent=chosen.hasAttribute('data-pinned')?'Unpin save':'Pin save';
  }
  function roomCard(room) {
    const {status,id,network}=room;
    const canManage=data.owner || room.actor===(data.actor || state.actor);
    const profile=data.profiles.find(p=>p.id===room.profile);
    const external=['windows_external','external'].includes(room.location);
    const pending=status==='pending', live=status==='running', online=external || network==='crossplay';
    const hosting=external ? (room.location==='windows_external'?'Windows PC':'External host') : (online?'Online':'Home network')+' · '+duration(room.hours);
    const joinInfo=online ? copyField('code','Join code',room.code) : copyField('address','Address',room.address);
    const details=live && joinInfo ?
      '<details><summary>Join in Valheim</summary><p>In Valheim, open Join Game → Add Server and enter the '+(online?'join code':'address')+'.'+(room.password?' Use the password when prompted.':'')+'</p>'+joinInfo+copyField('password','Password',room.password)+'</details>' : '';
    const invite=live && room.invite && !room.share ? copyField('invite','Invite',room.invite) : '';
    return '<article data-id="'+esc(id)+'"><div class="vh-row"><h3>'+esc(room.name)+'</h3><span class="status '+esc(status)+'">'+esc(external && live ? 'Shared' : (statusText[status]||status))+'</span></div>'+
      '<p>'+esc(room.actor)+' · '+esc(hosting)+(live && room.expires?' · Ends '+esc(when(room.expires)):'')+'</p>'+
      '<p>'+esc(room.location==='windows'?'Windows · Vanilla':external ? room.label || 'Version unspecified' : profile?.label || 'Original profile unavailable')+(profile?.gameVersion?' · Valheim '+esc(profile.gameVersion):'')+(profile?.mods?.length?' · '+esc(modSummary(profile)):'')+'</p>'+
      (room.location==='local' ? '<p>'+esc(room.preset || 'Saved rules')+' · Save every '+esc(String((room.saveInterval||1800)/60))+' min · '+esc(String(room.autoBackups||4))+' automatic backups</p>' : '')+
      (room.guestHint ? '<p>'+esc(room.guestHint)+'</p>'+playerInstructions(room.clientPack) : '')+
      (room.message ? '<p>'+esc(room.message)+'</p>' : '')+
      (data.owner && room.location==='windows' && !room.resumeHost && ['stopped','failed'].includes(status) ?
        '<p>To resume, offer Valheim hosting from Game Harbor on the same PC.</p>' : '')+invite+details+
      (live && !joinInfo ? '<p>Waiting for connection details…</p>' : '')+
      '<div class="vh-row vh-actions">'+
      (desktop && live && room.location==='local' && (playerPack(room.clientPack) || room.clientPack==='vanilla') ?
        control('client',clientAction(room.clientPack)) : '')+
      (pending && data.owner ? (!data.busy && profile ? control('approve','Approve and start') : '')+control('decline','Decline') : '')+
      (pending && !data.owner && canManage ? control('stop','Cancel request') : '')+
      (data.owner && live ? inviteActions(!external, !!room.share) : '')+
      (canManage && (live || status==='starting') ? control('stop',external?'Remove listing':'Stop server') : '')+
      (!external && data.owner && profile && !data.busy && ['stopped','failed'].includes(status) ? control('resume','Resume world') : '')+
      (data.owner && room.location==='local' && ['stopped','failed'].includes(status) ?
        (profile ? control('edit','Edit profile') : '')+control('backup','Back up world') : '')+
      (room.updatePack && !data.busy && data.owner && data.modInstall?.status!=='installing' ?
        control('update_pack',room.updateReady?'Create updated copy':'Prepare updated mods') : '')+
      (room.resumeHost && ['stopped','failed'].includes(status) ? control('resume','Resume world') : '')+
      (!external && room.location==='local' && data.owner && !profile && !data.busy && !room.mods?.length &&
        data.profiles.some(p=>p.steam && !p.mods.length) && ['stopped','failed'].includes(status) ?
        control('upgrade','Resume on updated server') : '')+
      '</div>'+savedCopies(room)+'</article>';
  }
  function render(result){
    const view=JSON.stringify(result);
    if(view===lastView)return;
    lastView=view;
    data=result;
    create.hidden=join.hidden=$('vhExternal').hidden=false;
    $('vhLoading').hidden=true;
    $('vhStart').textContent=data.owner?'Start server':'Request server';
    create.querySelector('h2').textContent=data.owner?'Host a world':'Request a world';
    const host=$('vhHost'), oldHost=host.value;
    host.replaceChildren(new Option('Linux · Linux PC',''));
    for(const h of data.hosts||[])host.add(new Option('Windows · '+h.actor,h.id));
    if(oldHost && (data.hosts||[]).some(h=>h.id===oldHost))host.value=oldHost;
    else if(oldHost) {
      const offline=new Option('Windows · Unavailable',oldHost);
      offline.disabled=true;
      host.add(offline);
      host.value=oldHost;
    }
    host.closest('label').hidden=!data.owner;
    if(data.owner && !oldHost && !data.hosts?.length){
      const pending=new Option('Windows PC · Waiting for opt-in','offline');
      pending.disabled=true;
      host.add(pending);
    }
    const profile=$('vhProfile'), selected=profile.value;
    profile.replaceChildren(...data.profiles.map(p=>new Option(p.label,p.id)));
    if(!data.profiles.length)profile.add(new Option('No installed profiles',''));
    else if(data.profiles.some(p=>p.id===selected))profile.value=selected;
    if(pendingMod){
      const item=catalog().find(m=>m.id===pendingMod.id);
      const installed=item && installedProfile(item);
      if(!host.value && selected===pendingMod.profile && installed)profile.value=installed.id;
      if(installed || data.modInstall?.status!=='installing')pendingMod=null;
    }
    const sectionKey=el=>el.closest('article').dataset.id+' '+(el.dataset.section||'');
    const open=new Set([...roomList.querySelectorAll('details[open]')].map(sectionKey));
    const chosen=new Map([...roomList.querySelectorAll('article')].map(card=>[card.dataset.id,
      {save:card.querySelector('.vh-save')?.value,name:card.querySelector('.vh-copy-name')?.value}]));
    roomList.innerHTML=data.rooms.map(roomCard).join('') || '<p>Start a world or enter an invite below.</p>';
    roomList.querySelectorAll('details').forEach(el=>el.open=open.has(sectionKey(el)));
    for(const card of roomList.querySelectorAll('article')){
      const before=chosen.get(card.dataset.id), select=card.querySelector('.vh-save');
      if(!select || !before)continue;
      if([...select.options].some(o=>o.value===before.save))select.value=before.save;
      card.querySelector('.vh-copy-name').value=before.name||'';
      pinLabel(card);
    }
    syncControls();
  }
  async function update(body){
    if(sending || (!body && (!visible || reading || document.hidden)))return;
    const seq=++serial;
    if(body){
      sending=true;
      problem();
      say('Sending…');
      syncControls();
    } else reading=true;
    try{
      const current=await api('/api/valheim',body);
      if(seq!==serial)return;
      render(current);
      if(body || !actionProblem)problem();
      if(body){
        if(body.action==='install_mod')say('');
        else say(body.action==='join'?'World added. Open its connection details to join in Valheim.':'Server list updated.');
        if(['save','edit'].includes(body.action)){ editWorld();say('Profile saved. Choose Resume world when you’re ready.'); }
        if(body.action==='backup')say('World backed up. Identical saves share one copy.');
        if(body.action==='share'){
          $('vhShare').reset();
          $('vhExternal').open=false;
          say('Listing added. Copy the Game Harbor invite to share it.');
        }
        if(body.action==='join'){
          $('vhInvite').value='';
          const world=current.rooms.find(r=>r.id===current.joined);
          if(world?.location==='local' && world.status==='running' && playerPack(world.clientPack)){
            say(desktop ? 'World added. Use Set up this PC before launching Valheim.' :
              'World added. Open Set up player mods for the exact releases required on this PC.');
            // One native confirmation for an explicit invite. Polls never install.
            if(desktop && visible)window.harborDesktop.setupValheim(world.clientPack);
          }
        }
        if(body.action==='start'){$('vhName').value='';$('vhHost').value='';}
      }
    } catch(error){
      if(seq!==serial)return;
      $('vhLoading').hidden=true;
      if(body?.action==='install_mod')pendingMod=null;
      if(body || !actionProblem)problem(error.message,!body);
      if(body)say('');
    } finally{
      if(body)sending=false;
      else reading=false;
      if(seq===serial)syncControls();
    }
  }
  create.onsubmit=e=>{
    e.preventDefault();
    const name=$('vhName').value.trim();
    if(!/^[A-Za-z0-9 _-]{1,40}$/.test(name))return problem('Choose a server name with letters, numbers, spaces, underscores or hyphens.');
    if(editing)return $('vhSaveProfile').click();
    if(!$('vhStart').disabled)update({action:'start',...worldOptions(),...($('vhHost').value?{host:$('vhHost').value}:{})});
  };
  join.onsubmit=e=>{
    e.preventDefault();
    const invite=$('vhInvite').value.trim().toUpperCase();
    if(!/^[0-9A-F]{12}$/.test(invite))return problem('Enter the 12-character Game Harbor invite, using 0–9 and A–F.');
    update({action:'join',invite});
  };
  $('vhShare').onsubmit=e=>{
    e.preventDefault();
    const name=$('vhSharedName').value.trim(),code=$('vhCode').value.trim();
    if(!/^[A-Za-z0-9 _-]{1,40}$/.test(name))return problem('Use letters, numbers, spaces, underscores or hyphens for the name.');
    if(!/^[0-9]{6}$/.test(code))return problem('Enter the six digits from the running Valheim server.');
    const password=$('vhPassword').value;
    $('vhPassword').value='';
    update({action:'share',name,code,password,location:$('vhLocation').value,label:$('vhLabel').value.trim()});
  };
  function clearPassword() { $('vhPassword').value=''; }
  $('vhExternal').ontoggle=()=>{if(!$('vhExternal').open)clearPassword();};
  window.addEventListener('pagehide',clearPassword);
  roomList.onchange=event=>{
    if(event.target.classList.contains('vh-save'))pinLabel(event.target.closest('article'));
  };
  roomList.onclick=async event=>{
    const button=event.target.closest('button');
    if(!button)return;
    const id=button.closest('article').dataset.id;
    const room=data.rooms.find(r=>r.id===id);
    if(!room)return;
    if(window.harborShare?.(button, 'valheim', room))return;
    const {copy,action}=button.dataset;
    if(action==='update_pack' && room.updatePack && data.owner){
      const pack=catalog().find(m=>m.id===room.updatePack);
      const action=room.updateReady?'Pin a backup and make a new copy of this world with the updated server?':'Prepare the same mods on an updated server? The old profile stays installed.';
      if(pack && confirm(action+' Continue only if you trust '+pack.name+' and BepInEx.'))
        return update({action:room.updateReady?'update_pack':'install_mod',mod:pack.id,trustMods:true,...(room.updateReady?{id}:{} )});
      return;
    }
    if(action==='edit' && data.owner)return editWorld(room);
    if(action==='backup' && data.owner)return update({action,id});
    if(action==='client'){
      if(room.status==='running' && room.location==='local')setupClient(room.clientPack);
      return;
    }
    if(copy){
      try { await navigator.clipboard.writeText(room[copy]);say('Copied.'); }
      catch {
        window.getSelection().selectAllChildren(button.previousElementSibling);
        say(document.execCommand?.('copy')?'Copied.':'Select and copy the highlighted value.');
      }
      return;
    }
    if(action==='pin' || action==='restore'){
      if(!data.owner)return;
      const card=button.closest('article'), saved=card.querySelector('.vh-save').selectedOptions[0];
      if(action==='pin')return update({action:saved.hasAttribute('data-pinned')?'unpin':'pin',id,backup:saved.value});
      const name=card.querySelector('.vh-copy-name').value.trim();
      if(!/^[A-Za-z0-9_][A-Za-z0-9 _-]{0,39}$/.test(name))return problem('Enter a name for the restored world.');
      return update({action:'restore',id,backup:saved.value,name});
    }
    if(action==='stop' || action==='decline' || action==='upgrade'){
      const dialog=$('confirm');
      delete dialog.dataset.stop;
      $('confirmHeading').textContent=button.textContent+'?';
      $('confirmDetail').textContent=action==='upgrade' ? room.name+' · A pinned backup is saved first. The world then moves to the current Steam server and cannot go back. If it used mods, their items will be missing.' : room.name+(action==='stop' && room.status!=='pending'?(['windows_external','external'].includes(room.location)?' · The server will keep running on its original host.':' · Everyone will disconnect.'):'');
      $('keep').textContent='Cancel';
      $('keep').onclick=()=>dialog.close();
      $('confirmButton').textContent=button.textContent;
      $('confirmButton').onclick=()=>{dialog.close();update({action,id});};
      dialog.showModal();
    } else if(action) update({action,id,...(action==='resume' && room.resumeHost ? {host:room.resumeHost} : {})});
  };
  return {show(on){
    if(visible===on)return;
    visible=on;
    clearInterval(timer);
    if(on){update();timer=setInterval(()=>update(),5000);}
    else {
      clearPassword();
      roomList.querySelectorAll('details[open]').forEach(el=>el.open=false);
    }
  }};
})();
