package pricing

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Rate holds per-1M-token USD pricing for a model family.
type Rate struct {
	Family              string  `json:"family"`
	Label               string  `json:"label"`
	InputPerMillion     float64 `json:"inputPerMillion"`
	CacheReadPerMillion float64 `json:"cacheReadPerMillion"`
	OutputPerMillion    float64 `json:"outputPerMillion"`
	Notes               string  `json:"notes,omitempty"`
}

// Catalog resolves model identifiers to USD per-1M-token rates.
type Catalog struct {
	rates  map[string]Rate
	order  []string
	source string
}

var defaultRates = []Rate{
	{
		Family:              "gemini-4-neon",
		Label:               "Gemini 4 Neon",
		InputPerMillion:     3.00,
		CacheReadPerMillion: 0.15,
		OutputPerMillion:    15.00,
	},
	{
		Family:              "gemini-4-carbon",
		Label:               "Gemini 4 Carbon",
		InputPerMillion:     4.00,
		CacheReadPerMillion: 0.20,
		OutputPerMillion:    20.00,
	},
	{
		Family:              "gemini-4-hydrogen",
		Label:               "Gemini 4 Hydrogen",
		InputPerMillion:     1.50,
		CacheReadPerMillion: 0.075,
		OutputPerMillion:    7.50,
	},
	{
		Family:              "gemini-3.8-flash",
		Label:               "Gemini 3.8 Flash",
		InputPerMillion:     0.75,
		CacheReadPerMillion: 0.075,
		OutputPerMillion:    3.75,
		Notes:               "Introductory rate through Dec 31, 2026",
	},
	{
		Family:              "gemini-3.7-flash",
		Label:               "Gemini 3.7 Flash",
		InputPerMillion:     0.75,
		CacheReadPerMillion: 0.075,
		OutputPerMillion:    3.75,
	},
	{
		Family:              "claude-opus-5-5",
		Label:               "Claude Opus 5.5",
		InputPerMillion:     4.00,
		CacheReadPerMillion: 0.20,
		OutputPerMillion:    20.00,
	},
	{
		Family:              "claude-sonnet-5-5",
		Label:               "Claude Sonnet 5.5",
		InputPerMillion:     2.00,
		CacheReadPerMillion: 0.10,
		OutputPerMillion:    10.00,
	},
}

// DefaultCatalog returns the built-in Dec 2026 published rate catalog.
func DefaultCatalog() *Catalog {
	c := &Catalog{
		rates:  make(map[string]Rate, len(defaultRates)),
		source: "built-in",
	}
	for _, r := range defaultRates {
		key := strings.ToLower(strings.TrimSpace(r.Family))
		r.Family = key
		c.rates[key] = r
		c.order = append(c.order, key)
	}
	return c
}

type overrideEntry struct {
	Label               string  `json:"label"`
	InputPerMillion     float64 `json:"inputPerMillion"`
	CacheReadPerMillion float64 `json:"cacheReadPerMillion"`
	OutputPerMillion    float64 `json:"outputPerMillion"`
	Notes               string  `json:"notes"`
}

