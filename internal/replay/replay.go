package replay

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/atg06/agentbisect/internal/model"
)

// PatchApplier applies a single-file patch text (e.g. Codex apply_patch) to orig.
type PatchApplier func(orig, patch string) (string, error)

// Options configures a Replayer.
type Options struct {
	RepoRoot   string // git repository (never written to)
	BaseRef    string // default "HEAD"
	Session    *model.Session
	TmpRoot    string // parent for the private work dir; default os.TempDir()
	ApplyPatch PatchApplier
}

// FileDelta is the reconstructed before/after content of one file in a step.
type FileDelta struct {
	Path          string
	Before, After *string // nil = file absent
}

const checkpointEvery = 8

type snapshot struct {
	files   map[string]*string // touched path -> content (nil = absent)
	unknown map[string]bool    // content could not be reconstructed
}

func (s snapshot) clone() snapshot {
	n := snapshot{files: make(map[string]*string, len(s.files)), unknown: make(map[string]bool, len(s.unknown))}
	for k, v := range s.files {
		n.files[k] = v
	}
	for k := range s.unknown {
		n.unknown[k] = true
	}
	return n
}

// Replayer holds a base snapshot and the computed per-step states.
type Replayer struct {
	mu      sync.Mutex
	opts    Options
	repo    string
	root    string // private work dir (owned; removed by Cleanup)
	baseDir string
	steps   []model.Step
	touched []string
	initial snapshot
	cps     map[int]snapshot
	drifts  []model.Drift
}

// patchOf returns the Codex apply_patch text of a change.
func patchOf(fc model.FileChange) string { return fc.Patch }

// patchSource returns the path named by the "*** Update File:" header of a
// Codex patch section that also has a "*** Move to:" line, else "".
func patchSource(patch string) string {
	src, moved := "", false
	for _, l := range strings.Split(patch, "\n") {
		l = strings.TrimRight(l, "\r")
		switch {
		case strings.HasPrefix(l, "*** Update File: ") && src == "":
			src = norm(strings.TrimSpace(strings.TrimPrefix(l, "*** Update File: ")))
		case strings.HasPrefix(l, "*** Move to: "):
			moved = true
		}
	}
	if !moved {
		return ""
	}
	return src
}

// New exports the base ref into a private temp dir and runs the full replay once.
func New(opts Options) (*Replayer, error) {
	if opts.Session == nil {
		return nil, errors.New("replay: Session is required")
	}
	if opts.RepoRoot == "" {
		return nil, errors.New("replay: RepoRoot is required")
	}
	repo, err := filepath.Abs(opts.RepoRoot)
	if err != nil {
		return nil, err
	}
	if opts.BaseRef == "" {
		opts.BaseRef = "HEAD"
	}
	parent := opts.TmpRoot
	if parent != "" {
		if err := os.MkdirAll(parent, 0o755); err != nil {
			return nil, err
		}
	}
	root, err := os.MkdirTemp(parent, "agentbisect-")
	if err != nil {
		return nil, err
	}
	r := &Replayer{opts: opts, repo: repo, root: root, baseDir: filepath.Join(root, "base"),
		steps: opts.Session.Steps, cps: map[int]snapshot{}}
	if err := gitArchive(repo, opts.BaseRef, r.baseDir); err != nil {
		os.RemoveAll(root)
		return nil, err
	}
	r.buildInitial()
	r.fullReplay()
	return r, nil
}

// TmpRoot is the private work directory (safe place for per-state dirs).
func (r *Replayer) TmpRoot() string { return r.root }

// Session returns the replayed session.
func (r *Replayer) Session() *model.Session { return r.opts.Session }

// NumSteps is the number of steps N (valid states are 0..N).
func (r *Replayer) NumSteps() int { return len(r.steps) }

// Cleanup removes only the Replayer's own private directory.
func (r *Replayer) Cleanup() {
	if r.root != "" && strings.HasPrefix(filepath.Base(r.root), "agentbisect-") {
		os.RemoveAll(r.root)
	}
}

