package checker

import (
	"fmt"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/ast"
	"github.com/poolpOrg/deox/internal/parser"
)

// describeCmd writes the stages of a command literal: each stage's
// variables, program, arguments and redirections, its words quoted,
// with an interpolation as {x} or {..xs} in them.
func describeCmd(raw string, stages []*cmdStage) string {
	word := func(it *cmdItem) string {
		var sb strings.Builder
		for _, p := range it.pieces {
			if p.part == nil {
				sb.WriteString(p.text)
				continue
			}
			sb.WriteString(cmdPartText(raw, p.part))
		}
		return fmt.Sprintf("%q", sb.String())
	}
	var out []string
	for _, st := range stages {
		var ws []string
		for _, it := range st.env {
			ws = append(ws, "env "+word(it))
		}
		ws = append(ws, word(st.program))
		for _, it := range st.args {
			ws = append(ws, word(it))
		}
		for _, r := range st.redirect {
			if r.path == nil {
				ws = append(ws, cmdOpText[r.op])
			} else {
				ws = append(ws, cmdOpText[r.op]+" "+word(r.path))
			}
		}
		out = append(out, strings.Join(ws, " "))
	}
	return strings.Join(out, " | ")
}

// parseCmd parses one command literal.
func parseCmd(t *testing.T, lit string) *ast.CmdLit {
	t.Helper()
	f, err := parser.ParseFile("cmd.dx", []byte("fn f() {\n    let p = "+lit+"\n}\n"))
	if err != nil {
		t.Fatalf("%s: %v", lit, err)
	}
	return f.Decls[0].(*ast.FuncDecl).Body.Stmts[0].(*ast.LetStmt).Value.(*ast.CmdLit)
}

