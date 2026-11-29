/* Text to the 16-bit floats and f32 (docs/f16.md, step 5), and to a
 * double for a build with no C library: a decimal or a hexadecimal
 * float read exactly, on big numbers, and rounded once. Rounded to odd
 * at 53 bits, a double is what an f32, a bf16 or an f16 rounds from as
 * from the text itself, which strtod and a rounding to nearest would
 * not give: a decimal near a halfway point of the narrow format would
 * round twice. Included by deox_float.c (freestanding) and deox.c
 * (hosted), where the big numbers are each thread's. */

#ifndef DX_PARSE_STATE
#define DX_PARSE_STATE static
#endif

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
 * that the true value is a little above q * 2^bexp; or, when odd is
 * set, q * 2^bexp rounded to odd: toward zero, with the last bit set
 * when that dropped anything, which a narrower format rounds from as
 * from the exact value (Boldo and Melquiond, 2008). */
static double dx_make_double(dx_w128 q, int bexp, bool sticky, bool odd) {
	int L = dx_w128_bits(q);
	int e = L - 1 + bexp; /* the value is in [2^e, 2^(e+1)) */
	if (e > 1023) return __builtin_inf();
	int drop = e >= -1022 ? L - 53 : (-1074 - bexp); /* bits below the last kept */
	uint64_t mant;
	if (drop <= 0) {
		mant = dx_w128_shl(q, -drop).lo;
	} else if (drop > L + 1) {
		return 0.0; /* below half the smallest subnormal */
	} else {
		dx_w128 rest = dx_w128_and(q, dx_w128_mask(drop));
		dx_w128 half = dx_w128_shl(dx_w128_of(1), drop - 1);
		mant = dx_w128_shr(q, drop).lo;
		if (odd) {
			if (!dx_w128_is_zero(rest) || sticky) mant |= 1;
		} else {
			/* Half to even; sticky breaks a tie upward. */
			int c = dx_w128_cmp(rest, half);
			if (c > 0 || (c == 0 && (sticky || (mant & 1)))) mant++;
		}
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
 * dx_rt_parse_float does with it, rounded to nearest, or to odd. */
static bool dx_parse_exact(dx_string s, dx_f64 *out, bool odd) {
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
		v = m == 0 ? 0.0 : dx_make_double(dx_w128_or(dx_w128_shl(dx_w128_of(m), 2), dx_w128_of(sticky)), bexp - 2, false, odd);
	} else {
		/* Decimal. The first 800 significant digits, and a 1 after them
		 * when any digit past them is not 0: enough to decide every
		 * rounding a double has. */
		DX_PARSE_STATE char dig[802];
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
			DX_PARSE_STATE dx_bin num, den;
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
				v = dx_make_double(dx_w128_or(dx_w128_shl(dx_w128_of(top), 2), dx_w128_of(sticky)), drop - 2, false, odd);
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
				dx_w128 q = dx_w128_of(0);
				DX_PARSE_STATE dx_bin t;
				for (int bit = 68; bit >= 0; bit--) {
					t = den;
					dx_bin_shl(&t, bit);
					if (dx_bin_cmp(&num, &t) >= 0) {
						dx_bin_sub(&num, &t);
						q = dx_w128_or(q, dx_w128_shl(dx_w128_of(1), bit));
					}
				}
				bool sticky = num.n != 0;
				v = dx_make_double(dx_w128_or(dx_w128_shl(q, 1), dx_w128_of(sticky)), -s - 1, false, odd);
			}
		}
	}
	if (i != n) return false;
	*out = neg ? -v : v;
	return true;
}

/* s, a float as strtod reads one, rounded to odd at 53 bits. */
bool dx_rt_parse_odd(dx_string s, dx_f64 *out) { return dx_parse_exact(s, out, true); }
