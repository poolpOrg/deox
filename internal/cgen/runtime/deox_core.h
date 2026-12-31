/* The core of the deox runtime: the values every program is made
 * of (strings, builders, lists, counted objects and boxes) and the
 * checks that guard them. It is written against what a freestanding C
 * compiler provides, stddef.h, stdint.h and stdbool.h and its __builtin_
 * functions, and against the hooks declared below,
 * which the rest of the runtime (deox.h, deox.c) defines in a hosted
 * build (docs/freestanding.md). A test compiles it alone with
 * -ffreestanding, so that nothing hosted creeps in. */
#ifndef DX_CORE_H
#define DX_CORE_H

#include <stdbool.h>
#include <stddef.h>
#include <stdint.h>

/* The compiler and this runtime assume a 64-bit little-endian target:
 * size is 64 bits, a pointer fits a uint64, and integers are stored and
 * read (hashing, the byte-order builtins, the ELF reader) low byte
 * first. A C compiler for anything else stops here. */
_Static_assert(sizeof(void *) <= 8, "deox needs pointers that fit a uint64");
#if defined(__BYTE_ORDER__) && defined(__ORDER_LITTLE_ENDIAN__)
_Static_assert(__BYTE_ORDER__ == __ORDER_LITTLE_ENDIAN__, "deox needs a little-endian target");
#endif

/* Portable vectors (docs/simd.md): a Simd's lanes are a GNU C vector
 * where the compiler has them, and an array where it has none (tcc),
 * where the target's vector registers are off (-mgeneral-regs-only,
 * which a kernel adds through $DEOX_CFLAGS, and under which gcc
 * refuses to return a vector), or where the build asks for the
 * portable form with -DDX_SIMD_PORTABLE. Both are laid out alike, N
 * lanes aligned as one lane, and give the same bits. A vector wider
 * than the target's registers is passed in memory, which gcc warns of;
 * every unit is built with the same flags, so the warning says nothing
 * here. */
#if (defined(__x86_64__) && !defined(__SSE2__)) || (defined(__aarch64__) && !defined(__ARM_FP))
/* No register holds a float or a vector (-mgeneral-regs-only): the
 * runtime leaves out what computes with floats, which the compiler
 * refuses, and a program that does is refused as it is compiled. */
#define DX_GENERAL_REGS_ONLY 1
#endif
#if !defined(DX_SIMD_PORTABLE) && !defined(DX_GENERAL_REGS_ONLY) && !defined(__TINYC__) && defined(__GNUC__)
#define DX_SIMD_VECTORS 1
#else
#define DX_SIMD_VECTORS 0
#endif
#if DX_SIMD_VECTORS && !defined(__clang__)
#pragma GCC diagnostic ignored "-Wpsabi"
#endif
/* A Simd's shuffle (cgen's simdShuffle): the vector the compiler's
 * __builtin_shufflevector makes, where it has one, gcc 12's and every
 * clang's, which it turns into the target's permutes; elsewhere, and
 * without vectors, the vector built lane by lane, which gcc took apart
 * into general registers and the stack for some patterns. Each argument
 * is parenthesized; the one not chosen is never compiled. */
#if DX_SIMD_VECTORS && (defined(__clang__) || __GNUC__ >= 12)
#define DX_SHUF(lanes, vec) vec
#else
#define DX_SHUF(lanes, vec) lanes
#endif
/* A Simd or Mask operation, and an @inline helper of a kernel on the
 * wide registers (cgen's cpuHelper), are inlined at every level: out
 * of line each is compiled without AVX, and its SSE instructions run
 * between the kernel's 256-bit ones, with their upper halves dirty. */
/* In the header that the hosted and the freestanding runtimes share. */
#define DX_INLINE_KERNEL inline __attribute__((always_inline))

/* @cpu functions (docs/hwcrypto.md) are compiled for their features
 * where the compiler has vectors and the target attribute, on amd64
 * and arm64; elsewhere, under tcc and in the portable form, each is
 * its panic, and std/internal/cpu answers none. */
#if DX_SIMD_VECTORS && (defined(__x86_64__) || defined(__aarch64__))
#define DX_CPU_KERNELS 1
#define DX_CPU_TARGET(t) __attribute__((target(t)))
#else
#define DX_CPU_KERNELS 0
#define DX_CPU_TARGET(t)
#endif
/* Intel's SHA-512 instructions (cpu.sha512rnds2, sha512msg1,
 * sha512msg2) are gcc 14's and clang 18's, Apple's clang 17's: with a
 * compiler that has not their builtins a @cpu function that needs
 * sha512 on amd64 is its panic, and cpu.sha512() answers false there
 * (dx_cpu_x86), so that nothing calls it. Its target attribute names
 * sha512 through DX_T_SHA512, which such a compiler does not see.
 *
 * Whether the compiler has them is told by the header that wraps
 * them, sha512intrin.h, which comes with exactly those compilers, and
 * not by its version: Apple's clang reports 17 as its major version
 * and was told apart from an upstream clang 17, which has them not,
 * by __apple_build_version__, which seemingly it does not define
 * when it builds for another system than Apple's (the test of the
 * kernels' registers builds for x86_64 Linux on macOS, and found the
 * kernels to be their panics). Nor by __has_builtin, which answers
 * no for a builtin whose target feature the whole unit does not
 * enable, as here, where only the @cpu function does. A freestanding
 * build keeps the compiler's own headers (cmd/deox, -isystem). */
#if defined(__has_include)
#if __has_include(<sha512intrin.h>)
#define DX_SHA512_HEADER 1
#endif
#endif
#if DX_CPU_KERNELS && defined(__x86_64__) && defined(DX_SHA512_HEADER)
#define DX_CPU_SHA512_X86 1
#define DX_T_SHA512 ",sha512"
#define DX_VSHA512RNDS2(a, b, c) __builtin_ia32_vsha512rnds2((dx_v4di)(a), (dx_v4di)(b), (dx_v2di)(c))
#define DX_VSHA512MSG1(a, b) __builtin_ia32_vsha512msg1((dx_v4di)(a), (dx_v2di)(b))
#define DX_VSHA512MSG2(a, b) __builtin_ia32_vsha512msg2((dx_v4di)(a), (dx_v4di)(b))
#else
#define DX_CPU_SHA512_X86 0
#define DX_T_SHA512 ""
#endif
#if DX_CPU_KERNELS && defined(__x86_64__)
/* A @cpu function with 256- or 512-bit registers leaves their upper
 * halves zero when it ends, by any path (DX_CPU_ZEROUPPER first in its
 * body: a local whose cleanup is vzeroupper), in a build that is not
 * optimised. gcc writes the instruction itself only from -O2, and
 * clang at every level; a fast build and the tests are -O0, and there
 * a kernel returned with the upper halves dirty, on which every SSE
 * instruction that ran afterwards waited: on Intel's Xeons (6975P-C,
 * gcc 13) SHA-512 of a megabyte took 805 ms with the AVX2 kernel and
 * 26 ms without, and takes 25 ms with this. An optimised build is left
 * as the compiler makes it. Not in a function that returns a vector,
 * whose upper half is the result's. */
#if !defined(__OPTIMIZE__)
static inline __attribute__((always_inline, target("avx"))) void dx_cpu_zeroupper(char *p) {
	(void)p;
	__builtin_ia32_vzeroupper();
}
#define DX_CPU_ZEROUPPER char dx_zu_ __attribute__((cleanup(dx_cpu_zeroupper), unused)) = 0
#else
#define DX_CPU_ZEROUPPER do { } while (0)
#endif
/* AESKEYGENASSIST (cpu.aeskeygenassist). MemorySanitizer checks its
 * operand strictly, as if it branched on it, and takes the result to
 * be public: under it the result is as secret as any byte of the
 * operand (TestCtMsan). Every other AES and CLMUL intrinsic passes the
 * shadow through as it is. */
#if defined(__has_feature)
#if __has_feature(memory_sanitizer)
#include <sanitizer/msan_interface.h>
#define DX_AESKEYGEN(a, imm) __extension__({ \
	__typeof__(a) dx_kg_a = (a), dx_kg_s = dx_kg_a; \
	__msan_unpoison(&dx_kg_a, sizeof dx_kg_a); \
	__typeof__(a) dx_kg_r = __builtin_ia32_aeskeygenassist128(dx_kg_a, imm); \
	if (__msan_test_shadow(&dx_kg_s, sizeof dx_kg_s) >= 0) __msan_poison(&dx_kg_r, sizeof dx_kg_r); \
	dx_kg_r; })
#endif
#endif
#ifndef DX_AESKEYGEN
#define DX_AESKEYGEN(a, imm) __builtin_ia32_aeskeygenassist128(a, imm)
#endif
/* The operand types of the compilers' __builtin_ia32 intrinsics. */
typedef long long dx_v2di __attribute__((vector_size(16)));
typedef int dx_v4si __attribute__((vector_size(16)));
typedef long long dx_v4di __attribute__((vector_size(32)));
typedef long long dx_v8di __attribute__((vector_size(64)));
typedef char dx_v32qi __attribute__((vector_size(32)));
typedef char dx_v64qi __attribute__((vector_size(64)));
typedef int dx_v8si __attribute__((vector_size(32)));
typedef int dx_v16si __attribute__((vector_size(64)));
/* VPMULUDQ on ymm registers is the same builtin in both; on zmm gcc's
 * takes a mask and what the masked lanes keep. */
#define DX_PMULUDQ256(a, b) __builtin_ia32_pmuludq256((dx_v8si)(a), (dx_v8si)(b))
/* VAES and VPCLMULQDQ on ymm and zmm registers, whose builtins gcc and
 * clang name and type differently. */
#if defined(__clang__)
#define DX_VAESENC256(a, b) __builtin_ia32_aesenc256((dx_v4di)(a), (dx_v4di)(b))
#define DX_VAESENCLAST256(a, b) __builtin_ia32_aesenclast256((dx_v4di)(a), (dx_v4di)(b))
#define DX_VAESENC512(a, b) __builtin_ia32_aesenc512((dx_v8di)(a), (dx_v8di)(b))
#define DX_VAESENCLAST512(a, b) __builtin_ia32_aesenclast512((dx_v8di)(a), (dx_v8di)(b))
#define DX_VCLMUL256(a, b, i) __builtin_ia32_pclmulqdq256((dx_v4di)(a), (dx_v4di)(b), (i))
#define DX_VCLMUL512(a, b, i) __builtin_ia32_pclmulqdq512((dx_v8di)(a), (dx_v8di)(b), (i))
#define DX_PMULUDQ512(a, b) __builtin_ia32_pmuludq512((dx_v16si)(a), (dx_v16si)(b))
#else
#define DX_VAESENC256(a, b) __builtin_ia32_vaesenc_v32qi((dx_v32qi)(a), (dx_v32qi)(b))
#define DX_VAESENCLAST256(a, b) __builtin_ia32_vaesenclast_v32qi((dx_v32qi)(a), (dx_v32qi)(b))
#define DX_VAESENC512(a, b) __builtin_ia32_vaesenc_v64qi((dx_v64qi)(a), (dx_v64qi)(b))
#define DX_VAESENCLAST512(a, b) __builtin_ia32_vaesenclast_v64qi((dx_v64qi)(a), (dx_v64qi)(b))
#define DX_VCLMUL256(a, b, i) __builtin_ia32_vpclmulqdq_v4di((dx_v4di)(a), (dx_v4di)(b), (i))
#define DX_VCLMUL512(a, b, i) __builtin_ia32_vpclmulqdq_v8di((dx_v8di)(a), (dx_v8di)(b), (i))
#define DX_PMULUDQ512(a, b) __builtin_ia32_pmuludq512_mask((dx_v16si)(a), (dx_v16si)(b), (dx_v8di){0}, (unsigned char)-1)
#endif
#endif

/* A package-level let mut, read and written by every task of the
 * program with no ordering edge between them (SPEC §11.18, #2189):
 * each machine word of it moves with a relaxed atomic load or store,
 * so a reader sees for each word a value some task wrote, and no
 * compiler may keep it in a register across a loop that waits on
 * another task's store. A value of several words is copied a word at a
 * time, each word atomic and the value not. The chunk is the type's
 * alignment, capped at a pointer's size, the machine word: a 32-bit
 * target never asks for an 8-byte atomic, which would need libatomic,
 * and a 16-byte i128 is two words. Inline, with n and align constant,
 * a word-sized scalar is one plain-sized access. Only the variable's
 * own reads and writes go through these: a lend, &v for a mut
 * parameter, is a plain pointer for the call (SPEC §11.18). */
static inline void dx_gload(void *dst, const void *src, size_t n, size_t align) {
	unsigned char *d = (unsigned char *)dst;
	const unsigned char *s = (const unsigned char *)src;
	if (align > sizeof(void *)) align = sizeof(void *);
	for (size_t i = 0; i < n; i += align) {
		switch (align) {
		case 8: { uint64_t w; __atomic_load((const uint64_t *)(const void *)(s + i), &w, __ATOMIC_RELAXED); __builtin_memcpy(d + i, &w, 8); break; }
		case 4: { uint32_t w; __atomic_load((const uint32_t *)(const void *)(s + i), &w, __ATOMIC_RELAXED); __builtin_memcpy(d + i, &w, 4); break; }
		case 2: { uint16_t w; __atomic_load((const uint16_t *)(const void *)(s + i), &w, __ATOMIC_RELAXED); __builtin_memcpy(d + i, &w, 2); break; }
		default: { uint8_t w; __atomic_load(s + i, &w, __ATOMIC_RELAXED); d[i] = w; break; }
		}
	}
}
static inline void dx_gstore(void *dst, const void *src, size_t n, size_t align) {
	unsigned char *d = (unsigned char *)dst;
	const unsigned char *s = (const unsigned char *)src;
	if (align > sizeof(void *)) align = sizeof(void *);
	for (size_t i = 0; i < n; i += align) {
		switch (align) {
		case 8: { uint64_t w; __builtin_memcpy(&w, s + i, 8); __atomic_store((uint64_t *)(void *)(d + i), &w, __ATOMIC_RELAXED); break; }
		case 4: { uint32_t w; __builtin_memcpy(&w, s + i, 4); __atomic_store((uint32_t *)(void *)(d + i), &w, __ATOMIC_RELAXED); break; }
		case 2: { uint16_t w; __builtin_memcpy(&w, s + i, 2); __atomic_store((uint16_t *)(void *)(d + i), &w, __ATOMIC_RELAXED); break; }
		default: { uint8_t w = s[i]; __atomic_store(d + i, &w, __ATOMIC_RELAXED); break; }
		}
	}
}
/* The read of a package-level let mut's place lv of type T, and its
 * store. */
#define DX_GLOAD(T, lv) ({ T dx_g_; dx_gload(&dx_g_, &(lv), sizeof(T), _Alignof(T)); dx_g_; })
#define DX_GSTORE(T, lv, v) do { T dx_g_ = (v); dx_gstore(&(lv), &dx_g_, sizeof(T), _Alignof(T)); } while (0)

typedef int64_t dx_int;
typedef uint64_t dx_uint;
/* A length, a capacity, an index: an int (SPEC §4.1), signed and 64
 * bits on every target, so that a length compares with an index as two
 * ints do. A length is never negative; an index may be, and the checks
 * below take it as unsigned, so that one comparison finds it below zero
 * or past the end. */
typedef int64_t dx_size;
typedef int64_t dx_offset;
typedef float dx_f32;
typedef double dx_f64;
/* float, the default float (SPEC §4.1): an f64, as an int is an i64. */
typedef double dx_float;
/* The 16-bit floats are their bits (docs/f16.md), in a struct so that
 * C's own operators, which would compute on the integer, do not apply.
 * Every operation goes through f32 and is rounded back, which is the
 * correctly rounded 16-bit result. */
typedef struct { uint16_t bits; } dx_f16;
typedef struct { uint16_t bits; } dx_bf16;
typedef bool dx_bool;
typedef uint32_t dx_rune;
typedef int8_t dx_i8;
typedef int16_t dx_i16;
typedef int32_t dx_i32;
typedef int64_t dx_i64;
typedef uint8_t dx_u8;
typedef uint16_t dx_u16;
typedef uint32_t dx_u32;
typedef uint64_t dx_u64;
/* A 64-bit word known to be 8-aligned, which i386 does not assume of a
 * uint64_t: an atomic on one is lock-free there too. */
typedef uint64_t dx_u64_aligned __attribute__((aligned(8)));
/* i128 and u128 are the C compiler's __int128, which no 32-bit target's
 * GCC has: there, or with DX_NO_INT128, the runtime is built without
 * them (docs/targets.md, step 5). */
#if defined(__SIZEOF_INT128__) && !defined(DX_NO_INT128)
#define DX_HAS_INT128 1
typedef __int128 dx_i128;
typedef unsigned __int128 dx_u128;
#else
/* Two words, laid out and aligned as __int128 is on a 64-bit target:
 * the low word first, two's complement across both for an i128. The
 * generated code reaches them through the dx_i128_ and dx_u128_
 * functions alone (docs/targets.md, step 5). */
typedef struct { _Alignas(16) uint64_t lo; uint64_t hi; } dx_u128;
typedef struct { _Alignas(16) uint64_t lo; uint64_t hi; } dx_i128;
#endif
typedef struct { char _; } dx_unit;

#define DX_UNUSED(x) (void)(x)

/* Allocation. A hosted build defines these as inline wrappers of the
 * C library's that the memory profiler sees (deox.h) and says so with
 * DX_ALLOC_DEFINED; otherwise they are hooks. The names malloc and
 * free below this point mean these. */
#ifndef DX_ALLOC_DEFINED
void *dx_malloc(size_t n);
void *dx_calloc(size_t count, size_t n);
void *dx_realloc(void *old, size_t n);
void dx_free(void *p);
#endif
#define malloc(n) dx_malloc(n)
#define calloc(count, n) dx_calloc(count, n)
#define realloc(p, n) dx_realloc(p, n)
#define free(p) dx_free(p)
/* Allocation that cannot fail quietly (#1594): the memory, or a panic
 * "out of memory". dx_malloc and the rest return NULL, for the few
 * places that do without what they asked for (a profile's sample, an
 * errno for the program); every other allocation is one of these, so
 * none writes through NULL. TestAllocChecked holds the runtime's C and
 * the code the compiler emits to that. A size of 0 may give NULL. */
