package bisect

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/atg06/agentbisect/internal/model"
	"github.com/atg06/agentbisect/internal/replay"
)

func setup(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("sh-based tests are skipped on windows")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	dir := t.TempDir()
	g := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	g("init", "-q")
	g("config", "user.name", "Test")
	g("config", "user.email", "t@example.com")
	g("config", "commit.gpgsign", "false")
	for f, c := range map[string]string{"calc.txt": "a=1\nb=2\nc=3\n", "notes.txt": "hello\n", "old.txt": "remove me\n"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	g("add", "-A")
	g("commit", "-q", "-m", "init")
	return dir
}

func edit(path, before, after string) model.FileChange {
	return model.FileChange{Path: path, Before: model.Str(before), After: model.Str(after)}
}

// session builds 9 steps; step 5 introduces BROKEN. If drifty, step 5's Before differs
// from the reconstruction (an untracked change by opaque step 3).
func session(drifty bool) *model.Session {
	s := &model.Session{ID: "fake", Agent: "test"}
	add := func(tool string, op model.Op, cmd string, ch ...model.FileChange) {
		s.Steps = append(s.Steps, model.Step{Index: len(s.Steps) + 1, Tool: tool, Op: op, Command: cmd, Changes: ch})
	}
	before5 := "a=10\nb=2\nc=3\n"
	if drifty {
		before5 = "a=10\nb=2\nc=30\n"
	}
	add("Edit", model.OpEdit, "", edit("calc.txt", "a=1\nb=2\nc=3\n", "a=10\nb=2\nc=3\n"))
	add("Edit", model.OpEdit, "", model.FileChange{Path: "notes.txt", Edits: []model.Replace{{Old: "hello", New: "hello world"}}})
	add("Bash", model.OpOpaque, "echo untracked")
	add("Write", model.OpWrite, "", model.FileChange{Path: "new.txt", Created: true, After: model.Str("new\n")})
	add("Edit", model.OpEdit, "", edit("calc.txt", before5, "a=10\nb=BROKEN\nc=3\n"))
	add("Delete", model.OpDelete, "", model.FileChange{Path: "old.txt", Before: model.Str("remove me\n"), Deleted: true})
	add("Edit", model.OpEdit, "", edit("calc.txt", "a=10\nb=BROKEN\nc=3\n", "a=10\nb=BROKEN\nc=4\n"))
	add("Edit", model.OpEdit, "", model.FileChange{Path: "notes.txt", Edits: []model.Replace{{Old: "hello world", New: "hello there"}}})
	add("Edit", model.OpEdit, "", model.FileChange{Path: "new.txt", Edits: []model.Replace{{Old: "nope", New: "x"}}})
	return s
}

func newRP(t *testing.T, repo string, s *model.Session) *replay.Replayer {
	t.Helper()
	rp, err := replay.New(replay.Options{RepoRoot: repo, Session: s, TmpRoot: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rp.Cleanup)
	return rp
}

const brokenTest = `grep -q BROKEN calc.txt && exit 1 || exit 0`

func assertClean(t *testing.T, repo string) {
	t.Helper()
	out, err := exec.Command("git", "-C", repo, "status", "--porcelain").CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Fatalf("user repo dirty: %v %s", err, out)
	}
}

func TestOZ005_FindsCulprit(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(false))
	res, err := Run(context.Background(), Options{Replayer: rp, Test: brokenTest})
	if err != nil {
		t.Fatal(err)
	}
	if res.Culprit != 5 || res.Total != 9 || res.PrecedingOpaque != 0 {
		t.Fatalf("result: %+v", res)
	}
	// 8 candidates (0,1,2,4,5,6,7,8,9 => 9): verify 2 + log2 search; far fewer than 9 runs
	if res.TestRuns < 3 || res.TestRuns > 6 {
		t.Fatalf("unexpected run count %d", res.TestRuns)
	}
	assertClean(t, repo)
}

