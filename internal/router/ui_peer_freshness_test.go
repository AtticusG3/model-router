package router

import "testing"

// Peer rows and the router-down state rendered by the real embedded UI script
// under node: peers_fresh decides fresh or stale, a failed status poll keeps the
// last snapshot greyed out and says so on the message line, and recovery says so too.
func TestEmbeddedUIPeerFreshnessAndRouterDown(t *testing.T) {
	runUIScript(t, "peer_freshness_test.js")
}

// The 8-bit pixel field behind the UI: grid, pointer trail, decay, and no
// timers or listeners while effects are off or the tab is hidden.
func TestEmbeddedUIPixelField(t *testing.T) {
	runUIScriptFile(t, "pixel_field_test.js", uiPixelJS)
}
