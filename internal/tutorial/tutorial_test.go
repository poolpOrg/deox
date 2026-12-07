package tutorial

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

// docsRoot is the documentation tree the test reads, from this package.
const docsRoot = "../../docs"

var update = flag.Bool("update", false, "rewrite the blocks of the pages from their files and from what the compiler and the programs print")

// edits collects, under -update, the new text of blocks by page and by
// the line of their opening fence.
type edits struct {
	mu sync.Mutex
	by map[string]map[int]string
}

func (e *edits) set(b block, text string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.by == nil {
		e.by = map[string]map[int]string{}
	}
	if e.by[b.page] == nil {
		e.by[b.page] = map[int]string{}
	}
	e.by[b.page][b.line] = text
}

// apply rewrites the pages: each block that has an edit gets its text.
func (e *edits) apply(t *testing.T) {
	t.Helper()
	for page, at := range e.by {
		data, err := os.ReadFile(page)
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		skipping := false
		for i, line := range strings.SplitAfter(string(data), "\n") {
			if skipping {
				if strings.TrimRight(line, "\n") != "```" {
					continue
				}
				skipping = false
			} else if text, ok := at[i+1]; ok {
				out.WriteString(line)
				out.WriteString(text)
				skipping = true
				continue
			}
			out.WriteString(line)
		}
		if err := os.WriteFile(page, []byte(out.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A block is one fenced block of a page.
type block struct {
	page  string            // path of the Markdown file
	line  int               // line of the opening fence
	lang  string            // first word after the fence
	words []string          // the bare words that follow it
	attrs map[string]string // and the key=value ones
	text  string            // the lines between the fences, each with its newline
}

func (b block) where() string { return fmt.Sprintf("%s:%d", b.page, b.line) }

func (b block) has(word string) bool {
	for _, w := range b.words {
		if w == word {
			return true
		}
	}
	return false
}

// dir is the directory the block's paths are relative to.
func (b block) dir() string { return filepath.Dir(b.page) }

// pages lists the Markdown files under the documentation tree.
func pages(t *testing.T) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(docsRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && strings.HasSuffix(path, ".md") {
			out = append(out, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("listing %s: %v", docsRoot, err)
	}
	if len(out) < 10 {
		t.Fatalf("only %d pages under %s: the tutorial is missing", len(out), docsRoot)
	}
	sort.Strings(out)
	return out
}

// blocks parses the fenced blocks of a page.
func blocks(t *testing.T, page string) []block {
	t.Helper()
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}
	var out []block
	var cur *block
	for i, line := range strings.SplitAfter(string(data), "\n") {
		trimmed := strings.TrimRight(line, "\n")
		switch {
		case cur == nil && strings.HasPrefix(trimmed, "```"):
			fields := strings.Fields(strings.TrimPrefix(trimmed, "```"))
			cur = &block{page: page, line: i + 1, attrs: map[string]string{}}
			for j, f := range fields {
				if j == 0 {
					cur.lang = f
				} else if k, v, ok := strings.Cut(f, "="); ok {
					cur.attrs[k] = v
				} else {
					cur.words = append(cur.words, f)
				}
			}
		case cur != nil && trimmed == "```":
			out = append(out, *cur)
			cur = nil
		case cur != nil:
			cur.text += line
		}
	}
	if cur != nil {
		t.Fatalf("%s: the block opened here is never closed", cur.where())
	}
	return out
}

var driver struct {
	once sync.Once
	path string
	err  error
}

// deox builds the driver once and returns a command that runs it in
// dir against this tree's standard library.
func deox(t *testing.T, dir string, args ...string) *exec.Cmd {
	t.Helper()
	driver.once.Do(func() {
		tmp, err := os.MkdirTemp("", "deox-tutorial-")
		if err != nil {
			driver.err = err
			return
		}
		driver.path = filepath.Join(tmp, "deox")
		out, err := exec.Command("go", "build", "-o", driver.path, "github.com/poolpOrg/deox/cmd/deox").CombinedOutput()
		if err != nil {
			driver.err = fmt.Errorf("building the driver: %w\n%s", err, out)
		}
	})
	if driver.err != nil {
		t.Fatal(driver.err)
	}
	std, err := filepath.Abs("../../std")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, driver.path, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "DEOX_STD="+std)
	return cmd
}

func TestMain(m *testing.M) {
	code := m.Run()
	if driver.path != "" {
		os.RemoveAll(filepath.Dir(driver.path))
	}
	os.Exit(code)
}

// run runs a command and returns what it wrote and whether it succeeded.
func run(t *testing.T, cmd *exec.Cmd) (stdout, stderr string, ok bool) {
	t.Helper()
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("running %v: %v", cmd.Args, err)
	}
	return o.String(), e.String(), err == nil
}

func needCC(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
}

// unit is what `deox check` is given for a shown file: the file when
// it sits at the top of a code directory, its package directory otherwise.
func unit(rel string) string {
	if filepath.Base(filepath.Dir(rel)) == "code" {
		return rel
	}
	return filepath.Dir(rel)
}

// sameFile checks that a block is the whole of the file it names.
func sameFile(t *testing.T, b block, rel string, ed *edits) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(b.dir(), rel))
	if err != nil {
		t.Errorf("%s: %v", b.where(), err)
		return
	}
	if *update {
		ed.set(b, string(data))
		return
	}
	if string(data) != b.text {
		t.Errorf("%s: the block is not %s byte for byte; copy the file into the page again", b.where(), rel)
	}
}

