function renderFriends(container) {
  if (container.querySelector("#friendProfiles")) return;
  const section = document.createElement("details");
  section.id = "friendProfiles";
  section.style.margin = "12px 0";
  section.innerHTML = `
    <summary style="cursor:pointer;color:var(--accent)">Minecraft player list</summary>
    <p>Save names on this PC and add them to any world. Each world keeps its own player list.</p>
    <div id="friendRows"></div>
    <div id="friendEditor" hidden>
      <label>Display name<input id="friendName" maxlength="40" autocomplete="off"></label>
      <label>Minecraft Java name<input id="friendPlayer" maxlength="16" autocomplete="off" spellcheck="false"></label>
      <div class="row">
        <button type="button" class="nightButton primary" id="friendSave">Save profile</button>
        <button type="button" class="nightButton" id="friendCancel">Cancel</button>
      </div>
    </div>
    <button type="button" class="nightButton" id="friendNew">New profile</button>
    <p role="status" id="friendStatus"></p>`;
  container.insertBefore(section, container.querySelector(".consent"));
  const status = el("friendStatus");
  const players = el("players");
  const edit = el("friendEditor");
  let previous = null;
  let busy = false;

  function openEditor(profile) {
    previous = profile;
    el("friendName").value = profile?.Name || "";
    el("friendPlayer").value = profile?.Player || "";
    el("friendNew").hidden = true;
    edit.hidden = false;
    status.textContent = "";
    el("friendName").focus();
  }
  function closeEditor() {
    edit.hidden = true;
    previous = null;
    el("friendNew").hidden = false;
  }
  function addToWorld(profile) {
    if (active || pending) {
      status.textContent = "Stop the server before changing its player list.";
      return;
    }
    const names = players.value.split(",").map(name => name.trim()).filter(Boolean);
    if (!names.some(name => name.toLowerCase() === profile.Player.toLowerCase())) {
      const next = [...names, profile.Player].join(", ");
      if ((players.maxLength >= 0 && next.length > players.maxLength) || names.length >= 12) {
        status.textContent = "This list is full. Remove a player before adding another.";
        return;
      }
      players.value = next;
    }
    el("joinMode").value = "list";
    updateJoinMode();
    players.dispatchEvent(new Event("input", {bubbles:true}));
    status.textContent = profile.Player + " is on this world's list. Start the server to apply it.";
  }
  function showProfiles(profiles) {
    const rows = el("friendRows");
    rows.replaceChildren();
    for (const profile of profiles) {
      const row = document.createElement("div");
      row.style.cssText = "border-top:1px solid var(--stroke);padding:10px 0;overflow-wrap:anywhere";
      const label = document.createElement("strong");
      label.textContent = profile.Name + " · " + profile.Player;
      const buttons = document.createElement("div");
      buttons.className = "row";
      buttons.style.marginTop = "6px";
      function button(text, action) {
        const control = document.createElement("button");
        control.type = "button";
        control.className = "nightButton";
        control.textContent = text;
        control.onclick = action;
        buttons.append(control);
      }
      button("Add to list", () => addToWorld(profile));
      button("Edit", () => openEditor(profile));
      button("Remove", () => {
        buttons.replaceChildren();
        button("Remove profile", () => request("remove", {Previous:profile}));
        button("Cancel", () => showProfiles(profiles));
      });
      row.append(label, buttons);
      rows.append(row);
    }
  }
  async function request(action, payload = {}) {
    if (busy) return;
    busy = true;
    status.textContent = "";
    section.querySelectorAll("button,input").forEach(item => item.disabled = true);
    try {
      const profiles = await call("friends", {ID:action, Players:JSON.stringify(payload)});
      showProfiles(profiles);
      closeEditor();
      if (action === "save") status.textContent = "Profile saved. Use Add to list to include this player.";
      if (action === "remove") status.textContent = "Profile removed. Edit each world's list to change access.";
    } catch (error) {
      status.textContent = String(error);
    } finally {
      busy = false;
      section.querySelectorAll("button,input").forEach(item => item.disabled = false);
    }
  }
  el("friendNew").onclick = () => openEditor(null);
  el("friendCancel").onclick = closeEditor;
  el("friendSave").onclick = () => request("save", {
    Previous: previous,
    Profile: {Name:el("friendName").value, Player:el("friendPlayer").value}
  });
  section.ontoggle = () => {
    if (section.open) request("list");
  };
  el("world").addEventListener("change", () => {
    section.open = false;
    status.textContent = "";
  });
}
