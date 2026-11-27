package cgen

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// freeMath are the functions of std/math the freestanding runtime
// defines itself (deox_free.c): what IEEE 754 defines exactly.
var freeMath = []string{"sqrt", "floor", "ceil", "trunc", "round", "fabs", "fmin", "fmax", "fmod"}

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

/* The runtime's float reader, over its own string type. */
typedef struct { void *buf; size_t off, len; } dxt_string;
dxt_string dx_str_from(const char *data, size_t len);
_Bool dx_rt_parse_float(dxt_string s, double *out);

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

static int bad;
static void one(const char *name, double got, double want, double x, double y) {
	if (!same(got, want)) {
		if (bad++ < 20) printf("%s(%a, %a): %a, want %a\n", name, x, y, got, want);
	}
}

int main(void) {
	double v[4096];
	int n = 0;
	double special[] = { 0.0, -0.0, 0.5, -0.5, 1.5, -1.5, 2.5, -2.5, 0.49999999999999994, -0.49999999999999994,
		1.0, -1.0, 3.0, 1e300, -1e300, 4503599627370495.5, 4503599627370496.0, 9007199254740993.0,
		-4503599627370495.5, 5e-324, -5e-324, 2.2250738585072014e-308, 1e-310, INFINITY, -INFINITY, NAN,
		0.1, 0.7, 123456.789, -98765.4321, 6.0, 7.0, 1e22, 1e-22, 3.141592653589793 };
	for (unsigned i = 0; i < sizeof special / sizeof *special; i++) v[n++] = special[i];
	uint64_t s = 88172645463325252ull;
	while (n < 4096) {
		s ^= s << 13; s ^= s >> 7; s ^= s << 17;
		double d;
		uint64_t u = s;
		if (n % 3 == 0) u = (u & 0x800fffffffffffffull) | ((uint64_t)(1023 + (int)(s % 60) - 10) << 52);
		memcpy(&d, &u, 8);
		v[n++] = d;
	}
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
		}
	}
	/* Decimals inside the exact range of the reader: up to 15 digits,
	 * a point anywhere, an exponent that keeps the power exact. */
	for (int i = 0; i < 20000; i++) {
		s ^= s << 13; s ^= s >> 7; s ^= s << 17;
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
	const char *nots[] = { "", " 1", "1 ", "abc", "1.5x", "e5", "1e", "--1", ".", "+" };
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
}
