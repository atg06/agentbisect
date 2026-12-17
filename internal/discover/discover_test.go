package discover

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func write(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func claudeJSONL(id, cwd, ts, prompt string) string {
	return fmt.Sprintf(`{"type":"user","sessionId":%q,"cwd":%q,"gitBranch":"main","timestamp":%q,"message":{"role":"user","content":%q}}
{"type":"assistant","sessionId":%q,"cwd":%q,"timestamp":%q,"message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Write","input":{"file_path":"a.txt","content":"x"}}]}}
`, id, cwd, ts, prompt, id, cwd, ts)
}

func codexJSONL(id, cwd, ts, prompt string) string {
	return fmt.Sprintf(`{"timestamp":%q,"type":"session_meta","payload":{"id":%q,"cwd":%q,"timestamp":%q,"git":{"branch":"dev"}}}
{"timestamp":%q,"type":"event_msg","payload":{"type":"user_message","message":%q}}
`, ts, id, cwd, ts, ts, prompt)
}

func setupHome(t *testing.T) (home, repo string) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", "")
	home = t.TempDir()
	repo = filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other")
	os.MkdirAll(other, 0o755)
	cl := filepath.Join(home, ".claude", "projects")
	write(t, filepath.Join(cl, "p1", "old.jsonl"), claudeJSONL("c-old", repo, "2026-01-01T10:00:00Z", "old prompt"))
	write(t, filepath.Join(cl, "p1", "new.jsonl"), claudeJSONL("c-new", filepath.Join(repo, "sub"), "2026-03-01T10:00:00Z", "new prompt"))
	write(t, filepath.Join(cl, "p2", "foreign.jsonl"), claudeJSONL("c-foreign", other, "2026-04-01T10:00:00Z", "other repo"))
	write(t, filepath.Join(home, ".codex", "sessions", "2026", "02", "01", "rollout-2026-02-01T10-00-00-11111111-2222-3333-4444-555555555555.jsonl"),
		codexJSONL("11111111-2222-3333-4444-555555555555", repo, "2026-02-01T10:00:00Z", "codex prompt"))
	write(t, filepath.Join(home, ".codex", "sessions", "2026", "02", "02", "rollout-2026-02-02T10-00-00-aaaaaaaa-2222-3333-4444-555555555555.jsonl"),
		codexJSONL("aaaaaaaa-2222-3333-4444-555555555555", other, "2026-02-02T10:00:00Z", "foreign codex"))
	return home, repo
}

func TestOZ006_FindBothAgentsNewestFirst(t *testing.T) {
	home, repo := setupHome(t)
	es, err := Find(repo, nil, home)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, e := range es {
		ids = append(ids, e.ID)
	}
	got := strings.Join(ids, ",")
	if got != "c-new,11111111-2222-3333-4444-555555555555,c-old" {
		t.Fatalf("unexpected order/filter: %s", got)
	}
	if es[0].Agent != Claude || es[0].FirstPrompt != "new prompt" || es[0].Steps != 1 || es[0].Branch != "main" {
		t.Fatalf("bad entry: %+v", es[0])
	}
	if es[1].Agent != Codex || es[1].Branch != "dev" || es[1].FirstPrompt != "codex prompt" {
		t.Fatalf("bad codex entry: %+v", es[1])
	}
}

func TestOZ006_AgentFilter(t *testing.T) {
	home, repo := setupHome(t)
	es, _ := Find(repo, []string{"codex"}, home)
	if len(es) != 1 || es[0].Agent != Codex {
		t.Fatalf("codex filter: %+v", es)
	}
	es, _ = Find(repo, []string{"claude"}, home)
	if len(es) != 2 {
		t.Fatalf("claude filter: %+v", es)
	}
	es, _ = Find(repo, []string{"all"}, home)
	if len(es) != 3 {
		t.Fatalf("all filter: %+v", es)
	}
}

func TestOZ006_EnvDirsAndEmptyHome(t *testing.T) {
	home, repo := setupHome(t)
	extra := t.TempDir()
	write(t, filepath.Join(extra, "projects", "x", "env.jsonl"), claudeJSONL("c-env", repo, "2026-05-01T10:00:00Z", "env prompt"))
	t.Setenv("CLAUDE_CONFIG_DIR", extra)
	es, _ := Find(repo, []string{"claude"}, home)
	if len(es) != 3 || es[0].ID != "c-env" {
		t.Fatalf("env dir not searched: %+v", es)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	es, err := Find(repo, nil, t.TempDir())
	if err != nil || len(es) != 0 {
		t.Fatalf("empty home: %v %+v", err, es)
	}
}

func TestOZ006_SymlinkedRepo(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	home, repo := setupHome(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	es, _ := Find(link, nil, home)
	if len(es) != 3 {
		t.Fatalf("symlinked repo root should match, got %d", len(es))
	}
}

func TestOZ006_PrefixNotSibling(t *testing.T) {
	home, repo := setupHome(t)
	// A sibling directory sharing the textual prefix must not match.
	sib := repo + "-two"
	os.MkdirAll(sib, 0o755)
	write(t, filepath.Join(home, ".claude", "projects", "p3", "sib.jsonl"), claudeJSONL("c-sib", sib, "2026-06-01T10:00:00Z", "sibling"))
	es, _ := Find(repo, []string{"claude"}, home)
	for _, e := range es {
		if e.ID == "c-sib" {
			t.Fatal("sibling directory matched")
		}
	}
}
