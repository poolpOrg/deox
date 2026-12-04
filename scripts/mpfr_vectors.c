/* The reference results of std/math/bigfloat's arithmetic, from MPFR
 * (docs/bigfloat.md, step 2): scripts/mpfr_vectors.sh builds this
 * against the system's MPFR and GMP and writes its output to
 * std/math/bigfloat/testdata/mpfr.txt.
 *
 * Both sides draw the same operands from xorshift64, block by block:
 * one block per operation, precision and rounding mode, seeded from
 * the three. A case's result is written as text, the block's texts
 * are joined with newlines, and the file holds the block's FNV-1a
 * checksum of that, so that it stays small at 4096 bits. The test,
 * std/math/bigfloat/vectors_test.dx, draws the same cases, computes
 * them with the package, and compares checksums; with -v OP PREC MODE
 * this program prints the block's cases one per line instead, to find
 * the one that differs.
 *
 * The exponent range is MPFR's widest that its round-to-nearest-away
 * allows, emin = 2 - 2^62 and emax = 2^62 - 1, as the package's is. */
#define _POSIX_C_SOURCE 200809L
#include <gmp.h>
#include <mpfr.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static uint64_t rng;

static uint64_t next(void) {
	rng ^= rng << 13;
	rng ^= rng >> 7;
	rng ^= rng << 17;
	return rng;
}

static void seed(int op, long prec, int mode) {
	rng = UINT64_C(0x9e3779b97f4a7c15) ^ ((uint64_t)op << 48) ^ ((uint64_t)prec << 16) ^ (uint64_t)mode;
	for (int i = 0; i < 4; i++) next();
}

#define EMAX ((mpfr_exp_t)((INT64_C(1) << 62) - 1))
#define EMIN ((mpfr_exp_t)(2 - (INT64_C(1) << 62)))

/* The six modes in the order of bigfloat.Rounding: HalfEven, HalfUp,
 * Down, Up, Ceiling, Floor. HalfUp has no mpfr_rnd_t: it is MPFR's
 * mpfr_round_nearest_away, and -1 here. */
static const char *mode_names[6] = {"HalfEven", "HalfUp", "Down", "Up", "Ceiling", "Floor"};
static const int mode_rnd[6] = {MPFR_RNDN, -1, MPFR_RNDZ, MPFR_RNDA, MPFR_RNDU, MPFR_RNDD};

static const long precs[] = {1, 2, 3, 24, 53, 64, 65, 113, 128, 200, 256, 1000, 4096, 10000};
#define NPRECS (sizeof precs / sizeof precs[0])
static const long ats[] = {1, 2, 24, 53, 64, 113, 300};
#define NATS (sizeof ats / sizeof ats[0])

enum { ADD, SUB, MUL, DIV, SQRT, FMA, POW, AT, FROM_F64, TO_F64, TO_INT, PARSE, PARSE_HEX, SCI, FIXED,
       EXP, LOG, POWER, SIN, COS, TAN, ATAN, PI, E, LN2, NOPS };
static const char *op_names[NOPS] = {"add", "sub", "mul", "div", "sqrt", "fma", "pow", "at", "from_f64", "to_f64", "to_bigint", "parse", "parse_hex", "format_sci", "format_fixed",
                                     "exp", "log", "power", "sin", "cos", "tan", "atan", "pi", "e", "ln2"};

/* How many cases a block has: fewer at the large precisions and for
 * the functions, one for a constant. */
static int cases(int op, long prec) {
	if (op >= PI) return 1;
	int n = prec >= 4096 ? 30 : prec >= 1000 ? 60 : 150;
	if (op >= EXP) n /= 3;
	return n;
}

/* A drawn operand of precision prec: one case in sixteen a zero, an
 * infinity or a NaN; else a random significand, sometimes with its low
 * half all zeros or all ones, or just above a power of two, at a small
 * exponent, a medium one, or one at an end of the range. */
