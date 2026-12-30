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
    worlds:'Single-player world folders on this PC, newest save first. Open a world from Singleplayer in Minecraft.',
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

  function select(p, lock) {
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
  return {choices, select, reset:()=>open('mods')};
};
