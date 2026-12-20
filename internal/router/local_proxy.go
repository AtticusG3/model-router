package router

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"model-router/internal/config"
)

// localCanServe reports whether s is up (or starting) here, or could be
// admitted by evicting occupants that are not mid-request.
func (r *Router) localCanServe(s *config.Stanza) bool {
	if s == nil {
		return false
	}
	r.mu.Lock()
	live := len(r.liveInstancesLocked(s)) > 0
	r.mu.Unlock()
	if live {
		return true
	}
	key := instanceKey(s.ModelID, 0)
	for n := 1; n <= s.VariantCount(); n++ {
		if r.ledger.CanAdmit(key, s.Variant(n)) {
			return true
		}
	}
	var evict []string
	blocked := false
	seen := map[string]bool{}
	for _, gpu := range stanzaGPUs(s) {
		for _, id := range r.ledger.occupantsOnGPU(gpu, key) {
			if seen[id] {
				continue
			}
			seen[id] = true
			if o := r.stanzaOf(id); o != nil && o.Pin {
				continue // never evicted; canEventuallyAdmit counts its room as gone
			}
			if r.protected(id) {
				blocked = true
				continue
			}
			evict = append(evict, id)
		}
	}
	if r.ledger.CanAdmitEvicting(key, s, evict) {
		return true
	}
	// nvidia-smi free can stay below vram_mb after idle eviction until the
	// process dies. If nothing is generating, wait/evict locally instead of 503.
	return !blocked && r.canEventuallyAdmit(s)
}

func (r *Router) serveLocalTarget(w http.ResponseWriter, req *http.Request, modelID string) {
	if r.refuseUnshared(w, req, modelID) {
		return
	}
	incomingPeer := req.Header.Get("X-Model-Router-Peer") != ""
	s := r.cfg().Stanza(modelID)
	// A paused model takes no new work here. A client's request goes to a
	// peer that has the model; a peer's request, or one no peer takes, gets
	// 503 with Retry-After. Requests already running are not touched.
	if err := r.pausedRefusal(modelID); err != nil {
		if !incomingPeer && r.serveSpill(w, req, modelID) {
			return
		}
		writePaused(w, err)
		return
	}
	// One admit budget for the whole local path: a sibling retry after the
	// first slot wait times out must not start a second full wait.
	if s != nil && s.APIType == config.APITypeSpeech && isSynthesis(req) {
		if _, ok := req.Context().Value(admitDeadlineKey{}).(time.Time); !ok {
			req = req.WithContext(context.WithValue(req.Context(), admitDeadlineKey{}, time.Now().Add(r.cfg().AdmitTimeout())))
		}
	}
	// auto offers a blocked request to a peer at once. on_failure and never
	// skip both early spills and wait for local admission instead.
	earlySpill := !incomingPeer && s != nil && peerSpillAuto(s)
	// If this GPU cannot admit now, try an idle peer before waiting locally.
	if earlySpill && !r.localCanServe(s) && r.spillWhileBlocked(w, req, s) {
		return
	}
	// A free slot on a running instance, or a new instance on a free GPU,
	// beats sending the request off-node.
	if !incomingPeer && s != nil {
		if key, ok := r.acquireInstance(s, false); ok {
			err := r.proxyLocalHeld(w, req, key)
			r.releaseOccupancy(Target{Local: key})
			if err == nil {
				return
			}
			if r.hasLiveSibling(key) && r.proxyLocal(w, req, modelID) == nil {
				return
			}
			if r.serveSpillAfterLocalFailure(w, req, modelID, s, err) {
				return
			}
			loadFailed(w, err)
			return
		}
	}
	if earlySpill && r.serveSlotSpill(w, req, modelID) {
		return
	}
	if err := r.proxyLocal(w, req, modelID); err != nil {
		if !incomingPeer && r.serveSpillAfterLocalFailure(w, req, modelID, s, err) {
			return
		}
		loadFailed(w, err)
	}
}

// peerSpillAuto reports whether s spills before trying local admission. An
// unset field is auto (config.Parse sets it, but tests build stanzas directly).
func peerSpillAuto(s *config.Stanza) bool {
	return s == nil || s.PeerSpill == "" || s.PeerSpill == config.PeerSpillAuto
}

