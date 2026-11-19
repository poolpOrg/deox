package cgen

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/poolpOrg/aljunalang/internal/checker"
)

// zoneDirs are the directories std/time searches after $ZONEINFO.
var zoneDirs = []string{"/usr/share/zoneinfo", "/usr/lib/zoneinfo", "/usr/share/lib/zoneinfo", "/etc/zoneinfo"}

// crossZones are read by both sides: the zones the task of std/time
// names, and ones with odd offsets, a negative daylight saving, a rule
// in version 3's hours, a skipped day, and no rule at all.
var crossZones = []string{
	"Europe/Paris", "America/New_York", "Australia/Sydney", "Asia/Kolkata",
	"Asia/Kathmandu", "Pacific/Chatham", "America/St_Johns", "Asia/Tokyo",
	"UTC", "Europe/London", "Europe/Dublin", "Europe/Amsterdam",
	"Africa/Casablanca", "Africa/Monrovia", "America/Santiago", "America/Nuuk",
	"America/Sao_Paulo", "America/Argentina/Buenos_Aires", "Asia/Jerusalem",
	"Asia/Tehran", "Australia/Lord_Howe", "Pacific/Apia", "Pacific/Kiritimati",
	"Antarctica/Troll", "Etc/GMT+12",
}

// zoneBinaries builds the zones program with the C backend, and with
// the LLVM backend when clang is there.
func zoneBinaries(t *testing.T) map[string]string {
	t.Helper()
	const file = "../checker/testdata/ok/zones.aj"
	src, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	info, errs := checker.Check(checker.Config{StdRoot: "../../std"}, file, src)
	if len(errs) > 0 {
		t.Fatalf("check: %v", errs[0])
	}
	c, err := Generate(info)
	if err != nil {
		t.Fatalf("generate: %v", err)
	}
	bins := map[string]string{"c": compileC(t, c, Links(info)...)}
	if _, err := exec.LookPath(clangPath()); err == nil {
		bc, ll, err := GenerateLLVM(info)
		if err != nil {
			t.Fatalf("generate llvm: %v", err)
		}
		bins["llvm"] = compileLLVM(t, bc, ll)
	}
	return bins
}

// runZones feeds the program its queries and returns what it printed,
// a line per query. zoneinfo is its $ZONEINFO; TZ is set to a zone
// that is none of the ones asked about, which must change nothing.
func runZones(t *testing.T, bin, zoneinfo string, queries []string) []string {
	t.Helper()
	cmd := exec.Command(bin)
	cmd.Stdin = strings.NewReader(strings.Join(queries, "\n") + "\n")
	cmd.Env = append(os.Environ(), "ZONEINFO="+zoneinfo, "TZ=Pacific/Marquesas")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("run: %v\n%s", err, stderr.String())
	}
	lines := strings.Split(strings.TrimSuffix(string(out), "\n"), "\n")
	if len(lines) != len(queries) {
		t.Fatalf("%d queries, %d lines:\n%s", len(queries), len(lines), out)
	}
	return lines
}

// goDescribe is the line the program must print for an instant: the
// offset, abbreviation and daylight saving flag, the wall clock, and
// that the wall clock reads back.
func goDescribe(loc *time.Location, secs int64) string {
	at := time.Unix(secs, 0).In(loc)
	name, offset := at.Zone()
	sign, abs := "+", offset
	if offset < 0 {
		sign, abs = "-", -offset
	}
	num := fmt.Sprintf("%s%02d:%02d", sign, abs/3600, abs/60%60)
	if abs%60 != 0 {
		num += fmt.Sprintf(":%02d", abs%60)
	}
	return fmt.Sprintf("%d %d %s %t %s%s %s true", secs, offset, name, at.IsDST(), at.Format("2006-01-02T15:04:05"), num, name)
}

// zoneInstants picks the instants to ask a zone about: random ones
// from 1800 to 2200, and for some years of the table and of the
// footer's rule, the second before and the second of every change of
// offset Go sees.
func zoneInstants(loc *time.Location, rng *rand.Rand) []int64 {
	lo := time.Date(1800, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	hi := time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
	var out []int64
	for i := 0; i < 40; i++ {
		out = append(out, lo+rng.Int63n(hi-lo))
	}
	offsetAt := func(secs int64) int {
		_, off := time.Unix(secs, 0).In(loc).Zone()
		return off
	}
	for _, year := range []int{1916, 1946, 1975, 1996, 2026, 2037, 2038, 2100, 2199} {
		day := time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC).Unix()
		for d := 0; d < 366; d++ {
			a, b := day+int64(d)*86400, day+int64(d+1)*86400
			if offsetAt(a) == offsetAt(b) {
				continue
			}
			// One change in the day: the first second with b's offset.
			for b-a > 1 {
				mid := a + (b-a)/2
				if offsetAt(mid) == offsetAt(a) {
					a = mid
				} else {
					b = mid
				}
			}
			out = append(out, a, b)
		}
	}
	return out
}

