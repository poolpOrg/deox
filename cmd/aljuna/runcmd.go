package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// runCommand is `aljuna run [-fast|-O] [-backend=c|llvm] PATH [ARG...]`:
// build the package at PATH for this machine and run it. The build is
// the one `aljuna build` does, fast unless -O says otherwise, so its
// objects and its executable come from the cache when nothing changed.
func runCommand(args []string) int {
	const usageLine = "usage: aljuna run [-fast|-O] [-j N] [-backend=c|llvm] PATH [ARG...]"
	flagMode := ""
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		m := ""
		switch args[0] {
		case "-fast":
			m = "fast"
		case "-O", "-release":
			m = "release"
		}
		if v, n, ok := flagValue(args, "-j"); ok {
			j, err := strconv.Atoi(v)
			if err != nil || j < 1 {
				fmt.Fprintf(os.Stderr, "aljuna run: -j takes the number of C units to compile at once, 1 or more; got %q\n", v)
				return 2
			}
			jobs = j
			args = args[n:]
			continue
		}
		v, ok := strings.CutPrefix(args[0], "-backend=")
		switch {
		case m != "" && flagMode != "" && m != flagMode:
			fmt.Fprintf(os.Stderr, "aljuna run: %s asks for a %s build and an earlier flag for a %s one; give one of -fast and -O\n", args[0], m, flagMode)
			return 2
		case m != "":
			flagMode = m
		case !ok || (v != "c" && v != "llvm"):
			fmt.Fprintf(os.Stderr, "aljuna run: unknown flag %s; the arguments of the program come after PATH\n%s\n", args[0], usageLine)
			return 2
		default:
			backend = v
		}
		args = args[1:]
	}
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usageLine)
		return 2
	}
	mode, err := buildMode("run", flagMode)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	t, err := targetFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if !t.IsHost() {
		fmt.Fprintf(os.Stderr, "aljuna run builds the program and runs it, so its target can only be this machine, not %s ($ALJUNA_OS/$ALJUNA_ARCH); build with `aljuna build -target %s` and run the program there\n", t, t)
		return 2
	}
	sysroot = os.Getenv("ALJUNA_SYSROOT")
	name := args[0]
	st, err := os.Stat(name)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	var src []byte // nil for a directory
	if !st.IsDir() {
		if src, err = os.ReadFile(name); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	// A file of this run alone: two runs of one program must not write
	// the executable the other is running.
	dir := filepath.Join(cacheDir(), "run")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "aljuna run: %v\n", err)
		return 1
	}
	// Under the name the system runs a program by: .exe on Windows.
	bin := filepath.Join(dir, fmt.Sprintf("run-%d-%d", os.Getpid(), time.Now().UnixNano())+t.ExeSuffix())
	defer os.Remove(bin)
	build(name, bin, src, false, false, mode == "fast", nil)
	// An executable copied out of the cache keeps the mode the
	// placeholder was created with.
	if err := os.Chmod(bin, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "aljuna run: %v\n", err)
		return 1
	}

	cmd := exec.Command(bin, args[1:]...)
	// The program is named as it would be had it been built in place.
	abs, _ := filepath.Abs(name)
	cmd.Args[0] = strings.TrimSuffix(filepath.Base(abs), ".aj")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	// An interrupt from the terminal reaches the program as well; what
	// it does with it decides, and this process waits to report it.
	signal.Ignore(os.Interrupt)
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exit):
		if code := exit.ExitCode(); code >= 0 {
			return code
		}
		// Ended by a signal: what a shell reports for it.
		return 128 + signalNumber(exit)
	}
	fmt.Fprintf(os.Stderr, "aljuna run: %v\n", err)
	return 1
}

// signalNumber is the signal that ended a program, 0 when none did.
func signalNumber(e *exec.ExitError) int {
	if ws, ok := e.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return int(ws.Signal())
	}
	return 0
}

// completionCommand is `aljuna completion (bash|zsh|fish)`.
func completionCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(stderr, "usage: aljuna completion (bash|zsh|fish)")
		return 2
	}
	script, err := completionScript(args[0])
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	io.WriteString(stdout, script)
	return 0
}

// completionWords returns the command names in the table's order and,
// for each, the words that may follow it: its flags and subcommands.
func completionWords() ([]string, map[string][]string) {
	var names []string
	words := map[string][]string{}
	for _, c := range commands {
		if _, seen := words[c.name]; !seen {
			names = append(names, c.name)
			words[c.name] = nil
		}
		words[c.name] = append(words[c.name], c.flags...)
	}
	// help completes to the commands.
	words["help"] = append([]string{}, names...)
	return names, words
}

