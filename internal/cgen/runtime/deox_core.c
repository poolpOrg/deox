/* The core's functions (deox_core.h says what the core is). It is
 * compiled after deox_core.h, which deox.h includes: deox.c includes it
 * in place, and the freestanding test compiles it with -include
 * deox_core.h. */

/* ------------------------------------------------------------------ */
/* Strings                                                             */

static dx_strbuf *dx_strbuf_alloc(dx_size len) {
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + len + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	return b;
}

dx_string dx_str_from(const char *data, dx_size len) {
	dx_strbuf *b = dx_strbuf_alloc(len);
	__builtin_memcpy(b->data, data, len);
	return (dx_string){b, 0, len};
}

dx_string dx_str_concat(dx_string a, dx_string b) {
	dx_strbuf *r = dx_strbuf_alloc(a.len + b.len);
	__builtin_memcpy(r->data, dx_str_data(a), a.len);
	__builtin_memcpy(r->data + a.len, dx_str_data(b), b.len);
	return (dx_string){r, 0, a.len + b.len};
}

int dx_str_cmp(dx_string a, dx_string b) {
	dx_size n = a.len < b.len ? a.len : b.len;
	int c = __builtin_memcmp(dx_str_data(a), dx_str_data(b), n);
	if (c != 0) return c;
	return a.len < b.len ? -1 : a.len > b.len ? 1 : 0;
}

/* ------------------------------------------------------------------ */
/* strbuf                                                              */

void dx_sb_reserve(dx_sb *sb, dx_size extra) {
	if (extra <= sb->cap - sb->len) return;
	if (extra > (SIZE_MAX >> 2) - sb->len) dx_panic_cstr("out of memory");
	dx_size cap = sb->cap ? sb->cap * 2 : 64;
	while (cap < sb->len + extra) cap *= 2;
	/* The block is a dx_strbuf with room for cap bytes and the NUL
	 * that ends a string's buffer. */
	char *blk = realloc(sb->data ? sb->data - DX_SB_HDR : NULL, DX_SB_HDR + cap + 1);
	if (blk == NULL) dx_panic_cstr("out of memory");
	sb->data = blk + DX_SB_HDR;
	sb->cap = cap;
}

void dx_sb_copy_within_slow(dx_sb *sb, dx_size from, dx_size n) {
	dx_size len = sb->len;
	if (from >= len) {
		if (n == 0 && from == len) return;
		dx_panic_cstr("index out of range");
	}
	if (n == 0) return;
	/* Thirty-two bytes more than asked, so that the matches that
	 * follow find the room their fixed copies need. */
	if (sb->cap - len < n || sb->cap - len - n < 32) {
		if (n > (SIZE_MAX >> 3)) dx_panic_cstr("out of memory");
		dx_sb_reserve(sb, n + 32);
	}
	char *d = sb->data + len;
	const char *s = sb->data + from;
	dx_size dist = len - from;
	if (dist >= n) {
		__builtin_memcpy(d, s, n);
	} else if (dist == 1) {
		__builtin_memset(d, (unsigned char)*s, n);
	} else {
		/* The pattern of dist bytes, then what is written so far
		 * again, doubling: each copy reads only bytes already there. */
		__builtin_memcpy(d, s, dist);
		dx_size done = dist;
		while (done < n) {
			dx_size k = done < n - done ? done : n - done;
			__builtin_memcpy(d + done, d, k);
			done += k;
		}
	}
	sb->len = len + n;
}

dx_offset dx_bytes_index(const void *hay, dx_size n, const void *needle, dx_size m) {
	if (m == 0) return 0;
	if (m > n) return -1;
	const unsigned char *h = hay, *nd = needle;
	const unsigned char *p = h, *end = h + (n - m) + 1;
	while (p < end) {
		p = __builtin_memchr(p, nd[0], (size_t)(end - p));
		if (p == NULL) return -1;
		if (__builtin_memcmp(p, nd, m) == 0) return (dx_offset)(p - h);
		p++;
	}
	return -1;
}

