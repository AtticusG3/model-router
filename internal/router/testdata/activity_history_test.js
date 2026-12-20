// Drives the Activity history charts and Delete capture against stubs: the
// per-model table sums the hourly series and shows mean queue, prefill and
// decode time, an untimed model gets no means or phase bar, and Delete
// capture sends DELETE /_router/activity/{id}.
// Usage: node activity_history_test.js <path-to-app.js>
const assert = require('node:assert');
const fs = require('node:fs');

const els = {};
function kid() { return { style: {}, textContent: '', setAttribute() {}, getBoundingClientRect() { return {}; } }; }
function el() {
  return {
    style: {}, dataset: {}, classList: {
      add() {}, remove() {}, toggle() {}, contains() { return false; },
    },
    children: [kid(), kid(), kid(), kid()], options: [], files: [], hidden: false, value: '', disabled: false,
    checked: false, textContent: '', innerHTML: '',
    addEventListener() {}, removeEventListener() {}, setAttribute() {}, removeAttribute() {},
    querySelector() { return el(); }, querySelectorAll() { return []; },
    appendChild() {}, insertAdjacentHTML() {}, remove() {}, focus() {}, click() {}, close() {}, showModal() {},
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

const hour = new Date(Math.floor(Date.now() / 3600000) * 3600000).toISOString();
const calls = [];
global.fetch = async (url, opts) => {
  calls.push([(opts && opts.method) || 'GET', url]);
  let body;
  if (url.startsWith('/_router/activity/series')) {
    body = { hours: 24, buckets: [
      { hour, model: 'alpha', requests: 4, errors: 1, prompt_tokens: 100, completion_tokens: 50, timed: 2, queue_ms: 400, prefill_ms: 200, decode_ms: 1000 },
      { hour, model: 'beta', requests: 1, errors: 0, prompt_tokens: 10, completion_tokens: 5, timed: 0, queue_ms: 0, prefill_ms: 0, decode_ms: 0 },
    ] };
  } else if (url === '/_router/activity') {
    body = { entries: [], in_progress: [], stored: true };
  } else if (opts && opts.method === 'DELETE') {
    body = { status: 'deleted' };
  } else {
    body = { node: 'test', models: [], telemetry: {}, peers: {} };
  }
  return { ok: true, status: 200, text: async () => JSON.stringify(body) };
};

(0, eval)(fs.readFileSync(process.argv[2], 'utf8'));
const tick = () => new Promise((resolve) => setImmediate(resolve));
(async () => {
  await tick();
  await window.actHistory();
  const t = els['hist-models'].innerHTML;
  assert.ok(t.indexOf('alpha') < t.indexOf('beta'), 'models sorted by requests');
  assert.match(t, /<td>alpha<\/td><td>4<\/td><td>1<\/td><td>100<\/td><td>50<\/td><td>200 ms<\/td><td>100 ms<\/td><td>500 ms<\/td>/, 'alpha means: queue 200, prefill 100, decode 500');
  assert.match(t, /<td>beta<\/td><td>1<\/td><td>0<\/td><td>10<\/td><td>5<\/td><td>—<\/td>/, 'untimed model shows no means');
  assert.match(els['hist-phase'].innerHTML, /alpha/);
  assert.doesNotMatch(els['hist-phase'].innerHTML, /beta/, 'untimed model gets no phase bar');
  assert.ok(calls.some(([m, u]) => m === 'GET' && u === '/_router/activity/series?hours=24'));

  await window.deleteCapture(7);
  assert.deepStrictEqual(calls[calls.length - 1], ['DELETE', '/_router/activity/7']);
})().catch((err) => { console.error(err); process.exit(1); });
