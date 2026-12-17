package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

var testBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "agentbisect-e2e-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	name := "agentbisect"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	testBin = filepath.Join(dir, name)
	if out, err := exec.Command("go", "build", "-o", testBin, ".").CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "go build failed: %v\n%s", err, out)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

const (
	appV0  = "# app\nadd() { echo $(( $1 + $2 )); }\nsub() { echo $(( $1 - $2 )); }\nmul() { echo $(( $1 * $2 )); }\n"
	testSh = `. ./app.sh
[ "$(add 2 3)" = "5" ] || { echo "FAIL add"; exit 1; }
[ "$(sub 5 3)" = "2" ] || { echo "FAIL sub: got $(sub 5 3)"; exit 1; }
[ "$(mul 2 3)" = "6" ] || { echo "FAIL mul"; exit 1; }
if [ -f extras.sh ]; then . ./extras.sh; fi
echo OK
`
	testCmd = "sh test.sh"
)

type fixture struct {
	t       *testing.T
	repo    string
	home    string
	head    string
	claude  string // session file
	codex   string
	claudeI string // session IDs
	codexI  string
	final   map[string]string // agent's final file contents (claude session)
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func mustWrite(t *testing.T, p, c string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
		t.Fatal(err)
	}
}

func jl(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

type m = map[string]any

// newFixture builds a temp git repo (sh project), a fake HOME with a fake Claude
// Code transcript (9 steps, step 5 introduces the bug) and a fake Codex rollout
// (4 steps, step 3 introduces the bug, step 4 is a file move).
func newFixture(t *testing.T) *fixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs sh")
	}
	for _, tool := range []string{"git", "sh"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not available")
		}
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, repo: filepath.Join(root, "proj"), home: filepath.Join(root, "home"),
		claudeI: "aaaa1111-0000-4000-8000-000000000001", codexI: "bbbb2222-0000-4000-8000-000000000002"}
	mustWrite(t, filepath.Join(f.repo, "app.sh"), appV0)
	mustWrite(t, filepath.Join(f.repo, "test.sh"), testSh)
	f.git("init", "-q")
	f.git("add", "-A")
	f.git("-c", "commit.gpgsign=false", "commit", "-q", "-m", "init")
	f.head = f.git("rev-parse", "HEAD")
	os.MkdirAll(f.home, 0o755)
	f.writeClaude()
	f.writeCodex()
	return f
}

