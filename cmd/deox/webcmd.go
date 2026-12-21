package main

import (
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/checker"
	"github.com/poolpOrg/deox/internal/jsstrip"
	"github.com/poolpOrg/deox/internal/target"
	"github.com/poolpOrg/deox/internal/wasmbuild"
)

// webCommand is `deox web`: the program built for wasi/wasm32, and
// beside it the host that runs it in a page (runtime/deox_host.js) and
// a page that does, into a directory any static server can serve. With
// -test, the package's tests are built in place of its program, and the
// page runs each in a fresh instance of the module (runtime/deox_test.js).
func webCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox web [-g] [-test] [-jspi|-asyncify] [-names] [-backend=c|llvm] [-o DIR] [-sysroot DIR] PATH"
	dir, debug, tests, be, asyncifyOnly := "web", false, false, "c", false
	sysroot = os.Getenv("DEOX_SYSROOT")
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-" {
		if v, n, ok := flagValue(args, "-o"); ok {
			dir, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-sysroot"); ok {
			sysroot, args = v, args[n:]
		} else if args[0] == "-g" {
			debug, args = true, args[1:]
		} else if args[0] == "-test" {
			tests, args = true, args[1:]
		} else if args[0] == "-jspi" {
			webJSPI, args = true, args[1:]
		} else if args[0] == "-asyncify" {
			asyncifyOnly, args = true, args[1:]
		} else if args[0] == "-names" {
			webNames, args = true, args[1:]
		} else if v, ok := strings.CutPrefix(args[0], "-backend="); ok && (v == "c" || v == "llvm") {
			be, args = v, args[1:]
		} else {
			fmt.Fprintf(stderr, "deox web: unknown flag %s\n%s\n", args[0], use)
			return 2
		}
	}
	if len(args) != 1 {
		fmt.Fprintln(stderr, use)
		return 2
	}
	name := args[0]
	st, err := os.Stat(name)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if webJSPI && asyncifyOnly {
		fmt.Fprintln(stderr, "deox web: -jspi builds the JSPI module alone and -asyncify the Asyncify one alone: give one, or neither for both")
		return 2
	}
	// Both modules unless one is asked for: app.wasm, with Asyncify, which
	// every browser runs, and app.jspi.wasm, 30 to 45% smaller gzipped,
	// which a browser with JSPI is given instead (deox_host.js,
	// runPicked). A page of tests is built with Asyncify alone.
	both := !tests && !webJSPI && !asyncifyOnly
	if tests && webJSPI {
		fmt.Fprintln(stderr, "deox web: -jspi does not build a page of tests yet: build the tests without it")
		return 2
	}
	if tests && !st.IsDir() {
		fmt.Fprintln(stderr, "deox web -test takes a package directory, whose tests it builds")
		return 2
	}
	var src []byte
	if !st.IsDir() {
		if src, err = os.ReadFile(name); err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fmt.Fprintf(stderr, "deox web: %v\n", err)
		return 1
	}
	tgt, backend = target.Target{OS: "wasi", Arch: "wasm32"}, be
	var jsFiles map[string]string
	if tests {
		info, errs := checker.CheckDir(checker.Config{StdRoot: stdRootFor(name), Test: true, Target: tgt, With: withNames}, name)
		printWarnings(info)
		for _, e := range errs {
			fmt.Fprintln(stderr, e)
		}
		if len(errs) > 0 {
			fmt.Fprintf(stderr, "%d error(s)\n", len(errs))
			return 1
		}
		if len(info.Tests) == 0 {
			fmt.Fprintf(stderr, "deox web -test: no tests in %s\n", name)
			return 1
		}
		jsFiles = buildWasmInfo(info, name, filepath.Join(dir, "tests.wasm"), debug, true, true)
	} else {
		jsFiles = buildWasm(name, filepath.Join(dir, "app.wasm"), src, debug, true)
		if both {
			webJSPI = true
			buildWasm(name, filepath.Join(dir, "app.jspi.wasm"), src, debug, true)
			webJSPI = false
		}
	}
	// The JS files of the program's extern "js" functions, at the path
	// the module imports each from, under js/ (docs/js.md). The
	// standard library's go without their comments, as the host does,
	// unless the build is -g's (jsstrip); a program's own are as it
	// wrote them.
	std := stdRootFor(name)
	module := filepath.Join(dir, "app.wasm")
	if tests {
		module = filepath.Join(dir, "tests.wasm")
	}
	all := jsFiles
	if jsFiles, err = pageJS(module, all); err != nil {
		fmt.Fprintf(stderr, "deox web: %v\n", err)
		return 1
	}
	if both {
		// What either module loads: the page runs one of them.
		other, err := pageJS(filepath.Join(dir, "app.jspi.wasm"), all)
		if err != nil {
			fmt.Fprintf(stderr, "deox web: %v\n", err)
			return 1
		}
		for mod, from := range other {
			jsFiles[mod] = from
		}
	}
	for mod, from := range jsFiles {
		data, err := os.ReadFile(from)
		if err == nil {
			if rel, rerr := filepath.Rel(std, from); !debug && rerr == nil && !strings.HasPrefix(rel, "..") {
				data = []byte(jsstrip.Strip(string(data)))
			}
			to := filepath.Join(dir, "js", filepath.FromSlash(mod))
			if err = os.MkdirAll(filepath.Dir(to), 0o755); err == nil {
				err = os.WriteFile(to, data, 0o644)
			}
		}
		if err != nil {
			fmt.Fprintf(stderr, "deox web: %v\n", err)
			return 1
		}
	}
	abs, _ := filepath.Abs(name)
	title := strings.TrimSuffix(filepath.Base(abs), ".dx")
	host, runner := cgen.WebHostFor(webJSPI), cgen.WebTests()
	if both {
		host = cgen.WebHostBoth()
	}
	// The page's host has only the WASI functions its modules import:
	// a page never makes the file system calls (docs/web-page-size.md).
	// -g's host stays whole, to be read, and -test's, whose runner
	// is the same for every package.
	if !debug && !tests {
		modules := []string{module}
		if both {
			modules = append(modules, filepath.Join(dir, "app.jspi.wasm"))
		}
		imported, err := pageWASI(modules)
		if err != nil {
			fmt.Fprintf(stderr, "deox web: %v\n", err)
			return 1
		}
		var kept []string
		host, kept = cgen.WebHostCut(host, keptWASI(imported))
		if lost := trimLost(kept, imported); len(lost) > 0 {
			fmt.Fprintf(stderr, "deox web: the page's host lost WASI functions its modules import and the whole host defines: %s (a bug in deox web's cut of deox_host.js, cgen.WebHostOnly)\n", strings.Join(lost, ", "))
			return 1
		}
	}
	if !debug {
		host, runner = jsstrip.Strip(host), jsstrip.Strip(runner)
	}
	files := map[string]string{"deox_host.js": host, "index.html": webPage(title)}
	what := "app.wasm, deox_host.js and index.html"
	if both {
		files["index.html"] = webPageBoth(title)
		what = "app.wasm, app.jspi.wasm, deox_host.js and index.html"
	}
	if tests {
		files = map[string]string{"deox_host.js": host, "deox_test.js": runner, "index.html": webTestPage(title)}
		what = "tests.wasm, deox_host.js, deox_test.js and index.html"
	}
	for file, content := range files {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			fmt.Fprintf(stderr, "deox web: %v\n", err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "%s: %s; serve it, for one: python3 -m http.server -d %s\n", dir, what, dir)
	return 0
}