// serveSpillAfterLocalFailure walks to a peer after a local start or proxy
// error, when s's peer_spill allows it. auto walks on any failure (today's
// behaviour). on_failure walks only when the local copy cannot serve here: a
// hard start failure, an open start cooldown, or an admit timeout. never also
// skips the hard-failure walk, so the client gets this node's 503; an admit
// timeout still walks.
func (r *Router) serveSpillAfterLocalFailure(w http.ResponseWriter, req *http.Request, modelID string, s *config.Stanza, err error) bool {
	if !peerSpillAuto(s) {
		switch s.PeerSpill {
		case config.PeerSpillOnFailure:
			if !localStartCannotServe(err) {
				return false
			}
		case config.PeerSpillNever:
			var ae *admitError
			if !errors.As(err, &ae) {
				return false
			}
		}
	}
	return r.serveSpill(w, req, modelID)
}

// localStartCannotServe reports whether err means this node cannot run the
// model here within the admit budget: the child died or timed out, its start
// cooldown is open, or no GPU room came free in time.
func localStartCannotServe(err error) bool {
	var cd *startCooldownError
	var ae *admitError
	return hardStartFailure(err) || errors.As(err, &cd) || errors.As(err, &ae)
}

// admitDeadlineKey carries the end of a request's admit budget in its context,
// so time spent waiting on peers is not given again to the local admission wait.
type admitDeadlineKey struct{}

// noLoadKey marks an in-process router request that may only use a model that
// is already running. The serving path loads a stopped local model on demand
// otherwise.
type noLoadKey struct{}

// spillRetryInterval is how often a request that local VRAM cannot take asks
// the peers again. A var so tests can shorten it.
var spillRetryInterval = 3 * time.Second

// spillWhileBlocked keeps offering req to peers until one serves it, local
// room opens (false: carry on locally), the client goes, or the admit timeout
// ends (503 with Retry-After). True means the response is written.
func (r *Router) spillWhileBlocked(w http.ResponseWriter, req *http.Request, s *config.Stanza) bool {
	snap, err := r.snapshotBody(req, r.cfg().RequestBodyLimit(s.ModelID))
	if err != nil {
		r.writeBodyError(w, req, err)
		return true
	}
	// No deferred cleanup here: on false the local path still reads the body,
	// so a spooled one is removed by the request's cleanup hook (snapshotBody
	// registers it) when ServeHTTP ends.
	// Every attempt, and the local path after it, starts from the original
	// body: an earlier attempt may have read it or rewritten its model field.
	// install only fails if the spool vanished; the request then carries no body.
	resetBody := func() { _ = snap.install(req) }
	deadline := time.Now().Add(r.cfg().AdmitTimeout())
	// One admit budget for the peer walk and the local admit that follows:
	// peer loads and the local wait both read it from the request.
	*req = *req.WithContext(context.WithValue(req.Context(), admitDeadlineKey{}, deadline))
	var askedPeers time.Time
	for {
		if time.Since(askedPeers) >= spillRetryInterval {
			askedPeers = time.Now()
			resetBody()
			if r.serveSpill(w, req, s.ModelID) {
				return true
			}
		}
		resetBody()
		if r.localCanServe(s) {
			return false
		}
		if time.Now().After(deadline) {
			r.logger.Warnf("no room for %s here and no peer took it; giving up", s.ModelID)
			loadFailed(w, &admitError{fmt.Sprintf("no GPU can take %s now and no peer served it", s.ModelID)})
			return true
		}
		// Wake on the occupancy poke (or the 200 ms fallback) like waitAdmit,
		// so room that opens locally is taken at once rather than on the next
		// poll; the peers are still asked again every spillRetryInterval.
		if err := r.waitAdmit(req.Context()); err != nil {
			return true
		}
	}
}

// serveLocal proxies to a local backend, spawning it if needed.
func (r *Router) serveLocal(w http.ResponseWriter, req *http.Request, modelID string) {
	if err := r.proxyLocal(w, req, modelID); err != nil {
		loadFailed(w, err)
	}
}

// proxyLocal serves req on the best instance of modelID, queueing on the
// least-loaded one when every instance is busy.
func (r *Router) proxyLocal(w http.ResponseWriter, req *http.Request, modelID string) error {
	s := r.cfg().Stanza(modelID)
	if s == nil {
		return fmt.Errorf("unknown local model %q", modelID)
	}
	var key string
	if s.APIType == config.APITypeTranscription {
		var err error
		if key, err = r.waitFreeSlot(req.Context(), s); err != nil {
			return err
		}
	} else {
		var ok bool
		if key, ok = r.acquireInstance(s, true); !ok {
			return fmt.Errorf("router shutting down")
		}
	}
	defer r.releaseOccupancy(Target{Local: key})
	return r.proxyLocalHeld(w, req, key)
}

// backendPathKey carries a request's path after the stanza's path_rewrite.
type backendPathKey struct{}

