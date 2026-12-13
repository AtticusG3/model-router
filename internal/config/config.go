// Package config loads and validates the model-router per-node configuration.
//
// The file shape is the schema in SPEC.md: stanzas, peers, preload, and
// telemetry.
package config

import "time"

// On reports whether discovery is enabled. An absent enabled key means on.
func (d *Discovery) On() bool { return d.Enabled == nil || *d.Enabled }

// AdmitTimeout is AdmitTimeoutSeconds, or DefaultAdmitTimeout when unset.
func (c *Config) AdmitTimeout() time.Duration {
	if c.AdmitTimeoutSeconds <= 0 {
		return DefaultAdmitTimeout
	}
	return time.Duration(c.AdmitTimeoutSeconds) * time.Second
}

// JobTableCap is JobTableMax, or 256 when unset.
func (c *Config) JobTableCap() int {
	if c.JobTableMax <= 0 {
		return defaultJobTableCap
	}
	return c.JobTableMax
}

// JobTTL is JobTTLMinutes, or an hour when unset.
func (c *Config) JobTTL() time.Duration {
	if c.JobTTLMinutes <= 0 {
		return defaultJobTTL
	}
	return time.Duration(c.JobTTLMinutes) * time.Minute
}

// VoiceMaxBytes is the byte cap for one library voice clip, from
// voice_max_mb or the default.
func (c *Config) VoiceMaxBytes() int64 {
	mb := c.VoiceMaxMB
	if mb <= 0 {
		mb = DefaultVoiceMaxMB
	}
	return mb << 20
}

// VoiceMaxSecondsValue is the play-length cap for one library voice clip,
// from voice_max_seconds or the default.
func (c *Config) VoiceMaxSecondsValue() int {
	if c.VoiceMaxSeconds <= 0 {
		return DefaultVoiceMaxSeconds
	}
	return c.VoiceMaxSeconds
}

// RequestBodyLimit is the byte cap for a request resolved to stanza id (empty
// for a peer): the stanza's max_request_body_mb override, else the top-level
// value.
func (c *Config) RequestBodyLimit(stanzaID string) int64 {
	mb := c.MaxRequestBodyMB
	if s := c.stanzaByID[stanzaID]; s != nil && s.MaxRequestBodyMB > 0 {
		mb = s.MaxRequestBodyMB
	}
	if mb <= 0 {
		mb = DefaultMaxRequestBodyMB
	}
	return int64(mb) << 20
}

// MaxRequestBodyBytes is the largest cap any stanza accepts, so the matcher can
// bound a read before it knows which stanza matched.
func (c *Config) MaxRequestBodyBytes() int64 { return c.maxBodyBytes }

// Stanza returns the local stanza with the given id, or nil.
func (c *Config) Stanza(id string) *Stanza { return c.stanzaByID[id] }

// Alias returns the stanza an alias resolves to, or nil.
func (c *Config) Alias(id string) *Stanza { return c.aliasByID[id] }

// Peer returns the peer with the given name, or nil.
func (c *Config) Peer(name string) *Peer { return c.peerByName[name] }

// StanzaIDs returns all local stanza ids in config order.
func (c *Config) StanzaIDs() []string {
	out := make([]string, 0, len(c.Stanzas))
	for _, s := range c.Stanzas {
		out = append(out, s.ModelID)
	}
	return out
}

// BodyFields returns the distinct JSON body field names the matcher should
// read, in config order. A stanza's field is its match.body_field; stanzas with
// neither body_field nor path_prefix default to "model" (OpenAI-style). "model"
// is always included so plain OpenAI request bodies keep resolving.
func (c *Config) BodyFields() []string {
	seen := map[string]bool{}
	var out []string
	add := func(f string) {
		if f == "" || seen[f] {
			return
		}
		seen[f] = true
		out = append(out, f)
	}
	for i := range c.Stanzas {
		s := &c.Stanzas[i]
		switch {
		case s.Match.BodyField != "":
			add(s.Match.BodyField)
		case s.Match.PathPrefix == "":
			add("model")
		}
	}
	add("model")
	return out
}

// DefaultStanza returns the stanza a model-less request for apiType should be
// served by: the one marked path_default, or the only stanza of that type.
// candidates lists every stanza of that type, so a caller can name them when
// there is no single default (none, or more than one path_default); id is
// empty then.
func (c *Config) DefaultStanza(apiType string) (id string, candidates []string) {
	defaults := 0
	for i := range c.Stanzas {
		s := &c.Stanzas[i]
		if s.APIType != apiType {
			continue
		}
		candidates = append(candidates, s.ModelID)
		if s.Match.PathDefault {
			id = s.ModelID
			defaults++
		}
	}
	if defaults > 1 {
		return "", candidates
	}
	if id == "" && len(candidates) == 1 {
		id = candidates[0]
	}
	return id, candidates
}
