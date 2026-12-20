package config

import (
	"fmt"
	"strconv"
	"strings"
)

// VariantCount is how many variants the stanza has (not counting itself).
func (s *Stanza) VariantCount() int {
	if s == nil {
		return 0
	}
	return len(s.variants)
}

// Variant returns launch n of the stanza: 0 is the stanza itself, 1.. its
// variants in config order. Each variant is a full stanza with the same
// model_id, port, device and routing, and its own command, env, vram_mb and
// context_length. nil when n is out of range.
func (s *Stanza) Variant(n int) *Stanza {
	if s == nil || n < 0 || n > len(s.variants) {
		return nil
	}
	if n == 0 {
		return s
	}
	return s.variants[n-1]
}

// IsVariant reports whether s is a derived variant rather than a stanza.
func (s *Stanza) IsVariant() bool { return s != nil && s.VariantName != "" }

// buildVariants checks Variants and derives a stanza for each. It runs after
// the stanza's own port and command are final.
func (s *Stanza) buildVariants() error {
	s.variants = nil
	if len(s.Variants) == 0 {
		return nil
	}
	if s.InstanceCount() > 1 {
		return fmt.Errorf("stanza %q: variants cannot be combined with max_instances > 1", s.ModelID)
	}
	prev := s.VramMB
	for i, v := range s.Variants {
		name := v.Name
		if name == "" {
			name = fmt.Sprintf("variant-%d", i+1)
		}
		if strings.TrimSpace(v.Command) == "" {
			return fmt.Errorf("stanza %q: variant %s needs a command", s.ModelID, name)
		}
		if v.VramMB <= 0 || v.VramMB >= prev {
			return fmt.Errorf("stanza %q: variant %s vram_mb %d must be positive and smaller than the launch before it (%d MB); list variants largest first",
				s.ModelID, name, v.VramMB, prev)
		}
		if v.ContextLength < 0 {
			return fmt.Errorf("stanza %q: variant %s context_length must not be negative", s.ModelID, name)
		}
		prev = v.VramMB
		d := *s
		d.Variants, d.variants = nil, nil
		d.VariantName = name
		d.VramMB = v.VramMB
		d.ContextLength = v.ContextLength
		cmd := v.Command
		if s.ModelPath != "" {
			cmd = strings.ReplaceAll(cmd, "{model_path}", s.ModelPath)
			cmd = strings.ReplaceAll(cmd, "{model}", s.ModelPath)
		}
		d.rawCommand = cmd
		d.Command = portMacroRe.ReplaceAllString(cmd, strconv.Itoa(s.Port))
		if len(v.Env) > 0 {
			d.Env = append([]string(nil), v.Env...)
		}
		s.variants = append(s.variants, &d)
	}
	return nil
}
