package claudecode

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/atg06/agentbisect/internal/model"
)

type toolKind int

const (
	kindIgnore toolKind = iota
	kindEdit
	kindMultiEdit
	kindWrite
	kindBash
	kindOpaqueFile // NotebookEdit and unknown file-touching tools
)

var nonMutating = map[string]bool{
	"Read": true, "Grep": true, "Glob": true, "LS": true, "TodoWrite": true,
	"WebFetch": true, "WebSearch": true, "Task": true, "Agent": true,
	"ExitPlanMode": true, "EnterPlanMode": true, "AskUserQuestion": true,
	"BashOutput": true, "KillShell": true, "KillBash": true, "Skill": true,
	"SlashCommand": true, "ToolSearch": true, "TaskOutput": true, "TaskStop": true,
	"TaskCreate": true, "TaskUpdate": true, "TaskGet": true, "TaskList": true,
}

// classify decides whether a tool call can become a step.
func classify(name string, input json.RawMessage) toolKind {
	switch name {
	case "Edit":
		return kindEdit
	case "MultiEdit":
		return kindMultiEdit
	case "Write":
		return kindWrite
	case "Bash":
		return kindBash
	case "NotebookEdit":
		return kindOpaqueFile
	}
	if nonMutating[name] || strings.HasPrefix(name, "mcp__") {
		return kindIgnore
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) == nil {
		for _, k := range []string{"file_path", "path", "notebook_path"} {
			if _, ok := m[k]; ok {
				return kindOpaqueFile
			}
		}
	}
	return kindIgnore
}

type turResult struct {
	Type         string  `json:"type"`
	FilePath     string  `json:"filePath"`
	Content      *string `json:"content"`
	OriginalFile *string `json:"originalFile"`
}

func parseTUR(raw json.RawMessage) turResult {
	var t turResult
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &t)
	}
	return t
}

type builder struct {
	s       *model.Session
	outside map[string]bool
}

func (b *builder) warn(format string, a ...any) {
	b.s.Warnings = append(b.s.Warnings, fmt.Sprintf(format, a...))
}

func applyReplace(content, old, new string, all bool) (string, bool) {
	if !strings.Contains(content, old) {
		return "", false
	}
	if all {
		return strings.ReplaceAll(content, old, new), true
	}
	return strings.Replace(content, old, new, 1), true
}

// finish turns a candidate into a step (or a warning).
func (b *builder) finish(c *candidate) {
	if !c.hasResult {
		b.warn("%s (%s): no result (truncated session), step skipped", c.name, c.id)
		return
	}
	if c.isError && c.kind != kindBash {
		b.warn("%s (%s): tool error, step skipped", c.name, c.id)
		return
	}
	st := model.Step{
		Index: len(b.s.Steps) + 1, Time: c.time, Tool: c.name, ToolUseID: c.id,
		Prompt: c.prompt, Reasoning: c.reasoning,
	}
	tur := parseTUR(c.tur)
	switch c.kind {
	case kindBash:
		var in struct {
			Command string `json:"command"`
		}
		_ = json.Unmarshal(c.input, &in)
		st.Op = model.OpOpaque
		st.Command = in.Command
		if c.isError {
			b.warn("Bash (%s): command failed, may have had side effects; kept as an opaque step", c.id)
		}
	case kindOpaqueFile:
		st.Op = model.OpOpaque
		b.warn("%s (%s): cannot determine file contents, opaque step", c.name, c.id)
	case kindEdit:
		var in struct {
			FilePath   string `json:"file_path"`
			OldString  string `json:"old_string"`
			NewString  string `json:"new_string"`
			ReplaceAll bool   `json:"replace_all"`
		}
		if json.Unmarshal(c.input, &in) != nil || (in.FilePath == "" && tur.FilePath == "") {
			b.warn("Edit (%s): could not decode input, step skipped", c.id)
			return
		}
		if in.FilePath == "" {
			in.FilePath = tur.FilePath
		}
		fc := model.FileChange{Path: in.FilePath}
		rep := model.Replace{Old: in.OldString, New: in.NewString, All: in.ReplaceAll}
		b.applyEdits(&fc, tur.OriginalFile, []model.Replace{rep}, c.id)
		st.Op = model.OpEdit
		st.Changes = []model.FileChange{fc}
	case kindMultiEdit:
		var in struct {
			FilePath string `json:"file_path"`
			Edits    []struct {
				OldString  string `json:"old_string"`
				NewString  string `json:"new_string"`
				ReplaceAll bool   `json:"replace_all"`
			} `json:"edits"`
		}
		if json.Unmarshal(c.input, &in) != nil || (in.FilePath == "" && tur.FilePath == "") {
			b.warn("MultiEdit (%s): could not decode input, step skipped", c.id)
			return
		}
		if in.FilePath == "" {
			in.FilePath = tur.FilePath
		}
		var reps []model.Replace
		for _, e := range in.Edits {
			reps = append(reps, model.Replace{Old: e.OldString, New: e.NewString, All: e.ReplaceAll})
		}
		fc := model.FileChange{Path: in.FilePath}
		b.applyEdits(&fc, tur.OriginalFile, reps, c.id)
		st.Op = model.OpEdit
		st.Changes = []model.FileChange{fc}
	case kindWrite:
		var in struct {
			FilePath string  `json:"file_path"`
			Content  *string `json:"content"`
		}
		if json.Unmarshal(c.input, &in) != nil || (in.FilePath == "" && tur.FilePath == "") {
			b.warn("Write (%s): could not decode input, step skipped", c.id)
			return
		}
		if in.FilePath == "" {
			in.FilePath = tur.FilePath
		}
		content := in.Content
		if content == nil {
			content = tur.Content
		}
		if content == nil {
			b.warn("Write (%s): no content, step skipped", c.id)
			return
		}
		fc := model.FileChange{Path: in.FilePath, After: model.Str(*content)}
		if tur.Type == "create" {
			fc.Created = true
		} else if tur.OriginalFile != nil {
			fc.Before = model.Str(*tur.OriginalFile)
		}
		st.Op = model.OpWrite
		st.Changes = []model.FileChange{fc}
	}
	for i := range st.Changes {
		st.Changes[i].Path = b.relPath(st.Changes[i].Path)
	}
	b.s.Steps = append(b.s.Steps, st)
}

