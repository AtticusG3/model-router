package router

import (
	"context"
	"fmt"
	"sort"
	"time"

	"model-router/internal/config"
)

// SweepStale actively evicts running models whose idle TTL has expired.
// Lazy eviction (evictToFit) only reclaims VRAM when a new load needs it;
// this sweep makes ttl a real eviction deadline so VRAM returns to the
// system (e.g. for hashcat's governor to see) even with no incoming load.
// Models with ttl <= 0 are resident and never swept. In-flight requests,
// starting/stopping processes are protected. Each instance ages on its own,
// so an idle extra copy is reclaimed while a busy sibling stays.
func (r *Router) SweepStale() {
	r.mu.Lock()
	keys := make([]string, 0, len(r.managed))
	for key := range r.managed {
		keys = append(keys, key)
	}
	r.mu.Unlock()
	sort.Strings(keys)
	for _, key := range keys {
		if !r.claimForSweep(key) {
			continue
		}
		r.logger.Infof("idle TTL expired: evicting %s", key)
		if err := r.unloadInstance(key); err != nil {
			r.logger.Errorf("ttl evict %s: %v", key, err)
		}
	}
	// A swept model frees its card: an evicted preload may fit again. This
	// also retries a preload that had no room at the last free.
	go r.restorePreloads()
}

// claimForSweep marks a stale idle model so a request cannot take a slot
// between the check and Unload. Unload clears the mark.
func (r *Router) claimForSweep(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.draining[id] || r.occupancy[id] > 0 {
		return false
	}
	m := r.managed[id]
	if m == nil || !m.IsStale(time.Now()) {
		return false
	}
	r.draining[id] = true
	return true
}

// IdleTTLReaper runs SweepStale on a ticker until ctx is cancelled.
func IdleTTLReaper(ctx context.Context, r *Router, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			r.SweepStale()
		}
	}
}

// evictKind selects which occupants one eviction pass may unload.
type evictKind int

const (
	evictStale evictKind = iota
	evictIdle
	evictResident
)

var evictKinds = []evictKind{evictStale, evictIdle, evictResident}

func (k evictKind) String() string {
	switch k {
	case evictStale:
		return "stale"
	case evictIdle:
		return "idle"
	case evictResident:
		return "resident"
	default:
		return fmt.Sprintf("evictKind(%d)", int(k))
	}
}

// evictToFit unloads occupants until the ledger can admit instance key of s.
// Stale non-residents go first, then any other idle non-resident, then ttl=0
// residents (the 3090 intent/embed/rerank trio) only as a last resort.
func (r *Router) evictToFit(key string, s *config.Stanza) {
	if splitPlacement(s) {
		r.evictSplit(key, s)
		return
	}
	r.evictOneGPU(key, s)
}

// evictSplit frees room for a model that spans several GPUs: it needs a share
// on every listed card, so each pass walks all of them.
func (r *Router) evictSplit(key string, s *config.Stanza) {
	for _, kind := range evictKinds {
		for _, gpu := range stanzaGPUs(s) {
			for _, id := range r.ledger.occupantsOnGPU(gpu, key) {
				if !r.claimForEvict(id, kind) {
					continue
				}
				r.evict(id, kind, key, gpu)
				if r.ledger.CanAdmit(key, s) {
					return
				}
			}
		}
	}
}

