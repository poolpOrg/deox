/* deoxlang runtime, version 0.
 *
 * Reference counting with a per-object shared flag: an object is counted
 * without atomics until it first crosses a task boundary (SPEC §6.3).
 * Tasks are OS threads in this version; the M:N scheduler comes later.
 */
#ifndef DX_H
#define DX_H

#ifndef _GNU_SOURCE
#define _GNU_SOURCE /* pthread_getattr_np */
#endif

#include <ctype.h>
#include <math.h>
#include <errno.h>
#include <fcntl.h>
#include <signal.h>
#if !defined(_WIN32)
#include <spawn.h>
#include <sys/wait.h>
#endif
#include <dirent.h>
#include <pthread.h>
#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <sys/stat.h>
#include <unistd.h>

/* Windows (mingw-w64): the C library has no signals but the console's
 * interrupt, so the ones os.Signal names get numbers here (Linux's;
 * only Interrupt and Terminate ever arrive), and it has no words for
 * the error codes of sockets, so the runtime describes those itself. */
#if defined(_WIN32)
#ifndef SIGHUP
#define SIGHUP 1
#endif
#ifndef SIGKILL
#define SIGKILL 9
#endif
#ifndef SIGUSR1
#define SIGUSR1 10
#endif
#ifndef SIGUSR2
#define SIGUSR2 12
#endif
const char *dx_rt_strerror(int code);
#else
#define dx_rt_strerror strerror
#endif

/* The compiler and this runtime assume a 64-bit little-endian target:
 * size is 64 bits, a pointer fits a uint64, and integers are stored and
 * read (hashing, the byte-order builtins, the ELF reader) low byte
 * first. A C compiler for anything else stops here. */
_Static_assert(sizeof(void *) == 8 && sizeof(size_t) == 8, "deoxlang needs a 64-bit target");
#if defined(__BYTE_ORDER__) && defined(__ORDER_LITTLE_ENDIAN__)
_Static_assert(__BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "deoxlang needs a little-endian target");
#endif

typedef int64_t dx_int;
typedef uint64_t dx_uint;
typedef size_t dx_size;
typedef int64_t dx_offset;
typedef float dx_f32;
typedef double dx_f64;
typedef bool dx_bool;
typedef uint32_t dx_rune;
typedef int8_t dx_i8;
typedef int16_t dx_i16;
typedef int32_t dx_i32;
typedef int64_t dx_i64;
typedef __int128 dx_i128;
typedef uint8_t dx_u8;
typedef uint16_t dx_u16;
typedef uint32_t dx_u32;
typedef uint64_t dx_u64;
typedef unsigned __int128 dx_u128;
typedef struct { char _; } dx_unit;

#define DX_UNUSED(x) (void)(x)

/* Memory profiling (SPEC §10). Every allocation and release of the
 * runtime and of generated code goes through these, so a profile sees
 * them all; with profiling off each costs one predictable branch on
 * dx_memprof_on. The names malloc and free below this point mean these. */
extern int dx_memprof_on;
void dx_memprof_alloc(void *p, size_t n);
void dx_memprof_free(void *p);
static inline void *dx_malloc(size_t n) {
	void *p = malloc(n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, n);
	return p;
}
static inline void *dx_calloc(size_t count, size_t n) {
	void *p = calloc(count, n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, count * n);
	return p;
}
static inline void *dx_realloc(void *old, size_t n) {
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_free(old);
	void *p = realloc(old, n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, n);
	return p;
}
static inline void dx_free(void *p) {
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_free(p);
	free(p);
}
#define malloc(n) dx_malloc(n)
#define calloc(count, n) dx_calloc(count, n)
#define realloc(p, n) dx_realloc(p, n)
#define free(p) dx_free(p)
/* The same for code that is not C: the LLVM backend's IR. */
void *dx_malloc_ext(size_t n);
void dx_free_ext(void *p);

/* CPU profile, heap profile and task dump on request (std/runtime).
 * Each returns 0 or an errno. */
int dx_prof_cpu_start(const char *path, size_t len);
int dx_prof_cpu_stop(void);
int dx_prof_heap_write(const char *path, size_t len);
void dx_dump_tasks(void);

/* Binds a declaration to a C symbol under another name. */
#if defined(__APPLE__)
#define DX_ASM_NAME(sym) __asm__("_" #sym)
#else
#define DX_ASM_NAME(sym) __asm__(#sym)
#endif

/* ------------------------------------------------------------------ */
/* Counted object header                                               */

enum {
	DX_SHARED = 1u,   /* counts are atomic: the object crossed a task */
	DX_IMMORTAL = 2u, /* a literal: never counted */
	DX_BUFFERED = 4u, /* in a task's cycle-root buffer */
	DX_DEAD = 8u,     /* strong count hit zero; memory kept for weak handles */
	DX_GRAY = 16u,    /* trial deletion colours */
	DX_WHITE = 32u,
	DX_LENT = 64u     /* the box of an interface value that borrows a plain value: in
	                   * the lender's frame, never counted, never dropped (SPEC 3.1) */
};

typedef struct dx_hdr {
	int64_t count;
	uint16_t flags;
	uint16_t xl;   /* exclusivity: live borrows through ref mut handles, or DX_XL_EXCL */
	uint32_t weak; /* number of weak handles */
} dx_hdr;

static inline void dx_hdr_init(dx_hdr *h) { h->count = 1; h->flags = 0; h->xl = 0; h->weak = 0; }

/* The dynamic exclusivity flag of SPEC §2.9: an object reached through
 * ref mut handles may be borrowed through one handle while another
 * modifies it, which no static check sees. A borrow through a handle
 * counts itself in xl for its lifetime; a modification through a handle
 * needs xl to be zero and, for the duration of an inout method call,
 * holds DX_XL_EXCL so that a borrow taken meanwhile traps. Objects a
 * ref mut can reach never cross tasks, so none of this is atomic. */
#define DX_XL_EXCL 0x8000u
__attribute__((noreturn)) void dx_xl_panic(void);
static inline void dx_xl_borrow(dx_hdr *h) {
	if (__builtin_expect(h->xl & DX_XL_EXCL, 0) || h->xl == DX_XL_EXCL - 1) dx_xl_panic();
	h->xl++;
}
static inline void dx_xl_release(dx_hdr *h) { h->xl--; }
static inline void dx_xl_begin(dx_hdr *h) {
	if (__builtin_expect(h->xl != 0, 0)) dx_xl_panic();
	h->xl = DX_XL_EXCL;
}
static inline void dx_xl_end(dx_hdr *h) { h->xl = 0; }
/* A change made through a handle may find n borrows in its box: those
 * the compiler has proven disjoint from it, taken through the same
 * handle place (SPEC 2.9). Any other count is a borrow through another
 * handle, or an exclusive hold. */
static inline void dx_xl_check_n(dx_hdr *h, unsigned n) {
	if (__builtin_expect(h->xl != n, 0)) dx_xl_panic();
}
static inline void dx_xl_begin_n(dx_hdr *h, unsigned n) {
	if (__builtin_expect(h->xl != n, 0)) dx_xl_panic();
	h->xl = DX_XL_EXCL;
}
static inline void dx_xl_end_n(dx_hdr *h, unsigned n) { h->xl = n; }
static inline void dx_xl_check(dx_hdr *h) {
	if (__builtin_expect(h->xl != 0, 0)) dx_xl_panic();
}

static inline void dx_inc(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return;
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		__atomic_fetch_add(&h->count, 1, __ATOMIC_RELAXED);
	else
		h->count++;
}

/* dx_dec returns true when the last reference went away. */
static inline bool dx_dec(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return false;
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		return __atomic_fetch_sub(&h->count, 1, __ATOMIC_ACQ_REL) == 1;
	return --h->count == 0;
}

/* dx_iface_copy is the box of a copy of an interface value. One that owns
 * its box shares it; one that borrows a plain value has nothing to share,
 * since the value is its lender's, so the copy gets a box of its own over
 * a copy of the value. clone is the method table's, NULL for a type that
 * cannot be copied. */
__attribute__((noreturn)) void dx_panic_cstr(const char *msg);
static inline dx_hdr *dx_iface_copy(dx_hdr *h, dx_hdr *(*clone)(dx_hdr *)) {
	if (__builtin_expect(h->flags & DX_LENT, 0)) {
		if (clone == NULL)
			dx_panic_cstr("copy of an interface value that borrows a value whose type cannot be copied: a function that keeps the value takes it by own");
		return clone(h);
	}
	if (h->flags & DX_IMMORTAL) return h;
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		__atomic_fetch_add(&h->count, 1, __ATOMIC_RELAXED);
	else
		h->count++;
	return h;
}

