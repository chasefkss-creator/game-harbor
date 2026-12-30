function initPrismTools() {
  const root = el("prismTools");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Profile and file text is always added with textContent.
  root.innerHTML = `
    <details class="panel" data-part="all">
      <summary>Prism profile tools</summary>
      <label for="prInstance">Your Prism instance</label>
      <div class="row">
        <select data-field="instance" id="prInstance"></select>
        <button type="button" class="nightButton" data-do="refresh">Refresh</button>
      </div>
      <div data-part="hero" hidden><button type="button" class="nightButton primary" data-do="launch">Play on this PC</button></div>
      <p role="status"></p><p role="alert"></p>
      <p data-field="summary"></p>
      <div data-part="tools" hidden>
        <div class="prActions">
          <details name="prSetting"><summary class="nightButton">Make a copy</summary>
            <p>Copies versions, enabled mods and their update records. Worlds, accounts, settings, launch commands and disabled mods stay in the original.</p>
            <form class="row" data-form="copy">
              <input name="name" maxlength="48" required placeholder="New instance name" aria-label="New instance name">
              <button class="nightButton">Create copy</button>
            </form>
          </details>
          <details name="prSetting"><summary class="nightButton">Memory</summary>
            <form class="row" data-form="memory">
              <label><input type="checkbox" name="override"> Set memory for this instance</label>
              <label>Minimum MiB <input type="number" name="minimum" min="256" max="16384" step="1" required></label>
              <label>Maximum MiB <input type="number" name="maximum" min="1024" max="16384" step="1" required></label>
              <button class="nightButton">Save memory</button>
            </form>
          </details>
        </div>
        <div data-part="panels" hidden></div>
        <div data-part="installed">
          <h3>Installed mods</h3>
          <p data-field="counts"></p>
          <div class="prIdentify" hidden></div>
          <details data-part="downloads"><summary>Add a mod from Downloads</summary>
            <p>Harbor adds the mod to a new copy, so this profile stays unchanged. Only use files from authors you trust.</p>
            <div class="row">
              <select data-field="download" aria-label="Mod file in Downloads"></select>
              <button type="button" class="nightButton" data-do="downloads">Refresh files</button>
              <button type="button" class="nightButton" data-do="review">Review file</button>
            </div>
            <div data-list="review"></div>
          </details>
          <input type="search" data-field="search" placeholder="Find a mod" aria-label="Find a mod">
          <div data-list="mods" class="prRows" role="region" aria-label="Mods in this instance"></div>
        </div>
      </div>
    </details>`;
  const find = selector => root.querySelector(selector);
  const field = name => find('[data-field="' + name + '"]');
  const part = name => find('[data-part="' + name + '"]');
  const form = name => find('[data-form="' + name + '"]');
  const list = name => find('[data-list="' + name + '"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  let busy = false, loaded = false, current = null;
  const launch = find('[data-do="launch"]');
  const library = window.harborPrism(part("hero"), part("panels"), part("installed"), launch, rpc,
    task=>run("Saving your change…", task));

  function make(tag, text = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  async function rpc(operation, data = {}) {
    const send = (ID, value) => call("prismTools", {ID, Players:JSON.stringify(value)});
    let result = await send(operation, data);
    while (result?.job) {
      await new Promise(done => setTimeout(done, 300));
      result = await send("poll", {Job:result.job});
    }
    return result;
  }
  async function run(message, action) {
    if (busy) return;
    busy = true;
    alertLine.textContent = "";
    status.textContent = message;
    const controls = [...root.querySelectorAll("button,select,input")].filter(node => !node.disabled);
    for (const node of controls) node.disabled = true;
    try { status.textContent = await action() || ""; }
    catch (error) { status.textContent = ""; alertLine.textContent = String(error); }
    finally {
      busy = false;
      for (const node of controls) node.disabled = false;
      launch.disabled = !current || !!current.linked;
      field("instance").disabled = !field("instance").value;
      for (const control of root.querySelectorAll("form[data-form] input,form[data-form] button")) control.disabled = !!current?.locked;
      memoryFields();
    }
  }
  const megabytes = size => (size / 1048576).toFixed(1) + " MB";
  const target = () => ({Instance:current.profile.id, Revision:current.revision, Confirm:true});

  function memoryFields() {
    const fields = form("memory").elements;
    if (busy) return;
    fields.minimum.disabled = fields.maximum.disabled = !!current?.locked || !fields.override.checked;
  }
  function clearProfile() {
    current = null;
    library.select(null);
    part("tools").hidden = true;
    field("summary").textContent = "";
    list("mods").replaceChildren();
    list("review").replaceChildren();
  }
  async function inspect(id) {
    clearProfile();
    if (!id) return;
    const data = await rpc("inspect", {Instance:id});
    current = data;
    const {profile, mods, linked, locked} = data;
    field("summary").textContent = [
      linked ? "Linked or unreadable mods prevent play. Check this instance in Prism." : "",
      locked ? locked + " Refresh when you’re ready to edit." : ""
    ].filter(Boolean).join(" · ");
    const fields = form("memory").elements;
    fields.override.checked = data.override;
    fields.minimum.value = data.minimum || 512;
    fields.maximum.value = data.maximum || 4096;
    const enabled = mods.filter(mod => mod.enabled).length;
    field("counts").textContent = enabled+" enabled · "+(mods.length-enabled)+" disabled";
    part("downloads").hidden = !profile.fabric || !!locked;
    field("search").value = "";
    part("tools").hidden = false;
    library.select({...profile, override:data.override, crashAt:data.crashAt, maximum:data.maximum,
      revision:data.revision, mods},locked,renderMods);
    renderMods();
  }
  field("search").oninput = renderMods;
  function renderMods() {
    const term = field("search").value.trim().toLowerCase();
    const mods = current.mods.filter(m=>{
      const display = library.describe(m);
      return [display.name,m.file,display.version,display.detail].join(" ").toLowerCase().includes(term);
    });
    list("mods").replaceChildren(...(mods.length ? mods.map(modRow) :
      [make("p", term ? "No matches." : "No installed mods found in this instance.")]));
  }
  function modRow(mod) {
    const row = make("div", "", "row"), text = make("p");
    text.style.flex = "1 1 220px";
    text.style.minWidth = "0";
    text.style.overflowWrap = "anywhere";
    const display = library.describe(mod);
    text.append(make("strong", display.name), " " + [mod.enabled ? "Enabled" : "Disabled", display.version,
      mod.file !== display.name ? mod.file : "", megabytes(mod.size)].filter(Boolean).join(" · "));
    if (display.detail) text.append(make("small", display.detail, "prIdentity"));
    const toggle = make("button", mod.enabled ? "Turn off" : "Turn on", "nightButton");
    toggle.type = "button";
    toggle.disabled = !!current.locked;
    toggle.setAttribute("aria-label", toggle.textContent + " " + display.name);
    toggle.onclick = () => {
      if (!current || !confirm(toggle.textContent + " " + display.name + " in " + current.profile.name + "? Harbor saves a backup first.")) return;
      const id = current.profile.id;
      run("Saving a backup and changing the mod…", async () => {
        const {backup} = await rpc("toggle", {...target(), Mod:mod.id, Enabled:!mod.enabled});
        await inspect(id);
        return display.name + (mod.enabled ? " is off." : " is on.") + " Backup: " + backup + ".";
      });
    };
    row.append(text, toggle);
    return row;
  }
  async function loadProfiles(id) {
    clearProfile();
    const {profiles, skipped} = await rpc("list");
    library.choices(field("instance"),profiles,id);
    if (!profiles.length) return "No instances found. Create a Minecraft Java instance in Prism Launcher, then refresh.";
    await inspect(field("instance").value);
    return skipped ? skipped + " unreadable or linked profiles were skipped." : "";
  }
  async function created(result) {
    await loadProfiles(result.instance);
    return result.instance + " is ready in Prism.";
  }

  field("instance").onchange = () => run("Reading profile…", () => inspect(field("instance").value));
  find('[data-do="refresh"]').onclick = () => run("Reading profiles…", () => loadProfiles(field("instance").value));
  launch.onclick = () => {
    if (!current) { alertLine.textContent = "Choose a profile first."; return; }
    if (!confirm("Open " + current.profile.name + " in Prism? Close Prism and Minecraft first. Game Harbor backs up singleplayer worlds before opening Prism. Only continue if you trust the installed mods and launch commands.")) return;
    run("Backing up worlds and opening Prism…", async () => {
      const selection = target();
      try {await rpc("launch", selection);}
      catch (error) {
        if (!String(error).includes("Prism backup unavailable.") ||
            !confirm(String(error) + "\n\nPlay without retrying the missing backups? Game Harbor can still back up changed saves after play if Prism and Minecraft are closed now and the saves are readable.")) throw error;
        await rpc("launch", {...selection,SkipBackup:true});
      }
      return "Sent to Prism Launcher.";
    });
  };
  form("copy").onsubmit = event => {
    event.preventDefault();
    const Name = form("copy").elements.name.value.trim();
    if (!current || !confirm("Copy " + current.profile.name + " to " + Name + "?")) return;
    run("Copying enabled mods…", async () => {
      const result = await rpc("duplicate", {...target(), Name});
      form("copy").reset();
      return created(result);
    });
  };
  form("memory").elements.override.onchange = memoryFields;
  form("memory").onsubmit = event => {
    event.preventDefault();
    const fields = form("memory").elements, Override = fields.override.checked;
    const change = Override ? {Override, Minimum:Number(fields.minimum.value), Maximum:Number(fields.maximum.value)} : {Override};
    if (Override && ![change.Minimum, change.Maximum].every(Number.isInteger)) { alertLine.textContent = "Use whole numbers for memory."; return; }
    if (!current || !confirm("Change memory for " + current.profile.name + "? Harbor saves a backup first.")) return;
    const id = current.profile.id;
    run("Saving memory…", async () => {
      const {backup} = await rpc("memory", {...target(), ...change});
      await inspect(id);
      return "Memory saved. Backup: " + backup + ".";
    });
  };

  async function loadDownloads() {
    list("review").replaceChildren();
    const {files} = await rpc("downloads");
    field("download").replaceChildren(...files.map(f => new Option(f.file + " · " + megabytes(f.size), f.id)));
    return files.length ? "" : "No usable .jar files in Downloads.";
  }
  find('[data-do="downloads"]').onclick = () => run("Reading Downloads…", loadDownloads);
  part("downloads").addEventListener("toggle", () => {
    if (part("downloads").open && !field("download").options.length) run("Reading Downloads…", loadDownloads);
  });
  field("download").onchange = () => list("review").replaceChildren();
  find('[data-do="review"]').onclick = () => {
    const File = field("download").value;
    if (!current || !File) { alertLine.textContent = "Choose a file from Downloads."; return; }
    run("Checking the file…", async () => {
      list("review").replaceChildren();
      const {Instance, Revision} = target();
      reviewCard(await rpc("local", {Instance, Revision, File}), Instance);
    });
  };
  function reviewCard(plan, Instance) {
    const card = make("div", "", "panel"), row = make("form", "", "row");
    card.append(make("strong", plan.name || plan.id),
      make("p", [plan.id, plan.version, plan.side, megabytes(plan.size)].filter(Boolean).join(" · ")),
      make("p", plan.file), make("p", "SHA-512: " + plan.sha512));
    if (plan.needs.length) card.append(make("p", "Check: not found as separate mods: " + plan.needs.join(", ") + ". They may be bundled."));
    card.append(make("p", plan.message));
    const name = make("input"), add = make("button", "Create copy with this mod", "nightButton primary");
    name.maxLength = 48;
    name.required = true;
    name.placeholder = "New instance name";
    name.setAttribute("aria-label", "Name for the new profile");
    row.append(name, add);
    row.onsubmit = event => {
      event.preventDefault();
      const Name = name.value.trim();
      if (!confirm("Create " + Name + " with " + plan.file + "? Mods run as programs on this PC.")) return;
      run("Copying the profile and adding the mod…", async () => {
        // Each review can be used once, including after an error.
        list("review").replaceChildren();
        return created(await rpc("add", {Instance, Plan:plan.plan, Name, Confirm:true}));
      });
    };
    card.append(row);
    list("review").replaceChildren(card);
  }

  el("modCentre").addEventListener("close", ()=>library.reset());
  part("all").addEventListener("toggle", () => {
    if (!part("all").open) library.reset();
    if (!part("all").open || loaded || busy) return;
    loaded = true;
    run("Reading profiles…", () => loadProfiles());
  });
  memoryFields();
}