// evictOneGPU frees a single card for a single-GPU model. Every candidate GPU
// is planned first and only the gentlest plan runs: the lowest eviction kind
// that works (stale before idle before resident), then the fewest MB
// unloaded, then device order. So a stale model on one V100 is evicted
// before an idle one on the other, and a card is never half-emptied for
// nothing while the model lands somewhere else.
func (r *Router) evictOneGPU(key string, s *config.Stanza) {
	if r.ledger.CanAdmit(key, s) {
		return
	}
	type victim struct {
		id   string
		kind evictKind
	}
	for level, upTo := range evictKinds {
		var best []victim
		bestGPU, bestMB := -1, int64(-1)
		for _, gpu := range r.ledger.CandidateGPUs(s) {
			var plan []victim
			var ids []string
			var mb int64
			picked := map[string]bool{}
			fits := false
		fill:
			for _, kind := range evictKinds[:level+1] {
				for _, id := range r.ledger.occupantsOnGPU(gpu, key) {
					if picked[id] || !r.evictable(id, kind) {
						continue
					}
					picked[id] = true
					plan = append(plan, victim{id, kind})
					ids = append(ids, id)
					mb += r.ledger.reservationUsed(id)[gpu]
					if fits = r.ledger.CanAdmitOn(key, s, gpu, ids); fits {
						break fill
					}
				}
			}
			if fits && (bestMB < 0 || mb < bestMB) {
				best, bestGPU, bestMB = plan, gpu, mb
			}
		}
		if bestGPU < 0 {
			continue
		}
		r.logger.Infof("freeing GPU %d for %s (%s eviction, %d MB)", bestGPU, key, upTo, bestMB)
		for _, v := range best {
			if !r.claimForEvict(v.id, v.kind) {
				return // raced with a request; the load loop re-plans
			}
			r.evict(v.id, v.kind, key, bestGPU)
		}
		return
	}
}

func (r *Router) evict(id string, kind evictKind, forKey string, gpu int) {
	r.logger.Infof("evicting %s %s from GPU %d to admit %s", kind, id, gpu, forKey)
	if err := r.unloadInstance(id); err != nil {
		r.logger.Errorf("evict %s: %v", id, err)
		return
	}
	// A preload model evicted to make room comes back when the room returns.
	r.notePreloadEvicted(instanceModel(id), forKey)
}

// claimForEvict marks an occupant for unload if kind allows it. Unload
// clears the mark.
func (r *Router) claimForEvict(id string, kind evictKind) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.evictableLocked(id, kind) {
		return false
	}
	r.draining[id] = true
	return true
}

func (r *Router) evictable(id string, kind evictKind) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.evictableLocked(id, kind)
}

// evictableLocked reports whether kind allows unloading id now. vram_mb <= 0
// does not free a GPU, so those stanzas are left alone. Caller holds r.mu.
func (r *Router) evictableLocked(id string, kind evictKind) bool {
	if r.draining[id] || r.occupancy[id] > 0 {
		return false
	}
	if r.modelVram(id) <= 0 {
		return false
	}
	m := r.managed[id]
	// A pinned stanza is never evicted, for any reason. Its VRAM is not
	// reclaimable, so an admission that would need it fails instead of
	// silently pulling the model out from under a running service.
	if s := r.cfg().Stanza(id); s != nil && s.Pin {
		return false
	}
	sticky := r.residentModel(id)
	switch kind {
	case evictStale:
		if sticky || m == nil || !m.IsStale(time.Now()) {
			return false
		}
	case evictIdle:
		if sticky {
			return false
		}
	case evictResident:
		if !sticky {
			return false
		}
	default:
		return false
	}
	if m != nil {
		// A backend inside its hold window just became healthy; evicting it
		// would discard a long warm-up before any client could reach it.
		// Checked here rather than via protected() because the caller already
		// holds r.mu and protected() re-locks it. m.InHold takes m.mu only.
		if m.InHold(time.Now()) {
			return false
		}
		switch m.State() {
		case StateStarting, StateStopping:
			return false
		}
	}
	return true
}

// residentModel is a ttl=0 stanza. Those stay loaded across sweeps and are
// the last models evictToFit will touch.
func (r *Router) residentModel(id string) bool {
	s := r.stanzaOf(id)
	return s != nil && s.IdleTTLSeconds <= 0
}

// protected is true while a request is mid-generation, the process is still
// spinning up or down, or the stanza's hold window is open. Evicting a start
// races two loads into "stopped during start" 503s; wait instead. A held model
// just became healthy, so evicting it here would discard a long warm-up (cold
// load, one-off calibration) before any client could use it.
func (r *Router) protected(id string) bool {
	r.mu.Lock()
	busy := r.occupancy[id] > 0
	m := r.managed[id]
	r.mu.Unlock()
	if busy {
		return true
	}
	if m == nil {
		return false
	}
	if m.InHold(time.Now()) {
		return true
	}
	switch m.State() {
	case StateStarting, StateStopping:
		return true
	}
	return false
}