func (f *fixture) writeClaude() {
	t := f.t
	files := map[string]string{"app.sh": appV0}
	var lines []string
	n := 0
	ts := func() string { n++; return time.Date(2026, 2, 3, 9, 0, n, 0, time.UTC).Format(time.RFC3339) }
	base := func(typ string) m {
		return m{"type": typ, "sessionId": f.claudeI, "cwd": f.repo, "gitBranch": "main", "timestamp": ts()}
	}
	with := func(b m, kv ...any) m {
		for i := 0; i < len(kv); i += 2 {
			b[kv[i].(string)] = kv[i+1]
		}
		return b
	}
	lines = append(lines, jl(t, with(base("user"), "message", m{"role": "user", "content": "Clean up the calculator helpers"})))
	step := 0
	tool := func(reason, name string, input m, tur m) {
		step++
		id := fmt.Sprintf("toolu_%d", step)
		var content []m
		if reason != "" {
			content = append(content, m{"type": "text", "text": reason})
		}
		content = append(content, m{"type": "tool_use", "id": id, "name": name, "input": input})
		lines = append(lines, jl(t, with(base("assistant"), "message", m{"role": "assistant", "content": content})))
		u := with(base("user"), "message", m{"role": "user", "content": []m{{"type": "tool_result", "tool_use_id": id, "content": "ok"}}})
		if tur != nil {
			u["toolUseResult"] = tur
		}
		lines = append(lines, jl(t, u))
	}
	write := func(reason, p, content string) {
		_, existed := files[p]
		files[p] = content
		typ := "create"
		if existed {
			typ = "update"
		}
		tool(reason, "Write", m{"file_path": filepath.Join(f.repo, p), "content": content}, m{"type": typ, "filePath": filepath.Join(f.repo, p), "content": content})
	}
	edit := func(reason, p, old, new string, withOriginal bool) {
		orig := files[p]
		if !strings.Contains(orig, old) {
			t.Fatalf("fixture: %q not in %s", old, p)
		}
		files[p] = strings.Replace(orig, old, new, 1)
		var tur m
		if withOriginal {
			tur = m{"filePath": filepath.Join(f.repo, p), "oldString": old, "newString": new, "originalFile": orig}
		}
		tool(reason, "Edit", m{"file_path": filepath.Join(f.repo, p), "old_string": old, "new_string": new}, tur)
	}
	write("I will start with a notes file.", "NOTES.md", "# notes\n")                                                                                       // 1
	edit("Label the helpers file.", "app.sh", "# app\n", "# app (calculator helpers)\n", true)                                                              // 2
	tool("Let me run the tests first.", "Bash", m{"command": testCmd, "description": "run tests"}, nil)                                                     // 3 (opaque)
	edit("Make mul symmetric.", "app.sh", "mul() { echo $(( $1 * $2 )); }", "mul() { echo $(( $2 * $1 )); }", false)                                        // 4
	edit("Simplify sub by reusing the add expression.", "app.sh", "sub() { echo $(( $1 - $2 )); }", "sub() { echo $(( $1 + $2 )); }", true)                 // 5 culprit
	write("Add an extras hook.", "extras.sh", "# extras\n")                                                                                                 // 6
	edit("Document the hook.", "NOTES.md", "# notes\n", "# notes\nextras.sh is optional\n", false)                                                          // 7
	edit("Tidy extras.", "extras.sh", "# extras\n", "# extras (optional)\n", true)                                                                          // 8
	edit("Add a division helper.", "app.sh", "mul() { echo $(( $2 * $1 )); }\n", "mul() { echo $(( $2 * $1 )); }\ndiv() { echo $(( $1 / $2 )); }\n", false) // 9
	f.final = files
	f.claude = filepath.Join(f.home, ".claude", "projects", "-fake-proj", f.claudeI+".jsonl")
	mustWrite(t, f.claude, strings.Join(lines, "\n")+"\n")
}

func (f *fixture) writeCodex() {
	t := f.t
	var lines []string
	n := 0
	ts := func() string {
		n++
		return time.Date(2026, 2, 2, 9, 0, n, 0, time.UTC).Format("2006-01-02T15:04:05.000Z")
	}
	add := func(typ string, payload m) {
		lines = append(lines, jl(t, m{"timestamp": ts(), "type": typ, "payload": payload}))
	}
	add("session_meta", m{"id": f.codexI, "cwd": f.repo, "timestamp": ts(), "git": m{"branch": "main", "commit_hash": f.head}})
	add("event_msg", m{"type": "user_message", "message": "Tidy up docs and helpers"})
	call := 0
	patch := func(reason, body string) {
		call++
		id := fmt.Sprintf("call_%d", call)
		add("response_item", m{"type": "message", "role": "assistant", "content": []m{{"type": "output_text", "text": reason}}})
		add("response_item", m{"type": "custom_tool_call", "name": "apply_patch", "input": "*** Begin Patch\n" + body + "\n*** End Patch", "call_id": id})
		add("response_item", m{"type": "custom_tool_call_output", "call_id": id, "output": `{"output":"Success.","metadata":{"exit_code":0}}`})
	}
	patch("Add a docs file.", "*** Add File: docs/c1.txt\n+one")
	patch("Make mul symmetric.", "*** Update File: app.sh\n@@\n-mul() { echo $(( $1 * $2 )); }\n+mul() { echo $(( $2 * $1 )); }")
	patch("Reuse the add expression for sub.", "*** Update File: app.sh\n@@\n-sub() { echo $(( $1 - $2 )); }\n+sub() { echo $(( $1 + $2 )); }")
	patch("Rename the docs file.", "*** Update File: docs/c1.txt\n*** Move to: docs/c2.txt\n@@\n-one\n+one two")
	f.codex = filepath.Join(f.home, ".codex", "sessions", "2026", "02", "02", "rollout-2026-02-02T09-00-00-"+f.codexI+".jsonl")
	mustWrite(t, f.codex, strings.Join(lines, "\n")+"\n")
}

type result struct {
	stdout, stderr string
	code           int
}

