package cgen

import (
	"embed"
	"strings"
	"sync"
)

//go:embed runtime/deox.h runtime/deox.c runtime/deox_core.h runtime/deox_core.c runtime/deox_os.h runtime/deox_os_posix.c
//go:embed runtime/deox_os_windows.h runtime/deox_os_windows.c runtime/deox_os_wintext.h
//go:embed runtime/deox_fuzz.c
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
