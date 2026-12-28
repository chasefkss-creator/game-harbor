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
  container.innerHTML = `
    <form class="config">
      <div>
        <h2>Server profile</h2>
        <label>World<select name="profile"></select></label>
        <label>Server name<input name="room" maxlength="40" required placeholder="Friday friends"></label>
        <label>Stop automatically<select name="hours">
          <option value="0">When I stop it</option><option value="1">After 1 hour</option>
          <option value="2">After 2 hours</option><option value="4">After 4 hours</option>
        </select></label>
        <p>Anyone who can reach this PC on the game ports can join. No password is required. Use a trusted network.</p>
        <p>UDP ${zombie ? "16261 and 16262" : "8211"} · Allow the game on private networks if Windows asks.</p>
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
        ${zombie ? `<label>Workshop mods (optional, one per line)
          <textarea name="mods" rows="3" placeholder="Workshop number | Mod ID | Optional map" style="width:100%;margin-top:6px;padding:10px;color:inherit;background:#10172e;border:1px solid var(--stroke);border-radius:10px"></textarea></label>` : ""}
      </div>
    </form>
    <p role="status"></p><p role="alert"></p>
    <button class="nightButton" name="save">Save profile</button>
    <button class="nightButton primary" name="start">Save and start</button>
    <button class="nightButton" name="stop" disabled>Save and stop</button>`;
  const form = container.querySelector("form");
  const field = name => container.querySelector('[name="'+name+'"]');
  const profile = field("profile"), preset = field("preset");
  const status = container.querySelector('[role="status"]'), error = container.querySelector('[role="alert"]');
  const rpc = (action,data={}) => call("dedicated",{ID:action,Players:JSON.stringify({Game:id,...data})});
  let state, working = false;
  function update(result) {
    state = result;
    const endpoint=state.status?.startsWith("Running ") && state.busy ? state.status.match(/[0-9.]+:[0-9]+$/)?.[0] : "";
    inviteButton(status,zombie?"Project Zomboid":"Palworld",endpoint);
    status.textContent = state.status || (state.installed ? "Steam server found. Each profile has its own local world." : "Install the Steam dedicated server first. This page checks automatically.");
    field("install").hidden = state.installed;
    field("save").disabled = state.busy;
    field("start").disabled = state.busy || !state.installed;
    field("stop").disabled = !state.busy;
    for (const input of form.querySelectorAll("input,select,textarea")) input.disabled = state.busy;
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
  profile.onchange = () => {
    const room = state.profiles.find(x => x.ID === profile.value);
    field("room").value = room?.Name || "";
    field("hours").value = room?.Hours || 0;
    preset.value = room?.Preset || "standard";
    preset.onchange();
    if (room) for (const [key] of fields) field(key).value = room.Settings[key];
    if (zombie) field("mods").value = (room?.Mods || []).map(m => [m.Workshop,m.ID,m.Map].filter(Boolean).join(" | ")).join("\n");
  };
  async function run(action) {
    if (working) return;
    working = true;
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
      if (!form.reportValidity()) return;
      const Mods = zombie ? field("mods").value.split(/\r?\n/).filter(x=>x.trim()).map(line => {
        const [Workshop,ID,Map="",extra] = line.split("|").map(x=>x.trim());
        if (!Workshop || !ID || extra !== undefined) throw new Error("Enter one mod per line with a | between the Workshop number and Mod ID.");
        return {Workshop,ID,Map};
      }) : [];
      if (action === "start" && Mods.length && !confirm("Workshop mods can run third-party code. Start with these trusted mods?")) return;
      const Settings = Object.fromEntries(fields.map(([key])=>[key,field(key).valueAsNumber]));
      update(await rpc("save",{ID:profile.value,Name:field("room").value.trim(),Hours:Number(field("hours").value),Preset:preset.value,Settings,Mods}));
      choose(state.id);
      if (action === "start") update(await rpc("start",{ID:profile.value}));
      else status.textContent = "Profile saved.";
    } catch (e) { error.textContent = String(e); }
    finally { working = false; }
  }
  for (const key of ["save","start","stop","install"]) field(key).onclick = () => run(key);
  form.onsubmit = e => { e.preventDefault(); run("save"); };
  async function refreshDedicated() {
    if (!container.isConnected) return;
    if (!container.hidden && (!state || state.busy || !state.installed)) await run("status");
    setTimeout(refreshDedicated,2500);
  }
  refreshDedicated();
}
