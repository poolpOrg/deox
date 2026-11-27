/* The runtime of a freestanding build (-target none/ARCH): the core,
 * and what the core leaves to its host, over the hooks deox_free.h
 * declares (docs/freestanding.md). One context runs the program, the
 * host's: the pad stack and the cycle collector's roots are its. */
#include "deox.h"

#include "deox_core.c"

uintptr_t dx_stack_limit;

/* ------------------------------------------------------------------ */
/* Memory. The host's free and realloc take the size of the block, which
 * the core's do not: each block carries it in a header of 16 bytes,
 * the alignment the core asks for. */

#define DX_FREE_HDR 16

static void *dx_free_block(void *p, size_t n) {
	if (p == NULL) return NULL;
	*(size_t *)p = n;
	return (char *)p + DX_FREE_HDR;
}

void *dx_malloc(size_t n) {
	if (n > (size_t)-1 - DX_FREE_HDR) return NULL;
	return dx_free_block(dx_host_alloc(n + DX_FREE_HDR, DX_FREE_HDR), n);
}

void *dx_calloc(size_t count, size_t n) {
	if (n != 0 && count > ((size_t)-1 - DX_FREE_HDR) / n) return NULL;
	size_t total = count * n;
	char *p = dx_malloc(total);
	if (p != NULL) __builtin_memset(p, 0, total);
	return p;
}

void *dx_realloc(void *old, size_t n) {
	if (old == NULL) return dx_malloc(n);
	if (n > (size_t)-1 - DX_FREE_HDR) return NULL;
	char *base = (char *)old - DX_FREE_HDR;
	size_t was = *(size_t *)base;
	return dx_free_block(dx_host_realloc(base, was + DX_FREE_HDR, n + DX_FREE_HDR, DX_FREE_HDR), n);
}

void dx_free(void *p) {
	if (p == NULL) return;
	char *base = (char *)p - DX_FREE_HDR;
	dx_host_free(base, *(size_t *)base + DX_FREE_HDR);
}

/* A C compiler calls these even under -ffreestanding, for a struct
 * copy or a zeroed array. They are weak, for a host that has its own,
 * and written a byte at a time through volatile so that the compiler
 * does not turn their loops back into calls of themselves. */
__attribute__((weak)) void *memcpy(void *dst, const void *src, size_t n) {
	volatile unsigned char *d = dst;
	const unsigned char *s = src;
	for (size_t i = 0; i < n; i++) d[i] = s[i];
	return dst;
}

__attribute__((weak)) void *memmove(void *dst, const void *src, size_t n) {
	volatile unsigned char *d = dst;
	const unsigned char *s = src;
	if (d < s) {
		for (size_t i = 0; i < n; i++) d[i] = s[i];
	} else {
		for (size_t i = n; i > 0; i--) d[i - 1] = s[i - 1];
	}
	return dst;
}

__attribute__((weak)) void *memset(void *dst, int c, size_t n) {
	volatile unsigned char *d = dst;
	for (size_t i = 0; i < n; i++) d[i] = (unsigned char)c;
	return dst;
}

__attribute__((weak)) int memcmp(const void *a, const void *b, size_t n) {
	const volatile unsigned char *x = a;
	const unsigned char *y = b;
	for (size_t i = 0; i < n; i++) {
		if (x[i] != y[i]) return x[i] < y[i] ? -1 : 1;
	}
	return 0;
}

__attribute__((weak)) void *memchr(const void *p, int c, size_t n) {
	const volatile unsigned char *s = p;
	for (size_t i = 0; i < n; i++) {
		if (s[i] == (unsigned char)c) return (void *)(s + i);
	}
	return NULL;
}

__attribute__((weak)) size_t strlen(const char *s) {
	const volatile char *p = s;
	size_t n = 0;
	while (p[n] != 0) n++;
	return n;
}

/* ------------------------------------------------------------------ */
/* Panics. Every frame's cleanup runs, innermost first, as in a hosted
 * build (SPEC §2.8); then the host has the message. There is no trace:
 * a host that wants one walks the frame pointers itself. */

static dx_pad *dx_pads;
static dx_roots dx_roots_of_host = { NULL, 0, 0, 64 };

dx_roots *dx_current_roots(void) { return &dx_roots_of_host; }

void dx_pad_push(dx_pad *p) {
	p->prev = dx_pads;
	dx_pads = p;
}

void dx_pad_pop(void) { dx_pads = dx_pads->prev; }

static void dx_unwind(void) {
	while (dx_pads != NULL) {
		dx_pad *p = dx_pads;
		dx_pads = p->prev;
		p->fn(p->frame);
	}
}

__attribute__((noreturn)) void dx_panic(dx_string msg) {
	dx_unwind();
	dx_host_panic(dx_str_data(msg), msg.len);
}

__attribute__((noreturn)) void dx_panic_cstr(const char *msg) {
	dx_unwind();
	dx_host_panic(msg, __builtin_strlen(msg));
}

