package main

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/atg06/agentbisect/internal/session"
)

const usageRevert = `usage: agentbisect revert-step <step> [--apply] [--session X] [--base REF]

Prints, on stdout, a unified patch (git apply compatible, a/ b/ prefixes) that is
the exact inverse of what <step> did, rebuilt from the replayed before/after
content. Later steps that touched the same lines make the patch not apply.

  agentbisect revert-step 23 > undo.patch && git apply undo.patch
  agentbisect revert-step 23 --apply

With --apply the patch is checked first (git apply --check) and then applied to
your working tree; if it does not apply cleanly, git apply --3way is tried.
Steps that ran a shell command (opaque) cannot be reverted.
`

func cmdRevert(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	sess := fs.String("session", "", "session ID prefix, file path or latest")
	base := fs.String("base", "", "git ref the session started from (default: session commit, else HEAD)")
	apply := fs.Bool("apply", false, "apply the patch to the working tree (git apply, --3way as fallback)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) != 1 {
		return e.usageErr("agentbisect revert-step: exactly one <step> number is required")
	}
	n, err := strconv.Atoi(pos[0])
	if err != nil || n < 1 {
		return e.usageErr("agentbisect revert-step: step must be a positive number, got %q", pos[0])
	}
	r, err := e.openReplay(*sess, *base, false)
	if err != nil {
		return e.errf("%v", err)
	}
	defer r.rp.Cleanup()
	patch, err := session.RevertPatch(r.s, r.rp, n)
	if err != nil {
		return e.errf("%v", err)
	}
	result := struct {
		Step    int    `json:"step"`
		Patch   string `json:"patch"`
		Applied bool   `json:"applied"`
		Method  string `json:"method,omitempty"`
	}{Step: n, Patch: patch}
	if *apply {
		method, err := applyPatch(r.repo, patch)
		if err != nil {
			return e.fail("apply_failed", exitError, fmt.Sprintf("cannot apply the revert of step %d to your working tree (it was left unchanged):\n%s\n  Later edits may have touched the same lines; inspect the patch with `agentbisect revert-step %d`.", n, indent(err.Error()), n))
		}
		result.Applied, result.Method = true, method
		if !e.json {
			fmt.Fprintf(e.stdout, "reverted step #%d in %s (%s)\n", n, r.repo, method)
			return exitOK
		}
	}
	if e.json {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(result); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	fmt.Fprint(e.stdout, patch)
	return exitOK
}

// applyPatch checks and applies patch in repo. Plain `git apply` leaves the index
// alone; --3way (which implies --index) is only the fallback.
func applyPatch(repo, patch string) (string, error) {
	f, err := os.CreateTemp("", "agentbisect-revert-*.patch")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.WriteString(patch); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if _, err := git(repo, "apply", "--check", f.Name()); err == nil {
		if out, err := gitRaw(repo, "apply", f.Name()); err != nil {
			return "", fmt.Errorf("%s", out)
		}
		return "git apply", nil
	} else if _, err3 := git(repo, "apply", "--check", "--3way", f.Name()); err3 == nil {
		if out, err := gitRaw(repo, "apply", "--3way", f.Name()); err != nil {
			return "", fmt.Errorf("%s", out)
		}
		return "git apply --3way", nil
	} else {
		return "", fmt.Errorf("%v", err)
	}
}

func gitRaw(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func indent(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "  (git apply printed no error output)"
	}
	return "  " + strings.ReplaceAll(s, "\n", "\n  ")
}