static void draw(mpfr_t x, long prec) {
	mpfr_init2(x, prec);
	if (next() % 16 == 0) {
		switch (next() % 5) {
		case 0: mpfr_set_zero(x, 1); break;
		case 1: mpfr_set_zero(x, -1); break;
		case 2: mpfr_set_inf(x, 1); break;
		case 3: mpfr_set_inf(x, -1); break;
		default: mpfr_set_nan(x); break;
		}
		return;
	}
	int neg = next() & 1;
	long words = (prec + 63) / 64;
	uint64_t *w = malloc(words * sizeof *w);
	for (long i = 0; i < words; i++) w[i] = next();
	mpz_t m, t;
	mpz_inits(m, t, NULL);
	mpz_import(m, words, -1, sizeof *w, 0, 0, w);
	free(w);
	mpz_fdiv_r_2exp(m, m, prec);
	mpz_setbit(m, prec - 1);
	switch (next() % 4) {
	case 1:
		mpz_fdiv_q_2exp(m, m, prec / 2);
		mpz_mul_2exp(m, m, prec / 2);
		break;
	case 2:
		mpz_set_ui(t, 1);
		mpz_mul_2exp(t, t, prec / 2);
		mpz_sub_ui(t, t, 1);
		mpz_ior(m, m, t);
		break;
	case 3:
		mpz_set_ui(m, 1);
		mpz_mul_2exp(m, m, prec - 1);
		mpz_add_ui(m, m, next() % 4);
		mpz_fdiv_r_2exp(m, m, prec);
		mpz_setbit(m, prec - 1);
		break;
	}
	int64_t e;
	uint64_t k = next() % 8;
	if (k < 6) {
		e = (int64_t)(next() % 41) - 20;
	} else if (k == 6) {
		e = (int64_t)(next() % 2001) - 1000;
	} else if (next() & 1) {
		e = EMAX - (int64_t)(next() % 4);
	} else {
		e = EMIN + (int64_t)(next() % 4);
	}
	if (neg) mpz_neg(m, m);
	mpfr_set_z_2exp(x, m, e - prec, MPFR_RNDN);
	mpz_clears(m, t, NULL);
}

static char *out;
static size_t outlen, outcap;
static int verbose;

static void put(const char *s) {
	size_t n = strlen(s);
	if (outlen + n + 2 > outcap) {
		outcap = (outlen + n + 2) * 2;
		out = realloc(out, outcap);
	}
	if (outlen > 0) out[outlen++] = '\n';
	memcpy(out + outlen, s, n);
	outlen += n;
	out[outlen] = 0;
	if (verbose) printf("%s\n", s);
}

/* The constants with an argument, for mpfr_round_nearest_away. */
static int const_e(mpfr_ptr r, int unused, mpfr_rnd_t rnd) {
	(void)unused;
	mpfr_t one;
	mpfr_init2(one, 2);
	mpfr_set_ui(one, 1, MPFR_RNDN);
	int t = mpfr_exp(r, one, rnd);
	mpfr_clear(one);
	return t;
}
static int const_pi(mpfr_ptr r, int unused, mpfr_rnd_t rnd) {
	(void)unused;
	return mpfr_const_pi(r, rnd);
}
static int const_ln2(mpfr_ptr r, int unused, mpfr_rnd_t rnd) {
	(void)unused;
	return mpfr_const_log2(r, rnd);
}

/* A float as the test writes it: nan, inf, -inf, 0, -0, or the
 * significand of exactly prec bits in hexadecimal and the power of two
 * it is multiplied by, -0x1fp-4; then the ternary value. */
static void put_float(mpfr_t x, int t) {
	char *s;
	if (mpfr_nan_p(x)) {
		s = strdup("nan");
	} else if (mpfr_inf_p(x)) {
		s = strdup(mpfr_signbit(x) ? "-inf" : "inf");
	} else if (mpfr_zero_p(x)) {
		s = strdup(mpfr_signbit(x) ? "-0" : "0");
	} else {
		mpz_t m;
		mpz_init(m);
		mpfr_exp_t e = mpfr_get_z_2exp(m, x);
		int neg = mpz_sgn(m) < 0;
		mpz_abs(m, m);
		char *h = mpz_get_str(NULL, 16, m);
		size_t n = strlen(h) + 64;
		s = malloc(n);
		snprintf(s, n, "%s0x%sp%lld", neg ? "-" : "", h, (long long)e);
		free(h);
		mpz_clear(m);
	}
	int sign = t > 0 ? 1 : t < 0 ? -1 : 0;
	size_t n = strlen(s) + 8;
	char *line = malloc(n);
	snprintf(line, n, "%s %d", s, sign);
	put(line);
	free(line);
	free(s);
}

