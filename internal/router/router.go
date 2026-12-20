package router

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"model-router/internal/config"
	"model-router/internal/tracing"
)

// Router is one node's full instance of the model router. It owns the local
// backends, the admission ledger, and the peer cache.
type Router struct {
	cfgp   atomic.Pointer[config.Config] // swapped whole by Apply; read via cfg()
	logger *Logger
	ledger *Ledger
	peers  *PeerCache
	node   string

	// disc is the discovered peer set, merged beside the immutable config
	// peers. discMiss counts consecutive scans since a peer last answered.
	discMu   sync.Mutex
	disc     map[string]*config.Peer
	discMiss map[string]int

	applyMu   sync.Mutex // one Apply at a time
	mu        sync.Mutex
	managed   map[string]*Managed  // local stanza id -> supervisor
	occupancy map[string]int       // target key -> in-flight selected requests
	draining  map[string]bool      // claimed for unload; new requests wait
	speaking  map[string]int       // instance key -> speech requests in its backend (slot cap)
	peerUntil map[string]time.Time // "peer/model" -> end of the Retry-After that peer sent
	jobs      map[string]*job      // async job id -> owner; see jobs.go
	jobsDone  []*job               // finished jobs in the order they ended; may hold stale entries
	spawn     spawner              // tests inject a fake; nil uses the GOOS default
	admitWait chan struct{}        // 1-buffer poke when occupancy/unload may free VRAM
	shutdown  chan struct{}
	// pause is the operator pause state (see pause.go); not config.
	pause pauses
	// peerCat is what discover_models peers listed (see peer_models.go).
	peerCat  peerCatalogs
	shutOnce sync.Once
	reloader *config.Reloader // set once at startup, before the server takes requests; nil in most tests

	coolMu    sync.Mutex
	cooldowns map[string]*startCooldown // stanza model id -> failed-start state

	// evictedPreloads maps a preload model that lost its VRAM to an eviction
	// to the instance key that evicted it, so restorePreloads can bring it
	// back once the room returns. Guarded by mu.
	evictedPreloads map[string]string
	// restoreMu keeps one restore pass in flight; a slow preload start must
	// not be restarted by the next sweep or unload.
	restoreMu sync.Mutex

	httpc    *http.Client
	activity *ActivityLog
	metrics  *Metrics
	// imageSteps builds the steps a stanza's image_pipeline runs; tests swap it.
	imageSteps func(*config.Stanza) []imageStep

	// voiceMu serialises voice library writes against reads so uploads and
	// deletes cannot interleave their clip and sidecar.
	voiceMu sync.RWMutex

	// hub is the last good catalog.hub data by "<hub>:<repo>"; nil when off.
	hub atomic.Pointer[map[string]hubEntry]

	// metaMu guards backendCtx: the context window each local model's
	// backend reported when it last came up (see probeBackendContext).
	metaMu     sync.Mutex
	backendCtx map[string]backendCtx
	// ctxProbed is the readyAt of the backend start each model was last
	// probed for, so one start is asked once.
	ctxProbed map[string]time.Time

	// tracer exports one OTLP span per proxied generation request; nil when
	// otel is off. Set once by StartTracing before the server takes requests.
	tracer       *tracing.Exporter
	traceContent bool // otel.capture_content
}

// New builds a Router from parsed config.
func New(cfg *config.Config, logger *Logger, node string) *Router {
	stale := time.Duration(cfg.Telemetry.PeerStaleSeconds) * time.Second
	ledger := NewLedger()
	ledger.headroomMB = cfg.HeadroomMB
	r := &Router{
		logger:          logger,
		ledger:          ledger,
		peers:           NewPeerCache(stale),
		disc:            map[string]*config.Peer{},
		discMiss:        map[string]int{},
		node:            node,
		managed:         map[string]*Managed{},
		occupancy:       map[string]int{},
		draining:        map[string]bool{},
		speaking:        map[string]int{},
		peerUntil:       map[string]time.Time{},
		jobs:            map[string]*job{},
		cooldowns:       map[string]*startCooldown{},
		evictedPreloads: map[string]string{},
		admitWait:       make(chan struct{}, 1),
		shutdown:        make(chan struct{}),
		httpc:           &http.Client{Timeout: 0}, // no overall timeout; streaming is long
		activity:        NewActivityLog(),
		metrics:         NewMetrics(),
	}
	r.imageSteps = r.defaultImageSteps
	r.cfgp.Store(cfg)
	r.loadPause(cfg.PauseStateFile)
	r.openActivityStore(cfg.Activity.Store)
	return r
}

