package router

import (
	"net/http"

	"model-router/internal/config"
)

// clientCredentialHeaders are the headers a client may use to present a key
// to this router (see presentedKeys). Each is this router's to check and
// none is passed on to a peer: a key that opens this router must not reach
// another node, least of all a hosted upstream.
var clientCredentialHeaders = []string{"Authorization", "X-Api-Key", "Proxy-Authorization"}

// setPeerCredentials removes the client's credentials from an outgoing
// request to peer p and, when p has its own key (api_key_env), sends that as
// a Bearer token. p nil means the request is not going to a peer, and it is
// left as it is: our own backends still see the client's header.
func setPeerCredentials(out *http.Request, p *config.Peer) {
	if p == nil {
		return
	}
	for _, h := range clientCredentialHeaders {
		out.Header.Del(h)
	}
	if k := p.APIKey(); k != "" {
		out.Header.Set("Authorization", "Bearer "+k)
	}
}

// peerForTarget is the peer a proxied request is going to, or nil when target
// names this node (a local backend).
func (r *Router) peerForTarget(target string) *config.Peer {
	if target == "" || target == r.node {
		return nil
	}
	return r.peerByName(target)
}
