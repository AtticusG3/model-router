package router

import "testing"

// Peer rows and the router-down state rendered by the real embedded UI script
// under node: peers_fresh decides fresh or stale, a failed status poll keeps the
// last snapshot greyed out and says so on the message line, and recovery says so too.
func TestEmbeddedUIPeerFreshnessAndRouterDown(t *testing.T) {
	runUIScript(t, "peer_freshness_test.js")
}
