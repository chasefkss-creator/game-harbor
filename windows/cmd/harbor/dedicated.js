function newServerName(base, profiles) {
  const used=new Set(profiles.map(p=>p.Name?.toLowerCase()));
  let name=base, n=1;
  while(used.has(name.toLowerCase()))name=base+" "+(++n);
  return name;
}

function mountServerControls(container, game, start, stop, backup, recommend) {
  const panel = document.createElement("section");
  panel.setAttribute("aria-label", game + " server controls");
  panel.style.cssText = "margin:4px 0 16px;padding:18px;border-radius:16px;background:linear-gradient(115deg,#14283e,#231c43);border:1px solid #435276;overflow-wrap:anywhere";
  panel.innerHTML = `
    <div style="display:flex;gap:16px;align-items:center;flex-wrap:wrap">
      <div style="flex:1;min-width:165px">
        <small style="color:#91e3ff;letter-spacing:.13em;text-transform:uppercase"></small>
        <h2 style="margin:4px 0;font-size:22px"></h2>
      </div>
      <strong role="status" style="border-radius:20px;padding:7px 14px;background:#12192e">Checking…</strong>
    </div>
    <dl style="display:grid;grid-template-columns:repeat(auto-fit,minmax(140px,1fr));gap:12px;margin:16px 0">
      <div><dt>Connection</dt><dd></dd></div>
      <div><dt>Uptime</dt><dd></dd></div>
      <div><dt>Auto stop</dt><dd></dd></div>
    </dl>
    <div data-actions style="display:flex;gap:8px;flex-wrap:wrap">
      <button type="button" class="nightButton" hidden>Copy address</button>
      <button type="button" class="nightButton" disabled>Back up world</button>
    </div>
    <p aria-live="polite" style="color:#abeadf;user-select:text"></p>`;
  container.prepend(panel);
  panel.querySelector("small").textContent=game+" · This PC";
  const name=panel.querySelector("h2"), indicator=panel.querySelector("strong");
  const [connection,uptime,duration]=panel.querySelectorAll("dd");
  for (const label of panel.querySelectorAll("dt")) label.style.cssText="font-size:13px;color:#a8b6db";
  for (const value of [connection,uptime,duration]) value.style.cssText="font-weight:600;margin:4px 0;font-variant-numeric:tabular-nums;color:#ecedff;user-select:text";
  const [copy,archive]=panel.querySelectorAll("button"),note=panel.querySelector("p");
  panel.querySelector("[data-actions]").prepend(start,stop);
  const quick=document.createElement("section"), title=document.createElement("h2");
  const summary=document.createElement("p"), go=document.createElement("button");
  go.type="button";
  go.className="nightButton primary";
  go.dataset.recommended="";
  go.textContent="Start with recommended settings";
  go.disabled=true;
  go.onclick=recommend;
  quick.className="panel";
  quick.style.marginBottom="16px";
  quick.append(title,summary,go);
  container.prepend(quick);
  start.classList.remove("primary");
  let selected="", copying=false;
  archive.onclick=async()=>{
    if(copying || !selected) return;
    copying=true;
    archive.disabled=true;
    note.textContent="Copying the saved world…";
    try {note.textContent="Backup saved to "+await backup(selected);}
    catch(e){note.textContent=String(e);}
    finally{copying=false;archive.disabled=!selected;}
  };
  return ({profile, busy, stopping, endpoint, started, expires, installed, hint, fresh, working, custom})=>{
    quick.hidden=!!busy || !!custom;
    go.disabled=!!working || !installed || !!busy;
    title.textContent="New world · "+fresh;
    summary.textContent=!installed ? "Install the dedicated server in Steam first. Use the install button below." :
      game==="Valheim" ? "Vanilla · Automatic saves every 30 minutes. Home network · Until stopped. No password. Anyone who can reach the game ports can join. Keep port forwarding off." :
      "Standard · 8 players · No mods. Home network · Until stopped. A new server password is generated each time you start.";
    const code=endpoint?.startsWith("Join code ");
    if (selected!==(profile?.ID || "") && !copying) note.textContent="";
    if(endpoint && !copying && !note.textContent)note.textContent="Choose Copy invite and send it to your friends.";
    selected=profile?.ID || "";
    name.textContent=profile?.Name || "New world";
    indicator.textContent=stopping ? "Saving…" : endpoint ? "Running" : busy ? "Starting…" : installed ? "Stopped" : "Steam tool needed";
    indicator.style.color=endpoint ? "#93f4cf" : busy ? "#ffda96" : "#d3caff";
    connection.textContent=endpoint || (profile?.Network==="crossplay" ? "Crossplay" : "Home network");
    const seconds=Math.max(0,Math.floor((Date.now()-started)/1000));
    uptime.textContent=endpoint && started ? [Math.floor(seconds/3600),Math.floor(seconds/60)%60,seconds%60].map(v=>String(v).padStart(2,"0")).join(":") : "—";
    const deadline = expires ?? (profile?.Hours && started ? started+profile.Hours*3600000 : 0);
    duration.textContent=endpoint ? (deadline ? new Date(deadline).toLocaleTimeString([], {hour:"numeric",minute:"2-digit"}) : "Manual") :
      profile?.Hours ? profile.Hours+" h" : "Manual";
    start.hidden=busy;
    stop.hidden=!busy;
    stop.disabled=stopping;
    stop.textContent=stopping ? "Saving…" : endpoint ? "Save and stop" : "Cancel start";
    archive.disabled=busy || !selected || copying;
    archive.title=busy ? "Save and stop first" : "Copy the latest saved world to a separate local folder";
    copy.hidden=!endpoint;
    copy.textContent=code ? "Copy code" : "Copy address";
    copy.onclick=()=>{
      try {copyText(code ? endpoint.slice(10) : endpoint);note.textContent=code?"Join code copied.":"Address copied.";}
      catch {note.textContent="Select and copy "+endpoint;}
    };
    inviteButton(copy,game,endpoint || "",hint || "");
  };
}

