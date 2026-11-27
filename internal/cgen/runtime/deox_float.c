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

/* What snprintf(buf, n, "%.<prec><type>", v) writes, type e, f or g. */
static void dx_fmt_double(dx_sb *sb, double v, char type, int prec) {
	union { double f; uint64_t u; } b = { v };
	bool neg = (b.u >> 63) != 0;
	if (v != v) {
		dx_sb_push_bytes(sb, neg ? "-nan" : "nan", neg ? 4 : 3);
		return;
	}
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

/* ------------------------------------------------------------------ */
/* Text to a double, exactly: a big number in base 2^32. */

#define DX_BIN_LIMBS 260 /* 8320 bits */

typedef struct {
	uint32_t l[DX_BIN_LIMBS];
	int n;
} dx_bin;

static void dx_bin_trim(dx_bin *b) {
	while (b->n > 0 && b->l[b->n - 1] == 0) b->n--;
}

static void dx_bin_mul_add(dx_bin *b, uint32_t m, uint32_t a) {
	uint64_t carry = a;
	for (int i = 0; i < b->n; i++) {
		uint64_t v = (uint64_t)b->l[i] * m + carry;
		b->l[i] = (uint32_t)v;
		carry = v >> 32;
	}
	if (carry != 0 && b->n < DX_BIN_LIMBS) b->l[b->n++] = (uint32_t)carry;
}

static int dx_bin_bits(const dx_bin *b) {
	if (b->n == 0) return 0;
	return 32 * (b->n - 1) + (32 - __builtin_clz(b->l[b->n - 1]));
}

static void dx_bin_shl(dx_bin *b, int s) {
	int w = s / 32, r = s % 32;
	if (b->n == 0) return;
	int n = b->n + w + 1;
	if (n > DX_BIN_LIMBS) n = DX_BIN_LIMBS;
	for (int i = n - 1; i >= 0; i--) {
		uint64_t hi = (i - w >= 0 && i - w < b->n) ? b->l[i - w] : 0;
		uint64_t lo = (r != 0 && i - w - 1 >= 0 && i - w - 1 < b->n) ? b->l[i - w - 1] : 0;
		b->l[i] = (uint32_t)((hi << r) | (r ? lo >> (32 - r) : 0));
	}
	b->n = n;
	dx_bin_trim(b);
}

static int dx_bin_cmp(const dx_bin *a, const dx_bin *b) {
	if (a->n != b->n) return a->n < b->n ? -1 : 1;
	for (int i = a->n - 1; i >= 0; i--) {
		if (a->l[i] != b->l[i]) return a->l[i] < b->l[i] ? -1 : 1;
	}
	return 0;
}

static void dx_bin_sub(dx_bin *a, const dx_bin *b) { /* a -= b, a >= b */
	int64_t borrow = 0;
	for (int i = 0; i < a->n; i++) {
		int64_t v = (int64_t)a->l[i] - (i < b->n ? b->l[i] : 0) - borrow;
		borrow = v < 0;
		a->l[i] = (uint32_t)(v + (borrow ? (INT64_C(1) << 32) : 0));
	}
	dx_bin_trim(a);
}

/* The double nearest q * 2^bexp (q > 0), half to even, sticky saying
 * that the true value is a little above q * 2^bexp. */
static double dx_make_double(unsigned __int128 q, int bexp, bool sticky) {
	int L = 0;
	for (unsigned __int128 t = q; t != 0; t >>= 1) L++;
	int e = L - 1 + bexp; /* the value is in [2^e, 2^(e+1)) */
	if (e > 1023) return __builtin_inf();
	int drop = e >= -1022 ? L - 53 : (-1074 - bexp); /* bits below the last kept */
	uint64_t mant;
	if (drop <= 0) {
		mant = (uint64_t)(q << -drop);
	} else if (drop > L + 1) {
		return 0.0; /* below half the smallest subnormal */
	} else {
		unsigned __int128 kept = drop >= 128 ? 0 : q >> drop;
		unsigned __int128 rest = drop >= 128 ? q : q & ((((unsigned __int128)1) << drop) - 1);
		unsigned __int128 half = ((unsigned __int128)1) << (drop - 1);
		mant = (uint64_t)kept;
		/* Half to even; sticky breaks a tie upward. */
		if (rest > half || (rest == half && (sticky || (mant & 1)))) mant++;
	}
	if (e >= -1022) {
		if (mant >> 53) { /* rounding carried to a new bit */
			mant >>= 1;
			e++;
			if (e > 1023) return __builtin_inf();
		}
		union { uint64_t u; double f; } r = { ((uint64_t)(e + 1023) << 52) | (mant & ((UINT64_C(1) << 52) - 1)) };
		return r.f;
	}
	/* Subnormal: the unit is 2^-1074, and a carry into bit 52 is the
	 * smallest normal, which the bits say by themselves. */
	union { uint64_t u; double f; } r = { mant };
	return r.f;
}

static bool dx_lower_word(const char *d, dx_size n, const char *w) {
	for (dx_size i = 0; w[i] != 0; i++) {
		if (i >= n || (d[i] | 0x20) != w[i]) return false;
	}
	return true;
}

static int dx_hex_digit(char c) {
	if (c >= '0' && c <= '9') return c - '0';
	c |= 0x20;
	if (c >= 'a' && c <= 'f') return c - 'a' + 10;
	return -1;
}

/* strtod in the C locale, held to consuming all of s: what the hosted
 * dx_rt_parse_float does with it. */
bool dx_rt_parse_float(dx_string s, dx_f64 *out) {
	const char *d = dx_str_data(s);
	dx_size n = s.len, i = 0;
	if (n == 0 || d[0] == ' ' || d[0] == '\t' || d[0] == '\n') return false;
	/* strtod skips leading white space; the hosted check refuses three
	 * kinds of it first, and the rest it lets strtod skip. */
	while (i < n && (d[i] == ' ' || (d[i] >= '\t' && d[i] <= '\r'))) i++;
	bool neg = false;
	if (i < n && (d[i] == '+' || d[i] == '-')) neg = d[i++] == '-';
	double v;
	if (dx_lower_word(d + i, n - i, "inf")) {
		i += 3;
		if (dx_lower_word(d + i, n - i, "inity")) i += 5;
		v = __builtin_inf();
	} else if (dx_lower_word(d + i, n - i, "nan")) {
		i += 3;
		if (i < n && d[i] == '(') {
			dx_size j = i + 1;
			while (j < n && ((d[j] | 0x20) >= 'a' && (d[j] | 0x20) <= 'z' || (d[j] >= '0' && d[j] <= '9') || d[j] == '_')) j++;
			if (j < n && d[j] == ')') i = j + 1;
		}
		v = __builtin_nan("");
	} else if (i + 1 < n && d[i] == '0' && (d[i + 1] | 0x20) == 'x' &&
		((i + 2 < n && dx_hex_digit(d[i + 2]) >= 0) || (i + 3 < n && d[i + 2] == '.' && dx_hex_digit(d[i + 3]) >= 0))) {
		/* A hexadecimal float: its bits, rounded once. */
		i += 2;
		uint64_t m = 0;
		int bexp = 0;
		bool sticky = false, any = false;
		for (; i < n && dx_hex_digit(d[i]) >= 0; i++) {
			any = true;
			if (m >> 60) {
				sticky |= d[i] != '0';
				bexp += 4;
			} else {
				m = m << 4 | (uint64_t)dx_hex_digit(d[i]);
			}
		}
		if (i < n && d[i] == '.') {
			for (i++; i < n && dx_hex_digit(d[i]) >= 0; i++) {
				any = true;
				if (m >> 60) {
					sticky |= d[i] != '0';
				} else {
					m = m << 4 | (uint64_t)dx_hex_digit(d[i]);
					bexp -= 4;
				}
			}
		}
		if (!any) return false;
		if (i < n && (d[i] | 0x20) == 'p') {
			dx_size j = i + 1;
			bool eneg = false;
			if (j < n && (d[j] == '+' || d[j] == '-')) eneg = d[j++] == '-';
			if (j < n && d[j] >= '0' && d[j] <= '9') {
				int e = 0;
				for (; j < n && d[j] >= '0' && d[j] <= '9'; j++) {
					if (e < 100000) e = e * 10 + (d[j] - '0');
				}
				bexp += eneg ? -e : e;
				i = j;
			}
		}
		/* Two spare bits below, for the sticky to sit under. */
		v = m == 0 ? 0.0 : dx_make_double(((unsigned __int128)m << 2) | (sticky ? 1 : 0), bexp - 2, false);
	} else {
		/* Decimal. The first 800 significant digits, and a 1 after them
		 * when any digit past them is not 0: enough to decide every
		 * rounding a double has. */
		static char dig[802];
		int nd = 0, exp10 = 0;
		bool any = false, more = false;
		for (; i < n && d[i] >= '0' && d[i] <= '9'; i++) {
			any = true;
			if (nd == 0 && d[i] == '0') continue;
			if (nd < 800) dig[nd++] = d[i];
			else {
				more |= d[i] != '0';
				exp10++;
			}
		}
		if (i < n && d[i] == '.') {
			for (i++; i < n && d[i] >= '0' && d[i] <= '9'; i++) {
				any = true;
				if (nd == 0 && d[i] == '0') {
					exp10--;
					continue;
				}
				if (nd < 800) {
					dig[nd++] = d[i];
					exp10--;
				} else {
					more |= d[i] != '0';
				}
			}
		}
		if (!any) return false;
		if (i < n && (d[i] | 0x20) == 'e') {
			dx_size j = i + 1;
			bool eneg = false;
			if (j < n && (d[j] == '+' || d[j] == '-')) eneg = d[j++] == '-';
			if (j < n && d[j] >= '0' && d[j] <= '9') {
				int e = 0;
				for (; j < n && d[j] >= '0' && d[j] <= '9'; j++) {
					if (e < 100000) e = e * 10 + (d[j] - '0');
				}
				exp10 += eneg ? -e : e;
				i = j;
			}
		}
		if (more) {
			dig[nd++] = '1';
			exp10--;
		}
		if (nd == 0) {
			v = 0.0;
		} else if (nd + exp10 > 310) {
			v = __builtin_inf();
		} else if (nd + exp10 < -330) {
			v = 0.0;
		} else {
			static dx_bin num, den;
			num.n = 0;
			for (int k = 0; k < nd; k++) {
				if (num.n == 0) {
					num.l[0] = (uint32_t)(dig[k] - '0');
					num.n = num.l[0] ? 1 : 0;
				} else {
					dx_bin_mul_add(&num, 10, (uint32_t)(dig[k] - '0'));
				}
			}
			if (exp10 >= 0) {
				for (int k = 0; k < exp10; k++) dx_bin_mul_add(&num, 10, 0);
				/* The top 64 bits, and whether any below them is set. */
				int L = dx_bin_bits(&num);
				int drop = L > 64 ? L - 64 : 0;
				uint64_t top = 0;
				for (int b = L - 1; b >= drop; b--) {
					top = top << 1 | ((num.l[b / 32] >> (b % 32)) & 1);
				}
				bool sticky = false;
				for (int b = 0; b < drop && !sticky; b++) sticky = (num.l[b / 32] >> (b % 32)) & 1;
				v = dx_make_double(((unsigned __int128)top << 2) | (sticky ? 1 : 0), drop - 2, false);
			} else {
				den.l[0] = 1;
				den.n = 1;
				for (int k = 0; k < -exp10; k++) dx_bin_mul_add(&den, 10, 0);
				/* Scale the numerator so that the quotient has 66 to 67
				 * bits, then divide a bit at a time. */
				int s = 66 + dx_bin_bits(&den) - dx_bin_bits(&num);
				/* num / den = q * 2^-s: a numerator too short is
				 * shifted up, one too long has the denominator shifted
				 * up instead. */
				if (s >= 0) dx_bin_shl(&num, s);
				else dx_bin_shl(&den, -s);
				unsigned __int128 q = 0;
				static dx_bin t;
				for (int bit = 68; bit >= 0; bit--) {
					t = den;
					dx_bin_shl(&t, bit);
					if (dx_bin_cmp(&num, &t) >= 0) {
						dx_bin_sub(&num, &t);
						q |= ((unsigned __int128)1) << bit;
					}
				}
				bool sticky = num.n != 0;
				v = dx_make_double((q << 1) | (sticky ? 1 : 0), -s - 1, false);
			}
		}
	}
	if (i != n) return false;
	*out = neg ? -v : v;
	return true;
}
