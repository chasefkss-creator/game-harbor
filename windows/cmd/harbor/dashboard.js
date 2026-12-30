const el = id => document.getElementById(id);
const call = (Action, fields = {}) => window.harborRequest("SESSION_KEY", {Action, ...fields});
// Community answers arrive later, so a slow connection never freezes the window.
const communityWaiting = new Map();
let communityCalls = 0;
function communityReply(id, ok, value) {
  const waiting = communityWaiting.get(String(id));
  communityWaiting.delete(String(id));
  if (waiting) waiting[ok ? 0 : 1](value);
}
const communityRequest = (payload,action="community") => new Promise((resolve, reject) => {
  const ID = String(++communityCalls);
  communityWaiting.set(ID, [resolve, reject]);
  call(action, {ID, Players:JSON.stringify(payload)}).catch(error => {
    communityWaiting.delete(ID);
    reject(error);
  });
});
const games = [
  ["minecraft","Minecraft",0],
  ["valheim","Valheim",1],
  ["zomboid","Project Zomboid"],
  ["palworld","Palworld"],
  ["terraria","Terraria",2]
];
const guide = {
  valheim:"Use the Valheim Dedicated Server tool in Steam. Set your world, server name and password in the tool’s start script before hosting.",
  zomboid:"Install Project Zomboid Dedicated Server. Set up your server in Project Zomboid under Host → Manage Settings. Use the server console for first-run setup.",
  palworld:"Install Palworld Dedicated Server and choose Play Palworld Dedicated Server in Steam. Configure the world in PalWorldSettings.ini.",
  terraria:"Start a dedicated world below, or choose Host & Play inside Terraria."
};
let selected = "";
let library;
let active = false;
let address = "";
let pending = false;

function report(error) {
  el("notice").textContent = String(error);
  if(error) el("notice").scrollIntoView({block:"nearest"});
}
function on(id, action) {
  el(id).onclick = async () => {
    if (pending) return;
    pending = true;
    report("");
    el(id).disabled = true;
    try { await action(); }
    catch (error) { report(error); }
    finally {
      pending = false;
      el(id).disabled = false;
      updateButtons();
    }
  };
}
function selectGame(id) {
  visit("editor",games.find(game=>game[0]===id)[1]+(id==="minecraft"?" Java":""));
  selected = id;
  el("mcQuickAccept").checked=false;
  updateButtons();
  el("mcFoot").hidden=id!=="minecraft";
  report("");
  for (const button of document.querySelectorAll(".game")) {
    const chosen = button.dataset.id === id;
    button.classList.toggle("active", chosen);
    button.setAttribute("aria-pressed", chosen);
  }
  el("minecraft").hidden = id !== "minecraft";
  el("tools").hidden = id !== "terraria";
  for (const game of ["valheim","zomboid","palworld"]) {
    const panel = el(game+"Panel");
    panel.hidden = id !== game;
    if (!panel.hidden && !panel.dataset.ready) {
      panel.dataset.ready = "true";
      if (game === "valheim") renderValheim(panel);
      else renderDedicated(panel,game);
    }
  }
  el("gameTitle").textContent = games.find(game => game[0] === id)[1];
  el("instructions").textContent = guide[id] || "";
  el("launch").textContent = id === "terraria" ? "Open Terraria" : "Launch server tool";
  el("toolStatus").textContent = "";
}
for (const [id, title, scene] of games) {
  const button = document.createElement("button");
  button.className = "game";
  button.dataset.id = id;
  button.innerHTML = (scene === undefined
    ? '<svg aria-hidden="true" class="gameScene"><use href="#'+id+'Scene"/></svg>'
    : '<canvas aria-hidden="true"></canvas>') +
    '<span><strong>'+title+'</strong>'+(id === "minecraft" ? '<small>Java Edition</small>' : '')+
    '</span><i class="gameArrow" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="M5 19 19 5M6 5h13v13"/></svg></i>';
  if (scene !== undefined) landscape(button.querySelector("canvas"),scene);
  button.onclick = () => {
    if(!library)return;
    selectGame(id);
    if(id==="minecraft"&&!active&&selectedWorld()){
      el("world").value="";
      showWorld();
    }
  };
  document.querySelector(".games").append(button);
}


