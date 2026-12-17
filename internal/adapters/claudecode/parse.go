package claudecode

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atg06/agentbisect/internal/model"
)

const (
	maxPromptRunes    = 2000
	maxReasoningRunes = 1500
	maxHeaderPrompt   = 200
	agentName         = "claude-code"
)

// Header is cheap session metadata used for discovery. OZ-001.
type Header struct {
	SessionID   string
	CWD         string
	GitBranch   string
	FirstTime   time.Time
	LastTime    time.Time
	FirstPrompt string
	Steps       int // number of tool calls that may become steps (results not checked)
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
}

type rawLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	SessionID   string `json:"sessionId"`
	CWD         string `json:"cwd"`
	GitBranch   string `json:"gitBranch"`
	Timestamp   string `json:"timestamp"`
	UUID        string `json:"uuid"`
	Message     struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	ToolUseResult json.RawMessage `json:"toolUseResult"`
}

// contentBlocks decodes message content; a plain string becomes one text block.
func contentBlocks(raw json.RawMessage) []block {
	raw = json.RawMessage(strings.TrimSpace(string(raw)))
	if len(raw) == 0 {
		return nil
	}
	if raw[0] == '"' {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return []block{{Type: "text", Text: s}}
		}
		return nil
	}
	if raw[0] != '[' {
		return nil
	}
	var rawBlocks []json.RawMessage
	if json.Unmarshal(raw, &rawBlocks) != nil {
		return nil
	}
	out := make([]block, 0, len(rawBlocks))
	for _, rb := range rawBlocks {
		var b block
		if json.Unmarshal(rb, &b) == nil {
			out = append(out, b)
		}
	}
	return out
}

// eachLine calls fn for every non-empty line. Handles arbitrarily long lines.
func eachLine(r io.Reader, fn func(b []byte)) error {
	br := bufio.NewReaderSize(r, 1<<20)
	for {
		b, err := br.ReadBytes('\n')
		if len(strings.TrimSpace(string(b))) > 0 {
			fn(b)
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func truncate(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	r := []rune(s)
	return string(r[:max]) + "…"
}

var tagPrefixes = []string{
	"<command-", "<local-command", "<system-reminder", "<bash-", "<user-prompt-submit-hook",
	"<ide_", "Caveat: The messages below",
}

// userText returns the real user text of a line (empty if it is a tool_result
// carrier, meta, or system-tagged message).
func userText(l *rawLine, blocks []block) string {
	if l.IsMeta {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "tool_result" {
			return ""
		}
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	txt := strings.TrimSpace(strings.Join(parts, "\n"))
	if txt == "" {
		return ""
	}
	for _, p := range tagPrefixes {
		if strings.HasPrefix(txt, p) {
			return ""
		}
	}
	return txt
}

// ReadHeader scans a transcript for discovery metadata.
func ReadHeader(path string) (Header, error) {
	f, err := os.Open(path)
	if err != nil {
		return Header{}, err
	}
	defer f.Close()
	var h Header
	seen := map[string]bool{}
	err = eachLine(f, func(b []byte) {
		var l rawLine
		if json.Unmarshal(b, &l) != nil || l.IsSidechain {
			return
		}
		if h.SessionID == "" {
			h.SessionID = l.SessionID
		}
		if h.CWD == "" {
			h.CWD = l.CWD
		}
		if h.GitBranch == "" {
			h.GitBranch = l.GitBranch
		}
		if t := parseTime(l.Timestamp); !t.IsZero() {
			if h.FirstTime.IsZero() {
				h.FirstTime = t
			}
			h.LastTime = t
		}
		blocks := contentBlocks(l.Message.Content)
		switch l.Type {
		case "user":
			if h.FirstPrompt == "" {
				if txt := userText(&l, blocks); txt != "" {
					h.FirstPrompt = truncate(txt, maxHeaderPrompt)
				}
			}
		case "assistant":
			for _, bl := range blocks {
				if bl.Type == "tool_use" && classify(bl.Name, bl.Input) != kindIgnore && !seen[bl.ID] {
					seen[bl.ID] = true
					h.Steps++
				}
			}
		}
	})
	if err != nil {
		return h, err
	}
	if h.SessionID == "" {
		h.SessionID = baseNoExt(path)
	}
	return h, nil
}

func baseNoExt(p string) string {
	p = strings.ReplaceAll(p, "\\", "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		p = p[i+1:]
	}
	return strings.TrimSuffix(p, ".jsonl")
}

// ParseFile parses a Claude Code transcript file.
func ParseFile(path string) (*model.Session, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	s, err := Parse(f)
	if err != nil {
		return nil, err
	}
	if s.ID == "" {
		s.ID = baseNoExt(path)
	}
	return s, nil
}

type candidate struct {
	id        string
	name      string
	kind      toolKind
	input     json.RawMessage
	time      time.Time
	prompt    string
	reasoning string
	hasResult bool
	isError   bool
	tur       json.RawMessage
}

// Parse converts a Claude Code JSONL stream into a Session.
func Parse(r io.Reader) (*model.Session, error) {
	s := &model.Session{Agent: agentName}
	var (
		cands      []*candidate
		byID       = map[string]*candidate{}
		prompt     string
		reasonBuf  []string
		malformed  int
		sidechains int
	)
	err := eachLine(r, func(b []byte) {
		var l rawLine
		if err := json.Unmarshal(b, &l); err != nil || l.Type == "" {
			malformed++
			return
		}
		if l.IsSidechain {
			sidechains++
			return
		}
		if s.ID == "" {
			s.ID = l.SessionID
		}
		if s.CWD == "" {
			s.CWD = l.CWD
		}
		if s.GitBranch == "" {
			s.GitBranch = l.GitBranch
		}
		ts := parseTime(l.Timestamp)
		if s.Started.IsZero() && !ts.IsZero() {
			s.Started = ts
		}
		blocks := contentBlocks(l.Message.Content)
		switch l.Type {
		case "user":
			if txt := userText(&l, blocks); txt != "" {
				prompt = truncate(txt, maxPromptRunes)
				reasonBuf = nil
				return
			}
			var results []block
			for _, bl := range blocks {
				if bl.Type == "tool_result" {
					results = append(results, bl)
				}
			}
			for _, rb := range results {
				c := byID[rb.ToolUseID]
				if c == nil {
					continue
				}
				c.hasResult = true
				c.isError = rb.IsError
				if len(results) == 1 {
					c.tur = l.ToolUseResult
				}
			}
		case "assistant":
			for _, bl := range blocks {
				switch bl.Type {
				case "text":
					if t := strings.TrimSpace(bl.Text); t != "" {
						reasonBuf = append(reasonBuf, t)
					}
				case "tool_use":
					if bl.ID == "" || byID[bl.ID] != nil {
						continue
					}
					k := classify(bl.Name, bl.Input)
					reasoning := truncate(strings.Join(reasonBuf, "\n\n"), maxReasoningRunes)
					reasonBuf = nil
					if k == kindIgnore {
						continue
					}
					c := &candidate{id: bl.ID, name: bl.Name, kind: k, input: bl.Input,
						time: ts, prompt: prompt, reasoning: reasoning}
					byID[bl.ID] = c
					cands = append(cands, c)
				}
			}
		}
	})
	if err != nil {
		return nil, err
	}
	b := &builder{s: s, outside: map[string]bool{}}
	for _, c := range cands {
		b.finish(c)
	}
	if malformed > 0 {
		s.Warnings = append(s.Warnings, fmt.Sprintf("skipped %d malformed/unrecognized lines", malformed))
	}
	return s, nil
}
