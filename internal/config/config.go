// Package config loads and initialises the on-disk configuration.
//
// The configuration file lives at:
//
//	<home>/.config/screen-descrambler/config.json
//
// If neither the directory nor the file exists it is created with the
// defaults below. Missing fields in an existing file are filled with defaults;
// unknown fields are ignored, so the file can be extended in the future.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
)

// Default values for every option. They are also what gets written to disk on
// first start.
const (
	DefaultMonitorIntervalMs      = 1000
	DefaultShownPollIntervalMs    = 250
	DefaultDecryptRounds          = 1
	DefaultAutoStart              = true
	DefaultDetectThreshold        = 1.7
	DefaultRelaxedDetectThreshold = 1.15
	DefaultSourceFileLookup       = true
	DefaultSeamRankGap            = 16
	DefaultMinImageWidth          = 64
	DefaultMinImageHeight         = 64
	DefaultBackgroundTolerance    = 24
	DefaultMinBackgroundCoverage  = 0.0
)

// DefaultScaleCandidates is the default list of candidate ratios between the
// original and the on-screen size. 1.0 is the native case; values > 1 describe
// images that are rendered smaller than their original (e.g. 2.0 = displayed at
// half size). The application tries each factor and keeps the result with the
// lowest 2D total variation.
var DefaultScaleCandidates = []float64{1.0, 1.5, 2.0, 2.5, 3.0}

// Config mirrors config.json.
type Config struct {
	// MonitorIntervalMs is the pause between two full screen scans, in
	// milliseconds.
	MonitorIntervalMs int `json:"monitor_interval_ms"`
	// ShownPollIntervalMs is the pause between cheap polls of the region
	// covered by the overlay while it is visible. A changed region triggers a
	// full scan; an unchanged one keeps the overlay without analyzing the rest
	// of the screen. Set it >= monitor_interval_ms to disable fast polling.
	ShownPollIntervalMs int `json:"shown_poll_interval_ms"`
	// DecryptRounds is how many times the inverse rotation is applied. Leave it
	// at 1 for an image that was obfuscated once; set it to N if the image went
	// through the "混淆" operation N times in a row.
	DecryptRounds int `json:"decrypt_rounds"`
	// AutoStart controls whether monitoring starts immediately on launch.
	AutoStart bool `json:"auto_start"`
	// DetectThreshold is the minimum ratio of mean colour difference on
	// "far" Hilbert-neighbour edges to mean difference on curve-neighbour
	// edges before a rectangle is treated as an obfuscated image.
	DetectThreshold float64 `json:"detect_threshold"`
	// RelaxedDetectThreshold is the looser ratio used to flag a suspected
	// image. Suspected rectangles are only confirmed when the source file
	// displayed by the window underneath can be read and verified.
	RelaxedDetectThreshold float64 `json:"relaxed_detect_threshold"`
	// SourceFileLookup enables recovering the displayed image file from the
	// window under a candidate rectangle. When available it is verified and
	// decrypted at its native resolution instead of from the screen pixels.
	SourceFileLookup bool `json:"source_file_lookup"`
	// SeamRankGap is the minimum Hilbert-rank difference for an edge to count
	// as a seam. Raising it makes detection more robust against JPEG ringing.
	SeamRankGap int `json:"seam_rank_gap"`
	// MinImageWidth / MinImageHeight skip small rectangles (text, icons, ...).
	MinImageWidth  int `json:"min_image_width"`
	MinImageHeight int `json:"min_image_height"`
	// BackgroundTolerance is the maximum sum of absolute RGB channel
	// differences (0..765) from the page background that still counts as
	// background when locating candidate rectangles.
	BackgroundTolerance int `json:"background_tolerance"`
	// MinBackgroundCoverage (0..1) optionally rejects screens where the most
	// common colour covers less than this share of pixels. 0 disables it.
	MinBackgroundCoverage float64 `json:"min_background_coverage"`
	// ScaleCandidates lists original/displayed size ratios to try when
	// unscrambling. A value of 2 means the image is shown at half size. The
	// application always includes 1 (native size).
	ScaleCandidates []float64 `json:"scale_candidates"`
}

// Default returns the configuration written on first launch.
func Default() Config {
	return Config{
		MonitorIntervalMs:      DefaultMonitorIntervalMs,
		ShownPollIntervalMs:    DefaultShownPollIntervalMs,
		DecryptRounds:          DefaultDecryptRounds,
		AutoStart:              DefaultAutoStart,
		DetectThreshold:        DefaultDetectThreshold,
		RelaxedDetectThreshold: DefaultRelaxedDetectThreshold,
		SourceFileLookup:       DefaultSourceFileLookup,
		SeamRankGap:            DefaultSeamRankGap,
		MinImageWidth:          DefaultMinImageWidth,
		MinImageHeight:         DefaultMinImageHeight,
		BackgroundTolerance:    DefaultBackgroundTolerance,
		MinBackgroundCoverage:  DefaultMinBackgroundCoverage,
		ScaleCandidates:        append([]float64(nil), DefaultScaleCandidates...),
	}
}

