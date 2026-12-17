package generic

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atg06/agentbisect/internal/model"
)

func sample() *model.Session {
	t0 := time.Date(2026, 1, 2, 3, 4, 5, 6, time.UTC)
	return &model.Session{
		ID: "s1", Agent: "cursor", CWD: "/w", GitBranch: "main", BaseCommit: "deadbeef",
		Started: t0, Warnings: []string{"w <1> & \"q\""},
		Steps: []model.Step{
			{Index: 1, Time: t0, Tool: "Write", Op: model.OpWrite, Prompt: "p", Reasoning: "r\nline2", ToolUseID: "t1",
				Changes: []model.FileChange{{Path: "a.txt", After: model.Str("x\n"), Created: true}}},
			{Index: 2, Time: t0.Add(time.Second), Tool: "Edit", Op: model.OpEdit,
				Changes: []model.FileChange{
					{Path: "a.txt", Before: model.Str("x\n"), After: model.Str("")},
					{Path: "b.txt", Edits: []model.Replace{{Old: "o", New: "n", All: true}, {Old: "1", New: "2"}}},
					{Path: "c.txt", Patch: "*** Update File: c.txt\n@@\n-a\n+b"},
					{Path: "d.txt", Deleted: true},
				}},
			{Index: 3, Time: t0.Add(2 * time.Second), Tool: "Bash", Op: model.OpOpaque, Command: "go test ./..."},
		},
	}
}

func TestOZ003_RoundTrip(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 4 || !strings.HasPrefix(lines[0], `{"agentbisect":1,"session":`) {
		t.Fatalf("layout: %q", buf.String())
	}
	got, err := Read(&buf)
	if err != nil {
		t.Fatal(err)
	}
	want := sample()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
	// empty string vs nil distinction preserved
	if got.Steps[1].Changes[0].After == nil || *got.Steps[1].Changes[0].After != "" {
		t.Fatal("empty After lost")
	}
	if got.Steps[1].Changes[1].Before != nil {
		t.Fatal("nil Before became non-nil")
	}
}

func TestOZ003_SnakeCaseTags(t *testing.T) {
	var buf bytes.Buffer
	if err := Write(&buf, sample()); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"git_branch"`, `"base_commit"`, `"tool_use_id"`, `"created":true`, `"tool"`} {
		if !strings.Contains(buf.String(), k) {
			t.Errorf("missing %s", k)
		}
	}
}

func TestOZ003_ReadErrors(t *testing.T) {
	cases := map[string]string{
		"empty":     "",
		"noversion": `{"session":{}}` + "\n",
		"future":    `{"agentbisect":9,"session":{}}` + "\n",
		"badstep":   `{"agentbisect":1,"session":{}}` + "\n" + "nope\n",
		"badhdr":    "garbage\n",
	}
	for n, in := range cases {
		if _, err := Read(strings.NewReader(in)); err == nil {
			t.Errorf("%s: want error", n)
		}
	}
}

func TestOZ003_ReadHandWritten(t *testing.T) {
	in := `{"agentbisect":1,"session":{"id":"x","agent":"aider"}}` + "\n\n" +
		`{"tool":"Write","changes":[{"path":"f","after":"hi","created":true}]}` + "\n" +
		`{"tool":"Bash","op":"opaque","command":"ls"}` // no trailing newline
	s, err := Read(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Steps) != 2 || s.Steps[0].Index != 1 || s.Steps[1].Index != 2 || s.Steps[0].Op != model.OpEdit ||
		s.Steps[1].Op != model.OpOpaque || *s.Steps[0].Changes[0].After != "hi" {
		t.Fatalf("%+v", s.Steps)
	}
}

func TestOZ003_NilSession(t *testing.T) {
	if err := Write(&bytes.Buffer{}, nil); err == nil {
		t.Fatal("want error")
	}
}
