//go:build darwin || ios || freebsd || netbsd

package target

import (
	"os"
	"syscall"
	"time"
)

// changeTime is when f's inode last changed (st_ctimespec): any write,
// and any change of its times, which no program can set back.
func changeTime(f os.FileInfo) (time.Time, bool) {
	st, ok := f.Sys().(*syscall.Stat_t)
	if !ok {
		return time.Time{}, false
	}
	return time.Unix(int64(st.Ctimespec.Sec), int64(st.Ctimespec.Nsec)), true
}
