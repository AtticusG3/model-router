package router

import (
	"model-router/internal/config"
)

// chooseLaunch picks which launch of s to start for instance key (see SPEC,
// Variants). In order:
//
//  1. The full model if it fits now, or once stale models are evicted.
//  2. Otherwise the largest variant that fits now, without evicting anything.
//  3. Otherwise the full model, through the usual eviction and wait.
//
// So a smaller variant beats unloading an idle model, and a stale model is
// still the first thing given up. A model already starting or running keeps
// the launch it has: there is no swap-up while it runs. The supervisor is
// pointed at the pick, which is also the stanza the ledger reserves for.
func (r *Router) chooseLaunch(key string, s *config.Stanza, m *Managed, evictOK bool) *config.Stanza {
	if s.VariantCount() == 0 || instanceIndex(key) != 0 {
		return s
	}
	switch m.State() {
	case StateStarting, StateRunning, StateStopping:
		// Keep whatever is running or on its way up.
		if cur := m.stz(); cur != nil && cur.ModelID == s.ModelID {
			return cur
		}
		return s
	}
	pick := s
	if !r.fitsAfterStale(key, s, evictOK) {
		for n := 1; n <= s.VariantCount(); n++ {
			if v := s.Variant(n); r.ledger.CanAdmit(key, v) {
				pick = v
				break
			}
		}
	}
	if pick != s {
		r.logger.Infof("%s: full model needs %d MB; starting variant %s (%d MB) instead of evicting idle models",
			key, s.VramMB, pick.VariantName, pick.VramMB)
	}
	m.retarget(pick)
	return pick
}

// fitsAfterStale reports whether s fits now, or would once every stale,
// unpinned, not-busy model on its candidate GPUs is evicted.
func (r *Router) fitsAfterStale(key string, s *config.Stanza, evictOK bool) bool {
	if r.ledger.CanAdmit(key, s) {
		return true
	}
	if !evictOK {
		return false
	}
	var stale []string
	seen := map[string]bool{}
	for _, gpu := range stanzaGPUs(s) {
		for _, id := range r.ledger.occupantsOnGPU(gpu, key) {
			if !seen[id] && r.evictable(id, evictStale) {
				seen[id] = true
				stale = append(stale, id)
			}
		}
	}
	return len(stale) > 0 && r.ledger.CanAdmitEvicting(key, s, stale)
}

// runningVariant is the name of the variant instance 0 of id runs, "" for the
// full model or when it is not running.
func (r *Router) runningVariant(id string) string {
	r.mu.Lock()
	m := r.managed[instanceKey(id, 0)]
	r.mu.Unlock()
	if m == nil {
		return ""
	}
	switch m.State() {
	case StateStarting, StateRunning:
		if cur := m.stz(); cur != nil {
			return cur.VariantName
		}
	}
	return ""
}

// launchStanza is the launch instance 0 of id runs: the variant when one is
// running, else the configured stanza.
func (r *Router) launchStanza(id string, s *config.Stanza) *config.Stanza {
	if s == nil || s.VariantCount() == 0 {
		return s
	}
	r.mu.Lock()
	m := r.managed[instanceKey(id, 0)]
	r.mu.Unlock()
	if m == nil {
		return s
	}
	switch m.State() {
	case StateStarting, StateRunning:
		if cur := m.stz(); cur != nil && cur.IsVariant() {
			return cur
		}
	}
	return s
}
