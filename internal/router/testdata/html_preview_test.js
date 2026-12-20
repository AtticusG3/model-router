// Drives the Playground Chat tab's code-block tools (#256) against stubs:
//   - block detection: html, htm, an untagged block opening with a doctype or
//     <html> get Preview; js, python, plain and other untagged blocks don't
//   - a finished block gets Copy (and Preview if HTML); a block still
//     streaming gets neither, at every streamed repaint
//   - the snake fixture streamed in small chunks never shows a half-built
//     Preview, and shows one once the closing fence arrives
//   - Preview builds a fresh sandbox="allow-scripts" iframe whose srcdoc starts
//     with the doctype then the no-network CSP; Reload makes a new frame and
//     Close frees it; an open preview survives later repaints
//   - previewing sends no request
// Usage: node html_preview_test.js <path-to-app.js> <path-to-snake.html>
const assert = require('node:assert');
const fs = require('node:fs');

const SNAKE = fs.readFileSync(process.argv[3], 'utf8');
const els = {};
const paints = [];
function el(id) {
  const listeners = {};
  let html = '';
  const node = {
    id, style: {}, dataset: {}, attrs: {}, children: [], files: [], options: [],
    classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } },
    hidden: false, value: '', disabled: false, textContent: '', className: '', open: false, listeners,
    get innerHTML() { return html; },
    set innerHTML(v) { html = String(v); if (id === 'chat-output') paints.push(html); if (v === '') node.children = []; },
    addEventListener(ev, fn) { (listeners[ev] = listeners[ev] || []).push(fn); },
    setAttribute(k, v) { node.attrs[k] = String(v); }, getAttribute(k) { return node.attrs[k] ?? null; }, removeAttribute(k) { delete node.attrs[k]; },
    querySelector(sel) { return sel === 'iframe' ? node.children.find((c) => c.tag === 'iframe') || null : el(); },
    querySelectorAll() { return []; },
    appendChild(c) { node.children.push(c); c.parentNode = node; return c; },
    remove() {}, focus() {}, click() {}, getBoundingClientRect() { return { top: 0 }; }, scrollIntoView() {},
    showModal() { node.open = true; }, close() { node.open = false; (listeners.close || []).forEach((fn) => fn()); },
  };
  return node;
}
let made = 0;
global.document = {
  documentElement: { classList: { add() {}, remove() {}, toggle() {}, contains() { return false; } }, setAttribute() {}, getAttribute() { return null; } },
  body: el('body'),
  getElementById(id) { return els[id] || (els[id] = el(id)); },
  querySelector() { return null; }, querySelectorAll() { return []; },
  createElement(tag) { const e = el('made-' + (++made)); e.tag = tag; return e; }, createElementNS() { return el(); }, addEventListener() {},
  execCommand() { return true; },
};
global.window = global;
global.location = { hash: '', protocol: 'http:', host: 'example.test' };
global.history = { replaceState() {} };
global.scrollTo = () => {};
global.sessionStorage = { getItem() { return null; }, setItem() {}, removeItem() {} };
global.localStorage = { getItem() { return null; }, setItem() {}, removeItem() {} };
global.URL = { createObjectURL: () => 'blob:x', revokeObjectURL() {} };
// A frame runs after the current task, as in a browser, so a scheduled paint can't be skipped.
let frames = 0;
const pending = new Map();
global.requestAnimationFrame = (fn) => { const id = ++frames; pending.set(id, fn); setImmediate(() => { const f = pending.get(id); pending.delete(id); if (f) f(); }); return id; };
global.cancelAnimationFrame = (id) => { pending.delete(id); };
global.setInterval = () => 0;
global.setTimeout = (fn) => { setImmediate(fn); return 0; };
global.clearTimeout = () => {};
global.matchMedia = () => ({ matches: false });
let copied = null;
Object.defineProperty(global, 'navigator', { value: { clipboard: { writeText: async (t) => { copied = t; } } }, configurable: true });

