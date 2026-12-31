// The host and the player get separate distributions of the same release.
// Selecting a pack or following a link never starts an installation.
window.harborServerPacks = Object.freeze([
  Object.freeze({id:'tekkit-2',name:'Tekkit 2',version:'1.2.6'}),
  Object.freeze({id:'hexxit-ii',name:'Hexxit II',version:'1.6.1'})
]);
window.prepareMatchingClient = async function(slug, progress=()=>{}){
  const pack=window.harborServerPacks.find(p=>p.id===slug);
  if(!pack)throw Error('Choose a supported server release.');
  const wait=()=>new Promise(resolve=>setTimeout(resolve,350));
  const run=async(Op,fields={})=>{
    const request={Op,Source:'technic',Project:pack.id,Version:pack.version,Confirm:true,...fields};
    if(typeof call==='function'){
      const send=(ID,v)=>call('prismTools',{ID,Players:JSON.stringify(v)});
      let result=await send('packhub',{pack:request});
      while(result?.job){
        if(result.progress)progress('Preparing Prism · '+result.progress);
        await wait();
        result=await send('poll',{Job:result.job});
      }
      return result;
    }
    const {job}=await api('/api/workshop',{action:'packhub',pack:request});
    if(!job)throw Error('The client installer did not start.');
    for(;;){
      await wait();
      const data=await api('/api/workshop',{action:'status',job});
      if(data.state==='done')return data.result;
      if(data.state==='failed')throw Error(data.message);
      if(data.progress)progress('Preparing Prism · '+data.progress);
    }
  };
  progress('Checking '+pack.name+' '+pack.version+' for Prism…');
  const {review:r}=await run('review');
  if(!r?.Token||r.Game!=='1.12.2'||r.Loader!=='forge'||r.LoaderVersion!=='14.23.5.2860'||r.Manual?.length||r.Optional?.length)
    throw Error('The client requirements changed. Review this release in Prism instances before hosting.');
  const {instance}=await run('install',{Token:r.Token,Target:pack.name+' '+pack.version,Options:'',Reuse:true});
  if(!instance)throw Error('Could not confirm the matching Prism profile.');
  progress('Prism is ready. Preparing the server…');
  return instance;
};

