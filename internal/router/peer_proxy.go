package router

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"model-router/internal/config"
)

// Target is a concrete serving destination after pool/spillover resolution.
type Target struct {
	Local  string
	Peer   string
	PeerID string
}

// resolveTarget resolves a ModelRef to a concrete serving target:
//   - local stanza id (may need to be spawned)
//   - pool name (spillover resolution, compat for existing clients)
//   - peer-qualified "peer/model"
//   - mesh id advertised by a peer (first reachable node that lists it)
func (r *Router) resolveTarget(ref ModelRef) (Target, error) {
	switch {
	case ref.Local != "":
		return Target{Local: ref.Local}, nil
	case ref.Peer != "":
		p := r.peerByName(ref.Peer)
		if p == nil {
			return Target{}, fmt.Errorf("unknown peer %q", ref.Peer)
		}
		if !r.peerHasModel(p, ref.PeerID) {
			return Target{}, fmt.Errorf("peer %s does not serve %q", ref.Peer, ref.PeerID)
		}
		return Target{Peer: ref.Peer, PeerID: ref.PeerID}, nil
	case ref.Raw != "":
		return r.resolveMesh(ref.Raw)
	}
	return Target{}, ErrNoModel
}

// resolveMesh picks the first peer rankPeers offers for modelID. Local
// stanzas are resolved before this runs.
func (r *Router) resolveMesh(modelID string) (Target, error) {
	ranked, _ := r.rankPeers(modelID, false)
	if len(ranked) == 0 {
		return Target{}, fmt.Errorf("no node can serve %q", modelID)
	}
	return ranked[0], nil
}

// rankPeers orders the peers that advertise modelID. A peer with the model
// loaded and a slot free (or an openai peer) comes first, then one that can
// admit a fresh load, then one that must wait or evict (that node queues it),
// then a loaded peer whose slots are full. Each tier keeps config order.
// When the local stanza enhances prompts, peers whose copy advertises the same
// caption format are ranked before the rest, which are only a fallback.
// slotSpill drops the loaded-but-full tier so the caller can queue locally.
// A router peer inside a remembered Retry-After is left out; soonest is the
// shortest such window still to run, 0 if none was left out.
func (r *Router) rankPeers(modelID string, slotSpill bool) (ranked []Target, soonest time.Duration) {
	type rankedPeer struct {
		target Target
		match  bool
	}
	var ready, admit, wait, full []rankedPeer
	wantCaption, allowFallback := r.localImageCaption(modelID)
	for _, p := range r.PeerList() {
		if !r.peerHasModel(p, modelID) || r.peerPaused(p.Name, modelID) {
			continue
		}
		match := wantCaption == "" || r.peerMatchesImagePipeline(p.Name, modelID, wantCaption)
		if !match && !allowFallback {
			continue
		}
		t := rankedPeer{target: Target{Peer: p.Name, PeerID: modelID}, match: match}
		if p.Kind == "openai" {
			ready = append(ready, t)
			continue
		}
		if rem := r.peerCooling(p.Name, modelID); rem > 0 {
			if soonest == 0 || rem < soonest {
				soonest = rem
			}
			continue
		}
		if !r.peers.Fresh(p.Name) {
			continue
		}
		loaded, free, known := r.peerSlotInfo(p.Name, modelID)
		switch {
		case known && loaded && free:
			ready = append(ready, t)
		case known && loaded:
			if !slotSpill {
				full = append(full, t)
			}
		case r.peerEligible(p.Name, modelID):
			admit = append(admit, t)
		default:
			// Card is occupied (in-flight, or our local vram_mb is larger than
			// their free bytes). They listed this model_id — POST /_router/load
			// and let that node wait/evict instead of 503 here.
			wait = append(wait, t)
		}
	}
	all := append(append(append(ready, admit...), wait...), full...)
	if wantCaption != "" {
		sort.SliceStable(all, func(i, j int) bool { return all[i].match && !all[j].match })
	}
	ranked = make([]Target, len(all))
	for i := range all {
		ranked[i] = all[i].target
	}
	return ranked, soonest
}

// peerCooling returns how long peer must still be left alone for model, from
// the Retry-After it sent. The window is the peer's; the origin keeps no
// doubling clock of its own.
func (r *Router) peerCooling(peer, model string) time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return time.Until(r.peerUntil[peer+"/"+model])
}