/* ASCII case mapping of a string that is all ASCII; false, and nothing
 * left allocated, when a byte above 127 is in it: those are for
 * std/unicode. The bytes are ORed together as they are mapped, so the
 * test costs no second pass, and they are mapped straight into the new
 * string's buffer. */
bool dx_str_case_ascii(dx_string s, bool upper, dx_string *out) {
	dx_strbuf *r = dx_strbuf_alloc(s.len);
	const unsigned char *d = (const unsigned char *)dx_str_data(s);
	unsigned char *o = (unsigned char *)r->data;
	unsigned char lo = upper ? 'a' : 'A', hi = upper ? 'z' : 'Z';
	uint64_t seen = 0;
	dx_size i = 0;
#if DX_VEC
	for (; i + 16 <= s.len; i += 16) {
		uint64_t a, b;
		__builtin_memcpy(&a, d + i, 8);
		__builtin_memcpy(&b, d + i + 8, 8);
		seen |= a | b;
		dx_vec_case(d + i, o + i, lo, hi);
	}
#endif
	for (; i < s.len; i++) {
		unsigned char c = d[i];
		seen |= c;
		o[i] = (c >= lo && c <= hi) ? (unsigned char)(c ^ 0x20) : c;
	}
	if (seen & 0x8080808080808080ull) {
		dx_str_drop((dx_string){r, 0, s.len});
		return false;
	}
	*out = (dx_string){r, 0, s.len};
	return true;
}

void dx_sb_push_bytes(dx_sb *sb, const char *data, dx_size len) {
	/* Nothing onto a builder that has no block yet would be a copy
	 * to a null pointer. */
	if (len == 0) return;
	dx_sb_reserve(sb, len);
	__builtin_memcpy(sb->data + sb->len, data, len);
	sb->len += len;
}

/* Decimal conversion by hand: snprintf parses its format and goes
 * through the locale for every call, several times the cost of the
 * digits themselves. */
void dx_sb_push_uint(dx_sb *sb, dx_uint v) {
	char tmp[20];
	int i = sizeof tmp;
	do {
		tmp[--i] = (char)('0' + v % 10);
		v /= 10;
	} while (v != 0);
	dx_sb_push_bytes(sb, tmp + i, (dx_size)(sizeof tmp - (dx_size)i));
}

void dx_sb_push_int(dx_sb *sb, dx_int v) {
	if (v < 0) {
		dx_sb_push_bytes(sb, "-", 1);
		/* Negating INT64_MIN overflows; its magnitude as unsigned is fine. */
		dx_sb_push_uint(sb, (dx_uint)0 - (dx_uint)v);
		return;
	}
	dx_sb_push_uint(sb, (dx_uint)v);
}

void dx_sb_push_u128(dx_sb *sb, dx_u128 v) {
	char tmp[40];
	int i = sizeof tmp;
	do {
		tmp[--i] = (char)('0' + (int)(v % 10));
		v /= 10;
	} while (v != 0);
	dx_sb_push_bytes(sb, tmp + i, (dx_size)(sizeof tmp - (dx_size)i));
}

void dx_sb_push_i128(dx_sb *sb, dx_i128 v) {
	if (v < 0) {
		dx_sb_push_bytes(sb, "-", 1);
		dx_sb_push_u128(sb, (dx_u128)0 - (dx_u128)v);
		return;
	}
	dx_sb_push_u128(sb, (dx_u128)v);
}

void dx_sb_push_bool(dx_sb *sb, dx_bool v) {
	dx_sb_push_cstr(sb, v ? "true" : "false");
}

void dx_sb_push_rune(dx_sb *sb, dx_rune r) {
	char tmp[4];
	int n;
	if (r < 0x80) { tmp[0] = (char)r; n = 1; }
	else if (r < 0x800) { tmp[0] = (char)(0xC0 | (r >> 6)); tmp[1] = (char)(0x80 | (r & 0x3F)); n = 2; }
	else if (r < 0x10000) { tmp[0] = (char)(0xE0 | (r >> 12)); tmp[1] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[2] = (char)(0x80 | (r & 0x3F)); n = 3; }
	else { tmp[0] = (char)(0xF0 | (r >> 18)); tmp[1] = (char)(0x80 | ((r >> 12) & 0x3F)); tmp[2] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[3] = (char)(0x80 | (r & 0x3F)); n = 4; }
	dx_sb_push_bytes(sb, tmp, (dx_size)n);
}