// Dir returns <home>/.config/screen-descrambler.
func Dir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "screen-descrambler"), nil
}

// Path returns the absolute path of config.json.
func Path() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

// Load ensures the config directory/file exists and returns the effective
// configuration. The returned path is the file that was used.
func Load() (Config, string, error) {
	path, err := Path()
	if err != nil {
		return Config{}, "", err
	}
	return LoadFrom(path)
}

// LoadFrom is the testable variant of Load for an explicit file path.
func LoadFrom(path string) (Config, string, error) {
	cfg := Default()

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Config{}, path, fmt.Errorf("create config directory: %w", err)
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := writeDefault(path, cfg); err != nil {
			return Config{}, path, err
		}
		return cfg, path, nil
	}
	if err != nil {
		return Config{}, path, fmt.Errorf("read config: %w", err)
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return Config{}, path, fmt.Errorf("parse %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, path, nil
}

func writeDefault(path string, cfg Config) error {
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode default config: %w", err)
	}
	b = append(b, '\n')
	// WriteAtomically: temp file in the same directory, then rename.
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return fmt.Errorf("write default config: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("install default config: %w", err)
	}
	return nil
}

// Normalize clamps out-of-range values so a hand-edited file cannot make the
// monitor spin, hang, or produce nonsense.
func (c *Config) Normalize() {
	if c.MonitorIntervalMs < 50 {
		c.MonitorIntervalMs = DefaultMonitorIntervalMs
	}
	if c.MonitorIntervalMs > 3_600_000 {
		c.MonitorIntervalMs = 3_600_000
	}
	if c.ShownPollIntervalMs < 50 {
		c.ShownPollIntervalMs = DefaultShownPollIntervalMs
	}
	if c.ShownPollIntervalMs > 3_600_000 {
		c.ShownPollIntervalMs = 3_600_000
	}
	if c.DecryptRounds < 1 {
		c.DecryptRounds = DefaultDecryptRounds
	}
	if c.DecryptRounds > 10_000 {
		c.DecryptRounds = 10_000
	}
	if !(c.DetectThreshold > 1.0) || c.DetectThreshold > 50 {
		c.DetectThreshold = DefaultDetectThreshold
	}
	if !(c.RelaxedDetectThreshold > 1.0) || c.RelaxedDetectThreshold > 50 {
		c.RelaxedDetectThreshold = DefaultRelaxedDetectThreshold
	}
	if c.RelaxedDetectThreshold > c.DetectThreshold {
		c.RelaxedDetectThreshold = c.DetectThreshold
	}
	if c.SeamRankGap < 2 {
		c.SeamRankGap = DefaultSeamRankGap
	}
	if c.MinImageWidth < 8 {
		c.MinImageWidth = DefaultMinImageWidth
	}
	if c.MinImageHeight < 8 {
		c.MinImageHeight = DefaultMinImageHeight
	}
	if c.BackgroundTolerance < 0 {
		c.BackgroundTolerance = DefaultBackgroundTolerance
	}
	if c.BackgroundTolerance > 255 {
		c.BackgroundTolerance = 255
	}
	if c.MinBackgroundCoverage < 0 {
		c.MinBackgroundCoverage = 0
	}
	if c.MinBackgroundCoverage > 1 {
		c.MinBackgroundCoverage = 1
	}
	c.ScaleCandidates = normalizeScaleCandidates(c.ScaleCandidates)
}

func normalizeScaleCandidates(in []float64) []float64 {
	out := []float64{1.0}
	seen := map[int]bool{1000: true}
	var extra []float64
	for _, v := range in {
		if math.IsNaN(v) || math.IsInf(v, 0) || v <= 1.0 || v > 4.0 {
			continue
		}
		key := int(math.Round(v * 1000))
		if key <= 1000 || seen[key] {
			continue
		}
		seen[key] = true
		extra = append(extra, float64(key)/1000)
	}
	sort.Float64s(extra)
	out = append(out, extra...)
	if len(out) > 9 {
		out = out[:9]
	}
	return out
}

// IntervalMs returns the scan interval in milliseconds.
func (c Config) IntervalMs() int { return c.MonitorIntervalMs }