__attribute__((noreturn)) void dx_stack_overflow(void) { dx_panic_cstr("stack overflow"); }

__attribute__((noreturn)) void dx_xl_panic(void) {
	dx_panic_cstr("exclusivity violation: the object is modified through a ref mut handle while a borrow through another handle is live");
}

/* ------------------------------------------------------------------ */
/* print and eprint: a line each, the newline included. */

static void dx_print_to(int fd, dx_string s) {
	dx_host_write(fd, dx_str_data(s), s.len);
	dx_host_write(fd, "\n", 1);
}

void dx_print(dx_string s) { dx_print_to(1, s); }
void dx_eprint(dx_string s) { dx_print_to(2, s); }

/* Floats are formatted with the C library in a hosted build, and there
 * is none here: a program that formats one stops, saying so. */
void dx_sb_push_f64(dx_sb *sb, dx_f64 v) {
	(void)sb;
	(void)v;
	dx_panic_cstr("formatting a float needs the C library, which a freestanding build has none of");
}

void dx_sb_push_fmt_f64(dx_sb *sb, dx_f64 v, const char *spec, dx_size speclen) {
	(void)spec;
	(void)speclen;
	dx_sb_push_f64(sb, v);
}

/* A float read from text. A hosted build has strtod, which reads every
 * decimal exactly; here what can be read exactly without it is: at
 * most 19 significant digits whose value and power of ten are both
 * exact doubles, which one multiplication or division then rounds
 * correctly (Clinger's fast path). That is the integers up to 2^53 and
 * the decimals of everyday text. Anything else that strtod would read,
 * more digits, a larger exponent, a hexadecimal float, an infinity or a
 * NaN, is a panic rather than a value that might differ in its last
 * bit. What strtod would not read is not a number either here. */
static const double dx_pow10[] = {
	1e0, 1e1, 1e2, 1e3, 1e4, 1e5, 1e6, 1e7, 1e8, 1e9, 1e10, 1e11,
	1e12, 1e13, 1e14, 1e15, 1e16, 1e17, 1e18, 1e19, 1e20, 1e21, 1e22,
};

static bool dx_float_word(const char *d, dx_size n, const char *w) {
	dx_size i = 0;
	for (; w[i] != 0; i++) {
		if (i >= n || (d[i] | 0x20) != w[i]) return false;
	}
	return true;
}

__attribute__((noreturn)) static void dx_float_inexact(void) {
	dx_panic_cstr("reading this float exactly needs the C library, which a freestanding build has none of");
}

bool dx_rt_parse_float(dx_string s, dx_f64 *out) {
	const char *d = dx_str_data(s);
	dx_size n = s.len, i = 0;
	if (n == 0 || d[0] == ' ' || d[0] == '\t' || d[0] == '\n') return false;
	bool neg = false;
	if (d[i] == '+' || d[i] == '-') neg = d[i++] == '-';
	if (dx_float_word(d + i, n - i, "inf") || dx_float_word(d + i, n - i, "nan") ||
		(i + 1 < n && d[i] == '0' && (d[i + 1] | 0x20) == 'x')) {
		dx_float_inexact();
	}
	uint64_t w = 0;
	int digits = 0, exp10 = 0;
	bool any = false;
	for (; i < n && d[i] >= '0' && d[i] <= '9'; i++) {
		any = true;
		if (w == 0 && d[i] == '0') continue;
		if (digits == 19) dx_float_inexact();
		w = w * 10 + (uint64_t)(d[i] - '0');
		digits++;
	}
	if (i < n && d[i] == '.') {
		for (i++; i < n && d[i] >= '0' && d[i] <= '9'; i++) {
			any = true;
			if (w == 0 && d[i] == '0') {
				exp10--;
				continue;
			}
			if (digits == 19) dx_float_inexact();
			w = w * 10 + (uint64_t)(d[i] - '0');
			digits++;
			exp10--;
		}
	}
	if (!any) return false;
	if (i < n && (d[i] | 0x20) == 'e') {
		i++;
		bool eneg = false;
		if (i < n && (d[i] == '+' || d[i] == '-')) eneg = d[i++] == '-';
		if (i >= n) return false;
		int e = 0;
		for (; i < n && d[i] >= '0' && d[i] <= '9'; i++) {
			if (e < 100000) e = e * 10 + (d[i] - '0');
		}
		exp10 += eneg ? -e : e;
	}
	if (i != n) return false;
	double v;
	if (w == 0) {
		v = 0.0;
	} else {
		/* A power above 22 may still be exact when w is small enough to
		 * take the surplus as an integer. */
		while (exp10 > 22 && w <= (UINT64_C(1) << 53) / 10) {
			w *= 10;
			exp10--;
		}
		if (w > (UINT64_C(1) << 53) || exp10 > 22 || exp10 < -22) dx_float_inexact();
		v = (double)w;
		v = exp10 >= 0 ? v * dx_pow10[exp10] : v / dx_pow10[-exp10];
	}
	*out = neg ? -v : v;
	return true;
}

