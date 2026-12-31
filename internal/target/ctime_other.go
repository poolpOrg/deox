//go:build !(linux || android || openbsd || dragonfly || solaris || illumos || darwin || ios || freebsd || netbsd)

package target

import (
	"os"
	"time"
)

// changeTime: Windows (and the rest) give os.Stat no change time, only
// the time of the last write, which a program can set back; the files a
// flag names are hashed before and after a compile all the same
// (DepCache.Begin), and what only -MD reveals is judged by that time.
func changeTime(os.FileInfo) (time.Time, bool) { return time.Time{}, false }