// LoadWithOverrides loads built-in rates and applies overrides from path (when non-empty).
// Accepts either { "rates": { "family": {...} } } or a direct map { "family": {...} }.
func LoadWithOverrides(path string) (*Catalog, error) {
	c := DefaultCatalog()
	path = strings.TrimSpace(path)
	if path == "" {
		return c, nil
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read pricing file %s: %w", path, err)
	}

	var wrapper struct {
		Rates map[string]overrideEntry `json:"rates"`
	}
	var entries map[string]overrideEntry
	if err := json.Unmarshal(raw, &wrapper); err == nil && len(wrapper.Rates) > 0 {
		entries = wrapper.Rates
	} else {
		if err := json.Unmarshal(raw, &entries); err != nil {
			return nil, fmt.Errorf("parse pricing file %s: %w", path, err)
		}
	}

	extraKeys := make([]string, 0)
	for fam, ov := range entries {
		key := strings.ToLower(strings.TrimSpace(fam))
		if key == "" {
			continue
		}
		existing, exists := c.rates[key]
		label := strings.TrimSpace(ov.Label)
		if label == "" {
			if exists && existing.Label != "" {
				label = existing.Label
			} else {
				label = key
			}
		}
		notes := strings.TrimSpace(ov.Notes)
		if notes == "" && exists {
			notes = existing.Notes
		}
		c.rates[key] = Rate{
			Family:              key,
			Label:               label,
			InputPerMillion:     ov.InputPerMillion,
			CacheReadPerMillion: ov.CacheReadPerMillion,
			OutputPerMillion:    ov.OutputPerMillion,
			Notes:               notes,
		}
		if !exists {
			extraKeys = append(extraKeys, key)
		}
	}
	sort.Strings(extraKeys)
	c.order = append(c.order, extraKeys...)
	c.source = "built-in + " + filepath.Base(path)
	return c, nil
}

// Source describes where the active rates were loaded from.
func (c *Catalog) Source() string {
	if c == nil {
		return "built-in"
	}
	return c.source
}

// List returns the active rate table in display order.
func (c *Catalog) List() []Rate {
	if c == nil {
		return nil
	}
	out := make([]Rate, 0, len(c.order))
	for _, k := range c.order {
		if r, ok := c.rates[k]; ok {
			out = append(out, r)
		}
	}
	return out
}

// NormalizeFamily maps a raw model string (including effort/tier suffixes) to its
// matching family key in c, or "" if unmapped.
func (c *Catalog) NormalizeFamily(modelName string) string {
	if c == nil {
		return ""
	}
	m := strings.ToLower(strings.TrimSpace(modelName))
	if m == "" || m == "unknown (legacy)" || m == "compaction" {
		return ""
	}
	if _, ok := c.rates[m]; ok {
		return m
	}

	var bestKey string
	for fam := range c.rates {
		if !strings.HasPrefix(m, fam) {
			continue
		}
		if len(m) > len(fam) {
			next := m[len(fam)]
			if next != '-' && next != '_' && next != '/' {
				continue
			}
		}
		if len(fam) > len(bestKey) {
			bestKey = fam
		}
	}
	return bestKey
}

// Lookup resolves a model string to its Rate.
func (c *Catalog) Lookup(modelName string) (Rate, bool) {
	fam := c.NormalizeFamily(modelName)
	if fam == "" {
		return Rate{}, false
	}
	r, ok := c.rates[fam]
	return r, ok
}

// Calculate computes estimated USD costs and prompt-cache savings for a step.
func (c *Catalog) Calculate(modelName string, inputTok, cacheReadTok, outputTok int64) (inputUSD, cacheReadUSD, outputUSD, totalUSD, cacheSavedUSD float64, priced bool) {
	r, ok := c.Lookup(modelName)
	if !ok {
		return 0, 0, 0, 0, 0, false
	}
	inputUSD = float64(inputTok) * r.InputPerMillion / 1e6
	cacheReadUSD = float64(cacheReadTok) * r.CacheReadPerMillion / 1e6
	outputUSD = float64(outputTok) * r.OutputPerMillion / 1e6
	totalUSD = inputUSD + cacheReadUSD + outputUSD
	if r.InputPerMillion > r.CacheReadPerMillion {
		cacheSavedUSD = float64(cacheReadTok) * (r.InputPerMillion - r.CacheReadPerMillion) / 1e6
	}
	return inputUSD, cacheReadUSD, outputUSD, totalUSD, cacheSavedUSD, true
}

// InputCost computes the uncached input USD cost for tokens on modelName.
func (c *Catalog) InputCost(modelName string, tokens int64) (float64, bool) {
	r, ok := c.Lookup(modelName)
	if !ok {
		return 0, false
	}
	return float64(tokens) * r.InputPerMillion / 1e6, true
}
