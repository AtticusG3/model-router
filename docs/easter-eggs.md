[Project README](../README.md) › Calendar easter eggs

# Calendar easter eggs

> **Type:** Reference · **Audience:** operators and developers · **Last reviewed:** 2026-12-22 · **Owner:** @kevyn

The operator UI changes a little on special days: the GPU capacity section grows tiny pixel rooms where workers come and go with the models, and a few small touches change with the calendar. It's decoration only. Nothing is fetched or stored, nothing on `/v1` changes, and nothing is shown that isn't already on the page.

## What you see

**GPU rooms.** Each row of the GPU capacity table is a small pixel room, driven by the same `/_router/status` poll the table uses. The room is the row: it spans the row's full width, the row grows to the room's height, and the row's own values are painted on the wall in pixel type, each under its column:

| Column | On the wall |
|---|---|
| GPU | the card's name in a picture frame |
| Used | the VRAM gauge, with a paper tag for the percentage |
| Free | poster paper, taped at the corners |
| Total | an engraved metal plaque |
| If idle evicted | spray-paint graffiti (a plaque on Anzac Day and during Remembrance Day's minute) |
| Models | a whiteboard over the desks, one line per model with `in flight/slots` |

All the numbers share one unit: MB when they fit their columns, otherwise GB.

What happens in the room:

- A model starting on a card: a worker walks in carrying a crate and sets up at a desk under the whiteboard.
- A model serving: the worker types, faster as `in_flight` rises; the screen flickers while requests run.
- A model unloaded or evicted: the worker packs the crate and leaves.

The wider the row, the more furniture: a plant, a server rack, a window, a filing cabinet, a clock showing your time, a water cooler, a bookshelf, a lamp and a bin, spread over the floor.

Each row has a small toggle in its corner. It collapses that row back to the plain text row and hides its room, until you open it again or reload the page. Nothing is saved. The table text stays in the page under the room, so screen readers and copy-and-paste still get the plain values.

Every 45 to 105 seconds a short scene may play, chosen by the day: a bunny hops through at Easter, a horse races across on Melbourne Cup day, on R U OK? Day a worker sits slumped until another comes and sits with it.

**Small touches** on a holiday: the browser tab icon, the "Loading…" spinner glyph, the Chat playground placeholder, a line after "control room" in the sidebar, and one small confetti burst on the first streamed chat token of the day (playful days only).

The pixel type is the public-domain X11 misc-fixed 5x7 font, with V, G, M, N, W and K redrawn to use the full 5-pixel width so V and U, and G and 6, don't look alike.

## Which day it is

The calendar runs in your browser from your computer's date and time, not the node's: a page served from buster and opened in London follows London. The rules are the `calendar-easter-eggs` skill's engine (`internal/router/ui/holidays.js`, embedded unchanged), with Australian dates:

- A single day beats a week, and a week beats a month.
- Anzac Day, Remembrance Day's minute (11:00 to 11:01 local) and Driftmas (23 to 27 September) beat everything.
- Movember stacks on whatever else is on: the workers' moustaches grow through November. World Suicide Prevention Day adds one small yellow light.

The full list of days is in the skill's catalogue. Moving dates that need a published table (Lunar New Year) run to 2037.

**Tone.** Playful days get everything. Family, awareness and mental-health days are gentle: no slapstick (no bugs, no backwards day, no flicker) and no confetti. Anzac Day and Remembrance Day's minute are solemn: the rooms are still, the workers stop, and nothing plays. These rules are enforced in code, not per theme.

## Motion and accessibility

The rooms follow the pixel field's rule. In Green they move only with FX on; in Light and Dark they move unless the computer asks for reduced motion. With motion off they draw one still frame. They pause when the tab is hidden, are `aria-hidden` with no pointer events (only the row toggle takes clicks), and on narrow screens and in forced-colours mode the plain table shows instead.

## Preview a day

Add to the UI URL:

| Parameter | Example | Does |
|---|---|---|
| `egg` | `/ui/?egg=driftmas` | Shows that day's theme (`off` for none) |
| `egg_date` | `/ui/?egg_date=2026-11-11T11:00` | Pretends it's that date and local time |
| `egg_overlay` | `/ui/?egg=pi&egg_overlay=movember` | Adds an overlay while previewing a theme |
| `egg_event` | `/ui/?egg=easter&egg_event=bunny` | Plays that scene about every 8 seconds |

For tests, `window.MREggs` has `state()`, `sim(seconds)` (fast-forward) and `event(name)`.

## Tests

`internal/router/ui_eggs_test.go`:

- the scripts are embedded before `app.js` and hooked to the status poll and the chat stream;
- the GPU rows are the rooms: `app.js` tags each row, marks it while its room shows, and gives it a toggle button with `aria-expanded`; the row takes the room's height and keeps its text in the page;
- `eggs.js` never fetches, stores or names an API route;
- `ui/holidays.js` matches the skill's copy byte for byte (skips where the skill isn't installed);
- the engine passes the skill's calendar tests (`testdata/test_holidays.mjs`, needs `node`);
- under `node`, the row toggle collapses only its own row, phones and forced-colours mode keep the plain table, the pixel font covers printable ASCII, every calendar day has a look, sample dates pick the right theme and overlays, the gentle and solemn rules hold even for a theme that asks for more, and the touches land on the page and come off again on a plain day.

## See also

- [Docs home](README.md)
- Hermes skill `calendar-easter-eggs`: the engine, the catalogue and the build rules.

## Linked from

<!-- backlinks:start -->
- [Changelog](../CHANGELOG.md)
- [model-router docs](README.md)
<!-- backlinks:end -->
