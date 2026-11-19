package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/poolpOrg/aljunalang/internal/target"
)

// version, commit and date are set by the release build
// (scripts/release.sh, -ldflags -X). A build from a checkout leaves them
// empty and reads what the Go toolchain stamped instead.
var (
	version string
	commit  string
	date    string
)

// buildStamp is what this binary was built from.
type buildStamp struct {
	version, commit, date string
}

// stampFrom fills what the linker flags left empty from the build
// information of the Go toolchain: the module version of a `go install`
// and the VCS stamps of a `go build` in a checkout. The version of a
// build from a checkout is "devel", with the commit beside it.
func stampFrom(version, commit, date string, bi *debug.BuildInfo, ok bool) buildStamp {
	s := buildStamp{version, commit, date}
	modified := false
	if ok {
		for _, kv := range bi.Settings {
			switch kv.Key {
			case "vcs.revision":
				if s.commit == "" {
					s.commit = kv.Value
				}
			case "vcs.time":
				if s.date == "" {
					s.date = kv.Value
				}
			case "vcs.modified":
				modified = kv.Value == "true"
			}
		}
		if s.version == "" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
			s.version = bi.Main.Version
		}
	}
	if s.version == "" {
		s.version = "devel"
		if modified {
			s.version = "devel+dirty"
		}
	}
	if s.commit == "" {
		s.commit = "unknown"
	}
	if s.date == "" {
		s.date = "unknown"
	}
	return s
}

// stamp is the stamp of the running binary.
func stamp() buildStamp {
	bi, ok := debug.ReadBuildInfo()
	return stampFrom(version, commit, date, bi, ok)
}

// versionCommand is `aljuna version`: the first line is `aljuna VERSION`,
// which install.sh and the release workflow compare with the tag.
func versionCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: aljuna version")
		return 2
	}
	s := stamp()
	fmt.Fprintf(stdout, "aljuna %s\n", s.version)
	fmt.Fprintf(stdout, "commit: %s\n", s.commit)
	fmt.Fprintf(stdout, "built: %s\n", s.date)
	fmt.Fprintf(stdout, "go: %s\n", runtime.Version())
	fmt.Fprintf(stdout, "backend: %s\n", backend)
	fmt.Fprintf(stdout, "host: %s\n", target.Host())
	t, err := targetFromEnv(os.Getenv)
	if err != nil {
		fmt.Fprintf(stdout, "target: %v\n", err)
		return 0
	}
	fmt.Fprintf(stdout, "target: %s\n", t)
	tc := selectToolchain(t, os.Getenv("ALJUNA_SYSROOT"), hostEnv())
	fmt.Fprintf(stdout, "cc: %s\n", describeCC(tc))
	return 0
}

// describeCC is the C compiler command of a toolchain and, when it is on
// PATH, where: the answer to "which compiler will my build run".
func describeCC(tc toolchain) string {
	cmd := strings.Join(tc.cc, " ")
	path, err := hostEnv().lookPath(tc.cc[0])
	switch {
	case err != nil:
		return cmd + " (not found on PATH)"
	case path != tc.cc[0]:
		return cmd + " (" + path + ")"
	}
	return cmd
}
