package session

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atg06/agentbisect/internal/adapters/generic"
	"github.com/atg06/agentbisect/internal/model"
	"github.com/atg06/agentbisect/internal/replay"
)

func writeTmp(t *testing.T, name, content string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestOZ001_LoadDetectsFormats(t *testing.T) {
	claude := `{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"hi"}}
{"type":"assistant","sessionId":"s1","cwd":"/w","timestamp":"2026-01-01T00:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"/w/a.txt","content":"x"}}]}}
{"type":"user","sessionId":"s1","cwd":"/w","timestamp":"2026-01-01T00:00:02Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"ok"}]},"toolUseResult":{"type":"create","filePath":"/w/a.txt","content":"x"}}
`
	codex := `{"timestamp":"2026-01-01T10:00:00Z","type":"session_meta","payload":{"id":"cx-1","cwd":"/w"}}
{"timestamp":"2026-01-01T10:00:06Z","type":"response_item","payload":{"type":"custom_tool_call","name":"apply_patch","input":"*** Begin Patch\n*** Add File: a.txt\n+x\n*** End Patch","call_id":"c1"}}
`
	var gb strings.Builder
	if err := generic.Write(&gb, &model.Session{ID: "g1", Agent: "x", Steps: []model.Step{{Index: 1, Tool: "Write", Op: model.OpWrite,
		Changes: []model.FileChange{{Path: "a.txt", After: model.Str("x"), Created: true}}}}}); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ body, id, agent string }{
		"c.jsonl": {claude, "s1", "claude-code"},
		"x.jsonl": {codex, "cx-1", "codex"},
		"g.jsonl": {gb.String(), "g1", "x"},
	} {
		s, err := Load(writeTmp(t, name, c.body))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s.ID != c.id || s.Agent != c.agent || len(s.Steps) != 1 {
			t.Fatalf("%s: got id=%q agent=%q steps=%d", name, s.ID, s.Agent, len(s.Steps))
		}
	}
	if _, err := Load(writeTmp(t, "bad.jsonl", "hello world\n")); err == nil {
		t.Fatal("expected unrecognized format error")
	}
	if _, err := Load(filepath.Join(t.TempDir(), "missing.jsonl")); err == nil {
		t.Fatal("expected missing file error")
	}
}

func TestOZ006_RebaseSubdirAndOutside(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "svc", "api")
	os.MkdirAll(sub, 0o755)
	s := &model.Session{CWD: sub, Steps: []model.Step{
		{Index: 1, Op: model.OpEdit, Changes: []model.FileChange{{Path: "h.go"}}},
		{Index: 2, Op: model.OpEdit, Changes: []model.FileChange{{Path: "../lib/x.go"}}},
		{Index: 3, Op: model.OpEdit, Tool: "Edit", Changes: []model.FileChange{{Path: "/etc/hosts"}}},
		{Index: 4, Op: model.OpWrite, Changes: []model.FileChange{{Path: filepath.ToSlash(filepath.Join(root, "top.txt"))}, {Path: "/tmp/zzz-outside"}}},
		{Index: 5, Op: model.OpEdit, Changes: []model.FileChange{{Path: "../../../escape.txt"}}},
		{Index: 6, Op: model.OpEdit, Changes: []model.FileChange{{Path: "m.go", Patch: "*** Update File: old.go\n*** Move to: m.go\n@@\n-a\n+b"}}},
	}}
	Rebase(s, root)
	want := map[int][]string{1: {"svc/api/h.go"}, 2: {"svc/lib/x.go"}, 3: nil, 4: {"top.txt"}, 5: nil, 6: {"svc/api/m.go"}}
	for _, st := range s.Steps {
		var got []string
		for _, c := range st.Changes {
			got = append(got, c.Path)
		}
		if strings.Join(got, "|") != strings.Join(want[st.Index], "|") {
			t.Fatalf("step %d: got %v want %v", st.Index, got, want[st.Index])
		}
	}
	if s.Steps[2].Op != model.OpOpaque || s.Steps[4].Op != model.OpOpaque {
		t.Fatal("fully dropped steps should become opaque")
	}
	if len(s.Warnings) != 3 {
		t.Fatalf("expected 3 warnings, got %v", s.Warnings)
	}
	if got := s.Steps[5].Changes[0].Patch; !strings.HasPrefix(got, "*** Update File: svc/api/old.go\n") {
		t.Fatalf("patch header not rebased: %q", got)
	}
}

