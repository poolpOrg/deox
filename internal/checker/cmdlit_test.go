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
	// In parallel (#2352): a Check shares no state (TestConcurrent), and it sets none.
	t.Parallel()
	for _, c := range []struct{ lit, want string }{
		{`process.command("tar -czf {out} -C {dir} {..files}")`, `"tar" "-czf" "{out}" "-C" "{dir}" "{..files}"`},
		{`process.command("git rev-parse --short HEAD")`, `"git" "rev-parse" "--short" "HEAD"`},
		{`process.command("  ls	-l  ")`, `"ls" "-l"`},
		{`process.command("rsync --out={path} {host}:/srv/backup/")`, `"rsync" "--out={path}" "{host}:/srv/backup/"`},
		{`process.command("awk '{print $1}' {file}")`, `"awk" "{print $1}" "{file}"`},
		{`process.command("echo 'a b' '' it\'s \"q\" a\tb")`, `"echo" "a b" "" "it's" "\"q\"" "a\tb"`},
		{`process.command("echo 'say \"hi\"' 'x\y'")`, `"echo" "say \"hi\"" "x\\y"`},
		{`process.command("echo {{}} {{x}}")`, `"echo" "{}" "{x}"`},
		{`process.command("LC_ALL=C sort -u {file}")`, `env "LC_ALL=C" "sort" "-u" "{file}"`},
		{`process.command("A=1 _B={v} env X=y")`, `env "A=1" env "_B={v}" "env" "X=y"`},
		{`process.command("'A=1' env")`, `"A=1" "env"`},
		{`process.command("{editor} {file}")`, `"{editor}" "{file}"`},
		{`process.command("chmod {mode:o} {path}")`, `"chmod" "{mode:o}" "{path}"`},
		{`process.command("journalctl -u app --since today | grep -c ERROR")`, `"journalctl" "-u" "app" "--since" "today" | "grep" "-c" "ERROR"`},
		{`process.command("pg_dump {db} > {path} 2>> {log}")`, `"pg_dump" "{db}" > "{path}" 2>> "{log}"`},
		{`process.command("make 2>&1 | tee build.log")`, `"make" 2>&1 | "tee" "build.log"`},
		{`process.command("make > {log} 2>&1")`, `"make" > "{log}" 2>&1`},
		{`process.command("grep x 2>/dev/null <in.txt >>out.txt")`, `"grep" "x" 2> "/dev/null" < "in.txt" >> "out.txt"`},
		{`process.command("echo a2>f")`, `"echo" "a2" > "f"`},
		{`process.command("echo '2>f' 2 '|' '<'")`, `"echo" "2>f" "2" "|" "<"`},
		{`process.command("a|b|c")`, `"a" | "b" | "c"`},
		{`process.command("echo x={..xs}")`, ``},
		{`process.command("echo ~x a~ a#b")`, ``},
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

	head := "import \"os\"\nimport \"os/process\"\n\nfn main() -> Result[(), Error] {\n    let files = [string][]\n    let log = \"build.log\"\n    let n = 3\n    let p = "
	for _, c := range []struct{ lit, want string }{
		{`process.command("ls *.log")`, "8:33: `*` in a command literal is not expanded, since no shell runs; to pass it as it is, quote it: '*.log'; to match files, interpolate them: {..os.glob(\"*.log\")?}"},
		{`process.command("ls a?")`, "8:34: `?` in a command literal is not expanded, since no shell runs; to pass it as it is, quote it: 'a?'; to match files, interpolate them: {..os.glob(\"a?\")?}"},
		{`process.command("ls [ab]")`, "8:33: `[` in a command literal is not expanded, since no shell runs; to pass it as it is, quote it: '[ab]'; to match files, interpolate them: {..os.glob(\"[ab]\")?}"},
		{`process.command("make && make install")`, "8:35: `&&` joins two commands, and a command literal is one pipeline; write two statements, process.command(\"make\").run()? then process.command(\"make install\").run()?"},
		{`process.command("make || true")`, "8:35: `||` runs a second command when the first fails, and a command literal is one pipeline; write if process.command(\"make\").status()? != 0 { process.command(\"true\").run()? }"},
		{`process.command("make; make install")`, "8:34: `;` ends a command in sh, and a command literal is one pipeline; write two statements, process.command(\"make\").run()? then process.command(\"make install\").run()?"},
		{`process.command("sleep 1 &")`, "8:38: `&` runs a command in the background in sh, and no shell runs; quote it to pass it as it is, '&', or run the pipeline in a task of its own"},
		{`process.command("echo $HOME")`, "8:35: `$HOME` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '$HOME'"},
		{`process.command("echo $(date)")`, "8:35: `$(...)` substitutes a command's output in sh, and no shell runs; run it first, let out = process.command(\"...\").output()?, and interpolate {out}"},
		{`process.command("echo ${HOME}")`, "8:35: `${HOME}` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '${HOME}'"},
		{`process.command("echo $")`, "8:35: `$` is not expanded; quote it to pass it as it is: '$'"},
		{"process.command(\"echo `date`\")", "8:35: `` ` `` substitutes a command's output in sh, and no shell runs; run it first, let out = process.command(\"...\").output()?, and interpolate {out}"},
		{`process.command("echo (a)")`, "8:35: `(` groups commands in sh, and no shell runs; quote it to pass it as it is: '('"},
		{`process.command("cat ~/.profile")`, "8:34: `~` is not expanded; write {os.env(\"HOME\") or \"\"}, or quote it to pass it as it is: '~'"},
		{`process.command("echo #x")`, "8:35: `#` starts a comment in sh; quote it to pass it as it is: '#'"},
		{`process.command("tar {files}")`, "8:35: files is a List[string], which is several arguments; write {..files}"},
		{`process.command("tar pre{..files}")`, "8:37: {..files} must be a word of its own; to prefix each element, build the list first"},
		{`process.command("tar {..files}x")`, "8:43: {..files} must be a word of its own; to prefix each element, build the list first"},
		{`process.command("echo {..n}")`, "8:38: {..n} spreads a list, an array or a slice into arguments, and n is a int; write {n} for one argument"},
		{`process.command("{..files} x")`, "8:30: {..files} cannot be the program: the program is one word; write it on its own before the arguments"},
		{`process.command("echo {main}")`, "8:36: cannot pass a value of type fn() -> ()! as an argument; an argument is a number, a string, or a value with a format() -> string method"},
		{`process.command("make 2>&1 > {log}")`, "8:35: `2>&1` before `> {log}` means one thing in sh and another nowhere else; write `> {log} 2>&1` for both streams in the file"},
		{`process.command("make 2>&1 2>&1")`, "8:40: standard error is redirected twice in this command; keep one of 2>&1 and 2>&1"},
		{`process.command("make > a > b")`, "8:39: standard output is redirected twice in this command; keep one of > and >"},
		{`process.command("make 2>&2")`, "8:35: only 2>&1 joins standard error to another stream: standard error goes to a file, to standard output, or to this program's own"},
		{`process.command("make >&2")`, "8:35: `>&` is not read: standard output goes to a file, the next stage, or this program's own; to join standard error to it, write 2>&1"},
		{`process.command("make |& tee")`, "8:35: `|&` is not read; write 2>&1 | to send standard error down the pipe too"},
		{`process.command("cat <<EOF")`, "8:34: a here-document is not read; give the text to the first stage with .input(text)"},
		{`process.command("make >")`, "8:35: `>` needs a path after it: write > {path}"},
		{`process.command("make > {..files}")`, "8:37: the path after `>` is one word; write {files}"},
		{`process.command("a | | b")`, "8:34: `|` needs a command on each side"},
		{`process.command("a |")`, "8:32: `|` needs a command on each side"},
		{`process.command("X=1")`, "8:33: this command literal sets a variable or a stream but names no program; write the program after them"},
		{`process.command("")`, "8:30: a command literal is a command; write the program and its arguments between the quotes"},
		{`process.command("echo 'x")`, "8:35: this ' is not closed; end the quoted text with another '"},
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
		{"fn main() {\n    let p = process.command(\"ls\")\n}\n", "2:13: process.command(\"...\") is a command literal, a process.Pipeline; add import \"os/process\""},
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

fn (h: Host) format() -> string { return h.name }

fn main() -> Result[(), Error] {
    let cmd = "ls"
    let xs = ["a", "b"]
    let ns = [int][]
    let h = Host{ name: "backup" }
    let p: proc.Pipeline = proc.command("{cmd} -l {..xs} {..ns} {h}:/srv {1.5} {true} {'r'} {..xs[1..]}")
    p.run()?
    println(cmd)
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
		{`process.command("sh -c {x}")`, "7:28: {x}: sh -c runs this argument as a script, where a shell splits and expands; quote it for a POSIX shell, {process.quote(x)}"},
		{`process.command("/bin/bash -ec {f"ls {x}"}")`, `{f"ls {x}"}: bash -c runs this argument`},
		{`process.command("sudo -u app sh -c {x}")`, "{x}: sh -c runs"},
		{`process.command("ssh {h} {x}")`, "{x}: ssh joins the arguments after the host"},
		{`process.command("ssh -p 2222 -o BatchMode=yes {h} ls {..xs}")`, "{..xs}: ssh joins the arguments after the host into a command line that the remote shell splits and expands; quote each element for a POSIX shell with process.quote"},
		{`process.command("sh -c 'echo hi'")`, ""},
		{`process.command("sh -c 'echo $1' sh {x}")`, ""},
		{`process.command("sh -c {process.quote(x)}")`, ""},
		{`process.command("sh -c {f"ls {process.quote(x)} {process.quote(h)}"}")`, ""},
		{`process.command("ssh {h} ls {process.quote(x)}")`, ""},
		{`process.command("ssh {h}")`, ""},
		{`process.command("echo sh {x}")`, ""},
		{`process.command("grep -c {x} f")`, ""},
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

// TestCommandLiteralSpelling: process.command with one argument is the
// command literal, under any name os/process is imported as; with one
// argument that is not a literal written in place it is refused, with
// the reason; the old spelling cmd"..." is refused with the new one;
// process.command(cmd, args) is still a Command; and a method command
// on another value is an ordinary call, its string a plain one.
func TestCommandLiteralSpelling(t *testing.T) {
	head := "import p \"os/process\"\n\nstruct Db { name: string }\n\nfn (d: Db) command(q: string) -> string { return q }\n\nfn main() -> Result[(), Error] {\n    let x = \"ls\"\n    let d = Db{ name: \"db\" }\n    "
	for _, c := range []struct{ body, want string }{
		{`let a: p.Pipeline = p.command("ls -l {x}")`, ""},
		{`let a: p.Command = p.command("ls", [string][])`, ""},
		{`let a: string = d.command("select '{x}' {{}}")`, ""},
		{`let a: string = d.command("{x}")`, ""},
		{`let a = p.command(x)`, "10:23: p.command with one argument is a command literal: the argument is a string literal written in place, which is split into words at compile time so that each value stays one argument; for a command built at run time, use p.command(cmd, args)"},
		{`let a = p.command(f"ls {x}")`, "10:23: p.command with one argument is a command literal"},
		{`let a = p.command("ls " + x)`, "10:23: p.command with one argument is a command literal"},
		{`let a = p.command("echo }")`, "10:23: unmatched '}' in command literal; write '}}' for a literal brace"},
		{`let a = cmd"ls"`, "10:13: a command literal is written process.command(\"...\"), with os/process imported; cmd\"...\" is its old spelling"},
		{`let a: string = d.command("{f("a")}")`, "10:31: this string is read as a command literal's text"},
		{`let a: string = d.command("select {a b}")`, ""},
		{`let a = p.command("echo {a b}")`, "10:23: in command literal: "},
	} {
		src := head + c.body + "\n    discard a\n    return Ok\n}\n"
		_, errs := Check(Config{StdRoot: stdRoot}, "cmd.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		switch {
		case c.want == "" && len(got) != 0:
			t.Errorf("%s: %v", c.body, got)
		case c.want != "" && (len(got) == 0 || !strings.HasPrefix(got[0], c.want)):
			t.Errorf("%s:\n got %q\nwant %q", c.body, got, c.want)
		}
	}
}
