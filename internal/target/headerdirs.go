package target

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// CFlagsSearchDirs are the directories flags search for a header, in
// the order the compiler searches them, whatever the order of the flags:
// -iquote's, then -I's, then -isystem's, then -idirafter's (after the
// system's own), each class in the flags' order, apart or joined
// (rename's review: -isystem b -I a searches a first). A set of the
// cache holds the names a header found later along them would have had
// in each earlier one, absent (DepCache.Dirs, #2426): a header
// put ahead of it is a compile again.
//
// cpath and cInclude are the directories $CPATH and $C_INCLUDE_PATH
// add, which the compiler searches after the -I's and the -isystem's
// respectively.
func CFlagsSearchDirs(flags []string, cpath, cInclude []string) []string {
	classes := []string{"-iquote", "-I", "-isystem", "-idirafter"}
	byClass := make([][]string, len(classes))
	for i := 0; i < len(flags); i++ {
		f := flags[i]
		for c, s := range classes {
			if f == s && i+1 < len(flags) {
				byClass[c] = append(byClass[c], flags[i+1])
				i++
				break
			}
			if f != s && strings.HasPrefix(f, s) && (s != "-I" || !strings.HasPrefix(f, "-I-")) {
				byClass[c] = append(byClass[c], strings.TrimPrefix(f, s))
				break
			}
		}
	}
	byClass[1] = append(byClass[1], cpath...)
	byClass[2] = append(byClass[2], cInclude...)
	var dirs []string
	for _, c := range byClass {
		dirs = append(dirs, c...)
	}
	return dirs
}

// IncludeEnvDirs are the directories the variable v of
// IncludeEnv adds, in its order: an empty element is the
// directory the compiler runs in, ".", as gcc documents it.
func IncludeEnvDirs(v string) []string {
	val := os.Getenv(v)
	if val == "" {
		return nil
	}
	var dirs []string
	for _, d := range filepath.SplitList(val) {
		if d == "" {
			d = "."
		}
		dirs = append(dirs, d)
	}
	return dirs
}

// HeaderSearchDirs are the directories a compile under flags searches
// for a header, in the compiler's order: CFlagsSearchDirs of the flags,
// with $CPATH's after the -I's and $C_INCLUDE_PATH's after the
// -isystem's, as this process has them.
func HeaderSearchDirs(flags []string) []string {
	return CFlagsSearchDirs(flags, IncludeEnvDirs("CPATH"), IncludeEnvDirs("C_INCLUDE_PATH"))
}

// RuleFiles are the files of a make rule as -MD writes it ("x: a b \
// c"), absolute (relative to cmdDir, where the compile ran, or this
// process's directory when it is ""), sorted, each once.
func RuleFiles(rule []byte, cmdDir string) []string {
	return (&DepCache{}).depFiles(rule, cmdDir)
}

// InputState is what files, the ones a compile read, are now, as one
// string: each one's path, size, time of last write and change time,
// from one stat and no read, and the names along dirs (HeaderSearchDirs'
// order) where the compiler would have found one of them first, which
// are not there (DepCache's absent entries). It changes when one of the
// files is written, an edit that keeps its size and time of last write
// included, since a write sets the change time and no program sets it
// back; when one is removed; and when a header comes to be ahead of one
// along dirs. A system that keeps no change time (Windows) has the
// size and the time of last write alone. Taking it again costs a stat a
// file and one for each name it may be shadowed under.
func InputState(files, dirs []string) string {
	var b strings.Builder
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			fmt.Fprintf(&b, "%s\x00-\n", f)
			continue
		}
		var ctime int64
		if ct, ok := changeTimeOf(st); ok {
			ctime = ct.UnixNano()
		}
		fmt.Fprintf(&b, "%s\x00%d\x00%d\x00%d\n", f, st.Size(), st.ModTime().UnixNano(), ctime)
	}
	for _, a := range (&DepCache{}).Dirs(dirs...).absent(files) {
		b.WriteString(a + "\n")
	}
	return b.String()
}

// ChangedSince says whether one of files was written or changed after
// t, less the slack a file system's clock may run behind this process's
// (changeSlack): a read that began at t may then have taken the file as
// it was before, and what was read from it is not to be kept as of its
// state now (DepCache.Place's rule).
func ChangedSince(files []string, t time.Time) bool {
	since := t.Add(-changeSlack)
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			return true
		}
		if st.ModTime().After(since) {
			return true
		}
		if ct, ok := changeTimeOf(st); ok && ct.After(since) {
			return true
		}
	}
	return false
}
