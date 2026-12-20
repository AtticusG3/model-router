package router

import (
	"net/http"
	"slices"
)

// noCaptureHeader tells a peer that the client of a forwarded request is on
// this node's no-capture list, so the peer keeps no bodies either. A peer
// believes it only on a request that also carries X-Model-Router-Peer.
const noCaptureHeader = "X-Model-Router-No-Capture"

// noCapture reports whether activity.no_capture matches req: it presents a
// listed key, comes from a listed source address, was proxied here by a
// listed peer, or was marked no-capture by the peer that proxied it.
func (r *Router) noCapture(req *http.Request) bool {
	cfg := r.cfg()
	nc := cfg.Activity.NoCapture
	if p := r.fromPeer(req); p != "" {
		if req.Header.Get(noCaptureHeader) == "1" || slices.Contains(nc.Peers, p) {
			return true
		}
	}
	if len(nc.Keys) > 0 && keyValid(presentedKeys(req), nc.Keys) {
		return true
	}
	if len(nc.SourcePrefixes) > 0 {
		if a := clientAddr(req, cfg.Security.ProxyPrefixes); a.IsValid() && inPrefixes(a, nc.SourcePrefixes) {
			return true
		}
	}
	return false
}

// noCaptureKey marks a request context as no-capture, so the peer forward
// can pass the mark on without matching the rules again.
type noCaptureKey struct{}

// markNoCapture sets the peer header on an outgoing request when the
// original was no-capture; any client-sent value is removed first.
func markNoCapture(out *http.Request, noCap bool) {
	out.Header.Del(noCaptureHeader)
	if noCap {
		out.Header.Set(noCaptureHeader, "1")
	}
}
