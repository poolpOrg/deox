/* The core's functions (deox_core.h says what the core is). It is
 * compiled after deox_core.h, which deox.h includes: deox.c includes it
 * in place, and the freestanding test compiles it with -include
 * deox_core.h. */

/* ------------------------------------------------------------------ */
/* The CPU's features                                                  */

/* Bit 63 says the word was probed, so that a CPU with none of the
 * features is not probed again. Two tasks that probe at once write the
 * same word. */
#define DX_CPU_READ ((uint64_t)1 << 63)
static uint64_t dx_cpu_bits;

/* Where 64-bit atomics are a library's (Cortex-M, rv32), the word is
 * read and written plainly: only a target without tasks lacks them. */
#if __GCC_ATOMIC_LLONG_LOCK_FREE == 2
#define DX_CPU_LOAD() __atomic_load_n(&dx_cpu_bits, __ATOMIC_RELAXED)
#define DX_CPU_STORE(w) __atomic_store_n(&dx_cpu_bits, w, __ATOMIC_RELAXED)
#else
#define DX_CPU_LOAD() (*(volatile uint64_t *)&dx_cpu_bits)
#define DX_CPU_STORE(w) (*(volatile uint64_t *)&dx_cpu_bits = (w))
#endif

uint64_t dx_cpu_word(void) {
	uint64_t w = DX_CPU_LOAD();
	if (w == 0) {
		w = dx_cpu_probe() | DX_CPU_READ;
		DX_CPU_STORE(w);
	}
	return w & ~DX_CPU_READ;
}

void dx_cpu_need(uint64_t mask, const char *msg) {
	if ((dx_cpu_word() & mask) != mask) dx_panic_cstr(msg);
}

#if defined(__x86_64__)
static void dx_cpuid(uint32_t leaf, uint32_t sub, uint32_t r[4]) {
	__asm__ volatile("cpuid" : "=a"(r[0]), "=b"(r[1]), "=c"(r[2]), "=d"(r[3]) : "a"(leaf), "c"(sub));
}
#endif

/* SHA-NI's and AES-NI's kernels also shuffle with SSSE3 and SSE4.1,
 * which every CPU with SHA or AES-NI has; one that says otherwise gets
 * neither. SHA512's are VEX instructions on ymm registers, which need
 * AVX2 and the system's saving of their state (OSXSAVE, then XCR0's
 * bits 1 and 2), and a compiler that knows them, gcc 14 or clang 18
 * (DX_CPU_SHA512_X86): with an older one sha512 is not reported. VAES and VPCLMULQDQ on ymm registers are AVX2's (vaes,
 * vclmul), and on zmm registers AVX-512's: avx512 is its foundation with
 * the byte and word forms and the 128- and 256-bit encodings (F, BW,
 * VL), and the system's saving of the zmm state as well (XCR0's bits 5
 * to 7). avx2 is AVX2
 * itself with the ymm state saved, for the kernels on 256-bit integer
 * lanes; every CPU with avx512, vaes or vclmul has it. bmi2 is BMI2's
 * scalar instructions (rorx, shlx, mulx), and adx ADX's (adcx, adox,
 * the two carry chains), which need no saved state. */
uint64_t dx_cpu_x86(void) {
	uint64_t w = 0;
#if defined(__x86_64__)
	uint32_t r[4];
	dx_cpuid(0, 0, r);
	uint32_t max = r[0];
	dx_cpuid(1, 0, r);
	uint32_t ecx = r[2];
	bool shuffles = (ecx & (1u << 9)) && (ecx & (1u << 19));
	if ((ecx & (1u << 25)) && shuffles) w |= DX_CPU_AES;
	if (ecx & (1u << 1)) w |= DX_CPU_CLMUL;
	bool ymm = false, zmm = false;
	if ((ecx & (1u << 27)) && (ecx & (1u << 28))) {
		uint32_t lo, hi;
		__asm__ volatile("xgetbv" : "=a"(lo), "=d"(hi) : "c"(0));
		(void)hi;
		ymm = (lo & 6) == 6;
		zmm = (lo & 0xE6) == 0xE6;
	}
	if (max >= 7) {
		dx_cpuid(7, 0, r);
		uint32_t subs = r[0];
		if ((r[1] & (1u << 29)) && shuffles) w |= DX_CPU_SHA1 | DX_CPU_SHA2;
		bool avx2 = ymm && (r[1] & (1u << 5));
		if (avx2) w |= DX_CPU_AVX2;
		if (r[1] & (1u << 8)) w |= DX_CPU_BMI2;
		if (r[1] & (1u << 19)) w |= DX_CPU_ADX;
		if (avx2 && (r[2] & (1u << 9))) w |= DX_CPU_VAES;
		if (avx2 && (r[2] & (1u << 10))) w |= DX_CPU_VCLMUL;
		uint32_t fbwvl = (1u << 16) | (1u << 30) | (1u << 31);
		if (avx2 && zmm && (r[1] & fbwvl) == fbwvl) w |= DX_CPU_AVX512;
		if (subs >= 1) {
			dx_cpuid(7, 1, r);
			// SHA512, on AVX2's registers, where this build's
			// compiler can make its kernels (DX_CPU_SHA512_X86).
			if ((r[0] & 1u) && avx2 && DX_CPU_SHA512_X86) w |= DX_CPU_SHA512;
		}
	}
#endif
	return w;
}

/* The x86-64 level this CPU has, 1 to 4 (x86-64, -v2, -v3, -v4), and
 * in *lacks the first feature of the next one it lacks. What a build
 * for a level (deox build -cpu) checks before main, and what picks a
 * @clones function's copy (docs/simd.md, steps 6 and 9). Built for the
 * baseline, with its own cpuid: it runs before anything else knows
 * what the CPU has. */
#if defined(__x86_64__) && !defined(__TINYC__)
__attribute__((target("arch=x86-64"))) int dx_cpu_x86_level(const char **lacks) {
	uint32_t a, b, c, d, max, c1, b7 = 0, c81 = 0, xcr0 = 0;
	__asm__ volatile("cpuid" : "=a"(a), "=b"(b), "=c"(c), "=d"(d) : "a"(0), "c"(0));
	max = a;
	__asm__ volatile("cpuid" : "=a"(a), "=b"(b), "=c"(c1), "=d"(d) : "a"(1), "c"(0));
	if (max >= 7) __asm__ volatile("cpuid" : "=a"(a), "=b"(b7), "=c"(c), "=d"(d) : "a"(7), "c"(0));
	__asm__ volatile("cpuid" : "=a"(a), "=b"(b), "=c"(c), "=d"(d) : "a"(0x80000000), "c"(0));
	if (a >= 0x80000001) __asm__ volatile("cpuid" : "=a"(a), "=b"(b), "=c"(c81), "=d"(d) : "a"(0x80000001), "c"(0));
	if (c1 & (1u << 27)) {
		uint32_t hi;
		__asm__ volatile("xgetbv" : "=a"(xcr0), "=d"(hi) : "c"(0));
	}
	/* Each level's features, after the last's; AVX's and AVX-512's
	 * need the system to save their registers too (XCR0). */
	struct { int level; const char *name; bool has; } need[] = {
		{2, "cx16", c1 & (1u << 13)}, {2, "popcnt", c1 & (1u << 23)}, {2, "sse3", c1 & 1u},
		{2, "ssse3", c1 & (1u << 9)}, {2, "sse4.1", c1 & (1u << 19)}, {2, "sse4.2", c1 & (1u << 20)},
		{2, "lahf", c81 & 1u},
		{3, "avx", (c1 & (1u << 28)) && (xcr0 & 6) == 6}, {3, "avx2", b7 & (1u << 5)},
		{3, "bmi1", b7 & (1u << 3)}, {3, "bmi2", b7 & (1u << 8)}, {3, "f16c", c1 & (1u << 29)},
		{3, "fma", c1 & (1u << 12)}, {3, "lzcnt", c81 & (1u << 5)}, {3, "movbe", c1 & (1u << 22)},
		{4, "avx512f", (b7 & (1u << 16)) && (xcr0 & 0xe6) == 0xe6}, {4, "avx512bw", b7 & (1u << 30)},
		{4, "avx512cd", b7 & (1u << 28)}, {4, "avx512dq", b7 & (1u << 17)}, {4, "avx512vl", b7 & (1u << 31)},
	};
	for (size_t i = 0; i < sizeof need / sizeof need[0]; i++) {
		if (!need[i].has) {
			if (lacks != NULL) *lacks = need[i].name;
			return need[i].level - 1;
		}
	}
	if (lacks != NULL) *lacks = NULL;
	return 4;
}
#endif

/* The fields of ID_AA64ISAR0_EL1: AES in bits 4 to 7 (2 with PMULL),
 * SHA1 in 8 to 11, SHA2 in 12 to 15 (2 with SHA512), SHA3 in 32 to 35. */
uint64_t dx_cpu_arm64_isar0(uint64_t isar0) {
	uint64_t w = 0;
	uint64_t aes = (isar0 >> 4) & 15, sha1 = (isar0 >> 8) & 15, sha2 = (isar0 >> 12) & 15, sha3 = (isar0 >> 32) & 15;
	if (aes >= 1) w |= DX_CPU_AES;
	if (aes >= 2) w |= DX_CPU_CLMUL;
	if (sha1 >= 1) w |= DX_CPU_SHA1;
	if (sha2 >= 1) w |= DX_CPU_SHA2;
	if (sha2 >= 2) w |= DX_CPU_SHA512;
	if (sha3 >= 1) w |= DX_CPU_SHA3;
	return w;
}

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

#if defined(__wasm__)
/* A page's JavaScript (docs/js.md): the host writes a string it hands
 * the program, a result or what a function threw, into a buffer of n
 * bytes from here, and the program takes the buffer by the address of
 * its data. dx_js_panic is a throw from a function whose result does
 * not catch it, its message written so. */
char *dx_js_alloc(int32_t n) __attribute__((export_name("dx_js_alloc")));
char *dx_js_alloc(int32_t n) { return dx_strbuf_alloc((dx_size)n)->data; }

int dx_js_depth;
int dx_js_ways_in;

/* A page runs one thread (docs/js.md): the one string handed back to
 * JavaScript, which reads it before the next call hands another. */
static dx_string dx_js_held;

char *dx_js_ret(dx_string s) {
	dx_js_held = s;
	return (char *)dx_str_data(s);
}

int32_t dx_js_ret_len(void) __attribute__((export_name("dx_js_ret_len")));
int32_t dx_js_ret_len(void) { return (int32_t)dx_js_held.len; }

void dx_js_ret_free(void) __attribute__((export_name("dx_js_ret_free")));
void dx_js_ret_free(void) {
	if (dx_js_held.buf != NULL) dx_str_drop(dx_js_held);
	dx_js_held = (dx_string){ 0 };
}

__attribute__((noreturn)) void dx_js_panic(char *msg) __attribute__((export_name("dx_js_panic")));
__attribute__((noreturn)) void dx_js_panic(char *msg) {
	dx_strbuf *b = (dx_strbuf *)(msg - __builtin_offsetof(dx_strbuf, data));
	dx_panic((dx_string){ b, 0, b->len });
}
#endif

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
/* dx_sb, the runtime's builder                                      */

void dx_sb_reserve(dx_sb *sb, dx_size extra) {
	if (extra <= sb->cap - sb->len) return;
	if (extra > (SIZE_MAX >> 2) - sb->len) dx_panic_cstr("out of memory");
	/* Doubling, so that appends a few bytes at a time stay linear;
	 * but a request past the double is given what it asks for and no
	 * more. A builder reserved for its whole result, 1 MiB and a tag
	 * say, then needs no shrinking realloc in into_string, and its
	 * block is not rounded to 2 MiB: glibc maps a block that large
	 * afresh each time, above the threshold that the freed 1 MiB
	 * string set, and every page of it faulted again on each call. */
	dx_size cap = sb->cap ? sb->cap * 2 : 64;
	if (cap < sb->len + extra) cap = sb->len + extra;
	/* The block is a dx_strbuf with room for cap bytes and the NUL
	 * that ends a string's buffer. */
	char *blk = realloc(sb->data ? sb->data - DX_SB_HDR : NULL, DX_SB_HDR + cap + 1);
	if (blk == NULL) dx_panic_cstr("out of memory");
	sb->data = blk + DX_SB_HDR;
	sb->cap = cap;
}

/* Room for n bytes in a builder that has none yet, and no more: for a
 * text whose length the compiler has bounded, an f-string of literal
 * bytes and integers say, whose string then keeps a block of its size
 * and not dx_sb_reserve's first 64 bytes. A builder that already has a
 * block is left as it is. */
void dx_sb_reserve_exact(dx_sb *sb, dx_size n) {
	if (sb->data != NULL || n <= 0) return;
	char *blk = malloc(DX_SB_HDR + (size_t)n + 1);
	if (blk == NULL) dx_panic_cstr("out of memory");
	sb->data = blk + DX_SB_HDR;
	sb->cap = n;
}

