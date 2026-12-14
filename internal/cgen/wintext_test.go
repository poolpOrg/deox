package cgen

import (
	"bytes"
	"fmt"
	"github.com/poolpOrg/deox/internal/target"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"
	"unicode/utf8"
)

// The Windows half of the runtime keeps what is only text in a header
// that compiles anywhere (runtime/deox_os_wintext.h): the quoting of a
// command line, its reading, and UTF-8 to and from UTF-16. These tests
// build it with this machine's C compiler and compare it with Go.

// wintextHarness reads records from standard input and writes one
// answer per record. Records end with byte 2; within one, byte 1
// separates arguments.
const wintextHarness = `
#include <stdio.h>
#include <stdlib.h>
#include "deox_os_wintext.h"

static char *slurp(size_t *len) {
	size_t cap = 1 << 16, n = 0;
	char *p = malloc(cap);
	for (;;) {
		size_t r = fread(p + n, 1, cap - n, stdin);
		n += r;
		if (r == 0) break;
		if (n == cap) p = realloc(p, cap *= 2);
	}
	*len = n;
	return p;
}

int main(int argc, char **argv) {
	size_t len;
	char *in = slurp(&len);
	const char *mode = argc > 1 ? argv[1] : "";
	size_t start = 0;
	for (size_t i = 0; i < len; i++) {
		if (in[i] != 2) continue;
		const char *rec = in + start;
		size_t n = i - start;
		start = i + 1;
		dx_wt_buf out = { NULL, 0, 0, false };
		if (strcmp(mode, "quote") == 0) {
			/* program, then arguments */
			size_t a = 0;
			int k = 0;
			for (size_t j = 0; j <= n; j++) {
				if (j < n && rec[j] != 1) continue;
				if (k == 0) {
					if (!dx_wt_quote_program(&out, rec + a, j - a)) dx_wt_put(&out, "<refused>", 9);
				} else {
					dx_wt_putc(&out, ' ');
					dx_wt_quote_arg(&out, rec + a, j - a);
				}
				k++;
				a = j + 1;
			}
		} else if (strcmp(mode, "split") == 0) {
			dx_wt_buf args = { NULL, 0, 0, false };
			int c = dx_wt_split_cmdline(rec, n, &args);
			const char *p = args.p;
			for (int k = 0; k < c; k++) {
				if (k > 0) dx_wt_putc(&out, 1);
				dx_wt_put(&out, p, strlen(p));
				p += strlen(p) + 1;
			}
			free(args.p);
		} else if (strcmp(mode, "utf16") == 0) {
			size_t wn = 0;
			uint16_t *w = dx_wt_to_utf16(rec, n, &wn);
			if (w == NULL) return 3;
			for (size_t k = 0; k < wn; k++) {
				char hex[8];
				snprintf(hex, sizeof hex, "%04x", w[k]);
				dx_wt_put(&out, hex, 4);
			}
			if (w[wn] != 0) dx_wt_put(&out, "<unterminated>", 14);
			free(w);
		} else if (strcmp(mode, "utf8") == 0) {
			/* hex units in, bytes out */
			size_t wn = n / 4;
			uint16_t *w = malloc((wn + 1) * sizeof *w);
			for (size_t k = 0; k < wn; k++) {
				char hex[5] = { rec[k * 4], rec[k * 4 + 1], rec[k * 4 + 2], rec[k * 4 + 3], 0 };
				w[k] = (uint16_t)strtoul(hex, NULL, 16);
			}
			size_t sn = 0;
			char *s = dx_wt_to_utf8(w, wn, &sn);
			if (s == NULL) return 3;
			dx_wt_put(&out, s, sn);
			if (s[sn] != 0) dx_wt_put(&out, "<unterminated>", 14);
			free(s);
			free(w);
		} else if (strcmp(mode, "tail") == 0) {
			char d = (char)('0' + dx_wt_utf8_tail(rec, n));
			dx_wt_putc(&out, d);
		}
		fwrite(out.p, 1, out.len, stdout);
		fputc(2, stdout);
		free(out.p);
	}
	return 0;
}
`

