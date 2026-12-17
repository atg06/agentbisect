package session

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/atg06/agentbisect/internal/adapters/claudecode"
	"github.com/atg06/agentbisect/internal/adapters/codex"
	"github.com/atg06/agentbisect/internal/adapters/generic"
	"github.com/atg06/agentbisect/internal/model"
)

// Format is a detected transcript format.
type Format string

const (
	FormatGeneric Format = "generic"
	FormatCodex   Format = "codex"
	FormatClaude  Format = "claude"
)

// Detect inspects the first non-empty lines of a transcript.
func Detect(file string) (Format, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer f.Close()
	br := bufio.NewReaderSize(f, 1<<20)
	for n := 0; n < 20; n++ {
		line, err := br.ReadBytes('\n')
		line = bytes.TrimSpace(line)
		if len(line) > 0 {
			var m map[string]json.RawMessage
			if json.Unmarshal(line, &m) == nil {
				if _, ok := m["agentbisect"]; ok {
					return FormatGeneric, nil
				}
				var typ string
				_ = json.Unmarshal(m["type"], &typ)
				if typ == "session_meta" || typ == "response_item" || typ == "event_msg" || typ == "turn_context" {
					return FormatCodex, nil
				}
				// Legacy Codex: header object {id, timestamp, instructions} with no type.
				if _, hasID := m["id"]; hasID && typ == "" {
					if _, ok := m["sessionId"]; !ok {
						return FormatCodex, nil
					}
				}
				if typ == "function_call" || typ == "message" && m["role"] != nil && m["sessionId"] == nil {
					return FormatCodex, nil
				}
				if typ != "" {
					return FormatClaude, nil
				}
			}
		}
		if err != nil {
			break
		}
	}
	return "", fmt.Errorf("%s: unrecognized session format (expected agentbisect JSONL, Codex rollout or Claude Code transcript)", file)
}

// Load reads a session file, detecting generic, Codex or Claude Code format.
func Load(file string) (*model.Session, error) {
	fm, err := Detect(file)
	if err != nil {
		return nil, err
	}
	var s *model.Session
	switch fm {
	case FormatGeneric:
		var f *os.File
		if f, err = os.Open(file); err == nil {
			s, err = generic.Read(f)
			f.Close()
		}
	case FormatCodex:
		s, err = codex.ParseFile(file)
	default:
		s, err = claudecode.ParseFile(file)
	}
	if err != nil {
		return nil, err
	}
	if s.ID == "" {
		s.ID = strings.TrimSuffix(filepath.Base(file), ".jsonl")
	}
	return s, nil
}

// Rebase rewrites the session's paths to be relative to repoRoot (OZ-006).
// Adapters emit paths relative to Session.CWD, with absolute paths for files
// outside the CWD. If the CWD is a subdirectory of the repo, relative paths get
// the subdirectory prefix; absolute paths inside the repo become repo-relative;
// absolute paths outside the repo are dropped from the steps with a Warning.
// A step left without changes becomes opaque.
func Rebase(s *model.Session, repoRoot string) {
	prefix := ""
	if s.CWD != "" {
		if rel, ok := Within(repoRoot, s.CWD); ok {
			prefix = rel
		}
	}
	s.CWD = repoRoot // paths are now repo-relative; keeps Rebase idempotent
	dropped := map[string]bool{}
	for i := range s.Steps {
		st := &s.Steps[i]
		if len(st.Changes) == 0 {
			continue
		}
		var keep []model.FileChange
		var gone []string
		for _, c := range st.Changes {
			np, ok := rebasePath(c.Path, prefix, repoRoot)
			if !ok {
				gone = append(gone, c.Path)
				if !dropped[c.Path] {
					dropped[c.Path] = true
					s.Warnings = append(s.Warnings, "path outside the repository, ignored: "+c.Path)
				}
				continue
			}
			c.Path = np
			c.Patch = rebasePatchHeader(c.Patch, prefix, repoRoot)
			keep = append(keep, c)
		}
		st.Changes = keep
		if len(keep) == 0 && len(gone) > 0 && st.Op != model.OpOpaque {
			st.Op = model.OpOpaque
			if st.Command == "" {
				st.Command = "(outside repository) " + strings.Join(gone, ", ")
			}
		}
	}
}

func rebasePath(p, prefix, repoRoot string) (string, bool) {
	if IsAbs(p) {
		rel, ok := Within(repoRoot, p)
		if !ok || rel == "" {
			return "", false
		}
		return path.Clean(strings.ReplaceAll(rel, `\`, "/")), true
	}
	p = strings.ReplaceAll(p, `\`, "/")
	c := path.Clean(path.Join(prefix, p))
	if c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	return c, true
}

// rebasePatchHeader adjusts the "*** Update File:" source path of a Codex patch
// section the same way as FileChange.Path so the replay move contract holds.
func rebasePatchHeader(patch, prefix, repoRoot string) string {
	const h = "*** Update File: "
	if patch == "" || !strings.Contains(patch, h) {
		return patch
	}
	lines := strings.Split(patch, "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, h) {
			if np, ok := rebasePath(strings.TrimSpace(strings.TrimPrefix(l, h)), prefix, repoRoot); ok {
				lines[i] = h + np
			}
			break
		}
	}
	return strings.Join(lines, "\n")
}

// ErrNoSession is returned when no session could be selected.
var ErrNoSession = errors.New("no agent session found for this repository")