// notePeerLoad remembers the window a peer sent for model, or forgets any
// earlier one when it sent none or accepted the load.
func (r *Router) notePeerLoad(peer, model string, window time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if window > 0 {
		r.peerUntil[peer+"/"+model] = time.Now().Add(window)
	} else {
		delete(r.peerUntil, peer+"/"+model)
	}
}

// peerRefusal is a peer's refusal to load a model, with the Retry-After it
// sent (0 if none).
type peerRefusal struct {
	msg        string
	retryAfter time.Duration
}

func (e *peerRefusal) Error() string { return e.msg }

// parseRetryAfter reads delay-seconds or an HTTP date; anything else is 0.
func parseRetryAfter(v string) time.Duration {
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
		return time.Duration(n) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return time.Until(t)
	}
	return 0
}

// peerModels is the models a peer serves. A discovered peer's scan-time Models
// go stale between scans; the syncer refreshes its cache every few seconds,
// so read the catalog there. A configured router peer serves the model list
// the operator wrote plus the catalog its telemetry advertises; an openai peer
// or an older router that sends no catalog has only the written list.
func (r *Router) peerModels(p *config.Peer) []string {
	if p.DiscoverModels {
		out := slices.Clone(p.Models)
		for _, m := range r.discoveredModels(p.Name) {
			if !slices.Contains(out, m) {
				out = append(out, m)
			}
		}
		return out
	}
	t, _, _ := r.peers.Entry(p.Name)
	if t == nil {
		return p.Models
	}
	if r.cfg().Peer(p.Name) == nil {
		if models := modelsFrom(t); len(models) > 0 {
			return models
		}
		return p.Models
	}
	out := slices.Clone(p.Models)
	for _, m := range t.Catalog {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// meshAdvertises reports whether any configured or discovered peer serves id.
func (r *Router) meshAdvertises(id string) bool {
	return slices.ContainsFunc(r.PeerList(), func(p *config.Peer) bool { return r.peerHasModel(p, id) })
}

// refuseUnshared answers 404 when a peer asks for a local model kept off the
// mesh (share: false), even if the caller's config still names it.
func (r *Router) refuseUnshared(w http.ResponseWriter, req *http.Request, id string) bool {
	if r.fromPeer(req) == "" {
		return false
	}
	cfg := r.cfg()
	s := cfg.Stanza(id)
	if s == nil {
		s = cfg.Alias(id)
	}
	if s == nil || s.Shared() {
		return false
	}
	http.Error(w, "model not shared", http.StatusNotFound)
	return true
}

func (r *Router) peerHasModel(p *config.Peer, modelID string) bool {
	return slices.Contains(r.peerModels(p), modelID)
}

// localImageCaption is the local stanza's caption format, empty when it has no
// caption step, and whether a peer that lacks it may still take the request.
func (r *Router) localImageCaption(modelID string) (caption string, allowFallback bool) {
	s := r.stanzaOf(modelID)
	if s == nil || s.ImagePipeline == nil {
		return "", true
	}
	return s.ImagePipeline.Caption, imagePipelineFallback(s)
}

// imagePipelineFallback is whether a peer whose copy advertises no matching
// image pipeline may still take a request. It is tried after every matching
// peer, only when none of them can serve it.
//
// shortcut: always allow the fallback, gate it on the per-stanza peer_spill
// policy once that option lands.
func imagePipelineFallback(*config.Stanza) bool { return true }

// peerImageCaption is the caption format peer advertises for modelID and
// whether its telemetry reports an image pipeline at all. Older peers omit the
// map. The map covers configured stanzas, so a copy that has not loaded the
// model still reports how it would serve it.
func (r *Router) peerImageCaption(name, modelID string) (caption string, reported bool) {
	t, _, _ := r.peers.Entry(name)
	if t == nil {
		return "", false
	}
	if p, ok := t.Models[modelID]; ok && p != nil {
		return p.Caption, true
	}
	return "", false
}

// peerMatchesImagePipeline reports whether peer's copy of modelID advertises
// the same caption format.
func (r *Router) peerMatchesImagePipeline(name, modelID, caption string) bool {
	got, reported := r.peerImageCaption(name, modelID)
	return reported && got == caption
}

// peerEligible reports whether a peer is a spillover candidate. A peer that
// already has the model loaded is eligible when it has a free slot (VRAM is
// already spent). A peer that does not have it loaded uses cached VRAM as a
// hint. Unknown VRAM still tries a fresh peer and lets that node admit.
func (r *Router) peerEligible(name, modelID string) bool {
	p := r.peerByName(name)
	if p == nil {
		return false
	}
	if p.Kind == "openai" {
		return true
	}
	if !r.peers.Fresh(name) {
		return false
	}
	loaded, free, known := r.peerSlotInfo(name, modelID)
	if known && loaded {
		return free
	}
	vram := r.modelVram(modelID)
	if vram > 0 && !r.peerFits(name, vram) {
		return false
	}
	return true
}

func (r *Router) peerSlotInfo(name, modelID string) (loaded, free, known bool) {
	t, _, _ := r.peers.Entry(name)
	if t == nil {
		return false, false, false
	}
	// A peer lists each instance of a model separately; any free one counts.
	for _, m := range t.LoadedModels {
		if m.ID != modelID {
			continue
		}
		loaded = true
		slots := m.Slots
		if slots <= 0 {
			slots = 1
		}
		if m.InFlight < slots {
			free = true
		}
	}
	return loaded, free, true
}

func (r *Router) modelVram(id string) int64 {
	if s := r.stanzaOf(id); s != nil {
		return r.launchStanza(instanceModel(id), s).VramMB
	}
	return 0
}

// peerEmptyHeadroomMB is how close idle-evicted free must be to the card
// total before we treat the GPU as empty enough to run that node's own
// stanza. nvidia-smi never reports 100% free (driver crumbs).
const peerEmptyHeadroomMB int64 = 2048

// peerFits reports whether cached peer telemetry shows a GPU that can take
// this model now, or after that peer evicts idle (not in-flight) occupants.
// Used only to pick a candidate; the peer admits for real. Local vram_mb is
// a hint, not a clamp-to-total: a 24GB node that lists the model still
// fits when its card is empty even if our stanza is 27GB.
func (r *Router) peerFits(name string, vramMB int64) bool {
	if vramMB <= 0 {
		return false
	}
	t, _, fresh := r.peers.Entry(name)
	if !fresh || t == nil {
		return false
	}
	for _, g := range t.GPUs {
		evictable := max(g.FreeIfIdleEvictedMB, g.FreeIfStaleEvictedMB, g.FreeMB)
		if evictable >= vramMB {
			return true
		}
		if g.TotalMB > 0 && evictable+peerEmptyHeadroomMB >= g.TotalMB {
			return true
		}
	}
	return false
}

// serveSpill tries peers that advertise the same model_id after a direct local
// id could not start. Incoming peer-proxied requests do not bounce
// (X-Model-Router-Peer).
func (r *Router) serveSpill(w http.ResponseWriter, req *http.Request, failedLocal string) bool {
	served, _, _ := r.walkPeers(w, req, "", failedLocal, false)
	return served
}

// serveSlotSpill sends a request to a peer that already has a free slot (or
// can admit a fresh load) when local occupancy is at --parallel. Incoming
// peer-proxied requests do not bounce. If nothing can take it, the caller
// queues on the local backend.
func (r *Router) serveSlotSpill(w http.ResponseWriter, req *http.Request, localID string) bool {
	if req.Header.Get("X-Model-Router-Peer") != "" {
		return false
	}
	served, _, _ := r.walkPeers(w, req, "", localID, true)
	return served
}

// servePeers serves a request that has no local model: the named peer first
// (empty for a mesh id), then the other router peers. When every peer refuses
// the client gets 503 with the last failure and the shortest Retry-After sent.
func (r *Router) servePeers(w http.ResponseWriter, req *http.Request, first, modelID string) {
	served, last, retry := r.walkPeers(w, req, first, modelID, false)
	if served {
		return
	}
	if retry > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((retry+time.Second-1)/time.Second)))
	}
	http.Error(w, last.Error(), http.StatusServiceUnavailable)
}

