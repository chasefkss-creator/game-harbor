// BEGIN profile library. Keep identical in prism.js and workshop.html (checked by tools/test_prism_library_ui.py).
function profileLibrary(root, onSelect, onPlay, persist, host) {
  const recentLimit = 10;
  let secondary = [];
  const external = profile=>!!profile.readOnly;
  const make = (tag, text='', cls='') => {
    const node = document.createElement(tag);
    node.textContent = text;
    node.className = cls;
    if (tag === 'button') node.type = 'button';
    return node;
  };
  document.head.append(make('style', `
    .plBox{margin:0 0 18px;min-width:0;overflow-wrap:anywhere}
    .plBox h2{font-size:1.18rem;margin:0 0 10px}
    .plBox input{width:100%}
    .plViews{display:flex;flex-wrap:wrap;gap:7px;margin:10px 0}
    .plBox button[aria-pressed=true]{background:#433867;color:white;border-color:#bca4ff}
    .plBox p{margin:8px 0;font-size:.9rem;color:#c1c7e1}
    .plBox .plProblem{color:#ffcca9}
    .plRows{list-style:none;margin:0;padding:3px 5px;max-height:330px;overflow:auto;scrollbar-width:thin}
    .plRow{display:flex;flex-wrap:wrap;align-items:center;gap:8px;padding:10px 0;border-top:1px solid #3c4261}
    .plRow:first-child{border-top:0}
    .plRow>div{flex:1 1 150px;min-width:0}
    .plRow small{display:block;font-size:.85rem;color:#c1c7e1}
    .plRow[aria-current=true] strong{color:#99ead3}
    .plRow button{min-width:44px;min-height:42px}
    .plRow>span{display:flex;gap:8px;flex-wrap:wrap}
    .plBox .plCompare{margin:0 0 12px;min-width:0;background:#11172c;border:1px solid #414964;border-radius:10px;padding:0 12px}
    .plCompare[open]{padding-bottom:12px}
    .plCompare summary{cursor:pointer;font-weight:600;color:#d4c5ff;min-height:44px;line-height:1.5;padding:10px 0}
    .plCompare p:empty{display:none}
    .plCompare [role=status]{font-weight:600;color:#99ead3}
    .plCompare .plPicks{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,215px),1fr));gap:10px;margin:10px 0}
    .plCompare label{display:block;margin:0;min-width:0}
    .plCompare select{display:block;width:100%;min-width:0;margin-top:5px}
    .plCompare h3{font-size:1rem;margin:14px 0 4px}
    .plCompare ul{list-style:none;margin:0;padding:0 5px;max-height:260px;overflow:auto;scrollbar-width:thin}
    .plCompare li{padding:8px 0;border-top:1px solid #3c4261}
    .plCompare small{display:block;font-size:.85rem;color:#c1c7e1}`));

  let profiles = [], favourites = new Set(), selected = null, view = 'all', temporary = false;
  const search = make('input'), views = make('div','','plViews'), count = make('p');
  const problem = make('p','','plProblem'), rows = make('ul','','plRows'), missing = make('p');
  const group = make('select'), locations = make('p');
  group.setAttribute('aria-label','Filter by Prism group');
  group.onchange = render;
  group.style.maxWidth = '100%';
  const forget = make('button','Forget missing favourites','nightButton');
  search.type = 'search';
  search.placeholder = 'Find a profile, group or library';
  search.autocomplete = 'off';
  search.setAttribute('aria-label','Find a profile by name, group, library, Minecraft version or loader');
  views.setAttribute('role','group');
  views.setAttribute('aria-label','Show profiles');
  rows.setAttribute('aria-label','Prism profiles');
  for (const line of [count,problem]) line.setAttribute('aria-live','polite');
  for (const [name,label] of [['all','All'],['favourites','Favourites'],['recent','Recent']]) {
    const button = make('button',label,'nightButton');
    button.dataset.view = name;
    button.onclick = () => { view = name; render(); };
    views.append(button);
  }
  root.className = 'plBox';
  root.replaceChildren(make('h2','Your library'),search,views,group,locations,count,problem,rows,missing,forget);
  root.hidden = true;

  let pending = 0, writes = Promise.resolve();
  function save(change) {
    const before = new Set(favourites);
    change(favourites);
    render();
    for (const id of new Set([...before,...favourites])) {
      const enabled = favourites.has(id);
      if (enabled === before.has(id)) continue;
      pending++;
      writes = writes.then(async()=>{
        try {
          const data = await persist(id,enabled);
          if (!Array.isArray(data.favourites)) throw Error();
          if (pending === 1 && !temporary) {
            favourites = new Set(data.favourites);
            problem.textContent = '';
            render();
          }
        } catch {
          temporary = true;
          problem.textContent = 'Some favourites can’t be saved. Those changes last only while this window is open.';
        } finally { pending--; }
      });
    }
  }
  // Prism has recorded launch times in both seconds and milliseconds.
  function played(profile) {
    const ms = profile.lastPlayed < 1e11 ? profile.lastPlayed * 1000 : profile.lastPlayed;
    return ms >= Date.UTC(2009,0) && ms <= Date.now()+86400000 ? ms : 0;
  }
  function row(profile) {
    const line = make('li','','plRow'), text = make('div');
    const twin = [...profiles,...secondary].some(p=>p.id !== profile.id && p.name === profile.name);
    const name = profile.name+(twin ? ' ('+profile.id+')' : ''), favourite = favourites.has(profile.id);
    const readOnly = external(profile);
    line.dataset.id = readOnly ? 'library:'+profile.ref : profile.id;
    if (!readOnly && profile.id === selected) line.setAttribute('aria-current','true');
    const title = make('strong',name), when = played(profile);
    title.dir = 'auto';
    text.append(title);
    const info = [profile.library,profile.group,profile.hasNotes ? 'Notes in Prism' : ''].filter(Boolean);
    if (info.length) text.append(make('small',info.join(' · ')));
    text.append(
      make('small',['Minecraft '+(profile.minecraft || 'version unknown'),profile.loader,profile.loader_version].filter(Boolean).join(' · ')),
      make('small',readOnly ? (profile.shadowed ? 'Shadowed · An earlier folder has this ID.' : profile.ref ? 'Read only in Harbor' : 'Check folder access in Prism.') : (profile.id === selected ? 'Selected · ' : '')+(when ?
        'Last played '+new Date(when).toLocaleDateString(undefined,{dateStyle:'medium'}) : 'No recorded launch')));
    const button = (act, label, description, action) => {
      const node = make('button',label,'nightButton');
      node.dataset.act = act;
      node.setAttribute('aria-label',description);
      node.onclick = action;
      return node;
    };
    if (readOnly) {
      line.append(text);
      if (profile.ref && !profile.shadowed && typeof window.harborOpenPrismEditor === 'function')
        line.append(button('editor','Open in Prism','Open '+name+' in '+profile.library,()=>window.harborOpenPrismEditor('',profile.ref)));
      return line;
    }
    const star = button('star',favourite ? '★' : '☆','Favourite '+name,()=>save(saved=>{
      if (favourite) saved.delete(profile.id); else saved.add(profile.id);
    }));
    star.setAttribute('aria-pressed',String(favourite));
    const actions = make('span');
    line.append(star,text,actions);
    actions.append(button('select','Select','Select '+name,()=>onSelect(profile)),
      button('play','Play','Play '+name+' on this PC',()=>onPlay(profile)));
    return line;
  }
  function render() {
    const active = document.activeElement, held = rows.contains(active) &&
      {id:active.closest('.plRow')?.dataset.id,act:active.dataset.act};
    const scroll = rows.scrollTop, term = search.value.trim().toLowerCase();
    let shown = [...profiles,...secondary].sort((a,b)=>played(b)-played(a) || a.name.localeCompare(b.name));
    if (view === 'recent') shown = shown.filter(played).slice(0,recentLimit);
    else if (view === 'favourites') shown = shown.filter(p=>!external(p)&&favourites.has(p.id));
    else shown.sort((a,b)=>(!external(b)&&favourites.has(b.id))-(!external(a)&&favourites.has(a.id)));
    const total = shown.length;
    if (group.value) shown = shown.filter(p=>p.group === group.value);
    if (term) shown = shown.filter(p=>[p.name,p.id,p.minecraft,p.loader,p.loader_version,p.group,p.library].join(' ').toLowerCase().includes(term));
    for (const button of views.children) button.setAttribute('aria-pressed',String(button.dataset.view === view));
    count.textContent = shown.length ? shown.length+(shown.length === 1 ? ' profile' : ' profiles') :
      total ? 'No profiles match your search.' :
      view === 'favourites' ? 'No favourites here yet. Select ☆ beside a profile to add one.' :
      view === 'recent' ? 'Prism has no recorded launches yet.' : 'No profiles found.';
    rows.replaceChildren(...shown.map(row));
    rows.hidden = !shown.length;
    rows.scrollTop = scroll;
    const gone = [...favourites].filter(id=>!profiles.some(p=>p.id === id)).length;
    missing.hidden = forget.hidden = !gone;
    missing.textContent = gone ? gone+(gone === 1 ? ' favourite isn’t' : ' favourites aren’t')+
      ' available in Prism right now. Harbor keeps them in case they return.' : '';
    if (held) {
      const same = [...rows.children].find(line=>line.dataset.id === held.id);
      ([...(same?.querySelectorAll('button') || [])].find(button=>button.dataset.act === held.act) || search).focus();
    }
  }
  search.oninput = render;
  forget.onclick = () => {
    save(saved=>{
      for (const id of [...saved]) if (!profiles.some(p=>p.id === id)) saved.delete(id);
    });
    search.focus();
  };

  // Comparing reads both profiles through the host. It never changes a file or goes online.
  const compare = make('details','','plCompare'), first = make('select'), second = make('select');
  const go = make('button','Compare enabled mods','nightButton'), outcome = make('p'), found = make('div');
  outcome.setAttribute('role','status');
  outcome.tabIndex = -1;
  const picks = make('div','','plPicks');
  compare.append(make('summary','Compare two profiles'),make('p','Check enabled mods and versions on this PC. Neither profile will change.'),picks);
  for (const [text,picker] of [['First profile',first],['Second profile',second]]) {
    const label = make('label',text);
    label.append(picker);
    picks.append(label);
    picker.onchange = clearComparison;
  }
  compare.append(go,outcome,found);
  search.before(compare);
  function clearComparison() {
    outcome.textContent = '';
    found.replaceChildren();
  }
  function choices() {
    const sorted = [...profiles].sort((a,b)=>played(b)-played(a) || a.name.localeCompare(b.name));
    const kept = [first.value,second.value];
    for (const picker of [first,second]) picker.replaceChildren(...sorted.map(p=>new Option(
      [p.name,profiles.some(q=>q.id !== p.id && q.name === p.name) ? p.id : '',p.minecraft,p.loader].filter(Boolean).join(' · '),p.id)));
    const pick = (id,other) => (sorted.find(p=>p.id === id) || sorted.find(p=>p.id !== other))?.id ?? '';
    first.value = pick(kept[0],kept[1]);
    second.value = pick(kept[1],first.value);
    compare.hidden = !host || sorted.length < 2;
  }
  async function readMods(profile) {
    outcome.textContent = 'Reading '+profile.name+'…';
    const data = await host.read(profile), enabled = data.mods.filter(mod=>mod.enabled), known = new Map();
    for (let i=0; i<enabled.length; i+=50) {
      const {matches} = await host.identify(profile.id,data.revision,enabled.slice(i,i+50).map(mod=>mod.id));
      for (const match of matches) known.set(match.id,match);
    }
    const mods = enabled.map(mod=>{
      const match = known.get(mod.id) || {}, matched = match.state === 'matched';
      const labels = match.descriptors || [];
      const own = labels.find(d=>(data.loader || '').toLowerCase().startsWith(d.loader.toLowerCase())) || labels[0];
      const name = matched ? mod.name : own?.name || mod.name;
      // A record that failed its check says nothing reliable about this file's version.
      return {name,file:mod.file,descriptor:own?.loader?.toLowerCase(),version:matched ? match.number || mod.version : own?.version || '',
        source:matched ? match.source : '',project:match.project,release:match.release,
        keys:{project:matched ? match.source+':'+match.project : '',mod:own?.modId || '',
          file:mod.file.toLowerCase(),name:name.toLowerCase()}};
    });
    return {...data,mods,off:data.mods.filter(mod=>!mod.enabled)};
  }
  const kinds = ['project','mod','file','name'];
  const different = (a,b) => (a.source && a.source === b.source && a.project !== b.project) ||
    (a.descriptor && a.descriptor === b.descriptor && a.keys.mod && b.keys.mod && a.keys.mod !== b.keys.mod);
  const alike = (a,b) => !different(a,b) && kinds.some(kind=>a.keys[kind] && a.keys[kind] === b.keys[kind]);
  // true or false only when both versions come from comparable evidence, otherwise null.
  function sameVersion(a,b) {
    if (a.source && a.source === b.source) return a.release === b.release;
    // Filename or display-name matches alone are suggestions for manual review.
    if (!a.keys.mod || a.keys.mod !== b.keys.mod || !a.version || !b.version) return null;
    return a.version === b.version;
  }
  function matchMods(left,right) {
    const a = new Set(left), b = new Set(right), result = {changed:[],check:[],onlyLeft:[],onlyRight:[],same:0};
    for (const kind of kinds) for (const mod of [...a]) {
      const key = mod.keys[kind], shares = other => key && other.keys[kind] === key;
      const others = [...b].filter(shares);
      if (others.length !== 1 || [...a].filter(shares).length !== 1 || different(mod,others[0])) continue;
      a.delete(mod);
      b.delete(others[0]);
      const same = sameVersion(mod,others[0]);
      if (same) result.same++;
      else result[same === false ? 'changed' : 'check'].push([mod,others[0]]);
    }
    // Duplicate copies can't be paired safely, but they aren't missing from the other profile either.
    for (const mod of a) if (right.some(other=>alike(mod,other))) result.check.push([mod,null]); else result.onlyLeft.push(mod);
    for (const mod of b) if (left.some(other=>alike(mod,other))) result.check.push([null,mod]); else result.onlyRight.push(mod);
    return result;
  }
  function showComparison(left,right,leftName,rightName) {
    const result = matchMods(left.mods,right.mods);
    const version = mod => [mod.version || 'Version unknown',mod.file].join(' · ');
    const group = (title,items,draw) => {
      if (!items.length) return;
      const list = make('ul');
      list.tabIndex = 0;
      list.setAttribute('aria-label',title);
      list.append(...items.map(item=>{
        const [name,...lines] = draw(item), line = make('li'), strong = make('strong',name);
        strong.dir = 'auto';
        line.append(strong,...lines.filter(Boolean).map(text=>make('small',text)));
        return line;
      }));
      found.append(make('h3',title+' ('+items.length+')'),list);
    };
    const both = ([a,b]) => [(a || b).name,a && leftName+': '+version(a),b && rightName+': '+version(b),
      a && b ? '' : 'Possible duplicate. Another copy may be in both profiles.'];
    const only = (other,otherName) => mod => [mod.name,version(mod),other.off.some(m=>m.file.toLowerCase() === mod.keys.file ||
      m.name.toLowerCase() === mod.keys.name) ? 'Turned off in '+otherName : ''];
    const game = p => ['Minecraft '+(p.minecraft || 'version unknown'),p.loader || 'no mod loader',p.loader_version].filter(Boolean).join(' ');
    found.replaceChildren();
    if (game(left) !== game(right)) found.append(make('p',leftName+' uses '+game(left)+'. '+rightName+' uses '+game(right)+'.'));
    for (const [data,name] of [[left,leftName],[right,rightName]]) if (data.linked)
      found.append(make('p',name+': '+data.linked+' linked or unreadable '+(data.linked === 1 ? 'mod was' : 'mods were')+' left out.','plProblem'));
    group('Different versions',result.changed,both);
    group('Only in '+leftName,result.onlyLeft,only(right,rightName));
    group('Only in '+rightName,result.onlyRight,only(left,leftName));
    group('Check manually',result.check,both);
    const differences = result.changed.length+result.onlyLeft.length+result.onlyRight.length;
    outcome.textContent = !left.mods.length && !right.mods.length ? 'Neither profile has enabled mods to compare.' :
      [differences ? differences+(differences === 1 ? ' difference' : ' differences') : 'No confirmed differences',
        result.check.length ? result.check.length+' to check' : '',result.same+' with the same version'].filter(Boolean).join(' · ');
  }
  go.onclick = async() => {
    clearComparison();
    const [a,b] = [first,second].map(picker=>profiles.find(p=>p.id === picker.value));
    if (!a || !b || a.id === b.id) { outcome.textContent = 'Choose two different profiles.'; return; }
    const twin = a.name === b.name, title = p => p.name+(twin ? ' ('+p.id+')' : '');
    await host.run(async()=>{
      try { showComparison(await readMods(a),await readMods(b),title(a),title(b)); }
      catch (error) { clearComparison(); throw error; }
    });
    if (outcome.textContent) outcome.focus(); else go.focus();
  };

  return {
    update(list, saved, libraries) {
      profiles = list;
      const roots = libraries || [];
      secondary = roots.flatMap(r=>(r.profiles || []).map(p=>({...p,readOnly:true,library:r.label})));
      const groups = [...new Set([...profiles,...secondary].map(p=>p.group).filter(Boolean))].sort((a,b)=>a.localeCompare(b));
      const keep = group.value;
      group.replaceChildren(new Option('All Prism groups',''),...groups.map(g=>new Option(g,g)));
      group.hidden = !groups.length;
      if (groups.includes(keep)) group.value = keep;
      locations.hidden = !roots.length;
      locations.textContent = roots.map(r=>r.label+' ('+(r.available ? r.profiles.length : 'unavailable')+')').join(' · ');
      if (secondary.length) locations.textContent += '. Use Prism to edit secondary profiles. Review “Use instance template” when creating a profile there.';
      clearComparison();
      choices();
      if (!pending && !temporary) {
        if (Array.isArray(saved)) favourites = new Set(saved);
        problem.textContent = saved === null ? 'Saved favourites couldn’t be read.' : '';
      }
      root.hidden = !list.length && !favourites.size && !roots.length;
      render();
    },
    // The host marks a profile each time it is read again, including after an edit.
    mark(id) { selected = id; clearComparison(); render(); }
  };
}
// END profile library.

