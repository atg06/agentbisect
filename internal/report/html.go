package report

import (
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"
)

type diffLine struct {
	Class string
	Text  string
}

type hFile struct {
	FileView
	Lines []diffLine
}

type hStep struct {
	StepView
	Files    []hFile
	Status   string // pass|fail|ipass|ifail|none
	StatusTx string
	Culprit  bool
	Icon     string
	TimeStr  string
	Added    int
	Removed  int
	Summary  string
	Run      *RunView
}

type hData struct {
	R        Report
	Steps    []hStep
	Culprit  int
	CulpritS *hStep
	Started  string
	Runs     int
	Total    string
	CSS      template.CSS
	JS       template.JS
	Title    string
}

func diffLines(diff string) []diffLine {
	if diff == "" {
		return nil
	}
	var out []diffLine
	for _, l := range strings.Split(strings.TrimRight(diff, "\n"), "\n") {
		c := "ctx"
		switch {
		case strings.HasPrefix(l, "+++"), strings.HasPrefix(l, "---"):
			c = "meta"
		case strings.HasPrefix(l, "@@"):
			c = "hunk"
		case strings.HasPrefix(l, "+"):
			c = "add"
		case strings.HasPrefix(l, "-"):
			c = "del"
		case strings.HasPrefix(l, "\\"):
			c = "meta"
		}
		out = append(out, diffLine{c, l})
	}
	return out
}

func buildHTMLData(r Report) hData {
	d := hData{R: r, CSS: template.CSS(htmlCSS), JS: template.JS(htmlJS)}
	d.Title = "agentbisect · " + r.Session.ID
	if !r.Session.Started.IsZero() {
		d.Started = r.Session.Started.UTC().Format("2006-01-02 15:04 UTC")
	}
	runs := map[int]RunView{}
	culprit := 0
	var firstFail int
	if b := r.Bisect; b != nil {
		culprit = b.Culprit
		d.Culprit = culprit
		d.Total = fmtDur(b.Total)
		for _, ru := range b.Runs {
			runs[ru.Step] = ru
			n := ru.Attempts
			if n < 1 {
				n = 1
			}
			d.Runs += n
		}
		firstFail = culprit
	}
	for _, s := range r.Steps {
		hs := hStep{StepView: s, Added: s.added(), Removed: s.removed(), Status: "none", StatusTx: "not tested"}
		hs.Files = make([]hFile, 0, len(s.Files))
		for _, f := range s.Files {
			hs.Files = append(hs.Files, hFile{f, diffLines(f.Diff)})
		}
		if !s.Time.IsZero() {
			hs.TimeStr = s.Time.UTC().Format("15:04:05")
		}
		if s.opaque() {
			hs.Icon = "$"
			hs.Summary = oneLine(s.Command)
		} else {
			hs.Icon = "✎"
			var ps []string
			for _, f := range s.Files {
				ps = append(ps, f.Path)
			}
			hs.Summary = strings.Join(ps, ", ")
		}
		if ru, ok := runs[s.Index]; ok {
			ru := ru
			hs.Run = &ru
			if ru.Pass {
				hs.Status, hs.StatusTx = "pass", "tests passed"
			} else {
				hs.Status, hs.StatusTx = "fail", "tests failed"
			}
			if ru.Flaky {
				hs.StatusTx += " (flaky)"
			}
		} else if firstFail > 0 {
			if s.Index < firstFail {
				hs.Status, hs.StatusTx = "ipass", "inferred pass"
			} else {
				hs.Status, hs.StatusTx = "ifail", "inferred fail"
			}
		}
		hs.Culprit = culprit != 0 && s.Index == culprit
		d.Steps = append(d.Steps, hs)
	}
	for i := range d.Steps {
		if d.Steps[i].Culprit {
			d.CulpritS = &d.Steps[i]
		}
	}
	return d
}

var htmlFuncs = template.FuncMap{
	"dur": func(d time.Duration) string { return fmtDur(d) },
	"add": func(a, b int) int { return a + b },
	"sp":  func(n int) string { return fmt.Sprintf("%d", n) },
}

var htmlTmpl = template.Must(template.New("report").Funcs(htmlFuncs).Parse(htmlTemplate))

// HTML writes a single-file, dependency-free report. All dynamic content is
// escaped by html/template; the page carries a strict CSP.
func HTML(w io.Writer, r Report) error {
	return htmlTmpl.Execute(w, buildHTMLData(r))
}