// webPage is the page `deox web` writes: the program's output as a
// terminal would show it, its arguments from the address (?arg=a&arg=b),
// and its status when it ends.
func webPage(title string) string {
	return strings.ReplaceAll(webPageTemplate, "{{TITLE}}", html.EscapeString(title))
}

// webPageBoth is webPage for a page with both modules: the host picks
// app.jspi.wasm or app.wasm (runPicked), and ?module=asyncify asks for
// app.wasm whatever the browser has, which the browser tests run.
func webPageBoth(title string) string {
	page := webPage(title)
	for old, new := range map[string]string{
		`import { run } from "./deox_host.js";`: `import { runPicked } from "./deox_host.js";`,
		`  const wasm = await (await fetch("app.wasm")).arrayBuffer();
  const r = await run(wasm, { args, stdout: show(""), stderr: show("err") });`: `  // ?module=asyncify asks for app.wasm, and leaves the address before
  // the program reads it, so that its routes see the page's own.
  const here = new URL(location.href);
  const jspi = here.searchParams.get("module") !== "asyncify";
  if (here.searchParams.has("module")) {
    here.searchParams.delete("module");
    history.replaceState(history.state, "", here.href);
  }
  const r = await runPicked(new URL("./", location.href).href, { args, stdout: show(""), stderr: show("err"), jspi });`,
	} {
		if !strings.Contains(page, old) {
			panic("deox web: the page's template has changed: " + old)
		}
		page = strings.Replace(page, old, new, 1)
	}
	return page
}

