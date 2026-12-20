package config

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
)

// SamplingKeys are the request fields sampling_defaults may set. Each is a
// number in the OpenAI, llama.cpp or vLLM chat and completion APIs.
var SamplingKeys = []string{
	"temperature", "top_p", "top_k", "min_p", "typical_p",
	"presence_penalty", "frequency_penalty", "repetition_penalty", "repeat_penalty",
}

// ThinkingLevels are the reasoning effort values a stanza may list, the
// OpenAI reasoning_effort set plus xhigh.
var ThinkingLevels = []string{"minimal", "low", "medium", "high", "xhigh"}

// generationConfigKeys maps a Hugging Face generation_config.json key to the
// request field it seeds.
var generationConfigKeys = map[string]string{
	"temperature":        "temperature",
	"top_p":              "top_p",
	"top_k":              "top_k",
	"min_p":              "min_p",
	"typical_p":          "typical_p",
	"repetition_penalty": "repetition_penalty",
}

// validateModelMeta checks the deployment metadata and sampling keys, and
// seeds SamplingDefaults from generation_config. A stanza value always wins
// over the file.
func (s *Stanza) validateModelMeta() error {
	if s.ContextLength < 0 {
		return fmt.Errorf("stanza %q: context_length must not be negative", s.ModelID)
	}
	if s.MaxCompletionTokens < 0 {
		return fmt.Errorf("stanza %q: max_completion_tokens must not be negative", s.ModelID)
	}
	for _, l := range s.ThinkingLevels {
		if err := validateEnum(s.ModelID, "thinking_levels", l, ThinkingLevels); err != nil {
			return err
		}
	}
	if err := validateSampling(s.ModelID, "sampling_defaults", s.SamplingDefaults); err != nil {
		return err
	}
	for level, d := range s.ThinkingSamplingDefaults {
		if !slices.Contains(s.ThinkingLevels, level) {
			return fmt.Errorf("stanza %q: thinking_sampling_defaults %q is not in thinking_levels", s.ModelID, level)
		}
		if err := validateSampling(s.ModelID, "thinking_sampling_defaults."+level, d); err != nil {
			return err
		}
	}
	if s.GenerationConfig != "" {
		seeded, err := readGenerationConfig(s.GenerationConfig)
		if err != nil {
			return fmt.Errorf("stanza %q: generation_config: %w", s.ModelID, err)
		}
		for k, v := range seeded {
			if _, set := s.SamplingDefaults[k]; !set {
				if s.SamplingDefaults == nil {
					s.SamplingDefaults = map[string]float64{}
				}
				s.SamplingDefaults[k] = v
			}
		}
	}
	return nil
}

func validateSampling(id, field string, d map[string]float64) error {
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if !slices.Contains(SamplingKeys, k) {
			return fmt.Errorf("stanza %q: %s key %q is not valid; must be one of %s",
				id, field, k, strings.Join(SamplingKeys, ", "))
		}
	}
	return nil
}

// readGenerationConfig reads the sampling values from a Hugging Face
// generation_config.json. A file that sets do_sample: false describes greedy
// decoding, so it seeds nothing.
func readGenerationConfig(path string) (map[string]float64, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var gc map[string]any
	if err := json.Unmarshal(raw, &gc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if ds, ok := gc["do_sample"].(bool); ok && !ds {
		return nil, nil
	}
	out := map[string]float64{}
	for src, dst := range generationConfigKeys {
		if v, ok := gc[src].(float64); ok {
			out[dst] = v
		}
	}
	return out, nil
}
