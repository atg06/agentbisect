package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/atg06/agentbisect/internal/adapters/generic"
	"github.com/atg06/agentbisect/internal/applypatch"
	"github.com/atg06/agentbisect/internal/replay"
	"github.com/atg06/agentbisect/internal/report"
	"github.com/atg06/agentbisect/internal/session"
)

const usageTimeline = `usage: agentbisect timeline [--session X] [--base REF] [--json]

Lists every step of a session: time, tool, +/- line counts and the files it
touched. Shell (Bash) steps are shown as opaque. Steps whose input did not match
the transcript (an untracked change happened) are flagged as drift.

--session X is a session ID prefix, a path to a session file or "latest"
(default: newest session of this repository, any agent).
`

const usageShow = `usage: agentbisect show <step> [--session X] [--base REF] [--json]

Shows one step in full: the reconstructed diff, the prompt you had given, the
agent's reasoning right before the tool call, and any drift.
`

const usageReport = `usage: agentbisect report --html out.html [--session X] [--base REF]

Writes a self-contained HTML timeline of a session (no bisect needed). Use
"agentbisect bisect --html out.html" to include the bisect result.
`

const usageExport = `usage: agentbisect export --out file.jsonl [--session X]

Converts a session to agentbisect's own JSONL interchange format (docs/FORMAT.md),
with paths rebased to the repository root. The file can be fed back with
--session file.jsonl, shared, or produced by other tools. "--out -" writes to stdout.
`

// replayed is a session with a built replayer.
type replayed struct {
	*loaded
	rp      *replay.Replayer
	base    string // display name
	baseWhy string
}

func (e *env) openReplay(session, baseFlag string, announce bool) (*replayed, error) {
	l, err := e.findSession(session)
	if err != nil {
		return nil, err
	}
	ref, disp, why := chooseBase(l, baseFlag)
	if announce {
		fmt.Fprintf(e.stderr, "base: %s (%s)\n", disp, why)
	}
	rp, err := replay.New(replay.Options{RepoRoot: l.repo, BaseRef: ref, Session: l.s, ApplyPatch: applypatch.ApplyFileOp})
	if err != nil {
		return nil, fmt.Errorf("cannot export base %s: %v", disp, err)
	}
	return &replayed{loaded: l, rp: rp, base: disp, baseWhy: why}, nil
}