void dx_sb_copy_within_slow(dx_sb *sb, dx_size from, dx_size n) {
	dx_size len = sb->len;
	if ((uint64_t)from >= (uint64_t)len) {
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
/* On a 32-bit target, a 64-bit division by the constant 10 is the
 * compiler's to expand or to call libgcc for (__aeabi_uldivmod on arm,
 * __udivdi3 and __umoddi3 on riscv32), and which it does turns on the
 * compiler: CI's clang 18 calls __aeabi_uldivmod at -O2 on Thumb, where
 * clang 23 expands it (#2483's ready run, TestFreeAsm's fmtwide rows).
 * A host that links no libgcc could not link a program that prints a
 * u64 there. The digits are taken from 16-bit limbs instead, in 32-bit
 * arithmetic, which the cores divide themselves (the M0+, which cannot,
 * links libgcc in every mode). Not on wasm32, whose 64-bit division is
 * an instruction. */
#if UINTPTR_MAX <= 0xFFFFFFFFu && !defined(__wasm__)
#define DX_DIGITS16 1
/* The n limbs of l, most significant first, divided by 10 until none is
 * left: the digits written backward into tmp before i, the first's
 * index returned. */
static int dx_digits16(char *tmp, int i, uint16_t *l, int n) {
	uint32_t any;
	do {
		uint32_t r = 0;
		any = 0;
		for (int k = 0; k < n; k++) {
			uint32_t cur = (r << 16) | l[k];
			l[k] = (uint16_t)(cur / 10);
			r = cur % 10;
			any |= l[k];
		}
		tmp[--i] = (char)('0' + (int)r);
	} while (any != 0);
	return i;
}
#endif

/* The digits of u, least significant first, into t (20 bytes at
 * least), their count returned: a panic's message writes them so. On a
 * 32-bit target, from dx_digits16, for the reason above (main's review
 * of #2483: a check's message, which every program with a check links,
 * divided 64 bits by 10). */
#if defined(DX_DIGITS16)
static int dx_u64_rev(char *t, uint64_t u) {
	char tmp[20];
	uint16_t l[4] = { (uint16_t)(u >> 48), (uint16_t)(u >> 32), (uint16_t)(u >> 16), (uint16_t)u };
	int i = dx_digits16(tmp, (int)sizeof tmp, l, 4);
	int n = (int)sizeof tmp - i;
	/* tmp[i..20) is most significant first; t wants the least first. */
	for (int k = 0; k < n; k++) t[k] = tmp[(int)sizeof tmp - 1 - k];
	return n;
}
#endif

void dx_sb_push_uint(dx_sb *sb, dx_uint v) {
	char tmp[20];
	int i = sizeof tmp;
#if defined(DX_DIGITS16)
	uint16_t l[4] = { (uint16_t)(v >> 48), (uint16_t)(v >> 32), (uint16_t)(v >> 16), (uint16_t)v };
	i = dx_digits16(tmp, i, l, 4);
#else
	do {
		tmp[--i] = (char)('0' + v % 10);
		v /= 10;
	} while (v != 0);
#endif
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

/* A digit at a time. A division by the constant 10 is a multiplication
 * with __int128 when the compiler optimizes for speed, where a wider
 * divisor would call __udivti3, which a freestanding host may not link.
 * Without __int128, in a build that does not optimize (-g's, at -O0,
 * where gcc and clang for arm64 call __udivti3 and __umodti3 for the
 * constant too: #2468), and in one that optimizes for size (-Os, -Oz,
 * which keep the call: __udivmodti4 under gcc, __udivti3 under clang;
 * gpu's review of #2483), the four 32-bit limbs are divided in turn. A
 * build optimized for speed has the same code as before. */
void dx_sb_push_u128(dx_sb *sb, dx_u128 v) {
	char tmp[40];
	int i = sizeof tmp;
#if defined(DX_HAS_INT128) && defined(__OPTIMIZE__) && !defined(__OPTIMIZE_SIZE__)
	do {
		tmp[--i] = (char)('0' + (int)(v % 10));
		v /= 10;
	} while (v != 0);
#elif defined(DX_DIGITS16) && !defined(DX_HAS_INT128)
	uint16_t l[8] = { (uint16_t)(v.hi >> 48), (uint16_t)(v.hi >> 32), (uint16_t)(v.hi >> 16), (uint16_t)v.hi,
		(uint16_t)(v.lo >> 48), (uint16_t)(v.lo >> 32), (uint16_t)(v.lo >> 16), (uint16_t)v.lo };
	i = dx_digits16(tmp, i, l, 8);
#else
#if defined(DX_HAS_INT128)
	uint32_t l[4] = { (uint32_t)(v >> 96), (uint32_t)(v >> 64), (uint32_t)(v >> 32), (uint32_t)v };
#else
	uint32_t l[4] = { (uint32_t)(v.hi >> 32), (uint32_t)v.hi, (uint32_t)(v.lo >> 32), (uint32_t)v.lo };
#endif
	do {
		uint64_t r = 0;
		for (int k = 0; k < 4; k++) {
			uint64_t cur = (r << 32) | l[k];
			l[k] = (uint32_t)(cur / 10);
			r = cur % 10;
		}
		tmp[--i] = (char)('0' + (int)r);
	} while (l[0] | l[1] | l[2] | l[3]);
#endif
	dx_sb_push_bytes(sb, tmp + i, (dx_size)(sizeof tmp - (dx_size)i));
}

void dx_sb_push_i128(dx_sb *sb, dx_i128 v) {
	if (dx_i128_neg(v)) {
		dx_sb_push_bytes(sb, "-", 1);
		dx_sb_push_u128(sb, dx_u128_wneg(dx_u128_of_i128(v)));
		return;
	}
	dx_sb_push_u128(sb, dx_u128_of_i128(v));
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

/* One character of a quoted literal, escaped as the lexer reads it back. */
static void dx_sb_push_escaped(dx_sb *sb, unsigned char c, char quote) {
	static const char hex[] = "0123456789abcdef";
	switch (c) {
	case '\\': dx_sb_push_bytes(sb, "\\\\", 2); return;
	case '\n': dx_sb_push_bytes(sb, "\\n", 2); return;
	case '\r': dx_sb_push_bytes(sb, "\\r", 2); return;
	case '\t': dx_sb_push_bytes(sb, "\\t", 2); return;
	}
	if (c == (unsigned char)quote) {
		char e[2] = {'\\', quote};
		dx_sb_push_bytes(sb, e, 2);
		return;
	}
	if (c < 0x20 || c == 0x7f) {
		char e[4] = {'\\', 'x', hex[c >> 4], hex[c & 15]};
		dx_sb_push_bytes(sb, e, 4);
		return;
	}
	dx_sb_push_bytes(sb, (const char *)&c, 1);
}

void dx_sb_push_quoted(dx_sb *sb, dx_string s) {
	const unsigned char *p = (const unsigned char *)dx_str_data(s);
	dx_sb_push_bytes(sb, "\"", 1);
	for (dx_size i = 0; i < s.len; i++) dx_sb_push_escaped(sb, p[i], '"');
	dx_sb_push_bytes(sb, "\"", 1);
}

void dx_sb_push_quoted_rune(dx_sb *sb, dx_rune r) {
	dx_sb_push_bytes(sb, "'", 1);
	if (r < 0x80) dx_sb_push_escaped(sb, (unsigned char)r, '\'');
	else dx_sb_push_rune(sb, r);
	dx_sb_push_bytes(sb, "'", 1);
}

void dx_sb_push_hex(dx_sb *sb, dx_string b) {
	static const char hex[] = "0123456789abcdef";
	const unsigned char *p = (const unsigned char *)dx_str_data(b);
	for (dx_size i = 0; i < b.len; i++) {
		char d[2] = {hex[p[i] >> 4], hex[p[i] & 15]};
		dx_sb_push_bytes(sb, d, 2);
	}
}

/* The builder's block becomes the string's buffer: no byte is copied.
 * What the builder had in reserve is given back first, so a string
 * holds at most 63 bytes more than its bytes: less than that is not
 * worth a realloc, which for a digest or a tag built in the first
 * block of 64 bytes was a fifth of the time of hashing 64 bytes. */
dx_string dx_sb_into_string(dx_sb *sb) {
	if (sb->data == NULL) return dx_str_from("", 0);
	dx_strbuf *b = (dx_strbuf *)(sb->data - DX_SB_HDR);
	dx_size len = sb->len;
	dx_size cap = sb->cap;
	if (cap - len >= 64) {
		dx_strbuf *t = realloc(b, DX_SB_HDR + len + 1);
		if (t != NULL) {
			b = t;
			cap = len;
		}
	}
	dx_hdr_init(&b->hdr);
	b->hdr.flags = DX_GROW;
	b->len = len;
	b->cap = cap;
	b->data[len] = 0;
	sb->data = NULL;
	sb->len = sb->cap = 0;
	return (dx_string){b, 0, len};
}

/* dx_str_take and dx_str_put for the LLVM backend, which calls them. */
void dx_str_take_sb(dx_string *s, dx_sb *sb) { *sb = dx_str_take(s); }
void dx_str_put_sb(dx_string *s, dx_sb *sb) { dx_str_put(s, sb); }

/* subtle.wipe_string: the bytes are zeroed where they lie when the
 * string is the only one that holds its buffer, the whole buffer, its
 * room too, and the answer is true. A buffer it shares with a copy, a
 * piece or a literal holds what the others see: nothing is written,
 * and the answer is false, so that the caller knows the secret stayed.
 * An empty string has nothing to wipe. */
bool dx_str_wipe(dx_string *s) {
	if (dx_str_owns((dx_string){s->buf, 0, s->len})) {
		/* Its len bounds only some of what was written. */
		dx_rt_wipe(s->buf->data, s->buf->cap);
		return true;
	}
	if (s->len == 0) return true;
	if (!(s->buf->hdr.flags & DX_IMMORTAL) && __atomic_load_n(&s->buf->hdr.count, __ATOMIC_ACQUIRE) == 1) {
		dx_rt_wipe(s->buf->data, s->buf->len);
		return true;
	}
	return false;
}

void dx_str_reserve(dx_string *s, dx_size extra) {
	dx_size len = s->len;
	if (extra > (SIZE_MAX >> 2) - len) dx_panic_cstr("out of memory");
	/* Doubling, as a builder's: appends a few bytes at a time stay
	 * linear. */
	dx_size cap = len + extra;
	if (dx_str_owns(*s)) {
		dx_strbuf *b = s->buf;
		if (extra <= b->cap - len) return;
		if (cap < b->cap * 2) cap = b->cap * 2;
		if (cap < 64) cap = 64;
		b = realloc(b, sizeof(dx_strbuf) + cap + 1);
		if (b == NULL) dx_panic_cstr("out of memory");
		b->cap = cap;
		s->buf = b;
		return;
	}
	/* A buffer of its own, sized for what is asked and, when that is
	 * a push, for the pushes after it. */
	if (extra != 0) {
		if (cap < len * 2) cap = len * 2;
		if (cap < 64) cap = 64;
	}
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + cap + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&b->hdr);
	b->hdr.flags = DX_GROW;
	if (len != 0) __builtin_memcpy(b->data, dx_str_data(*s), len);
	b->len = len;
	b->cap = cap;
	b->data[len] = 0;
	dx_str_drop(*s);
	*s = (dx_string){b, 0, len};
}

/* ------------------------------------------------------------------ */
/* Lists                                                               */

void (*dx_list_track_hook)(void *old_block, void *new_block);

/* The slack a buffer of these bytes of items is malloc'd with, and
 * where in its block b its header goes (deox_core.h, DX_LIST_ALIGN). */
static inline dx_size dx_list_slack(dx_size bytes) { return bytes >= DX_LIST_ALIGN_MIN ? DX_LIST_SLACK : 0; }
static inline dx_size dx_list_pad(const char *b, dx_size slack) {
	return slack == 0 ? 0 : (dx_size)(-(uintptr_t)(b + DX_LIST_HDR) & (DX_LIST_ALIGN - 1));
}

/* Whether n elements of elem_size bytes, with the header and the slack,
 * are more than memory can hold: n * elem_size against the room, by a
 * checked multiplication rather than a division by elem_size, which on a
 * 32-bit target is libgcc's __aeabi_ldivmod or __divdi3, a call every
 * program with a list made (#2483's TestFreeRuntimeNoWideDivision). In
 * 64 unsigned bits, as the division compared: a negative n is too big.
 * Elsewhere the division, whose code a page's budget holds. */
static inline bool dx_list_too_big(dx_size n, dx_size elem_size) {
#if defined(DX_DIGITS16)
	uint64_t bytes;
	return __builtin_mul_overflow((uint64_t)n, (uint64_t)elem_size, &bytes) ||
		bytes > (uint64_t)(SIZE_MAX - DX_LIST_HDR - DX_LIST_SLACK);
#else
	/* A zero-sized element (a [0]T, #2492) holds nothing, so any count
	 * of it fits: no division by its size. */
	return elem_size != 0 && n > (SIZE_MAX - DX_LIST_HDR - DX_LIST_SLACK) / elem_size;
#endif
}

void *dx_list_alloc(dx_size n, dx_size elem_size, bool zero) {
	if (dx_list_too_big(n, elem_size)) dx_panic_cstr("a list of more elements than memory can hold");
	dx_size bytes = n * elem_size, slack = dx_list_slack(bytes);
	char *b = zero ? calloc(1, DX_LIST_HDR + bytes + slack) : malloc(DX_LIST_HDR + bytes + slack);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_size pad = dx_list_pad(b, slack);
	dx_hdr *h = (dx_hdr *)(b + pad);
	dx_hdr_init(h);
	h->flags = (uint16_t)((pad >> 3) << DX_LIST_PAD_SHIFT);
	if (__builtin_expect(dx_list_track_hook != NULL, 0)) dx_list_track_hook(NULL, b);
	return (char *)h + DX_LIST_HDR;
}

void dx_list_free(void *items) {
	if (items == NULL) return;
	char *b = dx_list_block(dx_list_hdr(items));
	if (__builtin_expect(dx_list_track_hook != NULL, 0)) dx_list_track_hook(b, NULL);
	free(b);
}

/* Growth is a change: the list's buffer is its own (dx_list_unique)
 * when it is called, and its header moves with it. */
/* The cells whose last count went while another cell was being freed,
 * the running task's or context's (dx_cells, deox_core.h): freed by the
 * outermost release, one after another. A hosted runtime (deox.c)
 * defines DX_CELL_TLS, its thread-local storage, before it includes the
 * core, and keeps the list in its task (dx_cells_now); a freestanding
 * one has one thread, a list per context, and a WebAssembly task's own
 * (deox_tasks.c). The core alone has neither, and so no release: it
 * reaches nothing through thread-local storage (TestCoreIsFreestanding). */
#if defined(DX_CELL_TLS) || defined(DX_FREESTANDING)
#if defined(DX_FREESTANDING)
/* A freestanding program may switch stacks itself, and an interrupt
 * may do it in the middle of a release: each of its contexts has a
 * slot of its own, and a WebAssembly task too, which dx_context_switch
 * and the schedulers make the running one (deox_free.c, deox_tasks.c). */
extern dx_cells **dx_cells_slot;
#define DX_CELLS_SLOT() dx_cells_slot
#else
/* Hosted, the running task's own slot (deox.c, dx_cells_slot_now): a
 * release may park in a drop and go on on another thread, and a list per
 * thread was then shared by every task that ran there, a release on it
 * returning with its cells left for whichever drained it next, and a
 * resumed one draining the first thread's list from the second (#2078). */
dx_cells **dx_cells_slot_now(void);
#define DX_CELLS_SLOT() dx_cells_slot_now()
#endif

void dx_cell_release(dx_hdr *h, void (*free_cell)(dx_hdr *)) {
	if (!dx_dec(h)) return;
	/* The running task's or context's slot, read once: a release that
	 * parks and goes on elsewhere keeps its own, and its list, on its
	 * own stack, is found there whatever thread it resumes on. */
	dx_cells **slot = DX_CELLS_SLOT();
	dx_cells *c = *slot;
	if (c != NULL) {
		/* A release of the same task or context is running: the cell
		 * goes on its list, which it drains before it returns. */
		if (c->njobs == c->capjobs) {
			dx_size cap = c->capjobs ? c->capjobs * 2 : 64;
			dx_cell_job *j = dx_xmalloc(cap * sizeof *j);
			if (c->njobs > 0) __builtin_memcpy(j, c->jobs, c->njobs * sizeof *j);
			dx_free(c->jobs);
			c->jobs = j;
			c->capjobs = cap;
		}
		c->jobs[c->njobs++] = (dx_cell_job){ h, free_cell };
		return;
	}
	dx_cells mine = { NULL, 0, 0 };
	*slot = &mine;
	free_cell(h);
	while (mine.njobs > 0) {
		dx_cell_job j = mine.jobs[--mine.njobs];
		j.free_cell(j.h);
	}
	*slot = NULL;
	/* The list goes with the release that needed it: nothing is held
	 * between drops, for the leak checkers as for the memory. */
	dx_free(mine.jobs);
}

/* A panic's cleanup, after the drops that wait (dx_drop_unwound) and
 * before the frames' cleanups: a drop that panicked in a release left
 * the release's list, with the cells it had queued, and the slot
 * naming it. The frame is still there, the cleanups running above it.
 * What waits was reached: it is dropped now, as the drops that wait
 * are (SPEC §11.14, #1377), the slot naming the list meanwhile so that
 * the cells those drops release queue there too. Then the slot is
 * cleared and the list let go, so that the frames' cleanups release as
 * any release does, which they did not when the slot was left set: a
 * release queued its cells on the dead list and returned, its values
 * never dropped and never wiped (#2101). A drop here that panics
 * comes back through the panic's cleanup, which drains the rest. */
void dx_cells_unwound(void) {
	dx_cells **slot = DX_CELLS_SLOT();
	dx_cells *c = *slot;
	if (c == NULL) return;
	while (c->njobs > 0) {
		dx_cell_job j = c->jobs[--c->njobs];
		j.free_cell(j.h);
	}
	*slot = NULL;
	dx_free(c->jobs);
	c->jobs = NULL;
	c->capjobs = 0;
}

/* A panic whose cleanups do not run (-DDX_PANIC_NO_CLEANUP, deox_free.c):
 * the release's frame, and the cells on its list, are left as the panic
 * left every frame; the slot no longer points into it, for a host that
 * goes on, and the block the list grew to is freed. */
void dx_cells_abandoned(void) {
	dx_cells **slot = DX_CELLS_SLOT();
	dx_cells *c = *slot;
	if (c == NULL) return;
	*slot = NULL;
	dx_free(c->jobs);
	c->jobs = NULL;
	c->njobs = 0;
	c->capjobs = 0;
}
#endif

/* How often a list of deferred drops grew past the jobs the drop that
 * drains it keeps on its stack, in the whole process: what a test reads, through dx_drop_growths, to
 * show that a chain's drop, however deep, allocates nothing. Moved
 * atomically, since tasks on several threads drop at once. */
static dx_size dx_drop_grew;
uint64_t dx_drop_growths(void);
uint64_t dx_drop_growths(void) { return (uint64_t)__atomic_load_n(&dx_drop_grew, __ATOMIC_RELAXED); }

/* The list itself, where the runtime says where the stack is low and
 * whose list is the task's (DX_DROP_LOW, DX_DROPS): not in the core
 * compiled alone. */
#ifdef DX_DROP_LOW
static void dx_drop_defer(dx_drops *d, dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b) {
	/* jobs is set: a dx_drop_low is draining (dx_drop_low). */
	if (d->n == d->cap) {
		/* A structure deeper than the stack, and wide where it is: by
		 * its depth times its fan-out at most, which is less than the
		 * stack the recursion would have taken. */
		dx_size cap = d->cap * 2;
		__atomic_fetch_add(&dx_drop_grew, 1, __ATOMIC_RELAXED);
		dx_drop_job *j = dx_malloc(cap * sizeof *j);
		if (j == NULL) dx_panic_cstr("out of memory: a drop deeper than the stack had no room to wait");
		__builtin_memcpy(j, d->jobs, d->n * sizeof *j);
		/* The draining frame's own jobs, or a block of the heap's:
		 * heap blocks are at least twice as large. */
		if (d->cap != DX_DROP_INLINE) dx_free(d->jobs);
		d->jobs = j;
		d->cap = cap;
	}
	d->jobs[d->n++] = (dx_drop_job){ fn, obj, a, b };
}

static void dx_drop_reverse(dx_drop_job *j, dx_size n) {
	for (dx_size i = 0; i < n / 2; i++) {
		dx_drop_job t = j[i];
		j[i] = j[n - 1 - i];
		j[n - 1 - i] = t;
	}
}

/* A heap object's drop where the stack is low (DX_DROP_JOB). Under a
 * dx_drop_low already running, it waits on the list; else this one
 * runs it, and then everything it deferred, here, iteratively, before
 * it returns. The list is a stack: each job's deferred children are
 * reversed onto it once it returns, so the first of them runs next,
 * before anything deferred earlier. A job that panics ends the program
 * (SPEC §2.8); none runs twice, as each is taken off before it runs.
 * With fn NULL (dx_drop_unwound), it runs only what waits. One
 * function, as on WebAssembly each one that calls a drop is
 * instrumented by Asyncify, which a page pays for.
 *
 * The list's first jobs are this frame's: the frame that finds the list
 * with none (jobs NULL) lends it local, and takes it back, with any
 * block the list grew to, when it ends. Every job deferred is deferred
 * under it, while it drains. dx_drop_unwound, after a panic in a job,
 * calls here again with the list as the panic left it: its jobs are
 * still the outer frame's, alive below the panic, which unwinds no
 * frame before the program ends; that call drains them, and
 * dx_drop_unwound lets the list go. On WebAssembly a job that parks
 * keeps local where it is: the task's stack in linear memory, which
 * the scheduler keeps the task's (deox_tasks.c).
 *
 * local is 256 bytes on a 64-bit target, 128 on a 32-bit one, taken
 * once a list, by its first drop, never by those it defers: well under
 * the room a low drop runs in, DX_DROP_SLACK above the stack's margin
 * (32 KiB on a hosted build; 4 KiB above the 8 KiB margin of a
 * freestanding one, deox_free.h), which is there for a drop method's
 * frames. */
static void dx_drop_low(dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b) {
	dx_drops *d = DX_DROPS();
	if (d->draining) {
		dx_drop_defer(d, fn, obj, a, b);
		return;
	}
	dx_drop_job local[DX_DROP_INLINE];
	int lent = d->jobs == NULL;
	if (lent) {
		d->jobs = local;
		d->cap = DX_DROP_INLINE;
	}
	d->draining = 1;
	dx_size mark = fn != NULL ? d->n : 0;
	if (fn != NULL) dx_drop_defer(d, fn, obj, a, b);
	while (d->n > mark) {
		dx_drop_job j = d->jobs[--d->n];
		dx_size top = d->n;
		j.fn(j.obj, j.a, j.b);
		dx_drop_reverse(d->jobs + top, d->n - top);
	}
	if (lent) {
		/* n is 0: what this frame started, it drained. */
		if (d->cap != DX_DROP_INLINE) dx_free(d->jobs);
		d->jobs = NULL;
		d->cap = 0;
	}
	d->draining = 0;
}

/* Where DX_DROP_NEAR fired: the stack near a stride's end, or low. Out
 * of line, so that the test is all a drop with room pays. */
__attribute__((noinline)) void dx_drop_near(dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b) {
	if (DX_DROP_LOW()) dx_drop_low(fn, obj, a, b);
	else fn(obj, a, b);
}

#ifdef __wasm__
/* DX_DROP_JOB on WebAssembly (deox_core.h), out of line. What a deep
 * drop exhausts there is the engine's call stack, which the program
 * cannot see: its frames take little or nothing of the stack in linear
 * memory that dx_stack_limit bounds, and wasmtime trapped for a chain
 * of wraps a million long that never came near it. So the drops in
 * progress are counted, per task, and past DX_DROP_DEPTH of them a drop
 * runs without recursing, as one where the stack is low does elsewhere.
 * The count is not undone by a panic, whose cleanup runs where the
 * panic left the stack. */
__attribute__((noinline)) void dx_drop_out(dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b) {
	dx_drops *d = DX_DROPS();
	if (__builtin_expect(d->depth >= DX_DROP_DEPTH, 0)) {
		dx_drop_low(fn, obj, a, b);
		return;
	}
	d->depth++;
	fn(obj, a, b);
	d->depth--;
}
#endif

/* The adapters a deferred interface box's or closure environment's drop
 * is called through, from the list (deox_core.h, DX_DROP_HDR). */
#ifdef __wasm__
#define DX_DROP_ADAPTER
#else
#define DX_DROP_ADAPTER static
#endif
DX_DROP_ADAPTER void dx_drop_call_hdr(void *obj, uintptr_t fn, uintptr_t unused) {
	(void)unused;
	((void (*)(dx_hdr *))fn)((dx_hdr *)obj);
}
DX_DROP_ADAPTER void dx_drop_call_ptr(void *obj, uintptr_t fn, uintptr_t unused) {
	(void)unused;
	((void (*)(void *))fn)(obj);
}

#ifndef __wasm__
/* An interface box's or a closure environment's drop where DX_DROP_NEAR
 * fired (deox_core.h, DX_DROP_HDR): through the list where the stack is
 * low, else at once. */
__attribute__((noinline)) void dx_drop_hdr_deep(void (*drop)(dx_hdr *), dx_hdr *h) {
	if (DX_DROP_LOW()) dx_drop_low(dx_drop_call_hdr, h, (uintptr_t)drop, 0);
	else drop(h);
}

__attribute__((noinline)) void dx_drop_ptr_deep(void (*drop)(void *), void *p) {
	if (DX_DROP_LOW()) dx_drop_low(dx_drop_call_ptr, p, (uintptr_t)drop, 0);
	else drop(p);
}
#endif

/* A panic's cleanup, before the frames' cleanups run: a panic in a drop
 * run from the list leaves it as it stood. What waits is dropped now,
 * so its secrets are wiped and its guards released before the frames'
 * cleanups and the end (SPEC §11.14); the frames' cleanups then drop
 * as any drop does. */
void dx_drop_unwound(void) {
	dx_drops *d = DX_DROPS();
	if (!d->draining) return;
	d->draining = 0;
	dx_drop_low(NULL, NULL, 0, 0);
	/* Drained, the list is let go of here: the frame that lent it its
	 * jobs never returns, and nothing is left pointing into it for the
	 * frames' cleanups, whose drops lend their own, or for a host that
	 * goes on after the panic (deox_free.c). */
	if (d->cap != DX_DROP_INLINE) dx_free(d->jobs);
	d->jobs = NULL;
	d->cap = 0;
}

/* A panic whose cleanups do not run (-DDX_PANIC_NO_CLEANUP, deox_free.c):
 * what waits on the list is left as the panic left every frame, not
 * dropped, but the list is let go of, so that a host that goes on after
 * the panic finds it empty and not draining. Its first jobs were on the
 * stack of a frame the panic left, which the host's next calls take
 * over: a drop then deferred onto them would write into those calls'
 * frames (#1677). A block it grew to is freed. On WebAssembly the count
 * of drops in progress starts again too: those it counted are in the
 * frames the panic left, and would send every later drop through the
 * list. */
void dx_drop_abandoned(void) {
	dx_drops *d = DX_DROPS();
	if (d->jobs != NULL && d->cap != DX_DROP_INLINE) dx_free(d->jobs);
	d->jobs = NULL;
	d->n = 0;
	d->cap = 0;
	d->draining = 0;
	d->depth = 0;
}
#endif

/* A buffer grows by realloc, in place where the allocator can. Above
 * DX_LIST_ALIGN_MIN, where the block moved, the header and the items
 * may then sit at another pad than the new block's: they are moved
 * there, a second copy of what realloc copied, so each doubling still
 * copies the elements a bounded number of times and appends stay
 * amortised O(1). The growth that crosses DX_LIST_ALIGN_MIN takes a
 * new block and copies once (below). */
void dx_list_grow(dx_list_raw *l, dx_size elem_size) {
	dx_size cap = l->cap ? l->cap * 2 : 8;
	if (dx_list_too_big(cap, elem_size)) dx_panic_cstr("a list of more elements than memory can hold");
	dx_size bytes = cap * elem_size, slack = dx_list_slack(bytes);
	if (l->items == NULL) {
		l->items = dx_list_alloc(cap, elem_size, false);
	} else if (slack != 0 && dx_list_slack(l->cap * elem_size) == 0) {
		/* Crossing DX_LIST_ALIGN_MIN: a block this small moves on
		 * realloc more often than not, so a new one is taken and the
		 * elements copied once, rather than realloc's copy and then
		 * the move to the pad. */
		void *items = dx_list_alloc(cap, elem_size, false);
		dx_list_take_flags(items, l->items);
		__builtin_memcpy(items, l->items, l->cap * elem_size);
		dx_list_free(l->items);
		l->items = items;
	} else {
		dx_hdr *h = dx_list_hdr(l->items);
		char *old = dx_list_block(h);
		dx_size was = (dx_size)((char *)h - old);
		char *b = realloc(old, DX_LIST_HDR + bytes + slack);
		if (b == NULL) dx_panic_cstr("out of memory");
		dx_size pad = dx_list_pad(b, slack);
		if (pad != was) __builtin_memmove(b + pad, b + was, DX_LIST_HDR + l->cap * elem_size);
		h = (dx_hdr *)(b + pad);
		h->flags = (uint16_t)((h->flags & ~DX_LIST_PAD_MASK) | ((pad >> 3) << DX_LIST_PAD_SHIFT));
		if (__builtin_expect(dx_list_track_hook != NULL, 0)) dx_list_track_hook(old, b);
		l->items = (char *)h + DX_LIST_HDR;
	}
	l->cap = cap;
}

/* The growth of a list that holds secrets (docs/secrets.md): realloc
 * would leave the old buffer to the allocator as it was, so the
 * elements are copied to a new one and the old one is wiped, its
 * whole capacity, before it is freed. */
void dx_list_grow_wipe(dx_list_raw *l, dx_size elem_size) {
	dx_size cap = l->cap ? l->cap * 2 : 8;
	void *items = dx_list_alloc(cap, elem_size, false);
	if (l->items != NULL) {
		dx_list_take_flags(items, l->items);
		if (l->len) __builtin_memcpy(items, l->items, l->len * elem_size);
		dx_rt_wipe(l->items, l->cap * elem_size);
		dx_list_free(l->items);
	}
	l->items = items;
	l->cap = cap;
}

void dx_sort(void *items, dx_size n, dx_size elem_size,
	bool (*less)(void *ctx, const void *a, const void *b), void *ctx) {
	/* Zero-sized elements (a [0]T, #2492) are all one value, and have no
	 * bytes to move: nothing to do, and no malloc(0), which may return
	 * NULL and read as out of memory. */
	if (n < 2 || elem_size == 0) return;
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

/* The checker refuses a width or a precision past a million (SYNTAX
 * §19); one that reaches here anyway stops there rather than overflow
 * an int. */
#define DX_SPEC_MAX 1000000

static int dx_spec_number(const char *s, dx_size n, dx_size *i) {
	int v = 0;
	while (*i < n && s[*i] >= '0' && s[*i] <= '9') {
		v = v * 10 + (s[(*i)++] - '0');
		if (v > DX_SPEC_MAX) v = DX_SPEC_MAX;
	}
	return v;
}

dx_spec dx_parse_spec(const char *s, dx_size n) {
	dx_spec sp = { false, false, -1, -1, 0 };
	dx_size i = 0;
	while (i < n && (s[i] == '0' || s[i] == '-')) {
		if (s[i] == '0') sp.zero = true; else sp.left = true;
		i++;
	}
	if (i < n && s[i] >= '0' && s[i] <= '9') sp.width = dx_spec_number(s, n, &i);
	if (i < n && s[i] == '.') {
		i++;
		sp.prec = dx_spec_number(s, n, &i);
	}
	if (i < n) sp.type = s[i];
	return sp;
}

/* The bytes of the rune at s[i], s holding n: as unicode.decode_rune
 * reads it, so that a spec counts what strings.rune_count counts. A
 * byte that does not begin a whole, shortest, scalar sequence is a rune
 * of one byte. */
static dx_size dx_rune_step(const unsigned char *s, dx_size n, dx_size i) {
	unsigned b0 = s[i];
	if (b0 < 0x80) return 1;
	dx_size need;
	uint32_t cp, min;
	if (b0 >= 0xC2 && b0 <= 0xDF) { need = 1; cp = b0 & 0x1F; min = 0x80; }
	else if (b0 >= 0xE0 && b0 <= 0xEF) { need = 2; cp = b0 & 0x0F; min = 0x800; }
	else if (b0 >= 0xF0 && b0 <= 0xF4) { need = 3; cp = b0 & 0x07; min = 0x10000; }
	else return 1;
	if (i + need >= n) return 1;
	for (dx_size k = 1; k <= need; k++) {
		unsigned b = s[i + k];
		if (b < 0x80 || b > 0xBF) return 1;
		cp = (cp << 6) | (b & 0x3F);
	}
	if (cp < min || cp > 0x10FFFF || (cp >= 0xD800 && cp <= 0xDFFF)) return 1;
	return need + 1;
}

/* The runes of text[0..len). */
static dx_size dx_rune_count(const char *text, dx_size len) {
	dx_size runes = 0;
	for (dx_size i = 0; i < len; runes++) i += dx_rune_step((const unsigned char *)text, len, i);
	return runes;
}

/* A spec's width counts runes: a number's text is ASCII, where a rune
 * is a byte, and a string or a format()'s text pads to the columns
 * strings.pad_left pads to. */
void dx_pad_push_text(dx_sb *sb, const char *text, dx_size len, const dx_spec *sp, bool numeric) {
	dx_size width = sp->width < 0 ? 0 : (dx_size)sp->width;
	dx_size shown = numeric ? len : dx_rune_count(text, len);
	if (shown >= width) {
		dx_sb_push_bytes(sb, text, len);
		return;
	}
	dx_size pad = width - shown;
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

/* v's digits in base 2, 8, 10 or 16, the only bases its callers give.
 * On a 32-bit target (DX_DIGITS16), the powers of two by shifts and ten
 * through dx_u64_rev, with no 64-bit division by base, which is
 * libgcc's call there (#2483's TestFreeRuntimeNoWideDivision). */
static dx_size dx_fmt_base(char *out, dx_uint v, unsigned base, bool upper) {
	char tmp[80];
	int n = 0;
	const char *digits = upper ? "0123456789ABCDEF" : "0123456789abcdef";
#if defined(DX_DIGITS16)
	if (base == 10) {
		n = dx_u64_rev(tmp, v);
	} else {
		unsigned shift = base == 16 ? 4 : base == 8 ? 3 : 1;
		if (v == 0) tmp[n++] = '0';
		while (v > 0) {
			tmp[n++] = digits[v & (base - 1)];
			v >>= shift;
		}
	}
#else
	if (v == 0) tmp[n++] = '0';
	while (v > 0) {
		tmp[n++] = digits[v % base];
		v /= base;
	}
#endif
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

/* A string's precision is its most runes, so that a cut never falls
 * inside one: {"été":.1} is "é", not its first byte. */
void dx_sb_push_fmt_str(dx_sb *sb, dx_string v, const char *spec, dx_size speclen) {
	dx_spec sp = dx_parse_spec(spec, speclen);
	const unsigned char *text = (const unsigned char *)dx_str_data(v);
	dx_size len = v.len;
	if (sp.prec >= 0) {
		dx_size at = 0;
		for (dx_size runes = 0; at < len && runes < (dx_size)sp.prec; runes++) at += dx_rune_step(text, len, at);
		len = at;
	}
	dx_pad_push_text(sb, (const char *)text, len, &sp, false);
}

/* ------------------------------------------------------------------ */
/* Boxes and the cycle collector                                       */

#ifndef DX_BOX_CACHE
uintptr_t dx_live_boxes;
#endif

void dx_box_dead(dx_hdr *h) {
	dx_box_live_dec();
	dx_box_dead_raw(h);
}

void dx_box_dead_raw(dx_hdr *h) {
	if (!(h->flags & (DX_SHARED | DX_BUFFERED))) {
		/* Owned by this task: nobody else can be looking at the
		 * header, so no atomics on the way out. */
		dx_box_free(h);
		return;
	}
	__atomic_fetch_or(&h->flags, DX_DEAD, __ATOMIC_SEQ_CST);
	if (!(h->flags & DX_BUFFERED)) dx_box_free(h);
}

static inline const dx_box_desc *dx_desc(dx_hdr *h) { return ((dx_cbox *)h)->desc; }

/* A candidate's end: an interface value's box was never counted in. */
static void dx_cbox_dead(dx_hdr *h) {
	if (dx_desc(h)->uncounted) dx_box_dead_raw(h);
	else dx_box_dead(h);
}

#ifdef DX_FREESTANDING
void dx_collect_rounds(dx_roots *r);

/* The end rounds, reached through this pointer from dx_collect_end and a
 * WebAssembly task's end (#2047): set where a root list first grows,
 * which every list that holds a root has done, so that a program that
 * never buffers a root, with no cycle candidate, links no collector for
 * its ends; a module or an object of such a program keeps its size. A
 * hosted build always has the collector, and calls the rounds itself. */
void (*dx_end_rounds)(dx_roots *r);
#define DX_END_ROUNDS_SET() (dx_end_rounds = dx_collect_rounds)
#else
#define DX_END_ROUNDS_SET() ((void)0)
#endif

static void dx_roots_push(dx_roots *t, dx_hdr *h) {
	if (t->nroots == t->croots) {
		DX_END_ROUNDS_SET();
		/* The buffer and its size change together, once the memory is
		 * there: a release on a refusal's panic buffers again (#2103,
		 * TestAllocSiteRows). */
		dx_size cap = t->croots ? t->croots * 2 : 64;
		t->roots = dx_xrealloc(t->roots, sizeof(dx_hdr *) * cap);
		t->croots = cap;
	}
	t->roots[t->nroots++] = h;
}

/* What a box's last release does: drop its value (which releases its
 * children) and free it, unless the root buffer still names it. A
 * value a collection kept has had its drop: its fields only. A function
 * of its own, so that a release where the stack is low can defer it
 * (DX_DROP_JOB). */
static void dx_cbox_finish(void *obj, uintptr_t a, uintptr_t b) {
	dx_hdr *h = obj;
	(void)a, (void)b;
	if (h->flags & DX_RELEASED) {
		/* Taken apart by its own drop in a collection that then
		 * kept it: nothing of it is left to release. */
	} else if (h->flags & DX_DROPPED) {
		dx_desc(h)->fields(h);
	} else {
		dx_desc(h)->drop(h);
	}
	dx_cbox_dead(h);
}

/* A handle moved by its variable's last use into a place, a field, an
 * element or a builtin's container, moves its count with it: nothing
 * decrements, so a cycle that move closes, `a.next = Some(a)`, would
 * never be a root. The code offers the box as a decrement that did not
 * reach zero would, right after the store (#1992). Not at the move:
 * before the store the moved handle counts as a reference from outside,
 * and a collection the statement ran meanwhile (an offer's, a drop of
 * the old value, a call in the right side) would keep the box, unbuffer
 * it, and the store would then close a cycle nothing offers again
 * (values' and asm's review). Nor does the offer collect: the rest of
 * the statement may still use the object through an uncounted borrow,
 * the place it stored into or the hold of a call on a field of it, and
 * the cycle the store closed is garbage already. Past the threshold it
 * asks instead, and the code after the statement polls (dx_cbox_poll),
 * once nothing of the statement is left; a decrement's threshold check
 * or an explicit collect also serves the request. */
void dx_cbox_offer(dx_hdr *h, void *ctx) {
	(void)ctx;
	if (h->flags & (DX_IMMORTAL | DX_BUFFERED | DX_DEAD | DX_MEMBER)) return;
	h->flags |= DX_BUFFERED | DX_OFFERED;
	dx_roots *t = dx_current_roots();
	dx_roots_push(t, h);
	if (t->nroots > t->threshold) t->pending = true;
}

void dx_cbox_poll(void) {
	dx_roots *t = dx_current_roots();
	if (t->pending && !t->collecting) dx_collect_cycles();
}

void dx_cbox_release(dx_hdr *h) {
	if (h->flags & DX_MEMBER) {
		/* A member of the cycle being collected: its count is the
		 * collector's to read once the members' drops have run, which
		 * this release is part of. */
		h->count--;
		return;
	}
	if (dx_dec(h)) {
		/* Gone for good (dx_cbox_finish), now or, where the stack is
		 * low, once it has room (#1377). */
#ifdef DX_DROP_LOW
		DX_DROP_JOB(dx_cbox_finish, h, 0, 0);
#else
		dx_cbox_finish(h, 0, 0);
#endif
		return;
	}
	/* Still referenced: it may now be only reachable from a cycle. */
	if (h->flags & DX_BUFFERED) return;
	h->flags |= DX_BUFFERED;
	dx_roots *t = dx_current_roots();
	dx_roots_push(t, h);
	if (t->nroots > t->threshold && !t->collecting) dx_collect_cycles();
}

/* What a candidate interface box's method table does once a generic
 * release has counted it to zero (dx_dec, then the table's drop): the
 * box's last release, as dx_cbox_release's own, unless the collection
 * now taking its cycle apart counted it, a member, whose fields it
 * releases itself (#2010). */
void dx_cbox_zero(dx_hdr *h) {
	if (h->flags & DX_MEMBER) return;
#ifdef DX_DROP_LOW
	DX_DROP_JOB(dx_cbox_finish, h, 0, 0);
#else
	dx_cbox_finish(h, 0, 0);
#endif
}

#ifdef DX_CELL_TLS
#define DX_COLLECT_TLS DX_CELL_TLS
#else
#define DX_COLLECT_TLS
#endif

/* A collection's walks (dx_mark_gray, dx_scan, dx_scan_black,
 * dx_collect_white, dx_keep) recurse one level for each box they reach
 * through a field or a closure's environment, and a chain as long as the
 * program likes is that deep (#2264): a task's small stack, or wasm's
 * engine stack, which the program cannot see, ran out while a threshold
 * collection walked one. Where the stack is low (DX_DROP_LOW), or past
 * DX_DROP_DEPTH levels on WebAssembly, as a drop does, a walk's next
 * step waits on the thread's list instead, and the step that found the
 * stack low runs them, iteratively, before it returns: each job's own
 * deferred steps are reversed onto the list, so the walk goes on in the
 * order the recursion would have taken. A step that finds its box done
 * meanwhile does nothing (each walk's own test, at its start). The list
 * starts on the frame that drains it, and grows on the heap; a growth
 * that fails runs the step there, recursing as before. Nothing of a
 * walk parks, panics or runs a program's code, so the list is the
 * collecting thread's (DX_COLLECT_TLS), as the white list is. */
typedef void (*dx_walk_fn)(dx_hdr *h, void *ctx);
#ifdef DX_DROP_LOW
typedef struct {
	dx_walk_fn fn;
	dx_hdr *h;
	void *ctx;
} dx_walk_job;
#define DX_WALK_INLINE 16
static DX_COLLECT_TLS dx_walk_job *dx_walk_jobs;
static DX_COLLECT_TLS dx_size dx_walk_n, dx_walk_cap;
static DX_COLLECT_TLS bool dx_walk_draining;
#ifdef __wasm__
static DX_COLLECT_TLS int dx_walk_depth;
#define DX_WALK_DEEP() (dx_walk_depth >= DX_DROP_DEPTH)
#else
#define DX_WALK_DEEP() (DX_DROP_NEAR() && DX_DROP_LOW())
#endif

static bool dx_walk_defer(dx_walk_fn fn, dx_hdr *h, void *ctx) {
	if (dx_walk_n == dx_walk_cap) {
		dx_size cap = dx_walk_cap * 2;
		dx_walk_job *j = malloc(cap * sizeof *j);
		if (j == NULL) return false;
		__builtin_memcpy(j, dx_walk_jobs, dx_walk_n * sizeof *j);
		if (dx_walk_cap != DX_WALK_INLINE) free(dx_walk_jobs);
		dx_walk_jobs = j;
		dx_walk_cap = cap;
	}
	dx_walk_jobs[dx_walk_n++] = (dx_walk_job){ fn, h, ctx };
	return true;
}

__attribute__((noinline)) static void dx_walk_low(dx_walk_fn fn, dx_hdr *h, void *ctx) {
	if (dx_walk_draining) {
		if (!dx_walk_defer(fn, h, ctx)) fn(h, ctx);
		return;
	}
	dx_walk_job local[DX_WALK_INLINE];
	dx_walk_jobs = local;
	dx_walk_cap = DX_WALK_INLINE;
	dx_walk_n = 0;
	dx_walk_draining = true;
	dx_walk_defer(fn, h, ctx);
	while (dx_walk_n > 0) {
		dx_walk_job j = dx_walk_jobs[--dx_walk_n];
		dx_size top = dx_walk_n;
		j.fn(j.h, j.ctx);
		for (dx_size i = top, k = dx_walk_n; i + 1 < k; i++, k--) {
			dx_walk_job t = dx_walk_jobs[i];
			dx_walk_jobs[i] = dx_walk_jobs[k - 1];
			dx_walk_jobs[k - 1] = t;
		}
	}
	if (dx_walk_cap != DX_WALK_INLINE) free(dx_walk_jobs);
	dx_walk_jobs = NULL;
	dx_walk_cap = 0;
	dx_walk_draining = false;
}
#endif

/* A walk's next step: now, or on the list where the stack is low. */
static inline void dx_walk(dx_walk_fn fn, dx_hdr *h, void *ctx) {
#ifdef DX_DROP_LOW
	if (__builtin_expect(DX_WALK_DEEP(), 0)) {
		dx_walk_low(fn, h, ctx);
		return;
	}
#ifdef __wasm__
	dx_walk_depth++;
	fn(h, ctx);
	dx_walk_depth--;
	return;
#endif
#endif
	fn(h, ctx);
}

/* Trial deletion (Bacon and Rajan, 2001), synchronous, over the current
 * task's roots. Children are the candidate boxes directly reachable from
 * a value; non-candidate references are ordinary resources of the value. */

static void dx_mark_gray(dx_hdr *h, void *ctx);
static void dx_mark_gray_child(dx_hdr *c, void *ctx) {
	DX_UNUSED(ctx);
	c->count--;
	dx_walk(dx_mark_gray, c, NULL);
}
static void dx_mark_gray(dx_hdr *h, void *ctx) {
	DX_UNUSED(ctx);
	if (h->flags & DX_GRAY) return;
	h->flags = (h->flags & ~DX_WHITE) | DX_GRAY;
	dx_desc(h)->trace(h, dx_mark_gray_child, NULL);
}

static void dx_scan(dx_hdr *h, void *ctx);
static void dx_scan_black(dx_hdr *h, void *ctx);
static void dx_scan_black_child(dx_hdr *c, void *ctx) {
	DX_UNUSED(ctx);
	c->count++;
	if (c->flags & (DX_GRAY | DX_WHITE)) dx_walk(dx_scan_black, c, NULL);
}
/* Each caller hands it a gray or white box; a step that waited tests
 * again, since another path may have blackened it meanwhile, and its
 * children are counted once. */
static void dx_scan_black(dx_hdr *h, void *ctx) {
	DX_UNUSED(ctx);
	if (!(h->flags & (DX_GRAY | DX_WHITE))) return;
	h->flags &= ~(DX_GRAY | DX_WHITE);
	dx_desc(h)->trace(h, dx_scan_black_child, NULL);
}
static void dx_scan_child(dx_hdr *c, void *ctx) {
	dx_walk(dx_scan, c, ctx);
}

/* The lists a collection works with, its members (dx_collect_white) and
 * what a hold kept (dx_scan): the collecting thread's own (#2017), since
 * tasks on several threads collect at once and the hosted collector
 * takes no lock. A thread's, not a task's: a task's size is pinned
 * (internal/testrun's dropdone/tasksize_test.dx, #1677), and the lists
 * are used only from the start of a collection to the members' drops,
 * which nothing in between suspends: the members' list is taken out
 * before the first drop runs, and the held list is emptied before it.
 * A freestanding build masks interrupts for a collection
 * (DX_COLLECT_ENTER), and a page runs one thread: one of each there. */
static DX_COLLECT_TLS dx_hdr **dx_held;
static DX_COLLECT_TLS dx_size dx_nheld, dx_cheld;
static DX_COLLECT_TLS dx_hdr **dx_white;
static DX_COLLECT_TLS dx_size dx_nwhite, dx_cwhite;
/* A list that could not grow mid-collection (dx_scan, dx_collect_white):
 * the collection runs its phase to the end without it, gives back every
 * trial decrement and panics after (dx_collect_abandon, #2103). */
static DX_COLLECT_TLS bool dx_collect_oom;
/* How many members the thread's last collection found: none means it ran
 * no destructor (dx_collect_members, a task's end, #2045). Set at the
 * collection's very end, so that the caller reads it on its own thread. */
static DX_COLLECT_TLS dx_size dx_last_members;

dx_size dx_collect_members(void) { return dx_last_members; }

static void dx_scan(dx_hdr *h, void *t) {
	if (!(h->flags & DX_GRAY)) return;
	if (h->count > 0) {
		dx_scan_black(h, NULL);
		return;
	}
	if (h->xl != 0) {
		/* Held: a borrow through a handle, or a call on it or on a
		 * field of it (dx_xl_begin_n), uses the object without a count.
		 * A cycle its last counted handle closed while the hold lasts,
		 * a builtin's store with code after it (upsert's function) or a
		 * generic method's, is garbage by its counts and still in use:
		 * kept, with what it reaches, as if held from outside, and
		 * listed (dx_held) to be buffered
		 * again once the collection is done, so that the next one,
		 * after the hold, takes the cycle if nothing else holds it.
		 * Unlisted, nothing might ever buffer it again: out of memory
		 * here is a panic, as for the roots and the white list, but
		 * not here: the roots not scanned yet still have their trial
		 * decrements, and a release on the panic's way out would drop
		 * one of them alive. The scan goes on, this box kept as held,
		 * and the collection panics once its counts are given back
		 * (dx_collect_abandon; TestAllocSiteRows' scanheld.dx). */
		if (dx_nheld == dx_cheld) {
			dx_size cap = dx_cheld ? dx_cheld * 2 : 16;
			dx_hdr **grown = realloc(dx_held, sizeof(dx_hdr *) * cap);
			if (grown == NULL) {
				dx_collect_oom = true;
				dx_scan_black(h, NULL);
				return;
			}
			dx_held = grown;
			dx_cheld = cap;
		}
		dx_held[dx_nheld++] = h;
		dx_scan_black(h, NULL);
		return;
	}
	h->flags = (h->flags & ~DX_GRAY) | DX_WHITE;
	dx_desc(h)->trace(h, dx_scan_child, t);
}

/* White nodes are gathered first and freed afterwards, so that no trace
 * ever walks into memory a previous root already released (dx_white,
 * the collecting thread's own, #2017). */
static void dx_collect_white(dx_hdr *h, void *t);
static void dx_collect_white_child(dx_hdr *c, void *ctx) {
	dx_walk(dx_collect_white, c, ctx);
}
static void dx_collect_white(dx_hdr *h, void *t) {
	if (!(h->flags & DX_WHITE) || (h->flags & DX_BUFFERED)) return;
	if (dx_nwhite == dx_cwhite) {
		/* Out of memory: left white and unlisted, for
		 * dx_collect_abandon (dx_collect_oom). */
		dx_size cap = dx_cwhite ? dx_cwhite * 2 : 64;
		dx_hdr **grown = realloc(dx_white, sizeof(dx_hdr *) * cap);
		if (grown == NULL) {
			dx_collect_oom = true;
			return;
		}
		dx_white = grown;
		dx_cwhite = cap;
	}
	h->flags &= ~DX_WHITE;
	dx_white[dx_nwhite++] = h;
	dx_desc(h)->trace(h, dx_collect_white_child, t);
}

/* A collection a list's growth failed in (dx_collect_oom), after its
 * scan or its gathering of the members: undone, then the panic. What
 * is white goes back as it was, with every trial decrement given back
 * (dx_scan_black from each root still white; a white box is reached
 * only from a white root, the scan having blackened what a live one
 * reaches), and the roots stay buffered for the next collection. Before
 * #2103 a growth panicked in the middle of the scan, with the roots it
 * had not reached still decremented: a release on the panic's way out
 * then dropped a member that was alive. What a hold kept is reached
 * from the roots, which stay buffered, so the next collection finds it
 * again (values' run on #2117); nothing is dropped. */
__attribute__((noreturn)) static void dx_collect_abandon(dx_roots *t) {
	for (dx_size i = 0; i < dx_nwhite; i++) dx_white[i]->flags |= DX_WHITE;
	for (dx_size i = 0; i < t->nroots; i++) {
		dx_hdr *r = t->roots[i];
		r->flags |= DX_BUFFERED;
		dx_scan_black(r, NULL);
	}
	free(dx_white);
	dx_white = NULL, dx_nwhite = 0, dx_cwhite = 0;
	free(dx_held);
	dx_held = NULL, dx_nheld = 0, dx_cheld = 0;
	dx_collect_oom = false;
	dx_panic_cstr("out of memory");
}

static void dx_count_child(dx_hdr *c, void *ctx) {
	DX_UNUSED(ctx);
	c->count++;
}

/* A member a destructor made reachable again: kept, with what it
 * reaches, and the counts its handles held restored. */
static void dx_keep(dx_hdr *h, void *ctx);
static void dx_keep_child(dx_hdr *c, void *ctx) {
	DX_UNUSED(ctx);
	c->count++;
	dx_walk(dx_keep, c, NULL);
}
static void dx_keep(dx_hdr *h, void *ctx) {
	DX_UNUSED(ctx);
	if (!(h->flags & DX_MEMBER)) return;
	h->flags &= ~DX_MEMBER;
	dx_desc(h)->trace(h, dx_keep_child, NULL);
}

/* A collection's members while their drops run (dx_collect_cycles): its
 * record, on the collection's own frame, and its pad, which the panic's
 * cleanup runs if a member's drop panics (#2121). */
typedef struct dx_collect_run {
	dx_roots *t;
	dx_hdr **w;
	dx_size n, freed;
	/* Phase 3's next member: its fields are released once. */
	dx_size next;
	dx_pad pad;
} dx_collect_run;

/* The members' phases, from where they stand: each member's drop is
 * run once (DX_DROPPED) and its fields released once (r->next, moved
 * past it before), so a run the panic's cleanup takes up after a drop
 * panicked goes on from there, and one a second panic interrupts the
 * same. Inline in both callers: the collection's own run is the hot one
 * (+0.45% instructions where a collection frees 200000 members, against
 * +1.1% with a flag set on each and the function called). */
static inline __attribute__((always_inline)) void dx_collect_members_run(dx_collect_run *r) {
	dx_hdr **w = r->w;
	dx_size n = r->n;
	/* Phase 1: every member's own drop, the whole cycle intact (SPEC
	 * 2.4), once; a drop that takes its receiver apart runs after the
	 * others, since it releases its fields as it goes. */
	for (int pass = 0; pass < 2; pass++) {
		for (dx_size i = 0; i < n; i++) {
			dx_hdr *h = w[i];
			const dx_box_desc *d = dx_desc(h);
			if ((h->flags & DX_DROPPED) || d->consumes != (pass == 1)) continue;
			if (d->consumes) {
				/* Its drop releases every field, its handles to the
				 * other members too, which trial deletion has
				 * counted out already: counted back first. */
				h->flags |= DX_DROPPED | DX_RELEASED;
				d->trace(h, dx_count_child, NULL);
				d->drop_shallow(h);
			} else if (d->user_drop != NULL) {
				h->flags |= DX_DROPPED;
				d->user_drop(h);
			}
		}
	}
	/* Phase 2: a destructor may have kept a handle to a member, which
	 * is then alive with what it reaches. Its drop has run: it is not
	 * dropped again (DX_DROPPED). */
	for (dx_size i = 0; i < n; i++) {
		if (w[i]->count > 0) dx_keep(w[i], NULL);
	}
	/* Phase 3: what the rest own but one another; phase 4: free. */
	for (dx_size i = r->next; i < n; i++) {
		dx_hdr *h = w[i];
		r->next = i + 1;
		if ((h->flags & DX_MEMBER) && !(h->flags & DX_RELEASED)) dx_desc(h)->fields_shallow(h);
	}
	dx_size freed = 0;
	for (dx_size i = 0; i < n; i++) {
		dx_hdr *h = w[i];
		if (!(h->flags & DX_MEMBER)) continue;
		h->flags &= ~DX_MEMBER;
		h->count = 0;
		dx_cbox_dead(h);
		freed++;
	}
	r->freed += freed;
}

/* The collection's pad: a member's drop panicked, and the panic's
 * cleanup drops the rest, as it drops what waits on the runtime's lists
 * (dx_drop_unwound, #1377; dx_cells_unwound, #2106). The collection
 * still runs meanwhile, so that a member's release only counts; the pad
 * is pushed again first, so that a second drop that panics leaves the
 * rest to the next cleanup in turn. Then the collection is over and its
 * list let go, which its frame, not returning, would have done. */
static void dx_collect_pad(void *frame) {
	dx_collect_run *r = frame;
	dx_pad_push(&r->pad);
	r->t->collecting = true;
	dx_collect_members_run(r);
	dx_pad_pop();
	r->t->collecting = false;
	free(r->w);
	r->w = NULL;
}

/* A panic's cleanup that runs no pad (no cleanups: the frames are left
 * as they are, deox_free.c), or none of the collection's: the collection
 * a member's drop panicked in is over, so that a later one runs (#2112).
 * Its members not dropped stay, as every value the panic left does. With
 * the collection's pad on the list (pads, its head), the pad ends it. */
void dx_collect_unwound(dx_pad *pads) {
	for (dx_pad *p = pads; p != NULL; p = p->prev) {
		if (p->fn == dx_collect_pad) return;
	}
	dx_collect_over();
}

/* The collection under way, if any, over, with no pad to look for: an
 * interrupt's panic, which runs none (deox_free.c). Not through
 * dx_collect_unwound, whose test of each pad takes dx_collect_pad's
 * address, which a measure of the interrupt stack from the object's
 * relocations counts as a call of it (#2447). */
void dx_collect_over(void) {
	dx_roots *t = dx_current_roots();
	if (t != NULL) t->collecting = false;
}

/* A freestanding runtime whose stacks an interrupt may switch runs a
 * collection with interrupts masked (deox_free.c, DX_COLLECT_ENTER):
 * its white and held lists are one for the program (DX_COLLECT_TLS).
 * Elsewhere the collection is dx_collect_cycles itself, as it always
 * was. */
#ifdef DX_COLLECT_ENTER
static void dx_collect_cycles_masked(void);
void dx_collect_cycles(void) {
	DX_COLLECT_ENTER();
	dx_collect_cycles_masked();
	DX_COLLECT_LEAVE();
}
#define DX_COLLECT_FN static void dx_collect_cycles_masked(void)
#else
#define DX_COLLECT_FN void dx_collect_cycles(void)
#endif

DX_COLLECT_FN {
	dx_roots *t = dx_current_roots();
	if (t->collecting) return; /* asked from a destructor it runs */
	dx_size before = t->nroots;
	dx_nwhite = 0;
	/* Mark: drop dead entries, trial-delete from the live ones. The roots
	 * a decrement buffered come first and the ones a move offered after
	 * them, each in the order buffered: a cycle's members are then found,
	 * and their drops run, in the order they did before moves offered
	 * any (#1992), whatever order a backend's evaluation buffered them in. */
	dx_size k = 0, noff = 0;
	for (dx_size i = 0; i < t->nroots; i++) {
		dx_hdr *h = t->roots[i];
		if ((h->flags & DX_DEAD) || h->count <= 0) {
			h->flags &= ~(DX_BUFFERED | DX_OFFERED);
			if (h->flags & DX_DEAD) dx_box_free(h);
			continue;
		}
		noff += (h->flags & DX_OFFERED) != 0;
		t->roots[k++] = h;
	}
	t->nroots = k;
	if (noff > 0 && noff < k) {
		/* Stable: the offered ones moved after the others. Without the
		 * room to do it, the order stays, which is only an order. */
		dx_hdr **off = malloc(noff * sizeof *off);
		if (off != NULL) {
			dx_size m = 0, j = 0;
			for (dx_size i = 0; i < k; i++) {
				if (t->roots[i]->flags & DX_OFFERED) off[j++] = t->roots[i];
				else t->roots[m++] = t->roots[i];
			}
			for (dx_size i = 0; i < j; i++) t->roots[m + i] = off[i];
			free(off);
		}
	}
	dx_nheld = 0;
	for (dx_size i = 0; i < t->nroots; i++) dx_mark_gray(t->roots[i], NULL);
	for (dx_size i = 0; i < t->nroots; i++) dx_scan(t->roots[i], t);
	if (dx_collect_oom) dx_collect_abandon(t);
	for (dx_size i = 0; i < t->nroots; i++) t->roots[i]->flags &= ~(DX_BUFFERED | DX_OFFERED);
	for (dx_size i = 0; i < t->nroots; i++) dx_collect_white(t->roots[i], t);
	if (dx_collect_oom) dx_collect_abandon(t);
	/* The garbage is this collection's own list: what its destructors
	 * do (release, buffer roots) cannot touch it. */
	dx_hdr **w = dx_white;
	dx_size n = dx_nwhite;
	dx_white = NULL, dx_nwhite = 0, dx_cwhite = 0;
	t->nroots = 0;
	t->pending = false;
	/* What a hold kept, buffered again (dx_scan). */
	for (dx_size i = 0; i < dx_nheld; i++) {
		dx_hdr *h = dx_held[i];
		if (h->flags & (DX_BUFFERED | DX_DEAD)) continue;
		h->flags |= DX_BUFFERED;
		dx_roots_push(t, h);
	}
	/* Freed, not kept for the next collection: a thread's static that
	 * outlives its collection is lost, to LeakSanitizer too, when the
	 * thread ends; one is made only where a hold kept a box. */
	free(dx_held);
	dx_held = NULL, dx_nheld = 0, dx_cheld = 0;
	t->collecting = true;
	/* The members, marked; each count is now the handles from outside
	 * the cycle, none. */
	for (dx_size i = 0; i < n; i++) w[i]->flags |= DX_MEMBER;
	/* Their drops run under the collection's pad: one that panics leaves
	 * the rest to the panic's cleanup, which drops them (#2121). */
	dx_collect_run run = { t, w, n, 0, 0, { dx_collect_pad, &run, NULL } };
	dx_pad_push(&run.pad);
	dx_collect_members_run(&run);
	dx_pad_pop();
	dx_size freed = run.freed;
	t->collecting = false;
	/* Set last, on the thread that returns: a member's drop may have
	 * suspended the task and resumed it on another worker. */
	dx_last_members = n;
	/* The members' list is freed: kept for the next collection, a
	 * thread's static would be lost when the thread ends (dx_held). */
	free(w);
	/* Adapt: a collection that found little raises the bar, one that
	 * found much lowers it. */
	if (freed * 4 < before) {
		if (t->threshold < (1u << 20)) t->threshold *= 2;
	} else if (t->threshold > 64) {
		t->threshold /= 2;
	}
}

/* The most collections a task's end runs (#2045), in every runtime:
 * the hosted one's tasks, and the freestanding and WebAssembly ones'
 * main and tasks (#2047). Each collection's
 * members' drops may close cycles of their own, which only this task
 * can collect: the end collects again until no root is left. With
 * every frame of the task returned no hold keeps a box, so each round
 * frees what it finds or scans it live; only destructors that close a
 * new cycle every time keep it going, and past this many collections
 * that is a fault of the program, a trap. SPEC §2.4 names the number. */
#define DX_END_COLLECTIONS 1000
#define DX_END_STR_(n) #n
#define DX_END_STR(n) DX_END_STR_(n)

/* The rounds end when no root is left, or after a round that found no
 * member: it ran no destructor, so nothing new can have come, and what
 * is left is held or kept, as one collection leaves it (rename's review:
 * a hold a frame still has, or a collection in progress, never empties
 * the roots). Neither happens at a task's end today, tried for real
 * (cmd/deox/testdata/cycledrop): every frame of the task has returned,
 * and a guest call's exit reaches nothing beyond its frames but
 * package-level values, where a shared handle is refused (SPEC §6.3,
 * checker testdata err/globalshare.dx; guestend.dx); and a task's end is
 * its own top frame, never inside its own collection, the collecting
 * flag being the task's (dropwaits.dx: a drop that waits for a task's
 * end). The stop keeps the trap for destructors that do keep closing
 * cycles (endtrap.dx; endnotrap.dx stops at exactly 1000). */
void dx_collect_rounds(dx_roots *r) {
	if (r->collecting) return;
	for (int i = 0; r->nroots > 0; i++) {
		/* Trapped before the next collection: no more destructors run. */
		if (i == DX_END_COLLECTIONS) dx_panic_cstr("a task's end: its destructors kept closing cycles after " DX_END_STR(DX_END_COLLECTIONS) " collections");
		dx_collect_cycles();
		if (dx_collect_members() == 0) break;
	}
}

/* The end collection of the running task or context (#2047): the
 * freestanding runtime's main (dx_start), and a WebAssembly task's end
 * (deox_tasks.c). */
#ifdef DX_FREESTANDING
void dx_collect_end(void) {
	dx_roots *r = dx_current_roots();
	if (r->nroots > 0) dx_end_rounds(r);
}
#endif

/* An integer in the given base, 2 to 36, with an optional sign; base 0
 * takes the base from a 0x, 0o or 0b prefix and is otherwise 10.
 * Underscores between digits are skipped. */
bool dx_rt_parse_int_base(dx_string s, dx_int base, dx_int *out) {
	const char *d = dx_str_data(s);
	dx_size i = 0;
	bool neg = false;
	if (base != 0 && (base < 2 || base > 36)) return false;
	if (i < s.len && (d[i] == '-' || d[i] == '+')) neg = d[i++] == '-';
	if (base == 0) {
		base = 10;
		if (i + 1 < s.len && d[i] == '0') {
			char p = d[i + 1] | 0x20;
			if (p == 'x') { base = 16; i += 2; }
			else if (p == 'o') { base = 8; i += 2; }
			else if (p == 'b') { base = 2; i += 2; }
		}
	}
	if (i >= s.len) return false;
	dx_uint v = 0;
	bool any = false;
	for (; i < s.len; i++) {
		char ch = d[i];
		if (ch == '_' && any && i + 1 < s.len) continue;
		int dig;
		if (ch >= '0' && ch <= '9') dig = ch - '0';
		else if ((ch | 0x20) >= 'a' && (ch | 0x20) <= 'z') dig = (ch | 0x20) - 'a' + 10;
		else return false;
		if (dig >= base) return false;
		/* v * base + dig, refused when it wraps: checked arithmetic, not
		 * a division by base, which on a 32-bit target is libgcc's
		 * (#2483's TestFreeRuntimeNoWideDivision). */
#if defined(DX_DIGITS16)
		dx_uint nv;
		if (__builtin_mul_overflow(v, (dx_uint)base, &nv) || __builtin_add_overflow(nv, (dx_uint)dig, &nv)) return false;
#else
		dx_uint nv = v * (dx_uint)base + (dx_uint)dig;
		if (nv / (dx_uint)base != v) return false;
#endif
		v = nv;
		any = true;
	}
	if (!any) return false;
	if (neg) {
		if (v > (dx_uint)INT64_MAX + 1) return false;
		*out = (dx_int)(0 - v);
	} else {
		if (v > (dx_uint)INT64_MAX) return false;
		*out = (dx_int)v;
	}
	return true;
}

/* White space as dx_is_space has it, 9 to 13 and 32, computed rather
 * than looked up: a table load is a gather a vector unit does not do. */
static inline unsigned dx_space_bit(unsigned char c) { return (c == 32) | ((unsigned char)(c - 9) < 5); }

dx_size dx_rt_count_fields(dx_string s, dx_size *pos) {
	const unsigned char *d = (const unsigned char *)dx_str_data(s);
	dx_size i = *pos, n = s.len;
	*pos = n;
	if (i >= n) return 0;
	dx_size c = !dx_space_bit(d[i]);
	for (dx_size j = i + 1; j < n; j++) c += dx_space_bit(d[j - 1]) & !dx_space_bit(d[j]);
	return c;
}

bool dx_rt_parse_int(dx_string s, dx_int *out) {
	const char *d = dx_str_data(s);
	dx_size i = 0;
	bool neg = false;
	if (i < s.len && (d[i] == '-' || d[i] == '+')) neg = d[i++] == '-';
	if (i >= s.len) return false;
	dx_uint v = 0;
	for (; i < s.len; i++) {
		if (d[i] < '0' || d[i] > '9') return false;
		/* Whether v * 10 + digit overflows, against constants the
		 * compiler folds: no division at run time, which on a 32-bit
		 * target is libgcc's call (main's review of #2483). */
#if defined(DX_DIGITS16)
		dx_uint digit = (dx_uint)(d[i] - '0');
		if (v > UINT64_MAX / 10 || (v == UINT64_MAX / 10 && digit > UINT64_MAX % 10)) return false;
		v = v * 10 + digit;
#else
		dx_uint nv = v * 10 + (dx_uint)(d[i] - '0');
		if (nv / 10 != v) return false;
		v = nv;
#endif
	}
	if (neg) {
		if (v > (dx_uint)INT64_MAX + 1) return false;
		*out = (dx_int)(0 - v);
	} else {
		if (v > (dx_uint)INT64_MAX) return false;
		*out = (dx_int)v;
	}
	return true;
}

/* FNV-1a over the bytes. */
dx_u64 dx_rt_fnv64(dx_string s) {
	const unsigned char *d = (const unsigned char *)dx_str_data(s);
	dx_u64 h = 0xcbf29ce484222325ULL;
	for (dx_size i = 0; i < s.len; i++) h = (h ^ d[i]) * 0x100000001b3ULL;
	return h;
}

/* splitmix64, which seeds the generator from one word. */
dx_u64 dx_rt_splitmix(dx_u64 *state) {
	dx_u64 z = (*state += 0x9e3779b97f4a7c15ULL);
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
	z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
	return z ^ (z >> 31);
}

/* ---- arenas ---------------------------------------------------------- */

enum { DX_ARENA_FIRST = 64 * 1024, DX_ARENA_CAP = 16 * 1024 * 1024 };

static dx_chunk *dx_arena_chunk(size_t size) {
	dx_chunk *c = dx_malloc(sizeof(dx_chunk) + size);
	if (c == NULL) dx_panic_cstr("out of memory");
	c->next = NULL;
	c->size = size;
	c->used = 0;
	return c;
}

dx_arena *dx_arena_new(void) {
	dx_arena *a = dx_malloc(sizeof *a);
	if (a == NULL) dx_panic_cstr("out of memory");
	a->chunks = NULL;
	a->spare = NULL;
	a->drops = NULL;
	a->first = DX_ARENA_FIRST;
	a->next = DX_ARENA_FIRST;
	a->used = 0;
	return a;
}

/* The first chunk is taken at once, of n bytes or more, and a reset
 * starts the sizes again from it: an arena that knows what a round
 * needs asks for it once. */
dx_arena *dx_arena_with_capacity(size_t n) {
	dx_arena *a = dx_arena_new();
	size_t size = DX_ARENA_FIRST;
	while (size < n && size < ((size_t)-1) / 4) size *= 2;
	a->first = size;
	a->chunks = dx_arena_chunk(size);
	a->next = size < DX_ARENA_CAP ? size * 2 : size;
	return a;
}

/* A chunk of at least size bytes: a spare one a reset kept, or a new
 * one. */
static dx_chunk *dx_arena_take(dx_arena *a, size_t size) {
	for (dx_chunk **p = &a->spare; *p != NULL; p = &(*p)->next) {
		dx_chunk *c = *p;
		if (c->size >= size) {
			*p = c->next;
			c->next = NULL;
			c->used = 0;
			return c;
		}
	}
	return dx_arena_chunk(size);
}

void *dx_arena_alloc_slow(dx_arena *a, size_t size, size_t align) {
	dx_chunk *c = a->chunks;
	size_t want = size + align;
	dx_chunk *n;
	if (want > a->next / 2) {
		/* A large value gets a chunk of its own, behind the current one,
		 * which keeps its room for the small ones. */
		n = dx_arena_take(a, want);
		if (c != NULL) {
			n->next = c->next;
			c->next = n;
		} else {
			a->chunks = n;
		}
	} else {
		n = dx_arena_take(a, a->next);
		if (a->next < DX_ARENA_CAP) a->next *= 2;
		n->next = a->chunks;
		a->chunks = n;
	}
	size_t at = ((uintptr_t)(n + 1) % align) ? align - (uintptr_t)(n + 1) % align : 0;
	n->used = at + size;
	a->used += size;
	char *p = (char *)(n + 1) + at;
	__builtin_memset(p, 0, size);
	return p;
}

/* A reset keeps every chunk, for what the arena makes next: an arena
 * that serves a loop asks the allocator for memory, and the system for
 * pages, in its first round only. The chunks are taken back in the
 * order they were made, the smallest first, as the sizes grow again. */
void dx_arena_defer(dx_arena *a, void *p, void (*fn)(void *)) {
	dx_arena_drop *d = dx_arena_alloc(a, sizeof *d, _Alignof(dx_arena_drop));
	a->used -= sizeof *d; /* the arena's own, not handed out */
	d->p = p;
	d->fn = fn;
	d->next = a->drops;
	a->drops = d;
}

/* Runs the drop list, the newest first: a value is dropped before what
 * it was made from, as owners are at the end of a scope. */
static void dx_arena_drops(dx_arena *a) {
	dx_arena_drop *d = a->drops;
	a->drops = NULL;
	while (d != NULL) {
		dx_arena_drop *next = d->next;
		d->fn(d->p);
		d = next;
	}
}

#ifdef DX_DEBUG
static void dx_chunks_poison(dx_chunk *c) {
	for (; c != NULL; c = c->next) __builtin_memset(c + 1, 0xdb, c->used);
}
#endif

void dx_arena_reset(dx_arena *a) {
	dx_arena_drops(a);
#ifdef DX_DEBUG
	dx_chunks_poison(a->chunks);
#endif
	dx_chunk *spare = a->spare;
	for (dx_chunk *c = a->chunks; c != NULL;) {
		dx_chunk *next = c->next;
		c->next = spare;
		spare = c;
		c = next;
	}
	a->chunks = NULL;
	a->spare = spare;
	a->next = a->first;
	a->used = 0;
}

static void dx_chunks_free(dx_chunk *c) {
	while (c != NULL) {
		dx_chunk *next = c->next;
#ifdef DX_DEBUG
		__builtin_memset(c + 1, 0xdb, c->size);
#endif
		dx_free(c);
		c = next;
	}
}

void dx_arena_release(dx_arena *a) {
	dx_arena_drops(a);
	dx_chunks_free(a->chunks);
	dx_chunks_free(a->spare);
	dx_free(a);
}

size_t dx_arena_used(const dx_arena *a) { return a->used; }

/* ------------------------------------------------------------------ */
/* The stack scrub (deox_core.h, docs/secrets.md)                      */

/* Zeroes the stack from this frame down to low: an array as deep as
 * that, under which the wipe's own frame lies. */
__attribute__((noinline)) static void dx_scrub_below(uintptr_t low) {
	uintptr_t sp = DX_SP();
	if (low >= sp) return;
	dx_size n = sp - low;
	unsigned char *p = __builtin_alloca(n);
	dx_rt_wipe(p, n);
	__asm__ __volatile__("" : : "r"(p) : "memory");
}

__attribute__((noinline)) void dx_scrub_leave(uintptr_t outer) {
	uintptr_t sp = DX_SP();
	uintptr_t *slot = dx_scrub_slot();
	uintptr_t low = *slot;
	uintptr_t floor = dx_scrub_floor(sp);
	if (low >= sp || low < floor || sp - low > ((uintptr_t)1 << 30)) {
		/* Not a mark of this stack: the task moved to another thread
		 * on the way. */
		low = sp - floor > DX_SCRUB_FALLBACK ? sp - DX_SCRUB_FALLBACK : floor;
	}
	*slot = outer < low ? outer : low;
	low = low - floor > DX_SCRUB_SLACK ? low - DX_SCRUB_SLACK : floor;
	dx_scrub_below(low);
}

#ifdef DX_FREESTANDING
/* How deep the stack was where the last panic began, its stack pointer
 * or, deeper, the scrub's mark it found, and the limit of the stack it
 * began on: recorded by dx_unwind before it clears the mark, for
 * dx_panic_scrub. 0 when no panic is pending. */
uintptr_t dx_panic_low;
uintptr_t dx_panic_limit;

/* For a host that goes on after a panic on the stack that panicked
 * (deox_free.h): zeroes the stack from the caller's frame down to where
 * the panic was, less the slack the scrub keeps, and the registers, as
 * the scrub of the functions the panic left would have. Those never
 * returned, so neither their scrub nor the wipe of a local at the end
 * of its scope ran, and they kept whatever secret they held (#1792).
 *
 * The stack is known by its limit (dx_stack_limit): only where it is
 * set and is the one the panic began on is the recorded depth this
 * stack's. Elsewhere, a host that resumed on another stack, or one that
 * set no limit, nothing is written, since the memory between the two
 * stacks may be another's: it returns -1, and that host wipes or
 * discards the panicked stack itself, and the record is kept for a call
 * from the right one. 1 when it zeroed, 0 when no panic was pending. */
__attribute__((noinline)) int dx_panic_scrub(void) {
	uintptr_t low = dx_panic_low, limit = dx_panic_limit;
	if (low == 0) return 0;
	uintptr_t sp = DX_SP();
	/* Kept for a call from the right stack. */
	if (dx_stack_limit == 0 || dx_stack_limit != limit || low >= sp || low < limit) return -1;
	dx_panic_low = 0;
	dx_panic_limit = 0;
	uintptr_t floor = dx_scrub_floor(sp);
	/* Not below the floor, the limit and the room the scrub keeps over
	 * it: a stack overflow's panic is recorded within the margin of the
	 * limit, and low - floor would wrap there. */
	low = low <= floor ? floor : (low - floor > DX_SCRUB_SLACK ? low - DX_SCRUB_SLACK : floor);
	dx_scrub_regs();
	dx_scrub_below(low);
	return 1;
}
#endif

/* Nothing, and then every register a call may clobber zeroed on the way
 * out, where the compiler can be told to. */
__attribute__((noinline)) DX_ZERO_REGS void dx_scrub_regs(void) {
	__asm__ __volatile__("");
}

/* ------------------------------------------------------------------ */
/* The panics of a failed check in a fast or -g build: what it saw and
 * where (deox_core.h). The message is put together by hand, so that a
 * page links no printf for it, in a buffer of its own: the panic does
 * not return. */

/* Process-wide: two tasks that fail a check at the same moment on two
 * threads may mix their messages here; each still panics. Not the
 * collector's, and left as it is (#2017's review). */
static char dx_check_msg[320];

static char *dx_check_put(char *p, char *end, const char *s) {
	while (*s && p < end) *p++ = *s++;
	return p;
}

static char *dx_check_num(char *p, char *end, long long v) {
	char t[24];
	int k = 0;
	unsigned long long u = v < 0 ? 0ull - (unsigned long long)v : (unsigned long long)v;
#if defined(DX_DIGITS16)
	k = dx_u64_rev(t, u);
#else
	do {
		t[k++] = (char)('0' + u % 10);
		u /= 10;
	} while (u != 0 && k < (int)sizeof t);
#endif
	if (v < 0 && p < end) *p++ = '-';
	while (k > 0 && p < end) *p++ = t[--k];
	return p;
}

static char *dx_check_site(char *p, char *end, const dx_site *s) {
	if (s == NULL || s->file == NULL) return p;
	p = dx_check_put(p, end, ", at ");
	p = dx_check_put(p, end, s->file);
	p = dx_check_put(p, end, ":");
	p = dx_check_num(p, end, s->line);
	p = dx_check_put(p, end, ":");
	return dx_check_num(p, end, s->col);
}

__attribute__((noreturn, cold)) void dx_panic_index_at(dx_size i, dx_size len, const dx_site *s) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "index out of range: ");
	p = dx_check_num(p, end, (long long)i);
	p = dx_check_put(p, end, " for length ");
	p = dx_check_num(p, end, (long long)len);
	p = dx_check_site(p, end, s);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

__attribute__((noreturn, cold)) void dx_panic_slice_at(dx_size lo, dx_size hi, dx_size len, const dx_site *s) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "slice bounds out of range: ");
	p = dx_check_num(p, end, (long long)lo);
	p = dx_check_put(p, end, "..");
	p = dx_check_num(p, end, (long long)hi);
	p = dx_check_put(p, end, " for length ");
	p = dx_check_num(p, end, (long long)len);
	p = dx_check_site(p, end, s);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

__attribute__((noreturn, cold)) void dx_panic_shift(dx_u64 n, int bits) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "shift count out of range: ");
	p = dx_check_num(p, end, (long long)n);
	p = dx_check_put(p, end, " for a ");
	p = dx_check_num(p, end, bits);
	p = dx_check_put(p, end, "-bit value");
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

/* Without allocating, as assert is @noalloc: the message goes into a
 * buffer of its own, cut at its end. */
__attribute__((noreturn, cold)) void dx_panic_assert(dx_string msg) {
	static const char head[] = "assertion failed";
	/* Process-wide, as dx_check_msg is: two assertions failing at once
	 * on two threads may mix their messages; each still panics. */
	static char buf[2048];
	const char *m = dx_str_data(msg);
	bool plain = msg.len == (dx_size)sizeof head - 1;
	for (dx_size i = 0; plain && i < msg.len; i++) {
		if (m[i] != head[i]) plain = false;
	}
	char *p = buf, *end = buf + sizeof buf - 4;
	p = dx_check_put(p, end, plain ? head : "assertion failed: ");
	for (dx_size i = 0; !plain && i < msg.len && p < end; i++) *p++ = m[i];
	if (!plain && p == end) p = dx_check_put(p, buf + sizeof buf - 1, "...");
	*p = 0;
	dx_panic_cstr(buf);
}

#ifndef DX_GENERAL_REGS_ONLY
/* A float, for a panic's message, by hand: what an integer conversion
 * could not hold. Six significant digits are enough to say which value
 * it was; NaN and the infinities by name. */
static char *dx_check_float(char *p, char *end, double v) {
	if (v != v) return dx_check_put(p, end, "NaN");
	if (v < 0) {
		if (p < end) *p++ = '-';
		v = -v;
	}
	if (v > 1.7976931348623157e308) return dx_check_put(p, end, "inf");
	int exp = 0;
	while (v >= 1e15) {
		v /= 10;
		exp++;
	}
	long long whole = (long long)v;
	p = dx_check_num(p, end, whole);
	double frac = v - (double)whole;
	if (exp == 0 && frac > 0) {
		char d[7];
		int n = 0;
		for (int i = 0; i < 6; i++) {
			frac *= 10;
			int digit = (int)frac;
			d[n++] = (char)('0' + digit);
			frac -= digit;
		}
		while (n > 0 && d[n - 1] == '0') n--;
		if (n > 0 && p < end) *p++ = '.';
		for (int i = 0; i < n && p < end; i++) *p++ = d[i];
	}
	if (exp > 0) {
		p = dx_check_put(p, end, "e+");
		p = dx_check_num(p, end, exp);
	}
	return p;
}

#endif

/* A conversion to the integer type named that could not hold the value. */
__attribute__((noreturn, cold)) void dx_panic_conv_i(const char *to, long long v, const dx_site *s) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "conversion to ");
	p = dx_check_put(p, end, to);
	p = dx_check_put(p, end, ": value out of range: ");
	p = dx_check_num(p, end, v);
	p = dx_check_site(p, end, s);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

__attribute__((noreturn, cold)) void dx_panic_conv_u(const char *to, unsigned long long v, const dx_site *s) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "conversion to ");
	p = dx_check_put(p, end, to);
	p = dx_check_put(p, end, ": value out of range: ");
	char t[24];
#if defined(DX_DIGITS16)
	int k = dx_u64_rev(t, v);
#else
	int k = 0;
	do {
		t[k++] = (char)('0' + v % 10);
		v /= 10;
	} while (v != 0 && k < (int)sizeof t);
#endif
	while (k > 0 && p < end) *p++ = t[--k];
	p = dx_check_site(p, end, s);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

#ifndef DX_GENERAL_REGS_ONLY
__attribute__((noreturn, cold)) void dx_panic_conv_f(const char *to, double v, const dx_site *s) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "conversion to ");
	p = dx_check_put(p, end, to);
	p = dx_check_put(p, end, ": value out of range: ");
	p = dx_check_float(p, end, v);
	p = dx_check_site(p, end, s);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}