// buildWintext compiles the harness, or skips.
func buildWintext(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("cc"); err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	h, err := runtimeFS.ReadFile("runtime/deox_os_wintext.h")
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"deox_os_wintext.h": string(h), "harness.c": wintextHarness} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(dir, "harness")
	if out, err := exec.Command(target.HostCCEnv(target.OnPath), "-std=gnu11", "-O1", "-Wall", "-Wextra", "-Wno-unused-function", "-Werror", "-o", bin, filepath.Join(dir, "harness.c")).CombinedOutput(); err != nil {
		t.Fatalf("the text half of the Windows runtime does not compile here: %v\n%s", err, out)
	}
	return bin
}

// wintext runs the harness in a mode over the records and returns its
// answers, one per record.
func wintext(t *testing.T, bin, mode string, records []string) []string {
	t.Helper()
	var in bytes.Buffer
	for _, r := range records {
		if strings.ContainsRune(r, 2) {
			t.Fatalf("a record holds the separator: %q", r)
		}
		in.WriteString(r)
		in.WriteByte(2)
	}
	cmd := exec.Command(bin, mode)
	cmd.Stdin = &in
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("harness %s: %v", mode, err)
	}
	answers := strings.Split(string(out), "\x02")
	if len(answers) != len(records)+1 {
		t.Fatalf("harness %s: %d answers for %d records", mode, len(answers)-1, len(records))
	}
	return answers[:len(records)]
}

