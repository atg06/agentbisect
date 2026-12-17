package report

import (
	"encoding/json"
	"io"
	"time"
)

type jsonReport struct {
	Session jsonSession `json:"session"`
	Steps   []jsonStep  `json:"steps"`
	Bisect  *jsonBisect `json:"bisect,omitempty"`
}

type jsonSession struct {
	ID        string   `json:"id"`
	Agent     string   `json:"agent"`
	CWD       string   `json:"cwd"`
	Branch    string   `json:"branch"`
	Started   string   `json:"started,omitempty"`
	StepCount int      `json:"step_count"`
	Warnings  []string `json:"warnings"`
}

type jsonFile struct {
	Path    string `json:"path"`
	Added   int    `json:"added"`
	Removed int    `json:"removed"`
	Diff    string `json:"diff"`
	Created bool   `json:"created"`
	Deleted bool   `json:"deleted"`
}

type jsonStep struct {
	Index     int        `json:"index"`
	Time      string     `json:"time,omitempty"`
	Tool      string     `json:"tool"`
	Op        string     `json:"op"`
	Files     []jsonFile `json:"files"`
	Prompt    string     `json:"prompt"`
	Reasoning string     `json:"reasoning"`
	Command   string     `json:"command"`
	Drift     []string   `json:"drift"`
}

type jsonRun struct {
	Step       int    `json:"step"`
	Pass       bool   `json:"pass"`
	Flaky      bool   `json:"flaky"`
	Attempts   int    `json:"attempts"`
	DurationMS int64  `json:"duration_ms"`
	OutputTail string `json:"output_tail"`
}

type jsonBisect struct {
	Culprit int       `json:"culprit"`
	TestCmd string    `json:"test_cmd"`
	Base    string    `json:"base"`
	Runs    []jsonRun `json:"runs"`
	TotalMS int64     `json:"total_ms"`
	Note    string    `json:"note"`
}

func ts(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func nz(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// JSON writes a stable, snake_case JSON document (indented, trailing newline).
func JSON(w io.Writer, r Report) error {
	out := jsonReport{
		Session: jsonSession{
			ID: r.Session.ID, Agent: r.Session.Agent, CWD: r.Session.CWD,
			Branch: r.Session.Branch, Started: ts(r.Session.Started),
			StepCount: r.Session.StepCount, Warnings: nz(r.Session.Warnings),
		},
		Steps: make([]jsonStep, 0, len(r.Steps)),
	}
	for _, s := range r.Steps {
		js := jsonStep{
			Index: s.Index, Time: ts(s.Time), Tool: s.Tool, Op: s.Op,
			Prompt: s.Prompt, Reasoning: s.Reasoning, Command: s.Command,
			Drift: nz(s.Drift), Files: make([]jsonFile, 0, len(s.Files)),
		}
		for _, f := range s.Files {
			js.Files = append(js.Files, jsonFile{f.Path, f.Added, f.Removed, f.Diff, f.Created, f.Deleted})
		}
		out.Steps = append(out.Steps, js)
	}
	if b := r.Bisect; b != nil {
		jb := &jsonBisect{
			Culprit: b.Culprit, TestCmd: b.TestCmd, Base: b.Base,
			TotalMS: b.Total.Milliseconds(), Note: b.Note,
			Runs: make([]jsonRun, 0, len(b.Runs)),
		}
		for _, ru := range b.Runs {
			jb.Runs = append(jb.Runs, jsonRun{ru.Step, ru.Pass, ru.Flaky, ru.Attempts, ru.Duration.Milliseconds(), ru.OutputTail})
		}
		out.Bisect = jb
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(out)
}
