// Command agentbisect: git bisect for AI coding-agent sessions.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"sort"
	"strings"
)

var version = "0.1.0"

// Exit codes.
const (
	exitOK          = 0
	exitError       = 1
	exitUsage       = 2
	exitNoCulprit   = 3 // bisect preconditions not met (test passes at HEAD / fails at base)
	exitInterrupted = 130
)

type command struct {
	name    string
	summary string
	usage   string
	run     func(e *env, args []string) int
}

func commands() []command {
	return []command{
		{"sessions", "list agent sessions recorded for this repository", usageSessions, cmdSessions},
		{"timeline", "show every step of a session with +/- counts", usageTimeline, cmdTimeline},
		{"show", "show one step: diff, your prompt, the agent's reasoning, drift", usageShow, cmdShow},
		{"bisect", "find the step that broke your tests", usageBisect, cmdBisect},
		{"revert-step", "print (or apply) a patch that undoes one step", usageRevert, cmdRevert},
		{"export", "write a session as agentbisect JSONL (generic format)", usageExport, cmdExport},
		{"report", "write a self-contained HTML timeline report", usageReport, cmdReport},
		{"version", "print the version", "usage: agentbisect version\n", cmdVersion},
	}
}

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usageMain = `agentbisect - git bisect for AI coding-agent sessions.

Replays every file edit a Claude Code / Codex CLI session made, finds the exact
step that broke your tests and shows the agent's own reasoning at that moment.

usage: agentbisect [--json] [--no-color] [-C dir] <command> [flags]

commands:
`

func usage(w io.Writer) {
	fmt.Fprint(w, usageMain)
	cs := commands()
	for _, c := range cs {
		fmt.Fprintf(w, "  %-12s %s\n", c.name, c.summary)
	}
	fmt.Fprint(w, `
global flags:
  --json        machine-readable JSON output
  --no-color    disable colors (also: NO_COLOR env; colors are off when stdout is not a terminal)
  -C dir        run as if started in dir

Run "agentbisect help <command>" for details. --session accepts a session ID
prefix, a path to a session file, or "latest" (default: newest session of this
repository, any agent).

example:
  agentbisect bisect --test "go test ./..."
`)
}

func run(args []string, stdout, stderr io.Writer) int {
	e := &env{stdout: stdout, stderr: stderr}
	i := 0
loop:
	for ; i < len(args); i++ {
		switch a := args[i]; a {
		case "--json", "-json":
			e.json = true
		case "--no-color", "-no-color":
			e.noColor = true
		case "-C":
			if i+1 >= len(args) {
				fmt.Fprintln(stderr, "agentbisect: -C needs a directory")
				return exitUsage
			}
			i++
			e.dir = args[i]
		case "-h", "--help", "-help":
			usage(stdout)
			return exitOK
		case "--version", "-version":
			fmt.Fprintln(stdout, "agentbisect "+version)
			return exitOK
		default:
			if strings.HasPrefix(a, "-") && a != "-" {
				if e.json {
					writeJSONError(stdout, "usage", fmt.Sprintf("unknown flag %q", a))
				}
				fmt.Fprintf(stderr, "agentbisect: unknown flag %q\n\n", a)
				usage(stderr)
				return exitUsage
			}
			break loop
		}
	}
	if i >= len(args) {
		usage(stderr)
		return exitUsage
	}
	name, rest := args[i], args[i+1:]
	if name == "help" {
		if len(rest) == 0 {
			usage(stdout)
			return exitOK
		}
		name, rest = rest[0], []string{"-h"}
	}
	cs := commands()
	for _, c := range cs {
		if c.name == name {
			e.cur = c
			return c.run(e, rest)
		}
	}
	var names []string
	for _, c := range cs {
		names = append(names, c.name)
	}
	sort.Strings(names)
	if e.json {
		writeJSONError(stdout, "usage", fmt.Sprintf("unknown command %q", name))
	}
	fmt.Fprintf(stderr, "agentbisect: unknown command %q (commands: %s)\n", name, strings.Join(names, ", "))
	return exitUsage
}

func cmdVersion(e *env, args []string) int {
	fmt.Fprintf(e.stdout, "agentbisect %s (%s/%s, %s)\n", version, runtime.GOOS, runtime.GOARCH, runtime.Version())
	return exitOK
}

// flagSet builds a flag set for the current command with the common flags.
func (e *env) flagSet() (*flag.FlagSet, *bool, *bool) {
	fs := flag.NewFlagSet(e.cur.name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	j := fs.Bool("json", false, "machine-readable JSON output")
	nc := fs.Bool("no-color", false, "disable colors")
	return fs, j, nc
}

// parse parses interspersed flags and positionals. done=true means the caller
// must return code immediately (help shown or usage error).
func (e *env) parse(fs *flag.FlagSet, j, nc *bool, args []string) (pos []string, code int, done bool) {
	for {
		err := fs.Parse(args)
		if err == flag.ErrHelp {
			e.printUsage(e.stdout, fs)
			return nil, exitOK, true
		}
		if err != nil {
			if *j {
				e.json = true
			}
			e.usageErr("agentbisect %s: %v", e.cur.name, err)
			fmt.Fprintf(e.stderr, "try: agentbisect help %s\n", e.cur.name)
			return nil, exitUsage, true
		}
		if fs.NArg() == 0 {
			break
		}
		pos = append(pos, fs.Arg(0))
		args = fs.Args()[1:]
	}
	if *j {
		e.json = true
	}
	if *nc {
		e.noColor = true
	}
	return pos, 0, false
}

func (e *env) printUsage(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprint(w, e.cur.usage)
	fmt.Fprintln(w, "\nflags:")
	fs.SetOutput(w)
	fs.PrintDefaults()
	fs.SetOutput(io.Discard)
}

func (e *env) errf(format string, a ...any) int {
	return e.fail("error", exitError, fmt.Sprintf(format, a...))
}

// usageErr reports a command-line usage error (msg already carries its prefix).
func (e *env) usageErr(format string, a ...any) int {
	msg := fmt.Sprintf(format, a...)
	if e.json {
		writeJSONError(e.stdout, "usage", msg)
	}
	fmt.Fprintln(e.stderr, msg)
	return exitUsage
}

// fail prints msg on stderr (prefixed "agentbisect: ") and, in --json mode, a
// {"error":{"code","message"}} object on stdout. It returns exit.
func (e *env) fail(code string, exit int, msg string) int {
	if e.json {
		writeJSONError(e.stdout, code, msg)
	}
	fmt.Fprintln(e.stderr, "agentbisect: "+msg)
	return exit
}

func writeJSONError(w io.Writer, code, msg string) {
	var v struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	v.Error.Code, v.Error.Message = code, strings.TrimSpace(msg)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

// jsonOnly writes the JSON error object (in --json mode) without touching stderr.
func (e *env) jsonOnly(code, msg string) {
	if e.json {
		writeJSONError(e.stdout, code, msg)
	}
}
