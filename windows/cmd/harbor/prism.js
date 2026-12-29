function initPrismTools() {
  const root = el("prismTools");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Profile and file text is always added with textContent.
  root.innerHTML = `
    <details class="panel" data-part="all">
      <summary>Prism profile tools</summary>
      <p>Edit a Prism Launcher profile on this PC. Close Prism and its games before making changes.</p>
      <div class="row">
        <select data-field="instance" aria-label="Prism profile to edit"></select>
        <button type="button" class="nightButton" data-do="refresh">Refresh</button>
        <button type="button" class="nightButton primary" data-do="launch">Play in Prism</button>
      </div>
      <p data-field="summary"></p>
      <div data-part="tools" hidden>
        <details><summary>Copy profile</summary>
          <p>Copies versions, enabled mods and their update records. Worlds, accounts, settings, launch commands and disabled mods stay in the original.</p>
          <form class="row" data-form="copy">
            <input name="name" maxlength="48" required placeholder="New profile name" aria-label="New profile name">
            <button class="nightButton">Create copy</button>
          </form>
        </details>
        <details><summary>Memory</summary>
          <form class="row" data-form="memory">
            <label><input type="checkbox" name="override"> Use custom memory</label>
            <label>Minimum MiB <input type="number" name="minimum" min="256" max="16384" step="1"></label>
            <label>Maximum MiB <input type="number" name="maximum" min="1024" max="16384" step="1"></label>
            <button class="nightButton">Save memory</button>
          </form>
        </details>
        <details><summary>Turn mods on or off</summary><div data-list="mods"></div></details>
        <details data-part="downloads"><summary>Add a mod from Downloads</summary>
          <p>Harbor adds the mod to a new copy, so this profile stays unchanged. Only use files from authors you trust.</p>
          <div class="row">
            <select data-field="download" aria-label="Mod file in Downloads"></select>
            <button type="button" class="nightButton" data-do="downloads">Refresh files</button>
            <button type="button" class="nightButton" data-do="review">Review file</button>
          </div>
          <div data-list="review"></div>
        </details>
      </div>
      <p role="status"></p><p role="alert"></p>
    </details>`;
  const find = selector => root.querySelector(selector);
  const field = name => find('[data-field="' + name + '"]');
  const part = name => find('[data-part="' + name + '"]');
  const form = name => find('[data-form="' + name + '"]');
  const list = name => find('[data-list="' + name + '"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  let busy = false, loaded = false, current = null;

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
      memoryFields();
    }
  }
  const megabytes = size => (size / 1048576).toFixed(1) + " MB";
  const target = () => ({Instance:current.profile.id, Revision:current.revision, Confirm:true});

  function memoryFields() {
    const fields = form("memory").elements;
    if (busy) return;
    fields.minimum.disabled = fields.maximum.disabled = !fields.override.checked;
  }
  function clearProfile() {
    current = null;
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
      "Minecraft " + profile.minecraft + " · " + profile.loader,
      mods.filter(mod => mod.enabled).length + " of " + mods.length + " mods on",
      linked ? linked + " linked or unreadable mods can’t be edited" : "", locked
    ].filter(Boolean).join(" · ");
    const fields = form("memory").elements;
    fields.override.checked = data.override;
    fields.minimum.value = data.minimum || 512;
    fields.maximum.value = data.maximum || 4096;
    part("downloads").hidden = !profile.fabric;
    list("mods").replaceChildren(...(mods.length ? mods.map(modRow) : [make("p", "No mods in this profile.")]));
    part("tools").hidden = false;
  }
  function modRow(mod) {
    const row = make("div", "", "row"), text = make("p");
    text.style.flex = "1 1 220px";
    text.append(make("strong", mod.name), " " + [mod.version, mod.file, megabytes(mod.size)].filter(Boolean).join(" · "));
    const toggle = make("button", mod.enabled ? "Turn off" : "Turn on", "nightButton");
    toggle.type = "button";
    toggle.setAttribute("aria-label", toggle.textContent + " " + mod.name);
    toggle.onclick = () => {
      if (!current || !confirm(toggle.textContent + " " + mod.name + " in " + current.profile.name + "? Harbor saves a backup first.")) return;
      const id = current.profile.id;
      run("Saving a backup and changing the mod…", async () => {
        const {backup} = await rpc("toggle", {...target(), Mod:mod.id, Enabled:!mod.enabled});
        await inspect(id);
        return mod.name + (mod.enabled ? " is off." : " is on.") + " Backup: " + backup + ".";
      });
    };
    row.append(text, toggle);
    return row;
  }
  async function loadProfiles(id) {
    clearProfile();
    const {profiles, skipped} = await rpc("list");
    field("instance").replaceChildren(...profiles.map(p => new Option(p.name + " · " + p.minecraft + " · " + p.loader, p.id)));
    if (!profiles.length) return "No Prism Launcher profiles found on this PC.";
    field("instance").value = profiles.some(p => p.id === id) ? id : profiles[0].id;
    await inspect(field("instance").value);
    return skipped ? skipped + " unreadable or linked profiles were skipped." : "";
  }
  async function created(result) {
    await loadProfiles(result.instance);
    return result.instance + " is ready in Prism.";
  }

  field("instance").onchange = () => run("Reading profile…", () => inspect(field("instance").value));
  find('[data-do="refresh"]').onclick = () => run("Reading profiles…", () => loadProfiles(field("instance").value));
  find('[data-do="launch"]').onclick = () => {
    if (!current) { alertLine.textContent = "Choose a profile first."; return; }
    if (!confirm("Play " + current.profile.name + " in Prism Launcher? Its mods run as programs on this PC.")) return;
    run("Opening Prism Launcher…", async () => {
      await rpc("launch", target());
      return "Continue in Prism Launcher.";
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
    name.placeholder = "New profile name";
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

  part("all").addEventListener("toggle", () => {
    if (!part("all").open || loaded || busy) return;
    loaded = true;
    run("Reading profiles…", () => loadProfiles());
  });
  memoryFields();
}
