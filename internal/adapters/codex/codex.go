package codex

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/atg06/agentbisect/internal/applypatch"
	"github.com/atg06/agentbisect/internal/model"
)

// Header is the cheap summary of a rollout file.
type Header struct {
	ID          string
	CWD         string
	Branch      string
	Commit      string
	Repo        string
	Started     time.Time
	Ended       time.Time
	FirstPrompt string
	Steps       int
}

type gitInfo struct {
	Branch        string `json:"branch"`
	CommitHash    string `json:"commit_hash"`
	RepositoryURL string `json:"repository_url"`
}

type envelope struct {
	Timestamp string          `json:"timestamp"`
	Type      string          `json:"type"`
	Payload   json.RawMessage `json:"payload"`
}

type payload struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	CWD       string          `json:"cwd"`
	Timestamp string          `json:"timestamp"`
	Git       *gitInfo        `json:"git"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Summary   json.RawMessage `json:"summary"`
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
	Input     json.RawMessage `json:"input"`
	CallID    string          `json:"call_id"`
	Output    json.RawMessage `json:"output"`
	Message   string          `json:"message"`
	Success   *bool           `json:"success"`
	Action    *struct {
		Type    string   `json:"type"`
		Command []string `json:"command"`
	} `json:"action"`
}

type textPart struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func rawString(r json.RawMessage) string {
	if len(r) == 0 || string(r) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return s
	}
	return string(r)
}

func parts(r json.RawMessage) []textPart {
	if len(r) == 0 {
		return nil
	}
	var ps []textPart
	if json.Unmarshal(r, &ps) == nil {
		return ps
	}
	var s string
	if json.Unmarshal(r, &s) == nil {
		return []textPart{{Type: "text", Text: s}}
	}
	return nil
}

func joinText(r json.RawMessage) string {
	var out []string
	for _, p := range parts(r) {
		if strings.TrimSpace(p.Text) != "" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

type pendingStep struct {
	step    model.Step
	removed bool
}

type parser struct {
	s        *model.Session
	steps    []*pendingStep
	byCall   map[string]*pendingStep
	prompt   string
	thinking []string
	firstP   string
	last     time.Time
	repoURL  string
}

func parseTime(s string) time.Time {
	for _, l := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05.999999999"} {
		if t, err := time.Parse(l, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// ParseFile parses a rollout file.
func ParseFile(p string) (*model.Session, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := Parse(f)
	if err != nil {
		return nil, err
	}
	if s.ID == "" {
		s.ID = idFromName(p)
	}
	return s, nil
}

var nameRe = regexp.MustCompile(`rollout-[0-9T:\-]+-([0-9a-fA-F\-]{36})\.jsonl$`)

func idFromName(p string) string {
	if m := nameRe.FindStringSubmatch(filepath.Base(p)); m != nil {
		return m[1]
	}
	return ""
}

// ReadHeader returns summary metadata for a rollout file.
func ReadHeader(p string) (Header, error) {
	f, err := os.Open(p)
	if err != nil {
		return Header{}, err
	}
	defer f.Close()
	ps, err := parse(f)
	if err != nil {
		return Header{}, err
	}
	s := ps.finish()
	if s.ID == "" {
		s.ID = idFromName(p)
	}
	h := Header{ID: s.ID, CWD: s.CWD, Branch: s.GitBranch, Commit: s.BaseCommit,
		Started: s.Started, Ended: ps.last, FirstPrompt: ps.firstP, Steps: len(s.Steps)}
	h.Repo = ps.repoURL
	return h, nil
}

// Parse reads a rollout JSONL stream.
func Parse(r io.Reader) (*model.Session, error) {
	ps, err := parse(r)
	if err != nil {
		return nil, err
	}
	return ps.finish(), nil
}

func parse(r io.Reader) (*parser, error) {
	ps := &parser{s: &model.Session{Agent: "codex"}, byCall: map[string]*pendingStep{}}
	br := bufio.NewReaderSize(r, 1<<20)
	n := 0
	for {
		line, err := br.ReadBytes('\n')
		if len(strings.TrimSpace(string(line))) > 0 {
			n++
			ps.handle(line, n)
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
	}
	return ps, nil
}

func (ps *parser) warn(format string, a ...any) {
	ps.s.Warnings = append(ps.s.Warnings, fmt.Sprintf(format, a...))
}

func (ps *parser) finish() *model.Session {
	i := 0
	for _, p := range ps.steps {
		if p.removed {
			continue
		}
		i++
		p.step.Index = i
		ps.s.Steps = append(ps.s.Steps, p.step)
	}
	if ps.s.Started.IsZero() && len(ps.s.Steps) > 0 {
		ps.s.Started = ps.s.Steps[0].Time
	}
	return ps.s
}

var knownEnv = map[string]bool{"session_meta": true, "response_item": true, "event_msg": true, "turn_context": true, "compacted": true}

func (ps *parser) handle(line []byte, n int) {
	var env envelope
	if err := json.Unmarshal(line, &env); err != nil {
		ps.warn("line %d: invalid JSON skipped: %v", n, err)
		return
	}
	ts := parseTime(env.Timestamp)
	if !ts.IsZero() {
		ps.last = ts
	}
	var p payload
	kind := env.Type
	if len(env.Payload) > 0 && knownEnv[kind] {
		if err := json.Unmarshal(env.Payload, &p); err != nil {
			ps.warn("line %d: bad payload skipped: %v", n, err)
			return
		}
	} else {
		// legacy format: the object itself is the item
		if err := json.Unmarshal(line, &p); err != nil {
			ps.warn("line %d: bad item skipped: %v", n, err)
			return
		}
		if p.Type == "" && p.ID != "" {
			kind = "session_meta"
		} else if kind == "" || !knownEnv[kind] {
			kind = "response_item"
		}
	}
	switch kind {
	case "session_meta":
		ps.meta(p, ts)
	case "response_item":
		ps.item(p, ts)
	case "event_msg":
		ps.event(p)
	}
}

func (ps *parser) meta(p payload, ts time.Time) {
	if ps.s.ID == "" {
		ps.s.ID = p.ID
	}
	if p.CWD != "" {
		ps.s.CWD = p.CWD
	}
	if t := parseTime(p.Timestamp); !t.IsZero() {
		ps.s.Started = t
	} else if ps.s.Started.IsZero() {
		ps.s.Started = ts
	}
	if p.Git != nil {
		ps.s.GitBranch = p.Git.Branch
		ps.s.BaseCommit = p.Git.CommitHash
		ps.repoURL = p.Git.RepositoryURL
	}
}

func isNoise(t string) bool {
	t = strings.TrimSpace(t)
	for _, pre := range []string{"<environment_context", "<user_instructions", "<INSTRUCTIONS", "# AGENTS.md", "<user_shell_command", "<turn_aborted"} {
		if strings.HasPrefix(t, pre) {
			return true
		}
	}
	return t == ""
}

func (ps *parser) setPrompt(t string) {
	if isNoise(t) {
		return
	}
	if t != ps.prompt {
		ps.thinking = nil
	}
	ps.prompt = t
	if ps.firstP == "" {
		ps.firstP = t
	}
}

func (ps *parser) item(p payload, ts time.Time) {
	switch p.Type {
	case "message", "":
		if p.Type == "" && p.Role == "" {
			return
		}
		text := joinText(p.Content)
		switch p.Role {
		case "user":
			ps.setPrompt(text)
		case "assistant":
			if strings.TrimSpace(text) != "" {
				ps.thinking = append(ps.thinking, strings.TrimSpace(text))
			}
		}
	case "reasoning":
		var sum []textPart
		_ = json.Unmarshal(p.Summary, &sum)
		for _, x := range sum {
			if strings.TrimSpace(x.Text) != "" {
				ps.thinking = append(ps.thinking, strings.TrimSpace(x.Text))
			}
		}
	case "custom_tool_call":
		if p.Name == "apply_patch" {
			ps.patchStep(p.Name, rawString(p.Input), p.CallID, ts)
		} else {
			ps.opaque(p.Name, rawString(p.Input), p.CallID, ts)
		}
	case "function_call":
		ps.functionCall(p, ts)
	case "local_shell_call":
		if p.Action != nil {
			id := p.CallID
			if id == "" {
				id = p.ID
			}
			ps.shell("local_shell", p.Action.Command, id, ts)
		}
	case "function_call_output", "custom_tool_call_output", "local_shell_call_output":
		ps.output(p)
	}
}

func (ps *parser) event(p payload) {
	switch p.Type {
	case "user_message":
		ps.setPrompt(p.Message)
	case "patch_apply_end":
		if p.Success != nil && !*p.Success {
			ps.fail(p.CallID, "patch_apply_end reported success=false")
		}
	}
}

func (ps *parser) takeReasoning() string {
	r := strings.TrimSpace(strings.Join(ps.thinking, "\n\n"))
	ps.thinking = nil
	return r
}

func (ps *parser) add(st model.Step, call string) {
	pp := &pendingStep{step: st}
	ps.steps = append(ps.steps, pp)
	if call != "" {
		ps.byCall[call] = pp
	}
}

func (ps *parser) functionCall(p payload, ts time.Time) {
	args := map[string]json.RawMessage{}
	raw := p.Arguments
	if s := rawString(raw); s != "" {
		if len(raw) > 0 && raw[0] == '"' {
			_ = json.Unmarshal([]byte(s), &args)
		} else {
			_ = json.Unmarshal(raw, &args)
		}
	}
	if p.Name == "apply_patch" {
		in := rawString(args["input"])
		if in == "" {
			in = rawString(args["patch"])
		}
		ps.patchStep("apply_patch", in, p.CallID, ts)
		return
	}
	var cmd []string
	if c, ok := args["command"]; ok {
		if json.Unmarshal(c, &cmd) != nil {
			if s := rawString(c); s != "" {
				cmd = []string{s}
			}
		}
	} else if c, ok := args["cmd"]; ok {
		cmd = []string{rawString(c)}
	}
	if len(cmd) == 0 {
		ps.opaque(p.Name, rawString(p.Arguments), p.CallID, ts)
		return
	}
	ps.shell(p.Name, cmd, p.CallID, ts)
}

var heredocRe = regexp.MustCompile(`\b(?:apply_patch|applypatch)\s*<<-?\s*['"]?(\w+)['"]?[ \t]*\r?\n`)

// heredocBody returns the heredoc body of an apply_patch invocation in script.
func heredocBody(script string) (string, bool) {
	m := heredocRe.FindStringSubmatchIndex(script)
	if m == nil {
		return "", false
	}
	delim := script[m[2]:m[3]]
	rest := script[m[1]:]
	lines := strings.Split(rest, "\n")
	for i, l := range lines {
		if strings.TrimSpace(l) == delim {
			return strings.TrimRight(strings.Join(lines[:i], "\n"), "\r"), true
		}
	}
	return "", false
}

// extractPatch finds an apply_patch invocation inside a shell command.
func extractPatch(cmd []string) (string, bool) {
	if len(cmd) >= 2 && (cmd[0] == "apply_patch" || cmd[0] == "applypatch") {
		return cmd[1], true
	}
	for _, c := range cmd {
		if !strings.Contains(c, "apply_patch") && !strings.Contains(c, "applypatch") {
			continue
		}
		if body, ok := heredocBody(c); ok {
			return body, true
		}
	}
	return "", false
}

func (ps *parser) shell(tool string, cmd []string, call string, ts time.Time) {
	if patch, ok := extractPatch(cmd); ok {
		ps.patchStep("apply_patch", patch, call, ts)
		return
	}
	ps.opaque(tool, strings.Join(cmd, " "), call, ts)
}

func (ps *parser) opaque(tool, command, call string, ts time.Time) {
	ps.add(model.Step{Time: ts, Tool: tool, Op: model.OpOpaque, Command: command,
		Prompt: ps.prompt, Reasoning: ps.takeReasoning(), ToolUseID: call}, call)
}

// relPath makes p relative to cwd with forward slashes.
func relPath(cwd, p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	c := strings.TrimRight(strings.ReplaceAll(cwd, "\\", "/"), "/")
	if c != "" && len(p) > len(c) && strings.EqualFold(p[:len(c)], c) && p[len(c)] == '/' {
		p = p[len(c)+1:]
	}
	p = path.Clean(p)
	return strings.TrimPrefix(p, "./")
}

func (ps *parser) patchStep(tool, text, call string, ts time.Time) {
	patch, err := applypatch.Parse(text)
	if err != nil {
		ps.warn("apply_patch call %s skipped: %v", call, err)
		return
	}
	var changes []model.FileChange
	adds, dels := 0, 0
	for _, op := range patch.Ops {
		p := relPath(ps.s.CWD, op.Path)
		switch op.Kind {
		case applypatch.Add:
			changes = append(changes, model.FileChange{Path: p, After: model.Str(op.AddContent), Created: true})
			adds++
		case applypatch.Delete:
			changes = append(changes, model.FileChange{Path: p, Deleted: true})
			dels++
		case applypatch.Update:
			if op.MovePath != "" {
				// New path first (its Patch header names the source), then delete the source.
				changes = append(changes,
					model.FileChange{Path: relPath(ps.s.CWD, op.MovePath), Patch: op.Raw},
					model.FileChange{Path: p, Deleted: true})
			} else {
				changes = append(changes, model.FileChange{Path: p, Patch: op.Raw})
			}
		}
	}
	opk := model.OpEdit
	if adds == len(patch.Ops) {
		opk = model.OpWrite
	} else if dels == len(patch.Ops) {
		opk = model.OpDelete
	}
	ps.add(model.Step{Time: ts, Tool: tool, Op: opk, Changes: changes,
		Prompt: ps.prompt, Reasoning: ps.takeReasoning(), ToolUseID: call}, call)
}

func (ps *parser) fail(call, why string) {
	pp := ps.byCall[call]
	if pp == nil || pp.removed || pp.step.Op == model.OpOpaque {
		return
	}
	pp.removed = true
	ps.warn("apply_patch call %s failed, step dropped: %s", call, why)
}

var failMarkers = []string{"apply_patch verification failed", "failed to apply patch", "invalid patch", "invalid hunk", "failed to find expected lines", "failed to find context", "invalid add file hunk"}

func (ps *parser) output(p payload) {
	pp := ps.byCall[p.CallID]
	if pp == nil {
		return
	}
	text := rawString(p.Output)
	exit := 0
	var obj struct {
		Output   string `json:"output"`
		Metadata struct {
			ExitCode int `json:"exit_code"`
		} `json:"metadata"`
	}
	if json.Unmarshal(p.Output, &obj) == nil && (obj.Output != "" || obj.Metadata.ExitCode != 0) {
		text, exit = obj.Output, obj.Metadata.ExitCode
	} else if json.Unmarshal([]byte(text), &obj) == nil && (obj.Output != "" || obj.Metadata.ExitCode != 0) {
		text, exit = obj.Output, obj.Metadata.ExitCode
	}
	low := strings.ToLower(text)
	first := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if exit != 0 {
		ps.fail(p.CallID, fmt.Sprintf("exit code %d: %s", exit, first))
		return
	}
	for _, m := range failMarkers {
		if strings.Contains(low, m) {
			ps.fail(p.CallID, first)
			return
		}
	}
}