__attribute__((noreturn)) void dx_panic_cstr(const char *msg);
static inline void *dx_xmalloc(size_t n) {
	void *p = malloc(n);
	if (__builtin_expect(p == NULL && n != 0, 0)) dx_panic_cstr("out of memory");
	return p;
}
static inline void *dx_xcalloc(size_t count, size_t n) {
	void *p = calloc(count, n);
	if (__builtin_expect(p == NULL && count != 0 && n != 0, 0)) dx_panic_cstr("out of memory");
	return p;
}
static inline void *dx_xrealloc(void *old, size_t n) {
	void *p = realloc(old, n);
	if (__builtin_expect(p == NULL && n != 0, 0)) dx_panic_cstr("out of memory");
	return p;
}
/* The same for the LLVM backend's IR, which calls a function. */
void *dx_xmalloc_ext(size_t n);
/* A test build's refusal by site (#2103): built with -DDX_TEST_ALLOC_FAIL
 * on an ELF host, every allocation the runtime makes through the names
 * above, dx_malloc and the rest, the dx_x ones, strdup and the C
 * library's own where DX_LIBC_SITE names it, is a site,
 * its function and line, kept in the section dx_asites: the table the
 * build itself makes, which a new call joins without being named.
 * $DEOX_TEST_ALLOC_SITE=FUNC[:LINE][@K[-L|!]] refuses the sites of FUNC
 * (at LINE) from their K-th call on, as the C library out of memory
 * does, or with -L from the K-th to the L-th and the later ones made,
 * or with ! the K-th alone;
 * =list prints the table, and each site the first time it is reached
 * (deox.c, dx_asite_refused; cmd/deox, TestAllocSites). No build the
 * driver makes defines the macro, and without it nothing here exists. */
#if defined(DX_TEST_ALLOC_FAIL) && defined(DX_ALLOC_DEFINED) && defined(__ELF__)
#define DX_ASITES 1
#define DX_ASITE_MAGIC 0x6574697361786400ull
typedef struct dx_asite {
	_Alignas(8) uint64_t magic;
	const char *func;
	const char *file;
	int line;
	int hits;
} dx_asite;
bool dx_asite_refused(dx_asite *s);
#define DX_ASITE_REFUSED() __extension__ ({ \
	static dx_asite dx_asite_ __attribute__((section("dx_asites"), used)) = { DX_ASITE_MAGIC, __func__, __FILE__, __LINE__, 0 }; \
	dx_asite_refused(&dx_asite_); })
/* A refused dx_x allocation panics as a refused C library's would; one
 * of no bytes is not refused, as dx_xmalloc(0) does not panic. */
__attribute__((noreturn)) static inline void *dx_asite_xrefused(void) {
	dx_panic_cstr("out of memory");
}
#define dx_malloc(n) (DX_ASITE_REFUSED() ? NULL : dx_malloc(n))
#define dx_calloc(count, n) (DX_ASITE_REFUSED() ? NULL : dx_calloc(count, n))
#define dx_realloc(p, n) (DX_ASITE_REFUSED() ? NULL : dx_realloc(p, n))
#define dx_xmalloc(n) ((n) != 0 && DX_ASITE_REFUSED() ? dx_asite_xrefused() : dx_xmalloc(n))
#define dx_xcalloc(count, n) ((count) != 0 && (n) != 0 && DX_ASITE_REFUSED() ? dx_asite_xrefused() : dx_xcalloc(count, n))
#define dx_xrealloc(p, n) ((n) != 0 && DX_ASITE_REFUSED() ? dx_asite_xrefused() : dx_xrealloc(p, n))
#undef strdup
#undef strndup
#define strdup(s) (DX_ASITE_REFUSED() ? NULL : strdup(s))
#define strndup(s, n) (DX_ASITE_REFUSED() ? NULL : strndup(s, n))
/* The C library's own allocator, called as (calloc)(...) where
 * dx_malloc's count or check must not run, or the system's map of a
 * task stack (dx_os_stack_map): still a site. */
#define DX_LIBC_SITE(call) (DX_ASITE_REFUSED() ? NULL : (call))
#else
#define DX_LIBC_SITE(call) (call)
#endif
/* The wipe (docs/secrets.md): zeros that no optimiser may drop. A
 * hook, which the hosted runtime and the freestanding one define. */
void dx_rt_wipe(void *p, dx_size n);
/* The CPU's features that std/internal/cpu asks about (docs/hwcrypto.md):
 * a word of DX_CPU_ bits, probed the first time it is read.
 * dx_cpu_probe is a hook, which the hosted runtime and the freestanding
 * one define; dx_cpu_x86 and dx_cpu_arm64_isar0 decode what amd64's
 * cpuid and arm64's ID_AA64ISAR0_EL1 say. */
enum {
	DX_CPU_AES = 1u,
	DX_CPU_CLMUL = 2u,
	DX_CPU_SHA1 = 4u,
	DX_CPU_SHA2 = 8u,
	DX_CPU_SHA512 = 16u,
	DX_CPU_SHA3 = 32u,
	DX_CPU_VAES = 64u,
	DX_CPU_VCLMUL = 128u,
	DX_CPU_AVX512 = 256u,
	DX_CPU_AVX2 = 512u,
	DX_CPU_BMI2 = 1024u,
	DX_CPU_ADX = 2048u,
};
uint64_t dx_cpu_probe(void);
uint64_t dx_cpu_word(void);
#if defined(__x86_64__) && !defined(__TINYC__)
int dx_cpu_x86_level(const char **lacks);
#endif
uint64_t dx_cpu_x86(void);
uint64_t dx_cpu_arm64_isar0(uint64_t isar0);
/* The test before a call of a @cpu function from a caller that lacks
 * some of its features: the mask of those, and what to say. */
void dx_cpu_need(uint64_t mask, const char *msg);
#define DX_CPU_NEED(mask, msg) do { if (__builtin_expect(!DX_CPU_KERNELS || (dx_cpu_word() & (mask)) != (mask), 0)) dx_panic_cstr(msg); } while (0)

/* ------------------------------------------------------------------ */
/* Counted object header                                               */

enum {
	DX_SHARED = 1u,   /* counts are atomic: the object crossed a task */
	DX_IMMORTAL = 2u, /* a literal: never counted */
	DX_BUFFERED = 4u, /* in a task's cycle-root buffer */
	DX_DEAD = 8u,     /* count hit zero; memory kept while the root buffer names it */
	DX_GRAY = 16u,    /* trial deletion colours */
	DX_WHITE = 32u,
	DX_LENT = 64u,    /* the box of an interface value that borrows a plain value: in
	                   * the lender's frame, never counted, never dropped (SPEC 3.1) */
	DX_GROW = 128u,   /* a string's buffer made to grow: its cap is the room it has */
	/* Bits 8 to 11 are the box cache's size class (DX_CLASS_MASK), and
	 * in a list's buffer, which never comes from that cache, where its
	 * header sits in its block (DX_LIST_PAD_MASK). */
	DX_DROPPED = 1u << 12,  /* the value's own drop has run (a cycle's member the
	                         * collector kept): it never runs again (SPEC 2.4) */
	DX_RELEASED = 1u << 13, /* its fields are released too (a drop that took its
	                         * receiver): the collector frees it without more */
	DX_MEMBER = 1u << 14,   /* a member of the cycle being collected; DX_WHITE is
	                         * trial deletion's colour, which a box can keep */
	DX_OFFERED = 1u << 15   /* buffered by a move's offer (dx_cbox_offer), not by a
	                         * decrement: collected after the decremented roots */
};

/* A box's count of handles is a pointer's width: no more handles than
 * addresses can exist, and a 32-bit target has its atomics of that
 * width and perhaps no wider (docs/targets.md, step 6). */
#if UINTPTR_MAX > 0xffffffffu
typedef int64_t dx_count;
#else
typedef int32_t dx_count;
#endif

/* The count of live borrows through shared handles (dx_xl_borrow): on
 * a 64-bit target 32 bits, in what was the header's padding after
 * flags, so that no program reaches it before its stack ends; a 32-bit
 * target's header has no padding, and widening it would grow every
 * box, so its count stays 16 bits, a limit SPEC §11.21 states (#2233).
 * Its top bit is DX_XL_EXCL. */
#if UINTPTR_MAX > 0xffffffffu
typedef uint32_t dx_xl_count;
#define DX_XL_EXCL 0x80000000u
#else
typedef uint16_t dx_xl_count;
#define DX_XL_EXCL 0x8000u
#endif

typedef struct dx_hdr {
	dx_count count;
	uint16_t flags;
	dx_xl_count xl; /* exclusivity: live borrows through shared handles, or DX_XL_EXCL */
} dx_hdr;
/* The layout the LLVM backend writes by hand (llvm3.go, hdrSize and
 * xlCount): two words, flags after the count, xl after flags at its
 * own alignment; the same size on both widths as before xl grew. */
_Static_assert(sizeof(dx_hdr) == 2 * sizeof(dx_count), "dx_hdr is two words");
_Static_assert(offsetof(dx_hdr, flags) == sizeof(dx_count), "dx_hdr.flags follows the count");
_Static_assert(offsetof(dx_hdr, xl) == sizeof(dx_count) + sizeof(dx_xl_count) && sizeof(dx_xl_count) == sizeof(dx_count) / 2, "dx_hdr.xl is half a word, after flags");

static inline void dx_hdr_init(dx_hdr *h) { h->count = 1; h->flags = 0; h->xl = 0; }

/* The dynamic exclusivity flag of SPEC §2.9: an object reached through
 * shared handles may be borrowed through one handle while another
 * modifies it, which no static check sees. A borrow through a handle
 * counts itself in xl for its lifetime; a modification through a handle
 * needs xl to be zero and, for the duration of a mut method call,
 * holds DX_XL_EXCL so that a borrow taken meanwhile traps. Objects a
 * a shared handle can reach never cross tasks, so none of this is atomic. */
__attribute__((noreturn)) void dx_xl_panic(void);
/* A borrow that finds the count at DX_XL_EXCL - 1 or above: held
 * exclusively, a violation, or full, which is none, since nothing was
 * modified. One test on the way that is taken; the trap tells the two
 * apart. */