// All six sources use the same review and publish flow. Keep provider text inert.
window.harborPackHub = function(panel, request, select, play, host) {
  panel.className='ghPackHub';
  panel.innerHTML=`<summary>Find &amp; install modpacks</summary>
    <p>Install a new Minecraft Java profile on this PC. Existing profiles and worlds stay separate.</p>
    <div class="hubRow">
      <label>Source<select data-pack="source">
        <option value="modrinth">Modrinth</option><option value="curseforge">CurseForge</option>
        <option value="ftb">FTB</option><option value="technic">Technic</option>
        <option value="atlauncher">ATLauncher</option><option value="local">Local archive</option>
      </select></label>
      <label>Pack name<input type="search" maxlength="90" data-pack="query" placeholder="Search or browse"></label>
      <button type="button" class="nightButton" data-pack="search">Search</button>
    </div>
    <p data-pack="hint"></p><p data-pack="status" aria-live="polite"></p>
    <div data-pack="pairs" class="hubRow" hidden></div><div data-pack="catalog"></div><div data-pack="versions"></div><div data-pack="review"></div>`;
  const css=document.createElement('style');
  css.textContent='.ghPackHub{border:1px solid #536084;border-radius:14px;padding:14px;margin:12px 0;overflow-wrap:anywhere;min-width:0}.ghPackHub summary{cursor:pointer;font-weight:650}.ghPackHub [hidden]{display:none!important}.ghPackHub .hubRow{display:flex;flex-wrap:wrap;gap:10px;align-items:end}.ghPackHub label{display:block;min-width:0;flex:1 1 155px}.ghPackHub select,.ghPackHub input:not([type=checkbox]){display:block;width:100%;max-width:100%;box-sizing:border-box;margin:5px 0;min-width:0}.ghPackHub button{margin:5px 4px 5px 0;white-space:normal}.ghPackHub p{margin:10px 0;line-height:1.45}.ghPackHub ul{max-height:200px;overflow:auto;padding-left:22px}.ghPackHub [data-pack=status]{color:#97e5d7}.ghPackHub [data-pack=status][data-error=yes]{color:#ffbfab}.ghPackHub details{margin:8px 0}.ghPackHub strong{display:block;margin:10px 0}';
  document.head.append(css);
  const el=k=>panel.querySelector('[data-pack="'+k+'"]');
  const source=el('source'),query=el('query'),status=el('status'),catalog=el('catalog'),versions=el('versions'),review=el('review');
  const hints={
    local:'Reads ZIP and MRPACK archives in Downloads. Linked files are skipped. Manifests may need provider downloads.',
    curseforge:'Search requires an approved CurseForge key in Mod sources. Some authors require a manual download.',
    technic:'Search Technic. Automatic installs require supported Technic Solder releases. Review may download mod archives.',
    atlauncher:'Browse public ATLauncher packs. Private packs and custom installer actions are excluded.',
    ftb:'Browse Feed The Beast releases. Some packs need files supplied by their authors.',
    modrinth:'Search public Modrinth packs. Choose the exact release before downloading.'
  };
  const node=(tag,text='')=>{const n=document.createElement(tag);n.textContent=text;return n};
  const button=(title,click)=>{const n=node('button',title);n.type='button';n.className='nightButton';n.onclick=click;return n};
  const message=(text,error=false)=>{status.dataset.error=error?'yes':'no';status.textContent=text};
  let running=false, invited=null;
  const reset=()=>{
    invited=null;
    for(const b of el('pairs').children)b.hidden=false;
    catalog.replaceChildren();versions.replaceChildren();review.replaceChildren();message('');
    el('pairs').hidden=source.value!=='technic';
    el('hint').textContent=hints[source.value];el('search').textContent=source.value==='local'?'Scan Downloads':'Search';
  };
  source.onchange=()=>{query.value='';reset()};query.oninput=reset;reset();
  function choices(parent,title,items,format,choose){
    const label=node('label',title),picker=node('select');
    items.forEach((x,i)=>picker.add(new Option(format(x),String(i))));
    label.append(picker);parent.append(label);
    picker.onchange=()=>choose(items[picker.selectedIndex]);
    picker.onchange();
  }
  async function run(op,fields,done){
    if(running)return;
    running=true;
    const controls=[...panel.querySelectorAll('button,input,select')];
    controls.forEach(n=>n.disabled=true);
    const title={search:'Looking for packs…',versions:'Checking releases…',review:'Reviewing the manifest and files…',install:'Verifying and installing the pack…'}[op];
    message(title);
    try {
      const result=await request({Source:source.value,Op:op,Confirm:true,...fields},progress=>message(title+' '+progress));
      message('');await done(result);
    }catch(e){message(e.message||String(e),true)}
    finally{running=false;controls.forEach(n=>n.disabled=false)}
  }
  function list(title,rows,expanded=false){
    if(!rows?.length)return;
    const details=node('details'),ul=node('ul');
    details.open=expanded;
    ul.tabIndex=0;
    for(const row of rows)ul.append(node('li',row));
    details.append(node('summary',title+' · '+rows.length),ul);
    review.append(details);
  }
  for(const p of window.harborServerPacks){
    const reviewPack=button('Review '+p.name+' '+p.version,()=>{
      if(!invited)reset();
      else review.replaceChildren();
      run('review',{Project:p.id,Version:p.version},data=>renderPlan({ID:p.id,Name:p.name},{ID:p.version,Name:p.version},data));
    });
    reviewPack.dataset.release=p.id+'@'+p.version;
    el('pairs').append(reviewPack);
  }
  // A friend can suggest only a locally listed release. Opening its card
  // selects the Review button without making a provider request.
  window.harborShowInvitedPack=release=>{
    const choice=window.harborServerPacks.find(p=>p.id+'@'+p.version===release);
    if(!choice||running)return false;
    source.value='technic';query.value='';reset();
    invited=choice;
    panel.open=true;
    el('hint').textContent='For your invitation · Review the client files before installing. Review may download Technic archives. Change the source or search to browse other packs.';
    for(const b of el('pairs').children){
      b.hidden=b.dataset.release!==release;
      if(!b.hidden){b.focus();b.scrollIntoView({block:'center'})}
    }
    return true;
  };
  function renderPlan(item,version,data){
    const r=data.review;
    review.replaceChildren();
    review.append(node('strong',item.Name+' · '+version.Name),
      node('p',['Minecraft '+r.Game,r.Loader+' '+r.LoaderVersion,r.Files+' files',(r.Size/1048576).toFixed(1)+' MiB'+(r.Unknown?' plus '+r.Unknown+' unknown sizes':'')].join(' · ')));
    list('Review before installing',r.Warnings,true);
    const paired=source.value==='technic'&&r.Game==='1.12.2'&&r.Loader==='forge'&&r.LoaderVersion==='14.23.5.2860'&&
      window.harborServerPacks.find(p=>item.ID===p.id&&version.ID===p.version);
    if(invited&&(paired!==invited||!r.Token||r.Manual?.length||r.Optional?.length))
      throw Error('This release no longer matches the invitation. Ask the host to check the pack.');
    const setup=installed=>{
      if(invited||!paired||!host)return;
      const start=button('Set up a server',async()=>{
        start.disabled=true;
        try{await host(paired.id)}catch(e){message(e.message||String(e),true)}
        finally{start.disabled=false}
      });
      start.classList.add('primary');
      review.append(node('strong','Play with friends'),node('p',installed?'Use this release to create a separate server.':'Choose world settings next. Game Harbor will prepare both the Prism profile and the matching server. You can also install just the player profile below.'),start);
    };
    setup(false);
    if(r.Manual?.length){
      review.append(node('strong','Save required files in Downloads first. Skip any unselected optional files.'));
      for(const file of r.Manual){
        const url=file.slice(file.lastIndexOf(' — ')+3);
        const row=node('p',file+' ');
        row.append(button('Copy author link',async()=>{
          try{await navigator.clipboard.writeText(url);message('Author link copied.')}
          catch{message('Select and copy the link shown above.',true)}
        }));
        review.append(row);
      }
    }
    list('Pack contents',r.Paths);
    const optional=[];
    if(r.Optional?.length){
      const section=node('details'),items=node('ul');
      section.append(node('summary','Choose optional files · '+r.Optional.length),items);
      const mods=new Map();
      for(const [i,path] of r.Optional.entries()){
        const id=r.Choices?.[i],group=r.Groups?.[i];
        if(id && mods.has(id)){optional.push(mods.get(id));continue}
        const row=node('li'),label=node('label'),check=node('input');
        check.type='checkbox';optional.push(check);
        if(id)mods.set(id,check);
        if(group){
          check.dataset.group=group;
          check.onchange=()=>{if(check.checked)for(const other of optional)if(other!==check && other.dataset.group===group)other.checked=false};
        }
        label.append(check,' '+(group?group+' · ':'')+path);row.append(label);items.append(row);
      }
      review.append(section);
    }
    const title=node('label','New instance name'),name=node('input');
    name.maxLength=70;name.value=invited?invited.name+' '+invited.version:item.Name.replace(/[^\p{L}\p{N} ._()+!-]/gu,' ').replace(/^[^\p{L}\p{N}]+/u,'').slice(0,70).trim()||'My modpack';
    title.append(name);
    const intro=node('input');intro.type='checkbox';
    if(/^(?:1\.(?:19|[2-9]\d)|[2-9]\d)\./.test(r.Game+'.') && !r.Paths?.some(path=>path.toLowerCase()==='options.txt')){
      const pref=node('label');
      pref.append(intro,' Skip the first-run narrator introduction so server invites can connect immediately. Accessibility settings stay available in Minecraft.');
      review.append(pref);
    }
    review.append(title,node('p','Close Prism and Minecraft first. Only install packs you trust. Mods and scripts can run code on your PC.'));
    review.append(button('Install new instance',()=>{
      const target=name.value.trim();
      if(!target){name.focus();return}
      if(!confirm('Install '+item.Name+' · '+version.Name+' as “'+target+'”? This downloads the selected files. Only continue if you trust the publisher.'))return;
      run('install',{Project:item.ID,Version:version.ID,Target:target,Token:r.Token,SkipIntro:intro.checked,Options:optional.map(x=>x.checked?'1':'0').join('')},async result=>{
        review.replaceChildren(node('strong','Installed “'+target+'”'));
        if(invited){
          review.append(node('p','Return to Friends & chat → Invitations and choose Play in Prism to check this profile and join.'));
          try{await select(result.instance)}catch{message('Installed. Refresh your Prism library to see the new profile.')}
          return;
        }
        setup(true);
        try{
          await select(result.instance);
          review.append(button('Play '+target,()=>play(result.instance)));
          message('Ready in your Prism library. Sign in through Prism to play.');
        }catch{message('Installed. Refresh your library to select the new profile.')}
      });
    }));
  }
  function releases(item){
    versions.replaceChildren();review.replaceChildren();
    run('versions',{Project:item.ID},data=>{
      if(!data.versions?.length){message('No supported client releases found.');return}
      const actions=node('div');
      choices(versions,'Release',data.versions,v=>[v.Name,v.Game,v.Loader].filter(Boolean).join(' · '),v=>{
        review.replaceChildren();actions.replaceChildren(button('Review files',()=>{
          review.replaceChildren();
          run('review',{Project:item.ID,Version:v.ID},data=>renderPlan(item,v,data));
        }));
      });
      versions.append(actions);
    });
  }
  el('search').onclick=()=>{
    reset();
    run('search',{Query:query.value.trim()},data=>{
      if(!data.packs?.length){message('No matches. Try another name or source.');return}
      const info=node('div');
      choices(catalog,'Pack · '+data.packs.length+' results',data.packs,p=>p.Name+(p.Author?' · '+p.Author:''),p=>{
        versions.replaceChildren();review.replaceChildren();message('');
        info.replaceChildren(node('p',p.Description||''),button('Show releases',()=>releases(p)));
      });
      catalog.append(info);
    });
  };
  query.onkeydown=e=>{if(e.key==='Enter'){e.preventDefault();el('search').click()}};
};

