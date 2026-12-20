package router

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"sync"
	"time"

	"model-router/internal/config"
)

// Telemetry is the snapshot exchanged between peers.
type Telemetry struct {
	Node         string        `json:"node"`
	GPUs         []*GPUState   `json:"gpus"`
	LoadedModels []LoadedModel `json:"loaded_models"`
	// Models advertises each configured stanza's image pipeline by model id,
	// loaded or not. Older peers omit it.
	Models map[string]*ImagePipelineInfo `json:"models,omitempty"`
	// Catalog is the stanza catalog this node can serve, so a discovered peer
	// knows what to ask it for without a second request.
	Catalog []string `json:"catalog,omitempty"`
	// HFRepos is each local stanza's Hugging Face repo id, so a peer's catalog
	// can look it up. Older peers omit it.
	HFRepos map[string]string `json:"hf_repos,omitempty"`
	// ModelMeta is each shared stanza's deployment metadata (context, limits,
	// modalities, defaults), so a peer's /v1/models row carries it. Older
	// peers omit it.
	ModelMeta map[string]*PublishedMeta `json:"model_meta,omitempty"`
	// NodePaused and Paused say what an operator paused here, so peers stop
	// routing to it. Older peers omit both.
	NodePaused bool     `json:"node_paused,omitempty"`
	Paused     []string `json:"paused,omitempty"`
	Timestamp  int64    `json:"timestamp"`
	// InProgress is the node's running logged requests and Recent its newest
	// finished rows; node plus id keys a request across the mesh.
	InProgress []InProgressEntry `json:"in_progress,omitempty"`
	Recent     []RecentEntry     `json:"recent,omitempty"`
}

// LoadedModel is one locally running backend as advertised to peers.
type LoadedModel struct {
	ID string `json:"id"`
	// Instance is the "model#n" key of an extra copy; empty for instance 0.
	Instance  string `json:"instance,omitempty"`
	Freshness string `json:"freshness"` // fresh | stale
	VramMB    int64  `json:"vram_mb,omitempty"`
	GPU       int    `json:"gpu"`
	// GPUs is every GPU the model occupies (a split model spans several);
	// GPU stays as its first for older readers.
	GPUs     []int `json:"gpus,omitempty"`
	Slots    int   `json:"slots"`
	InFlight int   `json:"in_flight"`
}

// ImagePipelineInfo is the image pipeline a peer advertises for one model.
type ImagePipelineInfo struct {
	// Caption is the caption format the pipeline enhances prompts into, or
	// empty when it runs no caption step.
	Caption string `json:"caption,omitempty"`
}

// GPUPoller runs nvidia-smi on an interval and feeds the ledger.
type GPUPoller struct {
	ledger *Ledger
	every  time.Duration
}

func NewGPUPoller(ledger *Ledger, every time.Duration) *GPUPoller {
	return &GPUPoller{ledger: ledger, every: every}
}

// Run polls until ctx is cancelled. One immediate poll happens first.
func (p *GPUPoller) Run(ctx context.Context) {
	p.PollOnce()
	t := time.NewTicker(p.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.PollOnce()
		}
	}
}

// PollOnce reads nvidia-smi and updates the ledger synchronously. Call this
// before preloading so admission control sees the GPU state at startup.
func (p *GPUPoller) PollOnce() {
	p.pollOnce()
}

// pollOnce reads nvidia-smi and updates the ledger.
func (p *GPUPoller) pollOnce() {
	gpus, err := queryGPUs()
	if err != nil {
		return
	}
	p.ledger.SetGPUs(gpus)
}

// queryGPUs reads GPU state from nvidia-smi. SPEC specifies nvidia-smi only;
// that keeps the binary dependency-free.
//
// It is resilient to a single bad GPU: one failing device (common with a
// flaky driver) must not blind the router to the healthy ones, so it queries
// each GPU by index and keeps whatever succeeds.
func queryGPUs() ([]*GPUState, error) {
	// First enumerate GPUs via -L (cheap, works even when a device is sick).
	listOut, err := exec.Command("nvidia-smi", "-L").Output()
	if err != nil {
		return nil, fmt.Errorf("nvidia-smi -L: %w", err)
	}
	var indices []int
	for _, line := range strings.Split(string(listOut), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "GPU ") {
			continue
		}
		var idx int
		if _, err := fmt.Sscanf(line, "GPU %d:", &idx); err == nil {
			indices = append(indices, idx)
		}
	}
	if len(indices) == 0 {
		return nil, fmt.Errorf("nvidia-smi -L: no GPUs enumerated")
	}

	var gpus []*GPUState
	var firstErr error
	for _, idx := range indices {
		out, err := exec.Command("nvidia-smi",
			"--id="+fmt.Sprintf("%d", idx),
			"--query-gpu=index,name,memory.total,memory.free",
			"--format=csv,noheader,nounits").Output()
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("gpu %d: %w", idx, err)
			}
			continue
		}
		line := strings.TrimSpace(string(out))
		parts := strings.Split(line, ",")
		if len(parts) < 4 {
			continue
		}
		var total, free int64
		fmt.Sscanf(strings.TrimSpace(parts[2]), "%d", &total)
		fmt.Sscanf(strings.TrimSpace(parts[3]), "%d", &free)
		gpus = append(gpus, &GPUState{
			Index:        idx,
			Name:         strings.TrimSpace(parts[1]),
			TotalMB:      total,
			FreeMB:       free,
			LastSeenUnix: time.Now().Unix(),
		})
	}
	if len(gpus) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("nvidia-smi: no GPU data parsed")
	}
	return gpus, nil
}

