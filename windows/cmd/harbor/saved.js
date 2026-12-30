// The dashboard also calls cancelSavedSelection while it is being initialized.
var savedSelection, savedRefresh;

function cancelSavedSelection() {
  if (savedSelection) {
    clearTimeout(savedSelection.timer);
    savedSelection.panel.removeEventListener("input", cancelSavedSelection, true);
    savedSelection.panel.removeEventListener("change", cancelSavedSelection, true);
    savedSelection = null;
  }
  if (savedRefresh) {
    savedRefresh.cancelled = true;
    savedRefresh.again = false;
  }
}

// Keep only display data and stable profile IDs, never credentials or invite codes.
async function savedGroup(game) {
  if (game === "minecraft") {
    const status = await call("status");
    const phase = {preparing:"Preparing", starting:"Starting", running:"Running",
      stopping:"Saving", "needs-attention":"Needs attention"}[status.state];
    const current = phase && await call("controls", {Name:"current"});
    return {profiles:library?.worlds || [], active:current?.world, phase};
  }
  if (game === "valheim") {
    const [list, state] = await Promise.all([call("valheim",{ID:"list"}),call("valheim",{ID:"status"})]);
    const phase = state.Status === "Running" ? "Running" :
      state.Status === "Starting…" ? "Starting" :
      state.Status === "Saving and stopping…" ? "Saving" :
      state.Status?.startsWith("Could not send") ? "Needs attention" : "";
    return {profiles:list.profiles, active:phase && state.ID, phase};
  }
  if (game === "terraria") {
    const {profiles,state} = await call("terraria",{ID:"list"});
    return {profiles, active:state.Active && state.ID,
      phase:state.Stopping ? "Saving" : state.Ready ? "Running" : "Starting"};
  }
  const data = await call("dedicated",{ID:"status", Players:JSON.stringify({Game:game})});
  return {profiles:data.profiles, active:data.busy && data.active,
    phase:data.endpoint ? "Running" : data.status.startsWith("Stopping") ? "Saving" : "Starting"};
}

function savedThumbnail(game) {
  const source = document.querySelector('.game[data-id="'+game+'"] canvas, .game[data-id="'+game+'"] svg.gameScene');
  if (!source) return document.createElement("span");
  const image = source.cloneNode(true);
  image.setAttribute("aria-hidden","true");
  image.setAttribute("class","savedThumb");
  if (source.tagName === "CANVAS") {
    // Crop once at thumbnail size instead of retaining a landscape-sized bitmap per row.
    const size = Math.min(source.width, source.height);
    image.width = image.height = 128;
    image.getContext("2d").drawImage(source, (source.width-size)*.74, 0, size, size, 0, 0, 128, 128);
  } else {
    image.setAttribute("viewBox","0 0 300 164");
    image.setAttribute("preserveAspectRatio","xMidYMid slice");
    image.style.stroke = "none";
  }
  return image;
}

function savedButton(game, id) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "savedRow";
  button.dataset.key = game + ":" + id;
  button.innerHTML = `<span class="savedTitle"><strong></strong><small></small></span>
    <span class="savedStatus"></span>
    <svg class="savedChevron" aria-hidden="true" viewBox="0 0 24 24"><path d="m9 5 7 7-7 7"/></svg>`;
  button.prepend(savedThumbnail(game));
  button.onclick = () => openSaved(game,id);
  return button;
}

function savedText(element, value) {
  if (element.textContent !== value) element.textContent = value;
}

