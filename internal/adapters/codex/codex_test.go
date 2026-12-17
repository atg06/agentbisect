package codex

import (
	"path/filepath"
	"strings"
	"testing"
)

const fixture = "testdata/rollout-2026-01-01T10-00-00-11111111-2222-3333-4444-555555555555.jsonl"

func TestOZ002_ParseFixture(t *testing.T) {
	s, err := ParseFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if s.Agent != "codex" || s.ID != "11111111-2222-3333-4444-555555555555" || s.CWD != "/work/repo" ||
		s.GitBranch != "main" || s.BaseCommit != "abc123" || s.Started.IsZero() {
		t.Fatalf("meta: %+v", s)
	}
	// c1 add, c2 opaque, c3 update, c4 heredoc update, c6 move; c5 and c7 failed
	if len(s.Steps) != 5 {
		t.Fatalf("steps=%d: %+v", len(s.Steps), s.Steps)
	}
	for i, st := range s.Steps {
		if st.Index != i+1 {
			t.Fatalf("index %d", st.Index)
		}
	}
	st := s.Steps[0]
	if st.Tool != "apply_patch" || st.Op != "write" || st.ToolUseID != "c1" {
		t.Fatalf("step1: %+v", st)
	}
	c := st.Changes[0]
	if c.Path != "src/hello.txt" || !c.Created || c.After == nil || *c.After != "hello\nworld\n" {
		t.Fatalf("add change: %+v", c)
	}
	if st.Prompt != "create hello file" {
		t.Fatalf("prompt %q", st.Prompt)
	}
	if st.Reasoning != "Need a hello file\n\nCreating it." {
		t.Fatalf("reasoning %q", st.Reasoning)
	}
	op := s.Steps[1]
	if op.Op != "opaque" || op.Command != "bash -lc go test ./..." {
		t.Fatalf("opaque: %+v", op)
	}
	up := s.Steps[2]
	if up.Op != "edit" || len(up.Changes) != 1 || !strings.HasPrefix(up.Changes[0].Patch, "*** Update File: src/hello.txt") {
		t.Fatalf("update: %+v", up)
	}
	if up.Changes[0].After != nil || up.Changes[0].Before != nil {
		t.Fatal("update must leave Before/After nil")
	}
	hd := s.Steps[3]
	if hd.Tool != "apply_patch" || hd.Changes[0].Path != "a.txt" {
		t.Fatalf("heredoc: %+v", hd)
	}
	mv := s.Steps[4]
	if len(mv.Changes) != 2 || mv.Changes[0].Path != "src/hi.txt" || mv.Changes[0].Patch == "" ||
		mv.Changes[1].Path != "src/hello.txt" || !mv.Changes[1].Deleted {
		t.Fatalf("move: %+v", mv.Changes)
	}
	// failures => warnings, no steps
	var w string
	for _, x := range s.Warnings {
		w += x + "\n"
	}
	if !strings.Contains(w, "c5") || !strings.Contains(w, "c7") {
		t.Fatalf("warnings: %v", s.Warnings)
	}
}

func TestOZ002_AbsolutePathRelativized(t *testing.T) {
	for in, want := range map[string]string{
		"/work/repo/src/a.go":     "src/a.go",
		"./src/a.go":              "src/a.go",
		"src\\a.go":               "src/a.go",
		"C:\\Work\\Repo\\x\\a.go": "x/a.go",
		"/other/place/a.go":       "/other/place/a.go",
	} {
		cwd := "/work/repo"
		if strings.HasPrefix(in, "C:") {
			cwd = "c:\\work\\repo"
		}
		if got := relPath(cwd, in); got != want {
			t.Errorf("%q => %q want %q", in, got, want)
		}
	}
}

func TestOZ002_LegacyFormat(t *testing.T) {
	s, err := ParseFile("testdata/legacy.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	if s.ID != "legacy-1" || len(s.Steps) != 1 || s.Steps[0].Prompt != "legacy prompt" {
		t.Fatalf("%+v", s)
	}
	if len(s.Warnings) != 1 {
		t.Fatalf("warnings %v", s.Warnings)
	}
}

func TestOZ002_ReadHeader(t *testing.T) {
	h, err := ReadHeader(fixture)
	if err != nil {
		t.Fatal(err)
	}
	if h.ID != "11111111-2222-3333-4444-555555555555" || h.CWD != "/work/repo" || h.Branch != "main" ||
		h.Commit != "abc123" || h.FirstPrompt != "create hello file" || h.Steps != 5 ||
		h.Repo != "https://example.invalid/r.git" || !h.Ended.After(h.Started) {
		t.Fatalf("%+v", h)
	}
}

func TestOZ002_MissingFile(t *testing.T) {
	if _, err := ParseFile(filepath.Join("testdata", "nope.jsonl")); err == nil {
		t.Fatal("want error")
	}
	if _, err := ReadHeader(filepath.Join("testdata", "nope.jsonl")); err == nil {
		t.Fatal("want error")
	}
}

func TestOZ002_ExtractPatch(t *testing.T) {
	p, ok := extractPatch([]string{"bash", "-lc", "apply_patch <<EOF\nX\nEOF"})
	if !ok || p != "X" {
		t.Fatalf("%q %v", p, ok)
	}
	if _, ok := extractPatch([]string{"ls", "-la"}); ok {
		t.Fatal("ls is not a patch")
	}
}
