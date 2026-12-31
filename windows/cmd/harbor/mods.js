async function packRequest(operation, data = {}) {
  const send = (ID, value) => call("mods", {ID, Players:JSON.stringify(value)});
  let result = await send(operation, data);
  while (result?.job) {
    await new Promise(done => setTimeout(done, 300));
    result = await send("poll", {Job:result.job});
  }
  return result;
}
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
          <input name="query" maxlength="120" placeholder="Search all modpacks" aria-label="Search all modpacks">
          <select name="game" aria-label="Minecraft version"></select>
          <button class="nightButton">Search</button>
        </form>
        <p data-pack-notice aria-live="polite"></p>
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
  const rpc = packRequest;
  async function run(message, action, feedback) {
    if (busy) return;
    busy = true;
    alertLine.textContent = "";
    function update(text, failed=false) {
      status.textContent = failed || feedback ? "" : text;
      alertLine.textContent = failed ? text : "";
      if (feedback) {
        feedback.textContent = text;
        feedback.style.color = failed ? "#ffbda9" : "";
        if (text && el("modCentre").open && !el("packReady")?.contains(document.activeElement)) feedback.scrollIntoView({block:"nearest"});
      }
    }
    update(message);
    const buttons = [...root.querySelectorAll("button, [data-list=packs] select, [data-form=search] select")].filter(b => !b.disabled);
    for (const button of buttons) button.disabled = true;
    try { update(await action() || ""); }
    catch (error) { update(String(error), true); }
    finally {
      busy = false;
      for (const button of buttons) button.disabled = false;
    }
  }
  function button(label, message, action, primary = false) {
    const node = make("button", label, "nightButton" + (primary ? " primary" : ""));
    node.type = "button";
    node.onclick = () => run(message, action, node.closest("[data-list=packs] > .panel")?.querySelector("[data-pack-feedback]"));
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
  const notice = find("[data-pack-notice]");
  form("search").onsubmit = event => {
    event.preventDefault();
    const fields = form("search").elements;
    const Game = fields.game.value, Query = fields.query.value.trim();
    run("Searching Modrinth…", async () => {
      const area = list("packs");
      area.replaceChildren();
      const other = button("Browse CurseForge", "", async () => {
        await rpc("open", {Kind:"curseforge",Query});
      });
      area.append(other);
      const {results,game} = await rpc("search", {Query, Game});
      area.replaceChildren(...results.map(pack => packCard(pack, game)),other);
      if (!results.length) return "No Modrinth packs found. Try another name or browse CurseForge.";
      if (Game && !game) return "No matches for Minecraft " + Game + ". Showing all Minecraft versions instead.";
      return "";
    }, notice);
  };
  function packCard(pack, Game) {
    const node = card(pack.title, "By " + pack.author + " · " + pack.downloads.toLocaleString() + " downloads",
      [pack.games && "Minecraft "+pack.games, pack.loaders, pack.clientOnly && "Client only"].filter(Boolean).join(" · "),
      pack.description);
    const row = make("div", "", "row");
    const feedback = make("p");
    feedback.dataset.packFeedback = "";
    feedback.setAttribute("aria-live","polite");
    feedback.style.overflowWrap = "anywhere";
    const choose = button("Choose version", "Loading versions…", async () => {
      const {versions} = await rpc("versions", {Project:pack.project, Game});
      if (!versions.length) return "No verified .mrpack download up to 256 MiB for this selection. Open the Modrinth page for other options.";
      const select = document.createElement("select");
      select.setAttribute("aria-label", "Version of " + pack.title);
      select.style.maxWidth = "100%";
      const eligible=v=>(v.vanillaClient||(!pack.clientOnly&&!v.clientOnly))&&v.supported&&!v.oversize;
      for (const v of versions) select.add(new Option([v.name || v.number, "Minecraft "+(v.game || v.games), v.loaders, v.type, (eligible(v)?(v.vanillaClient?"Vanilla server · player pack":"Server check required"):"Launcher only"), megabytes(v.size)].filter(Boolean).join(" · "), v.version));
      const preferred = versions.find(eligible);
      if (preferred) select.value = preferred.version;
      const selection = () => versions[select.selectedIndex];
      const compatibility = make("p");
      const add = button("Use this pack", "Downloading and checking server files…", async () => {
        const v = selection();
        const result = await rpc("import", {Project:pack.project, Version:v.version, Game});
        return finishPack(result);
      }, true);
      const download = button("Save file only", "Downloading and verifying the archive…", async () => {
        const result = await rpc("download", {Project:pack.project, Version:selection().version});
        if(typeof refreshPackDownloads==="function")refreshPackDownloads();
        return "File saved only. No server was added. Saved to " + result.path + ". Import it into a new instance in a compatible launcher only if you trust the author.";
      });
      select.onchange = () => {
        const v = selection();
        const reasons = [];
        if (!v.vanillaClient && (pack.clientOnly || v.clientOnly)) reasons.push("Client only");
        if (!v.supported) reasons.push("This Minecraft and loader combination is not supported for hosting. Forge and NeoForge require a tested pack release");
        if (v.oversize) reasons.push("Over the 64 MiB server pack limit");
        add.hidden = !eligible(v);
        add.textContent = v.vanillaClient ? "Use matching vanilla server" : "Use this pack";
        download.textContent = add.hidden ? "Save for launcher only" : "Save file only";
        download.classList.toggle("link",!add.hidden);
        const label = [v.games && "Minecraft "+v.games, v.loaders].filter(Boolean).join(" · ") +
          (/quilt/i.test(v.loaders) ? ". Quilt hosting requires Minecraft 1.21.1 and Quilt Loader 0.27.1" : "");
        compatibility.textContent = eligible(v)&&v.vanillaClient ? label+". This pack runs on players’ PCs. Host matching vanilla Minecraft. Players can join without mods. To use the optional player pack, save the file and import it in Prism." : label + (add.hidden ? " — " + reasons.join(". ") + ". Saving this file cannot create a server. Choose a different release to check for hosting." :
          ". Choose Use this pack to verify the download and select " + (v.game ? "Minecraft " + v.game : "the Minecraft version in the pack") + " for a new server. Save file only puts a copy in Downloads without adding a server.");
        feedback.textContent = "";
      };
      choose.replaceWith(select,add,download);
      node.insertBefore(compatibility,row);
      select.onchange();
    });
    row.append(choose, page("modpack", pack.project));
    node.append(row,feedback);
    return node;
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
    if(selected!=="zomboid")throw Error("Choose Project Zomboid first.");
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
    el("modCentre").close();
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
      select.replaceChildren(new Option("All Minecraft versions", ""), ...versions.map(v => new Option(v.Version, v.Version)));
    } catch (error) { alertLine.textContent = String(error); }
  });
  let prismLoaded = false;
  part("prism").addEventListener("toggle", () => {
    if (!part("prism").open || prismLoaded || busy) return;
    prismLoaded = true;
    run("Reading profiles…", loadPrism);
  });
}