// TestCmdLiterals checks how command literals split into stages,
// arguments and redirections (docs/commands.md), and every error the
// checker gives for one, with its fix.
func TestCmdLiterals(t *testing.T) {
	for _, c := range []struct{ lit, want string }{
		{`cmd"tar -czf {out} -C {dir} {..files}"`, `"tar" "-czf" "{out}" "-C" "{dir}" "{..files}"`},
		{`cmd"git rev-parse --short HEAD"`, `"git" "rev-parse" "--short" "HEAD"`},
		{`cmd"  ls	-l  "`, `"ls" "-l"`},
		{`cmd"rsync --out={path} {host}:/srv/backup/"`, `"rsync" "--out={path}" "{host}:/srv/backup/"`},
		{`cmd"awk '{print $1}' {file}"`, `"awk" "{print $1}" "{file}"`},
		{`cmd"echo 'a b' '' it\'s \"q\" a\tb"`, `"echo" "a b" "" "it's" "\"q\"" "a\tb"`},
		{`cmd"echo 'say \"hi\"' 'x\y'"`, `"echo" "say \"hi\"" "x\\y"`},
		{`cmd"echo {{}} {{x}}"`, `"echo" "{}" "{x}"`},
		{`cmd"LC_ALL=C sort -u {file}"`, `env "LC_ALL=C" "sort" "-u" "{file}"`},
		{`cmd"A=1 _B={v} env X=y"`, `env "A=1" env "_B={v}" "env" "X=y"`},
		{`cmd"'A=1' env"`, `"A=1" "env"`},
		{`cmd"{editor} {file}"`, `"{editor}" "{file}"`},
		{`cmd"chmod {mode:o} {path}"`, `"chmod" "{mode:o}" "{path}"`},
		{`cmd"journalctl -u app --since today | grep -c ERROR"`, `"journalctl" "-u" "app" "--since" "today" | "grep" "-c" "ERROR"`},
		{`cmd"pg_dump {db} > {path} 2>> {log}"`, `"pg_dump" "{db}" > "{path}" 2>> "{log}"`},
		{`cmd"make 2>&1 | tee build.log"`, `"make" 2>&1 | "tee" "build.log"`},
		{`cmd"make > {log} 2>&1"`, `"make" > "{log}" 2>&1`},
		{`cmd"grep x 2>/dev/null <in.txt >>out.txt"`, `"grep" "x" 2> "/dev/null" < "in.txt" >> "out.txt"`},
		{`cmd"echo a2>f"`, `"echo" "a2" > "f"`},
		{`cmd"echo '2>f' 2 '|' '<'"`, `"echo" "2>f" "2" "|" "<"`},
		{`cmd"a|b|c"`, `"a" | "b" | "c"`},
		{`cmd"echo x={..xs}"`, ``},
		{`cmd"echo ~x a~ a#b"`, ``},
	} {
		e := parseCmd(t, c.lit)
		items, errs := splitCmd(e)
		var stages []*cmdStage
		if len(errs) == 0 {
			stages, errs = cmdStages(e.Raw, items)
		}
		got := ""
		if len(errs) == 0 {
			got = describeCmd(e.Raw, stages)
		}
		if c.want == "" {
			// A case that must be an error, checked with its message
			// below; here only that it is one.
			continue
		}
		if got != c.want || len(errs) != 0 {
			t.Errorf("%s:\n got %s %v\nwant %s", c.lit, got, errs, c.want)
		}
	}

	head := "import \"os\"\nimport \"os/process\"\n\nfn main() -> Result[(), Error] {\n    let files = List[string]()\n    let log = \"build.log\"\n    let n = 3\n    let p = "
	for _, c := range []struct{ lit, want string }{
		{`cmd"ls *.log"`, "8:20: `*` in a cmd literal is not expanded, since no shell runs; to pass it as it is, quote it: '*.log'; to match files, interpolate them: {..os.glob(\"*.log\")?}"},
		{`cmd"ls a?"`, "8:21: `?` in a cmd literal is not expanded, since no shell runs; to pass it as it is, quote it: 'a?'; to match files, interpolate them: {..os.glob(\"a?\")?}"},
		{`cmd"ls [ab]"`, "8:20: `[` in a cmd literal is not expanded, since no shell runs; to pass it as it is, quote it: '[ab]'; to match files, interpolate them: {..os.glob(\"[ab]\")?}"},
		{`cmd"make && make install"`, "8:22: `&&` joins two commands, and a cmd literal is one pipeline; write two statements, cmd\"make\".run()? then cmd\"make install\".run()?"},
		{`cmd"make || true"`, "8:22: `||` runs a second command when the first fails, and a cmd literal is one pipeline; write if cmd\"make\".status()? != 0 { cmd\"true\".run()? }"},
		{`cmd"make; make install"`, "8:21: `;` ends a command in sh, and a cmd literal is one pipeline; write two statements, cmd\"make\".run()? then cmd\"make install\".run()?"},
		{`cmd"sleep 1 &"`, "8:25: `&` runs a command in the background in sh, and no shell runs; quote it to pass it as it is, '&', or run the pipeline in a task of its own"},
		{`cmd"echo $HOME"`, "8:22: `$HOME` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '$HOME'"},
		{`cmd"echo $(date)"`, "8:22: `$(...)` substitutes a command's output in sh, and no shell runs; run it first, let out = cmd\"...\".output()?, and interpolate {out}"},
		{`cmd"echo ${HOME}"`, "8:22: `${HOME}` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '${HOME}'"},
		{`cmd"echo $"`, "8:22: `$` is not expanded; quote it to pass it as it is: '$'"},
		{"cmd\"echo `date`\"", "8:22: `` ` `` substitutes a command's output in sh, and no shell runs; run it first, let out = cmd\"...\".output()?, and interpolate {out}"},
		{`cmd"echo (a)"`, "8:22: `(` groups commands in sh, and no shell runs; quote it to pass it as it is: '('"},
		{`cmd"cat ~/.profile"`, "8:21: `~` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '~'"},
		{`cmd"echo #x"`, "8:22: `#` starts a comment in sh; quote it to pass it as it is: '#'"},
		{`cmd"tar {files}"`, "8:22: files is a List[string], which is several arguments; write {..files}"},
		{`cmd"tar pre{..files}"`, "8:24: {..files} must be a word of its own; to prefix each element, build the list first"},
		{`cmd"tar {..files}x"`, "8:30: {..files} must be a word of its own; to prefix each element, build the list first"},
		{`cmd"echo {..n}"`, "8:25: {..n} spreads a list, an array or a slice into arguments, and n is a int; write {n} for one argument"},
		{`cmd"{..files} x"`, "8:17: {..files} cannot be the program: the program is one word; write it on its own before the arguments"},
		{`cmd"echo {main}"`, "8:23: cannot pass a value of type fn() -> Result[(), Error] as an argument; an argument is a number, a string, or a value with a format() -> string method"},
		{`cmd"make 2>&1 > {log}"`, "8:22: `2>&1` before `> {log}` means one thing in sh and another nowhere else; write `> {log} 2>&1` for both streams in the file"},
		{`cmd"make 2>&1 2>&1"`, "8:27: standard error is redirected twice in this command; keep one of 2>&1 and 2>&1"},
		{`cmd"make > a > b"`, "8:26: standard output is redirected twice in this command; keep one of > and >"},
		{`cmd"make 2>&2"`, "8:22: only 2>&1 joins standard error to another stream: standard error goes to a file, to standard output, or to this program's own"},
		{`cmd"make >&2"`, "8:22: `>&` is not read: standard output goes to a file, the next stage, or this program's own; to join standard error to it, write 2>&1"},
		{`cmd"make |& tee"`, "8:22: `|&` is not read; write 2>&1 | to send standard error down the pipe too"},
		{`cmd"cat <<EOF"`, "8:21: a here-document is not read; give the text to the first stage with .input(text)"},
		{`cmd"make >"`, "8:22: `>` needs a path after it: write > {path}"},
		{`cmd"make > {..files}"`, "8:24: the path after `>` is one word; write {files}"},
		{`cmd"a | | b"`, "8:21: `|` needs a command on each side"},
		{`cmd"a |"`, "8:19: `|` needs a command on each side"},
		{`cmd"X=1"`, "8:20: this cmd literal sets a variable or a stream but names no program; write the program after them"},
		{`cmd""`, "8:17: a cmd literal is a command; write the program and its arguments between the quotes"},
		{`cmd"echo 'x"`, "8:22: this ' is not closed; end the quoted text with another '"},
	} {
		src := head + c.lit + "\n    discard p\n    return Ok\n}\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "cmd.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.lit, got, c.want)
		}
	}

	// Without os/process imported.
	for _, c := range []struct{ src, want string }{
		{"fn main() {\n    let p = cmd\"ls\"\n}\n", "2:13: a cmd literal is a process.Pipeline; add import \"os/process\""},
	} {
		_, errs := Check(Config{StdRoot: stdRoot}, "cmd.dx", []byte(c.src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%q:\n got %q\nwant %q", c.src, got, c.want)
		}
	}
}

