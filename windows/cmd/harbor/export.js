function initExport() {
  const root = el("exportPanel");
  if (!root || root.dataset.ready) return;
  root.dataset.ready = "true";
  // Static markup only. Profile and mod text is always added with textContent.
  root.innerHTML = `
    <details class="panel">
      <summary>Share your Prism mods</summary>
      <p>Make a pack for friends from the mods turned on in a Fabric profile. The file has mod references only. Your worlds, settings and JARs stay on this PC.</p>
      <form class="row">
        <select name="instance" aria-label="Prism profile to share"></select>
        <button class="nightButton">Review mods</button>
        <button type="button" class="nightButton" name="reload">Refresh</button>
      </form>
      <div data-part="review"></div>
      <p role="status"></p><p role="alert"></p>
      <div data-part="result"></div>
    </details>`;
  const find = selector => root.querySelector(selector);
  const form = find("form"), picker = form.elements.instance;
  const review = find('[data-part="review"]'), output = find('[data-part="result"]');
  const status = find('[role="status"]'), alertLine = find('[role="alert"]');
  const labels = {client:"Players", server:"Server", both:"Players and server"};
  let busy = false, loaded = false;

  function make(tag, text = "", className = "") {
    const node = document.createElement(tag);
    node.textContent = text;
    if (className) node.className = className;
    return node;
  }
  async function rpc(operation, data = {}) {
    const send = (ID, value) => call("exportPack", {ID, Players:JSON.stringify(value)});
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
    const controls = [...root.querySelectorAll("button, select")].filter(node => !node.disabled);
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
  function clear() {
    review.replaceChildren();
    output.replaceChildren();
  }

  async function loadProfiles() {
    const {profiles, skipped} = await rpc("profiles");
    const previous = picker.value;
    picker.replaceChildren(...profiles.map(p => {
      const option = new Option(p.name + " · " + p.minecraft + " · " + p.loader, p.id);
      option.disabled = !p.fabric;
      return option;
    }));
    const chosen = profiles.find(p => p.fabric && p.id === previous) || profiles.find(p => p.fabric);
    picker.value = chosen ? chosen.id : "";
    clear();
    if (!chosen) return "No Fabric profiles found in Prism Launcher on this PC.";
    return skipped ? skipped + " unreadable or linked profiles were skipped." : "";
  }

  function showReview(profile) {
    const chosen = new Map();
    const enabled = profile.mods.filter(mod => mod.enabled);
    const list = make("div");
    for (const mod of enabled) {
      const card = make("div", "", "panel");
      card.style.marginTop = "10px";
      const select = document.createElement("select");
      select.setAttribute("aria-label", "Where " + mod.name + " runs");
      for (const side in labels) select.add(new Option(labels[side], side));
      select.value = mod.side;
      select.disabled = mod.fixed;
      select.onchange = () => {
        chosen.set(mod.file, select.value);
        output.replaceChildren();
        status.textContent = "";
      };
      const detail = [mod.version, (mod.size / 1048576).toFixed(1) + " MB",
        mod.available ? "Modrinth" : "Friends need this file",
        mod.shared ? "Needed by another mod" : ""].filter(Boolean).join(" · ");
      card.append(make("strong", mod.name), make("p", detail), make("p", mod.file), select);
      list.append(card);
    }
    const build = operation => async () => {
      output.replaceChildren();
      const result = await rpc(operation, {Instance:profile.id, Revision:profile.revision, Sides:Object.fromEntries(chosen)});
      showResult(result);
      return operation === "prepare" ? selectPack(result) : "Saved in Downloads.";
    };
    const row = make("div", "", "row");
    row.style.marginTop = "10px";
    if (enabled.length) row.append(
      button("Save pack for friends", "Checking mods and saving the pack…", build("export"), true),
      button("Prepare server", "Checking server mods and saving the pack…", build("prepare")));
    if (profile.published) row.append(button("Get published pack code", "Checking the published pack with Modrinth…", async () => {
      output.replaceChildren();
      const result = await rpc("published", {Instance:profile.id, Revision:profile.revision});
      showPublished(result);
      return "Checked with Modrinth.";
    }));
    review.replaceChildren(...[profile.problem ? make("p", "Check: " + profile.problem) : "", row, list].filter(Boolean));
    const off = profile.mods.length - enabled.length;
    return profile.name + ": " + enabled.length + " mods to share" + (off ? ", " + off + " turned off and left out." : ".");
  }

  function messageBox(text, note) {
    const field = document.createElement("textarea");
    field.readOnly = true;
    field.rows = 7;
    field.value = text;
    field.style.width = "100%";
    field.setAttribute("aria-label", "Message for friends");
    const copy = make("button", "Copy message", "nightButton primary");
    copy.type = "button";
    copy.onclick = () => {
      alertLine.textContent = "";
      try { copyText(text); status.textContent = note; }
      catch { field.focus(); field.select(); status.textContent = "Press Ctrl+C to copy the selected message."; }
    };
    return [field, copy];
  }
  function showResult(result) {
    const nodes = [make("strong", result.file), make("p", result.path),
      make("p", result.clientMods + " player mods · " + result.serverMods + " server mods")];
    if (result.missing.length) {
      const files = make("ul");
      files.append(...result.missing.map(name => make("li", name)));
      nodes.push(make("p", "Friends must get these exact files from their authors:"), files);
    }
    nodes.push(...messageBox(result.message, "Copied. Attach the .mrpack from Downloads to the same private message."));
    output.replaceChildren(...nodes);
    output.scrollIntoView({block:"nearest"});
  }
  function showPublished(result) {
    const nodes = [make("strong", result.title)];
    if (result.added || result.removed) nodes.push(make("p", "This code shares the original pack, not your changes. Your profile has " +
      result.added + " added or updated mods and " + result.removed + " missing or turned off. Save the pack for friends to share your version."));
    nodes.push(make("p", "Friends get the pack’s published settings. Changes to your settings aren’t included."),
      ...messageBox(result.message, "Copied. Friends don’t need a file with this code."));
    output.replaceChildren(...nodes);
    output.scrollIntoView({block:"nearest"});
  }

  // Selects the pack for a new world. The server stays stopped.
  async function selectPack({pack, index}) {
    if (active) {
      if (library) library.packs[index] = pack;
      return pack.Name + " is ready. Stop the current server, then choose it for a new world.";
    }
    selectGame("minecraft");
    await load("");
    el("pack").selectedIndex = index;
    describePack();
    return pack.Name + " is selected for a new Minecraft server. Name the world and choose Create server. Save a server profile to keep the pack for later.";
  }

  form.elements.reload.onclick = () => run("Reading profiles…", loadProfiles);
  picker.onchange = () => { clear(); status.textContent = alertLine.textContent = ""; };
  form.onsubmit = event => {
    event.preventDefault();
    const Instance = picker.value;
    if (!Instance) { alertLine.textContent = "Choose a Fabric profile."; return; }
    run("Checking each enabled mod…", async () => {
      clear();
      return showReview(await rpc("inspect", {Instance}));
    });
  };
  find("details").addEventListener("toggle", () => {
    if (!find("details").open || loaded || busy) return;
    loaded = true;
    run("Reading profiles…", loadProfiles);
  });
}
