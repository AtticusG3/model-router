package router

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"sync"
	"time"
)

// pauseRetryAfter is the Retry-After sent while a model is paused: a pause
// is an operator action of unknown length, so clients back off for a minute.
const pauseRetryAfter = 60

// PauseState is what is paused on this node: the whole node, and/or single
// models. It is published in status and telemetry and kept in the state file.
type PauseState struct {
	Node   bool     `json:"node"`
	Models []string `json:"models"`
}

// pauses guards the pause state. It is not part of the config, so a reload
// never resumes anything.
type pauses struct {
	mu     sync.Mutex
	node   bool
	models map[string]bool
	file   string
}

// pausedError is a request refused because its model or the node is paused.
type pausedError struct{ what string }

func (e *pausedError) Error() string {
	return e.what + " is paused on this node; retry later or use another node"
}

// PauseState is a copy of what is paused now.
func (r *Router) PauseState() PauseState {
	r.pause.mu.Lock()
	defer r.pause.mu.Unlock()
	st := PauseState{Node: r.pause.node, Models: []string{}}
	for id := range r.pause.models {
		st.Models = append(st.Models, id)
	}
	sort.Strings(st.Models)
	return st
}

// pausedRefusal is a non-nil error when modelID may not start new work here.
func (r *Router) pausedRefusal(modelID string) error {
	r.pause.mu.Lock()
	defer r.pause.mu.Unlock()
	if r.pause.node {
		return &pausedError{"this node"}
	}
	if r.pause.models[instanceModel(modelID)] {
		return &pausedError{instanceModel(modelID)}
	}
	return nil
}

// setPause pauses (on) or resumes the node (id "") or one model, then saves
// the state. The change applies to the next request; running ones finish.
func (r *Router) setPause(id string, on bool) error {
	r.pause.mu.Lock()
	if id == "" {
		r.pause.node = on
	} else if on {
		if r.pause.models == nil {
			r.pause.models = map[string]bool{}
		}
		r.pause.models[id] = true
	} else {
		delete(r.pause.models, id)
	}
	r.pause.mu.Unlock()
	return r.savePause()
}

// savePause writes the pause state to the state file, if one is set. The
// write is atomic (temp file and rename), so a crash leaves the old state.
func (r *Router) savePause() error {
	path := r.pause.file
	if path == "" {
		return nil
	}
	raw, err := json.Marshal(r.PauseState())
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// loadPause restores the pause state from path at start-up. A missing file is
// an empty state; a broken one is logged and treated as empty, so a bad file
// never stops the router serving.
func (r *Router) loadPause(path string) {
	r.pause.file = path
	if path == "" {
		return
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	var st PauseState
	if err == nil {
		err = json.Unmarshal(raw, &st)
	}
	if err != nil {
		r.logger.Warnf("pause state %s unreadable, starting unpaused: %v", path, err)
		return
	}
	r.pause.mu.Lock()
	r.pause.node = st.Node
	r.pause.models = map[string]bool{}
	for _, id := range st.Models {
		r.pause.models[id] = true
	}
	r.pause.mu.Unlock()
	if st.Node || len(st.Models) > 0 {
		r.logger.Infof("pause state restored from %s: node=%v models=%v", path, st.Node, st.Models)
	}
}

// writePaused answers a refused request: 503 with Retry-After.
func writePaused(w http.ResponseWriter, err error) {
	w.Header().Set("Retry-After", strconv.Itoa(pauseRetryAfter))
	http.Error(w, err.Error(), http.StatusServiceUnavailable)
}

// unloadWhenDrained unloads id once no request is running on it, giving up
// if it is resumed first or the router shuts down.
func (r *Router) unloadWhenDrained(id string) {
	for {
		if r.pausedRefusal(id) == nil {
			return
		}
		if r.inFlight(id) == 0 {
			if err := r.Unload(id); err == nil {
				r.logger.Infof("paused %s unloaded after its last request", id)
			}
			return
		}
		select {
		case <-r.shutdown:
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// inFlight is the number of requests running on every instance of id.
func (r *Router) inFlight(id string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for k, c := range r.occupancy {
		if instanceModel(k) == id {
			n += c
		}
	}
	return n
}

// modelState is the state of id's first instance; StateStopped if none.
func (r *Router) modelState(id string) ProcessState {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, m := range r.managed {
		if instanceModel(k) == id && m != nil {
			return m.State()
		}
	}
	return StateStopped
}

// handlePause serves POST /_router/pause[/{model_id}] and the resume pair.
// ?unload=true on a pause unloads each affected model once its last running
// request ends.
func handlePause(r *Router, on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		id := req.PathValue("model_id")
		if id != "" {
			s := r.cfg().Stanza(id)
			if s == nil {
				s = r.cfg().Alias(id)
			}
			if s == nil {
				http.Error(w, fmt.Sprintf("unknown local model %q", id), http.StatusNotFound)
				return
			}
			id = s.ModelID
		}
		if err := r.setPause(id, on); err != nil {
			r.logger.Errorf("pause state not saved: %v", err)
			http.Error(w, "pause applied but not saved: "+err.Error(), http.StatusInternalServerError)
			return
		}
		what := id
		if what == "" {
			what = "node"
		}
		verb := map[bool]string{true: "paused", false: "resumed"}[on]
		r.logger.Infof("%s %s", verb, what)
		if on && req.URL.Query().Get("unload") == "true" {
			targets := []string{id}
			if id == "" {
				targets = r.cfg().StanzaIDs()
			}
			for _, t := range targets {
				go r.unloadWhenDrained(t)
			}
		}
		r.pokeAdmit()
		writeJSON(w, map[string]any{"status": verb, "target": what, "paused": r.PauseState()})
	}
}

// peerPaused reports whether a peer's telemetry says modelID is paused there.
func (r *Router) peerPaused(name, modelID string) bool {
	t, _, _ := r.peers.Entry(name)
	return t != nil && (t.NodePaused || slices.Contains(t.Paused, modelID))
}

// sharedPaused is the paused models peers may know about (shared stanzas).
func (r *Router) sharedPaused() []string {
	var out []string
	for _, id := range r.PauseState().Models {
		if s := r.cfg().Stanza(id); s != nil && s.Shared() {
			out = append(out, id)
		}
	}
	return out
}

// canonicalID is the stanza id an alias names; id itself otherwise.
func (r *Router) canonicalID(id string) string {
	if s := r.cfg().Alias(id); s != nil {
		return s.ModelID
	}
	return id
}