void dx_rt_wipe(void *p, dx_size n) {
	volatile unsigned char *d = p;
	for (dx_size i = 0; i < n; i++) d[i] = 0;
}

const char *dx_rt_strerror(int code) {
	(void)code;
	return "error code from no system";
}

/* ------------------------------------------------------------------ */
/* The exact half of std/math, on the bits. Each is weak, for a host
 * that links a C math library. */

typedef union { double f; uint64_t u; } dx_bits;

__attribute__((weak)) double fabs(double x) {
	dx_bits b = { x };
	b.u &= ~(UINT64_C(1) << 63);
	return b.f;
}

/* sqrt is one instruction on both architectures, correctly rounded. */
__attribute__((weak)) double sqrt(double x) {
#if defined(__x86_64__)
	double r;
	__asm__("sqrtsd %1, %0" : "=x"(r) : "x"(x));
	return r;
#elif defined(__aarch64__)
	double r;
	__asm__("fsqrt %d0, %d1" : "=w"(r) : "w"(x));
	return r;
#else
	return __builtin_sqrt(x);
#endif
}

__attribute__((weak)) double trunc(double x) {
	dx_bits b = { x };
	int e = (int)((b.u >> 52) & 0x7ff) - 1023;
	if (e >= 52) return x; /* already an integer, an infinity or a NaN */
	if (e < 0) {
		b.u &= UINT64_C(1) << 63; /* a signed zero */
		return b.f;
	}
	b.u &= ~((UINT64_C(1) << (52 - e)) - 1);
	return b.f;
}

__attribute__((weak)) double floor(double x) {
	double t = trunc(x);
	return (t != x && x < 0) ? t - 1.0 : t;
}

__attribute__((weak)) double ceil(double x) {
	double t = trunc(x);
	return (t != x && x > 0) ? t + 1.0 : t;
}

/* Half away from zero, as C's round. */
__attribute__((weak)) double round(double x) {
	double t = trunc(x);
	double frac = fabs(x - t);
	if (frac >= 0.5) t += x < 0 ? -1.0 : 1.0;
	return t;
}

__attribute__((weak)) double fmin(double a, double b) {
	if (a != a) return b;
	if (b != b) return a;
	if (a == b) { /* -0 is the smaller zero */
		dx_bits x = { a };
		return (x.u >> 63) ? a : b;
	}
	return a < b ? a : b;
}

__attribute__((weak)) double fmax(double a, double b) {
	if (a != a) return b;
	if (b != b) return a;
	if (a == b) {
		dx_bits x = { a };
		return (x.u >> 63) ? b : a;
	}
	return a > b ? a : b;
}

/* The remainder of a / b with a's sign, exact: the long division of the
 * two significands a bit at a time, as musl does it. */
__attribute__((weak)) double fmod(double a, double b) {
	dx_bits ux = { a }, uy = { b };
	int ex = (int)((ux.u >> 52) & 0x7ff), ey = (int)((uy.u >> 52) & 0x7ff);
	uint64_t sx = ux.u >> 63, uxi = ux.u;
	if ((uy.u << 1) == 0 || b != b || ex == 0x7ff) return (a * b) / (a * b);
	if ((uxi << 1) <= (uy.u << 1)) {
		if ((uxi << 1) == (uy.u << 1)) return 0 * a;
		return a;
	}
	if (!ex) {
		for (uint64_t i = uxi << 12; i >> 63 == 0; ex--, i <<= 1) {}
		uxi <<= -ex + 1;
	} else {
		uxi &= UINT64_MAX >> 12;
		uxi |= UINT64_C(1) << 52;
	}
	uint64_t uyi = uy.u;
	if (!ey) {
		for (uint64_t i = uyi << 12; i >> 63 == 0; ey--, i <<= 1) {}
		uyi <<= -ey + 1;
	} else {
		uyi &= UINT64_MAX >> 12;
		uyi |= UINT64_C(1) << 52;
	}
	for (; ex > ey; ex--) {
		uint64_t i = uxi - uyi;
		if (i >> 63 == 0) {
			if (i == 0) return 0 * a;
			uxi = i;
		}
		uxi <<= 1;
	}
	uint64_t i = uxi - uyi;
	if (i >> 63 == 0) {
		if (i == 0) return 0 * a;
		uxi = i;
	}
	for (; uxi >> 52 == 0; uxi <<= 1, ex--) {}
	if (ex > 0) {
		uxi -= UINT64_C(1) << 52;
		uxi |= (uint64_t)ex << 52;
	} else {
		uxi >>= -ex + 1;
	}
	uxi |= sx << 63;
	ux.u = uxi;
	return ux.f;
}

