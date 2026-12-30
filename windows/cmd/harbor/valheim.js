async function renderValheim(container) {
  if (container.dataset.initialized) return;
  container.dataset.initialized = "true";
  container.innerHTML = `
    <div class="config">
      <div>
        <h2>Valheim worlds</h2>
        <label>Server profile<select id="vhProfile"></select></label>
        <label>Server name<input id="vhName" maxlength="40" placeholder="Viking retreat"></label>
        <label>Players<select id="vhNetwork"><option value="lan">Home network</option><option value="crossplay">Online · Crossplay</option></select></label>
        <label>Mods<select id="vhModPack"><option value="">Vanilla · no mods</option><option value="bedtime">Bedtime · server only</option><option value="repair">Village upkeep · repair nearby buildings</option><option value="builder">Builders · repair and craft from containers</option></select></label>
        <p id="vhModsNote"></p>
        <div id="vhGale"></div>
        <button id="vhPlayer" type="button" class="nightButton" hidden>Save Windows player ZIP</button>
        <details><summary>World rules &amp; automatic saves</summary>
          <label>World preset<select id="vhPreset"><option value="">Keep world rules</option>
          <option value="normal">Normal</option><option value="casual">Casual</option><option value="easy">Easy</option><option value="hard">Hard</option>
          <option value="hardcore">Hardcore</option><option value="immersive">Immersive</option><option value="hammer">Hammer</option></select></label>
          <small>A preset replaces this world’s previous modifiers on every start.</small>
          <label>Save every<select id="vhSaveInterval"><option value="300">5 minutes</option><option value="600">10 minutes</option><option value="900">15 minutes</option><option value="1800">30 minutes</option></select></label>
          <label>Automatic backups<select id="vhAutoBackups"><option>2</option><option>4</option><option>8</option><option>12</option></select></label>
        </details>
        <label>Duration<select id="vhHours"><option value="0">Until stopped</option><option value="1">1 hour</option><option value="2">2 hours</option><option value="4">4 hours</option></select></label>
        <label><span id="vhPasswordLabel"></span><input type="password" id="vhPass" maxlength="64" autocomplete="off"></label>
        <div class="row"><button class="nightButton" id="vhSave">Save profile</button><button class="nightButton primary" id="vhStart">Start server</button></div>
      </div>
      <div>
        <h2>Host on this PC</h2>
        <p id="vhInfo"></p>
        <div class="row"><button class="nightButton" id="vhInstall">Install with Steam</button><button class="nightButton" id="vhRefresh">Refresh</button></div>
        <details id="vhRecovery" hidden><summary>Restore a backup</summary>
          <p>This makes a new world. Your original save stays in place.</p>
          <label>Backup<select id="vhBackup"></select></label>
          <label>Name for the copy<input id="vhCopyName" maxlength="40" autocomplete="off"></label>
          <button id="vhRestore" class="nightButton" type="button">Restore as a new world</button>
        </details>
        <p role="status" id="vhFeedback" style="overflow-wrap:anywhere;user-select:text"></p>
        <p role="status" id="vhStatus"></p>
        <button class="nightButton" id="vhStop" hidden>Save and stop</button>
      </div>
    </div>`;
  const field = id => container.querySelector("#vh" + id);
  const request = (ID, data={}) => call("valheim", {ID, Players:JSON.stringify(data)});
  const compareGale=window.harborGale?.(field("Gale"));
  let profiles = [];
  let installed = false;
  let running = false;
  let busy = false;
  let current = {};
  const draw = mountServerControls(container,"Valheim",field("Start"),field("Stop"),async ID=>{
    const path=await request("backup",{Profile:profiles.find(p=>p.ID===ID)});
    await backups();
    return path;
  },()=>{
    if(!installed || busy || running)return;
    field("Profile").value="";
    choose();
    field("Name").value=freshName();
    field("Start").click();
  });
  const freshName=()=>newServerName("Viking Retreat",profiles);
  container.querySelector(".config").before(field("Feedback"),field("Status"));
  let readID=0;
  async function backups(){
    const serial=++readID, profile=profiles.find(p=>p.ID===field("Profile").value);
    field("Recovery").hidden=!profile;
    field("Backup").replaceChildren(new Option("No backups saved",""));
    field("CopyName").value=profile ? profile.Name.slice(0,35)+" copy" : "";
    field("Restore").disabled=true;
    if(!profile) return;
    const rows=await request("backups",{Profile:profile});
    if(serial!==readID || field("Profile").value!==profile.ID) return;
    if(rows.length) field("Backup").replaceChildren(...rows.map(stamp=>new Option(
      stamp.replace(/^(\d{4})(\d{2})(\d{2})-(\d{2})(\d{2})(\d{2})-/,"$1-$2-$3 · $4:$5:$6 · "),stamp)));
    describe();
  }
  const needsClient=key=>key==="repair" || key==="builder";
  function playerHint(key){
    if(!needsClient(key))return key==="bedtime"?"Bedtime 1.1.0 runs on the server. Friends can play without mods.":"No player mods required.";
    return "On each PC, use BepInExPack_Valheim 5.4.2360, AzuAreaRepair 1.1.7"+
      (key==="builder"?" and AzuCraftyBoxes 1.8.19":"")+". PC mods may prevent console players from joining.";
  }
  function describe() {
    const online = field("Network").value === "crossplay";
    field("PasswordLabel").textContent = online ? "Server password · 5 or more characters" : "Server password (optional)";
    field("Info").textContent = installed ?
      (online ? "Share the join code and password privately once the server is running." : "Share the address with players on your home network once the server is running.") :
      "Install Valheim Dedicated Server in Steam. When the download finishes, choose Refresh.";
    field("Start").disabled = !installed || running || busy;
    field("Install").hidden = installed;
    const mod=field("ModPack").value;
    compareGale?.((running ? current.ModPack : mod) || "vanilla");
    field("ModsNote").textContent=playerHint(mod);
    field("Player").hidden=!needsClient(mod);
    field("Player").disabled=busy;
    field("Restore").disabled=running || busy || !field("Backup").value;
    for (const key of ["Save","Profile","Name","Network","Pass","Hours","ModPack","Preset","SaveInterval","AutoBackups"]) field(key).disabled=running || busy;
    const profile=profiles.find(p=>p.ID===(running ? current.ID : field("Profile").value));
    draw({fresh:freshName(),working:busy,profile:running ? profile || {Name:current.Name} : profile,busy:running,stopping:current.Status==="Saving and stopping…",
          endpoint:current.Status==="Running" ? current.Join : "",started:current.Started,installed,
          hint:playerHint(running ? current.ModPack : mod)+" Ask the host privately if a password is required."});
  }
  function choose() {
    const profile = profiles.find(p => p.ID === field("Profile").value);
    field("Name").value = profile?.Name || "";
    field("Hours").value = profile?.Hours || 0;
    field("ModPack").value = profile?.ModPack || "";
    field("Preset").value = profile?.Preset || "";
    field("SaveInterval").value = profile?.SaveInterval || 1800;
    field("AutoBackups").value = profile?.AutoBackups || 4;
    backups().catch(error=>{field("Feedback").textContent=String(error);});
    field("Network").value = profile?.Network || "lan";
    field("Pass").value = "";
    describe();
  }
  async function refresh(id) {
    const data = await request("list");
    profiles = data.profiles;
    installed = data.installed;
    field("Profile").replaceChildren(new Option("New world", ""), ...profiles.map(p=>new Option(p.Name,p.ID)));
    field("Profile").value = id || "";
    describe();
  }
  async function status() {
    const state = await request("status");
    current=state;
    running = ["Starting…","Running","Saving and stopping…"].includes(state.Status) || state.Status?.startsWith("Could not send");
    if(running && state.ID && field("Profile").value!==state.ID){
      field("Profile").value=state.ID;
      choose();
    }
    field("Status").textContent = [state.Name,state.Status,state.Join].filter(Boolean).join(" · ");
    if(state.Status!=="Starting…" && field("Feedback").textContent.startsWith("Preparing a private server copy")) field("Feedback").textContent="";
    field("Stop").hidden = !running;
    describe();
  }
  async function save(start) {
    const profile = {ID:field("Profile").value,Name:field("Name").value,Hours:Number(field("Hours").value),Network:field("Network").value,
          ModPack:field("ModPack").value,Preset:field("Preset").value,SaveInterval:Number(field("SaveInterval").value),AutoBackups:Number(field("AutoBackups").value)};
    if(start && profile.ModPack && !confirm("Download verified BepInEx and Bedtime from Thunderstore and run them in a private server copy? "+
      playerHint(profile.ModPack)+" Mods run with your permissions. Continue only if you trust their authors.")) return;
    const saved = await request("save",{Profile:profile});
    await refresh(saved.ID);
    await backups();
    field("Feedback").textContent = "Profile saved.";
    if (start) {
      await request("start",{Profile:saved,Password:field("Pass").value,TrustMods:!!profile.ModPack});
      current={ID:saved.ID,Name:saved.Name,ModPack:saved.ModPack,Status:"Starting…"};
      field("Pass").value="";
      field("Feedback").textContent = profile.ModPack ? "Preparing a private server copy. Keep Game Harbor open." : "Start requested. Keep Game Harbor open to manage this world.";
      running = true;
    }
  }
  function bind(id, action) {
    field(id).onclick = async () => {
      if (busy) return;
      busy = true;
      describe();
      field("Feedback").textContent = "";
      try {await action();}
      catch (error) {field("Feedback").textContent = String(error);}
      finally {busy = false;describe();}
    };
  }
  field("Network").onchange = field("ModPack").onchange = describe;
  bind("Restore",async()=>{
    const Profile=profiles.find(p=>p.ID===field("Profile").value);
    if(!Profile || !field("Backup").value) return;
    const copy=await request("restore",{Profile,Backup:field("Backup").value,CopyName:field("CopyName").value});
    await refresh(copy.ID);
    choose();
    field("Feedback").textContent="Restored as "+copy.Name+". Start this copy when ready.";
  });
  bind("Player",async()=>{
    const ModPack=field("ModPack").value;
    if(!needsClient(ModPack))return;
    field("Feedback").textContent="Preparing the matching Windows player files…";
    const path=await request("playerPack",{Profile:{ModPack}});
    field("Feedback").textContent="Windows ZIP saved to "+path+". Close Valheim. Review these third-party mods before extracting into a clean copy of the game. No Steam files were changed.";
  });
  field("Profile").onchange = choose;
  bind("Save",()=>save(false));
  bind("Start",()=>save(true));
  bind("Install",()=>call("install",{ID:"valheim"}));
  bind("Stop",async()=>{
    await request("stop");
    current={...current,Status:"Saving and stopping…",Join:""};
    field("Status").textContent="Saving and stopping…";
  });
  bind("Refresh",()=>refresh(field("Profile").value));
  try {
    await refresh();
    field("Profile").value=profiles[0]?.ID || "";
    choose();
    await status();
  } catch(error) {field("Feedback").textContent = String(error);}
  const timer = setInterval(()=>{
    if (!container.isConnected) return clearInterval(timer);
    if (!container.hidden && !busy) status().catch(error=>{field("Feedback").textContent=String(error);});
  },2000);
}
