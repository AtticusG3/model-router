package router

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// activityProgressEvery is how often the Activity stream sends the running
// requests, here and on peers. A var so tests can shorten it.
var activityProgressEvery = time.Second

// liveRow is a running request on the Activity stream. Node names the peer
// running it; empty for this node.
type liveRow struct {
	InProgressEntry
	Node string `json:"node,omitempty"`
}

// peerRow is a peer request the stream showed running, now finished, built
// from the summary in the peer's telemetry recent list.
type peerRow struct {
	ActivityEntry
	Node    string `json:"node"`
	PeerURL string `json:"peer_url,omitempty"`
}

// streamProgress returns the requests running here and on fresh peers, plus a
// finished row for each peer request in seen that has moved to the peer's
// recent list. seen is left holding the peer requests running now.
func (r *Router) streamProgress(seen map[string]liveRow) ([]liveRow, []peerRow) {
	rows := []liveRow{}
	for _, e := range r.activity.InProgress() {
		rows = append(rows, liveRow{InProgressEntry: e})
	}
	var done []peerRow
	now := map[string]liveRow{}
	peers := r.PeerList()
	tel := map[string]*Telemetry{}
	for _, p := range peers {
		if t, _, fresh := r.peers.Entry(p.Name); fresh {
			tel[p.Name] = t
		}
	}
	for _, p := range peers {
		t := tel[p.Name]
		if t == nil {
			// A stale peer's rows drop out without a finish; the page marks them lost.
			continue
		}
		key := func(id int) string { return p.Name + "/" + strconv.Itoa(id) }
		for _, e := range t.InProgress {
			// A request forwarded between this node and the peer already has
			// its local row, and one a fresh peer forwarded has that peer's
			// row, so it shows once.
			if e.FromPeer == r.node || e.Target == r.node || tel[e.FromPeer] != nil {
				continue
			}
			// The peer's own clients are "local" there; here they came from that peer.
			e.Origin = cmp.Or(e.FromPeer, p.Name)
			row := liveRow{InProgressEntry: e, Node: p.Name}
			rows = append(rows, row)
			now[key(e.ID)] = row
		}
		for _, e := range t.Recent {
			was, ok := seen[key(e.ID)]
			if _, running := now[key(e.ID)]; !ok || running {
				continue
			}
			done = append(done, peerRow{ActivityEntry: ActivityEntry{
				ID: e.ID, Timestamp: was.Started, Model: e.Model, Target: e.Target, Method: was.Method,
				Path: e.Path, Status: e.Status, DurationMs: e.DurationMs, TTFTMs: was.TTFTMs,
				Tokens: TokenStats{CompletionTokens: e.Tokens}, FromPeer: e.FromPeer,
				Origin: cmp.Or(e.FromPeer, p.Name),
			}, Node: p.Name, PeerURL: p.BaseURL})
		}
	}
	clear(seen)
	maps.Copy(seen, now)
	return rows, done
}

func handleActivity(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Running before finished: a request ending in between then shows in
		// both lists under one id, never in neither.
		a := r.Activity()
		running := a.InProgress()
		writeJSON(w, map[string]any{"entries": a.List(), "in_progress": running, "stored": a.Stored()})
	}
}

// handleActivityStream is the Activity page's live feed (SSE): a snapshot
// event shaped like GET /_router/activity, a done event per recorded row, and
// a progress event with the running requests here and on peers whenever that
// list changes. A peer request seen running gets a done event when it shows in
// the peer's recent list.
func handleActivityStream(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		fl, ok := w.(http.Flusher)
		if !ok {
			http.Error(w, "streaming unsupported", http.StatusInternalServerError)
			return
		}
		a := r.Activity()
		// Subscribe first: a request that finishes after it arrives as a done
		// event, so nothing in the snapshot's in_progress list is left running.
		rows, live, cancel := a.Subscribe()
		defer cancel()
		running := a.InProgress()
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no")
		send := func(event string, v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
			fl.Flush()
		}
		send("snapshot", map[string]any{"entries": rows, "in_progress": running, "stored": a.Stored()})
		seen := map[string]liveRow{}
		var last []byte
		progress := func() {
			// Read the running list, then send the rows recorded so far: record
			// drops a running entry and queues its row under one lock, so a
			// request that finishes in between goes out as done first and never
			// looks lost for a moment.
			rows, done := r.streamProgress(seen)
			for len(live) > 0 {
				send("done", <-live)
			}
			for _, d := range done {
				send("done", d)
			}
			if b, _ := json.Marshal(map[string]any{"in_progress": rows}); !bytes.Equal(b, last) {
				last = b
				fmt.Fprintf(w, "event: progress\ndata: %s\n\n", b)
				fl.Flush()
			}
		}
		progress()
		tick := time.NewTicker(activityProgressEvery)
		defer tick.Stop()
		for {
			select {
			case <-req.Context().Done():
				return
			case <-tick.C:
				progress()
			case e, ok := <-live:
				if !ok {
					return
				}
				send("done", e)
			}
		}
	}
}

func parseActivityID(w http.ResponseWriter, req *http.Request) (int, bool) {
	if req.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return 0, false
	}
	id, err := strconv.Atoi(req.PathValue("id"))
	if err != nil || id < 1 {
		http.Error(w, "invalid activity id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func handleActivityCapture(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodDelete {
			id, err := strconv.Atoi(req.PathValue("id"))
			if err != nil || id < 1 {
				http.Error(w, "invalid activity id", http.StatusBadRequest)
				return
			}
			if !r.Activity().DeleteCapture(id) {
				http.Error(w, "capture not found", http.StatusNotFound)
				return
			}
			writeJSON(w, map[string]any{"status": "deleted", "id": id})
			return
		}
		id, ok := parseActivityID(w, req)
		if !ok {
			return
		}
		cap, ok := r.Activity().Capture(id)
		if !ok {
			http.Error(w, "capture not found", http.StatusNotFound)
			return
		}
		writeJSON(w, cap)
	}
}

// handleActivityBlob serves the row's image thumbnail or speech audio, the one
// blob a capture keeps, or with {side} and {n} one stored image preview.
func handleActivityBlob(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		id, ok := parseActivityID(w, req)
		if !ok {
			return
		}
		var data []byte
		var ct string
		if side := req.PathValue("side"); side != "" {
			s := slices.Index(previewSides, side)
			n, err := strconv.Atoi(req.PathValue("n"))
			if s < 0 || err != nil {
				http.Error(w, "invalid image", http.StatusBadRequest)
				return
			}
			data, ct, ok = r.Activity().Preview(id, s, n)
		} else {
			data, ct, ok = r.Activity().Blob(id)
		}
		if !ok {
			http.Error(w, "not captured", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", ct)
		// The capture lives until the ring evicts it, so a short cache is safe.
		w.Header().Set("Cache-Control", "private, max-age=600")
		_, _ = w.Write(data)
	}
}

// handleActivitySeries serves hourly per-model totals for the Activity charts:
// requests, errors, tokens and queue / prefill / decode time. ?hours= picks
// the window (default 24, at most 14 days).
func handleActivitySeries(r *Router) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		hours := 24
		if v := req.URL.Query().Get("hours"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > int(seriesKeep/time.Hour) {
				http.Error(w, "hours must be 1 to 336", http.StatusBadRequest)
				return
			}
			hours = n
		}
		since := time.Now().Add(-time.Duration(hours-1) * time.Hour)
		writeJSON(w, map[string]any{"hours": hours, "buckets": r.Activity().Series(since)})
	}
}