__attribute__((noreturn, cold)) void dx_xl_trap(unsigned x);
static inline void dx_xl_borrow(dx_hdr *h) {
	if (__builtin_expect(h->xl >= DX_XL_EXCL - 1, 0)) dx_xl_trap(h->xl);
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

/* The sanitizer of `deox test -effects` (docs/effects.md): a count
 * moved atomically, on an object that has crossed a task, breaks
 * @realtime. Nothing in a build without it. */
#ifdef DX_EFFECTS
void dx_fx_check(unsigned eff, const char *what);
#define DX_FX_COUNT() dx_fx_check(8, "moves a shared count")
#else
#define DX_FX_COUNT() ((void)0)
#endif

static inline void dx_inc(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return;
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		DX_FX_COUNT(), __atomic_fetch_add(&h->count, 1, __ATOMIC_RELAXED);
	else
		h->count++;
}

/* dx_dec returns true when the last reference went away. */
static inline bool dx_dec(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return false;
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		return DX_FX_COUNT(), __atomic_fetch_sub(&h->count, 1, __ATOMIC_ACQ_REL) == 1;
	return --h->count == 0;
}

/* dx_iface_copy is the box of a copy of an interface value. One that owns
 * its box shares it; one that borrows a plain value has nothing to share,
 * since the value is its lender's, so the copy gets a box of its own over
 * a copy of the value. clone is the method table's, NULL for a type that
 * cannot be copied; tid its first word, whose top bit marks a forwarding
 * box (an interface value given where another is wanted, #1345). */
__attribute__((noreturn)) void dx_panic_cstr(const char *msg);
static inline dx_hdr *dx_iface_copy(dx_hdr *h, dx_hdr *(*clone)(dx_hdr *), uint64_t tid) {
	if (__builtin_expect(h->flags & DX_LENT, 0)) {
		if (clone == NULL)
			dx_panic_cstr("copy of an interface value that borrows a value whose type cannot be copied: a function that keeps the value takes it by own");
		return clone(h);
	}
	if (h->flags & DX_IMMORTAL) return h;
	if (__builtin_expect(tid >> 63, 0))
		/* A forwarding box is copied by its clone, which copies the
		 * interface value it holds: whether that one may be copied is
		 * its own box's to say, through as many layers as there are
		 * (#1497). Shared by its count, a forwarding box over a
		 * resource would give the resource two owners. */
		return clone(h);
	if (__builtin_expect(clone == NULL, 0))
		/* A box that holds a resource: what it holds is known only
		 * here, at run time, and a resource has one owner (SPEC §3,
		 * #1497). */
		dx_panic_cstr("copy of an interface value that holds a resource: a value whose type cannot be copied has one owner; move the interface value, or keep the resource behind a ref");
	if (__builtin_expect(h->flags & DX_SHARED, 0))
		__atomic_fetch_add(&h->count, 1, __ATOMIC_RELAXED);
	else
		h->count++;
	return h;
}

/* dx_iface_unique is the box a mut method changes, through an interface
 * value whose box h may be shared with copies (#1497, step 3): h itself
 * when nothing else holds it, or when it lends a plain value, which the
 * call changes in place; otherwise a new box of its own over a copy of
 * the value (clone), and the caller gives one count of h up, which its
 * other holders keep (the generated unique helper, gen.go). A frozen
 * box is never held alone. clone is NULL only for a value that cannot
 * be copied, whose box is never shared (dx_iface_copy panics). */
/* dx_iface_alone is dx_iface_unique's common case, tested where a mut
 * method is called before calling it: a box neither shared, frozen nor
 * lent, held once, is the value's own already. */
static inline bool dx_iface_alone(const dx_hdr *h) {
	return (h->flags & (DX_SHARED | DX_IMMORTAL | DX_LENT)) == 0 && h->count == 1;
}

static inline dx_hdr *dx_iface_unique(dx_hdr *h, dx_hdr *(*clone)(dx_hdr *)) {
	if (h->flags & DX_LENT) return h;
	if (!(h->flags & DX_IMMORTAL)) {
		if (__builtin_expect(h->flags & DX_SHARED, 0)) {
			if (__atomic_load_n(&h->count, __ATOMIC_ACQUIRE) == 1) return h;
		} else if (h->count == 1) {
			return h;
		}
	}
	if (clone == NULL) return h;
	return clone(h);
}

static inline void dx_share(dx_hdr *h) {
	if (h->flags & DX_IMMORTAL) return;
	/* Setting the flag is a plain store: the object is still owned by one
	 * task at this point, and the crossing itself synchronises. One that
	 * is shared already is not written again: a task it went to before
	 * may be reading its flags (dx_dec) as this one hands out another
	 * copy. */
	if (!(h->flags & DX_SHARED)) h->flags |= DX_SHARED;
}

/* dx_freeze makes h immortal: never counted again, never freed, and
 * never uniquely owned, so a change to a copy copies first. What a
 * package-level let holds is frozen once it is initialised, before any
 * task or second context runs, as a constant one is when it compiles
 * (#1575): a plain store. */
static inline void dx_freeze(dx_hdr *h) { h->flags |= DX_IMMORTAL; }

/* ------------------------------------------------------------------ */
/* Boxes: ref T, shared T, and the cycle collector (SPEC §2.4)          */

/* A box whose type can take part in a reference cycle carries a
 * descriptor right after its header; the collector finds children and
 * frees values through it. */
typedef struct dx_box_desc {
	void (*drop)(dx_hdr *);         /* the value's full drop */
	void (*drop_shallow)(dx_hdr *); /* everything but candidate children */
	void (*trace)(dx_hdr *, void (*visit)(dx_hdr *, void *), void *ctx);
	/* The three phases of a collected cycle (SPEC 2.4): the value's own
	 * drop with its fields left in place, NULL for a type with none;
	 * its fields but candidate children, without the drop; and all of
	 * its fields without the drop, for a value whose drop has run. */
	void (*user_drop)(dx_hdr *);
	void (*fields_shallow)(dx_hdr *);
	void (*fields)(dx_hdr *);
	/* The drop takes its receiver whole (let T{...} = x): it cannot
	 * leave the fields in place, and runs, fused, after the others. */
	bool consumes;
	/* The box of an interface value (dx_box_raw), not counted among the
	 * live boxes: its end does not count it out (#2010). */
	bool uncounted;
} dx_box_desc;

/* A closure's environment, behind the third word of a function value
 * { env, fn, desc } (#1995): NULL for a value with no environment of its
 * own to free (a function, a closure that captures nothing or borrows
 * from its caller's frame), else one static descriptor per environment
 * type. drop releases what the environment holds and frees it. trace and
 * drop_shallow are the collector's, as a box descriptor's, for an
 * environment whose captures can close a cycle; NULL for every other. */
typedef struct dx_fn_desc {
	void (*drop)(void *env);
	void (*trace)(void *env, void (*visit)(dx_hdr *, void *), void *ctx);
	void (*drop_shallow)(void *env);
} dx_fn_desc;

/* The descriptor of a closure that may cross tasks: one whose captures
 * are all shareable and which changes none of them (SPEC 6.3, #2222).
 * share marks what the environment holds shared, as a capture's walk
 * marks a value that crosses, so that tasks that call the closure at
 * once move those counts atomically; NULL when nothing it holds is
 * counted. The share walk reads it only where a value's type is marked
 * so, which holds such a closure or a plain one, with no descriptor:
 * every other closure keeps the three words of dx_fn_desc. */
typedef struct dx_fn_desc_shared {
	dx_fn_desc fn;
	void (*share)(void *env);
} dx_fn_desc_shared;

typedef struct dx_cbox {
	dx_hdr hdr;
	const dx_box_desc *desc;
} dx_cbox;

/* The memory of a box: dx_box_new returns n bytes with an initialised
 * header, counted among the live boxes, and dx_box_free gives back the
 * memory of one that dx_box_dead has counted out. dx_box_raw is the
 * same memory for a box that is not counted among them, the box of an
 * interface value, which its method table's drop gives back with
 * dx_box_free. A hosted build keeps a
 * cache of small blocks per thread (deox.c), and marks a block of it
 * with its size class in the header's flags; a box of the C library has
 * none. Elsewhere both are malloc and free. */
#define DX_CLASS_SHIFT 8
#define DX_CLASS_MASK (15u << DX_CLASS_SHIFT)
#ifdef DX_BOX_CACHE
dx_hdr *dx_box_new(size_t n);
dx_hdr *dx_box_raw(size_t n);
void dx_box_free(dx_hdr *h);
void dx_box_live_dec(void);
dx_size dx_box_live(void);
#else
/* Boxes allocated and not yet dead: no more than addresses, so a
 * pointer's width, which a 32-bit target's atomics have. */
extern uintptr_t dx_live_boxes;
static inline dx_hdr *dx_box_new(size_t n) {
	dx_hdr *h = malloc(n);
	if (h == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(h);
	__atomic_fetch_add(&dx_live_boxes, 1, __ATOMIC_RELAXED);
	return h;
}
static inline dx_hdr *dx_box_raw(size_t n) {
	dx_hdr *h = malloc(n);
	if (h == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(h);
	return h;
}
static inline void dx_box_free(dx_hdr *h) { free(h); }
static inline void dx_box_live_dec(void) { __atomic_fetch_sub(&dx_live_boxes, 1, __ATOMIC_RELAXED); }
static inline dx_size dx_box_live(void) { return (dx_size)__atomic_load_n(&dx_live_boxes, __ATOMIC_RELAXED); }
#endif
/* Called once the strong count of a box has hit zero and its value has
 * been dropped: frees the memory, or keeps it while the root buffer
 * names it, for the collector to free. */
void dx_box_dead(dx_hdr *h);
/* The same for a box dx_box_raw made, which was never counted in: the
 * candidate box of an interface value (#2010). */
void dx_box_dead_raw(dx_hdr *h);
/* Release a strong reference to a box that cannot be in a cycle. Returns
 * true when the caller must drop the value and then call dx_box_dead. */
static inline bool dx_box_dec(dx_hdr *h) { return dx_dec(h); }
/* Release a strong reference to a cycle-candidate box. */
void dx_cbox_release(dx_hdr *h);
void dx_cbox_zero(dx_hdr *h);
/* Offer a cycle-candidate box to the collector as a possible root, its
 * count unchanged: a visit function for a type's trace helper, called
 * right after a store of a handle a variable's last use moved into a
 * place that outlives it, which no decrement marks (#1992). It never
 * collects: past the threshold it asks, and dx_cbox_poll, after the
 * statement, collects. */
void dx_cbox_offer(dx_hdr *h, void *ctx);
void dx_cbox_poll(void);
void dx_collect_cycles(void);
dx_size dx_collect_members(void);

/* The cycle collector's buffer of candidate roots (SPEC §2.4): per
 * task in a hosted build, so that it needs no lock, and one for the one
 * context a freestanding build has. dx_current_roots is a hook. */
typedef struct dx_roots {
	dx_hdr **roots;
	dx_size nroots, croots, threshold;
	/* A collection is running: a release of one of its members only
	 * counts, and no collection starts inside it. */
	bool collecting;
	/* An offer passed the threshold: the next poll, at the end of a
	 * statement, collects (dx_cbox_poll, #1992). */
	bool pending;
} dx_roots;
dx_roots *dx_current_roots(void);
struct dx_pad;
/* A panic's cleanup: a collection whose member's drop panicked is over,
 * unless its pad, on the list pads heads, ends it (deox_core.c). */
void dx_collect_unwound(struct dx_pad *pads);
void dx_collect_over(void);

/* The cells of recursive values whose last count went while another
 * cell was being freed: freed by the outermost release, one after
 * another (deox_core.c, dx_cell_release). The list is on the stack of
 * that release; the running task, or a freestanding context, holds a
 * pointer to it while the release runs, NULL otherwise (#2078). */
typedef struct { dx_hdr *h; void (*free_cell)(dx_hdr *); } dx_cell_job;
typedef struct dx_cells {
	dx_cell_job *jobs;
	dx_size njobs, capjobs;
} dx_cells;
void dx_cells_unwound(void);
void dx_cells_abandoned(void);
/* A task's or a context's end: collections until no cycle is left, a
 * trap past DX_END_COLLECTIONS (#2045, #2047). */
void dx_collect_rounds(dx_roots *r);
void dx_collect_end(void);
extern void (*dx_end_rounds)(dx_roots *r);

/* What ffi.into_raw keeps of a shared handle for C (docs/gui.md): its
 * box, whose count it holds, and the task the count belongs to, by the
 * task's roots. ffi.from_raw takes the count back in that task only. */
typedef struct dx_raw_ref {
	void *box;
	dx_roots *task;
} dx_raw_ref;

/* A number no earlier call gave in this process (std/internal/ids). */
uint64_t dx_next_id(void);
/* ffi.Handle's table, the runtime's (deox_core.c, #2074): a number,
 * then the type key and into_raw's record under it. */
void dx_ffi_handle_put(uint64_t id, uint64_t key, dx_size raw);
bool dx_ffi_handle_get(uint64_t id, uint64_t *key, dx_size *raw);
bool dx_ffi_handle_take(uint64_t id, uint64_t *key, dx_size *raw);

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

/* Hooks: the core pushes a pad of its own around a collection's member
 * drops (deox_core.c, dx_collect_pad, #2121). */
void dx_pad_push(dx_pad *p);
void dx_pad_pop(void);
/* What the code made pushes and pops a frame's pad with: inline where
 * the runtime's header says how to reach the head of the stack of pads
 * (deox.h, deox_free.h), else these calls, which the IR always makes.
 * The order of the pads, and of the unwind, is the same either way. */
#ifndef DX_PAD_PUSH
#define DX_PAD_PUSH(p) dx_pad_push(p)
#define DX_PAD_POP() dx_pad_pop()
#endif

struct dx_string;
__attribute__((noreturn)) void dx_panic_cstr(const char *msg);
__attribute__((noreturn)) void dx_panic(struct dx_string msg);

/* The checks of the generated code: always in line, as unoptimized
 * builds would otherwise call a function for every index and every
 * + of the program. Not in a debug build (-g): unoptimized code keeps
 * every inlined local in a slot of its own, and frames that grow so
 * take recursion the main stack holds otherwise past its end. */
#if defined(__GNUC__) && !defined(DX_DEBUG)
#define DX_CHECK_FN static inline __attribute__((always_inline))
#else
#define DX_CHECK_FN static inline
#endif

/* A release build's check names the fault, and says once how to see
 * the rest: a fast or -g build gives the values and the place. */
#if defined(DX_FAST) || defined(DX_DEBUG)
#define DX_RELEASE_CHECK(msg) msg
#else
#define DX_RELEASE_CHECK(msg) msg " (deox run, or a build with -g, gives the values and the place)"
#endif

/* The most elements a collection holds: no address space has room for
 * more, so every length is at most this, and an index past a check is
 * below it. Telling the C compiler so lets it see that two indices add
 * without overflowing an int (j += i in a sieve), as two of the
 * unsigned sizes of before did. */
#define DX_LEN_MAX ((uint64_t)1 << 62)

DX_CHECK_FN void dx_bounds(dx_size i, dx_size len) {
	if (__builtin_expect((uint64_t)i >= (uint64_t)len, 0)) dx_panic_cstr(DX_RELEASE_CHECK("index out of range"));
	if ((uint64_t)len > DX_LEN_MAX) __builtin_unreachable();
}

/* Where in the source a check stands, for the panic it raises. */
typedef struct {
	const char *file;
	int line, col;
} dx_site;

/* The panics of a fast or -g build (deox.c, deox_free.c): what the
 * check saw and where. Called only from a check's failing branch. */
__attribute__((noreturn, cold)) void dx_panic_index_at(dx_size i, dx_size len, const dx_site *s);
__attribute__((noreturn, cold)) void dx_panic_slice_at(dx_size lo, dx_size hi, dx_size len, const dx_site *s);
__attribute__((noreturn, cold)) void dx_panic_shift(dx_u64 n, int bits);
__attribute__((noreturn, cold)) void dx_panic_conv_i(const char *to, long long v, const dx_site *s);
__attribute__((noreturn, cold)) void dx_panic_conv_u(const char *to, unsigned long long v, const dx_site *s);
#ifndef DX_GENERAL_REGS_ONLY
__attribute__((noreturn, cold)) void dx_panic_conv_f(const char *to, double v, const dx_site *s);
#endif
__attribute__((noreturn, cold)) void dx_panic_key_str(struct dx_string k);
__attribute__((noreturn, cold)) void dx_panic_key_int(long long k);
__attribute__((noreturn, cold)) void dx_panic_key_uint(unsigned long long k);
/* A failed assert: "assertion failed", and the message when one was
 * given, in every build. */
__attribute__((noreturn, cold)) void dx_panic_assert(struct dx_string msg);

/* A fast build (deox run, deox test) and a -g build name the index, the
 * length and the place of a failed check; a release build does not, and
 * keeps the one-argument check: carrying the index to the failing
 * branch keeps it alive beside the pointer a loop is reduced to, which
 * costs a tight indexed loop some 15% (matmul, measured), where the
 * place itself costs nothing but its record. */
#if defined(DX_FAST) || defined(DX_DEBUG)
#define DX_SITES 1
DX_CHECK_FN void dx_bounds_at(dx_size i, dx_size len, const dx_site *s) {
	if (__builtin_expect((uint64_t)i >= (uint64_t)len, 0)) dx_panic_index_at(i, len, s);
	if ((uint64_t)len > DX_LEN_MAX) __builtin_unreachable();
}
#define dx_bounds_s(i, len, site) dx_bounds_at((i), (len), (site))
#else
#define dx_bounds_s(i, len, site) dx_bounds((i), (len))
#endif

/* A length, a capacity or a count is an int, and below zero is none. */
DX_CHECK_FN void dx_len_check(dx_size n) {
	if (__builtin_expect(n < 0, 0)) dx_panic_cstr("length below zero");
}

DX_CHECK_FN void dx_slice_bounds(dx_size lo, dx_size hi, dx_size len) {
	if (__builtin_expect((uint64_t)lo > (uint64_t)hi || (uint64_t)hi > (uint64_t)len, 0)) dx_panic_cstr(DX_RELEASE_CHECK("slice bounds out of range"));
}
#ifdef DX_SITES
DX_CHECK_FN void dx_slice_bounds_at(dx_size lo, dx_size hi, dx_size len, const dx_site *s) {
	if (__builtin_expect((uint64_t)lo > (uint64_t)hi || (uint64_t)hi > (uint64_t)len, 0)) dx_panic_slice_at(lo, hi, len, s);
}
#define dx_slice_s(lo, hi, len, site) dx_slice_bounds_at((lo), (hi), (len), (site))
#else
#define dx_slice_s(lo, hi, len, site) dx_slice_bounds((lo), (hi), (len))
#endif
#ifdef DX_SITES
#define DX_CONV_FAIL(msg, sited) sited
#else
#define DX_CONV_FAIL(msg, sited) dx_panic(msg)
#endif
#ifdef DX_SITES
#define DX_SHIFT_PANIC(n, bits) dx_panic_shift((dx_u64)(n), (bits))
#else
#define DX_SHIFT_PANIC(n, bits) dx_panic_cstr(DX_RELEASE_CHECK("shift count out of range"))
#endif

#define DX_ARITH(T, NAME, OP, BUILTIN)                                              \
	DX_CHECK_FN T NAME(T a, T b) {                                                  \
		T r;                                                                        \
		if (__builtin_expect(BUILTIN(a, b, &r), 0)) dx_panic_cstr("integer overflow in " #OP); \
		return r;                                                                   \
	}
/* U is the unsigned type of T's width: a left shift is done there, so
 * that no bit shifted out of a signed value is undefined. */
#define DX_INT_OPS(T, S, U)                                         \
	DX_ARITH(T, dx_add_##S, +, __builtin_add_overflow)              \
	DX_ARITH(T, dx_sub_##S, -, __builtin_sub_overflow)              \
	DX_CHECK_FN T dx_div_##S(T a, T b) {                            \
		if (__builtin_expect(b == 0, 0)) dx_panic_cstr("division by zero"); \
		if ((T)-1 < (T)0 && a == (T)((U)1 << (sizeof(T) * 8 - 1)) && b == (T)-1) \
			dx_panic_cstr("integer overflow in /");                 \
		return a / b;                                               \
	}                                                               \
	DX_CHECK_FN T dx_rem_##S(T a, T b) {                            \
		if (__builtin_expect(b == 0, 0)) dx_panic_cstr("division by zero"); \
		if ((T)-1 < (T)0 && a == (T)((U)1 << (sizeof(T) * 8 - 1)) && b == (T)-1) return 0; \
		return a % b;                                               \
	}                                                               \
	DX_CHECK_FN T dx_shl_##S(T a, dx_uint n) {                      \
		if (__builtin_expect(n >= sizeof(T) * 8, 0)) DX_SHIFT_PANIC(n, (int)sizeof(T) * 8); \
		return (T)((U)a << n);                                      \
	}                                                               \
	DX_CHECK_FN T dx_shr_##S(T a, dx_uint n) {                      \
		if (__builtin_expect(n >= sizeof(T) * 8, 0)) DX_SHIFT_PANIC(n, (int)sizeof(T) * 8); \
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
#if defined(DX_HAS_INT128)
DX_INT(dx_u128, u128, dx_u128)
DX_INT_OPS(dx_i128, i128, dx_u128)
#endif

#if defined(DX_HAS_INT128)
/* The product of two i128 and whether it left the type's range. Not
 * __builtin_mul_overflow: for a signed 128-bit multiply clang calls
 * __muloti4 on arm64, which libgcc does not have. The magnitudes are
 * multiplied unsigned, which every compiler does in line, and the
 * product compared with the bound its sign allows. */
DX_CHECK_FN bool dx_mul_overflow_i128(dx_i128 a, dx_i128 b, dx_i128 *r) {
	dx_u128 ua = a < 0 ? (dx_u128)0 - (dx_u128)a : (dx_u128)a;
	dx_u128 ub = b < 0 ? (dx_u128)0 - (dx_u128)b : (dx_u128)b;
	dx_u128 p;
	bool over = __builtin_mul_overflow(ua, ub, &p);
	*r = (dx_i128)((dx_u128)a * (dx_u128)b);
	return over || p > ((dx_u128)1 << 127) - ((a < 0) == (b < 0));
}
DX_CHECK_FN dx_i128 dx_mul_i128(dx_i128 a, dx_i128 b) {
	dx_i128 r;
	if (__builtin_expect(dx_mul_overflow_i128(a, b, &r), 0)) dx_panic_cstr("integer overflow in *");
	return r;
}
#endif

/* a to the power n by squaring, and whether it left T's range: the
 * low bits are right either way. Once a square overflows the power
 * does too, as its magnitude is at least the square's. */
#define DX_POW(T, S, MULO)                                                \
	static inline bool dx_pow_overflow_##S(T a, dx_u64 n, T *r) {         \
		T p = 1;                                                          \
		bool over = false;                                                \
		while (n) {                                                       \
			if (n & 1) over |= MULO(p, a, &p);                            \
			n >>= 1;                                                      \
			if (n) over |= MULO(a, a, &a);                                \
		}                                                                 \
		*r = p;                                                           \
		return over;                                                      \
	}                                                                     \
	static inline T dx_pow_##S(T a, dx_u64 n) {                           \
		T r;                                                              \
		if (__builtin_expect(dx_pow_overflow_##S(a, n, &r), 0)) dx_panic_cstr("integer overflow in pow"); \
		return r;                                                         \
	}
DX_POW(dx_int, int, __builtin_mul_overflow)
DX_POW(dx_uint, uint, __builtin_mul_overflow)
DX_POW(dx_size, size, __builtin_mul_overflow)
DX_POW(dx_offset, offset, __builtin_mul_overflow)
DX_POW(dx_i8, i8, __builtin_mul_overflow)
DX_POW(dx_i16, i16, __builtin_mul_overflow)
DX_POW(dx_i32, i32, __builtin_mul_overflow)
DX_POW(dx_i64, i64, __builtin_mul_overflow)
DX_POW(dx_u8, u8, __builtin_mul_overflow)
DX_POW(dx_u16, u16, __builtin_mul_overflow)
DX_POW(dx_u32, u32, __builtin_mul_overflow)
DX_POW(dx_u64, u64, __builtin_mul_overflow)
#if defined(DX_HAS_INT128)
DX_POW(dx_u128, u128, __builtin_mul_overflow)
DX_POW(dx_i128, i128, dx_mul_overflow_i128)
#endif

/* An unsigned 128-bit value as two words, for the runtime's own wide
 * arithmetic (the float parser, the freestanding fma), which is then
 * the same code with __int128 and without it. A shift by 128 or more
 * gives 0, and a mask of 128 bits or more is every bit. */
typedef struct { uint64_t hi, lo; } dx_w128;
static inline dx_w128 dx_w128_of(uint64_t lo) { dx_w128 r = { 0, lo }; return r; }
static inline bool dx_w128_is_zero(dx_w128 x) { return (x.hi | x.lo) == 0; }
static inline dx_w128 dx_w128_or(dx_w128 a, dx_w128 b) { dx_w128 r = { a.hi | b.hi, a.lo | b.lo }; return r; }
static inline dx_w128 dx_w128_and(dx_w128 a, dx_w128 b) { dx_w128 r = { a.hi & b.hi, a.lo & b.lo }; return r; }
static inline dx_w128 dx_w128_shl(dx_w128 x, int n) {
	dx_w128 r = { 0, 0 };
	if (n == 0) return x;
	if (n < 64) {
		r.hi = x.hi << n | x.lo >> (64 - n);
		r.lo = x.lo << n;
	} else if (n < 128) {
		r.hi = x.lo << (n - 64);
	}
	return r;
}
static inline dx_w128 dx_w128_shr(dx_w128 x, int n) {
	dx_w128 r = { 0, 0 };
	if (n == 0) return x;
	if (n < 64) {
		r.lo = x.lo >> n | x.hi << (64 - n);
		r.hi = x.hi >> n;
	} else if (n < 128) {
		r.lo = x.hi >> (n - 64);
	}
	return r;
}
/* The n low bits. */
static inline dx_w128 dx_w128_mask(int n) {
	dx_w128 r = { ~(uint64_t)0, ~(uint64_t)0 };
	if (n >= 128) return r;
	return dx_w128_shr(r, 128 - n);
}
static inline dx_w128 dx_w128_add(dx_w128 a, dx_w128 b) {
	dx_w128 r = { a.hi + b.hi, a.lo + b.lo };
	r.hi += r.lo < a.lo;
	return r;
}
static inline dx_w128 dx_w128_sub(dx_w128 a, dx_w128 b) {
	dx_w128 r = { a.hi - b.hi - (a.lo < b.lo), a.lo - b.lo };
	return r;
}
static inline int dx_w128_cmp(dx_w128 a, dx_w128 b) {
	if (a.hi != b.hi) return a.hi < b.hi ? -1 : 1;
	return a.lo < b.lo ? -1 : a.lo > b.lo;
}
/* The number of significant bits: 0 for 0. */
static inline int dx_w128_bits(dx_w128 x) {
	if (x.hi) return 128 - __builtin_clzll(x.hi);
	return x.lo ? 64 - __builtin_clzll(x.lo) : 0;
}
/* The full product of two words, from the four 32-bit partial ones. */
static inline dx_w128 dx_w128_mul(uint64_t a, uint64_t b) {
	uint64_t al = (uint32_t)a, ah = a >> 32, bl = (uint32_t)b, bh = b >> 32;
	uint64_t ll = al * bl, lh = al * bh, hl = ah * bl, hh = ah * bh;
	uint64_t mid = (ll >> 32) + (uint32_t)lh + (uint32_t)hl;
	dx_w128 r = { hh + (lh >> 32) + (hl >> 32) + (mid >> 32), (mid << 32) | (uint32_t)ll };
	return r;
}

/* With __int128 each function below is an operator or two, and it is
 * always inlined: a test binary is built at -O0 (target.FastLevel),
 * where a call per 128-bit operation made std/math/bigint's tests twice
 * as slow as the operators the generated code spelled before. */
#if defined(DX_HAS_INT128) && defined(__GNUC__)
#define DX_W128_FN static inline __attribute__((always_inline))
#else
#define DX_W128_FN static inline
#endif

/* The 128-bit integers as the generated code computes with them: the
 * same functions with __int128 and without it, where i128 and u128 are
 * two words and every operation is spelled out. */
#if defined(DX_HAS_INT128)
DX_W128_FN dx_u128 dx_u128_make(uint64_t hi, uint64_t lo) { return ((dx_u128)hi << 64) | lo; }
DX_W128_FN dx_i128 dx_i128_make(uint64_t hi, uint64_t lo) { return (dx_i128)dx_u128_make(hi, lo); }
DX_W128_FN uint64_t dx_u128_lo(dx_u128 x) { return (uint64_t)x; }
DX_W128_FN uint64_t dx_u128_hi(dx_u128 x) { return (uint64_t)(x >> 64); }
DX_W128_FN uint64_t dx_i128_lo(dx_i128 x) { return (uint64_t)x; }
DX_W128_FN uint64_t dx_i128_hi(dx_i128 x) { return (uint64_t)((dx_u128)x >> 64); }
#else
DX_W128_FN dx_u128 dx_u128_make(uint64_t hi, uint64_t lo) { dx_u128 r; r.lo = lo; r.hi = hi; return r; }
DX_W128_FN dx_i128 dx_i128_make(uint64_t hi, uint64_t lo) { dx_i128 r; r.lo = lo; r.hi = hi; return r; }
DX_W128_FN uint64_t dx_u128_lo(dx_u128 x) { return x.lo; }
DX_W128_FN uint64_t dx_u128_hi(dx_u128 x) { return x.hi; }
DX_W128_FN uint64_t dx_i128_lo(dx_i128 x) { return x.lo; }
DX_W128_FN uint64_t dx_i128_hi(dx_i128 x) { return x.hi; }
#endif

/* A constant of two halves, which a static initializer may hold. */
#if defined(DX_HAS_INT128)
#define DX_U128_LIT(hi, lo) ((dx_u128)(((dx_u128)(hi) << 64) | (dx_u128)(lo)))
#define DX_I128_LIT(hi, lo) ((dx_i128)DX_U128_LIT(hi, lo))
#else
#define DX_U128_LIT(hi, lo) ((dx_u128){ (lo), (hi) })
#define DX_I128_LIT(hi, lo) ((dx_i128){ (lo), (hi) })
#endif

/* A shift's count, of any integer type, as the dx_shl_ and dx_shr_
 * functions take it: a 128-bit count by its low word, as C's conversion
 * keeps it. Without __int128 the count's type picks the function. */
#if defined(DX_HAS_INT128)
#define DX_COUNT(n) ((dx_uint)(n))
#else
DX_W128_FN dx_uint dx_u128_count_(dx_u128 n) { return n.lo; }
DX_W128_FN dx_uint dx_i128_count_(dx_i128 n) { return n.lo; }
DX_W128_FN dx_uint dx_uint_count_(dx_uint n) { return n; }
#define DX_COUNT(n) _Generic((n), dx_u128: dx_u128_count_, dx_i128: dx_i128_count_, default: dx_uint_count_)(n)
#endif

/* Conversions: from a 64-bit integer as C converts, sign-extended from
 * a signed one; between i128 and u128 the same bits. */
DX_W128_FN dx_u128 dx_u128_of_u64(uint64_t v) { return dx_u128_make(0, v); }
DX_W128_FN dx_u128 dx_u128_of_i64(int64_t v) { return dx_u128_make(v < 0 ? ~(uint64_t)0 : 0, (uint64_t)v); }
DX_W128_FN dx_i128 dx_i128_of_u64(uint64_t v) { return dx_i128_make(0, v); }
DX_W128_FN dx_i128 dx_i128_of_i64(int64_t v) { return dx_i128_make(v < 0 ? ~(uint64_t)0 : 0, (uint64_t)v); }
DX_W128_FN dx_i128 dx_i128_of_u128(dx_u128 v) { return dx_i128_make(dx_u128_hi(v), dx_u128_lo(v)); }
DX_W128_FN dx_u128 dx_u128_of_i128(dx_i128 v) { return dx_u128_make(dx_i128_hi(v), dx_i128_lo(v)); }
DX_W128_FN bool dx_i128_neg(dx_i128 x) { return (int64_t)dx_i128_hi(x) < 0; }

#if defined(DX_HAS_INT128)
DX_W128_FN int dx_u128_cmp(dx_u128 a, dx_u128 b) { return a < b ? -1 : a > b; }
DX_W128_FN int dx_i128_cmp(dx_i128 a, dx_i128 b) { return a < b ? -1 : a > b; }
#define DX_W128_BIN(T, NAME, OP) DX_W128_FN T NAME(T a, T b) { return (T)((dx_u128)a OP (dx_u128)b); }
#else
DX_W128_FN int dx_u128_cmp(dx_u128 a, dx_u128 b) {
	if (a.hi != b.hi) return a.hi < b.hi ? -1 : 1;
	return a.lo < b.lo ? -1 : a.lo > b.lo;
}
DX_W128_FN int dx_i128_cmp(dx_i128 a, dx_i128 b) {
	if (a.hi != b.hi) return (int64_t)a.hi < (int64_t)b.hi ? -1 : 1;
	return a.lo < b.lo ? -1 : a.lo > b.lo;
}
#define DX_W128_BIN(T, NAME, OP) DX_W128_FN T NAME(T a, T b) { T r; r.lo = a.lo OP b.lo; r.hi = a.hi OP b.hi; return r; }
#endif
DX_W128_BIN(dx_u128, dx_u128_and, &)
DX_W128_BIN(dx_u128, dx_u128_or, |)
DX_W128_BIN(dx_u128, dx_u128_xor, ^)
DX_W128_BIN(dx_i128, dx_i128_and, &)
DX_W128_BIN(dx_i128, dx_i128_or, |)
DX_W128_BIN(dx_i128, dx_i128_xor, ^)
DX_W128_FN dx_u128 dx_u128_not(dx_u128 a) { return dx_u128_make(~dx_u128_hi(a), ~dx_u128_lo(a)); }
DX_W128_FN dx_i128 dx_i128_not(dx_i128 a) { return dx_i128_make(~dx_i128_hi(a), ~dx_i128_lo(a)); }

/* Arithmetic modulo 2^128, which is i128's two's complement too. */
#if defined(DX_HAS_INT128)
DX_W128_FN dx_u128 dx_u128_wadd(dx_u128 a, dx_u128 b) { return a + b; }
DX_W128_FN dx_u128 dx_u128_wsub(dx_u128 a, dx_u128 b) { return a - b; }
DX_W128_FN dx_u128 dx_u128_wmul(dx_u128 a, dx_u128 b) { return a * b; }
/* Shifts by n below 128. */
DX_W128_FN dx_u128 dx_u128_lsl(dx_u128 a, unsigned n) { return a << n; }
DX_W128_FN dx_u128 dx_u128_lsr(dx_u128 a, unsigned n) { return a >> n; }
DX_W128_FN dx_i128 dx_i128_asr(dx_i128 a, unsigned n) { return a >> n; }
#else
DX_W128_FN dx_u128 dx_u128_wadd(dx_u128 a, dx_u128 b) {
	dx_u128 r;
	r.lo = a.lo + b.lo;
	r.hi = a.hi + b.hi + (r.lo < a.lo);
	return r;
}
DX_W128_FN dx_u128 dx_u128_wsub(dx_u128 a, dx_u128 b) {
	dx_u128 r;
	r.lo = a.lo - b.lo;
	r.hi = a.hi - b.hi - (a.lo < b.lo);
	return r;
}
DX_W128_FN dx_u128 dx_u128_wmul(dx_u128 a, dx_u128 b) {
	dx_w128 p = dx_w128_mul(a.lo, b.lo);
	return dx_u128_make(p.hi + a.lo * b.hi + a.hi * b.lo, p.lo);
}
DX_W128_FN dx_u128 dx_u128_lsl(dx_u128 a, unsigned n) {
	dx_w128 w = { a.hi, a.lo };
	w = dx_w128_shl(w, (int)n);
	return dx_u128_make(w.hi, w.lo);
}
DX_W128_FN dx_u128 dx_u128_lsr(dx_u128 a, unsigned n) {
	dx_w128 w = { a.hi, a.lo };
	w = dx_w128_shr(w, (int)n);
	return dx_u128_make(w.hi, w.lo);
}
DX_W128_FN dx_i128 dx_i128_asr(dx_i128 a, unsigned n) {
	dx_u128 r = dx_u128_lsr(dx_u128_of_i128(a), n);
	if (n > 0 && dx_i128_neg(a)) r = dx_u128_or(r, dx_u128_not(dx_u128_lsr(dx_u128_make(~(uint64_t)0, ~(uint64_t)0), n)));
	return dx_i128_of_u128(r);
}
#endif
DX_W128_FN dx_i128 dx_i128_wadd(dx_i128 a, dx_i128 b) { return dx_i128_of_u128(dx_u128_wadd(dx_u128_of_i128(a), dx_u128_of_i128(b))); }
DX_W128_FN dx_i128 dx_i128_wsub(dx_i128 a, dx_i128 b) { return dx_i128_of_u128(dx_u128_wsub(dx_u128_of_i128(a), dx_u128_of_i128(b))); }
DX_W128_FN dx_i128 dx_i128_wmul(dx_i128 a, dx_i128 b) { return dx_i128_of_u128(dx_u128_wmul(dx_u128_of_i128(a), dx_u128_of_i128(b))); }
DX_W128_FN dx_u128 dx_u128_wneg(dx_u128 a) { return dx_u128_wsub(dx_u128_of_u64(0), a); }
DX_W128_FN dx_i128 dx_i128_lsl(dx_i128 a, unsigned n) { return dx_i128_of_u128(dx_u128_lsl(dx_u128_of_i128(a), n)); }

#if !defined(DX_HAS_INT128)
/* What __builtin_*_overflow and the operators give with __int128. */
static inline bool dx_add_overflow_u128(dx_u128 a, dx_u128 b, dx_u128 *r) {
	*r = dx_u128_wadd(a, b);
	return dx_u128_cmp(*r, a) < 0;
}
static inline bool dx_sub_overflow_u128(dx_u128 a, dx_u128 b, dx_u128 *r) {
	*r = dx_u128_wsub(a, b);
	return dx_u128_cmp(a, b) < 0;
}
static inline bool dx_mul_overflow_u128(dx_u128 a, dx_u128 b, dx_u128 *r) {
	*r = dx_u128_wmul(a, b);
	if (a.hi != 0 && b.hi != 0) return true;
	/* One high word at most: its cross product and the carry into it. */
	dx_w128 c = dx_w128_mul(a.hi | b.hi, a.hi ? b.lo : a.lo);
	if (c.hi != 0) return true;
	dx_w128 p = dx_w128_mul(a.lo, b.lo);
	return p.hi + c.lo < p.hi;
}
static inline bool dx_add_overflow_i128(dx_i128 a, dx_i128 b, dx_i128 *r) {
	*r = dx_i128_wadd(a, b);
	return dx_i128_neg(a) == dx_i128_neg(b) && dx_i128_neg(*r) != dx_i128_neg(a);
}
static inline bool dx_sub_overflow_i128(dx_i128 a, dx_i128 b, dx_i128 *r) {
	*r = dx_i128_wsub(a, b);
	return dx_i128_neg(a) != dx_i128_neg(b) && dx_i128_neg(*r) != dx_i128_neg(a);
}
static inline dx_u128 dx_i128_mag_(dx_i128 a) {
	return dx_i128_neg(a) ? dx_u128_wneg(dx_u128_of_i128(a)) : dx_u128_of_i128(a);
}
static inline bool dx_mul_overflow_i128(dx_i128 a, dx_i128 b, dx_i128 *r) {
	dx_u128 p;
	bool over = dx_mul_overflow_u128(dx_i128_mag_(a), dx_i128_mag_(b), &p);
	*r = dx_i128_wmul(a, b);
	/* 2^127 - 1, or 2^127 for a negative product. */
	dx_u128 bound = dx_u128_make(UINT64_C(1) << 63, 0);
	if (dx_i128_neg(a) == dx_i128_neg(b)) bound = dx_u128_wsub(bound, dx_u128_of_u64(1));
	return over || dx_u128_cmp(p, bound) > 0;
}
/* The quotient and remainder of a by b, b not zero: a bit at a time. */
static inline dx_u128 dx_u128_divmod(dx_u128 a, dx_u128 b, dx_u128 *rem) {
	dx_u128 q = dx_u128_of_u64(0), r = dx_u128_of_u64(0);
	if (a.hi == 0 && b.hi == 0) {
		*rem = dx_u128_of_u64(a.lo % b.lo);
		return dx_u128_of_u64(a.lo / b.lo);
	}
	for (int i = 127; i >= 0; i--) {
		r = dx_u128_lsl(r, 1);
		r.lo |= (i >= 64 ? a.hi >> (i - 64) : a.lo >> i) & 1;
		if (dx_u128_cmp(r, b) >= 0) {
			r = dx_u128_wsub(r, b);
			if (i >= 64) q.hi |= UINT64_C(1) << (i - 64);
			else q.lo |= UINT64_C(1) << i;
		}
	}
	*rem = r;
	return q;
}
#define DX_W128_CHECKED(S, OP, NAME)                                         \
	static inline dx_##S dx_##NAME##_##S(dx_##S a, dx_##S b) {               \
		dx_##S r;                                                            \
		if (__builtin_expect(dx_##NAME##_overflow_##S(a, b, &r), 0)) dx_panic_cstr("integer overflow in " #OP); \
		return r;                                                            \
	}
DX_W128_CHECKED(u128, +, add)
DX_W128_CHECKED(u128, -, sub)
DX_W128_CHECKED(u128, *, mul)
DX_W128_CHECKED(i128, +, add)
DX_W128_CHECKED(i128, -, sub)
DX_W128_CHECKED(i128, *, mul)
static inline dx_u128 dx_div_u128(dx_u128 a, dx_u128 b) {
	dx_u128 r;
	if (__builtin_expect((b.hi | b.lo) == 0, 0)) dx_panic_cstr("division by zero");
	return dx_u128_divmod(a, b, &r);
}
static inline dx_u128 dx_rem_u128(dx_u128 a, dx_u128 b) {
	dx_u128 r;
	if (__builtin_expect((b.hi | b.lo) == 0, 0)) dx_panic_cstr("division by zero");
	dx_u128_divmod(a, b, &r);
	return r;
}
static inline bool dx_i128_is_min_(dx_i128 a) { return a.hi == UINT64_C(1) << 63 && a.lo == 0; }
static inline bool dx_i128_is_m1_(dx_i128 b) { return (b.hi & b.lo) == ~(uint64_t)0; }
/* Truncated toward zero, the remainder with the dividend's sign, as C
 * divides. */
static inline dx_i128 dx_div_i128(dx_i128 a, dx_i128 b) {
	if (__builtin_expect((b.hi | b.lo) == 0, 0)) dx_panic_cstr("division by zero");
	if (dx_i128_is_min_(a) && dx_i128_is_m1_(b)) dx_panic_cstr("integer overflow in /");
	dx_u128 r, q = dx_u128_divmod(dx_i128_mag_(a), dx_i128_mag_(b), &r);
	return dx_i128_of_u128(dx_i128_neg(a) != dx_i128_neg(b) ? dx_u128_wneg(q) : q);
}
static inline dx_i128 dx_rem_i128(dx_i128 a, dx_i128 b) {
	if (__builtin_expect((b.hi | b.lo) == 0, 0)) dx_panic_cstr("division by zero");
	if (dx_i128_is_min_(a) && dx_i128_is_m1_(b)) return dx_i128_of_u64(0);
	dx_u128 r;
	dx_u128_divmod(dx_i128_mag_(a), dx_i128_mag_(b), &r);
	return dx_i128_of_u128(dx_i128_neg(a) ? dx_u128_wneg(r) : r);
}
DX_CHECK_FN dx_u128 dx_shl_u128(dx_u128 a, dx_uint n) {
	if (__builtin_expect(n >= 128, 0)) DX_SHIFT_PANIC(n, 128);
	return dx_u128_lsl(a, (unsigned)n);
}
DX_CHECK_FN dx_u128 dx_shr_u128(dx_u128 a, dx_uint n) {
	if (__builtin_expect(n >= 128, 0)) DX_SHIFT_PANIC(n, 128);
	return dx_u128_lsr(a, (unsigned)n);
}
DX_CHECK_FN dx_i128 dx_shl_i128(dx_i128 a, dx_uint n) {
	if (__builtin_expect(n >= 128, 0)) DX_SHIFT_PANIC(n, 128);
	return dx_i128_lsl(a, (unsigned)n);
}
DX_CHECK_FN dx_i128 dx_shr_i128(dx_i128 a, dx_uint n) {
	if (__builtin_expect(n >= 128, 0)) DX_SHIFT_PANIC(n, 128);
	return dx_i128_asr(a, (unsigned)n);
}
#define DX_W128_POW(S)                                                      \
	static inline bool dx_pow_overflow_##S(dx_##S a, dx_u64 n, dx_##S *r) {  \
		dx_##S p = dx_##S##_of_u64(1);                                      \
		bool over = false;                                                  \
		while (n) {                                                         \
			if (n & 1) over |= dx_mul_overflow_##S(p, a, &p);               \
			n >>= 1;                                                        \
			if (n) over |= dx_mul_overflow_##S(a, a, &a);                   \
		}                                                                   \
		*r = p;                                                             \
		return over;                                                        \
	}                                                                       \
	static inline dx_##S dx_pow_##S(dx_##S a, dx_u64 n) {                   \
		dx_##S r;                                                           \
		if (__builtin_expect(dx_pow_overflow_##S(a, n, &r), 0)) dx_panic_cstr("integer overflow in pow"); \
		return r;                                                           \
	}
DX_W128_POW(u128)
DX_W128_POW(i128)
#else
#define dx_add_overflow_u128(a, b, r) __builtin_add_overflow(a, b, r)
#define dx_sub_overflow_u128(a, b, r) __builtin_sub_overflow(a, b, r)
#define dx_mul_overflow_u128(a, b, r) __builtin_mul_overflow(a, b, r)
#define dx_add_overflow_i128(a, b, r) __builtin_add_overflow(a, b, r)
#define dx_sub_overflow_i128(a, b, r) __builtin_sub_overflow(a, b, r)
#endif

/* To and from the floats, rounded to nearest as C converts. Without
 * __int128 the top 64 bits are converted, the rest kept as a sticky
 * bit below them (enough for both widths' rounding), and the result
 * scaled by a power of two, which is exact. From a float the value is
 * in range: the conversion's check comes first. */
#if defined(DX_HAS_INT128)
static inline double dx_u128_to_f64(dx_u128 x) { return (double)x; }
static inline double dx_i128_to_f64(dx_i128 x) { return (double)x; }
static inline float dx_u128_to_f32(dx_u128 x) { return (float)x; }
static inline float dx_i128_to_f32(dx_i128 x) { return (float)x; }
static inline dx_u128 dx_u128_of_f64(double v) { return (dx_u128)v; }
static inline dx_i128 dx_i128_of_f64(double v) { return (dx_i128)v; }
#else
/* x as m * 2^k, m of 64 bits at most with a sticky bit. */
static inline uint64_t dx_u128_top_(dx_u128 x, int *k) {
	*k = 0;
	if (x.hi == 0) return x.lo;
	int s = 64 - __builtin_clzll(x.hi);
	*k = s;
	uint64_t m = s == 64 ? x.hi : (x.hi << (64 - s)) | (x.lo >> s);
	uint64_t rest = s == 64 ? x.lo : x.lo << (64 - s);
	return m | (rest != 0);
}
static inline double dx_pow2_f64_(int k) {
	union { uint64_t u; double f; } b = { (uint64_t)(k + 1023) << 52 };
	return b.f;
}
static inline double dx_u128_to_f64(dx_u128 x) {
	int k;
	uint64_t m = dx_u128_top_(x, &k);
	return (double)m * dx_pow2_f64_(k);
}
static inline float dx_u128_to_f32(dx_u128 x) {
	int k;
	uint64_t m = dx_u128_top_(x, &k);
	return (float)m * (float)dx_pow2_f64_(k);
}
static inline double dx_i128_to_f64(dx_i128 x) {
	return dx_i128_neg(x) ? -dx_u128_to_f64(dx_i128_mag_(x)) : dx_u128_to_f64(dx_u128_of_i128(x));
}
static inline float dx_i128_to_f32(dx_i128 x) {
	return dx_i128_neg(x) ? -dx_u128_to_f32(dx_i128_mag_(x)) : dx_u128_to_f32(dx_u128_of_i128(x));
}
static inline dx_u128 dx_u128_of_f64(double v) {
	if (v < 0x1p64) return dx_u128_of_u64((uint64_t)v);
	union { double f; uint64_t u; } b = { v };
	int e = (int)((b.u >> 52) & 0x7ff) - 1075;
	return dx_u128_lsl(dx_u128_of_u64((b.u & ((UINT64_C(1) << 52) - 1)) | (UINT64_C(1) << 52)), (unsigned)e);
}
static inline dx_i128 dx_i128_of_f64(double v) {
	if (v < 0) return dx_i128_of_u128(dx_u128_wneg(dx_u128_of_f64(-v)));
	return dx_i128_of_u128(dx_u128_of_f64(v));
}
#endif
static inline dx_u128 dx_u128_of_f32(float v) { return dx_u128_of_f64(v); }
static inline dx_i128 dx_i128_of_f32(float v) { return dx_i128_of_f64(v); }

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
	/* The bytes there is room for, the NUL apart; meant only under
	 * DX_GROW, which every other buffer is made without. */
	dx_size cap;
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
static inline void dx_str_freeze(dx_string s) { dx_freeze(&s.buf->hdr); }
static inline dx_string dx_str_slice(dx_string s, dx_size lo, dx_size hi) {
	dx_slice_bounds(lo, hi, s.len);
	return (dx_string){s.buf, s.off + lo, hi - lo};
}
static inline dx_u8 dx_str_at(dx_string s, dx_size i) {
	dx_bounds(i, s.len);
	return (dx_u8)s.buf->data[s.off + i];
}
#ifdef DX_SITES
static inline dx_string dx_str_slice_at(dx_string s, dx_size lo, dx_size hi, const dx_site *site) {
	dx_slice_bounds_at(lo, hi, s.len, site);
	return (dx_string){s.buf, s.off + lo, hi - lo};
}
static inline dx_u8 dx_str_at_at(dx_string s, dx_size i, const dx_site *site) {
	dx_bounds_at(i, s.len, site);
	return (dx_u8)s.buf->data[s.off + i];
}
#define dx_str_slice_s(s, lo, hi, site) dx_str_slice_at((s), (lo), (hi), (site))
#define dx_str_at_s(s, i, site) dx_str_at_at((s), (i), (site))
#else
#define dx_str_slice_s(s, lo, hi, site) dx_str_slice((s), (lo), (hi))
#define dx_str_at_s(s, i, site) dx_str_at((s), (i))
#endif
dx_string dx_str_concat(dx_string a, dx_string b);
/* Byte offset of sub in s, or -1. */
/* Sixteen bytes at a time: NEON on arm64, SSE2 on x86-64 (both are
 * baseline), a scalar loop elsewhere. dx_vec_eq_mask returns a bit per
 * lane where the block equals the byte: on x86 one bit per lane, on
 * arm64 four bits per lane (a narrowing shift of the comparison), which
 * DX_VEC_LANE_SHIFT accounts for. A freestanding build may say
 * DX_NO_VEC, as a kernel that keeps vector registers for itself does;
 * gcc's SSE2 header needs the C library's, so a freestanding gcc build
 * on x86-64 takes the scalar loop too. */
#if defined(DX_NO_VEC)
#define DX_VEC 0
#elif defined(__aarch64__)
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
#elif defined(__x86_64__) && (__STDC_HOSTED__ || defined(__clang__))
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

#if DX_VEC
/* dx_str_scan8, 4 and 2 are the vector part of dx_str_index for a
 * needle of at least eight, four and two bytes: blocks of sixteen
 * positions from *at, each tested for the bytes c1 and c2 at p1 and
 * p2 of the needle. A position where both match is first compared
 * over the needle's first word, in place: where the two bytes are
 * common in the haystack (a separator at each end of the needle, in a
 * text of fields), most positions stop there, and a call to memcmp for
 * each cost more than the scan. A block is scanned while each of its
 * positions has the needle's length after it, so no position is
 * tested for that. They return the first occurrence, or -1 with *at
 * the first position not scanned. Each is a function of its own and
 * is not inlined, so that its loop has the registers to itself: inside
 * dx_str_index gcc kept half of the loop's values on the stack. */
#if DX_VEC_LANE_SHIFT == 0
#define DX_VEC_NEXT(mask, lane) ((mask) & ((mask) - 1))
#else
#define DX_VEC_NEXT(mask, lane) ((mask) & ~(DX_VEC_LANE_BITS << ((lane) << DX_VEC_LANE_SHIFT)))
#endif
#define DX_STR_SCAN(NAME, T, REST) \
	static __attribute__((noinline, unused)) dx_offset NAME(const unsigned char *d, dx_size n, const unsigned char *p, dx_size m, dx_size p1, dx_size p2, dx_size *at) { \
		dx_vec c1 = dx_vec_splat(p[p1]), c2 = dx_vec_splat(p[p2]); \
		dx_size i = *at; \
		T head; \
		__builtin_memcpy(&head, p, sizeof head); \
		for (; i + 16 + m <= n; i += 16) { \
			uint64_t mask = dx_vec_eq2_mask(dx_vec_load(d + i + p1), c1, dx_vec_load(d + i + p2), c2); \
			while (mask != 0) { \
				dx_size lane = (dx_size)(__builtin_ctzll(mask) >> DX_VEC_LANE_SHIFT); \
				const unsigned char *q = d + i + lane; \
				T w; \
				__builtin_memcpy(&w, q, sizeof w); \
				if (w == head && (REST)) return (dx_offset)(i + lane); \
				mask = DX_VEC_NEXT(mask, lane); \
			} \
		} \
		*at = i; \
		return -1; \
	}
DX_STR_SCAN(dx_str_scan8, uint64_t, m == 8 || __builtin_memcmp(q + 8, p + 8, m - 8) == 0)
DX_STR_SCAN(dx_str_scan4, uint32_t, m == 4 || __builtin_memcmp(q + 4, p + 4, m - 4) == 0)
DX_STR_SCAN(dx_str_scan2, uint16_t, m == 2 || q[2] == p[2])
#undef DX_STR_SCAN
#undef DX_VEC_NEXT
#endif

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
		const void *at = __builtin_memchr(d, p[0], n);
		return at == NULL ? -1 : (dx_offset)((const unsigned char *)at - d);
	}
	dx_size i = 0;
#if DX_VEC
	/* The two rarest positions of the needle, p1 before p2. */
	dx_size p1 = 0, p2 = last;
	for (dx_size k = 0; k < m; k++) {
		if (dx_byte_rank[p[k]] < dx_byte_rank[p[p1]]) p1 = k;
	}
	/* The second is the rarest byte that is not the first one again,
	 * when the needle has another: a needle between two separators,
	 * ";1999999;", would be tested by its two semicolons, which every
	 * field of its length in the haystack has at those places. */
	p2 = m;
	for (dx_size k = 0; k < m; k++) {
		if (p[k] != p[p1] && (p2 == m || dx_byte_rank[p[k]] < dx_byte_rank[p[p2]])) p2 = k;
	}
	if (p2 == m) p2 = p1 == 0 ? 1 : 0;
	if (p2 < p1) { dx_size t = p1; p1 = p2; p2 = t; }
	dx_offset found = m >= 8 ? dx_str_scan8(d, n, p, m, p1, p2, &i) : m >= 4 ? dx_str_scan4(d, n, p, m, p1, p2, &i) : dx_str_scan2(d, n, p, m, p1, p2, &i);
	if (found >= 0) return found;
#endif
	dx_size shift[256];
	for (int k = 0; k < 256; k++) shift[k] = m;
	for (dx_size k = 0; k + 1 < m; k++) shift[p[k]] = m - 1 - k;
	while (i + m <= n) {
		if (d[i + last] == p[last] && __builtin_memcmp(d + i, p, last) == 0) return (dx_offset)i;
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
	if (a.len > 16) return __builtin_memcmp(p, q, a.len) == 0;
	dx_size i = 0;
	for (; i + 8 <= a.len; i += 8) {
		uint64_t x, y;
		__builtin_memcpy(&x, p + i, 8);
		__builtin_memcpy(&y, q + i, 8);
		if (x != y) return false;
	}
	for (; i < a.len; i++) {
		if (p[i] != q[i]) return false;
	}
	return true;
}
int dx_str_cmp(dx_string a, dx_string b);

/* ------------------------------------------------------------------ */
/* dx_sb: the runtime's growable builder, behind f-strings and a     */
/* string's pushes                                                    */

typedef struct dx_sb {
	char *data;
	dx_size len;
	dx_size cap;
} dx_sb;

static inline dx_sb dx_sb_new(void) { return (dx_sb){NULL, 0, 0}; }
void dx_sb_reserve(dx_sb *sb, dx_size extra);
void dx_sb_reserve_exact(dx_sb *sb, dx_size n);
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
		__builtin_memcpy(d, p, 16);
		__builtin_memcpy(d + 16, p + 16, 16);
		sb->len += s.len;
		return;
	}
	dx_sb_push_bytes(sb, p, s.len);
}
#if defined(__GNUC__) && !defined(__clang__)
#pragma GCC diagnostic pop
#endif
static inline void dx_sb_push_cstr(dx_sb *sb, const char *s) { dx_sb_push_bytes(sb, s, __builtin_strlen(s)); }
void dx_sb_push_int(dx_sb *sb, dx_int v);
void dx_sb_push_u128(dx_sb *sb, dx_u128 v);
void dx_sb_push_i128(dx_sb *sb, dx_i128 v);
void dx_sb_push_uint(dx_sb *sb, dx_uint v);
void dx_sb_push_f64(dx_sb *sb, dx_f64 v);
void dx_sb_push_bool(dx_sb *sb, dx_bool v);
void dx_sb_push_rune(dx_sb *sb, dx_rune r);
/* What a derived format writes of a field (SPEC §3): a string or a rune
 * as its literal is written, in quotes with \", \\, \n, \r, \t and
 * \xHH for the other control characters; bytes in lowercase hex. The
 * session's display of a string (deox_repl.c) is the same. */
void dx_sb_push_quoted(dx_sb *sb, dx_string s);
void dx_sb_push_quoted_rune(dx_sb *sb, dx_rune r);
void dx_sb_push_hex(dx_sb *sb, dx_string b);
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

/* n bytes at `at` of something len long, checked once. */
static inline void dx_span_bounds(dx_size at, dx_size n, dx_size len) {
	if (__builtin_expect((uint64_t)at > (uint64_t)len || (uint64_t)n > (uint64_t)(len - at), 0)) dx_panic_cstr("index out of range");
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
	static inline T dx_load_##NAME(const void *p) { T v; __builtin_memcpy(&v, p, sizeof v); return FIX(v); } \
	static inline void dx_store_##NAME(void *p, T v) { v = FIX(v); __builtin_memcpy(p, &v, sizeof v); }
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
		__builtin_memcpy(&x, a + i, 8);
		__builtin_memcpy(&y, b + i, 8);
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
	if (__builtin_expect((uint64_t)from < (uint64_t)len && len - from >= 8 && room >= 16 && room - 16 >= n, 1)) {
		char *d = sb->data + len, *e = d + n;
		const char *s = sb->data + from;
		if (len - from >= 16) {
			do { __builtin_memcpy(d, s, 16); d += 16; s += 16; } while (d < e);
		} else {
			do { __builtin_memcpy(d, s, 8); d += 8; s += 8; } while (d < e);
		}
		sb->len = len + n;
		return;
	}
	dx_sb_copy_within_slow(sb, from, n);
}

/* ------------------------------------------------------------------ */
/* A mut string grows (#608 step 6). Its buffer is written in place when
 * the string is its only holder, starts at its first byte and the
 * buffer was made to grow (DX_GROW): a literal, a copy that shares the
 * buffer or a substring is first copied into a buffer of its own, so
 * that no other handle sees its bytes change. A borrowed view shares
 * the buffer uncounted, and the string cannot be pushed to while it
 * lives (SPEC §2.9). The count is read, not the flag cleared on a copy:
 * a string that several tasks read through a shared value is copied by
 * them at once, and only the count is atomic then. A string pushed to is a builder's
 * block: the pushes that are a builder's borrow it as one (dx_str_take,
 * dx_str_put), and a builder's string is made to grow too. */
static inline bool dx_str_owns(dx_string s) {
	/* Acquire: another task's copy dropped just before is done with
	 * the bytes before they are written. */
	return s.off == 0 && (s.buf->hdr.flags & (DX_GROW | DX_IMMORTAL)) == DX_GROW && __atomic_load_n(&s.buf->hdr.count, __ATOMIC_ACQUIRE) == 1;
}
/* Makes *s the owner of a growable buffer with room for extra more
 * bytes: a copy, or the buffer grown. */
void dx_str_reserve(dx_string *s, dx_size extra);
/* Where the next n bytes go. */
static inline char *dx_str_room(dx_string *s, dx_size n) {
	if (__builtin_expect(!dx_str_owns(*s) || s->buf->cap - s->len < n, 0)) dx_str_reserve(s, n);
	return s->buf->data + s->len;
}
/* n bytes were written at dx_str_room's address. A growable buffer's
 * len is only a bound on the bytes that were written, which a wide load
 * stays below (dx_sb_push_str), and it is not ended by a NUL, as no
 * string is: what C is given is a copy (ffi.to_cstring). */
static inline void dx_str_grew(dx_string *s, dx_size n) { s->len += n; }
static inline void dx_str_push_byte(dx_string *s, char c) {
	*dx_str_room(s, 1) = c;
	dx_str_grew(s, 1);
}
static inline void dx_str_push_bytes(dx_string *s, const void *p, dx_size n) {
	if (n == 0) return;
	__builtin_memcpy(dx_str_room(s, n), p, n);
	dx_str_grew(s, n);
}
/* t is not in s's buffer when s owns it: a handle that shares the
 * buffer counts, and a borrow of s is refused while s is pushed to. */
static inline void dx_str_push_str(dx_string *s, dx_string t) {
	dx_str_push_bytes(s, dx_str_data(t), t.len);
}
static inline void dx_str_push_repeat(dx_string *s, dx_u8 x, dx_size n) {
	if (n == 0) return;
	__builtin_memset(dx_str_room(s, n), x, n);
	dx_str_grew(s, n);
}
/* The string's bytes as a builder that owns its block; *s is not to be
 * read until dx_str_put hands the block back. */
static inline dx_sb dx_str_take(dx_string *s) {
	dx_str_room(s, 0);
	return (dx_sb){ s->buf->data, s->len, s->buf->cap };
}
static inline void dx_str_put(dx_string *s, dx_sb *sb) {
	dx_strbuf *b = (dx_strbuf *)(sb->data - DX_SB_HDR);
	b->len = sb->len;
	b->cap = sb->cap;
	b->data[sb->len] = 0;
	*s = (dx_string){ b, 0, sb->len };
}
bool dx_str_wipe(dx_string *s);
void dx_str_take_sb(dx_string *s, dx_sb *sb);
void dx_str_put_sb(dx_string *s, dx_sb *sb);
static inline void dx_str_push_rune(dx_string *s, dx_rune r) {
	dx_sb sb = dx_str_take(s);
	dx_sb_push_rune(&sb, r);
	dx_str_put(s, &sb);
}
/* dx_sb_copy_within's fast path on the owner's buffer; the rest as a
 * builder's. */
static inline void dx_str_copy_within(dx_string *s, dx_size from, dx_size n) {
	dx_size len = s->len;
	if (__builtin_expect(dx_str_owns(*s), 1)) {
		dx_size room = s->buf->cap - len;
		if (__builtin_expect(from < len && len - from >= 8 && room >= 16 && room - 16 >= n, 1)) {
			char *d = s->buf->data + len, *e = d + n;
			const char *p = s->buf->data + from;
			if (len - from >= 16) {
				do { __builtin_memcpy(d, p, 16); d += 16; p += 16; } while (d < e);
			} else {
				do { __builtin_memcpy(d, p, 8); d += 8; p += 8; } while (d < e);
			}
			s->len = len + n;
			return;
		}
	}
	dx_sb sb = dx_str_take(s);
	dx_sb_copy_within(&sb, from, n);
	dx_str_put(s, &sb);
}
/* Shorter: an owner's next push writes from there; a shared buffer is
 * left as it is. */
static inline void dx_str_truncate(dx_string *s, dx_size n) {
	if (n < s->len) s->len = n;
}
/* The first n bytes gone: the owner's moved down, as a builder's are,
 * so that it stays the owner; a shared buffer is only seen from later. */
static inline void dx_str_remove_front(dx_string *s, dx_size n) {
	dx_span_bounds(0, n, s->len);
	if (n == 0) return;
	if (dx_str_owns(*s)) {
		__builtin_memmove(s->buf->data, s->buf->data + n, s->len - n);
		s->len -= n;
		return;
	}
	s->off += n;
	s->len -= n;
}

/* ------------------------------------------------------------------ */
/* Lists share one layout for every element type: {items, len, cap}.   */

typedef struct dx_list_raw {
	void *items;
	dx_size len;
	dx_size cap;
} dx_list_raw;

/* A list's buffer is counted (SPEC §2.2): its block starts with a
 * header, DX_LIST_HDR bytes before items[0], so that the handle and
 * every read of an element stay as they are. A copy of a list shares
 * the buffer and raises the count; the first change made through a
 * handle whose buffer is shared copies it (dx_list_unique), and the
 * last handle dropped frees it. An empty list has no buffer, items is
 * NULL. A list in read-only data has an immortal header, never counted
 * and copied on its first change. 16 bytes keep items as aligned as
 * the allocator's block.
 *
 * A buffer of DX_LIST_ALIGN_MIN bytes of items or more has them on a
 * DX_LIST_ALIGN-byte boundary, a cache line: a vector load of 32 or 64
 * bytes from a Simd kernel then never straddles two lines at an offset
 * that is a multiple of its width, where with the C library's 16-byte
 * alignment half of them did, by luck of the allocation (std/fft took
 * 1.3 to 1.9 times as long). The block is the C library's, malloc'd
 * DX_LIST_SLACK bytes longer, and the header sits as far into it as
 * puts the items on the boundary: that pad, a multiple of 8 below 64,
 * is in the header's flags (DX_LIST_PAD_MASK), so that a free and a
 * realloc find the block's start. No aligned allocator is asked, on any
 * target, so realloc still grows a buffer in place where it can and
 * every free is the plain one. Below the threshold the header is at the
 * block's start, as before: a small list costs nothing more. */
#define DX_LIST_HDR 16
#define DX_LIST_ALIGN 64
#define DX_LIST_ALIGN_MIN 256
/* malloc's blocks are 16-byte aligned on a 64-bit target and at least
 * 8 on a 32-bit one (freestanding's host is asked for 16). */
#if UINTPTR_MAX > 0xffffffffu
#define DX_LIST_SLACK 48
#else
#define DX_LIST_SLACK 56
#endif
#define DX_LIST_PAD_SHIFT 8
#define DX_LIST_PAD_MASK (15u << DX_LIST_PAD_SHIFT)
_Static_assert(sizeof(dx_hdr) <= DX_LIST_HDR, "a list's header fits before its items");
_Static_assert((DX_LIST_ALIGN - 8) / 8 <= 15, "a list's pad fits in its bits of the flags");
static inline dx_hdr *dx_list_hdr(const void *items) { return (dx_hdr *)((char *)items - DX_LIST_HDR); }
/* Where the block of a buffer's header starts: the pointer malloc gave. */
static inline char *dx_list_block(dx_hdr *h) { return (char *)h - (((h->flags & DX_LIST_PAD_MASK) >> DX_LIST_PAD_SHIFT) << 3); }
/* The flags of a buffer that replaces old's (a growth, a map's
 * rehash): old's, but for the pad, which is the new block's own. */
static inline void dx_list_take_flags(void *items, const void *old) {
	dx_hdr *h = dx_list_hdr(items);
	h->flags = (uint16_t)((h->flags & DX_LIST_PAD_MASK) | (dx_list_hdr(old)->flags & ~DX_LIST_PAD_MASK));
}
/* The items of a new buffer of room for n elements, counted once; n is
 * at least 1. zero asks for zeroed memory. */
void *dx_list_alloc(dx_size n, dx_size elem_size, bool zero);
/* Frees the buffer whose items these are, after its last handle. */
void dx_list_free(void *items);
/* Told of every list buffer allocated (old NULL), moved (both) or freed
 * (new NULL), by the start of its block, when it is set: the hosted
 * runtime sets it under Valgrind, which otherwise reports a list still
 * held at exit as "possibly lost", since its handle points past the
 * header (deox.c, dx_vg_list_track). NULL anywhere else. */
extern void (*dx_list_track_hook)(void *old_block, void *new_block);
static inline void dx_list_inc(void *items) { if (items != NULL) dx_inc(dx_list_hdr(items)); }
/* A cell of a recursive value (SPEC §11.7, #608 step 9f): a field that
 * holds its own type by value is a pointer to { dx_hdr hdr; T val; },
 * counted and copied on write like a list's buffer. A change in place
 * needs the cell unique; an immortal one (an Option field's shared
 * None) never is. */
static inline bool dx_cell_unique(const dx_hdr *h) {
	if (__builtin_expect(h->flags & (DX_SHARED | DX_IMMORTAL), 0)) {
		if (h->flags & DX_IMMORTAL) return false;
		return __atomic_load_n(&h->count, __ATOMIC_ACQUIRE) == 1;
	}
	return h->count == 1;
}
/* Drops one count of a cell; at the last, free_cell drops its value and
 * frees it. A value whose drop releases further cells, a chain of a
 * million nodes, releases them from a list rather than by recursion, so
 * the stack does not grow with the depth. */
void dx_cell_release(dx_hdr *h, void (*free_cell)(dx_hdr *));

/* A drop that would outrun the stack (#1377). A drop recurses where a
 * value holds another heap object: a box, a list's or a map's buffer,
 * an interface's box, a closure's environment. What it runs are the
 * runtime's functions and generated helpers, with no stack check, and
 * a task's stack has no guard page: a chain a million long, dropped on
 * a task, wrote past its stack into another's.
 *
 * Each such object is dropped through DX_DROP_JOB, which runs its drop
 * at once, as always, where the stack has room: one compare of the
 * stack (DX_DROP_NEAR, which each runtime's header defines) and nothing
 * else. Where it fires, dx_drop_near asks the stack (DX_DROP_LOW), and
 * where less than DX_DROP_SLACK is left, dx_drop_low runs the drop
 * there without recursing: what that drop reaches through DX_DROP_JOB,
 * the stack still low, is put on the task's list of drops, and run
 * from it before dx_drop_low returns, in the order the recursion would
 * have run it: depth first, each object's deferred children in their
 * order. So the object and all it owned are gone when its drop
 * returns, as before; only an object deferred is dropped after the
 * rest of the object that reached it, rather than in its middle. The
 * list is per task (per context, in a freestanding build), since a
 * drop may park: a task group's drop joins its tasks. Its first
 * DX_DROP_INLINE jobs are kept on the stack of the dx_drop_low that
 * started draining it, which lives as long as the list is used, and is
 * the task's own stack, which a parked task keeps; the task keeps only
 * the list's head (#1677: 256 bytes more a task, a hundred thousand of
 * them, were pages a program touched). It grows on the heap only for a
 * structure deeper than the stack, by at most its depth times its
 * fan-out; where that fails, the drop panics for out of memory. */
typedef void (*dx_drop_fn)(void *obj, uintptr_t a, uintptr_t b);
typedef struct { dx_drop_fn fn; void *obj; uintptr_t a, b; } dx_drop_job;
#define DX_DROP_INLINE 8
typedef struct dx_drops {
	dx_size draining; /* a dx_drop_low is running the list: defer onto it */
	dx_size depth;    /* on WebAssembly, drops in progress (dx_drop_out) */
	dx_drop_job *jobs; /* NULL, a draining frame's DX_DROP_INLINE, or the heap's */
	dx_size n, cap;
} dx_drops;
void dx_drop_near(dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b);
void dx_drop_unwound(void);
void dx_drop_abandoned(void);
/* fn(obj, a, b): the drop of one heap object, at once, or, where the
 * stack is low, through the list. On WebAssembly each such drop is one
 * call of dx_drop_out, which counts how deep drops are nested, the
 * engine's call stack being out of the program's sight: past
 * DX_DROP_DEPTH, the drop goes through the list. Out of line, as code
 * size counts more than a call there (a page is downloaded). */
#define DX_DROP_DEPTH 256
void dx_drop_out(dx_drop_fn fn, void *obj, uintptr_t a, uintptr_t b);
#ifdef __wasm__
#define DX_DROP_JOB(fn, obj, a, b) dx_drop_out((fn), (void *)(obj), (uintptr_t)(a), (uintptr_t)(b))
#else
#define DX_DROP_JOB(fn, obj, a, b) do { \
	if (__builtin_expect(DX_DROP_NEAR(), 0)) dx_drop_near((fn), (void *)(obj), (uintptr_t)(a), (uintptr_t)(b)); \
	else (fn)((void *)(obj), (uintptr_t)(a), (uintptr_t)(b)); \
} while (0)
#endif
/* An interface box's drop, vt->drop(box), and a closure environment's,
 * drop(env): called at once where the stack has room, as DX_DROP_JOB
 * calls fn, and only where it is low through an adapter of the
 * runtime's (dx_drop_hdr_deep, dx_drop_ptr_deep), which the list calls
 * as any job. The adapters are the runtime's, once: only the runtime
 * takes their address, so no unit of the program names a function of
 * another unit's (gcc, for position-independent code, leaves the GOT's
 * symbol undefined for one, which a freestanding object must not). */
