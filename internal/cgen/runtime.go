package cgen

import (
	"embed"
	"strings"
	"sync"

	"github.com/poolpOrg/deox/internal/target"
)

//go:embed runtime/deox.h runtime/deox.c runtime/deox_core.h runtime/deox_core.c runtime/deox_sys.h runtime/deox_os.h runtime/deox_os_posix.c
//go:embed runtime/deox_os_windows.h runtime/deox_os_windows.c runtime/deox_os_wintext.h
//go:embed runtime/deox_fuzz.c runtime/deox_free.h runtime/deox_free.c runtime/deox_float.c runtime/deox_parse.c runtime/deox_wasi.c
//go:embed runtime/deox_tasks.c runtime/deox_park.wat runtime/deox_host.js runtime/deox_repl.c runtime/deox_test.js
var runtimeFS embed.FS

var (
	runtimeOnce           sync.Once
	runtimeH, runtimeText string
)

// Runtime returns the C runtime sources: the header every generated
// unit includes, and the runtime itself as one file. The runtime is
// kept in several (the core in deox_core.h, the rest in deox.h and
// deox.c, and the operating system's half in deox_os.h and the deox_os_*
// files); they are set in here where they are included, so that
// whoever compiles the runtime writes two files and no more, and the
// text an object is cached by is all of it.
func Runtime() (header, source string) {
	runtimeOnce.Do(func() {
		runtimeH = runtimeFile("deox.h", 0)
		runtimeText = runtimeFile("deox.c", 0)
	})
	return runtimeH, runtimeText
}

// runtimeFile returns a runtime source with its includes of the other
// runtime files, deox_core and the deox_os ones, replaced by their text.
func runtimeFile(name string, depth int) string {
	data, err := runtimeFS.ReadFile("runtime/" + name)
	if err != nil || depth > 4 {
		// Left as it was: the C compiler then names the missing file.
		return "#include \"" + name + "\"\n"
	}
	var b strings.Builder
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if inc, ok := strings.CutPrefix(line, "#include \"deox_"); ok {
			if end := strings.IndexByte(inc, '"'); end >= 0 {
				b.WriteString(runtimeFile("deox_"+inc[:end], depth+1))
				continue
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// WindowsTextHeader returns the part of the Windows half of the runtime
// that is text and file formats and nothing of Windows
// (runtime/deox_os_wintext.h): tests build it on this machine.
func WindowsTextHeader() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_os_wintext.h")
	return string(data)
}

// FuzzEngine returns the fuzzing engine of `deox test -fuzz`, a unit
// of its own (runtime/deox_fuzz.c): it is compiled without the coverage
// instrumentation of the program's unit, whose counts it reads.
func FuzzEngine() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_fuzz.c")
	return string(data)
}

var (
	freeOnce           sync.Once
	freeH, freeRuntime string
)

// FreestandingRuntime returns the runtime of a freestanding build
// (-target none/ARCH): the header generated code includes as deox.h
// there, and the runtime as one file, both made of the core and of
// deox_free.h and deox_free.c over the host's hooks
// (docs/freestanding.md).
func FreestandingRuntime() (header, source string) {
	freeOnce.Do(func() {
		freeH = runtimeFile("deox_free.h", 0)
		freeRuntime = runtimeFile("deox_free.c", 0)
	})
	return freeH, freeRuntime
}

// RuntimeFor is the runtime for a target: the freestanding one for
// none/ARCH, the hosted one for every system.
func RuntimeFor(t target.Target) (header, source string) {
	if t.FreeRuntime() {
		return FreestandingRuntime()
	}
	return Runtime()
}

// REPLHost returns the host of `deox repl` (runtime/deox_repl.c): main
// and the loop that loads and runs each input, compiled with the runtime
// into the executable that holds a session's values (docs/repl.md).
func REPLHost() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_repl.c")
	return string(data)
}

// WasiHost returns the host of a WebAssembly build (runtime/deox_wasi.c):
// the freestanding runtime's hooks over wasi-libc, and main. It is
// compiled against wasi-libc; the program and the runtime are not.
func WasiHost() string { return runtimeFile("deox_wasi.c", 0) }