// TestBlocks ties every block of every page to its file: the text is
// the file's, what must check checks, and what must fail fails with the
// message the page shows.
func TestBlocks(t *testing.T) {
	shown := map[string]bool{}   // files under a code directory that a page shows
	failing := map[string]bool{} // those of them a page shows failing to check
	type key struct{ dir, unit string }
	checks := map[key]string{} // unit to check, and the block that first showed it
	// Units to check for wasi/wasm32 as well: those with a file a page
	// shows that is built for a page alone, by its _wasi suffix.
	pageChecks := map[key]string{}
	type failure struct {
		b    block // the program
		want block // what the compiler says
	}
	var failures []failure
	var ed edits

	for _, page := range pages(t) {
		bs := blocks(t, page)
		if rel, ok := companion(t, page); ok {
			shown[filepath.Join(filepath.Dir(page), rel)] = true
			checks[key{filepath.Dir(page), unit(rel)}] = page
		}
		for i, b := range bs {
			note := func(rel string) {
				shown[filepath.Join(b.dir(), rel)] = true
				if !strings.HasSuffix(rel, ".dx") {
					return
				}
				k := key{b.dir(), unit(rel)}
				if strings.HasSuffix(rel, "_wasi.dx") {
					if _, ok := pageChecks[k]; !ok {
						pageChecks[k] = b.where()
					}
					if k.unit == rel {
						// A page program of one file: this machine's
						// build has nothing of it to check.
						return
					}
				}
				if _, ok := checks[k]; !ok {
					checks[k] = b.where()
				}
			}
			switch {
			case b.attrs["file"] != "":
				sameFile(t, b, b.attrs["file"], &ed)
				note(b.attrs["file"])
			case b.attrs["part"] != "":
				rel := b.attrs["part"]
				data, err := os.ReadFile(filepath.Join(b.dir(), rel))
				if err != nil {
					t.Errorf("%s: %v", b.where(), err)
					continue
				}
				if b.text == "" || !strings.Contains("\n"+string(data), "\n"+b.text) {
					t.Errorf("%s: the block is not a run of lines of %s", b.where(), rel)
				}
				note(rel)
			case b.attrs["fails"] != "":
				rel := b.attrs["fails"]
				sameFile(t, b, rel, &ed)
				shown[filepath.Join(b.dir(), rel)] = true
				failing[filepath.Join(b.dir(), rel)] = true
				if i+1 >= len(bs) || bs[i+1].lang != "text" || !bs[i+1].has("error") {
					t.Errorf("%s: a block that must fail is followed by a ```text error block with what the compiler says", b.where())
					continue
				}
				failures = append(failures, failure{b, bs[i+1]})
			case b.attrs["exercise"] != "":
				// The block is the starter; the exercise's files are all
				// shown by it. What is wrong with an exercise is
				// TestExercises' to say.
				rel := b.attrs["exercise"]
				ex, err := readExercise(filepath.Join(b.dir(), rel))
				if err != nil {
					continue
				}
				sameFile(t, b, filepath.Join(rel, ex.starters[0]), &ed)
				for _, f := range ex.files() {
					note(filepath.Join(rel, f))
				}
			case b.lang == "dx" && !b.has("fragment"):
				t.Errorf("%s: a dx block says which file it is (file=, part=, fails=, exercise=) or that it is a fragment", b.where())
			}
		}
	}

	t.Run("check", func(t *testing.T) {
		for k, where := range checks {
			t.Run(k.unit, func(t *testing.T) {
				t.Parallel()
				_, stderr, ok := run(t, deox(t, k.dir, "check", k.unit))
				if !ok {
					t.Errorf("%s: deox check %s fails:\n%s", where, k.unit, stderr)
				}
			})
		}
	})
	// A page program is checked as `deox web` builds it. No browser
	// loads it here: cmd/deox's browser tests are where pages run.
	t.Run("page", func(t *testing.T) {
		for k, where := range pageChecks {
			t.Run(k.unit, func(t *testing.T) {
				t.Parallel()
				_, stderr, ok := run(t, deox(t, k.dir, "check", "-target", "wasi/wasm32", k.unit))
				if !ok {
					t.Errorf("%s: deox check -target wasi/wasm32 %s fails:\n%s", where, k.unit, stderr)
				}
			})
		}
	})
	t.Run("fails", func(t *testing.T) {
		for _, f := range failures {
			rel := f.b.attrs["fails"]
			t.Run(rel, func(t *testing.T) {
				t.Parallel()
				_, stderr, ok := run(t, deox(t, f.b.dir(), "check", rel))
				if ok {
					t.Fatalf("%s: deox check %s succeeds, and the page says it fails", f.b.where(), rel)
				}
				if *update {
					ed.set(f.want, stderr)
				} else if stderr != f.want.text {
					t.Errorf("%s: the compiler no longer says what the page shows for %s\n--- page\n%s--- compiler\n%s", f.b.where(), rel, f.want.text, stderr)
				}
			})
		}
	})

	ed.apply(t)

	// A file nobody shows is a file nobody reads: it would rot.
	codeDirs := map[string]bool{}
	err := filepath.WalkDir(docsRoot, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "code" {
			codeDirs[path] = true
		}
		if !d.IsDir() && (strings.HasSuffix(path, ".dx") || d.Name() == "deox.mod") && !shown[path] {
			t.Errorf("%s is shown by no page", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for dir := range codeDirs {
		stdout, stderr, _ := run(t, deox(t, dir, "fmt", "-l", "."))
		// A program a page shows failing may not parse, and is shown as
		// written: the formatter is not asked about it.
		var listed []string
		for _, line := range strings.Split(strings.TrimSpace(stdout+stderr), "\n") {
			name, _, _ := strings.Cut(line, ":")
			if line != "" && !failing[filepath.Join(dir, name)] {
				listed = append(listed, line)
			}
		}
		if len(listed) > 0 {
			t.Errorf("deox fmt -l %s lists files to reformat (run deox fmt on them and copy them into the pages again):\n%s", dir, strings.Join(listed, "\n"))
		}
	}
}

var testTime = regexp.MustCompile(`\(\d+ms\)`)

// TestOutputs builds and runs the programs whose output a page shows,
// and runs the package tests whose report a page shows.
func TestOutputs(t *testing.T) {
	needCC(t)
	tmp := t.TempDir()
	var mu sync.Mutex
	built := map[string]*sync.Once{}
	binary := func(t *testing.T, b block, rel string) string {
		t.Helper()
		src := filepath.Join(b.dir(), rel)
		bin := filepath.Join(tmp, strings.NewReplacer("/", "_", ".", "_").Replace(src))
		mu.Lock()
		once := built[src]
		if once == nil {
			once = new(sync.Once)
			built[src] = once
		}
		mu.Unlock()
		once.Do(func() {
			if _, stderr, ok := run(t, deox(t, b.dir(), "build", "-o", bin, rel)); !ok {
				t.Errorf("%s: deox build %s:\n%s", b.where(), rel, stderr)
			}
		})
		return bin
	}
	n := 0
	var ed edits
	t.Run("run", func(t *testing.T) { outputs(t, binary, &n, &ed) })
	ed.apply(t)
	if n < 8 {
		t.Errorf("only %d blocks with an output: the pages lost their markers", n)
	}
}

func outputs(t *testing.T, binary func(*testing.T, block, string) string, n *int, ed *edits) {
	for _, page := range pages(t) {
		for _, b := range blocks(t, page) {
			switch {
			case b.attrs["output"] != "", b.attrs["stderr"] != "":
				*n++
				t.Run(b.where(), func(t *testing.T) {
					t.Parallel()
					rel := b.attrs["output"] + b.attrs["stderr"]
					cmd := exec.Command(binary(t, b, rel))
					if a := b.attrs["args"]; a != "" {
						cmd.Args = append(cmd.Args, strings.Split(a, ",")...)
					}
					stdout, stderr, ok := run(t, cmd)
					if *update {
						ed.set(b, stdout+stderr)
						return
					}
					if b.attrs["output"] != "" {
						if !ok || stdout != b.text {
							t.Errorf("%s no longer prints what the page shows\n--- page\n%s--- program\n%s%s", rel, b.text, stdout, stderr)
						}
					} else if ok || !strings.HasPrefix(stderr, b.text) {
						t.Errorf("%s no longer fails as the page shows\n--- page\n%s--- program (succeeded: %v)\n%s", rel, b.text, ok, stderr)
					}
				})
			case b.attrs["test"] != "":
				*n++
				t.Run(b.where(), func(t *testing.T) {
					t.Parallel()
					stdout, stderr, _ := run(t, deox(t, b.dir(), "test", b.attrs["test"]))
					if *update {
						ed.set(b, stdout)
						return
					}
					got := testTime.ReplaceAllString(stdout, "(Nms)")
					want := testTime.ReplaceAllString(b.text, "(Nms)")
					if got != want {
						t.Errorf("deox test %s no longer prints what the page shows\n--- page\n%s--- now\n%s%s", b.attrs["test"], b.text, stdout, stderr)
					}
				})
			}
		}
	}
}

var (
	snippets = regexp.MustCompile(`<!-- snippets: (\S+) -->`)
	codeSpan = regexp.MustCompile("`([^`]+)`")
)

// companion returns the file a tour page draws its snippets from.
func companion(t *testing.T, page string) (string, bool) {
	t.Helper()
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatalf("reading %s: %v", page, err)
	}
	m := snippets.FindSubmatch(data)
	if m == nil {
		return "", false
	}
	return string(m[1]), true
}

// TestGitRequire replays the git dependency of the modules chapter
// against a repository made here: the manifest the page shows, with its
// URL pointed at that repository, is fetched, pinned, built and run,
// and deox.lock and deox.sum are the ones the page shows. The
// commit is made with a fixed author and date, so its hash is the same
// everywhere.
func TestGitRequire(t *testing.T) {
	needCC(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git")
	}
	const page = docsRoot + "/tutorial/12-modules-and-tools.md"
	const pageURL = "https://git.example.com/textkit.git"
	shown := map[string]string{}
	at := map[string]block{}
	for _, b := range blocks(t, page) {
		if name := b.attrs["git"]; name != "" {
			shown[name] = b.text
			at[name] = b
		}
	}
	var ed edits
	defer ed.apply(t)
	for _, name := range []string{"deox.mod", "deox.lock", "deox.sum"} {
		if _, ok := at[name]; !ok || shown["deox.mod"] == "" {
			t.Fatalf("%s shows no ```text git=%s block", page, name)
		}
	}

	tmp := t.TempDir()
	code, err := filepath.Abs(docsRoot + "/tutorial/code/12_modules")
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(tmp, "textkit.git")
	app := filepath.Join(tmp, "app")
	if err := os.CopyFS(repo, os.DirFS(filepath.Join(code, "textkit"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(app, os.DirFS(filepath.Join(code, "app"))); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "init.defaultBranch=main", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=tutorial", "GIT_AUTHOR_EMAIL=tutorial@example.com", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
			"GIT_COMMITTER_NAME=tutorial", "GIT_COMMITTER_EMAIL=tutorial@example.com", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", ".")
	git("add", ".")
	git("commit", "-q", "-m", "textkit: slug")
	git("tag", "v0.1.0")

	url := "file://" + repo
	manifest := strings.ReplaceAll(shown["deox.mod"], pageURL, url)
	if manifest == shown["deox.mod"] {
		t.Fatalf("%s: the git=deox.mod block does not require %s", page, pageURL)
	}
	if err := os.WriteFile(filepath.Join(app, "deox.mod"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	env := func(cmd *exec.Cmd) *exec.Cmd {
		cmd.Env = append(cmd.Env, "DEOX_CACHE="+filepath.Join(tmp, "cache"))
		return cmd
	}
	if _, stderr, ok := run(t, env(deox(t, app, "build", "-o", filepath.Join(tmp, "slugify"), "cmd/slugify"))); ok || !strings.Contains(stderr, "run deox get") {
		t.Errorf("a build before deox get: succeeded %v, said:\n%s", ok, stderr)
	}
	if stdout, stderr, ok := run(t, env(deox(t, app, "get", "."))); !ok {
		t.Fatalf("deox get: %s%s", stdout, stderr)
	}
	for _, name := range []string{"deox.lock", "deox.sum"} {
		data, err := os.ReadFile(filepath.Join(app, name))
		if err != nil {
			t.Fatal(err)
		}
		got := strings.ReplaceAll(string(data), url, pageURL)
		if *update {
			ed.set(at[name], got)
		} else if got != shown[name] {
			t.Errorf("%s is not what the page shows\n--- page\n%s--- written\n%s", name, shown[name], got)
		}
	}
	if stdout, stderr, ok := run(t, env(deox(t, app, "mod", "verify"))); !ok {
		t.Errorf("deox mod verify: %s%s", stdout, stderr)
	}
	bin := filepath.Join(tmp, "slugify")
	if _, stderr, ok := run(t, env(deox(t, app, "build", "-o", bin, "cmd/slugify"))); !ok {
		t.Fatalf("deox build after get:\n%s", stderr)
	}
	if stdout, _, _ := run(t, exec.Command(bin, "Hello, World!")); stdout != "hello-world\n" {
		t.Errorf("slugify printed %q", stdout)
	}
}
