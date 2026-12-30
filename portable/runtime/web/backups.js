// The Backups page, shared by the Linux and Windows apps. Keep both copies identical.
// rpc(action, fields) runs one action on this PC. changed() runs after a world is added.
window.mountBackups = (container, rpc, changed = () => {}) => {
  const games = {minecraft:'Minecraft', prism:'Minecraft singleplayer', valheim:'Valheim', zomboid:'Project Zomboid', palworld:'Palworld', terraria:'Terraria'};
  const kinds = {good:'Good save', start:'Before a start', after:'After play', manual:'Made by you', unsure:'After a crash', old:'Backup'};
  const hints = {good:'Made after the server loaded this world and shut down cleanly.',
    start:'What was saved just before the game started, in case the session went badly.',
    after:'Copied after Minecraft exited. Check the world before relying on this copy.',
    manual:'Made when someone chose to back up.',
    unsure:'Made after a session that ended unexpectedly. Check it before relying on it.',
    old:'Made by an older version of Game Harbor.'};
  let data = {worlds:[], warnings:[]}, drives, sending = false, watching = false, reading = false;

  const make = (tag, text = '', name = '') => {
    const node = document.createElement(tag);
    if (text) node.textContent = text;
    if (name) node.className = name;
    return node;
  };
  const button = (text, work, name = '') => {
    const node = make('button', text, name);
    node.type = 'button';
    node.onclick = work;
    return node;
  };
  const size = bytes => {
    let value = bytes, unit = 0;
    const units = ['bytes', 'KB', 'MB', 'GB', 'TB'];
    while (value >= 1000 && unit < 4) {value /= 1000; unit++;}
    return (unit && value < 10 ? value.toFixed(1) : Math.round(value)) + ' ' + units[unit];
  };
  const when = at => {
    const day = new Date(at), today = new Date(), start = date => new Date(date).setHours(0, 0, 0, 0);
    const time = day.toLocaleTimeString([], {hour:'numeric', minute:'2-digit'});
    const days = Math.round((start(today) - start(day)) / 864e5);
    if (days === 0) return 'Today at ' + time;
    if (days === 1) return 'Yesterday at ' + time;
    return day.toLocaleDateString([], {month:'short', day:'numeric', year:day.getFullYear() === today.getFullYear() ? undefined : 'numeric'}) + ' at ' + time;
  };

  const style = make('style');
  style.textContent = `
.bk p{margin:0}.bk h2,.bk h3{margin:0;overflow-wrap:anywhere}
.bk button,.bkDialog button,.bkDialog input{font:600 14px/1.35 inherit;font-family:inherit;color:#f3f1ff;background:#303554;border:1px solid #474d70;border-radius:10px;min-height:40px;padding:8px 14px}
.bk button,.bkDialog button{cursor:pointer}.bk button:disabled,.bkDialog button:disabled{opacity:.5;cursor:default}
.bk button.bkMain,.bkDialog button.bkMain{background:#c0adff;border-color:#cfbdff;color:#191330}
.bk button[aria-pressed=true]{background:#9ce6ce;border-color:#9ce6ce;color:#12172d}
.bk :focus-visible,.bkDialog :focus-visible{outline:3px solid #a1ecd8;outline-offset:2px}
.bkTop{display:flex;flex-wrap:wrap;gap:12px;align-items:center;justify-content:space-between}
.bkTop>div{flex:1 1 260px}.bkTop p,.bkQuiet{color:#b2b8d5}
.bkState{min-height:1.5em;margin:12px 0!important;color:#a1ecd8;overflow-wrap:anywhere}.bkState.bad{color:#ffb8c9}
.bkState progress{display:block;width:100%;margin-top:6px;accent-color:#bca4ff}
.bkWorld{border:1px solid #393e61;border-radius:14px;background:#1a1e36;margin-top:12px}
.bkWorld.crashed{border-color:#c98a5b}
.bkWorld>summary{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:4px 14px;padding:16px;cursor:pointer;list-style:none;border-radius:14px}
.bkWorld>summary::-webkit-details-marker{display:none}
.bkWorld>summary strong{font-size:17px;overflow-wrap:anywhere}
.bkWorld>summary span{color:#b2b8d5;font-size:14px}
.bkWorld>summary .bkMore{grid-column:2;grid-row:1/3;align-self:center;color:#ded2ff;font-weight:600}
.bkWorld>summary .bkWarn{grid-column:1/-1;color:#ffc896}
.bkCopies{list-style:none;margin:0;padding:0 16px 8px}
.bkCopies li{display:flex;flex-wrap:wrap;gap:8px 14px;align-items:center;justify-content:space-between;padding:12px 0;border-top:1px solid #343858}
.bkCopies small{display:block;color:#b2b8d5;font-size:13px;margin-top:2px}
.bkButtons{display:flex;flex-wrap:wrap;gap:8px}
.bk .bkDrives p{margin-bottom:12px}.bkDrives{margin-top:26px;padding-top:18px;border-top:1px solid #343858}
.bkDialog{width:min(480px,92vw);color:#f0efff;background:#191c34;border:1px solid #474d70;border-radius:16px;padding:22px}
.bkDialog::backdrop{background:#0b0d1ab8}
.bkDialog h2{margin:0 0 8px;font-size:20px}.bkDialog p{margin:0 0 14px;color:#c5c8df}
.bkDialog label{display:block;font-weight:600}.bkDialog input{display:block;width:100%;box-sizing:border-box;margin-top:6px}
.bkDialog .bkPick{display:block;width:100%;text-align:left;margin-bottom:8px}.bkDialog .bkButtons{margin-top:16px}
@media(max-width:560px){.bkCopies .bkButtons{width:100%}.bkCopies .bkButtons button{flex:1 1 auto}}`;
  const root = make('div', '', 'bk'), top = make('div', '', 'bkTop'), intro = make('div');
  intro.append(make('h2', 'Backups'), make('p', 'Server worlds and Prism singleplayer saves are listed here. Use Play on this PC to back up Prism worlds automatically.'));
  const refresh = button('Refresh', () => load());
  top.append(intro, refresh);
  const state = make('p', '', 'bkState'), list = make('div'), away = make('section', '', 'bkDrives');
  state.setAttribute('role', 'status');
  const dialog = make('dialog', '', 'bkDialog');
  root.append(top, state, list, away);
  container.replaceChildren(style, root, dialog);

  function say(text = '', bad = false) {
    state.textContent = text;
    state.classList.toggle('bad', bad);
  }
  function buttons() {
    for (const node of root.querySelectorAll('button')) node.disabled = sending || watching;
  }

  // One action at a time. Copies run in the background, so follow them to the end.
  async function act(action, fields, done = '') {
    if (sending || watching) return;
    sending = true;
    buttons();
    try {
      const started = await rpc(action, fields);
      say(done);
      sending = false;
      if (action === 'pin') await load(false);
      else await watch(action, started.id);
    } catch (error) {say(message(error), true);}
    finally {sending = false; buttons();}
  }
  const message = error => String(error?.message || error).replace(/^Error: /, '');
  async function watch(action = '', id = 0) {
    if (watching) return;
    watching = true;
    buttons();
    try {
      let job;
      for (;;) {
        job = await rpc('job', {});
        if (!job.busy) break;
        say(job.message);
        const bar = make('progress');
        if (job.total) {bar.max = job.total; bar.value = Math.min(job.done, job.total);}
        bar.setAttribute('aria-label', 'Copy progress');
        state.append(bar);
        await new Promise(next => setTimeout(next, 700));
      }
      watching = false;
      await load(false);
      // Another window may have started its own copy since.
      if (id && job.id !== id) say('Another copy has run since. Check the list for the result.');
      else say(job.error || job.message, !!job.error);
      if (!job.error && action !== 'export') changed();
      if (!job.error && action === 'export' && drives) await loadDrives();
    } catch (error) {say(message(error), true);}
    finally {watching = false; buttons();}
  }

  // A free name that every game accepts.
  function freeName(world, game) {
    const taken = new Set(data.worlds.filter(w => w.game === game).map(w => w.name.toLowerCase()));
    const base = (world.replace(/[^A-Za-z0-9 _-]+/g, ' ').replace(/\s+/g, ' ').trim().replace(/^[^A-Za-z0-9]+/, '') || 'World').slice(0, 19).trim();
    for (let n = 1;; n++) {
      const name = base + ' restored' + (n > 1 ? ' ' + n : '');
      if (!taken.has(name.toLowerCase())) return name;
    }
  }
  function ask(title, text, fill) {
    dialog.replaceChildren(make('h2', title), make('p', text));
    fill();
    dialog.showModal();
  }
  function askName(title, text, world, game, accept, submit) {
    ask(title, text, () => {
      const form = make('form'), label = make('label', game === 'prism' ? 'Name for the new save folder' : 'Name for the new world'), input = make('input'), row = make('div', '', 'bkButtons');
      input.maxLength = game === 'terraria' ? 32 : 40;
      input.required = true;
      input.value = freeName(world, game);
      label.append(input);
      const go = make('button', submit, 'bkMain');
      row.append(go, button('Cancel', () => dialog.close()));
      form.append(label, row);
      form.onsubmit = event => {
        event.preventDefault();
        const name = input.value.trim();
        if (!name) return;
        dialog.close();
        accept(name);
      };
      dialog.append(form);
    });
  }
  function restore(world, copy) {
    askName('Restore as a new copy', 'This makes a new world from the save of ' + when(copy.at) + '. ' + world.name + ' stays as it is.',
      world.name, world.game, name => act('restore', {game:world.game, world:world.id, copy:copy.id, name}), 'Restore');
  }
  async function save(world, copy) {
    if (sending || watching) return;
    try {drives = await rpc('drives', {});}
    catch (error) {say(message(error), true); return;}
    showDrives();
    if (!drives.drives.length) {say(noDrive, true); return;}
    ask('Save to another drive', world.name + ', ' + when(copy.at) + ', needs ' + size(copy.bytes) + '. It goes in a folder named Game Harbor Backups. ' +
      (world.game === 'zomboid' ? 'Passwords for the server stay here, but the save includes your players’ game accounts.' : 'Passwords and invitations stay here, but a save can include player names.'), () => {
      for (const drive of drives.drives) {
        const pick = button(drive.label + ' · ' + size(drive.free) + ' free', () => {
          dialog.close();
          act('export', {game:world.game, world:world.id, copy:copy.id, drive:drive.id});
        }, 'bkPick');
        pick.disabled = drive.free < copy.bytes;
        dialog.append(pick);
      }
      const row = make('div', '', 'bkButtons');
      row.append(button('Cancel', () => dialog.close()));
      dialog.append(row);
    });
  }
  const noDrive = 'No other drive found. Plug one in and make sure this PC can open it, then try again.';

  function copyRow(world, copy) {
    const row = make('li'), text = make('div'), actions = make('div', '', 'bkButtons');
    text.append(make('strong', when(copy.at)), make('small', [kinds[copy.kind] || kinds.old, size(copy.bytes),
      copy.fixed ? 'always kept' : copy.pinned ? 'kept forever' : ''].filter(Boolean).join(' · ')));
    text.title = hints[copy.kind] || hints.old;
    actions.append(button('Restore as a new copy', () => restore(world, copy)));
    if (!copy.fixed) {
      const pin = button(copy.pinned ? 'Kept forever' : 'Keep forever', () => act('pin',
        {game:world.game, world:world.id, copy:copy.id, pinned:!copy.pinned},
        copy.pinned ? 'This copy can now make room for newer ones.' : 'This copy will not be cleaned up.'));
      pin.setAttribute('aria-pressed', String(copy.pinned));
      actions.append(pin);
    }
    actions.append(button('Save to another drive', () => save(world, copy)));
    row.append(text, actions);
    return row;
  }
  function worldCard(world, open) {
    const card = make('details', '', 'bkWorld' + (world.status === 'crashed' ? ' crashed' : '')), head = make('summary'), key = world.game + '/' + world.id;
    const total = world.copies.reduce((sum, copy) => sum + copy.bytes, 0);
    const good = world.game === 'prism' ? '' : world.lastGood ? 'Last good save: ' + when(world.lastGood) : 'No good save yet';
    head.append(make('strong', world.name), make('span', [games[world.game], world.instance, good,
      world.copies.length + (world.copies.length === 1 ? ' copy' : ' copies'), total ? size(total) : ''].filter(Boolean).join(' · ')));
    const more = make('span', '', 'bkMore');
    head.append(more);
    if (world.status === 'crashed') head.append(make('span', 'The last session ended unexpectedly. ' +
      (world.lastGood ? 'If the world looks wrong, restore a good save.' : 'Check this world before relying on it.'), 'bkWarn'));
    if (world.status === 'running') head.append(make('span', 'Running now. A new copy is made when it stops.', 'bkWarn'));
    if (world.status === 'gone') head.append(make('span', 'This world is no longer in Game Harbor, but its copies are.', 'bkWarn'));
    card.append(head);
    card.dataset.key = key;
    card.open = open.has(key);
    const label = () => {more.textContent = card.open ? 'Hide' : 'Show copies';};
    const copies = make('ul', '', 'bkCopies');
    if (world.canBackup) {
      const action = button('Back up now', () => act('manual', {game:world.game, world:world.id}));
      const row = make('li');
      row.append(make('span', 'Close Prism and Minecraft before making a manual copy.'), action);
      copies.append(row);
    }
    if (world.copies.length) copies.append(...world.copies.map(copy => copyRow(world, copy)));
    else copies.append(make('li', world.game === 'prism' ? 'No copies yet.' : 'No copies yet. One is made when this server next stops.'));
    card.append(copies);
    card.ontoggle = label;
    label();
    return card;
  }
  function show() {
    const rank = world => world.status === 'crashed' ? 0 : 1, latest = world => world.copies[0]?.at || 0;
    const worlds = [...data.worlds].sort((a, b) => rank(a) - rank(b) || latest(b) - latest(a) || a.name.localeCompare(b.name));
    const open = new Set(Array.from(list.querySelectorAll('.bkWorld[open]'), card => card.dataset.key));
    list.replaceChildren(...worlds.map(world => worldCard(world, open)));
    if (!worlds.length) list.append(make('p', 'Your worlds will appear here after you start one.', 'bkQuiet'));
    buttons();
  }
  function showDrives() {
    away.replaceChildren(make('h3', 'Copies on another drive'), make('p', 'Use these if this PC or its drive ever fails.', 'bkQuiet'));
    const check = button(drives ? 'Check again' : 'Check my drives', async () => {
      if (sending || watching) return;
      check.disabled = true;
      try {await loadDrives();}
      catch (error) {say(message(error), true);}
      finally {check.disabled = false;}
    });
    if (drives) {
      const copies = make('ul', '', 'bkCopies');
      for (const copy of drives.copies) {
        const row = make('li'), text = make('div'), drive = drives.drives.find(d => d.id === copy.drive);
        text.append(make('strong', copy.world), make('small', [games[copy.game] || copy.game, when(copy.at), size(copy.bytes), drive?.label,
          copy.usable ? '' : 'made on another kind of PC, so bring it back there'].filter(Boolean).join(' · ')));
        row.append(text);
        if (copy.usable) row.append(button('Bring back', () => askName('Bring back a world',
          'Game Harbor checks this copy, then makes a new world from it. The copy stays on the drive.', copy.world, copy.game,
          name => act('import', {drive:copy.drive, folder:copy.folder, name}), 'Bring back')));
        copies.append(row);
      }
      if (!drives.copies.length) copies.append(make('li', drives.drives.length ? 'No saved copies found on ' + drives.drives.map(d => d.label).join(', ') + '.' : noDrive));
      away.append(copies);
    }
    away.append(check);
    buttons();
  }
  async function loadDrives() {
    drives = await rpc('drives', {});
    showDrives();
  }
  async function load(clear = true) {
    if (reading) return;
    reading = true;
    try {
      data = await rpc('list', {});
      show();
      if (data.warnings.length) say(data.warnings.join(' '), true);
      else if (clear) say();
    } catch (error) {say(message(error), true);}
    finally {reading = false;}
    if (data.job?.busy && !watching && !sending) watch();
  }
  showDrives();
  return {load};
};
