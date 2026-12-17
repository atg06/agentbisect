package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/atg06/agentbisect/internal/discover"
	"github.com/atg06/agentbisect/internal/model"
	"github.com/atg06/agentbisect/internal/session"
)

type env struct {
	stdout, stderr io.Writer
	json, noColor  bool
	dir            string
	cur            command
	repo           string
}

// color reports whether ANSI colors may be written to w.
func (e *env) colorFor(w io.Writer) bool {
	if e.noColor || os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb" {
		return false
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if runtime.GOOS == "windows" && os.Getenv("WT_SESSION") == "" && os.Getenv("TERM") == "" && os.Getenv("ConEmuANSI") != "ON" {
		return false
	}
	return true
}

func (e *env) color() bool    { return e.colorFor(e.stdout) }
func (e *env) errColor() bool { return e.colorFor(e.stderr) }

func (e *env) workDir() string {
	if e.dir != "" {
		return e.dir
	}
	d, err := os.Getwd()
	if err != nil {
		return "."
	}
	return d
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", errors.New(msg)
	}
	return strings.TrimSpace(out.String()), nil
}

// repoRoot returns the top-level directory of the git repository.
func (e *env) repoRoot() (string, error) {
	if e.repo != "" {
		return e.repo, nil
	}
	if _, err := exec.LookPath("git"); err != nil {
		return "", errors.New("git was not found in PATH (agentbisect needs the git CLI)")
	}
	out, err := git(e.workDir(), "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("not inside a git repository (run agentbisect in your project, or use -C <dir>): %v", err)
	}
	e.repo = filepath.FromSlash(out)
	return e.repo, nil
}

func homeDir() string {
	h, _ := os.UserHomeDir()
	return h
}

// loaded is a session selected, loaded and rebased onto the repository.
type loaded struct {
	s    *model.Session
	path string
	repo string
}

// findSession resolves --session (ID prefix, file path, "latest") and loads it.
func (e *env) findSession(spec string) (*loaded, error) {
	repo, err := e.repoRoot()
	if err != nil {
		return nil, err
	}
	var path string
	if spec != "" && spec != "latest" {
		if fi, err := os.Stat(spec); err == nil && fi.Mode().IsRegular() {
			path = spec
		}
	}
	if path == "" {
		entries, err := discover.Find(repo, nil, homeDir())
		if err != nil {
			return nil, err
		}
		switch {
		case spec == "" || spec == "latest":
			if len(entries) == 0 {
				return nil, fmt.Errorf("%w\n  looked in ~/.claude/projects and ~/.codex/sessions for sessions whose cwd is inside %s\n  pass --session <file.jsonl> to use a transcript directly", session.ErrNoSession, repo)
			}
			pick := entries[0]
			for _, en := range entries {
				if en.Steps > 0 {
					pick = en
					break
				}
			}
			path = pick.Path
		default:
			var hits []discover.Entry
			for _, en := range entries {
				base := strings.TrimSuffix(filepath.Base(en.Path), ".jsonl")
				if strings.HasPrefix(en.ID, spec) || strings.HasPrefix(base, spec) {
					hits = append(hits, en)
				}
			}
			switch len(hits) {
			case 0:
				return nil, fmt.Errorf("no session matches %q (not a file, not an ID prefix of a session of this repository; see: agentbisect sessions)", spec)
			case 1:
				path = hits[0].Path
			default:
				var ids []string
				for _, h := range hits {
					ids = append(ids, h.ID)
				}
				return nil, fmt.Errorf("session ID prefix %q is ambiguous (%s); use a longer prefix", spec, strings.Join(ids, ", "))
			}
		}
	}
	s, err := session.Load(path)
	if err != nil {
		return nil, err
	}
	session.Rebase(s, repo)
	return &loaded{s: s, path: path, repo: repo}, nil
}

// chooseBase picks the git ref the replay starts from and says why.
func chooseBase(l *loaded, flagBase string) (ref, display, why string) {
	if flagBase != "" {
		return flagBase, flagBase, "from --base"
	}
	if c := l.s.BaseCommit; c != "" {
		if _, err := git(l.repo, "cat-file", "-e", c+"^{commit}"); err == nil {
			short := c
			if len(short) > 8 {
				short = short[:8]
			}
			return c, short, "commit recorded by the session"
		}
		return "HEAD", "HEAD", fmt.Sprintf("session commit %.8s is not in this repository", c)
	}
	return "HEAD", "HEAD", "session records no commit"
}
