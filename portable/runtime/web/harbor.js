// Shared behavior for Game Harbor. All API values are text.
const $ = id => document.getElementById(id);
const esc = value => String(value ?? '').replace(/[&<>"']/g, c =>
  ({'&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'}[c]));
const routeId = encodeURIComponent;
const scene = {minecraft:0, valheim:1, terraria:2};
const dedicatedGames = {zomboid:'Project Zomboid', palworld:'Palworld'};
const gameName = {minecraft:'Minecraft Java', valheim:'Valheim', terraria:'Terraria', ...dedicatedGames};
const isDedicatedGame = id => Object.hasOwn(dedicatedGames, id) && !!window.dedicatedPanel;
const statusText = {pending:'Awaiting approval', starting:'Starting', running:'Running',
  stopping:'Stopping', expired:'Expired', cancelled:'Cancelled', declined:'Declined',
  failed:'Failed', stopped:'Stopped', approved:'Approved', superseded:'Superseded'};
const isLive = r => ['pending', 'starting', 'running', 'stopping'].includes(r.status);
const duration = hours => Number(hours) === 0 ? 'Until stopped' : Number(hours) === 1 ? '1 hour' : hours + ' hours';
const endsAt = r => r.status === 'running' && Number(r.hours) > 0 && r.expires ? 'Ends ' + when(r.expires) : '';
const packLabel = r => r.modpack === 'catalog' ? [r.pack_title,'Minecraft '+r.version,r.loader].join(' · ') :
  r.modpack === 'fabric26' ? 'Fabric ' + r.version + ' · server pack' : 'Vanilla ' + r.version;
const worldChoices = {new:'New survival world', creative:'New creative world', flat:'New flat world · Creative'};
const when = stamp => new Date(stamp * 1000).toLocaleString(undefined,
  {month:'short', day:'numeric', hour:'numeric', minute:'2-digit'});

const bytesText = bytes => !(bytes > 0) ? '' : bytes >= 2**30 ? (bytes / 2**30).toFixed(1) + ' GB' :
  bytes >= 2**20 ? Math.round(bytes / 2**20) + ' MB' : Math.max(1, Math.round(bytes / 1024)) + ' KB';

// One saved copy of a world: when it was taken, how big it is and whether it is pinned.
const copyLabel = (copy, latest) => [latest && 'Latest',
  /^\d{19}$/.test(copy.id) ? new Date(Number(copy.id) / 1e6).toLocaleString(undefined, {
    year:'numeric', month:'short', day:'numeric', hour:'numeric', minute:'2-digit', second:'2-digit'
  }) : copy.id,
  bytesText(copy.bytes), copy.pinned && 'Pinned', copy.unproven && 'Not from a clean stop'].filter(Boolean).join(' · ');

function mountInstanceVersions(change) {
  const field = $('minecraftVersion');
  let selected = new URLSearchParams(location.search).get('minecraft');
  let instance, home, installed = [], serverReleases = [];
  function renderOptions() {
    const versions = new Set([...installed, ...serverReleases, home, selected].filter(Boolean));
    const labels = [...versions].sort((a,b) => (a === home ? -1 : b === home ? 1 :
      b.localeCompare(a, undefined, {numeric:true})));
    field.replaceChildren(new Option('All versions', ''), ...labels.map(version =>
      new Option(version + (version === home ? ' · Home' : ''), version)));
    field.value = selected;
  }
  function link(path, item) {
    const query = new URLSearchParams();
    const version = selected || instance?.minecraft;
    if (version) query.set('minecraft', version);
    if (item) query.set('instance', item.id);
    const params = query.toString();
    return params ? path + '?' + params : path;
  }
  field.onchange = () => {
    selected = field.value;
    change();
  };
  return {
    get version() { return selected || instance?.minecraft || ''; },
    serverList(releases) {
      serverReleases = releases;
      if (!$('versionPicker').hidden) renderOptions();
    },
    option(item, data) {
      const homeRuntime = item.minecraft === data.homeMinecraft && item.loader === 'fabric' &&
        data.homeLoaderVersion && item.loader_version === data.homeLoaderVersion;
      return new Option(item.name + (homeRuntime ? ' · Home runtime' : ''), item.id);
    },
    filter(data, preferredId) {
      home = data.homeMinecraft;
      installed = data.instances.map(item => item.minecraft).filter(Boolean);
      if (selected === null) {
        const preferred = data.instances.find(item => item.id === preferredId);
        selected = preferred ? (preferred.minecraft || '') : (installed.includes(home) ? home : '');
      }
      renderOptions();
      $('versionPicker').hidden = false;
      $('homeVersion').textContent = home ? 'Home server · Minecraft ' + home +
        (data.homeLoaderVersion ? ' · Fabric ' + data.homeLoaderVersion : '') : '';
      $('homeVersion').hidden = !home;
      const matches = data.instances.filter(item => !selected || item.minecraft === selected);
      $('emptyMessage').textContent = selected ? 'No installed Prism instances for Minecraft ' + selected + '.' :
        'No accessible Prism instances found.';
      return matches;
    },
    update(item, crossPath) {
      instance = item;
      $('browsePacks').href = link('/catalog');
      $('crossLink').href = link(crossPath, item);
      $('emptyCrossLink').href = link(crossPath);
      document.dispatchEvent(new Event('mcVersionChanged'));
    }
  };
}

const capitalize = value => value[0].toUpperCase() + value.slice(1);
function playRules(r) {
  return [r.difficulty && capitalize(r.difficulty), typeof r.pvp === 'boolean' && (r.pvp ? 'PvP on' : 'PvP off'),
          typeof r.monsters === 'boolean' && (r.monsters ? 'Monsters on' : 'Monsters off')].filter(Boolean).join(' · ');
}
function serverSummary(r) {
  return [playRules(r), r.players && r.players + ' players', r.ram_gb && r.ram_gb + ' GB RAM'].filter(Boolean).join(' · ');
}

// The same controls apply to vanilla worlds, local packs and catalog profiles.
const settingChoices = {
  difficulty:['Difficulty', 'easy', ['peaceful','easy','normal','hard'], capitalize],
  players:['Player limit', 6, [2,4,6,8,10,12], n => n + ' players'],
  ram_gb:['Memory', 4, [3,4,6,8], n => n + ' GB'],
  view_distance:['View distance', 8, [6,8,10,12], n => n + ' chunks'],
  simulation_distance:['Simulation distance', 6, [4,6,8,10], n => n + ' chunks'],
  hours:['Duration', 0, [0,1,2,4], duration]
};
// Keep world identity, seed and lifetime independent of gameplay presets.
const minecraftPresets = {
  duo: {difficulty:'easy',players:2,ram_gb:4,view_distance:8,simulation_distance:6,pvp:false,monsters:true},
  build: {difficulty:'peaceful',players:6,ram_gb:4,view_distance:10,simulation_distance:6,pvp:false,monsters:false},
  party: {difficulty:'normal',players:8,ram_gb:6,view_distance:8,simulation_distance:6,pvp:false,monsters:true},
  standard: {difficulty:'easy',players:6,ram_gb:4,view_distance:8,simulation_distance:6,pvp:true,monsters:true}
};
function applyPreset(key) {
  const values = minecraftPresets[key];
  if (!values) return;
  for (const [id,value] of Object.entries(values)) {
    if (typeof value !== 'boolean' && !Array.from($(id).options).some(o=>o.value===String(value))) {
      $('presetNote').textContent='This host does not support that preset. Your settings are unchanged.';
      $('preset').value='';
      return;
    }
  }
  for (const [id,value] of Object.entries(values)) {
    if (typeof value === 'boolean') $(id).checked=value;
    else $(id).value=String(value);
  }
  $('presetNote').textContent='Applied. World, seed and duration kept. Review before requesting.';
  updateSettings();
}
function serverSettings() {
  if ($('serverSettings').hidden) return {hours:Number($('hours').value)};
  const result = {};
  for (const id of Object.keys(settingChoices)) {
    result[id] = id === 'difficulty' ? $(id).value : Number($(id).value);
  }
  result.pvp = $('pvp').checked;
  result.monsters = $('monsters').checked;
  result.seed = $('world').value.includes(':') ? '' : $('seed').value.trim();
  return result;
}
function updateSettings() {
  const s = serverSettings();
  $('seedField').hidden = $('world').value.includes(':');
  $('settingsPreview').textContent = s.difficulty ? [capitalize(s.difficulty), s.players + ' players', s.ram_gb + ' GB'].join(' · ') : '';
}
function populateSettings(options = {}) {
  for (const [id,[,preferred,fallback,label]] of Object.entries(settingChoices)) {
    const values = options[id]?.length ? options[id] : fallback;
    const selected = [$(id).value, String(preferred)].find(v => values.map(String).includes(v));
    $(id).replaceChildren(...values.map(value => new Option(label(value), value)));
    if (selected !== undefined) $(id).value = selected;
  }
  updateSettings();
}
function mountSettings() {
  const sheet = document.createElement('style');
  sheet.textContent = `
    #serverSettings{grid-column:1/-1;min-width:0;color:#f1edff;background:#191a36;border:1px solid #40375f;border-radius:13px}
    #serverSettings summary{display:flex;min-height:56px;cursor:pointer;align-items:center;justify-content:space-between;list-style:none;padding:11px 15px;font-size:15px;font-weight:600;line-height:1.35}
    #serverSettings summary::-webkit-details-marker{display:none}
    #serverSettings summary:after{content:"";width:8px;height:8px;border:solid #c4abff;border-width:0 2px 2px 0;transform:rotate(45deg);margin:-4px 3px 0 10px}
    #serverSettings[open] summary:after{transform:rotate(225deg);margin-top:4px}
    #settingsPreview{display:block;color:#c4b2f6;font-size:13px;font-weight:450;margin-top:2px}
    #serverControls{min-width:0;border:0;padding:5px 13px 13px;margin:0;display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,120px),1fr));gap:12px}
    #serverControls label{display:flex;flex-direction:column;justify-content:flex-end;gap:5px;margin:0;font-size:13px;font-weight:500;color:#d3d1ed;line-height:1.3;min-width:0}
    #serverControls select,#serverControls input[type=text]{display:block;appearance:auto;min-width:0;width:100%;border:1px solid #414569;background:#222543;color:#f8f6ff;height:45px;border-radius:10px;font:inherit;font-size:16px;padding:0 7px;margin:0}
    #serverControls input::placeholder{color:#b7bad3}
    #serverControls .toggle{cursor:pointer;flex-direction:row;justify-content:flex-start;align-items:center;font-size:14px;min-height:44px;gap:8px}
    #serverControls input[type=checkbox]{cursor:pointer;width:21px;height:21px;min-height:0;margin:0;accent-color:#b79aff;flex:none}
    #serverControls [hidden]{display:none}
    #serverControls .toggles{grid-column:1/-1;display:flex;flex-wrap:wrap;column-gap:22px;border-top:1px solid #383857}
    #serverSettings :focus-visible{outline:2px solid #c4abff;outline-offset:2px}
  `;
  document.head.append(sheet);
  const section = $('serverSettings');
  section.innerHTML = `<summary><span>Server settings<small id="settingsPreview"></small></span></summary>
    <fieldset id="serverControls" aria-label="Server settings">
      <label style="grid-column:1/-1">Reusable settings preset (optional)
        <select id="preset"><option value="" disabled>Custom settings</option><option value="duo">Co-op for two</option><option value="build">Peaceful building</option><option value="party">Friends · 8 players</option><option value="standard">Server defaults</option></select>
        <small role="status" id="presetNote">Keeps your world, seed and duration.</small>
      </label>
      ${Object.entries(settingChoices).filter(([id]) => id !== 'hours').map(([id,[name]]) =>
        `<label>${name}<select id="${id}"></select></label>`).join('')}
      <label id="seedField">World seed<input id="seed" type="text" placeholder="Random" maxlength="64" autocomplete="off"></label>
      <div class="toggles">
        <label class="toggle"><input type="checkbox" id="pvp" checked>Allow PvP</label>
        <label class="toggle"><input type="checkbox" id="monsters" checked>Spawn monsters</label>
      </div>
    </fieldset>`;
  populateSettings();
  section.addEventListener('change', event => {
    if (event.target.id === 'preset') return applyPreset(event.target.value);
    if (event.target.id !== 'seed') {
      $('preset').value='';
      $('presetNote').textContent='Custom settings. World, seed and duration are separate.';
    }
    updateSettings();
  });
  $('world').addEventListener('change', updateSettings);
  // Host already polls this endpoint. Pack pages also work with the standard defaults offline.
  if (!$('create')) api('/api/harbor').then(data => populateSettings(data.settings)).catch(() => {});
}
if ($('serverSettings')) mountSettings();
function worldName(value, requests) {
  if (String(value).startsWith('copy:')) {
    const source = requests.find(item => item.id === value.slice(5));
    return source ? 'Copy of ' + when(source.created) : 'Copy of a saved world';
  }
  return worldChoices[value] || value;
}

function relative(stamp) {
  const minutes = Math.max(0, Math.floor((Date.now() / 1000 - stamp) / 60));
  return minutes < 1 ? 'Just now' : minutes < 60 ? minutes + ' min ago' : when(stamp);
}
function timeTag(r) {
  return '<time data-stamp="' + Number(r.created) + '" title="' + esc(when(r.created)) + '">' +
    esc(relative(r.created)) + '</time>';
}
function updateTimes() {
  document.querySelectorAll('time[data-stamp]').forEach(el => {
    const value = relative(Number(el.dataset.stamp));
    if (value !== el.textContent) el.textContent = value;
  });
}

async function api(path, body) {
  const controller = new AbortController();
  const timer = setTimeout(() => controller.abort(), body ? 30000 : 12000);
  try {
    const response = await fetch(path, {
      signal: controller.signal, credentials:'same-origin', cache:'no-store',
      ...(body && {method:'POST', headers:{'Content-Type':'application/json'}, body:JSON.stringify(body)})
    });
    const data = await response.json().catch(() => null);
    if (!response.ok || !data || data.error) {
      const message = response.status === 401 ? 'Sign in again to continue.' : 'Unable to load this page. Try again.';
      throw Error(data?.error || message);
    }
    return data;
  } catch (error) {
    if (error.name === 'AbortError' || error instanceof TypeError) {
      throw Error(body ? 'Connection lost. Check the request status before trying again.' :
        'Can’t reach the host PC. Check your connection and try again.');
    }
    throw error;
  } finally {
    clearTimeout(timer);
  }
}

// Keep form selections and focus intact while the server state is unchanged.
// Ignore any in-flight read that predates a decision, stop or new request.
function watch(path, render, pollMs = 5000) {
  let revision = 0, busy = false, last, reading = false;
  function showError(id, text) {
    $(id).hidden = !text;
    $(id).querySelector('span').textContent = text || '';
  }
  async function refresh() {
    if (busy || reading) return;
    reading = true;
    const started = revision;
    try {
      const state = await api(path);
      if (started !== revision) return;
      const dialog = $('confirm');
      if (dialog?.open && dialog.dataset.stop &&
          !state.requests.some(r => r.id === dialog.dataset.stop && r.status === dialog.dataset.status)) dialog.close();
      const snapshot = JSON.stringify(state);
      if (snapshot !== last) {
        render(state);
        last = snapshot;
      }
      updateTimes();
      showError('network', '');
      $('loading').hidden = true;
    } catch (error) {
      if (started === revision) {
        $('loading').hidden = true;
        showError('network', error.message);
      }
    } finally {
      reading = false;
      if (started !== revision && !busy) refresh();
    }
  }
  async function send(button, url, body, done) {
    if (busy) return;
    busy = true;
    revision++;
    showError('problem', '');
    const label = button.innerHTML;
    button.disabled = true;
    button.textContent = 'Sending…';
    document.body.setAttribute('aria-busy', 'true');
    try {
      const result = await api(url, body);
      if (done) done(result);
    } catch (error) {
      showError('problem', error.message);
      $('problem').scrollIntoView({block:'nearest'});
    } finally {
      button.innerHTML = label;
      button.disabled = false;
      document.body.removeAttribute('aria-busy');
      busy = false;
      last = undefined;
      refresh();
    }
  }
  $('retry').onclick = refresh;
  $('dismiss').onclick = () => showError('problem', '');
  document.addEventListener('visibilitychange', () => { if (!document.hidden) refresh(); });
  window.addEventListener('online', refresh);
  setInterval(() => { if (!document.hidden) refresh(); }, pollMs);
  send.refresh = () => {
    revision++;
    last = undefined;
    refresh();
  };
  refresh();
  return send;
}

function confirmStop(request, send, done) {
  const pending = request.status === 'pending';
  const label = pending ? 'Cancel request' : 'Stop server';
  $('confirmHeading').textContent = label + '?';
  $('confirmDetail').textContent = (gameName[request.game] || request.game) + ' · ' +
    request.actor + ' · ' + when(request.created) + '. ' +
    (pending ? 'This will remove the request from Approvals.' : 'Everyone playing will be disconnected.');
  $('keep').textContent = pending ? 'Keep request' : 'Keep running';
  $('confirmButton').textContent = label;
  const dialog = $('confirm');
  dialog.dataset.stop = request.id;
  dialog.dataset.status = request.status;
  $('keep').onclick = () => dialog.close();
  $('confirmButton').onclick = () => {
    dialog.close();
    send($('confirmButton'), '/api/harbor/' + routeId(request.id) + '/stop', {}, done);
  };
  dialog.showModal();
}

// Buttons carry only the action. The current server record supplies the invite on click.
function inviteActions(away = true, home = true, minecraft = false) {
  if (minecraft) {
    return (away ? '<a class="nightButton primary" href="/games#community">Invite online</a>' : '') +
      (home ? '<button type="button" class="nightButton" data-invite>Copy home network invite</button>' : '');
  }
  return (home ? '<span class="homeInvite">At home <button type="button" class="nightButton" data-invite aria-label="Copy Discord invite for friends at home">Copy Discord invite</button></span>' : '') +
    (away ? '<button type="button" class="nightButton primary" data-away aria-haspopup="dialog">Friends away</button>' : '');
}

function serverHealthText(health) {
  if (!health) return '';
  const {uptime, cpu, ram, disk} = health;
  const minutes = Math.floor(uptime / 60);
  const age = minutes ? (minutes >= 60 ? Math.floor(minutes / 60) + 'h ' : '') + minutes % 60 + 'm' : uptime + 's';
  const values = ['Up ' + age];
  if (cpu != null) values.push((cpu / 100).toFixed(2) + ' CPU cores');
  if (ram != null) values.push((ram / 2**30).toFixed(2) + ' GiB RAM');
  if (disk != null) values.push((disk / 2**30).toFixed(1) + ' GiB disk free');
  return values.join(' · ');
}

// Health history. Keep this block identical in the Linux and Windows dashboards.
// Points are readings the host reported while this page was open. Nothing is saved or filled in.
const healthLimits = {window:600, points:120, gap:20, settle:180, needed:20};
function recordHealth(samples, health) {
  if (!health || !Number.isFinite(health.uptime)) return samples;
  const {uptime, cpu = null, ram = null, budget = 0, warnings} = health;
  const last = samples.at(-1);
  if (last?.uptime === uptime) return samples;
  const kept = last && uptime < last.uptime ? [] : samples; // A lower uptime is a new run.
  const lag = (warnings || []).some(text => text.startsWith('Minecraft fell behind'));
  return [...kept, {uptime, cpu, ram, budget, lag}]
    .filter(sample => uptime - sample.uptime <= healthLimits.window).slice(-healthLimits.points);
}
const healthValues = (samples, key) => samples.map(sample => sample[key]).filter(value => value != null);
const healthMean = values => values.reduce((sum, value) => sum + value, 0) / values.length;
const healthGiB = bytes => (bytes / 2**30).toFixed(2) + ' GiB';

// Break the line wherever a reading is missing or the page was not polling.
function healthSegments(samples, key) {
  const lines = [];
  let last = null;
  for (const sample of samples) {
    if (sample[key] == null) { last = null; continue; }
    if (!last || sample.uptime - last.uptime > healthLimits.gap) lines.push([]);
    lines.at(-1).push(sample);
    last = sample;
  }
  return lines;
}
function healthChart(samples, key, label, color, top, limit) {
  const segments = healthSegments(samples, key);
  if (!segments.length) return '<p>' + label + ' readings unavailable.</p>';
  const end = samples.at(-1).uptime;
  const y = value => (46 - value / top * 42).toFixed(1);
  const lines = segments.map(points => {
    const line = points.map(point =>
      (296 - (end - point.uptime) / healthLimits.window * 292).toFixed(1) + ',' + y(point[key]));
    if (line.length === 1) line.push(line[0]); // Round caps draw a lone reading as a dot.
    return '<polyline points="' + line.join(' ') + '" fill="none" stroke="' + color +
      '" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"/>';
  }).join('');
  const guide = limit ? '<line x1="4" x2="296" y1="' + y(limit) + '" y2="' + y(limit) +
    '" stroke="#ffc2d3" stroke-dasharray="5 4"/>' : '';
  return '<svg role="img" aria-label="' + label + ' over the last 10 minutes" viewBox="0 0 300 50" ' +
    'style="display:block;width:100%;max-width:420px;height:auto;margin-top:8px">' +
    '<line x1="4" x2="296" y1="46" y2="46" stroke="#66708f"/>' + guide + lines + '</svg>';
}
function healthTrend(values) {
  if (values.length < 12) return '';
  const part = Math.floor(values.length / 4);
  const change = healthMean(values.slice(-part)) - healthMean(values.slice(0, part));
  return Math.abs(change) < 2**28 ? ', steady' :
    (change > 0 ? ', rising ' : ', falling ') + healthGiB(Math.abs(change));
}
// Java's heap limit is 1 GB below the budget on both systems.
function healthSizing(samples) {
  const budget = samples.at(-1)?.budget;
  if (!(budget > 0) || !healthValues(samples, 'ram').length) return '';
  const settled = samples.filter(sample => sample.uptime >= healthLimits.settle && sample.ram != null);
  if (settled.length < healthLimits.needed) return 'Sizing guidance needs a few minutes of readings after startup.';
  const peak = Math.max(...healthValues(settled, 'ram'));
  const lag = settled.some(sample => sample.lag);
  const used = 'RAM peaked at ' + healthGiB(peak) + ' of the ' + budget + ' GB budget. ';
  if (peak >= (budget - .5) * 2**30) {
    if (!lag) return used + 'Java can hold memory it no longer needs. Raise the budget only if lag or memory errors repeat.';
    const next = [3,4,6,8].find(size => size > budget);
    return used + 'Minecraft also fell behind. ' + (next ? 'If this repeats, try ' + next +
      ' GB next time if this PC has memory to spare.' : 'If this repeats, lower view distance or use fewer mods.');
  }
  if (peak < (budget - 1) * 2**30) {
    return used + (lag ? 'Minecraft fell behind with RAM to spare, so more is unlikely to help. Lower simulation distance first.' :
      'There is room to spare. More RAM is unlikely to help.');
  }
  return used + (lag ? 'Minecraft fell behind. Lower simulation distance first, then review RAM if this repeats.' :
    'The budget suits recent activity.');
}
function healthHistoryHTML(samples) {
  if (!samples.length) return '';
  const {uptime, budget} = samples.at(-1);
  const span = uptime - samples[0].uptime;
  const cpu = healthValues(samples, 'cpu'), ram = healthValues(samples, 'ram');
  const cpuText = cpu.length ? 'CPU · average ' + (healthMean(cpu) / 100).toFixed(2) + ', peak ' +
    (Math.max(...cpu) / 100).toFixed(2) + ' cores' : '';
  const ramText = ram.length ? 'RAM · peak ' + healthGiB(Math.max(...ram)) + healthTrend(ram) +
    (budget > 0 ? ' · Dashed line is the ' + budget + ' GB budget' : '') : '';
  const sizing = healthSizing(samples);
  return '<p>' + (samples.length === 1 ? '1 reading' : samples.length + ' readings over ' +
      (span < 60 ? span + 's' : Math.floor(span / 60) + 'm')) + '. Kept only while this page is open.</p>' +
    healthChart(samples, 'cpu', 'CPU', '#88f6cf', Math.max(100, ...cpu)) + (cpuText && '<p>' + cpuText + '</p>') +
    healthChart(samples, 'ram', 'RAM', '#c4abff', Math.max(2**30, budget * 2**30, ...ram), budget * 2**30) +
    (ramText && '<p>' + ramText + '</p>') + (sizing && '<p data-sizing>' + sizing + '</p>');
}
// End of health history.

function mountActiveServers() {
  const panel = $('activeServers'), list = $('activeServerList'), problem = $('activeServerError');
  const dialog = $('confirm'), confirm = $('confirmButton'), path = '/api/active-servers';
  const active = ['starting', 'running', 'stopping'];
  let servers = [], view = '', reading = false, sending = false, revision = 0;
  let confirmedServer, confirmAction;
  const history = new Map(); // Session only, one entry per active run.
  const find = ({id,kind}) => servers.find(server => server.id === id && server.kind === kind);
  const canStop = server => server?.canStop && server.status !== 'stopping';
  const gameId = server => server.kind === 'dedicated' ?
    Object.keys(dedicatedGames).find(game => dedicatedGames[game] === server.game) : server.kind;

  function render(data) {
    servers = data.servers.filter(server => active.includes(server.status));
    if (dialog.open && confirmAction && confirm.onclick === confirmAction && !canStop(find(confirmedServer))) {
      dialog.close();
    }
    const nextView = servers.map(server => {
      const name = server.name || server.game;
      const details = [server.game !== name && server.game, server.host,
        server.expires > 0 && 'Ends ' + when(server.expires)].filter(Boolean);
      return `<article data-id="${esc(server.id)}" data-kind="${esc(server.kind)}">
        <div class="info">
          <div class="line"><h3>${esc(name)}</h3>
            <span class="status ${server.status}">${statusText[server.status]}</span>
          </div>
          <p>${esc(details.join(' · '))}</p>
          ${server.health ? '<p data-health title="Minecraft service including cache and supervisor"></p><strong data-warning role="status"></strong>' +
            '<details data-history><summary style="display:list-item;list-style:revert;min-height:0;padding:8px 0;font-size:14px">Recent CPU and RAM</summary><div></div></details>' : ''}
        </div>
        ${server.status === 'running' && server.roomId ?
          '<button type="button" class="nightButton joinServer" data-join-server aria-haspopup="dialog">How to join</button>' : ''}
        ${server.status === 'running' && state?.owner ? inviteActions(!!server.roomId && !!gameId(server), !!server.share, server.kind === 'minecraft') : ''}
        ${canStop(server) ? '<button type="button" class="stop" aria-label="Stop server ' +
          esc(name) + '">Stop server</button>' : ''}
      </article>`;
    }).join('');
    panel.hidden = !servers.length;
    const rebuilt = view !== nextView;
    if (rebuilt) {
      view = nextView;
      list.innerHTML = view;
    }
    for (const id of history.keys()) {
      if (!servers.some(server => server.id === id)) history.delete(id);
    }
    // Refresh readings without replacing focused join or stop buttons.
    servers.forEach(({id, health}, index) => {
      if (!health) return;
      const card = list.children[index];
      card.querySelector('[data-health]').textContent = serverHealthText(health);
      const warning = card.querySelector('[data-warning]');
      const text = health.warnings.join(' ');
      if (warning.textContent !== text) warning.textContent = text;
      const entry = history.get(id) || {samples:[], open:false};
      const samples = recordHealth(entry.samples, health);
      const details = card.querySelector('[data-history]');
      if (rebuilt) {
        details.open = entry.open;
        details.ontoggle = () => { entry.open = details.open; };
      }
      if (rebuilt || samples !== entry.samples) details.querySelector('div').innerHTML = healthHistoryHTML(samples);
      entry.samples = samples;
      history.set(id, entry);
    });
  }

  async function refresh() {
    if (document.hidden || reading || sending) return;
    reading = true;
    const started = revision;
    try {
      const data = await api(path);
      if (started === revision) render(data);
    } catch {
      // Keep the last snapshot until the next successful poll.
    } finally {
      reading = false;
    }
  }

  async function stop(server) {
    dialog.close();
    if (sending || !canStop(find(server))) return;
    sending = true;
    revision++;
    problem.hidden = true;
    panel.setAttribute('aria-busy', 'true');
    list.querySelectorAll('button').forEach(button => { button.disabled = true; });
    try {
      render(await api(path, {action:'stop', kind:server.kind, id:server.id}));
    } catch (error) {
      problem.textContent = error.message;
      problem.hidden = false;
    } finally {
      list.querySelectorAll('button').forEach(button => { button.disabled = false; });
      panel.removeAttribute('aria-busy');
      sending = false;
    }
  }

  list.onclick = event => {
    const button = event.target.closest('button');
    if (!button || sending) return;
    const server = find(button.closest('article').dataset);
    if (!server) return;
    if (!button.classList.contains('stop')) {
      window.harborShare?.(button, gameId(server), server, server.roomId);
      return;
    }
    if (!canStop(server)) return;
    confirmedServer = server;
    delete dialog.dataset.stop;
    $('confirmHeading').textContent = 'Save and stop server?';
    $('confirmDetail').textContent = (server.name || server.game) + ' · ' + server.host +
      '. The server will save as it shuts down and players will disconnect.';
    $('keep').textContent = 'Keep running';
    $('keep').onclick = () => dialog.close();
    confirm.textContent = 'Save and stop';
    confirmAction = confirm.onclick = () => stop(server);
    dialog.showModal();
  };
  document.addEventListener('visibilitychange', refresh);
  window.addEventListener('online', refresh);
  setInterval(refresh, 5000);
  refresh();
  return () => render({servers});
}

// A vanilla quick start never edits an existing instance or loads its mods.
function mountQuickServer(container, selected, onList) {
  const path='/api/minecraft-versions';
  const button=document.createElement('button'), note=document.createElement('small');
  button.type='button';
  button.className='secondary';
  note.setAttribute('role','status');
  container.style.cssText='display:flex;align-items:center;flex-wrap:wrap;gap:8px 12px;margin-block:10px;min-width:0';
  container.append(button,note);
  let supported=null,owner=false,busy=false,failed=false;
  function draw(){
    if(busy)return;
    const v=selected();
    button.hidden=!v&&!failed;
    button.disabled=true;
    note.textContent='';
    if(failed){
      button.textContent='Retry server versions';
      button.disabled=false;
      return;
    }
    button.textContent=(owner?'Start':'Request')+' vanilla '+v;
    if(!v)return;
    if(!supported){button.textContent='Checking releases…';return}
    button.disabled=!supported.includes(v);
    note.textContent=button.disabled?'No compatible vanilla server for this release.':
      'New survival world · No mods · Until stopped'+(owner?'':' · Requires owner approval');
  }
  async function load(){
    failed=false;draw();
    try{
      const data=await api(path);
      if(!Array.isArray(data.versions))throw Error();
      supported=data.versions;owner=data.owner===true;
      if(onList)onList(supported);
    }catch{failed=true}
    draw();
  }
  button.onclick=async()=>{
    if(busy)return;
    if(failed){button.disabled=true;return load()}
    const version=selected();
    if(!supported?.includes(version))return;
    busy=true;button.disabled=true;
    note.textContent='Checking the host…';
    try{
      const req=await api(path,{action:'start',version});
      if(req.version!==version||!req.id)throw Error('Check the request in Game Harbor.');
      if(req.status==='pending'){note.textContent='Requested Minecraft '+version+' · Waiting for approval.';return}
      let current=req;
      for(let i=0;current.status==='starting'&&i<100;i++){
        note.textContent='Preparing Minecraft '+version+'… Check Active servers to follow startup.';
        await new Promise(resolve=>setTimeout(resolve,2500));
        const data=await api('/api/harbor');
        current=data.requests.find(r=>r.id===req.id);
        if(!current)throw Error('Check Active servers for the latest status.');
      }
      note.textContent=current.status==='running'?'Minecraft '+version+' ready · '+current.address:
        current.message||'Check Active servers.';
    }catch(error){note.textContent=error.message}
    finally{
      busy=false;
      if(version!==selected())draw();
      else button.disabled=false;
    }
  };
  document.addEventListener('mcVersionChanged',draw);
  load();
}
