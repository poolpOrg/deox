package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/format"
	"github.com/poolpOrg/deox/internal/testrun"
)

// The two modes of a run: the model writes the files from the page and
// the task alone, or it may also check, test and format them.
const (
	OneShot  = "oneshot"
	Compiler = "compiler"
)

// Try is one attempt of a model at a task in a mode.
type Try struct {
	Pass         bool           `json:"pass"`
	InputTokens  int            `json:"input_tokens"`
	OutputTokens int            `json:"output_tokens"`
	Turns        int            `json:"turns"`
	Files        []string       `json:"files"`
	Errors       map[string]int `json:"errors,omitempty"` // the compiler's errors met, by message
	Note         string         `json:"note,omitempty"`   // why it stopped, when not by itself
}

const instructions = `You write deoxlang, a programming language you have not seen before.
The reference below is all you have of it: no other documentation, no
library source, no network. Write the files the task names with the
write_file tool, each whole. %s When the files are done, answer without a
tool call.

`

const compilerNote = `You may run check, test and fmt on the files you wrote, as often as you
need; test runs the @test functions of any _test.dx file you wrote, which
are not part of your answer.`

const oneShotNote = `You cannot compile or run them: write them right the first time.`

func schema(s string) json.RawMessage { return json.RawMessage(s) }

var (
	writeTool = Tool{
		Name:        "write_file",
		Description: "Write a whole file of the package, replacing it if it exists. The name is a file name, such as stack.dx, with no directory.",
		InputSchema: schema(`{"type":"object","properties":{"name":{"type":"string"},"content":{"type":"string"}},"required":["name","content"]}`),
	}
	noInput   = schema(`{"type":"object","properties":{}}`)
	checkTool = Tool{Name: "check", Description: "Run deox check on the package: the compiler's errors, or ok.", InputSchema: noInput}
	testTool  = Tool{Name: "test", Description: "Run deox test on the package: the results of the @test functions of the _test.dx files you wrote.", InputSchema: noInput}
	fmtTool   = Tool{Name: "fmt", Description: "Run deox fmt on every file of the package, in place.", InputSchema: noInput}
)

// Agent runs a model at tasks.
type Agent struct {
	Client    *Client
	StdRoot   string
	Page      string // the reference given as context
	MaxTurns  int    // calls to the API per try
	MaxTokens int    // per call
}

// Attempt has the model try task once in mode, and grades what it
// wrote. An error is the harness's or the API's, not the model's.
func (a *Agent) Attempt(task Task, mode string) (Try, error) {
	tmp, err := os.MkdirTemp("", "refeval-try-")
	if err != nil {
		return Try{}, err
	}
	defer os.RemoveAll(tmp)
	ws := &workspace{dir: filepath.Join(tmp, task.Name), stdRoot: a.StdRoot, errors: map[string]int{}}
	if err := os.Mkdir(ws.dir, 0o755); err != nil {
		return Try{}, err
	}

	note, tools := oneShotNote, []Tool{writeTool}
	if mode == Compiler {
		note, tools = compilerNote, []Tool{writeTool, checkTool, testTool, fmtTool}
	}
	req := Request{
		MaxTokens: a.MaxTokens,
		System:    fmt.Sprintf(instructions, note) + a.Page,
		Messages:  []Message{{Role: "user", Content: []Block{{Type: "text", Text: task.Prompt}}}},
		Tools:     tools,
	}
	var try Try
	for {
		if try.Turns == a.MaxTurns {
			try.Note = fmt.Sprintf("stopped after %d turns", a.MaxTurns)
			break
		}
		resp, err := a.Client.Messages(req)
		if err != nil {
			return Try{}, err
		}
		try.Turns++
		try.InputTokens += resp.Usage.InputTokens
		try.OutputTokens += resp.Usage.OutputTokens
		req.Messages = append(req.Messages, Message{Role: "assistant", Content: resp.Content})
		var results []Block
		for _, b := range resp.Content {
			if b.Type != "tool_use" {
				continue
			}
			out, isErr := ws.call(b.Name, b.Input, mode)
			results = append(results, Block{Type: "tool_result", ToolUseID: b.ID, Content: out, IsError: isErr})
		}
		if len(results) == 0 {
			if resp.StopReason == "max_tokens" {
				try.Note = "the answer was cut at max_tokens"
			}
			break
		}
		req.Messages = append(req.Messages, Message{Role: "user", Content: results})
	}

	files, err := ws.solution()
	if err != nil {
		return Try{}, err
	}
	for name := range files {
		try.Files = append(try.Files, name)
	}
	sort.Strings(try.Files)
	g, err := task.Grade(a.StdRoot, files)
	if err != nil {
		return Try{}, err
	}
	try.Pass = g.Pass()
	if !g.Checked {
		ws.count(g.Output)
	}
	if len(ws.errors) > 0 {
		try.Errors = ws.errors
	}
	return try, nil
}

