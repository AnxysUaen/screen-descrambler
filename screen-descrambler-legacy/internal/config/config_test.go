package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestLoadFromCreatesDefault(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "nested", "config.json")
	cfg, gotPath, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if gotPath != path {
		t.Fatalf("path = %q, want %q", gotPath, path)
	}
	if !reflect.DeepEqual(cfg, Default()) {
		t.Fatalf("cfg = %+v, want defaults %+v", cfg, Default())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("default file not written: %v", err)
	}
	var onDisk map[string]any
	if err := json.Unmarshal(data, &onDisk); err != nil {
		t.Fatalf("default file is not valid JSON: %v", err)
	}
	if onDisk["decrypt_rounds"] != float64(DefaultDecryptRounds) {
		t.Fatalf("decrypt_rounds in file = %v", onDisk["decrypt_rounds"])
	}
}

func TestLoadFromKeepsMissingDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(path, []byte(`{"monitor_interval_ms":750,"decrypt_rounds":3}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, _, err := LoadFrom(path)
	if err != nil {
		t.Fatalf("LoadFrom: %v", err)
	}
	if cfg.MonitorIntervalMs != 750 || cfg.DecryptRounds != 3 {
		t.Fatalf("explicit values not applied: %+v", cfg)
	}
	if cfg.AutoStart != DefaultAutoStart || cfg.DetectThreshold != DefaultDetectThreshold {
		t.Fatalf("missing keys did not keep defaults: %+v", cfg)
	}
	if !reflect.DeepEqual(cfg.ScaleCandidates, DefaultScaleCandidates) {
		t.Fatalf("scale candidates = %v, want %v", cfg.ScaleCandidates, DefaultScaleCandidates)
	}
}

func TestScaleCandidatesNormalized(t *testing.T) {
	c := Config{ScaleCandidates: []float64{2.0, 0.5, 5.0, 1.0, 1.5, 1.5004, 1.5001}}
	c.Normalize()
	want := []float64{1.0, 1.5, 2.0}
	if !reflect.DeepEqual(c.ScaleCandidates, want) {
		t.Fatalf("scale candidates = %v, want %v", c.ScaleCandidates, want)
	}
	// An explicit empty list disables the extra candidates but keeps the
	// always-available native factor.
	c = Config{ScaleCandidates: []float64{}}
	c.Normalize()
	if !reflect.DeepEqual(c.ScaleCandidates, []float64{1.0}) {
		t.Fatalf("empty scale candidates normalized to %v, want [1.0]", c.ScaleCandidates)
	}
}

func TestNormalizeClamps(t *testing.T) {
	c := Config{MonitorIntervalMs: 1, ShownPollIntervalMs: 1, DecryptRounds: 0, DetectThreshold: 0.5, SeamRankGap: 1,
		MinImageWidth: 1, MinImageHeight: 1, BackgroundTolerance: 9999, MinBackgroundCoverage: 2,
		RelaxedDetectThreshold: 0.1}
	c.Normalize()
	if c.MonitorIntervalMs < 50 || c.ShownPollIntervalMs < 50 || c.DecryptRounds < 1 || c.DetectThreshold <= 1 ||
		c.SeamRankGap < 2 || c.MinImageWidth < 8 || c.MinImageHeight < 8 ||
		c.BackgroundTolerance > 255 || c.MinBackgroundCoverage > 1 {
		t.Fatalf("values not clamped: %+v", c)
	}
	if c.RelaxedDetectThreshold != DefaultRelaxedDetectThreshold {
		t.Fatalf("relaxed threshold = %v, want default %v", c.RelaxedDetectThreshold, DefaultRelaxedDetectThreshold)
	}
	// The relaxed threshold can never exceed the strict one.
	c = Config{DetectThreshold: 2.0, RelaxedDetectThreshold: 2.5}
	c.Normalize()
	if c.RelaxedDetectThreshold != c.DetectThreshold {
		t.Fatalf("relaxed threshold = %v, want %v", c.RelaxedDetectThreshold, c.DetectThreshold)
	}
}
