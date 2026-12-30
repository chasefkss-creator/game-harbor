function initTrials() {
  const container = el("trialsPanel");
  if (!container || container.dataset.ready) return;
  container.dataset.ready = "true";
  container.innerHTML = `
<details class="panel" id="trialDetails"><summary>Safe Copy &amp; backups</summary>
 <p>Try a pack on a separate copy, or keep a backup. Your original world stays unchanged.</p>
 <p>If a trial goes badly, keep playing your original world. To undo something in the original, restore an earlier backup below as a new world.</p>
 <label>Saved world<select id="trialWorld"></select></label>
 <div class="row"><button type="button" class="nightButton" id="trialBackup">Back up now</button></div>
 <h3>Try a pack</h3>
 <label>Pack for this Minecraft version<select id="trialPack"></select></label>
 <div class="row"><button type="button" class="nightButton" id="trialCompare">Compare server mods</button></div>
 <div id="trialComparison" role="status"></div>
 <label>Minecraft player names<input id="trialPlayers" maxlength="214" placeholder="Minecraft names, separated by commas"></label>
 <label><input type="checkbox" id="trialAccepted"> I accept the Minecraft EULA for this trial.</label>
 <p>Game Harbor sets up Java automatically if needed. Only this PC can join. The trial stops one hour after launch.</p>
 <div class="row"><button type="button" class="nightButton primary" id="trialStart">Start trial</button>
 <button type="button" class="nightButton" id="trialStop" hidden>Save and stop trial</button></div>
 <p id="trialStatus" role="status"></p>
 <h3>Recent trials</h3>
 <div id="trialHistory"></div>
 <h3>Restore a backup</h3>
 <p>Tekkit 2 and Hexxit II backups also keep the pack’s settings and scripts. Operators and lines you added to server.properties are not kept, so set those again in the new world.</p>
 <label>Backup<select id="trialRestoreFrom"></select></label>
 <p id="trialRestoreNote"></p>
 <label>Name for the new world<input id="trialRestoreName" maxlength="60"></label>
 <div class="row"><button type="button" class="nightButton" id="trialRestore">Restore as new world</button></div>
 <p id="trialNotice" role="alert"></p>
</details>`;
  const details = el("trialDetails");
  let data = {worlds:[],packs:[],backups:[],trials:[]};
  let working = false;
  let refreshing = false;

  const rpc = (operation, fields = {}) => call("trials",{ID:operation,Players:JSON.stringify(fields)});
  const notice = value => {el("trialNotice").textContent = String(value);};
  const line = text => {
    const p = document.createElement("p");
    p.textContent = text;
    return p;
  };
  const when = value => new Date(value).toLocaleString();
  // Leave an open dropdown alone unless its choices changed.
  function choices(id, items) {
    const field = el(id);
    const key = JSON.stringify(items);
    if (field.dataset.choices === key) return;
    const previous = field.value;
    field.dataset.choices = key;
    field.replaceChildren(...items.map(([value,text]) => new Option(text,value)));
    if (items.some(([value]) => value === previous)) field.value = previous;
  }
  const chosen = () => data.worlds.find(w => w.ID === el("trialWorld").value);
  function buttons() {
    const world = !!chosen();
    el("trialBackup").disabled = working || !world;
    el("trialCompare").disabled = working || !world || chosen().Bundled;
    el("trialStart").disabled = working || !world || data.busy || !el("trialAccepted").checked;
    el("trialStop").hidden = !data.active;
    el("trialStop").disabled = working;
    el("trialRestore").disabled = working || !el("trialRestoreFrom").value;
  }
  function packs() {
    const world = chosen();
    choices("trialPack",world ? [["","Keep original · "+world.Pack],
      ...data.packs.filter(p => p.Game === world.Game && !p.Bundled && !world.Bundled).map(p => [p.Key,
        p.Name+(p.Loader ? " · "+p.Family+" "+p.Loader+" · "+p.Mods+" mods" : " · vanilla server")])] : []);
  }
  function worldChanged() {
    packs();
    el("trialPlayers").value = chosen()?.Players || "";
    el("trialAccepted").checked = false;
    el("trialComparison").replaceChildren(...(chosen()?.Bundled ?
      [line("This world can only be tried with "+chosen().Pack+". Another pack would remove its blocks and items. The trial uses a copy of its pack settings.")] : []));
    buttons();
  }
  function restoreName() {
    const backup = data.backups.find(b => b.ID === el("trialRestoreFrom").value);
    el("trialRestoreNote").textContent = backup ? "This makes a new world and changes nothing else."+backup.Note : "";
    el("trialRestoreName").value = backup ? [...backup.Name].slice(0,49).join("")+" (restored)" : "";
  }
  async function update() {
    if (refreshing) return;
    refreshing = true;
    try {
      data = await rpc("list");
      const world = el("trialWorld").value, backup = el("trialRestoreFrom").value;
      choices("trialWorld",data.worlds.map(w => [w.ID,w.Name+" · "+w.Game]));
      choices("trialRestoreFrom",data.backups.map(b => [b.ID,b.Name+" · "+(b.Pack === "Vanilla" ? b.Game : b.Pack)+" · "+when(b.At)]));
      if (el("trialWorld").value !== world) worldChanged();
      else packs();
      if (el("trialRestoreFrom").value !== backup) restoreName();
      el("trialStatus").textContent = data.active ? [data.status.address,data.status.message].filter(Boolean).join(" · ") :
        data.busy ? "Stop the current Minecraft server before starting a trial." :
        data.status.state === "failed" ? data.status.message : "";
      el("trialHistory").replaceChildren(...(data.trials.length ? data.trials.map(t => line(
        t.Name+" · "+t.Pack+" · "+when(t.At)+" · "+(t.ReadySeconds != null ? "ready in "+t.ReadySeconds.toFixed(1)+" s" :
          t.Active ? "in progress" : "did not reach ready"))) : [line("No trials yet.")]));
      if (data.warnings?.length) notice(data.warnings.join("\n"));
    } finally {
      refreshing = false;
      buttons();
    }
  }
  function action(id, work) {
    el(id).onclick = async () => {
      if (working) return;
      working = true;
      notice("");
      buttons();
      let message = "";
      try {message = await work() || "";}
      catch (error) {message = String(error);}
      try {await update();}
      catch (error) {message ||= String(error);}
      working = false;
      if (message) notice(message);
      buttons();
    };
  }
  action("trialBackup",async () => {
    await rpc("backup",{World:el("trialWorld").value});
    return "Backup saved.";
  });
  action("trialCompare",async () => {
    const result = await rpc("compare",{World:el("trialWorld").value,Pack:el("trialPack").value});
    const lines = [line(result.Added.length+" added, "+result.Removed.length+" removed, "+result.Kept+" unchanged.")];
    if (result.Added.length) lines.push(line("Added: "+result.Added.join(", ")));
    if (result.Removed.length) lines.push(line("Removed: "+result.Removed.join(", ")));
    el("trialComparison").replaceChildren(...lines);
  });
  action("trialStart",async () => {
    await rpc("start",{World:el("trialWorld").value,Pack:el("trialPack").value,
      Players:el("trialPlayers").value,Accepted:el("trialAccepted").checked});
    el("trialAccepted").checked = false;
    await refresh();
  });
  action("trialStop",async () => {await rpc("stop"); await refresh();});
  action("trialRestore",async () => {
    const world = await rpc("restore",{Backup:el("trialRestoreFrom").value,Name:el("trialRestoreName").value.trim()});
    if (!active) await load(world.ID);
    return "Restored as "+world.Name+". Your other worlds were not changed.";
  });
  el("trialWorld").onchange = worldChanged;
  el("trialPack").onchange = () => el("trialComparison").replaceChildren();
  el("trialAccepted").onchange = buttons;
  el("trialRestoreFrom").onchange = () => {restoreName(); buttons();};
  details.ontoggle = () => {if (details.open) update().catch(notice);};
  setInterval(() => {if (details.open && !working) update().catch(notice);},3000);
  buttons();
}