// TestZonesAgainstGo holds std/time's reading of the system's zone
// files against Go's, over a few thousand instants.
func TestZonesAgainstGo(t *testing.T) {
	needCC(t)
	root := ""
	for _, dir := range zoneDirs {
		if st, err := os.Stat(filepath.Join(dir, "Europe", "Paris")); err == nil && st.Mode().IsRegular() {
			root = dir
			break
		}
	}
	if root == "" {
		t.Skip("no zoneinfo on this machine")
	}
	// Both sides read the same files: Go looks in $ZONEINFO first.
	t.Setenv("ZONEINFO", root)
	rng := rand.New(rand.NewSource(8536))
	var queries, want []string
	zones := 0
	for _, name := range crossZones {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Logf("%s: not in %s", name, root)
			continue
		}
		loc, err := time.LoadLocation(name)
		if err != nil {
			t.Fatalf("Go cannot load %s: %v", name, err)
		}
		zones++
		for _, secs := range zoneInstants(loc, rng) {
			queries = append(queries, fmt.Sprintf("%s %d", name, secs))
			want = append(want, goDescribe(loc, secs))
		}
	}
	if zones < 5 || len(queries) < 300 {
		t.Fatalf("only %d zones and %d instants to compare", zones, len(queries))
	}
	t.Logf("%d instants in %d zones", len(queries), zones)
	for backend, bin := range zoneBinaries(t) {
		got := runZones(t, bin, root, queries)
		bad := 0
		for i := range got {
			if got[i] != want[i] {
				if bad++; bad <= 20 {
					t.Errorf("%s: %s:\n got %s\nwant %s", backend, queries[i], got[i], want[i])
				}
			}
		}
		if bad > 20 {
			t.Errorf("%s: %d lines differ", backend, bad)
		}
	}
}

// TestZoneinfoDirectory checks that $ZONEINFO is searched before the
// system's directories, that a file found there and malformed is an
// error, and that names cannot leave the directory.
func TestZoneinfoDirectory(t *testing.T) {
	needCC(t)
	tokyo, err := os.ReadFile("/usr/share/zoneinfo/Asia/Tokyo")
	if err != nil {
		t.Skip("no zoneinfo on this machine")
	}
	dir := t.TempDir()
	files := map[string][]byte{
		"Europe/Paris":  tokyo, // shadows the system's
		"Test/Zone":     tokyo,
		"Test/Garbage":  []byte("TZif but not for long"),
		"Test/Empty":    nil,
		"Test/Cut":      tokyo[:len(tokyo)/2],
		"Test/Huge":     bytes.Repeat([]byte("TZif2"), 400000),
		"outside":       tokyo,
		"Test/sub/Zone": tokyo,
	}
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const jst = "1700000000 32400 JST false 2023-11-15T07:13:20+09:00 JST true"
	cases := []struct{ query, want string }{
		{"Europe/Paris 1700000000", jst},
		{"Test/Zone 1700000000", jst},
		{"Test/sub/Zone 1700000000", jst},
		{"Asia/Kolkata 1700000000", "1700000000 19800 IST false 2023-11-15T03:43:20+05:30 IST true"},
		{"Test/Garbage 0", "error: time: malformed zone: truncated header"},
		{"Test/Empty 0", "error: time: malformed zone: truncated header"},
		{"Test/Cut 0", "error: time: malformed zone: "},
		{"Test/Huge 0", "error: time: malformed zone: " + filepath.Join(dir, "Test/Huge") + " is larger than 1048576 bytes"},
		{"Test 0", `error: time: unknown zone "Test"`},
		{"Test/Missing 0", `error: time: unknown zone "Test/Missing"`},
		{"Test/../outside 0", `error: time: bad zone name "Test/../outside"`},
		{"../outside 0", `error: time: bad zone name "../outside"`},
		{filepath.Join(dir, "outside") + " 0", `error: time: bad zone name "` + filepath.Join(dir, "outside") + `"`},
	}
	var queries []string
	for _, tc := range cases {
		queries = append(queries, tc.query)
	}
	for backend, bin := range zoneBinaries(t) {
		got := runZones(t, bin, dir, queries)
		for i, tc := range cases {
			if !strings.HasPrefix(got[i], tc.want) || (!strings.HasSuffix(tc.want, ": ") && got[i] != tc.want) {
				t.Errorf("%s: %s:\n got %s\nwant %s", backend, tc.query, got[i], tc.want)
			}
		}
	}
}
