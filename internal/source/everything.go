//go:build windows

package source

import (
	"context"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const everythingCacheTTL = 5 * time.Second

type everythingCacheEntry struct {
	at    time.Time
	paths []string
}

var (
	everythingCacheMu sync.Mutex
	everythingCache   = make(map[string]everythingCacheEntry)
)

func cachedEverythingSearch(esPath, name string) []string {
	key := strings.ToLower(esPath) + "|" + strings.ToLower(name)
	everythingCacheMu.Lock()
	if e, ok := everythingCache[key]; ok && time.Since(e.at) < everythingCacheTTL {
		everythingCacheMu.Unlock()
		return e.paths
	}
	everythingCacheMu.Unlock()

	paths := everythingSearch(esPath, name)

	everythingCacheMu.Lock()
	if len(everythingCache) >= 512 {
		everythingCache = make(map[string]everythingCacheEntry)
	}
	everythingCache[key] = everythingCacheEntry{at: time.Now(), paths: paths}
	everythingCacheMu.Unlock()
	return paths
}

// EverythingDownloadURL is the page where Everything and its command-line
// interface (es.exe) can be downloaded.
const EverythingDownloadURL = "https://www.voidtools.com/zh-cn/downloads/#cli"

// FindEverythingCLI locates Everything's command-line interface (es.exe).
// EVERYTHING_ES can override the automatic search.
func FindEverythingCLI() string {
	if p := strings.TrimSpace(os.Getenv("EVERYTHING_ES")); p != "" {
		if isRegularFile(p) {
			return p
		}
	}
	if p, err := exec.LookPath("es.exe"); err == nil && isRegularFile(p) {
		return p
	}
	var candidates []string
	add := func(parts ...string) { candidates = append(candidates, filepath.Join(parts...)) }
	for _, env := range []string{"ProgramFiles", "ProgramFiles(x86)", "LOCALAPPDATA"} {
		if dir := os.Getenv(env); dir != "" {
			add(dir, "Everything", "es.exe")
			add(dir, "Programs", "Everything", "es.exe")
		}
	}
	if local := os.Getenv("LOCALAPPDATA"); local != "" {
		// Installed through winget: Everything's CLI exposes an es.exe link here.
		add(local, "Microsoft", "WinGet", "Links", "es.exe")
	}
	if exe, err := os.Executable(); err == nil {
		add(filepath.Dir(exe), "es.exe")
	}
	for _, p := range candidates {
		if isRegularFile(p) {
			return p
		}
	}
	return ""
}

// EverythingCandidates searches the Everything index for files whose whole
// name matches a file name shown in the window title. This covers viewers such
// as the Windows Photos app that display a bare file name without exposing its
// directory.
func EverythingCandidates(esPath string, w Window) []Candidate {
	if esPath == "" || len(w.Titles) == 0 {
		return nil
	}
	var names []string
	seenName := make(map[string]bool)
	for _, title := range w.Titles {
		for _, n := range extractTitleNames(title) {
			base := strings.ToLower(filepath.Base(n))
			if base == "" || seenName[base] {
				continue
			}
			seenName[base] = true
			names = append(names, base)
		}
	}
	if len(names) == 0 {
		return nil
	}

	var out []Candidate
	seen := make(map[string]bool)
	for _, name := range names {
		for _, p := range cachedEverythingSearch(esPath, name) {
			if !IsImagePath(p) || !isRegularFile(p) {
				continue
			}
			key := strings.ToLower(p)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, Candidate{Path: p, Via: "everything"})
			if len(out) >= 24 {
				return out
			}
		}
	}
	return out
}

func everythingSearch(esPath, name string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	// ES 1.1 treats quotes and the wfn: function inconsistently (quoted names
	// can return no results at all), so pass the bare file name as the search
	// text and rely on parseEverythingPaths for the exact whole-name match.
	cmd := exec.CommandContext(ctx, esPath, "-full-path", "-n", "50", name)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("everything: %s %q: %v", esPath, name, err)
		}
		return nil
	}
	return parseEverythingPaths(out, name)
}

func parseEverythingPaths(out []byte, wantName string) []string {
	var res []string
	for _, line := range strings.Split(string(out), "\n") {
		p := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		p = strings.Trim(p, "\"")
		if p == "" || !strings.EqualFold(filepath.Base(p), wantName) {
			continue
		}
		res = append(res, p)
	}
	return res
}