function pendingDownload(){
  return el("pack").selectedIndex<0 || el("pack").value.startsWith("download:");
}
function updateButtons() {
  el("mcQuick").hidden=selected!=="minecraft" || active || !!el("world").value;
  const version=library?.versions?.[0]?.Version;
  el("mcQuickNote").textContent=!library?.network?.Address ? "Choose your home network in Network settings." :
    !version ? "Minecraft version unavailable. Reopen Game Harbor." :
    "Vanilla "+version+" · Easy · 6 players · 4 GB · Until stopped.";
  el("mcRecommended").disabled=pending || !version || !library?.network?.Address || !el("mcQuickAccept").checked || !el("mcQuickNames").value.trim();
  el("submit").disabled = pending || active || !library || pendingDownload() || (!!el("world").value && !el("accepted").checked);
  el("world").disabled = active || pending;
  el("pack").disabled = active || pending || !!el("world").value;
  el("verifyDownload").disabled = active || pending;
  el("network").disabled = active || pending;
  el("import").disabled = active || pending;
  el("differentPack").disabled=el("findPack").disabled=active||pending;
  for (const id of ["copyWorld","saveSettings","profileSave","profileRemove","resetSettings","joinMode","players","serverProfile"]) el(id).disabled = active || pending;
  if (pendingDownload()) el("profileSave").disabled = true;
}
function selectedWorld() {
  return library.worlds.find(w => w.ID === el("world").value);
}
function packLoader(p) {
  return ({forge:"Forge",neoforge:"NeoForge",fabric:"Fabric"})[p.LoaderFamily || "fabric"] || p.LoaderFamily;
}
let downloadScan;
async function refreshPackDownloads() {
  if(!library || selectedWorld()) return;
  const picker=el("pack"), hint=el("downloadHint");
  const anchor=picker.options[0];
  if(!anchor)return;
  try{
    downloadScan ||= packRequest("saved").finally(()=>{downloadScan=null});
    const {files}=await downloadScan;
    if(anchor!==picker.options[0] || pendingDownload())return;
    picker.querySelector("optgroup")?.remove();
    const group=document.createElement("optgroup");
    group.label="Saved files in Downloads · check before use";
    for(const file of files){
      if(library.packs.some(p=>p.ClientRelease===file.Project+"."+file.Version || p.SyncCode?.startsWith("GH1."+file.Project+"."+file.Version+".")))continue;
      const label=[file.Name,file.Game && "Minecraft "+file.Game,file.Loader,file.Reason?"Launcher only":"Check compatibility"].filter(Boolean).join(" · ");
      const option=new Option(label,"download:"+file.ID);
      option.downloadInfo=file;
      group.append(option);
    }
    if(group.children.length)picker.append(group);
    hint.hidden=!group.children.length;
    hint.textContent=group.children.length?"Saved files are at the bottom of the Modpack list. Select one to check it.":"";
  }catch(error){
    if(anchor===picker.options[0] && !pendingDownload()){hint.textContent=String(error);hint.hidden=false}
  }
}
on("verifyDownload",async()=>{
  const picker=el("pack"), option=picker.selectedOptions[0], file=option?.downloadInfo;
  if(!file || file.Reason || selectedWorld() || active)return;
  updateButtons();
  const hint=el("downloadHint");
  hint.textContent="Checking the file against its official Modrinth release…";
  try{
    const result=await packRequest("recover",{ID:file.ID,Project:file.Project,Version:file.Version});
    if(option!==picker.selectedOptions[0] || selectedWorld() || active){library.packs[result.index]=result.pack;return}
    finishPack(result);
  }catch(error){hint.textContent=String(error)}
});
function populatePacks(packs, locked = false) {
  el("downloadHint").hidden=true;
  el("verifyDownload").hidden=true;
  const picker = el("pack");
  picker.replaceChildren(...packs.map((p,i) => new Option(!p.Game ? "Vanilla · No mods" : p.Name+" · Minecraft "+p.Game+(p.Loader?" · "+packLoader(p)+" "+p.Loader:""),i)));
  if (!locked) {
    picker.add(new Option("Browse more packs…","browse"));
    picker.add(new Option("Manage my mods…","mods"));
    refreshPackDownloads();
  }
}
function describePack() {
  const picker=el("pack"), file=picker.selectedOptions[0]?.downloadInfo;
  const hint=el("downloadHint");
  el("verifyDownload").hidden=!file || !!file.Reason;
  el("verifyDownload").textContent="Check server options";
  updateButtons();
  if(file){
    picker.dataset.current=picker.selectedIndex;
    hint.hidden=false;
    hint.textContent=file.Reason || "Check the published release. Player packs that support multiplayer use a matching vanilla server.";
    for(const id of ["versionField","packResult","chosenVersion"])el(id).hidden=true;
    el("version").disabled=true;
    el("requirements").textContent="";
    return;
  }
  hint.hidden=!picker.querySelector("optgroup");
  hint.textContent=hint.hidden?"":"Saved files are at the bottom of the Modpack list. Select one to check it.";
  const pack = selectedWorld()?.Pack || library.packs[el("pack").selectedIndex];
  if (!pack) return;
  el("pack").dataset.current = el("pack").selectedIndex;
  const version = el("version");
  const packRelease = (library.packVersions || []).find(v => v.Version === pack.Game);
  const packOption = version.querySelector("option[data-pack-version]");
  if (packOption && packOption.value !== packRelease?.Version) packOption.remove();
  if (packRelease && version.querySelector("option[data-pack-version]") === null) {
    const option = new Option(packRelease.Version, packRelease.Version);
    option.dataset.packVersion = "true";
    version.add(option);
  }
  if (pack.Game) version.value = pack.Game;
  el("savedPackTitle").textContent=pack.Name;
  el("versionField").hidden=!!pack.Game;
  el("chosenVersion").hidden=!pack.Game;
  el("chosenVersion").textContent=pack.Game?(selectedWorld()?"Minecraft "+pack.Game+" · Saved with this world":"Minecraft "+pack.Game+" selected automatically"):"";
  el("packResult").hidden=true;
  el("version").disabled = !!pack.Game||!!selectedWorld();
  const release = packRelease || library.versions.find(v => v.Version === version.value);
  const detail = pack.ClientRelease ? "This server runs vanilla Minecraft. Friends can join without mods. For the optional player pack, import the .mrpack into a new Prism profile." : pack.Loader ? packLoader(pack) + " " + pack.Loader + " · " + (pack.Mods || []).length + " listed mods. Client-only files stay off the server." :
    pack.Name === "Vanilla" ? "Use the same Minecraft version on each PC." : "Client pack only. The server runs matching vanilla Minecraft.";
  el("requirements").textContent = detail + " Game Harbor sets up Java " + release.Java +
    (["forge","neoforge"].includes(pack.LoaderFamily) ? " and the loader" : "") +
    " automatically. Stay online for first setup." +
    (pack.ServerDefaults ? " This server uses default settings. Pack overrides, textures and shaders stay on players’ PCs." : "") + (pack.Loader ? " Only use trusted mods." : "");
}
function showWorld() {
  const world = selectedWorld();
  el("access").hidden = !world;
  el("accepted").checked=false;
  el("nameRow").hidden = !!world;
  el("import").hidden = !!world;
  el("lockedPack").hidden = !world;
  el("newPack").hidden=el("packField").hidden=!!world;
  el("savedPackTitle").hidden=!world;
  el("pack").disabled = !!world;
  el("accepted").checked = false;
  el("joinMode").value = world?.Anyone ? "anyone" : "list";
  updateJoinMode();
  el("players").value = (world?.Players || []).join(", ");
  el("submit").textContent = world ? "Start server" : "Create server";
  const packs = world ? [world.Pack] : library.packs;
  populatePacks(packs, !!world);
  describePack();
  showSettings(world);
  updateButtons();
}
function showNetwork(data) {
  const ip = data.network.Address;
  el("connection").textContent=ip?data.network.Name:"Choose network";
  el("network").classList.toggle("offline",!ip);
  el("address").textContent=ip?"Hosted on this PC. Invite friends once your server is running.":"Choose your home network in Network settings.";
}
async function load(id) {
  library = await call("library");
  library.worlds ||= [];
  library.profiles ||= [];
  showNetwork(library);
  el("version").replaceChildren(...library.versions.map(v => new Option(v.Version,v.Version)));
  el("world").replaceChildren(new Option("New world",""),...library.worlds.map(w => new Option(w.Name+" · "+w.Pack.Game,w.ID)));
  el("world").value = id ?? library.worlds[0]?.ID ?? "";
  showWorld();
  if (library.warning) report(library.warning);
}
function updateJoinMode() {
  el("playerList").hidden = el("joinMode").value === "anyone";
  if(el("friendProfiles"))el("friendProfiles").hidden=el("playerList").hidden;
}
el("joinMode").onchange = updateJoinMode;
el("world").onchange = showWorld;
el("pack").onchange = () => {
  const picker = el("pack"), action = picker.value;
  if (action === "browse" || action === "mods") {
    picker.selectedIndex = Number(picker.dataset.current || 0);
    showMods(action === "mods" ? "sources" : "packs");
  } else describePack();
};
el("version").onchange = describePack;
el("accepted").onchange = updateButtons;
on("import",async () => {
  const result = await call("import");
  if(result)finishPack(result);
});
el("mcQuickAccept").onchange=el("mcQuickNames").oninput=updateButtons;
on("mcQuickEula",()=>call("eula"));
on("mcRecommended",async () => {
  const accepted=el("mcQuickAccept").checked, names=el("mcQuickNames").value.trim();
  if (!accepted || el("mcQuick").hidden || !library.network.Address) return;
  const players=new Set(names.split(",").map(s=>s.trim().toLowerCase()).filter(Boolean));
  if(!players.size || players.size>12 || [...players].some(p=>!/^\w{3,16}$/.test(p)))
    throw Error("Enter 1 to 12 Java names of 3–16 letters, numbers or underscores.");
  const options=library.defaults;
  const created=await call("create",{Options:options,Name:newServerName("Survival",library.worlds),Pack:0,Version:library.versions[0].Version});
  el("mcQuickAccept").checked=false;
  await load(created.ID);
  if(!created.ID || selectedWorld()?.ID!==created.ID)throw Error("Reopen your new world to start it.");
  el("players").value=names;
  await startMinecraft(selectedWorld(),options,names,accepted,false);
});
on("submit",async () => {
  const world = selectedWorld();
  if (!world) {
    if(pendingDownload())throw Error("Check your saved pack before creating a server.");
    const created = await call("create",{Options:readSettings(),Name:el("name").value,Pack:el("pack").selectedIndex,Version:el("version").value});
    await load(created.ID);
    el("name").value = "";
    el("players").focus();
    return;
  }
  const anyone = el("joinMode").value === "anyone";
  const players = el("players").value;
  await startMinecraft(world,readSettings(),players,el("accepted").checked,anyone);
});
async function startMinecraft(world,options,players,accepted,anyone) {
  await call("start",{Options:options,ID:world.ID,Players:players,Accepted:accepted,Anyone:anyone});
  world.Options=options;
  world.Anyone = anyone;
  if (!anyone) world.Players = players.split(",").map(name => name.trim());
  await refresh();
  window.scrollTo(0,0);
}
for (const id of ["install","launch"]) on(id,async () => {
  await call(id,{ID:selected});
  el("toolStatus").textContent = "Request sent to Steam. Finish setup and manage this game in its own window.";
});
for (const id of ["java","eula","network","save","stop"]) on(id,async () => {await call(id); await refresh();});
function copyText(value) {
  const field = document.createElement("textarea");
  field.value = value;
  document.body.append(field);
  field.select();
  const ok = document.execCommand("copy");
  field.remove();
  if (!ok) throw Error("Copy the address shown above.");
  }