#endif

/* A key a map does not hold: a string key quoted, cut at 120 bytes. */
__attribute__((noreturn, cold)) void dx_panic_key_str(dx_string k) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "key not found: \"");
	const char *d = dx_str_data(k);
	dx_size n = k.len < 120 ? k.len : 120;
	for (dx_size i = 0; i < n && p < end; i++) *p++ = d[i];
	p = dx_check_put(p, end, k.len > 120 ? "...\"" : "\"");
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

__attribute__((noreturn, cold)) void dx_panic_key_int(long long k) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "key not found: ");
	p = dx_check_num(p, end, k);
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

/* An unsigned key, which dx_panic_key_int would print negative above 2^63-1. */
__attribute__((noreturn, cold)) void dx_panic_key_uint(unsigned long long k) {
	char *p = dx_check_msg, *end = dx_check_msg + sizeof dx_check_msg - 1;
	p = dx_check_put(p, end, "key not found: ");
	char t[24];
#if defined(DX_DIGITS16)
	int n = dx_u64_rev(t, k);
#else
	int n = 0;
	do {
		t[n++] = (char)('0' + k % 10);
		k /= 10;
	} while (k != 0 && n < (int)sizeof t);
#endif
	while (n > 0 && p < end) *p++ = t[--n];
	*p = 0;
	dx_panic_cstr(dx_check_msg);
}

