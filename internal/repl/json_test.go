package repl

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestJSON runs `deox repl -json`'s loop on requests and compares the
// replies: a cell of several inputs with the program's output among
// them, an error with its position, a command, a request it cannot
// read, and the drops' output at the end.
func TestJSON(t *testing.T) {
	t.Parallel()
	s := newSession(t)
	dir := t.TempDir()
	sink, err := os.Create(filepath.Join(dir, "sink"))
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	s.Start(compiler(t), sink, sink)
	s.Capture()
	cell := func(text string) string {
		b, _ := json.Marshal(map[string]string{"input": text})
		return string(b)
	}
	in := strings.Join([]string{
		cell(dropper + "let d = D{n: 7}\nprint(\"hi\")\nd.n + 1\n"),
		cell("let x = 1 +\n"),
		`{"command": ":type d"}`,
		`[1]`,
		cell("let s = \"x\"\ns.len()\n"),
	}, "\n") + "\n"
	var out strings.Builder
	RunJSON(s, strings.NewReader(in), &out, nil)
	var got []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("a reply that is not JSON: %s", l)
		}
		got = append(got, m)
	}
	if len(got) == 0 || got[0]["running"] != true {
		t.Fatalf("the first reply: %v", got)
	}
	want := []map[string]any{
		{"shown": "struct D"},
		{"shown": "fn (d: own D) drop()"},
		{"shown": "d: D = D{n: 7}"},
		{"stream": "stdout", "text": "hi\n"},
		{"shown": "int = 8"},
		{"done": true, "input": 5.0},
		{"error": "[6]:1:12: expected expression, found the end of the input", "input": 6.0, "line": 1.0, "col": 12.0},
		{"done": true, "input": 6.0},
		{"text": "D\n"},
		{"done": true, "input": 6.0},
		{"error": "json: cannot unmarshal array into Go value of type repl.jsonRequest; a request is {\"input\": TEXT}, {\"command\": TEXT} or {\"interrupt\": true}"},
		{"done": true, "input": 6.0},
		{"shown": "s: string = \"x\""},
		{"shown": "size = 1"},
		{"done": true, "input": 8.0},
		{"stream": "stdout", "text": "drop 7\n"},
		{"done": true, "quit": true},
	}
	if !reflect.DeepEqual(got[1:], want) {
		var b strings.Builder
		for _, m := range got[1:] {
			j, _ := json.Marshal(m)
			b.WriteString(string(j) + "\n")
		}
		t.Errorf("replies\n%s", b.String())
	}
}

// TestInterruptPhases checks what Interrupt does where an input is: an
// input still being built is marked, and is then not run; between
// inputs nothing happens.
func TestInterruptPhases(t *testing.T) {
	s := newSession(t)
	s.Start(&Compiler{}, os.Stdout, os.Stderr)
	s.Interrupt()
	if p := s.run.phase.Load(); p != phaseIdle {
		t.Errorf("between inputs, an interrupt left the phase %d", p)
	}
	s.run.phase.Store(phaseBuilding)
	s.Interrupt()
	if p := s.run.phase.Load(); p != phaseInterrupted {
		t.Errorf("while an input is built, an interrupt left the phase %d, want it marked", p)
	}
	if s.run.phase.CompareAndSwap(phaseBuilding, phaseRunning) {
		t.Errorf("an interrupted input would run")
	}
}