on("copy",async () => {
  copyText(address);
  el("copy").textContent = "Copied";
  setTimeout(() => el("copy").textContent = "Copy LAN address",1800);
});
async function refresh() {
  const s = await call("status");
  const wasActive = active;
  active = !["stopped","failed"].includes(s.state);
  if(wasActive && !active && library) await load(el("world").value);
  address = s.address || "";
  el("liveBar").hidden=s.state==="stopped";
  el("nightHeading").textContent="Minecraft · "+s.state[0].toUpperCase()+s.state.slice(1);
  el("activity").textContent = [address,s.message].filter(Boolean).join(" · ");
  el("mcOnline").hidden = !address || s.state!=="running";
  el("copy").hidden = !address || s.state==="trial";
  inviteButton(el("copy"), "Minecraft Java "+s.version, s.state==="running" ? address : "", "Choose Multiplayer → Direct Connection.");
  el("mcControls").hidden = s.state!=="running";if(el("mcPanel")?.open)updateMcPanel(s);
  el("save").hidden = s.state !== "running";
  el("stop").hidden = !active;
  el("stop").textContent = s.state === "preparing" ? "Cancel start" : "Save and stop";
  updateButtons();
}
window.addEventListener("focus",async () => {
  if (library) showNetwork(await call("library"));
});
function inviteButton(after,game,endpoint,hint="") {
  let button=after.invite;
  if (!button) {
    button=document.createElement("button");
    button.type="button";
    button.className="nightButton";
    button.textContent=after.id==="copy"?"Copy LAN invite":"Copy invite";
    after.after(button);
    after.invite=button;
  }
  button.hidden=!endpoint;
  button.onclick=()=>{
    const message=[game+" is running.",endpoint.startsWith("Join code") ? endpoint : "Home network address: "+endpoint,hint].filter(Boolean).join("\n");
    try {copyText(message);button.textContent="Copied";}
    catch {button.textContent="Copy failed";report(message);}
    setTimeout(()=>button.textContent=after.id==="copy"?"Copy LAN invite":"Copy invite",1800);
  };
}
for(const id of ["openFriend","returnFriend"]) on(id,async()=>{
  const value=el("friendLink").value.trim();
  el("friendLink").value="";
  try {
    if (id==="openFriend" && !value) throw Error("Paste your private home invitation first.");
    await call("openFriends",{Name:id==="openFriend"?value:""});
    el("pairNotice").textContent="Continue in your browser. Only the host address is saved here.";
  } catch(e) {el("pairNotice").textContent=String(e);}
});
function initializeDashboard(){
 el('openPackHelper').onclick=async()=>{try{await call("packHelper");el("helperMsg").textContent="Check your browser. Paste the host’s code there and review the pack before importing."}catch(e){el("helperMsg").textContent=String(e)}}
  const friendsPanel=startCommunity(communityRequest,null,()=>call("getPrism"));
  el("mcOnline").onclick=()=>{
    visit("paired","Friends & chat");
    friendsPanel.navigate("friends");
    friendsPanel.refresh();
  };
  renderFriends(el("access"));
  setupNavigation();
  load("").then(()=>{
    for(const init of [initNights,initStory,initTrials,initBackups,initMods,initTerraria,initPrismTools,initSources,initExport]){
      try{Promise.resolve(init()).catch(report)}catch(error){report(error)}
    }
    for(const area of document.querySelectorAll(".workArea:not([hidden])>details")) area.open=true;
    if(home())refreshSaved();
  }).then(refresh).catch(report);
  setInterval(() => refresh().catch(report),1500);
}


