package main

import (
	"fmt"
	"html"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/poolpOrg/deox/internal/cgen"
	"github.com/poolpOrg/deox/internal/target"
)

// webCommand is `deox web`: the program built for wasi/wasm32, and
// beside it the host that runs it in a page (runtime/deox_host.js) and
// a page that does, into a directory any static server can serve.
func webCommand(args []string, stdout, stderr io.Writer) int {
	const use = "usage: deox web [-g] [-backend=c|llvm] [-o DIR] [-sysroot DIR] PATH"
	dir, debug, be := "web", false, "c"
	sysroot = os.Getenv("DEOX_SYSROOT")
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-" {
		if v, n, ok := flagValue(args, "-o"); ok {
			dir, args = v, args[n:]
		} else if v, n, ok := flagValue(args, "-sysroot"); ok {
			sysroot, args = v, args[n:]
		} else if args[0] == "-g" {
			debug, args = true, args[1:]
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
	// The JS files of the program's extern "js" functions, at the path
	// the module imports each from, under js/ (docs/js.md).
	for mod, from := range buildWasm(name, filepath.Join(dir, "app.wasm"), src, debug, true) {
		data, err := os.ReadFile(from)
		if err == nil {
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
	for file, content := range map[string]string{"deox_host.js": cgen.WebHost(), "index.html": webPage(title)} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			fmt.Fprintf(stderr, "deox web: %v\n", err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "%s: app.wasm, deox_host.js and index.html; serve it, for one: python3 -m http.server -d %s\n", dir, dir)
	return 0
}

// webPage is the page `deox web` writes: the program's output as a
// terminal would show it, its arguments from the address (?arg=a&arg=b),
// and its status when it ends.
func webPage(title string) string {
	return strings.ReplaceAll(webPageTemplate, "{{TITLE}}", html.EscapeString(title))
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
  status.textContent = "could not run: " + e;
  status.className = "err";
}
</script>
</body>
</html>
`