/* ------------------------------------------------------------------ */
/* ffi.Handle's table (std/ffi/handle.dx, #2074)                       */
/*                                                                     */
/* A handle's number to its type key and the record ffi.into_raw made. */
/* The runtime's, so one for the process, as C's user_data is: every   */
/* unit of a REPL session reaches the same table, where a package's    */
/* own value would be each input's copy. Linear probing on the number, */
/* deleted by shifting back; a lock of its own, held for a probe and   */
/* never across a call out. Only a program that uses ffi.Handle refers */
/* to these, and a build that drops unused sections keeps none.        */

typedef struct dx_ffi_slot {
	uint64_t id; /* 0: empty */
	uint64_t key;
	dx_size raw;
} dx_ffi_slot;

static dx_ffi_slot *dx_ffi_tab;
static uint64_t dx_ffi_cap, dx_ffi_len;
static int dx_ffi_lock;

/* Where an int is not lock-free (Cortex-M0) there are no tasks. */
#if __GCC_ATOMIC_INT_LOCK_FREE == 2
static void dx_ffi_take_lock(void) {
	while (__atomic_exchange_n(&dx_ffi_lock, 1, __ATOMIC_ACQUIRE) != 0) {
		while (__atomic_load_n(&dx_ffi_lock, __ATOMIC_RELAXED) != 0) {
		}
	}
}
static void dx_ffi_give_lock(void) { __atomic_store_n(&dx_ffi_lock, 0, __ATOMIC_RELEASE); }
#else
static void dx_ffi_take_lock(void) { dx_ffi_lock = 1; }
static void dx_ffi_give_lock(void) { dx_ffi_lock = 0; }
#endif

