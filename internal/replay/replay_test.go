package replay

import (
	"archive/tar"
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/atg06/agentbisect/internal/applypatch"
	"github.com/atg06/agentbisect/internal/model"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func newRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.name", "Test")
	git(t, dir, "config", "user.email", "t@example.com")
	git(t, dir, "config", "commit.gpgsign", "false")
	git(t, dir, "config", "core.autocrlf", "false")
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "calc.txt"), []byte("a=1\nb=2\nc=3\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello\n"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "old.txt"), []byte("remove me\n"), 0o644))
	if runtime.GOOS != "windows" {
		must(os.Symlink("notes.txt", filepath.Join(dir, "link.txt")))
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func edit(path, before, after string) model.FileChange {
	return model.FileChange{Path: path, Before: model.Str(before), After: model.Str(after)}
}

// session: 9 steps with edits, an opaque, a create, a delete, drift and a failing edit.
func session() *model.Session {
	s := &model.Session{ID: "fake", Agent: "test"}
	add := func(tool string, op model.Op, cmd string, ch ...model.FileChange) {
		s.Steps = append(s.Steps, model.Step{Index: len(s.Steps) + 1, Tool: tool, Op: op, Command: cmd, Changes: ch})
	}
	add("Edit", model.OpEdit, "", edit("calc.txt", "a=1\nb=2\nc=3\n", "a=10\nb=2\nc=3\n"))                                               // 1
	add("Edit", model.OpEdit, "", model.FileChange{Path: "notes.txt", Edits: []model.Replace{{Old: "hello", New: "hello world"}}})       // 2
	add("Bash", model.OpOpaque, "sed -i s/c=3/c=33/ calc.txt")                                                                           // 3
	add("Write", model.OpWrite, "", model.FileChange{Path: "dir/new.txt", Created: true, After: model.Str("new\n")})                     // 4
	add("Edit", model.OpEdit, "", edit("calc.txt", "a=10\nb=2\nc=3\n", "a=10\nb=BROKEN\nc=3\n"))                                         // 5
	add("Delete", model.OpDelete, "", model.FileChange{Path: "old.txt", Before: model.Str("remove me\n"), Deleted: true})                // 6
	add("Edit", model.OpEdit, "", edit("calc.txt", "a=10\nb=BROKEN\nc=33\n", "a=10\nb=BROKEN\nc=34\n"))                                  // 7 drift (c=3 reconstructed)
	add("Edit", model.OpEdit, "", model.FileChange{Path: "notes.txt", Edits: []model.Replace{{Old: "hello world", New: "hello there"}}}) // 8
	add("Edit", model.OpEdit, "", model.FileChange{Path: "dir/new.txt", Edits: []model.Replace{{Old: "zzz-missing", New: "x"}}})         // 9 fails
	return s
}

func get(m map[string]*string, p string) string {
	if v := m[p]; v != nil {
		return *v
	}
	return "<absent>"
}

func TestOZ004_StateAtAndDrift(t *testing.T) {
	repo := newRepo(t)
	rp, err := New(Options{RepoRoot: repo, Session: session(), TmpRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Cleanup()

	st0, d0, err := rp.StateAt(0)
	if err != nil || len(d0) != 0 {
		t.Fatalf("state0: %v %v", err, d0)
	}
	if get(st0, "calc.txt") != "a=1\nb=2\nc=3\n" || get(st0, "dir/new.txt") != "<absent>" {
		t.Fatalf("bad state 0: %v", st0)
	}
	st2, _, _ := rp.StateAt(2)
	if get(st2, "notes.txt") != "hello world\n" || get(st2, "calc.txt") != "a=10\nb=2\nc=3\n" {
		t.Fatalf("bad state 2")
	}
	st5, _, _ := rp.StateAt(5)
	if !strings.Contains(get(st5, "calc.txt"), "BROKEN") || get(st5, "dir/new.txt") != "new\n" {
		t.Fatalf("bad state 5")
	}
	st6, d6, _ := rp.StateAt(6)
	if get(st6, "old.txt") != "<absent>" || len(d6) != 0 {
		t.Fatalf("bad state 6: %v", d6)
	}
	st7, d7, _ := rp.StateAt(7)
	if len(d7) != 1 || d7[0].Step != 7 || d7[0].Path != "calc.txt" || !strings.Contains(d7[0].Reason, "untracked change") {
		t.Fatalf("drift: %+v", d7)
	}
	if get(st7, "calc.txt") != "a=10\nb=BROKEN\nc=34\n" {
		t.Fatalf("bad state 7: %q", get(st7, "calc.txt"))
	}
	st9, _, _ := rp.StateAt(9)
	if get(st9, "notes.txt") != "hello there\n" || get(st9, "dir/new.txt") != "new\n" {
		t.Fatalf("bad state 9")
	}
	all := rp.Drifts()
	if len(all) != 2 || all[1].Step != 9 || !strings.Contains(all[1].Reason, "edit failed") {
		t.Fatalf("drifts: %+v", all)
	}
	if rp.AttributeDrift(all[0]) != 3 {
		t.Fatalf("drift not attributed to opaque step 3")
	}
	if rp.AttributeDrift(all[1]) != 3 {
		t.Fatalf("nearest opaque should still be 3")
	}
	// going backwards after forward must be consistent (checkpoints)
	again, _, _ := rp.StateAt(3)
	if get(again, "calc.txt") != "a=10\nb=2\nc=3\n" {
		t.Fatalf("backward state differs")
	}
	if _, _, err := rp.StateAt(10); err == nil {
		t.Fatal("expected range error")
	}
}

func TestOZ004_MaterializeNoUserWrites(t *testing.T) {
	repo := newRepo(t)
	rp, err := New(Options{RepoRoot: repo, Session: session(), TmpRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Cleanup()
	dir := filepath.Join(rp.TmpRoot(), "state-6")
	if err := rp.Materialize(6, dir); err != nil {
		t.Fatal(err)
	}
	read := func(p string) string { b, _ := os.ReadFile(filepath.Join(dir, p)); return string(b) }
	if read("calc.txt") != "a=10\nb=BROKEN\nc=3\n" || read("dir/new.txt") != "new\n" || read("notes.txt") != "hello world\n" {
		t.Fatal("bad materialized content")
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); !os.IsNotExist(err) {
		t.Fatal("old.txt should be deleted")
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Lstat(filepath.Join(dir, "link.txt")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatal("symlink not preserved")
		}
	}
	if err := rp.Materialize(0, dir); err == nil {
		t.Fatal("non-empty dir must be refused")
	}
	if err := rp.Materialize(0, filepath.Join(repo, "inside")); err == nil {
		t.Fatal("materializing inside the repo must be refused")
	}
	if out := git(t, repo, "status", "--porcelain"); out != "" {
		t.Fatalf("user repo modified: %s", out)
	}
	if b, _ := os.ReadFile(filepath.Join(repo, "calc.txt")); string(b) != "a=1\nb=2\nc=3\n" {
		t.Fatal("user file changed")
	}
}

func TestOZ004_StepFilesAndCleanup(t *testing.T) {
	repo := newRepo(t)
	rp, err := New(Options{RepoRoot: repo, Session: session(), TmpRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	fd, err := rp.StepFiles(4)
	if err != nil || len(fd) != 1 || fd[0].Before != nil || *fd[0].After != "new\n" {
		t.Fatalf("step4: %v %+v", err, fd)
	}
	fd, _ = rp.StepFiles(2)
	if *fd[0].Before != "hello\n" || *fd[0].After != "hello world\n" {
		t.Fatalf("step2 delta wrong")
	}
	fd, _ = rp.StepFiles(6)
	if fd[0].After != nil || *fd[0].Before != "remove me\n" {
		t.Fatalf("step6 delta wrong")
	}
	if _, err := rp.StepFiles(0); err == nil {
		t.Fatal("expected range error")
	}
	root := rp.TmpRoot()
	rp.Cleanup()
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatal("tmp root not removed")
	}
	if _, err := os.Stat(repo); err != nil {
		t.Fatal("cleanup touched the repo")
	}
}

func TestOZ004_TarTraversalAndSymlinkGuard(t *testing.T) {
	mk := func(entries ...tar.Header) *bytes.Reader {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for _, h := range entries {
			h := h
			if err := tw.WriteHeader(&h); err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeReg {
				tw.Write(make([]byte, h.Size))
			}
		}
		tw.Close()
		return bytes.NewReader(b.Bytes())
	}
	dst := filepath.Join(t.TempDir(), "x")
	if err := extractTar(mk(tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}), dst); err == nil {
		t.Fatal("traversal not rejected")
	}
	if err := extractTar(mk(tar.Header{Name: "/abs", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644}), dst); err == nil {
		t.Fatal("absolute path not rejected")
	}
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	dst2 := filepath.Join(t.TempDir(), "y")
	err := extractTar(mk(
		tar.Header{Name: "l", Typeflag: tar.TypeSymlink, Linkname: outside, Mode: 0o777},
		tar.Header{Name: "l/pwn", Typeflag: tar.TypeReg, Size: 1, Mode: 0o644},
	), dst2)
	if err == nil {
		t.Fatal("write through symlink not rejected")
	}
	if _, e := os.Stat(filepath.Join(outside, "pwn")); e == nil {
		t.Fatal("file escaped via symlink")
	}
}

func TestOZ004_CodexPatch(t *testing.T) {
	repo := newRepo(t)
	s := &model.Session{ID: "cx", Agent: "codex"}
	s.Steps = []model.Step{
		{Index: 1, Tool: "apply_patch", Op: model.OpEdit, Changes: []model.FileChange{{Path: "calc.txt",
			Patch: "*** Update File: calc.txt\n@@\n a=1\n-b=2\n+b=20\n c=3"}}},
		{Index: 2, Tool: "apply_patch", Op: model.OpWrite, Changes: []model.FileChange{{Path: "added.txt", Created: true,
			Patch: "*** Add File: added.txt\n+one\n+two"}}},
		{Index: 3, Tool: "apply_patch", Op: model.OpEdit, Changes: []model.FileChange{{Path: "calc.txt",
			Patch: "*** Update File: calc.txt\n@@\n-this does not exist\n+x"}}},
	}
	rp, err := New(Options{RepoRoot: repo, Session: s, TmpRoot: t.TempDir(), ApplyPatch: applypatch.ApplyFileOp})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Cleanup()
	st, _, _ := rp.StateAt(1)
	if got := get(st, "calc.txt"); got != "a=1\nb=20\nc=3\n" {
		t.Fatalf("step1 calc: %q", got)
	}
	st, _, _ = rp.StateAt(2)
	if got := get(st, "added.txt"); got != "one\ntwo\n" {
		t.Fatalf("step2 added: %q", got)
	}
	ds := rp.Drifts()
	if len(ds) != 1 || ds[0].Step != 3 || !strings.Contains(ds[0].Reason, "patch failed") {
		t.Fatalf("expected one patch-failed drift at step 3, got %+v", ds)
	}
	// Without an applier the patch cannot be applied and is reported as drift.
	rp2, err := New(Options{RepoRoot: repo, Session: s, TmpRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer rp2.Cleanup()
	if len(rp2.Drifts()) == 0 {
		t.Fatal("expected drift without applier")
	}
}

func TestOZ004_CodexMove(t *testing.T) {
	repo := newRepo(t)
	s := &model.Session{ID: "cx", Agent: "codex"}
	s.Steps = []model.Step{{Index: 1, Tool: "apply_patch", Op: model.OpEdit, Changes: []model.FileChange{
		{Path: "moved/notes2.txt", Patch: "*** Update File: notes.txt\n*** Move to: moved/notes2.txt\n@@\n-hello\n+hello moved"},
		{Path: "notes.txt", Deleted: true},
	}}}
	rp, err := New(Options{RepoRoot: repo, Session: s, TmpRoot: t.TempDir(), ApplyPatch: applypatch.ApplyFileOp})
	if err != nil {
		t.Fatal(err)
	}
	defer rp.Cleanup()
	if d := rp.Drifts(); len(d) != 0 {
		t.Fatalf("unexpected drift: %+v", d)
	}
	st, _, _ := rp.StateAt(1)
	if get(st, "moved/notes2.txt") != "hello moved\n" || get(st, "notes.txt") != "<absent>" {
		t.Fatalf("move state wrong: %q / %q", get(st, "moved/notes2.txt"), get(st, "notes.txt"))
	}
	fd, err := rp.StepFiles(1)
	if err != nil || len(fd) != 2 || fd[0].Before != nil || *fd[1].Before != "hello\n" || fd[1].After != nil {
		t.Fatalf("StepFiles: %v %+v", err, fd)
	}
	dir := filepath.Join(t.TempDir(), "m")
	if err := rp.Materialize(1, dir); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "moved", "notes2.txt"))
	if err != nil || string(b) != "hello moved\n" {
		t.Fatalf("materialized: %v %q", err, b)
	}
}