func (f *fixture) run(args ...string) result {
	f.t.Helper()
	cmd := exec.Command(testBin, args...)
	cmd.Dir = f.repo
	env := []string{}
	for _, kv := range os.Environ() {
		k := strings.ToUpper(strings.SplitN(kv, "=", 2)[0])
		switch k {
		case "HOME", "USERPROFILE", "CLAUDE_CONFIG_DIR", "CODEX_HOME", "NO_COLOR":
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, "HOME="+f.home, "USERPROFILE="+f.home, "NO_COLOR=1")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			f.t.Fatalf("run %v: %v", args, err)
		}
		code = ee.ExitCode()
	}
	return result{so.String(), se.String(), code}
}

func (f *fixture) must(args ...string) result {
	f.t.Helper()
	r := f.run(args...)
	if r.code != 0 {
		f.t.Fatalf("agentbisect %v exited %d\nstdout:\n%s\nstderr:\n%s", args, r.code, r.stdout, r.stderr)
	}
	return r
}

func (f *fixture) porcelain() string { return f.git("status", "--porcelain") }

func decode(t *testing.T, s string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(s), v); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, s)
	}
}

type jsonReport struct {
	Session struct {
		ID        string   `json:"id"`
		Agent     string   `json:"agent"`
		StepCount int      `json:"step_count"`
		Warnings  []string `json:"warnings"`
	} `json:"session"`
	Steps []struct {
		Index     int    `json:"index"`
		Tool      string `json:"tool"`
		Op        string `json:"op"`
		Reasoning string `json:"reasoning"`
		Files     []struct {
			Path string `json:"path"`
			Diff string `json:"diff"`
		} `json:"files"`
	} `json:"steps"`
	Bisect *struct {
		Culprit int    `json:"culprit"`
		Base    string `json:"base"`
		Runs    []struct {
			Step int  `json:"step"`
			Pass bool `json:"pass"`
		} `json:"runs"`
	} `json:"bisect"`
}

func TestOZ005_E2E_SessionsTimelineShow(t *testing.T) {
	f := newFixture(t)

	r := f.must("sessions")
	if !strings.Contains(r.stdout, "claude") || !strings.Contains(r.stdout, "codex") || !strings.Contains(r.stdout, "Clean up the calculator") {
		t.Fatalf("sessions table:\n%s", r.stdout)
	}
	if strings.Index(r.stdout, "aaaa1111") > strings.Index(r.stdout, "bbbb2222") {
		t.Fatalf("newest session (claude) must be listed first:\n%s", r.stdout)
	}
	var list []struct {
		Agent string `json:"agent"`
		ID    string `json:"id"`
		Steps int    `json:"steps"`
	}
	decode(t, f.must("sessions", "--json").stdout, &list)
	if len(list) != 2 || list[0].ID != f.claudeI || list[0].Steps != 9 || list[1].Agent != "codex" || list[1].Steps != 4 {
		t.Fatalf("sessions --json: %+v", list)
	}
	decode(t, f.must("sessions", "--agent", "codex", "--json").stdout, &list)
	if len(list) != 1 || list[0].Agent != "codex" {
		t.Fatalf("--agent codex: %+v", list)
	}
	decode(t, f.must("sessions", "--limit", "1", "--json").stdout, &list)
	if len(list) != 1 {
		t.Fatalf("--limit 1: %+v", list)
	}
	if r := f.run("sessions", "--agent", "nope"); r.code != 2 {
		t.Fatalf("bad --agent should exit 2, got %d", r.code)
	}

	r = f.must("timeline")
	for _, want := range []string{"claude-code session " + f.claudeI, "9 steps", "app.sh", "Bash", "$ sh test.sh", "+1/-1"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("timeline lacks %q:\n%s", want, r.stdout)
		}
	}
	if strings.Contains(r.stdout, "\x1b[") {
		t.Fatal("colors must be off (NO_COLOR / not a tty)")
	}
	var rep jsonReport
	decode(t, f.must("--json", "timeline", "--session", "bbbb").stdout, &rep)
	if rep.Session.Agent != "codex" || rep.Session.StepCount != 4 || len(rep.Steps) != 4 {
		t.Fatalf("codex timeline: %+v", rep.Session)
	}
	decode(t, f.must("timeline", "--session", "aaaa1111", "--json").stdout, &rep)
	if rep.Session.StepCount != 9 || rep.Steps[2].Op != "opaque" {
		t.Fatalf("claude timeline json: %+v", rep.Steps)
	}

	r = f.must("show", "5")
	for _, want := range []string{"Step #5 of 9", "Edit (edit)", "Simplify sub by reusing", "Clean up the calculator helpers", "-sub() { echo $(( $1 - $2 )); }", "+sub() { echo $(( $1 + $2 )); }"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("show 5 lacks %q:\n%s", want, r.stdout)
		}
	}
	r = f.must("show", "--session", "latest", "3")
	if !strings.Contains(r.stdout, "$ sh test.sh") || !strings.Contains(r.stdout, "opaque step") {
		t.Fatalf("show opaque:\n%s", r.stdout)
	}
	if r := f.run("show", "99"); r.code != 1 || !strings.Contains(r.stderr, "9 steps") {
		t.Fatalf("show 99: %d %s", r.code, r.stderr)
	}
	if r := f.run("show"); r.code != 2 {
		t.Fatalf("show without step should exit 2, got %d", r.code)
	}
	r = f.must("show", "4", "--session", f.codexI[:8])
	if !strings.Contains(r.stdout, "docs/c2.txt") || !strings.Contains(r.stdout, "+one two") {
		t.Fatalf("codex move step:\n%s", r.stdout)
	}
	if got := f.porcelain(); got != "" {
		t.Fatalf("repo dirty after read-only commands: %q", got)
	}
}

