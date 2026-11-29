package cgen

import (
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/poolpOrg/deox/internal/checker"
)

// freeMath are the functions of std/math the freestanding runtime
// defines itself (deox_free.c): what IEEE 754 defines exactly.
var freeMath = []string{"sqrt", "floor", "ceil", "trunc", "round", "fabs", "fmin", "fmax", "fmod", "fma"}

// freeMathCheck compares the freestanding runtime's math, compiled under
// other names, with the C library's, bit for bit, over values chosen to
// be awkward (zeros of both signs, halves, the edges of the exact
// integers, subnormals, infinities, NaNs) and a run of random ones.
const freeMathCheck = `#include <math.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define DECL1(f) double dxt_##f(double);
#define DECL2(f) double dxt_##f(double, double);
DECL1(sqrt) DECL1(floor) DECL1(ceil) DECL1(trunc) DECL1(round) DECL1(fabs)
DECL2(fmin) DECL2(fmax) DECL2(fmod)
double dxt_fma(double, double, double);

/* The runtime's float reader and writer, over its own types. */
typedef struct { void *buf; size_t off, len; } dxt_string;
dxt_string dx_str_from(const char *data, size_t len);
_Bool dx_rt_parse_float(dxt_string s, double *out);
typedef struct { char *data; size_t len, cap; } dxt_sb;
void dx_sb_push_fmt_f64(dxt_sb *sb, double v, const char *spec, size_t speclen);
void dx_sb_push_f64(dxt_sb *sb, double v);

static uint64_t rng = 88172645463325252ull;
static uint64_t next(void) { rng ^= rng << 13; rng ^= rng >> 7; rng ^= rng << 17; return rng; }
static double any_double(void) {
	uint64_t u = next();
	switch (u % 5) {
	case 0: break;                                                          /* any bits */
	case 1: u = (u & 0x800fffffffffffffull) | ((uint64_t)(1023 + (int)(next() % 80) - 40) << 52); break;
	case 2: u = (u & 0x800fffffffffffffull) | ((uint64_t)(next() % 3) << 52); break; /* subnormal or near */
	case 3: { double d = (double)(int64_t)(next() % 2000001) - 1000000.0; d /= (double)(1 + next() % 1000); memcpy(&u, &d, 8); break; }
	case 4: { double d = (double)(next() % 100000) / 8.0; memcpy(&u, &d, 8); break; } /* exact halves and eighths */
	}
	double d;
	memcpy(&d, &u, 8);
	return d;
}

/* The runtime's text for spec, against snprintf's for its format. */
static int bad;
static void fmt_one(double v, const char *spec, const char *cfmt) {
	char want[1600];
	snprintf(want, sizeof want, cfmt, v);
	dxt_sb sb = { 0, 0, 0 };
	if (spec == NULL) dx_sb_push_f64(&sb, v);
	else dx_sb_push_fmt_f64(&sb, v, spec, strlen(spec));
	if (sb.len != strlen(want) || memcmp(sb.data, want, sb.len) != 0) {
		if (bad++ < 20) printf("%s of %a: %.*s, want %s\n", cfmt, v, (int)sb.len, sb.data, want);
	}
}

/* The hooks the runtime needs to link; nothing here calls them. */
void *dx_host_alloc(size_t n, size_t a) { (void)a; return malloc(n); }
void dx_host_free(void *p, size_t n) { (void)n; free(p); }
void *dx_host_realloc(void *p, size_t o, size_t n, size_t a) { (void)o; (void)a; return realloc(p, n); }
void dx_host_panic(const char *m, size_t n) { fprintf(stderr, "%.*s\n", (int)n, m); exit(9); }
void dx_host_write(int fd, const char *p, size_t n) { (void)fd; fwrite(p, 1, n, stdout); }
void dx_start(void) {}

static uint64_t bits(double x) { uint64_t u; memcpy(&u, &x, 8); return u; }
/* Two results agree when their bits do, or when both are NaNs. */
static int same(double a, double b) { return (a != a && b != b) || bits(a) == bits(b); }

static void one(const char *name, double got, double want, double x, double y) {
	if (!same(got, want)) {
		if (bad++ < 20) printf("%s(%a, %a): %a, want %a\n", name, x, y, got, want);
	}
}

static void fma_one(double x, double y, double z) {
	double got = dxt_fma(x, y, z), want = fma(x, y, z);
	if (!same(got, want)) {
		if (bad++ < 20) printf("fma(%a, %a, %a): %a, want %a\n", x, y, z, got, want);
	}
}

int main(int argc, char **argv) {
	double v[4096];
	int n = 0;
	double special[] = { 0.0, -0.0, 0.5, -0.5, 1.5, -1.5, 2.5, -2.5, 0.49999999999999994, -0.49999999999999994,
		1.0, -1.0, 3.0, 1e300, -1e300, 4503599627370495.5, 4503599627370496.0, 9007199254740993.0,
		-4503599627370495.5, 5e-324, -5e-324, 2.2250738585072014e-308, 1e-310, INFINITY, -INFINITY, NAN,
		0.1, 0.7, 123456.789, -98765.4321, 6.0, 7.0, 1e22, 1e-22, 3.141592653589793 };
	for (unsigned i = 0; i < sizeof special / sizeof *special; i++) v[n++] = special[i];
	while (n < 4096) v[n++] = any_double();
	if (argc > 1 && strcmp(argv[1], "dump") == 0) {
		/* What the runtime gives, for the compiler's evaluator to
		 * match: name, arguments and result, as bits. */
		for (int i = 0; i < n; i++) {
			double x = v[i];
			printf("sqrt %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_sqrt(x)));
			printf("floor %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_floor(x)));
			printf("ceil %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_ceil(x)));
			printf("trunc %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_trunc(x)));
			printf("round %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_round(x)));
			printf("fabs %llx 0 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(dxt_fabs(x)));
			for (int j = 0; j < 16; j++) {
				double y = v[(i * 31 + j * 17) % n], z = v[(i * 13 + j * 7) % n];
				printf("fmin %llx %llx 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(dxt_fmin(x, y)));
				printf("fmax %llx %llx 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(dxt_fmax(x, y)));
				printf("fmod %llx %llx 0 %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(dxt_fmod(x, y)));
				printf("fma %llx %llx %llx %llx\n", (unsigned long long)bits(x), (unsigned long long)bits(y), (unsigned long long)bits(z), (unsigned long long)bits(dxt_fma(x, y, z)));
			}
		}
		return 0;
	}
	uint64_t s = 88172645463325252ull;
	for (int i = 0; i < n; i++) {
		double x = v[i];
		one("sqrt", dxt_sqrt(x), sqrt(x), x, 0);
		one("floor", dxt_floor(x), floor(x), x, 0);
		one("ceil", dxt_ceil(x), ceil(x), x, 0);
		one("trunc", dxt_trunc(x), trunc(x), x, 0);
		one("round", dxt_round(x), round(x), x, 0);
		one("fabs", dxt_fabs(x), fabs(x), x, 0);
		for (int j = 0; j < 64; j++) {
			double y = v[(i * 31 + j * 17) % n];
			one("fmin", dxt_fmin(x, y), fmin(x, y), x, y);
			one("fmax", dxt_fmax(x, y), fmax(x, y), x, y);
			one("fmod", dxt_fmod(x, y), fmod(x, y), x, y);
			for (int k = 0; k < 4; k++) {
				double z = v[(i * 13 + j * 7 + k * 101) % n];
				fma_one(x, y, z);
				/* z near -x*y, where the product's low half is all
				 * that is left. */
				double c = -(x * y);
				fma_one(x, y, c);
				fma_one(x, y, c * (1 + 0x1p-52 * (double)(k + 1)));
			}
		}
	}
	/* Decimals inside the exact range of the reader: up to 15 digits,
	 * a point anywhere, an exponent that keeps the power exact. */
	for (int i = 0; i < 20000; i++) {
		s = next();
		char text[64];
		uint64_t w = s % 1000000000000000ull;
		int point = (int)((s >> 50) % 16), e = (int)((s >> 40) % 15) - 7;
		char digits[32];
		int nd = snprintf(digits, sizeof digits, "%llu", (unsigned long long)w);
		int k = 0;
		if (s & 1) text[k++] = '-';
		for (int d = 0; d < nd; d++) {
			if (d == nd - point && point > 0 && point < nd) text[k++] = '.';
			text[k++] = digits[d];
		}
		k += snprintf(text + k, sizeof text - k, "e%d", e);
		double got = 0;
		if (!dx_rt_parse_float(dx_str_from(text, strlen(text)), &got)) {
			if (bad++ < 20) printf("parse_float(%s) refused it\n", text);
			continue;
		}
		one(text, got, strtod(text, NULL), 0, 0);
	}
	/* Formatting: every special value and a run of others, in each
	 * form at each precision, and print's own %g. */
	for (int i = 0; i < 6000; i++) {
		double x = i < (int)(sizeof special / sizeof *special) ? special[i] : any_double();
		if (i % 7 == 0) x = -x;
		fmt_one(x, NULL, "%g");
		int p = (int)(next() % 21);
		char spec[16], cfmt[16];
		const char *types = "efg";
		char t = types[next() % 3];
		snprintf(spec, sizeof spec, ".%d%c", p, t);
		snprintf(cfmt, sizeof cfmt, "%%.%d%c", p, t);
		fmt_one(x, spec, cfmt);
		snprintf(spec, sizeof spec, "%c", t);
		snprintf(cfmt, sizeof cfmt, "%%%c", t);
		fmt_one(x, spec, cfmt);
	}
	fmt_one(-NAN, NULL, "%g");
	fmt_one(0.5, ".0f", "%.0f");
	fmt_one(1.5, ".0f", "%.0f");
	fmt_one(2.5, ".0f", "%.0f");
	fmt_one(0.125, ".2f", "%.2f");
	fmt_one(9.9999999, ".3g", "%.3g");
	fmt_one(999999.5, "g", "%g");
	fmt_one(1e-5, "g", "%g");
	fmt_one(123456789.0, ".17g", "%.17g");
	fmt_one(5e-324, ".17g", "%.17g");
	fmt_one(1.7976931348623157e308, "f", "%f");

	/* Reading: what strtod reads of the text of random doubles at
	 * random precisions (near the halfway points when the precision
	 * is about 17), of long and extreme decimals, of hex floats and of
	 * the words, and that every one of those is accepted or refused as
	 * the hosted reader does. */
	for (int i = 0; i < 30000; i++) {
		char text[1200];
		double x = any_double();
		switch (i % 6) {
		case 0: snprintf(text, sizeof text, "%.*e", (int)(next() % 25), x); break;
		case 1: snprintf(text, sizeof text, "%.*g", 15 + (int)(next() % 5), x); break;
		case 2: snprintf(text, sizeof text, "%a", x); break;
		case 3: { /* a long run of digits */
			int k = 0, len = 20 + (int)(next() % 900);
			if (next() & 1) text[k++] = '-';
			for (int j = 0; j < len; j++) {
				if (j == (int)(next() % 40)) text[k++] = '.';
				text[k++] = (char)('0' + next() % 10);
			}
			snprintf(text + k, sizeof text - k, "e%d", (int)(next() % 700) - 350);
			break;
		}
		case 4: snprintf(text, sizeof text, "%.40e", x); break; /* past the halfway digit */
		case 5: snprintf(text, sizeof text, "%de%d", (int)(next() % 100000), (int)(next() % 660) - 330); break;
		}
		if (text[0] == ' ') continue;
		char *end;
		double want = strtod(text, &end);
		double got = 0;
		_Bool ok = dx_rt_parse_float(dx_str_from(text, strlen(text)), &got);
		if (!ok || *end != 0) {
			if ((ok != (*end == 0)) && bad++ < 20) printf("parse_float(%s): accepted %d, strtod %d\n", text, ok, *end == 0);
			continue;
		}
		one(text, got, want, 0, 0);
	}
	const char *words[] = { "inf", "-inf", "Infinity", "-INFINITY", "nan", "-nan", "NaN(123abc)", "0x1p-1074", "0x1.fffffffffffffp1023",
		"0x1.fffffffffffff8p1023", "0X.8p1", "1e400", "-1e400", "1e-400", "2.4703282292062328e-324", "2.4703282292062327e-324",
		"\v1.5", "\r 2", "\f3e2", "1.", ".5", "+.5", "0e0", "-0", "00000000000000000000000.5e1" };
	for (unsigned i = 0; i < sizeof words / sizeof *words; i++) {
		char *end;
		double want = strtod(words[i], &end);
		double got = 0;
		_Bool ok = dx_rt_parse_float(dx_str_from(words[i], strlen(words[i])), &got);
		if (ok != (*end == 0)) {
			if (bad++ < 20) printf("parse_float(%s): accepted %d, strtod %d\n", words[i], ok, *end == 0);
		} else if (ok) {
			one(words[i], got, want, 0, 0);
		}
	}
	const char *nots[] = { "", " 1", "1 ", "abc", "1.5x", "e5", "1e", "--1", ".", "+", "0x", "0xg", "infin", "nan(", "\t1", "\n1", "1e+" };
	for (unsigned i = 0; i < sizeof nots / sizeof *nots; i++) {
		double got;
		if (dx_rt_parse_float(dx_str_from(nots[i], strlen(nots[i])), &got)) {
			if (bad++ < 20) printf("parse_float(%s) read %a, which strtod does not\n", nots[i], got);
		}
	}
	printf("%d disagreements\n", bad);
	return bad != 0;
}
`

