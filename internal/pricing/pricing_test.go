package pricing

import (
	"math"
	"os"
	"path/filepath"
	"testing"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestNormalizeAndLookup(t *testing.T) {
	c := DefaultCatalog()

	cases := []struct {
		model    string
		wantFam  string
		wantOk   bool
		wantIn   float64
		wantOut  float64
	}{
		{"gemini-4-neon-high", "gemini-4-neon", true, 3.00, 15.00},
		{"gemini-4-neon-xhigh", "gemini-4-neon", true, 3.00, 15.00},
		{"gemini-4-neon-medium", "gemini-4-neon", true, 3.00, 15.00},
		{"gemini-4-hydrogen-tiered-high", "gemini-4-hydrogen", true, 1.50, 7.50},
		{"gemini-4-carbon-high", "gemini-4-carbon", true, 4.00, 20.00},
		{"gemini-3.8-flash-high", "gemini-3.8-flash", true, 0.75, 3.75},
		{"claude-opus-5-5-medium", "claude-opus-5-5", true, 4.00, 20.00},
		{"claude-sonnet-5-5-thinking", "claude-sonnet-5-5", true, 2.00, 10.00},
		{"unknown (legacy)", "", false, 0, 0},
		{"compaction", "", false, 0, 0},
		{"", "", false, 0, 0},
	}

	for _, tc := range cases {
		r, ok := c.Lookup(tc.model)
		if ok != tc.wantOk {
			t.Fatalf("Lookup(%q) ok=%v, want %v", tc.model, ok, tc.wantOk)
		}
		if !ok {
			continue
		}
		if r.Family != tc.wantFam || !almostEqual(r.InputPerMillion, tc.wantIn) || !almostEqual(r.OutputPerMillion, tc.wantOut) {
			t.Errorf("Lookup(%q) = %+v, want family=%s in=%v out=%v", tc.model, r, tc.wantFam, tc.wantIn, tc.wantOut)
		}
	}
}

func TestCalculateAndCacheSavings(t *testing.T) {
	c := DefaultCatalog()
	inUSD, cacheUSD, outUSD, totUSD, savedUSD, priced := c.Calculate("gemini-4-neon-high", 1_000_000, 2_000_000, 500_000)
	if !priced {
		t.Fatalf("expected priced=true")
	}
	if !almostEqual(inUSD, 3.00) {
		t.Errorf("inUSD = %v, want 3.00", inUSD)
	}
	if !almostEqual(cacheUSD, 0.30) {
		t.Errorf("cacheUSD = %v, want 0.30", cacheUSD)
	}
	if !almostEqual(outUSD, 7.50) {
		t.Errorf("outUSD = %v, want 7.50", outUSD)
	}
	if !almostEqual(totUSD, 10.80) {
		t.Errorf("totUSD = %v, want 10.80", totUSD)
	}
	// Savings on 2M cached tokens at ($3.00 - $0.15) = $5.70
	if !almostEqual(savedUSD, 5.70) {
		t.Errorf("savedUSD = %v, want 5.70", savedUSD)
	}

	if _, _, _, _, _, priced := c.Calculate("unknown (legacy)", 1000, 2000, 500); priced {
		t.Errorf("expected unknown (legacy) priced=false")
	}
}

func TestLoadWithOverrides(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "rates.json")
	payload := `{
		"rates": {
			"gemini-3.8-flash": {
				"inputPerMillion": 1.50,
				"cacheReadPerMillion": 0.15,
				"outputPerMillion": 7.50,
				"notes": "2027 standard rate"
			},
			"custom-model-v1": {
				"label": "Custom Model",
				"inputPerMillion": 2.00,
				"cacheReadPerMillion": 0.25,
				"outputPerMillion": 8.00
			}
		}
	}`
	if err := os.WriteFile(p, []byte(payload), 0o644); err != nil {
		t.Fatalf("write override: %v", err)
	}

	cat, err := LoadWithOverrides(p)
	if err != nil {
		t.Fatalf("LoadWithOverrides: %v", err)
	}
	if cat.Source() != "built-in + rates.json" {
		t.Errorf("unexpected source: %q", cat.Source())
	}

	r1, ok := cat.Lookup("gemini-3.8-flash-high")
	if !ok || !almostEqual(r1.InputPerMillion, 1.50) || r1.Notes != "2027 standard rate" {
		t.Errorf("override failed for gemini-3.8-flash: %+v ok=%v", r1, ok)
	}

	r2, ok := cat.Lookup("custom-model-v1-fast")
	if !ok || r2.Label != "Custom Model" || !almostEqual(r2.OutputPerMillion, 8.00) {
		t.Errorf("custom model add failed: %+v ok=%v", r2, ok)
	}
}
