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
        <label>Duration<select id="vhHours"><option value="0">Until stopped</option><option value="1">1 hour</option><option value="2">2 hours</option><option value="4">4 hours</option></select></label>
        <label><span id="vhPasswordLabel"></span><input type="password" id="vhPass" maxlength="64" autocomplete="off"></label>
        <div class="row"><button class="nightButton" id="vhSave">Save profile</button><button class="nightButton primary" id="vhStart">Start server</button></div>
      </div>
      <div>
        <h2>Host on this PC</h2>
        <p id="vhInfo"></p>
        <div class="row"><button class="nightButton" id="vhInstall">Install with Steam</button><button class="nightButton" id="vhRefresh">Refresh</button></div>
        <p role="status" id="vhFeedback"></p>
        <p role="status" id="vhStatus"></p>
        <button class="nightButton" id="vhStop" hidden>Save and stop</button>
      </div>
    </div>`;
  const field = id => container.querySelector("#vh" + id);
  const request = (ID, data={}) => call("valheim", {ID, Players:JSON.stringify(data)});
  let profiles = [];
  let installed = false;
  let running = false;
  let busy = false;
  let current = {};
  const draw = mountServerControls(container,"Valheim",field("Start"),field("Stop"),ID=>request("backup",{Profile:profiles.find(p=>p.ID===ID)}));
  function describe() {
    const online = field("Network").value === "crossplay";
    field("PasswordLabel").textContent = online ? "Server password · 5 or more characters" : "Server password (optional)";
    field("Info").textContent = installed ?
      (online ? "Share the join code and password privately once the server is running." : "Share the address with players on your home network once the server is running.") :
      "Install Valheim Dedicated Server in Steam. When the download finishes, choose Refresh.";
    field("Start").disabled = !installed || running || busy;
    field("Install").hidden = installed;
    for (const key of ["Save","Profile","Name","Network","Pass","Hours"]) field(key).disabled=running || busy;
    const profile=profiles.find(p=>p.ID===(running ? current.ID : field("Profile").value));
    draw({profile:running ? profile || {Name:current.Name} : profile,busy:running,stopping:current.Status==="Saving and stopping…",
          endpoint:current.Status==="Running" ? current.Join : "",started:current.Started,installed,
          hint:"Ask the host privately if a password is required."});
  }
  function choose() {
    const profile = profiles.find(p => p.ID === field("Profile").value);
    field("Name").value = profile?.Name || "";
    field("Hours").value = profile?.Hours || 0;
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
    field("Stop").hidden = !running;
    describe();
  }
  async function save(start) {
    const profile = {ID:field("Profile").value,Name:field("Name").value,Hours:Number(field("Hours").value),Network:field("Network").value};
    const saved = await request("save",{Profile:profile});
    await refresh(saved.ID);
    field("Feedback").textContent = "Profile saved.";
    if (start) {
      await request("start",{Profile:saved,Password:field("Pass").value});
      current={ID:saved.ID,Name:saved.Name,Status:"Starting…"};
      field("Pass").value="";
      field("Feedback").textContent = "Start requested. Keep Game Harbor open to manage this world.";
      running = true;
    }
  }
  function bind(id, action) {
    field(id).onclick = async () => {
      if (busy) return;
      busy = true;
      field("Feedback").textContent = "";
      try {await action();}
      catch (error) {field("Feedback").textContent = String(error);}
      finally {busy = false;describe();}
    };
  }
  field("Network").onchange = describe;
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