func TestOZ006_RebaseSameRootKeepsRelative(t *testing.T) {
	root := t.TempDir()
	s := &model.Session{CWD: root, Steps: []model.Step{
		{Index: 1, Op: model.OpEdit, Changes: []model.FileChange{{Path: "a/b.go"}}},
		{Index: 2, Op: model.OpEdit, Changes: []model.FileChange{{Path: filepath.ToSlash(filepath.Join(root, "c.go"))}}},
	}}
	Rebase(s, root)
	if s.Steps[0].Changes[0].Path != "a/b.go" || s.Steps[1].Changes[0].Path != "c.go" || len(s.Warnings) != 0 {
		t.Fatalf("%+v %v", s.Steps, s.Warnings)
	}
}

func TestOZ006_RebaseForeignCWD(t *testing.T) {
	// Session recorded on another machine: relative paths are kept, absolute
	// paths cannot be mapped and are dropped.
	s := &model.Session{CWD: `C:\Users\dev\proj`, Steps: []model.Step{
		{Index: 1, Op: model.OpEdit, Changes: []model.FileChange{{Path: "src/a.go"}}},
		{Index: 2, Op: model.OpEdit, Changes: []model.FileChange{{Path: "D:/other/b.go"}}},
	}}
	Rebase(s, t.TempDir())
	if s.Steps[0].Changes[0].Path != "src/a.go" || len(s.Steps[1].Changes) != 0 || len(s.Warnings) != 1 {
		t.Fatalf("%+v %v", s.Steps, s.Warnings)
	}
}

func TestOZ006_WithinCasingAndSymlink(t *testing.T) {
	if rel, ok := Within(`C:\Repo`, `c:\repo\Src\A.go`); !ok || rel != "Src/A.go" {
		t.Fatalf("windows casing: %q %v", rel, ok)
	}
	if _, ok := Within(`C:\Repo`, `C:\Repo2\x`); ok {
		t.Fatal("sibling prefix must not match")
	}
	if runtime.GOOS == "windows" {
		return
	}
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "ln")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(real, "d"), 0o755)
	if rel, ok := Within(link, filepath.Join(real, "d")); !ok || rel != "d" {
		t.Fatalf("symlink: %q %v", rel, ok)
	}
}

// OZ-008: reverting steps that involve empty files must not turn "empty file"
// into "absent file" (found by QA with a Write of empty content).
func TestOZ008_ReverseFilePatchEmptyFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	sp := func(s string) *string { return &s }
	cases := []struct {
		name          string
		before, after *string // step direction; the patch undoes it
		start         *string // worktree state = after
		want          *string // expected state after applying the revert (nil = absent)
	}{
		{"created empty file", nil, sp(""), sp(""), nil},
		{"deleted empty file", sp(""), nil, nil, sp("")},
		{"emptied file", sp("a\nc\n"), sp(""), sp(""), sp("a\nc\n")},
		{"filled empty file", sp(""), sp("now\n"), sp("now\n"), sp("")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			run := func(args ...string) {
				t.Helper()
				cmd := exec.Command("git", append([]string{"-c", "core.autocrlf=false", "-C", dir}, args...)...)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			run("init", "-q")
			if c.start != nil {
				if err := os.WriteFile(filepath.Join(dir, "e.txt"), []byte(*c.start), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			patch := reverseFilePatch(replay.FileDelta{Path: "e.txt", Before: c.before, After: c.after})
			pf := filepath.Join(t.TempDir(), "p.patch")
			if err := os.WriteFile(pf, []byte(patch), 0o644); err != nil {
				t.Fatal(err)
			}
			run("apply", pf)
			got, err := os.ReadFile(filepath.Join(dir, "e.txt"))
			switch {
			case c.want == nil && err == nil:
				t.Fatalf("file should be absent, has %q\npatch:\n%s", got, patch)
			case c.want != nil && err != nil:
				t.Fatalf("file should exist: %v\npatch:\n%s", err, patch)
			case c.want != nil && string(got) != *c.want:
				t.Fatalf("got %q want %q\npatch:\n%s", got, *c.want, patch)
			}
		})
	}
}