let reply = [];
const requests = [];
global.fetch = async (url, opts = {}) => {
  requests.push(url);
  const json = (d) => ({ ok: true, status: 200, headers: { get: () => null }, text: async () => JSON.stringify(d), json: async () => d });
  if (url === '/_router/status') return json({ models: [{ id: 'fake-chat', api_type: 'chat', state: 'running', origin: 'local' }], telemetry: { gpus: [] }, peers: {} });
  if (url === '/v1/chat/completions') {
    const chunks = reply.map((t) => new TextEncoder().encode('data: ' + JSON.stringify({ choices: [{ delta: { content: t } }] }) + '\n\n'));
    chunks.push(new TextEncoder().encode('data: [DONE]\n'));
    // One SSE event per read, each after a turn of the event loop, so every chunk gets its own repaint.
    return { ok: true, status: 200, body: { getReader: () => ({ read: async () => { await new Promise((r) => setImmediate(r)); return chunks.length ? { done: false, value: chunks.shift() } : { done: true }; } }) } };
  }
  return json({ models: [], entries: [] });
};

(0, eval)(fs.readFileSync(process.argv[2], 'utf8'));

const $ = (id) => document.getElementById(id);
const fence = (lang, body) => '```' + lang + '\n' + body + '\n```';
async function chat(text, chunk = 0) {
  reply = chunk ? text.match(new RegExp('[\\s\\S]{1,' + chunk + '}', 'g')) : [text];
  paints.length = 0;
  await window.sendChat();
  return $('chat-output').innerHTML;
}
const blocks = (html) => html.split('<div class="code-block">').slice(1).map((b) => ({ preview: b.includes('data-code-act="preview"'), copy: b.includes('data-code-act="copy"') }));
const bareBlocks = (html) => (html.match(/<pre><code/g) || []).length;
const clickTool = async (act, index = 0) => {
  const html = $('chat-output').innerHTML;
  const code = [...html.matchAll(/<div class="code-block">[\s\S]*?<code[^>]*>([\s\S]*?)<\/code>/g)][index][1]
    .replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"').replace(/&#39;/g, "'").replace(/&amp;/g, '&');
  const btn = { dataset: { codeAct: act }, closest(sel) { return sel === '.code-block' ? { querySelector: () => ({ textContent: code }) } : btn; } };
  for (const fn of $('chat-output').listeners.click || []) await fn({ target: btn });
  return code;
};
const frame = () => $('preview-frame').children.find((c) => c.tag === 'iframe');

