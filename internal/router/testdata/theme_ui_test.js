// Drives the embedded UI's theme switcher and saved FX choice (#254) against
// stubs, each scenario in a fresh sandbox so start-up runs again:
//   - the theme comes from the saved key, else the OS light/dark setting;
//     Green is never picked automatically
//   - choosing a radio sets data-theme, the theme-color meta and saves the key
//   - Light and Dark hide the FX toggle and stop the pixel field; Green brings
//     FX back as saved, and choosing Light or Dark never overwrites the FX key
//   - FX comes from the saved key (which beats reduced motion), else the OS
//     default; the button, the fx command and the x key all save it
//   - only model-router.theme and model-router.fx are ever written
// Usage: node theme_ui_test.js <path-to-app.js>
const assert = require('node:assert');
const fs = require('node:fs');
const vm = require('node:vm');

const SRC = fs.readFileSync(process.argv[2], 'utf8');

function boot({ saved = {}, media = {}, headTheme = null, blocked = false } = {}) {
  const store = { ...saved }, writes = [];
  const localStorage = blocked
    ? { getItem() { throw new Error('denied'); }, setItem() { throw new Error('denied'); }, removeItem() {} }
    : {
      getItem(k) { return Object.prototype.hasOwnProperty.call(store, k) ? store[k] : null; },
      setItem(k, v) { writes.push(k); store[k] = String(v); },
      removeItem(k) { delete store[k]; },
    };
  const docListeners = {};
  const els = {};
  function classList() {
    const s = new Set();
    return { add: (c) => s.add(c), remove: (c) => s.delete(c), contains: (c) => s.has(c),
      toggle(c, on) { if (on === undefined) on = !s.has(c); if (on) s.add(c); else s.delete(c); return on; },
      get value() { return [...s].join(' '); } };
  }
  function el(id) {
    const l = {};
    return {
      id, style: {}, dataset: {}, classList: classList(), attrs: {}, listeners: l,
      children: [], options: [], files: [], hidden: false, value: '', disabled: false,
      checked: false, textContent: '', innerHTML: '',
      addEventListener(ev, fn) { (l[ev] = l[ev] || []).push(fn); }, removeEventListener() {},
      setAttribute(k, v) { this.attrs[k] = String(v); }, getAttribute(k) { return k in this.attrs ? this.attrs[k] : null; },
      removeAttribute(k) { delete this.attrs[k]; },
      querySelector() { return el(); }, querySelectorAll() { return []; },
      appendChild() {}, insertAdjacentHTML() {}, remove() {}, focus() {}, click() {}, blur() {},
      getBoundingClientRect() { return { top: 0 }; }, scrollIntoView() {},
    };
  }
  const html = el('html');
  if (headTheme) html.setAttribute('data-theme', headTheme);
  const meta = el('meta');
  meta.setAttribute('content', '#070b08');
  const radios = ['green', 'light', 'dark'].map((v) => { const r = el('radio-' + v); r.value = v; return r; });
  const document = {
    documentElement: html, hidden: false, activeElement: null,
    getElementById(id) { return els[id] || (els[id] = el(id)); },
    querySelector(sel) { if (sel === 'meta[name=theme-color]') return meta; if (sel === 'dialog[open]') return null; return el(sel); },
    querySelectorAll(sel) { return sel === '#theme-switch input[name=theme]' ? radios : []; },
    createElement() { return el(); }, createElementNS() { return el(); },
    addEventListener(ev, fn) { (docListeners[ev] = docListeners[ev] || []).push(fn); },
  };
  const field = { starts: 0, stops: 0, motion: null };
  const sandbox = {
    document, localStorage,
    location: { hash: '', protocol: 'http:', host: 'localhost' },
    history: { replaceState() {} }, scrollTo() {}, alert() {},
    sessionStorage: { getItem() { return null; }, setItem() {}, removeItem() {} },
    URL: { createObjectURL: () => 'blob:test', revokeObjectURL() {} },
    URLSearchParams, Map, Set, Promise, JSON, Math, Date, Number, String, Array, Object, Error, RegExp, Symbol, encodeURIComponent, decodeURIComponent,
    requestAnimationFrame(fn) { fn(); return 1; }, cancelAnimationFrame() {},
    setInterval: () => 0, clearInterval() {}, setTimeout: () => 0, clearTimeout() {},
    IntersectionObserver: function () { return { observe() {}, unobserve() {}, disconnect() {} }; },
    getComputedStyle: () => ({ getPropertyValue: () => '' }),
    matchMedia: (q) => ({ matches: !!media[q] }),
    fetch: async () => ({ ok: true, status: 200, text: async () => JSON.stringify({ node: 't', models: [], telemetry: {}, peers: {}, entries: [] }) }),
    console,
    MRPixel: { start(canvas, opts) { field.starts++; field.motion = !!opts.motion; return { setMotion(m) { field.motion = !!m; }, redraw() {}, stop() { field.stops++; field.motion = null; } }; } },
  };
  sandbox.window = sandbox;
  vm.runInNewContext(SRC, sandbox);
  const radio = (v) => radios.find((r) => r.value === v);
  return {
    html, meta, radios, store, writes, field,
    fx: () => document.getElementById('fx-toggle'),
    msg: () => document.getElementById('msg-status').textContent,
    choose(v) { radios.forEach((r) => { r.checked = r.value === v; }); (radio(v).listeners.change || []).forEach((fn) => fn()); },
    clickFx() { (document.getElementById('fx-toggle').listeners.click || []).forEach((fn) => fn()); },
    key(k) { (docListeners.keydown || []).forEach((fn) => fn({ key: k, target: {}, preventDefault() {} })); },
    command(c) { const i = document.getElementById('cmd-input'); i.value = c; (i.listeners.keydown || []).forEach((fn) => fn({ key: 'Enter', preventDefault() {} })); },
  };
}

