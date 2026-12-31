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
el("hostLogin").onclick=()=>el("communityNav").click();
el("hostGuest").onclick=()=>{
  el("hostEntry").hidden=true;
  document.querySelector(".games button")?.focus();
};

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


const technicServers = [
  {slug:"tekkit-2",name:"Tekkit 2 1.2.6",size:216},
  {slug:"hexxit-ii",name:"Hexxit II 1.6.1",size:271}
];
function technicServer(pack) {
  if(pack?.Game!=="1.12.2" || pack.LoaderFamily!=="forge" || pack.Loader!=="14.23.5.2860" ||
     pack.ClientRelease || pack.SyncCode || pack.Mods?.length) return;
  return technicServers.find(t=>t.name===pack.Name);
}
function chosenTechnic() {
  return !el("world").value && technicServer(library?.packs[el("pack").selectedIndex]);
}
window.hostReviewedPack = async slug => {
  if(!library || pending || active) throw Error("Finish the current task or stop your active server first.");
  const index = library.packs.findIndex(pack=>technicServer(pack)?.slug===slug && !!slug);
  selectGame("minecraft");
  el("world").value="";
  showWorld();
  el("pack").selectedIndex=index;
  if(index<1 || !library.packVersions?.some(v=>v.Version==="1.12.2" && v.Java===8)) {
    el("pack").selectedIndex=-1;
    el("requirements").textContent="";
    updateButtons();
    report("This server release is unavailable. Reopen Game Harbor or choose another modpack.");
    return;
  }
  describePack();
  el("name").value=newServerName(library.packs[index].Name,library.worlds);
  suggestPackMemory();
  el("pack").focus();
};
function pendingDownload(){
  return el("pack").selectedIndex<0 || el("pack").value.startsWith("download:");
}
function quickMinecraftAvailable(){
  return selected==="minecraft" && !active && !el("world").value && el("pack").selectedIndex===0 &&
    el("version").value===library?.versions?.[0]?.Version;
}
function updateButtons() {
  el("mcQuick").hidden=!quickMinecraftAvailable();
  if(el("mcQuick").hidden)el("mcQuickAccept").checked=false;
  const version=library?.versions?.[0]?.Version;
  el("mcQuickNote").textContent=!library?.network?.Address ? "Choose your home network in Network settings." :
    !version ? "Minecraft version unavailable. Reopen Game Harbor." :
    "Vanilla "+version+" · Easy · 6 players · 4 GB · Until stopped.";
  const quickAnyone=el("mcQuickJoinMode").value==="anyone";
  el("mcQuickPlayerList").hidden=quickAnyone;
  el("mcQuickAccessNote").textContent=quickAnyone ?
    "Players need a Minecraft Java account and the server address. Use Invite online to share across homes." :
    "Only the Minecraft Java accounts you list can join.";
  el("mcRecommended").disabled=el("mcQuick").hidden || pending || !version || !library?.network?.Address || !el("mcQuickAccept").checked || (!quickAnyone && !el("mcQuickNames").value.trim());
  const setup=chosenTechnic();
  el("submit").disabled = pending || active || !library || pendingDownload() ||
    ((!!el("world").value || setup) && !el("accepted").checked) ||
    !!(setup && (!el("technicTrust").checked || !library.network.Address || el("version").value!=="1.12.2"));
  el("technicTrust").disabled=pending;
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
  return ({forge:"Forge",neoforge:"NeoForge",fabric:"Fabric",quilt:"Quilt"})[p.LoaderFamily || "fabric"] || p.LoaderFamily;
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
  const world=selectedWorld();
  const pack = world?.Pack || library.packs[picker.selectedIndex];
  const technic = technicServer(pack);
  el("technicReview").hidden=!technic;
  el("technicConsent").hidden=!!world;
  el("technicProgress").textContent="";
  el("technicTrust").checked=false;
  el("nameHelp").hidden=!!technic;
  el("access").hidden=!world && !technic;
  if(!world)el("accepted").checked=false;
  if(technic){
    el("technicTitle").textContent=technic.name+" · Forge "+pack.Loader;
    el("technicPlayers").textContent="Once the server is running, choose Join my server to play "+technic.name+". Choose Invite online to play with a friend.";
  }
  const hint=el("downloadHint");
  el("verifyDownload").hidden=!file || !!file.Reason;
  el("verifyDownload").textContent="Check server options";
  el("submit").textContent=selectedWorld() ? "Start server" : "Create server";
  if(file){
    updateButtons();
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
  if (!pack) return updateButtons();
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
  else if (!version.value) version.selectedIndex=0;
  if (!selectedWorld() && pack.Game) el("submit").textContent=pack.Loader ? "Create with this pack" : "Create vanilla server";
  if (technic && !world) el("submit").textContent="Install and start server";
  updateButtons();
  el("savedPackTitle").textContent=pack.Name;
  el("versionField").hidden=!!pack.Game;
  el("chosenVersion").hidden=!pack.Game;
  el("chosenVersion").textContent=pack.Game?(selectedWorld()?"Minecraft "+pack.Game+" · Saved with this world":"Minecraft "+pack.Game+" selected automatically"):"";
  el("packResult").hidden=true;
  el("version").disabled = !!pack.Game||!!selectedWorld();
  const release = packRelease || library.versions.find(v => v.Version === version.value);
  if (technic) {
    el("requirements").textContent="First setup needs an internet connection for Java 8, the "+technic.size+" MB server pack and matching player files. Allow several minutes.";
    return;
  }
  const detail = pack.ClientRelease ? "This server runs vanilla Minecraft. Friends can join without mods. For the optional player pack, import the .mrpack into a new Prism profile." : pack.Loader ? packLoader(pack) + " " + pack.Loader + " · " + (pack.Mods || []).length + " listed mods. Client-only files stay off the server." :
    pack.Name === "Vanilla" ? "Use the same Minecraft version on each PC." : "Client pack only. The server runs matching vanilla Minecraft.";
  el("requirements").textContent = detail + " Game Harbor sets up Java " + release.Java +
    (["forge","neoforge","quilt"].includes(pack.LoaderFamily) ? " and the loader" : "") +
    " automatically. Stay online for first setup." +
    (pack.ServerDefaults ? " This server uses default settings. Pack overrides, textures and shaders stay on players’ PCs." : "") + (pack.Loader ? " Only use trusted mods." : "");
}
let customMemory = false, suggestedMemory = false;
for(const id of ["RAM","serverProfile"])el(id).addEventListener("change",()=>{customMemory=true});
function suggestPackMemory(){
  const paired=!!chosenTechnic();
  if(customMemory || paired===suggestedMemory)return;
  const field=el("RAM");
  if(field.value===(paired?"4":"6")){
    field.value=paired?"6":"4";
    suggestedMemory=paired;
  }
}
function showWorld() {
  customMemory=suggestedMemory=false;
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
  const packs = world ? [world.Pack] : library.packs;
  populatePacks(packs, !!world);
  describePack();
  showSettings(world);
  updateButtons();
}
function showNetwork(data) {
  const ip = data.network.Address;
  library.network=data.network;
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
  el("joinAccessNote").hidden = !el("playerList").hidden;
  if(el("friendProfiles"))el("friendProfiles").hidden=el("playerList").hidden;
}
el("joinMode").onchange = updateJoinMode;
el("world").onchange = showWorld;
el("pack").onchange = () => {
  const picker = el("pack"), action = picker.value;
  if (action === "browse" || action === "mods") {
    picker.selectedIndex = Number(picker.dataset.current || 0);
    showMods(action === "mods" ? "sources" : "packs");
  } else {describePack();suggestPackMemory();}
};
el("version").onchange = describePack;
el("accepted").onchange = el("technicTrust").onchange = updateButtons;
on("import",async () => {
  const result = await call("import");
  if(result)finishPack(result);
});
el("mcQuickJoinMode").onchange=el("mcQuickAccept").onchange=el("mcQuickNames").oninput=updateButtons;
on("mcQuickEula",()=>call("eula"));
on("mcRecommended",async () => {
  const accepted=el("mcQuickAccept").checked, names=el("mcQuickNames").value.trim();
  if (!accepted || !quickMinecraftAvailable() || !library.network.Address) return;
  const players=new Set(names.split(",").map(s=>s.trim().toLowerCase()).filter(Boolean));
  const anyone=el("mcQuickJoinMode").value==="anyone";
  if(!anyone && (!players.size || players.size>12 || [...players].some(p=>!/^\w{3,16}$/.test(p))))
    throw Error("Enter 1 to 12 Java names of 3–16 letters, numbers or underscores.");
  const options=library.defaults;
  const created=await call("create",{Options:options,Name:newServerName("Survival",library.worlds),Pack:0,Version:library.versions[0].Version});
  el("mcQuickAccept").checked=false;
  await load(created.ID);
  if(!created.ID || selectedWorld()?.ID!==created.ID)throw Error("Reopen your new world to start it.");
  el("players").value=names;
  await startMinecraft(selectedWorld(),options,anyone?"":names,accepted,anyone);
});
on("submit",async () => {
  const world = selectedWorld();
  if (!world) {
    if(pendingDownload())throw Error("Check your saved pack before creating a server.");
    const setup=chosenTechnic();
    const anyone=el("joinMode").value==="anyone", players=el("players").value;
    const request={Options:readSettings(),Name:el("name").value,Pack:el("pack").selectedIndex,Version:el("version").value};
    if(setup){
      if(!el("accepted").checked || !el("technicTrust").checked || active) return;
      if(request.Version!=="1.12.2" || !library.network.Address)throw Error("Check your network and pack version.");
      if(!request.Name.trim())throw Error("Give your server a name.");
      if(!anyone && !players.trim())throw Error("Enter your Minecraft Java name and your friends’ names.");
      if(typeof window.prepareMatchingClient!=="function" ||
        !window.harborServerPacks?.some(p=>p.id===setup.slug && p.name+" "+p.version===setup.name))
        throw Error("Matching client setup is unavailable. Reopen Game Harbor.");
      updateButtons();
      const progress=text=>el("technicProgress").textContent=text;
      progress("Checking the matching Prism instance…");
      const controls=[el("options"),el("access"),el("name")];
      controls.forEach(field=>field.inert=true);
      try {
        await window.prepareMatchingClient(setup.slug,progress);
      } catch(error) {
        progress("Client setup failed. Check the message above and try again.");
        throw error;
      } finally {
        controls.forEach(field=>field.inert=false);
      }
      if(active || selected!=="minecraft" || chosenTechnic()!==setup || !el("accepted").checked || !el("technicTrust").checked)
        throw Error("Settings changed. Review your server before starting.");
      progress("Client ready. Creating your server…");
    }
    const created = await call("create",request);
    await load(created.ID);
    el("name").value = "";
    if(setup){
      if(!created.ID || selectedWorld()?.ID!==created.ID || technicServer(selectedWorld().Pack)!==setup)
        throw Error("Could not verify this world’s pack. Reopen your saved server.");
      el("players").value=players;
      el("joinMode").value=anyone?"anyone":"list";
      updateJoinMode();
      await startMinecraft(selectedWorld(),request.Options,players,true,anyone);
      return;
    }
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
function serverHealthText(health) {
  if (!health) return '';
  const {uptime, cpu, ram, disk} = health;
  const minutes = Math.floor(uptime / 60);
  const age = minutes ? (minutes >= 60 ? Math.floor(minutes / 60) + 'h ' : '') + minutes % 60 + 'm' : uptime + 's';
  const values = ['Up ' + age];
  if (cpu != null) values.push((cpu / 100).toFixed(2) + ' CPU cores');
  if (ram != null) values.push((ram / 2**30).toFixed(2) + ' GiB RAM');
  if (disk != null) values.push((disk / 2**30).toFixed(1) + ' GiB disk free');
  return values.join(' · ');
}

// Health history. Keep this block identical in the Linux and Windows dashboards.
// Points are readings the host reported while this page was open. Nothing is saved or filled in.
const healthLimits = {window:600, points:120, gap:20, settle:180, needed:20};
function recordHealth(samples, health) {
  if (!health || !Number.isFinite(health.uptime)) return samples;
  const {uptime, cpu = null, ram = null, budget = 0, warnings} = health;
  const last = samples.at(-1);
  if (last?.uptime === uptime) return samples;
  const kept = last && uptime < last.uptime ? [] : samples; // A lower uptime is a new run.
  const lag = (warnings || []).some(text => text.startsWith('Minecraft fell behind'));
  return [...kept, {uptime, cpu, ram, budget, lag}]
    .filter(sample => uptime - sample.uptime <= healthLimits.window).slice(-healthLimits.points);
}
const healthValues = (samples, key) => samples.map(sample => sample[key]).filter(value => value != null);
const healthMean = values => values.reduce((sum, value) => sum + value, 0) / values.length;
const healthGiB = bytes => (bytes / 2**30).toFixed(2) + ' GiB';

// Break the line wherever a reading is missing or the page was not polling.
function healthSegments(samples, key) {
  const lines = [];
  let last = null;
  for (const sample of samples) {
    if (sample[key] == null) { last = null; continue; }
    if (!last || sample.uptime - last.uptime > healthLimits.gap) lines.push([]);
    lines.at(-1).push(sample);
    last = sample;
  }
  return lines;
}
function healthChart(samples, key, label, color, top, limit) {
  const segments = healthSegments(samples, key);
  if (!segments.length) return '<p>' + label + ' readings unavailable.</p>';
  const end = samples.at(-1).uptime;
  const y = value => (46 - value / top * 42).toFixed(1);
  const lines = segments.map(points => {
    const line = points.map(point =>
      (296 - (end - point.uptime) / healthLimits.window * 292).toFixed(1) + ',' + y(point[key]));
    if (line.length === 1) line.push(line[0]); // Round caps draw a lone reading as a dot.
    return '<polyline points="' + line.join(' ') + '" fill="none" stroke="' + color +
      '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>';
  }).join('');
  const guide = limit ? '<line x1="4" x2="296" y1="' + y(limit) + '" y2="' + y(limit) +
    '" stroke="#ffc2d3" stroke-dasharray="5 4"/>' : '';
  return '<svg role="img" aria-label="' + label + ' over the last 10 minutes" viewBox="0 0 300 50" ' +
    'style="display:block;width:100%;max-width:420px;height:auto;margin-top:8px">' +
    '<line x1="4" x2="296" y1="46" y2="46" stroke="#66708f"/>' + guide + lines + '</svg>';
}
function healthTrend(values) {
  if (values.length < 12) return '';
  const part = Math.floor(values.length / 4);
  const change = healthMean(values.slice(-part)) - healthMean(values.slice(0, part));
  return Math.abs(change) < 2**28 ? ', steady' :
    (change > 0 ? ', rising ' : ', falling ') + healthGiB(Math.abs(change));
}
// Java's heap limit is 1 GB below the budget on both systems.
function healthSizing(samples) {
  const budget = samples.at(-1)?.budget;
  if (!(budget > 0) || !healthValues(samples, 'ram').length) return '';
  const settled = samples.filter(sample => sample.uptime >= healthLimits.settle && sample.ram != null);
  if (settled.length < healthLimits.needed) return 'Sizing guidance needs a few minutes of readings after startup.';
  const peak = Math.max(...healthValues(settled, 'ram'));
  const lag = settled.some(sample => sample.lag);
  const used = 'RAM peaked at ' + healthGiB(peak) + ' of the ' + budget + ' GB budget. ';
  if (peak >= (budget - .5) * 2**30) {
    if (!lag) return used + 'Java can hold memory it no longer needs. Raise the budget only if lag or memory errors repeat.';
    const next = [3,4,6,8].find(size => size > budget);
    return used + 'Minecraft also fell behind. ' + (next ? 'If this repeats, try ' + next +
      ' GB next time if this PC has memory to spare.' : 'If this repeats, lower view distance or use fewer mods.');
  }
  if (peak < (budget - 1) * 2**30) {
    return used + (lag ? 'Minecraft fell behind with RAM to spare, so more is unlikely to help. Lower simulation distance first.' :
      'There is room to spare. More RAM is unlikely to help.');
  }
  return used + (lag ? 'Minecraft fell behind. Lower simulation distance first, then review RAM if this repeats.' :
    'The budget suits recent activity.');
}
function healthHistoryHTML(samples) {
  if (!samples.length) return '';
  const {uptime, budget} = samples.at(-1);
  const span = uptime - samples[0].uptime;
  const cpu = healthValues(samples, 'cpu'), ram = healthValues(samples, 'ram');
  const cpuText = cpu.length ? 'CPU · average ' + (healthMean(cpu) / 100).toFixed(2) + ', peak ' +
    (Math.max(...cpu) / 100).toFixed(2) + ' cores' : '';
  const ramText = ram.length ? 'RAM · peak ' + healthGiB(Math.max(...ram)) + healthTrend(ram) +
    (budget > 0 ? ' · Dashed line is the ' + budget + ' GB budget' : '') : '';
  const sizing = healthSizing(samples);
  return '<p>' + (samples.length === 1 ? '1 reading' : samples.length + ' readings over ' +
      (span < 60 ? span + 's' : Math.floor(span / 60) + 'm')) + '. Kept only while this page is open.</p>' +
    healthChart(samples, 'cpu', 'CPU', '#88f6cf', Math.max(100, ...cpu)) + (cpuText && '<p>' + cpuText + '</p>') +
    healthChart(samples, 'ram', 'RAM', '#c4abff', Math.max(2**30, budget * 2**30, ...ram), budget * 2**30) +
    (ramText && '<p>' + ramText + '</p>') + (sizing && '<p data-sizing>' + sizing + '</p>');
}
// End of health history.

let healthSamples = [];
function showHealthHistory(s) {
  // Keep the last readings after a failure. The next start begins an empty history.
  const samples = ["stopped","preparing"].includes(s.state) ? [] : recordHealth(healthSamples, s.health);
  el("serverHistory").hidden = !samples.length;
  if (samples !== healthSamples) el("serverHistoryBody").innerHTML = healthHistoryHTML(samples);
  healthSamples = samples;
}

el("joinMyServer").onclick=async()=>{
  const button=el("joinMyServer"),status=el("joinMyServerStatus"),ID=button.dataset.session;
  if(!ID||button.hidden||button.disabled)return;
  button.disabled=true;
  status.textContent="Checking your Minecraft profile and server mods…";
  try{
    let result=await call("joinMyServer",{ID});
    while(result?.job){
      await new Promise(done=>setTimeout(done,350));
      result=await call("prismTools",{ID:"poll",Players:JSON.stringify({Job:result.job})});
    }
    if(!result?.requested)throw Error("Could not confirm the Minecraft launch request.");
    if(button.dataset.session===ID)status.textContent="Minecraft launch requested. Sign in if prompted and confirm the connection in Minecraft.";
  }catch(error){
    if(button.dataset.session===ID)status.textContent=String(error);
  }finally{button.disabled=false}
};

async function refresh() {
  const s = await call("status");
  const wasActive = active;
  active = !["stopped","failed"].includes(s.state);
  if(wasActive && !active && library) await load(el("world").value);
  address = s.address || "";
  el("liveBar").hidden=s.state==="stopped";
  el("nightHeading").textContent="Minecraft · "+s.state[0].toUpperCase()+s.state.slice(1);
  el("activity").textContent = [address,s.message].filter(Boolean).join(" · ");
  el("serverHealth").textContent = serverHealthText(s.health);
  showHealthHistory(s);
  const warning = (s.health?.warnings || []).join(" ");
  if (el("serverWarning").textContent !== warning) el("serverWarning").textContent = warning;
  el("mcOnline").hidden = !address || s.state!=="running";
  el("copy").hidden = !address || s.state==="trial";
  const livePack = s.state==="running" && s.version==="1.12.2" &&
    (technicServers.find(t=>t.name===s.joinPack) || library && technicServer(selectedWorld()?.Pack));
  const join=el("joinMyServer"),session=livePack&&s.joinPack===livePack.name&&address&&s.joinID||"";
  if(join.dataset.session!==session)el("joinMyServerStatus").textContent="";
  join.dataset.session=session;join.hidden=!session;
  el("livePack").textContent=livePack?livePack.name+(session?" · Join with the matching Minecraft profile.":" · Check that your server mods match this release."):"";
  inviteButton(el("copy"), "Minecraft Java "+s.version, s.state==="running" ? address : "",
    (livePack?"Launch "+livePack.name+" in Prism. ":"")+"Choose Multiplayer → Direct Connection.");
  el("mcControls").hidden = s.state!=="running";if(el("mcPanel")?.open)updateMcPanel(s);
  el("save").hidden = s.state !== "running";
  el("stop").hidden = !active;
  el("stop").textContent = s.state === "preparing" ? "Cancel start" : "Save and stop";
  updateButtons();
}
window.addEventListener("focus",async () => {
  if (library) showNetwork(await call("library"));
});
// A click asks the native host to inspect all running LAN servers. It never
// passes page data such as a server address or executable to the reviewer.
function firewallButton(after,ready) {
  let button=after.firewall;
  if(!button && ready){
    button=document.createElement("button");
    button.type="button";
    button.className="nightButton";
    button.textContent="Review firewall";
    button.title="Check Windows Firewall for running servers and Game Night on your home network";
    button.onclick=async()=>{
      if(button.hidden || button.disabled)return;
      button.disabled=true;
      report("");
      try {await call("reviewFirewall")}
      catch(error){report(error)}
      finally{button.disabled=false}
    };
    after.after(button);
    after.firewall=button;
  }
  if(button)button.hidden=!ready;
}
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
  firewallButton(button,endpoint && !endpoint.startsWith("Join code ") && !endpoint.startsWith("127."));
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
  el("accountNav").onclick=()=>{
    visit("paired","Account");
    friendsPanel.navigate("profile");
    friendsPanel.refresh();
  };
  el("joinNav").onclick=()=>{
    visit("paired","Join game");
    friendsPanel.navigate("join");
    friendsPanel.refresh();
  };
  el("communityNav").addEventListener("click",()=>friendsPanel.navigate("friends"));
  el("mcOnline").onclick=()=>{
    visit("paired","Friends & chat");
    friendsPanel.navigate("friends");
    friendsPanel.refresh();
  };
  renderFriends(el("access"));
  setupNavigation();
  const receiveInvite=async()=>{
    try{
      const link=await call("takeDesktopInvite");
      if(link){
        el("joinNav").click();
        friendsPanel.offerInvite(link);
      }
    }catch(e){report(e)}
  };
  window.addEventListener("harborInvite",receiveInvite);
  receiveInvite();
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