static inline void dx_share(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return;
	/* Setting the flag is a plain store: the object is still owned by one
	 * task at this point, and the crossing itself synchronises. */
	h->flags |= DX_SHARED;
}

/* ------------------------------------------------------------------ */
/* Boxes: ref T, weak T, and the cycle collector (SPEC §2.4)            */

/* A box whose type can take part in a reference cycle carries a
 * descriptor right after its header; the collector finds children and
 * frees values through it. */
typedef struct dx_box_desc {
	void (*drop)(dx_hdr *);         /* the value's full drop */
	void (*drop_shallow)(dx_hdr *); /* everything but candidate children */
	void (*trace)(dx_hdr *, void (*visit)(dx_hdr *, void *), void *ctx);
} dx_box_desc;

typedef struct dx_cbox {
	dx_hdr hdr;
	const dx_box_desc *desc;
} dx_cbox;

extern dx_size dx_live_boxes; /* boxes allocated and not yet dead */

static inline void dx_box_alloc_note(void) { __atomic_fetch_add(&dx_live_boxes, 1, __ATOMIC_RELAXED); }
/* Called once the strong count of a box has hit zero and its value has
 * been dropped: frees the memory, or keeps it for weak handles. */
void dx_box_dead(dx_hdr *h);
/* Release a strong reference to a box that cannot be in a cycle. Returns
 * true when the caller must drop the value and then call dx_box_dead. */
static inline bool dx_box_dec(dx_hdr *h) { return dx_dec(h); }
/* Release a strong reference to a cycle-candidate box. */
void dx_cbox_release(dx_hdr *h);
void dx_weak_inc(dx_hdr *h);
void dx_weak_drop(dx_hdr *h);
bool dx_weak_upgrade(dx_hdr *h); /* true and one more strong reference, or false */
void dx_collect_cycles(void);

/* ------------------------------------------------------------------ */
/* Panics and checks (SPEC §7.6)                                       */
/*                                                                     */
/* A panic prints its message, runs the cleanup handler of every frame  */
/* of the current task from the innermost outward (destructors and      */
/* defers, exactly what a normal exit would run), then aborts. Frames   */
/* register their handler on a per-task stack; a frame that owns        */
/* nothing registers nothing.                                           */

typedef struct dx_pad {
	void (*fn)(void *frame);
	void *frame;
	struct dx_pad *prev;
} dx_pad;

void dx_pad_push(dx_pad *p);
void dx_pad_pop(void);

struct dx_string;
__attribute__((noreturn)) void dx_panic_cstr(const char *msg);
__attribute__((noreturn)) void dx_panic(struct dx_string msg);

static inline void dx_bounds(dx_size i, dx_size len) {
	if (__builtin_expect(i >= len, 0)) dx_panic_cstr("index out of range");
}

static inline void dx_slice_bounds(dx_size lo, dx_size hi, dx_size len) {
	if (__builtin_expect(lo > hi || hi > len, 0)) dx_panic_cstr("slice bounds out of range");
}

#define DX_ARITH(T, NAME, OP, BUILTIN)                                              \
	static inline T NAME(T a, T b) {                                                \
		T r;                                                                        \
		if (__builtin_expect(BUILTIN(a, b, &r), 0)) dx_panic_cstr("integer overflow in " #OP); \
		return r;                                                                   \
	}
/* U is the unsigned type of T's width: a left shift is done there, so
 * that no bit shifted out of a signed value is undefined. */
#define DX_INT_OPS(T, S, U)                                         \
	DX_ARITH(T, dx_add_##S, +, __builtin_add_overflow)              \
	DX_ARITH(T, dx_sub_##S, -, __builtin_sub_overflow)              \
	static inline T dx_div_##S(T a, T b) {                          \
		if (__builtin_expect(b == 0, 0)) dx_panic_cstr("division by zero"); \
		if ((T)-1 < (T)0 && a == (T)((U)1 << (sizeof(T) * 8 - 1)) && b == (T)-1) \
			dx_panic_cstr("integer overflow in /");                 \
		return a / b;                                               \
	}                                                               \
	static inline T dx_rem_##S(T a, T b) {                          \
		if (__builtin_expect(b == 0, 0)) dx_panic_cstr("division by zero"); \
		if ((T)-1 < (T)0 && a == (T)((U)1 << (sizeof(T) * 8 - 1)) && b == (T)-1) return 0; \
		return a % b;                                               \
	}                                                               \
	static inline T dx_shl_##S(T a, dx_uint n) {                    \
		if (__builtin_expect(n >= sizeof(T) * 8, 0)) dx_panic_cstr("shift count out of range"); \
		return (T)((U)a << n);                                      \
	}                                                               \
	static inline T dx_shr_##S(T a, dx_uint n) {                    \
		if (__builtin_expect(n >= sizeof(T) * 8, 0)) dx_panic_cstr("shift count out of range"); \
		return a >> n;                                              \
	}

#define DX_INT_MUL(T, S) DX_ARITH(T, dx_mul_##S, *, __builtin_mul_overflow)
#define DX_INT(T, S, U) DX_INT_OPS(T, S, U) DX_INT_MUL(T, S)

DX_INT(dx_int, int, dx_u64)
DX_INT(dx_uint, uint, dx_u64)
DX_INT(dx_size, size, dx_u64)
DX_INT(dx_offset, offset, dx_u64)
DX_INT(dx_i8, i8, dx_u8)
DX_INT(dx_i16, i16, dx_u16)
DX_INT(dx_i32, i32, dx_u32)
DX_INT(dx_i64, i64, dx_u64)
DX_INT(dx_u8, u8, dx_u8)
DX_INT(dx_u16, u16, dx_u16)
DX_INT(dx_u32, u32, dx_u32)
DX_INT(dx_u64, u64, dx_u64)
DX_INT(dx_u128, u128, dx_u128)
DX_INT_OPS(dx_i128, i128, dx_u128)

/* The product of two i128 and whether it left the type's range. Not
 * __builtin_mul_overflow: for a signed 128-bit multiply clang calls
 * __muloti4 on arm64, which libgcc does not have. The magnitudes are
 * multiplied unsigned, which every compiler does in line, and the
 * product compared with the bound its sign allows. */
static inline bool dx_mul_overflow_i128(dx_i128 a, dx_i128 b, dx_i128 *r) {
	dx_u128 ua = a < 0 ? (dx_u128)0 - (dx_u128)a : (dx_u128)a;
	dx_u128 ub = b < 0 ? (dx_u128)0 - (dx_u128)b : (dx_u128)b;
	dx_u128 p;
	bool over = __builtin_mul_overflow(ua, ub, &p);
	*r = (dx_i128)((dx_u128)a * (dx_u128)b);
	return over || p > ((dx_u128)1 << 127) - ((a < 0) == (b < 0));
}
static inline dx_i128 dx_mul_i128(dx_i128 a, dx_i128 b) {
	dx_i128 r;
	if (__builtin_expect(dx_mul_overflow_i128(a, b, &r), 0)) dx_panic_cstr("integer overflow in *");
	return r;
}

static inline dx_int dx_neg_int(dx_int a) {
	if (__builtin_expect(a == INT64_MIN, 0)) dx_panic_cstr("integer overflow in negation");
	return -a;
}

/* Narrowing conversions trap when the value does not fit (SPEC §4.4). */
#define DX_CONV(FROM, TO, NAME)                                           \
	static inline TO NAME(FROM v) {                                       \
		TO r = (TO)v;                                                     \
		if (__builtin_expect((FROM)r != v || ((r < 0) != (v < 0)), 0))    \
			dx_panic_cstr("value does not fit in conversion");            \
		return r;                                                         \
	}

/* ------------------------------------------------------------------ */
/* Strings: a counted immutable buffer and a (buffer, offset, length)    */
/* handle. Substrings share the buffer (SPEC §5.2).                      */

typedef struct dx_strbuf {
	dx_hdr hdr;
	dx_size len;
	char data[];
} dx_strbuf;

typedef struct dx_string {
	dx_strbuf *buf;
	dx_size off;
	dx_size len;
} dx_string;

dx_string dx_str_from(const char *data, dx_size len);
static inline dx_string dx_str_lit(dx_strbuf *lit) {
	return (dx_string){lit, 0, lit->len};
}
static inline const char *dx_str_data(dx_string s) { return s.buf->data + s.off; }
/* A copy of the handle, as s.copy() in the language: the count goes up
 * and the buffer is shared. No bytes are copied here or in dx_str_slice,
 * so a field, a piece of a split and a bytes view cost no allocation. */