const webPageTemplate = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{TITLE}}</title>
<style>
  :root { --bg: #fbfbfa; --fg: #1f2328; --dim: #6a737d; --err: #b42318; }
  @media (prefers-color-scheme: dark) { :root { --bg: #16181c; --fg: #e6e6e6; --dim: #8b949e; --err: #ff7b72; } }
  body { margin: 0; background: var(--bg); color: var(--fg); font: 14px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
  main { padding: 16px; }
  pre { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  .err { color: var(--err); }
  #status { color: var(--dim); margin-top: 12px; }
</style>
</head>
<body>
<main>
<pre id="out"></pre>
<div id="status">running…</div>
</main>
<script type="module">
import { run } from "./deox_host.js";
const out = document.getElementById("out");
const status = document.getElementById("status");
const show = (cls) => (text) => {
  const s = document.createElement("span");
  if (cls) s.className = cls;
  s.textContent = text;
  out.append(s);
};
const args = ["{{TITLE}}", ...new URLSearchParams(location.search).getAll("arg")];
try {
  const wasm = await (await fetch("app.wasm")).arrayBuffer();
  const r = await run(wasm, { args, stdout: show(""), stderr: show("err") });
  status.textContent = "exited with status " + r.code;
} catch (e) {
  console.error(e);
  status.textContent = "could not run: " + e;
  status.className = "err";
}
</script>
</body>
</html>
`

// webTestPage is the page `deox web -test` writes: the tests' report as
// deox test prints it, and the total when they have run.
func webTestPage(title string) string {
	return strings.ReplaceAll(webTestPageTemplate, "{{TITLE}}", html.EscapeString(title))
}

const webTestPageTemplate = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{TITLE}}: tests</title>
<style>
  :root { --bg: #fbfbfa; --fg: #1f2328; --dim: #6a737d; --err: #b42318; }
  @media (prefers-color-scheme: dark) { :root { --bg: #16181c; --fg: #e6e6e6; --dim: #8b949e; --err: #ff7b72; } }
  body { margin: 0; background: var(--bg); color: var(--fg); font: 14px/1.45 ui-monospace, SFMono-Regular, Menlo, Consolas, monospace; }
  main { padding: 16px; }
  pre { margin: 0; white-space: pre-wrap; overflow-wrap: anywhere; }
  .err { color: var(--err); }
  #status { color: var(--dim); margin-top: 12px; }
</style>
</head>
<body>
<main>
<pre id="out"></pre>
<div id="status">running the tests…</div>
</main>
<script type="module">
import { runTests } from "./deox_test.js";
const out = document.getElementById("out");
const status = document.getElementById("status");
try {
  const wasm = await (await fetch("tests.wasm")).arrayBuffer();
  const r = await runTests(wasm, {
    stdout: (text) => {
      const s = document.createElement("span");
      if (text.startsWith("FAIL") || text.startsWith("     ")) s.className = "err";
      s.textContent = text;
      out.append(s);
    },
  });
  status.textContent = r.failed > 0 ? r.failed + " of " + r.names.length + " failed" : "all " + r.passed + " passed";
} catch (e) {
  console.error(e);
  status.textContent = "could not run: " + e;
  status.className = "err";
}
</script>
</body>
</html>
`

// jsImport is a relative module specifier of a JavaScript module: what
// follows `from`, `import(` or a bare `import` that loads a module for
// its effects alone.
var jsImport = regexp.MustCompile(`(?:\bfrom|\bimport\s*\(|\bimport)\s*["'](\.\.?/[^"']+)["']`)

// pageJS is the part of jsFiles, the modules of the extern "js"
// functions of every package the program checked, that its page loads:
// those whose functions the built module imports, for the host loads a
// module when the program imports a function of it, and every module
// they import in turn. A module is left out only where another of its
// package's is on the page, so that the list still names every package
// the program imports: the playground shows a page's frame when the
// list holds std/dom's module (htdocs/playground.js), and a program
// that draws with std/dom may call none of its JavaScript. A page that
// never calls ui.hydrate is given no hydrate_wasi.js (docs/hydration.md).
func pageJS(module string, jsFiles map[string]string) (map[string]string, error) {
	data, err := os.ReadFile(module)
	if err != nil {
		return nil, err
	}
	mods, err := wasmbuild.ImportedModules(data)
	if err != nil {
		return nil, err
	}
	return loadedJS(mods, jsFiles)
}

// pageWASI is the WASI functions modules import. The page's host keeps
// those of them it has (keptWASI); an import it has no function for is
// ENOSYS at its call, with or without the cut, as deox_host.js says.
func pageWASI(modules []string) (map[string]bool, error) {
	imported := map[string]bool{}
	for _, module := range modules {
		data, err := os.ReadFile(module)
		if err != nil {
			return nil, err
		}
		names, err := wasmbuild.ImportedFuncs(data, "wasi_snapshot_preview1")
		if err != nil {
			return nil, err
		}
		for name := range names {
			imported[name] = true
		}
	}
	return imported, nil
}

// keptWASI is the WASI functions of the host's (cgen.HostWASINames)
// that are imported, in the host's order.
func keptWASI(imported map[string]bool) []string {
	var keep []string
	for _, name := range cgen.HostWASINames() {
		if imported[name] {
			keep = append(keep, name)
		}
	}
	return keep
}

// trimLost is the WASI functions that are imported and that the whole
// host defines but the cut kept no mark of: none, unless the cut is
// wrong, for a lost one would be ENOSYS where it worked before.
func trimLost(kept []string, imported map[string]bool) []string {
	has := make(map[string]bool, len(kept))
	for _, name := range kept {
		has[name] = true
	}
	var lost []string
	for _, name := range cgen.HostWASINames() {
		if imported[name] && !has[name] {
			lost = append(lost, name)
		}
	}
	return lost
}

// loadedJS is pageJS's choice, from the modules the program imports a
// function of: those, every module they import in turn, and every
// module of a package none of whose modules that leaves on the page,
// with what those import in turn too.
func loadedJS(imported map[string]bool, jsFiles map[string]string) (map[string]string, error) {
	kept := map[string]string{}
	closure := func(todo []string) error {
		for len(todo) > 0 {
			mod := todo[len(todo)-1]
			todo = todo[:len(todo)-1]
			if _, ok := kept[mod]; ok {
				continue
			}
			from, ok := jsFiles[mod]
			if !ok {
				continue
			}
			kept[mod] = from
			src, err := os.ReadFile(from)
			if err != nil {
				return err
			}
			for _, m := range jsImport.FindAllStringSubmatch(string(src), -1) {
				todo = append(todo, path.Join(path.Dir(mod), m[1]))
			}
		}
		return nil
	}
	var todo []string
	for mod := range jsFiles {
		if imported[mod] {
			todo = append(todo, mod)
		}
	}
	if err := closure(todo); err != nil {
		return nil, err
	}
	// A package none of whose modules is on the page keeps them all,
	// and what they import: a module of a package that is on the page
	// may be one of those.
	onPage := map[string]bool{}
	for mod := range kept {
		onPage[path.Dir(mod)] = true
	}
	todo = nil
	for mod := range jsFiles {
		if !onPage[path.Dir(mod)] {
			todo = append(todo, mod)
		}
	}
	if err := closure(todo); err != nil {
		return nil, err
	}
	return kept, nil
}
