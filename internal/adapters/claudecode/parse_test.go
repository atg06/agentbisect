package claudecode

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atg06/agentbisect/internal/model"
)

func load(t *testing.T, name string) *model.Session {
	t.Helper()
	s, err := ParseFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func hasWarn(s *model.Session, sub string) bool {
	for _, w := range s.Warnings {
		if strings.Contains(w, sub) {
			return true
		}
	}
	return false
}

func sp(p *string) string {
	if p == nil {
		return "<nil>"
	}
	return *p
}

func TestOZ001_SessionMeta(t *testing.T) {
	s := load(t, "session.jsonl")
	if s.ID != "sess-1" || s.CWD != "/work/proj" || s.GitBranch != "main" || s.Agent != "claude-code" {
		t.Fatalf("meta: %+v", s)
	}
	if s.Started.IsZero() || s.Started.Year() != 2026 {
		t.Fatalf("started: %v", s.Started)
	}
}

func TestOZ001_StepSequence(t *testing.T) {
	s := load(t, "session.jsonl")
	var got []string
	for _, st := range s.Steps {
		got = append(got, fmt.Sprintf("%d:%s:%s", st.Index, st.Tool, st.ToolUseID))
	}
	want := "1:Edit:t1 2:Write:t2 3:MultiEdit:t3 4:Bash:t5 5:Bash:t6 6:Write:t7 7:Edit:t8 8:NotebookEdit:t10 9:Edit:t11"
	if strings.Join(got, " ") != want {
		t.Fatalf("got  %v\nwant %s", got, want)
	}
}

func TestOZ001_EditWithOriginalFile(t *testing.T) {
	st := load(t, "session.jsonl").Steps[0]
	c := st.Changes[0]
	if st.Op != model.OpEdit || c.Path != "src/calc.go" || c.Created {
		t.Fatalf("%+v", st)
	}
	if sp(c.Before) != "func add(a, b int) int { return a - b }\n// a - b is wrong, a - b\n" {
		t.Fatalf("before %q", sp(c.Before))
	}
	// replace_all=false: only the first occurrence
	if sp(c.After) != "func add(a, b int) int { return a + b }\n// a - b is wrong, a - b\n" {
		t.Fatalf("after %q", sp(c.After))
	}
	if len(c.Edits) != 0 {
		t.Fatal("edits should be empty when before is known")
	}
}

func TestOZ001_WriteCreate(t *testing.T) {
	st := load(t, "session.jsonl").Steps[1]
	c := st.Changes[0]
	if st.Op != model.OpWrite || !c.Created || c.Before != nil || sp(c.After) != "# proj\n" || c.Path != "README.md" {
		t.Fatalf("%+v", st)
	}
}

func TestOZ001_MultiEdit(t *testing.T) {
	c := load(t, "session.jsonl").Steps[2].Changes[0]
	// foo->bar (all) then bar(1)->bar(2) (first)
	if sp(c.Before) != "foo(1)\nfoo(3)\n" || sp(c.After) != "bar(2)\nbar(3)\n" || c.Path != "src/util.go" {
		t.Fatalf("%q -> %q", sp(c.Before), sp(c.After))
	}
}

func TestOZ001_BashOpaqueAndErroredBash(t *testing.T) {
	s := load(t, "session.jsonl")
	b1, b2 := s.Steps[3], s.Steps[4]
	if b1.Op != model.OpOpaque || b1.Command != "go build ./..." || len(b1.Changes) != 0 {
		t.Fatalf("%+v", b1)
	}
	if b2.Op != model.OpOpaque || b2.Command != "rm generated.txt && false" {
		t.Fatalf("errored bash must stay opaque: %+v", b2)
	}
	if !b1.IsOpaque() {
		t.Fatal("IsOpaque")
	}
}

func TestOZ001_ErroredToolResultSkipped(t *testing.T) {
	s := load(t, "session.jsonl")
	for _, st := range s.Steps {
		if st.ToolUseID == "t4" {
			t.Fatal("errored Edit must not produce a step")
		}
	}
	if !hasWarn(s, "t4") {
		t.Fatalf("warnings: %v", s.Warnings)
	}
}

func TestOZ001_TruncatedSessionNoResult(t *testing.T) {
	s := load(t, "session.jsonl")
	for _, st := range s.Steps {
		if st.ToolUseID == "t12" {
			t.Fatal("tool_use without result must not produce a step")
		}
	}
	if !hasWarn(s, "t12") {
		t.Fatalf("warnings: %v", s.Warnings)
	}
}

func TestOZ001_SidechainIgnored(t *testing.T) {
	s := load(t, "session.jsonl")
	for _, st := range s.Steps {
		if st.ToolUseID == "tx" || (len(st.Changes) > 0 && strings.Contains(st.Changes[0].Path, "side.go")) {
			t.Fatal("sidechain step leaked")
		}
	}
}

func TestOZ001_MalformedLinesWarn(t *testing.T) {
	s := load(t, "session.jsonl")
	if !hasWarn(s, "2 malformed") {
		t.Fatalf("warnings: %v", s.Warnings)
	}
}

func TestOZ001_WriteUpdateKeepsBefore(t *testing.T) {
	c := load(t, "session.jsonl").Steps[5].Changes[0]
	if c.Created || sp(c.Before) != "package calc // old\n" || sp(c.After) != "package calc\n" {
		t.Fatalf("%+v", c)
	}
}

func TestOZ001_EditWithoutOriginalUsesEdits(t *testing.T) {
	c := load(t, "session.jsonl").Steps[6].Changes[0]
	if c.Before != nil || c.After != nil || len(c.Edits) != 1 {
		t.Fatalf("%+v", c)
	}
	if e := c.Edits[0]; e.Old != "x" || e.New != "y" || !e.All {
		t.Fatalf("%+v", e)
	}
}

func TestOZ001_NotebookEditOpaqueWarning(t *testing.T) {
	s := load(t, "session.jsonl")
	st := s.Steps[7]
	if st.Op != model.OpOpaque || !hasWarn(s, "NotebookEdit") {
		t.Fatalf("%+v %v", st, s.Warnings)
	}
}

func TestOZ001_ReadNotAStep(t *testing.T) {
	for _, st := range load(t, "session.jsonl").Steps {
		if st.Tool == "Read" {
			t.Fatal("Read must not be a step")
		}
	}
}

func TestOZ001_OutsideCWDStaysAbsolute(t *testing.T) {
	s := load(t, "session.jsonl")
	st := s.Steps[8]
	if st.Changes[0].Path != "/etc/hosts" || !hasWarn(s, "/etc/hosts") {
		t.Fatalf("%+v %v", st, s.Warnings)
	}
}

func TestOZ001_PromptAndReasoning(t *testing.T) {
	s := load(t, "session.jsonl")
	if p := s.Steps[0].Prompt; p != "Fix the add function" {
		t.Fatalf("prompt %q", p)
	}
	if r := s.Steps[0].Reasoning; r != "I will fix add to use plus." {
		t.Fatalf("reasoning (thinking must be excluded) %q", r)
	}
	if r := s.Steps[1].Reasoning; r != "Now add a README." {
		t.Fatalf("reasoning %q", r)
	}
	// <command-...> message is not a prompt; the later real prompt is used.
	if p := s.Steps[2].Prompt; p != "Now rename helpers" {
		t.Fatalf("prompt %q", p)
	}
	if r := s.Steps[2].Reasoning; r != "Renaming two identifiers." {
		t.Fatalf("reasoning %q", r)
	}
	if s.Steps[3].Reasoning != "" {
		t.Fatalf("no text before bash, got %q", s.Steps[3].Reasoning)
	}
	if s.Steps[0].Time.IsZero() {
		t.Fatal("time")
	}
}

func TestOZ001_Truncation(t *testing.T) {
	long := strings.Repeat("ö", 3000)
	jsonl := `{"type":"user","sessionId":"s","cwd":"/w","message":{"role":"user","content":"` + long + `"}}` + "\n" +
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"` + long + `"},{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls"}}]}}` + "\n" +
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"x"}]}}` + "\n"
	s, err := Parse(strings.NewReader(jsonl))
	if err != nil || len(s.Steps) != 1 {
		t.Fatal(err, s)
	}
	if n := len([]rune(s.Steps[0].Prompt)); n != 2001 {
		t.Fatalf("prompt runes %d", n)
	}
	if n := len([]rune(s.Steps[0].Reasoning)); n != 1501 {
		t.Fatalf("reasoning runes %d", n)
	}
}

func TestOZ001_VeryLongLine(t *testing.T) {
	big := strings.Repeat("a", 5<<20)
	jsonl := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Write","input":{"file_path":"/w/f","content":"` + big + `"}}]}}` + "\n" +
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"x"}]},"toolUseResult":{"type":"create"}}` + "\n"
	s, err := Parse(strings.NewReader(jsonl))
	if err != nil || len(s.Steps) != 1 || len(*s.Steps[0].Changes[0].After) != len(big) {
		t.Fatal(err, s)
	}
}

func TestOZ001_WindowsPaths(t *testing.T) {
	s := load(t, "windows.jsonl")
	if s.CWD != `C:\Users\fake\proj` || s.GitBranch != "dev" || len(s.Steps) != 4 {
		t.Fatalf("%+v", s)
	}
	paths := []string{}
	for _, st := range s.Steps {
		paths = append(paths, st.Changes[0].Path)
	}
	want := []string{"src/a.go", "b.go", "D:/other/x.txt", "C:/Users/fake/projX/y.go"}
	if strings.Join(paths, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v want %v", paths, want)
	}
	c := s.Steps[0].Changes[0]
	if sp(c.Before) != "x := 1\r\n" || sp(c.After) != "x := 2\r\n" {
		t.Fatalf("%q %q", sp(c.Before), sp(c.After))
	}
	if !s.Steps[1].Changes[0].Created {
		t.Fatal("created")
	}
	if !hasWarn(s, "D:/other/x.txt") || !hasWarn(s, "projX") {
		t.Fatalf("warnings %v", s.Warnings)
	}
}

func TestOZ001_RelPathUnit(t *testing.T) {
	b := &builder{s: &model.Session{CWD: "/a/b"}, outside: map[string]bool{}}
	cases := map[string]string{
		"/a/b/c/d.go": "c/d.go", "/a/b/./c//d.go": "c/d.go", "/a/b": ".",
		"/a/bc/x": "/a/bc/x", "rel/x.go": "rel/x.go", `rel\x.go`: "rel/x.go",
		"/a/b/c/../d": "d",
	}
	for in, want := range cases {
		if got := b.relPath(in); got != want {
			t.Errorf("relPath(%q)=%q want %q", in, got, want)
		}
	}
}

func TestOZ001_ReadHeader(t *testing.T) {
	h, err := ReadHeader(filepath.Join("testdata", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if h.SessionID != "sess-1" || h.CWD != "/work/proj" || h.GitBranch != "main" ||
		h.FirstPrompt != "Fix the add function" {
		t.Fatalf("%+v", h)
	}
	if h.FirstTime.IsZero() || !h.LastTime.After(h.FirstTime) {
		t.Fatalf("times %+v", h)
	}
	// t1 t2 t3 t4 t5 t6 t7 t8 t10 t11 t12 (sidechain + Read excluded)
	if h.Steps != 11 {
		t.Fatalf("steps %d", h.Steps)
	}
	if _, err := ReadHeader("testdata/nope.jsonl"); err == nil {
		t.Fatal("want error")
	}
}

func TestOZ001_EmptyAndDuplicate(t *testing.T) {
	s, err := Parse(strings.NewReader(""))
	if err != nil || len(s.Steps) != 0 {
		t.Fatal(err, s)
	}
	dup := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls"}}]}}` + "\n"
	res := `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"a","content":"x"}]}}` + "\n"
	s, _ = Parse(strings.NewReader(dup + dup + res))
	if len(s.Steps) != 1 {
		t.Fatalf("dup tool_use ids must collapse: %d", len(s.Steps))
	}
}

func TestOZ001_ParseFileMissing(t *testing.T) {
	if _, err := ParseFile(filepath.Join(os.TempDir(), "does-not-exist-agentbisect.jsonl")); err == nil {
		t.Fatal("want error")
	}
}
