package config

import (
	"fmt"
	"os"
	"strings"
)

// Activity store defaults (decision on #247: off unless configured; when on,
// 500 MB and 14 days).
const (
	DefaultActivityStoreMB      = 500
	DefaultActivityStoreAgeDays = 14
)

func (a *Activity) parse() error {
	if s := a.Store; s != nil {
		if strings.TrimSpace(s.Path) == "" {
			return fmt.Errorf("activity.store.path is required when activity.store is set")
		}
		if s.MaxMB < 0 || s.MaxAgeDays < 0 {
			return fmt.Errorf("activity.store max_mb and max_age_days must not be negative")
		}
		if s.MaxMB == 0 {
			s.MaxMB = DefaultActivityStoreMB
		}
		if s.MaxAgeDays == 0 {
			s.MaxAgeDays = DefaultActivityStoreAgeDays
		}
	}
	n := &a.NoCapture
	n.Keys = nil
	for _, name := range n.KeyEnvs {
		if !envNameRe.MatchString(name) {
			return fmt.Errorf("activity.no_capture.key_envs: %q is not a valid environment variable name", name)
		}
		k := strings.TrimSpace(os.Getenv(name))
		if k == "" {
			return fmt.Errorf("activity.no_capture.key_envs: environment variable %s is not set", name)
		}
		n.Keys = append(n.Keys, k)
	}
	var err error
	if n.SourcePrefixes, err = parsePrefixes(n.Sources); err != nil {
		return fmt.Errorf("activity.no_capture.sources: %w", err)
	}
	for i, p := range n.Peers {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("activity.no_capture.peers[%d] is empty", i)
		}
	}
	return nil
}
