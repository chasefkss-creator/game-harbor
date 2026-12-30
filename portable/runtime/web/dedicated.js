// Dedicated worlds share a feed. Keep each game's create form and rooms separate.
window.dedicatedPanel = (() => {
  const panel = $('dedicated'), create = $('dsCreate'), rooms = $('dsRooms');
  const status = $('dsStatus'), result = $('dsResult'), overrides = $('dsOverrides');
  const hostSelect = $('dsHostSelect'), network = $('dsNetwork');
  const path = '/api/dedicated';
  let active = '', formGame = '', data, timer, reading = false, sending = false, revision = 0;
  let formSchema = '', roomView = '', restoredId = '';
  let chosenHost, hostOptions = '', pendingTimer;
  const game = () => data?.games.find(item => item.id === active);
  const hosts = () => data?.owner ? (data.hosts || []).filter(host => host.game === active) : [];
  const offeredHost = id => hosts().find(host => host.id === id);
  const windowsSelected = () => data?.owner && !!chosenHost;
  const resumeHost = room => room.location === 'windows' && offeredHost(room.resumeHost);
  const presetName = name => String(name).replace(/[_-]/g, ' ').replace(/^./, letter => letter.toUpperCase());
  const inputs = () => [...overrides.querySelectorAll('input, select')];
  let editing = '';
  const profile = document.createElement('button'), cancelEdit = document.createElement('button');
  profile.type = 'submit';
  profile.textContent = 'Save profile';
  cancelEdit.type = 'button';
  cancelEdit.textContent = 'Cancel edit';
  cancelEdit.hidden = true;
  create.append(profile,cancelEdit);
  const palNotes = document.createElement('details');
  palNotes.innerHTML = '<summary>Palworld mods</summary><p>Palworld supports server mods on Windows only. This server runs without mods. For a modded game, use a separate Windows server with matching server-compatible packages. Check each author’s instructions for client dependencies.</p><a href="https://docs.palworldgame.com/settings-and-operation/mod/" target="_blank" rel="noopener noreferrer">Official mod setup</a>';
  $('dsSettings').append(palNotes);
  function resetProfile() {
    editing = '';
    create.reset();
    for(const input of inputs()) input.value = '';
    $('dsMods').value = '';
    chosenHost = undefined;
    clearSteam();
    render();
  }
  cancelEdit.onclick = resetProfile;

  let actionProblem = false; // A background refresh must not hide why an action failed.
  function problem(message = '', retry = false) {
    actionProblem = !!message && !retry;
    $('dsProblem').textContent = message;
    $('dsProblem').hidden = !message;
    $('dsRetry').hidden = !retry;
  }

  const order = document.createElement('div');
  $('dsWorkshop').append(order);
  let orderValue;
  function previewMods() {
    const text = $('dsMods');
    if (orderValue === text.value) return;
    orderValue = text.value;
    order.replaceChildren();
    const rows = text.value.split('\n').filter(line => line.trim());
    if (!rows.length || rows.length > 100) return;
    steamText(order,'small','Load libraries first. Move map folders into the order given by the author.');
    rows.forEach((line,index)=>{
      const [,id,map] = line.split('|').map(value=>value.trim());
      const row = document.createElement('div');
      row.className = 'line';
      steamText(row,'span',[id,map].filter(Boolean).join(' / ') || 'Check this entry');
      for (const [label,offset] of [['Earlier',-1],['Later',1],['Remove',0]]) {
        if (offset && !rows[index+offset]) continue;
        const button = steamText(row,'button',label);
        button.type = 'button';
        button.onclick = () => {
          const [entry] = rows.splice(index,1);
          if (offset) rows.splice(index+offset,0,entry);
          text.value = rows.join('\n');
          preview();
        };
      }
      order.append(row);
    });
  }

  function preview() {
    const current = game();
    if (!current || !current.presets.length) return;
    const preset = $('dsPreset').value;
    const online = network.value === 'online';
    $('dsNetworkNote').textContent = windowsSelected() ?
      'Windows hosts are available on the home network. Keep port forwarding off.' : online ?
      'A new password is generated each time you start. Invite online in Friends & chat and send the password privately.' :
      'For friends away, choose Online. Home games have no password. Keep port forwarding off for this mode.';
    const defaults = current.defaults?.[preset] || {};
    const settings = inputs().flatMap(input => {
      const key = input.name, value = defaults[key] ?? current.settings[key][3];
      input.placeholder = value == null ? 'Preset value' : String(value);
      if (input.tagName === 'SELECT') {
        if (!input.value) return [];
        return [current.settings[key][0] + (input.value === '1' ? ' on' : ' off')];
      }
      if (!input.value && !['players','day','xp','resources','capture','zombies'].includes(key)) return [];
      const chosen = input.value || (current.defaults ? value : null);
      return chosen == null ? [] : [current.settings[key][0] + ' ' + chosen];
    });
    if (active === 'zomboid') previewMods();
    controls();
    const mods = active === 'zomboid' ? $('dsMods').value.split('\n').filter(line => line.trim()).length : 0;
    $('dsPreview').textContent = [
      'Preview', presetName(preset), duration($('dsHours').value), online ? 'Online' : 'Home network',
      ...settings, mods ? mods + ' Workshop ' + (mods === 1 ? 'entry' : 'entries') : ''
    ].filter(Boolean).join(' · ');
  }

  function settingsForm(current) {
    const key = JSON.stringify([current.id, current.presets, current.settings]);
    if (formSchema === key) return;
    const preset = $('dsPreset'), previous = preset.value;
    const values = Object.fromEntries(inputs().map(input => [input.name, input.value]));
    preset.replaceChildren(...current.presets.map(name => new Option(presetName(name), name)));
    if (current.presets.includes(previous)) preset.value = previous;
    overrides.innerHTML = Object.entries(current.settings).map(([key, setting]) => {
      const [label, min, max] = setting;
      if (min === 0 && max === 1) {
        return '<label>' + esc(label) + '<select name="' + esc(key) + '"><option value="">Use game default</option><option value="1">On</option><option value="0">Off</option></select></label>';
      }
      return '<label>' + esc(label) + ' <small>' + esc(min) + '–' + esc(max) +
        '</small><input type="number" name="' + esc(key) + '" min="' + esc(min) + '" max="' +
        esc(max) + '" step="' + (['players','day','startMonth','saveMinutes','bases'].includes(key) ? '1' : 'any') + '"></label>';
    }).join('');
    for (const input of inputs()) input.value = values[input.name] ?? '';
    $('dsSettings').hidden = !inputs().length;
    formSchema = key;
  }

  function control(action, label) {
    return '<button type="button" data-action="' + action + '">' + label + '</button>';
  }

  function field(key, label, value) {
    if (!value) return '';
    return '<div class="line"><span>' + label + '</span><code>' + esc(value) +
      '</code><button type="button" data-copy="' + key + '">Copy ' + label.toLowerCase() + '</button></div>';
  }

  function connectionDetails(room) {
    if (room.status !== 'running' || !(room.address || room.invite)) return '';
    const zomboid = room.game === 'zomboid';
    const endpoint = zomboid && /^(.+):(\d+)$/.exec(room.address || '');
    const heading = zomboid ? '<span>Join in Project Zomboid' +
      (room.address ? ' · <code>' + esc(room.address) + '</code>' : '') + '</span>' :
      'Join in Palworld';
    const steps = endpoint ?
      '<p>Open Multiplayer (or Join) → Favorites → Add Server. Enter the IP and port below. ' +
      (room.password ? 'Enter the server password in Server Password. ' : 'Leave Server Password blank. ') +
      'Save the favorite and connect with your in-game account, or choose Add New Account for a new player. ' +
      'Use the same account to continue an existing character.</p>' :
      room.address ? '<p>In Palworld, open Join Multiplayer Game. Paste the address at the bottom. ' +
        (room.password ? 'Enable the password option. ' : '') + 'Choose Connect.</p>' : '';
    const network = room.address && room.network === 'online' ?
      '<p>Outside the home network, ask the host for their reachable address.</p>' : '';
    const address = endpoint ? field('ip', 'IP address', endpoint[1]) + field('port', 'Port', endpoint[2]) :
      field('address', 'Address', room.address);
    return '<details data-section="connection"' + (endpoint ? ' open' : '') + '><summary>' + heading +
      '</summary>' + steps + network + address +
      (room.password ? '<details data-section="password"><summary>Show server password</summary>' +
        field('password', 'Server password', room.password) + '<p>Send the password privately, separately from your invite.</p></details>' : '') +
      field('invite', 'Game Harbor invite', room.invite) + '</details>';
  }

  function stopTimer(room) {
    if (!data.owner || room.status !== 'running' || room.location === 'windows' || !room.timerToken) return '';
    const choices = [[15,'15 minutes'],[30,'30 minutes'],[60,'1 hour'],[120,'2 hours']];
    if (room.expires) choices.push([0,'Cancel timer']);
    return '<details data-section="timer"><summary>Save and stop timer</summary>' +
      '<p>Choose how long to keep playing. The countdown starts now and replaces any timer for this session. Warn players before they disconnect.</p>' +
      '<div class="line">' + choices.map(([minutes,label]) =>
        '<button type="button" data-action="timer" data-minutes="' + minutes + '">' + label + '</button>'
      ).join('') + '</div></details>';
  }

  function roomCard(room) {
    const {status, name} = room, current = game();
    const running = status === 'running';
    const windows = room.location === 'windows';
    const canResume = ['stopped','failed'].includes(status) && (!windows || resumeHost(room));
    const settings = Object.entries(room.settings || {}).flatMap(([key, value]) =>
      current.settings[key] ? [current.settings[key][0] + ' ' + value] : []);
    const mods = (room.mods || []).map(mod => mod.id || mod.workshop);
    const summary = [windows ? (room.hostName ? room.hostName + ' · Windows' : 'Windows') : '',
      presetName(room.preset || ''), running ? (room.expires ? 'Save and stop ' + when(room.expires) : 'Until stopped') : duration(room.hours),
      room.network === 'lan' ? 'Home network' : room.network === 'online' ? 'Online' : '',
      running && room.gameVersion ? 'Build ' + room.gameVersion : '',
      running && Number.isInteger(room.playerCount) && room.playerCount >= 0 ?
        room.playerCount + (room.playerCount === 1 ? ' player online' : ' players online') : '',
      ...settings].filter(Boolean);
    const controls = !data.owner ? (status === 'pending' ? control('stop', 'Cancel request') : '') :
      status === 'pending' ?
      control('approve', 'Approve and start') + control('decline', 'Decline') :
      (running ? inviteActions(true, !!room.share) : '') +
      (running || status === 'starting' ? control('stop', 'Stop server') : '') +
      (!windows && running && active === 'zomboid' ? control('save', 'Save now') : '') +
      (canResume ? control('resume', 'Resume world') : '') +
      (!windows && canResume && room.editable !== false ? control('edit', 'Edit profile') : '') +
      (!windows ? control('template','Use settings for new world') : '') +
      (!windows && canResume ? control('backup', 'Create backup') : '');
    const saved = room.copies || (room.backups || []).map(id => ({id}));
    const restore = !windows && data.owner && saved.length ?
      '<details data-section="restore"><summary>Saved copies (' + saved.length + ')</summary>' +
      '<form data-restore><p>Restore brings a copy back under Your worlds, ready to resume. A pinned save is never cleaned up.</p>' +
      '<label>Saved copy<select name="backup" required>' +
      saved.map((copy, index) => '<option value="' + esc(copy.id) + '"' + (copy.pinned ? ' data-pinned' : '') + '>' +
        esc(copyLabel(copy, index === 0)) + '</option>').join('') +
      '</select></label><label>Name for a restored copy<input name="name" maxlength="40" required autocomplete="off"></label>' +
      '<div class="line"><button>Restore copy</button><button type="button" data-pin>' +
      (saved[0].pinned ? 'Unpin save' : 'Pin save') + '</button></div></form></details>' : '';
    const otherWorld = canResume && room.id === restoredId && data.rooms.find(other =>
      other.game === room.game && other.location !== 'windows' && ['starting','running','stopping'].includes(other.status));
    return '<article data-id="' + esc(room.id) + '"><div class="line"><h3>' + esc(name) +
      '</h3><span class="status ' + esc(status) + '">' + esc(statusText[status] || status) + '</span></div>' +
      '<p>' + esc(summary.join(' · ')) + '</p>' +
      (mods.length ? '<p>Workshop mods · ' + esc(mods.join(', ')) + '</p>' : '') +
      (room.players?.length ? '<p>Players · ' + esc(room.players.join(', ')) + '</p>' : '') +
      (room.message ? '<p>' + esc(room.message) + '</p>' : '') +
      (otherWorld ? '<p>Stop ' + esc(otherWorld.name) + ' before resuming this copy.</p>' : '') +
      connectionDetails(room) +
      (controls ? '<div class="line">' + controls + '</div>' : '') + stopTimer(room) + restore + '</article>';
  }

  function renderRooms() {
    const worlds = data.rooms.filter(room => room.game === active);
    const restored = worlds.findIndex(room => room.id === restoredId);
    if (restored > 0) worlds.unshift(...worlds.splice(restored, 1));
    const view = worlds.map(roomCard).join('') || '<p>Start a world or enter an invite.</p>';
    if (view === roomView) return;
    roomView = view;
    const draft = new Map([...rooms.querySelectorAll('article')].map(card => {
      const form = card.querySelector('[data-restore]');
      return [card.dataset.id, {
        open: new Map([...card.querySelectorAll('details')].map(details => [details.dataset.section, details.open])),
        name: form?.elements.name.value, backup: form?.elements.backup.value
      }];
    }));
    rooms.innerHTML = view;
    for (const card of rooms.querySelectorAll('article')) {
      const previous = draft.get(card.dataset.id);
      if (!previous) continue;
      for (const details of card.querySelectorAll('details')) {
        details.open = previous.open.get(details.dataset.section) ?? details.open;
      }
      const form = card.querySelector('[data-restore]');
      if (!form || previous.name == null) continue;
      form.elements.name.value = previous.name;
      if ([...form.elements.backup.options].some(option => option.value === previous.backup)) {
        form.elements.backup.value = previous.backup;
      }
      pinLabel(form);
    }
  }

  function pinLabel(form) {
    const chosen = form.elements.backup.selectedOptions[0];
    form.querySelector('[data-pin]').textContent = chosen?.hasAttribute('data-pinned') ? 'Unpin save' : 'Pin save';
  }

  function roomElement(id) {
    return [...rooms.children].find(element => element.dataset.id === id);
  }

  let lastRecommended='';
  function recommendedName() {
    const base = active==='zomboid' ? 'Knox County' : 'Pal Islands';
    let name=base, n=1;
    while(data.rooms.some(r=>r.game===active && r.name?.toLowerCase()===name.toLowerCase())) name=base+' '+(++n);
    return name;
  }
  const customDraft = () => $('dsName').value.trim() || network.value !== 'lan' ||
    $('dsPreset').value !== 'standard' || $('dsHours').value !== '0' || inputs().some(input => input.value) ||
    (active === 'zomboid' && $('dsMods').value.trim());
  $('dsRecommended').onclick = () => {
    if (customDraft() || !data?.owner || !state.owner || !game()?.installed || $('dsRecommended').disabled || $('dsQuick').hidden) return;
    lastRecommended=recommendedName();
    update({action:'start',game:active,name:lastRecommended,settings:{},mods:[],preset:'standard',hours:0,network:'lan'});
  };
  function controls() {
    if (!data) return;
    const current = game();
    const unavailable = windowsSelected() ? !offeredHost(chosenHost.id) : !current?.installed;
    const live = data.rooms.find(r=>r.game===active && r.location!=='windows' && ['starting','running','stopping'].includes(r.status));
    const failed=data.rooms.find(r=>r.game===active && r.name===lastRecommended && r.status==='failed');
    $('dsQuick').hidden = !current || !data.owner || !state.owner || windowsSelected() || !!editing || (!live && !!customDraft());
    $('dsRecommended').disabled = sending || !!live || !current?.installed || !!current?.installing || !current?.presets.includes('standard');
    $('dsQuick').querySelector('h2').textContent=live ? 'Current server' : 'New world on this PC';
    $('dsQuick').querySelector('p').hidden=!!live;
    $('dsRecommended').hidden = !!live;
    $('dsInviteStep').hidden = live?.status !== 'running';
    $('dsInviteStep').onclick = () => {
      const card = roomElement(live.id);
      card?.scrollIntoView({block:'center'});
      card?.querySelector('[data-invite],summary')?.focus({preventScroll:true});
    };
    $('dsQuickNote').textContent = live ? live.name+' · '+(live.status==='running' ? 'Running · '+(live.expires ? 'Save and stop '+when(live.expires) : 'Until stopped') : live.message || live.status) :
      failed ? 'Could not start '+failed.name+'. '+(failed.message || 'Check Your worlds below.') :
      current?.installing ? 'Wait for installation to finish.' : !current?.installed ? 'Install the dedicated server below first.' :
      !current.presets.includes('standard') ? 'Standard settings unavailable.' : 'New server · '+recommendedName();
    $('dsStart').disabled = sending || !current?.presets.length || (data.owner && unavailable);
    hostSelect.disabled = sending || !!editing;
    profile.hidden = !data.owner || windowsSelected();
    profile.disabled = sending || !current?.presets.length;
    profile.textContent = editing ? 'Save changes' : 'Save profile';
    cancelEdit.hidden = !editing;
    $('dsStart').hidden = !!editing;
    if (editing) $('dsStart').disabled = true;
    $('dsInstall').disabled = sending || !!current?.installing;
    $('dsJoinButton').disabled = sending;
    rooms.querySelectorAll('button:not([data-copy])').forEach(button => {button.disabled = sending;});
  }

  function renderHosts(current) {
    if (!data.owner) chosenHost = undefined;
    const available = hosts();
    const stale = chosenHost && !offeredHost(chosenHost.id);
    const options = available.map(host => [host.id, host.actor + ' · Windows', false]);
    if (stale) options.push([chosenHost.id, chosenHost.actor + ' · Offer expired', true]);
    const key = JSON.stringify(options);
    if (key !== hostOptions) {
      hostSelect.replaceChildren(new Option('Linux', ''), ...options.map(([id, label, disabled]) => {
        const option = new Option(label, id);
        option.disabled = disabled;
        return option;
      }));
      hostOptions = key;
    }
    hostSelect.value = chosenHost?.id || '';
    $('dsHostPicker').hidden = !options.length;
    $('dsHost').textContent = options.length ? (current.port ? 'Default port ' + current.port : '') :
      'Linux' + (current.port ? ' · Default port ' + current.port : '');
    $('dsHost').hidden = windowsSelected() || !$('dsHost').textContent;
    network.disabled = windowsSelected();
    if (windowsSelected()) network.value = 'lan';
    return stale;
  }

  function render() {
    const current = game();
    $('dsLoading').hidden = !!data;
    $('dsContent').hidden = !current;
    $('dsQuick').hidden=true;
    if (!current) return;
    const stale = renderHosts(current);
    const windows = windowsSelected();
    $('dsHeading').textContent = data.owner ? 'Host a world' : 'Request a world';
    $('dsStart').textContent = data.owner ? 'Start server' : 'Request server';
    // A host can review a Workshop list before committing to a server install.
    create.hidden = false;
    palNotes.hidden = current.id !== 'palworld';
    // Installing again updates the server, which needs its worlds stopped.
    $('dsInstall').hidden = !data.owner || windows || (current.installed && data.rooms.some(room =>
      room.game === active && ['starting','running','stopping'].includes(room.status)));
    // A server being updated is listed as not installed until it finishes; its message says which.
    $('dsInstall').textContent = current.installing ?
      (current.message.startsWith('Updating') ? 'Updating on Linux…' : 'Installing on Linux…') :
      current.installed ? 'Update server on Linux' : 'Install on Linux';
    status.textContent = stale ? 'The Windows host offer expired. Choose a host to continue.' :
      windows ? '' : current.message || (current.installing ? 'Installing on Linux…' :
      current.installed ? '' : data.owner ? 'Install the dedicated server to start hosting.' :
        'The owner needs to install the dedicated server before approving your request.');
    status.hidden = !status.textContent;
    $('dsWorkshop').hidden = current.id !== 'zomboid';
    steam.hidden = !steamOwner();
    if (steam.hidden) clearSteam();
    settingsForm(current);
    preview();
    renderRooms();
    controls();
  }

  async function update(body) {
    if (sending || (!body && (!active || reading || document.hidden))) return;
    const next = ++revision, selected = active;
    const knownRooms = body?.action === 'restore' ? new Set(data.rooms.map(room => room.id)) : null;
    let focus;
    if (body) {
      sending = true;
      pendingTimer = undefined;
      result.textContent = 'Sending…';
      problem();
      controls();
    } else {
      reading = true;
    }
    try {
      const current = await api(path, body);
      if (next !== revision) return;
      const copies = knownRooms && current.rooms.filter(room =>
        room.game === selected && room.name === body.name && !knownRooms.has(room.id));
      const restored = copies?.length === 1 ? copies[0] : null;
      if (restored) restoredId = restored.id;
      data = current;
      render();
      if (body?.action === 'timer' && selected === active) {
        pendingTimer = body;
        result.textContent = 'Waiting for the server to update its timer…';
      }
      if (pendingTimer) {
        const room = current.rooms.find(room => room.id === pendingTimer.id);
        if (room?.status !== 'running' || pendingTimer.timerToken !== room.timerToken) {
          result.textContent = room?.status !== 'running' ? 'Server is no longer running.' :
            room.expires ? room.name + ' will save and stop ' + when(room.expires) + '.' :
            room.name + ' will run until stopped.';
          pendingTimer = undefined;
        }
      }
      if (active && (body || !actionProblem || !game())) problem(game() ? '' : 'This game is unavailable on the host PC.', !game());
      if (!body || selected !== active) return;
      if (body.action === 'join') {
        $('dsInvite').value = '';
        const joined = data.rooms.find(room => room.id === current.joined || room.invite === body.invite);
        if (joined) {
          if (joined.game !== active) selectGame(joined.game);
          const card = roomElement(joined.id);
          const details = card?.querySelector('[data-section="connection"]');
          if (details) {
            details.open = true;
            focus = details.querySelector('summary');
          }
        }
        result.textContent = 'World added. Use its connection details to join in the game.';
      } else if (body.action === 'restore') {
        const source = roomElement(body.id)?.querySelector('[data-section="restore"]');
        if (source) {
          source.open = false;
          source.querySelector('form').reset();
        }
        if (restored) {
          focus = roomElement(restored.id)?.querySelector('[data-action="resume"]');
          result.textContent = 'Restored “' + restored.name + '”. Choose Resume world on this copy to play it.';
        } else {
          result.textContent = 'Copy restored. Find “' + body.name + '” in Your worlds and choose Resume world.';
        }
      } else if (body.action === 'timer') {
        return;
      } else if (body.action === 'profile') {
        resetProfile();
        result.textContent = 'Saved ' + body.name + '. Choose Resume world under Your worlds to start it.';
      } else if (body.action === 'start') {
        $('dsName').value = '';
        result.textContent = data.owner ? 'Server request sent to the host.' : 'Request sent to the owner.';
      } else if (body.action === 'resume') {
        const resumed = current.rooms.find(room => room.id === body.id);
        if (resumed?.status === 'starting') {
          result.textContent = 'Resume requested for “' + resumed.name + '”. Join details appear when the server is ready.';
        } else {
          result.textContent = 'Server list updated.';
        }
      } else {
        result.textContent = 'Server list updated.';
      }
    } catch (error) {
      if (next !== revision || !active) return;
      $('dsLoading').hidden = true;
      if (body || !actionProblem) problem(error.message, !body);
      if (body) result.textContent = '';
    } finally {
      if (body) sending = false;
      else reading = false;
      if (active) controls();
      focus?.focus();
    }
  }

  const steam = $('dsSteam'), steamInput = $('dsSteamInput'), steamList = $('dsSteamList');
  const steamReview = $('dsSteamReview'), steamApply = $('dsSteamApply');
  const isWorkshopId = value => typeof value === 'string' && /^[1-9][0-9]{0,18}$/.test(value);
  // Same characters as dedicated_games.validate. Keep each ID or folder in one column.
  const isWorkshopPart = value => typeof value === 'string' && value!=='.' && value!=='..' &&
      /^[\p{L}\p{N}_ .,'()!+&@#\[\]-]{1,100}$/u.test(value);
  const steamOwner = () => active==='zomboid' && data?.owner && state?.owner;
  let steamTicket = 0;

  function clearSteam(message='') {
    ++steamTicket;
    steamList.replaceChildren();
    $('dsSteamResults').hidden = $('dsSteamCancel').hidden = true;
    $('dsSteamFeedback').textContent = message;
    $('dsSteamWarnings').textContent = $('dsSteamError').textContent = '';
    steamReview.disabled = false;
    steamApply.disabled = true;
  }

  function steamText(container, tag, text) {
    const node = document.createElement(tag);
    node.textContent = text;
    container.append(node);
    return node;
  }

  function steamField(container, label, hint) {
    const field = document.createElement('input');
    field.maxLength = 100;
    field.placeholder = hint;
    field.spellcheck = false;
    field.autocomplete = 'off';
    steamText(container,'label',label).append(field);
    return field;
  }

  function updateSelection() {
    const count = steamList.querySelectorAll('input:checked').length;
    steamApply.textContent = count ? 'Add '+count+' selected '+(count===1?'entry':'entries') : 'Add selected entries';
    steamApply.disabled = !count;
    $('dsSteamError').textContent = '';
  }

  function steamChoice(card, workshop, id, folders) {
    const row = document.createElement('div');
    const label = steamText(row,'label',id || 'Enter a Mod ID');
    label.className = 'steamPick';
    const check = document.createElement('input');
    check.type = 'checkbox';
    label.prepend(check);
    const extras = document.createElement('div');
    extras.className = 'steamExtras';
    extras.hidden = true;
    row.append(extras);
    card.append(row);
    check.onchange = () => {
      if (check.checked && !extras.childElementCount) {
        if (!id) steamField(extras,'Mod ID from the author','Exact Mod ID').className = 'steamId';
        const map = steamField(extras,'Map folder (optional)',folders ? 'Choose or enter a map' : 'Leave blank for most mods');
        map.className = 'steamMap';
        if (folders) map.setAttribute('list',folders.id);
      }
      extras.hidden = !check.checked;
      updateSelection();
    };
    check.dataset.workshop = workshop;
    check.dataset.id = id;
  }

  function steamCard(item, index) {
    const card = document.createElement('article');
    const key = item.workshop;
    if (!isWorkshopId(key)) throw Error('Steam returned an invalid Workshop ID. Check the link or use manual entry.');
    const link = steamText(card,'a',item.title+' ↗');
    link.href = 'https://steamcommunity.com/sharedfiles/filedetails/?id='+key;
    link.target = '_blank';
    link.rel = 'noopener noreferrer';
    steamText(card,'small','Workshop ID '+key);
    const ids = [...new Set(item.ids.filter(isWorkshopPart))], maps = item.maps.filter(isWorkshopPart);
    const warnings = [...item.warnings];
    if (ids.length!==item.ids.length || maps.length!==item.maps.length) {
      warnings.push('Some IDs or map folders are invalid. Check the author’s page.');
    }
    if (warnings.length) steamText(card,'p',warnings.join('\n')).className = 'steamWarning';
    let folders;
    if (maps.length) {
      folders = document.createElement('datalist');
      folders.id = 'steamMaps'+index;
      for (const name of maps) folders.append(new Option(name,name));
      card.append(folders);
      steamText(card,'small','Map folders listed by the author: '+maps.join(', '));
    }
    for (const id of [...ids,'']) steamChoice(card,key,id,folders);
    return card;
  }

  steamInput.oninput = () => clearSteam();
  // Nested in the server form. Enter in a review field must never submit that form.
  steam.onkeydown = event => {
    if (event.key!=='Enter' || event.target.tagName!=='INPUT') return;
    event.preventDefault();
    if (event.target===steamInput && !event.isComposing) steamReview.click();
  };
  $('dsSteamCancel').onclick = () => { clearSteam(); steamInput.focus(); };
  steamReview.onclick = async () => {
    if (!steamOwner() || steamReview.disabled || sending) return;
    const input = steamInput.value.trim();
    clearSteam();
    if (!input) {
      $('dsSteamError').textContent = 'Paste a Steam Workshop link or its numeric ID first.';
      return;
    }
    const ticket = steamTicket;
    steamReview.disabled = true;
    $('dsSteamCancel').hidden = false;
    $('dsSteamFeedback').textContent = 'Reading public Workshop details…';
    try {
      const result = await api('/api/steam-workshop',{input});
      if (ticket!==steamTicket || !steamOwner()) return;
      if (!result.items?.length || result.items.length>100) throw Error('Choose 1 to 100 public Workshop items.');
      steamList.replaceChildren(...result.items.map(steamCard));
      steamList.scrollTop = 0;
      $('dsSteamWarnings').textContent = result.warnings.join('\n');
      $('dsSteamResults').hidden = false;
      $('dsSteamFeedback').textContent = result.items.length===1 ? '1 item found.' : result.items.length+' items found.';
      updateSelection();
    } catch (error) {
      if (ticket!==steamTicket || !steamOwner()) return;
      clearSteam();
      $('dsSteamError').textContent = error.message || 'Try another link or enter a Workshop row manually.';
    } finally {
      if (ticket===steamTicket) steamReview.disabled = false;
    }
  };

  steamApply.onclick = () => {
    if (!steamOwner() || sending) return;
    try {
      const mods = selectedMods(), lines = [];
      for (const check of steamList.querySelectorAll('input:checked')) {
        const row = check.closest('div');
        const workshop = check.dataset.workshop;
        const id = (check.dataset.id || row.querySelector('.steamId').value.trim()).replace(/^\\/,'');
        const map = row.querySelector('.steamMap').value.trim();
        if (!isWorkshopId(workshop) || !isWorkshopPart(id) || (map && !isWorkshopPart(map))) {
          throw Error('Check the Mod ID and map folder for item '+workshop+'. Enter one name per field, without slashes or separators.');
        }
        if (mods.some(m=>m.id===id && m.workshop!==workshop)) {
          throw Error('The Mod ID '+id+' already belongs to a different Workshop item.');
        }
        if (mods.some(m=>m.id===id && (m.map || '')===map)) continue;
        mods.push({workshop,id,map});
        lines.push([workshop,id,map].filter(Boolean).join(' | '));
      }
      if (mods.length>100) throw Error('Choose up to 100 Workshop entries including your existing list.');
      if (!lines.length) throw Error('Those entries are already on your list.');
      const previous = $('dsMods').value.trimEnd();
      $('dsMods').value = [previous,...lines].filter(Boolean).join('\n');
      steamInput.value = '';
      clearSteam(lines.length===1 ? 'Added one entry to the list below.' : 'Added '+lines.length+' entries to the list below.');
      preview();
      problem();
    } catch (error) {
      $('dsSteamError').textContent = error.message;
    }
  };

  function selectedMods() {
    if (active !== 'zomboid') return [];
    const entries = $('dsMods').value.split('\n').filter(line => line.trim());
    if (entries.length > 100) throw Error('Choose up to 100 Workshop mods.');
    return entries.map(line => {
      const [workshop, id, map, extra] = line.split('|').map(value => value.trim());
      if (!/^[1-9][0-9]{0,18}$/.test(workshop) || !id || extra !== undefined) {
        throw Error('Enter a numeric Workshop ID and a Mod ID on each line. Add a third column for a map folder.');
      }
      const normalized = id.replace(/^\\/,'');
      if (!isWorkshopPart(normalized) || (map && !isWorkshopPart(map))) {
        throw Error('Check the Mod ID and map folder in Workshop entry '+workshop+'. Use one name per field.');
      }
      return {workshop, id:normalized, ...(map ? {map} : {})};
    });
  }

  $('dsHud').onclick = () => {
    try {
      const mods = selectedMods().filter(mod => !['ModernStatus', 'NeatUI_Framework'].includes(mod.id));
      if (mods.length > 98) throw Error('Make room for two Workshop entries.');
      $('dsMods').value = ['3508537032 | NeatUI_Framework', '3451167732 | ModernStatus',
        ...mods.map(m => [m.workshop, m.id, m.map].filter(Boolean).join(' | '))].join('\n');
      problem();
      preview();
    } catch (error) { problem(error.message); }
  };
  hostSelect.onchange = () => {
    chosenHost = offeredHost(hostSelect.value);
    problem();
    render();
  };
  create.oninput = preview;
  create.onsubmit = event => {
    event.preventDefault();
    const saving = event.submitter === profile || !!editing;
    if (saving ? profile.hidden || profile.disabled : $('dsStart').disabled) return;
    const name = $('dsName').value.trim();
    if (!/^[a-zA-Z0-9_][a-zA-Z0-9 _-]{0,39}$/.test(name)) {
      return problem('Choose a name starting with a letter, number or underscore. Use spaces and dashes within the name.');
    }
    let mods;
    try { mods = selectedMods(); }
    catch (error) { return problem(error.message); }
    const settings = Object.fromEntries(inputs().filter(input => input.value)
      .map(input => [input.name, Number(input.value)]));
    const host = windowsSelected() ? chosenHost.id : '';
    if (!saving && mods.length && !window.confirm('Workshop mods can run third-party code. Start with these trusted mods?')) return;
    update({action:saving?'profile':'start', ...(editing && {id:editing}), game:active, name, settings, mods, preset:$('dsPreset').value,
      hours:Number($('dsHours').value), network:host ? 'lan' : network.value, ...(host && {host})});
  };
  $('dsInstall').onclick = () => update({action:'install', game:active});
  $('dsRetry').onclick = () => update();
  $('dsJoin').onsubmit = event => {
    event.preventDefault();
    const invite = $('dsInvite').value.trim().toUpperCase();
    if (!/^[0-9A-F]{12}$/.test(invite)) return problem('Enter all 12 characters of the Game Harbor invite.');
    update({action:'join', invite});
  };
  rooms.onsubmit = event => {
    event.preventDefault();
    const form = event.target, name = form.elements.name.value.trim();
    if (!name) return problem('Enter a name for the restored world.');
    update({action:'restore', id:form.closest('article').dataset.id, backup:form.elements.backup.value, name});
  };
  rooms.onchange = event => {
    if (event.target.name === 'backup') pinLabel(event.target.form);
  };
  rooms.onclick = async event => {
    const button = event.target.closest('button');
    if (!button) return;
    const id = button.closest('article').dataset.id;
    if (button.hasAttribute('data-pin')) {
      if (!data.owner) return;
      const chosen = button.closest('form').elements.backup.selectedOptions[0];
      return update({action:chosen.hasAttribute('data-pinned') ? 'unpin' : 'pin', id, backup:chosen.value});
    }
    const {action, copy} = button.dataset;
    const room = data.rooms.find(item => item.id === id && item.game === active);
    if (!room) return;
    if (window.harborShare?.(button, active, room)) return;
    if (copy) {
      const value = button.previousElementSibling;
      try {
        await navigator.clipboard.writeText(value.textContent);
        result.textContent = 'Copied.';
      } catch {
        window.getSelection().selectAllChildren(value);
        result.textContent = document.execCommand?.('copy') ? 'Copied.' : 'Select and copy the highlighted value.';
      }
      return;
    }
    const withdraw = action === 'stop' && room.status === 'pending';
    if (!action || !(data.owner || withdraw)) return;
    if (action === 'timer') {
      const minutes = Number(button.dataset.minutes);
      if (minutes && !window.confirm('Save and stop ' + room.name + ' in ' + button.textContent +
          '? Players will disconnect.' + (active === 'palworld' ? ' Harbor waits up to 65 seconds for an autosave.' : ''))) return;
      return update({action,id,minutes,timerToken:room.timerToken});
    }
    if (action === 'edit' || action === 'template') {
      resetProfile();
      editing = action === 'edit' ? room.id : '';
      $('dsName').value = editing ? room.name : '';
      $('dsPreset').value = room.preset;
      $('dsHours').value = room.hours;
      network.value = room.network;
      for (const input of inputs()) input.value = room.settings?.[input.name] ?? '';
      $('dsMods').value = (room.mods || []).map(m => [m.workshop,m.id,m.map].filter(Boolean).join(' | ')).join('\n');
      $('dsSettings').open = true;
      $('dsWorkshop').open = !!room.mods?.length;
      render();
      $('dsName').focus();
      result.textContent = editing ? 'Editing ' + room.name + '. Changing mods may affect existing saves. Back up first.' : 'Choose a new name. The world starts from scratch.';
      return;
    }
    if (room.location === 'windows' && action === 'resume') {
      const host = resumeHost(room);
      if (host) return update({action,id,host:host.id});
      return problem('The Windows host offer expired. Offer the same PC again to resume.');
    }
    if (['resume','approve'].includes(action) && room.mods?.length &&
        !window.confirm('Start with these third-party Workshop mods? Only run mods you trust.\n' +
          room.mods.map(m => m.id+' ('+m.workshop+')').join('\n'))) return;
    if (action !== 'stop' && action !== 'decline') return update({action,id});
    const dialog = $('confirm');
    delete dialog.dataset.stop;
    $('confirmHeading').textContent = button.textContent + '?';
    $('confirmDetail').textContent = room.name + (withdraw ? ' · Your request is withdrawn.' : action === 'stop' ?
      (room.location !== 'windows' && active === 'palworld' && room.status === 'running' ?
        ' · Stop playing now. Game Harbor waits up to 65 seconds for an autosave, then disconnects players and backs up the last save on disk.' :
        ' · Players will disconnect.') : '');
    $('keep').textContent = withdraw ? 'Keep request' : 'Cancel';
    $('keep').onclick = () => dialog.close();
    $('confirmButton').textContent = button.textContent;
    $('confirmButton').onclick = () => {dialog.close(); update({action,id});};
    dialog.showModal();
  };

  return {show(id) {
    if (id === active) return;
    clearSteam();
    steam.hidden = true;
    active = id;
    pendingTimer = undefined;
    panel.hidden = !active;
    clearInterval(timer);
    if (!active) return;
    if (id !== formGame) {
      editing = "";
      create.reset();
      chosenHost = undefined;
      overrides.replaceChildren();
      $('dsSettings').open = $('dsWorkshop').open = false;
      formGame = id;
      formSchema = '';
      roomView = '';
      rooms.replaceChildren();
    }
    result.textContent = '';
    problem();
    render();
    update();
    timer = setInterval(update, 5000);
  }};
})();
