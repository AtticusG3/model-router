package router

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Calendar easter eggs (ui/eggs.js on the calendar-easter-eggs skill's ui/holidays.js).
// Decoration only: no network, no storage, nothing on /v1, and the engine stays the skill's copy.

// The page carries both scripts, before app.js, and wires them to the status poll and chat stream.
func TestEmbeddedUIEggs(t *testing.T) {
	iHol := strings.Index(webUIHTML, "window.Holidays")
	iEggs := strings.Index(webUIHTML, "window.MREggs=")
	iApp := strings.Index(webUIHTML, "window.refresh=async function")
	if iHol < 0 || iEggs < 0 || iApp < 0 || !(iHol < iEggs && iEggs < iApp) {
		t.Fatalf("holidays.js, eggs.js and app.js must be embedded in that order (got %d, %d, %d)", iHol, iEggs, iApp)
	}
	for _, want := range []string{
		"window.MREggs.onStatus(status)", // GPU rooms follow the existing status poll
		"window.MREggs.onChatStart()", "window.MREggs.onChatToken(out)",
		"window.MREggs.start({motion:", // same motion rule as the pixel field
		`id="gpu-cards"`, `class="brand-sub"`, `id="chat-prompt"`, `rel="icon"`,
	} {
		if !strings.Contains(webUIHTML, want) {
			t.Errorf("embedded UI missing %q", want)
		}
	}
}

// Each GPU table row is its room: app.js tags the row, marks it room-on when the room shows, and gives
// it a real button (aria-expanded) that collapses it back to plain text. Checked in app.js itself, since
// eggs.js names the same selectors when it lays the canvas over the row.
func TestGPURowsAreRooms(t *testing.T) {
	for _, want := range []string{`<tr data-gpu="`, `' class="room-on"'`, `class="room-toggle"`, `aria-expanded="`, "window.MREggs.toggleRoom(", "window.MREggs.roomMode()"} {
		if !strings.Contains(uiAppJS, want) {
			t.Errorf("app.js GPU rows missing %q", want)
		}
	}
	for _, want := range []string{`tr.room-on>td{height:`, `color:transparent`, `.egg-layer{position:absolute`} {
		if !strings.Contains(uiCSS, want) {
			t.Errorf("style.css missing %q (row takes the room's height, text stays in the DOM)", want)
		}
	}
}

// The eggs never fetch, never store and never touch the API surface.
func TestEggsAreDecorationOnly(t *testing.T) {
	for _, gone := range []string{"fetch(", "XMLHttpRequest", "localStorage", "sessionStorage", "indexedDB", "document.cookie", "/v1/", "/_router/"} {
		if strings.Contains(uiEggsJS, gone) {
			t.Errorf("eggs.js contains %q; it must only read the status object app.js hands it", gone)
		}
	}
	for _, gone := range []string{"fetch(", "localStorage", "document.cookie"} {
		if strings.Contains(uiHolidaysJS, gone) {
			t.Errorf("holidays.js contains %q", gone)
		}
	}
	for _, want := range []string{`aria-hidden`, `pointer-events:none`} {
		if !strings.Contains(uiEggsJS+uiCSS, want) {
			t.Errorf("easter eggs must be decoration only: missing %q", want)
		}
	}
}

// ui/holidays.js is the calendar-easter-eggs skill's engine, unchanged. When the skill is installed
// (Hermes hosts), the copies must match byte for byte; anywhere else this part skips.
func TestHolidaysMatchesSkill(t *testing.T) {
	home, _ := os.UserHomeDir()
	skill := filepath.Join(home, ".hermes", "skills", "creative", "calendar-easter-eggs", "scripts", "holidays.js")
	b, err := os.ReadFile(skill)
	if err != nil {
		t.Skip("calendar-easter-eggs skill not installed here")
	}
	if strings.TrimSpace(string(b)) != strings.TrimSpace(uiHolidaysJS) {
		t.Fatal("ui/holidays.js drifted from the calendar-easter-eggs skill: copy the skill's scripts/holidays.js over it")
	}
}

// The embedded engine passes the skill's calendar tests (Easter, moving dates, every priority
// collision Kevyn decided, overlays, preview parsing, table expiry).
func TestHolidaysCalendar(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the calendar is exercised in the browser")
	}
	dir := t.TempDir()
	eng := filepath.Join(dir, "holidays.js")
	if err := os.WriteFile(eng, []byte(uiHolidaysJS), 0o600); err != nil {
		t.Fatal(err)
	}
	out, runErr := exec.Command(node, filepath.Join("testdata", "test_holidays.mjs"), eng).CombinedOutput()
	if runErr != nil || !strings.Contains(string(out), " 0 failed") {
		t.Fatalf("calendar tests failed: %v\n%s", runErr, out)
	}
}

