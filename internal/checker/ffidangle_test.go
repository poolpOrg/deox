package checker

import (
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/target"
)

// TestCStrdupTargets: ffi.c_strdup copies into the C library's memory
// (#2269), so a build with no C library, for none, has none, and the
// checker says why rather than that ffi has no such name. wasi/wasm32,
// and a page, have wasi-libc's.
func TestCStrdupTargets(t *testing.T) {
	src := `import "ffi"

@export("plib_name")
fn name() -> *mut ffi.c_char => ffi.c_strdup("a name made in deox")
`
	none := "4:36: ffi.c_strdup copies into memory from the C library's calloc, for C to free with free(), and a build for none has no C library: hand C a buffer it gives to fill, or keep the export in a file built where there is one, @build(os != \"none\") (SPEC §8.5)"
	for _, c := range []struct {
		tg   target.Target
		want string
	}{
		{target.Target{OS: "linux", Arch: "amd64"}, ""},
		{target.Target{OS: "darwin", Arch: "arm64"}, ""},
		{target.Target{OS: "windows", Arch: "amd64"}, ""},
		{target.Target{OS: "wasi", Arch: "wasm32"}, ""},
		{target.Target{OS: "none", Arch: "amd64"}, none},
		{target.Target{OS: "none", Arch: "arm"}, none},
	} {
		_, errs := Check(Config{StdRoot: stdRoot, Target: c.tg}, "name.dx", []byte(src))
		var got []string
		for _, e := range errs {
			got = append(got, e.Pos.String()+": "+e.Msg)
		}
		if strings.Join(got, "\n") != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.tg, got, c.want)
		}
	}
}
