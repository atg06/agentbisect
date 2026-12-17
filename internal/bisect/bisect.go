package bisect

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/atg06/agentbisect/internal/replay"
)

// Typed errors returned (wrapped) by Run.
var (
	ErrBaseFails  = errors.New("test fails on the base state (step 0)")
	ErrHeadPasses = errors.New("test passes on the final state")
	ErrNoChanges  = errors.New("session has no file-changing steps")
)

const tailMax = 4096

// Options configures Run.
type Options struct {
	Replayer *replay.Replayer
	Test     string
	Setup    string
	Timeout  time.Duration // per attempt; 0 = none
	Retries  int           // attempts per state (min 1), majority vote
	Log      io.Writer
	Env      []string // extra KEY=VALUE entries
	// OnProbe, when set, is called after the verdict of each probed state.
	OnProbe func(StateRun)
}

// StateRun records the verdict for one probed state.
type StateRun struct {
	Step       int
	Pass       bool
	Flaky      bool
	Attempts   int
	Duration   time.Duration
	OutputTail string // last 4KB of the last attempt
	TimedOut   bool
}

// Result is the outcome of a bisect.
type Result struct {
	Culprit         int // 1-based step: first state where the test fails
	Runs            []StateRun
	Total           int // number of steps in the session
	PrecedingOpaque int // opaque step that likely caused drift at the culprit, else 0
	TestRuns        int // total test command executions
	Elapsed         time.Duration
}

type tailBuf struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tailBuf) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > tailMax {
		t.buf = append([]byte(nil), t.buf[len(t.buf)-tailMax:]...)
	}
	return len(p), nil
}

func (t *tailBuf) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.buf)
}

type runner struct {
	o      Options
	ctx    context.Context
	ready  map[int]bool
	cache  map[int]StateRun
	result *Result
}

func (r *runner) logf(format string, a ...any) {
	if r.o.Log != nil {
		fmt.Fprintf(r.o.Log, format+"\n", a...)
	}
}

// execute runs one shell command in dir; non-zero exit is (pass=false, nil error).
func (r *runner) execute(dir, line string) (pass, timedOut bool, tail string, err error) {
	cmd := shellCmd(line)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), r.o.Env...)
	tb := &tailBuf{}
	var w io.Writer = tb
	if r.o.Log != nil {
		w = io.MultiWriter(tb, r.o.Log)
	}
	cmd.Stdout, cmd.Stderr = w, w
	cmd.WaitDelay = 2 * time.Second
	setProcAttr(cmd)
	if err := cmd.Start(); err != nil {
		return false, false, "", fmt.Errorf("starting command: %w", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var timer <-chan time.Time
	if r.o.Timeout > 0 {
		t := time.NewTimer(r.o.Timeout)
		defer t.Stop()
		timer = t.C
	}
	var werr error
	select {
	case werr = <-done:
	case <-timer:
		timedOut = true
		killTree(cmd)
		werr = <-done
	case <-r.ctx.Done():
		killTree(cmd)
		<-done
		return false, false, tb.String(), r.ctx.Err()
	}
	tail = tb.String()
	if timedOut {
		return false, true, tail, nil
	}
	if werr == nil || errors.Is(werr, exec.ErrWaitDelay) {
		return true, false, tail, nil
	}
	var ee *exec.ExitError
	if errors.As(werr, &ee) {
		return false, false, tail, nil
	}
	return false, false, tail, werr
}

func (r *runner) prepare(step int) (string, error) {
	dir := filepath.Join(r.o.Replayer.TmpRoot(), fmt.Sprintf("state-%d", step))
	if r.ready[step] {
		return dir, nil
	}
	if err := r.o.Replayer.Materialize(step, dir); err != nil {
		return "", err
	}
	if r.o.Setup != "" {
		r.logf("[state %d] setup: %s", step, r.o.Setup)
		ok, to, tail, err := r.execute(dir, r.o.Setup)
		if err != nil {
			return "", err
		}
		if !ok {
			why := "failed"
			if to {
				why = "timed out"
			}
			return "", fmt.Errorf("setup %s at state %d:\n%s", why, step, tail)
		}
	}
	r.ready[step] = true
	return dir, nil
}

// probe returns the (cached) verdict for state step, using majority vote.
func (r *runner) probe(step int) (StateRun, error) {
	if c, ok := r.cache[step]; ok {
		return c, nil
	}
	dir, err := r.prepare(step)
	if err != nil {
		return StateRun{}, err
	}
	n := r.o.Retries
	if n < 1 {
		n = 1
	}
	need := n/2 + 1
	run := StateRun{Step: step}
	var passes, fails int
	start := time.Now()
	for a := 1; a <= n; a++ {
		if err := r.ctx.Err(); err != nil {
			return StateRun{}, err
		}
		r.logf("[state %d] test attempt %d/%d", step, a, n)
		ok, to, tail, err := r.execute(dir, r.o.Test)
		if err != nil {
			return StateRun{}, err
		}
		r.result.TestRuns++
		run.Attempts++
		run.OutputTail, run.TimedOut = tail, to
		if ok {
			passes++
		} else {
			fails++
		}
		if passes >= need || fails > n-need {
			break
		}
	}
	run.Pass = passes >= need
	run.Flaky = passes > 0 && fails > 0
	run.Duration = time.Since(start)
	r.cache[step] = run
	r.result.Runs = append(r.result.Runs, run)
	if r.o.OnProbe != nil {
		r.o.OnProbe(run)
	}
	return run, nil
}

// Run bisects the session for the first failing state.
func Run(ctx context.Context, o Options) (*Result, error) {
	if o.Replayer == nil {
		return nil, errors.New("bisect: Replayer is required")
	}
	if o.Test == "" {
		return nil, errors.New("bisect: Test command is required")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	start := time.Now()
	sess := o.Replayer.Session()
	res := &Result{Total: len(sess.Steps)}
	// Candidate states: 0 and every step that changes files.
	cands := []int{0}
	for i, st := range sess.Steps {
		if !st.IsOpaque() && len(st.Changes) > 0 {
			cands = append(cands, i+1)
		}
	}
	if len(cands) < 2 {
		return nil, ErrNoChanges
	}
	r := &runner{o: o, ctx: ctx, ready: map[int]bool{}, cache: map[int]StateRun{}, result: res}

	base, err := r.probe(cands[0])
	if err != nil {
		return res, err
	}
	if !base.Pass {
		return res, fmt.Errorf("%w: nothing to bisect — the test must pass before the agent's first edit (check the test command or --base)\n%s", ErrBaseFails, base.OutputTail)
	}
	hi := len(cands) - 1
	head, err := r.probe(cands[hi])
	if err != nil {
		return res, err
	}
	if head.Pass {
		return res, fmt.Errorf("%w (step %d): the test does not fail after the agent's last edit, so there is no culprit — maybe it was fixed or the test is not sensitive to the change", ErrHeadPasses, cands[hi])
	}
	lo := 0
	for hi-lo > 1 {
		mid := (lo + hi) / 2
		run, err := r.probe(cands[mid])
		if err != nil {
			return res, err
		}
		if run.Pass {
			lo = mid
		} else {
			hi = mid
		}
	}
	res.Culprit = cands[hi]
	_, drifts, err := o.Replayer.StateAt(res.Culprit)
	if err == nil {
		for _, d := range drifts {
			if d.Step == res.Culprit {
				if k := o.Replayer.AttributeDrift(d); k > 0 {
					res.PrecedingOpaque = k
					break
				}
			}
		}
	}
	res.Elapsed = time.Since(start)
	return res, nil
}