void dx_drop_hdr_deep(void (*drop)(dx_hdr *), dx_hdr *h);
void dx_drop_ptr_deep(void (*drop)(void *), void *p);
#ifdef __wasm__
/* On WebAssembly every such drop is counted (dx_drop_out), and goes
 * through the adapter: a function of its own there would be one more
 * that Asyncify instruments, 371 bytes each on a page. */
void dx_drop_call_hdr(void *obj, uintptr_t fn, uintptr_t unused);
void dx_drop_call_ptr(void *obj, uintptr_t fn, uintptr_t unused);
#define DX_DROP_HDR(drop, h) dx_drop_out(dx_drop_call_hdr, (void *)(h), (uintptr_t)(drop), 0)
#define DX_DROP_PTR(drop, p) dx_drop_out(dx_drop_call_ptr, (void *)(p), (uintptr_t)(drop), 0)
#else
#define DX_DROP_HDR(drop, h) do { \
	if (__builtin_expect(DX_DROP_NEAR(), 0)) dx_drop_hdr_deep((drop), (h)); \
	else (drop)(h); \
} while (0)
#define DX_DROP_PTR(drop, p) do { \
	if (__builtin_expect(DX_DROP_NEAR(), 0)) dx_drop_ptr_deep((void (*)(void *))(drop), (void *)(p)); \
	else (drop)(p); \
} while (0)
#endif

