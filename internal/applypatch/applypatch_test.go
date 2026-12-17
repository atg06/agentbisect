package applypatch

import (
	"strings"
	"testing"
)

func upd(t *testing.T, patch string) FileOp {
	t.Helper()
	p, err := Parse("*** Begin Patch\n" + patch + "\n*** End Patch")
	if err != nil {
		t.Fatal(err)
	}
	return p.Ops[0]
}

func TestOZ002_ParseOps(t *testing.T) {
	p, err := Parse("*** Begin Patch\n*** Add File: a/new.txt\n+hello\n+world\n*** Delete File: old.txt\n*** Update File: x.go\n*** Move to: y.go\n@@ func f()\n-a\n+b\n*** End Patch\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Ops) != 3 {
		t.Fatalf("ops=%d", len(p.Ops))
	}
	if p.Ops[0].Kind != Add || p.Ops[0].AddContent != "hello\nworld\n" || p.Ops[0].Path != "a/new.txt" {
		t.Fatalf("add: %+v", p.Ops[0])
	}
	if p.Ops[1].Kind != Delete || p.Ops[1].Path != "old.txt" {
		t.Fatalf("del: %+v", p.Ops[1])
	}
	u := p.Ops[2]
	if u.Kind != Update || u.MovePath != "y.go" || len(u.Hunks) != 1 || u.Hunks[0].Context != "func f()" {
		t.Fatalf("upd: %+v", u)
	}
	if !strings.HasPrefix(u.Raw, "*** Update File: x.go") || !strings.HasSuffix(u.Raw, "+b") {
		t.Fatalf("raw=%q", u.Raw)
	}
}

func TestOZ002_ParseErrors(t *testing.T) {
	cases := map[string]string{
		"nobegin": "hello\n*** End Patch",
		"noend":   "*** Begin Patch\n*** Add File: a\n+x",
		"empty":   "*** Begin Patch\n*** End Patch",
		"badhdr":  "*** Begin Patch\n*** Frobnicate: a\n*** End Patch",
		"nohunks": "*** Begin Patch\n*** Update File: a\n*** End Patch",
		"badline": "*** Begin Patch\n*** Update File: a\n@@\n?oops\n*** End Patch",
		"second":  "*** Begin Patch\n*** Update File: a\n@@\n-a\n+b\nfoo\n*** End Patch",
	}
	for name, in := range cases {
		if _, err := Parse(in); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestOZ002_ApplyUpdateTable(t *testing.T) {
	tests := []struct {
		name, orig, patch, want, wantErr string
	}{
		{"single", "a\nb\nc\n", "*** Update File: f\n@@\n a\n-b\n+B\n c", "a\nB\nc\n", ""},
		{"first hunk no @@", "a\nb\nc\n", "*** Update File: f\n-a\n+A", "A\nb\nc\n", ""},
		{"multi hunk", "1\n2\n3\n4\n5\n6\n", "*** Update File: f\n@@\n-2\n+two\n@@\n-5\n+five", "1\ntwo\n3\n4\nfive\n6\n", ""},
		{"context line", "func a() {\n x\n}\nfunc b() {\n x\n}\n", "*** Update File: f\n@@ func b() {\n- x\n+ y", "func a() {\n x\n}\nfunc b() {\n y\n}\n", ""},
		{"context missing", "a\n", "*** Update File: f\n@@ nothere\n-a\n+b", "", "failed to find context"},
		{"pure insertion at end", "a\n", "*** Update File: f\n@@\n+z", "a\nz\n", ""},
		{"insertion with context", "a\nb\n", "*** Update File: f\n@@\n a\n+ins\n b", "a\nins\nb\n", ""},
		{"delete lines", "a\nb\nc\n", "*** Update File: f\n@@\n a\n-b\n c", "a\nc\n", ""},
		{"eof marker picks last", "x\nend\nx\nend\n", "*** Update File: f\n@@\n x\n-end\n+END\n*** End of File", "x\nend\nx\nEND\n", ""},
		{"no eof picks first", "x\nend\nx\nend\n", "*** Update File: f\n@@\n x\n-end\n+END", "x\nEND\nx\nend\n", ""},
		{"right trim tolerance", "a  \nb\t\nc\n", "*** Update File: f\n@@\n a\n-b\n+B\n c", "a\nB\nc\n", ""},
		{"both side trim tolerance", "  a\n\tb\nc\n", "*** Update File: f\n@@\n a\n-b\n+B", "a\nB\nc\n", ""},
		{"unicode punct tolerance", "say \u201chi\u201d \u2013 now\nz\n", "*** Update File: f\n@@\n-say \"hi\" - now\n+SAY", "SAY\nz\n", ""},
		{"CRLF preserved", "a\r\nb\r\nc\r\n", "*** Update File: f\n@@\n a\n-b\n+B\n+B2\n c", "a\r\nB\r\nB2\r\nc\r\n", ""},
		{"CRLF insertion at end", "a\r\nb\r\n", "*** Update File: f\n@@\n+c", "a\r\nb\r\nc\r\n", ""},
		{"LF untouched in mixed", "a\nb\r\nc\n", "*** Update File: f\n@@\n-a\n+A", "A\nb\r\nc\n", ""},
		{"no trailing newline gets one", "a\nb", "*** Update File: f\n@@\n-b\n+B", "a\nB\n", ""},
		{"expected lines missing", "a\nb\n", "*** Update File: f\n@@\n-zzz\n+y", "", "failed to find expected lines"},
		{"hunk order matters", "a\nb\n", "*** Update File: f\n@@\n-b\n+B\n@@\n-a\n+A", "", "failed to find expected lines"},
		{"blank line in hunk as context", "a\n\nb\n", "*** Update File: f\n@@\n a\n\n-b\n+B", "a\n\nB\n", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			op := upd(t, tc.patch)
			got, err := ApplyUpdate(tc.orig, op)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err=%v want contains %q", err, tc.wantErr)
				}
				if !strings.Contains(err.Error(), "f") {
					t.Fatal("error should name file")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestOZ002_ApplyFileOp(t *testing.T) {
	got, err := ApplyFileOp("a\nb\n", "*** Update File: f\n@@\n-a\n+A")
	if err != nil || got != "A\nb\n" {
		t.Fatalf("%q %v", got, err)
	}
	got, err = ApplyFileOp("", "*** Add File: n\n+x\n+y")
	if err != nil || got != "x\ny\n" {
		t.Fatalf("%q %v", got, err)
	}
	got, err = ApplyFileOp("a\n", "*** Begin Patch\n*** Update File: f\n@@\n-a\n+b\n*** End Patch")
	if err != nil || got != "b\n" {
		t.Fatalf("%q %v", got, err)
	}
	if _, err = ApplyFileOp("a\n", "*** Update File: f\n@@\n-q\n+b"); err == nil {
		t.Fatal("want failure")
	}
}
