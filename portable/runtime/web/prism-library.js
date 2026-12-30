// Shared by the local workshop and the Windows dashboard. File IDs stay opaque.
window.harborPrism = function(header, panels, mods, play, call, write) {
  const node = (tag, text='', cls='') => {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = cls;
    if (tag === 'button') el.type = 'button';
    return el;
  };
  document.head.append(node('style', `
    .prHero,.prFiles{min-width:0;overflow-wrap:anywhere}
    .prHero{display:flex;align-items:center;gap:14px;flex-wrap:wrap;margin:14px 0;padding:16px;
      background:linear-gradient(115deg,#272948,#212541 75%);border:1px solid #474d74;border-radius:15px}
    .prHero strong{display:block;font-size:1.23rem;line-height:1.25;letter-spacing:-.025em}
    .prBadge{display:grid;place-items:center;background:#151931;width:56px;height:56px;border-radius:12px;overflow:hidden}
    .prBadge img{width:100%;height:100%;object-fit:contain;image-rendering:pixelated}
    .prBadge svg{width:44px;height:44px;stroke:none}
    .prHero>div:nth-child(2){flex:1 1 180px;min-width:0}
    .prHero small,.prFiles small{display:block;font-size:.88rem;color:#c1c7e1;margin-top:4px}
    .prHero small:last-child{color:#99ead3;text-wrap:balance}
    .prHero button{min-width:136px;min-height:46px}
    .prNav{display:flex;gap:6px;flex-wrap:wrap;padding:4px 0;margin:14px 0 10px}
    .prNav button{line-height:1.3;color:#cfceec;background:#222744;border:1px solid #434969;
      border-radius:10px;padding:9px 13px;min-height:42px;font-size:.91rem;font-weight:600}
    .prNav button[aria-pressed=true]{background:#433867;color:white;border-color:#bca4ff;box-shadow:inset 0 -2px #bca4ff}
    .prFiles .prInfo{margin:10px 0;color:#c1c7e1;font-size:.92rem}
    .prFiles [role=status]{color:#99ead3;font-size:.9rem;margin:8px 0}
    .prFiles [role=alert]{color:#ffcca9}
    .prFiles input{width:100%}
    .prIdentify{margin:10px 0 12px;overflow-wrap:anywhere}
    .prIdentify>div{display:flex;gap:7px;align-items:center;flex-wrap:wrap}
    .prIdentify button{min-height:40px;font-size:.88rem}
    .prIdentify small,.prIdentity{display:block;color:#c1c7e1;line-height:1.4;font-size:.85rem;margin-top:5px}
    .prIdentify [role=status],.prIdentity{color:#99ead3;overflow-wrap:anywhere}
    .prIdentify [role=alert]{color:#ffcca9}
    .prIdentify>.prUpdate{display:block;border-top:1px solid #3c4261;margin-top:12px;padding-top:12px}
    .prIdentify>.prUpdate[hidden]{display:none}
    .prUpdate>button,.prUpdate>div>button{margin-top:8px}
    .prUpdate label.prRow{cursor:pointer;margin:0}
    .prUpdate input[type=checkbox]{width:20px;height:20px;min-height:0;flex:none;margin:0}
    .prUpdate input[type=text]{display:block;width:100%;box-sizing:border-box;margin-top:5px}
    .prUpdate .prRows{max-height:280px;margin-top:8px}
    .prUpdate .prRows[hidden]{display:none}
    .prUpdate p{margin:8px 0;line-height:1.4;font-size:.88rem}
    .prRows{max-height:390px;overflow:auto;scrollbar-width:thin;padding:0 5px}
    .prRow{display:flex;align-items:center;gap:9px;border-top:1px solid #3c4261;padding:12px 0}
    .prRow>div{flex:1;min-width:0}
    .prRow button{min-width:80px}
    .prViewer img{display:block;max-width:100%;max-height:55vh;margin:10px auto;background:#101326}
    .prViewer{margin:12px 0}
    .prViewer>div{display:flex;align-items:center;flex-wrap:wrap;gap:8px}
    .prViewer b{flex:1 1 145px}
    @media(max-width:570px){
      .prHero{padding:12px;gap:10px}.prHero .prBadge{width:40px;height:40px}.prBadge svg{width:34px;height:34px}
      .prHero button{width:100%}.prNav button{flex:auto;padding:9px 10px}
    }`));
  const labels = {mods:'Mods', resources:'Resource packs', shaders:'Shaders', worlds:'Worlds', screenshots:'Screenshots'};
  const info = {
    resources:'Show or hide ZIP files up to 256 MiB. Choose which packs to use in Minecraft’s Resource Packs menu.',
    shaders:'Show or hide ZIP files up to 256 MiB. Choose a shader in the game with a compatible mod like Iris.',
    worlds:'Singleplayer worlds on this PC, newest save first. Use Backups to copy or restore them.',
    screenshots:'PNG files on this PC, newest first. Preview one at a time, up to 12 MiB. Pictures may include private chat.'
  };
  const when = ms => new Date(ms).toLocaleString(undefined, {dateStyle:'medium', timeStyle:'short'});
  const last = p => {
    const ms = p.lastPlayed < 1e11 ? p.lastPlayed * 1000 : p.lastPlayed;
    return ms >= Date.UTC(2009,0) && ms <= Date.now()+86400000 ? ms : 0;
  };
  function history(p) {
    const minutes = Math.floor(p.playTime / 60);
    const time = minutes ? (minutes >= 60 ? Math.floor(minutes/60)+' h ' : '') + minutes%60+' min' : '< 1 min';
    return (last(p) ? 'Last played '+when(last(p)) : 'No recorded launch') +
      (p.playTime > 0 && p.playTime < 1e9 ? ' · '+time+' played' : '');
  }
  function version(p) {
    const loader = ({fabric:'Fabric',forge:'Forge',neoforge:'NeoForge',quilt:'Quilt'})[p.loader] || p.loader;
    return ['Minecraft '+(p.minecraft || 'version unknown'), (loader || 'No mod loader') +
      (p.loader_version ? ' '+p.loader_version : '')].join(' · ');
  }
  function choices(picker, profiles, id) {
    const sorted = [...profiles].sort((a,b)=>last(b)-last(a) || a.name.localeCompare(b.name));
    const names = new Set(), duplicates = new Set();
    for (const p of sorted) {
      if (names.has(p.name)) duplicates.add(p.name);
      names.add(p.name);
    }
    picker.replaceChildren(...sorted.map(p=>new Option(
      [p.name,duplicates.has(p.name) ? p.id : '',version(p)].filter(Boolean).join(' · '),p.id)));
    picker.disabled = !sorted.length;
    if (!sorted.length) picker.add(new Option('No local instances',''));
    picker.value = sorted.find(p=>p.id===id)?.id ?? sorted[0]?.id ?? '';
  }

  let profile, locked, section = 'mods', ticket = 0, photo = 0;
  const nav = node('div','','prNav'), view = node('div'), note = node('div','','prInfo');
  const status = node('div'), error = node('div'), search = node('input');
  const viewer = node('div','','prViewer'), rows = node('div','','prRows');
  nav.setAttribute('role','group');
  nav.setAttribute('aria-label','Instance panels');
  status.setAttribute('role','status');
  error.setAttribute('role','alert');
  search.type = 'search';
  search.autocomplete = 'off';
  rows.tabIndex = 0;
  rows.setAttribute('role','region');
  panels.className = 'prFiles';
  header.className = 'prHero';
  header.setAttribute('aria-live','polite');
  viewer.setAttribute('role','region');
  viewer.setAttribute('aria-label','Screenshot preview');
  header.hidden = panels.hidden = true;
  for (const [key,label] of Object.entries(labels)) {
    const button = node('button',label);
    button.dataset.section = key;
    button.onclick = ()=>open(key);
    nav.append(button);
  }
  view.append(note,search,status,error,viewer,rows);
  panels.append(nav,view);

  // Identification is independent of the Fabric draft and cannot change it.
  const box = mods.querySelector('.prIdentify'), actions = node('div');
  const progress = node('small'), privacy = node('small'), issue = node('small');
  const providers = {local:'Prism', modrinth:'Modrinth', curseforge:'CurseForge'};
  const scan = node('button','Identify installed files','nightButton');
  const mr = node('button','Check Modrinth','nightButton'), cf = node('button','Check CurseForge','nightButton');
  progress.setAttribute('role','status');
  issue.setAttribute('role','alert');
  actions.append(scan,mr,cf);
  box.append(actions,progress,privacy,issue);
  let identities = new Map(), checked = new Set(), scanning = false, keyed = false, redraw;
  const remaining = () => profile.mods.filter(m=>!['skipped','matched'].includes(identities.get(m.id)?.state));

  // Updating is separate from identification. Nothing is sent until asked.
  const updates = node('div','','prUpdate'), look = node('button','Check for updates','nightButton');
  const about = node('small','Sends your enabled mods’ file hashes to Modrinth, and CurseForge project IDs if you saved a key. No files or names.');
  const said = node('small'), wrong = node('small'), list = node('div','','prRows'), next = node('div');
  said.setAttribute('role','status');
  wrong.setAttribute('role','alert');
  list.tabIndex = 0;
  list.setAttribute('role','region');
  list.setAttribute('aria-label','Available updates');
  updates.append(look,about,said,wrong,list,next);
  box.append(updates);
  let round = 0;
  const revision = () => profile.inventoryRevision || profile.revision;
  const plural = (n,word) => n+' '+word+(n===1 ? '' : 's');

  function resetUpdates() {
    ++round;
    look.disabled = false;
    said.textContent = wrong.textContent = '';
    list.hidden = true;
    list.replaceChildren();
    next.replaceChildren();
  }

  async function checkUpdates() {
    resetUpdates();
    const turn = round, mods = profile.mods.filter(m=>m.enabled), rows = [];
    let apply = false, check = '';
    if (!mods.length) {
      said.textContent = 'No enabled mods to check.';
      return;
    }
    look.disabled = true;
    try {
      for (let i=0; i<mods.length; i+=50) {
        const ids = mods.slice(i,i+50).map(m=>m.id);
        said.textContent = 'Checking mods '+(i+1)+'–'+(i+ids.length)+' of '+mods.length+'…';
        const result = await call('updates',{instance:profile.id,revision:revision(),ids,check,confirm:true});
        if (turn !== round) return;
        apply = result.apply;
        check = result.check;
        rows.push(...result.updates);
      }
      showUpdates(rows,apply,check);
    } catch (err) {
      if (turn !== round) return;
      said.textContent = '';
      wrong.textContent = err.message || String(err);
    } finally {
      if (turn === round) look.disabled = false;
    }
  }

  function showUpdates(rows,apply,check) {
    const available = rows.filter(r=>r.state==='update');
    const count = (state,label) => {
      const n = rows.filter(r=>r.state===state).length;
      return n ? n+' '+label : '';
    };
    said.textContent = [plural(available.length,'update')+' available',count('current','up to date'),
      count('unknown','not recognised'),count('unchecked','not checked'),count('locked','locked in Prism'),
      count('skipped','skipped')]
      .filter(Boolean).join(' · ');
    if (!available.length) return;
    const boxes = [], review = node('button','','nightButton');
    let asked = 0;
    const selected = () => boxes.filter(b=>b.checked);
    const count40 = () => {
      ++asked;  // Any answer still on its way is for an older selection.
      const n = selected().length;
      review.textContent = n>40 ? 'Select up to 40' : 'Review '+plural(n,'update');
      review.disabled = !n || n>40;
      next.replaceChildren(review);
    };
    let preselected = 0;
    for (const row of available) {
      const line = node('label','','prRow'), tick = node('input'), text = node('div');
      const name = profile.mods.find(m=>m.id===row.id).name;
      tick.type = 'checkbox';
      tick.value = row.id;
      // Betas are opt-in even when the installed version is one.
      tick.checked = apply && row.type==='release' && preselected<40;
      if (tick.checked) ++preselected;
      tick.disabled = !apply;
      tick.onchange = count40;
      text.append(node('strong',name),node('small',row.number+' → '+row.to+(row.type==='release' ? '' : ' · '+row.type)));
      line.append(tick,text);
      list.append(line);
      boxes.push(tick);
    }
    list.hidden = false;
    if (!apply) {
      next.replaceChildren(node('p','Making an updated copy works with Fabric for now. Update these in Prism.'));
      return;
    }
    review.onclick = async()=>{
      const turn = round, mine = ++asked, ids = selected().map(b=>b.value);
      review.disabled = true;
      wrong.textContent = '';
      try {
        const plan = await call('updateplan',{instance:profile.id,revision:revision(),ids,check,confirm:true});
        if (turn !== round || mine !== asked) return;
        count40();
        showPlan(plan,count40);
      } catch (err) {
        if (turn !== round || mine !== asked) return;
        count40();
        wrong.textContent = err.message || String(err);
      }
    };
    count40();
  }

  function showPlan(plan,clear) {
    const size = plan.mods.reduce((n,m)=>n+m.size,0);
    for (const m of plan.mods) {
      next.append(node('p',(m.old ? 'Replace '+m.old+' with ' : 'Add ')+m.file+
        (m.type && m.type!=='release' ? ' · '+m.type : '')+
        (m.why ? ' · '+m.why : '')+(m.manual ? ' · Separate download required' : '')));
    }
    next.append(node('p',(size/1048576).toFixed(1)+' MB to download. '+plan.message));
    if (!plan.plan) return;
    const label = node('label','Name of the updated copy'), name = node('input');
    name.type = 'text';
    name.maxLength = 48;
    name.value = (profile.name.replace(/[^A-Za-z0-9 _+-]/g,'').replace(/^[^A-Za-z0-9]+/,'').slice(0,40).trim() || 'Instance')+' updated';
    label.append(name);
    const make = node('button','Make updated copy','nightButton');
    const instance = profile.id, turn = round;
    make.onclick = ()=>write(async()=>{
      clear();  // The approval works once. After a failure, review again.
      const result = await call('updatecopy',{instance,plan:plan.plan,name:name.value,confirm:true});
      const left = result.skipped ? ' '+plural(result.skipped,'settings item')+
        ' stayed behind, such as links or very large files.' : '';
      const done = 'Made “'+result.instance+'”.'+left+' The original is unchanged. Refresh to open it.';
      if (turn === round) {
        next.replaceChildren();
        said.textContent = done;
      }
      return done;
    });
    next.append(label,make);
  }
  look.onclick = checkUpdates;

  function identifyControls() {
    const total = profile.mods.length, left = remaining().length;
    const online = checked.has('local') && left > 0;
    scan.disabled = scanning;
    mr.hidden = cf.hidden = !online;
    mr.disabled = scanning || checked.has('modrinth');
    cf.disabled = scanning || !keyed || checked.has('curseforge');
    box.hidden = !total;
    updates.hidden = !/^(fabric|quilt|forge|neoforge)/i.test(profile.loader || '');
    const skipped = [...identities.values()].filter(m=>m.state==='skipped').length;
    const count = total - left - skipped;
    const onlineChecks = [...checked].filter(k=>k!=='local').map(k=>providers[k]);
    progress.textContent = identities.size ? count+' of '+total+' matched. '+
      (skipped ? skipped+' skipped. ' : '')+(checked.has('local') && left ? left+' need review. ' : '')+
      (onlineChecks.length ? 'Checked '+onlineChecks.join(' and ')+'.' : '') : '';
    privacy.textContent = online ?
      'Online checks send only unmatched files’ SHA-512 hashes to Modrinth or fingerprints to CurseForge. No names, paths or JARs.'+
        (keyed ? '' : ' CurseForge requires your approved API key.') :
      onlineChecks.length ? 'Checks are read-only. No files were changed.' :
      'Checks enabled and disabled JARs against local Prism records. No uploads or file changes.';
  }

  function describe(mod) {
    const m = identities.get(mod.id);
    if (!m) return {name:mod.name,version:mod.version,detail:''};
    const notes = {
      skipped:'Skipped · Empty or over the 256 MiB file or 1.5 GiB profile limit',
      ambiguous:'Ambiguous match · Review manually',
      stale:'Prism record could not be verified · Review manually',
      unknown:'Unknown source · Review manually'
    };
    if (m.state !== 'matched') return {name:mod.file,version:'',detail:notes[m.state]};
    const via = m.via==='prism' ? 'Prism record' : m.source==='curseforge' ? 'Fingerprint + SHA-1' : 'SHA-512';
    return {name:m.via==='prism' ? mod.name : mod.file,version:m.number,
      detail:[providers[m.source],via,'Project '+m.project,(m.source==='curseforge'?'File ':'Version ')+m.release,
        m.archived?'Archived release':''].filter(Boolean).join(' · ')};
  }

  async function identify(source) {
    if (scanning || section !== 'mods') return;
    const turn = ticket, local = source==='local';
    if (local) {
      identities.clear();
      checked.clear();
      redraw();
    }
    const files = remaining();
    scanning = true;
    issue.textContent = '';
    identifyControls();
    try {
      for (let i=0; i<files.length; i+=50) {
        const ids = files.slice(i,i+50).map(m=>m.id);
        progress.textContent = (local ? 'Checking local records' : 'Checking '+providers[source])+
          ' · Files '+(i+1)+'–'+(i+ids.length)+' of '+files.length+'…';
        const result = await call('identify',{instance:profile.id,revision:profile.inventoryRevision || profile.revision,
          source,ids,confirm:!local});
        if (turn !== ticket) return;
        const byId = new Map(result.matches.map(m=>[m.id,m]));
        if (byId.size !== ids.length || ids.some(id=>!byId.has(id))) throw Error('Refresh this instance and try again.');
        keyed = result.curseforge;
        for (const id of ids) {
          // A later provider finding nothing doesn't settle an earlier ambiguity.
          const next = byId.get(id);
          if (identities.get(id)?.state !== 'ambiguous' || next.state === 'matched') identities.set(id,next);
        }
      }
      checked.add(source);
    } catch (err) {
      if (turn !== ticket) return;
      issue.textContent = providers[source]+' check incomplete. '+(err.message || String(err));
    } finally {
      if (turn === ticket) {
        scanning = false;
        identifyControls();
        redraw();
      }
    }
  }
  scan.onclick = ()=>identify('local');
  mr.onclick = ()=>identify('modrinth');
  cf.onclick = ()=>identify('curseforge');

  function select(p, lock, render) {
    scanning = keyed = false;
    identities.clear();
    checked.clear();
    issue.textContent = '';
    resetUpdates();
    redraw = render;
    ++ticket;
    ++photo;
    header.hidden = panels.hidden = !p;
    viewer.replaceChildren();
    rows.replaceChildren();
    if (!p) {
      search.oninput = null;
      return;
    }
    if (profile?.id !== p.id) section = 'mods';
    profile = p;
    locked = lock;
    identifyControls();
    const badge = node('div','','prBadge'), details = node('div');
    badge.setAttribute('aria-hidden','true');
    badge.innerHTML = '<svg viewBox="0 0 32 32"><path fill="#c3adff" d="M2 9 16 2l14 7-14 7z"/><path fill="#9580e1" d="M2 11l13 7v13L2 24z"/><path fill="#6b53ad" d="M17 18l13-7v13l-13 7z"/><path fill="#9ae9cf" d="M9 12.5 23 5.5l4 2-14 7z"/></svg>';
    if (p.hasIcon) call('icon',{instance:p.id}).then(({png})=>{
      if (!png || !badge.isConnected) return;
      const img = node('img');
      img.alt = '';
      img.onload = ()=>badge.replaceChildren(img);
      img.src = 'data:image/png;base64,'+png;
    }).catch(()=>{});
    details.append(node('strong',p.name),node('small',version(p)+' · '+
      (p.override ? p.maximum+' MiB max' : 'Prism memory defaults')),node('small',history(p)));
    if (p.crashAt) {
      const warning = node('small', 'Crash report from the last launch · ' + when(p.crashAt));
      warning.style.color = '#ffc896';
      details.append(warning);
    }
    header.replaceChildren(badge,details,play);
    open(section);
  }

  async function preview(row, button) {
    const turn = ++photo;
    viewer.replaceChildren();
    error.textContent = '';
    const previous = status.textContent;
    status.textContent = 'Reading screenshot…';
    try {
      const {png} = await call('picture',{instance:profile.id,file:row.id});
      if (turn !== photo) return;
      const img = node('img'), title = node('div'), close = node('button','Close preview','nightButton');
      img.alt = 'Minecraft screenshot '+row.name;
      img.src = 'data:image/png;base64,'+png;
      await img.decode();
      if (turn !== photo) return;
      close.onclick = ()=>{ viewer.replaceChildren(); button.focus(); };
      title.append(node('b',row.name),close);
      viewer.append(title,img);
      close.focus();
      viewer.scrollIntoView({block:'nearest'});
    } catch {
      if (turn === photo) error.textContent = 'Couldn’t preview this PNG. Refresh and choose a screenshot up to 12 MiB.';
    } finally {
      if (turn === photo) status.textContent = previous;
    }
  }

  function fileRow(row) {
    const line = node('div','','prRow'), text = node('div'), button = node('button','','nightButton');
    const size = (row.size/1048576).toFixed(1)+' MiB', date = when(row.modified*1000);
    const name = row.enabled ? row.name : row.name.replace(/\.disabled$/i,'');
    line.append(text);
    text.append(node('b',name));
    if (section === 'worlds') {
      text.append(node('small','Saved '+date));
      return line;
    }
    if (section === 'screenshots') {
      text.append(node('small',date+' · '+size));
      button.textContent = 'Preview';
      button.disabled = row.size > 12*1048576;
      button.onclick = ()=>preview(row,button);
    } else {
      text.append(node('small',(row.enabled ? 'Available' : 'Hidden')+' · '+size));
      button.textContent = row.enabled ? 'Hide' : 'Show';
      button.disabled = !!locked;
      button.onclick = ()=>{
        if (!confirm(button.textContent+' '+name+' in '+profile.name+'? Harbor saves a backup first.')) return;
        const turn = ticket;
        write(async()=>{
          await call('pack',{instance:profile.id,section,file:row.id,enabled:!row.enabled,
            revision:profile.revision,confirm:true});
          if (turn === ticket) await open(section, name);
        });
      };
    }
    button.setAttribute('aria-label',button.textContent+' '+name);
    line.append(button);
    return line;
  }

  async function open(key, saved='') {
    if (scanning) {
      scanning = false;
      issue.textContent = 'Check stopped. Choose a check to resume.';
      identifyControls();
      redraw();
    }
    const turn = ++ticket;
    ++photo;
    search.oninput = null;
    section = key;
    for (const b of nav.children) b.setAttribute('aria-pressed',String(b.dataset.section===key));
    view.hidden = key === 'mods';
    mods.hidden = !view.hidden;
    rows.replaceChildren();
    viewer.replaceChildren();
    if (view.hidden) return;
    note.textContent = info[key];
    error.textContent = '';
    status.textContent = 'Reading '+labels[key].toLowerCase()+'…';
    search.hidden = true;
    if (!saved) search.value = '';
    search.placeholder = 'Find '+labels[key].toLowerCase();
    search.setAttribute('aria-label',search.placeholder);
    rows.setAttribute('aria-label',labels[key]);
    try {
      const {files,skipped} = await call('files',{instance:profile.id,section:key});
      if (turn !== ticket) return;
      const recent = key==='screenshots' || key==='worlds';
      files.sort((a,b)=>(recent && b.modified-a.modified) || a.name.localeCompare(b.name));
      search.hidden = !files.length;
      function render() {
        const term = search.value.trim().toLowerCase();
        const shown = files.filter(row=>row.name.toLowerCase().includes(term));
        status.textContent = (saved ? 'Saved in Prism. ' : '') +
          (!files.length ? 'No '+labels[key].toLowerCase()+' found.' : !shown.length ? 'No matches.' : shown.length+' of '+files.length+' shown.') +
          (skipped ? ' Skipped '+skipped+' linked, unreadable or oversized items.' : '');
        rows.replaceChildren(...shown.map(fileRow));
        rows.hidden = !shown.length;
      }
      search.oninput = ()=>{ ++photo; viewer.replaceChildren(); saved=''; render(); };
      render();
      if (saved) requestAnimationFrame(()=>{
        if (turn === ticket) Array.from(rows.children).find(r=>r.querySelector('b').textContent===saved)?.querySelector('button')?.focus();
      });
    } catch (err) {
      if (turn !== ticket) return;
      status.textContent = '';
      error.textContent = err.message || String(err);
    }
  }
  return {choices, select, describe, reset:()=>open('mods')};
};