/* Whether dropping a handle drops the buffer: its count reached zero. */
static inline bool dx_list_dec(void *items) { return items != NULL && dx_dec(dx_list_hdr(items)); }
/* Whether a change may be made in place: no other handle holds the
 * buffer. One that crossed a task is read with acquire, so that what
 * the other holder wrote before it dropped its count is seen; an
 * immortal one is never changed in place. */
static inline bool dx_list_unique(const void *items) {
	if (items == NULL) return true;
	dx_hdr *h = dx_list_hdr(items);
	if (__builtin_expect(h->flags & (DX_SHARED | DX_IMMORTAL), 0)) {
		if (h->flags & DX_IMMORTAL) return false;
		return __atomic_load_n(&h->count, __ATOMIC_ACQUIRE) == 1;
	}
	return h->count == 1;
}
/* Shares the buffer of a list that crosses a task: its count is atomic
 * from now on. */
static inline void dx_list_share(void *items) { if (items != NULL) dx_share(dx_list_hdr(items)); }
static inline void dx_list_freeze(void *items) { if (items != NULL) dx_freeze(dx_list_hdr(items)); }

void dx_list_grow(dx_list_raw *l, dx_size elem_size);
void dx_list_grow_wipe(dx_list_raw *l, dx_size elem_size);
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
/* A stable sort by merging. The list is first cut into runs: what is
 * already in order is a run as long as it goes, what is strictly
 * descending is one too, reversed where it lies (no two of its elements
 * are equal, so their order is not at stake), and a run shorter than
 * DX_SORT_RUN is filled up to it by insertion. A list in order, or in
 * reverse, is then one run and costs its n - 1 comparisons; a random
 * one is runs of DX_SORT_RUN, as it was when they were cut blindly. A
 * list of DX_SORT_RUN elements or fewer is sorted by insertion alone
 * and allocates nothing: the index of the runs' ends is for the longer
 * ones.
 *
 * The runs are merged two by two, pass after pass, between two buffers
 * in turn, so each pass copies every element once, and the result is
 * copied back only when it ended in the scratch buffer.
 *
 * A merge runs two chains at once: one from the front, which takes the
 * smaller head, and one from the back, which takes the larger tail,
 * for as many steps as the shorter run has elements; what is left in
 * the middle is merged from the front alone. Neither chain has a
 * branch to guess, and each waits only on its own last step, where one
 * chain alone waits on every load and comparison before it: on random
 * integers that was most of the sort's time (bench/RESULTS.md,
 * 2026-12-07). Equal elements stay in order: the front takes the left
 * one of two equals, the back the right one.
 *
 * A comparison that is not an order (it answers differently for the
 * same pair, or in a circle) can make the two chains claim the same
 * element, and an element copied twice is, for a string, freed twice.
 * That every element is in the result exactly once, whatever the
 * comparison answers, rests on this:
 *
 * 1. Nothing is read or written out of its run. In each of its m steps
 *    the front chain reads src[i] and src[j] and then advances one of
 *    them by one; i starts at lo and j at mid, so at step s (from 0)
 *    i <= lo + s and j <= mid + s. m is the length of the shorter run,
 *    so i < mid and j < hi at every read. The back chain is the mirror
 *    image: ib >= mid - 1 - s >= lo and jb >= hi - 1 - s >= mid. The
 *    front writes dst[lo .. lo + m), the back dst[hi - m .. hi), and
 *    2m <= hi - lo, so they write apart.
 *
 * 2. Each chain takes exactly one element a step, whatever it is told:
 *    the front takes the first i - lo elements of the left run and the
 *    first j - mid of the right, in order; the back takes the last
 *    mid - 1 - ib of the left and the last hi - 1 - jb of the right.
 *    So what the two have taken of a run is a stretch from its start
 *    and a stretch from its end.
 *
 * 3. Two such stretches share an element exactly when their lengths add
 *    up to more than the run: for the left run when
 *    (i - lo) + (mid - 1 - ib) > mid - lo, that is when i > ib + 1, and
 *    for the right run when j > jb + 1. Those are the two tests made
 *    after the chains (ie < i, je < j, with ie = ib + 1 and
 *    je = jb + 1), and they are exact: a run whose test holds has an
 *    element both chains took, and a run whose test does not hold has
 *    none. If neither holds, no element
 *    was taken twice, and the elements not yet taken are exactly
 *    src[i .. ib] and src[j .. jb].
 *
 * 4. There are then as many of those as there are slots unwritten:
 *    the chains took 2m elements and wrote 2m slots, so
 *    (ib - i + 1) + (jb - j + 1) = (hi - lo) - 2m, the size of
 *    dst[lo + m .. hi - m). The loop from the front (DX_SORT_MERGE1)
 *    copies one element not yet taken into the next slot at each step
 *    and advances past it, whatever the comparison says, until both
 *    stretches are used up: each is copied once and the slots are
 *    filled exactly.
 *
 * 5. If one of the two tests holds, nothing of what the chains wrote
 *    is kept: src is untouched by a merge, and the whole merge is done
 *    again by the loop from the front over src[lo .. mid) and
 *    src[mid .. hi) into dst[lo .. hi), which by the argument of 4
 *    copies each element once.
 *
 * Cutting the list into runs only exchanges elements of the list (the
 * reversal) or shifts them and puts the one taken out back (the
 * insertion), and a run without a partner is copied across whole. So
 * with a comparison that is no order the result is the list's
 * elements in some arrangement, each there once, as it was with the
 * sort this one replaces; and with one that is an order the two tests
 * never hold, since the front has then taken the m smallest and the
 * back the m largest, which are different elements. */