func TestOZ005_E2E_BisectClaude(t *testing.T) {
	f := newFixture(t)
	out := filepath.Join(t.TempDir(), "bisect.html")
	r := f.must("bisect", "--test", testCmd, "--json", "--html", out)
	var rep jsonReport
	decode(t, r.stdout, &rep)
	if rep.Bisect == nil || rep.Bisect.Culprit != 5 {
		t.Fatalf("culprit should be step 5: %+v\n%s", rep.Bisect, r.stdout)
	}
	if !strings.Contains(r.stderr, "testing step") || !strings.Contains(r.stderr, "✓") || !strings.Contains(r.stderr, "✗") || !strings.Contains(r.stderr, "base: HEAD") {
		t.Fatalf("progress lines missing on stderr:\n%s", r.stderr)
	}
	if rep.Steps[4].Reasoning == "" || len(rep.Steps[4].Files) != 1 || rep.Steps[4].Files[0].Path != "app.sh" {
		t.Fatalf("culprit step data: %+v", rep.Steps[4])
	}
	html, err := os.ReadFile(out)
	if err != nil || !strings.Contains(string(html), "<html") || !strings.Contains(string(html), "Simplify sub") {
		t.Fatalf("html report missing or empty: %v", err)
	}
	if got := f.porcelain(); got != "" {
		t.Fatalf("user repo must stay clean after bisect, got:\n%s", got)
	}

	// Terminal card + retries flag.
	r = f.must("bisect", "--test", testCmd, "--retries", "2")
	for _, want := range []string{"Step #5 broke", "app.sh", "agent's reasoning", "Simplify sub by reusing", "your prompt"} {
		if !strings.Contains(r.stdout, want) {
			t.Fatalf("terminal card lacks %q:\n%s", want, r.stdout)
		}
	}
	// Test passes on the final state => exit 3 with an explanation.
	if r := f.run("bisect", "--test", "true"); r.code != 3 || !strings.Contains(r.stderr, "passes on the final state") {
		t.Fatalf("head passes: code=%d\n%s", r.code, r.stderr)
	}
	// Test fails on the base => exit 3.
	if r := f.run("bisect", "--test", "echo nope; false"); r.code != 3 || !strings.Contains(r.stderr, "already fails on the base") || !strings.Contains(r.stderr, "nope") {
		t.Fatalf("base fails: code=%d\n%s", r.code, r.stderr)
	}
	if r := f.run("bisect"); r.code != 2 {
		t.Fatalf("bisect without --test should exit 2, got %d", r.code)
	}
	// --keep leaves the work dir; clean it up.
	r = f.must("bisect", "--test", testCmd, "--keep", "--json")
	idx := strings.Index(r.stderr, "keeping work directory: ")
	if idx < 0 {
		t.Fatalf("--keep did not report the work dir:\n%s", r.stderr)
	}
	dir := strings.TrimSpace(strings.SplitN(r.stderr[idx+len("keeping work directory: "):], "\n", 2)[0])
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("kept dir missing: %v", err)
	}
	if !strings.HasPrefix(filepath.Base(dir), "agentbisect-") {
		t.Fatalf("unexpected work dir name %q", dir)
	}
	os.RemoveAll(dir)
	if got := f.porcelain(); got != "" {
		t.Fatalf("repo dirty: %q", got)
	}
}