const LIGHT = '(prefers-color-scheme: light)', REDUCE = '(prefers-reduced-motion: reduce)';
const fxOn = (u) => u.html.classList.contains('fx');

// 1. No saved theme: follow the OS. Light OS gives Light, anything else Dark; never Green.
let u = boot({ media: { [LIGHT]: true } });
assert.strictEqual(u.html.getAttribute('data-theme'), 'light', 'light OS -> Light');
assert.strictEqual(u.meta.getAttribute('content'), '#ffffff', 'theme-color follows Light');
assert.ok(u.radios.find((r) => r.value === 'light').checked, 'the Light radio is checked');
u = boot({});
assert.strictEqual(u.html.getAttribute('data-theme'), 'dark', 'dark or unknown OS -> Dark, not Green');
assert.strictEqual(u.meta.getAttribute('content'), '#18191b');
assert.deepStrictEqual(u.writes, [], 'nothing is saved until the user chooses');

// 2. A saved theme wins over the OS.
u = boot({ saved: { 'model-router.theme': 'green' }, media: { [LIGHT]: true } });
assert.strictEqual(u.html.getAttribute('data-theme'), 'green', 'saved Green beats a light OS');
assert.strictEqual(u.meta.getAttribute('content'), '#070b08');
u = boot({ saved: { 'model-router.theme': 'bogus' }, media: { [LIGHT]: true } });
assert.strictEqual(u.html.getAttribute('data-theme'), 'light', 'an unknown saved value is ignored');

// 3. Choosing a theme applies it at once and saves only the theme key.
u = boot({ saved: { 'model-router.theme': 'dark' } });
u.choose('green');
assert.strictEqual(u.html.getAttribute('data-theme'), 'green');
assert.strictEqual(u.meta.getAttribute('content'), '#070b08');
assert.strictEqual(u.store['model-router.theme'], 'green', 'the choice is saved');
u.choose('light');
assert.strictEqual(u.html.getAttribute('data-theme'), 'light');
assert.strictEqual(u.store['model-router.theme'], 'light');
assert.ok(u.writes.every((k) => k === 'model-router.theme'), 'choosing a theme writes only model-router.theme, got ' + u.writes);

// 4. Light and Dark hide FX and stop the pixel field; Green brings FX back as saved.
u = boot({ saved: { 'model-router.theme': 'green', 'model-router.fx': 'on' } });
assert.ok(fxOn(u), 'saved FX on is on in Green');
assert.strictEqual(u.fx().hidden, false, 'FX toggle shows in Green');
assert.strictEqual(u.field.starts, 1, 'Green starts the pixel field');
assert.strictEqual(u.field.motion, true, 'saved FX on drives the field');
u.choose('dark');
assert.ok(!fxOn(u), 'Dark turns the FX class off');
assert.strictEqual(u.fx().hidden, true, 'FX toggle hidden in Dark');
assert.strictEqual(u.field.stops, 1, 'Dark stops the pixel field (no timers, no listeners)');
assert.strictEqual(u.store['model-router.fx'], 'on', 'choosing Dark leaves the saved FX choice alone');
u.clickFx();
assert.strictEqual(u.store['model-router.fx'], 'on', 'the FX button does nothing outside Green');
u.choose('green');
assert.ok(fxOn(u), 'back in Green, FX is on again as saved');
assert.strictEqual(u.fx().hidden, false);
assert.strictEqual(u.field.starts, 2, 'Green starts the field again');
u = boot({ saved: { 'model-router.theme': 'light' } });
assert.strictEqual(u.field.starts, 0, 'Light never starts the pixel field');

// 5. FX with nothing saved follows the OS default; a saved value beats it.
u = boot({ saved: { 'model-router.theme': 'green' } });
assert.ok(fxOn(u), 'no saved FX, no reduced motion -> on');
u = boot({ saved: { 'model-router.theme': 'green' }, media: { [REDUCE]: true } });
assert.ok(!fxOn(u), 'no saved FX, reduced motion -> off');
u = boot({ saved: { 'model-router.theme': 'green', 'model-router.fx': 'off' } });
assert.ok(!fxOn(u), 'saved off stays off with no reduced motion');
u = boot({ saved: { 'model-router.theme': 'green', 'model-router.fx': 'on' }, media: { [REDUCE]: true } });
assert.ok(fxOn(u), 'saved on stays on under reduced motion');
assert.ok(u.html.classList.contains('fx-force'), 'saved on overrides reduced motion (fx-force)');
assert.strictEqual(u.field.motion, true, 'and the field moves');

// 6. The button, the fx command and the x key all save FX.
u = boot({ saved: { 'model-router.theme': 'green' } });
u.clickFx();
assert.strictEqual(u.store['model-router.fx'], 'off', 'button saves off');
u.command('fx');
assert.strictEqual(u.store['model-router.fx'], 'on', 'fx command saves on');
u.key('x');
assert.strictEqual(u.store['model-router.fx'], 'off', 'x saves off');
assert.ok(!fxOn(u));
assert.ok(u.writes.every((k) => k === 'model-router.fx'), 'FX writes only model-router.fx, got ' + u.writes);

// 7. Storage that throws (blocked or private mode) doesn't break start-up or a choice.
u = boot({ media: { [LIGHT]: true }, blocked: true });
assert.strictEqual(u.html.getAttribute('data-theme'), 'light', 'blocked storage still follows the OS');
u.choose('green');
assert.strictEqual(u.html.getAttribute('data-theme'), 'green', 'and a choice still applies');
u.clickFx();

console.log('theme_ui_test: ok');