#define DX_SORT_RUN 16
#define DX_SORT_MERGE1(T, LESS, i_, ie_, j_, je_, k_) \
	while (i_ < ie_ && j_ < je_) { \
		bool r_ = LESS(ctx, &src[j_], &src[i_]); \
		const T *p_ = r_ ? &src[j_] : &src[i_]; \
		dst[k_++] = *p_; \
		j_ += r_; \
		i_ += !r_; \
	} \
	while (i_ < ie_) dst[k_++] = src[i_++]; \
	while (j_ < je_) dst[k_++] = src[j_++];
/* a[from .. to) put in its place, one after the other, in the run that
 * starts at lo and is in order up to from. */
#define DX_SORT_INSERT(T, LESS, lo_, from_, to_) \
	for (dx_size i = from_; i < to_; i++) { \
		T x = a[i]; \
		dx_size j = i; \
		while (j > lo_ && LESS(ctx, &x, &a[j - 1])) { a[j] = a[j - 1]; j--; } \
		a[j] = x; \
	}
/* WIPE is 1 for elements that store secrets: the merge scratch, which
 * holds copies of them all, is wiped before it is freed. */
#define DX_SORT_BODY(T, LESS, WIPE) \
	if (n < 2) return; \
	if (n <= DX_SORT_RUN) { \
		/* One run at most: by insertion, with nothing allocated, as a \
		 * short list was always sorted. */ \
		DX_SORT_INSERT(T, LESS, 0, 1, n) \
		return; \
	} \
	dx_size *ends = malloc(((size_t)n / DX_SORT_RUN + 2) * sizeof *ends); \
	if (ends == NULL) dx_panic_cstr("out of memory"); \
	dx_size nr = 0; \
	for (dx_size lo = 0; lo < n;) { \
		dx_size hi = lo + 1; \
		if (hi < n) { \
			if (LESS(ctx, &a[hi], &a[lo])) { \
				while (hi < n && LESS(ctx, &a[hi], &a[hi - 1])) hi++; \
				for (dx_size i = lo, j = hi - 1; i < j; i++, j--) { T t_ = a[i]; a[i] = a[j]; a[j] = t_; } \
			} else { \
				while (hi < n && !LESS(ctx, &a[hi], &a[hi - 1])) hi++; \
			} \
		} \
		if (hi - lo < DX_SORT_RUN) { \
			dx_size want = lo + DX_SORT_RUN < n ? lo + DX_SORT_RUN : n; \
			DX_SORT_INSERT(T, LESS, lo, hi, want) \
			hi = want; \
		} \
		ends[nr++] = hi; \
		lo = hi; \
	} \
	if (nr == 1) { free(ends); return; } \
	T *tmp = malloc((size_t)n * sizeof(T)); \
	if (tmp == NULL) dx_panic_cstr("out of memory"); \
	T *src = a, *dst = tmp; \
	while (nr > 1) { \
		dx_size lo = 0, out = 0; \
		for (dx_size r = 0; r < nr; r += 2) { \
			dx_size mid = ends[r]; \
			if (r + 1 == nr) { \
				/* A run without a partner goes across as it is. */ \
				__builtin_memcpy(dst + lo, src + lo, (size_t)(mid - lo) * sizeof(T)); \
				ends[out++] = mid; \
				break; \
			} \
			dx_size hi = ends[r + 1]; \
			dx_size m = mid - lo < hi - mid ? mid - lo : hi - mid; \
			dx_size i = lo, j = mid, k = lo, ib = mid - 1, jb = hi - 1, kb = hi - 1; \
			for (dx_size s = 0; s < m; s++) { \
				bool r_ = LESS(ctx, &src[j], &src[i]); \
				const T *p_ = r_ ? &src[j] : &src[i]; \
				dst[k++] = *p_; \
				j += r_; \
				i += !r_; \
				bool q_ = LESS(ctx, &src[jb], &src[ib]); \
				const T *pb_ = q_ ? &src[ib] : &src[jb]; \
				dst[kb--] = *pb_; \
				ib -= q_; \
				jb -= !q_; \
			} \
			dx_size ie = ib + 1, je = jb + 1; \
			if (ie < i || je < j) { \
				/* The chains disagree: the comparison is no order. */ \
				i = lo; ie = mid; j = mid; je = hi; k = lo; \
			} \
			DX_SORT_MERGE1(T, LESS, i, ie, j, je, k) \
			ends[out++] = hi; \
			lo = hi; \
		} \
		nr = out; \
		T *t_ = src; src = dst; dst = t_; \
	} \
	if (src != a) __builtin_memcpy(a, src, (size_t)n * sizeof(T)); \
	if (WIPE) dx_rt_wipe(tmp, (size_t)n * sizeof(T)); \
	free(tmp); \
	free(ends);
