package repl

import (
	"bufio"
	"encoding/json"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// The machine mode, `deox repl -json` (docs/repl.md, "Notebooks"): one
// JSON object a line on standard input, and one a line back.
//
// A request is {"input": TEXT}, the text of a cell: its lines are read
// as a terminal's would be, so that it may hold several inputs, a
// declaration and the statements that use it, and it ends as the input
// does; {"command": ":type x"}, a command; or {"interrupt": true},
// which interrupts the input that runs and may come while it does.
//
// A reply is {"banner": TEXT, "running": BOOL} first, then for each
// request what it came to, in order: {"shown": LINE} for each
// declaration, value or type shown, with "data", a MIME type to its
// data, for a value whose type has mime_bundle() -> Map[string,
// string] (docs/plotting.md, step 4), {"stream": "stdout"|"stderr",
// "text": TEXT} for what the program wrote, {"text": TEXT} for what a
// command printed, {"error": MESSAGE} with "input", "line" and "col"
// when the error has a position, and last {"done": true}, with
// "input", the number of the last input. After :quit, or at the end of
// the requests, the session ends: the drops' output, and
// {"done": true, "quit": true}.
type jsonRequest struct {
	Input     *string `json:"input"`
	Command   *string `json:"command"`
	Interrupt bool    `json:"interrupt"`
}

type jsonReply struct {
	Banner  string `json:"banner,omitempty"`
	Running *bool  `json:"running,omitempty"`
	Shown   string `json:"shown,omitempty"`
	// Data is what the shown value's mime_bundle method returned: a
	// MIME type to its data, as Jupyter's display data has them.
	Data   map[string]string `json:"data,omitempty"`
	Stream string            `json:"stream,omitempty"`
	Text   string            `json:"text,omitempty"`
	Error  string            `json:"error,omitempty"`
	Input  int               `json:"input,omitempty"`
	Line   int               `json:"line,omitempty"`
	Col    int               `json:"col,omitempty"`
	Done   bool              `json:"done,omitempty"`
	Quit   bool              `json:"quit,omitempty"`
}

// errorAt reads the position an error starts with: [n] or [n]:L:C.
var errorAt = regexp.MustCompile(`^\[([0-9]+)\](?::([0-9]+):([0-9]+))?: `)

// RunJSON is Run for a program: requests from in, replies to out, as
// above. why is what Banner is told.
func RunJSON(s *Session, in io.Reader, out io.Writer, why error) {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	running := s.Running()
	enc.Encode(jsonReply{Banner: Banner(why), Running: &running})
	defer func() {
		s.Quit()
		emitOutput(enc, s)
		enc.Encode(jsonReply{Done: true, Quit: true})
	}()
	reqs := make(chan jsonRequest)
	bad := make(chan string)
	done := make(chan struct{})
	defer close(done)
	go func() {
		defer close(reqs)
		sc := bufio.NewScanner(in)
		sc.Buffer(make([]byte, 64<<10), 64<<20)
		for sc.Scan() {
			if strings.TrimSpace(sc.Text()) == "" {
				continue
			}
			var r jsonRequest
			if err := json.Unmarshal(sc.Bytes(), &r); err != nil || (r.Input == nil && r.Command == nil && !r.Interrupt) {
				msg := `a request is {"input": TEXT}, {"command": TEXT} or {"interrupt": true}`
				if err != nil {
					msg = err.Error() + "; " + msg
				}
				select {
				case bad <- msg:
				case <-done:
					return
				}
				continue
			}
			if r.Interrupt {
				// Now, whatever the session is doing.
				s.Interrupt()
				continue
			}
			select {
			case reqs <- r:
			case <-done:
				return
			}
		}
	}()
	for {
		var r jsonRequest
		var ok bool
		select {
		case msg := <-bad:
			enc.Encode(jsonReply{Error: msg})
			enc.Encode(jsonReply{Done: true, Input: s.n})
			continue
		case r, ok = <-reqs:
			if !ok {
				return
			}
		}
		if r.Command != nil {
			if !jsonCommand(s, enc, strings.TrimSpace(*r.Command)) {
				return
			}
		} else if !jsonInput(s, enc, *r.Input) {
			return
		}
		enc.Encode(jsonReply{Done: true, Input: s.n})
	}
}

// jsonInput runs the lines of a cell as Run reads typed ones, and
// reports whether the session goes on.
func jsonInput(s *Session, enc *json.Encoder, src string) bool {
	lines := strings.Split(strings.TrimRight(src, "\r\n"), "\n")
	var text strings.Builder
	for i, line := range lines {
		line = strings.TrimRight(line, "\r")
		last := i == len(lines)-1
		if text.Len() == 0 && strings.HasPrefix(strings.TrimSpace(line), ":") {
			if !jsonCommand(s, enc, strings.TrimSpace(line)) {
				return false
			}
			continue
		}
		final := last || (text.Len() > 0 && strings.TrimSpace(line) == "")
		if line != "" || text.Len() > 0 {
			text.WriteString(line + "\n")
		}
		rep := s.Eval(text.String(), final)
		if !rep.More {
			text.Reset()
			emitReply(enc, s, rep)
		}
	}
	return true
}

// jsonCommand runs a command, and reports whether the session goes on.
func jsonCommand(s *Session, enc *json.Encoder, line string) bool {
	var out, errs strings.Builder
	goOn := command(s, line, &out, &errs)
	emitOutput(enc, s)
	if out.Len() > 0 {
		enc.Encode(jsonReply{Text: out.String()})
	}
	for _, e := range strings.Split(strings.TrimRight(errs.String(), "\n"), "\n") {
		if e != "" {
			emitError(enc, e)
		}
	}
	return goOn
}

func emitReply(enc *json.Encoder, s *Session, rep Reply) {
	emitOutput(enc, s)
	for i, l := range rep.Lines {
		r := jsonReply{Shown: l}
		if i < len(rep.Data) {
			r.Data = rep.Data[i]
		}
		enc.Encode(r)
	}
	for _, e := range rep.Errors {
		emitError(enc, e)
	}
}

func emitOutput(enc *json.Encoder, s *Session) {
	for _, o := range s.TakeOutput() {
		enc.Encode(jsonReply{Stream: o.Stream, Text: o.Text})
	}
}

func emitError(enc *json.Encoder, e string) {
	r := jsonReply{Error: e}
	if m := errorAt.FindStringSubmatch(e); m != nil {
		r.Input, _ = strconv.Atoi(m[1])
		r.Line, _ = strconv.Atoi(m[2])
		r.Col, _ = strconv.Atoi(m[3])
	}
	enc.Encode(r)
}