// Every handoff is explicit. Prism, not the web page, chooses the import target.
window.harborPrismHandoff = function(panel, profile, send, perform) {
  panel.innerHTML = `<summary>Prism editor, resources &amp; advanced imports</summary>
    <p>Use Prism Launcher 12 on this PC. Finish changes there, then return here and refresh your library.</p>
    <label>What do you want to do?
      <select data-h="kind">
        <option value="editor">Edit this instance in Prism</option>
        <option value="assets">Download resource packs, shaders or data packs</option>
        <option value="catalog">Browse ATLauncher, FTB or Technic</option>
        <option value="local">Import a file from Downloads</option>
        <option value="modrinth">Import a Modrinth pack</option>
        <option value="curseforge">Import a CurseForge release</option>
      </select>
    </label>
    <p data-h="help"></p>
    <div data-h="assets" hidden style="overflow-wrap:anywhere">
      <p>Search sends your query, content type and Minecraft version to Modrinth. Files up to 128 MiB can be saved after review. Check extra requirements in Prism.</p>
      <select data-h="assetType" aria-label="Content type"><option value="resourcepack">Resource packs</option><option value="shader">Shaders</option><option value="datapack">Data packs</option></select>
      <input data-h="query" type="search" maxlength="100" placeholder="Search by name" aria-label="Resource search">
      <button type="button" class="nightButton" data-h="lookup">Search Modrinth</button>
      <div data-h="review" aria-live="polite"></div><div data-h="hits"></div>
    </div>
    <div data-h="local" hidden><button type="button" data-h="scan" class="nightButton">Refresh Downloads</button>
      <label>File <select data-h="files" style="max-width:100%"></select></label></div>
    <label data-h="slugBox" hidden>Modrinth pack slug <input data-h="slug" maxlength="64" placeholder="fabulously-optimized"></label>
    <div data-h="cf" hidden><label>Project ID <input data-h="project" maxlength="9" inputmode="numeric"></label>
      <label>File ID <input data-h="release" maxlength="9" inputmode="numeric"></label></div>
    <button type="button" class="nightButton" data-h="go">Open in Prism</button>`;
  const el = key => panel.querySelector('[data-h="'+key+'"]');
  const prompts = {
    editor:'Manage versions, Java, mods, notes and advanced settings in the selected instance.',
    assets:'In the editor, select Resource Packs, Shader Packs or Data Packs, then Download. Check compatibility before installing.',
    catalog:'In Prism, choose Add Instance, then ATLauncher, FTB, FTB App import or Technic. Available providers depend on your Prism build.',
    local:'Choose a trusted ZIP, MRPACK or JAR from the newest 100 eligible files up to 512 MiB. Check the target in Prism. For data packs, use the editor instead.',
    modrinth:'Enter the last part of the Modrinth modpack page address. Prism will contact Modrinth.',
    curseforge:'Use the numeric project and file IDs from CurseForge. Requires a Prism build with CurseForge access.'
  };
  function select() {
    const key = el('kind').value;
    el('help').textContent = prompts[key];
    el('assets').hidden = key !== 'assets';
    el('local').hidden = key !== 'local';
    el('slugBox').hidden = key !== 'modrinth';
    el('cf').hidden = key !== 'curseforge';
    el('go').textContent = key==='catalog'?'Open Prism Launcher':['editor','assets'].includes(key)?'Open in Prism':'Review import in Prism';
  }
  el('kind').onchange = select;
  select();
  const open = (data, label, importing=false) => {
    if (!confirm(label+' on this PC?'+(importing?' Only import files you trust. Mods can run code on your PC. Review the destination in Prism.':''))) return;
    return perform(async()=>{
      await send('handoff',{...data,confirm:true});
      return 'Request sent to Prism. Finish there, then refresh your library.';
    });
  };
  window.harborOpenPrismEditor = (instance,ref) => {
    if (ref) return open({ref},'Open this library profile in Prism');
    const p=profile();
    if (!p || p.id!==instance) return perform(()=>{throw Error('Choose an instance first.');});
    return open({instance},'Open the Prism editor for '+p.name);
  };
  el('scan').onclick=()=>perform(async()=>{
    const list=el('files');
    list.replaceChildren();
    const {files}=await send('imports',{});
    for(const row of files) list.add(new Option(row.file+' · '+(row.size/1048576).toFixed(1)+' MiB',row.id));
    return files.length?'Choose a file to review in Prism.':'No eligible files found in Downloads.';
  });
  const hits=el('hits'), review=el('review');
  let searchID=0;
  const clearAssets=()=>{searchID++;hits.replaceChildren();review.replaceChildren();};
  el('assetType').onchange=clearAssets;
  el('query').oninput=clearAssets;
  const button=(label,handler)=>{
    const b=document.createElement('button');
    b.type='button';b.className='nightButton';b.textContent=label;b.onclick=handler;
    return b;
  };
  el('lookup').onclick=()=>perform(async()=>{
    clearAssets();
    const p=profile(), id=searchID;
    if(!p?.minecraft)throw Error('Select an instance with a Minecraft version.');
    const fresh=()=>id===searchID && profile()?.id===p.id && profile()?.minecraft===p.minecraft;
    const section=el('assetType').value,base={game:p.minecraft,section,confirm:true};
    const result=await send('assetsearch',{...base,name:el('query').value});
    if(!fresh())return '';
    hits.textContent='Minecraft '+p.minecraft+' · '+result.hits.length+' results';
    for(const item of result.hits){
      const data={...base,project:item.project};
      const check=()=>{if(!fresh()){clearAssets();throw Error('Profile changed. Search again.');}};
      const row=document.createElement('p');
      row.textContent=item.title+' by '+item.author+' ';
      row.append(button('Review ZIP',()=>perform(async()=>{
        check();review.replaceChildren();
        const meta=await send('assetreview',data);
        check();
        review.textContent=item.title+' · '+meta.file+' · '+(meta.size/1048576).toFixed(2)+' MiB · '+meta.loaders.join(', ')+' · SHA-512 '+meta.sha.slice(0,12)+'… ';
        review.append(button('Save to Downloads',()=>perform(async()=>{
          check();
          if(!confirm('Download '+meta.file+' from Modrinth? Check dependencies and trust the author before installing.'))return '';
          const saved=await send('assetsave',{...data,release:meta.version,plan:meta.sha});
          review.textContent='Verified and saved '+saved.saved+'. '+(section==='datapack'?'Use Data Packs in Prism to add the ZIP.':'Choose Import a file from Downloads above and refresh the file list.');
          return 'Download complete. No instance files changed.';
        })));
        return 'Check loader and mod requirements before use.';
      })));
      hits.append(row);
    }
    return 'Select a project to check its latest stable ZIP.';
  });
  el('go').onclick=()=>{
    const key=el('kind').value;
    if(key==='catalog') return open({section:'catalog'},'Open Prism Launcher');
    if(key==='local'){
      const list=el('files');
      if(!list.value) return perform(()=>{throw Error('Refresh Downloads and choose a file.');});
      return open({file:list.value},'Import '+list.selectedOptions[0].textContent,true);
    }
    if(key==='modrinth'){
      const slug=el('slug').value.trim();
      return open({slug},'Review Modrinth pack '+slug,true);
    }
    if(key==='curseforge'){
      const project=el('project').value.trim(),release=el('release').value.trim();
      return open({project,release},'Review CurseForge project '+project+', file '+release,true);
    }
    return window.harborOpenPrismEditor(profile()?.id);
  };
};

// Show direct edges once per parent, including cycles and shared libraries.
// Both storefronts and the update panel receive the same read-only plan data.
window.harborDependencies = function(container, plan) {
  if (!plan.dependencies?.length) return;
  const add = (parent,tag,text='') => {
    const el = document.createElement(tag);
    el.textContent = text;
    parent.append(el);
    return el;
  };
  const groups = new Map();
  for (const link of plan.dependencies) {
    if (!groups.has(link.parent)) groups.set(link.parent,[]);
    groups.get(link.parent).push(link);
  }
  const panel = add(container,'details');
  panel.className = 'prDependencies';
  panel.open = plan.dependencies.length <= 8;
  const pins = plan.dependencies.filter(link=>link.pin).length;
  add(panel,'summary','Required mods · '+plan.dependencies.length+(plan.dependencies.length===300?' shown':'')+
    (pins?' · '+pins+' exact '+(pins===1?'version':'versions'):''));
  add(panel,'small','These requirements come from the selected releases and their dependencies. Other conflicts may still occur.'+
    (plan.dependencies.length===300?' Only the first 300 links are shown.':''));
  for (const [parent,edges] of groups) {
    add(panel,'strong',parent+' requires');
    const list = add(panel,'ul');
    for (const link of edges) {
      const target = add(list,'li',link.target);
      if (link.kept) add(target,'span','Already installed');
      if (link.pin) add(target,'span','Pinned to '+link.pin);
    }
  }
};

