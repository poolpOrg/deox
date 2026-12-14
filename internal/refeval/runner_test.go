package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAPI serves /v1/messages from a script: given the requests of a
// conversation so far, the next response. It keeps every request.
type fakeAPI struct {
	t      *testing.T
	script func(req Request) Response
	mu     sync.Mutex
	reqs   []Request
	key    string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.key = r.Header.Get("x-api-key")
	f.mu.Unlock()
	if r.Header.Get("anthropic-version") != apiVersion {
		http.Error(w, "no anthropic-version", http.StatusBadRequest)
		return
	}
	switch r.URL.Path {
	case "/v1/messages/count_tokens":
		json.NewEncoder(w).Encode(map[string]int{"input_tokens": 12345})
	case "/v1/messages":
		var req Request
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, req)
		f.mu.Unlock()
		json.NewEncoder(w).Encode(f.script(req))
	default:
		http.NotFound(w, r)
	}
}

func newAgent(t *testing.T, script func(Request) Response) (*Agent, *fakeAPI) {
	f := &fakeAPI{t: t, script: script}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	c := &Client{Base: srv.URL, Key: "test-key", Model: "fake-model"}
	return &Agent{Client: c, StdRoot: stdRoot, Page: "THE PAGE", MaxTurns: 6, MaxTokens: 1000}, f
}

func write(id, name, content string) Block {
	in, _ := json.Marshal(map[string]string{"name": name, "content": content})
	return Block{Type: "tool_use", ID: id, Name: "write_file", Input: in}
}

func use(id, name string) Block {
	return Block{Type: "tool_use", ID: id, Name: name, Input: json.RawMessage(`{}`)}
}

func toolTurn(blocks ...Block) Response {
	return Response{Content: blocks, StopReason: "tool_use", Usage: Usage{InputTokens: 100, OutputTokens: 50}}
}

func done() Response {
	return Response{Content: []Block{{Type: "text", Text: "done"}}, StopReason: "end_turn", Usage: Usage{InputTokens: 100, OutputTokens: 5}}
}

// lastResult is the content of the tool results the last request sent.
func lastResult(req Request) string {
	var b strings.Builder
	m := req.Messages[len(req.Messages)-1]
	for _, c := range m.Content {
		if c.Type == "tool_result" {
			b.WriteString(c.Content)
		}
	}
	return b.String()
}

