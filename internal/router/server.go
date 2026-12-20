package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// NewHandler builds the HTTP mux for the router.
func NewHandler(r *Router, logger *Logger) http.Handler {
	mux := http.NewServeMux()
	proxy := http.HandlerFunc(r.ServeHTTP)

	routes := []struct {
		pattern string
		h       http.HandlerFunc
	}{
		{"/_router/load", handleLoad(r)},
		{"/_router/unload", handleUnload(r)},
		{"/_router/reload", handleReload(r)},
		{"/_router/pause", handlePause(r, true)},
		{"/_router/pause/{model_id...}", handlePause(r, true)},
		{"/_router/resume", handlePause(r, false)},
		{"/_router/resume/{model_id...}", handlePause(r, false)},
		{"/_router/status", handleStatus(r)},
		{"/_router/backend-metrics", func(w http.ResponseWriter, req *http.Request) {
			writeJSON(w, map[string]any{"backends": r.BackendSummaries()})
		}},
		{"/_router/logs", func(w http.ResponseWriter, req *http.Request) {
			writeJSON(w, map[string]any{
				"entries":         logger.RecentLogs(300),
				"upstream":        logger.RecentUpstream(300),
				"mesh":            logger.RecentMesh(300),
				"backend_metrics": r.BackendMetrics(),
			})
		}},
		{"/_router/logs/{model_id...}", handleModelLogSnapshot(r, logger)},
		{"/logs", handleLogs(logger)},
		{"/logs/stream", handleLogStream(logger, "", "")},
		{"/logs/stream/proxy", handleLogStream(logger, streamProxy, "")},
		{"/logs/stream/upstream", handleLogStream(logger, streamUpstream, "")},
		{"/logs/stream/mesh", handleLogStream(logger, streamMesh, "")},
		{"/logs/stream/{model_id...}", handleModelLogStream(r, logger)},
		{"/_router/activity/{id}/thumb", handleActivityBlob(r)},
		{"/_router/activity/{id}/audio", handleActivityBlob(r)},
		{"/_router/activity/{id}/image/{side}/{n}", handleActivityBlob(r)},
		{"/_router/activity/stream", handleActivityStream(r)},
		{"/_router/activity/series", handleActivitySeries(r)},
		{"/_router/activity/{id}", handleActivityCapture(r)},
		{"/_router/activity", handleActivity(r)},
		{"/_router/telemetry", func(w http.ResponseWriter, req *http.Request) {
			writeJSON(w, r.TelemetrySnapshot())
		}},
		{"/ui", func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/ui/", http.StatusMovedPermanently)
		}},
		{"/ui/", func(w http.ResponseWriter, req *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, webUIHTML)
		}},
		{"/upstream", func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/ui/", http.StatusFound)
		}},
		{"/upstream/{path...}", handleUpstream(r)},
		{"/health", func(w http.ResponseWriter, req *http.Request) {
			fmt.Fprintln(w, "OK")
		}},
		{"/metrics", handleMetrics(r)},
		// Alias for the UI link: a fronting proxy may own /metrics but passes /_router/* through.
		{"/_router/metrics", handleMetrics(r)},
		{"/v1/models", handleModels(r)},
		// Prefixes cover OpenAI /v1, versionless /v, and sdapi. Exact natives
		// still need their own entries because they are not under those trees.
		// /v1/realtime upgrades to a websocket through this proxy (see
		// sessionWriter and answerUpgrade in realtime.go).
		{"/v1/{path...}", proxy},
		{"/v/{path...}", proxy},
		{"/sdapi/v1/", proxy},
		{"/rerank", proxy},
		{"/reranking", proxy},
		{"/infill", proxy},
		{"/completion", proxy},
		{"/props", proxy},
		{"/slots", proxy},
		{"/tokenize", proxy},
		{"/detokenize", proxy},
		{"/apply-template", proxy},
		{"/", handleRoot(r)},
	}
	for _, rt := range routes {
		mux.HandleFunc(rt.pattern, rt.h)
	}
	return mux
}