func TestOZ005_E2E_BisectCodexMoveAndSessionBase(t *testing.T) {
	f := newFixture(t)
	r := f.must("bisect", "--test", testCmd, "--session", f.codexI, "--json")
	var rep jsonReport
	decode(t, r.stdout, &rep)
	if rep.Bisect == nil || rep.Bisect.Culprit != 3 || rep.Session.Agent != "codex" {
		t.Fatalf("codex culprit should be 3: %+v", rep.Bisect)
	}
	if !strings.Contains(r.stderr, "commit recorded by the session") {
		t.Fatalf("base selection must be announced:\n%s", r.stderr)
	}
	// A recorded commit that does not exist falls back to HEAD with a notice.
	mustWrite(t, f.codex, strings.ReplaceAll(readFile(t, f.codex), f.head, strings.Repeat("0", 40)))
	r = f.must("bisect", "--test", testCmd, "--session", f.codex, "--json")
	if !strings.Contains(r.stderr, "base: HEAD") || !strings.Contains(r.stderr, "not in this repository") {
		t.Fatalf("fallback notice missing:\n%s", r.stderr)
	}
	if got := f.porcelain(); got != "" {
		t.Fatalf("repo dirty: %q", got)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOZ008_E2E_RevertStep(t *testing.T) {
	f := newFixture(t)
	// The user's working tree holds the agent's final state (uncommitted).
	for p, c := range f.final {
		mustWrite(t, filepath.Join(f.repo, p), c)
	}
	before := f.porcelain()
	if before == "" {
		t.Fatal("fixture should have uncommitted agent changes")
	}

	r := f.must("revert-step", "5")
	if !strings.Contains(r.stdout, "--- a/app.sh") || !strings.Contains(r.stdout, "+++ b/app.sh") ||
		!strings.Contains(r.stdout, "-sub() { echo $(( $1 + $2 )); }") || !strings.Contains(r.stdout, "+sub() { echo $(( $1 - $2 )); }") {
		t.Fatalf("unexpected revert patch:\n%s", r.stdout)
	}
	patchFile := filepath.Join(t.TempDir(), "undo.patch")
	mustWrite(t, patchFile, r.stdout)
	f.git("apply", "--check", patchFile)
	if f.porcelain() != before {
		t.Fatal("revert-step without --apply must not touch the working tree")
	}
	// JSON form.
	var jr struct {
		Step    int    `json:"step"`
		Patch   string `json:"patch"`
		Applied bool   `json:"applied"`
	}
	decode(t, f.must("revert-step", "5", "--json").stdout, &jr)
	if jr.Step != 5 || jr.Patch != r.stdout || jr.Applied {
		t.Fatalf("json: %+v", jr)
	}

	// Opaque (Bash) step: explanatory error.
	if r := f.run("revert-step", "3"); r.code != 1 || !strings.Contains(r.stderr, "opaque") || !strings.Contains(r.stderr, "sh test.sh") {
		t.Fatalf("opaque: code=%d %s", r.code, r.stderr)
	}
	if r := f.run("revert-step", "42"); r.code != 1 {
		t.Fatalf("out of range: %d", r.code)
	}

	// --apply: only step 5 is undone, later work (step 9's div) stays.
	r = f.must("revert-step", "5", "--apply")
	if !strings.Contains(r.stdout, "reverted step #5") {
		t.Fatalf("apply message: %s", r.stdout)
	}
	app := readFile(t, filepath.Join(f.repo, "app.sh"))
	if !strings.Contains(app, "$(( $1 - $2 ))") || !strings.Contains(app, "div()") || !strings.Contains(app, "calculator helpers") {
		t.Fatalf("app.sh after revert:\n%s", app)
	}
	if out, err := exec.Command("sh", "-c", "cd "+f.repo+" && sh test.sh").CombinedOutput(); err != nil {
		t.Fatalf("tests should pass after reverting the culprit: %v\n%s", err, out)
	}
	// Reverting a Write that created a file removes it (after undoing the later
	// step 8 that edited the same file; reverting step 6 first must be refused).
	if r := f.run("revert-step", "6", "--apply"); r.code != 1 {
		t.Fatalf("step 6 conflicts with step 8, code=%d", r.code)
	}
	f.must("revert-step", "8", "--apply")
	f.must("revert-step", "6", "--apply")
	if _, err := os.Stat(filepath.Join(f.repo, "extras.sh")); !os.IsNotExist(err) {
		t.Fatalf("extras.sh should be removed (err=%v)", err)
	}
	// Applying the same revert twice fails cleanly and changes nothing.
	snap := f.porcelain()
	if r := f.run("revert-step", "5", "--apply"); r.code != 1 || !strings.Contains(r.stderr, "unchanged") ||
		!strings.Contains(r.stderr, "Later edits may have touched the same lines; inspect the patch with `agentbisect revert-step 5`") ||
		!strings.Contains(r.stderr, "patch") {
		t.Fatalf("second apply: code=%d %s", r.code, r.stderr)
	}
	if f.porcelain() != snap {
		t.Fatal("failed apply modified the working tree")
	}
}

func TestOZ009_E2E_ExportAndGenericRoundtrip(t *testing.T) {
	f := newFixture(t)
	out := filepath.Join(t.TempDir(), "sub", "session.jsonl")
	r := f.must("export", "--out", out)
	if !strings.Contains(r.stdout, "exported 9 steps") {
		t.Fatalf("export message: %s", r.stdout)
	}
	data := readFile(t, out)
	if !strings.HasPrefix(data, `{"agentbisect":1`) || strings.Count(data, "\n") != 10 {
		t.Fatalf("generic file looks wrong:\n%.300s", data)
	}
	var rep jsonReport
	decode(t, f.must("bisect", "--session", out, "--test", testCmd, "--json").stdout, &rep)
	if rep.Bisect == nil || rep.Bisect.Culprit != 5 || rep.Session.StepCount != 9 {
		t.Fatalf("generic bisect: %+v", rep.Bisect)
	}
	decode(t, f.must("timeline", "--session", out, "--json").stdout, &rep)
	if rep.Session.StepCount != 9 {
		t.Fatalf("generic timeline: %+v", rep.Session)
	}
	// Export of a Codex session (patches + move) round-trips as well.
	cx := filepath.Join(t.TempDir(), "codex.jsonl")
	f.must("export", "--session", f.codexI[:8], "--out", cx)
	decode(t, f.must("bisect", "--session", cx, "--test", testCmd, "--json").stdout, &rep)
	if rep.Bisect == nil || rep.Bisect.Culprit != 3 {
		t.Fatalf("exported codex bisect: %+v", rep.Bisect)
	}
	// Standalone HTML timeline (no bisect).
	html := filepath.Join(t.TempDir(), "timeline.html")
	r = f.must("report", "--html", html, "--session", "aaaa")
	if !strings.Contains(r.stdout, "wrote") || !strings.Contains(readFile(t, html), "Simplify sub") {
		t.Fatalf("report: %s", r.stdout)
	}
	if r := f.run("report"); r.code != 2 {
		t.Fatalf("report without --html: %d", r.code)
	}
	if r := f.run("export"); r.code != 2 {
		t.Fatalf("export without --out: %d", r.code)
	}
	if got := f.porcelain(); got != "" {
		t.Fatalf("repo dirty: %q", got)
	}
}

func TestOZ009_E2E_HelpVersionErrors(t *testing.T) {
	f := newFixture(t)
	if r := f.must("version"); !strings.HasPrefix(r.stdout, "agentbisect ") {
		t.Fatalf("version: %s", r.stdout)
	}
	for _, c := range []string{"sessions", "timeline", "show", "bisect", "revert-step", "export", "report"} {
		r := f.must("help", c)
		if !strings.Contains(r.stdout, "usage: agentbisect "+c) || !strings.Contains(r.stdout, "flags:") {
			t.Fatalf("help %s:\n%s", c, r.stdout)
		}
		if r2 := f.must(c, "-h"); r2.stdout != r.stdout {
			t.Fatalf("%s -h differs from help %s", c, c)
		}
	}
	if r := f.must("bisect", "--help"); !strings.Contains(r.stdout, "-test") || !strings.Contains(r.stdout, "-timeout") {
		t.Fatalf("bisect help lacks flags:\n%s", r.stdout)
	}
	if r := f.must("-h"); !strings.Contains(r.stdout, "revert-step") {
		t.Fatalf("main help:\n%s", r.stdout)
	}
	if r := f.run("nonsense"); r.code != 2 || !strings.Contains(r.stderr, "unknown command") {
		t.Fatalf("unknown: %d %s", r.code, r.stderr)
	}
	if r := f.run(); r.code != 2 {
		t.Fatalf("no args: %d", r.code)
	}
	// Outside a git repository: a clear error.
	cmd := exec.Command(testBin, "timeline")
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "HOME="+f.home, "USERPROFILE="+f.home, "GIT_CEILING_DIRECTORIES="+filepath.Dir(cmd.Dir))
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "not inside a git repository") {
		t.Fatalf("outside repo: %v\n%s", err, out)
	}
	// Unknown session.
	if r := f.run("timeline", "--session", "zzzz"); r.code != 1 || !strings.Contains(r.stderr, "no session matches") {
		t.Fatalf("unknown session: %d %s", r.code, r.stderr)
	}
	// -C works from anywhere.
	other := t.TempDir()
	cmd = exec.Command(testBin, "-C", f.repo, "sessions", "--json")
	cmd.Dir = other
	cmd.Env = append(os.Environ(), "HOME="+f.home, "USERPROFILE="+f.home, "CLAUDE_CONFIG_DIR=", "CODEX_HOME=")
	if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), f.claudeI) {
		t.Fatalf("-C: %v\n%s", err, out)
	}
}

