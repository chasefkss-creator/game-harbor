function initTerraria() {
  const host = el("tools");
  if (!host || el("terraWorld")) return;
  const panel = document.createElement("div");
  panel.className = "config";
  panel.innerHTML = `
    <div>
      <h2>Dedicated world</h2>
      <label>World<select id="terraWorld"></select></label>
      <label>World name<input id="terraName" maxlength="40" placeholder="Coral Cove"></label>
      <label>Size<select id="terraSize"><option value="1">Small</option><option value="2">Medium</option><option value="3">Large</option></select></label>
      <label>Difficulty<select id="terraMode"><option value="0">Classic</option><option value="1">Expert</option><option value="2">Master</option><option value="3">Journey</option></select></label>
      <label>Player limit<input id="terraPlayers" type="number" min="1" max="16" value="8"></label>
      <label>Server password<input id="terraPass" type="password" autocomplete="off" minlength="8" maxlength="32" placeholder="8 to 32 characters"></label>
      <p>Share this password privately with your players. Choose it again each time you host.</p>
      <div class="row">
        <button id="terraStart" class="nightButton primary">Start server</button>
        <button id="terraRefresh" class="nightButton">Refresh</button>
      </div>
    </div>
    <div>
      <h2>Host on this PC</h2>
      <p id="terraInstall"></p>
      <p>Game Harbor checks for a free port starting at 7777. No router changes are made. These worlds are separate from your Terraria saves.</p>
      <p id="terraStatus" role="status"></p>
      <p id="terraJoin"></p>
      <div class="row">
        <button class="nightButton" id="terraSave" hidden>Save world</button>
        <button class="nightButton" id="terraStop" hidden>Save and stop</button>
      </div>
      <p id="terraError" role="alert"></p>
    </div>`;
  host.insertBefore(panel, el("instructions"));
  const f = key => el("terra"+key);
  const ask = (ID,data={}) => call("terraria",{ID,Players:JSON.stringify(data)});
  let profiles=[], installed=false, state={}, pendingRequest=false, ready=false;
  function draw() {
    for(const key of ["World","Pass","Players","Mode","Size","Name"]) {
      f(key).disabled = pendingRequest || state.Active || (f("World").value!=="" && ["Mode","Size","Name"].includes(key));
    }
    f("Start").disabled = pendingRequest || state.Active || !installed;
    f("Refresh").disabled = pendingRequest;
    f("Stop").hidden = !state.Active;
    f("Stop").disabled = pendingRequest || state.Stopping;
    f("Save").hidden = !state.Ready;
    f("Save").disabled = pendingRequest;
    f("Status").textContent = [state.Name,state.Status].filter(Boolean).join(" · ") || "Stopped";
    f("Join").textContent = state.Ready ? "Multiplayer → Join via IP. Address " + state.Address.split(":")[0] + " · Port " + state.Address.split(":")[1] : "";
    f("Install").textContent = installed ? "Terraria server found in Steam." : "Install Terraria in Steam, then choose Refresh.";
  }
  function loadProfile(){
    const p=profiles.find(item=>item.ID===f("World").value);
    f("Name").value=p?.Name||"";
    f("Size").value=p?.Size||1;
    f("Mode").value=p?.Difficulty||0;
    f("Players").value=p?.Players||8;
    f("Pass").value="";
    draw();
  }
  f("World").onchange=loadProfile;
  async function update(action) {
    if (pendingRequest) return;
    pendingRequest=true;
    draw();
    try {
      if (action!=="status") f("Error").textContent="";
      if (action==="start") {
        const Profile={ID:f("World").value,Name:f("Name").value.trim(),Size:+f("Size").value,Difficulty:+f("Mode").value,Players:+f("Players").value};
        state=await ask(action,{Profile,Password:f("Pass").value});
        f("Pass").value="";
      } else if(action!=="list") {
        state=await ask(action);
      }
      if(action==="list"||action==="start"){
        const data=await ask("list");
        profiles=data.profiles;
        installed=data.installed;
        state=data.state;
        const chosen=state.Active ? state.ID : f("World").value;
        f("World").replaceChildren(new Option("New world",""), ...profiles.map(p=>new Option(p.Name,p.ID)));
        f("World").value=chosen||"";
        if(chosen) loadProfile();
        ready=true;
      }
    } catch(e){f("Error").textContent=String(e);}
    finally {pendingRequest=false;draw();}
  }
  for (const key of ["Start","Stop","Save","Refresh"]) f(key).onclick=()=>update(key==="Refresh"?"list":key.toLowerCase());
  new MutationObserver(()=>{if(!host.hidden)update("list");}).observe(host,{attributes:true,attributeFilter:["hidden"]});
  if(!host.hidden) update("list");
  setInterval(()=>{if(!host.hidden&&ready&&state.Active)update("status");},1500);
}
