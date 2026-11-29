/* Exact conversions between doubles and text, for a build with no C
 * library (deox_free.c includes this). A hosted build has snprintf and
 * strtod; these give what glibc's give, digit for digit and bit for
 * bit, by doing the arithmetic exactly on big numbers rather than by
 * any shortcut: a double is m * 2^e exactly, and so is its decimal
 * expansion, which is at most 767 significant digits. They are slow
 * next to Ryu or Eisel-Lemire, and they are short and plainly right.
 * TestFreestandingMath holds them to the C library's. */

/* ------------------------------------------------------------------ */
/* Decimal digits of a double, exactly: a big number in base 10^9. */

#define DX_DEC_LIMBS 96 /* 864 decimal digits: more than any double has */

typedef struct {
	uint32_t l[DX_DEC_LIMBS]; /* least significant first */
	int n;
} dx_decimal;

static void dx_decimal_mul(dx_decimal *b, uint32_t m) {
	uint64_t carry = 0;
	for (int i = 0; i < b->n; i++) {
		uint64_t v = (uint64_t)b->l[i] * m + carry;
		b->l[i] = (uint32_t)(v % 1000000000u);
		carry = v / 1000000000u;
	}
	while (carry != 0 && b->n < DX_DEC_LIMBS) {
		b->l[b->n++] = (uint32_t)(carry % 1000000000u);
		carry /= 1000000000u;
	}
}

/* The exact decimal digits of |v|, v finite and not zero, into out (no
 * leading zero, no trailing zeros), and where the point stands: the
 * value is 0.DIGITS * 10^point. Returns the number of digits. */
static int dx_digits_of(double v, char *out, int *point) {
	union { double f; uint64_t u; } b = { v };
	int bexp = (int)((b.u >> 52) & 0x7ff);
	uint64_t m = b.u & ((UINT64_C(1) << 52) - 1);
	if (bexp == 0) {
		bexp = 1; /* subnormal */
	} else {
		m |= UINT64_C(1) << 52;
	}
	int e = bexp - 1075; /* v = m * 2^e */
	while (m != 0 && (m & 1) == 0) {
		m >>= 1;
		e++;
	}
	dx_decimal d = { { 0 }, 0 };
	d.l[0] = (uint32_t)(m % 1000000000u);
	d.l[1] = (uint32_t)((m / 1000000000u) % 1000000000u);
	d.l[2] = (uint32_t)(m / 1000000000000000000u);
	d.n = d.l[2] ? 3 : d.l[1] ? 2 : 1;
	int shift = 0; /* the digits are those of d * 10^-shift */
	if (e >= 0) {
		for (; e >= 29; e -= 29) dx_decimal_mul(&d, UINT32_C(1) << 29);
		if (e > 0) dx_decimal_mul(&d, UINT32_C(1) << e);
	} else {
		/* m / 2^k = m * 5^k / 10^k */
		int k = -e;
		shift = k;
		for (; k >= 13; k -= 13) dx_decimal_mul(&d, 1220703125u); /* 5^13 */
		uint32_t p = 1;
		for (; k > 0; k--) p *= 5;
		if (p > 1) dx_decimal_mul(&d, p);
	}
	/* Most significant limb without padding, the others as nine digits. */
	int n = 0;
	uint32_t top = d.l[d.n - 1];
	char tmp[10];
	int t = 0;
	do {
		tmp[t++] = (char)('0' + top % 10);
		top /= 10;
	} while (top != 0);
	while (t > 0) out[n++] = tmp[--t];
	for (int i = d.n - 2; i >= 0; i--) {
		uint32_t x = d.l[i];
		for (int j = 8; j >= 0; j--) {
			out[n + j] = (char)('0' + x % 10);
			x /= 10;
		}
		n += 9;
	}
	*point = n - shift;
	while (n > 1 && out[n - 1] == '0') n--;
	return n;
}

/* Rounds the digits d[0..n) to keep digits, half to even on the exact
 * value, as glibc rounds in the default mode. keep may be 0 or less:
 * the value rounds to zero, or up to a 1 one place higher. The kept
 * digits are written to out (keep of them, or 1 when it rounded up past
 * all of them), and *point moves when a carry adds a digit. Returns the
 * number of digits in out, 0 when the value rounded to zero. */
static int dx_round_digits(const char *d, int n, int keep, char *out, int *point) {
	if (keep >= n) {
		for (int i = 0; i < n; i++) out[i] = d[i];
		return n;
	}
	bool up;
	if (keep < 0) {
		up = false;
	} else {
		char first = d[keep];
		if (first > '5') {
			up = true;
		} else if (first < '5') {
			up = false;
		} else {
			bool more = false;
			for (int i = keep + 1; i < n; i++) {
				if (d[i] != '0') {
					more = true;
					break;
				}
			}
			/* A tie: to even, and the digit before the kept ones is 0. */
			up = more || (keep > 0 ? ((d[keep - 1] - '0') & 1) : false);
		}
	}
	if (keep <= 0) {
		if (!up) return 0;
		out[0] = '1';
		*point += 1 - keep;
		return 1;
	}
	for (int i = 0; i < keep; i++) out[i] = d[i];
	if (up) {
		int i = keep - 1;
		while (i >= 0 && out[i] == '9') out[i--] = '0';
		if (i >= 0) {
			out[i]++;
		} else {
			/* 999 became 1000: the same number of digits, a 1 and the
			 * zeros the carry left, and the point a place on. */
			out[0] = '1';
			(*point)++;
		}
	}
	return keep;
}

