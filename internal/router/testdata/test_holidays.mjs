// Tests for holidays.js. Run: node test_holidays.mjs [path/to/holidays.js]
// Dates are checked against published sources (AU government / campaign sites, Wikipedia) for 2025-2029.
import { createRequire } from 'module';
import path from 'path';
const require = createRequire(import.meta.url);
const H = require(path.resolve(process.argv[2] || new URL('./holidays.js', import.meta.url).pathname));
const AU = H.catalogues.au;
let pass = 0, fail = 0;
const eq = (name, got, want) => { const g = JSON.stringify(got), w = JSON.stringify(want);
  if (g === w) pass++; else { fail++; console.log(`FAIL ${name}\n  got  ${g}\n  want ${w}`); } };
const at = (s, hh = 12, mm = 0) => { const [y, m, d] = s.split('-').map(Number); return new Date(y, m - 1, d, hh, mm); };
const base = (s, hh, mm) => (H.resolve(at(s, hh, mm), AU).base || {}).id || null;
const ovl = s => H.resolve(at(s), AU).overlays.map(o => o.id);
const first = (id, y) => { const h = AU.find(x => x.id === id); const iv = h.rule(y)[0]; return iv ? [H.fromDn(iv[0]), H.fromDn(iv[1])].map(a => a.map(n => String(n).padStart(2, '0')).join('-')) : null; };

// Easter (Western): known dates
for (const [y, md] of [[2011, '04-24'], [2024, '03-31'], [2025, '04-20'], [2026, '04-05'], [2027, '03-28'], [2028, '04-16'], [2029, '04-01'], [2038, '04-25']])
  eq(`easter ${y}`, H.fromDn(H.easterDn(y)).slice(1).map(n => String(n).padStart(2, '0')).join('-'), md);

// moving dates
eq("mother's day 2026 (2nd Sun May)", first('mothers', 2026), ['2026-05-10', '2026-05-10']);
eq("father's day 2026 (1st Sun Sep, AU)", first('fathers', 2026), ['2026-09-06', '2026-09-06']);
eq('grandparents day 2026 (last Sun Oct)', first('grandparents', 2026), ['2026-10-25', '2026-10-25']);
eq('grandparents day 2024', first('grandparents', 2024), ['2024-10-27', '2024-10-27']);
eq('melbourne cup 2026 (1st Tue Nov)', first('melbourne-cup', 2026), ['2026-11-03', '2026-11-03']);
eq('earth hour 2026 (last Sat Mar)', first('earth-hour', 2026), ['2026-03-28', '2026-03-28']);
eq('earth hour 2025 (WWF picked 22 Mar, not the last Sat)', first('earth-hour', 2025), ['2025-03-22', '2025-03-22']);
eq('earth hour 2027 falls back to last Sat', first('earth-hour', 2027), ['2027-03-27', '2027-03-27']);
eq('r u ok 2026 (2nd Thu Sep)', first('ruok', 2026), ['2026-09-10', '2026-09-10']);
eq("men's health week 2026", first('mens-health-week', 2026), ['2026-06-15', '2026-06-21']);
eq("men's health week 2025", first('mens-health-week', 2025), ['2025-06-09', '2025-06-15']);
eq("programmers' day 2026 (day 256)", first('programmers', 2026), ['2026-09-13', '2026-09-13']);
eq("programmers' day 2028 (leap year)", first('programmers', 2028), ['2028-09-12', '2028-09-12']);
eq('leap day 2028', first('leapday', 2028), ['2028-02-29', '2028-02-29']);
eq('no leap day 2027', first('leapday', 2027), null);
eq('lunar new year 2027 (eve to day 2)', first('lunar', 2027), ['2027-02-05', '2027-02-07']);
eq('easter 2027 (Good Fri to Easter Mon)', first('easter', 2027), ['2027-03-26', '2027-03-29']);
eq('new year spans the year end', first('newyear', 2026), ['2026-12-31', '2027-01-01']);

// priority: override > day > week > month > filler
eq('plain day', base('2026-06-03'), null);
eq('christmas', base('2026-12-24'), 'christmas');
eq('new year beats christmas on 31 Dec', base('2026-12-31'), 'newyear');
eq('new year continues on 1 Jan', base('2027-01-01'), 'newyear');
eq('grandparents (day) beats halloween (week)', base('2026-10-25'), 'grandparents');
eq('halloween either side', [base('2026-10-24'), base('2026-10-26')], [null, 'halloween']);
eq('australia day beats lunar new year (2028)', base('2028-01-26'), 'australia');
eq('lunar new year the next day (2028)', base('2028-01-27'), 'lunar');
eq('april fools beats easter (2029)', base('2029-04-01'), 'aprilfools');
eq('anzac beats easter monday (2011)', base('2011-04-25'), 'anzac');
eq('driftmas beats everything', [base('2026-09-23'), base('2026-09-27'), base('2026-09-28')], ['driftmas', 'driftmas', null]);
eq('pirate day just before driftmas', base('2026-09-19'), 'pirate');
eq("remembrance day, before the minute", base('2026-11-11', 10, 59), 'remembrance');
eq("remembrance minute 11:00", base('2026-11-11', 11, 0), 'remembrance-minute');
eq("remembrance after the minute", base('2026-11-11', 11, 1), 'remembrance');
eq('friday 13th only when nothing else: Feb 2026', base('2026-02-13'), 'friday13');
eq('kindness beats friday 13th (Nov 2026)', base('2026-11-13'), 'kindness');
eq("men's health week", base('2026-06-17'), 'mens-health-week');
eq('earth hour', base('2026-03-28'), 'earth-hour');

// overlays
eq('movember stays on at the melbourne cup', [base('2026-11-03'), ovl('2026-11-03')], ['melbourne-cup', ['movember']]);
eq('movember alone mid-month', [base('2026-11-20'), ovl('2026-11-20')], [null, ['movember']]);
eq('suicide prevention light + r u ok share 10 Sep 2026', [base('2026-09-10'), ovl('2026-09-10')], ['ruok', ['suicide-prevention']]);
eq('movember dayOf counts the month', H.resolve(at('2026-11-30'), AU).overlays[0].dayOf, 30);

// preview + expiry
const q = H.fromQuery('?theme=halloween&theme_date=2026-11-11T11:00&theme_overlay=movember');
eq('fromQuery', [q.force, q.date.getHours(), q.withOverlays], ['halloween', 11, ['movember']]);
eq('forced theme', H.resolve(at('2026-06-03'), AU, { force: 'pi' }).base.id, 'pi');
eq('forced off', H.resolve(at('2026-12-24'), AU, { force: 'off' }).base, null);
eq('forced theme drops unrequested overlays', H.resolve(at('2026-11-20'), AU, { force: 'pi' }).overlays.length, 0);
eq('lunar table expiry flagged for 2038', H.expiring(AU, 2038), [{ id: 'lunar', tableEnd: 2037 }]);
eq('no lunar past the table', base('2038-02-04'), null);

// every catalogue entry fires at least once in 2026-2029 (leap day 2028)
const seen = new Set(); for (let y = 2026; y <= 2029; y++) for (const h of AU) if (h.rule(y).length) seen.add(h.id);
eq('every entry has dates 2026-2029', AU.filter(h => !seen.has(h.id)).map(h => h.id), []);
const ids = AU.map(h => h.id); eq('ids unique', ids.length, new Set(ids).size);

console.log(`${pass} passed, ${fail} failed`); process.exit(fail ? 1 : 0);