// completionScript writes the completion script of a shell from the
// command table: the commands first, then each command's flags, and
// files everywhere else.
func completionScript(shell string) (string, error) {
	names, words := completionWords()
	var b strings.Builder
	switch shell {
	case "bash":
		b.WriteString("# bash completion for aljuna; eval \"$(aljuna completion bash)\"\n_aljuna() {\n\tlocal cur=${COMP_WORDS[COMP_CWORD]} words=\n\tif [ \"$COMP_CWORD\" -eq 1 ]; then\n")
		fmt.Fprintf(&b, "\t\twords=%q\n", strings.Join(names, " "))
		b.WriteString("\telse\n\t\tcase ${COMP_WORDS[1]} in\n")
		for _, n := range names {
			if len(words[n]) > 0 {
				fmt.Fprintf(&b, "\t\t%s) words=%q ;;\n", n, strings.Join(words[n], " "))
			}
		}
		b.WriteString("\t\tesac\n\tfi\n\tcompopt -o nospace 2>/dev/null\n\tlocal IFS=$' \\t\\n' w\n\tCOMPREPLY=()\n\tfor w in $(compgen -W \"$words\" -- \"$cur\"); do\n\t\tcase $w in\n\t\t*=) COMPREPLY+=(\"$w\") ;;\n\t\t*) COMPREPLY+=(\"$w \") ;;\n\t\tesac\n\tdone\n\tif [ \"$COMP_CWORD\" -gt 1 ] && [ \"${cur#-}\" = \"$cur\" ]; then\n\t\tcompopt +o nospace 2>/dev/null\n\t\tCOMPREPLY+=($(compgen -f -- \"$cur\"))\n\tfi\n}\ncomplete -o filenames -F _aljuna aljuna\n")
	case "zsh":
		b.WriteString("#compdef aljuna\n# zsh completion for aljuna; save as _aljuna in a directory of $fpath\n_aljuna() {\n\tlocal -a cmds flags\n\tif (( CURRENT == 2 )); then\n\t\tcmds=(\n")
		for _, c := range commands {
			// One entry per name: the first line of its first row.
			if firstOf(c) {
				fmt.Fprintf(&b, "\t\t\t%s\n", zshQuote(c.name+":"+c.lines[0]))
			}
		}
		b.WriteString("\t\t)\n\t\t_describe 'command' cmds\n\t\treturn\n\tfi\n\tcase ${words[2]} in\n")
		for _, n := range names {
			if len(words[n]) > 0 {
				fmt.Fprintf(&b, "\t%s) flags=(%s) ;;\n", n, strings.Join(words[n], " "))
			}
		}
		b.WriteString("\tesac\n\tcompadd -S '' -- ${(M)flags:#*=}\n\tcompadd -- ${flags:#*=}\n\t_files\n}\n_aljuna \"$@\"\n")
	case "fish":
		b.WriteString("# fish completion for aljuna; save as ~/.config/fish/completions/aljuna.fish\n")
		for _, c := range commands {
			if firstOf(c) {
				fmt.Fprintf(&b, "complete -c aljuna -n __fish_use_subcommand -f -a %s -d %s\n", c.name, fishQuote(c.lines[0]))
			}
		}
		for _, n := range names {
			ws := append([]string{}, words[n]...)
			sort.Strings(ws)
			for _, w := range ws {
				switch {
				case strings.HasPrefix(w, "-") && strings.Contains(w, "="):
					// -name=value: fish completes the whole word.
					fmt.Fprintf(&b, "complete -c aljuna -n '__fish_seen_subcommand_from %s' -a %s\n", n, fishQuote(w))
				case strings.HasPrefix(w, "-"):
					fmt.Fprintf(&b, "complete -c aljuna -n '__fish_seen_subcommand_from %s' -o %s\n", n, strings.TrimPrefix(w, "-"))
				default:
					fmt.Fprintf(&b, "complete -c aljuna -n '__fish_seen_subcommand_from %s' -f -a %s\n", n, w)
				}
			}
		}
	default:
		return "", fmt.Errorf("aljuna completion: no completion for %q; the shells are bash, zsh and fish", shell)
	}
	return b.String(), nil
}

// firstOf reports whether c is the first row of the table with its name.
func firstOf(c command) bool {
	for i := range commands {
		if commands[i].name == c.name {
			return commands[i].args == c.args
		}
	}
	return false
}

// zshQuote and fishQuote quote a word for the shell: single quotes, with
// the quote itself spelled as each shell wants it.
func zshQuote(s string) string  { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
func fishQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `\'`) + "'" }