// Every theme the calendar can pick resolves to a look, the tone rules hold in code, and the
// touches land on the page: favicon, placeholder, subtitle, spinner class. Runs eggs.js under node
// with a tiny DOM stub at fixed dates.
func TestEggsThemesAndTone(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed; the eggs are exercised in the browser")
	}
	harness := `
const els={};
function el(id){return els[id]||(els[id]={id,attrs:{},textContent:'',setAttribute(k,v){this.attrs[k]=String(v)},getAttribute(k){return this.attrs[k]??null},removeAttribute(k){delete this.attrs[k]}})}
el('icon').attrs.href='data:default'; el('chat-prompt'); el('sub').textContent='control room';
const html={attrs:{},classes:new Set(),style:{p:{},setProperty(k,v){this.p[k]=v},removeProperty(k){delete this.p[k]}},
  setAttribute(k,v){this.attrs[k]=v},getAttribute(k){return this.attrs[k]??null},classList:{toggle(c,on){on?html.classes.add(c):html.classes.delete(c)},contains(c){return html.classes.has(c)}}};
globalThis.window=globalThis; globalThis.addEventListener=()=>{};
globalThis.document={documentElement:html,hidden:false,getElementById:id=>id==='chat-prompt'?el('chat-prompt'):null,
  querySelector:s=>s==='link[rel=icon]'?el('icon'):s==='.brand-sub'?el('sub'):null,addEventListener(){}};
globalThis.getComputedStyle=()=>({getPropertyValue:()=>''});
globalThis.requestAnimationFrame=()=>0; globalThis.performance={now:()=>0};
const fs=require('fs');
const HOL=fs.readFileSync(process.argv[2],'utf8'), EGGS=fs.readFileSync(process.argv[3],'utf8');
function load(search){
  globalThis.location={search};
  for(const k of Object.keys(els)) delete els[k]; el('icon').attrs.href='data:default'; el('chat-prompt'); el('sub').textContent='control room';
  html.attrs={}; html.classes=new Set(); html.style.p={};
  (0,eval)(HOL); (0,eval)(EGGS); window.MREggs.start({motion:()=>false}); return window.MREggs;
}
let bad=0; const fail=m=>{bad++;console.error('FAIL',m)};
// every catalogue id the calendar can pick has a look (no silent fallback to plain)
const E0=load('');
for(const h of window.Holidays.catalogues.au) if(h.kind!=='overlay'&&!E0.themes.includes(h.id)) fail('no look for calendar id '+h.id);
// dates -> themes and overlays
const cases=[['2027-01-26','australia',[]],['2027-04-25','anzac',[]],['2026-09-25','driftmas',[]],['2026-11-03','melbourne-cup',['movember']],
  ['2026-11-11T11:00','remembrance-minute',['movember']],['2026-11-11T14:00','remembrance',['movember']],['2026-09-10','ruok',['suicide-prevention']],['2026-06-03','plain',[]]];
for(const [d,th,ov] of cases){const E=load('?egg_date='+d); const s=E.state();
  if(s.theme!==th) fail(d+' theme '+s.theme+' want '+th); if(JSON.stringify(s.overlays)!==JSON.stringify(ov)) fail(d+' overlays '+s.overlays);}
// tone rules, enforced in code: a theme that asks for slapstick or vignettes still gets none on a
// gentle or solemn day. Each tone is overridden with a greedy theme so the guard itself is under test.
for(const id of ['anzac','remembrance-minute']){window.__MREGGS_TEST_THEMES={[id]:{tone:'solemn',vig:{ruok:1,bug:1,race:1}}};
  const E=load('?egg='+id); if(E.vignettes.length) fail(id+' (solemn) kept vignettes '+E.vignettes); if(E.state().tone!=='solemn') fail(id+' not solemn')}
for(const id of ['ruok','mental-health','mothers','fathers','grandparents','mens-health-week','mens-day','disability','earth-hour']){
  window.__MREGGS_TEST_THEMES={[id]:{tone:'gentle',vig:{bug:1,backwards:1,flicker:1,water:1}}};
  const E=load('?egg='+id); for(const k of ['bug','backwards','flicker']) if(E.vignettes.includes(k)) fail(id+' (gentle) kept '+k);
  if(!E.vignettes.includes('water')) fail(id+' lost its gentle vignette')}
delete window.__MREGGS_TEST_THEMES;
// and the real catalogue: every gentle or solemn theme is marked so
for(const id of ['ruok','mental-health','mothers','fathers','grandparents','mens-health-week','mens-day','disability','earth-hour','remembrance']){const E=load('?egg='+id); if(E.state().tone!=='gentle') fail(id+' should be gentle, is '+E.state().tone)}
// touches on a holiday, and back to defaults on a plain day
let E=load('?egg=driftmas');
if(!el('icon').attrs.href.startsWith('data:image/svg+xml')) fail('driftmas favicon not set');
if(el('chat-prompt').attrs.placeholder!=='Ask anything. Send it.') fail('driftmas placeholder '+el('chat-prompt').attrs.placeholder);
if(el('sub').textContent!=='control room · Happy Driftmas') fail('driftmas subtitle '+el('sub').textContent);
if(!html.classes.has('egg-spin')||html.attrs['data-egg']!=='driftmas') fail('driftmas spinner class / data-egg');
E=load('?egg=off');
if(el('icon').attrs.href!=='data:default'||el('sub').textContent!=='control room'||html.classes.has('egg-spin')) fail('plain day changed the page');
if('placeholder' in el('chat-prompt').attrs) fail('plain day set a placeholder');
// Movember overlay on a November theme
E=load('?egg_date=2026-11-28'); if(!E.state().overlays.includes('movember')||!E.vignettes.includes('strut')) fail('movember strut missing');
// row rooms: on by default on a wide screen, the toggle flips one row only, phones and forced colours keep the plain table
globalThis.matchMedia=q=>({matches:false});
E=load('?egg=off');
if(!E.roomMode()) fail('rooms off on a wide screen');
if(!E.roomOpen(0)||!E.roomOpen(1)) fail('rooms not open by default');
if(E.toggleRoom(1)!==false||E.roomOpen(1)||!E.roomOpen(0)) fail('toggle did not collapse just GPU 1');
if(E.toggleRoom(1)!==true||!E.roomOpen(1)) fail('toggle did not reopen GPU 1');
globalThis.matchMedia=q=>({matches:q.includes('max-width')}); if(E.roomMode()) fail('rooms on a phone');
globalThis.matchMedia=q=>({matches:q.includes('forced-colors')}); if(E.roomMode()) fail('rooms in forced-colours mode');
globalThis.matchMedia=q=>({matches:false});
// the pixel font covers printable ASCII
if(E.glyphs!==95) fail('pixel font has '+E.glyphs+' glyphs, want 95');
// confetti: armed only on playful holidays, once per day
E=load('?egg=australia'); E.onChatStart(); /* no DOM canvas in node: onChatToken returns early with motion off */
if(bad) process.exit(1); console.log('ok');
`
	dir := t.TempDir()
	h := filepath.Join(dir, "h.js")
	e := filepath.Join(dir, "e.js")
	s := filepath.Join(dir, "run.js")
	for p, c := range map[string]string{h: uiHolidaysJS, e: uiEggsJS, s: harness} {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, runErr := exec.Command(node, s, h, e).CombinedOutput()
	if runErr != nil {
		t.Fatalf("eggs harness failed: %v\n%s", runErr, out)
	}
}
