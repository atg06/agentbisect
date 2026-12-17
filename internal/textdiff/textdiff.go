package textdiff

import (
	"fmt"
	"strings"
)

// Kind is the type of a diff operation.
type Kind int

const (
	Equal Kind = iota
	Insert
	Delete
)

func (k Kind) String() string {
	switch k {
	case Insert:
		return "insert"
	case Delete:
		return "delete"
	}
	return "equal"
}

// Op is one line-level diff operation.
type Op struct {
	Kind  Kind
	Line  string // line text without the trailing newline
	NoEOL bool   // the line had no terminating newline (last line of input)
}

// maxD bounds the edit distance explored by Myers; beyond it a coarse but
// valid fallback (delete all, insert all) is used for the differing middle.
const maxD = 3000

type token struct {
	text  string
	noEOL bool
}

func split(s string) []token {
	if s == "" {
		return nil
	}
	var out []token
	for len(s) > 0 {
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			out = append(out, token{s, true})
			break
		}
		out = append(out, token{s[:i], false})
		s = s[i+1:]
	}
	return out
}

// Lines computes a minimal (within maxD) line diff from a to b.
func Lines(a, b string) []Op {
	return diffTokens(split(a), split(b))
}

func diffTokens(ta, tb []token) []Op {
	// intern tokens (line text + eol flag) to ints
	ids := map[token]int{}
	intern := func(ts []token) []int {
		r := make([]int, len(ts))
		for i, t := range ts {
			id, ok := ids[t]
			if !ok {
				id = len(ids)
				ids[t] = id
			}
			r[i] = id
		}
		return r
	}
	a, b := intern(ta), intern(tb)

	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ops := make([]Op, 0, len(a)+len(b))
	for i := 0; i < pre; i++ {
		ops = append(ops, Op{Equal, ta[i].text, ta[i].noEOL})
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	for _, o := range myers(ma, mb) {
		switch o.kind {
		case Equal, Delete:
			t := ta[pre+o.idx]
			ops = append(ops, Op{o.kind, t.text, t.noEOL})
		case Insert:
			t := tb[pre+o.idx]
			ops = append(ops, Op{Insert, t.text, t.noEOL})
		}
	}
	for i := len(a) - suf; i < len(a); i++ {
		ops = append(ops, Op{Equal, ta[i].text, ta[i].noEOL})
	}
	return ops
}

type rawOp struct {
	kind Kind
	idx  int // index into a (Equal/Delete) or b (Insert)
}

func myers(a, b []int) []rawOp {
	n, m := len(a), len(b)
	if n == 0 && m == 0 {
		return nil
	}
	limit := n + m
	if limit > maxD {
		limit = maxD
	}
	off := limit + 1
	v := make([]int32, 2*limit+3)
	trace := make([][]int32, 0, 64)
	found := -1
outer:
	for d := 0; d <= limit; d++ {
		for k := -d; k <= d; k += 2 {
			var x int
			if k == -d || (k != d && v[off+k-1] < v[off+k+1]) {
				x = int(v[off+k+1])
			} else {
				x = int(v[off+k-1]) + 1
			}
			y := x - k
			for x < n && y < m && a[x] == b[y] {
				x++
				y++
			}
			v[off+k] = int32(x)
			if x >= n && y >= m {
				found = d
				break outer
			}
		}
		snap := make([]int32, 2*d+1)
		copy(snap, v[off-d:off+d+1])
		trace = append(trace, snap)
	}
	if found < 0 {
		// fallback: valid but non-minimal
		out := make([]rawOp, 0, n+m)
		for i := 0; i < n; i++ {
			out = append(out, rawOp{Delete, i})
		}
		for j := 0; j < m; j++ {
			out = append(out, rawOp{Insert, j})
		}
		return out
	}
	// backtrack
	rev := make([]rawOp, 0, n+m)
	x, y := n, m
	for d := found; d > 0; d-- {
		prev := trace[d-1]
		get := func(k int) int { return int(prev[k+d-1]) }
		k := x - y
		var pk int
		if k == -d || (k != d && get(k-1) < get(k+1)) {
			pk = k + 1
		} else {
			pk = k - 1
		}
		px := get(pk)
		py := px - pk
		var mx, my int
		insert := pk == k+1
		if insert {
			mx, my = px, py+1
		} else {
			mx, my = px+1, py
		}
		for x > mx && y > my {
			rev = append(rev, rawOp{Equal, x - 1})
			x--
			y--
		}
		if insert {
			rev = append(rev, rawOp{Insert, py})
		} else {
			rev = append(rev, rawOp{Delete, px})
		}
		x, y = px, py
	}
	for x > 0 && y > 0 {
		rev = append(rev, rawOp{Equal, x - 1})
		x--
		y--
	}
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	return rev
}

// Stats returns the number of added and removed lines going from a to b.
func Stats(a, b string) (added, removed int) {
	for _, o := range Lines(a, b) {
		switch o.Kind {
		case Insert:
			added++
		case Delete:
			removed++
		}
	}
	return
}

// Unified renders a git-compatible unified diff. Empty a is rendered as a new
// file (--- /dev/null), empty b as a deletion (+++ /dev/null). Returns "" when
// there are no differences.
func Unified(a, b string, nameA, nameB string, context int) string {
	if context < 0 {
		context = 0
	}
	ops := Lines(a, b)
	var changes []int
	for i, o := range ops {
		if o.Kind != Equal {
			changes = append(changes, i)
		}
	}
	if len(changes) == 0 {
		return ""
	}
	var sb strings.Builder
	if a == "" {
		sb.WriteString("--- /dev/null\n")
	} else {
		fmt.Fprintf(&sb, "--- a/%s\n", nameA)
	}
	if b == "" {
		sb.WriteString("+++ /dev/null\n")
	} else {
		fmt.Fprintf(&sb, "+++ b/%s\n", nameB)
	}

	// line number (1-based) of the next a/b line at each op index
	aLn := make([]int, len(ops)+1)
	bLn := make([]int, len(ops)+1)
	al, bl := 1, 1
	for i, o := range ops {
		aLn[i], bLn[i] = al, bl
		if o.Kind != Insert {
			al++
		}
		if o.Kind != Delete {
			bl++
		}
	}
	aLn[len(ops)], bLn[len(ops)] = al, bl

	i := 0
	for i < len(changes) {
		// group changes whose gap is <= 2*context
		j := i
		for j+1 < len(changes) && changes[j+1]-changes[j]-1 <= 2*context {
			j++
		}
		start := changes[i] - context
		if start < 0 {
			start = 0
		}
		end := changes[j] + context + 1
		if end > len(ops) {
			end = len(ops)
		}
		var ac, bc int
		for _, o := range ops[start:end] {
			if o.Kind != Insert {
				ac++
			}
			if o.Kind != Delete {
				bc++
			}
		}
		as, bs := aLn[start], bLn[start]
		if ac == 0 {
			as--
		}
		if bc == 0 {
			bs--
		}
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", rng(as, ac), rng(bs, bc))
		for _, o := range ops[start:end] {
			switch o.Kind {
			case Equal:
				sb.WriteByte(' ')
			case Insert:
				sb.WriteByte('+')
			case Delete:
				sb.WriteByte('-')
			}
			sb.WriteString(o.Line)
			sb.WriteByte('\n')
			if o.NoEOL {
				sb.WriteString("\\ No newline at end of file\n")
			}
		}
		i = j + 1
	}
	return sb.String()
}

func rng(start, count int) string {
	if count == 1 {
		return fmt.Sprint(start)
	}
	return fmt.Sprintf("%d,%d", start, count)
}