func handleStatus(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.probeUnknownContexts()
		inPlay := r.PeerList()
		peers := make(map[string]*Telemetry, len(inPlay))
		// Freshness is judged on this node's clock, not the peer's timestamp.
		fresh := make(map[string]bool, len(inPlay))
		for _, p := range inPlay {
			if t, _, ok := r.Peers().Entry(p.Name); t != nil {
				peers[p.Name] = t
				fresh[p.Name] = ok
			}
		}
		writeJSON(w, map[string]any{
			"node":        r.node,
			"models":      r.AllModelStatuses(),
			"telemetry":   r.TelemetrySnapshot(),
			"peers":       peers,
			"peers_fresh": fresh,
			"discovered":  r.DiscoveredPeers(),
			"reload":      r.reloadStatus(),
			"paused":      r.PauseState(),
			"jobs":        r.RunningJobs(),
		})
	}
}

func handleLoad(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id, ok := decodeModelID(w, req)
		if !ok || r.refuseUnshared(w, req, id) {
			return
		}
		if err := r.pausedRefusal(r.canonicalID(id)); err != nil {
			writePaused(w, err)
			return
		}
		if err := r.HandleLoad(req.Context(), id); err != nil {
			loadFailed(w, err)
			return
		}
		writeJSON(w, map[string]string{"status": "loaded"})
	}
}

func handleUnload(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id, ok := decodeModelID(w, req)
		if !ok {
			return
		}
		if err := r.Unload(id); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]string{"status": "unloaded"})
	}
}

// reloadStatus is the last reload's outcome for the UI; nil until one has run.
func (r *Router) reloadStatus() map[string]any {
	if r.reloader == nil {
		return nil
	}
	at, errMsg := r.reloader.LastReload()
	if at.IsZero() {
		return nil
	}
	return map[string]any{"at": at.Format(time.RFC3339), "ok": errMsg == "", "error": errMsg}
}

// handleReload runs the same validate-then-apply path as the file watch and
// SIGHUP, from the current config path. The body is ignored. A rejected file
// is 422 and leaves the running config as it was.
func handleReload(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.reloader == nil {
			http.Error(w, "config reload is not enabled", http.StatusServiceUnavailable)
			return
		}
		err := r.reloader.Reload()
		out := r.reloadStatus()
		if out == nil {
			out = map[string]any{}
		}
		if err != nil {
			out["status"] = "rejected"
			writeJSONStatus(w, http.StatusUnprocessableEntity, out)
			return
		}
		out["status"] = "reloaded"
		writeJSON(w, out)
	}
}

// maxControlBodyBytes caps the JSON body of /_router/load and /_router/unload.
const maxControlBodyBytes = 1 << 20

