// One conversation belongs to one plan. Only the server supplies its people, invite URL and join address.
(() => {
  'use strict';
  const endpoint = '/api/game-night';
  const planner = $('nightPlanner'), thread = $('nightThread'), messages = $('nightMessages');
  const chat = $('nightChat'), draft = $('nightDraft'), cancel = $('nightCancellation');
  const terminal = n => ['ended', 'cancelled', 'skipped', 'failed'].includes(n.status);
  const dateOf = seconds => new Date(seconds * 1000);
  const format = (seconds, parts) => dateOf(seconds).toLocaleString(undefined, parts);
  const day = seconds => format(seconds, {weekday:'short', month:'short', day:'numeric'});
  const time = seconds => format(seconds, {hour:'numeric', minute:'2-digit', timeZoneName:'short'});
  const local = date => [date.getFullYear(), date.getMonth()+1, date.getDate(),
    date.getHours(), date.getMinutes()].map(n=>String(n).padStart(2,'0')).join('-')
    .replace(/-(\d\d)-(\d\d)$/, 'T$1:$2');
  const visible = (id, show) => $(id).hidden = !show;
  const text = (id, value) => { if ($(id).textContent !== value) $(id).textContent = value; };
  let plan, owner, needsSetup, refreshHome, busy = false, generation = 0;
  let latest = 0, seen = 0, reading = false, scrollToEnd = false;

  // An RSVP link identifies the plan. Never copy a sign-in URL, chat text or player names.
  function planLinks(night) {
    if (night.instant) return [];
    const choices = Array.isArray(night.links) && night.links.length ? night.links : [{link:night.link}];
    const lines = new Map();
    for (const {label, link} of choices) {
      if (!/^https?:\/\/[a-z0-9.-]+(:\d+)?\/play#night=[a-f0-9]{32}$/i.test(link) ||
          !link.endsWith('#night=' + night.id)) continue;
      if (label !== 'Away') lines.set(link, 'At home — ' + link);
    }
    return [...lines.values()];
  }

  const invitationId = () => /^#night=([0-9a-f]{32})$/.exec(location.hash)?.[1];
  let copiedTimer, lastLinks = '', sharingId;
  $('friendDialog').addEventListener('close', () => { sharingId = undefined; });
  $('nightPlay').onclick = event => {
    if (!owner || plan?.status !== 'live' || !plan.online) return;
    if (window.harborShare?.(event.currentTarget, 'minecraft',
        {id:plan.id, name:plan.label, status:'running'})) sharingId = plan.id;
    else text('nightError', 'Open Friends away under Active servers to invite a player.');
  };
  function view(night) {
    const links = night ? planLinks(night).join('\n') : '';
    if (plan?.id !== night?.id || plan?.status !== night?.status || plan?.address !== night?.address ||
        lastLinks !== links || plan?.online !== night?.online) {
      $('nightManual').value = '';
      visible('nightManual',false);
      clearTimeout(copiedTimer);
      text('nightError','');
    }
    lastLinks = links;
    if (night?.id !== plan?.id) {
      if (thread.open) thread.close();
      if (cancel.open) cancel.close();
      if (night && planner.open) planner.close();
      generation++;
      messages.replaceChildren();
      draft.value = '';
      latest = seen = 0;
      visible('nightCatchUp', false);
    }
    plan = night;
    showPending();
    const invited = invitationId();
    const replaced = !!invited && plan?.id !== invited;
    text('nightNotice', replaced ? (plan && !terminal(plan) ?
      'That invitation expired. There’s a different Game Night now.' :
      'That invitation expired. Ask the host for the next Game Night.') : '');
    const showPlan = !replaced || owner;
    visible('nightCurrent', replaced && !!plan && !terminal(plan));
    if (!showPlan && thread.open) thread.close();
    const active = !!plan && !terminal(plan);
    const upcoming = plan?.status === 'scheduled';
    visible('gameNight', owner || (!!plan && showPlan));
    visible('editionLinks', owner);
    visible('pickVanilla', owner && !needsSetup);
    visible('nightChatNav', !!plan && !plan.instant && showPlan);
    visible('nightNow', owner && !active && !needsSetup);
    visible('nightPlan', owner && !active && !needsSetup);
    visible('nightPrepare', owner && !active && needsSetup);
    visible('nightChat', !!plan && !plan.instant);
    visible('nightDiscord', active && plan.status !== 'closing' && !!links && !replaced);
    const shareGame = owner && plan?.status === 'live' && plan.online && !plan.builtin;
    if (sharingId && (!shareGame || plan.id !== sharingId)) $('friendDialog').close();
    visible('nightPlay', !!shareGame);
    $('nightDiscord').classList.toggle('primary', !shareGame);
    text('nightDiscordLabel', plan?.status === 'live' ? 'Copy chat invite' : 'Copy Discord invite');
    visible('nightPeople', !!plan && !plan.instant);
    const address = plan?.status === 'live' && (owner || plan.mine === 'in') ? plan.address : '';
    visible('nightJoin', !!address);
    text('nightLocalLabel', plan?.online ? 'On your home network only' : 'At home');
    text('nightCopyLabel', plan?.online ? 'Copy local address' : 'Copy address');
    text('nightAddress', address || '');
    const file = owner && /^\/export\/[a-f0-9]{64}\.mrpack$/.test(plan?.packFile || '') && !replaced;
    visible('nightFile', file);
    if (file) $('nightFile').href = plan.packFile;
    else $('nightFile').removeAttribute('href');
    visible('nightPack', !!plan?.syncCode && !replaced);
    visible('nightDetails', !!plan);
    const rsvpOpen = upcoming && plan.starts - 600 > Date.now()/1000;
    visible('nightResponses', rsvpOpen && !owner && !replaced);
    const canCancel = owner && (rsvpOpen || plan?.status === 'queued');
    visible('nightCancel', canCancel);
    text('nightCancel', plan?.instant ? 'Cancel start' : 'Cancel plan');
    if (!canCancel && cancel.open) cancel.close();
    $('gameNight').classList.toggle('hasNight', !!plan);
    $('gameNight').classList.toggle('isLive', plan?.status === 'live');
    if (!plan) {
      text('nightTag', 'Game Night');
      text('nightHeading', 'Minecraft with friends');
      text('nightNote', needsSetup ? 'Set up Minecraft on this PC first. Then pick a time and invite friends.' :
        'Play online with approved friends now, or plan a night for later.');
      return;
    }
    const localStart = dateOf(plan.starts);
    const today = localStart.toDateString() === new Date().toDateString();
    const when = today ? localStart.getHours() >= 17 ? 'Tonight' : 'Today' : day(plan.starts);
    const label = {queued:'Getting ready', scheduled:when, checking:'Checking the server', saving:'Saving the last world',
      firing:'Starting', live:'World running', closing:'Closing', ended:'Ended', cancelled:'Cancelled',
      skipped:'Skipped', failed:'Couldn’t start'}[plan.status];
    text('nightTag', 'Game Night  ·  ' + label);
    text('nightHeading', 'Minecraft  ·  ' + (upcoming ? '' : when + ' · ') + time(plan.starts));
    const online = plan.status === 'live' && plan.online;
    text('nightDetails', [plan.label, 'Java ' + plan.version,
      plan.approvedOnly ? 'Approved Minecraft players only' : 'Home network'].join('  ·  '));
    const cutoff = plan.starts - 600;
    const deadline = (day(cutoff) === day(plan.starts) ? '' : day(cutoff) + ' · ') + time(cutoff);
    const note = rsvpOpen ? 'RSVP by ' + deadline + '. The world starts if at least one friend is in.' : 'RSVPs closed. Checking the plan…';
    const play = owner && plan.builtin ? 'Open Friends & chat and choose Create join address. Send the address to approved players.' : owner ?
      'Copy the game details for Discord. Keep your relay running while friends play.' :
      'Away from home? Ask the host for the game address.';
    text('nightNote', upcoming ? note : online ? play : plan.message || '');
    const going = plan.going.length ? 'In  ·  ' + plan.going.join(', ') : 'Nobody in yet';
    text('nightPeople', going + (plan.maybe.length ? '     /     Maybe  ·  ' + plan.maybe.join(', ') : ''));
    for (const [id, value] of [['nightIn','in'],['nightMaybe','maybe']]) {
      $(id).setAttribute('aria-pressed', plan.mine === value);
    }
    visible('nightLeave', !!plan.mine);
    $('nightChatNav').setAttribute('aria-label', 'Game Night chat' + (plan.unread ? ', ' + plan.unread + ' unread' : ''));
    for (const id of ['nightBadge','nightNavBadge']) {
      visible(id, plan.unread > 0);
      text(id, plan.unread > 99 ? '99+' : String(plan.unread || 0));
    }
    text('nightThreadMeta', 'Minecraft · ' + day(plan.starts) + ' · ' + time(plan.starts));
    visible('nightComposer', active);
    visible('nightClosed', !active);
  }

  function deepLink() {
    if (!plan || plan.id !== invitationId()) return;
    $('gameNight').scrollIntoView({block:'nearest'});
    $('gameNight').focus({preventScroll:true});
  }
  $('nightCurrent').onclick = () => { if (plan) location.hash = 'night=' + plan.id; };

  // Only retain a validated world key in this owner tab. Always get the current
  // world, player list and relay from the server before offering Start world.
  const nextKey = 'harbor.playNow.world';
  const validChoice = /^(?:pack:[a-f0-9]{64}|copy:[a-f0-9]{32}|new)$/;
  let nextWorld = '';
  const pending = document.createElement('div'), hint = document.createElement('span');
  const dismiss = document.createElement('button');
  pending.className = 'nightLine';
  pending.hidden = true;
  hint.setAttribute('role','status');
  dismiss.type = 'button';
  dismiss.className = 'nightLink';
  dismiss.textContent = 'Clear selection';
  dismiss.onclick = () => remember('');
  pending.append(hint, dismiss);
  $('nightNotice').after(pending);

  function showPending() {
    pending.hidden = !owner || !nextWorld;
    if (pending.hidden) return;
    const action = plan && !terminal(plan) ? 'Finish the current Game Night first.' :
      needsSetup ? 'Set up Minecraft first.' : 'Choose Play now to review it.';
    const value = (nextWorld.startsWith('pack:') ? 'Modpack selected. ' : 'World selected. ') + action;
    if (hint.textContent !== value) hint.textContent = value;
  }
  function remember(id) {
    nextWorld = validChoice.test(id) ? id : '';
    try {
      if (nextWorld) sessionStorage.setItem(nextKey, nextWorld);
      else sessionStorage.removeItem(nextKey);
    } catch { /* Private browsing may limit this choice to the current page. */ }
    showPending();
  }
  function resumeChoice() {
    if (!owner) return;
    const selected = /^#play-now=([0-9a-f]{64})$/.exec(location.hash);
    if (selected) {
      remember('pack:' + selected[1]);
      history.replaceState(null, '', location.pathname + location.search);
    } else {
      try {
        const stored = sessionStorage.getItem(nextKey);
        nextWorld = validChoice.test(stored) ? stored : '';
      } catch {}
      showPending();
    }
    if (nextWorld && !location.hash) openPlanner(true);
  }

  function render(data, refresh) {
    refreshHome = refresh;
    owner = data.owner;
    needsSetup = data.games?.find(game => game.id === 'minecraft')?.available === false;
    if (busy) return;
    view(data.night);
    if (!render.initialized) {
      render.initialized = true;
      deepLink();
      resumeChoice();
      window.addEventListener('hashchange', () => {
        view(plan);
        deepLink();
        if (location.hash.startsWith('#play-now=')) resumeChoice();
      });
      // Back from setup can restore a frozen planner, including a stale relay.
      window.addEventListener('pageshow', event => {
        if (!event.persisted) return;
        if (planner.open) planner.close();
        resumeChoice();
        refreshHome?.();
      });
    }
  }

  async function change(button, body, error, complete) {
    if (busy) return;
    busy = true;
    generation++;
    if (error === 'nightError') clearTimeout(copiedTimer);
    text(error,'');
    button.disabled = true;
    try {
      const result = await api(endpoint, body);
      view(result.night);
      complete?.(result);
    } catch (e) {
      text(error,e.message);
    } finally {
      busy = false;
      button.disabled = false;
      refreshHome?.();
    }
  }

  const start = $('nightTime'), world = $('nightWorld');
  const vanilla = $('vanillaDialog'), versions = $('plainVersion'), run = $('plainStart');
  let vanillaRequest = 0;
  $('pickVanilla').onclick = async () => {
    if (!owner || needsSetup || busy) return;
    const request = ++vanillaRequest;
    versions.disabled = run.disabled = true;
    versions.replaceChildren(new Option('Checking releases…', ''));
    text('plainError', '');
    vanilla.showModal();
    try {
      const releases = await api('/api/minecraft-versions');
      if (!vanilla.open || request !== vanillaRequest) return;
      if (!releases.versions.length) throw Error('No supported releases found.');
      versions.replaceChildren(...releases.versions.map(v => new Option('Minecraft ' + v, v)));
      versions.disabled = run.disabled = false;
    } catch (e) {
      if (request !== vanillaRequest) return;
      versions.replaceChildren(new Option('No versions loaded', ''));
      text('plainError', e.message);
    }
  };
  run.onclick = async () => {
    if (busy || run.disabled || !versions.value || !owner) return;
    busy = versions.disabled = run.disabled = true;
    text('plainError', '');
    try {
      const result = await api('/api/minecraft-versions', {action:'start',version:versions.value});
      if (result.status === 'failed') throw Error(result.message);
      vanilla.close();
      text('nightError', 'Starting Minecraft Java ' + versions.value + '. Check Active servers for progress.');
    } catch (e) {
      text(vanilla.open ? 'plainError' : 'nightError', e.message);
    } finally {
      busy = versions.disabled = run.disabled = false;
      refreshHome?.();
    }
  };
  function previewStart() {
    const instant = new Date(start.value);
    const valid = Number.isFinite(+instant) && local(instant) === start.value;
    text('nightPreview', valid ? 'Harbor checks RSVPs at ' + day(+instant/1000 - 600) +
      ' · ' + time(+instant/1000 - 600) + '.' : 'Choose a valid local date and time.');
    return valid ? +instant / 1000 : 0;
  }
  start.oninput = previewStart;

  let instant = false, relay = null, opening = 0;
  const allow = $('nightAllow');
  function updateRoute() {
    const online = instant || allow.checked;
    visible('nightRoster', online && !!relay);
    text('nightScope', online ? 'Minecraft Java · Friends online' : 'Minecraft Java · Home network');
    text('nightNames', online && relay ? relay.players.split(',').join(', ') : '');
    text('nightEndpoint', online && relay ? relay.address : '');
    if (relay) {
      text('nightSetupHelp', online ? (relay.address === 'Game Harbor'
        ? 'Include your own Java name. Once running, open Friends & chat and choose Create join address.'
        : 'Include your own Java name if you’re playing. Keep your relay running.') :
        'Only people on your home network can join this world.');
    }
  }
  allow.onchange = updateRoute;
  $('nightNow').onclick = () => openPlanner(true);
  $('nightPlan').onclick = () => openPlanner(false);
  async function openPlanner(now) {
    if (!owner || busy || needsSetup || (plan && !terminal(plan))) return;
    instant = now;
    relay = null;
    const attempt = ++opening;
    const original = plan?.id;
    allow.checked = false;
    visible('nightTimeFields', !now);
    visible('nightRoute', false);
    visible('nightOptIn', false);
    visible('nightSchedule', true);
    start.disabled = now;
    text('nightPlannerHeading', now ? 'Play now' : 'Plan a game night');
    text('nightSchedule', now ? 'Start world' : 'Schedule game night');
    text('nightRules', '');
    updateRoute();
    text('nightPlannerError','');
    text('nightLoadout','');
    visible('nightRules', true);
    world.onchange = null;
    world.replaceChildren(new Option('Loading worlds…', ''));
    world.disabled = $('nightSchedule').disabled = true;
    const next = new Date();
    next.setHours(19,0,0,0);
    if (+next <= Date.now()+600000) next.setDate(next.getDate()+1);
    start.value = local(next);
    start.min = local(new Date(Date.now()+660000));
    text('nightZone', Intl.DateTimeFormat().resolvedOptions().timeZone || 'Your local time');
    previewStart();
    planner.showModal();
    try {
      const result = await api(endpoint);
      if (!planner.open || attempt !== opening || original !== plan?.id) return;
      const {worlds} = result;
      relay = result.relay;
      visible('nightOptIn', !now && !!relay);
      visible('nightRoute', now || !!relay || !!result.relayError);
      text('nightSetupLink', relay ? 'Edit address or players' : 'Set up online play');
      text('nightSetupHelp', (result.relayError ||
        'First, add a Minecraft relay and choose who can join. Your friends only need the game.') +
        (now && !relay ? ' After restarting Harbor, select your world again.' : ''));
      updateRoute();
      const blocked = now && !relay;
      visible('nightSchedule', !blocked);
      visible('nightRules', !blocked);
      const requested = now && nextWorld;
      world.replaceChildren(...worlds.map(item => {
        const label = item.version ? item.label + ' · Java ' + item.version : item.label;
        const option = new Option(label, item.id);
        option.disabled = !!item.disabled;
        return option;
      }));
      // Never substitute the most recent backup for an unavailable selection.
      // A fresh tab after restarting Harbor has no session storage.
      const available = worlds.filter(item => !item.disabled);
      if (!available.length) throw Error('No worlds are ready. Check Minecraft setup and your prepared packs.');
      if (requested) world.value = requested;
      else if (now && worlds.length > 1) world.selectedIndex = -1;
      else world.value = available[0].id;
      if (world.selectedIndex < 0) {
        world.add(new Option('Choose a world…', ''), 0);
        world.options[0].disabled = true;
        world.selectedIndex = 0;
        if (requested) text('nightPlannerError', 'Your selection is unavailable. Choose a world or prepare your pack again from Java modpacks.');
      }
      world.disabled = false;
      function describe() {
        const item = worlds.find(w => w.id === world.value);
        $('nightSchedule').disabled = blocked || !item || !!item.disabled;
        text('nightLoadout', !item ? '' : item.disabled ? item.label : item.loader ?
          'Minecraft Java ' + item.version + ' · ' + item.loader + ' · Use this same pack release to join.' :
          'Vanilla · Minecraft Java ' + item.version);
        const handoff = item?.pack ?
          'Save and stop Minecraft before that check. If another world is running, even if it’s empty, Harbor skips this modpack night.' :
          'Harbor can save and stop an empty vanilla world. It skips this night if anyone is playing or a modpack world is running.';
        text('nightRules', now ?
          'No RSVP needed. Harbor waits for Minecraft to verify the player list before you can copy an invite. A running world stays untouched.' :
          'One friend on your home network must confirm 10 minutes before the start. ' + handoff);
      }
      world.onchange = () => {
        text('nightPlannerError', '');
        if (now && !world.selectedOptions[0]?.disabled) remember(world.value);
        describe();
      };
      describe();
    } catch(e) {
      if (!planner.open || attempt !== opening) return;
      world.replaceChildren(new Option('No worlds loaded', ''));
      text('nightPlannerError', e.message);
    }
  }
  $('nightForm').onsubmit = event => {
    event.preventDefault();
    if ($('nightSchedule').disabled || !world.value || world.selectedOptions[0]?.disabled || busy) return;
    const body = {action:instant ? 'play_now' : 'schedule', world:world.value};
    if (instant || allow.checked) body.relay = relay;
    if (!instant) body.starts = previewStart();
    if (!instant && body.starts <= Date.now()/1000 + 600) {
      text('nightPlannerError','Choose a local time more than 10 minutes from now.');
      return;
    }
    change($('nightSchedule'), body, 'nightPlannerError',
      () => {
        if (instant || world.value === nextWorld) remember('');
        planner.close();
        if (invitationId()) history.replaceState(null, '', location.pathname + location.search);
        view(plan);
        $(instant ? 'gameNight' : 'nightDiscord').focus();
      });
  };
  $('nightCancel').onclick = () => {
    text('nightCancelHeading', plan.instant ? 'Cancel this start?' : 'Cancel this game night?');
    text('nightCancelNote', plan.instant ? 'The world won’t start. Your saved games stay as they are.' :
      'Everyone can see the cancellation in Harbor. The scheduled world won’t start.');
    text('nightConfirmCancel', plan.instant ? 'Cancel start' : 'Cancel plan');
    text('nightCancelError','');
    cancel.showModal();
  };
  $('nightConfirmCancel').onclick = event => change(event.currentTarget, {action:'cancel', id:plan.id},
    'nightCancelError', () => cancel.close());
  for (const [id, choice] of [['nightIn','in'],['nightMaybe','maybe'],['nightLeave','']]) {
    $(id).onclick = event => change(event.currentTarget, {action:'rsvp', id:plan.id, choice}, 'nightError',
      () => { if (!choice) $('nightIn').focus(); });
  }

  // HTTP on the home network may have no Clipboard API. Keep a manual copy fallback.
  async function copy(button, value) {
    clearTimeout(copiedTimer);
    text('nightError','');
    const input = $('nightManual');
    input.value = value;
    input.hidden = false;
    input.focus({preventScroll:true});
    input.select();
    try {
      let done = false;
      try { done = document.execCommand?.('copy'); } catch {}
      if (!done) await navigator.clipboard.writeText(value);
      if (input.value !== value) return;
      input.hidden = true;
      input.value = '';
      button.focus({preventScroll:true});
      text('nightError', button === $('nightDiscord') ?
        (plan?.packFile ? 'Invite copied. Attach the pack file too.' : 'Invite copied. Paste it into Discord.') :
        button === $('nightPack') ? 'Manual setup code copied for Game Harbor Pack Helper.' : 'Address copied.');
      copiedTimer = setTimeout(() => text('nightError',''), 3500);
    } catch {
      if (input.value === value) text('nightError','Select and copy the text below.');
    }
  }
  $('nightDiscord').onclick = e => {
    const version = plan.version && /^[0-9a-z._-]+$/i.test(plan.version) ? ' ' + plan.version : '';
    const purpose = plan.status === 'scheduled' ? 'RSVP and chat' : 'See the plan and chat';
    const lines = [
      'Minecraft Java' + version + ' on Game Harbor · <t:' + Math.trunc(plan.starts) + ':F>',
      purpose + ' in Game Harbor · Paired players only',
      ...planLinks(plan)
    ];
    if (plan.status === 'live' && plan.online) {
      lines.push('', 'Ask the host for the game address if you’re on the approved player list.');
    }
    if (plan.syncCode) lines.push(plan.syncCode.startsWith('GH1.') ?
      'When the server starts, ask for a Friends & chat invite. On your gaming PC, choose Invitations → Accept & check pack. Review it and choose Install & join only if you trust it. For manual setup, paste the code below into Game Harbor Pack Helper.' :
      'Custom pack. Paste the code below into Game Harbor Pack Helper and select the attached .mrpack. Review it before importing.', plan.syncCode);
    copy(e.currentTarget, lines.join('\n'));
  };
  $('nightPack').onclick = e => { if (plan?.syncCode) copy(e.currentTarget, plan.syncCode); };
  $('nightCopyAddress').onclick = e => copy(e.currentTarget, $('nightAddress').textContent);

  function atEnd() { return messages.scrollHeight - messages.scrollTop - messages.clientHeight < 24; }
  function showMessages(rows) {
    if (!rows?.length || latest >= rows.at(-1).id) return;
    const follow = atEnd() || scrollToEnd || !latest;
    const first = messages.firstElementChild;
    const top = messages.scrollTop;
    for (const row of rows) {
      if (row.id <= latest) continue;
      const line = document.createElement('div');
      line.dataset.sequence = String(row.id);
      line.className = row.system ? 'eventLine' : row.mine ? 'ownLine' : 'friendLine';
      const meta = document.createElement('b'), body = document.createElement('span');
      const stamp = dateOf(row.at);
      meta.textContent = (row.system ? 'Game Harbor' : row.mine ? 'You' : row.author) + ' · ' +
        stamp.toLocaleTimeString(undefined, {hour:'numeric', minute:'2-digit'});
      meta.title = stamp.toLocaleString();
      body.textContent = row.text;
      line.append(meta,body);
      messages.append(line);
      latest = row.id;
    }
    while (messages.childElementCount > 80) messages.firstElementChild.remove();
    if (follow) messages.scrollTop = messages.scrollHeight;
    else if (first === messages.firstElementChild) messages.scrollTop = top;
    scrollToEnd = false;
    visible('nightCatchUp', !follow);
  }
  async function read() {
    if (!thread.open || document.hidden || busy || reading) return;
    const operation = generation, id = plan.id;
    const through = latest > seen && atEnd() ? latest : undefined;
    reading = true;
    try {
      const result = await api(endpoint, {action:'read', id, through});
      if (generation !== operation || !thread.open || id !== plan?.id || result.night?.id !== id) return;
      if (through) seen = through;
      view(result.night);
      showMessages(result.messages);
      text('nightReadError','');
      if (latest > seen && atEnd()) requestAnimationFrame(read);
    } catch(e) {
      if (generation === operation) text('nightReadError', e.message);
    } finally { reading = false; }
  }
  chat.onclick = $('nightChatNav').onclick = () => {
    if (!plan) return;
    text('nightChatError','');
    text('nightReadError','');
    thread.showModal();
    messages.scrollTop = messages.scrollHeight;
    read();
  };
  messages.onscroll = () => {
    if (atEnd()) {
      visible('nightCatchUp',false);
      if (latest > seen) read();
    }
  };
  $('nightCatchUp').onclick = () => { messages.scrollTop = messages.scrollHeight; read(); };
  document.addEventListener('visibilitychange', read);
  setInterval(() => {
    if (!document.hidden && !busy && plan?.status === 'scheduled') view(plan);
    read();
  }, 3000);
  $('nightComposer').onsubmit = event => {
    event.preventDefault();
    const input = draft.value.trim();
    if (!input || !plan || terminal(plan)) return;
    const original = draft.value;
    change($('nightSend'), {action:'send', id:plan.id, text:input}, 'nightChatError', result => {
      if (draft.value === original) draft.value = '';
      scrollToEnd = true;
      showMessages(result.messages);
      if (thread.open) {
        draft.focus();
        requestAnimationFrame(read);
      }
    });
  };
  for (const button of document.querySelectorAll('[data-night-close]')) {
    button.onclick = () => button.closest('dialog').close();
  }
  window.gameNight = {render};
})();
