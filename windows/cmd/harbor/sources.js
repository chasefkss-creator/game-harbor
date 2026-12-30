function initSources() {
  const root = el("sourcesPanel");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Provider and file text is always added with textContent.
  root.innerHTML = `
    <details class="panel" data-part="all">
      <summary>Add Minecraft mods</summary>
      <p>Find Fabric mods for a Prism Launcher profile. Harbor adds them to a new copy, so the original stays unchanged.</p>
      <div class="row">
        <select data-field="instance" aria-label="Prism profile"></select>
        <button type="button" class="nightButton" data-act="reload">Refresh</button>
      </div>
      <form class="row" data-form="search">
        <select name="source" aria-label="Mod source"><option value="modrinth">Modrinth</option><option value="curseforge">CurseForge</option></select>
        <input name="query" maxlength="60" autocomplete="off" placeholder="Search mods, or leave empty to browse" aria-label="Search mods">
        <button class="nightButton">Search</button>
        <button type="button" class="nightButton" data-act="site">Open search in browser</button>
      </form>
      <details data-part="key" hidden><summary>CurseForge API key (optional)</summary>
        <p>CurseForge search needs your own approved API key. Without one, search in your browser and choose the saved file from Downloads.</p>
        <p data-text="key"></p>
        <form data-form="key">
          <div class="row">
            <input name="key" type="password" maxlength="512" autocomplete="off" required placeholder="API key" aria-label="CurseForge API key">
            <button class="nightButton">Save key</button>
            <button type="button" class="nightButton" data-act="removeKey">Remove key</button>
            <button type="button" class="nightButton" data-act="console">Get a key</button>
          </div>
          <label><input name="approved" type="checkbox" required> CurseForge approved this key for my use. Encrypt it for my Windows account on this PC.</label>
        </form>
      </details>
      <div class="row"><button type="button" class="nightButton" data-act="downloads">Choose a JAR from Downloads</button></div>
      <p role="status"></p><p role="alert"></p>
      <div data-list="review" tabindex="-1"></div>
      <div data-list="results"></div>
    </details>`;
  const find = selector => root.querySelector(selector);
  const form = name => find('[data-form="'+name+'"]').elements;
  const list = name => find('[data-list="'+name+'"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  const picker = find('[data-field="instance"]'), keyPart = find('[data-part="key"]');
  const providers = {modrinth:"Modrinth", curseforge:"CurseForge"};
  let busy = false, profiles = [];

  function make(tag, text = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  async function rpc(operation, data = {}) {
    const send = (ID, value) => call("sources", {ID, Players:JSON.stringify(value)});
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
    }
  }
  function button(label, message, action, primary = false) {
    const node = make("button", label, "nightButton" + (primary ? " primary" : ""));
    node.type = "button";
    node.onclick = () => run(message, action);
    return node;
  }
  const act = (name, message, action) => find('[data-act="'+name+'"]').onclick = () => run(message, action);
  const megabytes = size => size < 1048576 ? Math.ceil(size / 1024) + " KB" : (size / 1048576).toFixed(1) + " MB";
  function card(title, ...lines) {
    const node = make("div", "", "panel");
    node.style.marginTop = "10px";
    node.append(make("strong", title), ...lines.filter(Boolean).map(line => make("p", line)));
    return node;
  }
  function clear() {
    list("review").replaceChildren();
    list("results").replaceChildren();
  }
  function instance() {
    if (!picker.value) throw Error("Choose a Fabric profile first.");
    return picker.value;
  }

  async function loadProfiles(selected = picker.value) {
    const result = await rpc("profiles");
    profiles = result.profiles;
    picker.replaceChildren(...profiles.map(p => {
      const option = new Option(p.name + " · " + p.minecraft + " · " + p.loader, p.id);
      option.disabled = !p.fabric;
      return option;
    }));
    picker.value = profiles.find(p => p.fabric && p.id === selected)?.id ?? profiles.find(p => p.fabric)?.id ?? "";
    if (!profiles.length) return "No Prism Launcher profiles found on this PC.";
    if (!picker.value) return "Create a Fabric profile in Prism Launcher, then refresh.";
    return result.skipped ? result.skipped + " unreadable or linked profiles were skipped." : "";
  }
  picker.onchange = () => { clear(); status.textContent = alertLine.textContent = ""; };
  act("reload", "Reading profiles…", () => { clear(); return loadProfiles(); });

  // CurseForge key. The saved value is never sent back to this page.
  function showKey(state) {
    find('[data-text="key"]').textContent = state.environment ? "Using the key set for this Windows session." :
      state.ready ? "A key is saved on this PC." :
      state.saved ? "The saved key can’t be read by this Windows account. Save it again." : "No key saved.";
    find('[data-act="removeKey"]').hidden = !state.saved;
  }
  form("search").source.onchange = () => {
    clear();
    keyPart.hidden = form("search").source.value !== "curseforge";
    if (!keyPart.hidden) run("", async () => showKey(await rpc("key")));
  };
  find('[data-form="key"]').onsubmit = event => {
    event.preventDefault();
    const fields = form("key"), Key = fields.key.value, Confirm = fields.approved.checked;
    fields.key.value = "";
    fields.approved.checked = false;
    run("Saving key…", async () => {
      showKey(await rpc("saveKey", {Key, Confirm}));
      return "Key saved. Search CurseForge to try it.";
    });
  };
  act("removeKey", "Removing key…", async () => { showKey(await rpc("removeKey")); return "Key removed."; });
  act("console", "", () => rpc("open", {Kind:"console"}));
  act("site", "", () => {
    const profile = profiles.find(p => p.id === instance());
    return rpc("open", {Kind:"search", Source:form("search").source.value, Query:form("search").query.value.trim(), Game:profile.minecraft});
  });

  // Search and releases
  find('[data-form="search"]').onsubmit = event => {
    event.preventDefault();
    const Source = form("search").source.value, Query = form("search").query.value.trim();
    run("Searching " + providers[Source] + "…", async () => {
      const Instance = instance();
      clear();
      const {results, message, game} = await rpc("search", {Source, Instance, Query});
      list("results").replaceChildren(...results.map(mod => modCard(mod, Source, Instance)));
      return message || (results.length ? "" : "No Fabric mods found for Minecraft " + game + ".");
    });
  };
  function modCard(mod, Source, Instance) {
    const Project = mod.project;
    const node = card(mod.title, mod.author && "By " + mod.author, mod.description), row = make("div", "", "row");
    const choose = button("Choose release", "Loading releases…", async () => {
      const {versions, game} = await rpc("versions", {Source, Instance, Project});
      if (!versions.length) return "No matching release for Minecraft " + game + ".";
      const select = document.createElement("select");
      select.setAttribute("aria-label", "Release of " + mod.title);
      for (const v of versions) select.add(new Option(
        [v.name || v.number, v.name !== v.number && v.number, v.type, v.published, megabytes(v.size), v.manual && "Manual download"].filter(Boolean).join(" · "), v.release));
      choose.replaceWith(select, button("Review files", "Checking required mods…", async () =>
        review(await rpc("plan", {Source, Instance, Project, Release:select.value}), mod.title, Instance), true));
    });
    row.append(choose, button("Open page", "", () => rpc("open", {Kind:"project", Source, Project, Slug:mod.slug})));
    node.append(row);
    return node;
  }

  // Manual downloads
  act("downloads", "Looking in Downloads…", async () => {
    const Instance = instance();
    clear();
    const {files} = await rpc("downloads");
    list("results").replaceChildren(...files.map(file => {
      const node = card(file.file, megabytes(file.size));
      node.append(button("Review file", "Reading this mod…", async () =>
        review(await rpc("local", {Instance, File:file.id}), file.file, Instance)));
      return node;
    }));
    return files.length ? "Choose a Fabric JAR for this profile’s Minecraft version." :
      "No JAR files found. Save a Fabric mod to Downloads and try again.";
  });

  function review(data, title, Instance) {
    const manual = data.mods.some(file => file.manual);
    const box = card("Review · " + title, "For " + data.profile + " · Minecraft " + data.game, data.message);
    window.harborDependencies(box,data);
    for (const file of data.mods) {
      const node = card(file.title,
        [providers[file.source] || "From Downloads", file.number, file.type, megabytes(file.size), file.manual && "Manual download"].filter(Boolean).join(" · "),
        file.file, file.sha512 ? "SHA-512 " + file.sha512 : file.sha1 ? "SHA-1 " + file.sha1 : "");
      if (file.source !== "local") node.append(button("Open file page", "", () => rpc("open",
        {Kind:"release", Source:file.source, Project:file.project, Release:file.release, Slug:file.slug})));
      box.append(node);
    }
    if (!manual) {
      const name = document.createElement("input"), trust = document.createElement("input"), consent = make("label");
      name.maxLength = 48;
      name.placeholder = "Name for the new profile";
      name.setAttribute("aria-label", "Name for the new profile");
      trust.type = "checkbox";
      consent.append(trust, " I trust these exact files and want them only in the new copy.");
      const add = button("Create profile with mods", "Downloading and verifying…", async () => {
        const Name = name.value.trim();
        if (!/^[A-Za-z0-9][A-Za-z0-9 _+-]{0,47}$/.test(Name)) throw Error("Name the profile with 1–48 English letters, numbers, spaces, +, _ or -.");
        if (!trust.checked) throw Error("Confirm that you trust these files.");
        // An approval works once, even if the download or copy fails.
        let result;
        try { result = await rpc("add", {Plan:data.plan, Instance, Name, Confirm:true}); }
        catch (error) {
          list("review").replaceChildren();
          throw Error(String(error) + " Review the files again before retrying.");
        }
        clear();
        const done = "Created " + result.instance + " with " + result.added + " added " + (result.added === 1 ? "mod" : "mods") + ". The original profile is unchanged.";
        try { await loadProfiles(result.instance); }
        catch { return done + " Select Refresh to see it."; }
        return done;
      }, true);
      const row = make("div", "", "row");
      row.style.marginTop = "10px";
      row.append(name, add);
      box.append(make("p", "Close Prism Launcher and Minecraft first."), consent, row);
    }
    list("review").replaceChildren(box);
    list("review").focus({preventScroll:true});
    list("review").scrollIntoView({block:"nearest"});
    return "";
  }

  let loaded = false;
  find('[data-part="all"]').addEventListener("toggle", event => {
    if (event.target !== event.currentTarget || !event.target.open || loaded || busy) return;
    loaded = true;
    run("Reading profiles…", loadProfiles);
  });
}