func decodeModelID(w http.ResponseWriter, req *http.Request) (string, bool) {
	var body struct {
		ModelID string `json:"model_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, req.Body, maxControlBodyBytes)).Decode(&body); err != nil || body.ModelID == "" {
		http.Error(w, "model_id required", http.StatusBadRequest)
		return "", false
	}
	return body.ModelID, true
}

func handleModels(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.probeUnknownContexts()
		created := time.Now().Unix()
		statuses := r.LocalModelStatuses()
		data := make([]map[string]any, 0, len(statuses))
		for _, ms := range statuses {
			rec := map[string]any{
				"id":           ms.ID,
				"object":       "model",
				"created":      created,
				"owned_by":     "model-router",
				"capabilities": publishedCaps(ms.Capabilities),
				"meta":         map[string]any{"modelrouter": map[string]any{"type": "model", "origin": ms.Origin}},
				"status":       map[string]any{"value": ms.State},
			}
			if ms.Name != "" {
				rec["name"] = ms.Name
			}
			if ms.CloneMode != "" {
				rec["clone_mode"] = ms.CloneMode
			}
			if ms.PathDefault {
				rec["path_default"] = true
			}
			addPublishedMeta(rec, r.publishedMeta(ms))
			data = append(data, rec)
		}
		writeJSON(w, map[string]any{"object": "list", "data": data})
	}
}

// handleUpstream reverse-proxies to a local backend after stripping
// /upstream/{model_id}, same as llama-swap's /upstream/:model_id/*.
func handleUpstream(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		id, upPath, slash := splitUpstreamPath(req.URL.Path)
		if id == "" {
			http.Redirect(w, req, "/ui/", http.StatusFound)
			return
		}
		ref := resolveRef(id, r.cfg())
		if ref.Local == "" {
			http.Error(w, fmt.Sprintf("unknown local model %q", id), http.StatusNotFound)
			return
		}
		if r.refuseUnshared(w, req, ref.Local) {
			return
		}
		if !slash {
			http.Redirect(w, req, "/upstream/"+id+"/", http.StatusFound)
			return
		}
		req.URL.Path = upPath
		if err := r.proxyLocal(w, req, ref.Local); err != nil {
			loadFailed(w, err)
		}
	}
}

func splitUpstreamPath(path string) (id, upPath string, hadSlash bool) {
	rest := strings.TrimPrefix(path, "/upstream")
	rest = strings.TrimPrefix(rest, "/")
	if rest == "" {
		return "", "", false
	}
	id, after, hadSlash := strings.Cut(rest, "/")
	if !hadSlash {
		return id, "", false
	}
	if after == "" {
		return id, "/", true
	}
	return id, "/" + after, true
}

func handleRoot(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Query().Get("model") != "" {
			r.ServeHTTP(w, req)
			return
		}
		if req.Method == http.MethodGet || req.Method == http.MethodHead {
			http.Redirect(w, req, "/ui/", http.StatusFound)
			return
		}
		http.NotFound(w, req)
	}
}

// handleLogs serves the buffered combined log as plain text; browsers are sent
// to the UI instead.
func handleLogs(logger *Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if strings.Contains(req.Header.Get("Accept"), "text/html") {
			http.Redirect(w, req, "/ui/", http.StatusFound)
			return
		}
		history, _, cancel := logger.Subscribe("", "")
		cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		for _, line := range history {
			fmt.Fprintln(w, line)
		}
	}
}

// handleModelLogStream streams one model's backend output. Ids may contain
// slashes. A model literally named proxy, upstream or mesh is shadowed by the
// filter paths.
func handleModelLogStream(r *Router, logger *Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		id := req.PathValue("model_id")
		if r.cfg().Stanza(id) == nil {
			http.Error(w, "unknown model id: "+id, http.StatusNotFound)
			return
		}
		handleLogStream(logger, "", id)(w, req)
	}
}

// handleModelLogSnapshot serves one model's log history as JSON for the UI's
// polling fallback: a proxy that buffers chunked text/plain never answers
// /logs/stream/{model_id}, and the combined snapshot has no per-model lines.
// Ids may contain slashes, same as the stream path.
func handleModelLogSnapshot(r *Router, logger *Logger) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		id := req.PathValue("model_id")
		if r.cfg().Stanza(id) == nil {
			http.Error(w, "unknown model id: "+id, http.StatusNotFound)
			return
		}
		lines, _, cancel := logger.Subscribe("", id)
		cancel()
		writeJSON(w, map[string]any{"model": id, "lines": lines})
	}
}

// handleLogStream holds the connection open, sends history first (unless
// ?no-history is present), then flushes each new line as it is logged.
func handleLogStream(logger *Logger, stream, model string) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		history, live, cancel := logger.Subscribe(stream, model)
		defer cancel()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		if _, skip := req.URL.Query()["no-history"]; !skip {
			for _, line := range history {
				fmt.Fprintln(w, line)
			}
		}
		fl.Flush()
		for {
			select {
			case <-req.Context().Done():
				return
			case line, ok := <-live:
				if !ok {
					return
				}
				fmt.Fprintln(w, line)
				fl.Flush()
			}
		}
	}
}

func writeJSON(w http.ResponseWriter, v any) {
	writeJSONStatus(w, http.StatusOK, v)
}

func writeJSONStatus(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
