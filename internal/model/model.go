// Package model holds the shared contract (Session, Step, FileChange). OZ-001.
package model

import (
	"sort"
	"time"
)

// Op is the kind of operation a step performs.
type Op string // "write" | "edit" | "delete" | "opaque"

const (
	OpWrite  Op = "write"
	OpEdit   Op = "edit"
	OpDelete Op = "delete"
	OpOpaque Op = "opaque"
)

type FileChange struct {
	Path    string  // repo-relative, forward slashes
	Before  *string // full content before (nil = unknown / file absent if Created)
	After   *string // full content after (nil = unknown; see Deleted)
	Created bool
	Deleted bool // file removed by this change
	// for "edit" ops when Before unknown: ordered replacements
	Edits []Replace
	Patch string // apply_patch hunk text for this file (codex), applied by replay
}

type Replace struct {
	Old, New string
	All      bool
}

type Step struct {
	Index     int // 1-based
	Time      time.Time
	Tool      string // "Edit","Write","MultiEdit","apply_patch","Bash",...
	Op        Op
	Changes   []FileChange
	Command   string // for opaque (shell) steps
	Prompt    string // last user prompt before this step
	Reasoning string // assistant text immediately before the tool call (trimmed)
	ToolUseID string
}

type Session struct {
	ID, Agent, CWD, GitBranch string
	BaseCommit                string // git commit the session started from, if the transcript records it
	Started                   time.Time
	Steps                     []Step
	Warnings                  []string
}

// Drift records an untracked change detected during replay.
type Drift struct {
	Step   int
	Path   string
	Reason string
}

// Str returns a pointer to s.
func Str(s string) *string { return &s }

// TouchedPaths returns the sorted unique set of paths changed by the session.
func (s Session) TouchedPaths() []string {
	seen := map[string]struct{}{}
	for _, st := range s.Steps {
		for _, c := range st.Changes {
			seen[c.Path] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// IsOpaque reports whether the step changes no tracked files (e.g. shell).
func (st Step) IsOpaque() bool {
	return st.Op == OpOpaque
}