func (r *Replayer) readBase(p string) *string {
	target, err := safeJoin(r.baseDir, p)
	if err != nil {
		return nil
	}
	fi, err := os.Lstat(target)
	if err != nil || !fi.Mode().IsRegular() {
		return nil
	}
	b, err := os.ReadFile(target)
	if err != nil {
		return nil
	}
	s := string(b)
	return &s
}

// buildInitial applies the pre-session overlay (SPEC): the first touch of a path
// defines its session-start content; Created means absent.
func (r *Replayer) buildInitial() {
	r.initial = snapshot{files: map[string]*string{}, unknown: map[string]bool{}}
	for _, st := range r.steps {
		for _, fc := range st.Changes {
			p := norm(fc.Path)
			if _, ok := r.initial.files[p]; ok {
				continue
			}
			r.touched = append(r.touched, p)
			switch {
			case fc.Created:
				r.initial.files[p] = nil
			case fc.Before != nil:
				r.initial.files[p] = fc.Before
			default:
				r.initial.files[p] = r.readBase(p)
			}
		}
	}
	sort.Strings(r.touched)
}

func (r *Replayer) fullReplay() {
	s := r.initial.clone()
	r.cps[0] = s.clone()
	for pos := 1; pos <= len(r.steps); pos++ {
		r.drifts = append(r.drifts, r.applyStep(&s, pos)...)
		if pos%checkpointEvery == 0 || pos == len(r.steps) {
			r.cps[pos] = s.clone()
		}
	}
}

func (r *Replayer) applyStep(s *snapshot, pos int) []model.Drift {
	var out []model.Drift
	for _, fc := range r.steps[pos-1].Changes {
		out = append(out, r.applyChange(s, pos, fc)...)
	}
	return out
}

func (r *Replayer) applyChange(s *snapshot, pos int, fc model.FileChange) []model.Drift {
	p := norm(fc.Path)
	var out []model.Drift
	drift := func(reason string) {
		out = append(out, model.Drift{Step: pos, Path: p, Reason: reason})
	}
	cur := s.files[p]
	if fc.Before != nil {
		if !s.unknown[p] && (cur == nil || *cur != *fc.Before) {
			drift("content differs from transcript (untracked change)")
		}
		s.files[p] = fc.Before
		delete(s.unknown, p)
		cur = fc.Before
	}
	patch := patchOf(fc)
	switch {
	case fc.Deleted:
		s.files[p] = nil
		delete(s.unknown, p)
	case fc.After != nil:
		s.files[p] = fc.After
		delete(s.unknown, p)
	case patch != "":
		// Move contract: the patch header names the source file; when it differs
		// from the destination, the original content comes from the source path.
		srcPath := p
		if src := patchSource(patch); src != "" && src != p {
			srcPath = src
		}
		if s.unknown[srcPath] {
			drift("cannot apply patch: file content unknown after earlier failure")
			s.unknown[p] = true
			break
		}
		if r.opts.ApplyPatch == nil {
			drift("cannot apply patch: no patch applier configured")
			s.unknown[p] = true
			break
		}
		orig := ""
		if srcPath != p {
			c, ok := s.files[srcPath]
			if !ok {
				c = r.readBase(srcPath)
			}
			if c == nil {
				drift("move source " + srcPath + " does not exist")
				s.unknown[p] = true
				break
			}
			orig = *c
		} else if cur != nil {
			orig = *cur
		}
		res, err := r.opts.ApplyPatch(orig, patch)
		if err != nil {
			drift("patch failed: " + err.Error())
			s.unknown[p] = true
			break
		}
		s.files[p] = &res
	case len(fc.Edits) > 0:
		if s.unknown[p] {
			drift("cannot apply edit: file content unknown after earlier failure")
			break
		}
		if cur == nil {
			drift("edit failed: file does not exist")
			s.unknown[p] = true
			break
		}
		content := *cur
		ok := true
		for _, e := range fc.Edits {
			if e.Old == "" || !strings.Contains(content, e.Old) {
				drift("edit failed: old string not found")
				ok = false
				break
			}
			if e.All {
				content = strings.ReplaceAll(content, e.Old, e.New)
			} else {
				content = strings.Replace(content, e.Old, e.New, 1)
			}
		}
		if !ok {
			s.unknown[p] = true
			break
		}
		s.files[p] = &content
	}
	return out
}