static inline dx_string dx_str_copy(dx_string s) { dx_inc(&s.buf->hdr); return s; }
/* A literal's buffer is static and immortal, so dx_dec never says to
 * free it; gcc cannot see that and warns at every drop of one. */
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Wfree-nonheap-object"
#endif
static inline void dx_str_drop(dx_string s) {
	if (dx_dec(&s.buf->hdr)) free(s.buf);
}
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic pop
#endif
static inline void dx_str_share(dx_string s) { dx_share(&s.buf->hdr); }
static inline dx_string dx_str_slice(dx_string s, dx_size lo, dx_size hi) {
	dx_slice_bounds(lo, hi, s.len);
	return (dx_string){s.buf, s.off + lo, hi - lo};
}
static inline dx_u8 dx_str_at(dx_string s, dx_size i) {
	dx_bounds(i, s.len);
	return (dx_u8)s.buf->data[s.off + i];
}
dx_string dx_str_concat(dx_string a, dx_string b);
/* Byte offset of sub in s, or -1. */
/* Sixteen bytes at a time: NEON on arm64, SSE2 on x86-64 (both are
 * baseline), a scalar loop elsewhere. dx_vec_eq_mask returns a bit per
 * lane where the block equals the byte: on x86 one bit per lane, on
 * arm64 four bits per lane (a narrowing shift of the comparison), which
 * DX_VEC_LANE_SHIFT accounts for. */
#if defined(__aarch64__)
#include <arm_neon.h>
#define DX_VEC 1
#define DX_VEC_LANE_SHIFT 2
#define DX_VEC_LANE_BITS 0xFull
typedef uint8x16_t dx_vec;
static inline dx_vec dx_vec_load(const unsigned char *p) { return vld1q_u8(p); }
static inline dx_vec dx_vec_splat(unsigned char c) { return vdupq_n_u8(c); }
static inline uint64_t dx_vec_mask(dx_vec eq) {
	return vget_lane_u64(vreinterpret_u64_u8(vshrn_n_u16(vreinterpretq_u16_u8(eq), 4)), 0);
}
static inline uint64_t dx_vec_eq_mask(dx_vec a, dx_vec b) { return dx_vec_mask(vceqq_u8(a, b)); }
static inline uint64_t dx_vec_eq2_mask(dx_vec a, dx_vec ca, dx_vec b, dx_vec cb) {
	return dx_vec_mask(vandq_u8(vceqq_u8(a, ca), vceqq_u8(b, cb)));
}
/* Lanes in [lo, hi] get bit 0x20 flipped: ASCII case mapping. */
static inline void dx_vec_case(const unsigned char *src, unsigned char *dst, unsigned char lo, unsigned char hi) {
	dx_vec v = vld1q_u8(src);
	dx_vec in = vandq_u8(vcgeq_u8(v, vdupq_n_u8(lo)), vcleq_u8(v, vdupq_n_u8(hi)));
	vst1q_u8(dst, veorq_u8(v, vandq_u8(in, vdupq_n_u8(0x20))));
}
#elif defined(__x86_64__)
#include <emmintrin.h>
#define DX_VEC 1
#define DX_VEC_LANE_SHIFT 0
#define DX_VEC_LANE_BITS 0x1ull
typedef __m128i dx_vec;
static inline dx_vec dx_vec_load(const unsigned char *p) { return _mm_loadu_si128((const __m128i *)p); }
static inline dx_vec dx_vec_splat(unsigned char c) { return _mm_set1_epi8((char)c); }
static inline uint64_t dx_vec_eq_mask(dx_vec a, dx_vec b) { return (uint64_t)(unsigned)_mm_movemask_epi8(_mm_cmpeq_epi8(a, b)); }
static inline uint64_t dx_vec_eq2_mask(dx_vec a, dx_vec ca, dx_vec b, dx_vec cb) {
	return (uint64_t)(unsigned)_mm_movemask_epi8(_mm_and_si128(_mm_cmpeq_epi8(a, ca), _mm_cmpeq_epi8(b, cb)));
}
static inline void dx_vec_case(const unsigned char *src, unsigned char *dst, unsigned char lo, unsigned char hi) {
	__m128i v = _mm_loadu_si128((const __m128i *)src);
	/* No unsigned compare in SSE2: shift the range to the signed bottom. */
	__m128i off = _mm_set1_epi8((char)0x80);
	__m128i ge = _mm_cmpgt_epi8(_mm_xor_si128(v, off), _mm_set1_epi8((char)((lo - 1) ^ 0x80)));
	__m128i le = _mm_cmplt_epi8(_mm_xor_si128(v, off), _mm_set1_epi8((char)((hi + 1) ^ 0x80)));
	__m128i in = _mm_and_si128(ge, le);
	_mm_storeu_si128((__m128i *)dst, _mm_xor_si128(v, _mm_and_si128(in, _mm_set1_epi8(0x20))));
}
#else
#define DX_VEC 0
#endif

/* How common a byte is in text, 0 for the rarest: the search picks the
 * two rarest bytes of the needle to test first, so a needle like
 * ";1999999;" is filtered on its digits rather than on the ';' that
 * recurs every few bytes. Letters by English frequency, digits and
 * punctuation lower, controls and non-ASCII lowest. */
static const unsigned char dx_byte_rank[256] = {
	[' '] = 255, ['e'] = 250, ['t'] = 245, ['a'] = 240, ['o'] = 235, ['i'] = 230, ['n'] = 225,
	['s'] = 220, ['r'] = 215, ['h'] = 210, ['l'] = 205, ['d'] = 200, ['c'] = 195, ['u'] = 190,
	['m'] = 185, ['f'] = 180, ['p'] = 175, ['g'] = 170, ['w'] = 165, ['y'] = 160, ['b'] = 155,
	['v'] = 150, ['k'] = 145, ['x'] = 120, ['j'] = 115, ['q'] = 110, ['z'] = 105,
	['E'] = 140, ['T'] = 138, ['A'] = 136, ['O'] = 134, ['I'] = 132, ['N'] = 130, ['S'] = 128,
	['R'] = 126, ['H'] = 124, ['L'] = 122, ['D'] = 118, ['C'] = 116, ['U'] = 114, ['M'] = 112,
	['F'] = 108, ['P'] = 106, ['G'] = 104, ['W'] = 102, ['Y'] = 100, ['B'] = 98, ['V'] = 96,
	['K'] = 94, ['X'] = 80, ['J'] = 78, ['Q'] = 76, ['Z'] = 74,
	['0'] = 92, ['1'] = 92, ['2'] = 90, ['3'] = 88, ['4'] = 88, ['5'] = 88, ['6'] = 86, ['7'] = 86, ['8'] = 86, ['9'] = 86,
	['\n'] = 90, ['.'] = 84, [','] = 82, ['-'] = 70, ['_'] = 68, ['/'] = 66, [':'] = 64, [';'] = 62,
	['\''] = 60, ['"'] = 58, ['('] = 56, [')'] = 56, ['='] = 54, ['<'] = 52, ['>'] = 52, ['*'] = 50,
	['+'] = 48, ['#'] = 46, ['!'] = 44, ['?'] = 42, ['['] = 40, [']'] = 40, ['{'] = 38, ['}'] = 38,
	['&'] = 36, ['%'] = 34, ['$'] = 32, ['@'] = 30, ['|'] = 28, ['\\'] = 26, ['^'] = 24, ['~'] = 22,
	['`'] = 20, ['\t'] = 72, ['\r'] = 30,
};

/* The first occurrence of sub in s, or -1. Blocks of sixteen haystack
 * positions are tested at once for the needle's two rarest bytes; only
 * positions where both match are compared in full. The tail, and every
 * target without vectors, uses Horspool. */
