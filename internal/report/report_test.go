package report

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func TestOZ007_JSONGolden(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, fakeReport()); err != nil {
		t.Fatal(err)
	}
	if !json.Valid(buf.Bytes()) {
		t.Fatal("invalid json")
	}
	golden := filepath.Join("testdata", "report.golden.json")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(golden, buf.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("missing golden (run with UPDATE_GOLDEN=1): %v", err)
	}
	if !bytes.Equal(want, buf.Bytes()) {
		t.Fatal("JSON output differs from golden; run UPDATE_GOLDEN=1 if intentional")
	}
}

func TestOZ007_JSONSnakeCase(t *testing.T) {
	var buf bytes.Buffer
	if err := JSON(&buf, fakeReport()); err != nil {
		t.Fatal(err)
	}
	var m any
	json.Unmarshal(buf.Bytes(), &m)
	var walk func(v any)
	camel := regexp.MustCompile(`[A-Z]`)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, vv := range x {
				if camel.MatchString(k) {
					t.Errorf("non snake_case key %q", k)
				}
				walk(vv)
			}
		case []any:
			for _, vv := range x {
				walk(vv)
			}
		}
	}
	walk(m)
}

func TestOZ007_TerminalNoColor(t *testing.T) {
	var buf bytes.Buffer
	Terminal(&buf, fakeReport(), false)
	out := buf.String()
	if strings.Contains(out, "\x1b[") {
		t.Fatal("ANSI escapes with color=false")
	}
	for _, want := range []string{"✗ Step #8 broke `npm test`", "agent's reasoning", "your prompt", "src/cart.js", "-  return Math.round", "+  return sum - discount;", "Bash step #5"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestOZ007_TerminalColor(t *testing.T) {
	var buf bytes.Buffer
	Terminal(&buf, fakeReport(), true)
	out := buf.String()
	if !strings.Contains(out, "\x1b[32m+  return sum - discount;") || !strings.Contains(out, "\x1b[31m-  return Math.round") {
		t.Fatalf("diff not colored:\n%q", out)
	}
}

func TestOZ007_TimelineTable(t *testing.T) {
	r := fakeReport()
	r.Bisect = nil
	var buf bytes.Buffer
	Terminal(&buf, r, false)
	out := buf.String()
	if !strings.Contains(out, "$ npm install --save-dev jest") || !strings.Contains(out, "drift") {
		t.Fatalf("table missing opaque/drift:\n%s", out)
	}
	if got := strings.Count(out, "\n"); got < 14 {
		t.Fatalf("too few lines: %d", got)
	}
	r = fakeReport()
	buf.Reset()
	TimelineTable(&buf, r, false)
	if !strings.Contains(buf.String(), "◀ culprit") {
		t.Fatal("culprit not marked")
	}
}

func TestOZ007_HTMLXSS(t *testing.T) {
	r := fakeReport()
	r.Steps[0].Prompt = `<img src=x onerror=alert(1)>`
	r.Steps[1].Files[0].Path = `a"><script>evil()</script>.js`
	r.Steps[1].Files[0].Diff = "--- a/x\n+++ b/x\n@@ -1 +1 @@\n-<script>old()</script>\n+<b onclick=1>new</b>\n"
	r.Bisect.TestCmd = `x</code><script>1</script>`
	var buf bytes.Buffer
	if err := HTML(&buf, r); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, bad := range []string{"<script>alert('not here')", "<img src=x", "<script>evil()", "<script>old()", "<b onclick", "<script>1</script>"} {
		if strings.Contains(out, bad) {
			t.Errorf("unescaped payload %q present", bad)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;alert(&#39;not here&#39;)&lt;/script&gt;") {
		t.Error("expected escaped reasoning")
	}
	// only our own single inline script block
	if n := strings.Count(out, "<script"); n != 1 {
		t.Errorf("expected exactly 1 <script>, got %d", n)
	}
}

func TestOZ007_HTMLSelfContained(t *testing.T) {
	var buf bytes.Buffer
	if err := HTML(&buf, fakeReport()); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, bad := range []string{"http://", "https://", "<link", "@import", "src=\"http", "url(http"} {
		if strings.Contains(out, bad) {
			t.Errorf("external reference %q", bad)
		}
	}
	for _, want := range []string{"Step #8 broke", "id=\"step-8\"", "class=\"cell s-fail culprit", "prefers-color-scheme:light", "aria-label", "Agent's reasoning"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q", want)
		}
	}
}

func TestOZ007_HTMLNoBisect(t *testing.T) {
	r := fakeReport()
	r.Bisect = nil
	var buf bytes.Buffer
	if err := HTML(&buf, r); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "jump-culprit\">") {
		t.Fatal("culprit button without bisect")
	}
}

func TestOZ007_SampleReport(t *testing.T) {
	if os.Getenv("UPDATE_SAMPLE") != "1" {
		t.Skip("set UPDATE_SAMPLE=1 to regenerate docs/sample-report.html")
	}
	var buf bytes.Buffer
	if err := HTML(&buf, fakeReport()); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join("..", "..", "docs", "sample-report.html")
	if err := os.WriteFile(out, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOZ007_FormatTimeLocalShortZone(t *testing.T) {
	old := time.Local
	time.Local = time.FixedZone("TRT", 3*3600)
	defer func() { time.Local = old }()
	got := FormatTime(time.Date(2026, 2, 3, 9, 0, 5, 0, time.UTC))
	if got != "2026-02-03 12:00:05 +03" {
		t.Fatalf("got %q", got)
	}
}
