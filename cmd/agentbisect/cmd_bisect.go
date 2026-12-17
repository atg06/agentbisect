package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/atg06/agentbisect/internal/bisect"
	"github.com/atg06/agentbisect/internal/report"
	"github.com/atg06/agentbisect/internal/session"
)

const usageBisect = `usage: agentbisect bisect --test CMD [flags]

Replays the agent session step by step in throwaway directories (your working
tree is never touched), runs CMD at each probed state and binary-searches for
the first step after which it fails. CMD passes when it exits with status 0.

  agentbisect bisect --test "go test ./..."
  agentbisect bisect --test "npm test" --setup "npm ci" --timeout 5m
  agentbisect bisect --test "pytest -x" --retries 3 --html bisect.html

The base is the commit recorded by the session when it exists in this
repository, otherwise HEAD (override with --base). The test must pass on the
base state and fail on the final state. Exit codes: 0 culprit found, 3 nothing
to bisect (test already fails at base / still passes at the end), 1 error,
130 interrupted. Progress goes to stderr; the result card to stdout.
`

func cmdBisect(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	test := fs.String("test", "", "test command run in each state; exit 0 = pass (required)")
	setup := fs.String("setup", "", "command run once in each materialized state before the test (e.g. \"npm ci\")")
	base := fs.String("base", "", "git ref the session started from (default: session commit, else HEAD)")
	timeout := fs.Duration("timeout", 10*time.Minute, "timeout per test attempt (0 = none)")
	retries := fs.Int("retries", 1, "attempts per state, majority vote (flaky guard)")
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	html := fs.String("html", "", "also write a self-contained HTML report to this file")
	keep := fs.Bool("keep", false, "keep the temporary work directory")
	verbose := fs.Bool("verbose", false, "stream the test command output to stderr")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return e.usageErr("agentbisect bisect: unexpected argument %q (quote the test command: --test \"...\")", pos[0])
	}
	if strings.TrimSpace(*test) == "" {
		return e.usageErr("agentbisect bisect: --test <command> is required")
	}
	if *retries < 1 {
		*retries = 1
	}
	r, err := e.openReplay(*sess, *base, true)
	if err != nil {
		return e.errf("%v", err)
	}
	if *keep {
		fmt.Fprintf(e.stderr, "keeping work directory: %s\n", r.rp.TmpRoot())
	} else {
		defer r.rp.Cleanup()
	}
	total := len(r.s.Steps)
	fmt.Fprintf(e.stderr, "session: %s %s, %d steps\n", r.s.Agent, r.s.ID, total)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pr := &progress{w: e.stderr, total: total, p: painter{e.errColor()}, verbose: *verbose}
	var logw io.Writer = pr
	if *verbose {
		logw = io.MultiWriter(pr, e.stderr)
	}
	res, err := bisect.Run(ctx, bisect.Options{
		Replayer: r.rp, Test: *test, Setup: *setup, Timeout: *timeout, Retries: *retries,
		Log: logw, OnProbe: pr.done,
	})
	pr.finish()
	if err != nil {
		return e.bisectError(ctx, res, err, r.base)
	}
	note := ""
	if res.PrecedingOpaque > 0 {
		note = fmt.Sprintf("the file(s) of step #%d differed from the transcript before it ran (an untracked change happened); this may involve the shell step #%d", res.Culprit, res.PrecedingOpaque)
	}
	rep, err := session.BuildReport(r.s, r.rp)
	if err != nil {
		return e.errf("%v", err)
	}
	rep.Bisect = session.BisectView(res, *test, r.base, note)
	if *html != "" {
		if err := writeHTML(*html, rep); err != nil {
			return e.errf("%v", err)
		}
		fmt.Fprintf(e.stderr, "wrote %s\n", *html)
	}
	if e.json {
		if err := report.JSON(e.stdout, rep); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	report.Terminal(e.stdout, rep, e.color())
	fmt.Fprintf(e.stdout, "\n%s\n", painter{e.color()}.dim(fmt.Sprintf("undo just this step:  agentbisect revert-step %d --apply", res.Culprit)))
	return exitOK
}