// Pack comparison and loader checks are read-only. Prism makes every change, in a copy.
window.harborPackReview = function(box, call, showCopy) {
  const node = (tag, text='', cls='') => {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = cls;
    if (tag === 'button') el.type = 'button';
    return el;
  };
  document.head.append(node('style', `
    .prPack{margin:10px 0;padding:12px 14px;background:#181d36;border:1px solid #464d70;border-radius:12px;overflow-wrap:anywhere;line-height:1.45}
    .prPack summary{cursor:pointer;font-weight:600;color:#cbbcff}
    .prPack p,.prPack small,.prPack select{display:block;margin:8px 0;max-width:100%}
    .prPack button{margin:8px 8px 0 0;min-height:42px;white-space:normal}
    .prPack ul{max-height:220px;overflow:auto;margin:6px 0;padding-left:22px}
    .prPack ol{padding-left:22px;margin:8px 0}
    .prPack [role=status]{color:#99ead3}
    .prPack [role=alert]{color:#ffcca9}`));
  const root = node('details','','prPack'), said = node('p'), wrong = node('p');
  const look = node('button','Check for a newer pack version','nightButton');
  const check = node('button','Check mod loaders','nightButton');
  const result = node('div'), returned = node('div'), steps = node('div');
  said.setAttribute('role','status');
  wrong.setAttribute('role','alert');
  root.append(node('summary','Pack version and mod loader'),returned,look,check,
    node('small','Pack checks send the pack and version IDs to Modrinth. Comparing downloads both pack files, then deletes them. Loader checks stay on this PC.'),
    said,wrong,result,steps);
  box.after(root);

  const names = {fabric:'Fabric',quilt:'Quilt',forge:'Forge',neoforge:'NeoForge'};
  const opened = new Map();  // Files present when a profile was last opened in Prism.
  let profile, locked, family = '', turn = 0;
  const plural = (n,word) => n+' '+word+(n===1 ? '' : 's');
  const request = extra => ({instance:profile.id,revision:profile.inventoryRevision || profile.revision,...extra});
  const files = () => profile.mods.filter(m=>m.enabled).map(m=>m.file).sort();

  function group(parent, title, rows, total=rows.length) {
    if (!total) return;
    const detail = node('details'), list = node('ul');
    list.tabIndex = 0;
    list.setAttribute('aria-label',title);
    list.append(...rows.map(row=>node('li',typeof row === 'string' ? row :
      row.from === row.to ? row.from : row.from+' → '+row.to)));
    detail.append(node('summary',title+' · '+total),list);
    if (total > rows.length) detail.append(node('small','Showing the first '+rows.length+'.'));
    parent.append(detail);
  }

  // Name the open profile on the button, since Prism edits it in place.
  function guide(parent, title, lines) {
    const list = node('ol');
    parent.append(node('strong',title),list);
    list.append(...lines.map(line=>node('li',line)));
    if (showCopy && !locked) {
      const copy = node('button','Make a test copy','nightButton');
      copy.onclick = showCopy;
      parent.append(copy);
    }
    if (typeof window.harborOpenPrismEditor === 'function') {
      const open = node('button','Open “'+profile.name+'” in Prism','nightButton');
      open.onclick = async()=>{
        const mine = turn;
        opened.set(profile.id,files());
        wrong.textContent = '';
        try { await window.harborOpenPrismEditor(profile.id); }
        catch (error) { if (mine === turn) wrong.textContent = error.message || String(error); }
      };
      parent.append(open);
    }
  }

  async function ask(message, action, extra, show) {
    const mine = ++turn;
    look.disabled = check.disabled = true;
    result.replaceChildren();
    wrong.textContent = '';
    said.textContent = message;
    try {
      const data = await call(action,request(extra));
      if (mine === turn) show(data);
    } catch (error) {
      if (mine !== turn) return;
      said.textContent = '';
      wrong.textContent = error.message || String(error);
    } finally {
      if (mine === turn) look.disabled = check.disabled = false;
    }
  }

  function showVersions(data) {
    const title = data.title || 'This pack';
    said.textContent = title+' '+data.number+(data.versions.length ? ' · '+plural(data.versions.length,'newer version')+' shown' :
      ' · No newer version for '+names[family]+' on the same release channel.');
    if (!data.versions.length) return;
    const picker = node('select'), compare = node('button','Compare this version','nightButton');
    picker.setAttribute('aria-label','Newer pack version');
    for (const v of data.versions) picker.add(new Option([v.number,v.type === 'release' ? '' : v.type,
      'Minecraft '+v.minecraft.join(', '),(v.size/1048576).toFixed(1)+' MB'].filter(Boolean).join(' · '),v.version));
    compare.onclick = ()=>ask('Downloading and checking both pack versions…','packcompare',
      {target:picker.value,confirm:true},showComparison);
    result.append(picker,compare);
  }

  function showComparison(data) {
    const [from,to] = data.number, pair = ([a,b]) => a === b ? a+' (unchanged)' : a+' → '+b;
    said.textContent = (data.title || 'Pack')+' '+from+' → '+to;
    result.append(node('p','Minecraft '+pair(data.minecraft)+' · '+names[family]+' '+pair(data.loader)));
    if (data.minecraft[0] !== data.minecraft[1]) result.append(node('p','The Minecraft version changes. Never open your only copy of a world in the new version.'));
    if (data.edited) result.append(node('p','This profile’s Minecraft or loader version was changed after installing the pack.'));
    const show = (title,rows) => group(result,title,rows.items,rows.total);
    show('Mods updated',data.mods.changed);
    show('Mods added',data.mods.added);
    show('Mods removed',data.mods.removed);
    show('Config and other files changed',data.files.changed);
    show('Config and other files added',data.files.added);
    show('Config and other files removed',data.files.removed);
    show('Your added mods',data.local.added);
    show('Mods you changed',data.local.changed);
    show('Mods you turned off',data.local.off);
    show('Pack mods you removed or replaced',data.local.missing);
    if (Object.values(data.local).some(rows=>rows.total)) result.append(node('p','Prism may not keep your own mod changes. Check them again after updating the copy.'));
    result.append(node('p','Config edits you made aren’t compared.'));
    guide(result,'Update a copy in Prism',[
      'Make a test copy. Harbor’s copy leaves worlds and settings in the original.',
      'Select the copy here, then open it in Prism. Don’t update the original.',
      'Open the Modrinth pack page, choose '+to+' and update the pack.',
      'Close Prism, refresh here, then check mod loaders before playing.',
      'To go back, play the original. It still has '+from+'.']);
  }

  function showLoaders(data) {
    said.textContent = !data.checked ? 'No enabled mods to check.' : data.wrong.length ?
      plural(data.wrong.length,'mod')+' may not load on '+names[family]+'.' :
      'No loader mismatch found in '+plural(data.checked,'enabled mod')+'.';
    group(result,'Made for another loader',data.wrong.map(m=>m.file+' · '+m.loaders.join(', ')));
    group(result,'Loader not confirmed',data.unknown);
    if (data.linked) result.append(node('p',plural(data.linked,'linked or unreadable file')+' left out.'));
    if (data.checked) result.append(node('p','This reads each mod’s own label. It doesn’t check versions or dependencies, and a compatibility mod can load other loaders’ mods.'));
  }

  look.onclick = ()=>ask('Checking Modrinth…','packversions',{confirm:true},showVersions);
  check.onclick = ()=>ask('Reading mod labels…','loadercheck',{},showLoaders);

  return {select(p, lock) {
    ++turn;
    profile = p;
    locked = lock;
    family = (/^(neoforge|fabric|quilt|forge)/i.exec(p.loader || '')?.[1] || '').toLowerCase();
    root.hidden = !family;
    look.disabled = check.disabled = false;
    said.textContent = wrong.textContent = '';
    for (const part of [result,returned,steps]) part.replaceChildren();
    if (!family) return;
    const before = opened.get(p.id);
    if (before) {
      const now = files(), added = now.filter(f=>!before.includes(f)), gone = before.filter(f=>!now.includes(f));
      if (added.length || gone.length) {
        returned.append(node('strong','Changed since you opened Prism'));
        group(returned,'Enabled or added',added);
        group(returned,'Turned off or removed',gone);
      }
    }
    if (family !== 'fabric') guide(steps,'Add '+names[family]+' mods with Prism',[
      'Make a test copy, then select it here.',
      'Open the copy in Prism, then choose Mods and Download mods.',
      'Keep the filters on '+names[family]+' and Minecraft '+p.minecraft+'. Review the required dependencies.',
      'Close Prism, refresh here, then check mod loaders before playing.']);
  }};
};

