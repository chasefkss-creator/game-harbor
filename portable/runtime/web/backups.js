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
.bkDialog select{display:block;width:100%;max-width:100%;min-width:0;background:#303554;color:#f3f1ff;border:1px solid #474d70;border-radius:10px;padding:10px;font:inherit}.bkDialog label{min-width:0}.bk p{margin:0}.bk h2,.bk h3{margin:0;overflow-wrap:anywhere}
.bk button,.bkDialog button,.bkDialog input{font:600 14px/1.35 inherit;font-family:inherit;color:#f3f1ff;background:#303554;border:1px solid #474d70;border-radius:10px;min-height:40px;padding:8px 14px}
.bk button,.bkDialog button{cursor:pointer}.bk button:disabled,.bkDialog button:disabled{opacity:.5;cursor:default}
.bk button.bkMain,.bkDialog button.bkMain{background:#c0adff;border-color:#cfbdff;color:#191330}
.bk button[aria-pressed=true]{background:#9ce6ce;border-color:#9ce6ce;color:#12172d}
.bk :focus-visible,.bkDialog :focus-visible{outline:3px solid #a1ecd8;outline-offset:2px}
.bkTop{display:flex;flex-wrap:wrap;gap:12px;align-items:center;justify-content:space-between}
.bkTop>div{flex:1 1 260px}.bkTop p,.bkQuiet{color:#b2b8d5}
.bkState{min-height:1.5em;margin:12px 0!important;color:#a1ecd8;overflow-wrap:anywhere}.bkState.bad{color:#ffb8c9}
.bkRestore{overflow-wrap:anywhere;margin-bottom:20px}.bkRestore .bkButtons{margin-top:10px}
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
  intro.append(make('h2', 'Backups'), make('p', 'Server worlds and Prism singleplayer saves are listed here. Play on this PC backs up Prism worlds before launch. For a second copy after play, keep Game Harbor open and enable play time recording in Prism.'));
  const refresh = button('Refresh', () => load());
  top.append(intro, refresh);
  const state = make('p', '', 'bkState'), list = make('div'), away = make('section', '', 'bkDrives');
  state.setAttribute('role', 'status');
  const dialog = make('dialog', '', 'bkDialog');
  const restored = make('section', '', 'bkRestore');
  root.append(top, state, restored, list, away);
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
      if (action === 'pin' || action === 'retention') await load(false);
      else await watch(action, started.id, done);
    } catch (error) {say(message(error), true);}
    finally {sending = false; buttons();}
  }
  const message = error => String(error?.message || error).replace(/^Error: /, '');
  async function watch(action = '', id = 0, label = '') {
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
        bar.setAttribute('aria-label', job.message);
        state.append(bar);
        await new Promise(next => setTimeout(next, 700));
      }
      watching = false;
      await load(false);
      // Another window may have started its own copy since.
      if (id && job.id !== id) say('Another copy has run since. Check the list for the result.');
      else say(label + (job.error || job.message), !!job.error);
      if (action === 'verify' || action === 'check') state.scrollIntoView({block:'nearest'});
      if (!job.error && !['export', 'verify', 'check'].includes(action)) changed();
      if (!job.error && action === 'export' && drives) await loadDrives();
    } catch (error) {say(message(error), true);}
    finally {watching = false; buttons();}
  }

  function showRestore(job) {
    restored.replaceChildren();
    const target = job?.restored;
    if (!target || job.busy) return;
    const profile = target.label && target.label !== target.instance ? target.label + ' (' + target.instance + ')' : target.instance;
    const actions = make('div', '', 'bkButtons');
    const play = quick => act('play', {world:target.id, quick, confirm:true});
    actions.append(button('Play restored world', () => play(true), 'bkMain'),
      button('Launch normally', () => play(false)));
    restored.append(make('h3', 'Save folder “' + target.folder + '”'),
      make('p', 'Minecraft title ' + (target.title ? '“' + target.title + '”' : 'unavailable') + ' · Prism instance ' + profile),
      make('p', 'The title may match the original. Close Prism and Minecraft first so Harbor can back up your worlds. ' +
        'If Quick Play is unavailable, launch normally and choose this folder in Singleplayer.', 'bkQuiet'), actions);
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
  async function serverCopy(world, copy) {
    if (sending || watching) return;
    const source = {game:world.game, world:world.id, copy:copy.id};
    sending = true;
    buttons();
    try {
      const plan = await rpc('serverPlan', source);
      ask('Copy to a new server', world.name + ' · Minecraft ' + plan.version + ' · ' + when(copy.at), () => {
        const cancel = button('Cancel', () => dialog.close());
        if (!plan.choices.length) {
          dialog.append(make('p','No matching server is available for this version. Set up the same server pack first.'),cancel);
          return;
        }
        const form = make('form'), label = make('label','Server name'), name = make('input');
        name.required = true;
        name.maxLength = 40;
        name.value = freeName(world.name,'minecraft').replace(' restored',' server');
        label.append(name);
        const pack = make('label','Server pack'), select = make('select');
        select.required = true;
        select.add(new Option('Choose the pack this save needs',''));
        for (const item of plan.choices) select.add(new Option(item.label,item.id));
        pack.append(select);
        const details = make('p','Only the Minecraft version was checked. For modded saves, choose the same server pack. Missing mods can remove blocks and items.');
        const note = make('p','Copies the world into a stopped server with default settings. Your original save stays intact. Review player access before starting. Singleplayer inventory may differ.');
        const row = make('div','','bkButtons');
        row.append(make('button','Create server copy','bkMain'),cancel);
        form.append(label,pack,details,note,row);
        form.onsubmit = event => {
          event.preventDefault();
          if (!select.value || !name.value.trim()) return;
          dialog.close();
          act('serverCopy',{...source, name:name.value.trim(), template:select.value, version:plan.version, confirm:true});
        };
        dialog.append(form);
      });
    } catch (error) {say(message(error),true);}
    finally {sending=false;buttons();}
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
    if (world.game === 'prism') {
      actions.append(button('Copy to server', () => serverCopy(world,copy),'bkMain'));
      actions.append(button('Verify copy', () => act('verify', {game:world.game, world:world.id, copy:copy.id},
        world.name + ' · ' + when(copy.at) + ' — ')));
    }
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
  function retentionRow(world) {
    const row = make('li'), info = make('div');
    const group = world.separateStarts ? ' per group' : '';
    info.append(make('strong', 'Automatic backups'),
      make('small', world.retention ? 'Keep the latest ' + world.retention + group :
        'Unreadable limit. Cleanup is paused until you choose a limit.'));
    const change = button('Change limit', () => ask('Automatic backups for ' + world.name,
      (world.separateStarts ? 'Good saves and pre-start copies each get this many slots. ' : '') +
      'More copies use more disk space. The next backup cleanup removes older copies above the limit. Manual and pinned copies always stay.', () => {
        for (const retention of [6, 12, 24]) {
          const current = retention === world.retention;
          const pick = button('Keep ' + retention + group + (current ? ' (current)' : ''), () => {
            dialog.close();
            act('retention', {game:world.game, world:world.id, retention}, 'Updated the backup limit for ' + world.name + '.');
          }, 'bkPick');
          pick.disabled = current;
          dialog.append(pick);
        }
        dialog.append(button('Cancel', () => dialog.close()));
      }));
    row.append(info, change);
    return row;
  }
  function worldCard(world, open) {
    const card = make('details', '', 'bkWorld' + (world.status === 'crashed' ? ' crashed' : '')), head = make('summary'), key = world.game + '/' + world.id;
    const total = world.copies.reduce((sum, copy) => sum + copy.bytes, 0);
    const good = world.game === 'prism' ? '' : world.lastGood ? 'Last good save: ' + when(world.lastGood) : 'No good save yet';
    head.append(make('strong', world.game === 'prism' ? 'Save folder “' + world.name + '”' : world.name), make('span', [games[world.game], world.instance, good,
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
    if (world.retention !== undefined) copies.append(retentionRow(world));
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
        if (copy.usable) {
          const actions = make('div', '', 'bkButtons');
          actions.append(button('Check copy', () => act('check', {drive:copy.drive, folder:copy.folder},
            copy.world + ' · ' + when(copy.at) + ' — ')),
            button('Bring back', () => askName('Bring back a world',
              'Game Harbor checks this copy, then makes a new world from it. The copy stays on the drive.', copy.world, copy.game,
              name => act('import', {drive:copy.drive, folder:copy.folder, name}), 'Bring back')));
          row.append(actions);
        }
        copies.append(row);
      }
      if (drives.unreadable) copies.append(make('li', (drives.unreadable === 1 ? '1 folder' : drives.unreadable + ' folders') +
        ' in Game Harbor Backups could not be read as a saved copy. Nothing in there was changed.'));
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
      showRestore(data.job);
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