static inline dx_offset dx_str_index(dx_string s, dx_string sub) {
	if (sub.len == 0) return 0;
	if (sub.len > s.len) return -1;
	const unsigned char *d = (const unsigned char *)dx_str_data(s), *p = (const unsigned char *)dx_str_data(sub);
	dx_size n = s.len, m = sub.len, last = m - 1;
	if (m == 1) {
		const void *at = memchr(d, p[0], n);
		return at == NULL ? -1 : (dx_offset)((const unsigned char *)at - d);
	}
	dx_size i = 0;
#if DX_VEC
	/* The two rarest positions of the needle, p1 before p2. */
	dx_size p1 = 0, p2 = last;
	for (dx_size k = 0; k < m; k++) {
		if (dx_byte_rank[p[k]] < dx_byte_rank[p[p1]]) p1 = k;
	}
	p2 = p1 == 0 ? 1 : 0;
	for (dx_size k = 0; k < m; k++) {
		if (k != p1 && dx_byte_rank[p[k]] < dx_byte_rank[p[p2]]) p2 = k;
	}
	if (p2 < p1) { dx_size t = p1; p1 = p2; p2 = t; }
	dx_vec c1 = dx_vec_splat(p[p1]), c2 = dx_vec_splat(p[p2]);
	while (i + p2 + 16 <= n && i + m <= n) {
		uint64_t mask = dx_vec_eq2_mask(dx_vec_load(d + i + p1), c1, dx_vec_load(d + i + p2), c2);
		while (mask != 0) {
			dx_size lane = (dx_size)(__builtin_ctzll(mask) >> DX_VEC_LANE_SHIFT);
			if (i + lane + m <= n && memcmp(d + i + lane, p, m) == 0) return (dx_offset)(i + lane);
			mask &= ~(DX_VEC_LANE_BITS << (lane << DX_VEC_LANE_SHIFT));
		}
		i += 16;
	}
#endif
	dx_size shift[256];
	for (int k = 0; k < 256; k++) shift[k] = m;
	for (dx_size k = 0; k + 1 < m; k++) shift[p[k]] = m - 1 - k;
	while (i + m <= n) {
		if (d[i + last] == p[last] && memcmp(d + i, p, last) == 0) return (dx_offset)i;
		i += shift[d[i + last]];
	}
	return -1;
}

/* The keys of a table are mostly short, and a call to memcmp costs a
 * compare of five bytes more than the compare does: up to 16 bytes are
 * compared in place, a word at a time. */
static inline bool dx_str_eq(dx_string a, dx_string b) {
	if (a.len != b.len) return false;
	const char *p = dx_str_data(a), *q = dx_str_data(b);
	if (a.len > 16) return memcmp(p, q, a.len) == 0;
	dx_size i = 0;
	for (; i + 8 <= a.len; i += 8) {
		uint64_t x, y;
		memcpy(&x, p + i, 8);
		memcpy(&y, q + i, 8);
		if (x != y) return false;
	}
	for (; i < a.len; i++) {
		if (p[i] != q[i]) return false;
	}
	return true;
}
int dx_str_cmp(dx_string a, dx_string b);

/* ------------------------------------------------------------------ */
/* strbuf: an owned, growable builder                                  */

typedef struct dx_sb {
	char *data;
	dx_size len;
	dx_size cap;
} dx_sb;

static inline dx_sb dx_sb_new(void) { return (dx_sb){NULL, 0, 0}; }
void dx_sb_reserve(dx_sb *sb, dx_size extra);
void dx_sb_push_bytes(dx_sb *sb, const char *data, dx_size len);
/* One byte, inline: code that builds its output a byte at a time (the
 * ciphers, the hashes' digests) otherwise pays a call and a memcpy each. */
static inline void dx_sb_push_byte(dx_sb *sb, char c) {
	if (__builtin_expect(sb->len == sb->cap, 0)) dx_sb_reserve(sb, 1);
	sb->data[sb->len++] = c;
}
/* A short string is copied as thirty-two bytes whatever its length,
 * when there is room for them and the string's own buffer holds that
 * many from where it starts: the loads stay inside the buffer the
 * string shares, the stores inside the builder's capacity. A literal
 * is an object whose size the C compiler knows: one too small for
 * the wide load is ruled out when the program is compiled
 * (__builtin_object_size), so that the load is not even generated
 * for it; gcc warns about that load before it drops it. */
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic push
#pragma GCC diagnostic ignored "-Warray-bounds"
#pragma GCC diagnostic ignored "-Wstringop-overread"
#endif
static inline void dx_sb_push_str(dx_sb *sb, dx_string s) {
	const char *p = s.buf->data + s.off;
	if (__builtin_object_size(p, 0) >= 32 && s.len <= 32 && sb->cap - sb->len >= 32 && s.buf->len >= s.off && s.buf->len - s.off >= 32) {
		char *d = sb->data + sb->len;
		memcpy(d, p, 16);
		memcpy(d + 16, p + 16, 16);
		sb->len += s.len;
		return;
	}
	dx_sb_push_bytes(sb, p, s.len);
}
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic pop
#endif
static inline void dx_sb_push_cstr(dx_sb *sb, const char *s) { dx_sb_push_bytes(sb, s, strlen(s)); }
void dx_sb_push_int(dx_sb *sb, dx_int v);
void dx_sb_push_u128(dx_sb *sb, dx_u128 v);
void dx_sb_push_i128(dx_sb *sb, dx_i128 v);
void dx_sb_push_uint(dx_sb *sb, dx_uint v);
void dx_sb_push_f64(dx_sb *sb, dx_f64 v);
void dx_sb_push_bool(dx_sb *sb, dx_bool v);
void dx_sb_push_rune(dx_sb *sb, dx_rune r);
/* Formatted pushes for f-string specs: [0|-][width][.prec][d|x|X|o|b|f|e|g].
 * The spec is passed without its leading colon. */
void dx_sb_push_fmt_int(dx_sb *sb, dx_int v, const char *spec, dx_size speclen);
void dx_sb_push_fmt_uint(dx_sb *sb, dx_uint v, const char *spec, dx_size speclen);
void dx_sb_push_fmt_f64(dx_sb *sb, dx_f64 v, const char *spec, dx_size speclen);
void dx_sb_push_fmt_str(dx_sb *sb, dx_string v, const char *spec, dx_size speclen);
dx_string dx_sb_into_string(dx_sb *sb);
/* ASCII case mapping of s into a new string, sixteen bytes at a time;
 * false when s is not all ASCII. */
bool dx_str_case_ascii(dx_string s, bool upper, dx_string *out);
/* A builder's bytes lie where a string's do, behind the header of an
 * dx_strbuf: dx_sb_into_string hands the block over instead of copying
 * it. data is NULL until the first byte is pushed. */
#define DX_SB_HDR offsetof(dx_strbuf, data)
static inline void dx_sb_drop(dx_sb *sb) { if (sb->data) free(sb->data - DX_SB_HDR); }
dx_sb dx_sb_copy(const dx_sb *sb);

/* n bytes at `at` of something len long, checked once. */
static inline void dx_span_bounds(dx_size at, dx_size n, dx_size len) {
	if (__builtin_expect(at > len || n > len - at, 0)) dx_panic_cstr("index out of range");
}

/* Fixed-width integers at any address, in either byte order: one
 * unaligned load or store, which is what the memcpy compiles to. */
#if defined(__BYTE_ORDER__) && __BYTE_ORDER__ == __ORDER_BIG_ENDIAN__
#define DX_LE16(v) __builtin_bswap16(v)
#define DX_LE32(v) __builtin_bswap32(v)
#define DX_LE64(v) __builtin_bswap64(v)
#define DX_BE16(v) (v)
#define DX_BE32(v) (v)
#define DX_BE64(v) (v)
#else
#define DX_LE16(v) (v)
#define DX_LE32(v) (v)
#define DX_LE64(v) (v)
#define DX_BE16(v) __builtin_bswap16(v)
#define DX_BE32(v) __builtin_bswap32(v)
#define DX_BE64(v) __builtin_bswap64(v)
#endif
#define DX_WORD(NAME, T, FIX)                                                                      \
	static inline T dx_load_##NAME(const void *p) { T v; memcpy(&v, p, sizeof v); return FIX(v); } \
	static inline void dx_store_##NAME(void *p, T v) { v = FIX(v); memcpy(p, &v, sizeof v); }
DX_WORD(u16_le, uint16_t, DX_LE16)
DX_WORD(u32_le, uint32_t, DX_LE32)
DX_WORD(u64_le, uint64_t, DX_LE64)
DX_WORD(u16_be, uint16_t, DX_BE16)
DX_WORD(u32_be, uint32_t, DX_BE32)
DX_WORD(u64_be, uint64_t, DX_BE64)

/* How many leading bytes of a and b are equal, of n: eight at a time
 * while eight remain, then one at a time, so that no load reaches past
 * a + n or b + n. */