func (e *env) bisectError(ctx context.Context, res *bisect.Result, err error, base string) int {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) {
		e.jsonOnly("interrupted", "interrupted, temporary directories cleaned up")
		fmt.Fprintln(e.stderr, "agentbisect: interrupted, temporary directories cleaned up")
		return exitInterrupted
	}
	tail := ""
	if res != nil && len(res.Runs) > 0 {
		tail = lastLines(res.Runs[len(res.Runs)-1].OutputTail, 12)
	}
	switch {
	case errors.Is(err, bisect.ErrBaseFails):
		code := "base_fails"
		e.jsonOnly(code, fmt.Sprintf("the test already fails on the base state (before any agent edit, base %s)", base))
		fmt.Fprintf(e.stderr, "agentbisect: the test already fails on the base state (before any agent edit, base %s).\n", base)
		fmt.Fprintln(e.stderr, "  There is nothing to bisect: the test must pass before the agent's first edit.")
		fmt.Fprintln(e.stderr, "  Check the --test command (and --setup), or pass a --base where the test passes.")
		printTail(e.stderr, tail)
		return exitNoCulprit
	case errors.Is(err, bisect.ErrHeadPasses):
		e.jsonOnly("head_passes", "the test passes on the final state, so no step broke it")
		fmt.Fprintln(e.stderr, "agentbisect: the test passes on the final state, so no step broke it.")
		fmt.Fprintln(e.stderr, "  Maybe the agent fixed it later, the failure comes from a shell step agentbisect cannot")
		fmt.Fprintln(e.stderr, "  replay, or the test is not sensitive to the change. Try a different --test or --session.")
		printTail(e.stderr, tail)
		return exitNoCulprit
	case errors.Is(err, bisect.ErrNoChanges):
		e.jsonOnly("no_changes", "the session has no file-changing steps, nothing to bisect")
		fmt.Fprintln(e.stderr, "agentbisect: the session has no file-changing steps, nothing to bisect.")
		return exitNoCulprit
	}
	return e.errf("%v", err)
}

func lastLines(s string, n int) string {
	ls := strings.Split(strings.TrimRight(s, "\r\n"), "\n")
	if len(ls) > n {
		ls = ls[len(ls)-n:]
	}
	return strings.Join(ls, "\n")
}

func printTail(w io.Writer, tail string) {
	if strings.TrimSpace(tail) == "" {
		return
	}
	fmt.Fprintln(w, "  last output of the test:")
	for _, l := range strings.Split(tail, "\n") {
		fmt.Fprintf(w, "    | %s\n", l)
	}
}

// progress turns bisect's log stream into short progress lines on stderr:
// "testing step 23/80 ... ok". It swallows the test command's own output
// (unless --verbose, where it is passed through separately).
type progress struct {
	mu      sync.Mutex
	w       io.Writer
	total   int
	p       painter
	verbose bool
	open    bool
}

var (
	attemptRe = regexp.MustCompile(`^\[state (\d+)\] test attempt (\d+)/(\d+)\n$`)
	setupRe   = regexp.MustCompile(`^\[state (\d+)\] setup: (.*)\n$`)
)

func (p *progress) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if m := attemptRe.FindSubmatch(b); m != nil {
		if p.verbose {
			return len(b), nil
		}
		step, attempt := string(m[1]), string(m[2])
		if attempt == "1" {
			if step == "0" {
				fmt.Fprint(p.w, "testing base state (step 0) … ")
			} else {
				fmt.Fprintf(p.w, "testing step %s/%d … ", step, p.total)
			}
			p.open = true
		} else if p.open {
			fmt.Fprintf(p.w, "retry %s/%s … ", attempt, m[3])
		}
		return len(b), nil
	}
	if m := setupRe.FindSubmatch(b); m != nil && !p.verbose {
		p.endLine()
		fmt.Fprintf(p.w, "setup (step %s): %s\n", m[1], strings.TrimSpace(string(m[2])))
	}
	return len(b), nil
}

func (p *progress) endLine() {
	if p.open {
		fmt.Fprintln(p.w)
		p.open = false
	}
}

func (p *progress) done(r bisect.StateRun) {
	p.mu.Lock()
	defer p.mu.Unlock()
	mark := p.p.green("✓")
	if !r.Pass {
		mark = p.p.red("✗")
	}
	extra := p.p.dim(" " + fmtDur(r.Duration))
	if r.Flaky {
		extra += " " + p.p.yellow("flaky")
	}
	if r.TimedOut {
		extra += " " + p.p.yellow("timeout")
	}
	if !p.open {
		fmt.Fprintf(p.w, "step %d: ", r.Step)
	}
	fmt.Fprintf(p.w, "%s%s\n", mark, extra)
	p.open = false
}

func (p *progress) finish() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.endLine()
}

func fmtDur(d time.Duration) string {
	switch {
	case d < time.Second:
		return fmt.Sprintf("%dms", d.Milliseconds())
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return d.Round(time.Second).String()
}