/* The builder's block becomes the string's buffer: no byte is copied.
 * What the builder had in reserve is given back first, so a string
 * never holds more than its bytes. */
dx_string dx_sb_into_string(dx_sb *sb) {
	if (sb->data == NULL) return dx_str_from("", 0);
	dx_strbuf *b = (dx_strbuf *)(sb->data - DX_SB_HDR);
	dx_size len = sb->len;
	if (sb->cap != len) {
		dx_strbuf *t = realloc(b, DX_SB_HDR + len + 1);
		if (t != NULL) b = t;
	}
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	sb->data = NULL;
	sb->len = sb->cap = 0;
	return (dx_string){b, 0, len};
}

dx_sb dx_sb_copy(const dx_sb *sb) {
	dx_sb r = dx_sb_new();
	if (sb->len) dx_sb_push_bytes(&r, sb->data, sb->len);
	return r;
}

/* ------------------------------------------------------------------ */
/* Lists                                                               */

void dx_list_grow(dx_list_raw *l, dx_size elem_size) {
	dx_size cap = l->cap ? l->cap * 2 : 8;
	l->items = realloc(l->items, cap * elem_size);
	if (l->items == NULL) dx_panic_cstr("out of memory");
	l->cap = cap;
}

void dx_sort(void *items, dx_size n, dx_size elem_size,
	bool (*less)(void *ctx, const void *a, const void *b), void *ctx) {
	if (n < 2) return;
	char *a = items;
	char *tmp = malloc(n * elem_size);
	if (tmp == NULL) dx_panic_cstr("out of memory");
	for (dx_size width = 1; width < n; width *= 2) {
		for (dx_size lo = 0; lo < n; lo += 2 * width) {
			dx_size mid = lo + width < n ? lo + width : n;
			dx_size hi = lo + 2 * width < n ? lo + 2 * width : n;
			dx_size i = lo, j = mid, k = lo;
			while (i < mid && j < hi) {
				/* Stable: take from the right only when strictly less. */
				if (less(ctx, a + j * elem_size, a + i * elem_size)) {
					__builtin_memcpy(tmp + k * elem_size, a + j * elem_size, elem_size);
					j++;
				} else {
					__builtin_memcpy(tmp + k * elem_size, a + i * elem_size, elem_size);
					i++;
				}
				k++;
			}
			if (i < mid) __builtin_memcpy(tmp + k * elem_size, a + i * elem_size, (mid - i) * elem_size), k += mid - i;
			if (j < hi) __builtin_memcpy(tmp + k * elem_size, a + j * elem_size, (hi - j) * elem_size), k += hi - j;
			__builtin_memcpy(a + lo * elem_size, tmp + lo * elem_size, (hi - lo) * elem_size);
		}
	}
	free(tmp);
}

/* The keys of the tables' hashes (deox_core.h). The host seeds them
 * before the program runs: from the system's entropy in a hosted build
 * (dx_hash_seed in deox.c). */
uint64_t dx_hash_k0, dx_hash_k1;
uint64_t dx_hash_a0, dx_hash_a1, dx_hash_b0, dx_hash_b1;

/* ------------------------------------------------------------------ */
/* Format specs                                                        */

dx_spec dx_parse_spec(const char *s, dx_size n) {
	dx_spec sp = { false, false, -1, -1, 0 };
	dx_size i = 0;
	while (i < n && (s[i] == '0' || s[i] == '-')) {
		if (s[i] == '0') sp.zero = true; else sp.left = true;
		i++;
	}
	if (i < n && s[i] >= '0' && s[i] <= '9') {
		sp.width = 0;
		while (i < n && s[i] >= '0' && s[i] <= '9') sp.width = sp.width * 10 + (s[i++] - '0');
	}
	if (i < n && s[i] == '.') {
		i++;
		sp.prec = 0;
		while (i < n && s[i] >= '0' && s[i] <= '9') sp.prec = sp.prec * 10 + (s[i++] - '0');
	}
	if (i < n) sp.type = s[i];
	return sp;
}