// cfg is the running config. Apply replaces it whole, so a request reads one
// consistent catalog; take it once per decision rather than re-reading.
func (r *Router) cfg() *config.Config { return r.cfgp.Load() }

// Metrics returns the request counters and latency histograms behind /metrics.
func (r *Router) Metrics() *Metrics { return r.metrics }

// Shutdown tells supervisors not to restart backends and cancels in-flight
// peer loads. Call it before unloading on process exit.
func (r *Router) Shutdown() {
	r.shutOnce.Do(func() { close(r.shutdown) })
}

// Activity returns the in-memory generation request log for the operator UI.
func (r *Router) Activity() *ActivityLog { return r.activity }

// Ledger returns the admission ledger (used by the telemetry poller).
func (r *Router) Ledger() *Ledger { return r.ledger }

// Peers returns the peer cache (used by the peer syncer and status).
func (r *Router) Peers() *PeerCache { return r.peers }

// PeerList is every peer in play: configured peers first, in config order,
// then discovered peers sorted by node name. A configured peer shadows a
// discovered peer with the same name.
func (r *Router) PeerList() []*config.Peer {
	cfg := r.cfg()
	out := make([]*config.Peer, 0, len(cfg.Peers))
	configured := make(map[string]bool, len(cfg.Peers))
	for i := range cfg.Peers {
		out = append(out, &cfg.Peers[i])
		configured[cfg.Peers[i].Name] = true
	}
	r.discMu.Lock()
	names := make([]string, 0, len(r.disc))
	for name := range r.disc {
		if !configured[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, r.disc[name])
	}
	r.discMu.Unlock()
	return out
}

// peerByName returns a configured or discovered peer, or nil.
func (r *Router) peerByName(name string) *config.Peer {
	if p := r.cfg().Peer(name); p != nil {
		return p
	}
	r.discMu.Lock()
	defer r.discMu.Unlock()
	return r.disc[name]
}