// walkPeers tries first (if set), then the peers rankPeers offers, until one
// writes a response. A refused load wrote nothing, so the next peer is tried;
// once a peer has written bytes the walk is over. An openai peer is a single
// hop: a failure there ends the walk. On failure it returns the last error and
// the shortest Retry-After any refusal sent (0 if none sent one).
func (r *Router) walkPeers(w http.ResponseWriter, req *http.Request, first, modelID string, slotSpill bool) (served bool, last error, retry time.Duration) {
	ranked, soonest := r.rankPeers(modelID, slotSpill)
	if first != "" {
		rest := ranked[:0:0]
		for _, c := range ranked {
			if c.Peer != first {
				rest = append(rest, c)
			}
		}
		ranked = rest
		if rem := r.peerCooling(first, modelID); rem > 0 && !r.peerIsOpenAI(first) {
			if soonest == 0 || rem < soonest {
				soonest = rem
			}
		} else {
			ranked = append([]Target{{Peer: first, PeerID: modelID}}, ranked...)
		}
	}
	// A no-load request may only reach a peer that already serves the model:
	// a paid upstream would receive the prompt, and a router peer that only
	// lists the model would be asked to cold-load it.
	if _, noLoad := req.Context().Value(noLoadKey{}).(bool); noLoad {
		kept := ranked[:0]
		for _, t := range ranked {
			if !r.peerIsOpenAI(t.Peer) && r.peerLoads(t.Peer, modelID) {
				kept = append(kept, t)
			}
		}
		ranked = kept
	}
	wantCaption, _ := r.localImageCaption(modelID)
	for _, t := range ranked {
		note := ""
		if wantCaption != "" && t.Peer != first && !r.peerMatchesImagePipeline(t.Peer, modelID, wantCaption) {
			note = " (fallback: no " + wantCaption + " caption)"
		}
		r.logger.Meshf("peer walk %s -> %s%s", modelID, t.Peer, note)
		err := r.proxyPeer(w, req, t.Peer, t.PeerID)
		if err == nil {
			return true, nil, 0
		}
		last = err
		var ref *peerRefusal
		if errors.As(err, &ref) && ref.retryAfter > 0 && (retry == 0 || ref.retryAfter < retry) {
			retry = ref.retryAfter
		}
		if r.peerIsOpenAI(t.Peer) {
			break
		}
	}
	if last == nil {
		// Nothing was asked: every router peer is inside a window it sent.
		last, retry = fmt.Errorf("no node can serve %q", modelID), soonest
		r.logger.Meshf("peer walk %s: no peer chosen (%s)", modelID, r.noPeerReason(modelID))
	}
	return false, last, retry
}