// PeerCache holds cached telemetry for each peer with a timestamp.
type PeerCache struct {
	mu    sync.Mutex
	peers map[string]*peerEntry
	stale time.Duration
}

type peerEntry struct {
	Telemetry *Telemetry
	Seen      time.Time
	Err       string
}

func NewPeerCache(stale time.Duration) *PeerCache {
	return &PeerCache{
		peers: map[string]*peerEntry{},
		stale: stale,
	}
}

// Fresh reports whether the peer has telemetry newer than the staleness window.
func (c *PeerCache) Fresh(name string) bool {
	_, _, fresh := c.Entry(name)
	return fresh
}

// Entry returns the peer's cached telemetry, when it arrived and whether it is
// still inside the staleness window. t is nil when nothing has arrived yet.
func (c *PeerCache) Entry(name string) (t *Telemetry, seen time.Time, fresh bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.peers[name]
	if !ok || e.Telemetry == nil {
		return nil, time.Time{}, false
	}
	return e.Telemetry, e.Seen, time.Since(e.Seen) <= c.stale
}

// Set stores a peer snapshot.
func (c *PeerCache) Set(name string, t *Telemetry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.peers[name] = &peerEntry{Telemetry: t, Seen: time.Now()}
}

// SetErr records a failed fetch. A previous good snapshot is kept and its
// Seen time is not refreshed, so Fresh stays true only until the stale window.
func (c *PeerCache) SetErr(name string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.peers[name]
	if e == nil {
		e = &peerEntry{}
		c.peers[name] = e
	}
	e.Err = err.Error()
	if e.Telemetry == nil {
		e.Seen = time.Now()
	}
}

// Delete forgets a peer's cached telemetry.
func (c *PeerCache) Delete(name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.peers, name)
}

// Snapshot returns a copy of all cached telemetry (for /_router/status).
func (c *PeerCache) Snapshot() map[string]*Telemetry {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]*Telemetry{}
	for k, e := range c.peers {
		if e.Telemetry != nil {
			out[k] = e.Telemetry
		}
	}
	return out
}

// PeerSyncer periodically pulls telemetry from router-kind peers.
type PeerSyncer struct {
	peers  func() []*config.Peer // configured plus discovered, so new peers are synced
	cache  *PeerCache
	every  time.Duration
	client *http.Client
	logger *Logger
	mu     sync.Mutex
	last   map[string]string
}

func NewPeerSyncer(peers func() []*config.Peer, cache *PeerCache, every time.Duration, logger *Logger) *PeerSyncer {
	return &PeerSyncer{
		peers:  peers,
		cache:  cache,
		every:  every,
		client: &http.Client{Timeout: 5 * time.Second},
		logger: logger,
		last:   map[string]string{},
	}
}

func (s *PeerSyncer) Run(ctx context.Context) {
	s.syncOnce()
	t := time.NewTicker(s.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.syncOnce()
		}
	}
}

func (s *PeerSyncer) syncOnce() {
	for _, p := range s.peers() {
		if p.Kind != "router" {
			continue // openai peers have no control API
		}
		url := p.BaseURL + "/_router/telemetry"
		treq, err := http.NewRequest(http.MethodGet, url, nil)
		if err != nil {
			s.cache.SetErr(p.Name, err)
			continue
		}
		setPeerCredentials(treq, p)
		resp, err := s.client.Do(treq)
		if err != nil {
			s.cache.SetErr(p.Name, err)
			s.note(p.Name, err.Error())
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			msg := fmt.Sprintf("telemetry %s -> %d", url, resp.StatusCode)
			s.cache.SetErr(p.Name, fmt.Errorf("%s", msg))
			s.note(p.Name, msg)
			continue
		}
		var t Telemetry
		if err := json.Unmarshal(body, &t); err != nil {
			s.cache.SetErr(p.Name, err)
			s.note(p.Name, err.Error())
			continue
		}
		s.cache.Set(p.Name, &t)
		s.note(p.Name, fmt.Sprintf("ok gpus=%d loaded=%d", len(t.GPUs), len(t.LoadedModels)))
	}
}

func (s *PeerSyncer) note(name, state string) {
	s.mu.Lock()
	prev := s.last[name]
	s.last[name] = state
	s.mu.Unlock()
	if prev == state || s.logger == nil {
		return
	}
	s.logger.Meshf("peer %s: %s", name, state)
}