// DiscoveredPeers returns the discovered peer names, sorted.
func (r *Router) DiscoveredPeers() []string {
	r.discMu.Lock()
	defer r.discMu.Unlock()
	out := make([]string, 0, len(r.disc))
	for name := range r.disc {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// discoveredResult is one scanned node: the peer to advertise and the
// telemetry the probe returned.
type discoveredResult struct {
	peer      *config.Peer
	telemetry *Telemetry
}

// applyDiscovery merges one scan's findings into the runtime set. Peers found
// before are refreshed; a discovered peer absent for discoveryDropAfter scans
// is dropped. configured lists nodes a configured peer already owns; those are
// never discovered and shadow any earlier detected copy.
func (r *Router) applyDiscovery(found map[string]discoveredResult, configured map[string]bool) (added, dropped int) {
	r.discMu.Lock()
	defer r.discMu.Unlock()
	for name := range configured {
		if _, ok := r.disc[name]; ok {
			delete(r.disc, name)
			delete(r.discMiss, name)
			r.peers.Delete(name)
		}
	}
	for name, res := range found {
		if _, ok := r.disc[name]; !ok {
			added++
			r.logger.Meshf("discovered peer %s at %s", name, res.peer.BaseURL)
		}
		r.disc[name] = res.peer
		r.discMiss[name] = 0
		if res.telemetry != nil {
			r.peers.Set(name, res.telemetry)
		}
	}
	for name := range r.disc {
		if _, ok := found[name]; ok {
			continue
		}
		r.discMiss[name]++
		if r.discMiss[name] < discoveryDropAfter {
			continue
		}
		delete(r.disc, name)
		delete(r.discMiss, name)
		r.peers.Delete(name)
		dropped++
		r.logger.Meshf("dropped discovered peer %s (stale)", name)
	}
	return added, dropped
}

// clearDiscovery drops every discovered peer, e.g. when a reload turns
// discovery off. Configured peers are untouched.
func (r *Router) clearDiscovery() (dropped int) {
	r.discMu.Lock()
	defer r.discMu.Unlock()
	for name := range r.disc {
		delete(r.disc, name)
		delete(r.discMiss, name)
		r.peers.Delete(name)
		dropped++
		r.logger.Meshf("dropped discovered peer %s (discovery off)", name)
	}
	return dropped
}

// Load ensures the given local stanza (or "model#n" instance) is running.
// Fail-fast: preload and tests use this. Request paths use load(..., true)
// so a busy GPU queues instead of 503.
func (r *Router) Load(modelID string) (int, error) {
	return r.load(context.Background(), modelID, false, true)
}

// load ensures instance key is running. evict false keeps a caller that must
// not disturb other models (restoring an evicted preload) from unloading one.
func (r *Router) load(ctx context.Context, key string, wait, evict bool) (int, error) {
	s := r.cfg().Stanza(instanceModel(key))
	if n := instanceIndex(key); s == nil || n < 0 || n >= s.InstanceCount() {
		return -1, fmt.Errorf("unknown local model %q", key)
	}
	// An extra copy is opportunistic: if its GPU is gone, the caller queues
	// on a sibling instead of evicting or waiting here.
	evictOK := evict && !r.hasLiveSibling(key)
	if !evictOK {
		wait = false
	}

	loggedWait := false
	var deadline time.Time
	hardRetries := 0
	var lastErr error
	// waitCtx carries the request's admit deadline so waitAdmit unblocks when
	// the budget ends, not just when its 200 ms tick fires.
	waitCtx := ctx
	if d, ok := ctx.Value(admitDeadlineKey{}).(time.Time); ok {
		var cancel context.CancelFunc
		waitCtx, cancel = context.WithDeadline(ctx, d)
		defer cancel()
	}
	for {
		if err := ctx.Err(); err != nil {
			if lastErr != nil {
				return -1, lastErr
			}
			return -1, err
		}
		r.mu.Lock()
		m := r.managedLocked(key, s)
		r.mu.Unlock()

		if m.State() == StateRunning {
			return m.gpuIndex(), nil
		}
		// A caller that must not cold-load its model (the caption step) gets an
		// error here rather than a start that could evict a neighbour.
		if _, noLoad := ctx.Value(noLoadKey{}).(bool); noLoad {
			return -1, fmt.Errorf("%s is not running", key)
		}
		// Inside a start cooldown nothing is spawned and nothing is evicted.
		if err := r.startRefused(s.ModelID); err != nil {
			return -1, err
		}

		// A stopped model with variants may start a smaller launch: see
		// chooseLaunch. The pick is the stanza the supervisor starts and the
		// ledger reserves for, until the model is unloaded.
		if ls := r.chooseLaunch(key, s, m, evictOK); ls != s {
			s = ls
		}

		// Admission control: reserve VRAM before spawning. Keep it until Unload
		// or failed Start so crash-restart does not need to re-reserve.
		// A hard start failure (the child died) gets one quiet retry so a
		// stale nvidia-smi reading can catch up. That retry must not evict
		// neighbors: the failure was this model, not a busy card.
		gpu, reserved := r.ledger.Reserve(key, s)
		if !reserved && hardRetries == 0 && evictOK {
			r.evictToFit(key, s)
			gpu, reserved = r.ledger.Reserve(key, s)
		}
		if reserved {
			m.place(gpu)
			if gpu >= 0 {
				r.logger.Infof("%s placed on GPU %d", key, gpu)
			}
			_, err := m.Start()
			if err != nil {
				var joined joinedStart
				if errors.As(err, &joined) {
					return -1, joined.err
				}
				lastErr = err
				r.ledger.Release(key)
				r.forgetManaged(key, m)
				// A stop (unload, eviction) is not this model's failure. Any other
				// failure that will not be retried opens the start cooldown.
				willRetry := wait && hardStartFailure(err) && hardRetries == 0 && r.canEventuallyAdmit(s)
				if !willRetry && !stoppedDuringStart(err) {
					return -1, r.startFailed(s.ModelID, err)
				}
				if !wait || !r.canEventuallyAdmit(s) {
					return -1, err
				}
				if hardStartFailure(err) {
					hardRetries++
					r.logger.Infof("retrying load of %s after %v", key, err)
					if err := r.waitAdmit(ctx); err != nil {
						return -1, lastErr
					}
					continue
				}
				if !stoppedDuringStart(err) {
					return -1, err
				}
				r.logger.Infof("retrying load of %s after %v", key, err)
				if err := r.waitAdmit(ctx); err != nil {
					return -1, lastErr
				}
				continue
			}
			m.SetGPU(gpu)
			r.startHealthy(s.ModelID)
			return gpu, nil
		}
		if hardRetries > 0 || !wait || !r.canEventuallyAdmit(s) {
			if !evictOK {
				r.forgetManaged(key, m)
			}
			if hardRetries > 0 {
				// The retry could not reserve: the first failure stands.
				return -1, r.startFailed(s.ModelID, lastErr)
			}
			if lastErr != nil {
				return -1, lastErr
			}
			return -1, &admitError{fmt.Sprintf("no GPU has %d MB free for %s", s.VramMB, key)}
		}
		if !loggedWait {
			r.logger.Infof("waiting for %d MB for %s (GPU busy)", s.VramMB, key)
			loggedWait = true
			deadline = time.Now().Add(r.cfg().AdmitTimeout())
			// A request that already waited on peers keeps one admit budget.
			if d, ok := ctx.Value(admitDeadlineKey{}).(time.Time); ok && d.Before(deadline) {
				deadline = d
			}
		}
		if time.Now().After(deadline) {
			r.logger.Warnf("gave up waiting for %d MB for %s (GPU busy)", s.VramMB, key)
			return -1, &admitError{fmt.Sprintf("timed out waiting for %d MB for %s (GPU busy)", s.VramMB, key)}
		}
		if err := r.waitAdmit(waitCtx); err != nil {
			if time.Now().After(deadline) {
				r.logger.Warnf("gave up waiting for %d MB for %s (GPU busy)", s.VramMB, key)
				return -1, &admitError{fmt.Sprintf("timed out waiting for %d MB for %s (GPU busy)", s.VramMB, key)}
			}
			return -1, err
		}
	}
}

func stanzaGPUs(s *config.Stanza) []int {
	idxs := deviceIndexes(s.Device)
	if len(idxs) == 0 {
		return []int{deviceIndex(s.Device)}
	}
	return idxs
}

// pinnedMB is the VRAM pinned models other than s hold on gpu. A pinned
// stanza is never evicted, so that room never comes back.
func (r *Router) pinnedMB(gpu int, s *config.Stanza) int64 {
	var mb int64
	for _, id := range r.ledger.occupantsOnGPU(gpu, "") {
		if o := r.stanzaOf(id); o != nil && o.Pin && o.ModelID != s.ModelID {
			mb += r.ledger.reservationUsed(id)[gpu]
		}
	}
	return mb
}

// canEventuallyAdmit is true unless we know the pinned (or every) card is
// smaller than s after headroom and the VRAM pinned models hold. Missing
// telemetry and a missing pinned GPU wait rather than 503: other occupied VRAM
// can free after idle eviction.
func (r *Router) canEventuallyAdmit(s *config.Stanza) bool {
	idxs := deviceIndexes(s.Device)
	gpus := r.ledger.GPUs()
	if len(gpus) == 0 {
		return true
	}
	headroom := r.ledger.headroomMB
	usable := func(total int64) int64 {
		return max(total-headroom, 0)
	}
	totals := map[int]int64{}
	for _, g := range gpus {
		totals[g.Index] = g.TotalMB
	}
	if splitPlacement(s) {
		var capSum int64
		for _, idx := range idxs {
			t := totals[idx]
			if t <= 0 {
				return true // GPU not in telemetry yet
			}
			capSum += t
		}
		var assigned int64
		for i, idx := range idxs {
			var need int64
			if i == len(idxs)-1 {
				need = s.VramMB - assigned
			} else {
				need = s.VramMB * totals[idx] / capSum
				assigned += need
			}
			if usable(totals[idx])-r.pinnedMB(idx, s) < need {
				return false
			}
		}
		return true
	}
	pinned := len(idxs) > 0
	if !pinned {
		for _, g := range gpus {
			idxs = append(idxs, g.Index)
		}
	}
	saw := false
	for _, idx := range idxs {
		total, ok := totals[idx]
		if !ok {
			continue
		}
		saw = true
		if total <= 0 || usable(total)-r.pinnedMB(idx, s) >= s.VramMB {
			return true
		}
	}
	return pinned && !saw
}

func stoppedDuringStart(err error) bool {
	return err != nil && strings.Contains(err.Error(), "stopped during start")
}

// hardStartFailure means the child died or never became healthy. Retrying it
// by evicting other models does not make a too-large KV cache fit.
func hardStartFailure(err error) bool {
	if err == nil {
		return false
	}
	s := err.Error()
	return strings.Contains(s, "exited during start") ||
		strings.Contains(s, "health check timed out") ||
		strings.Contains(s, "process not alive")
}

func (r *Router) forgetManaged(modelID string, m *Managed) {
	r.mu.Lock()
	if r.managed[modelID] == m {
		delete(r.managed, modelID)
	}
	r.mu.Unlock()
	if m != nil {
		m.Stop()
	}
}

func (r *Router) pokeAdmit() {
	select {
	case r.admitWait <- struct{}{}:
	default:
	}
}

func (r *Router) waitAdmit(ctx context.Context) error {
	timer := time.NewTimer(200 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-r.admitWait:
		return nil
	case <-timer.C:
		return nil
	}
}

// Unload stops a local model: every instance for a model id, or a single one
// for "model#n".
func (r *Router) Unload(id string) error {
	s := r.cfg().Stanza(id)
	if s == nil || s.InstanceCount() == 1 {
		if err := r.unloadInstance(id); err != nil {
			return err
		}
		// A model the operator stopped frees its card for a pending preload.
		// Eviction unloads do not come through here: the evictor is about to
		// take the room, so restoring then would fight that load.
		go r.restorePreloads()
		return nil
	}
	unloaded := false
	for n := 0; n < s.InstanceCount(); n++ {
		if r.unloadInstance(instanceKey(id, n)) == nil {
			unloaded = true
		}
	}
	if !unloaded {
		return fmt.Errorf("not loaded: %s", id)
	}
	go r.restorePreloads()
	return nil
}

// unloadInstance stops one backend and releases its VRAM reservation. A
// ledger reservation without a process still gets released so eviction
// cannot 503 on a ghost occupant.
func (r *Router) unloadInstance(key string) error {
	defer func() {
		r.mu.Lock()
		delete(r.draining, key)
		r.mu.Unlock()
	}()
	r.mu.Lock()
	m, ok := r.managed[key]
	delete(r.managed, key)
	r.mu.Unlock()
	gpu := r.ledger.reservedGPU(key)
	used := r.ledger.reservationUsed(key)
	if m != nil {
		if g := m.gpuIndex(); g >= 0 {
			gpu = g
		}
		m.Stop()
	}
	vram := r.modelVram(key)
	had := gpu >= 0 || ok || len(used) > 0
	r.ledger.Release(key)
	if len(used) > 0 {
		for g, mb := range used {
			r.ledger.Credit(g, mb)
		}
	} else {
		r.ledger.Credit(gpu, vram)
	}
	r.pokeAdmit()
	if !had {
		return fmt.Errorf("not loaded: %s", key)
	}
	return nil
}

func occupancyKey(t Target) string {
	if t.Local != "" {
		return t.Local
	}
	if t.Peer != "" {
		return t.Peer + "/" + t.PeerID
	}
	return ""
}

func (r *Router) releaseOccupancy(t Target) {
	key := occupancyKey(t)
	if key == "" {
		return
	}
	r.mu.Lock()
	if r.occupancy[key] > 0 {
		r.occupancy[key]--
	}
	r.mu.Unlock()
	r.pokeAdmit()
}

func (r *Router) busy(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.occupancy[id] > 0
}

func (r *Router) holdOccupancy(id string) {
	for {
		r.mu.Lock()
		if !r.draining[id] {
			r.occupancy[id]++
			r.mu.Unlock()
			return
		}
		r.mu.Unlock()
		select {
		case <-r.shutdown:
			r.mu.Lock()
			r.occupancy[id]++
			r.mu.Unlock()
			return
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (r *Router) occupancyOf(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.occupancy[id]
}

// ServeHTTP is the entry for model-routed endpoints.
func (r *Router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	cs, req := withCleanups(req)
	defer cs.run()
	if _, id := jobPath(req.URL.Path); id != "" {
		r.serveJob(w, req, id)
		return
	}
	if r.cfg().VoiceDir != "" {
		library, answered := r.voiceLibraryRoute(w, req)
		if answered {
			return
		}
		if library {
			r.serveVoiceLibrary(w, req)
			return
		}
	}
	if isVoiceList(req) && r.serveVoiceUnion(w, req) {
		return
	}
	if isWebsocketUpgrade(req) && pathAPIType(req.URL.Path) == config.APITypeRealtime && req.URL.Query().Get("model") == "" {
		if u := r.answerUpgrade(w, req); u != nil {
			defer u.finish()
			if u.gone {
				return
			}
			w = u
		}
	}
	ref, err := matchRequest(req, r.cfg(), r.meshAdvertises)
	if err != nil {
		if errors.Is(err, ErrNoModel) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		var amb *ambiguousTypeError
		if errors.As(err, &amb) {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.writeBodyError(w, req, err)
		return
	}
	// A bad System One envelope is refused before any route (local or peer)
	// can cold-start a model or spill.
	if req.Method == http.MethodPost && req.URL.Path == systemOnePath {
		if err := checkSystemOneRequest(req, cmp.Or(ref.Raw, ref.Local)); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	if ref.Local != "" {
		r.serveLocalTarget(w, req, ref.Local)
		return
	}
	if ref.Peer != "" {
		r.servePeers(w, req, ref.Peer, ref.PeerID)
		return
	}
	if ref.Raw != "" {
		// Mesh id only: peers advertise it, and it is not a local stanza,
		// pool, or peer-qualified name. Raw is also filled for those
		// other kinds, so this branch must run last.
		r.servePeers(w, req, "", ref.Raw)
		return
	}
	http.Error(w, "no router for requested model", http.StatusNotFound)
}

// Preload loads the configured startup models in order.
func (r *Router) Preload() {
	cfg := r.cfg()
	for _, id := range cfg.Preload {
		if cfg.Stanza(id) == nil {
			r.logger.Errorf("preload: unknown model %q", id)
			continue
		}
		r.logger.Infof("preloading %s", id)
		if _, err := r.Load(id); err != nil {
			r.logger.Errorf("preload %s failed: %v", id, err)
		}
	}
}

// HandleLoad is the control endpoint handler for peer load() calls. Accepts
// stanza ids and aliases (so a peer can load "coding-model" on a node whose
// stanza is "qwopus-27b-coder").
func loadWaitTimeout(s *config.Stanza) time.Duration {
	spin := time.Duration(s.SpinUpSeconds) * time.Second
	if spin < 90*time.Second {
		spin = 90 * time.Second
	}
	return spin + 8*time.Minute
}

func (r *Router) HandleLoad(_ context.Context, modelID string) error {
	cfg := r.cfg()
	s := cfg.Stanza(modelID)
	if s == nil {
		s = cfg.Alias(modelID)
	}
	if s == nil {
		return fmt.Errorf("unknown local model %q", modelID)
	}
	// Detach from the inbound request so a client abort does not cancel a
	// useful wait/evict/spin. Process shutdown still cancels the wait.
	loadCtx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		timer := time.NewTimer(loadWaitTimeout(s))
		defer timer.Stop()
		select {
		case <-r.shutdown:
			cancel()
		case <-timer.C:
			cancel()
		case <-loadCtx.Done():
		}
	}()
	// Any live instance satisfies a peer; join it rather than start a copy.
	key := instanceKey(s.ModelID, 0)
	r.mu.Lock()
	if live := r.liveInstancesLocked(s); len(live) > 0 {
		key = live[0]
	}
	r.mu.Unlock()
	_, err := r.load(loadCtx, key, true, true)
	return err
}
