// Owner-only Prism checks. Keep filenames, archives and opaque profile IDs in this view.
window.harborProfileCheck=function(container,call,invite=false){
 const node=(tag,text='',cls='')=>{
  const el=document.createElement(tag);
  el.textContent=text;
  if(cls)el.className=cls;
  return el;
 };
 if(!document.getElementById('harborProfileStyle')){
  const style=node('style',`
   .ghCheck{min-width:0;overflow-wrap:anywhere;font:14px/1.5 "Segoe UI",sans-serif;color:#f3f1ff}
   .ghCheck *{box-sizing:border-box;min-width:0}
   .ghCheck [hidden]{display:none!important}
   .ghCheck summary{cursor:pointer;color:#d5caff;font-weight:600;padding:9px 0}
   .ghCheck .pcBody{padding:0 0 12px}
   .ghCheck .pcHint{color:#bec6e0;margin:5px 0 10px}
   .ghCheck .pcBar,.ghCheck .pcPair{display:flex;flex-wrap:wrap;gap:8px;margin:10px 0}
   .ghCheck .pcPair>div{flex:1 1 185px;background:#161e39;border:1px solid #394364;border-radius:10px;padding:10px 12px}
   .ghCheck .pcPair small{color:#b7c1e8;font-size:13px;display:block;margin-bottom:4px}
   .ghCheck label{display:block;margin:10px 0}
   .ghCheck input[type=file],.ghCheck select,#social .ghCheck select{display:block;background:#11162d;color:#f6f5ff;border:1px solid #50587f;border-radius:9px;width:100%;padding:9px;font:inherit;margin-top:5px}
   .ghCheck button{background:#30385e;color:#f6f5ff;border:1px solid #50587f;cursor:pointer;border-radius:10px;min-height:40px;font:inherit;font-weight:600;padding:8px 14px}
   .ghCheck button.go{color:#191330;background:#bdaaff}
   .ghCheck button:disabled{opacity:.55;cursor:default}
   .ghCheck [role=status]{font-weight:600;color:#d4d9f3}
   .ghCheck [data-result=match]{color:#98ecd1}
   .ghCheck [data-result=mismatch],.ghCheck [data-result=error]{color:#ffc39f}
   .ghCheck ul{margin:6px 0;padding:0 0 0 20px}
   .ghCheck li{margin:5px 0}
   .ghCheck .pcFiles{border-top:1px solid #384266}
   .ghCheck .pcFiles ul{max-height:13em;overflow:auto;user-select:text}
   .ghCheck .pcFiles small{color:#bcc8e8}
  `);
  style.id='harborProfileStyle';document.head.append(style);
 }
 const shell=node('section','','ghCheck'),panel=node('details'),body=node('div','','pcBody');
 panel.append(node('summary',invite?'Compare my mods':'Check a Prism profile'),body);
 shell.append(panel);container.replaceChildren(shell);
 const note=t=>node('div',t,'pcHint');
 const button=(label,cls)=>{const b=node('button',label,cls);b.type='button';return b};
 const pick=node('select'),label=node('label','Prism profile on this computer');
 label.append(pick);
 const refresh=button('Refresh list'),compare=button('Compare','go'),bar=node('div','','pcBar');
 const status=node('div'),report=node('div');
 status.setAttribute('role','status');
 body.append(note(invite?'Check this profile against the invitation. Your files stay on this computer. Nothing is installed or started.':
  'See which mods you have, or compare them with a pack. Your files stay on this computer. Nothing is installed or started.'),label);
 let file,remove;
 if(!invite){
  const wrap=node('label','Compare with a pack file (optional)');
  file=node('input');file.type='file';file.accept='.mrpack';
  wrap.append(file);
  body.append(wrap,note('Choose a .mrpack up to 4 MB. This checks the file list only. It cannot verify the publisher.'));
  remove=button('Remove file');
  remove.onclick=()=>{file.value='';reset();file.focus()};
  file.onchange=()=>{reset();validate()};
 }
 bar.append(compare,refresh);
 if(remove)bar.append(remove);
 body.append(bar,status,report);
 const describe=p=>{
  const name=({fabric:'Fabric',forge:'Forge',neoforge:'NeoForge',quilt:'Quilt',vanilla:'Vanilla'})[p.Loader];
  return [p.Version?'Minecraft '+p.Version:'Minecraft version unknown',name?[name,p.LoaderVersion].filter(Boolean).join(' '):'Loader unknown'].join(' · ');
 };
 function show(result,standalone){
  const selected=result.Selected||{},need=result.Required||{};
  const matched=result.State==='match';
  say(standalone?'Profile overview':matched?'Checked requirements match':result.State==='mismatch'?'This profile differs':'Some details need checking',result.State);
  const pair=node('div','','pcPair');
  function card(title,p){
   const card=node('div');
   card.append(node('small',title),node('strong',p.Pack||'Minecraft'),node('div',describe(p)));
   pair.append(card);
  }
  if(!standalone)card(invite?'Required by invitation':'Required by pack',need);
  card('Your profile',selected);
  report.append(pair);
  if(!standalone&&result.Note)report.append(note(result.Note));
  if(invite&&selected.VerifiedRelease)report.append(note('Game Harbor’s install record matches this release.'));
  if(result.Issues?.length){
   const issues=node('ul');
   for(const item of result.Issues)issues.append(node('li',item));
   report.append(issues);
  }
  const files=result.Files||[];
  if(standalone&&!files.length)report.append(note('No mod files were listed for this profile.'));
  if(!standalone&&result.Checked)report.append(note('File contents checked: '+result.Checked));
  const groups=[
   ['missing','Missing required files'],['changed','Changed files'],['unknown','Could not check'],
   ['other',standalone?'Mods and folders in this profile':'Unlisted mods and folders'],
   ['optional','Optional files skipped'],['match','Matching files']
  ];
  for(const [key,title] of groups){
   const entries=files.filter(f=>(f.Side==='unknown'?'other':f.Status)===key);
   if(!entries.length)continue;
   const fold=node('details','','pcFiles'),list=node('ul');
   fold.open=key==='missing'||key==='changed'||standalone;
   fold.append(node('summary',title+' · '+entries.length),list);
   for(const f of entries){
    const li=node('li');li.append(node('bdi',f.Name));
    const side=({'client-only':'Required on your PC only',optional:'Optional',required:'Required'})[f.Side];
    if(side)li.append(node('small',' · '+side));
    list.append(li);
   }
   report.append(fold);
  }
 }
 let generation=0;
 const current=id=>id===generation&&panel.open&&panel.isConnected;
 function say(text,state=''){status.dataset.result=state;status.textContent=text}
 function reset(){
  ++generation;
  report.replaceChildren();say('');
  compare.disabled=!pick.value;
  compare.textContent=invite||file.files.length?'Compare':'Check profile';
  if(remove)remove.hidden=!file.files.length;
 }
 function validate(){
  const chosen=file?.files[0];
  if(chosen&&(!/\.mrpack$/i.test(chosen.name)||!chosen.size||chosen.size>4*1024*1024)){
   say('Choose a non-empty .mrpack file up to 4 MB.','error');compare.disabled=true;
   return false;
  }
  return true;
 }
 function clear(){
  if(file){file.value='';file.disabled=true}
  pick.replaceChildren();pick.disabled=true;
  reset();
 }
 async function load(){
  clear();
  const id=generation;
  refresh.disabled=true;say('Looking for Prism profiles…');
  try{
   const res=await call({Profile:''});
   if(!current(id))return;
   const profiles=res.Profiles||[];
   pick.append(new Option(profiles.length?'Choose a profile':'No profiles found',''));
   for(const p of profiles)pick.append(new Option(p.Pack+' · '+describe(p),p.ID));
   pick.disabled=!profiles.length;
   if(file)file.disabled=pick.disabled;
   say(!profiles.length||profiles.length>=200?res.Note:'');
  }catch(e){if(current(id))say(String(e),'error')}
  finally{if(current(id))refresh.disabled=false}
 }
 async function check(){
  if(!pick.value||compare.disabled||!validate())return;
  reset();
  const id=generation,q={Profile:pick.value},chosen=file?.files[0];
  compare.disabled=true;say('Checking files on this computer…');
  try{
   if(chosen){
    const data=await new Promise((resolve,reject)=>{
     const reader=new FileReader();
     reader.onerror=reader.onabort=()=>reject('Could not read the pack. Choose it again.');
     reader.onload=()=>resolve(reader.result.split(',')[1]);
     reader.readAsDataURL(chosen);
    });
    if(!current(id))return;
    q.Archive=data;
   }
   const result=await call(q);
   if(current(id))show(result,!invite&&!chosen);
  }catch(e){if(current(id))say(String(e),'error')}
  finally{if(current(id))compare.disabled=false}
 }
 pick.onchange=()=>{reset();validate()};
 refresh.onclick=load;compare.onclick=check;
 panel.ontoggle=()=>panel.open?load():clear();
 if(!invite){
  const close=()=>{panel.open=false;clear()};
  container.closest('dialog')?.addEventListener('close',close);
  new MutationObserver(()=>{if(container.hidden)close()}).observe(container,{attributes:true,attributeFilter:['hidden']});
 }
};
