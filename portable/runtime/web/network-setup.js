// Shared by the two desktop dashboards and the Linux Friends window.
// A network outage must never overwrite the saved account or server settings.
function harborNetworkSetup(mount, probe, changed = () => {}) {
  const doc = mount.ownerDocument;
  const style = doc.createElement('style');
  style.textContent = `
  .harborRoute{display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin:0 0 14px;font:14px/1.45 system-ui;color:#c8d0ef}
  .harborRoute button,.harborWarning button{width:auto;min-height:38px;border:1px solid #485177;border-radius:12px;padding:7px 14px;background:#1c2341;color:#f8f6ff;font:600 14px system-ui;cursor:pointer}
  .harborRoute button:before{content:"";display:inline-block;width:10px;height:10px;margin-right:9px;border-radius:50%;background:var(--route,#9ba5c6)}
  .harborWarning{width:min(510px,92vw);max-height:90vh;overflow:auto;box-sizing:border-box;border:1px solid #505883;border-radius:20px;padding:24px;background:#191f3d;color:#f4f5ff;box-shadow:0 30px 90px #04071f80;font:16px/1.55 system-ui}
  .harborWarning::backdrop{background:#05081bc2}
  .harborWarning h2{font-size:23px;margin:0 0 8px;color:inherit}
  .harborWarning p{color:#d3d9f3;margin:8px 0 16px}
  .harborWarning div{display:flex;flex-wrap:wrap;justify-content:flex-end;gap:10px;margin-top:20px}
  .harborWarning button:last-child{background:#bfacff;color:#161630}
  `;
  doc.head.append(style);
  mount.classList.add('harborRoute');
  mount.innerHTML = '<button type="button" aria-haspopup="dialog">Checking connection…</button><span role="status"></span>';
  const [chip, summary] = mount.children;
  const dialog = doc.createElement('dialog');
  dialog.className = 'harborWarning';
  dialog.setAttribute('aria-labelledby','harborWarningTitle');
  dialog.innerHTML = '<h2 id="harborWarningTitle"></h2><p></p><p></p><div><button type="button">Close</button><button type="button">Check again</button></div>';
  doc.body.append(dialog);
  const [heading, detail, advice] = dialog.children;
  const [dismiss, retry] = dialog.querySelectorAll('button');
  dismiss.onclick = () => dialog.close();
  chip.onclick = () => dialog.showModal();
  const green='#72e2ad', amber='#ffd166', orange='#ffab67', red='#ff818f';
  const states = {
    ok:[green,'Online','Ready to play across homes.','Start a server and invite a friend, or open Join game.'],
    signedout:[green,'Online','Sign in to play across homes.','Open Friends & chat to create an account or link a device. You can also host locally as a guest.'],
    backup:[amber,'Limited connection','Using the backup connection.','You can continue normally. Game Harbor will retry the main connection later.'],
    unreachable:[orange,'LAN only','Online services are unreachable.','Check your internet connection. If your network needs a sign-in, open a browser and finish it. Check that your firewall allows Game Harbor to connect out, or try another network. You don’t need to forward ports.'],
    identity:[red,'Service unavailable','Game Harbor couldn’t verify the service identity.','Check your clock and network. Don’t bypass certificate warnings. Retry later or contact support.'],
    busy:[red,'Service unavailable','All available game connections are in use.','Chat can still work. Close unused game connections or try again later.'],
    month:[red,'Service unavailable','The monthly play allowance has been reached.','Chat can still work. Try local play or wait for the monthly allowance to reset.'],
    unknown:[red,'Service unavailable','Game Harbor couldn’t confirm service availability.','Try again later. Your saved settings haven’t changed.'],
    home:[orange,'LAN only','Using your saved home account.','Open Friends & chat and choose Play across homes to set up online play.'],
    private:[green,'Private community','Using your saved community.','Use Connection help in Friends & chat to check your community.'],
    checkFailed:[red,'Check unavailable','Couldn’t run the local connection check.','Reopen the app or repair the desktop installation.']
  };
  let version = 0;
  async function check() {
    const id = ++version;
    chip.disabled = retry.disabled = true;
    summary.textContent = 'Checking Game Harbor…';
    let result;
    try { result = await probe(); }
    catch { result = {Connection:'checkFailed'}; }
    if (id !== version) return;
    chip.disabled = retry.disabled = false;
    const code = result?.Connection;
    if (!Object.hasOwn(states,code)) { mount.hidden = true; return; }
    const [color, label, text, help] = states[code];
    const fallback = code==='unreachable'||code==='identity';
    mount.hidden = false;
    mount.dataset.route = code;
    chip.style.setProperty('--route',color);
    chip.textContent = label;
    summary.textContent = text;
    heading.textContent = label;
    detail.textContent = text + (fallback?' You can still play on the same local network. We’ll try online again next launch.':'');
    advice.textContent = help;
    dismiss.textContent = fallback?'Stay on LAN':'Close';
    retry.textContent = fallback?'Try online again':'Check again';
    changed(code, fallback);
    if (fallback && !dialog.open) dialog.showModal();
  }
  retry.onclick = () => { dialog.close(); check(); };
  check();
  return check;
}

// Guest hosting uses the existing trusted LAN. Never silently create an
// account, add a firewall exception or downgrade a password-protected save.
function harborHostMode(code, fallback) {
  const login = document.getElementById('hostLogin');
  const guest = document.getElementById('hostGuest');
  const lan = fallback || code === 'home';
  if (login && guest) {
    login.classList.toggle('primary',!lan);
    login.disabled = fallback;
    guest.classList.toggle('primary',lan);
    guest.textContent = lan?'Play on LAN':'Continue as guest';
    const intro = login.parentElement.querySelector('p');
    if (intro) {
      if (!intro.dataset.original) intro.dataset.original = intro.innerHTML;
      if (lan) intro.textContent = 'Play with people on the same network. Start a server and share its home address. Minecraft still requires a game account.';
      else intro.innerHTML = intro.dataset.original;
    }
  }
  const invite = document.getElementById('mcOnline');
  if (invite) invite.disabled = fallback;
}