// waitFreeSlot takes a slot on s without overbooking it, waiting up to the
// request's admit budget. A transcription backend runs one upload at a time
// and holds each one it has accepted in memory, so extra uploads wait here,
// unread, rather than queue on the backend. Past the budget it is a 503 with
// Retry-After, like any other admit wait.
func (r *Router) waitFreeSlot(ctx context.Context, s *config.Stanza) (string, error) {
	deadline := time.Now().Add(r.cfg().AdmitTimeout())
	if d, ok := ctx.Value(admitDeadlineKey{}).(time.Time); ok && d.Before(deadline) {
		deadline = d
	}
	for {
		if key, ok := r.acquireInstance(s, false); ok {
			return key, nil
		}
		if time.Now().After(deadline) {
			return "", &admitError{fmt.Sprintf("every slot of %s is busy", s.ModelID)}
		}
		if err := r.waitAdmit(ctx); err != nil {
			return "", err
		}
	}
}

// proxyLocalHeld loads instance key if needed and proxies to it. The caller
// already holds an occupancy slot on key.
func (r *Router) proxyLocalHeld(w http.ResponseWriter, req *http.Request, key string) error {
	if r.cfg().StreamLoadProgress && wantsStream(req) {
		lw := &loadStream{ResponseWriter: w}
		err := r.loadReportingProgress(lw, req, key)
		if err != nil && lw.started {
			// The 200 is already out, so a spill or http.Error cannot follow.
			lw.fail(err)
			return nil
		}
		if err != nil {
			return err
		}
		w = lw
	} else if _, err := r.load(req.Context(), key, true, true); err != nil {
		return err
	}
	r.mu.Lock()
	m := r.managed[key]
	r.mu.Unlock()
	if m == nil || m.State() != StateRunning {
		return fmt.Errorf("model failed to start")
	}
	m.markUsed()
	defer m.markUsed()
	if s := r.stanzaOf(key); s != nil {
		if s.APIType == config.APITypeSpeech && isSynthesis(req) {
			release, err := r.takeSpeechSlot(req.Context(), key, s.SlotCount())
			if err != nil {
				return err
			}
			defer release()
		}
		// An img2img body may carry an `outpaint` field, and that rewrite must
		// reach every image stanza, not only the ones with an image_pipeline
		// (#200). Other requests keep the plain proxy path.
		if s.ImagePipeline != nil || (s.APIType == config.APITypeImage && req.URL.Path == "/sdapi/v1/img2img") {
			r.proxyImage(w, req, Target{Local: key}, m, m.proxy(), key, r.node, s)
			return nil
		}
		if s.APIType == config.APITypeSpeech && isSynthesis(req) {
			if err := r.injectLibraryVoice(req, s); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return nil
			}
		}
		if s.APIType == config.APITypeTranscription {
			w = &transcriptionWriter{ResponseWriter: w}
		}
		// Recommended sampling values fill only what the client left out.
		// This runs on the node that serves the model, so a spilled request
		// gets the serving stanza's defaults.
		if !r.applySamplingDefaults(w, req, s) {
			return nil
		}
		// The rewrite rides on the context so activity and metrics keep the
		// client's path; only proxyTo's Director sends the backend's.
		if p := s.BackendPath(req.URL.Path); p != req.URL.Path {
			req = req.WithContext(context.WithValue(req.Context(), backendPathKey{}, p))
		}
		if s.RequestTimeoutSeconds > 0 {
			ctx, cancel := context.WithTimeout(req.Context(), time.Duration(s.RequestTimeoutSeconds)*time.Second)
			defer cancel()
			req = req.WithContext(ctx)
		}
		if isSystemOne(req, s) {
			req = req.WithContext(context.WithValue(req.Context(), decisionReplyKey{}, s.ModelID))
		}
	}
	r.proxyJobAware(w, req, Target{Local: key}, m.proxy(), key, r.node)
	return nil
}

// originMatchesHost reports whether an Origin header addresses host. Only
// that origin (plus a request with no Origin) may have its site-context
// headers stripped; a malformed or opaque "null" origin never matches.
func originMatchesHost(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, host)
}

// transcriptionWriter gives a text transcript the type the OpenAI API
// specifies. whisper-server answers text as text/html and srt as
// application/x-subrip, which clients and browsers would treat as markup.
type transcriptionWriter struct{ http.ResponseWriter }

