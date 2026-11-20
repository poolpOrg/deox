package cgen

import (
	"embed"
	"strings"
	"sync"
)

//go:embed runtime/aj.h runtime/aj.c runtime/aj_os.h runtime/aj_os_posix.c
//go:embed runtime/aj_os_windows.h runtime/aj_os_windows.c runtime/aj_os_wintext.h
var runtimeFS embed.FS

var (
	runtimeOnce           sync.Once
	runtimeH, runtimeText string
)

// Runtime returns the C runtime sources: the header every generated
// unit includes, and the runtime itself as one file. The runtime is
// kept in several (aj.c, and the operating system's half in aj_os.h and
// the aj_os_* files); they are set in here where aj.c includes them, so
// that whoever compiles the runtime writes two files and no more, and
// the text an object is cached by is all of it.
func Runtime() (header, source string) {
	runtimeOnce.Do(func() {
		h, _ := runtimeFS.ReadFile("runtime/aj.h")
		runtimeH = string(h)
		runtimeText = runtimeFile("aj.c", 0)
	})
	return runtimeH, runtimeText
}

// runtimeFile returns a runtime source with its includes of the aj_os
// files replaced by their text.
func runtimeFile(name string, depth int) string {
	data, err := runtimeFS.ReadFile("runtime/" + name)
	if err != nil || depth > 4 {
		// Left as it was: the C compiler then names the missing file.
		return "#include \"" + name + "\"\n"
	}
	var b strings.Builder
	for _, line := range strings.SplitAfter(string(data), "\n") {
		if inc, ok := strings.CutPrefix(line, "#include \"aj_os"); ok {
			if end := strings.IndexByte(inc, '"'); end >= 0 {
				b.WriteString(runtimeFile("aj_os"+inc[:end], depth+1))
				continue
			}
		}
		b.WriteString(line)
	}
	return b.String()
}

// WindowsTextHeader returns the part of the Windows half of the runtime
// that is text and file formats and nothing of Windows
// (runtime/aj_os_wintext.h): tests build it on this machine.
func WindowsTextHeader() string {
	data, _ := runtimeFS.ReadFile("runtime/aj_os_wintext.h")
	return string(data)
}