// TestFreestandingMath checks the freestanding runtime's own math
// against the C library's, bit for bit: the functions IEEE 754 defines
// exactly must give exactly what a hosted build gives.
func TestFreestandingMath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the runtime is compiled for this machine's ELF")
	}
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no C compiler")
	}
	dir := t.TempDir()
	h, rt := FreestandingRuntime()
	for name, text := range map[string]string{"deox.h": h, "deox_rt.c": rt, "check.c": freeMathCheck} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var rename []string
	for _, f := range freeMath {
		rename = append(rename, "-D"+f+"=dxt_"+f)
	}
	inc, err := exec.Command(cc, "-print-file-name=include").Output()
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{"-std=gnu11", "-O2", "-ffreestanding", "-fno-builtin", "-fno-stack-protector", "-nostdinc",
		"-isystem", strings.TrimSpace(string(inc)), "-I", dir, "-DDX_NO_VEC=1", "-Wno-unused", "-c", "-o", filepath.Join(dir, "rt.o"), filepath.Join(dir, "deox_rt.c")}, rename...)
	if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
		t.Fatalf("compiling the freestanding runtime: %v\n%s", err, out)
	}
	bin := filepath.Join(dir, "check")
	// The runtime's weak mem* functions give way to the C library's.
	if out, err := exec.Command(cc, "-O0", "-fno-builtin", "-o", bin, filepath.Join(dir, "check.c"), filepath.Join(dir, "rt.o"), "-lm").CombinedOutput(); err != nil {
		t.Fatalf("linking the check: %v\n%s", err, out)
	}
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "0 disagreements") {
		t.Errorf("the freestanding math differs from the C library's: %v\n%s", err, out)
	}
	// The same without __int128, which a 32-bit target's compiler does
	// not have (docs/targets.md, step 5): fma and the float parser
	// compute in two words either way, and must give the same bits.
	// With them, sqrt is the one of a target without a double-precision
	// unit (docs/targets.md, step 7).
	noArgs := append([]string{"-DDX_NO_INT128", "-D__int128=dx_no_int128", "-DDX_SOFT_SQRT"}, args...)
	for i, a := range noArgs {
		if a == filepath.Join(dir, "rt.o") {
			noArgs[i] = filepath.Join(dir, "rt-no128.o")
		}
	}
	noBin := filepath.Join(dir, "check-no128")
	if out, err := exec.Command(cc, noArgs...).CombinedOutput(); err != nil {
		t.Fatalf("compiling the freestanding runtime without __int128: %v\n%s", err, out)
	}
	if out, err := exec.Command(cc, "-O0", "-fno-builtin", "-o", noBin, filepath.Join(dir, "check.c"), filepath.Join(dir, "rt-no128.o"), "-lm").CombinedOutput(); err != nil {
		t.Fatalf("linking the check without __int128: %v\n%s", err, out)
	}
	if out, err := exec.Command(noBin).CombinedOutput(); err != nil || !strings.HasSuffix(strings.TrimSpace(string(out)), "0 disagreements") {
		t.Errorf("without __int128, the freestanding math differs from the C library's: %v\n%s", err, out)
	}
	// The compiler's evaluator computes the same functions at build
	// time (docs/consteval.md, step 3), and must give the runtime's
	// bits: NaNs aside, whose bits it does not keep.
	out, err = exec.Command(bin, "dump").Output()
	if err != nil {
		t.Fatalf("dumping the runtime's math: %v", err)
	}
	bad := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if len(f) != 5 {
			t.Fatalf("a malformed line: %q", line)
		}
		var v [4]float64
		for i := range v {
			u, err := strconv.ParseUint(f[i+1], 16, 64)
			if err != nil {
				t.Fatalf("a malformed line: %q", line)
			}
			v[i] = math.Float64frombits(u)
		}
		args := map[string]int{"fmin": 2, "fmax": 2, "fmod": 2, "fma": 3}[f[0]]
		if args == 0 {
			args = 1
		}
		got, ok := checker.EvalMath(f[0], v[:args]...)
		if !ok {
			t.Fatalf("the evaluator has no %s", f[0])
		}
		if got != got && v[3] != v[3] || math.Float64bits(got) == math.Float64bits(v[3]) {
			continue
		}
		if bad++; bad <= 20 {
			t.Errorf("%s%v: the evaluator gives %x, the runtime %x", f[0], v[:args], math.Float64bits(got), math.Float64bits(v[3]))
		}
	}
}
