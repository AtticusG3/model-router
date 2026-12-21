/* calendar-easter-eggs · holidays.js v1.0.0
 * Date rules + priority resolver for seasonal easter eggs. No dependencies, no framework.
 * Browser: exposes window.Holidays. Node: module.exports = Holidays.
 *
 * Every date is the VISITOR'S local calendar day (and local time for `at` windows). Resolve at runtime in
 * the page, never at build time: a static page built in Sydney is opened in London.
 *
 * Priority (Kevyn's rule): override > day > week > month > filler. A single day beats a week, a week beats
 * a month. Tier comes from the span (1 day = day, 2-8 = week, 9+ = month) unless the entry sets `tier`.
 * Ties break on `rank` (lower wins, default 50), then the shorter span, then catalogue order.
 * Overlays (`kind: 'overlay'`) never compete: every active overlay applies on top of the base theme.
 */
(function (root) {
  'use strict';
  const DAY = 864e5;
  const dn = (y, m, d) => Math.round(Date.UTC(y, m - 1, d) / DAY);          // day number, DST-proof
  const fromDn = n => { const d = new Date(n * DAY); return [d.getUTCFullYear(), d.getUTCMonth() + 1, d.getUTCDate()]; };
  const wd = n => ((n + 4) % 7 + 7) % 7;                                       // 0 = Sunday (1970-01-01 was a Thursday)
  const daysIn = (y, m) => new Date(Date.UTC(y, m, 0)).getUTCDate();
  const isLeap = y => daysIn(y, 2) === 29;

  /* ---- rules: each is (year) -> [[startDn, endDn], ...] for intervals that START in that year ---- */
  const R = {
    fixed: (m, d) => y => (d <= daysIn(y, m) ? [[dn(y, m, d), dn(y, m, d)]] : []),
    span: (m1, d1, m2, d2) => y => { const s = dn(y, m1, d1); let e = dn(y, m2, d2); if (e < s) e = dn(y + 1, m2, d2); return [[s, e]]; },
    month: m => y => [[dn(y, m, 1), dn(y, m, daysIn(y, m))]],
    /* nth weekday of a month: n = 1..5, or -1 = last. weekday 0 = Sunday */
    nth: (m, weekday, n) => y => {
      if (n > 0) { const first = dn(y, m, 1), d = first + ((weekday - wd(first) + 7) % 7) + 7 * (n - 1);
        return fromDn(d)[1] === m ? [[d, d]] : []; }
      const last = dn(y, m, daysIn(y, m)), d = last - ((wd(last) - weekday + 7) % 7) - 7 * (-n - 1);
      return [[d, d]];
    },
    dayOfYear: n => y => { const d = dn(y, 1, 1) + n - 1; return fromDn(d)[0] === y ? [[d, d]] : []; },
    leapDay: () => y => (isLeap(y) ? [[dn(y, 2, 29), dn(y, 2, 29)]] : []),
    /* every month where day `dom` falls on `weekday` (Friday the 13th = everyMonth(13, 5)) */
    everyMonth: (dom, weekday) => y => { const out = []; for (let m = 1; m <= 12; m++) { const d = dn(y, m, dom); if (wd(d) === weekday) out.push([d, d]); } return out; },
    /* Western Easter (anonymous Gregorian algorithm), offsets in days from Easter Sunday */
    easter: (from, to) => y => { const e = easterDn(y); return [[e + from, e + (to == null ? from : to)]]; },
    /* published dates for moving feasts: { 2027: '02-06', ... }; silent outside the table (see tableEnd) */
    table: (dates, before, after) => {
      const f = y => { const v = dates[y]; if (!v) return []; const [m, d] = v.split('-').map(Number); const s = dn(y, m, d); return [[s - (before || 0), s + (after || 0)]]; };
      f.tableEnd = Math.max(...Object.keys(dates).map(Number)); return f;
    },
    /* published dates where known, otherwise a computed rule (organiser-picked days that usually follow a pattern) */
    tableOr: (dates, fallback) => y => (dates[y] ? R.table(dates)(y) : fallback(y)),
    /* shift another rule's interval: weekEnding = shift(nth(6,0,3), -6, 0) -> Monday..third Sunday */
    shift: (rule, startBy, endBy) => y => rule(y).map(([s, e]) => [s + startBy, e + endBy]),
  };
  function easterDn(y) {
    const a = y % 19, b = Math.floor(y / 100), c = y % 100, d = Math.floor(b / 4), e = b % 4, f = Math.floor((b + 8) / 25),
      g = Math.floor((b - f + 1) / 3), h = (19 * a + b - d - g + 15) % 30, i = Math.floor(c / 4), k = c % 4,
      l = (32 + 2 * e + 2 * i - h - k) % 7, m = Math.floor((a + 11 * h + 22 * l) / 451), n = h + l - 7 * m + 114;
    return dn(y, Math.floor(n / 31), n % 31 + 1);
  }

  const TIER = { override: 0, day: 1, week: 2, month: 3, filler: 4 };
  function tierOf(h, span) { return h.tier || (span === 1 ? 'day' : span <= 8 ? 'week' : 'month'); }

  /* all entries active at `date` (a Date, read in local time), sorted by priority */
  function active(date, catalogue) {
    const y = date.getFullYear(), today = dn(y, date.getMonth() + 1, date.getDate()), mins = date.getHours() * 60 + date.getMinutes();
    const out = [];
    catalogue.forEach((h, order) => {
      for (const yy of [y - 1, y]) for (const [s, e] of h.rule(yy)) {
        if (today < s || today > e) continue;
        if (h.at) { const st = h.at.h * 60 + (h.at.m || 0); if (mins < st || mins >= st + (h.at.mins || 1)) continue; }
        const span = e - s + 1, tier = tierOf(h, span);
        out.push(Object.assign({}, h, { start: fromDn(s), end: fromDn(e), span, tier, dayOf: today - s + 1, order }));
      }
    });
    return out.sort((a, b) => TIER[a.tier] - TIER[b.tier] || (a.rank ?? 50) - (b.rank ?? 50) || a.span - b.span || a.order - b.order);
  }

  /* { base, overlays, active } for a date. opts.force = id or 'off' (preview); opts.overlays = false drops them */
  function resolve(date, catalogue, opts) {
    opts = opts || {};
    const act = active(date, catalogue);
    let base = act.find(h => h.kind !== 'overlay') || null;
    if (opts.force === 'off') base = null;
    else if (opts.force) {
      const h = catalogue.find(x => x.id === opts.force);
      if (h && h.kind !== 'overlay') base = Object.assign({}, h, { forced: true, dayOf: 1, tier: h.tier || 'day', span: 1 });
    }
    let overlays = opts.overlays === false ? [] : act.filter(h => h.kind === 'overlay');
    if (opts.force) {   // previewing a theme: show only overlays explicitly asked for
      const want = (opts.withOverlays || []);
      overlays = want.map(id => catalogue.find(x => x.id === id && x.kind === 'overlay')).filter(Boolean)
        .map(h => Object.assign({}, h, { forced: true, dayOf: opts.dayOf || 15, span: 30 }));
    }
    return { base, overlays, active: act, date };
  }

  /* preview from a query string: ?theme=<id>|off  &theme_date=YYYY-MM-DD[THH:MM]  &theme_overlay=id,id */
  function fromQuery(search, names) {
    names = Object.assign({ theme: 'theme', date: 'theme_date', overlay: 'theme_overlay' }, names || {});
    const q = new URLSearchParams(search || '');
    const out = { force: q.get(names.theme) || null, date: null, withOverlays: (q.get(names.overlay) || '').split(',').filter(Boolean) };
    const d = q.get(names.date);
    if (d && /^\d{4}-\d{2}-\d{2}(T\d{2}:\d{2})?$/.test(d)) { const [Y, M, D] = d.slice(0, 10).split('-').map(Number), hh = d.length > 10 ? +d.slice(11, 13) : 12, mm = d.length > 10 ? +d.slice(14, 16) : 0; out.date = new Date(Y, M - 1, D, hh, mm); }
    return out;
  }

  /* first day of each entry in [from, from+days): for docs, tests and "what's next" panels */
  function upcoming(catalogue, from, days) {
    const out = [], y = from.getFullYear(), start = dn(y, from.getMonth() + 1, from.getDate()), end = start + days;
    catalogue.forEach(h => { for (const yy of [y - 1, y, y + 1]) for (const [s, e] of h.rule(yy)) if (e >= start && s < end) out.push({ id: h.id, name: h.name, start: fromDn(s), end: fromDn(e) }); });
    return out.sort((a, b) => dn(...a.start) - dn(...b.start));
  }

  /* entries whose published-date table ends before `year`: renew them before they go quiet */
  function expiring(catalogue, year) { return catalogue.filter(h => h.rule.tableEnd && h.rule.tableEnd < year).map(h => ({ id: h.id, tableEnd: h.rule.tableEnd })); }

  /* ---- the Australian catalogue (Kevyn's list, Dec 2026). Tone: playful = anything goes; gentle = calm,
     no catastrophes; solemn = still and quiet, no jokes, no events. ---- */
  const LUNAR = { 2026: '02-17', 2027: '02-06', 2028: '01-26', 2029: '02-13', 2030: '02-03', 2031: '01-23', 2032: '02-11',
    2033: '01-31', 2034: '02-19', 2035: '02-08', 2036: '01-28', 2037: '02-15' };   // Wikipedia, Chinese New Year, fetched 2026-12-21
  const AU = [
    // overrides: beat everything
    { id: 'anzac', name: 'Anzac Day', rule: R.fixed(4, 25), tone: 'solemn', tier: 'override' },
    { id: 'remembrance-minute', name: "Remembrance Day's minute", rule: R.fixed(11, 11), at: { h: 11, m: 0, mins: 1 }, tone: 'solemn', tier: 'override', rank: 1 },
    { id: 'driftmas', name: 'Driftmas', rule: R.span(9, 23, 9, 27), tone: 'playful', tier: 'override', personal: 'kevyn' },
    // single days (rank: memorial, awareness, family, fun)
    { id: 'remembrance', name: 'Remembrance Day', rule: R.fixed(11, 11), tone: 'gentle', rank: 10 },
    { id: 'ruok', name: 'R U OK? Day', rule: R.nth(9, 4, 2), tone: 'gentle', rank: 20 },
    { id: 'mental-health', name: 'World Mental Health Day', rule: R.fixed(10, 10), tone: 'gentle', rank: 20 },
    { id: 'mens-day', name: "International Men's Day", rule: R.fixed(11, 19), tone: 'gentle', rank: 20 },
    { id: 'disability', name: 'International Day of People with Disability', rule: R.fixed(12, 3), tone: 'gentle', rank: 20 },
    { id: 'kindness', name: 'World Kindness Day', rule: R.fixed(11, 13), tone: 'gentle', rank: 25 },
    { id: 'womens-day', name: "International Women's Day", rule: R.fixed(3, 8), tone: 'playful', rank: 25 },
    { id: 'australia', name: 'Australia Day', rule: R.fixed(1, 26), tone: 'playful', rank: 30 },
    { id: 'mothers', name: "Mother's Day", rule: R.nth(5, 0, 2), tone: 'gentle', rank: 30 },
    { id: 'fathers', name: "Father's Day", rule: R.nth(9, 0, 1), tone: 'gentle', rank: 30 },
    { id: 'grandparents', name: 'Grandparents Day', rule: R.nth(10, 0, -1), tone: 'gentle', rank: 30 },
    { id: 'melbourne-cup', name: 'Melbourne Cup', rule: R.nth(11, 2, 1), tone: 'playful', rank: 40 },
    { id: 'earth-hour', name: 'Earth Hour', rule: R.tableOr({ 2023: '03-25', 2025: '03-22', 2026: '03-28' }, R.nth(3, 6, -1)), tone: 'gentle', rank: 40 },   // WWF picks it; usually the last Saturday, but 2025 was 22 Mar
    { id: 'valentine', name: "Valentine's Day", rule: R.fixed(2, 14), tone: 'playful', rank: 45 },
    { id: 'stpatrick', name: "St Patrick's Day", rule: R.fixed(3, 17), tone: 'playful', rank: 45 },
    { id: 'aprilfools', name: 'April Fools', rule: R.fixed(4, 1), tone: 'playful', rank: 45 },
    { id: 'pi', name: 'Pi Day', rule: R.fixed(3, 14), tone: 'playful', rank: 50 },
    { id: 'may4', name: 'May the 4th', rule: R.fixed(5, 4), tone: 'playful', rank: 50 },
    { id: 'towel', name: 'Towel Day', rule: R.fixed(5, 25), tone: 'playful', rank: 50 },
    { id: 'programmers', name: "Programmers' Day", rule: R.dayOfYear(256), tone: 'playful', rank: 50 },
    { id: 'pirate', name: 'Talk Like a Pirate Day', rule: R.fixed(9, 19), tone: 'playful', rank: 50 },
    { id: 'leapday', name: 'Leap Day', rule: R.leapDay(), tone: 'playful', rank: 50 },
    // weeks
    { id: 'newyear', name: 'New Year', rule: R.span(12, 31, 1, 1), tone: 'playful' },
    { id: 'halloween', name: 'Halloween', rule: R.span(10, 25, 10, 31), tone: 'playful' },
    { id: 'easter', name: 'Easter', rule: R.easter(-2, 1), tone: 'playful' },
    { id: 'lunar', name: 'Lunar New Year', rule: R.table(LUNAR, 1, 1), tone: 'playful' },
    { id: 'mens-health-week', name: "Men's Health Week", rule: R.shift(R.nth(6, 0, 3), -6, 0), tone: 'gentle' },
    // months
    { id: 'christmas', name: 'Christmas', rule: R.span(12, 18, 12, 30), tone: 'playful' },
    // filler: only when no named holiday is active
    { id: 'friday13', name: 'Friday the 13th', rule: R.everyMonth(13, 5), tone: 'playful', tier: 'filler' },
    // overlays: stack on whatever base is active
    { id: 'movember', name: 'Movember', rule: R.month(11), kind: 'overlay', tone: 'playful' },
    { id: 'suicide-prevention', name: 'World Suicide Prevention Day', rule: R.fixed(9, 10), kind: 'overlay', tone: 'gentle' },
  ];

  const Holidays = { VERSION: '1.0.0', rules: R, easterDn, dn, fromDn, weekday: wd, active, resolve, fromQuery, upcoming, expiring, catalogues: { au: AU } };
  if (typeof module === 'object' && module.exports) module.exports = Holidays; else root.Holidays = Holidays;
})(typeof window !== 'undefined' ? window : this);
