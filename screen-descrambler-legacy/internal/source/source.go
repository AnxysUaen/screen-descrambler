//go:build windows

// Package source recovers the image file displayed by a window so it can be
// verified and decrypted at its native resolution instead of from lossy screen
// pixels.
package source

import (
	"path/filepath"
	"strings"
)

// Candidate is a possible source file for the image shown by a window.
type Candidate struct {
	Path string
	Via  string
	// PreviewPath is an optional smaller version of the same picture (for
	// example a viewer's _720 thumbnail). Callers can compare it with the
	// screen crop cheaply before decoding the full-resolution Path.
	PreviewPath string
	// Fallback marks a low-confidence guess from the recent-files list that
	// has no relationship to the window title or process. Callers should try
	// more specific sources (viewer caches, open handles) before these.
	Fallback bool
}

// Candidates returns plausible source image files for the window, ordered by
// confidence. It uses the owning processes' command lines, the window title
// and Explorer's recent-document lists. Open file handles are not inspected
// here; use OpenFileCandidates for that extra fallback.
func Candidates(w Window) []Candidate {
	var out []Candidate
	seen := make(map[string]bool)
	add := func(p, via string) {
		if p == "" {
			return
		}
		p = filepath.Clean(p)
		if !isRegularFile(p) {
			return
		}
		key := strings.ToLower(p)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, Candidate{Path: p, Via: via})
	}

	// 1. Command-line arguments of the owning process(es).
	var dirs []string
	for _, proc := range w.Processes {
		exeDir := ""
		if proc.ExePath != "" {
			exeDir = filepath.Dir(proc.ExePath)
		}
		for _, p := range pathsFromCommandLine(proc.CmdLine, proc.Cwd, exeDir) {
			add(p, "cmdline")
			dirs = append(dirs, filepath.Dir(p))
		}
		if proc.Cwd != "" {
			dirs = append(dirs, proc.Cwd)
		}
		if exeDir != "" {
			dirs = append(dirs, exeDir)
		}
	}
	dirs = uniqueDirs(dirs...)

	// 2. File names or paths shown in the window title(s).
	var names []string
	seenName := make(map[string]bool)
	for _, title := range w.Titles {
		for _, n := range extractTitleNames(title) {
			key := strings.ToLower(n)
			if seenName[key] {
				continue
			}
			seenName[key] = true
			names = append(names, n)
		}
	}
	for _, n := range names {
		if filepath.IsAbs(n) {
			add(n, "title")
		}
	}
	for _, n := range names {
		if filepath.IsAbs(n) {
			continue
		}
		for _, d := range dirs {
			add(filepath.Join(d, n), "title-dir")
		}
	}

	// 3. Match title names against Explorer's recent-document lists.
	recent := recentPaths()
	if len(names) > 0 {
		for _, n := range names {
			base := strings.ToLower(filepath.Base(n))
			for _, rp := range recent {
				if strings.ToLower(filepath.Base(rp)) == base {
					add(rp, "recent")
				}
			}
		}
	}

	// 4. Last resort: the most recent image files. Viewers such as the modern
	// Photos app expose no file name in the title or command line, but the
	// image was almost always just opened from Explorer or a file dialog and
	// sits near the front of the recent lists. Callers cheaply filter these by
	// aspect ratio and verify each file's contents before using it.
	const maxRecentFallback = 16
	added := 0
	for _, rp := range recent {
		if added >= maxRecentFallback {
			break
		}
		key := strings.ToLower(filepath.Clean(rp))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, Candidate{Path: rp, Via: "recent-unmatched", Fallback: true})
		added++
	}
	return out
}
