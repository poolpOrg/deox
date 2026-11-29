package repl

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"
)

// Banner is what `deox repl` says when it starts: running, or why not.
func Banner(why error) string {
	if why != nil {
		return "deox repl: each input is checked and its type shown, and not run: " + why.Error() + ". :help lists the commands."
	}
	return "deox repl: each input is run and its value shown with its type. :help lists the commands."
}

const help = `An input is declarations (import, fn, struct, enum, interface, type) or statements; an
expression is shown with its type and its value, and so is each value a let declares. An unfinished input continues on the next line, and an
empty line ends it.

:type EXPR   the type of EXPR, which is not kept
:list        the session as a program
:save FILE   write the session to FILE as a program
:reset       forget every input, dropping the session's values
:replay      run again the inputs whose values a restart ended
:help        this text
:quit        leave; so does the end of the input
`

// Run reads inputs from in until :quit or the end of in. Values and
// types go to out, errors to errs. With prompt, each input is asked for
// with `deox> ` and each line that continues one with `...   `. An
// interrupt on intr at the prompt drops the input being typed; one
// while an input runs is the host's, and is dropped here.
func Run(s *Session, in io.Reader, out, errs io.Writer, prompt bool, intr <-chan os.Signal) {
	defer s.Quit()
	type read struct {
		line string
		err  error
	}
	lines := make(chan read)
	done := make(chan struct{})
	defer close(done)
	go func() {
		r := bufio.NewReader(in)
		for {
			line, err := r.ReadString('\n')
			select {
			case lines <- read{line, err}:
			case <-done:
				return
			}
			if err != nil {
				return
			}
		}
	}()
	var text strings.Builder
	for {
		if prompt {
			if text.Len() == 0 {
				fmt.Fprint(out, "deox> ")
			} else {
				fmt.Fprint(out, "...   ")
			}
		}
		var rd read
		select {
		case rd = <-lines:
		case <-intr:
			text.Reset()
			fmt.Fprintln(out)
			continue
		}
		eof := rd.err != nil
		line := strings.TrimRight(rd.line, "\r\n")
		if text.Len() == 0 && strings.HasPrefix(strings.TrimSpace(line), ":") {
			if !command(s, strings.TrimSpace(line), out, errs) {
				return
			}
			drain(intr)
			if eof {
				break
			}
			continue
		}
		final := eof || (text.Len() > 0 && strings.TrimSpace(line) == "")
		if line != "" || text.Len() > 0 {
			text.WriteString(line + "\n")
		}
		rep := s.Eval(text.String(), final)
		drain(intr)
		if !rep.More {
			text.Reset()
			show(rep, out, errs)
		}
		if eof {
			break
		}
	}
	if prompt {
		fmt.Fprintln(out)
	}
}

// drain drops the interrupts that came while an input ran: the host had
// them.
func drain(intr <-chan os.Signal) {
	for {
		select {
		case <-intr:
		default:
			return
		}
	}
}

func show(rep Reply, out, errs io.Writer) {
	for _, l := range rep.Lines {
		fmt.Fprintln(out, l)
	}
	for _, e := range rep.Errors {
		fmt.Fprintln(errs, e)
	}
}

// command runs a line that starts with a colon, and reports whether the
// session goes on.
func command(s *Session, line string, out, errs io.Writer) bool {
	name, arg, _ := strings.Cut(line, " ")
	arg = strings.TrimSpace(arg)
	switch name {
	case ":quit", ":q":
		return false
	case ":help":
		fmt.Fprint(out, help)
	case ":reset":
		s.Reset()
	case ":replay":
		show(s.Replay(), out, errs)
	case ":type", ":t":
		show(s.Type(arg), out, errs)
	case ":list":
		src, err := s.Source()
		if err != nil {
			fmt.Fprintln(errs, err)
			break
		}
		fmt.Fprint(out, src)
	case ":save":
		if arg == "" {
			fmt.Fprintln(errs, ":save takes the name of the file to write, such as :save session.dx")
			break
		}
		src, err := s.Source()
		if err == nil {
			err = os.WriteFile(arg, []byte(src), 0o644)
		}
		if err != nil {
			fmt.Fprintln(errs, err)
		}
	default:
		fmt.Fprintf(errs, "%s is not a command; :help lists them\n", name)
	}
	return true
}
