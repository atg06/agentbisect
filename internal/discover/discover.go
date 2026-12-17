package discover

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atg06/agentbisect/internal/adapters/claudecode"
	"github.com/atg06/agentbisect/internal/adapters/codex"
	"github.com/atg06/agentbisect/internal/session"
)

// Agent names used in Entry.Agent and accepted by Find.
const (
	Claude = "claude"
	Codex  = "codex"
)

// Entry describes one discovered session transcript.
type Entry struct {
	Agent       string // "claude" | "codex"
	Path        string
	ID          string
	CWD         string
	Branch      string
	Started     time.Time
	Ended       time.Time
	FirstPrompt string
	Steps       int
}

// Find returns the sessions of the given agents (nil, empty or "all" = every
// agent) whose working directory is repoRoot or inside it, newest first.
// homeDir replaces the user's home directory; CLAUDE_CONFIG_DIR and CODEX_HOME,
// when set, are searched in addition to ~/.claude and ~/.codex.
func Find(repoRoot string, agents []string, homeDir string) ([]Entry, error) {
	wantClaude, wantCodex := len(agents) == 0, len(agents) == 0
	for _, a := range agents {
		switch strings.ToLower(strings.TrimSpace(a)) {
		case "all", "":
			wantClaude, wantCodex = true, true
		case "claude", "claude-code", "claudecode":
			wantClaude = true
		case "codex":
			wantCodex = true
		}
	}
	var out []Entry
	seen := map[string]bool{}
	add := func(e Entry) {
		key := filepath.Clean(e.Path)
		if r, err := filepath.EvalSymlinks(key); err == nil {
			key = r
		}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, e)
	}
	if wantClaude {
		for _, base := range roots(homeDir, ".claude", "CLAUDE_CONFIG_DIR") {
			files, _ := filepath.Glob(filepath.Join(base, "projects", "*", "*.jsonl"))
			for _, f := range files {
				h, err := claudecode.ReadHeader(f)
				if err != nil || h.CWD == "" {
					continue
				}
				if _, ok := session.Within(repoRoot, h.CWD); !ok {
					continue
				}
				add(Entry{Agent: Claude, Path: f, ID: h.SessionID, CWD: h.CWD, Branch: h.GitBranch,
					Started: h.FirstTime, Ended: h.LastTime, FirstPrompt: h.FirstPrompt, Steps: h.Steps})
			}
		}
	}
	if wantCodex {
		for _, base := range roots(homeDir, ".codex", "CODEX_HOME") {
			dir := filepath.Join(base, "sessions")
			_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return nil
				}
				n := d.Name()
				if !strings.HasPrefix(n, "rollout-") || !strings.HasSuffix(n, ".jsonl") {
					return nil
				}
				h, err := codex.ReadHeader(p)
				if err != nil || h.CWD == "" {
					return nil
				}
				if _, ok := session.Within(repoRoot, h.CWD); !ok {
					return nil
				}
				add(Entry{Agent: Codex, Path: p, ID: h.ID, CWD: h.CWD, Branch: h.Branch,
					Started: h.Started, Ended: h.Ended, FirstPrompt: h.FirstPrompt, Steps: h.Steps})
				return nil
			})
		}
	}
	for i := range out {
		if out[i].Ended.IsZero() {
			if fi, err := os.Stat(out[i].Path); err == nil {
				out[i].Ended = fi.ModTime()
			} else {
				out[i].Ended = out[i].Started
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if !out[i].Ended.Equal(out[j].Ended) {
			return out[i].Ended.After(out[j].Ended)
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}

// roots lists the config directories to search: the env override first, then
// <home>/<dot>.
func roots(home, dot, env string) []string {
	var r []string
	if v := os.Getenv(env); v != "" {
		for _, p := range filepath.SplitList(v) {
			if p != "" {
				r = append(r, p)
			}
		}
	}
	if home != "" {
		r = append(r, filepath.Join(home, dot))
	}
	return r
}