void dx_pad_push_text(dx_sb *sb, const char *text, dx_size len, const dx_spec *sp, bool numeric) {
	dx_size width = sp->width < 0 ? 0 : (dx_size)sp->width;
	if (len >= width) {
		dx_sb_push_bytes(sb, text, len);
		return;
	}
	dx_size pad = width - len;
	if (sp->left) {
		dx_sb_push_bytes(sb, text, len);
		for (dx_size i = 0; i < pad; i++) dx_sb_push_bytes(sb, " ", 1);
		return;
	}
	if (sp->zero && numeric) {
		/* The sign stays in front of the zeros. */
		dx_size signlen = (len > 0 && (text[0] == '-' || text[0] == '+')) ? 1 : 0;
		dx_sb_push_bytes(sb, text, signlen);
		for (dx_size i = 0; i < pad; i++) dx_sb_push_bytes(sb, "0", 1);
		dx_sb_push_bytes(sb, text + signlen, len - signlen);
		return;
	}
	for (dx_size i = 0; i < pad; i++) dx_sb_push_bytes(sb, " ", 1);
	dx_sb_push_bytes(sb, text, len);
}

static dx_size dx_fmt_base(char *out, dx_uint v, unsigned base, bool upper) {
	char tmp[80];
	int n = 0;
	const char *digits = upper ? "0123456789ABCDEF" : "0123456789abcdef";
	if (v == 0) tmp[n++] = '0';
	while (v > 0) {
		tmp[n++] = digits[v % base];
		v /= base;
	}
	for (int i = 0; i < n; i++) out[i] = tmp[n - 1 - i];
	return (dx_size)n;
}

void dx_sb_push_fmt_uint(dx_sb *sb, dx_uint v, const char *spec, dx_size speclen) {
	dx_spec sp = dx_parse_spec(spec, speclen);
	char buf[96];
	dx_size n;
	switch (sp.type) {
	case 'x': n = dx_fmt_base(buf, v, 16, false); break;
	case 'X': n = dx_fmt_base(buf, v, 16, true); break;
	case 'o': n = dx_fmt_base(buf, v, 8, false); break;
	case 'b': n = dx_fmt_base(buf, v, 2, false); break;
	default: n = dx_fmt_base(buf, v, 10, false); break;
	}
	dx_pad_push_text(sb, buf, n, &sp, true);
}

void dx_sb_push_fmt_int(dx_sb *sb, dx_int v, const char *spec, dx_size speclen) {
	dx_spec sp = dx_parse_spec(spec, speclen);
	char buf[96];
	dx_size n;
	if (sp.type == 'x' || sp.type == 'X' || sp.type == 'o' || sp.type == 'b') {
		/* Two's complement, as C's %x would print the unsigned bits. */
		dx_sb_push_fmt_uint(sb, (dx_uint)v, spec, speclen);
		return;
	}
	if (v < 0) {
		/* The magnitude as unsigned, so that the smallest int has one. */
		buf[0] = '-';
		n = 1 + dx_fmt_base(buf + 1, (dx_uint)0 - (dx_uint)v, 10, false);
	} else {
		n = dx_fmt_base(buf, (dx_uint)v, 10, false);
	}
	dx_pad_push_text(sb, buf, n, &sp, true);
}

void dx_sb_push_fmt_str(dx_sb *sb, dx_string v, const char *spec, dx_size speclen) {
	dx_spec sp = dx_parse_spec(spec, speclen);
	dx_size len = v.len;
	if (sp.prec >= 0 && (dx_size)sp.prec < len) len = (dx_size)sp.prec;
	dx_pad_push_text(sb, dx_str_data(v), len, &sp, false);
}