func TestOZ005_PrecedingOpaque(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(true))
	res, err := Run(context.Background(), Options{Replayer: rp, Test: brokenTest, Retries: 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.Culprit != 5 || res.PrecedingOpaque != 3 {
		t.Fatalf("result: %+v", res)
	}
}

func TestOZ005_BaseFailsAndHeadPasses(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(false))
	_, err := Run(context.Background(), Options{Replayer: rp, Test: "exit 1"})
	if !errors.Is(err, ErrBaseFails) || !strings.Contains(err.Error(), "step 0") {
		t.Fatalf("want ErrBaseFails, got %v", err)
	}
	rp2 := newRP(t, repo, session(false))
	_, err = Run(context.Background(), Options{Replayer: rp2, Test: "exit 0"})
	if !errors.Is(err, ErrHeadPasses) {
		t.Fatalf("want ErrHeadPasses, got %v", err)
	}
	assertClean(t, repo)
}

func TestOZ005_Timeout(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(false))
	begin := time.Now()
	res, err := Run(context.Background(), Options{Replayer: rp, Timeout: 400 * time.Millisecond,
		Test: `if grep -q BROKEN calc.txt; then sleep 30; fi`})
	if err != nil {
		t.Fatal(err)
	}
	if time.Since(begin) > 15*time.Second {
		t.Fatal("timeout did not kill the process group")
	}
	if res.Culprit != 5 {
		t.Fatalf("culprit %d", res.Culprit)
	}
	var timedOut bool
	for _, r := range res.Runs {
		if r.TimedOut {
			timedOut = true
			if r.Pass {
				t.Fatal("timed-out run must fail")
			}
		}
	}
	if !timedOut {
		t.Fatal("no run flagged TimedOut")
	}
}

func TestOZ005_FlakyMajorityAndSetup(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(false))
	cnt := t.TempDir()
	var log strings.Builder
	// states where notes.txt contains "hello world" (and are not broken) alternate pass/fail per attempt.
	test := `grep -q BROKEN calc.txt && exit 1
if grep -q 'hello world' notes.txt; then
  f="$CNT/$(basename "$PWD").n"; n=$(cat "$f" 2>/dev/null || echo 0); n=$((n+1)); echo $n > "$f"
  [ $((n % 2)) -eq 1 ] && exit 0 || exit 1
fi
exit 0`
	res, err := Run(context.Background(), Options{Replayer: rp, Test: test, Retries: 3, Env: []string{"CNT=" + cnt},
		Setup: `echo x >> "$CNT/setup-$(basename "$PWD")"`, Log: &log})
	if err != nil {
		t.Fatal(err)
	}
	if res.Culprit != 5 {
		t.Fatalf("culprit %d (%+v)", res.Culprit, res.Runs)
	}
	var flaky int
	for _, r := range res.Runs {
		if r.Flaky {
			flaky++
			if !r.Pass || r.Attempts != 3 {
				t.Fatalf("flaky run should pass by majority after 3 attempts: %+v", r)
			}
		}
	}
	if flaky == 0 {
		t.Fatalf("expected a flaky run: %+v", res.Runs)
	}
	// setup ran exactly once per materialized dir
	files, _ := filepath.Glob(filepath.Join(cnt, "setup-*"))
	if len(files) != len(res.Runs) {
		t.Fatalf("setup dirs %d vs runs %d", len(files), len(res.Runs))
	}
	for _, f := range files {
		if b, _ := os.ReadFile(f); strings.Count(string(b), "x") != 1 {
			t.Fatalf("setup ran more than once in %s", f)
		}
	}
	if !strings.Contains(log.String(), "setup:") {
		t.Fatal("log missing")
	}
	assertClean(t, repo)
}

func TestOZ005_SetupFailure(t *testing.T) {
	repo := setup(t)
	rp := newRP(t, repo, session(false))
	_, err := Run(context.Background(), Options{Replayer: rp, Test: "exit 0", Setup: "echo boom; exit 3"})
	if err == nil || !strings.Contains(err.Error(), "setup") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("got %v", err)
	}
}