static uint64_t dx_ffi_home(uint64_t id, uint64_t cap) {
	id *= UINT64_C(0x9e3779b97f4a7c15);
	return (id ^ (id >> 29)) & (cap - 1);
}

/* The slot of id in tab, of cap slots, or the empty one where it would
 * go. */
static uint64_t dx_ffi_find_in(const dx_ffi_slot *tab, uint64_t cap, uint64_t id) {
	uint64_t i = dx_ffi_home(id, cap);
	while (tab[i].id != 0 && tab[i].id != id) i = (i + 1) & (cap - 1);
	return i;
}

static uint64_t dx_ffi_find(uint64_t id) { return dx_ffi_find_in(dx_ffi_tab, dx_ffi_cap, id); }

/* A number no earlier call gave in this process, never 0: std's
 * identities, a handle's or a tape's (std/internal/ids, #2075). The
 * runtime's, so one counter for every unit of a REPL session. */
static uint64_t dx_ids_last;

uint64_t dx_next_id(void) {
#if __GCC_ATOMIC_LLONG_LOCK_FREE == 2
	return __atomic_add_fetch(&dx_ids_last, 1, __ATOMIC_RELAXED);
#else
	/* No hosted target takes this path: 64-bit atomics are lock-free
	 * (__GCC_ATOMIC_LLONG_LOCK_FREE == 2) on every system target.target
	 * knows, i686 and armv7-a with their -march included, and on
	 * wasi/wasm32; only none/ARCH targets without them come here
	 * (Cortex-M0, rv32 without A), which run no tasks on threads. A
	 * hosted one added later would still be safe: the table's lock, an
	 * int's, guards the counter (gpu's review). */
	dx_ffi_take_lock();
	uint64_t id = ++dx_ids_last;
	dx_ffi_give_lock();
	return id;
#endif
}