// Shared by the local workshop and the Windows dashboard. File IDs stay opaque.
window.harborPrism = function(header, panels, mods, play, call, write, showCopy, showMemory) {
  const node = (tag, text='', cls='') => {
    const el = document.createElement(tag);
    el.textContent = text;
    el.className = cls;
    if (tag === 'button') el.type = 'button';
    return el;
  };
  document.head.append(node('style', `
    .prDetective{padding:16px;border:1px solid #474d74;background:#20243e;border-radius:14px;line-height:1.5}
    .prDetective p{margin:4px 0 12px;color:#d9ddf1}
    .prDetective .prCheckActions{display:flex;gap:8px;flex-wrap:wrap;margin-bottom:12px}
    .prDetective button{min-height:42px;white-space:normal}
    .prDetective .prCheckActions:first-of-type button:first-child{background:#514382;color:white;border:1px solid #baa6f2}
    .prDetective hr{border:0;border-top:1px solid #474d74;margin:16px 0}
    .prDetective summary{cursor:pointer;color:#cbbcff}
    .prDetective textarea{display:block;width:100%;box-sizing:border-box;margin:8px 0}
    .prEvidence strong{color:#ffd295}
    .prIsolation .prRows{margin:8px 0 12px;max-height:220px;list-style:none;background:#181d36;border-radius:10px}
    .prIsolation label,.prIsolation li{display:flex;gap:10px;align-items:center;padding:9px;margin:0;cursor:pointer}
    .prIsolation li{cursor:auto}
    .prIsolation input[type=checkbox]{width:20px;height:20px;min-height:0;flex:none;margin:0}
    .prIsolation bdi{min-width:0;overflow-wrap:anywhere}
    .prClient{margin-top:8px;font-size:.92rem;line-height:1.5}
    .prClient summary{cursor:pointer;color:#cbbcff}
    .prClient p,.prLive p{margin:5px 0}
    .prClient .prWarning{color:#ffd295}
    .prLive ol{max-height:11em;overflow:auto;background:#181d36;padding-block:8px;border-radius:8px}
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
    .prDependencies{margin:10px 0;padding:12px 14px;background:#181d36;border:1px solid #464d70;border-radius:12px;overflow-wrap:anywhere}
    .prDependencies summary{cursor:pointer;font-weight:600;color:#cbbcff}
    .prDependencies small,.prDependencies strong{display:block;margin-top:8px}
    .prDependencies ul{list-style:none;margin:0 0 0 7px;padding:0;border-left:1px solid #777baf}
    .prDependencies li{padding:6px 0 0 16px;position:relative;font-size:.9rem}
    .prDependencies li:before{content:"";position:absolute;left:0;top:1em;width:10px;border-top:1px solid #777baf}
    .prDependencies li span{display:inline-block;max-width:100%;margin-left:6px;color:#99ead3;font-size:.85rem}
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
  const labels = {mods:'Mods', resources:'Resource packs', shaders:'Shaders', worlds:'Worlds', screenshots:'Screenshots', detective:'Crash Detective'};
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
  const packs = window.harborPackReview(box,call,showCopy);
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
    const locks = rows.filter(row=>row.state==='locked');
    if (locks.length) {
      const detail = node('details');
      detail.append(node('summary','Versions locked in Prism'));
      for (const row of locks) {
        const mod = profile.mods.find(m=>m.id===row.id);
        detail.append(node('small',mod.file+' · '+(row.number || mod.version || 'Current version')+' stays installed'));
      }
      list.append(detail);
      list.hidden = false;
    }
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
      next.replaceChildren(node('p','This profile can only be checked here. Update these mods in Prism.'));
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
    window.harborDependencies(next,plan);
    const size = plan.mods.reduce((n,m)=>n+m.size,0);
    for (const m of plan.mods) {
      next.append(node('p',(m.old ? 'Replace '+m.old+' with ' : 'Add ')+m.file+
        (m.type && m.type!=='release' ? ' · '+m.type : '')+
        (m.why ? ' · '+m.why : '')+(m.manual ? ' · Separate download required' : '')));
    }
    next.append(node('p',(size/1048576).toFixed(1)+' MB to download. '+plan.message));
    if (!plan.plan) return;
    const choices = {};
    for (const section of ['resources','shaders']) {
      const group = plan.packs?.[section];
      if (!group) continue;
      const title = section==='resources' ? 'Resource packs' : 'Shader packs';
      if (group.unavailable) {
        next.append(node('small',title+' unavailable. Check folder access and limits of 512 ZIPs and 1 GiB per folder.'));
        continue;
      }
      if (group.count) {
        const line = node('label','','prRow'), tick = node('input'), text = node('div');
        tick.type = 'checkbox';
        tick.checked = false;
        choices[section] = tick;
        const amount = group.size < 104858 ? '<0.1' : (group.size/1048576).toFixed(1);
        text.append(node('strong','Copy '+title.toLowerCase()),node('small',plural(group.count,'ZIP')+' · '+amount+' MiB'));
        line.append(tick,text);
        next.append(line);
      }
      if (group.skipped) next.append(node('small',title+' · '+plural(group.skipped,'hidden or unsupported ZIP')+' left out.'));
    }
    if (Object.keys(choices).length) next.append(node('small','Only visible ZIPs up to 256 MiB each. Unpacked folders stay in the original.'));
    if (plan.memory) {
      const line = node('label','','prRow'), tick = node('input'), text = node('div');
      tick.type = 'checkbox';
      choices.copyMemory = tick;
      text.append(node('strong','Copy custom memory limits'),node('small',plan.memory.minimum+'–'+plan.memory.maximum+' MiB · Leave unchecked to use Prism defaults.'));
      line.append(tick,text);
      next.append(line);
    }
    const label = node('label','Name of the updated copy'), name = node('input');
    name.type = 'text';
    name.maxLength = 48;
    name.value = (profile.name.replace(/[^A-Za-z0-9 _+-]/g,'').replace(/^[^A-Za-z0-9]+/,'').slice(0,40).trim() || 'Instance')+' updated';
    label.append(name);
    const make = node('button','Make updated copy','nightButton');
    const instance = profile.id, turn = round;
    make.onclick = ()=>write(async()=>{
      clear();  // The approval works once. After a failure, review again.
      const selection = {};
      for (const [section,tick] of Object.entries(choices)) if (tick.checked) selection[section] = true;
      const result = await call('updatecopy',{instance,plan:plan.plan,name:name.value,confirm:true,...selection});
      const packs = result.copiedPacks ? ' Copied '+plural(result.copiedPacks,'pack')+'.' : '';
      const left = result.skipped ? ' '+plural(result.skipped,'settings item')+
        ' stayed behind, such as links or very large files.' : '';
      const done = 'Made “'+result.instance+'”.'+packs+left+' The original is unchanged. Refresh to open it.';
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
    const described = remaining().filter(m=>identities.get(m.id)?.descriptors?.length).length;
    const onlineChecks = [...checked].filter(k=>k!=='local').map(k=>providers[k]);
    progress.textContent = identities.size ? count+' of '+total+' matched. '+
      (described ? described+' with unverified JAR metadata. ' : '')+
      (skipped ? skipped+' skipped. ' : '')+(checked.has('local') && left ? left+' need review. ' : '')+
      (onlineChecks.length ? 'Checked '+onlineChecks.join(' and ')+'.' : '') : '';
    privacy.textContent = online ?
      'Online checks send only unmatched files’ SHA-512 hashes to Modrinth or fingerprints to CurseForge. No names, paths or JARs.'+
        (keyed ? '' : ' CurseForge requires your approved API key.') :
      onlineChecks.length ? 'Checks are read-only. No files were changed.' :
      'Reads local Prism records and metadata inside enabled and disabled JARs. No uploads or file changes.';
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
    if (m.state !== 'matched') {
      // Keep the real filename on the row and on any action buttons.
      const labels = (m.descriptors || []).map(d=>[d.loader,d.name,d.version,
        d.name===d.modId ? '' : '('+d.modId+')'].filter(Boolean).join(' '));
      const hint = labels.length ? 'Unverified JAR metadata · '+labels.join(' · ')+' · ' : '';
      return {name:mod.file,version:'',detail:hint+notes[m.state]};
    }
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
          const previous = identities.get(id);
          if (previous?.state === 'ambiguous' && next.state !== 'matched') continue;
          if (previous?.descriptors && next.state !== 'matched') next.descriptors = previous.descriptors;
          identities.set(id,next);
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

  // Keep the report vocabulary local. Never interpolate paths, logs or profile names.
  const causes = {
    archive:['Damaged or incomplete archive','Check the file named in the local log. Reinstall the matching pack release in a fresh profile. For a mod, get the same version from its author and verify it before replacing anything.'],
    lock:['File or world already in use','Close other game and server sessions using this save. Wait for saving to finish before retrying. Never delete a lock while a session is running.'],
    config:['Configuration or JSON error','Check which file the log names. Test the pack with default settings in a copy. Restore settings one file at a time and keep the originals.'],
    arguments:['Invalid Java startup settings','Check custom JVM arguments and make sure minimum memory does not exceed maximum memory. In a test copy, try Prism defaults before adding arguments back individually.'],
    registry:['Registry or data pack load failed','Back up the world. Match the last working game, loader, mods and data packs before opening a separate copy. Removing entries can permanently change a save.'],
    java:['Java version mismatch','Check the Java version required by this Minecraft release and loader. Test the correct runtime in a copy.'],
    heap:['Java heap exhausted','Check the instance memory limit and available RAM. Try a test instance with a lighter mod set.'],
    reserve:['Java could not reserve memory','Check for an excessive memory limit or a 32-bit Java runtime before raising the limit.'],
    threads:['Native thread creation failed','Check system memory and process limits. Increasing the Java heap can leave less memory for threads.'],
    memory:['Memory allocation failed','Check available system memory and close unused applications before retrying.'],
    vram:['Graphics memory exhausted','Try a copy without shaders or high-resolution resource packs.'],
    dependencies:['Required mod missing or incompatible','Review the required dependencies for this loader and Minecraft version in a separate copy.'],
    duplicate:['Duplicate mods','Check enabled files for multiple versions of one mod. Disable the extra version in a copy.'],
    conflict:['Mod compatibility problem','Compare enabled mods with the working setup. Test one change at a time in a copy.'],
    vintagefix:['VintageFix failed to assemble textures','In a separate installation of the same pack, back up config/vintagefix.properties. Try setting mixin.textures and mixin.dynamic_resources to false, then relaunch. Restore the backup if this does not help.'],
    graphics:['Graphics initialization or device failure','Check the graphics driver and try a separate instance without shaders or overlays.'],
    disk:['Storage full','Check free space on the game and temporary drives before retrying. Keep your saves and backups.'],
    access:['File access failed','Close other copies of the game and check write access to the instance folder.'],
    launch:['Game startup failed','Check the selected Java runtime and verify the game files in Prism.'],
    native:['Native crash','Check for a recent runtime or graphics driver change. Try a separate profile without overlays.']
  };
  const sources = {report:'Crash report', log:'Game log', jvm:'Java error log', launcher:'Launcher log'};
  const settings = {java:'Java',memory:'Memory',mods:'Enabled mods',loader:'Loader',minecraft:'Minecraft'};
  const outcomes = {
    'no-log':'No recent launch evidence. Start a watch before playing, then check again after the game closes.',
    unchanged:'No new log entries found. Finish the watched launch before checking again.',
    success:'The latest recorded exit was clean. This alone cannot confirm you reached gameplay.',
    interrupted:'The run was interrupted. A forced stop alone cannot establish a crash.',
    unknown:'No clear cause found. Compare settings or watch a fresh launch.',
    found:'Possible causes'
  };
  const detective = node('section','','prDetective');
  detective.hidden = true;
  detective.setAttribute('aria-label','Crash Detective');
  panels.append(detective);
  // Stable release recommendations. Prism chooses the actual runtime at launch.
  function javaBaseline(game) {
    if (/^26\.(?:1(?:\.[12])?|[23]|4(?:\.1)?)$/.test(game)) return 25;
    if (/^1\.(?:21(?:\.(?:[1-9]|1[01]))?|20\.[56])$/.test(game)) return 21;
    if (/^1\.(?:17(?:\.1)?|18(?:\.[12])?|19(?:\.[1-4])?|20(?:\.[1-4])?)$/.test(game)) return 17;
    const older = /^1\.(8|9|1[0-6])(?:\.([1-9]))?$/.exec(game);
    const lastPatch = {8:9,9:4,10:2,11:2,12:2,13:2,14:4,15:2,16:5};
    if (older && Number(older[2] || 0)<=lastPatch[older[1]]) return 8;
    return 0;
  }

  function clientCheck(p) {
    const panel = node('details','','prClient'), output = node('div');
    const target = javaBaseline(p.minecraft);
    panel.append(node('summary','Client Java · '+(target ? 'Recommended '+target : 'Requirement unknown')),output);
    output.setAttribute('aria-live','polite');
    panel.ontoggle = async()=>{
      if (!panel.open) return;
      output.textContent = 'Reading Prism settings…';
      try {
        const data = await call('clientruntime',{instance:p.id});
        if (!panel.isConnected) return;
        const source = flag=>flag ? 'Instance override' : 'Prism defaults';
        output.replaceChildren(node('p',source(data.override)+' · Last recorded Java '+(data.major || 'unknown')+
          ' · '+(data.bits ? data.bits+'-bit' : 'Architecture unknown')),
          node('p',source(data.memoryOverride)+' · Heap '+(data.minimum || '?')+'–'+(data.maximum || '?')+' MiB'));
        const warn = text=>output.append(node('p',text,'prWarning'));
        if (data.major && target && data.major !== target) warn('Recorded Java differs from the game recommendation. Check your loader and mods.');
        if (data.bits===32 && data.maximum>=2048) warn('This heap may be too large for 32-bit Java.');
        if (data.maximum && data.minimum>data.maximum) warn('Minimum memory exceeds the maximum.');
        if (data.heapFlags) warn('Custom JVM arguments may override memory settings.');
        if (data.hooks) warn('Custom launch commands are configured. Review them in Prism before playing.');
        if (data.automatic || data.pinned) output.append(node('p','Automatic selection or a pinned version may change the launch runtime.'));
        output.append(node('p','These settings can be stale. Use the Java test in Prism to verify the client. No commands were run.'));
      } catch { output.textContent = 'Java settings unknown. Check the instance in Prism.'; }
    };
    return panel;
  }

  function livePanel(current,turn) {
    const panel = node('details','','prLive'), output = node('div'), state = node('p');
    panel.append(node('summary','Live log events'),node('p','Last 24 recognized events per file, in file order. Checks the last 256 KiB every five seconds while open. Chat and raw lines stay out of this view.'),output,state);
    const exits = {success:'Clean exit',failed:'Failed exit',interrupted:'Interrupted exit'};
    let timer, generation = 0;
    const active = run=>run===generation && turn===ticket && panel.open && panel.isConnected;
    async function refresh(run) {
      if (!active(run)) return;
      if (document.hidden || !panel.getClientRects().length) {
        state.textContent = 'Paused while hidden.';
        timer = setTimeout(()=>refresh(run),5000);
        return;
      }
      try {
        const data = await call('liveevents',{instance:current});
        if (!active(run)) return;
        output.replaceChildren();
        for (const log of data.logs) {
          if (!['log','launcher'].includes(log.source)) continue;
          output.append(node('strong',sources[log.source]+' · '+when(log.modified)));
          const list = node('ol');
          for (const code of log.events || []) {
            if (Object.hasOwn(causes,code)) list.append(node('li',causes[code][0]));
            else if (Object.hasOwn(exits,code)) list.append(node('li',exits[code]));
          }
          if (list.children.length) {
            list.tabIndex = 0;
            output.append(list);
            list.scrollTop = list.scrollHeight;
          } else output.append(node('p','No recognized events.'));
        }
        state.textContent = (data.logs.length ? '' : 'No readable log entries. ')+
          (data.skipped ? 'Some files could not be read. ' : '')+'Checked '+new Date().toLocaleTimeString();
      } catch {
        if (!active(run)) return;
        state.textContent = 'Couldn’t refresh the logs. Retrying…';
      }
      timer = setTimeout(()=>refresh(run),5000);
    }
    panel.ontoggle = ()=>{
      clearTimeout(timer);
      generation++;
      if (panel.open) {
        state.textContent = 'Checking local logs…';
        refresh(generation);
      }
    };
    return panel;
  }

  // Keep the guide across log checks, but discard it whenever the host rereads a profile.
  let isolation;
  function isolationGuide() {
    const panel = node('details','','prIsolation');
    const enabled = profile.mods.filter(m=>m.enabled).sort((a,b)=>a.file<b.file ? -1 : a.file>b.file ? 1 : 0);
    const files = enabled.map(m=>m.file);
    panel.append(node('summary','Isolate a mod · '+files.length+' enabled'));
    if (profile.linked || !files.length) {
      panel.append(node('p',profile.linked ? 'Check linked or unreadable mods in Prism and refresh before testing.' :
        'There are no enabled mods to test. Check the launch report for other causes.'));
      return panel;
    }

    const setup = node('div'), test = node('div'), title = node('strong'), body = node('div');
    const choices = node('div','','prRows'), start = node('button','My copy has the same crash','nightButton');
    const selection = node('div','','prCheckActions'), buttons = node('div','','prCheckActions'), steps = [];
    title.tabIndex = -1;
    title.style.display = 'block';
    panel.append(setup,test);
    test.hidden = true;
    test.append(title,body,buttons);
    function action(parent,label,run) {
      const button = node('button',label,'nightButton');
      button.onclick = run;
      parent.append(button);
    }
    setup.append(node('p','Make a disposable copy first. Launch the copy unchanged to reproduce the crash. Never open a saved world during testing.'));
    if (showCopy && !locked) action(setup,'Review a test copy',showCopy);
    setup.append(node('p','Reselect the original here after making the copy. Change only the copy in Prism Launcher. The guide never changes files. Refreshing or switching profiles clears your progress.'),
      node('strong','Which mods should we test?'),
      node('p','Uncheck required libraries and anything you want to keep on. We’ll test one group at a time.'),selection,choices,start);
    choices.setAttribute('role','group');
    choices.setAttribute('aria-label','Enabled files to test');
    const inputs = files.map(file=>{
      const line = node('label'), input = node('input');
      input.type = 'checkbox';
      input.checked = true;
      line.append(input,node('bdi',file));
      choices.append(line);
      return input;
    });
    let checking = false;
    choices.onchange = ()=>{ start.disabled = checking || !inputs.some(input=>input.checked); };
    for (const [label,selected] of [['Select all',true],['Clear selection',false]]) {
      action(selection,label,()=>{
        for (const input of inputs) if (!input.disabled) input.checked = selected;
        choices.onchange();
      });
    }
    if (profile.fabric || /^fabric(?: |$)/i.test(profile.loader)) {
      const info = node('p');
      info.setAttribute('role','status');
      setup.insertBefore(info,choices);
      const current = profile;
      action(selection,'Keep required libraries on',async()=>{
        if (checking) return;
        checking = true;
        choices.onchange();
        info.textContent = 'Reading local Fabric metadata…';
        try {
          const declarations = new Map();
          for (let i=0;i<enabled.length;i+=50) {
            const ids = enabled.slice(i,i+50).map(m=>m.id);
            const result = await call('identify',{instance:current.id,revision:current.inventoryRevision || current.revision,
              source:'isolation',ids,confirm:false});
            if (current !== profile || panel !== isolation) return;
            const seen = new Set(result.matches.map(row=>row.id));
            if (seen.size!==ids.length || ids.some(id=>!seen.has(id))) throw Error('Profile changed.');
            for (const row of result.matches) if (row.fabric) declarations.set(row.id,row.fabric);
          }
          const required = new Set();
          for (const meta of declarations.values()) for (const id of meta.requires) required.add(id);
          let kept = 0;
          for (const [i,mod] of enabled.entries()) {
            if (!declarations.get(mod.id)?.provides.some(id=>required.has(id))) continue;
            inputs[i].checked = false;
            if (!inputs[i].disabled) inputs[i].parentElement.append(node('small','Required'));
            inputs[i].disabled = true;
            kept++;
          }
          info.textContent = 'Keeping '+kept+' required files on. Read '+declarations.size+' of '+enabled.length+
            ' Fabric declarations. Review missing metadata, bundled libraries and versions manually.';
        } catch { info.textContent = 'Incomplete dependency check. Refresh the profile or review required files manually.'; }
        finally { checking = false; choices.onchange(); }
      });
    }
    start.onclick = ()=>{
      steps.push(files.filter((_,i)=>inputs[i].checked));
      setup.hidden = true;
      test.hidden = false;
      render();
    };
    function restart() {
      steps.length = 0;
      test.hidden = true;
      setup.hidden = false;
      start.focus();
    }
    function render(outcome='') {
      const suspects = steps.at(-1);
      const off = suspects.slice(0,Math.ceil(suspects.length/2));
      body.replaceChildren();
      buttons.replaceChildren();
      if (outcome) {
        title.textContent = outcome==='candidate' ? 'Possible contributor' : 'No single mod isolated';
        if (outcome==='candidate') {
          body.append(node('bdi',off[0]),node('p','Turn it back on in the copy and retry. If the crash returns, check its version and dependencies. Another mod may be involved.'));
        } else {
          body.append(node('p','Restore the copy’s initial mod selection. Check the launch report and retry with a different selection. Multiple causes or missing dependencies can interfere.'));
        }
      } else {
        title.textContent = 'Test '+steps.length+' · '+suspects.length+' remaining';
        const list = node('ul','','prRows');
        list.tabIndex = 0;
        list.setAttribute('aria-label','Turn off in the test copy');
        for (const file of off) {
          const item = node('li');
          item.append(node('bdi',file));
          list.append(item);
        }
        body.append(node('p','In the copy, restore the original mod selection. Turn off only the files below, then launch the copy and repeat the same steps.'),list,
          node('p','If a dependency is missing or a different error appears, start over and keep the required mods on.'));
        // A clean run implicates the disabled half. Verify a single suspect in isolation.
        action(buttons,'Crash stopped',()=>{
          if (off.length===1) return render('candidate');
          steps.push(off);
          render();
        });
        action(buttons,'Different error or missing dependency',()=>{
          if (title.textContent==='Test inconclusive') return;
          title.textContent = 'Test inconclusive';
          body.prepend(node('p','This result does not narrow the suspects. Restore required files and retry, or start over with a smaller selection.'));
        });
        action(buttons,'Same crash',()=>{
          if (suspects.length===1) return render('inconclusive');
          steps.push(suspects.slice(off.length));
          render();
        });
      }
      if (outcome || steps.length>1) action(buttons,'Back',()=>{
        if (!outcome) steps.pop();
        render();
      });
      action(buttons,'Start over',restart);
      title.focus();
    }
    return panel;
  }

  async function detect(op, turn) {
    const current = profile.id;
    const message = node('div',op==='diagnose'?'Checking local evidence…':'Reading local settings…');
    message.setAttribute('role','status');
    detective.replaceChildren(message);
    let result;
    try {
      result = await call(op,{instance:current});
    } catch {
      if (turn !== ticket) return;
      message.setAttribute('role','alert');
      message.textContent = 'Couldn’t finish the check. Close Minecraft and refresh the instance before retrying.';
      const retry = node('button','Reload Crash Detective','nightButton');
      retry.onclick = ()=>open('detective');
      detective.append(retry);
      return;
    }
    if (turn !== ticket) return;
    const {watching,baseline,state,skipped,previous} = result;
    const controls = node('div','','prCheckActions'), compare = node('div','','prCheckActions');
    function action(parent,label,key) {
      const button = node('button',label,'nightButton');
      button.dataset.detect = key;
      button.onclick = ()=>detect(key,turn);
      parent.append(button);
    }
    const heading = node('strong',watching?'Watching this instance':'Check a launch');
    const guide = node('p',watching?
      'Play once, close Minecraft, then check the run. Start a fresh watch before another attempt.':
      'Check recent logs or start a watch before playing. Without a launch time, evidence from the last seven days may include earlier attempts.');
    action(controls,watching?'Check watched run':'Check recent launch','diagnose');
    action(controls,watching?'Stop watching':'Watch next launch',watching?'clearwatch':'watch');
    detective.replaceChildren(heading,guide,controls,message);
    message.textContent = '';
    const feedback = {watch:'Watch started.',clearwatch:'Watch cleared.',working:'Working settings saved.',clearbaseline:'Working settings forgotten.'};
    if (op in feedback) message.textContent = feedback[op] + (skipped ? ' Some information could not be checked.' : '');
    if (op==='diagnose') {
      const lines = ['Game Harbor · Crash Detective',watching?'Watched run':'Recent launch'];
      const report = node('div','','prEvidence');
      const say = (tag,text)=>{report.append(node(tag,text));lines.push(text);};
      const findings = (result.findings||[]).filter(f=>Object.hasOwn(causes,f.code) && Object.hasOwn(sources,f.source));
      const hasCause = state==='found' && findings.length;
      const outcome = hasCause ? outcomes.found : state!=='found' && Object.hasOwn(outcomes,state) ? outcomes[state] : outcomes.unknown;
      message.textContent = outcome;
      lines.push(outcome);
      if (previous) say('p','Earlier failure signals were found. Check which launch you are investigating.');
      if (skipped) say('p','Some evidence could not be checked. This report is incomplete.');
      if (hasCause) for (const f of findings.slice(0,3)) {
        const [title,step] = causes[f.code];
        say('strong',title);
        say('small',sources[f.source]+' · '+(f.confidence==='high'?'High':'Medium')+' confidence');
        say('p',step);
      }
      const changed = (result.changes||[]).filter(k=>Object.hasOwn(settings,k)).map(k=>settings[k]);
      if (baseline && changed.length) say('p','Changed since the working setup · '+changed.join(', ')+'. A change may be unrelated.');
      const share = node('details'), text = node('textarea');
      text.readOnly = true;
      text.rows = 6;
      text.setAttribute('aria-label','Local report summary');
      text.value = lines.join('\n');
      const selectText = node('button','Select text','nightButton');
      selectText.onclick = ()=>{text.focus();text.select();};
      share.append(node('summary','Preview summary for sharing'),text,selectText);
      if (hasCause) {
        const actions = node('div','','prCheckActions');
        const offer = (label,fn)=>{
          const button=node('button',label,'nightButton');
          button.onclick=()=>{if(turn===ticket && current===profile?.id)fn()};
          actions.append(button);
        };
        const found=(...keys)=>findings.slice(0,3).some(f=>keys.includes(f.code));
        if (found('java','arguments','heap','memory','reserve','threads','launch')) {
          offer('Check Java and memory',()=>{
            const info=header.querySelector('.prClient');
            info.open=true;
            info.querySelector('summary').focus();
          });
          if (showMemory && !locked && found('arguments','heap','reserve'))
            offer('Review memory settings',showMemory);
        }
        if (found('dependencies','duplicate','conflict','archive','registry'))
          offer('Review installed mods',()=>open('mods'));
        if (found('vram','graphics')) {
          offer('Review shaders',()=>open('shaders'));
          offer('Review resource packs',()=>open('resources'));
        }
        if (actions.childElementCount) report.append(actions);
      }
      if (hasCause && showCopy && !locked) {
        const copy = node('button','Set up a test copy','nightButton');
        copy.onclick = showCopy;
        report.append(copy,node('small','Review the copy before creating it. Worlds and personal settings stay in the original.'));
      }
      detective.append(report,share);
    }
    detective.append(node('hr'),livePanel(current,turn),node('hr'),isolation ||= isolationGuide());
    detective.append(node('hr'),node('strong',baseline?'Working setup saved':'Remember a working setup'),
      node('p','Only save the current settings if you reached gameplay with them. This replaces the comparison for this instance.'),compare);
    action(compare,'These settings worked','working');
    if (baseline) action(compare,'Forget comparison','clearbaseline');
    detective.append(node('small','Checks stay on this PC. No game files are changed. The summary excludes names, paths, chat and raw logs.'));
  }

  function select(p, lock, render) {
    isolation = null;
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
      detective.replaceChildren();
      search.oninput = null;
      return;
    }
    if (profile?.id !== p.id) section = 'mods';
    profile = p;
    locked = lock;
    packs.select(p,lock);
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
      const check = node('button','Open Crash Detective','nightButton');
      check.onclick = ()=>open('detective');
      details.append(warning,check);
    }
    details.append(clientCheck(p));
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
    detective.replaceChildren();
    detective.hidden = key !== 'detective';
    view.hidden = key === 'mods' || !detective.hidden;
    mods.hidden = key !== 'mods';
    rows.replaceChildren();
    viewer.replaceChildren();
    if (!detective.hidden) return detect('detectstatus',turn);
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