func cmdTimeline(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	base := fs.String("base", "", "git ref the session started from (default: session commit, else HEAD)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return e.usageErr("agentbisect timeline: unexpected argument %q", pos[0])
	}
	r, err := e.openReplay(*sess, *base, false)
	if err != nil {
		return e.errf("%v", err)
	}
	defer r.rp.Cleanup()
	rep, err := session.BuildReport(r.s, r.rp)
	if err != nil {
		return e.errf("%v", err)
	}
	if e.json {
		if err := report.JSON(e.stdout, rep); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	report.TimelineTable(e.stdout, rep, e.color())
	return exitOK
}

func cmdShow(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	base := fs.String("base", "", "git ref the session started from (default: session commit, else HEAD)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return e.usageErr("agentbisect show: exactly one <step> number is required")
	}
	n, err := strconv.Atoi(pos[0])
	if err != nil || n < 1 {
		return e.usageErr("agentbisect show: step must be a positive number, got %q", pos[0])
	}
	r, err := e.openReplay(*sess, *base, false)
	if err != nil {
		return e.errf("%v", err)
	}
	defer r.rp.Cleanup()
	rep, err := session.BuildReport(r.s, r.rp)
	if err != nil {
		return e.errf("%v", err)
	}
	if n > len(rep.Steps) {
		return e.errf("step %d does not exist: the session has %d steps", n, len(rep.Steps))
	}
	st := rep.Steps[n-1]
	if e.json {
		one := rep
		one.Steps = rep.Steps[n-1 : n]
		if err := report.JSON(e.stdout, one); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	printStep(e.stdout, painter{e.color()}, rep, st)
	return exitOK
}

func printStep(w io.Writer, p painter, rep report.Report, st report.StepView) {
	tool := st.Tool
	if st.Op != "" {
		tool += " (" + st.Op + ")"
	}
	head := fmt.Sprintf("Step #%d of %d  %s", st.Index, rep.Session.StepCount, tool)
	if !st.Time.IsZero() {
		head += "  " + report.FormatTime(st.Time)
	}
	fmt.Fprintln(w, p.bold(head))
	fmt.Fprintln(w, p.dim(strings.Repeat("─", 60)))
	if st.Command != "" {
		fmt.Fprintf(w, "  %s $ %s\n", p.dim("command"), oneLine(st.Command))
	}
	for _, f := range st.Files {
		flag := ""
		if f.Created {
			flag = " " + p.green("(new)")
		} else if f.Deleted {
			flag = " " + p.red("(deleted)")
		}
		fmt.Fprintf(w, "  %s  %s %s%s\n", f.Path, p.green(fmt.Sprintf("+%d", f.Added)), p.red(fmt.Sprintf("-%d", f.Removed)), flag)
	}
	for _, d := range st.Drift {
		fmt.Fprintf(w, "  %s %s\n", p.yellow("drift"), d)
	}
	if st.Prompt != "" {
		fmt.Fprintf(w, "\n  %s\n", p.dim("your prompt"))
		for _, l := range strings.Split(strings.TrimSpace(st.Prompt), "\n") {
			fmt.Fprintf(w, "    %s %s\n", p.dim("›"), l)
		}
	}
	if st.Reasoning != "" {
		fmt.Fprintf(w, "\n  %s\n", p.dim("agent's reasoning"))
		for _, l := range strings.Split(strings.TrimSpace(st.Reasoning), "\n") {
			fmt.Fprintf(w, "    %s %s\n", p.cyan("│"), l)
		}
	}
	for _, f := range st.Files {
		if f.Diff == "" {
			continue
		}
		fmt.Fprintln(w)
		for _, l := range strings.Split(strings.TrimRight(f.Diff, "\n"), "\n") {
			switch {
			case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
				l = p.bold(l)
			case strings.HasPrefix(l, "@@"):
				l = p.cyan(l)
			case strings.HasPrefix(l, "+"):
				l = p.green(l)
			case strings.HasPrefix(l, "-"):
				l = p.red(l)
			}
			fmt.Fprintf(w, "  %s\n", l)
		}
	}
	if st.Op == "opaque" && len(st.Files) == 0 {
		fmt.Fprintf(w, "\n  %s\n", p.dim("opaque step: agentbisect does not re-run shell commands, so its file effects are unknown"))
	}
}

func cmdReport(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	base := fs.String("base", "", "git ref the session started from (default: session commit, else HEAD)")
	html := fs.String("html", "", "output HTML file (required)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) > 0 || *html == "" {
		return e.usageErr("agentbisect report: --html <file> is required")
	}
	r, err := e.openReplay(*sess, *base, false)
	if err != nil {
		return e.errf("%v", err)
	}
	defer r.rp.Cleanup()
	rep, err := session.BuildReport(r.s, r.rp)
	if err != nil {
		return e.errf("%v", err)
	}
	if err := writeHTML(*html, rep); err != nil {
		return e.errf("%v", err)
	}
	fmt.Fprintf(e.stdout, "wrote %s (%d steps)\n", *html, len(rep.Steps))
	return exitOK
}

func writeHTML(path string, rep report.Report) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := report.HTML(f, rep); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func cmdExport(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	out := fs.String("out", "", "output file (required, - for stdout)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) > 0 || *out == "" {
		return e.usageErr("agentbisect export: --out <file.jsonl> is required")
	}
	l, err := e.findSession(*sess)
	if err != nil {
		return e.errf("%v", err)
	}
	if *out == "-" {
		if err := generic.Write(e.stdout, l.s); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return e.errf("%v", err)
	}
	f, err := os.Create(*out)
	if err != nil {
		return e.errf("%v", err)
	}
	if err := generic.Write(f, l.s); err != nil {
		f.Close()
		return e.errf("%v", err)
	}
	if err := f.Close(); err != nil {
		return e.errf("%v", err)
	}
	fmt.Fprintf(e.stdout, "exported %d steps to %s\n", len(l.s.Steps), *out)
	return exitOK
}