// TestCmdLiteralChecks checks literals that are accepted: under an
// alias, with values of each kind, and with cmd still a name.
func TestCmdLiteralChecks(t *testing.T) {
	src := `import proc "os/process"

struct Host { name: string }

fn (h: Host) format() -> string { return h.name.copy() }

fn main() -> Result[(), Error] {
    let cmd = "ls"
    let xs = ["a", "b"]
    let ns = List[int]()
    let h = Host{ name: "backup" }
    let p: proc.Pipeline = cmd"{cmd} -l {..xs} {..ns} {h}:/srv {1.5} {true} {'r'} {..xs[1..]}"
    p.run()?
    print(cmd)
    return Ok
}
`
	if _, errs := Check(Config{StdRoot: stdRoot}, "cmd.dx", []byte(src)); len(errs) != 0 {
		t.Fatal(errs)
	}
}

// TestCmdShellLint: an interpolation that a shell within splits, the
// script of sh -c and what ssh runs on the host, is a warning that names
// process.quote, and the build goes on; one quoted with process.quote,
// alone or in an f-string, the host of ssh, the arguments after the
// script, and a script that is the literal's own text are not.
func TestCmdShellLint(t *testing.T) {
	for _, c := range []struct {
		lit  string
		want string // the warning, "" for none
	}{
		{`cmd"sh -c {x}"`, "7:15: {x}: sh -c runs this argument as a script, where a shell splits and expands; quote it for a POSIX shell, {process.quote(x)}"},
		{`cmd"/bin/bash -ec {f"ls {x}"}"`, `{f"ls {x}"}: bash -c runs this argument`},
		{`cmd"sudo -u app sh -c {x}"`, "{x}: sh -c runs"},
		{`cmd"ssh {h} {x}"`, "{x}: ssh joins the arguments after the host"},
		{`cmd"ssh -p 2222 -o BatchMode=yes {h} ls {..xs}"`, "{..xs}: ssh joins the arguments after the host into a command line that the remote shell splits and expands; quote each element for a POSIX shell with process.quote"},
		{`cmd"sh -c 'echo hi'"`, ""},
		{`cmd"sh -c 'echo $1' sh {x}"`, ""},
		{`cmd"sh -c {process.quote(x)}"`, ""},
		{`cmd"sh -c {f"ls {process.quote(x)} {process.quote(h)}"}"`, ""},
		{`cmd"ssh {h} ls {process.quote(x)}"`, ""},
		{`cmd"ssh {h}"`, ""},
		{`cmd"echo sh {x}"`, ""},
		{`cmd"grep -c {x} f"`, ""},
	} {
		src := "import \"os/process\"\n\nfn main() -> Result[(), Error] {\n    let x = \"a\"\n    let h = \"b\"\n    let xs = [\"c\"]\n    " + c.lit + ".run()?\n    return Ok\n}\n"
		info, errs := Check(Config{StdRoot: stdRoot}, "lint.dx", []byte(src))
		if len(errs) != 0 {
			t.Errorf("%s: %v", c.lit, errs)
			continue
		}
		var got []string
		for _, w := range info.Warnings {
			got = append(got, fmt.Sprintf("%s: %s", w.Pos, w.Msg))
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: warned %v", c.lit, got)
		case c.want != "" && (len(got) != 1 || !strings.Contains(got[0], c.want)):
			t.Errorf("%s: warnings %v, want one with %q", c.lit, got, c.want)
		}
	}
}
