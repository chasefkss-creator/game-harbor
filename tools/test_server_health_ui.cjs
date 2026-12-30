// Offline check of the session-only health history in both dashboards. No server is started.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const read = file => fs.readFileSync(path.join(__dirname, '..', file), 'utf8');
const linux = read('portable/runtime/web/harbor.js'), windows = read('windows/cmd/harbor/dashboard.js');
function section(text, from, to) {
  const start = text.indexOf(from), end = text.indexOf(to, start);
  assert.ok(start >= 0 && end > start, 'missing ' + from);
  return text.slice(start, end);
}
const block = text => section(text, '// Health history.', '// End of health history.');
assert.equal(block(linux), block(windows), 'both dashboards share one history');

// The lag flag depends on this wording from both hosts.
for (const file of ['portable/runtime/server_health.py', 'windows/internal/minecraft/health.go']) {
  assert.ok(read(file).includes('"Minecraft fell behind'), file);
}

const GiB = 2**30, LAG = 'Minecraft fell behind in the last minute.';
const h = vm.runInNewContext(block(linux) + ';({recordHealth,healthSegments,healthSizing,healthHistoryHTML})');
const run = (from, count, fields = {}) => {
  let samples = [];
  for (let i = 0; i < count; i++) {
    const extra = typeof fields === 'function' ? fields(i) : fields;
    samples = h.recordHealth(samples, {uptime:from + i * 5, cpu:120, ram:2 * GiB, budget:4, ...extra});
  }
  return samples;
};

// Only distinct, reported readings are recorded.
const one = run(5, 1);
assert.equal(h.recordHealth(one, {uptime:5, cpu:900}), one);
assert.equal(h.recordHealth(one, undefined), one);
assert.equal(h.recordHealth(one, null), one);
assert.equal(h.recordHealth(one, {uptime:10}).at(-1).cpu, null);
assert.equal(h.recordHealth(one, {uptime:10}).at(-1).ram, null);
assert.equal(h.healthHistoryHTML([]), '');

// Bounded by count and by age. A restart starts again.
const long = run(0, 1000);
assert.ok(long.length <= 120);
assert.ok(long.at(-1).uptime - long[0].uptime <= 600);
assert.equal(h.recordHealth(long, {uptime:long.at(-1).uptime + 5000}).length, 1);
assert.equal(h.recordHealth(long, {uptime:0}).length, 1);

// Missing readings and polling gaps break the line. They are never joined.
let gaps = run(0, 6, i => i === 2 ? {cpu:null} : {});
gaps = h.recordHealth(gaps, {uptime:100, cpu:0, ram:GiB, budget:4});
assert.deepEqual(Array.from(h.healthSegments(gaps, 'cpu'), line => line.length), [2,3,1]);
assert.equal(h.healthHistoryHTML(gaps).match(/<polyline/g).length, 5); // Three CPU, two RAM.
const missing = h.healthHistoryHTML(run(0, 3, {cpu:null, ram:null}));
assert.match(missing, /CPU readings unavailable/);
assert.match(missing, /RAM readings unavailable/);
assert.ok(!/polyline|NaN|Infinity|undefined|data-sizing/.test(missing));
const plain = h.healthHistoryHTML(run(0, 3, {budget:undefined}));
assert.ok(!/NaN|undefined|budget|data-sizing/.test(plain));

// Trends come from the readings.
assert.match(h.healthHistoryHTML(run(0, 40)), /peak 2\.00 GiB, steady/);
assert.match(h.healthHistoryHTML(run(0, 40, i => ({ram:(1 + i / 20) * GiB}))), /, rising 1\.50 GiB/);
assert.match(h.healthHistoryHTML(run(0, 40, i => ({ram:(3 - i / 20) * GiB}))), /, falling 1\.50 GiB/);
assert.match(h.healthHistoryHTML(run(0, 40)), /average 1\.20, peak 1\.20 cores/);

// Guidance waits for settled readings and separates memory pressure from other lag.
const advice = fields => h.healthSizing(run(180, 30, fields));
assert.match(h.healthSizing(run(0, 36)), /needs a few minutes/);
assert.match(advice({}), /More RAM is unlikely to help/);
assert.match(advice({warnings:[LAG]}), /Lower simulation distance first/);
assert.ok(!/try \d/.test(advice({warnings:[LAG]})));
assert.match(advice({ram:3.2 * GiB}), /suits recent activity/);
assert.match(advice({ram:3.2 * GiB, warnings:[LAG]}), /then review RAM/);
assert.match(advice({ram:3.8 * GiB}), /only if lag or memory errors repeat/);
assert.match(advice({ram:3.8 * GiB, warnings:[LAG]}), /try 6 GB/);
assert.match(advice({ram:7.9 * GiB, budget:8, warnings:[LAG]}), /use fewer mods/);

