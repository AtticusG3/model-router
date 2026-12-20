package router

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"model-router/internal/config"
)

// peerModelsMaxBytes caps one model list; OpenRouter's is a few hundred KB.
const peerModelsMaxBytes = 16 << 20

// discoveredPeer is the last good model list of one openai peer.
type discoveredPeer struct {
	ids    []string
	meta   map[string]*PublishedMeta
	failed bool // last fetch failed; logged once until it recovers
	logged bool // a success has been logged since the last change of state
}

// peerCatalogs holds what discover_models peers listed, by peer name.
type peerCatalogs struct {
	mu    sync.Mutex
	peers map[string]*discoveredPeer
}

// peerDiscoverEvery is the refresh interval for discover_models peers.
func peerDiscoverEvery(cfg *config.Config) time.Duration {
	if cfg.PeerDiscoverSeconds > 0 {
		return time.Duration(cfg.PeerDiscoverSeconds) * time.Second
	}
	return time.Hour
}

// peerModelsURL is the model list of an OpenAI-compatible base URL: a base
// with a path (…/api/v1) lists …/api/v1/models, a bare host /v1/models.
func peerModelsURL(base string) string {
	u, err := url.Parse(base)
	if err == nil && strings.Trim(u.Path, "/") != "" {
		return strings.TrimRight(base, "/") + "/models"
	}
	return strings.TrimRight(base, "/") + "/v1/models"
}

// keepModel applies a peer's include and exclude globs to one id.
func keepModel(p *config.Peer, id string) bool {
	match := func(globs []string) bool {
		return slices.ContainsFunc(globs, func(g string) bool { return config.GlobMatch(g, id) })
	}
	return match(p.Include) && !match(p.Exclude)
}

// RunPeerDiscovery lists every discover_models peer at start-up and then on
// peerDiscoverEvery, until ctx ends.
func (r *Router) RunPeerDiscovery(ctx context.Context) {
	for {
		r.discoverPeerModelsOnce()
		select {
		case <-ctx.Done():
			return
		case <-time.After(peerDiscoverEvery(r.cfg())):
		}
	}
}

// discoverPeerModelsOnce fetches each discover_models peer's list once.
func (r *Router) discoverPeerModelsOnce() {
	for _, p := range r.cfg().Peers {
		if !p.DiscoverModels || p.Kind != "openai" {
			continue
		}
		ids, meta, err := r.fetchPeerModels(&p)
		r.peerCat.mu.Lock()
		if r.peerCat.peers == nil {
			r.peerCat.peers = map[string]*discoveredPeer{}
		}
		d := r.peerCat.peers[p.Name]
		if d == nil {
			d = &discoveredPeer{}
			r.peerCat.peers[p.Name] = d
		}
		if err != nil {
			// Keep the last good list; say so once per failure run.
			if !d.failed {
				r.logger.Meshf("model list from %s failed, keeping %d models: %v", p.Name, len(d.ids), err)
			}
			d.failed, d.logged = true, false
		} else {
			d.ids, d.meta = ids, meta
			if !d.logged {
				r.logger.Meshf("model list from %s: %d models kept", p.Name, len(ids))
			}
			d.failed, d.logged = false, true
		}
		r.peerCat.mu.Unlock()
	}
}

// fetchPeerModels lists p's models, keeping those its globs allow, with the
// context and output limits the upstream reports.
func (r *Router) fetchPeerModels(p *config.Peer) ([]string, map[string]*PublishedMeta, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, peerModelsURL(p.BaseURL), nil)
	if err != nil {
		return nil, nil, err
	}
	setPeerCredentials(req, p)
	resp, err := r.httpc.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, peerModelsMaxBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > peerModelsMaxBytes {
		return nil, nil, fmt.Errorf("model list over %d MB", peerModelsMaxBytes>>20)
	}
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			ContextLength int    `json:"context_length"`
			MaxModelLen   int    `json:"max_model_len"`
			TopProvider   struct {
				ContextLength       int `json:"context_length"`
				MaxCompletionTokens int `json:"max_completion_tokens"`
			} `json:"top_provider"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, nil, fmt.Errorf("model list: %w", err)
	}
	var ids []string
	meta := map[string]*PublishedMeta{}
	for _, m := range list.Data {
		if m.ID == "" || !keepModel(p, m.ID) || slices.Contains(ids, m.ID) {
			continue
		}
		ids = append(ids, m.ID)
		pm := &PublishedMeta{
			ContextLength:       cmpOrInt(m.TopProvider.ContextLength, cmpOrInt(m.ContextLength, m.MaxModelLen)),
			MaxCompletionTokens: m.TopProvider.MaxCompletionTokens,
		}
		if pm.ContextLength > 0 || pm.MaxCompletionTokens > 0 {
			meta[m.ID] = pm
		}
	}
	return ids, meta, nil
}

// discoveredModels is the last good list for peer name (nil if none).
func (r *Router) discoveredModels(name string) []string {
	r.peerCat.mu.Lock()
	defer r.peerCat.mu.Unlock()
	if d := r.peerCat.peers[name]; d != nil {
		return slices.Clone(d.ids)
	}
	return nil
}

// discoveredMeta is the limits peer name reported for id (nil if none).
func (r *Router) discoveredMeta(name, id string) *PublishedMeta {
	r.peerCat.mu.Lock()
	defer r.peerCat.mu.Unlock()
	if d := r.peerCat.peers[name]; d != nil {
		return d.meta[id]
	}
	return nil
}
