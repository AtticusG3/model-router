// Drives the embedded UI's pause controls against stubs: a paused model shows
// the paused state and a Resume button, a node pause hides the per-model
// buttons and turns the top-bar toggle into Resume node, and each control
// posts to the right /_router/pause or /_router/resume path.
// Usage: node pause_ui_test.js <path-to-app.js>
const assert = require('node:assert');
const fs = require('node:fs');

const els = {};
function el() {
  return {
    style: {}, dataset: {}, classList: {
      add() {}, remove() {}, toggle() {}, contains() { return false; },
    },
    children: [], options: [], files: [], hidden: false, value: '', disabled: false,
    checked: false, textContent: '', innerHTML: '',
    addEventListener() {}, removeEventListener() {}, setAttribute() {}, removeAttribute() {},
    querySelector() { return el(); }, querySelectorAll() { return []; },
    appendChild() {}, insertAdjacentHTML() {}, remove() {}, focus() {}, click() {},
    getBoundingClientRect() { return {top: 0}; }, scrollIntoView() {},
  };
}
global.document = {
  getElementById(id) { return els[id] || (els[id] = el()); },
  querySelector() { return el(); }, querySelectorAll() { return []; },
  createElement() { return el(); }, createElementNS() { return el(); },
  addEventListener() {}, activeElement: null,
};
global.window = global;
global.location = { hash: '', protocol: 'http:', host: 'localhost' };
global.history = { replaceState() {} };
global.scrollTo = () => {};
global.alert = () => {};
global.sessionStorage = { getItem() { return null; }, setItem() {}, removeItem() {} };
global.URL = { createObjectURL: () => 'blob:test', revokeObjectURL() {} };
global.requestAnimationFrame = (fn) => { fn(); return 1; };
global.cancelAnimationFrame = () => {};
global.setInterval = () => 0;
global.setTimeout = () => 0;
global.clearTimeout = () => {};

let paused = { node: false, models: [] };
const posts = [];
global.fetch = async (url, opts) => {
  if (opts && opts.method === 'POST') posts.push(url);
  const body = url === '/_router/activity' ? { entries: [] }
    : url.startsWith('/_router/pause') || url.startsWith('/_router/resume') ? { status: 'ok' }
    : { node: 'test', models: [{ id: 'a', origin: 'local', state: 'running' }, { id: 'b', origin: 'local' }, { id: 'far', origin: 'remote' }], telemetry: {}, peers: {}, paused };
  return { ok: true, status: 200, text: async () => JSON.stringify(body) };
};

(0, eval)(fs.readFileSync(process.argv[2], 'utf8'));

const row = (id) => els.models.innerHTML.split('<tr>').find((r) => r.includes('data-id="' + id + '"') || r.includes('>' + id + '<')) || '';
const tick = () => new Promise((resolve) => setImmediate(resolve));
(async () => {
  await tick();
  paused = { node: false, models: ['a'] };
  await window.refresh();
  assert.match(row('a'), /class="state paused">paused</, 'a paused model shows paused');
  assert.match(row('a'), /data-act="resume" data-id="a"/);
  assert.match(row('b'), /data-act="pause" data-id="b"/);
  assert.doesNotMatch(row('far'), /data-act="pause"/, 'remote rows get no pause control');
  assert.strictEqual(els['node-pause'].textContent, 'Pause node');

  const btn = (act, id) => ({ target: { closest: () => ({ dataset: { act, id } }) } });
  els.models.onclick(btn('pause', 'b'));
  els.models.onclick(btn('resume', 'a'));
  await tick();
  assert.deepStrictEqual(posts, ['/_router/pause/b', '/_router/resume/a']);

  paused = { node: true, models: [] };
  await window.refresh();
  assert.strictEqual(els['node-pause'].textContent, 'Resume node');
  assert.match(row('b'), /class="state paused">paused</, 'a node pause marks every local row');
  assert.doesNotMatch(els.models.innerHTML, /data-act="(pause|resume)"/, 'no per-model buttons under a node pause');
  els['node-pause'].onclick();
  await tick();
  assert.strictEqual(posts[posts.length - 1], '/_router/resume');
})().catch((err) => { console.error(err); process.exit(1); });
