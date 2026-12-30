function initTerraria(){
 const host=el("tools");
 if(!host||el("terraWorld"))return;
 const panel=document.createElement("div");
 panel.className="config";
 host.insertBefore(panel,el("instructions"));
 const ask=(ID,data={})=>call("terraria",{ID,Players:JSON.stringify(data)});
 const setup=start=>call(start?"installTerraria":"installTerrariaStatus");
 const linux=false;
 panel.innerHTML=`
 <div>
  <h2>World settings</h2>
  <label>Saved server<select id="terraWorld"><option value="">New world</option></select></label>
  <label>Server type<select id="terraType"><option value="vanilla">Terraria · Dedicated</option><option value="mods">tModLoader · Manual Host &amp; Play</option></select></label>
  <label>World name<input id="terraName" maxlength="40" placeholder="Coral Cove"></label>
  <div id="terraVanilla">
   <label>Size<select id="terraSize"><option value="1">Small</option><option value="2">Medium</option><option value="3">Large</option></select></label>
   <label>Difficulty<select id="terraMode"><option value="0">Classic</option><option value="1">Expert</option><option value="2">Master</option><option value="3">Journey</option></select></label>
   <label>Seed (optional)<input id="terraSeed" maxlength="40" placeholder="Random if empty"></label>
   <label>Player limit<input id="terraPlayers" type="number" min="1" max="16" value="8"></label>
   <label>Welcome message<input id="terraMessage" maxlength="100" placeholder="Welcome to Coral Cove!"></label>
   <label>Session password<input id="terraPass" type="password" autocomplete="new-password" maxlength="32" placeholder="8 to 32 characters"></label>
   <p id="terraPrivacy">Choose a password each time you host. Share it privately. It stays out of profiles and invites.</p>
  </div>
  <div id="terraMods" hidden>
   <p>Save a Workshop list for this group. Open tModLoader to host manually. Game Harbor won’t install or enable mods or open your vanilla world.</p>
   <label>Steam Workshop item IDs<input id="terraIDs" maxlength="1216" placeholder="Separate IDs with commas"></label>
   <button class="nightButton" id="terraScan">Find local tModLoader mods</button>
   <div id="terraChoices"></div>
   <p id="terraCount"></p>
   <div id="terraSelected"></div>
   <div class="row"><button class="nightButton" id="terraShare">Copy mod list</button><button class="nightButton" id="terraLoader">View tModLoader on Steam</button></div>
  </div>
  <div class="row">
   <button id="terraProfile" class="nightButton">Save settings</button>
   <button id="terraStart" class="nightButton primary">Start server</button>
   <button id="terraRefresh" class="nightButton">Refresh</button>
  </div>
  <p id="terraError" role="alert"></p>
  <div id="terraRuntime" hidden>Install the required Microsoft runtime, then retry.
   <button class="nightButton" id="terraxna">Microsoft XNA 4.0</button>
   <button class="nightButton" id="terra2010">Microsoft Visual C++ 2010</button>
   <button class="nightButton" id="terra2015">Microsoft Visual C++ 2015+</button>
  </div><p id="terraNotice" role="status"></p>
 </div>
 <div>
  <div id="terraGuide" hidden><h2>Host a modded game</h2>
   <p>1. Open each Workshop page and confirm it is a tModLoader mod you trust. Subscribe to the mods and their required dependencies.</p>
   <p>2. In tModLoader, enable the same mods as your friends and reload. Compare mod versions before joining.</p>
   <p>3. Choose Multiplayer → Host &amp; Play and create a separate modded world. Set a password and invite your friends from the game.</p>
   <p>Stop and back up this world in tModLoader. Only the list is saved here.</p>
  </div>
  <div id="terraLive">
   <h2>Host on this PC</h2>
   <p id="terraInstall"></p>
   <button id="terraGet" class="nightButton">Get dedicated server · 57 MB</button>
   <p id="terraDownload" role="status"></p>
   <p>Game Harbor checks for a free port starting at 7777. Router settings stay unchanged. These worlds are separate from your Terraria saves.</p>
   <p id="terraStatus" role="status"></p><p id="terraJoin"></p>
   <div class="row">
    <button class="nightButton" id="terraAddress" hidden>Copy address</button>
    <button class="nightButton" id="terraCopy" hidden>Copy invite</button>
    <button class="nightButton" id="terraSave" hidden>Save world</button>
    <button class="nightButton" id="terraStop" hidden>Save and stop</button>
   </div>
   <div id="terraHistory" hidden>
    <h2>Backups</h2><p>Game Harbor backs up the world each time you stop it, and keeps the last six. It also keeps three copies made before a start, in case one ends badly. Manual backups stay until removed from disk.</p>
    <button id="terraBackup" class="nightButton">Back up world</button>
    <div id="terraRecover" hidden>
     <label>Restore point<select id="terraSnapshot"></select></label>
     <label>Name for restored copy<input id="terraCopyName" maxlength="40"></label>
     <button class="nightButton" id="terraRestore">Restore as new world</button>
    </div>
   </div>
  </div>
 </div>`;
 const f=k=>el("terra"+k);
 let profiles=[],state={},installed=false,missing="",busy=false,installing=false,files={},selection=0;
 const quick=document.createElement("section"), title=document.createElement("h2"), note=document.createElement("p");
 const go=document.createElement("button"), reveal=document.createElement("details"), summary=document.createElement("summary"), secret=document.createElement("code");
 quick.className="panel";
 go.className="nightButton primary";
 go.type="button";
 go.id="terraRecommended";
 go.textContent="Start with recommended settings";
 summary.textContent="Show session password";
 secret.style.userSelect="text";
 reveal.append(summary,secret);
 quick.append(title,note,go,reveal,f("Error"));
 panel.before(quick);
 function freshName(){
  const used=new Set(profiles.map(p=>p.Name.toLowerCase()));
  let name="Coral Cove", n=1;
  while(used.has(name.toLowerCase()))name="Coral Cove "+(++n);
  return name;
 }
 go.onclick=()=>{
  if(busy||state.Active||!installed||!!missing||installing)return;
  const password=Array.from(crypto.getRandomValues(new Uint8Array(10)),n=>n.toString(16).padStart(2,"0")).join("");
  update("start",{Profile:{ID:"",Name:freshName(),Size:1,Difficulty:0,Players:8,Seed:"",Message:"",Modded:false,Mods:""},Password:password});
 };
 const modded=()=>f("Type").value==="mods";
 const profile=()=>({ID:f("World").value,Name:f("Name").value.trim(),Players:+f("Players").value,
  Size:+f("Size").value,Difficulty:+f("Mode").value,Seed:f("Seed").value.trim(),Message:f("Message").value.trim(),
  Modded:modded(),Mods:modded()?ids().join(","):""});
 function draw(){
  const locked=busy||state.Active,mods=modded();
  title.textContent=state.Active ? state.Name+" · "+state.Status : "New world · "+freshName();
  note.textContent=state.Ready ? "Choose Copy invite below. Send the password separately." :
   state.Active ? "Keep Game Harbor open." : installing ? "Wait for installation to finish." :
   missing ? "Choose Repair server files below, then refresh." :
   !installed ? "Get the dedicated server below, then refresh." :
   "Small · Classic · 8 players · Until stopped. Starts on your network with a random password. Save it here before leaving this page. Custom settings are below.";
  go.hidden=!!state.Active;
  go.disabled=locked||!installed||!!missing||installing;
  if(!state.Active || secret.dataset.world!==state.ID){secret.textContent="";reveal.open=false}
  reveal.hidden=!secret.textContent;
  for(const key of ["World","Name","Players","Mode","Size","Type","Seed","Message","Pass","IDs","Profile","Restore","Backup"])
   f(key).disabled=locked||!!f("World").value&&["Name","Mode","Size","Type","Seed"].includes(key);
  f("Guide").hidden=f("Mods").hidden=!mods;
  f("Vanilla").hidden=f("Live").hidden=f("Start").hidden=mods;
  f("Start").disabled=locked||!installed||!!missing||installing;
  f("Get").hidden=(installed&&!missing)||state.Active;
  f("Get").textContent=missing?"Repair server files":"Get dedicated server · 57 MB";
  f("Get").disabled=busy||installing;
  f("Refresh").disabled=busy;
  f("Stop").hidden=!state.Active;
  f("Stop").disabled=busy||state.Stopping;
  f("Save").hidden=f("Address").hidden=f("Copy").hidden=!state.Ready;
  firewallButton(f("Copy"),state.Ready && !state.Stopping);
  f("Save").disabled=busy;
  f("Status").textContent=[state.Name,state.Status].filter(Boolean).join(" · ")||"Stopped";
  f("Join").textContent=state.Ready?"Multiplayer → Join via IP · "+state.Address:"";
  f("Install").textContent=missing?"A Windows runtime is missing. Repair prepares a private Terraria server with verified Microsoft files. Your worlds stay separate.":installed?"Terraria server found. Use the same game version to join.":"Get the official server from Terraria.org or install Terraria in Steam. You can save settings now. Game Harbor also downloads missing Visual C++ 2010 and XNA files from Microsoft (up to 16 MB).";
 }
 function ids(){return f("IDs").value.trim().split(/[\s,]+/).filter(Boolean)}
 function showMods(){
  const selected=ids(),valid=selected.length<=64&&new Set(selected).size===selected.length&&selected.every(id=>/^[1-9][0-9]{0,17}$/.test(id));
  f("Share").disabled=!valid||!selected.length;
  f("Count").textContent=valid?selected.length+" selected · Local files may need updates.":"Enter up to 64 different numeric IDs.";
  f("Selected").replaceChildren();f("Choices").replaceChildren();
  if(!valid)return;
  for(const id of selected){
   const b=document.createElement("button");b.className="nightButton";
   b.textContent=(files[id]||"Workshop")+" · "+id+" ↗";
   b.onclick=()=>ask("modpage",{ID:id}).catch(error=>f("Error").textContent=String(error));
   f("Selected").append(b);
  }
  for(const [id,name] of Object.entries(files)){
   const label=document.createElement("label"),box=document.createElement("input");
   box.type="checkbox";box.checked=selected.includes(id);
   box.onchange=()=>{f("IDs").value=(box.checked?[...selected,id]:selected.filter(n=>n!==id)).join(", ");showMods()};
   label.append(box," "+name+" · "+id);f("Choices").append(label);
  }
 }
 async function loadProfile(){
  const ticket=++selection;
  const p=profiles.find(v=>v.ID===f("World").value);
  for(const [key,value] of Object.entries({Name:p?.Name,Type:p?.Modded?"mods":"vanilla",Seed:p?.Seed,Size:p?.Size||1,Mode:p?.Difficulty||0,Players:p?.Players||8,Message:p?.Message,IDs:p?.Mods}))
   f(key).value=value??"";
  f("Pass").value=f("CopyName").value="";
  f("History").hidden=true;
  draw();showMods();
  if(!p||p.Modded||state.Active)return;
  try{
   const data=await ask("details",{Profile:p});
   if(ticket!==selection)return;
   f("History").hidden=!data.generated&&!data.backups.length;
   f("Backup").hidden=!data.generated;
   f("Recover").hidden=!data.backups.length;
   f("Snapshot").replaceChildren(...data.backups.map(file=>{
    const [kind,stamp]=file.split("-");
    return new Option(({auto:"Automatic",start:"Before a start"}[kind]||"Manual")+" · "+new Date(Number(stamp.slice(0,13))).toLocaleString(),file);
   }));
  }catch(error){f("Error").textContent=String(error)}
 }
 function runtime(message){
  if(linux)return;
  f("Runtime").hidden=!/Visual C\+\+|XNA/.test(message);
  for(const key of ["2010","2015","xna"])f(key).hidden=!message.toLowerCase().includes(key);
 }
 async function update(action,recommended){
  if(busy)return;
  busy=true;draw();f("Runtime").hidden=true;
  if(action!=="status")f("Error").textContent=f("Notice").textContent="";
  try{
   let chosen=f("World").value;
   if(action==="status"||action==="save"||action==="stop"){
    const before=state.Active;
    state=await ask(action);
    if(!before||state.Active)return;
   }else if(action!=="list"){
    const result=await ask(action,recommended||{Profile:profile(),Password:action==="start"?f("Pass").value:"",Backup:f("Snapshot").value,CopyName:f("CopyName").value.trim()});
    chosen=result.ID;
    if(action==="start"){
     state=result;f("Pass").value="";
     secret.dataset.world=state.ID;
     secret.textContent=recommended?.Password||"";
     if(recommended)f("Type").value="vanilla";
    }
    else f("Notice").textContent=({profile:"Settings saved.",backup:"Backup created.",restore:"New copy restored. The original is unchanged."})[action];
   }
   const data=await ask("list");
   profiles=data.profiles;installed=data.installed;state=data.state;
   missing=data.missingRuntime||"";
   if(missing){runtime(missing);f("Error").textContent=missing}
   if(state.Active)chosen=state.ID;
   f("World").replaceChildren(new Option("New world",""),...profiles.map(p=>new Option(p.Name+(p.Modded?" · tModLoader":""),p.ID)));
   f("World").value=chosen||"";
   if(chosen||action!=="list")await loadProfile();
  }catch(error){f("Error").textContent=String(error);runtime(String(error))}
  finally{busy=false;draw()}
 }
 async function install(start){
  try{
   installing=true;draw();
   const job=await setup(start);
   f("Download").textContent=job.Message;
   installing=job.Busy;
   if(installing)setTimeout(()=>install(false),1400);
   else{
    if(job.Done)installed=true;
    await update("list");
    runtime(job.Message||"");
   }
  }catch(error){installing=false;f("Error").textContent=String(error)}
  finally{draw()}
 }
 async function copy(text){
  try{await navigator.clipboard.writeText(text);f("Notice").textContent="Copied."}
  catch{f("Notice").textContent=text}
 }
 f("World").onchange=()=>{f("Notice").textContent=f("Error").textContent="";loadProfile()};
 f("Type").onchange=()=>{f("Pass").value="";draw();showMods()};
 f("IDs").oninput=showMods;
 for(const Value of ["2010","2015","xna"])f(Value).onclick=()=>call("terrariaRuntime",{Value}).catch(error=>f("Error").textContent=String(error));
 f("Get").onclick=()=>install(true);
 f("Address").onclick=()=>copy(state.Address);
 f("Copy").onclick=()=>copy("Join "+state.Name+" in Terraria. Multiplayer → Join via IP · "+state.Address+". Ask the host privately about the password.");
 f("Share").onclick=()=>copy(["tModLoader · "+f("Name").value,...ids().map(id=>"https://steamcommunity.com/sharedfiles/filedetails/?id="+id)].join("\n"));
 f("Loader").onclick=()=>ask("modloader").catch(error=>f("Error").textContent=String(error));
 f("Scan").onclick=async()=>{
  try{files=await ask("workshop");showMods();f("Notice").textContent=Object.keys(files).length?"Choose local files above.":"No local tModLoader Workshop files found. You can enter IDs manually."}
  catch(error){f("Error").textContent=String(error)}
 };
 for(const key of ["Profile","Start","Stop","Save","Backup","Restore","Refresh"])f(key).onclick=()=>update(key==="Refresh"?"list":key.toLowerCase());
 if(linux){
  f("Players").max=32;f("Name").maxLength=f("CopyName").maxLength=32;
  f("Pass").maxLength=64;f("Pass").placeholder="Optional";
  f("Privacy").textContent="Without a password anyone who can reach the server can join. Share passwords privately.";
 }
 new MutationObserver(()=>{if(!host.hidden)update("list")}).observe(host,{attributes:true,attributeFilter:["hidden"]});
 draw();
 if(!host.hidden)update("list");
 if(!linux)setup(false).then(job=>{if(job.Busy)install(false)}).catch(()=>{});
 setInterval(()=>{if(!host.hidden&&state.Active)update("status")},1500);
}
