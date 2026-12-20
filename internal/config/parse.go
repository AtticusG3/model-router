package config

import (
	"cmp"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Load reads, validates, and normalizes a config file.
func Load(path string) (*Config, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	return Parse(raw)
}

// Parse parses config bytes and applies defaults/derivation.
func Parse(raw []byte) (*Config, error) {
	var cfg Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.Listen = cmp.Or(cfg.Listen, DefaultListen)
	cfg.StartPort = cmp.Or(cfg.StartPort, DefaultStartPort)
	cfg.Telemetry.PollSeconds = cmp.Or(cfg.Telemetry.PollSeconds, DefaultPoll)
	cfg.Telemetry.PeerSyncSeconds = cmp.Or(cfg.Telemetry.PeerSyncSeconds, DefaultPeerSync)
	cfg.Telemetry.PeerStaleSeconds = cmp.Or(cfg.Telemetry.PeerStaleSeconds, DefaultPeerStale)

	if err := cfg.Catalog.defaults(); err != nil {
		return nil, err
	}
	if err := cfg.Discovery.parse(); err != nil {
		return nil, err
	}
	if err := cfg.Security.parse(); err != nil {
		return nil, err
	}
	if err := cfg.OTel.parse(); err != nil {
		return nil, err
	}
	if err := cfg.Activity.parse(); err != nil {
		return nil, err
	}

	if cfg.HeadroomMB < 0 {
		return nil, fmt.Errorf("headroom_mb must not be negative")
	}
	if cfg.MaxRequestBodyMB == 0 {
		cfg.MaxRequestBodyMB = DefaultMaxRequestBodyMB
	}
	if cfg.MaxRequestBodyMB < 0 || cfg.MaxRequestBodyMB > MaxRequestBodyMBLimit {
		return nil, fmt.Errorf("max_request_body_mb must be between 0 and %d", MaxRequestBodyMBLimit)
	}
	if cfg.VoiceMaxMB < 0 {
		return nil, fmt.Errorf("voice_max_mb must not be negative")
	}
	if cfg.VoiceMaxSeconds < 0 {
		return nil, fmt.Errorf("voice_max_seconds must not be negative")
	}

	if err := cfg.parseStanzas(); err != nil {
		return nil, err
	}
	if err := cfg.parsePeers(); err != nil {
		return nil, err
	}
	if err := cfg.validateCrossRefs(); err != nil {
		return nil, err
	}
	return &cfg, nil
}

func (c *Config) parseStanzas() error {
	reserved := make(map[int]bool, len(c.ReservedPorts))
	for _, p := range c.ReservedPorts {
		reserved[p] = true
	}

	c.stanzaByID = make(map[string]*Stanza, len(c.Stanzas))
	c.aliasByID = map[string]*Stanza{}
	nextPort := c.StartPort
	for i := range c.Stanzas {
		s := &c.Stanzas[i]
		if s.ModelID != "" {
			if _, dup := c.stanzaByID[s.ModelID]; dup {
				return fmt.Errorf("duplicate model_id %q", s.ModelID)
			}
		}
		if err := s.validateAndNormalize(i, reserved, &nextPort); err != nil {
			return err
		}
		for _, a := range s.Aliases {
			if strings.Contains(a, "#") {
				return fmt.Errorf("stanza %q: alias %q must not contain '#'", s.ModelID, a)
			}
			if _, dup := c.stanzaByID[a]; dup {
				return fmt.Errorf("alias %q collides with a stanza id", a)
			}
			if _, dup := c.aliasByID[a]; dup {
				return fmt.Errorf("duplicate alias %q", a)
			}
			c.aliasByID[a] = s
		}
		c.stanzaByID[s.ModelID] = s
	}
	c.allocateInstancePorts(reserved)

	// The largest cap any stanza accepts, so the matcher can bound a read
	// before it knows which stanza matched.
	c.maxBodyBytes = int64(c.MaxRequestBodyMB) << 20
	for i := range c.Stanzas {
		if b := int64(c.Stanzas[i].MaxRequestBodyMB) << 20; b > c.maxBodyBytes {
			c.maxBodyBytes = b
		}
	}
	return nil
}

func (c *Config) parsePeers() error {
	c.peerByName = make(map[string]*Peer, len(c.Peers))
	for i := range c.Peers {
		p := &c.Peers[i]
		p.Kind = cmp.Or(p.Kind, "router")
		p.BodyField = cmp.Or(p.BodyField, "model")
		if p.BaseURL == "" {
			return fmt.Errorf("peer %q: base_url is required", p.Name)
		}
		p.BaseURL = strings.TrimRight(p.BaseURL, "/")
		if _, dup := c.peerByName[p.Name]; dup {
			return fmt.Errorf("duplicate peer %q", p.Name)
		}
		c.peerByName[p.Name] = p
	}
	for i := range c.Peers {
		p := &c.Peers[i]
		if p.Name == "" {
			return fmt.Errorf("peer %d: name is required", i)
		}
		switch p.Kind {
		case "router", "openai":
		default:
			return fmt.Errorf("peer %q: kind %q is not router or openai", p.Name, p.Kind)
		}
		if p.DiscoverModels {
			if p.Kind != "openai" {
				return fmt.Errorf("peer %q: discover_models is for kind openai (router peers list their models in telemetry)", p.Name)
			}
			if len(p.Include) == 0 {
				return fmt.Errorf("peer %q: discover_models needs include patterns (use [\"*\"] to take every model)", p.Name)
			}
		}
		for _, g := range append(slices.Clone(p.Include), p.Exclude...) {
			if strings.TrimSpace(g) == "" {
				return fmt.Errorf("peer %q: bad pattern %q: empty", p.Name, g)
			}
		}
		if p.APIKeyEnv != "" {
			if !envNameRe.MatchString(p.APIKeyEnv) {
				return fmt.Errorf("peer %q: api_key_env %q is not an environment variable name", p.Name, p.APIKeyEnv)
			}
			// Only the name is ever printed, never the value.
			if strings.TrimSpace(os.Getenv(p.APIKeyEnv)) == "" {
				return fmt.Errorf("peer %q: api_key_env names %s, which is unset or empty", p.Name, p.APIKeyEnv)
			}
		}
	}
	return nil
}

// parse applies the discovery defaults and parses subnets/exclude.
func (d *Discovery) parse() error {
	if len(d.Ports) == 0 {
		d.Ports = append([]int(nil), DefaultDiscoveryPorts...)
	}
	for _, port := range d.Ports {
		if port <= 0 || port > 65535 {
			return fmt.Errorf("discovery.ports: %d is not a valid port", port)
		}
	}
	if d.IntervalSeconds == 0 {
		d.IntervalSeconds = DefaultDiscoveryInterval
	}
	if d.MaxIntervalSeconds == 0 {
		// An explicit interval above the default ceiling raises the ceiling:
		// the user never set a max, so there is nothing to conflict with.
		d.MaxIntervalSeconds = max(DefaultDiscoveryMaxInterval, d.IntervalSeconds)
	}
	if d.IntervalSeconds < 0 || d.MaxIntervalSeconds < 0 {
		return fmt.Errorf("discovery intervals must not be negative")
	}
	if d.MaxIntervalSeconds < d.IntervalSeconds {
		return fmt.Errorf("discovery.max_interval_seconds must be >= interval_seconds")
	}
	var err error
	if d.Networks, err = parsePrefixes(d.Subnets); err != nil {
		return fmt.Errorf("discovery.subnets: %w", err)
	}
	if d.Excluded, err = parsePrefixes(d.Exclude); err != nil {
		return fmt.Errorf("discovery.exclude: %w", err)
	}
	return nil
}

func (s *Security) parse() error {
	for _, k := range strings.Split(os.Getenv(APIKeysEnv), ",") {
		if k = strings.TrimSpace(k); k != "" {
			s.APIKeys = append(s.APIKeys, k)
		}
	}
	for i, k := range s.APIKeys {
		if k == "" {
			return fmt.Errorf("security.api_keys[%d] is empty", i)
		}
	}
	var err error
	if s.ProxyPrefixes, err = parsePrefixes(s.TrustedProxies); err != nil {
		return fmt.Errorf("security.trusted_proxies: %w", err)
	}
	return nil
}

func (c *Catalog) defaults() error {
	switch c.Hub {
	case "":
		c.Hub = HubOff
	case HubOff, HubHuggingFace, HubModelScope, HubBoth:
	default:
		return fmt.Errorf("catalog.hub %q: want off, huggingface, modelscope or both", c.Hub)
	}
	c.HFBase = strings.TrimRight(cmp.Or(c.HFBase, defaultHFBase), "/")
	c.ModelScopeBase = strings.TrimRight(cmp.Or(c.ModelScopeBase, defaultModelScopeBase), "/")
	if c.HubRefreshSeconds <= 0 {
		c.HubRefreshSeconds = defaultHubRefresh
	}
	return nil
}

// allocateInstancePorts gives every extra instance a port above all stanza
// and reserved ports, in config order, so instance ports never collide.
func (c *Config) allocateInstancePorts(reserved map[int]bool) {
	used := map[int]bool{}
	next := c.StartPort
	for p := range reserved {
		used[p] = true
	}
	for i := range c.Stanzas {
		p := c.Stanzas[i].Port
		used[p] = true
		if p >= next {
			next = p + 1
		}
	}
	for i := range c.Stanzas {
		s := &c.Stanzas[i]
		s.InstancePorts = []int{s.Port}
		for n := 1; n < s.InstanceCount(); n++ {
			for used[next] {
				next++
			}
			s.InstancePorts = append(s.InstancePorts, next)
			used[next] = true
		}
	}
}

// validateCrossRefs checks invariants that span stanzas and preload entries.
func (c *Config) validateCrossRefs() error {
	pathDefault := map[string]string{}
	typeDefault := map[string]string{}
	for i := range c.Stanzas {
		s := &c.Stanzas[i]
		if s.Match.PathDefault && s.Match.PathPrefix != "" {
			if prev, ok := pathDefault[s.Match.PathPrefix]; ok {
				return fmt.Errorf("duplicate path_default for prefix %q (stanzas %q and %q)", s.Match.PathPrefix, prev, s.ModelID)
			}
			pathDefault[s.Match.PathPrefix] = s.ModelID
		}
		if s.Match.PathDefault {
			// Model-less routing by api_type needs one default per type, whatever the prefix.
			if prev, ok := typeDefault[s.APIType]; ok {
				return fmt.Errorf("duplicate path_default for api_type %q (stanzas %q and %q)", s.APIType, prev, s.ModelID)
			}
			typeDefault[s.APIType] = s.ModelID
		}
	}
	for _, id := range c.Preload {
		if c.stanzaByID[id] == nil {
			return fmt.Errorf("preload: unknown model %q", id)
		}
	}
	return nil
}

// parsePrefixes accepts CIDRs and bare IPs (a bare IP is a /32 or /128).
func parsePrefixes(raw []string) ([]netip.Prefix, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := make([]netip.Prefix, 0, len(raw))
	for _, v := range raw {
		if pfx, err := netip.ParsePrefix(v); err == nil {
			out = append(out, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(v)
		if err != nil {
			return nil, fmt.Errorf("%q is not a CIDR or IP", v)
		}
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}

func validateEnum(stanzaID, field, val string, allowed []string) error {
	if !slices.Contains(allowed, val) {
		return fmt.Errorf("stanza %q: %s %q is not valid; must be one of %s",
			stanzaID, field, val, strings.Join(allowed, ", "))
	}
	return nil
}

func validateTypedEnum(s *Stanza, requiredAPIType, field string, val *string, def string, allowed []string) error {
	if *val != "" {
		if s.APIType != requiredAPIType {
			return fmt.Errorf("stanza %q: %s is only valid with api_type: %s", s.ModelID, field, requiredAPIType)
		}
		return validateEnum(s.ModelID, field, *val, allowed)
	}
	if s.APIType == requiredAPIType {
		*val = def
	}
	return nil
}

// envNameRe matches a portable environment variable name.
var envNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