static inline dx_size dx_common_prefix(const void *pa, const void *pb, dx_size n) {
	const unsigned char *a = pa, *b = pb;
	dx_size i = 0;
	while (n - i >= 8) {
		uint64_t x, y;
		memcpy(&x, a + i, 8);
		memcpy(&y, b + i, 8);
		x ^= y;
		if (x != 0) {
#if defined(__BYTE_ORDER__) && __BYTE_ORDER__ == __ORDER_BIG_ENDIAN__
			return i + ((dx_size)__builtin_clzll(x) >> 3);
#else
			return i + ((dx_size)__builtin_ctzll(x) >> 3);
#endif
		}
		i += 8;
	}
	while (i < n && a[i] == b[i]) i++;
	return i;
}

/* Byte offset of the first occurrence of needle in hay, or -1. */
dx_offset dx_bytes_index(const void *hay, dx_size n, const void *needle, dx_size m);

static inline void dx_sb_push_data(dx_sb *sb, const void *data, dx_size n) {
	if (n != 0) dx_sb_push_bytes(sb, data, n);
}
static inline void dx_sb_push_repeat(dx_sb *sb, dx_u8 x, dx_size n) {
	dx_sb_reserve(sb, n);
	if (n != 0) memset(sb->data + sb->len, x, n);
	sb->len += n;
}
#define DX_SB_WORD(NAME, T)                                                                 \
	static inline void dx_sb_push_##NAME(dx_sb *sb, T v) {                                  \
		if (__builtin_expect(sb->cap - sb->len < sizeof v, 0)) dx_sb_reserve(sb, sizeof v); \
		dx_store_##NAME(sb->data + sb->len, v);                                             \
		sb->len += sizeof v;                                                                \
	}
DX_SB_WORD(u16_le, uint16_t)
DX_SB_WORD(u32_le, uint32_t)
DX_SB_WORD(u64_le, uint64_t)
DX_SB_WORD(u16_be, uint16_t)
DX_SB_WORD(u32_be, uint32_t)
DX_SB_WORD(u64_be, uint64_t)

/* Appends n bytes starting at offset `from` of the builder itself, as
 * if one byte at a time: when from + n passes the end, the bytes just
 * written are read again, which repeats the last len - from bytes (an
 * LZ77 match). The common cases are done here, in steps of sixteen
 * bytes when the source is that far behind and of eight when it is
 * eight behind: a step reads only bytes that were there or that an
 * earlier step wrote, and the last may write up to fifteen bytes past
 * the n asked for, inside the capacity, which is why sixteen bytes of
 * room beyond n are wanted. Everything else is the slow path. */
void dx_sb_copy_within_slow(dx_sb *sb, dx_size from, dx_size n);
static inline void dx_sb_copy_within(dx_sb *sb, dx_size from, dx_size n) {
	dx_size len = sb->len, room = sb->cap - len;
	if (__builtin_expect(from < len && len - from >= 8 && room >= 16 && room - 16 >= n, 1)) {
		char *d = sb->data + len, *e = d + n;
		const char *s = sb->data + from;
		if (len - from >= 16) {
			do { memcpy(d, s, 16); d += 16; s += 16; } while (d < e);
		} else {
			do { memcpy(d, s, 8); d += 8; s += 8; } while (d < e);
		}
		sb->len = len + n;
		return;
	}
	dx_sb_copy_within_slow(sb, from, n);
}

/* ------------------------------------------------------------------ */
/* Lists share one layout for every element type: {items, len, cap}.   */

typedef struct dx_list_raw {
	void *items;
	dx_size len;
	dx_size cap;
} dx_list_raw;

void dx_list_grow(dx_list_raw *l, dx_size elem_size);
/* Whether the n bytes at p are all zero (list_filled). */
static inline bool dx_all_zero(const void *p, dx_size n) {
	const unsigned char *b = p;
	for (dx_size i = 0; i < n; i++) if (b[i] != 0) return false;
	return true;
}

/* Stable merge sort over fixed-size elements; less decides the order. */
/* A stable bottom-up merge sort over elements of type T, defined per
 * element type by the backend so that copies are typed assignments
 * rather than memcpy calls of a runtime size, which cost more than the
 * comparisons did. */
/* A stable sort: runs of DX_SORT_RUN sorted by insertion, then merged
 * bottom-up between two buffers in turn, so each pass copies every
 * element once rather than twice, and the result is copied back only
 * when it ended up in the scratch buffer. */
#define DX_SORT_RUN 16
#define DX_SORT_BODY(T, LESS) \
	if (n < 2) return; \
	for (dx_size lo = 0; lo < n; lo += DX_SORT_RUN) { \
		dx_size hi = lo + DX_SORT_RUN < n ? lo + DX_SORT_RUN : n; \
		for (dx_size i = lo + 1; i < hi; i++) { \
			T x = a[i]; \
			dx_size j = i; \
			while (j > lo && LESS(ctx, &x, &a[j - 1])) { a[j] = a[j - 1]; j--; } \
			a[j] = x; \
		} \
	} \
	if (n <= DX_SORT_RUN) return; \
	T *tmp = malloc(n * sizeof(T)); \
	if (tmp == NULL) dx_panic_cstr("out of memory"); \
	T *src = a, *dst = tmp; \
	for (dx_size width = DX_SORT_RUN; width < n; width *= 2) { \
		for (dx_size lo = 0; lo < n; lo += 2 * width) { \
			dx_size mid = lo + width < n ? lo + width : n; \
			dx_size hi = lo + 2 * width < n ? lo + 2 * width : n; \
			dx_size i = lo, j = mid, k = lo; \
			while (i < mid && j < hi) { \
				if (LESS(ctx, &src[j], &src[i])) dst[k++] = src[j++]; else dst[k++] = src[i++]; \
			} \
			while (i < mid) dst[k++] = src[i++]; \
			while (j < hi) dst[k++] = src[j++]; \
		} \
		T *t_ = src; src = dst; dst = t_; \
	} \
	if (src != a) memcpy(a, src, n * sizeof(T)); \
	free(tmp);
/* The comparison through a pointer: for a comparator the backend cannot
 * name. */
#define DX_DEFINE_SORT(name, T) \
static void name(T *a, dx_size n, bool (*less)(void *, const T *, const T *), void *ctx) { DX_SORT_BODY(T, less) }
/* The comparison as a direct call to the static function LESS, which
 * the C compiler then inlines: for a sort whose comparator is a closure
 * literal at the call site. */
#define DX_DEFINE_SORT_DIRECT(name, T, LESS) \
static void name(T *a, dx_size n, void *ctx) { DX_SORT_BODY(T, LESS) }

void dx_sort(void *items, dx_size n, dx_size elem_size,
	bool (*less)(void *ctx, const void *a, const void *b), void *ctx);

/* ------------------------------------------------------------------ */
/* Tasks and the scheduler (SPEC §6.1, §6.2)                           */
/*                                                                     */
/* A task is a stackful coroutine on its own mmap'd stack. Worker      */
/* threads pull runnable tasks from a shared run queue; a task that    */
/* blocks on a channel parks itself and is readied by whoever          */
/* completes the operation. In this version a blocking system call     */
/* holds its worker thread.                                            */

typedef struct dx_task dx_task;

/* Starts the scheduler, runs fn(arg) as the main task, and exits the
 * process with the exit code the main task sets through dx_exit_code
 * when it returns. Never returns. */
__attribute__((noreturn)) void dx_run(void (*fn)(void *), void *arg);
extern int dx_exit_code;
/* os.exit: ends the process as the return of the main task does. */
__attribute__((noreturn)) void dx_exit(int code);

void dx_spawn(void (*fn)(void *), void *ctx);
void dx_yield(void);

/* A loop over a small literal range is unrolled in full: with the trip
 * count fixed the C compiler keeps the loop's values in registers and
 * packs pairs of operations into vector lanes, as it does for Rust's
 * fixed-length arrays, which was a third of n-body's run time. */
#if defined(__clang__)
#define DX_UNROLL_FULL _Pragma("clang loop unroll(full)")
#elif defined(__GNUC__)
#define DX_UNROLL_FULL _Pragma("GCC unroll 64")
#else
#define DX_UNROLL_FULL
#endif

