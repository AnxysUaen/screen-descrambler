//go:build windows

package source

import (
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// AppImageCandidates returns image files from a known viewer's private picture
// cache whose aspect ratio matches the displayed rectangle. Some viewers (for
// example QQ) show cached chat images or received files from these folders and
// expose neither a file name nor a suitable command line, so the cache is the
// only place the source file can be recovered from.
func AppImageCandidates(w Window, rectW, rectH int) []Candidate {
	return appImageCandidates(appCacheSpecs(w), rectW, rectH)
}

func appImageCandidates(specs []appCacheSpec, rectW, rectH int) []Candidate {
	if len(specs) == 0 || rectW <= 0 || rectH <= 0 {
		return nil
	}
	rectAR := float64(rectW) / float64(rectH)
	type groupSize struct {
		path string
		area int
		ori  bool
	}
	var order []string
	groups := make(map[string][]groupSize)
	seen := make(map[string]bool)
	for _, spec := range specs {
		for _, e := range cachedAppImages(spec) {
			w, h, ok := cachedImageSize(e.path, e.mod)
			if !ok || w <= 0 || h <= 0 {
				continue
			}
			ar := float64(w) / float64(h)
			if math.Abs(ar-rectAR) > rectAR*0.02 {
				continue
			}
			key := strings.ToLower(e.path)
			if seen[key] {
				continue
			}
			seen[key] = true
			group := appImageGroupKey(e.path)
			if _, ok := groups[group]; !ok {
				order = append(order, group)
			}
			groups[group] = append(groups[group], groupSize{path: e.path, area: w * h, ori: e.ori})
			if len(order) >= 24 {
				break
			}
		}
	}
	out := make([]Candidate, 0, len(order))
	for _, group := range order {
		if len(out) >= 24 {
			break
		}
		entries := groups[group]
		// Prefer the original for the final overlay, and the largest thumbnail
		// as a cheap content-match prefilter before decoding the original.
		var best, preview groupSize
		haveBest, havePreview := false, false
		for _, e := range entries {
			if !haveBest || (e.ori && !best.ori) || (e.ori == best.ori && e.area > best.area) {
				best = e
				haveBest = true
			}
			if !e.ori && (!havePreview || e.area > preview.area) {
				preview = e
				havePreview = true
			}
		}
		c := Candidate{Path: best.path, Via: "app-cache"}
		if havePreview && !strings.EqualFold(preview.path, best.path) {
			c.PreviewPath = preview.path
		}
		out = append(out, c)
	}
	return out
}

// appImageGroupKey maps QQ-style "hash.jpg", "hash_0.jpg" and
// "hash_720.jpg" files in the same month folder to one group key.
func appImageGroupKey(path string) string {
	dir := filepath.Dir(path)
	monthDir := filepath.Dir(dir)
	base := strings.ToLower(filepath.Base(path))
	ext := filepath.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	if i := strings.LastIndexByte(stem, '_'); i > 0 {
		suffix := stem[i+1:]
		allDigits := suffix != ""
		for _, c := range suffix {
			if c < '0' || c > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			stem = stem[:i]
		}
	}
	return strings.ToLower(monthDir) + "|" + stem
}

// appCacheSpec describes a viewer's picture-cache folder. mustContain is a
// lower-case path fragment that image files inside the folder must carry, so
// unrelated files elsewhere under the root are ignored.
type appCacheSpec struct {
	root        string
	mustContain string
}

func appCacheSpecs(w Window) []appCacheSpec {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	var specs []appCacheSpec
	seen := make(map[string]bool)
	add := func(root, fragment string) {
		key := strings.ToLower(filepath.Clean(root)) + "|" + fragment
		if seen[key] {
			return
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			return
		}
		seen[key] = true
		specs = append(specs, appCacheSpec{root: root, mustContain: fragment})
	}
	for _, p := range w.Processes {
		exe := strings.ToLower(p.ExePath)
		switch {
		case strings.Contains(exe, `\tencent\qq`):
			add(filepath.Join(home, "Documents", "Tencent Files"), `\nt_data\pic\`)
		case strings.Contains(exe, `\tencent\wechat`) || strings.Contains(exe, `\tencent\weixin`):
			add(filepath.Join(home, "Documents", "WeChat Files"), `\filestorage\image\`)
			add(filepath.Join(home, "Documents", "xwechat_files"), `\msg\file\`)
		}
	}
	return specs
}

type appImageEntry struct {
	path string
	mod  time.Time
	ori  bool
}

type imageSizeCacheEntry struct {
	mod  time.Time
	w, h int
	ok   bool
}

var (
	imageSizeMu    sync.Mutex
	imageSizeCache = make(map[string]imageSizeCacheEntry)
)

// cachedImageSize returns the header dimensions of path, remembering them per
// modification time. Candidate lists are re-evaluated on every probe, so this
// avoids reopening every cached image and decoding its header again.
func cachedImageSize(path string, mod time.Time) (w, h int, ok bool) {
	imageSizeMu.Lock()
	if e, hit := imageSizeCache[path]; hit && e.mod.Equal(mod) {
		imageSizeMu.Unlock()
		return e.w, e.h, e.ok
	}
	imageSizeMu.Unlock()

	w, h, err := ImageSize(path)
	ok = err == nil

	imageSizeMu.Lock()
	if len(imageSizeCache) >= 4096 {
		imageSizeCache = make(map[string]imageSizeCacheEntry)
	}
	imageSizeCache[path] = imageSizeCacheEntry{mod: mod, w: w, h: h, ok: ok}
	imageSizeMu.Unlock()
	return w, h, ok
}

type appImageIndexEntry struct {
	at      time.Time
	entries []appImageEntry
}

const (
	appImageCacheTTL  = 10 * time.Second
	maxAppImageScan   = 1024
	appImageScanLimit = 50000
)

var (
	appImageMu    sync.Mutex
	appImageCache = make(map[string]appImageIndexEntry)
)

func cachedAppImages(spec appCacheSpec) []appImageEntry {
	key := strings.ToLower(filepath.Clean(spec.root)) + "|" + spec.mustContain
	appImageMu.Lock()
	if e, ok := appImageCache[key]; ok && time.Since(e.at) < appImageCacheTTL {
		appImageMu.Unlock()
		return e.entries
	}
	appImageMu.Unlock()

	entries := scanAppImages(spec)

	appImageMu.Lock()
	appImageCache[key] = appImageIndexEntry{at: time.Now(), entries: entries}
	appImageMu.Unlock()
	return entries
}

func scanAppImages(spec appCacheSpec) []appImageEntry {
	var entries []appImageEntry
	visited := 0
	filepath.WalkDir(spec.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := strings.ToLower(d.Name())
			if name == "tile_files" || name == "nt_temp" {
				return fs.SkipDir
			}
			return nil
		}
		visited++
		if visited > appImageScanLimit {
			return fs.SkipAll
		}
		if !IsImagePath(path) {
			return nil
		}
		lower := strings.ToLower(path)
		if !strings.Contains(lower, spec.mustContain) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		entries = append(entries, appImageEntry{
			path: path,
			mod:  info.ModTime(),
			ori:  strings.Contains(lower, `\ori\`),
		})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].ori != entries[j].ori {
			return entries[i].ori
		}
		if !entries[i].mod.Equal(entries[j].mod) {
			return entries[i].mod.After(entries[j].mod)
		}
		return entries[i].path < entries[j].path
	})
	if len(entries) > maxAppImageScan {
		entries = entries[:maxAppImageScan]
	}
	return entries
}