// snapshotAt returns a fresh copy of the state after i steps (caller holds lock).
func (r *Replayer) snapshotAt(i int) snapshot {
	best := 0
	for pos := range r.cps {
		if pos <= i && pos > best {
			best = pos
		}
	}
	s := r.cps[best].clone()
	for pos := best + 1; pos <= i; pos++ {
		r.applyStep(&s, pos)
	}
	return s
}

func (r *Replayer) checkIndex(i int) error {
	if i < 0 || i > len(r.steps) {
		return fmt.Errorf("replay: step %d out of range 0..%d", i, len(r.steps))
	}
	return nil
}

// StateAt returns the content of every touched path after step i (0..N; nil = absent)
// and the drifts detected up to and including step i.
func (r *Replayer) StateAt(i int) (map[string]*string, []model.Drift, error) {
	if err := r.checkIndex(i); err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.snapshotAt(i)
	var ds []model.Drift
	for _, d := range r.drifts {
		if d.Step <= i {
			ds = append(ds, d)
		}
	}
	return s.files, ds, nil
}

// Drifts returns every drift of the full replay.
func (r *Replayer) Drifts() []model.Drift {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]model.Drift(nil), r.drifts...)
}

// StepFiles returns the reconstructed before/after of each file step i (1..N) touches.
// Before is taken after re-sync with the transcript's Before when present.
func (r *Replayer) StepFiles(i int) ([]FileDelta, error) {
	if i < 1 || i > len(r.steps) {
		return nil, fmt.Errorf("replay: step %d out of range 1..%d", i, len(r.steps))
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.snapshotAt(i - 1)
	var order []string
	before := map[string]*string{}
	for _, fc := range r.steps[i-1].Changes {
		p := norm(fc.Path)
		if _, ok := before[p]; !ok {
			order = append(order, p)
			if fc.Before != nil {
				before[p] = fc.Before
			} else {
				before[p] = s.files[p]
			}
		}
		r.applyChange(&s, i, fc)
	}
	out := make([]FileDelta, 0, len(order))
	for _, p := range order {
		out = append(out, FileDelta{Path: p, Before: before[p], After: s.files[p]})
	}
	return out, nil
}

// AttributeDrift returns the 1-based number of the nearest opaque step before the
// drift's step, or 0 when there is none.
func (r *Replayer) AttributeDrift(d model.Drift) int {
	for pos := d.Step - 1; pos >= 1 && pos <= len(r.steps); pos-- {
		if r.steps[pos-1].IsOpaque() {
			return pos
		}
	}
	return 0
}

// Materialize writes a real copy of the base plus the state after step i into dir.
// dir must not exist or be empty, and must not be inside the user's repository.
func (r *Replayer) Materialize(i int, dir string) error {
	if dir == "" {
		return errors.New("replay: empty target dir")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if rel, err := filepath.Rel(r.repo, abs); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("replay: refusing to materialize inside the user repository (%s)", abs)
	}
	files, _, err := r.StateAt(i)
	if err != nil {
		return err
	}
	if err := copyTree(r.baseDir, abs); err != nil {
		return err
	}
	for _, p := range r.touched {
		c := files[p]
		if c == nil {
			err = removeFile(abs, p)
		} else {
			err = writeFile(abs, p, *c, 0)
		}
		if err != nil {
			return fmt.Errorf("replay: materialize %s: %w", p, err)
		}
	}
	return nil
}