function initPrismTools() {
  const root = el("prismTools");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Profile and file text is always added with textContent.
  root.innerHTML = `
    <details class="panel" data-part="all">
      <summary>Prism profile tools</summary>
      <label for="prInstance">Your Prism instance</label>
      <div class="row">
        <select data-field="instance" id="prInstance"></select>
        <button type="button" class="nightButton" data-do="refresh">Refresh</button>
        <button type="button" class="nightButton" data-do="getprism" hidden>Get Prism Launcher</button>
      </div>
      <details data-part="catalog"></details>
      <details data-part="handoff"></details>
      <div data-part="hero" hidden><button type="button" class="nightButton primary" data-do="launch">Play on this PC</button></div>
      <p role="status"></p><p role="alert"></p>
      <p data-field="summary"></p>
      <section data-part="library" aria-label="Profile library"></section>
      <div data-part="tools" hidden>
        <div class="prActions">
          <details name="prSetting"><summary class="nightButton">Make a copy</summary>
            <p>Copies versions, enabled mods and their update records. Worlds, accounts, settings, launch commands and disabled mods stay in the original.</p>
            <form class="row" data-form="copy">
              <input name="name" maxlength="48" required placeholder="New instance name" aria-label="New instance name">
              <button class="nightButton">Create copy</button>
            </form>
          </details>
          <details name="prSetting"><summary class="nightButton">Memory</summary>
            <form class="row" data-form="memory">
              <label><input type="checkbox" name="override"> Set memory for this instance</label>
              <label>Minimum MiB <input type="number" name="minimum" min="256" max="16384" step="1" required></label>
              <label>Maximum MiB <input type="number" name="maximum" min="1024" max="16384" step="1" required></label>
              <button class="nightButton">Save memory</button>
            </form>
          </details>
        </div>
        <div data-part="panels" hidden></div>
        <div data-part="installed">
          <h3>Installed mods</h3>
          <p data-field="counts"></p>
          <div class="prIdentify" hidden></div>
          <details data-part="downloads"><summary>Add a mod from Downloads</summary>
            <p>Harbor adds the mod to a new copy, so this profile stays unchanged. Only use files from authors you trust.</p>
            <div class="row">
              <select data-field="download" aria-label="Mod file in Downloads"></select>
              <button type="button" class="nightButton" data-do="downloads">Refresh files</button>
              <button type="button" class="nightButton" data-do="review">Review file</button>
            </div>
            <div data-list="review"></div>
          </details>
          <input type="search" data-field="search" placeholder="Find a mod" aria-label="Find a mod">
          <div data-list="mods" class="prRows" role="region" aria-label="Mods in this instance"></div>
        </div>
      </div>
    </details>`;
  const find = selector => root.querySelector(selector);
  const field = name => find('[data-field="' + name + '"]');
  const part = name => find('[data-part="' + name + '"]');
  const form = name => find('[data-form="' + name + '"]');
  const list = name => find('[data-list="' + name + '"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  let busy = false, loaded = false, current = null;
  window.harborPackHub(part("catalog"),(pack,progress)=>rpc("packhub",{pack},progress),
    async id=>{await run("Opening the installed profile…",()=>loadProfiles(id));if(current?.profile.id!==id)throw Error("Refresh the library.");},
    id=>{if(current?.profile.id===id)playFrom(current.profile);else alertLine.textContent="Select the installed profile to play."},slug=>window.hostReviewedPack(slug));
  window.harborPrismHandoff(part("handoff"),()=>current?.profile,rpc,
    task=>run("Checking Prism…",task));
  const launch = find('[data-do="launch"]');
  const library = window.harborPrism(part("hero"), part("panels"), part("installed"), launch, rpc,
    task=>run("Saving your change…", task), ()=>{
      if (busy || !current) return;
      const copy = form("copy");
      copy.closest("details").open = true;
      copy.elements.name.focus();
    }, ()=>{
      if (busy || !current || current.locked) return;
      const memory = form("memory");
      memory.closest("details").open = true;
      memory.elements.override.focus();
    });
  const shelf = profileLibrary(part("library"),
    profile=>run("Checking profile…", ()=>loadExact(profile)), playFrom,
    (Instance,Enabled)=>rpc("favourite",{Instance,Enabled}), {
      run: task=>run("Comparing profiles…", task),
      async read({id}) {
        const {profile, mods, linked, revision} = await rpc("inspect", {Instance:id});
        return {...profile, mods, linked, revision};
      },
      identify: (Instance,Revision,IDs)=>rpc("identify", {Instance,Revision,IDs,Source:"local",Confirm:false})
    });

  function make(tag, text = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  async function rpc(operation, data = {}, progress) {
    const send = (ID, value) => call("prismTools", {ID, Players:JSON.stringify(value)});
    let result = await send(operation, data);
    while (result?.job) {
      if(result.progress) progress?.(result.progress);
      await new Promise(done => setTimeout(done, 300));
      result = await send("poll", {Job:result.job});
    }
    return result;
  }
  async function run(message, action) {
    if (busy) return;
    busy = true;
    alertLine.textContent = "";
    status.textContent = message;
    const controls = [...root.querySelectorAll("button,select,input")].filter(node => !node.disabled);
    for (const node of controls) node.disabled = true;
    try { status.textContent = await action() || ""; }
    catch (error) { status.textContent = ""; alertLine.textContent = String(error); }
    finally {
      busy = false;
      for (const node of controls) node.disabled = false;
      launch.disabled = !current || !!current.linked;
      field("instance").disabled = !field("instance").value;
      for (const control of root.querySelectorAll("form[data-form] input,form[data-form] button")) control.disabled = !!current?.locked;
      memoryFields();
    }
  }
  const megabytes = size => (size / 1048576).toFixed(1) + " MB";
  const target = () => ({Instance:current.profile.id, Revision:current.revision, Confirm:true});

  function memoryFields() {
    const fields = form("memory").elements;
    if (busy) return;
    fields.minimum.disabled = fields.maximum.disabled = !!current?.locked || !fields.override.checked;
  }
  function clearProfile() {
    current = null;
    shelf.mark(null);
    library.select(null);
    part("tools").hidden = true;
    field("summary").textContent = "";
    list("mods").replaceChildren();
    list("review").replaceChildren();
  }
  async function inspect(id) {
    clearProfile();
    if (!id) return;
    const data = await rpc("inspect", {Instance:id});
    current = data;
    const {profile, mods, linked, locked} = data;
    shelf.mark(profile.id);
    field("summary").textContent = [
      linked ? "Linked or unreadable mods prevent play. Check this instance in Prism." : "",
      locked ? locked + " Refresh when you’re ready to edit." : ""
    ].filter(Boolean).join(" · ");
    const fields = form("memory").elements;
    fields.override.checked = data.override;
    fields.minimum.value = data.minimum || 512;
    fields.maximum.value = data.maximum || 4096;
    const enabled = mods.filter(mod => mod.enabled).length;
    field("counts").textContent = enabled+" enabled · "+(mods.length-enabled)+" disabled";
    part("downloads").hidden = !profile.fabric || !!locked;
    field("search").value = "";
    part("tools").hidden = false;
    library.select({...profile, override:data.override, crashAt:data.crashAt, maximum:data.maximum,
      revision:data.revision, mods, linked},locked,renderMods);
    renderMods();
  }
  field("search").oninput = renderMods;
  function renderMods() {
    const term = field("search").value.trim().toLowerCase();
    const mods = current.mods.filter(m=>{
      const display = library.describe(m);
      return [display.name,m.file,display.version,display.detail].join(" ").toLowerCase().includes(term);
    });
    list("mods").replaceChildren(...(mods.length ? mods.map(modRow) :
      [make("p", term ? "No matches." : "No installed mods found in this instance.")]));
  }
  function modRow(mod) {
    const row = make("div", "", "row"), text = make("p");
    text.style.flex = "1 1 220px";
    text.style.minWidth = "0";
    text.style.overflowWrap = "anywhere";
    const display = library.describe(mod);
    text.append(make("strong", display.name), " " + [mod.enabled ? "Enabled" : "Disabled", display.version,
      mod.file !== display.name ? mod.file : "", megabytes(mod.size)].filter(Boolean).join(" · "));
    if (display.detail) text.append(make("small", display.detail, "prIdentity"));
    const toggle = make("button", mod.enabled ? "Turn off" : "Turn on", "nightButton");
    toggle.type = "button";
    toggle.disabled = !!current.locked;
    toggle.setAttribute("aria-label", toggle.textContent + " " + display.name);
    toggle.onclick = () => {
      if (!current || !confirm(toggle.textContent + " " + display.name + " in " + current.profile.name + "? Harbor saves a backup first.")) return;
      const id = current.profile.id;
      run("Saving a backup and changing the mod…", async () => {
        const {backup} = await rpc("toggle", {...target(), Mod:mod.id, Enabled:!mod.enabled});
        await inspect(id);
        return display.name + (mod.enabled ? " is off." : " is on.") + " Backup: " + backup + ".";
      });
    };
    row.append(text, toggle);
    return row;
  }
  async function loadProfiles(id) {
    clearProfile();
    const {profiles, skipped, favourites, libraries} = await rpc("list");
    library.choices(field("instance"),profiles,id);
    shelf.update(profiles,favourites,libraries);
    find('[data-do="getprism"]').hidden = !!profiles.length || !!libraries?.length;
    if (!profiles.length && libraries?.length) return "No editable primary profiles. Use the library above to open profiles in Prism.";
    if (!profiles.length) return "No instances yet. If Prism Launcher is new on this PC, install it, open it once and finish its setup, then close it. After that, use Find & install modpacks.";
    await inspect(field("instance").value);
    return skipped ? skipped + " unreadable or linked profiles were skipped." : "";
  }
  // The list falls back to another profile when this one has gone. Never act on that fallback.
  async function loadExact(profile) {
    const note = await loadProfiles(profile.id);
    if (current?.profile.id !== profile.id)
      throw "“" + profile.name + "” is no longer available in Prism. Check the selected profile before continuing.";
    return note;
  }
  async function playFrom(profile) {
    let ready = false;
    await run("Checking profile…", async () => {
      const note = await loadExact(profile);
      if (current.linked) throw "“" + profile.name + "” can’t be played yet. Check its linked or unreadable mods in Prism.";
      ready = true;
      return note;
    });
    if (!ready) return;
    launch.focus();
    launch.click();
  }
  async function created(result) {
    await loadProfiles(result.instance);
    return result.instance + " is ready in Prism.";
  }

  field("instance").onchange = () => run("Reading profile…", () => inspect(field("instance").value));
  find('[data-do="getprism"]').onclick = () => run("Opening the Prism Launcher download page…", async () => { await call("getPrism"); return "Continue in your browser."; });
  find('[data-do="refresh"]').onclick = () => run("Reading profiles…", () =>
    current ? loadExact(current.profile) : loadProfiles(field("instance").value));
  launch.onclick = () => {
    if (!current) { alertLine.textContent = "Choose a profile first."; return; }
    if (!confirm("Open " + current.profile.name + " in Prism? Close Prism and Minecraft first. Game Harbor backs up singleplayer worlds before opening Prism. Only continue if you trust the installed mods and launch commands.")) return;
    run("Backing up worlds and opening Prism…", async () => {
      const selection = target();
      try {await rpc("launch", selection);}
      catch (error) {
        if (!String(error).includes("Prism backup unavailable.") ||
            !confirm(String(error) + "\n\nPlay without retrying the missing backups? Game Harbor can still back up changed saves after play if Prism and Minecraft are closed now and the saves are readable.")) throw error;
        await rpc("launch", {...selection,SkipBackup:true});
      }
      return "Sent to Prism Launcher.";
    });
  };
  form("copy").onsubmit = event => {
    event.preventDefault();
    const Name = form("copy").elements.name.value.trim();
    if (!current || !confirm("Copy " + current.profile.name + " to " + Name + "?")) return;
    run("Copying enabled mods…", async () => {
      const result = await rpc("duplicate", {...target(), Name});
      form("copy").reset();
      return created(result);
    });
  };
  form("memory").elements.override.onchange = memoryFields;
  form("memory").onsubmit = event => {
    event.preventDefault();
    const fields = form("memory").elements, Override = fields.override.checked;
    const change = Override ? {Override, Minimum:Number(fields.minimum.value), Maximum:Number(fields.maximum.value)} : {Override};
    if (Override && ![change.Minimum, change.Maximum].every(Number.isInteger)) { alertLine.textContent = "Use whole numbers for memory."; return; }
    if (!current || !confirm("Change memory for " + current.profile.name + "? Harbor saves a backup first.")) return;
    const id = current.profile.id;
    run("Saving memory…", async () => {
      const {backup} = await rpc("memory", {...target(), ...change});
      await inspect(id);
      return "Memory saved. Backup: " + backup + ".";
    });
  };

  async function loadDownloads() {
    list("review").replaceChildren();
    const {files} = await rpc("downloads");
    field("download").replaceChildren(...files.map(f => new Option(f.file + " · " + megabytes(f.size), f.id)));
    return files.length ? "" : "No usable .jar files in Downloads.";
  }
  find('[data-do="downloads"]').onclick = () => run("Reading Downloads…", loadDownloads);
  part("downloads").addEventListener("toggle", () => {
    if (part("downloads").open && !field("download").options.length) run("Reading Downloads…", loadDownloads);
  });
  field("download").onchange = () => list("review").replaceChildren();
  find('[data-do="review"]').onclick = () => {
    const File = field("download").value;
    if (!current || !File) { alertLine.textContent = "Choose a file from Downloads."; return; }
    run("Checking the file…", async () => {
      list("review").replaceChildren();
      const {Instance, Revision} = target();
      reviewCard(await rpc("local", {Instance, Revision, File}), Instance);
    });
  };
  function reviewCard(plan, Instance) {
    const card = make("div", "", "panel"), row = make("form", "", "row");
    card.append(make("strong", plan.name || plan.id),
      make("p", [plan.id, plan.version, plan.side, megabytes(plan.size)].filter(Boolean).join(" · ")),
      make("p", plan.file), make("p", "SHA-512: " + plan.sha512));
    if (plan.needs.length) card.append(make("p", "Check: not found as separate mods: " + plan.needs.join(", ") + ". They may be bundled."));
    card.append(make("p", plan.message));
    const name = make("input"), add = make("button", "Create copy with this mod", "nightButton primary");
    name.maxLength = 48;
    name.required = true;
    name.placeholder = "New instance name";
    name.setAttribute("aria-label", "Name for the new profile");
    row.append(name, add);
    row.onsubmit = event => {
      event.preventDefault();
      const Name = name.value.trim();
      if (!confirm("Create " + Name + " with " + plan.file + "? Mods run as programs on this PC.")) return;
      run("Copying the profile and adding the mod…", async () => {
        // Each review can be used once, including after an error.
        list("review").replaceChildren();
        return created(await rpc("add", {Instance, Plan:plan.plan, Name, Confirm:true}));
      });
    };
    card.append(row);
    list("review").replaceChildren(card);
  }

  el("modCentre").addEventListener("close", ()=>library.reset());
  part("all").addEventListener("toggle", () => {
    if (!part("all").open) library.reset();
    if (!part("all").open || loaded || busy) return;
    loaded = true;
    run("Reading profiles…", () => loadProfiles());
  });
  memoryFields();
}