/* The comparison through a pointer: for a comparator the backend cannot
 * name. */
#define DX_DEFINE_SORT(name, T, WIPE) \
static void name(T *a, dx_size n, bool (*less)(void *, const T *, const T *), void *ctx) { DX_SORT_BODY(T, less, WIPE) }
/* The comparison as a direct call to the static function LESS, which
 * the C compiler then inlines: for a sort whose comparator is a closure
 * literal at the call site. */
#define DX_DEFINE_SORT_DIRECT(name, T, LESS, WIPE) \
static void name(T *a, dx_size n, void *ctx) { DX_SORT_BODY(T, LESS, WIPE) }

void dx_sort(void *items, dx_size n, dx_size elem_size,
	bool (*less)(void *ctx, const void *a, const void *b), void *ctx);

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

/* The full 128-bit product of two words, its halves XORed together:
 * the same bits with __int128 and without (dx_w128_mul). */
static inline uint64_t dx_mul_fold(uint64_t a, uint64_t b) {
#if defined(DX_HAS_INT128)
	unsigned __int128 m = (unsigned __int128)a * b;
	return (uint64_t)m ^ (uint64_t)(m >> 64);
#else
	dx_w128 m = dx_w128_mul(a, b);
	return m.lo ^ m.hi;
#endif
}

static inline uint64_t dx_hash_u64(uint64_t x) {
	/* Two folded multiplications: each is the full 128-bit product of
	 * the word, offset by a secret, and an odd secret, its halves XORed
	 * together. One multiply-add-shift keeps a progression of keys a
	 * progression of hashes, and for about one key in a hundred its
	 * step lands the keys in runs of slots: measured, 20 to 70 times
	 * the cost of an insertion. The fold breaks the line, and the
	 * second round leaves no word that a single product maps to zero. */
	uint64_t y = dx_mul_fold(x ^ dx_hash_b0, dx_hash_a0 | 1);
	return dx_mul_fold(y ^ dx_hash_b1, dx_hash_a1 | 1);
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
	__builtin_memcpy(&b, &f, 8);
	return b;
}

/* The conversions between the 16-bit floats and f32, each rounding
 * once to nearest even. Where the processor converts (arm64, x86-64
 * with F16C) the f16 ones are its instruction, through _Float16;
 * elsewhere, and under -DDX_HALF_PORTABLE, they are integer code with
 * the same results, which the tests compare. Only the conversions go
 * through _Float16: C keeps excess precision in an expression of them. */
#if !defined(DX_HALF_PORTABLE) && !defined(__TINYC__) && defined(__FLT16_MANT_DIG__) && (defined(__aarch64__) || defined(__F16C__))
#define DX_HALF_HW 1
#else
#define DX_HALF_HW 0
#endif

static inline uint32_t dx_f32_bits_(dx_f32 f) {
	uint32_t u;
	__builtin_memcpy(&u, &f, 4);
	return u;
}

static inline dx_f32 dx_f32_of_bits_(uint32_t u) {
	dx_f32 f;
	__builtin_memcpy(&f, &u, 4);
	return f;
}

static inline dx_f32 dx_f16_to_f32(dx_f16 h) {
#if DX_HALF_HW
	_Float16 x;
	__builtin_memcpy(&x, &h.bits, 2);
	return (dx_f32)x;
#else
	uint32_t s = (uint32_t)(h.bits & 0x8000) << 16;
	uint32_t e = (h.bits >> 10) & 0x1f, m = h.bits & 0x3ff;
	if (e == 0x1f) /* an infinity, or a NaN made quiet as the instruction does */
		return dx_f32_of_bits_(s | 0x7f800000 | m << 13 | (m ? 0x400000 : 0));
	if (e != 0)
		return dx_f32_of_bits_(s | (e + 112) << 23 | m << 13);
	if (m == 0)
		return dx_f32_of_bits_(s);
	/* A subnormal: shift its top bit to the implicit one's place. */
	uint32_t sh = 0;
	while (!(m & 0x400)) {
		m <<= 1;
		sh++;
	}
	return dx_f32_of_bits_(s | (113 - sh) << 23 | (m & 0x3ff) << 13);
#endif
}

static inline dx_f16 dx_f16_from_f32(dx_f32 f) {
#if DX_HALF_HW
	_Float16 x = (_Float16)f;
	dx_f16 h;
	__builtin_memcpy(&h.bits, &x, 2);
	return h;
#else
	uint32_t u = dx_f32_bits_(f), a = u & 0x7fffffff;
	uint16_t s = (uint16_t)((u >> 16) & 0x8000);
	if (a > 0x7f800000) /* NaN: quiet, the top of the payload kept */
		return (dx_f16){ (uint16_t)(s | 0x7e00 | ((a >> 13) & 0x3ff)) };
	if (a >= 0x477ff000) /* 65520 and above round to an infinity */
		return (dx_f16){ (uint16_t)(s | 0x7c00) };
	if (a >= 0x38800000) { /* normal: rebias, then round on bit 13 */
		uint32_t r = a - 0x38000000;
		r += 0xfff + ((r >> 13) & 1);
		return (dx_f16){ (uint16_t)(s | r >> 13) };
	}
	uint32_t e = a >> 23;
	if (e < 102) /* below 2^-25, which rounds to zero too */
		return (dx_f16){ s };
	/* A subnormal: the significand in units of 2^-24, rounded. */
	uint32_t m = (a & 0x7fffff) | 0x800000;
	uint32_t sh = 126 - e, q = m >> sh, rem = m & ((1u << sh) - 1), half = 1u << (sh - 1);
	if (rem > half || (rem == half && (q & 1)))
		q++;
	return (dx_f16){ (uint16_t)(s | q) };
#endif
}

static inline dx_f32 dx_bf16_to_f32(dx_bf16 h) {
	return dx_f32_of_bits_((uint32_t)h.bits << 16);
}

static inline dx_bf16 dx_bf16_from_f32(dx_f32 f) {
	uint32_t u = dx_f32_bits_(f);
	if ((u & 0x7fffffff) > 0x7f800000)
		return (dx_bf16){ (uint16_t)((u >> 16) | 0x40) };
	return (dx_bf16){ (uint16_t)((u + 0x7fff + ((u >> 16) & 1)) >> 16) };
}

/* An f64 or a wide integer rounded to f32 toward zero, with the last
 * bit set when that dropped anything: rounding to odd. Rounding that to
 * a 16-bit float, which has at most 22 bits fewer, is rounding the
 * source once (Boldo and Melquiond, 2008); rounding it to nearest
 * first would round twice. */
static inline dx_f32 dx_f32_odd_f64_(dx_f64 d) {
	dx_f32 f = (dx_f32)d;
	if ((dx_f64)f != d && d == d) {
		uint32_t u = dx_f32_bits_(f);
		dx_f64 af = f < 0 ? -(dx_f64)f : (dx_f64)f, ad = d < 0 ? -d : d;
		if (af > ad)
			u--; /* rounded away from zero: one step back */
		f = dx_f32_of_bits_(u | 1);
	}
	return f;
}

#if defined(DX_HAS_INT128)
static inline dx_f32 dx_f32_odd_u128_(unsigned __int128 m, bool neg) {
	uint32_t s = neg ? 0x80000000u : 0;
	if (m < ((unsigned __int128)1 << 24)) {
		dx_f32 f = (dx_f32)(uint32_t)m;
		return neg ? -f : f;
	}
	int k = 127;
	while (!(m >> k))
		k--;
	uint32_t t = (uint32_t)(m >> (k - 23));
	if (m & ((((unsigned __int128)1) << (k - 23)) - 1))
		t |= 1;
	return dx_f32_of_bits_(s | (uint32_t)(k + 127) << 23 | (t & 0x7fffff));
}

static inline dx_f32 dx_f32_odd_i128_(__int128 n) {
	return n < 0 ? dx_f32_odd_u128_(-(unsigned __int128)n, true) : dx_f32_odd_u128_((unsigned __int128)n, false);
}

static inline dx_f16 dx_f16_from_i128(__int128 n) { return dx_f16_from_f32(dx_f32_odd_i128_(n)); }
static inline dx_bf16 dx_bf16_from_i128(__int128 n) { return dx_bf16_from_f32(dx_f32_odd_i128_(n)); }
static inline dx_f16 dx_f16_from_u128(unsigned __int128 n) { return dx_f16_from_f32(dx_f32_odd_u128_(n, false)); }
static inline dx_bf16 dx_bf16_from_u128(unsigned __int128 n) { return dx_bf16_from_f32(dx_f32_odd_u128_(n, false)); }
#else
/* x as a double rounded to odd, from which the 16-bit floats round as
 * from x itself: round to odd at 64 bits, then at 53, is round to odd
 * at 53. */
static inline dx_f64 dx_u128_to_f64_odd_(dx_u128 x) {
	int k;
	uint64_t m = dx_u128_top_(x, &k);
	if (m >> 53) {
		int d = 64 - __builtin_clzll(m) - 53;
		m = (m >> d) | ((m & ((UINT64_C(1) << d) - 1)) != 0);
		k += d;
	}
	return (dx_f64)m * dx_pow2_f64_(k);
}
static inline dx_f64 dx_i128_to_f64_odd_(dx_i128 x) {
	return dx_i128_neg(x) ? -dx_u128_to_f64_odd_(dx_i128_mag_(x)) : dx_u128_to_f64_odd_(dx_u128_of_i128(x));
}
static inline dx_f16 dx_f16_from_i128(dx_i128 n) { return dx_f16_from_f32(dx_f32_odd_f64_(dx_i128_to_f64_odd_(n))); }
static inline dx_bf16 dx_bf16_from_i128(dx_i128 n) { return dx_bf16_from_f32(dx_f32_odd_f64_(dx_i128_to_f64_odd_(n))); }
static inline dx_f16 dx_f16_from_u128(dx_u128 n) { return dx_f16_from_f32(dx_f32_odd_f64_(dx_u128_to_f64_odd_(n))); }
static inline dx_bf16 dx_bf16_from_u128(dx_u128 n) { return dx_bf16_from_f32(dx_f32_odd_f64_(dx_u128_to_f64_odd_(n))); }
#endif
static inline dx_f16 dx_f16_from_f64(dx_f64 d) { return dx_f16_from_f32(dx_f32_odd_f64_(d)); }
static inline dx_bf16 dx_bf16_from_f64(dx_f64 d) { return dx_bf16_from_f32(dx_f32_odd_f64_(d)); }

/* The arithmetic, each operation rounded into its type. */
#define DX_HALF_OPS(T)                                                                          \
	static inline T T##_add(T a, T b) { return T##_from_f32(T##_to_f32(a) + T##_to_f32(b)); } \
	static inline T T##_sub(T a, T b) { return T##_from_f32(T##_to_f32(a) - T##_to_f32(b)); } \
	static inline T T##_mul(T a, T b) { return T##_from_f32(T##_to_f32(a) * T##_to_f32(b)); } \
	static inline T T##_div(T a, T b) { return T##_from_f32(T##_to_f32(a) / T##_to_f32(b)); } \
	static inline T T##_neg(T a) { return (T){ (uint16_t)(a.bits ^ 0x8000) }; }
DX_HALF_OPS(dx_f16)
DX_HALF_OPS(dx_bf16)
#undef DX_HALF_OPS

/* A 16-bit float by value across C's ABI (docs/f16.md, step 4): a
 * _Float16 or a __bf16, which amd64 and arm64 pass in a vector
 * register, where a struct of two bytes would go in an integer one.
 * The checker refuses them on any other target. */
#if !defined(__TINYC__) && (defined(__x86_64__) || defined(__aarch64__)) && defined(__FLT16_MANT_DIG__) && (defined(__clang__) || defined(__BFLT16_MANT_DIG__))
#define DX_HALF_ABI 1
typedef _Float16 dx_cf16;
typedef __bf16 dx_cbf16;
static inline dx_cf16 dx_f16_to_c(dx_f16 h) { dx_cf16 c; __builtin_memcpy(&c, &h.bits, 2); return c; }
static inline dx_f16 dx_f16_of_c(dx_cf16 c) { dx_f16 h; __builtin_memcpy(&h.bits, &c, 2); return h; }
static inline dx_cbf16 dx_bf16_to_c(dx_bf16 h) { dx_cbf16 c; __builtin_memcpy(&c, &h.bits, 2); return c; }
static inline dx_bf16 dx_bf16_of_c(dx_cbf16 c) { dx_bf16 h; __builtin_memcpy(&h.bits, &c, 2); return h; }
#else
#define DX_HALF_ABI 0
#endif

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
		__builtin_memcpy(&m, p + i, 8);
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
		__builtin_memcpy(&m, p + i, 8);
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
/* Format specs, {x:08.3f}: what the f-string writes is parsed into
 * this, and text is padded to it. The core formats integers and strings
 * by them; a hosted build formats floats too, with the C library. */
typedef struct dx_spec {
	bool zero, left;
	int width, prec;
	char type;
} dx_spec;
dx_spec dx_parse_spec(const char *s, dx_size n);
void dx_pad_push_text(dx_sb *sb, const char *text, dx_size len, const dx_spec *sp, bool numeric);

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
		__builtin_memcpy(&v, d + i, 8);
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

/* How many fields of s start at or after *pos, which is then the end:
 * a field starts at a byte that is not white space after one that is,
 * or at *pos. No branch depends on the text, so the loop is vectorised. */
dx_size dx_rt_count_fields(dx_string s, dx_size *pos);

/* Integers read from text: base 10, and any base from 2 to 36. */
bool dx_rt_parse_int(dx_string s, dx_int *out);
bool dx_rt_parse_int_base(dx_string s, dx_int base, dx_int *out);
/* A float read from text: the C library's strtod in a hosted build. */
bool dx_rt_parse_float(dx_string s, dx_f64 *out);
bool dx_rt_parse_odd(dx_string s, dx_f64 *out);

/* FNV-1a of a string's bytes (hash.fnv64), and splitmix64, which
 * seeds a generator from one word. */
dx_u64 dx_rt_fnv64(dx_string s);
dx_u64 dx_rt_splitmix(dx_u64 *state);

/* Arenas (std/arena, docs/arenas.md): chunks a pointer bump allocates
 * from, released together. dx_arena_alloc returns zeroed memory aligned
 * to align, a power of two; a request larger than half a chunk gets a
 * chunk of its own. reset keeps every chunk for what is made next.
 * What the arena made that owns storage of its own, a string or a list
 * in a field, is on the drop list, which reset and release run, the
 * newest first. A -g build (DX_DEBUG) fills released memory with 0xdb,
 * so that a value used after its arena's release reads as garbage. */
typedef struct dx_chunk {
	struct dx_chunk *next;
	size_t size; /* bytes after the header */
	size_t used;
} dx_chunk;

typedef struct dx_arena_drop {
	struct dx_arena_drop *next;
	void *p;
	void (*fn)(void *);
} dx_arena_drop;

typedef struct dx_arena {
	dx_chunk *chunks;     /* in use, the newest first */
	dx_chunk *spare;      /* kept by a reset, to be used again */
	dx_arena_drop *drops; /* what to drop at a reset, the newest first */
	size_t first;         /* the size of the first chunk */
	size_t next;          /* the size of the next chunk */
	size_t used;          /* bytes handed out since the last reset */
} dx_arena;