/* Task stacks are a power of two in size and aligned to the default
 * size, so in a stack of the default size the base is the stack pointer
 * with its low bits cleared. The prologue check of every generated
 * function therefore reads no thread-local: a task that moved to another
 * thread while a caller held a cached thread-local address would compare
 * against the wrong limit. dx_stack_mask is the default stack size minus
 * one, set once at start; the margin keeps room for the runtime's own
 * frames below the last checked one (SPEC §6.1).
 *
 * A larger stack (the main task's, runtime.with_stack) is a whole number
 * of default-sized strides, so the same check also fires in the lowest
 * margin of every stride inside it. dx_stack_strip, which the check
 * then calls, tells the two apart: zero when the stack pointer is only
 * at a stride boundary, nonzero when it is in the margin of the stack
 * itself. It is written in assembly and keeps every general register
 * but the one its result comes back in, and it is called so that the
 * compiler knows: no argument is moved to a callee-saved register or
 * spilled on account of a call the usual path never makes, and the
 * function's code up to the branch is what it was when the check could
 * only panic. clang is told with a calling convention; gcc on x86-64
 * has none to say it with, so there the call is made in assembly, below
 * the red zone the compiler may be using. It is declared pure, which it
 * is (it reads the stack pointer and the task, and writes nothing): a
 * check inlined into a loop then does not make the compiler reload the
 * mask and test again on every turn. */
extern uintptr_t dx_stack_mask;
#define DX_STACK_MARGIN (64 * 1024)
__attribute__((noreturn)) void dx_stack_overflow(void);
#if defined(__clang__) && (defined(__x86_64__) || defined(__aarch64__))
__attribute__((preserve_most, pure)) int dx_stack_strip(void);
#define DX_STACK_STRIP() dx_stack_strip()
#elif defined(__GNUC__) && defined(__x86_64__) && !defined(__APPLE__)
static inline __attribute__((always_inline)) int dx_stack_strip_call(void) {
	/* No "memory" among the clobbers: nothing the compiler can see is
	 * written, and a function inlined into a loop keeps its check out
	 * of the loop only if the mask is known to survive this. */
	int over;
	__asm__ volatile("leaq -128(%%rsp), %%rsp\n\tcall dx_stack_strip\n\tleaq 128(%%rsp), %%rsp" : "=a"(over) : : "cc");
	return over;
}
#define DX_STACK_STRIP() dx_stack_strip_call()
#else
/* An ordinary call: correct, since the callee keeps more than the C
 * convention asks, but the caller cannot take advantage of it. */
__attribute__((pure)) int dx_stack_strip(void);
#define DX_STACK_STRIP() dx_stack_strip()
#endif
/* Runs fn(arg) on a fresh stack of at least bytes (rounded up to a power
 * of two, never less than the default) and returns when it does. */
void dx_with_stack(dx_size bytes, void (*fn)(void *), void *arg);

/* Foreign calls run on the worker thread's own stack, not the task's
 * (SPEC §6.1): fn(arg) runs there and returns here. A callback from C
 * into generated code goes through dx_callback_call, which switches back
 * to the task's stack for the duration; a callback cannot park. */
void dx_foreign_call(void (*fn)(void *), void *arg);
void dx_callback_call(void (*fn)(void *), void *arg);
/* Under AddressSanitizer a local whose address is taken may live in a
 * fake frame on the heap (its use-after-return check), so the address of
 * one says nothing of the stack: the frame's own address does. */
#if defined(__SANITIZE_ADDRESS__)
#define DX_ASAN 1
#elif defined(__has_feature)
#if __has_feature(address_sanitizer)
#define DX_ASAN 1
#endif
#endif
#ifdef DX_ASAN
#define DX_STACK_CHECK() do { if (__builtin_expect(((uintptr_t)__builtin_frame_address(0) & dx_stack_mask) < DX_STACK_MARGIN, 0) && DX_STACK_STRIP()) dx_stack_overflow(); } while (0)
#else
#define DX_STACK_CHECK() do { char probe_; if (__builtin_expect(((uintptr_t)&probe_ & dx_stack_mask) < DX_STACK_MARGIN, 0) && DX_STACK_STRIP()) dx_stack_overflow(); } while (0)
#endif
/* The bytes left on the stack the caller runs on before the prologue
 * check would stop it (runtime.stack_remaining). */
dx_size dx_stack_remaining(void);
/* Parks the task until ns nanoseconds have passed. */
void dx_sleep_ns(int64_t ns);
int64_t dx_now_ns(void);  /* monotonic */
int64_t dx_unix_ns(void); /* wall clock */

/* ------------------------------------------------------------------ */
/* Channels (SPEC §6.4)                                                */

typedef struct dx_waiter dx_waiter;

typedef struct dx_chan {
	dx_hdr hdr;
	pthread_mutex_t mu;
	char *buf;
	dx_size elem;
	dx_size cap; /* 0: unbuffered, a send waits for its receiver */
	dx_size head;
	dx_size len;
	bool closed;
	dx_waiter *recvq, *recvq_tail;
	dx_waiter *sendq, *sendq_tail;
	void (*drop_elem)(void *);
} dx_chan;

dx_chan *dx_chan_new(dx_size elem_size, dx_size cap, void (*drop_elem)(void *));
void dx_chan_send(dx_chan *c, const void *elem);
bool dx_chan_recv(dx_chan *c, void *out);
bool dx_chan_try_send(dx_chan *c, const void *elem);
int dx_chan_try_recv(dx_chan *c, void *out); /* 1 got, 0 nothing, -1 closed */
void dx_chan_close(dx_chan *c);
static inline dx_chan *dx_chan_copy(dx_chan *c) { dx_inc(&c->hdr); return c; }
void dx_chan_drop(dx_chan *c);
static inline void dx_chan_share(dx_chan *c) { dx_share(&c->hdr); }

/* select: one case per channel operation. dx_select returns the index
 * of the case that completed, or -1 when has_default and none was ready.
 * For a receive case, elem receives the value and ok says whether one
 * arrived (false: the channel is closed). The choice among ready cases is
 * uniformly random (SPEC §6.4). */
typedef struct dx_sel_case {
	dx_chan *c;
	int dir; /* 0 receive, 1 send */
	void *elem;
	bool ok;
} dx_sel_case;

int dx_select(dx_sel_case *cases, int n, bool has_default);

/* sync: a lock, an atomic integer and a wait group that park tasks
 * rather than threads (SPEC §6). Each is a counted cell behind a handle
 * that copies by incrementing the count. */
typedef struct dx_mutex {
	/* Locked, a waiter on its way, starving, and the count of waiters
	 * (dx_mutex_lock); accessed only through __atomic builtins. */
	int32_t state;
	/* The parked waiters, and the wake-ups sent before their waiter had
	 * parked; under mu. */
	uint32_t sema;
	pthread_mutex_t mu;
	dx_waiter *head, *tail;
} dx_mutex;

void dx_mutex_init(dx_mutex *m);
void dx_mutex_lock(dx_mutex *m);
void dx_mutex_unlock(dx_mutex *m);
void dx_mutex_destroy(dx_mutex *m);

typedef struct dx_atomic {
	dx_hdr hdr;
	dx_int v; /* accessed only through __atomic builtins */
} dx_atomic;

typedef struct dx_wg {
	dx_hdr hdr;
	pthread_mutex_t mu;
	dx_int count;
	dx_waiter *head, *tail;
} dx_wg;

dx_wg *dx_wg_new(void);
void dx_wg_add(dx_wg *w, dx_int n);
void dx_wg_wait(dx_wg *w);
void dx_wg_free(dx_wg *w);

/* ------------------------------------------------------------------ */
/* Program                                                             */

void dx_init(int argc, char **argv);
void dx_print(dx_string s);
void dx_eprint(dx_string s);
int dx_rt_std_fd(int which);
/* How many seconds east of UTC local time is at the instant secs of
 * Unix time: what the system's time zone, or TZ, says. */
#if defined(_WIN32)
dx_int dx_rt_local_offset(dx_int secs);
#else
static inline dx_int dx_rt_local_offset(dx_int secs) {
	time_t t = (time_t)secs;
	struct tm tm;
	localtime_r(&t, &tm);
	return (dx_int)tm.tm_gmtoff;
}
#endif
int dx_rt_append(dx_string path, int *fd_out);
int dx_rt_bind_udp(dx_string addr, int *fd_out);
int dx_rt_send_to(int fd, dx_string data, dx_string addr);
int dx_rt_recv_from(int fd, dx_size max, dx_string *out, dx_string *from);
dx_u64 dx_rt_fnv64(dx_string s);
int dx_rt_spawn(dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, int *pid, int *in_fd, int *out_fd, int *err_fd);
int dx_rt_wait(int pid, dx_int *status);
int dx_rt_kill(int pid, int signo);
void dx_rt_signal_notify(int signo, dx_chan *c, uint32_t tag);
/* BEGIN pty and terminal (std/pty, std/term): see the block of the
 * same name in deox.c. */
