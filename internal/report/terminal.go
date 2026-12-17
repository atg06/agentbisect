package report

import (
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

type painter struct{ on bool }

func (p painter) c(code, s string) string {
	if !p.on || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}
func (p painter) red(s string) string     { return p.c("31", s) }
func (p painter) green(s string) string   { return p.c("32", s) }
func (p painter) yellow(s string) string  { return p.c("33", s) }
func (p painter) cyan(s string) string    { return p.c("36", s) }
func (p painter) bold(s string) string    { return p.c("1", s) }
func (p painter) dim(s string) string     { return p.c("2", s) }
func (p painter) boldRed(s string) string { return p.c("1;31", s) }

func pad(s string, n int) string {
	if d := n - utf8.RuneCountInString(s); d > 0 {
		return s + strings.Repeat(" ", d)
	}
	return s
}

func padLeft(s string, n int) string {
	if d := n - utf8.RuneCountInString(s); d > 0 {
		return strings.Repeat(" ", d) + s
	}
	return s
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func fmtDur(d time.Duration) string {
	switch {
	case d <= 0:
		return "0s"
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}

const maxDiffLines = 80

// Terminal renders a bisect result card (when r.Bisect has a culprit) or the
// timeline table otherwise.
func Terminal(w io.Writer, r Report, color bool) {
	p := painter{color}
	b := r.Bisect
	if b == nil || b.Culprit == 0 {
		if b != nil {
			note := b.Note
			if note == "" {
				note = "no culprit found"
			}
			fmt.Fprintf(w, "%s %s\n\n", p.yellow("!"), note)
		}
		TimelineTable(w, r, color)
		if b != nil {
			bisectFooter(w, p, b)
		}
		return
	}
	st, ok := r.step(b.Culprit)
	if !ok {
		fmt.Fprintf(w, "%s Step #%d broke `%s`\n", p.boldRed("✗"), b.Culprit, b.TestCmd)
		bisectFooter(w, p, b)
		return
	}
	fmt.Fprintf(w, "%s %s\n", p.boldRed("✗"), p.bold(fmt.Sprintf("Step #%d broke `%s`", st.Index, b.TestCmd)))
	fmt.Fprintln(w, p.dim(strings.Repeat("─", 60)))
	kv := func(k, v string) { fmt.Fprintf(w, "  %s %s\n", p.dim(pad(k, 8)), v) }
	tool := st.Tool
	if st.Op != "" {
		tool += " (" + st.Op + ")"
	}
	kv("tool", tool)
	if !st.Time.IsZero() {
		kv("time", FormatTime(st.Time))
	}
	if st.Command != "" {
		kv("command", "$ "+oneLine(st.Command))
	}
	if len(st.Files) > 0 {
		fmt.Fprintf(w, "  %s\n", p.dim("files"))
		for _, f := range st.Files {
			fmt.Fprintf(w, "    %s  %s %s%s\n", f.Path, p.green(fmt.Sprintf("+%d", f.Added)), p.red(fmt.Sprintf("-%d", f.Removed)), fileFlag(p, f))
		}
	}
	for _, d := range st.Drift {
		fmt.Fprintf(w, "  %s %s\n", p.yellow("drift"), d)
	}
	if st.Reasoning != "" {
		fmt.Fprintf(w, "\n  %s\n", p.dim("agent's reasoning"))
		for _, l := range strings.Split(strings.TrimSpace(st.Reasoning), "\n") {
			fmt.Fprintf(w, "    %s %s\n", p.cyan("│"), l)
		}
	}
	if st.Prompt != "" {
		fmt.Fprintf(w, "\n  %s\n", p.dim("your prompt"))
		for _, l := range strings.Split(strings.TrimSpace(st.Prompt), "\n") {
			fmt.Fprintf(w, "    %s %s\n", p.dim("›"), l)
		}
	}
	for _, f := range st.Files {
		if f.Diff == "" {
			continue
		}
		fmt.Fprintln(w)
		lines := strings.Split(strings.TrimRight(f.Diff, "\n"), "\n")
		for i, l := range lines {
			if i >= maxDiffLines {
				fmt.Fprintf(w, "  %s\n", p.dim(fmt.Sprintf("… %d more lines", len(lines)-i)))
				break
			}
			fmt.Fprintf(w, "  %s\n", colorDiffLine(p, l))
		}
	}
	fmt.Fprintln(w)
	bisectFooter(w, p, b)
}

func fileFlag(p painter, f FileView) string {
	switch {
	case f.Created:
		return " " + p.green("(new)")
	case f.Deleted:
		return " " + p.red("(deleted)")
	}
	return ""
}

func bisectFooter(w io.Writer, p painter, b *BisectView) {
	tests := 0
	for _, r := range b.Runs {
		n := r.Attempts
		if n < 1 {
			n = 1
		}
		tests += n
	}
	flaky := 0
	for _, r := range b.Runs {
		if r.Flaky {
			flaky++
		}
	}
	line := fmt.Sprintf("%d test runs in %s", tests, fmtDur(b.Total))
	if b.Base != "" {
		line += ", base " + b.Base
	}
	if flaky > 0 {
		line += fmt.Sprintf(", %d flaky", flaky)
	}
	fmt.Fprintln(w, p.dim(line))
	if b.Note != "" && b.Culprit != 0 {
		fmt.Fprintf(w, "%s %s\n", p.yellow("note:"), b.Note)
	}
}

func colorDiffLine(p painter, l string) string {
	switch {
	case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
		return p.bold(l)
	case strings.HasPrefix(l, "@@"):
		return p.cyan(l)
	case strings.HasPrefix(l, "+"):
		return p.green(l)
	case strings.HasPrefix(l, "-"):
		return p.red(l)
	}
	return l
}

// TimelineTable renders the step list as a table.
func TimelineTable(w io.Writer, r Report, color bool) {
	p := painter{color}
	s := r.Session
	head := fmt.Sprintf("%s session %s", s.Agent, s.ID)
	if s.Branch != "" {
		head += " on " + s.Branch
	}
	fmt.Fprintf(w, "%s  %s\n", p.bold(head), p.dim(fmt.Sprintf("%d steps", s.StepCount)))
	if s.CWD != "" {
		fmt.Fprintf(w, "%s\n", p.dim(s.CWD))
	}
	for _, wn := range s.Warnings {
		fmt.Fprintf(w, "%s %s\n", p.yellow("warning:"), wn)
	}
	fmt.Fprintln(w)
	culprit := 0
	status := map[int]RunView{}
	if r.Bisect != nil {
		culprit = r.Bisect.Culprit
		for _, ru := range r.Bisect.Runs {
			status[ru.Step] = ru
		}
	}
	fmt.Fprintf(w, "%s  %s  %s  %s  %s  %s\n", p.dim(padLeft("#", 4)), p.dim(pad("time", 22)), p.dim(pad("tool", 10)), p.dim(padLeft("+/-", 9)), p.dim(pad("test", 4)), p.dim("what"))
	for _, st := range r.Steps {
		tm := "-"
		if !st.Time.IsZero() {
			tm = FormatTime(st.Time)
		}
		pm := padLeft(fmt.Sprintf("+%d/-%d", st.added(), st.removed()), 9)
		if st.opaque() {
			pm = padLeft("·", 9)
		}
		mark := "    "
		if ru, ok := status[st.Index]; ok {
			if ru.Pass {
				mark = pad("✓", 4)
				mark = p.green(mark)
			} else {
				mark = p.red(pad("✗", 4))
			}
		}
		var what string
		if st.opaque() {
			what = "$ " + oneLine(st.Command)
		} else {
			var ps []string
			for _, f := range st.Files {
				ps = append(ps, f.Path)
			}
			what = strings.Join(ps, ", ")
		}
		if len(st.Drift) > 0 {
			what += " " + p.yellow("⚠ drift")
		}
		line := fmt.Sprintf("%s  %s  %s  %s  %s  %s", padLeft(fmt.Sprint(st.Index), 4), pad(tm, 22), pad(clip(st.Tool, 10), 10), pm, mark, clip2(what, 60))
		if st.Index == culprit {
			line = p.boldRed(line) + p.boldRed("  ◀ culprit")
		}
		fmt.Fprintln(w, line)
	}
}

// clip2 clips plain text only if it contains no ANSI escapes.
func clip2(s string, n int) string {
	if strings.Contains(s, "\x1b[") {
		return s
	}
	return clip(s, n)
}
