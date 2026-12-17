package textdiff

import (
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func apply(ops []Op) (a, b string) {
	var sa, sb strings.Builder
	for _, o := range ops {
		nl := "\n"
		if o.NoEOL {
			nl = ""
		}
		if o.Kind != Insert {
			sa.WriteString(o.Line + nl)
		}
		if o.Kind != Delete {
			sb.WriteString(o.Line + nl)
		}
	}
	return sa.String(), sb.String()
}

func TestOZ010_Basic(t *testing.T) {
	a := "a\nb\nc\nd\n"
	b := "a\nc\nd\ne\n"
	ops := Lines(a, b)
	ra, rb := apply(ops)
	if ra != a || rb != b {
		t.Fatalf("roundtrip mismatch: %q %q", ra, rb)
	}
	add, rem := Stats(a, b)
	if add != 1 || rem != 1 {
		t.Fatalf("stats = %d/%d", add, rem)
	}
}

func TestOZ010_Empty(t *testing.T) {
	if len(Lines("", "")) != 0 {
		t.Fatal("expected no ops")
	}
	if Unified("x\n", "x\n", "f", "f", 3) != "" {
		t.Fatal("identical should be empty")
	}
	add, rem := Stats("", "a\nb\n")
	if add != 2 || rem != 0 {
		t.Fatal(add, rem)
	}
}

func TestOZ010_RandomRoundtripAndMinimal(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for it := 0; it < 300; it++ {
		na, nb := r.Intn(25), r.Intn(25)
		mk := func(n int) string {
			var sb strings.Builder
			for i := 0; i < n; i++ {
				fmt.Fprintf(&sb, "l%d\n", r.Intn(6))
			}
			s := sb.String()
			if r.Intn(4) == 0 {
				s = strings.TrimSuffix(s, "\n")
			}
			return s
		}
		a, b := mk(na), mk(nb)
		ops := Lines(a, b)
		ra, rb := apply(ops)
		if ra != a || rb != b {
			t.Fatalf("roundtrip fail a=%q b=%q", a, b)
		}
		// minimality: compare against LCS-based distance
		ta, tb := split(a), split(b)
		lcs := lcsLen(ta, tb)
		add, rem := Stats(a, b)
		if add+rem != len(ta)+len(tb)-2*lcs {
			t.Fatalf("not minimal: %d vs %d (a=%q b=%q)", add+rem, len(ta)+len(tb)-2*lcs, a, b)
		}
	}
}

func lcsLen(a, b []token) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else if dp[i-1][j] > dp[i][j-1] {
				dp[i][j] = dp[i-1][j]
			} else {
				dp[i][j] = dp[i][j-1]
			}
		}
	}
	return dp[len(a)][len(b)]
}

func TestOZ010_UnifiedFormat(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n"
	b := "1\n2\n3\n4\nFIVE\n6\n7\n8\n9\n10\n"
	got := Unified(a, b, "x.txt", "x.txt", 2)
	want := "--- a/x.txt\n+++ b/x.txt\n@@ -3,5 +3,5 @@\n 3\n 4\n-5\n+FIVE\n 6\n 7\n"
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	nw := Unified("", "hello\n", "n.txt", "n.txt", 3)
	if nw != "--- /dev/null\n+++ b/n.txt\n@@ -0,0 +1 @@\n+hello\n" {
		t.Fatalf("new file:\n%s", nw)
	}
	nl := Unified("a\n", "a", "f", "f", 3)
	if !strings.Contains(nl, "\\ No newline at end of file") {
		t.Fatalf("missing marker:\n%s", nl)
	}
}

func TestOZ010_Performance(t *testing.T) {
	var sa, sb strings.Builder
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&sa, "line number %d\n", i)
		if i%250 == 0 {
			fmt.Fprintf(&sb, "changed %d\n", i)
		} else if i%400 != 0 {
			fmt.Fprintf(&sb, "line number %d\n", i)
		}
	}
	start := time.Now()
	out := Unified(sa.String(), sb.String(), "big", "big", 3)
	el := time.Since(start)
	if out == "" {
		t.Fatal("empty diff")
	}
	if el > 200*time.Millisecond {
		t.Fatalf("too slow: %v", el)
	}
	// totally different inputs must still terminate quickly and be valid
	var x, y strings.Builder
	for i := 0; i < 10000; i++ {
		fmt.Fprintf(&x, "a%d\n", i)
		fmt.Fprintf(&y, "b%d\n", i)
	}
	ops := Lines(x.String(), y.String())
	ra, rb := apply(ops)
	if ra != x.String() || rb != y.String() {
		t.Fatal("fallback roundtrip failed")
	}
}

func TestOZ010_GitApply(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	cases := []struct{ name, a, b string }{
		{"mid", "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\nk\n", "a\nb\nX\nd\ne\nf\ng\nh\ni\nJ\nK\nL\n"},
		{"noeol_old", "a\nb\nc", "a\nb\nc\nd\n"},
		{"noeol_new", "a\nb\nc\n", "a\nb\nc2"},
		{"noeol_both", "a\nb", "a\nb2"},
		{"delete_lines", "1\n2\n3\n4\n5\n", "1\n5\n"},
		{"insert_top", "x\ny\n", "w\nx\ny\n"},
		{"empty_new", "", "hello\nworld\n"},
		{"to_empty", "hello\nworld\n", ""},
		{"dup", "a\na\na\nb\n", "a\nb\na\na\n"},
	}
	for _, c := range cases {
		for _, ctx := range []int{0, 1, 3} {
			t.Run(fmt.Sprintf("%s/ctx%d", c.name, ctx), func(t *testing.T) {
				dir := t.TempDir()
				name := "f.txt"
				if c.a != "" {
					if err := os.WriteFile(filepath.Join(dir, name), []byte(c.a), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				patch := Unified(c.a, c.b, name, name, ctx)
				pf := filepath.Join(t.TempDir(), "p.diff")
				os.WriteFile(pf, []byte(patch), 0o644)
				run := func(args ...string) {
					cmd := exec.Command("git", append([]string{"-c", "core.autocrlf=false"}, args...)...)
					cmd.Dir = dir
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("git %v: %v\n%s\npatch:\n%s", args, err, out, patch)
					}
				}
				flags := []string{"apply"}
				if ctx == 0 {
					flags = append(flags, "--unidiff-zero")
				}
				run(append(append([]string{}, flags...), "--check", pf)...)
				run(append(append([]string{}, flags...), pf)...)
				got, err := os.ReadFile(filepath.Join(dir, name))
				if c.b == "" {
					if err == nil {
						t.Fatalf("file should be deleted")
					}
					return
				}
				if err != nil || string(got) != c.b {
					t.Fatalf("applied content %q want %q (%v)", got, c.b, err)
				}
			})
		}
	}
}