func task(t *testing.T, name string) Task {
	t.Helper()
	tk, err := loadTask(filepath.Join("tasks", name))
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func solution(t *testing.T, tk Task) string {
	t.Helper()
	files, err := tk.Solution()
	if err != nil {
		t.Fatal(err)
	}
	return string(files[tk.Files[0]])
}

// A conversation that writes the solution passes, and its cost is the
// sum of its calls'.
func TestRunnerWritesASolution(t *testing.T) {
	needCC(t)
	tk := task(t, "stack")
	good := solution(t, tk)
	a, f := newAgent(t, func(req Request) Response {
		if len(req.Messages) == 1 {
			return toolTurn(write("w1", "stack.dx", good))
		}
		return done()
	})
	try, err := a.Attempt(tk, OneShot)
	if err != nil {
		t.Fatal(err)
	}
	if !try.Pass || try.Turns != 2 || try.InputTokens != 200 || try.OutputTokens != 55 || len(try.Errors) != 0 {
		t.Errorf("want a pass in 2 turns, 200 and 55 tokens, no errors; got %+v", try)
	}
	if f.key != "test-key" {
		t.Errorf("the key sent is %q", f.key)
	}
	first := f.reqs[0]
	if first.Model != "fake-model" || !strings.HasSuffix(first.System, "THE PAGE") || first.Messages[0].Content[0].Text != tk.Prompt {
		t.Errorf("the first request is not the model, the page and the task: %+v", first)
	}
	if len(first.Tools) != 1 || first.Tools[0].Name != "write_file" {
		t.Errorf("one shot offers write_file alone, not %v", first.Tools)
	}
	if got := lastResult(f.reqs[1]); !strings.Contains(got, "wrote stack.dx") {
		t.Errorf("the tool result is %q", got)
	}
}

// A conversation that writes nonsense fails, and the errors it met are
// counted by message.
func TestRunnerWritesNonsense(t *testing.T) {
	needCC(t)
	a, _ := newAgent(t, func(req Request) Response {
		if len(req.Messages) == 1 {
			return toolTurn(write("w1", "stack.dx", "this is not deox\n"), write("w2", "../escape.dx", "x"))
		}
		return done()
	})
	try, err := a.Attempt(task(t, "stack"), OneShot)
	if err != nil {
		t.Fatal(err)
	}
	if try.Pass || len(try.Errors) == 0 {
		t.Errorf("want a failure with errors; got %+v", try)
	}
	if len(try.Files) != 1 || try.Files[0] != "stack.dx" {
		t.Errorf("a file outside the package is refused; got %v", try.Files)
	}
}

// With the compiler, a call to check returns the checker's errors, and
// a second write after them passes.
func TestRunnerChecks(t *testing.T) {
	needCC(t)
	tk := task(t, "stack")
	good := solution(t, tk)
	var checked, formatted, tested string
	a, f := newAgent(t, func(req Request) Response {
		switch len(req.Messages) {
		case 1:
			return toolTurn(write("w1", "stack.dx", "pub fn f() -> int {\n    x := 1\n    return x\n}\n"), use("c1", "check"))
		case 3:
			checked = lastResult(req)
			return toolTurn(write("w2", "stack.dx", good), write("w3", "own_test.dx", "@test   fn t()  {\n assert(Stack[int].new().len() == 0, \"empty\")\n}\n"), use("f1", "fmt"), use("t1", "test"))
		case 5:
			formatted, tested = lastResult(req), lastResult(req)
			return toolTurn(use("c2", "check"))
		}
		return done()
	})
	try, err := a.Attempt(tk, Compiler)
	if err != nil {
		t.Fatal(err)
	}
	if !try.Pass || try.Turns != 4 {
		t.Errorf("want a pass in 4 turns; got %+v", try)
	}
	if !strings.Contains(checked, "stack/stack.dx:2:7: a binding is declared with let: let x = ..., or let mut x = ... to change it") {
		t.Errorf("check gave %q", checked)
	}
	if !strings.Contains(formatted, "formatted own_test.dx") || !strings.Contains(tested, "ok   t") {
		t.Errorf("fmt and test gave %q", tested)
	}
	if try.Errors["a binding is declared with let: let x = ..., or let mut x = ... to change it"] != 1 {
		t.Errorf("the error met is not counted: %v", try.Errors)
	}
	if len(try.Files) != 1 {
		t.Errorf("the model's own test is not part of the answer: %v", try.Files)
	}
	if names := f.reqs[0].Tools; len(names) != 4 {
		t.Errorf("with the compiler, four tools; got %v", names)
	}
}

// A try stops at its turns, and a tool of the other mode is refused.
func TestRunnerStops(t *testing.T) {
	needCC(t)
	a, f := newAgent(t, func(req Request) Response { return toolTurn(use("c", "check")) })
	try, err := a.Attempt(task(t, "stack"), OneShot)
	if err != nil {
		t.Fatal(err)
	}
	if try.Pass || try.Turns != 6 || !strings.Contains(try.Note, "6 turns") {
		t.Errorf("want 6 turns and a note; got %+v", try)
	}
	if got := lastResult(f.reqs[1]); got != "there is no tool check" {
		t.Errorf("one shot ran check: %q", got)
	}
}

// The API's errors are retried when they may pass and returned when
// not.
func TestClientRetries(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls < 3 {
			w.Header().Set("retry-after", "1")
			http.Error(w, `{"error":"overloaded"}`, 529)
			return
		}
		if r.Header.Get("x-api-key") == "bad" {
			http.Error(w, `{"error":"invalid key"}`, http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(done())
	}))
	defer srv.Close()
	var waits []string
	c := &Client{Base: srv.URL, Key: "k", Model: "m", Wait: func(attempt int, ra string) time.Duration {
		waits = append(waits, ra)
		return 0
	}}
	resp, err := c.Messages(Request{})
	if err != nil || resp.StopReason != "end_turn" || calls != 3 || len(waits) != 2 || waits[0] != "1" {
		t.Errorf("want two retries; got %v %v, %d calls, waits %v", resp, err, calls, waits)
	}
	c.Key = "bad"
	if _, err := c.Messages(Request{}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a 401 is an error, not retried: %v", err)
	}
}

func modeReport(mode string, passed, tokens int) ModeReport {
	return ModeReport{Mode: mode, Tasks: 30, Passed: passed, InputTokens: tokens}
}