int dx_rt_pty_open(int *master_fd);
int dx_rt_pty_name(int master_fd, dx_string *name);
int dx_rt_pty_spawn(dx_string slave, dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, int rows, int cols, int *pid);
int dx_rt_term_get_size(int fd, int *rows, int *cols);
int dx_rt_term_set_size(int fd, int rows, int cols);
int dx_rt_term_isatty(int fd);
int dx_rt_term_get(int fd, dx_string *saved);
int dx_rt_term_set(int fd, dx_string saved);
int dx_rt_term_raw(int fd);
int dx_rt_term_echo(int fd, int on);
int dx_rt_term_winch(void);
/* END pty and terminal */
dx_u64 dx_rt_entropy(void);
dx_u64 dx_rt_splitmix(dx_u64 *state);
/* n bytes from the operating system's cryptographic generator; ends the
 * program when it fails. */
dx_string dx_rt_random_bytes(dx_size n);

/* The hashes of Map and Set keys, and hash.of. All three are keyed, by
 * words drawn once per process from the system's entropy or derived
 * from DEOX_HASH_SEED. Whoever chooses the keys of a table (the names
 * in a JSON object, the headers of a request, the numbers in a file)
 * cannot aim them at one run of slots without the key: an unkeyed
 * hash, or a seed XORed into FNV, has collisions that hold for every
 * seed, and with linear probing they make n inserts cost n squared.
 *
 * A key that is one word (an integer, a bool, a rune, a float's bits, a
 * pointer) is hashed by dx_hash_u64: two rounds of a folded
 * multiplication by secret words, two multiplications in all where
 * SipHash is five rounds (the hashmap benchmark is why:
 * bench/RESULTS.md). It makes no claim a proof stands behind; what is
 * measured is that sets of integers chosen beforehand, arithmetic
 * progressions included, cost what random ones cost under every key
 * tried (TestHashFlood; 600 random keys by hand, where one multiply-add-shift failed for 1 in 100).
 *
 * A string is hashed by dx_hash_str: SipHash-1-3 of its bytes
 * (Aumasson and Bernstein's SipHash with one compression round and
 * three finalisation rounds, as Rust's and Python's tables use).
 *
 * Any other key is hashed as a sequence of 64-bit words that says what
 * it is without ambiguity: a scalar or a tag is one word, a string is
 * its length and then its bytes in words, the last padded with zeros.
 * Two different keys of one type never give the same words, nor one a
 * prefix of the other's. The words, little-endian, are a message;
 * dx_hash_finish adds SipHash's own last block, the length of the
 * message, so the result is SipHash-1-3 of that message. */
extern uint64_t dx_hash_k0, dx_hash_k1;
extern uint64_t dx_hash_a0, dx_hash_a1, dx_hash_b0, dx_hash_b1;

static inline uint64_t dx_hash_u64(uint64_t x) {
	/* Two folded multiplications: each is the full 128-bit product of
	 * the word, offset by a secret, and an odd secret, its halves XORed
	 * together. One multiply-add-shift keeps a progression of keys a
	 * progression of hashes, and for about one key in a hundred its
	 * step lands the keys in runs of slots: measured, 20 to 70 times
	 * the cost of an insertion. The fold breaks the line, and the
	 * second round leaves no word that a single product maps to zero. */
	unsigned __int128 m = (unsigned __int128)(x ^ dx_hash_b0) * (dx_hash_a0 | 1);
	uint64_t y = (uint64_t)m ^ (uint64_t)(m >> 64);
	m = (unsigned __int128)(y ^ dx_hash_b1) * (dx_hash_a1 | 1);
	return (uint64_t)m ^ (uint64_t)(m >> 64);
}

/* The bits a float is hashed by. Keys that compare equal must hash
 * alike, and 0.0 == -0.0 though their bits differ: both zeros hash as
 * +0.0. A NaN equals nothing, itself included, so no lookup finds one
 * whatever it hashes to; every NaN hashes as the same one, so that
 * what a program does with them does not depend on their payloads. */
static inline uint64_t dx_float_bits(double f) {
	uint64_t b;
	if (f == 0.0) f = 0.0;
	if (f != f) return 0x7ff8000000000000ull;
	memcpy(&b, &f, 8);
	return b;
}

typedef struct dx_hasher {
	uint64_t v0, v1, v2, v3;
	uint64_t words;
} dx_hasher;

#define DX_ROTL64(x, b) (((x) << (b)) | ((x) >> (64 - (b))))
#define DX_SIPROUND(h)                                                         \
	do {                                                                       \
		(h)->v0 += (h)->v1; (h)->v1 = DX_ROTL64((h)->v1, 13); (h)->v1 ^= (h)->v0; (h)->v0 = DX_ROTL64((h)->v0, 32); \
		(h)->v2 += (h)->v3; (h)->v3 = DX_ROTL64((h)->v3, 16); (h)->v3 ^= (h)->v2;                                   \
		(h)->v0 += (h)->v3; (h)->v3 = DX_ROTL64((h)->v3, 21); (h)->v3 ^= (h)->v0;                                   \
		(h)->v2 += (h)->v1; (h)->v1 = DX_ROTL64((h)->v1, 17); (h)->v1 ^= (h)->v2; (h)->v2 = DX_ROTL64((h)->v2, 32); \
	} while (0)

static inline void dx_hash_init(dx_hasher *h) {
	h->v0 = dx_hash_k0 ^ 0x736f6d6570736575ULL;
	h->v1 = dx_hash_k1 ^ 0x646f72616e646f6dULL;
	h->v2 = dx_hash_k0 ^ 0x6c7967656e657261ULL;
	h->v3 = dx_hash_k1 ^ 0x7465646279746573ULL;
	h->words = 0;
}

static inline void dx_hash_word(dx_hasher *h, uint64_t m) {
	h->v3 ^= m;
	DX_SIPROUND(h);
	h->v0 ^= m;
	h->words++;
}

/* The last n bytes of a message, n < 8, as the low bytes of a word. A
 * memcpy of a length known only at run time is a call into libc, and
 * the call alone cost a short key's hash more than its rounds did. */
static inline uint64_t dx_hash_tail(const char *p, dx_size n) {
	uint64_t b = 0;
	switch (n) {
	case 7: b |= (uint64_t)(unsigned char)p[6] << 48; /* fallthrough */
	case 6: b |= (uint64_t)(unsigned char)p[5] << 40; /* fallthrough */
	case 5: b |= (uint64_t)(unsigned char)p[4] << 32; /* fallthrough */
	case 4: b |= (uint64_t)(unsigned char)p[3] << 24; /* fallthrough */
	case 3: b |= (uint64_t)(unsigned char)p[2] << 16; /* fallthrough */
	case 2: b |= (uint64_t)(unsigned char)p[1] << 8; /* fallthrough */
	case 1: b |= (uint64_t)(unsigned char)p[0]; /* fallthrough */
	default: break;
	}
	return b;
}

static inline void dx_hash_bytes(dx_hasher *h, const char *p, dx_size len) {
	dx_hash_word(h, (uint64_t)len);
	dx_size i = 0;
	for (; i + 8 <= len; i += 8) {
		uint64_t m;
		memcpy(&m, p + i, 8);
		dx_hash_word(h, m);
	}
	if (i < len) dx_hash_word(h, dx_hash_tail(p + i, len - i));
}

static inline uint64_t dx_hash_finish(dx_hasher *h);

/* SipHash-1-3 of len bytes: the words of the message, then a last word
 * of what is left with the length in its top byte. */
static inline uint64_t dx_hash_str(const char *p, dx_size len) {
	dx_hasher h;
	dx_hash_init(&h);
	dx_size i = 0;
	for (; i + 8 <= len; i += 8) {
		uint64_t m;
		memcpy(&m, p + i, 8);
		dx_hash_word(&h, m);
	}
	uint64_t b = dx_hash_tail(p + i, len - i) | (uint64_t)len << 56;
	h.v3 ^= b;
	DX_SIPROUND(&h);
	h.v0 ^= b;
	h.v2 ^= 0xff;
	DX_SIPROUND(&h);
	DX_SIPROUND(&h);
	DX_SIPROUND(&h);
	return h.v0 ^ h.v1 ^ h.v2 ^ h.v3;
}

