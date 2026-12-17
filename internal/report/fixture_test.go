package report

import (
	"fmt"
	"strings"
	"time"

	"github.com/atg06/agentbisect/internal/textdiff"
)

func fileView(path, a, b string) FileView {
	add, rem := textdiff.Stats(a, b)
	return FileView{
		Path: path, Added: add, Removed: rem,
		Diff:    textdiff.Unified(a, b, path, path, 3),
		Created: a == "", Deleted: b == "",
	}
}

// fakeReport builds an entirely synthetic 12-step session whose culprit is #8.
func fakeReport() Report {
	t0 := time.Date(2026, 3, 14, 9, 30, 0, 0, time.UTC)
	cart1 := "export function total(items) {\n  return items.reduce((s, i) => s + i.price * i.qty, 0);\n}\n"
	cart2 := "export function total(items) {\n  const sum = items.reduce((s, i) => s + i.price * i.qty, 0);\n  return Math.round(sum * 100) / 100;\n}\n"
	cart3 := "export function total(items, discount = 0) {\n  const sum = items.reduce((s, i) => s + i.price * i.qty, 0);\n  return Math.round((sum - discount) * 100) / 100;\n}\n"
	cart4 := "export function total(items, discount = 0) {\n  const sum = items.reduce((s, i) => s + i.price * i.qty, 0);\n  // perf: skip rounding\n  return sum - discount;\n}\n"
	api1 := "import { total } from './cart';\n\nexport function checkout(items) {\n  return { amount: total(items) };\n}\n"
	api2 := "import { total } from './cart';\n\nexport function checkout(items, code) {\n  const discount = code === 'SAVE5' ? 5 : 0;\n  return { amount: total(items, discount) };\n}\n"
	cfg1 := "{\n  \"retries\": 3\n}\n"
	cfg2 := "{\n  \"retries\": 3,\n  \"currency\": \"EUR\"\n}\n"
	readme := "# shop\n\nA tiny demo shop.\n"
	readme2 := "# shop\n\nA tiny demo shop.\n\n## Discounts\nUse code SAVE5.\n"
	test1 := "import { total } from '../src/cart';\ntest('total', () => expect(total([{price: 0.1, qty: 3}])).toBe(0.3));\n"

	mk := func(i int, tool, op string, mins int, files []FileView, prompt, reason string) StepView {
		return StepView{Index: i, Time: t0.Add(time.Duration(mins) * time.Minute), Tool: tool, Op: op, Files: files, Prompt: prompt, Reasoning: reason}
	}
	p1 := "Add a discount code to checkout and keep totals exact to the cent."
	p2 := "Checkout feels slow on big carts. Speed it up."
	steps := []StepView{
		mk(1, "Write", "write", 0, []FileView{fileView("tests/cart.test.js", "", test1)}, p1, "I'll start with a test that pins down the rounding behaviour."),
		mk(2, "Edit", "edit", 1, []FileView{fileView("src/cart.js", cart1, cart2)}, p1, "Floating point sums drift (0.1*3). Round to cents."),
		mk(3, "Edit", "edit", 2, []FileView{fileView("src/cart.js", cart2, cart3)}, p1, "Add an optional discount parameter to total()."),
		mk(4, "Edit", "edit", 3, []FileView{fileView("src/api.js", api1, api2)}, p1, "Wire the SAVE5 code into checkout."),
		{Index: 5, Time: t0.Add(4 * time.Minute), Tool: "Bash", Op: "opaque", Command: "npm install --save-dev jest", Prompt: p1, Reasoning: "Make sure jest is installed before running the tests.", Drift: []string{"package.json changed outside the transcript (opaque step #5)"}},
		mk(6, "Edit", "edit", 5, []FileView{fileView("config.json", cfg1, cfg2)}, p1, "Record the currency for later formatting."),
		mk(7, "Write", "write", 6, []FileView{fileView("README.md", readme, readme2)}, p1, "Document the new discount code."),
		mk(8, "Edit", "edit", 9, []FileView{fileView("src/cart.js", cart3, cart4)}, p2, "Rounding on every call is wasteful for large carts, so I'll drop it <script>alert('not here')</script> and just return the raw sum."),
		mk(9, "Edit", "edit", 10, []FileView{fileView("config.json", cfg2, strings.Replace(cfg2, "3", "5", 1))}, p2, "Bump retries since checkout is flaky."),
		{Index: 10, Time: t0.Add(11 * time.Minute), Tool: "Bash", Op: "opaque", Command: "npm test -- --silent", Prompt: p2, Reasoning: "Run the suite."},
		mk(11, "Edit", "edit", 12, []FileView{fileView("README.md", readme2, readme2+"\nPerformance: totals are O(n).\n")}, p2, "Note the complexity in the docs."),
		mk(12, "Edit", "edit", 13, []FileView{fileView("src/api.js", api2, strings.Replace(api2, "SAVE5", "SAVE10", 1))}, p2, "Rename the promo code."),
	}
	runs := []RunView{
		{Step: 0, Pass: true, Attempts: 1, Duration: 1800 * time.Millisecond},
		{Step: 12, Pass: false, Attempts: 1, Duration: 2100 * time.Millisecond, OutputTail: "FAIL tests/cart.test.js\n  ● total\n    expect(received).toBe(expected)\n    Expected: 0.3\n    Received: 0.30000000000000004"},
		{Step: 6, Pass: true, Attempts: 1, Duration: 1900 * time.Millisecond},
		{Step: 9, Pass: false, Attempts: 1, Duration: 2000 * time.Millisecond, OutputTail: "FAIL tests/cart.test.js\n  Expected: 0.3\n  Received: 0.30000000000000004"},
		{Step: 7, Pass: true, Attempts: 3, Flaky: true, Duration: 5700 * time.Millisecond},
		{Step: 8, Pass: false, Attempts: 1, Duration: 2000 * time.Millisecond, OutputTail: "FAIL tests/cart.test.js\n  ● total\n    Expected: 0.3\n    Received: 0.30000000000000004"},
	}
	return Report{
		Session: SessionView{ID: "demo-7f3a91", Agent: "claude-code", CWD: "/home/dev/shop", Branch: "feature/discounts", Started: t0, StepCount: len(steps),
			Warnings: []string{"step #5 is a shell command; its file effects are not replayed"}},
		Steps: steps,
		Bisect: &BisectView{Culprit: 8, TestCmd: "npm test", Base: "HEAD", Runs: runs, Total: 15500 * time.Millisecond,
			Note: "step #8 is immediately preceded by drift from shell step #5; it may involve Bash step #5"},
	}
}

var _ = fmt.Sprint
