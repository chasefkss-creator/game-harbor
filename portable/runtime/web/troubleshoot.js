// Mounted only from owner game details. No invitation metadata is used.
(() => {
  const titles = Object.freeze({
    valheim: 'Valheim', zomboid: 'Project Zomboid', palworld: 'Palworld', terraria: 'Terraria'
  });
  async function local(game) {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 4000);
    try {
      const response = await fetch('/api/troubleshoot', {
        signal: controller.signal, cache: 'no-store',
        ...(game ? {method:'POST', headers:{'Content-Type':'application/json'},
          body:JSON.stringify({action:'open', game})} : {})
      });
      return response.ok ? await response.json() : null;
    } catch {
      return null;
    } finally {
      clearTimeout(timer);
    }
  }

  window.harborTroubleshoot = async function (slot, game) {
    if (!slot || !Object.hasOwn(titles, game) || slot.dataset.game !== game) return;
    const result = await local();
    if (slot.dataset.game !== game || result?.available !== true) return;
    const button = document.createElement('button'), message = document.createElement('span');
    button.className = 'nightLink';
    button.type = 'button';
    button.textContent = 'Troubleshoot '+titles[game]+' on this PC';
    message.setAttribute('role','status');
    button.onclick = async () => {
      if (slot.dataset.game !== game || slot.closest('[hidden]')) return;
      button.disabled = true;
      message.textContent = 'Opening the local helper…';
      const reply = await local(game);
      message.textContent = reply?.message || 'Couldn’t open the helper. Try Game Harbor Troubleshooter from Applications.';
      button.disabled = false;
    };
    slot.replaceChildren(button, message);
    slot.hidden = false;
  };
})();