const tick = () => new Promise(resolve => setImmediate(resolve));
function element() {
  const parts = {};
  return {hidden:false, open:false, textContent:'', innerHTML:'', dataset:{}, classList:{toggle(){}},
    querySelector(key) { return parts[key] ||= element(); }};
}

async function linuxDashboard() {
  const nodes = {}, $ = id => nodes[id] ||= element();
  const list = $('activeServerList');
  let html = '', builds = 0, poll, reply;
  Object.defineProperty(list, 'innerHTML', {get:() => html, set(value) {
    html = value;
    builds++;
    list.children = (value.match(/<article/g) || []).map(element);
  }});
  const env = vm.createContext({$, state:null, esc:String, when:String, dedicatedGames:{}, statusText:{},
    inviteActions:() => '', document:{hidden:false, addEventListener(){}}, window:{addEventListener(){}},
    setInterval:callback => { poll = callback; }, api:async () => ({servers:reply})});
  const server = (uptime, more) => ({id:'run', kind:'minecraft', game:'Minecraft Java', name:'Coast', host:'Linux',
    status:'running', canStop:true, health:{uptime, cpu:100, ram:GiB, disk:null, budget:4, warnings:[]}, ...more});
  const next = async servers => { reply = servers; await poll(); await tick(); };
  const history = () => list.children[0].querySelector('[data-history]');
  reply = [server(5)];
  vm.runInContext(section(linux, 'function serverHealthText', '// A vanilla quick start') + '\nmountActiveServers();', env);
  await tick();
  assert.match(html, /data-history/);
  assert.match(history().querySelector('div').innerHTML, /1 reading\./);
  history().open = true;
  history().ontoggle();
  await next([server(10)]);
  await next([server(10)]);
  assert.equal(builds, 1, 'readings do not replace the card');
  assert.match(history().querySelector('div').innerHTML, /2 readings over 5s/);
  await next([server(15, {name:'Renamed'})]);
  assert.equal(builds, 2);
  assert.equal(history().open, true, 'stays open when the card changes');
  assert.match(history().querySelector('div').innerHTML, /3 readings/);
  await next([]);
  await next([server(20)]);
  assert.match(history().querySelector('div').innerHTML, /1 reading\./);
  assert.equal(history().open, false);
  await next([server(25, {health:undefined})]);
  assert.ok(!html.includes('data-history'), 'guests get no history');
}

async function windowsDashboard() {
  const nodes = {}, el = id => nodes[id] ||= element();
  let status;
  const env = vm.createContext({el, active:false, address:'', library:null, load:async () => {},
    call:async () => status, inviteButton(){}, updateButtons(){}});
  vm.runInContext(section(windows, 'function serverHealthText', 'window.addEventListener("focus"'), env);
  const next = async (state, uptime) => {
    status = {state, version:'1.21', message:'', health:uptime === undefined ? undefined :
      {uptime, cpu:100, ram:GiB, disk:null, budget:4}};
    await env.refresh();
  };
  const body = () => el('serverHistoryBody').innerHTML;
  await next('stopped');
  assert.equal(el('serverHistory').hidden, true);
  await next('running', 5);
  await next('running', 5);
  await next('running', 10);
  assert.equal(el('serverHistory').hidden, false);
  assert.match(body(), /2 readings over 5s/);
  await next('failed');
  assert.equal(el('serverHistory').hidden, false, 'readings remain after a crash');
  assert.match(body(), /2 readings/);
  await next('preparing');
  assert.equal(el('serverHistory').hidden, true);
  assert.equal(body(), '');
  await next('starting', 15);
  assert.match(body(), /1 reading\./);
  const page = read('windows/cmd/harbor/host.html');
  for (const id of ['serverHistory', 'serverHistoryBody']) assert.ok(page.includes('id="' + id + '"'), id);
}

(async () => {
  await linuxDashboard();
  await windowsDashboard();
  console.log('Server health history passed.');
})().catch(error => { console.error(error); process.exitCode = 1; });
