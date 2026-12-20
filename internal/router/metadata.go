package router

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"model-router/internal/config"
)

// metadataMaxBytes caps a catalog hub API response.
const metadataMaxBytes = 1 << 20

// ModelInfo is a catalog row's detail. IconURL is the hub owner's avatar when
// the family has no built-in icon; the UI draws it only as an <img>. Quant,
// Size and Steps (and a non-image model's ContextLength) are read from a local
// stanza's command line. Hub and HubURL name and link the row's Hugging Face or
// ModelScope repo.
type ModelInfo struct {
	IconURL       string `json:"icon_url,omitempty"`
	Owner         string `json:"owner,omitempty"`
	Params        string `json:"params,omitempty"`
	Licence       string `json:"licence,omitempty"`
	ContextLength int    `json:"context_length,omitempty"`
	Modality      string `json:"modality,omitempty"`
	Quant         string `json:"quant,omitempty"`
	Size          string `json:"size,omitempty"`
	Steps         int    `json:"steps,omitempty"`
	Hub           string `json:"hub,omitempty"`
	HubURL        string `json:"hub_url,omitempty"`
}

// quantRe reads the quant from a GGUF file name, e.g. Qwen3-0.6B-Q4_K_M.gguf.
var quantRe = regexp.MustCompile(`(?i)[-_.](I?Q\d+(?:_[A-Z0-9]+)*|BF16|F16|F32)\.gguf$`)

// commandFlag is the value after the first of names in a command line, as
// "--flag value" or "--flag=value".
func commandFlag(cmd string, names ...string) string {
	f := strings.Fields(cmd)
	for i, a := range f {
		for _, n := range names {
			if a == n && i+1 < len(f) {
				return f[i+1]
			}
			if v, ok := strings.CutPrefix(a, n+"="); ok {
				return v
			}
		}
	}
	return ""
}

// catalogInfo merges a catalog row's family and detail: stanza fields win over
// hub data, which wins over the built-in family table. s is nil for a remote row.
func (r *Router) catalogInfo(id string, s *config.Stanza) (*Family, *ModelInfo) {
	if s == nil {
		s = &config.Stanza{}
	}
	f := modelFamily(s.Family, id, s.Name)
	h, hub, hubURL := r.hubData(r.cfg().Catalog, id, s)
	info := ModelInfo{
		Owner: cmp.Or(s.Owner, h.Owner), Params: cmp.Or(s.Params, h.Params),
		Licence: h.Licence, ContextLength: h.ContextLength,
		Modality: h.Modality, Hub: hub, HubURL: hubURL,
	}
	if info.IconURL == "" && !builtinFamily(f) {
		info.IconURL = h.IconURL
	}
	if f != nil {
		info.Owner = cmp.Or(info.Owner, f.Owner)
	}
	if s.APIType == config.APITypeImage {
		if w, h := commandFlag(s.Command, "-W", "--width"), commandFlag(s.Command, "-H", "--height"); w != "" && h != "" {
			info.Size = w + "x" + h
		}
		info.Steps, _ = strconv.Atoi(commandFlag(s.Command, "--steps"))
	} else {
		// The deployment's own context beats the hub's lab limit. id is a
		// local stanza only when s is one (a remote row passes a bare stanza).
		if s.Command != "" {
			if n := r.deployedContext(id, s); n > 0 {
				info.ContextLength = n
			}
		}
		if m := quantRe.FindStringSubmatch(commandFlag(s.Command, "--model", "-m")); m != nil {
			info.Quant = strings.ToUpper(m[1])
		}
	}
	if info == (ModelInfo{}) {
		return f, nil
	}
	return f, &info
}

// getJSON GETs url into v: 200 only, at most metadataMaxBytes, valid JSON.
// token, when set, is sent as a Bearer token.
func getJSON(ctx context.Context, url, token string, timeout time.Duration, v any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, metadataMaxBytes+1))
	if err != nil {
		return err
	}
	if len(body) > metadataMaxBytes {
		return fmt.Errorf("body is over %d bytes", metadataMaxBytes)
	}
	if err := json.Unmarshal(body, v); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}
