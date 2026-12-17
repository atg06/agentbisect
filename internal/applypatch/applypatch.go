package applypatch

import (
	"fmt"
	"strings"
)

// Kind is the type of file operation in a patch.
type Kind string

const (
	Add    Kind = "add"
	Delete Kind = "delete"
	Update Kind = "update"
)

// Hunk is one @@ block of an Update operation.
type Hunk struct {
	Context string   // text after "@@ " (empty if none)
	Old     []string // lines expected in the original (context + removed)
	New     []string // lines in the result (context + added)
	EOF     bool     // "*** End of File" marker: match at end of file
}

// FileOp is one file-level operation.
type FileOp struct {
	Kind       Kind
	Path       string
	MovePath   string
	Hunks      []Hunk
	AddContent string
	Raw        string // original text of this file section (header .. last line)
}

// Patch is a parsed patch.
type Patch struct {
	Ops []FileOp
}

const (
	beginMarker = "*** Begin Patch"
	endMarker   = "*** End Patch"
	addPrefix   = "*** Add File: "
	delPrefix   = "*** Delete File: "
	updPrefix   = "*** Update File: "
	movePrefix  = "*** Move to: "
	eofMarker   = "*** End of File"
)

func isHeader(l string) bool {
	return strings.HasPrefix(l, addPrefix) || strings.HasPrefix(l, delPrefix) ||
		strings.HasPrefix(l, updPrefix) || l == endMarker
}

// Parse parses a complete apply_patch document.
func Parse(text string) (*Patch, error) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != beginMarker {
		return nil, fmt.Errorf("applypatch: patch must start with %q", beginMarker)
	}
	if strings.TrimSpace(lines[len(lines)-1]) != endMarker {
		return nil, fmt.Errorf("applypatch: patch must end with %q", endMarker)
	}
	body := lines[1 : len(lines)-1]
	p := &Patch{}
	i := 0
	for i < len(body) {
		l := strings.TrimRight(body[i], " \t")
		lineNo := i + 2
		start := i
		switch {
		case strings.HasPrefix(l, addPrefix):
			op := FileOp{Kind: Add, Path: strings.TrimSpace(l[len(addPrefix):])}
			i++
			var sb strings.Builder
			for i < len(body) && strings.HasPrefix(body[i], "+") {
				sb.WriteString(body[i][1:])
				sb.WriteString("\n")
				i++
			}
			op.AddContent = sb.String()
			op.Raw = strings.Join(body[start:i], "\n")
			p.Ops = append(p.Ops, op)
		case strings.HasPrefix(l, delPrefix):
			op := FileOp{Kind: Delete, Path: strings.TrimSpace(l[len(delPrefix):])}
			i++
			op.Raw = body[start]
			p.Ops = append(p.Ops, op)
		case strings.HasPrefix(l, updPrefix):
			op := FileOp{Kind: Update, Path: strings.TrimSpace(l[len(updPrefix):])}
			i++
			if i < len(body) && strings.HasPrefix(strings.TrimRight(body[i], " \t"), movePrefix) {
				op.MovePath = strings.TrimSpace(strings.TrimRight(body[i], " \t")[len(movePrefix):])
				i++
			}
			for i < len(body) && !isHeader(strings.TrimRight(body[i], " \t")) {
				h, n, err := parseHunk(body[i:], len(op.Hunks) == 0, i+2)
				if err != nil {
					return nil, fmt.Errorf("applypatch: %s: %w", op.Path, err)
				}
				op.Hunks = append(op.Hunks, h)
				i += n
			}
			if len(op.Hunks) == 0 {
				return nil, fmt.Errorf("applypatch: line %d: update of %q has no hunks", lineNo, op.Path)
			}
			op.Raw = strings.Join(body[start:i], "\n")
			p.Ops = append(p.Ops, op)
		default:
			return nil, fmt.Errorf("applypatch: line %d: %q is not a valid file header (expected Add/Delete/Update File)", lineNo, l)
		}
	}
	if len(p.Ops) == 0 {
		return nil, fmt.Errorf("applypatch: patch contains no file operations")
	}
	return p, nil
}

