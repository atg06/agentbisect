package main

import (
	"encoding/json"
	"fmt"
	"github.com/atg06/agentbisect/internal/report"
	"strings"
	"time"

	"github.com/atg06/agentbisect/internal/discover"
)

const usageSessions = `usage: agentbisect sessions [--agent claude|codex|all] [--limit 20] [--json]

Lists the Claude Code and Codex CLI sessions whose working directory is inside
this git repository, newest first. The ID column is a prefix you can pass to
--session.
`

func cmdSessions(e *env, args []string) int {
	fs, j, nc := e.flagSet()
	agent := fs.String("agent", "all", "agent to list: claude, codex or all")
	limit := fs.Int("limit", 20, "maximum number of sessions (0 = all)")
	pos, code, done := e.parse(fs, j, nc, args)
	if done {
		return code
	}
	if len(pos) > 0 {
		return e.usageErr("agentbisect sessions: unexpected argument %q", pos[0])
	}
	var agents []string
	switch strings.ToLower(*agent) {
	case "all", "":
	case "claude", "codex":
		agents = []string{strings.ToLower(*agent)}
	default:
		return e.usageErr("agentbisect sessions: --agent must be claude, codex or all (got %q)", *agent)
	}
	repo, err := e.repoRoot()
	if err != nil {
		return e.errf("%v", err)
	}
	entries, err := discover.Find(repo, agents, homeDir())
	if err != nil {
		return e.errf("%v", err)
	}
	if *limit > 0 && len(entries) > *limit {
		entries = entries[:*limit]
	}
	if e.json {
		type jEntry struct {
			Agent       string `json:"agent"`
			ID          string `json:"id"`
			Path        string `json:"path"`
			CWD         string `json:"cwd"`
			Branch      string `json:"branch"`
			Started     string `json:"started,omitempty"`
			Ended       string `json:"ended,omitempty"`
			FirstPrompt string `json:"first_prompt"`
			Steps       int    `json:"steps"`
		}
		out := make([]jEntry, 0, len(entries))
		ts := func(t time.Time) string {
			if t.IsZero() {
				return ""
			}
			return t.UTC().Format(time.RFC3339)
		}
		for _, en := range entries {
			out = append(out, jEntry{en.Agent, en.ID, en.Path, en.CWD, en.Branch, ts(en.Started), ts(en.Ended), en.FirstPrompt, en.Steps})
		}
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		enc.SetEscapeHTML(false)
		if err := enc.Encode(out); err != nil {
			return e.errf("%v", err)
		}
		return exitOK
	}
	p := painter{e.color()}
	if len(entries) == 0 {
		fmt.Fprintf(e.stdout, "no sessions found for %s\n", repo)
		fmt.Fprintln(e.stdout, p.dim("looked in ~/.claude/projects and ~/.codex/sessions (CLAUDE_CONFIG_DIR / CODEX_HOME are honored)"))
		return exitOK
	}
	fmt.Fprintf(e.stdout, "%s  %s  %s  %s  %s  %s\n", p.dim(pad("ID", 10)), p.dim(pad("AGENT", 6)), p.dim(pad("STARTED", 22)),
		p.dim(fmt.Sprintf("%5s", "STEPS")), p.dim(pad("BRANCH", 12)), p.dim("FIRST PROMPT"))
	for _, en := range entries {
		t := en.Started
		if t.IsZero() {
			t = en.Ended
		}
		ts := "-"
		if !t.IsZero() {
			ts = report.FormatTime(t)
		}
		fmt.Fprintf(e.stdout, "%s  %s  %s  %5d  %s  %s\n", p.cyan(pad(clip(en.ID, 10), 10)), pad(en.Agent, 6), pad(ts, 22), en.Steps,
			pad(clip(en.Branch, 12), 12), clip(oneLine(en.FirstPrompt), 56))
	}
	return exitOK
}
