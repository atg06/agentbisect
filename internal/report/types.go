package report

import "time"

// SessionView is a model-independent summary of a session.
type SessionView struct {
	ID        string
	Agent     string
	CWD       string
	Branch    string
	Started   time.Time
	StepCount int
	Warnings  []string
}

// FileView is one file touched by a step.
type FileView struct {
	Path    string
	Added   int
	Removed int
	Diff    string // unified diff
	Created bool
	Deleted bool
}

// StepView is one step of the session.
type StepView struct {
	Index     int
	Time      time.Time
	Tool      string
	Op        string // write | edit | delete | opaque
	Files     []FileView
	Prompt    string
	Reasoning string
	Command   string
	Drift     []string
}

// RunView is one test execution at a given step state.
type RunView struct {
	Step       int
	Pass       bool
	Flaky      bool
	Attempts   int
	Duration   time.Duration
	OutputTail string
}

// BisectView is the result of a bisect.
type BisectView struct {
	Culprit int // 0 = none
	TestCmd string
	Base    string
	Runs    []RunView
	Total   time.Duration
	Note    string
}

// Report is everything a renderer needs.
type Report struct {
	Session SessionView
	Steps   []StepView
	Bisect  *BisectView
}

func (s StepView) opaque() bool { return s.Op == "opaque" }

func (s StepView) added() (a int) {
	for _, f := range s.Files {
		a += f.Added
	}
	return
}

func (s StepView) removed() (a int) {
	for _, f := range s.Files {
		a += f.Removed
	}
	return
}

func (r Report) step(idx int) (StepView, bool) {
	for _, s := range r.Steps {
		if s.Index == idx {
			return s, true
		}
	}
	return StepView{}, false
}

// TimeLayout is the human-readable timestamp layout shared by every
// non-JSON view: local time plus a short numeric zone, e.g. "2026-02-03 12:00:05 +03".
const TimeLayout = "2006-01-02 15:04:05 -07"

// FormatTime renders t in the local time zone using TimeLayout.
func FormatTime(t time.Time) string { return t.Local().Format(TimeLayout) }