// parseHunk parses one hunk from the start of lines; returns hunk and lines consumed.
func parseHunk(lines []string, first bool, lineNo int) (Hunk, int, error) {
	var h Hunk
	n := 0
	first0 := strings.TrimRight(lines[0], " \t")
	switch {
	case first0 == "@@":
		n = 1
	case strings.HasPrefix(lines[0], "@@ "):
		h.Context = strings.TrimSpace(lines[0][3:])
		n = 1
	case first:
		// first hunk may omit the @@ line
	default:
		return h, 0, fmt.Errorf("line %d: expected hunk start '@@', got %q", lineNo, lines[0])
	}
	body := 0
	for n < len(lines) {
		l := lines[n]
		if strings.TrimRight(l, " \t") == eofMarker {
			if body == 0 {
				return h, 0, fmt.Errorf("line %d: hunk is empty before %q", lineNo+n, eofMarker)
			}
			h.EOF = true
			n++
			break
		}
		if l == "" {
			h.Old = append(h.Old, "")
			h.New = append(h.New, "")
		} else {
			switch l[0] {
			case ' ':
				h.Old = append(h.Old, l[1:])
				h.New = append(h.New, l[1:])
			case '-':
				h.Old = append(h.Old, l[1:])
			case '+':
				h.New = append(h.New, l[1:])
			default:
				if strings.HasPrefix(l, "@@") || strings.HasPrefix(l, "***") {
					if body == 0 {
						return h, 0, fmt.Errorf("line %d: hunk has no lines", lineNo+n)
					}
					return h, n, nil
				}
				return h, 0, fmt.Errorf("line %d: unexpected line %q in hunk (lines must start with ' ', '-' or '+')", lineNo+n, l)
			}
		}
		body++
		n++
	}
	if body == 0 {
		return h, 0, fmt.Errorf("line %d: hunk has no lines", lineNo)
	}
	return h, n, nil
}

// ApplyFileOp applies a single-file section (text from a "*** Update File:" /
// "*** Add File:" / "*** Delete File:" header, with or without the Begin/End
// markers) to orig and returns the new content. For Delete it returns "".
func ApplyFileOp(orig string, patchFileText string) (string, error) {
	t := strings.TrimSpace(strings.ReplaceAll(patchFileText, "\r\n", "\n"))
	if !strings.HasPrefix(t, beginMarker) {
		t = beginMarker + "\n" + t
	}
	if !strings.HasSuffix(t, endMarker) {
		t += "\n" + endMarker
	}
	p, err := Parse(t)
	if err != nil {
		return "", err
	}
	if len(p.Ops) != 1 {
		return "", fmt.Errorf("applypatch: expected one file section, found %d", len(p.Ops))
	}
	op := p.Ops[0]
	switch op.Kind {
	case Add:
		return op.AddContent, nil
	case Delete:
		return "", nil
	}
	return ApplyUpdate(orig, op)
}

type line struct{ text, eol string }

func splitLines(s string) []line {
	var out []line
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, line{s, ""})
			break
		}
		t, e := s[:i], "\n"
		if strings.HasSuffix(t, "\r") {
			t, e = t[:len(t)-1], "\r\n"
		}
		out = append(out, line{t, e})
		s = s[i+1:]
	}
	return out
}