static void dx_fmt_put(dx_sb *sb, char c) { dx_sb_push_bytes(sb, &c, 1); }

static void dx_fmt_exp(dx_sb *sb, int x) {
	dx_fmt_put(sb, 'e');
	dx_fmt_put(sb, x < 0 ? '-' : '+');
	if (x < 0) x = -x;
	char tmp[8];
	int t = 0;
	do {
		tmp[t++] = (char)('0' + x % 10);
		x /= 10;
	} while (x != 0);
	if (t < 2) tmp[t++] = '0';
	while (t > 0) dx_fmt_put(sb, tmp[--t]);
}

/* %.Pe of digits d[0..n) at point (value 0.d * 10^point, n == 0 for
 * zero), and with trim the trailing zeros taken off as %g does. */
static void dx_fmt_e(dx_sb *sb, const char *d, int n, int point, int prec, bool trim) {
	char r[900];
	int x = point - 1;
	int k = n == 0 ? 0 : dx_round_digits(d, n, prec + 1, r, &point);
	if (n != 0) x = point - 1;
	else x = 0;
	int total = prec + 1;
	if (trim) {
		while (total > 1 && (total > k || r[total - 1] == '0')) total--;
	}
	dx_fmt_put(sb, k > 0 ? r[0] : '0');
	if (total > 1) {
		dx_fmt_put(sb, '.');
		for (int i = 1; i < total; i++) dx_fmt_put(sb, i < k ? r[i] : '0');
	}
	dx_fmt_exp(sb, x);
}

/* %.Pf, likewise. */
static void dx_fmt_f(dx_sb *sb, const char *d, int n, int point, int prec, bool trim) {
	char r[900];
	int k = n == 0 ? 0 : dx_round_digits(d, n, point + prec, r, &point);
	if (k == 0) point = 1; /* rounded to zero: one 0 before the point */
	/* The integer part: the digits before the point, zeros past them. */
	if (point <= 0 || k == 0) {
		dx_fmt_put(sb, '0');
	} else {
		for (int i = 0; i < point; i++) dx_fmt_put(sb, i < k ? r[i] : '0');
	}
	int frac = prec;
	if (trim) {
		/* The last fraction digit that is not a zero. */
		int last = 0;
		for (int i = 1; i <= prec; i++) {
			int at = point + i - 1; /* index of fraction digit i in r */
			char c = (k == 0 || at < 0 || at >= k) ? '0' : r[at];
			if (c != '0') last = i;
		}
		frac = last;
	}
	if (frac > 0) {
		dx_fmt_put(sb, '.');
		for (int i = 1; i <= frac; i++) {
			int at = point + i - 1;
			dx_fmt_put(sb, (k == 0 || at < 0 || at >= k) ? '0' : r[at]);
		}
	}
}

/* What snprintf(buf, n, "%.<prec><type>", v) writes, type e, f or g,
 * but for a NaN, which is "nan" whatever its sign, as in deox.c. */
static void dx_fmt_double(dx_sb *sb, double v, char type, int prec) {
	if (v != v) {
		dx_sb_push_bytes(sb, "nan", 3);
		return;
	}
	union { double f; uint64_t u; } b = { v };
	bool neg = (b.u >> 63) != 0;
	if (neg) dx_fmt_put(sb, '-');
	if (v == __builtin_inf() || v == -__builtin_inf()) {
		dx_sb_push_bytes(sb, "inf", 3);
		return;
	}
	if (prec < 0) prec = 6;
	char d[800];
	int point = 0, n = 0;
	if (v != 0) n = dx_digits_of(v, d, &point);
	switch (type) {
	case 'e':
		dx_fmt_e(sb, d, n, point, prec, false);
		return;
	case 'f':
		dx_fmt_f(sb, d, n, point, prec, false);
		return;
	}
	/* %g: P significant digits; the exponent X the %e form would have
	 * decides, and trailing zeros go. */
	int p = prec == 0 ? 1 : prec;
	int x = 0;
	if (n != 0) {
		char r[900];
		int pt = point;
		int k = dx_round_digits(d, n, p, r, &pt);
		x = k == 0 ? 0 : pt - 1;
	}
	if (x < -4 || x >= p) {
		dx_fmt_e(sb, d, n, point, p - 1, true);
	} else {
		dx_fmt_f(sb, d, n, point, p - 1 - x, true);
	}
}

void dx_sb_push_f64(dx_sb *sb, dx_f64 v) { dx_fmt_double(sb, v, 'g', 6); }

void dx_sb_push_fmt_f64(dx_sb *sb, dx_f64 v, const char *spec, dx_size speclen) {
	dx_spec sp = dx_parse_spec(spec, speclen);
	char type = sp.type == 'e' ? 'e' : sp.type == 'f' ? 'f' : 'g';
	dx_sb tmp = dx_sb_new();
	dx_fmt_double(&tmp, v, type, sp.prec);
	dx_pad_push_text(sb, tmp.data, tmp.len, &sp, true);
	dx_sb_drop(&tmp);
}

#include "deox_parse.c"

/* strtod in the C locale, held to consuming all of s. */
bool dx_rt_parse_float(dx_string s, dx_f64 *out) { return dx_parse_exact(s, out, false); }