static uint64_t fnv64(const char *s, size_t n) {
	uint64_t h = UINT64_C(0xcbf29ce484222325);
	for (size_t i = 0; i < n; i++) {
		h ^= (unsigned char)s[i];
		h *= UINT64_C(0x100000001b3);
	}
	return h;
}

/* One case of op at prec in mode. */
static void one(int op, long prec, int mode) {
	mpfr_rnd_t rnd = mode_rnd[mode] < 0 ? MPFR_RNDN : (mpfr_rnd_t)mode_rnd[mode];
	int away = mode_rnd[mode] < 0;
	mpfr_t a, b, c, r;
	int t = 0;
	mpfr_init2(r, prec);
	switch (op) {
	case ADD: case SUB: case MUL: case DIV:
		draw(a, prec);
		draw(b, prec);
		if (op == ADD) t = away ? mpfr_round_nearest_away(mpfr_add, r, a, b) : mpfr_add(r, a, b, rnd);
		if (op == SUB) t = away ? mpfr_round_nearest_away(mpfr_sub, r, a, b) : mpfr_sub(r, a, b, rnd);
		if (op == MUL) t = away ? mpfr_round_nearest_away(mpfr_mul, r, a, b) : mpfr_mul(r, a, b, rnd);
		if (op == DIV) t = away ? mpfr_round_nearest_away(mpfr_div, r, a, b) : mpfr_div(r, a, b, rnd);
		put_float(r, t);
		mpfr_clears(a, b, NULL);
		break;
	case SQRT:
		draw(a, prec);
		t = away ? mpfr_round_nearest_away(mpfr_sqrt, r, a) : mpfr_sqrt(r, a, rnd);
		put_float(r, t);
		mpfr_clear(a);
		break;
	case FMA:
		draw(a, prec);
		draw(b, prec);
		draw(c, prec);
		t = away ? mpfr_round_nearest_away(mpfr_fma, r, a, b, c) : mpfr_fma(r, a, b, c, rnd);
		put_float(r, t);
		mpfr_clears(a, b, c, NULL);
		break;
	case POW: {
		draw(a, prec);
		uint64_t k = next() % 8;
		unsigned long n = k < 5 ? next() % 10 : k < 7 ? next() % 200 : next() % 100000;
		t = away ? mpfr_round_nearest_away(mpfr_pow_ui, r, a, n) : mpfr_pow_ui(r, a, n, rnd);
		put_float(r, t);
		mpfr_clear(a);
		break;
	}
	case AT: {
		draw(a, prec);
		long q = ats[next() % NATS];
		mpfr_set_prec(r, q);
		t = away ? mpfr_round_nearest_away(mpfr_set, r, a) : mpfr_set(r, a, rnd);
		put_float(r, t);
		mpfr_clear(a);
		break;
	}
	case FROM_F64: {
		uint64_t bits = next();
		double d;
		memcpy(&d, &bits, sizeof d);
		t = away ? mpfr_round_nearest_away(mpfr_set_d, r, d) : mpfr_set_d(r, d, rnd);
		put_float(r, t);
		break;
	}
	case TO_F64: {
		draw(a, prec);
		double d = mpfr_get_d(a, rnd);
		uint64_t bits;
		memcpy(&bits, &d, sizeof bits);
		int s = mpfr_nan_p(a) ? 0 : -mpfr_cmp_d(a, d);
		char line[64];
		/* A NaN's bits are the platform's: it is written nan. */
		if (d != d) {
			snprintf(line, sizeof line, "nan %d", s > 0 ? 1 : s < 0 ? -1 : 0);
		} else {
			snprintf(line, sizeof line, "%016llx %d", (unsigned long long)bits, s > 0 ? 1 : s < 0 ? -1 : 0);
		}
		put(line);
		mpfr_clear(a);
		break;
	}
	case TO_INT: {
		draw(a, prec);
		if (mpfr_regular_p(a)) mpfr_set_exp(a, (mpfr_exp_t)(next() % (prec + 60)) - 20);
		if (!mpfr_number_p(a)) {
			put("none");
		} else {
			mpz_t z;
			mpz_init(z);
			if (away) {
				mpfr_t i;
				mpfr_init2(i, prec + 64);
				mpfr_round(i, a);
				mpfr_get_z(z, i, MPFR_RNDN);
				mpfr_clear(i);
			} else {
				mpfr_get_z(z, a, rnd);
			}
			char *s = mpz_get_str(NULL, 10, z);
			put(s);
			free(s);
			mpz_clear(z);
		}
		mpfr_clear(a);
		break;
	}
	case PARSE: case PARSE_HEX: {
		/* An optional sign, digits with a point somewhere among them,
		 * and sometimes an exponent: of ten, or of two for the hex. */
		char s[256];
		size_t n = 0;
		if (next() & 1) s[n++] = '-';
		if (op == PARSE_HEX) {
			s[n++] = '0';
			s[n++] = 'x';
		}
		long most = op == PARSE ? 40 : (prec + 30) / 4 + 2;
		if (most > 120) most = 120;
		long digits = 1 + (long)(next() % most);
		long point = (long)(next() % (digits + 1));
		for (long i = 0; i < digits; i++) {
			if (i == point) s[n++] = '.';
			s[n++] = op == PARSE ? "0123456789"[next() % 10] : "0123456789abcdef"[next() % 16];
		}
		uint64_t k = next() % 4;
		if (k > 0) {
			uint64_t lim = k == 1 ? 30 : k == 2 ? 400 : 100000;
			long e = (long)(next() % lim);
			n += (size_t)snprintf(s + n, sizeof s - n, "%c%s%ld", op == PARSE ? 'e' : 'p', next() & 1 ? "-" : "", e);
		}
		s[n] = 0;
		char *end;
		t = away ? mpfr_round_nearest_away(mpfr_strtofr, r, s, &end, op == PARSE ? 10 : 16)
		         : mpfr_strtofr(r, s, &end, op == PARSE ? 10 : 16, rnd);
		if (*end != 0) {
			fprintf(stderr, "mpfr_strtofr stopped in %s\n", s);
			exit(1);
		}
		put_float(r, t);
		break;
	}
	case EXP: case LOG: case ATAN: case SIN: case COS: case TAN:
		draw(a, prec);
		/* Above 2^1100 a reduction by pi/2 asks for that many bits of
		 * pi: such an argument is drawn again below it. */
		if ((op == SIN || op == COS || op == TAN) && mpfr_regular_p(a) && mpfr_get_exp(a) > 1100)
			mpfr_set_exp(a, (mpfr_exp_t)(next() % 2001) - 1000);
		switch (op) {
		case EXP: t = away ? mpfr_round_nearest_away(mpfr_exp, r, a) : mpfr_exp(r, a, rnd); break;
		case LOG: t = away ? mpfr_round_nearest_away(mpfr_log, r, a) : mpfr_log(r, a, rnd); break;
		case ATAN: t = away ? mpfr_round_nearest_away(mpfr_atan, r, a) : mpfr_atan(r, a, rnd); break;
		case SIN: t = away ? mpfr_round_nearest_away(mpfr_sin, r, a) : mpfr_sin(r, a, rnd); break;
		case COS: t = away ? mpfr_round_nearest_away(mpfr_cos, r, a) : mpfr_cos(r, a, rnd); break;
		default: t = away ? mpfr_round_nearest_away(mpfr_tan, r, a) : mpfr_tan(r, a, rnd); break;
		}
		put_float(r, t);
		mpfr_clear(a);
		break;
	case POWER: {
		/* x and y drawn, or y a small integer, or x a fourth power and
		 * y a quarter, or y a half-integer: the last two hold exact
		 * powers. */
		uint64_t k = next() % 4;
		if (k == 2) {
			mpfr_init2(a, prec);
			unsigned long c = 1 + next() % 30;
			mpfr_set_ui(a, c * c * c * c, MPFR_RNDN);
			mpfr_mul_2si(a, a, 4 * ((long)(next() % 11) - 5), MPFR_RNDN);
		} else {
			draw(a, prec);
		}
		if (k == 0) {
			draw(b, prec);
		} else {
			mpfr_init2(b, prec);
			if (k == 1) {
				mpfr_set_si(b, (long)(next() % 41) - 20, MPFR_RNDN);
			} else if (k == 2) {
				mpfr_set_si(b, (long)(next() % 17) - 8, MPFR_RNDN);
				mpfr_div_2ui(b, b, 2, MPFR_RNDN);
			} else {
				mpfr_set_si(b, 2 * (long)(next() % 20) + 1, MPFR_RNDN);
				mpfr_div_2ui(b, b, 1, MPFR_RNDN);
			}
		}
		t = away ? mpfr_round_nearest_away(mpfr_pow, r, a, b) : mpfr_pow(r, a, b, rnd);
		put_float(r, t);
		mpfr_clears(a, b, NULL);
		break;
	}
	case PI: case E: case LN2: {
		int (*f)(mpfr_ptr, int, mpfr_rnd_t) = op == PI ? const_pi : op == E ? const_e : const_ln2;
		t = away ? mpfr_round_nearest_away(f, r, 0) : f(r, 0, rnd);
		put_float(r, t);
		break;
	}
	case SCI: case FIXED: {
		draw(a, prec);
		if (op == FIXED && mpfr_regular_p(a)) mpfr_set_exp(a, (mpfr_exp_t)(next() % 91) - 30);
		int digits = (int)(next() % (op == SCI ? 40 : 30));
		char *s;
		if (op == SCI) {
			mpfr_asprintf(&s, "%.*R*e", digits, rnd, a);
		} else {
			mpfr_asprintf(&s, "%.*R*f", digits, rnd, a);
		}
		put(s);
		mpfr_free_str(s);
		mpfr_clear(a);
		break;
	}
	}
	mpfr_clear(r);
}