dx_arena *dx_arena_new(void);
/* An arena whose first chunk, taken now, holds at least n bytes. */
dx_arena *dx_arena_with_capacity(size_t n);
/* Puts p on the drop list: fn(p) runs at the next reset or release. */
void dx_arena_defer(dx_arena *a, void *p, void (*fn)(void *));
void *dx_arena_alloc_slow(dx_arena *a, size_t size, size_t align);
/* A value of size bytes, zeroed: a bump in the newest chunk, inline,
 * since size and align are constants where make is called and the
 * zeroing goes when the value is written whole right after. */
static inline void *dx_arena_alloc(dx_arena *a, size_t size, size_t align) {
	if (align < sizeof(void *)) align = sizeof(void *);
	dx_chunk *c = a->chunks;
	if (__builtin_expect(c != NULL, 1)) {
		size_t at = (c->used + align - 1) & ~(align - 1);
		if (__builtin_expect(at + size <= c->size, 1)) {
			c->used = at + size;
			a->used += size;
			char *p = (char *)(c + 1) + at;
			__builtin_memset(p, 0, size);
			return p;
		}
	}
	return dx_arena_alloc_slow(a, size, align);
}
void dx_arena_reset(dx_arena *a);
void dx_arena_release(dx_arena *a);
size_t dx_arena_used(const dx_arena *a);


/* A value barrier (docs/secrets.md): an assembly statement that
 * produces x from x, which no compiler sees through. A mask that has
 * passed one is to the optimiser any 64 bits, not all ones or zero,
 * so it has nothing to turn into a conditional move or a branch: the
 * mask-and-select stays arithmetic. It costs no instruction. A
 * WebAssembly engine makes no promise about time, so wasm has none;
 * DX_CT_NO_BARRIER takes them out, for the test that shows they are
 * needed. */
#if defined(__has_feature)
#if __has_feature(memory_sanitizer)
#define DX_MSAN 1
#include <sanitizer/msan_interface.h>
#endif
#endif
static inline uint64_t dx_ct_barrier_u64(uint64_t x) {
#if !defined(DX_CT_NO_BARRIER) && !defined(__wasm__)
#if defined(DX_MSAN)
	/* MemorySanitizer checks an assembly statement's operands, as if
	 * it branched on them: the barrier would be reported on every
	 * secret mask, and its result taken to be public. It passes the
	 * shadow around the statement instead (TestCtMsan). */
	uint64_t shadow = x;
	__msan_unpoison(&x, sizeof x);
	__asm__("" : "+r"(x));
	__msan_copy_shadow(&x, &shadow, sizeof x);
#else
	__asm__("" : "+r"(x));
#endif
#endif
	return x;
}
#if defined(DX_HAS_INT128)
static inline unsigned __int128 dx_ct_barrier_u128(unsigned __int128 x) {
	/* A register holds 64 bits: each half passes a barrier. */
	uint64_t lo = dx_ct_barrier_u64((uint64_t)x), hi = dx_ct_barrier_u64((uint64_t)(x >> 64));
	return ((unsigned __int128)hi << 64) | lo;
}
#endif

/* The wipe of a local that holds secrets (docs/secrets.md): a memset
 * the compiler inlines, kept by an assembly statement it must assume
 * reads the zeros, so that it cannot drop them as dead stores. It is
 * dx_rt_wipe without the call, which a field element of curve25519,
 * wiped thousands of times a ladder, cannot afford. */
static inline void dx_ct_wipe(void *p, dx_size n) {
#if defined(__wasm__)
	dx_rt_wipe(p, n);
#else
	__builtin_memset(p, 0, n);
	__asm__ __volatile__("" : : "r"(p) : "memory");
#endif
}

/* What a timing test keeps (deox test -ct, #1896): an empty assembly
 * statement the compiler must assume reads what p points to, so that a
 * value a @ct_test function discards, or a local it last writes, is
 * computed and stored as the test is written and not deleted as dead.
 * It emits no instruction. cgen writes it only in @ct_test functions:
 * for each discarded value, and for each of the function's locals where
 * its scope ends, before the scope's wipes. On wasm, whose assembly
 * takes no such operand and where nothing is timed, it is nothing. */
#if defined(__wasm__)
#define DX_CT_KEEP(p) ((void)(p))
#else
#define DX_CT_KEEP(p) __asm__ __volatile__("" : : "r"(p) : "memory")
#endif

/* The stack scrub (docs/secrets.md, step 11). A function that holds a
 * secret, in a parameter, a local or a value it computes, is emitted as
 * a body, NAME_sb, behind an entry under its name. A function that
 * holds secrets calls the body of another directly; every other caller,
 * a function value and an interface's table go through the entry.
 *
 * Each body's prologue lowers dx_scrub_low to its stack pointer
 * (DX_SCRUB_MARK), but for a body whose stack, and that of every call
 * under it, the compiler bounds within 512 bytes (cgen's scrubLeaf),
 * which the slack covers (TestScrubLeanFrames holds the real frames to
 * it). The entry sets it to its own, under the pad,
 * on the way in (DX_SCRUB_ENTER), calls the body below a pad of DX_SCRUB_PAD bytes
 * that is let go when the body returns (DX_SCRUB_BELOW), and
 * dx_scrub_leave then zeroes the stack from its own frame, which the
 * pad kept above the body's, down to DX_SCRUB_SLACK bytes under the
 * deepest mark: every frame the body and the functions it called left
 * there, and the red zone and the small frames of what they called
 * that holds no secret (a memcpy, the runtime's wipe) under them. The
 * outer entry, if there is one, is given the lower of the two marks.
 *
 * The body is called through a pointer the compiler cannot see the
 * value of (DX_SCRUB_CALL), so that it is not inlined into its entry,
 * whose frame the scrub cannot reach. Before the scrub, dx_scrub_regs
 * zeroes the registers a call may clobber, which the body may have left
 * secrets in: the first call through a lazily bound symbol (the C
 * library's wipe) saves them all on the stack, below the scrub.
 * dx_scrub_low is a thread-local in the hosted runtime, a global in the
 * freestanding one, and in both the running task's or context's: the
 * scheduler switches it with the task (deox.c, dx_pads_in; deox_tasks.c
 * on WebAssembly; deox_free.c's contexts), so that a task that parks
 * in a body keeps its mark wherever it resumes and whatever ran
 * meanwhile (#1699). dx_scrub_leave's DX_SCRUB_FALLBACK, zeroing that
 * many bytes when the mark is not of the stack it runs on, is left for
 * what the switch does not cover: a foreign thread calling in. */
/* dx_scrub_low is declared by deox.h and deox_free.h, since the core
 * holds no thread-local: the core reaches it through dx_scrub_slot, a
 * hook, which the hosted runtime and the freestanding one define. */
uintptr_t *dx_scrub_slot(void);

/* T.add_carry and T.sub_borrow (SPEC §4.3): the sum or difference and
 * the carry out, c's low bit the carry in. gcc 14 and clang have the
 * add-with-carry builtins, whose chains are ADC and SBB; elsewhere two
 * overflow builtins, which gcc sometimes leaves as SETB and a
 * subtraction. */
#if defined(__has_builtin)
#if __has_builtin(__builtin_addcll) && __has_builtin(__builtin_subcll) && __has_builtin(__builtin_addc) && __has_builtin(__builtin_subc)
#define DX_HAVE_ADDC 1
#endif
#endif
static inline dx_u64 dx_addc_u64(dx_u64 a, dx_u64 b, dx_u64 c, dx_u64 *co) {
#ifdef DX_HAVE_ADDC
	unsigned long long o;
	dx_u64 r = __builtin_addcll(a, b, c & 1, &o);
	*co = o;
	return r;
#else
	dx_u64 s, r;
	bool o1 = __builtin_add_overflow(a, b, &s), o2 = __builtin_add_overflow(s, c & 1, &r);
	*co = o1 | o2;
	return r;
#endif
}
static inline dx_u64 dx_subb_u64(dx_u64 a, dx_u64 b, dx_u64 c, dx_u64 *co) {
#ifdef DX_HAVE_ADDC
	unsigned long long o;
	dx_u64 r = __builtin_subcll(a, b, c & 1, &o);
	*co = o;
	return r;
#else
	dx_u64 s, r;
	bool o1 = __builtin_sub_overflow(a, b, &s), o2 = __builtin_sub_overflow(s, c & 1, &r);
	*co = o1 | o2;
	return r;
#endif
}
static inline dx_u32 dx_addc_u32(dx_u32 a, dx_u32 b, dx_u32 c, dx_u32 *co) {
#ifdef DX_HAVE_ADDC
	unsigned int o;
	dx_u32 r = __builtin_addc(a, b, c & 1, &o);
	*co = o;
	return r;
#else
	dx_u32 s, r;
	bool o1 = __builtin_add_overflow(a, b, &s), o2 = __builtin_add_overflow(s, c & 1, &r);
	*co = o1 | o2;
	return r;
#endif
}
static inline dx_u32 dx_subb_u32(dx_u32 a, dx_u32 b, dx_u32 c, dx_u32 *co) {
#ifdef DX_HAVE_ADDC
	unsigned int o;
	dx_u32 r = __builtin_subc(a, b, c & 1, &o);
	*co = o;
	return r;
#else
	dx_u32 s, r;
	bool o1 = __builtin_sub_overflow(a, b, &s), o2 = __builtin_sub_overflow(s, c & 1, &r);
	*co = o1 | o2;
	return r;
#endif
}

/* DX_SP(): the stack pointer where it is read, the lowest address the
 * caller's frame holds, which the scrub's mark records. gcc from 14
 * and the clangs after 20 have the builtin; where a compiler has none
 * (clang 20, gcc 13), it is read from the register, a move with no
 * frame of its own (#1464). The frame's address, the top of the frame, is the
 * last resort, for an architecture named nowhere here: a frame larger
 * than the slack leaves the frames under it unscrubbed there. A build
 * that defines DX_NO_STACK_ADDRESS takes the register's path where the
 * builtin exists too, as the tests do. */
#if defined(__has_builtin) && !defined(DX_NO_STACK_ADDRESS)
#if __has_builtin(__builtin_stack_address)
#define DX_SP() ((uintptr_t)__builtin_stack_address())
#endif
#endif
#ifndef DX_SP
#if defined(__x86_64__)
/* In both dialects: a unit with Intel-syntax asm is built -masm=intel. */
#define DX_SP_REG "mov {%%rsp, %0|%0, rsp}"
#elif defined(__i386__)
#define DX_SP_REG "mov {%%esp, %0|%0, esp}"
#elif defined(__aarch64__) || defined(__arm__)
#define DX_SP_REG "mov %0, sp"
#elif defined(__riscv)
#define DX_SP_REG "mv %0, sp"
#elif defined(__wasm__)
/* The shadow stack in linear memory, which is what the scrub wipes. */
__asm__(".globaltype __stack_pointer, i32");
#define DX_WASM_SP_DECLARED 1
#define DX_SP_REG "global.get __stack_pointer\n\tlocal.set %0"
#endif
#ifdef DX_SP_REG
#define DX_SP() ({ uintptr_t sp_; __asm__ __volatile__(DX_SP_REG : "=r"(sp_)); sp_; })
#else
#define DX_SP() ((uintptr_t)__builtin_frame_address(0))
#endif
#endif
/* A function of the LLVM backend's IR, as the generated C declares it:
 * hidden where the object format has visibility, as it is defined in
 * the same program or library. The C's -fPIE then takes its address
 * directly, PC-relative, where a symbol of default visibility, which
 * could be another module's, goes through the GOT: a scrub's entry,
 * which takes its body's address (DX_SCRUB_CALL), had GNU as name
 * _GLOBAL_OFFSET_TABLE_ in a freestanding object, which no host's
 * link is told to define (#1735). Hidden, it is not exported from a
 * shared library either, which it never needed to be. */
#if defined(__ELF__)
#define DX_IR_FN __attribute__((visibility("hidden")))
#else
#define DX_IR_FN
#endif
#define DX_SCRUB_PAD 512
#define DX_SCRUB_SLACK 1024
#define DX_SCRUB_FALLBACK (16 * 1024)
void dx_scrub_leave(uintptr_t outer);
#if defined(__has_attribute) && (defined(__x86_64__) || defined(__aarch64__))
#if __has_attribute(zero_call_used_regs)
#define DX_ZERO_REGS __attribute__((zero_call_used_regs("all")))
#endif
#endif
#ifndef DX_ZERO_REGS
#define DX_ZERO_REGS
#endif
void dx_scrub_regs(void);
/* The lowest address of the stack sp is on that the scrub may write,
 * or 0 when that is not known: a hook, which the hosted runtime and the
 * freestanding one define. */
uintptr_t dx_scrub_floor(uintptr_t sp);
/* A comparison of two addresses, which are public: the branch it may
 * compile to is no leak, and TestSecretNoBranch, which reads a function
 * that holds secrets for none, compiles it without the mark. */
#ifndef DX_SCRUB_MARK
#define DX_SCRUB_MARK() do { uintptr_t sp_ = DX_SP(); if (sp_ < dx_scrub_low) dx_scrub_low = sp_; } while (0)
#endif
#define DX_SCRUB_ENTER() uintptr_t scrub_outer_ = dx_scrub_low; dx_scrub_low = DX_SP() - DX_SCRUB_PAD
/* Whether an entry is active on the stack the caller runs on, whose
 * scrub will reach whatever a body that marks leaves under it: the mark
 * is set, which only an entry does, and within 1 GiB of the stack
 * pointer, as dx_scrub_leave takes a mark of its own stack to be. A
 * closure's entry (#1699) then calls its body, which marks, without a
 * scrub of its own. The mark is the running task's (dx_pads_in), 0 when
 * a task, a thread or a context starts and once a panic unwinds
 * (dx_unwind), so a set one is an entry of this task that has not
 * returned. Two addresses compared, which are public. */
#define DX_SCRUB_NEAR ((uintptr_t)1 << 30)
#define DX_SCRUB_HELD() ({ uintptr_t held_ = dx_scrub_low; held_ != 0 && held_ - (DX_SP() - DX_SCRUB_NEAR) < 2 * DX_SCRUB_NEAR; })
#if defined(__TINYC__)
/* tcc inlines nothing, and has no assembly on arm64. */
#define DX_SCRUB_BELOW() dx_size scrub_n_ = DX_SCRUB_PAD; volatile char scrub_pad_[scrub_n_]; scrub_pad_[0] = 0
#define DX_SCRUB_CALL(f) (f)
#else
#define DX_SCRUB_BELOW() dx_size scrub_n_ = DX_SCRUB_PAD; __asm__("" : "+r"(scrub_n_)); volatile char scrub_pad_[scrub_n_]; scrub_pad_[0] = 0
#define DX_SCRUB_CALL(f) ({ __typeof__(&(f)) scrub_f_ = (f); __asm__("" : "+r"(scrub_f_)); scrub_f_; })
#endif
#define DX_SCRUB_LEAVE() (dx_scrub_regs(), dx_scrub_leave(scrub_outer_))

/* Comparisons of secrets (docs/secrets.md). Each gives 1 when the
 * comparison holds and 0 when it does not, by arithmetic alone: the
 * backends never spell a comparison of secrets as C's == or <, which a
 * compiler may turn into a branch. The operands are keys: an unsigned
 * value zero-extended, a signed one sign-extended with its top bit
 * flipped, so that one unsigned comparison orders both. The caller
 * makes a mask of the bit, 0 - bit, through a barrier, in the
 * operands' type. */
static inline uint64_t dx_ct_eq_u64(uint64_t a, uint64_t b) {
	uint64_t x = a ^ b;
	return ((x | (0 - x)) >> 63) ^ 1;
}
static inline uint64_t dx_ct_lt_u64(uint64_t a, uint64_t b) {
	/* Hacker's Delight 2-12: the borrow out of a - b. */
	return ((~a & b) | ((~a | b) & (a - b))) >> 63;
}
#if defined(DX_HAS_INT128)
static inline unsigned __int128 dx_ct_eq_u128(unsigned __int128 a, unsigned __int128 b) {
	unsigned __int128 x = a ^ b;
	return ((x | (0 - x)) >> 127) ^ 1;
}
static inline unsigned __int128 dx_ct_lt_u128(unsigned __int128 a, unsigned __int128 b) {
	return ((~a & b) | ((~a | b) & (a - b))) >> 127;
}
#endif

#if defined(__wasm__)
/* std/js's table of the page's values (docs/js.md): a js.Value is a
 * slot of the host's, released when it is dropped, taken a second time
 * when it is copied; live is how many are held. */
__attribute__((import_module("deox_js"), import_name("release"))) void dx_js_release(int32_t slot);
__attribute__((import_module("deox_js"), import_name("dup"))) int32_t dx_js_dup(int32_t slot);
__attribute__((import_module("deox_js"), import_name("live"))) int32_t dx_js_live(void);
/* A js.Promise is a number the host settles as a fetch's: forget lets
 * one go, and dx_rt_js_wait parks the task until it has settled, or is
 * ENOTSUP outside a page; only the runtime with tasks defines it. */
__attribute__((import_module("deox_js"), import_name("forget"))) void dx_js_forget(int32_t id);
int dx_rt_js_wait(int32_t id);
/* js.promise's promise, which the program resolves or rejects, and
 * js.func's function of a closure, which JavaScript calls through the
 * export dx_js_invoke until func_drop. */
__attribute__((import_module("deox_js"), import_name("promise_new"))) int32_t dx_js_promise_new(void);
__attribute__((import_module("deox_js"), import_name("func_new"))) int32_t dx_js_func_new(void *closure);
__attribute__((import_module("deox_js"), import_name("func_drop"))) void dx_js_func_drop(void *closure);
/* How deep JavaScript has called into the module, through exports and
 * js.Funcs, in which nothing parks; and the string result of an export,
 * held until the host has read it. */
extern int dx_js_depth;
/* A page's ways in from JavaScript, as an export is C's (SPEC §11.16):
 * the live js.Funcs, counted by std/js's func_value and func_free; and
 * whether a unit exports a function to JavaScript, a symbol such a
 * unit defines, whose address is 0 when none does. While either is
 * there, a page waits for a call rather than report a deadlock. */
extern int dx_js_ways_in;
extern const char dx_js_exports __attribute__((weak));
char *dx_js_ret(dx_string s);
uintptr_t dx_js_enter(void);
void dx_js_leave(uintptr_t old);
#endif

/* Before each atomic operation of the program: under the simulator a
 * point where another task may run (docs/simulation.md, step 8), and
 * nothing in any other build. */
#ifdef DX_SIM
void dx_sim_yield_point(void);
#define DX_SIM_YIELD_POINT() dx_sim_yield_point()
#else
#define DX_SIM_YIELD_POINT() ((void)0)
#endif

#endif /* DX_CORE_H */