void dx_ffi_handle_put(uint64_t id, uint64_t key, dx_size raw) {
	dx_ffi_take_lock();
	if ((dx_ffi_len + 1) * 4 > dx_ffi_cap * 3) {
		/* The larger table is made and filled first, and only then
		 * takes the old one's place: a calloc that fails is refused
		 * with the table as it was, every live handle still found
		 * (#2102's audit, gpu's out-of-memory list). */
		uint64_t cap = dx_ffi_cap == 0 ? 16 : dx_ffi_cap * 2;
		dx_ffi_slot *tab = calloc(cap, sizeof *tab);
		if (tab == NULL) {
			dx_ffi_give_lock();
			dx_panic_cstr("out of memory");
		}
		for (uint64_t i = 0; i < dx_ffi_cap; i++) {
			if (dx_ffi_tab[i].id != 0) tab[dx_ffi_find_in(tab, cap, dx_ffi_tab[i].id)] = dx_ffi_tab[i];
		}
		free(dx_ffi_tab);
		dx_ffi_tab = tab;
		dx_ffi_cap = cap;
	}
	uint64_t i = dx_ffi_find(id);
	if (dx_ffi_tab[i].id == 0) dx_ffi_len++;
	dx_ffi_tab[i] = (dx_ffi_slot){ id, key, raw };
	dx_ffi_give_lock();
}