// noPeerReason says why each peer was left out of a walk.
func (r *Router) noPeerReason(modelID string) string {
	var out []string
	for _, p := range r.PeerList() {
		switch rem := r.peerCooling(p.Name, modelID); {
		case !r.peerHasModel(p, modelID):
			out = append(out, p.Name+": does not advertise it")
		case p.Kind != "openai" && rem > 0:
			out = append(out, fmt.Sprintf("%s: cooling for %ds", p.Name, int(rem.Seconds())))
		case p.Kind != "openai" && !r.peers.Fresh(p.Name):
			out = append(out, p.Name+": telemetry stale")
		default:
			out = append(out, p.Name+": refused")
		}
	}
	if len(out) == 0 {
		return "no peers configured"
	}
	return strings.Join(out, ", ")
}

// servePeer proxies to a peer, first asking it to load the model (the peer runs
// its own admission control — no split-brain).
func (r *Router) servePeer(w http.ResponseWriter, req *http.Request, peerName, peerModel string) {
	if err := r.proxyPeer(w, req, peerName, peerModel); err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	}
}

func (r *Router) proxyPeer(w http.ResponseWriter, req *http.Request, peerName, peerModel string) error {
	p := r.peerByName(peerName)
	if p == nil {
		return fmt.Errorf("unknown peer %q", peerName)
	}
	// OpenAI-kind peers (openrouter etc.) have no /_router control API and no
	// load step — the upstream serves the model id directly.
	if p.Kind != "openai" {
		if err := r.peerLoad(req.Context(), p, peerModel); err != nil {
			return err
		}
	}
	// Resolve a library voice on the way out, so a peer needs no copy of it.
	if isSynthesis(req) {
		if err := r.injectLibraryVoice(req, r.speechStanzaFor(peerModel)); err != nil {
			return err
		}
	}
	// The request may still name the model as "peerName/peerModel"; the peer
	// only knows its local id, so rewrite the model field before proxying
	// (llama-swap's ReplaceRequestModel does the same). The field rewritten is
	// the peer's configured body_field, not a hardcoded "model".
	if err := rewriteBodyModel(req, peerModel, p.BodyField); err != nil {
		return err
	}
	req.Header.Set("X-Model-Router-Peer", r.node)
	r.logger.Meshf("%s %s -> %s (%s)", req.Method, req.URL.Path, peerName, peerModel)
	r.proxyJobAware(w, req, Target{Peer: peerName, PeerID: peerModel}, p.BaseURL, peerModel, peerName)
	return nil
}