// workspace is the directory the model's files are written to.
type workspace struct {
	dir, stdRoot string
	errors       map[string]int
}

func (w *workspace) call(name string, input json.RawMessage, mode string) (string, bool) {
	if name != writeTool.Name && mode != Compiler {
		return fmt.Sprintf("there is no tool %s", name), true
	}
	switch name {
	case writeTool.Name:
		var in struct{ Name, Content string }
		if err := json.Unmarshal(input, &in); err != nil {
			return "the input is not {name, content}: " + err.Error(), true
		}
		if in.Name != filepath.Base(in.Name) || !strings.HasSuffix(in.Name, ".dx") || strings.HasPrefix(in.Name, ".") {
			return in.Name + ": a file name is NAME.dx, with no directory", true
		}
		if err := os.WriteFile(filepath.Join(w.dir, in.Name), []byte(in.Content), 0o644); err != nil {
			return err.Error(), true
		}
		return fmt.Sprintf("wrote %s, %d bytes", in.Name, len(in.Content)), false
	case checkTool.Name:
		_, errs := checker.CheckDir(checker.Config{StdRoot: w.stdRoot, Test: true}, w.dir)
		if len(errs) == 0 {
			return "ok", false
		}
		var b strings.Builder
		for _, e := range errs {
			fmt.Fprintln(&b, e)
		}
		fmt.Fprintf(&b, "%d error(s)\n", len(errs))
		out := w.relative(b.String())
		w.count(out)
		return out, true
	case testTool.Name:
		var b bytes.Buffer
		res, err := testrun.Run(testrun.Options{StdRoot: w.stdRoot, Timeout: time.Minute}, w.dir, &b)
		out := w.relative(b.String())
		if err != nil {
			w.count(out)
			return out, true
		}
		if res.Passed+res.Failed == 0 {
			return "no tests: write a _test.dx file with @test functions", false
		}
		return out, res.Failed > 0
	case fmtTool.Name:
		paths, _ := filepath.Glob(filepath.Join(w.dir, "*.dx"))
		var b strings.Builder
		for _, p := range paths {
			src, err := os.ReadFile(p)
			if err != nil {
				return err.Error(), true
			}
			out, err := format.Source(filepath.Base(p), src)
			if err != nil {
				fmt.Fprintln(&b, err)
				continue
			}
			if !bytes.Equal(out, src) {
				if err := os.WriteFile(p, out, 0o644); err != nil {
					return err.Error(), true
				}
				fmt.Fprintf(&b, "formatted %s\n", filepath.Base(p))
			}
		}
		if b.Len() == 0 {
			return "nothing to change", false
		}
		return b.String(), false
	}
	return fmt.Sprintf("there is no tool %s", name), true
}

// relative writes the workspace's paths as the model knows them.
func (w *workspace) relative(s string) string {
	return strings.ReplaceAll(s, filepath.Dir(w.dir)+string(filepath.Separator), "")
}

// solution is what the model wrote, less its own tests.
func (w *workspace) solution() (map[string][]byte, error) {
	paths, err := filepath.Glob(filepath.Join(w.dir, "*.dx"))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.dx") {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(p)] = data
	}
	return files, nil
}

var (
	errorLine = regexp.MustCompile(`(?m)^\S+:\d+:\d+: (.+)$`)
	numbers   = regexp.MustCompile(`\d+`)
)

// count adds the compiler's errors in out to those met. The checker's
// errors have no codes, so an error is its message, numbers as N.
func (w *workspace) count(out string) {
	for _, m := range errorLine.FindAllStringSubmatch(out, -1) {
		w.errors[errorKey(m[1])]++
	}
}

func errorKey(msg string) string { return numbers.ReplaceAllString(msg, "N") }