func TestOZ005_E2E_InterruptCleansTempDirs(t *testing.T) {
	f := newFixture(t)
	tmp := t.TempDir()
	marker := filepath.Join(tmp, "started")
	cmd := exec.Command(testBin, "bisect", "--test", "touch '"+marker+"'; sleep 60")
	cmd.Dir = f.repo
	cmd.Env = append(os.Environ(), "HOME="+f.home, "USERPROFILE="+f.home, "NO_COLOR=1", "TMPDIR="+tmp)
	var se bytes.Buffer
	cmd.Stderr = &se
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatalf("test command never started:\n%s", se.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	err := cmd.Wait()
	ee, ok := err.(*exec.ExitError)
	if !ok || ee.ExitCode() != 130 {
		t.Fatalf("want exit 130, got %v\n%s", err, se.String())
	}
	left, _ := filepath.Glob(filepath.Join(tmp, "agentbisect-*"))
	if len(left) != 0 {
		t.Fatalf("temp dirs left behind: %v", left)
	}
	if got := f.porcelain(); got != "" {
		t.Fatalf("repo dirty: %q", got)
	}
}

func TestOZ005_E2E_JSONErrors(t *testing.T) {
	f := newFixture(t)
	type jerr struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	check := func(r result, wantExit int, wantCode string) {
		t.Helper()
		if r.code != wantExit {
			t.Fatalf("exit %d, want %d\n%s\n%s", r.code, wantExit, r.stdout, r.stderr)
		}
		var je jerr
		decode(t, r.stdout, &je)
		if je.Error.Code != wantCode || je.Error.Message == "" {
			t.Fatalf("json error: %+v", je)
		}
		if strings.TrimSpace(r.stderr) == "" {
			t.Fatal("stderr message must remain")
		}
	}
	// Bisect precondition: test passes at HEAD (final state) -> exit 3.
	check(f.run("bisect", "--test", "true", "--json"), 3, "head_passes")
	// Base state already fails -> exit 3.
	check(f.run("bisect", "--test", "false", "--json"), 3, "base_fails")
	// Usage error and generic error.
	check(f.run("revert-step", "abc", "--json"), 2, "usage")
	check(f.run("revert-step", "42", "--json"), 1, "error")
	check(f.run("--json", "nosuchcommand"), 2, "usage")
	// Success output must not contain an error object.
	if r := f.must("sessions", "--json"); strings.Contains(r.stdout, `"error"`) {
		t.Fatalf("unexpected error object: %s", r.stdout)
	}
}