func (w *transcriptionWriter) WriteHeader(code int) {
	if code >= 200 && code < 300 {
		ct, _, _ := strings.Cut(w.Header().Get("Content-Type"), ";")
		switch strings.TrimSpace(ct) {
		case "text/html", "application/x-subrip", "text/vtt":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *transcriptionWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush keeps a streamed transcript flushing through the wrappers that test
// for http.Flusher.
func (w *transcriptionWriter) Flush() {
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// beginProxy starts the in-flight metric and Activity capture for one client
// request. A caller that retries holds one pair for the whole exchange, so the
// request is counted and logged once. done is always safe to call.
func (r *Router) beginProxy(w http.ResponseWriter, req *http.Request, model, target string) (http.ResponseWriter, func()) {
	var sw *sessionWriter
	if isWebsocketUpgrade(req) {
		sw = &sessionWriter{ResponseWriter: w, r: r, model: instanceModel(model)}
		w = sw
	}
	wrapped, done := r.wrapProxy(w, req, model, target)
	finish := func() {
		if r.metrics != nil {
			r.metrics.DecInflight()
		}
		done()
		if sw != nil {
			sw.end()
		}
	}
	if r.metrics != nil {
		r.metrics.IncInflight()
	}
	return wrapped, finish
}

// proxyTo reverse-proxies the request to baseURL, preserving path and body and
// streaming SSE responses. Buffering is disabled for streaming.
func (r *Router) proxyTo(w http.ResponseWriter, req *http.Request, baseURL, model, target string) {
	wrapped, done := r.beginProxy(w, req, model, target)
	defer done()
	r.proxyToWriter(wrapped, req, baseURL, model, target)
}

// proxyToWriter is proxyTo without the per-request metrics and Activity
// capture; its caller owns one beginProxy pair for the whole exchange.
func (r *Router) proxyToWriter(w http.ResponseWriter, req *http.Request, baseURL, model, target string) {
	u, err := url.Parse(baseURL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// The matcher left r.Body on the prepared request body: in-memory JSON, a
	// stream (prefix plus the rest of the client body), or a temp file. The
	// ReverseProxy streams it to the backend without another full copy.
	rt := r
	proxy := &httputil.ReverseProxy{
		Director: func(r *http.Request) {
			r.URL.Scheme = u.Scheme
			r.URL.Host = u.Host
			r.Host = u.Host
			// Keep the original path (peer router / backend routes on it),
			// unless the stanza's path_rewrite gave the backend's own.
			r.URL.Path = req.URL.Path
			if p, ok := req.Context().Value(backendPathKey{}).(string); ok {
				r.URL.Path, r.URL.RawPath = p, ""
			}
			r.URL.RawQuery = req.URL.RawQuery
			// The System One reply check reads the body, so let the Transport
			// negotiate gzip itself and hand back a decoded reply.
			if _, ok := req.Context().Value(decisionReplyKey{}).(string); ok {
				r.Header.Del("Accept-Encoding")
			}
			// This router is the browser trust boundary. It vouches only for a
			// request with no Origin (a non-browser client) or one from its own
			// /ui/ page (Origin host equals the request host). Those lose the
			// site-context headers, so a backend or peer does not read the
			// proxied call as cross-site. Any other Origin stays in place, so a
			// backend still refuses a foreign page. r is ReverseProxy's clone,
			// so the Activity capture records the headers as received.
			rt.scrubTraceHeaders(r, target)
			setPeerCredentials(r, rt.peerForTarget(target))
			// A no-capture client stays no-capture on the peer; a local
			// backend never sees the mark.
			if rt.peerForTarget(target) != nil {
				markNoCapture(r, rt.noCapture(req))
			} else {
				r.Header.Del(noCaptureHeader)
			}
			if origin := r.Header.Get("Origin"); origin == "" || originMatchesHost(origin, req.Host) {
				for h := range r.Header {
					if h == "Origin" || h == "Referer" || strings.HasPrefix(h, "Sec-Fetch-") {
						r.Header.Del(h)
					}
				}
			}
		},
		// Flush every chunk: SSE, streamed TTS audio and other media start
		// reaching the client before the backend ends.
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			// A chunked upload ran past the cap mid-stream (limitBody): the
			// backend request was cut off, so the client gets 413, not 502.
			if errors.Is(err, errBodyTooLarge) {
				http.Error(w, err.Error(), http.StatusRequestEntityTooLarge)
				return
			}
			if errors.Is(err, errBadMultipart) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if errors.Is(err, context.DeadlineExceeded) {
				http.Error(w, "upstream timed out: "+err.Error(), http.StatusGatewayTimeout)
				return
			}
			http.Error(w, "upstream error: "+err.Error(), http.StatusBadGateway)
		},
	}
	if model, ok := req.Context().Value(decisionReplyKey{}).(string); ok {
		proxy.ModifyResponse = checkDecisionReply(model)
	}
	// Tell any fronting proxy (nginx on gareth) not to buffer SSE.
	w.Header().Set("X-Accel-Buffering", "no")
	proxy.ServeHTTP(w, req)
}
