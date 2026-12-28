function initMods() {
  const root = el("modsPanel");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Provider and file text is always added with textContent.
  root.innerHTML = `
    <details class="panel" data-part="all">
      <summary>Mods and modpacks</summary>
      <details data-part="packs"><summary>Minecraft packs from Modrinth</summary>
        <form class="row" data-form="search">
          <input name="query" maxlength="120" placeholder="Search Fabric modpacks" aria-label="Search Fabric modpacks">
          <select name="game" aria-label="Minecraft version"></select>
          <button class="nightButton">Search</button>
        </form>
        <div data-list="packs"></div>
      </details>
      <details data-part="prism"><summary>Prism Launcher profiles</summary>
        <p>Review installed Fabric mods. Harbor only reads these files.</p>
        <form class="row" data-form="review">
          <select name="instance" aria-label="Prism profile"></select>
          <button class="nightButton">Review mods</button>
          <button type="button" class="nightButton" name="reload">Refresh</button>
        </form>
        <div data-list="prism"></div>
      </details>
      <details data-part="workshop"><summary>Project Zomboid Workshop</summary>
        <form class="row" data-form="workshop">
          <input name="input" maxlength="1000" required placeholder="Workshop item or collection link" aria-label="Workshop item or collection link">
          <button class="nightButton">Look up</button>
        </form>
        <div data-list="workshop"></div>
      </details>
      <p role="status"></p><p role="alert"></p>
    </details>`;
  const find = selector => root.querySelector(selector);
  const part = name => find('[data-part="'+name+'"]');
  const form = name => find('[data-form="'+name+'"]');
  const list = name => find('[data-list="'+name+'"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  let busy = false;

  function make(tag, text = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  async function rpc(operation, data = {}) {
    const send = (ID, value) => call("mods", {ID, Players:JSON.stringify(value)});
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
    const buttons = [...root.querySelectorAll("button")].filter(b => !b.disabled);
    for (const button of buttons) button.disabled = true;
    try { status.textContent = await action() || ""; }
    catch (error) { status.textContent = ""; alertLine.textContent = String(error); }
    finally {
      busy = false;
      for (const button of buttons) button.disabled = false;
    }
  }
  function button(label, message, action, primary = false) {
    const node = make("button", label, "nightButton" + (primary ? " primary" : ""));
    node.type = "button";
    node.onclick = () => run(message, action);
    return node;
  }
  const page = (Kind, ID) => button("Open page", "", () => rpc("open", {Kind, ID}));
  const megabytes = size => (size / 1048576).toFixed(1) + " MB";
  function card(title, ...lines) {
    const node = make("div", "", "panel");
    node.style.marginTop = "10px";
    node.append(make("strong", title), ...lines.filter(Boolean).map(line => make("p", line)));
    return node;
  }

  // Modrinth
  form("search").onsubmit = event => {
    event.preventDefault();
    const fields = form("search").elements, Game = fields.game.value;
    run("Searching Modrinth…", async () => {
      const {results} = await rpc("search", {Query:fields.query.value, Game});
      list("packs").replaceChildren(...results.map(pack => packCard(pack, Game)));
      return results.length ? "" : "No Fabric packs found for Minecraft " + Game + ".";
    });
  };
  function packCard(pack, Game) {
    const node = card(pack.title, "By " + pack.author + " · " + pack.downloads.toLocaleString() + " downloads", pack.description);
    const row = make("div", "", "row");
    const choose = button("Choose version", "Loading versions…", async () => {
      const {versions} = await rpc("versions", {Project:pack.project, Game});
      if (!versions.length) return "No supported downloads for Minecraft " + Game + ".";
      const select = document.createElement("select");
      select.setAttribute("aria-label", "Version of " + pack.title);
      for (const v of versions) select.add(new Option([v.name || v.number, v.type, megabytes(v.size)].join(" · "), v.version));
      const add = button("Download and add", "Downloading and verifying…", async () => {
        const result = await rpc("import", {Project:pack.project, Version:select.value, Game});
        return usePack(result);
      }, true);
      choose.replaceWith(select, add);
    });
    row.append(choose, page("modpack", pack.project));
    node.append(row);
    return node;
  }
  async function usePack({pack, index}) {
    const count = (pack.Mods || []).length;
    if (active) {
      if (library) library.packs[index] = pack;
      return pack.Name + " is ready. Stop the current server, then choose it for a new world.";
    }
    selectGame("minecraft");
    await load("");
    el("pack").selectedIndex = index;
    describePack();
    el("minecraft").scrollIntoView({block:"nearest"});
    return pack.Name + " is selected for a new server with " + count + " server mods. Save a server profile to keep it for later.";
  }

  // Prism
  async function loadPrism() {
    const {profiles, skipped} = await rpc("prism");
    form("review").elements.instance.replaceChildren(...profiles.map(p => {
      const option = new Option(p.name + " · " + p.minecraft + " · " + p.loader, p.id);
      option.disabled = !p.fabric;
      return option;
    }));
    const first = profiles.find(p => p.fabric);
    if (first) form("review").elements.instance.value = first.id;
    list("prism").replaceChildren();
    if (!profiles.length) return "No Prism Launcher profiles found on this PC.";
    return skipped ? skipped + " unreadable or linked profiles were skipped." : "";
  }
  form("review").elements.reload.onclick = () => run("Reading profiles…", loadPrism);
  form("review").onsubmit = event => {
    event.preventDefault();
    const Instance = form("review").elements.instance.value;
    if (!Instance) { alertLine.textContent = "Choose a Fabric profile."; return; }
    run("Reviewing mods…", async () => {
      const {profile, mods, notes} = await rpc("review", {Instance});
      const flagged = mods.filter(m => m.problem).length;
      mods.sort((a, b) => !!b.problem - !!a.problem);
      list("prism").replaceChildren(...notes.map(note => make("p", note)), ...mods.map(mod => card(
        mod.name || mod.id || mod.file,
        [mod.version, mod.side, mod.size ? megabytes(mod.size) : "", mod.enabled ? "" : "Turned off"].filter(Boolean).join(" · "),
        mod.file, mod.problem ? "Check: " + mod.problem : "")));
      return profile.name + ": " + mods.length + " mods, " + flagged + " to check.";
    });
  };

  // Project Zomboid
  function choice(label, checked) {
    const line = make("label"), box = document.createElement("input");
    line.style.display = "block";
    box.type = "checkbox";
    box.checked = checked;
    line.append(box, " " + label);
    return {line, box};
  }
  form("workshop").onsubmit = event => {
    event.preventDefault();
    const Input = form("workshop").elements.input.value;
    run("Looking up Workshop items…", async () => {
      const {items, warnings} = await rpc("workshop", {Input});
      const picks = items.map(item => {
        const node = card(item.title, ...item.warnings.map(w => "Check: " + w));
        const ids = item.ids.map(value => ({value, ...choice("Mod ID: " + value, item.ids.length === 1)}));
        const maps = item.maps.map(value => ({value, ...choice("Map: " + value, item.maps.length === 1)}));
        node.append(...ids.map(x => x.line), ...maps.map(x => x.line));
        let manual;
        if (!ids.length) {
          manual = document.createElement("input");
          manual.maxLength = 100;
          manual.placeholder = "Mod ID from the author";
          manual.setAttribute("aria-label", "Mod ID for " + item.title);
          node.append(manual);
        }
        const row = make("div", "", "row");
        row.append(page("workshop", item.workshop));
        node.append(row);
        return {item, node, ids, maps, manual};
      });
      const apply = button("Add selected to server form", "Adding mods…", () => applyWorkshop(picks), true);
      apply.style.marginTop = "10px";
      list("workshop").replaceChildren(...warnings.map(w => make("p", w)), ...picks.map(p => p.node), apply);
      return items.length + " items found. Review each selection before adding it.";
    });
  };
  async function applyWorkshop(picks) {
    const chosen = [];
    let left = 0;
    for (const {item, ids, maps, manual} of picks) {
      const names = manual ? [manual.value.trim()].filter(Boolean) : ids.filter(x => x.box.checked).map(x => x.value);
      if (!names.length) { left++; continue; }
      if (names.some(name => name.includes("|"))) throw Error("Mod IDs can’t contain a | character.");
      const places = maps.filter(x => x.box.checked).map(x => x.value);
      // Extra maps repeat a Mod ID. The server adapter removes repeated IDs.
      for (let i = 0; i < Math.max(names.length, places.length); i++)
        chosen.push([item.workshop, names[i] || names[0], places[i]]);
    }
    if (!chosen.length) throw Error("Select at least one Mod ID.");
    selectGame("zomboid");
    // The form fills in its saved profile after its first status request.
    const field = name => el("zomboidPanel").querySelector('[name="'+name+'"]');
    for (let n = 0; n < 50 && !field("profile")?.options.length; n++) await new Promise(done => setTimeout(done, 100));
    const text = field("mods");
    if (!text || !field("profile").options.length) throw Error("The server form is still loading. Try again.");
    if (text.disabled) throw Error("Stop the Project Zomboid server before changing its mods.");
    const rows = text.value.split(/\r?\n/).filter(line => line.trim()).map(line => line.split("|").map(x => x.trim()));
    const key = row => row.filter(Boolean).join(" | ");
    let added = 0;
    for (const row of chosen) {
      const conflict = rows.find(old => old[1] === row[1] && old[0] !== row[0]);
      if (conflict) throw Error("Mod ID " + row[1] + " is used by Workshop items " + conflict[0] + " and " + row[0] + ". Keep one.");
      if (rows.some(old => key(old) === key(row))) continue;
      rows.push(row);
      added++;
    }
    if (rows.length > 100) throw Error("Use up to 100 mod entries per server.");
    text.value = rows.map(key).join("\n");
    text.scrollIntoView({block:"center"});
    text.focus({preventScroll:true});
    return added + " entries added to the server form. Choose Save profile to keep them." + (left ? " " + left + " items had no Mod ID selected." : "");
  }

  part("packs").addEventListener("toggle", async () => {
    const select = form("search").elements.game;
    if (!part("packs").open || select.options.length) return;
    try {
      const {versions} = library || await call("library");
      if (select.options.length) return;
      select.replaceChildren(...versions.map(v => new Option(v.Version, v.Version)));
      if (el("version").value) select.value = el("version").value;
    } catch (error) { alertLine.textContent = String(error); }
  });
  let prismLoaded = false;
  part("prism").addEventListener("toggle", () => {
    if (!part("prism").open || prismLoaded || busy) return;
    prismLoaded = true;
    run("Reading profiles…", loadPrism);
  });
}
