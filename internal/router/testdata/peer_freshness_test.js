// Drives the embedded UI's peer table and router-down state against stubs.
// Usage: node peer_freshness_test.js <path-to-app.js>
const assert = require('node:assert');
const fs = require('node:fs');

const els = {};
function el() {
  const cls = new Set();
  return {
    style: {}, dataset: {}, classList: {
      add(c) { cls.add(c); }, remove(c) { cls.delete(c); }, toggle(c, on) { if (on === undefined ? !cls.has(c) : on) cls.add(c); else cls.delete(c); }, contains(c) { return cls.has(c); },
    },
    children: [], options: [], files: [], hidden: false, value: '', disabled: false,
    checked: false, textContent: '', innerHTML: '', className: '',
    addEventListener() {}, removeEventListener() {}, setAttribute() {}, removeAttribute() {},
    querySelector() { return el(); }, querySelectorAll() { return []; },
    appendChild() {}, insertAdjacentHTML() {}, remove() {}, focus() {}, click() {},
    getBoundingClientRect() { return {top: 0}; }, scrollIntoView() {},
  };
}
global.document = {
  getElementById(id) { return els[id] || (els[id] = el()); },
  querySelector() { return null; }, querySelectorAll() { return []; },
  createElement() { return el(); }, createElementNS() { return el(); },
  addEventListener() {}, activeElement: null, hidden: false,
};
global.window = global;
global.location = { hash: '', protocol: 'http:', host: 'localhost' };
global.history = { replaceState() {} };
global.scrollTo = () => {};
global.alert = () => { throw new Error('alert() must not be used; the message line carries errors'); };
global.sessionStorage = { getItem() { return null; }, setItem() {}, removeItem() {} };
global.URL = { createObjectURL: () => 'blob:test', revokeObjectURL() {} };
global.requestAnimationFrame = (fn) => { fn(); return 1; };
global.cancelAnimationFrame = () => {};
global.setInterval = () => 0;
global.setTimeout = () => 0;
global.clearTimeout = () => {};

const now = Date.now() / 1000;
let down = false;
let body = {
  node: 'alpha', models: [], telemetry: {},
  peers: {
    bravo: { gpus: [{ index: 0, free_mb: 1000 }], timestamp: now - 2 },
    charlie: { gpus: [{ index: 0, free_mb: 2000 }], timestamp: now - 60 },
    delta: { gpus: [{ index: 0, free_mb: 3000 }], timestamp: now - 3600 },
    echo: {},
  },
  peers_fresh: { bravo: true, charlie: false, delta: false, echo: false },
};
global.fetch = async (url) => {
  if (down && url === '/_router/status') throw new Error('connection refused');
  const b = url === '/_router/activity' ? { entries: [] } : body;
  return { ok: true, status: 200, text: async () => JSON.stringify(b) };
};

(0, eval)(fs.readFileSync(process.argv[2], 'utf8'));

(async () => {
  await new Promise((resolve) => setImmediate(resolve));
  await window.refresh();
  const rows = els.peers.innerHTML.split('<tr').slice(2); // skip <table>'s header row
  const text = (s) => s.replace(/<[^>]*>/g, '').trim();
  const row = (name) => rows.find((r) => r.includes('>' + name + '<'));
  const state = (name) => text('<td' + row(name).split('<td')[2]);
  assert.strictEqual(state('bravo'), 'fresh');
  assert.match(state('charlie'), /^stale · last seen 60 s ago$/, 'reported GPUs but the router says not fresh');
  assert.match(state('delta'), /^offline · last seen 1 h ago$/, 'over five minutes old reads offline');
  assert.strictEqual(state('echo'), 'no telemetry');
  assert.ok(!row('bravo').startsWith(' class="peer-stale"'), 'a fresh peer is not greyed');
  assert.ok(row('charlie').startsWith(' class="peer-stale"'), 'a stale peer is greyed');
  assert.ok(!els.peers.innerHTML.includes('Fresh telemetry'), 'GPUs alone no longer mean fresh');
  assert.strictEqual(els['stat-peers'].textContent, '4 (3 not fresh)');

  // Older routers without peers_fresh fall back to "reported GPUs".
  delete body.peers_fresh;
  await window.refresh();
  assert.strictEqual(text('<td' + els.peers.innerHTML.split('<tr').slice(2).find((r) => r.includes('>charlie<')).split('<td')[2]), 'fresh');

  // Router down: the snapshot stays, greyed, and the message line says so once.
  down = true;
  await window.refresh();
  assert.ok(els.dashboard.classList.contains('stale'), 'the dashboard is marked stale');
  assert.match(els.updated.textContent, /^Last known .* · stale$/);
  assert.match(els['msg-alert'].textContent, /^✕ Can't reach \/_router\/status \(connection refused\)\. Showing the last snapshot from .*, greyed out\. Retrying every 3 s\.$/);
  assert.ok(els.peers.innerHTML.includes('charlie'), 'the last snapshot is still on screen');

  // Recovery clears the stale state and says so.
  down = false;
  await window.refresh();
  assert.ok(!els.dashboard.classList.contains('stale'));
  assert.strictEqual(els['msg-status'].textContent, '● Router reachable again. Data is live.');
  assert.strictEqual(els['msg-alert'].textContent, '');
})().catch((err) => { console.error(err); process.exit(1); });