// rewriteBodyModel replaces the model field in a request body (or query) with
// the given id, restoring the body for downstream use. JSON bodies, and
// urlencoded or multipart forms, are rewritten to field (the peer's configured
// body_field), preserving all other fields and file parts. A "model" query
// param, which body_field does not cover, is rewritten on any method: the
// peer's matcher reads it on GETs and on multipart uploads.
func rewriteBodyModel(req *http.Request, newModel, field string) error {
	q := req.URL.Query()
	if q.Get("model") != "" {
		q.Set("model", newModel)
		req.URL.RawQuery = q.Encode()
	}
	ct := req.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		isForm := strings.Contains(ct, "multipart/form-data") ||
			strings.Contains(ct, "application/x-www-form-urlencoded")
		if !isForm {
			return nil
		}
		return editFormField(req, field, newModel)
	}
	return rewriteJSONModel(req, newModel, field)
}

// rewriteJSONModel sets field to newModel on a JSON object body; any other
// body is forwarded unchanged.
func rewriteJSONModel(req *http.Request, newModel, field string) error {
	if req.Body == nil {
		return nil
	}
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(req.Body); err != nil {
		return err
	}
	raw := buf.Bytes()
	if len(raw) == 0 {
		return nil
	}
	rewritten, ok := jsonSetField(raw, field, newModel)
	if !ok {
		req.Body = io.NopCloser(bytes.NewReader(raw))
		return nil
	}
	req.Body = io.NopCloser(bytes.NewReader(rewritten))
	req.ContentLength = int64(len(rewritten))
	return nil
}

// jsonSetField sets field to value on a JSON object. false means the bytes
// are not an object we can rewrite; callers forward them unchanged.
func jsonSetField(raw []byte, field, value string) ([]byte, bool) {
	var obj map[string]any
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, false
	}
	if obj == nil {
		obj = map[string]any{}
	}
	obj[field] = value
	out, err := json.Marshal(obj)
	if err != nil {
		return nil, false
	}
	return out, true
}

// peerLoad asks a peer to load a model. The peer's own admission control
// decides; we only use cached telemetry for *candidate* selection.
func (r *Router) peerLoad(ctx context.Context, p *config.Peer, modelID string) error {
	// A request already waiting on peers keeps one admit budget: its load
	// call must not outlive it.
	if d, ok := ctx.Value(admitDeadlineKey{}).(time.Time); ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, d)
		defer cancel()
	}
	body, _ := json.Marshal(map[string]string{"model_id": modelID})
	url := p.BaseURL + "/_router/load"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("peer %s load: %w", p.Name, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Model-Router-Peer", r.node)
	setPeerCredentials(req, p)
	resp, err := r.httpc.Do(req)
	if err != nil {
		return fmt.Errorf("peer %s load: %w", p.Name, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode != http.StatusOK {
		window := parseRetryAfter(resp.Header.Get("Retry-After"))
		r.notePeerLoad(p.Name, modelID, window)
		return &peerRefusal{
			msg:        fmt.Sprintf("peer %s rejected load of %s (%d)", p.Name, modelID, resp.StatusCode),
			retryAfter: window,
		}
	}
	r.notePeerLoad(p.Name, modelID, 0)
	return nil
}

// peerIsOpenAI is false for an unknown peer: a reload may have removed it
// since the caller picked it.
func (r *Router) peerIsOpenAI(name string) bool {
	p := r.peerByName(name)
	return p != nil && p.Kind == "openai"
}
