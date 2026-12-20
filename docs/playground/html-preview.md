[Project README](../../README.md) › Preview HTML from a chat reply

# Preview HTML from a chat reply

> **Type:** How-to · **Audience:** operators and developers testing models · **Last reviewed:** 2026-12-21 · **Owner:** @kevyn

Ask a chat model for a page ("write snake in HTML") and run the answer in the Playground. You don't have to save a file first.

## Use it

1. In the Playground Chat tab, send a prompt that asks for a single HTML page.
2. When the reply finishes, each code block gets a **Copy** button. A block tagged `html` or `htm`, or an untagged block whose first line starts with `<!doctype html` or `<html`, also gets **Preview**. A block that's still streaming has no buttons.
3. Select **Preview**. The page runs in a large frame. Click into it to give it the keyboard: arrow keys and space go to the page, not the Playground.
4. **Reload** runs the page again from scratch. **Fullscreen** fills the screen with it. **Close**, or Esc when the page doesn't have focus, closes the frame and frees it.

One block makes one page. Separate `html`, `css` and `js` blocks aren't stitched together, so ask the model for one self-contained file.

## The sandbox

The preview is for code a model wrote, so it runs with no access to anything:

- **Its own origin.** The frame is `sandbox="allow-scripts"` with no same-origin flag, so the page runs in an opaque origin. It can't read the operator UI's page or its browser storage, can't use storage or cookies of its own, and can't open popups or navigate the UI.
- **No network.** Before the page's own markup, the preview adds a Content-Security-Policy: `default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; media-src data: blob:`. Inline scripts and styles run. Nothing loads from a CDN, the router or anywhere else, so a page that needs a library from the web won't work here.
- **Nothing recorded.** Previewing sends no request to the router and adds no Activity row.

There is deliberately no "open in new tab". A page opened top-level from the UI would run with the UI's origin and the operator's session.

## Check the sandbox by hand

[`sandbox_probe.html`](../../internal/router/testdata/sandbox_probe.html) tries each way out: the parent page, the UI's storage, its own storage, cookies, `fetch('/_router/status')`, an outside fetch, and an image from the router. Paste it into a chat reply in an `html` block (or have the model repeat it), preview it, and every line should read `BLOCKED`.

## See also

- [Use the mic and camera in the Playground](mic-and-camera.md): attachments for the same Chat tab.
- [Playground guides](README.md).

## Linked from

<!-- backlinks:start -->
- [Playground guides](README.md)
<!-- backlinks:end -->
