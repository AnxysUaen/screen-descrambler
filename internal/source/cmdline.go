package source

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

var imageExtensions = map[string]bool{
	".png":  true,
	".jpg":  true,
	".jpeg": true,
	".jpe":  true,
	".bmp":  true,
	".gif":  true,
	".webp": true,
	".tif":  true,
	".tiff": true,
}

// IsImagePath reports whether p has a recognised image file extension.
func IsImagePath(p string) bool {
	return imageExtensions[strings.ToLower(filepath.Ext(p))]
}

func isRegularFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// splitCommandLine tokenizes a Windows command line using the standard quote
// and backslash escaping rules.
func splitCommandLine(cmd string) []string {
	var args []string
	var cur strings.Builder
	inQuotes := false
	haveArg := false
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '\\':
			j := i
			for j < len(cmd) && cmd[j] == '\\' {
				j++
			}
			n := j - i
			if j < len(cmd) && cmd[j] == '"' {
				cur.WriteString(strings.Repeat(`\`, n/2))
				if n%2 == 1 {
					cur.WriteByte('"')
				} else {
					inQuotes = !inQuotes
				}
				i = j
			} else {
				cur.WriteString(strings.Repeat(`\`, n))
				i = j - 1
			}
			haveArg = true
		case c == '"':
			inQuotes = !inQuotes
			haveArg = true
		case (c == ' ' || c == '\t') && !inQuotes:
			if haveArg {
				args = append(args, cur.String())
				cur.Reset()
				haveArg = false
			}
		default:
			cur.WriteByte(c)
			haveArg = true
		}
	}
	if haveArg {
		args = append(args, cur.String())
	}
	return args
}

func isASCIILetter(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// tokenToPath converts a command-line token (optionally a file:// URL) into a
// local path when it names an image.
func tokenToPath(token string) string {
	token = strings.TrimSpace(token)
	if token == "" {
		return ""
	}
	lower := strings.ToLower(token)
	if strings.HasPrefix(lower, "file:") {
		u, err := url.Parse(token)
		if err != nil || !strings.EqualFold(u.Scheme, "file") {
			return ""
		}
		p := u.Path
		if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
			p = "//" + u.Host + p
		}
		// file:///C:/dir/a.png has a leading slash before the drive letter.
		if len(p) >= 3 && p[0] == '/' && p[2] == ':' && isASCIILetter(p[1]) {
			p = p[1:]
		}
		p = filepath.FromSlash(p)
		if !IsImagePath(p) {
			return ""
		}
		return p
	}
	if strings.HasPrefix(token, "-") {
		return ""
	}
	p := filepath.FromSlash(token)
	if !IsImagePath(p) {
		return ""
	}
	return p
}

// pathsFromCommandLine extracts existing image file arguments from a process
// command line. Relative paths are resolved against the process working
// directory and executable directory.
func pathsFromCommandLine(cmd, cwd, exeDir string) []string {
	if cmd == "" {
		return nil
	}
	args := splitCommandLine(cmd)
	var raw []string
	for _, a := range args {
		if strings.HasPrefix(a, "-") {
			if eq := strings.IndexByte(a, '='); eq >= 0 {
				raw = append(raw, a[eq+1:])
			}
			continue
		}
		raw = append(raw, a)
	}
	dirs := uniqueDirs(cwd, exeDir)
	var out []string
	seen := make(map[string]bool)
	for _, token := range raw {
		p := tokenToPath(token)
		if p == "" {
			continue
		}
		resolved := resolveCandidatePath(p, dirs)
		if resolved == "" {
			continue
		}
		key := strings.ToLower(resolved)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, resolved)
	}
	return out
}

func resolveCandidatePath(p string, dirs []string) string {
	if p == "" {
		return ""
	}
	if filepath.IsAbs(p) || strings.HasPrefix(p, `\\`) {
		if isRegularFile(p) {
			return filepath.Clean(p)
		}
		return ""
	}
	for _, d := range dirs {
		if d == "" {
			continue
		}
		q := filepath.Join(d, p)
		if isRegularFile(q) {
			return filepath.Clean(q)
		}
	}
	return ""
}

func uniqueDirs(dirs ...string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, d := range dirs {
		if d == "" {
			continue
		}
		key := strings.ToLower(filepath.Clean(d))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, d)
	}
	return out
}

var titleSeparators = strings.NewReplacer(
	" - ", "\n",
	" | ", "\n",
	" — ", "\n",
	" – ", "\n",
	" • ", "\n",
	" · ", "\n",
	"[", "\n",
	"]", "\n",
	"(", "\n",
	")", "\n",
	"\t", "\n",
	"\r", "\n",
)

// extractTitleNames pulls image file names or paths out of a window title,
// e.g. "photo.png - Photos" -> ["photo.png"].
func extractTitleNames(title string) []string {
	if title == "" {
		return nil
	}
	parts := strings.Split(titleSeparators.Replace(title), "\n")
	var out []string
	seen := make(map[string]bool)
	add := func(s string) {
		s = strings.TrimSpace(strings.Trim(s, `"'`))
		if s == "" || !IsImagePath(s) {
			return
		}
		key := strings.ToLower(s)
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, s)
	}
	for _, part := range parts {
		add(part)
		add(strings.TrimRight(part, " *"))
		if i := strings.LastIndexAny(part, `\/`); i >= 0 {
			add(part[i+1:])
		}
	}
	return out
}