/* Whether op is written in mode: MPFR has no nearest-away for a
 * double, nor for its formatted output. */
static int has(int op, long prec, int mode) {
	if (prec > 4096 && op < PI) return 0;
	return !(mode == 1 && (op == TO_F64 || op == SCI || op == FIXED));
}

int main(int argc, char **argv) {
	if (mpfr_set_emax(EMAX) != 0 || mpfr_set_emin(EMIN) != 0) {
		fprintf(stderr, "this MPFR does not have the exponent range\n");
		return 1;
	}
	if (argc == 5 && strcmp(argv[1], "-v") == 0) {
		verbose = 1;
		int op = -1, mode = -1;
		for (int i = 0; i < NOPS; i++) if (strcmp(op_names[i], argv[2]) == 0) op = i;
		for (int i = 0; i < 6; i++) if (strcmp(mode_names[i], argv[4]) == 0) mode = i;
		long prec = atol(argv[3]);
		if (op < 0 || mode < 0 || prec < 1) {
			fprintf(stderr, "usage: mpfr_vectors [-v OP PREC MODE]\n");
			return 2;
		}
		seed(op, prec, mode);
		for (int i = 0; i < cases(op, prec); i++) one(op, prec, mode);
		return 0;
	}
	printf("# Written by scripts/mpfr_vectors.c with MPFR %s and GMP %s; do not edit.\n", mpfr_get_version(), gmp_version);
	printf("# op precision mode cases checksum\n");
	for (int op = 0; op < NOPS; op++) {
		for (size_t p = 0; p < NPRECS; p++) {
			for (int mode = 0; mode < 6; mode++) {
				long prec = precs[p];
				if (!has(op, prec, mode)) continue;
				seed(op, prec, mode);
				outlen = 0;
				if (out) out[0] = 0;
				for (int i = 0; i < cases(op, prec); i++) one(op, prec, mode);
				printf("%s %ld %s %d %016llx\n", op_names[op], prec, mode_names[mode], cases(op, prec),
				       (unsigned long long)fnv64(out ? out : "", outlen));
			}
		}
	}
	return 0;
}