// applyEdits fills Before/After when the original file is known, else Edits.
func (b *builder) applyEdits(fc *model.FileChange, orig *string, reps []model.Replace, id string) {
	if orig != nil {
		cur := *orig
		ok := true
		for _, r := range reps {
			next, found := applyReplace(cur, r.Old, r.New, r.All)
			if !found {
				ok = false
				break
			}
			cur = next
		}
		if ok {
			fc.Before = model.Str(*orig)
			fc.After = model.Str(cur)
			return
		}
		b.warn("Edit (%s): old_string not found in originalFile, used Edits instead", id)
	}
	fc.Edits = reps
}

// ---- paths (slash-agnostic, Windows-aware) ----

// splitRoot returns the root ("", "/", "C:/", "//host/") and the remainder.
func splitRoot(p string) (root, rest string) {
	p = strings.ReplaceAll(p, "\\", "/")
	switch {
	case len(p) >= 2 && p[1] == ':' && isLetter(p[0]):
		root = p[:2] + "/"
		rest = strings.TrimLeft(p[2:], "/")
	case strings.HasPrefix(p, "//"):
		trim := strings.TrimLeft(p, "/")
		host, after, _ := strings.Cut(trim, "/")
		root = "//" + host + "/"
		rest = strings.TrimLeft(after, "/")
	case strings.HasPrefix(p, "/"):
		root = "/"
		rest = strings.TrimLeft(p, "/")
	default:
		rest = p
	}
	return root, cleanSegs(rest)
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func cleanSegs(p string) string {
	var out []string
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
		case "..":
			if n := len(out); n > 0 && out[n-1] != ".." {
				out = out[:n-1]
			} else {
				out = append(out, "..")
			}
		default:
			out = append(out, seg)
		}
	}
	return strings.Join(out, "/")
}

// relPath makes p relative to the session CWD with forward slashes.
func (b *builder) relPath(p string) string {
	root, rest := splitRoot(p)
	if root == "" {
		if rest == "" {
			return "."
		}
		return rest
	}
	croot, crest := splitRoot(b.s.CWD)
	if croot != "" {
		winRoot := strings.Contains(root, ":") || strings.HasPrefix(root, "//")
		eq := func(x, y string) bool {
			if winRoot {
				return strings.EqualFold(x, y)
			}
			return x == y
		}
		if eq(root, croot) {
			if eq(rest, crest) {
				return "."
			}
			if crest == "" {
				return rest
			}
			if len(rest) > len(crest) && rest[len(crest)] == '/' && eq(rest[:len(crest)], crest) {
				return rest[len(crest)+1:]
			}
		}
	}
	abs := root + rest
	if !b.outside[abs] {
		b.outside[abs] = true
		b.warn("path is outside the CWD, kept absolute: %s", abs)
	}
	return abs
}