func TestCompare(t *testing.T) {
	base := &Report{Model: "m", Modes: []ModeReport{modeReport(OneShot, 20, 1000), modeReport(Compiler, 25, 2000)}}
	for _, c := range []struct {
		cur          *Report
		drops, gains int
	}{
		{&Report{Model: "m", Modes: []ModeReport{modeReport(OneShot, 18, 1000), modeReport(Compiler, 25, 2400)}}, 0, 0},
		{&Report{Model: "m", Modes: []ModeReport{modeReport(OneShot, 17, 1000), modeReport(Compiler, 25, 2401)}}, 2, 0},
		{&Report{Model: "m", Modes: []ModeReport{modeReport(OneShot, 21, 900)}}, 0, 2},
		{&Report{Model: "other", Modes: []ModeReport{modeReport(OneShot, 0, 99999)}}, 0, 1},
	} {
		drops, gains := Compare(base, c.cur)
		if len(drops) != c.drops || len(gains) != c.gains {
			t.Errorf("%+v: drops %v, gains %v", c.cur.Modes, drops, gains)
		}
	}
}

// The whole run: every task of a list, both modes, three tries, the
// report written and compared with a baseline.
func TestCommand(t *testing.T) {
	needCC(t)
	good := solution(t, task(t, "stack"))
	var mu sync.Mutex
	n := map[int]int{} // by the number of tools, which tells the modes apart
	f := &fakeAPI{t: t, script: func(req Request) Response {
		if len(req.Messages) > 1 {
			return done()
		}
		mu.Lock()
		defer mu.Unlock()
		n[len(req.Tools)]++
		if n[len(req.Tools)]%3 == 0 {
			return toolTurn(write("w", "stack.dx", "nonsense"))
		}
		return toolTurn(write("w", "stack.dx", good))
	}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	dir := t.TempDir()
	out := filepath.Join(dir, "report.json")
	env := map[string]string{"ANTHROPIC_API_KEY": "k", "ANTHROPIC_BASE_URL": srv.URL}
	getenv := func(k string) string { return env[k] }
	run := func(args ...string) (int, string) {
		var stdout, stderr strings.Builder
		code := command(append([]string{"-root", "../..", "-tasks", "stack", "-model", "fake", "-commit", "abc", "-o", out}, args...), getenv, &stdout, &stderr)
		return code, stdout.String() + stderr.String()
	}

	code, text := run("-baseline", filepath.Join(dir, "none.json"))
	if code != 0 || !strings.Contains(text, "no baseline") || !strings.Contains(text, "1 of 1 tasks pass") {
		t.Fatalf("exit %d:\n%s", code, text)
	}
	r, err := ReadReport(out)
	if err != nil {
		t.Fatal(err)
	}
	if r.Model != "fake" || r.Commit != "abc" || r.PageTokens != 12345 || r.PageBytes == 0 || len(r.Modes) != 2 || len(r.Modes[0].Results[0].Tries) != 3 {
		t.Errorf("the report: %+v", r)
	}
	for _, m := range r.Modes {
		if m.Passed != 1 || len(m.Errors) == 0 {
			t.Errorf("%s: two tries of three pass, and the third's errors are counted: %+v", m.Mode, m)
		}
	}

	// The same run against a baseline of itself passes; against one it
	// falls well short of, it fails.
	if code, text := run("-baseline", out); code != 0 {
		t.Errorf("against itself: exit %d\n%s", code, text)
	}
	high := *r
	high.Modes = []ModeReport{modeReport(OneShot, 9, r.Modes[0].Tokens())}
	if err := WriteReport(filepath.Join(dir, "high.json"), &high); err != nil {
		t.Fatal(err)
	}
	if code, text := run("-baseline", filepath.Join(dir, "high.json"), "-modes", OneShot); code != 1 || !strings.Contains(text, "DROP: oneshot: 1 tasks pass, the baseline 9") {
		t.Errorf("a drop: exit %d\n%s", code, text)
	}
}

func TestCommandSkipsWithoutKey(t *testing.T) {
	var stdout, stderr strings.Builder
	code := command([]string{"-root", "../.."}, func(string) string { return "" }, &stdout, &stderr)
	if code != 0 || !strings.Contains(stdout.String(), "ANTHROPIC_API_KEY is not set") {
		t.Errorf("exit %d: %s%s", code, stdout.String(), stderr.String())
	}
	if _, err := os.Stat("refeval-report.json"); err == nil {
		t.Error("a run that skips writes no report")
	}
}