(async () => {
  await new Promise((resolve) => setImmediate(resolve));
  await window.refresh();
  $('chat-model').value = 'fake-chat';
  $('chat-prompt').value = 'write snake in HTML';

  // 1. Detection: which finished blocks get Preview, and all of them get Copy.
  let html = await chat([
    fence('html', '<p>tagged</p>'),
    fence('HTM', '<p>upper-case htm</p>'),
    fence('', '\n\n  <!DOCTYPE html>\n<p>untagged doctype</p>'),
    fence('', '<html><body>untagged html</body></html>'),
    fence('js', 'console.log("<html>")'),
    fence('python', 'print("<!doctype html>")'),
    fence('', 'plain text'),
    fence('', '<div>not a page</div>'),
    fence('xml', '<html/>'),
    fence('text', '<!doctype html>\n<p>tagged text, not html</p>'),
  ].join('\n\n'));
  assert.deepStrictEqual(blocks(html).map((b) => b.preview), [true, true, true, true, false, false, false, false, false, false], 'Preview only on html, htm and untagged pages');
  assert.ok(blocks(html).every((b) => b.copy), 'every finished block gets Copy');
  assert.strictEqual(bareBlocks(html), 10, 'the code itself still renders as <pre><code>');
  assert.ok(!html.includes('<p>tagged</p>'), 'the code stays escaped in the reply');

  // 2. Streaming: no tools on an unfinished block at any repaint; tools once the fence closes.
  const reply2 = 'Here is snake:\n\n' + fence('html', SNAKE) + '\n\nEnjoy.';
  html = await chat(reply2, 37);
  assert.ok(paints.length > 20, 'the reply streamed in many repaints (' + paints.length + ')');
  const closeAt = reply2.indexOf('```', reply2.indexOf('```') + 3);
  let sawOpen = false, sawDone = false;
  for (const p of paints) {
    const open = (p.match(/<pre><code/g) || []).length > (p.match(/<div class="code-block">/g) || []).length;
    if (open) { sawOpen = true; assert.ok(!p.includes('data-code-act'), 'a block still streaming has no tools'); }
    if (p.includes('data-code-act="preview"')) sawDone = true;
  }
  assert.ok(sawOpen, 'some repaints caught the block mid-stream');
  assert.ok(sawDone, 'Preview appeared once the block finished');
  assert.ok(closeAt > 0);
  assert.deepStrictEqual(blocks(html), [{ preview: true, copy: true }], 'the finished snake reply has Preview and Copy');

  // 3. A reply that ends inside an unclosed fence is finished, so it gets its tools.
  html = await chat('```html\n<!doctype html><p>cut off', 5);
  assert.ok(paints.slice(0, -1).every((p) => !p.includes('data-code-act')), 'no tools while streaming');
  assert.deepStrictEqual(blocks(html), [{ preview: true, copy: true }], 'the stream ending finishes the block');

  // 4. Preview: a sandboxed frame with the CSP after the doctype, and no request sent.
  await chat(reply2);
  const before = requests.length;
  const code = await clickTool('preview');
  assert.strictEqual(code, SNAKE, 'Preview runs the block text exactly');
  assert.ok($('preview-dialog').open, 'the preview dialog opens');
  let f = frame();
  assert.ok(f, 'an iframe is created');
  assert.strictEqual(f.attrs.sandbox, 'allow-scripts', 'sandbox is allow-scripts only (opaque origin)');
  assert.ok(!/allow-same-origin|allow-top-navigation|allow-popups|allow-forms/.test(f.attrs.sandbox));
  assert.ok(f.srcdoc.startsWith('<!doctype html>\n<meta http-equiv="Content-Security-Policy"') || f.srcdoc.startsWith('<!doctype html><meta http-equiv="Content-Security-Policy"'), 'the CSP comes straight after the doctype');
  assert.ok(f.srcdoc.includes("content=\"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:\""), 'the CSP blocks the network');
  assert.ok(f.srcdoc.endsWith(SNAKE.slice(SNAKE.indexOf('>') + 1)), 'the page follows unchanged');
  assert.strictEqual(requests.length, before, 'previewing sends no request');

  // A page with no doctype gets the CSP first.
  await chat(fence('html', '<p>no doctype</p>'));
  await clickTool('preview');
  assert.ok(frame().srcdoc.startsWith('<meta http-equiv="Content-Security-Policy"'), 'no doctype: CSP first');

  // 5. Reload makes a fresh frame; a repaint of the reply leaves the open preview alone; Close frees it.
  await chat(reply2);
  await clickTool('preview');
  f = frame();
  $('preview-reload').onclick();
  assert.notStrictEqual(frame(), f, 'Reload replaces the frame');
  assert.strictEqual($('preview-frame').children.length, 1, 'one frame at a time');
  const live = frame();
  paintAgain();
  assert.strictEqual(frame(), live, 'a repaint of the reply does not touch the open preview');
  $('preview-close').onclick();
  assert.ok(!$('preview-dialog').open, 'Close closes the dialog');
  assert.strictEqual($('preview-frame').innerHTML, '', 'Close frees the frame');
  assert.strictEqual($('preview-frame').children.length, 0);

  // 6. Copy copies the block text.
  await chat(fence('python', 'print(1 < 2)'));
  await clickTool('copy');
  assert.strictEqual(copied, 'print(1 < 2)', 'Copy copies the unescaped code');

  console.log('html_preview_test: ok');
})().catch((e) => { console.error(e); process.exit(1); });

function paintAgain() {
  // The chat output is rebuilt from scratch, as a streamed repaint does.
  const o = document.getElementById('chat-output');
  o.innerHTML = o.innerHTML;
}