// splitCommandLine cuts a command line into arguments by the rules of
// Microsoft's C runtime, written here from their description
// ("Parsing C command-line arguments") and independently of the C: the
// program name ends at white space unless quoted, and no backslash
// escapes in it; then arguments are separated by spaces and tabs
// outside quotes, 2n backslashes before a quote are n and the quote
// delimits, 2n+1 are n and the quote is literal, backslashes elsewhere
// are themselves, and two quotes in a row inside a quoted stretch are
// one literal quote.
func splitCommandLine(s string) []string {
	var args []string
	i := 0
	var prog strings.Builder
	if i < len(s) && s[i] == '"' {
		i++
		for i < len(s) && s[i] != '"' {
			prog.WriteByte(s[i])
			i++
		}
		if i < len(s) {
			i++
		}
	} else {
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			prog.WriteByte(s[i])
			i++
		}
	}
	args = append(args, prog.String())
	for {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if i >= len(s) {
			return args
		}
		var arg strings.Builder
		quoted := false
		for i < len(s) {
			c := s[i]
			if !quoted && (c == ' ' || c == '\t') {
				break
			}
			switch c {
			case '\\':
				n := 0
				for i < len(s) && s[i] == '\\' {
					n++
					i++
				}
				if i < len(s) && s[i] == '"' {
					arg.WriteString(strings.Repeat(`\`, n/2))
					if n%2 == 1 {
						arg.WriteByte('"')
						i++
					}
				} else {
					arg.WriteString(strings.Repeat(`\`, n))
				}
			case '"':
				if quoted && i+1 < len(s) && s[i+1] == '"' {
					arg.WriteByte('"')
					i += 2
				} else {
					quoted = !quoted
					i++
				}
			default:
				arg.WriteByte(c)
				i++
			}
		}
		args = append(args, arg.String())
	}
}

// TestWindowsCommandLineKnown: the examples of Microsoft's
// documentation, and of the article that named the problem ("Everyone
// quotes command line arguments the wrong way"), read back as they say.
func TestWindowsCommandLineKnown(t *testing.T) {
	bin := buildWintext(t)
	cases := []struct {
		line string
		want []string
	}{
		{`prog "abc" d e`, []string{"prog", "abc", "d", "e"}},
		{`prog a\\b d"e f"g h`, []string{"prog", `a\\b`, "de fg", "h"}},
		{`prog a\\\"b c d`, []string{"prog", `a\"b`, "c", "d"}},
		{`prog a\\\\"b c" d e`, []string{"prog", `a\\b c`, "d", "e"}},
		{`prog a"b"" c d`, []string{"prog", `ab" c d`}},
		{`"C:\Program Files\x.exe" "a b" c`, []string{`C:\Program Files\x.exe`, "a b", "c"}},
		{`prog "" x`, []string{"prog", "", "x"}},
		{`prog   `, []string{"prog"}},
		{`prog "a\\" b`, []string{"prog", `a\`, "b"}},
		{`prog "\"a\""`, []string{"prog", `"a"`}},
		{"prog a\tb", []string{"prog", "a", "b"}},
		{`prog "a	b"`, []string{"prog", "a\tb"}},
		{``, []string{""}},
	}
	var lines []string
	for _, c := range cases {
		lines = append(lines, c.line)
	}
	got := wintext(t, bin, "split", lines)
	for i, c := range cases {
		want := strings.Join(c.want, "\x01")
		if got[i] != want {
			t.Errorf("split(%q) = %q, want %q", c.line, strings.Split(got[i], "\x01"), c.want)
		}
		if ref := strings.Join(splitCommandLine(c.line), "\x01"); ref != want {
			t.Errorf("the reference reads %q as %q, want %q", c.line, splitCommandLine(c.line), c.want)
		}
	}
	quoted := []struct {
		args []string
		want string
	}{
		{[]string{"prog", "abc"}, `prog abc`},
		{[]string{"prog", ""}, `prog ""`},
		{[]string{"prog", "a b"}, `prog "a b"`},
		{[]string{"prog", `a"b`}, `prog "a\"b"`},
		{[]string{"prog", `a\b`}, `prog a\b`},
		{[]string{"prog", `a b\`}, `prog "a b\\"`},
		{[]string{"prog", `a\"b`}, `prog "a\\\"b"`},
		{[]string{"prog", `C:\dir\`}, `prog C:\dir\`},
		{[]string{`C:\Program Files\x.exe`, "y"}, `"C:\Program Files\x.exe" y`},
		{[]string{`a"b`, "y"}, `<refused> y`},
	}
	var recs []string
	for _, q := range quoted {
		recs = append(recs, strings.Join(q.args, "\x01"))
	}
	for i, line := range wintext(t, bin, "quote", recs) {
		if line != quoted[i].want {
			t.Errorf("quote(%q) = %s, want %s", quoted[i].args, line, quoted[i].want)
		}
	}
}

// TestWindowsCommandLineRoundTrip: whatever the arguments, the command
// line made of them reads back as the same arguments, by the C reader
// and by the reference. Every argument over an alphabet of the
// characters that mean something, up to seven of them, and random
// lists of longer ones.
func TestWindowsCommandLineRoundTrip(t *testing.T) {
	bin := buildWintext(t)
	var lists [][]string
	alphabet := []string{"a", " ", `"`, `\`, "\t"}
	var gen func(prefix string, left int)
	gen = func(prefix string, left int) {
		lists = append(lists, []string{"prog", prefix}, []string{"prog", "x", prefix, "y z"})
		if left == 0 {
			return
		}
		for _, c := range alphabet {
			gen(prefix+c, left-1)
		}
	}
	depth := 7
	if testing.Short() {
		depth = 5
	}
	gen("", depth)
	rng := rand.New(rand.NewSource(1))
	pieces := []string{"a", "b", " ", " ", `"`, `"`, `\`, `\`, `\\`, "\t", "é", "日本", "\U0001F600", "%PATH%", "^", "&", "|", "'", "\n", "="}
	for i := 0; i < 20000; i++ {
		list := []string{"prog"}
		for n := rng.Intn(5); n >= 0; n-- {
			var arg strings.Builder
			for k := rng.Intn(9); k > 0; k-- {
				arg.WriteString(pieces[rng.Intn(len(pieces))])
			}
			list = append(list, arg.String())
		}
		lists = append(lists, list)
	}
	var recs []string
	for _, l := range lists {
		recs = append(recs, strings.Join(l, "\x01"))
	}
	lines := wintext(t, bin, "quote", recs)
	back := wintext(t, bin, "split", lines)
	bad := 0
	for i, l := range lists {
		want := recs[i]
		if ref := strings.Join(splitCommandLine(lines[i]), "\x01"); ref != want {
			bad++
			if bad < 10 {
				t.Errorf("%q is quoted as %s, which the reference reads as %q", l, lines[i], splitCommandLine(lines[i]))
			}
		}
		if back[i] != want {
			bad++
			if bad < 10 {
				t.Errorf("%q is quoted as %s, which the runtime reads as %q", l, lines[i], strings.Split(back[i], "\x01"))
			}
		}
	}
	if bad > 0 {
		t.Errorf("%d of %d argument lists do not come back", bad, len(lists))
	}
	t.Logf("%d argument lists quoted and read back", len(lists))
}

// TestWindowsCommandLineReaders: the C reader and the reference agree
// on command lines nobody quoted, sensible or not.
func TestWindowsCommandLineReaders(t *testing.T) {
	bin := buildWintext(t)
	rng := rand.New(rand.NewSource(2))
	pieces := []string{"a", "b", " ", `"`, `"`, `\`, `\`, "\t", `""`, `\"`}
	var lines []string
	for i := 0; i < 50000; i++ {
		var line strings.Builder
		for k := rng.Intn(14); k > 0; k-- {
			line.WriteString(pieces[rng.Intn(len(pieces))])
		}
		lines = append(lines, line.String())
	}
	for i, got := range wintext(t, bin, "split", lines) {
		if want := strings.Join(splitCommandLine(lines[i]), "\x01"); got != want {
			t.Fatalf("%q: the runtime reads %q, the reference %q", lines[i], strings.Split(got, "\x01"), splitCommandLine(lines[i]))
		}
	}
}

// wtf8Units is the UTF-16 of a byte string as the runtime defines it:
// UTF-8 decoded as Go decodes it, an ill-formed byte being U+FFFD,
// except that the three-byte form of a surrogate is that surrogate.
func wtf8Units(s string) []uint16 {
	var units []uint16
	for len(s) > 0 {
		r, size := utf8.DecodeRuneInString(s)
		if r == utf8.RuneError && size == 1 {
			if len(s) >= 3 && s[0] == 0xed && s[1] >= 0xa0 && s[1] <= 0xbf && s[2]&0xc0 == 0x80 {
				units = append(units, uint16(0xd000|uint16(s[1]&0x3f)<<6|uint16(s[2]&0x3f)))
				s = s[3:]
				continue
			}
			units = append(units, 0xfffd)
			s = s[1:]
			continue
		}
		units = utf16.AppendRune(units, r)
		s = s[size:]
	}
	return units
}

func hexUnits(units []uint16) string {
	var b strings.Builder
	for _, u := range units {
		fmt.Fprintf(&b, "%04x", u)
	}
	return b.String()
}

// TestWindowsUTF16: text goes to UTF-16 as Go's own conversion takes
// it; any sequence of UTF-16 units, halves of surrogate pairs
// included, goes to bytes and comes back as it was, which is what lets
// every file name Windows has be held in a string; and what comes of
// well-formed UTF-16 is the UTF-8 Go makes of it.
func TestWindowsUTF16(t *testing.T) {
	bin := buildWintext(t)
	rng := rand.New(rand.NewSource(3))
	texts := []string{"", "plain", "héllo", "日本語", "\U0001F600 smile", "a\x00b", "\xff\xfe", "\xe2\x82", "\xf0\x9f\x98", "\xc0\x80", "\xed\xa0\x80", "\xed\xb0\x80x", "\xed\xa0\x80\xed\xb0\x80", "\xf4\x90\x80\x80", "\xe0\x80\x80"}
	for i := 0; i < 5000; i++ {
		b := make([]byte, rng.Intn(12))
		for k := range b {
			// Bytes that make sequences often, and never the separator.
			b[k] = []byte{'a', 0x80, 0xbf, 0xc3, 0xe2, 0xed, 0xa0, 0xb0, 0xf0, 0x9f, 0xf4, 0xff, 0x7f, 0x03}[rng.Intn(14)]
		}
		texts = append(texts, string(b))
	}
	for i, got := range wintext(t, bin, "utf16", texts) {
		if want := hexUnits(wtf8Units(texts[i])); got != want {
			t.Fatalf("%q to UTF-16: %s, want %s", texts[i], got, want)
		}
	}
	var unitLists [][]uint16
	for i := 0; i < 5000; i++ {
		u := make([]uint16, rng.Intn(10))
		for k := range u {
			u[k] = []uint16{'a', 0xe9, 0x65e5, 0xd83d, 0xde00, 0xd800, 0xdfff, 0xffff, 0x7ff, 0x800, 0x80}[rng.Intn(11)]
		}
		unitLists = append(unitLists, u)
	}
	var recs []string
	for _, u := range unitLists {
		recs = append(recs, hexUnits(u))
	}
	asBytes := wintext(t, bin, "utf8", recs)
	back := wintext(t, bin, "utf16", asBytes)
	for i, u := range unitLists {
		if back[i] != recs[i] {
			t.Fatalf("units %s go to bytes %q and come back %s", recs[i], asBytes[i], back[i])
		}
		wellFormed := true
		for k := 0; k < len(u); k++ {
			switch {
			case u[k] >= 0xd800 && u[k] < 0xdc00 && k+1 < len(u) && u[k+1] >= 0xdc00 && u[k+1] < 0xe000:
				k++
			case u[k] >= 0xd800 && u[k] < 0xe000:
				wellFormed = false
			}
		}
		if wellFormed {
			if want := string(utf16.Decode(u)); asBytes[i] != want {
				t.Fatalf("units %s: bytes %q, want %q", recs[i], asBytes[i], want)
			}
		}
	}
}

// TestWindowsUTF8Tail: a write to the console that ends inside a
// character keeps exactly the bytes of that character.
func TestWindowsUTF8Tail(t *testing.T) {
	bin := buildWintext(t)
	text := "aé日\U0001F600z€\U00010348"
	var cuts []string
	for k := 0; k <= len(text); k++ {
		cuts = append(cuts, text[:k])
	}
	for i, got := range wintext(t, bin, "tail", cuts) {
		cut := cuts[i]
		tail := int(got[0] - '0')
		if tail < 0 || tail > 3 || tail > len(cut) || !utf8.ValidString(cut[:len(cut)-tail]) {
			t.Errorf("%q: a tail of %d leaves %q", cut, tail, cut[:len(cut)-tail])
		}
		if utf8.ValidString(cut) && tail != 0 {
			t.Errorf("%q is whole and has a tail of %d", cut, tail)
		}
	}
}

// TestWindowsRuntimeWarnings compiles the runtime for Windows with every
// warning on, under the mingw-w64 gcc and under clang, whichever of
// them is here, and fails on any diagnostic in the Windows files and
// on any error anywhere: nobody runs that code on this machine, so the
// compilers' opinion of it is most of what can be had.
func TestWindowsRuntimeWarnings(t *testing.T) {
	dir := t.TempDir()
	entries, err := runtimeFS.ReadDir("runtime")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		data, err := runtimeFS.ReadFile("runtime/" + e.Name())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, e.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	flags := []string{"-std=gnu11", "-O2", "-D__USE_MINGW_ANSI_STDIO=1", "-D_WIN32_WINNT=0x0A00", "-Wall", "-Wextra", "-fsyntax-only", filepath.Join(dir, "deox.c")}
	compilers := [][]string{{"x86_64-w64-mingw32-gcc"}, {"clang", "--target=x86_64-w64-mingw32"}}
	ran := 0
	for _, cc := range compilers {
		if _, err := exec.LookPath(cc[0]); err != nil {
			continue
		}
		// A clang with no mingw-w64 headers to read cannot say anything.
		probe := filepath.Join(dir, "probe.c")
		if err := os.WriteFile(probe, []byte("#include <windows.h>\n#include <pthread.h>\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if exec.Command(cc[0], append(append([]string{}, cc[1:]...), "-fsyntax-only", probe)...).Run() != nil {
			continue
		}
		ran++
		out, err := exec.Command(cc[0], append(append([]string{}, cc[1:]...), flags...)...).CombinedOutput()
		var bad []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.Contains(line, "error:") || (strings.Contains(line, "warning:") && strings.Contains(line, "dx_os_win")) {
				bad = append(bad, line)
			}
		}
		if err != nil || len(bad) > 0 {
			t.Errorf("%s: %v\n%s", strings.Join(cc, " "), err, strings.Join(bad, "\n"))
		}
	}
	if ran == 0 {
		t.Skip("no compiler for Windows here (x86_64-w64-mingw32-gcc, or clang with the mingw-w64 headers)")
	}
}
