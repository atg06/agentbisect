package session

import (
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var driveRe = regexp.MustCompile(`^[A-Za-z]:([\\/]|$)`)

// IsAbs reports whether p is an absolute path in POSIX, Windows drive or UNC form,
// regardless of the host OS (transcripts may come from another machine).
func IsAbs(p string) bool {
	return strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) || driveRe.MatchString(p)
}

// slashes converts Windows separators to "/" for Windows-style paths (or on
// Windows itself) and trims trailing slashes.
func slashes(p string) string {
	if runtime.GOOS == "windows" || driveRe.MatchString(p) || strings.HasPrefix(p, `\\`) {
		p = strings.ReplaceAll(p, `\`, "/")
	}
	for len(p) > 1 && strings.HasSuffix(p, "/") && !strings.HasSuffix(p, ":/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

// resolve follows symlinks when the path exists on this machine.
func resolve(p string) string {
	if filepath.IsAbs(p) {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return slashes(r)
		}
	}
	return p
}

func insensitive(p string) bool {
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin" || driveRe.MatchString(p)
}

func hasPrefixDir(p, root string) (string, bool) {
	if insensitive(root) {
		if len(p) >= len(root) && strings.EqualFold(p[:len(root)], root) {
			p = root + p[len(root):]
		}
	}
	if p == root {
		return "", true
	}
	pre := root
	if !strings.HasSuffix(pre, "/") {
		pre += "/"
	}
	if strings.HasPrefix(p, pre) {
		return p[len(pre):], true
	}
	return "", false
}

// Within reports whether p equals root or lies inside it and returns the
// forward-slash relative path ("" when equal). Windows and macOS compare case
// insensitively; if the lexical comparison fails, symlinks are resolved on both
// sides and compared again.
func Within(root, p string) (string, bool) {
	if root == "" || p == "" {
		return "", false
	}
	r, q := slashes(root), slashes(p)
	if rel, ok := hasPrefixDir(q, r); ok {
		return rel, true
	}
	r2, q2 := resolve(r), resolve(q)
	if r2 != r || q2 != q {
		return hasPrefixDir(q2, r2)
	}
	return "", false
}