function renderDedicated(container, id) {
  const zombie = id === "zomboid";
  const fields = [
    ["players","Maximum players",1,32,1,8,8,8],
    ["xp","Experience multiplier",0.1,10,"any",1,2,0.75],
    ...(zombie ? [
      ["zombies","Zombie population",0,4,"any",0.65,0.15,1.2],
      ["day","Hours per day",1,24,1,1,2,1]
    ] : [
      ["capture","Capture rate",0.1,10,"any",1,2,0.75],
      ["resources","Resources gathered",0.1,5,"any",1,2,0.75]
    ])
  ];
  const extra = zombie ? [
    ["startMonth","Start month (January = 1)",1,12,1], ["saveMinutes","Minutes between saves",1,60,1],
    ["starterKit","Starter kit"], ["multiHit","Hit multiple zombies"], ["pauseEmpty","Pause when empty"], ["pvp","Player vs player"]
  ] : [
    ["daySpeed","Daytime speed",0.1,3], ["nightSpeed","Night speed",0.1,3],
    ["spawn","Pal spawn multiplier",0.1,3], ["deterioration","Building deterioration",0,5],
    ["bases","Bases per guild",1,10,1], ["raids","Enemy raids"]
  ];
  container.innerHTML = `
    <details data-password hidden>
      <summary>Show server password</summary>
      <code style="user-select:text"></code>
      <button type="button" class="nightButton">Copy password</button>
      <p>Send this password privately. ${zombie ? "Use Server Password, separate from your player login." : "Enable the password option in Join Multiplayer Game."}</p>
    </details>
    <form class="config">
      <div>
        <h2>Server profile</h2>
        <label>World<select name="profile"></select></label>
        <button type="button" class="link" name="template" hidden>Use these settings for a new world</button>
        <details data-copies hidden>
          <summary>Restore a saved copy</summary>
          <p>The current world stays intact. A new profile uses the saved world and this profile's current settings and mods.</p>
          <button type="button" class="nightButton" name="listCopies">Show saved copies</button>
          <p data-copy-note role="note"></p>
          <div data-copy-form hidden>
            <label>Saved world<select name="snapshot"></select></label>
            <label>New profile name<input name="restoredName" maxlength="40"></label>
            <button type="button" class="nightButton" name="restore">Restore as a new world</button>
          </div>
        </details>
        <label>Server name<input name="room" maxlength="40" required placeholder="Friday friends"></label>
        <label>Stop automatically<select name="hours">
          <option value="0">When I stop it</option><option value="1">After 1 hour</option>
          <option value="2">After 2 hours</option><option value="4">After 4 hours</option>
        </select></label>
        <p>Each start creates a new server password. Send it privately, separately from your invite.</p>
        <p data-gameports></p>
        <button type="button" class="nightButton" name="install" hidden>Install dedicated server in Steam</button>
      </div>
      <div>
        <h2>Game settings</h2>
        <label>Preset<select name="preset"><option value="standard">Standard</option>
          <option value="relaxed">Relaxed</option><option value="hard">Hard</option>
        </select></label>
        ${fields.map(([key,label,min,max,step]) =>
          `<label>${label} (${min}–${max})<input name="${key}" type="number" required min="${min}" max="${max}" step="${step}"></label>`
        ).join("")}
        <details><summary>More game settings</summary>
          <p>Leave blank to use the game defaults.</p>
          ${extra.map(([key,label,min,max,step])=>min===undefined ?
            `<label>${label}<select name="${key}"><option value="">Game default</option><option value="1">On</option><option value="0">Off</option></select></label>` :
            `<label>${label} (${min}-${max})<input type="number" name="${key}" min="${min}" max="${max}" step="${step||'any'}"></label>`).join("")}
        </details>
        ${zombie ? `<details><summary>Steam Workshop mods</summary><p>Use Build 42 releases only. Add libraries before the mods that need them. Load map folders before the default map.</p><label>Steam Workshop mods <button class="link" type="button" name="chooseMods">Find a mod or collection</button>
          </label>
          <button class="nightButton" name="installedMods" type="button">Find installed Workshop mods</button>
          <div data-workshop></div>
          <label>Load order (Workshop number | Mod ID | map folder)
          <textarea name="mods" rows="3" placeholder="Workshop number | Mod ID | Optional map" style="width:100%;margin-top:6px;padding:10px;color:inherit;background:#10172e;border:1px solid var(--stroke);border-radius:10px"></textarea></label>
          <p data-mod-count></p>
          <div data-mod-list></div>
          </details>` : `<details><summary>Palworld mods - manual setup</summary>
          <p>Game Harbor starts an unmodded server. For a modded world, use a separate Windows dedicated server installation.</p>
          <ol><li>Subscribe in Steam Workshop and check each author's dependencies and client requirements.</li>
          <li>Confirm Info.json has a server install rule. Copy each subscription folder from steamapps/workshop/content/1623730 into Mods/Workshop in that separate server.</li>
          <li>Enable bGlobalEnableMod under [PalModSettings] in Mods/PalModSettings.ini and add an ActiveModList entry for each package name. Launch through PalServer.exe and verify each install manifest.</li></ol>
          <p style="user-select:text">Official guide: https://docs.palworldgame.com/settings-and-operation/mod/</p></details>`}
      </div>
    </form>
    <p role="status"></p><p role="alert"></p>
    <section data-recovery hidden tabindex="-1" aria-label="Recover interrupted session"></section>
    <p>Each clean stop saves a separate snapshot. Back up world copies the latest snapshot to another folder on this PC.</p>
    <button class="nightButton" name="save">Save profile</button>
    <button class="nightButton primary" name="start">Save and start</button>
    <button class="nightButton" name="stop" disabled>Save and stop</button>`;
  const form = container.querySelector("form");
  const field = name => container.querySelector('[name="'+name+'"]');
  if(zombie)field("chooseMods").onclick=()=>showMods("workshop");
  const profile = field("profile"), preset = field("preset");
  const status = container.querySelector('[role="status"]'), error = container.querySelector('[role="alert"]');
  const rpc = (action,data={}) => call("dedicated",{ID:action,Players:JSON.stringify({Game:id,...data})});
  let state, working = false, stopRequested = false;
  const modRows = () => field("mods").value.split(/\r?\n/).filter(v=>v.trim()).map(row=>
    row.split("|").map((part,index)=>index===1 ? part.trim().replace(/^\\/,"") : part.trim()));
  function writeMods(rows) {
    field("mods").value = rows.map(row=>row.filter(Boolean).join(" | ")).join("\n");
    displayMods();
  }
  function displayMods() {
    const rows=modRows(), list=container.querySelector("[data-mod-list]");
    list.replaceChildren();
    showControls();
    container.querySelector("[data-mod-count]").textContent = rows.length ? rows.length+" selected. Save this profile to keep them." : "No mods selected.";
    rows.forEach((row,i)=>{
      const item=document.createElement("p");
      item.textContent=[row[1],row[2]].filter(Boolean).join(" / ")+" ";
      for(const [title,offset] of [["Earlier",-1],["Later",1],["Remove",0]]) {
        if (offset && !rows[i+offset]) continue;
        const b=document.createElement("button");
        b.type="button"; b.className="link"; b.textContent=title; b.disabled=!!state?.busy;
        b.onclick=()=>{
          const [value]=rows.splice(i,1);
          if(offset)rows.splice(i+offset,0,value);
          writeMods(rows);
        };
        item.append(b);
      }
      list.append(item);
    });
  }
  if(zombie) {
    field("mods").oninput=displayMods;
    field("mods").onfocus=displayMods;
    field("installedMods").onclick=async()=>{
      const panel=container.querySelector("[data-workshop]");
      panel.textContent="Reading local Steam subscriptions...";
      try {
        const variants=await rpc("workshop");
        // A Workshop ID + Mod ID is one choice. Zomboid selects the
        // compatible variant itself. Do not offer identical choices for
        // legacy subfolders which would omit current dependencies.
        variants.sort((a,b)=>b.Build.localeCompare(a.Build,undefined,{numeric:true}));
        const unique = new Map();
        for(const variant of variants) {
          const key=variant.Workshop+"|"+variant.ID;
          if(!unique.has(key)) unique.set(key,variant);
        }
        const items=[...unique.values()];
        panel.textContent=items.length ? "Zomboid picks the build variant. Game Harbor adds installed dependencies first. Check the ranges before starting." : "No Build 42 mods found in Steam. Find a mod or collection above.";
        for(const entry of items) {
          const row=document.createElement("p"), add=document.createElement("button");
          const range=(entry.Minimum||entry.Build)+(entry.Maximum?" - "+entry.Maximum:"+");
          row.textContent=entry.Name+" / "+entry.ID+" / Build "+range+(entry.Requires?.length?" / Needs "+entry.Requires.join(", "):"")+(entry.Maps?.length?" / Maps: "+entry.Maps.join(", "):"")+" ";
          add.textContent="Add"; add.type="button"; add.className="nightButton"; add.disabled=!!state?.busy;
          add.onclick=()=>{
            error.textContent="";
            try{
              const rows=modRows(), adding=new Set();
              function include(item) {
                if(rows.some(r=>r[1]===item.ID && r[0]!==item.Workshop)) throw Error("Remove the other Workshop version of "+item.ID+" first.");
                if(adding.has(item.ID)) throw Error("Review circular dependency for "+item.ID+".");
                adding.add(item.ID);
                for(const dep of item.Requires||[]) {
                  if(rows.some(r=>r[1]===dep)) continue;
                  const choices=items.filter(x=>x.ID===dep);
                  if(choices.length!==1) throw Error("Find and add "+dep+" first, then try again.");
                  include(choices[0]);
                }
                adding.delete(item.ID);
                for(const map of item.Maps?.length?item.Maps:[""]) {
                  if(!rows.some(r=>r[1]===item.ID&&(r[2]||"")===map))rows.push([item.Workshop,item.ID,map]);
                }
              }
              include(entry);
              if(rows.length>100) throw Error("Select up to 100 entries.");
              writeMods(rows);
            }catch(e){error.textContent=String(e);}
          };
          row.append(add); panel.append(row);
        }
      }catch(e){panel.textContent=String(e);}
    };
  }
  const custom = () => profile.value || field("room").value.trim() || (zombie && field("mods").value.trim()) ||
    preset.value!=="standard" || field("hours").value!=="0" || fields.some(spec=>field(spec[0]).valueAsNumber!==spec[5]) ||
    extra.some(([key])=>field(key).value!=="");
  form.addEventListener("input",showControls);
  const password=container.querySelector("[data-password]");
  const secret=password.querySelector("code"), copySecret=password.querySelector("button");
  copySecret.onclick=()=>{
    if (!secret.textContent) return;
    try {copyText(secret.textContent);copySecret.textContent="Password copied";}
    catch {copySecret.textContent="Select the password to copy it";}
  };
  const draw = mountServerControls(container,zombie?"Project Zomboid":"Palworld",field("start"),field("stop"),ID=>rpc("backup",{ID}),()=>{
    if(working || state?.busy || !state?.installed || custom())return;
    choose("");
    field("room").value=freshName();
    run("start");
  });
  const freshName=()=>newServerName(zombie?"Knox County":"Pal Islands",state.profiles);
  const timer = document.createElement("details");
  timer.hidden = true;
  timer.innerHTML = `<summary>Save and stop timer</summary>
    <p>Choose how long to keep playing. The countdown starts now and replaces any timer for this session. Warn players before they disconnect.</p>`;
  for (const [minutes,label] of [[15,"15 minutes"],[30,"30 minutes"],[60,"1 hour"],[120,"2 hours"],[0,"Cancel timer"]]) {
    const button = document.createElement("button");
    button.type = "button";
    button.className = "nightButton";
    button.textContent = label;
    button.onclick = () => {
      if (working || !state?.endpoint) return;
      const room = state.profiles.find(item=>item.ID===state.active);
      if (minutes && !confirm("Save and stop "+room.Name+" in "+label+"? Players will disconnect."+
          (zombie ? "" : " Harbor waits up to 65 seconds for an autosave."))) return;
      run("timer", "", minutes);
    };
    button.style.margin = "0 8px 8px 0";
    timer.append(button);
  }
  container.querySelector("form").before(timer,status,error);
  field("start").disabled=true;
  function showControls() {
    if (!state) return;
    const room=state.profiles.find(x=>x.ID===(state.busy ? state.active : profile.value));
    const port=Number(state.endpoint?.split(":").pop());
    const ports=port ? "UDP "+port+(zombie?" and "+(port+1):" for players, "+(port+1)+" for Steam queries") : "Game Harbor chooses free UDP ports automatically";
    container.querySelector("[data-gameports]").textContent=ports+". Allow the game on private networks if Windows asks.";
    timer.hidden = !state.endpoint || !room;
    if (timer.hidden) timer.open = false;
    timer.lastElementChild.hidden = !state.expires;
    for (const button of timer.querySelectorAll("button")) button.disabled = working;
    const value=state.endpoint && state.password || "";
    if (value!==secret.textContent) {
      password.open=false;
      secret.textContent=value;
      copySecret.textContent="Copy password";
    }
    password.hidden=!value;
    draw({profile:room,custom:custom(),hint:"Ask the host privately for the server password.",fresh:freshName(),working,busy:state.busy,stopping:state.status.startsWith("Stopping"),endpoint:state.endpoint,started:state.started,expires:state.expires,installed:state.installed});
  }
  function update(result) {
    state = result;
    status.textContent = state.status || (state.installed ? "Steam server found. Each profile has its own local world." : "Install the Steam dedicated server first. This page checks automatically.");
    field("install").hidden = state.installed;
    field("save").disabled = state.busy;
    field("start").disabled = state.busy || !state.installed;
    field("stop").disabled = !state.busy;
    showControls();
    field("template").hidden = !profile.value || state.busy;
    container.querySelector("[data-copies]").hidden = !profile.value || state.busy;
    for (const input of form.querySelectorAll("input,select,textarea,button:not([name=install]):not([name=stop])")) input.disabled = state.busy;
  }
  function choose(key) {
    profile.replaceChildren(new Option("New world",""));
    for (const item of state.profiles) profile.add(new Option(item.Name,item.ID));
    profile.value = key || "";
    profile.onchange();
  }
  preset.onchange = () => {
    for (const spec of fields) field(spec[0]).value = spec[5+preset.selectedIndex];
  };
  const recovery = container.querySelector("[data-recovery]");
  function reviewInterrupted(choices) {
    recovery.replaceChildren();
    const explanation = document.createElement("p");
    explanation.textContent = "This server stopped unexpectedly. Make sure the old game server is closed. Choose a save to start from. Game Harbor keeps the originals. Interrupted saves may be incomplete.";
    recovery.append(explanation);
    for (const [index, choice] of choices.entries()) {
      const fallback = index === choices.length - 1;
      const title = fallback ? choice.Label : "Session " + (index + 1) + " · " + choice.Label;
      const button = document.createElement(choice.ID ? "button" : "p");
      if (choice.ID) {
        button.className = "nightButton";
        button.type = "button";
        button.textContent = fallback ? title : "Try a copy of " + title;
        button.onclick = () => run("start", choice.ID);
      } else {
        button.textContent = title + " · Missing save files. Kept on this PC for manual recovery.";
      }
      recovery.append(button);
    }
    const cancel = document.createElement("button");
    cancel.type = "button";
    cancel.className = "nightButton";
    cancel.textContent = "Cancel";
    cancel.onclick = () => { recovery.hidden = true; };
    recovery.append(cancel);
    recovery.hidden = false;
    recovery.focus();
  }
  profile.onchange = () => {
    recovery.hidden = true;
    showControls();
    if(!state.busy && state.installed && profile.value!==state.active) status.textContent="";
    const room = state.profiles.find(x => x.ID === profile.value);
    field("template").hidden = !room || state.busy;
    container.querySelector("[data-copies]").hidden = !room || state.busy;
    container.querySelector("[data-copy-form]").hidden = true;
    container.querySelector("[data-copy-note]").textContent = "";
    field("room").value = room?.Name || "";
    field("hours").value = room?.Hours || 0;
    preset.value = room?.Preset || "standard";
    preset.onchange();
    for(const [key] of extra) field(key).value = room?.Settings[key] ?? "";
    if (room) for (const [key] of fields) field(key).value = room.Settings[key];
    if (zombie) field("mods").value = (room?.Mods || []).map(m => [m.Workshop,m.ID,m.Map].filter(Boolean).join(" | ")).join("\n");
    if(zombie) displayMods();
    else showControls();
  };
  field("template").onclick = () => {
    if (working || state.busy) return;
    profile.value = "";
    recovery.hidden = true;
    field("template").hidden = true;
    container.querySelector("[data-copies]").hidden = true;
    field("room").value = "";
    field("room").focus();
    showControls();
    status.textContent = "Name the new world. Its settings are copied, but it starts from scratch.";
  };
  field("listCopies").onclick = async () => {
    const ID = profile.value, note=container.querySelector("[data-copy-note]");
    const area=container.querySelector("[data-copy-form]");
    area.hidden=true;
    note.textContent="Checking saved copies...";
    try {
      const copies=await rpc("copies",{ID});
      if (ID!==profile.value) return;
      field("snapshot").replaceChildren(...copies.map(item=>new Option(item.Label,item.Key)));
      area.hidden = !copies.length;
      note.textContent = copies.length ? "" : "No complete saves yet. Start this world and save and stop it first.";
    } catch(e) { note.textContent=String(e); }
  };
  async function run(action, recoveryID = "", minutes) {
    if (working) {
      // A status refresh may be in flight when the user clicks Stop.
      if (action === "stop" && state?.busy) stopRequested = true;
      return;
    }
    working = true;
    showControls();
    try {
      if (action === "status") {
        const first = !state;
        update(await rpc("status"));
        if (first) choose(state.busy ? state.active : state.profiles[0]?.ID);
        return;
      }
      error.textContent = "";
      if (action === "install") return await call("install",{ID:id});
      if (action === "stop") return update(await rpc("stop"));
      if (action === "timer") return update(await rpc("timer",{ID:state.active,Session:state.session,Minutes:minutes}));
      if (action === "restore") {
        const Name=field("restoredName").value.trim();
        if (!Name) throw new Error("Name the restored copy first.");
        status.textContent="Restoring a separate copy...";
        update(await rpc("restore",{ID:profile.value,Backup:field("snapshot").value,Name}));
        choose(state.id);
        status.textContent="Restored "+Name+". Check the settings and mods before starting.";
        return;
      }
      if (!form.reportValidity()) return;
      const Mods = zombie ? field("mods").value.split(/\r?\n/).filter(x=>x.trim()).map(line => {
        const [Workshop,rawID,Map="",extra] = line.split("|").map(x=>x.trim());
        const ID=rawID?.replace(/^\\/,"");
        if (!/^[1-9][0-9]{0,18}$/.test(Workshop) || !ID || extra !== undefined) throw new Error("Enter one mod per line with a | between the Workshop number and Mod ID.");
        return {Workshop,ID,Map};
      }) : [];
      if (action === "start" && Mods.length && !confirm("Workshop mods can run third-party code. Start with these trusted mods?")) return;
      const Settings = Object.fromEntries(fields.map(([key])=>[key,field(key).valueAsNumber]));
      for(const [key] of extra) if(field(key).value!=="") Settings[key]=Number(field(key).value);
      update(await rpc("save",{ID:profile.value,Name:field("room").value.trim(),Hours:Number(field("hours").value),Preset:preset.value,Settings,Mods}));
      const savedID=state.id;
      choose(savedID);
      if (action === "start") {
        if(!savedID || profile.value!==savedID)throw Error("Reopen your saved world before starting.");
        const result = await rpc("start",{ID:savedID,Recovery:recoveryID});
        if (result.recovery) reviewInterrupted(result.recovery);
        else update(result);
      } else status.textContent = "Profile saved.";
    } catch (e) { error.textContent = String(e); }
    finally {
      working = false;
      showControls();
      if (stopRequested) {
        stopRequested = false;
        if (state?.busy && !state.status.startsWith("Stopping")) void run("stop");
      }
    }
  }
  for (const key of ["save","start","stop","install","restore"]) field(key).onclick = () => run(key);
  form.onsubmit = e => { e.preventDefault(); run("save"); };
  async function refreshDedicated() {
    if (!container.isConnected) return;
    if (!container.hidden && (!state || state.busy || !state.installed)) await run("status");
    setTimeout(refreshDedicated,2500);
  }
  refreshDedicated();
}