func normalize(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		switch r {
		case '\u2010', '\u2011', '\u2012', '\u2013', '\u2014', '\u2015', '\u2212':
			b.WriteRune('-')
		case '\u2018', '\u2019', '\u201A', '\u201B':
			b.WriteRune('\'')
		case '\u201C', '\u201D', '\u201E', '\u201F':
			b.WriteRune('"')
		case '\u00A0', '\u2002', '\u2003', '\u2004', '\u2005', '\u2006', '\u2007', '\u2008', '\u2009', '\u200A', '\u202F', '\u205F', '\u3000':
			b.WriteRune(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// seekSequence mirrors Codex's seek_sequence: exact, then right-trimmed, then
// fully trimmed, then unicode-punctuation-normalized matching.
func seekSequence(lines []line, pat []string, start int, eof bool) int {
	if len(pat) == 0 {
		return start
	}
	if len(pat) > len(lines) {
		return -1
	}
	s := start
	if eof {
		s = len(lines) - len(pat)
	}
	cmps := []func(a, b string) bool{
		func(a, b string) bool { return a == b },
		func(a, b string) bool { return strings.TrimRight(a, " \t\r") == strings.TrimRight(b, " \t\r") },
		func(a, b string) bool { return strings.TrimSpace(a) == strings.TrimSpace(b) },
		func(a, b string) bool { return normalize(a) == normalize(b) },
	}
	for _, eq := range cmps {
		for i := s; i+len(pat) <= len(lines); i++ {
			ok := true
			for j := range pat {
				if !eq(lines[i+j].text, pat[j]) {
					ok = false
					break
				}
			}
			if ok {
				return i
			}
		}
	}
	return -1
}

type repl struct {
	at, del int
	add     []string
}

// ApplyUpdate applies the hunks of an update op to orig.
func ApplyUpdate(orig string, op FileOp) (string, error) {
	lines := splitLines(orig)
	// dominant line ending for newly added lines
	crlf, lf := 0, 0
	for _, l := range lines {
		switch l.eol {
		case "\r\n":
			crlf++
		case "\n":
			lf++
		}
	}
	defEOL := "\n"
	if crlf > lf {
		defEOL = "\r\n"
	}
	var reps []repl
	idx := 0
	for hi, h := range op.Hunks {
		if h.Context != "" {
			at := seekSequence(lines, []string{h.Context}, idx, false)
			if at < 0 {
				return "", fmt.Errorf("applypatch: %s: hunk %d: failed to find context line %q", op.Path, hi+1, h.Context)
			}
			idx = at + 1
		}
		if len(h.Old) == 0 {
			reps = append(reps, repl{at: len(lines), add: h.New})
			continue
		}
		pat, nw := h.Old, h.New
		at := seekSequence(lines, pat, idx, h.EOF)
		if at < 0 && pat[len(pat)-1] == "" {
			pat = pat[:len(pat)-1]
			if len(nw) > 0 && nw[len(nw)-1] == "" {
				nw = nw[:len(nw)-1]
			}
			at = seekSequence(lines, pat, idx, h.EOF)
		}
		if at < 0 {
			return "", fmt.Errorf("applypatch: %s: hunk %d: failed to find expected lines (even ignoring whitespace) starting at line %d:\n%s",
				op.Path, hi+1, idx+1, strings.Join(h.Old, "\n"))
		}
		reps = append(reps, repl{at, len(pat), nw})
		idx = at + len(pat)
	}
	// apply back to front (hunks are in order, so reps are already ascending)
	for i := len(reps) - 1; i >= 0; i-- {
		r := reps[i]
		eol := defEOL
		if r.del > 0 && lines[r.at].eol != "" {
			eol = lines[r.at].eol
		}
		nl := make([]line, 0, len(r.add))
		for _, t := range r.add {
			nl = append(nl, line{t, eol})
		}
		// inserting after a last line that lacks a newline: give it one
		if r.at == len(lines) && r.at > 0 && lines[r.at-1].eol == "" {
			lines[r.at-1].eol = defEOL
		}
		tail := append([]line{}, lines[r.at+r.del:]...)
		lines = append(append(lines[:r.at], nl...), tail...)
	}
	var sb strings.Builder
	for i, l := range lines {
		sb.WriteString(l.text)
		if l.eol == "" && i == len(lines)-1 {
			sb.WriteString(defEOL) // Codex always terminates the file with a newline
		} else {
			sb.WriteString(l.eol)
		}
	}
	return sb.String(), nil
}