static inline uint64_t dx_hash_finish(dx_hasher *h) {
	/* The message is words * 8 bytes long, and SipHash ends with its
	 * length modulo 256 in the top byte of a last word. */
	uint64_t b = (h->words * 8) << 56;
	h->v3 ^= b;
	DX_SIPROUND(h);
	h->v0 ^= b;
	h->v2 ^= 0xff;
	DX_SIPROUND(h);
	DX_SIPROUND(h);
	DX_SIPROUND(h);
	return h->v0 ^ h->v1 ^ h->v2 ^ h->v3;
}
/* Zeros n bytes at p; the store is never optimised away. */
void dx_rt_wipe(void *p, dx_size n);
bool dx_rt_parse_int_base(dx_string s, dx_int base, dx_int *out);
bool dx_rt_parse_float(dx_string s, dx_f64 *out);
int dx_rt_stat(dx_string path, bool follow, dx_size *size, bool *is_dir, bool *is_file, bool *is_link, dx_int *mtime, dx_int *mode);
/* Each 0, else errno. */
int dx_rt_set_modified(dx_string path, dx_int ns);
int dx_rt_symlink(dx_string target, dx_string link);
int dx_rt_read_link(dx_string path, dx_string *out);
int dx_rt_link(dx_string from, dx_string to);
int dx_rt_truncate(dx_string path, dx_size size);
int dx_rt_list_dir(dx_string path, dx_list_raw *out);
int dx_rt_mkdir(dx_string path);
int dx_rt_rmdir(dx_string path);
int dx_rt_chmod(dx_string path, dx_int mode);            /* 0 ok, else errno */
int dx_rt_rename(dx_string from, dx_string to);
int dx_rt_chdir(dx_string path);
dx_string dx_rt_cwd(void);
extern int dx_argc;
extern char **dx_argv;

/* Readiness: a task that would block on a descriptor parks until the
 * poller reports it ready. Regular files are always ready and are read
 * with plain calls. */
enum { DX_WAIT_READ = 1, DX_WAIT_WRITE = 2 };
int dx_wait_fd(int fd, int events); /* 0, or errno */
/* As dx_wait_fd, but also returns ECANCELED when stop (a channel, or
 * NULL for none) receives or closes first. */
int dx_wait_fd_or(int fd, int events, dx_chan *stop);

/* net builtins: every call retries after parking on EAGAIN. All return 0
 * or an errno. */
int dx_rt_listen(dx_string addr, int *fd_out);
/* The blocking calls take a stop channel (NULL for none): when it
 * receives or closes before the descriptor is ready, they return
 * ECANCELED. */
int dx_rt_accept(int lfd, int *fd_out, dx_chan *stop);
bool dx_rt_errno_temporary(int e);
bool dx_sleep_or(int64_t ns, dx_chan *stop); /* true when the time passed, false when stop fired */
int dx_rt_dial(dx_string addr, int *fd_out, dx_chan *stop);
int dx_rt_read(int fd, dx_size max, dx_string *out, dx_chan *stop); /* empty at end of stream, or for max 0 */
int dx_rt_write(int fd, dx_string data, dx_chan *stop);
dx_string dx_rt_local_addr(int fd);

/* os: positioned I/O, metadata, locks, directories (deox.c keeps them in
 * one block). Each returns 0, else errno. */
typedef struct dx_stat_info {
	dx_size size;
	bool is_dir, is_file, is_link;
	dx_int modified, accessed, changed; /* nanoseconds since the Unix epoch */
	dx_int mode, uid, gid, nlink, block_size;
	dx_u64 inode, device;
	dx_size allocated; /* bytes of storage, st_blocks * 512 */
} dx_stat_info;
/* fd >= 0 describes that open file and path is ignored. */
int dx_rt_stat_full(dx_string path, int fd, bool follow, dx_stat_info *out);
int dx_rt_open_with(dx_string path, bool rd, bool wr, bool append, bool create, bool create_new, bool trunc, dx_int mode, int *fd_out);
int dx_rt_seek(int fd, dx_int offset, int whence, dx_u64 *pos); /* whence: 0 start, 1 current, 2 end */
int dx_rt_pread(int fd, dx_size max, dx_u64 offset, dx_string *out); /* short only at the end of the file */
int dx_rt_pwrite(int fd, dx_string data, dx_u64 offset);
int dx_rt_ftruncate(int fd, dx_u64 len);
int dx_rt_fsync(int fd, bool data_only);
int dx_rt_flock(int fd, int op, bool *got); /* op: 0 unlock, 1 shared, 2 exclusive; never waits */
int dx_rt_chown(dx_string path, dx_int uid, dx_int gid, bool follow); /* -1 keeps an id */
int dx_rt_mkfifo(dx_string path, dx_int mode);
int dx_rt_mkdir_new(dx_string path, dx_int mode); /* EEXIST when something is there */
int dx_rt_read_dir(dx_string path, dx_list_raw *names, dx_list_raw *kinds); /* sorted by name; kinds are bytes */
int dx_rt_sync_dir(dx_string path);

/* os and strings builtins (layout-independent helpers) */
int dx_rt_open(dx_string path, int *fd_out);           /* 0 ok, else errno */
int dx_rt_create(dx_string path, int *fd_out);         /* truncate or create, 0 ok, else errno */
int dx_rt_write_all(int fd, dx_string data);           /* 0 ok, else errno */
int dx_rt_remove(dx_string path);                      /* 0 ok, else errno */
bool dx_rt_getenv(dx_string name, dx_string *out);
bool dx_rt_parse_int(dx_string s, dx_int *out);
int dx_rt_read_all(int fd, dx_string *out, dx_chan *stop); /* 0 ok, else errno */
void dx_rt_close(int fd);
void dx_rt_close_write(int fd);

/* ASCII whitespace, as a table: one load per byte in the field scanner,
 * which runs over every byte of every file a word counter reads. */
static const unsigned char dx_space_table[256] = {
	['\t'] = 1, ['\n'] = 1, ['\v'] = 1, ['\f'] = 1, ['\r'] = 1, [' '] = 1,
};
static inline bool dx_is_space(char c) { return dx_space_table[(unsigned char)c]; }

/* Scans the next whitespace-separated field of s from *pos; the field is a
 * view sharing s's buffer. */
/* The high bit of every byte of v that is ASCII whitespace (9..13 or
 * 32), eight bytes at a time; both tests are exact (the classic
 * haszero and hasbetween bit tricks, operands kept to seven bits). */
#define DX_ONES 0x0101010101010101ull
#define DX_HIGHS 0x8080808080808080ull
static inline uint64_t dx_space_bytes(uint64_t v) {
	uint64_t x = v ^ (DX_ONES * ' ');
	uint64_t sp = (x - DX_ONES) & ~x & DX_HIGHS;
	uint64_t low = v & (DX_ONES * 127);
	uint64_t ctl = ((DX_ONES * (127 + 14)) - low) & ~v & (low + (DX_ONES * (127 - 8))) & DX_HIGHS;
	return sp | ctl;
}

/* Scans the next whitespace-separated field of s from *pos; the field is a
 * view sharing s's buffer. The end of a field is found a word at a
 * time: a field iterator pays a branch misprediction at each boundary,
 * and fewer loop iterations per field is what is left to save. */
static inline bool dx_rt_next_field(dx_string s, dx_size *pos, dx_string *out) {
	const char *d = dx_str_data(s);
	dx_size i = *pos, n = s.len;
	while (i < n && dx_is_space(d[i])) i++;
	if (i >= n) {
		*pos = i;
		return false;
	}
	dx_size start = i;
	while (i + 8 <= n) {
		uint64_t v;
		memcpy(&v, d + i, 8);
		uint64_t m = dx_space_bytes(v);
		if (m != 0) {
			i += (dx_size)(__builtin_ctzll(m) >> 3);
			goto done;
		}
		i += 8;
	}
	while (i < n && !dx_is_space(d[i])) i++;
done:
	*pos = i;
	*out = (dx_string){s.buf, s.off + start, i - start};
	return true;
}

/* ------------------------------------------------------------------ */
/* Coverage (SPEC §10, deox test -cover)                             */
/*                                                                     */
/* A unit built for coverage holds one counter per basic block and a   */
/* table saying where each block is; it registers both before main.    */
/* The profile is written when the process ends.                       */

typedef struct dx_cov_block {
	uint32_t file;        /* index into the unit's files */
	uint32_t line0, col0; /* the block starts here */
	uint32_t line1, col1; /* and ends before here */
	uint32_t stmts;       /* statements in the block */
} dx_cov_block;

typedef struct dx_cov_unit {
	struct dx_cov_unit *next;
	const void *counters; /* unsigned char[n] (set) or uint64_t[n] (count) */
	const dx_cov_block *blocks;
	const char *const *files;
	uint32_t n;
	int count; /* the counters count; otherwise they are flags */
} dx_cov_unit;

void dx_cov_register(dx_cov_unit *u);
/* Writes the profile once, to a new file in $DEOX_COVERDIR. */
void dx_cov_flush(void);

#endif
