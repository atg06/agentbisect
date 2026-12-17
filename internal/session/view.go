package session

import (
	"fmt"
	"strings"

	"github.com/atg06/agentbisect/internal/bisect"
	"github.com/atg06/agentbisect/internal/model"
	"github.com/atg06/agentbisect/internal/replay"
	"github.com/atg06/agentbisect/internal/report"
	"github.com/atg06/agentbisect/internal/textdiff"
)

const diffContext = 3

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// FileViews converts reconstructed file deltas into report file views.
func FileViews(deltas []replay.FileDelta) []report.FileView {
	var out []report.FileView
	for _, d := range deltas {
		b, a := deref(d.Before), deref(d.After)
		if d.Before != nil && d.After != nil && b == a {
			continue
		}
		add, rem := textdiff.Stats(b, a)
		out = append(out, report.FileView{
			Path: d.Path, Added: add, Removed: rem,
			Diff:    textdiff.Unified(b, a, d.Path, d.Path, diffContext),
			Created: d.Before == nil && d.After != nil,
			Deleted: d.Before != nil && d.After == nil,
		})
	}
	return out
}

// BuildReport converts a replayed session into a report (without bisect data).
func BuildReport(s *model.Session, rp *replay.Replayer) (report.Report, error) {
	rep := report.Report{Session: report.SessionView{
		ID: s.ID, Agent: s.Agent, CWD: s.CWD, Branch: s.GitBranch, Started: s.Started,
		StepCount: len(s.Steps), Warnings: s.Warnings,
	}}
	drifts := map[int][]string{}
	for _, d := range rp.Drifts() {
		msg := d.Path + ": " + d.Reason
		if k := rp.AttributeDrift(d); k > 0 {
			msg += fmt.Sprintf(" (may involve Bash step #%d)", k)
		}
		drifts[d.Step] = append(drifts[d.Step], msg)
	}
	for i, st := range s.Steps {
		sv := report.StepView{
			Index: i + 1, Time: st.Time, Tool: st.Tool, Op: string(st.Op),
			Prompt: st.Prompt, Reasoning: st.Reasoning, Command: st.Command, Drift: drifts[i+1],
		}
		if !st.IsOpaque() && len(st.Changes) > 0 {
			deltas, err := rp.StepFiles(i + 1)
			if err != nil {
				return rep, err
			}
			sv.Files = FileViews(deltas)
		}
		rep.Steps = append(rep.Steps, sv)
	}
	return rep, nil
}

// BisectView converts a bisect result into its report view.
func BisectView(res *bisect.Result, test, base, note string) *report.BisectView {
	bv := &report.BisectView{Culprit: res.Culprit, TestCmd: test, Base: base, Total: res.Elapsed, Note: note}
	for _, r := range res.Runs {
		bv.Runs = append(bv.Runs, report.RunView{Step: r.Step, Pass: r.Pass, Flaky: r.Flaky,
			Attempts: r.Attempts, Duration: r.Duration, OutputTail: r.OutputTail})
	}
	return bv
}

// RevertPatch returns a git-apply compatible patch that undoes step i (1-based)
// of the replayed session. It fails for opaque steps and steps without changes.
func RevertPatch(s *model.Session, rp *replay.Replayer, i int) (string, error) {
	if i < 1 || i > len(s.Steps) {
		return "", fmt.Errorf("step %d out of range 1..%d", i, len(s.Steps))
	}
	st := s.Steps[i-1]
	if st.IsOpaque() {
		return "", fmt.Errorf("step %d is an opaque %s step (%s): agentbisect cannot know what it changed, so it cannot be reverted",
			i, st.Tool, oneLine(st.Command))
	}
	deltas, err := rp.StepFiles(i)
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	for _, d := range deltas {
		// Reverse direction: after -> before.
		sb.WriteString(reverseFilePatch(d))
	}
	if sb.Len() == 0 {
		return "", fmt.Errorf("step %d changes nothing, nothing to revert", i)
	}
	return sb.String(), nil
}

// reverseFilePatch renders the patch that turns d.After back into d.Before.
// textdiff treats empty content as "file absent", so the cases where an empty
// file really exists (or must be left behind) get explicit git headers. OZ-008.
func reverseFilePatch(d replay.FileDelta) string {
	from, to := d.After, d.Before
	switch {
	case from == nil && to == nil:
		return ""
	case from == nil && *to == "": // recreate an empty file
		return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\nnew file mode 100644\n", d.Path)
	case to == nil && *from == "": // delete an empty file
		return fmt.Sprintf("diff --git a/%[1]s b/%[1]s\ndeleted file mode 100644\n", d.Path)
	}
	p := textdiff.Unified(deref(from), deref(to), d.Path, d.Path, diffContext)
	if from != nil && to != nil {
		// Both files exist: an empty side must not read as creation/deletion.
		p = strings.Replace(p, "--- /dev/null\n", "--- a/"+d.Path+"\n", 1)
		p = strings.Replace(p, "+++ /dev/null\n", "+++ b/"+d.Path+"\n", 1)
	}
	return p
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