/* The entry of id, removed when take: false when there is none. */
static bool dx_ffi_lookup(uint64_t id, uint64_t *key, dx_size *raw, bool take) {
	dx_ffi_take_lock();
	if (dx_ffi_cap == 0 || id == 0) {
		dx_ffi_give_lock();
		return false;
	}
	uint64_t i = dx_ffi_find(id);
	if (dx_ffi_tab[i].id == 0) {
		dx_ffi_give_lock();
		return false;
	}
	*key = dx_ffi_tab[i].key;
	*raw = dx_ffi_tab[i].raw;
	if (take) {
		/* Back-shift: each later entry of the run moves into the hole
		 * unless its home lies cyclically in (hole, its slot]. */
		uint64_t hole = i, j = i;
		for (;;) {
			j = (j + 1) & (dx_ffi_cap - 1);
			if (dx_ffi_tab[j].id == 0) break;
			uint64_t h = dx_ffi_home(dx_ffi_tab[j].id, dx_ffi_cap);
			if (((j - h) & (dx_ffi_cap - 1)) >= ((j - hole) & (dx_ffi_cap - 1))) {
				dx_ffi_tab[hole] = dx_ffi_tab[j];
				hole = j;
			}
		}
		dx_ffi_tab[hole].id = 0;
		dx_ffi_len--;
	}
	dx_ffi_give_lock();
	return true;
}

bool dx_ffi_handle_get(uint64_t id, uint64_t *key, dx_size *raw) { return dx_ffi_lookup(id, key, raw, false); }
bool dx_ffi_handle_take(uint64_t id, uint64_t *key, dx_size *raw) { return dx_ffi_lookup(id, key, raw, true); }
