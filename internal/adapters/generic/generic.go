package generic

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/atg06/agentbisect/internal/model"
)

// Version is the format version written to the header line.
const Version = 1

type headerLine struct {
	Agentbisect int         `json:"agentbisect"`
	Session     sessionMeta `json:"session"`
}

type sessionMeta struct {
	ID         string    `json:"id"`
	Agent      string    `json:"agent"`
	CWD        string    `json:"cwd"`
	GitBranch  string    `json:"git_branch"`
	BaseCommit string    `json:"base_commit"`
	Started    time.Time `json:"started"`
	Warnings   []string  `json:"warnings,omitempty"`
}

type replace struct {
	Old string `json:"old"`
	New string `json:"new"`
	All bool   `json:"all,omitempty"`
}

type fileChange struct {
	Path    string    `json:"path"`
	Before  *string   `json:"before"`
	After   *string   `json:"after"`
	Created bool      `json:"created,omitempty"`
	Deleted bool      `json:"deleted,omitempty"`
	Edits   []replace `json:"edits,omitempty"`
	Patch   string    `json:"patch,omitempty"`
}

type step struct {
	Index     int          `json:"index"`
	Time      time.Time    `json:"time"`
	Tool      string       `json:"tool"`
	Op        string       `json:"op"`
	Changes   []fileChange `json:"changes,omitempty"`
	Command   string       `json:"command,omitempty"`
	Prompt    string       `json:"prompt,omitempty"`
	Reasoning string       `json:"reasoning,omitempty"`
	ToolUseID string       `json:"tool_use_id,omitempty"`
}

// Write serializes s as agentbisect JSONL.
func Write(w io.Writer, s *model.Session) error {
	if s == nil {
		return fmt.Errorf("generic: nil session")
	}
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	h := headerLine{Agentbisect: Version, Session: sessionMeta{
		ID: s.ID, Agent: s.Agent, CWD: s.CWD, GitBranch: s.GitBranch,
		BaseCommit: s.BaseCommit, Started: s.Started, Warnings: s.Warnings}}
	if err := enc.Encode(h); err != nil {
		return err
	}
	for _, st := range s.Steps {
		d := step{Index: st.Index, Time: st.Time, Tool: st.Tool, Op: string(st.Op),
			Command: st.Command, Prompt: st.Prompt, Reasoning: st.Reasoning, ToolUseID: st.ToolUseID}
		for _, c := range st.Changes {
			fc := fileChange{Path: c.Path, Before: c.Before, After: c.After,
				Created: c.Created, Deleted: c.Deleted, Patch: c.Patch}
			for _, e := range c.Edits {
				fc.Edits = append(fc.Edits, replace{e.Old, e.New, e.All})
			}
			d.Changes = append(d.Changes, fc)
		}
		if err := enc.Encode(d); err != nil {
			return err
		}
	}
	return nil
}

// Read parses agentbisect JSONL into a Session.
func Read(r io.Reader) (*model.Session, error) {
	br := bufio.NewReaderSize(r, 1<<20)
	var s *model.Session
	n := 0
	for {
		line, err := br.ReadBytes('\n')
		if err != nil && err != io.EOF {
			return nil, err
		}
		if strings.TrimSpace(string(line)) != "" {
			n++
			if s == nil {
				var h headerLine
				if e := json.Unmarshal(line, &h); e != nil {
					return nil, fmt.Errorf("generic: line %d: invalid header: %w", n, e)
				}
				if h.Agentbisect == 0 {
					return nil, fmt.Errorf("generic: line %d: not an agentbisect file (missing \"agentbisect\" version)", n)
				}
				if h.Agentbisect > Version {
					return nil, fmt.Errorf("generic: format version %d is newer than supported version %d", h.Agentbisect, Version)
				}
				m := h.Session
				s = &model.Session{ID: m.ID, Agent: m.Agent, CWD: m.CWD, GitBranch: m.GitBranch,
					BaseCommit: m.BaseCommit, Started: m.Started, Warnings: m.Warnings}
			} else {
				var d step
				if e := json.Unmarshal(line, &d); e != nil {
					return nil, fmt.Errorf("generic: line %d: invalid step: %w", n, e)
				}
				st := model.Step{Index: d.Index, Time: d.Time, Tool: d.Tool, Op: model.Op(d.Op),
					Command: d.Command, Prompt: d.Prompt, Reasoning: d.Reasoning, ToolUseID: d.ToolUseID}
				if st.Index == 0 {
					st.Index = len(s.Steps) + 1
				}
				if st.Op == "" {
					st.Op = model.OpEdit
				}
				for _, c := range d.Changes {
					fc := model.FileChange{Path: c.Path, Before: c.Before, After: c.After,
						Created: c.Created, Deleted: c.Deleted, Patch: c.Patch}
					for _, e := range c.Edits {
						fc.Edits = append(fc.Edits, model.Replace{Old: e.Old, New: e.New, All: e.All})
					}
					st.Changes = append(st.Changes, fc)
				}
				s.Steps = append(s.Steps, st)
			}
		}
		if err == io.EOF {
			break
		}
	}
	if s == nil {
		return nil, fmt.Errorf("generic: empty input (no header line)")
	}
	return s, nil
}