async function refreshSaved() {
  const list = el("savedList");
  if (!list) return;
  if (savedRefresh) {
    savedRefresh.again = true;
    return;
  }
  const request = savedRefresh = {};
  const empty = el("savedEmpty"), warning = el("savedWarning");
  if (!list.childElementCount) {
    empty.hidden = true;
    savedText(warning,"Loading saved servers…");
    warning.hidden = false;
  }
  try {
    const results = await Promise.allSettled(games.map(([game])=>savedGroup(game)));
    if (request.cancelled || request.again || !list.isConnected) return;
    const existing = new Map(Array.from(list.children, button=>[button.dataset.key,button]));
    const issues = [];
    let index = 0;
    for (const [i,[game,title]] of games.entries()) {
      const result = results[i];
      if (game === "minecraft" && !library) issues.push("Waiting for the Minecraft library.");
      if (result.status === "rejected") issues.push("Couldn’t check "+title+".");
      const {profiles,active,phase} = result.value || {};
      const entries = game === "minecraft" ? library?.worlds : profiles;
      for (const profile of entries || []) {
        const key = game+":"+profile.ID;
        const button = existing.get(key) || savedButton(game,profile.ID);
        existing.delete(key);
        const detail = game === "minecraft" ? profile.Pack?.Game :
          game === "valheim" ? (profile.Network === "crossplay" ? "Crossplay" : "Home network") :
          game === "terraria" ? ["Classic","Expert","Master","Journey"][profile.Difficulty] : "";
        const status = result.status === "rejected" ? "Unknown" : active === profile.ID ? phase : "Stopped";
        savedText(button.querySelector("strong"),profile.Name);
        savedText(button.querySelector("small"),[title,detail].filter(Boolean).join(" · "));
        const badge = button.querySelector(".savedStatus");
        savedText(badge,status);
        badge.classList.toggle("running",status==="Running");
        if (list.children[index] !== button) list.insertBefore(button,list.children[index] || null);
        index++;
      }
    }
    for (const stale of existing.values()) stale.remove();
    list.hidden = !index;
    filterSavedServers();
    empty.hidden = !!index || !!issues.length;
    savedText(warning,issues.join(" "));
    warning.hidden = !issues.length;
  } catch (error) {
    if (!request.cancelled) {
      savedText(warning,"Couldn’t display saved servers. Please try again.");
      warning.hidden = false;
    }
  } finally {
    savedRefresh = null;
    if (request.again) return refreshSaved();
  }
}

async function openSaved(game,id) {
  selectGame(game);
  const panel = el(game === "minecraft" ? "minecraft" : game === "terraria" ? "tools" : game+"Panel");
  const selector = {minecraft:"#world", valheim:"#vhProfile", terraria:"#terraWorld"}[game] || 'select[name="profile"]';
  const request = savedSelection = {panel};
  panel.addEventListener("input",cancelSavedSelection,true);
  panel.addEventListener("change",cancelSavedSelection,true);
  const fail = message => {
    if (savedSelection !== request) return;
    cancelSavedSelection();
    report(message);
  };
  try {
    // The home snapshot may predate an automatic start. Recheck before changing the form.
    const group = await savedGroup(game);
    if (savedSelection !== request) return;
    if (!group.profiles?.some(p=>p.ID===id)) return fail("This server is no longer available.");
    if (group.active && group.active !== id) return fail("Stop the active server for this game before switching worlds.");
    const deadline = Date.now()+5000;
    // Panel construction is lazy. Its ready flag is set before its options and handlers exist.
    const choose = () => {
      if (savedSelection !== request) return;
      if (panel.hidden) return cancelSavedSelection();
      const field = panel.querySelector(selector);
      if (field?.onchange && Array.from(field.options).some(option=>option.value===id)) {
        if (!field.disabled) {
          cancelSavedSelection();
          field.value = id;
          field.dispatchEvent(new Event("change",{bubbles:true}));
          return;
        }
        if (field.value === id) return cancelSavedSelection();
        if (group.active || game === "minecraft" && active) return fail("The server controls are busy. Try again after stopping.");
      }
      if (Date.now()>=deadline) return fail("Couldn’t select that server. Refresh and choose the world again.");
      request.timer = setTimeout(choose,60);
    };
    // Let the panel's first load finish choosing its default before applying the requested ID.
    request.timer = setTimeout(choose,0);
  } catch (error) {
    fail("Couldn’t check this server. Refresh and try again.");
  }
}

function filterSavedServers() {
  const query = el("savedQuery");
  if (!query) return;
  const buttons = [...el("savedList").children];
  const term = query.value.trim().toLowerCase();
  el("savedFind").hidden = !query.value && buttons.length < 5;
  let shown = 0;
  for (const button of buttons) {
    button.hidden = ![...button.querySelectorAll("strong,small,.savedStatus")].some(part=>part.textContent.toLowerCase().includes(term));
    if (!button.hidden) shown++;
  }
  savedText(el("savedCount"),term ? shown+" of "+buttons.length+" servers" : "");
}
el("savedQuery")?.addEventListener("input",filterSavedServers);