// WebHost returns the JavaScript that runs a wasi/wasm32 module in a
// web page or in node (runtime/deox_host.js), as it is written, with
// both the part only a -jspi module needs and the part for any other.
func WebHost() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_host.js")
	return string(data)
}

// WebHostFor returns the host `deox web` writes for a page: with the
// -jspi run loop where jspi, and without it otherwise, so that a page
// built without -jspi does not download it. In deox_host.js, the lines
// between "// jspi {" and "// jspi }" are -jspi's, and those after a
// "// jspi } else {" before the "// jspi }" are the other page's; the
// marking lines themselves go.
func WebHostFor(jspi bool) string {
	return jspiParts(WebHost(), jspi)
}

// WebHostBoth is the host of a page deox web wrote two modules for,
// app.wasm and app.jspi.wasm (runPicked): the JSPI run loop kept, and
// the check that refuses a -jspi module left out, since this host runs
// either.
func WebHostBoth() string {
	var out strings.Builder
	keep := true
	for _, line := range strings.SplitAfter(WebHost(), "\n") {
		switch strings.TrimSpace(line) {
		case "// jspi {", "// jspi }":
			keep = true
			continue
		case "// jspi } else {":
			keep = false
			continue
		}
		if keep {
			out.WriteString(line)
		}
	}
	return out.String()
}

func jspiParts(src string, jspi bool) string {
	var out strings.Builder
	const (
		both = iota
		mine
		other
	)
	part := both
	for _, line := range strings.SplitAfter(src, "\n") {
		switch strings.TrimSpace(line) {
		case "// jspi {":
			part = mine
			continue
		case "// jspi } else {":
			part = other
			continue
		case "// jspi }":
			part = both
			continue
		}
		if part == both || (part == mine) == jspi {
			out.WriteString(line)
		}
	}
	return out.String()
}

// HostWASINames returns the WASI functions the web host defines, in the
// order deox_host.js has them: each entry of its wasi object follows a
// "// wasi NAME" line. A module's import of any other is ENOSYS.
func HostWASINames() []string {
	var names []string
	for _, line := range strings.Split(WebHost(), "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "// wasi "); ok && name != "}" {
			names = append(names, name)
		}
	}
	return names
}

// WebHostOnly returns host, one of WebHostFor's or WebHostBoth's, with
// only the WASI functions in keep: a page's host need not carry the
// file system calls its program never makes (docs/web-page-size.md).
// The marking lines go too. The import loop binds what it finds and
// answers ENOSYS for the rest, so a function left out that a module
// imports would be ENOSYS at its call; deox web checks the modules'
// imports against what the cut kept (WebHostCut) before writing the
// page.
func WebHostOnly(host string, keep []string) string {
	out, _ := WebHostCut(host, keep)
	return out
}

// WebHostCut is WebHostOnly, with the names whose marks it kept, read
// from the marks as it cuts.
func WebHostCut(host string, keep []string) (string, []string) {
	want := make(map[string]bool, len(keep))
	for _, name := range keep {
		want[name] = true
	}
	var out strings.Builder
	var kept []string
	in := true
	for _, line := range strings.SplitAfter(host, "\n") {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "// wasi "); ok {
			in = name == "}" || want[name]
			if in && name != "}" {
				kept = append(kept, name)
			}
			continue
		}
		if in {
			out.WriteString(line)
		}
	}
	return out.String(), kept
}

// WebTests returns the JavaScript that runs a package's tests, built by
// `deox web -test`, in a page or in node (runtime/deox_test.js): each in
// a fresh instance of the module, reported as `deox test` reports them.
func WebTests() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_test.js")
	return string(data)
}

// WasmPark returns the module of a WebAssembly build's park, in the text
// format (runtime/deox_park.wat): what a build that has tasks merges in
// after Asyncify.
func WasmPark() string {
	data, _ := runtimeFS.ReadFile("runtime/deox_park.wat")
	return string(data)
}
