// Drives ui/pixel.js against a fake canvas: the static grid draws, the
// pointer lights blocks only while motion is on, the trail decays to rest, and
// a hidden tab or motion off stops every timer.
// Usage: node pixel_field_test.js <path-to-pixel.js>
const assert = require('node:assert');
const fs = require('node:fs');

let rafQ = [], intervals = new Map(), nextId = 1, now = 0;
const listeners = {win: {}, doc: {}};
const add = (t) => (ev, fn) => { (t[ev] = t[ev] || new Set()).add(fn); };
const del = (t) => (ev, fn) => { t[ev] && t[ev].delete(fn); };
const fire = (t, ev, arg) => { (t[ev] || []).forEach((fn) => fn(arg)); };

const ops = [];
const ctx = {
  fillStyle: '', imageSmoothingEnabled: true,
  setTransform() {}, clearRect() { ops.push('clear'); },
  fillRect(x, y, w, h) { ops.push({fill: this.fillStyle, x, y, w, h}); },
};
const doc = {
  hidden: false,
  documentElement: {},
  addEventListener: add(listeners.doc), removeEventListener: del(listeners.doc),
};
const win = {
  innerWidth: 180, innerHeight: 90, devicePixelRatio: 1,
  addEventListener: add(listeners.win), removeEventListener: del(listeners.win),
  requestAnimationFrame(fn) { rafQ.push(fn); return rafQ.length; },
  cancelAnimationFrame() { rafQ = []; },
  setInterval(fn) { const id = nextId++; intervals.set(id, fn); return id; },
  clearInterval(id) { intervals.delete(id); },
};
doc.defaultView = win;
global.window = global;
global.getComputedStyle = () => ({getPropertyValue: (n) => ({
  '--field-ink-rgb': '1,2,3', '--field-glow-rgb': '4,5,6', '--field-hot-rgb': '7,8,9', '--field-ink-alpha': '0.1'}[n] || '')});
const canvas = {ownerDocument: doc, width: 0, height: 0, getContext: () => ctx};

eval(fs.readFileSync(process.argv[2], 'utf8'));
const P = window.MRPixel;
const cell = P.CELL;
const cells = Math.ceil(180 / cell) * Math.ceil(90 / cell);
const frames = (n) => { for (let i = 0; i < n; i++) { const q = rafQ; rafQ = []; now += 40; q.forEach((f) => f(now)); } };
const glowFills = () => ops.filter((o) => o.fill && o.fill.startsWith('rgba(4,5,6'));

// Motion off: one static grid, no listeners, no timers.
const field = P.start(canvas, {motion: false});
assert.strictEqual(canvas.width, 180);
assert.strictEqual(ops.filter((o) => o.fill && o.fill.startsWith('rgba(1,2,3')).length, cells, 'every cell gets a grid block');
assert.ok(!listeners.win.pointermove || listeners.win.pointermove.size === 0, 'no pointer listener while motion is off');
assert.strictEqual(intervals.size, 0, 'no twinkle timer while motion is off');

// Motion on: the pointer lights blocks under it, with the configured colour.
field.setMotion(true);
assert.strictEqual(listeners.win.pointermove.size, 1);
assert.strictEqual(intervals.size, 1, 'twinkle timer runs');
ops.length = 0;
fire(listeners.win, 'pointermove', {clientX: 90, clientY: 45});
frames(1);
const lit = glowFills();
assert.ok(lit.length >= 9, 'pointer lights a patch of blocks, got ' + lit.length);
const centre = lit.reduce((a, b) => (b.w > a.w ? b : a));
assert.ok(centre.w >= cell - 4, 'the block under the pointer is near full size, got ' + centre.w);
assert.ok(ops.some((o) => o.fill && o.fill.startsWith('rgba(7,8,9')), 'hottest block gets a bright core');

// The trail decays back to the resting grid and the loop goes to sleep.
frames(200);
assert.strictEqual(rafQ.length, 0, 'animation loop sleeps once every block has faded');

// Twinkle wakes it again.
ops.length = 0;
intervals.forEach((fn) => fn());
frames(1);
assert.ok(glowFills().length >= 1, 'twinkle lights blocks');
frames(200);

// A hidden tab stops the loop.
fire(listeners.win, 'pointermove', {clientX: 10, clientY: 10});
doc.hidden = true; fire(listeners.doc, 'visibilitychange');
assert.strictEqual(rafQ.length, 0, 'no frames while hidden');
doc.hidden = false;

// Motion off again removes everything.
field.setMotion(false);
assert.strictEqual(listeners.win.pointermove.size, 0);
assert.strictEqual(intervals.size, 0);
field.stop();
assert.strictEqual(listeners.win.resize.size, 0);

// No canvas support: a safe no-op.
const dead = P.start({ownerDocument: doc, getContext: () => null}, {motion: true});
dead.setMotion(false); dead.redraw(); dead.stop();
console.log('pixel field ok');