let mcSession="",mcAction=""
const mcPanel=document.createElement("dialog")
mcPanel.id="mcPanel"
mcPanel.innerHTML='<form method="dialog"><button style="float:right">Close</button></form><h2></h2><p id="mcState"></p><div style="display:grid;grid-template-columns:1fr 1fr;gap:9px"></div><p role="status" id="mcReply"></p>'
document.body.append(mcPanel)
const mcRequest=Name=>call("controls",{ID:mcSession,Name})
async function updateMcPanel(s){
 el("mcState").textContent=[s.state,s.address].filter(Boolean).join(" · ")
 if(s.state!=="running"){mcPanel.close();return}
 try{
 const info=await mcRequest("current")
 if(info?.id!==mcSession){mcPanel.close();return}
 if(mcAction&&mcAction!=="backup")el("mcReply").textContent=await mcRequest("read")
 }catch(e){el("mcReply").textContent=String(e)}
}
for(const [key,label] of Object.entries({players:"List players",ticks:"Tick rate",save:"Save world",backup:"Check backup",day:"Set day",night:"Set night",clear:"Clear skies",rain:"Make it rain",restart:"Restart",stop:"Save and stop"})){
 const b=document.createElement("button");b.className="nightButton";b.textContent=label
 b.onclick=async()=>{
 if(!["players","ticks","backup","save"].includes(key)&&!confirm(label+" for "+mcPanel.querySelector("h2").textContent+"?"))return
 try{mcAction=key;el("mcReply").textContent=await mcRequest(key)||"";if(["restart","stop"].includes(key))mcPanel.close()}
 catch(e){el("mcReply").textContent=String(e)}
 }
 mcPanel.querySelector("div").append(b)
}
on("mcControls",async()=>{
 const info=await mcRequest("current");if(!info)return
 mcSession=info.id;mcAction="";el("mcReply").textContent=""
 mcPanel.querySelector("h2").textContent=info.name
 mcPanel.showModal();await refresh()
})
const manage=document.createElement("details")
manage.innerHTML='<summary>Manage a player</summary><input maxlength="16" placeholder="Exact Minecraft name"><select><option value="kick">Kick</option><option value="creative">Creative</option><option value="survival">Survival</option><option value="spectator">Spectator</option><option value="adventure">Adventure</option><option value="op">Make operator</option><option value="deop">Remove operator</option></select><button class="nightButton">Apply</button>'
mcPanel.append(manage)
manage.querySelector("button").onclick=async()=>{
 const name=manage.querySelector("input").value.trim(),op=manage.querySelector("select")
 if(!/^[A-Za-z0-9_]{3,16}$/.test(name)){el("mcReply").textContent="Enter the exact Minecraft name.";return}
 if(!confirm(op.selectedOptions[0].text+" · "+name+"?"+(op.value==="op"?" This grants server administration rights.":"")))return
 try{mcAction=op.value;el("mcReply").textContent=await mcRequest(op.value+":"+name)}catch(e){el("mcReply").textContent=String(e)}
}
