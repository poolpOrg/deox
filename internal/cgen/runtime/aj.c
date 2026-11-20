#include "aj.h"

#include <inttypes.h>
#include <stdatomic.h>
#include <math.h>
#include <time.h>
#include "aj_os.h"

/* errno of the thread this task is on now. The C library declares the
 * function behind errno const, so a compiler may ask for the address
 * once in a function and keep it; a function that parks and wakes on
 * another worker would then read the errno of the thread it left. Every
 * function here that can park reads errno through this instead, which
 * is not inlined and so asks again each time. */
__attribute__((noinline)) static int aj_errno(void) { return errno; }

/* ------------------------------------------------------------------ */
/* Valgrind                                                            */

/* Valgrind follows one stack per thread and takes a stack pointer that
 * jumps elsewhere for a wild one: every access to a task's stack was
 * reported as an invalid read or write. The runtime tells it where the
 * task stacks are, with Valgrind's client requests: a sequence of
 * instructions that does nothing on a real processor (four rotations
 * that add up to none, and an exchange or an or of a register with
 * itself) and that Valgrind recognises in the code it translates.
 *
 * AJ_VALGRIND_REQUEST and the request numbers below are taken from
 * valgrind.h and memcheck.h of Valgrind 3.22
 * (VALGRIND_DO_CLIENT_REQUEST_EXPR for amd64 and arm64,
 * VG_USERREQ__RUNNING_ON_VALGRIND, VG_USERREQ__STACK_REGISTER,
 * VG_USERREQ__STACK_DEREGISTER, VG_USERREQ__CHANGE_ERR_DISABLEMENT,
 * VG_USERREQ__MAKE_MEM_UNDEFINED, VG_USERREQ__MAKE_MEM_DEFINED), so
 * that the runtime needs no header a system may not have. They are an
 * altered excerpt of those files, not the original, and the notice
 * both carry applies to them:
 *
 *   Copyright (C) 2000-2017 Julian Seward.  All rights reserved.
 *
 *   Redistribution and use in source and binary forms, with or without
 *   modification, are permitted provided that the following conditions
 *   are met:
 *
 *   1. Redistributions of source code must retain the above copyright
 *      notice, this list of conditions and the following disclaimer.
 *
 *   2. The origin of this software must not be misrepresented; you must
 *      not claim that you wrote the original software.  If you use this
 *      software in a product, an acknowledgment in the product
 *      documentation would be appreciated but is not required.
 *
 *   3. Altered source versions must be plainly marked as such, and must
 *      not be misrepresented as being the original software.
 *
 *   4. The name of the author may not be used to endorse or promote
 *      products derived from this software without specific prior written
 *      permission.
 *
 *   THIS SOFTWARE IS PROVIDED BY THE AUTHOR ``AS IS'' AND ANY EXPRESS
 *   OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE IMPLIED
 *   WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE
 *   ARE DISCLAIMED.  IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY
 *   DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
 *   DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE
 *   GOODS OR SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS
 *   INTERRUPTION) HOWEVER CAUSED AND ON ANY THEORY OF LIABILITY,
 *   WHETHER IN CONTRACT, STRICT LIABILITY, OR TORT (INCLUDING
 *   NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE OF THIS
 *   SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE. */
#if defined(AJ_OS_NO_VALGRIND)
/* A system Valgrind does not run on (aj_os.h). */
#define AJ_VALGRIND_REQUEST(dflt, request, arg1, arg2) ((void)(arg1), (void)(arg2), (unsigned long int)(dflt))
#elif defined(__x86_64__)
#define AJ_VALGRIND_REQUEST(dflt, request, arg1, arg2)                        \
	__extension__({                                                           \
		volatile unsigned long int zzq_args[6];                               \
		volatile unsigned long int zzq_result;                                \
		zzq_args[0] = (unsigned long int)(request);                           \
		zzq_args[1] = (unsigned long int)(arg1);                              \
		zzq_args[2] = (unsigned long int)(arg2);                              \
		zzq_args[3] = 0;                                                      \
		zzq_args[4] = 0;                                                      \
		zzq_args[5] = 0;                                                      \
		__asm__ volatile("rolq $3,  %%rdi ; rolq $13, %%rdi\n\t"              \
		                 "rolq $61, %%rdi ; rolq $51, %%rdi\n\t"              \
		                 /* %RDX = client_request ( %RAX ) */                 \
		                 "xchgq %%rbx,%%rbx"                                  \
		                 : "=d"(zzq_result)                                   \
		                 : "a"(&zzq_args[0]), "0"((unsigned long int)(dflt))  \
		                 : "cc", "memory");                                   \
		zzq_result;                                                           \
	})
#elif defined(__aarch64__)
#define AJ_VALGRIND_REQUEST(dflt, request, arg1, arg2)                        \
	__extension__({                                                           \
		volatile unsigned long int zzq_args[6];                               \
		volatile unsigned long int zzq_result;                                \
		zzq_args[0] = (unsigned long int)(request);                           \
		zzq_args[1] = (unsigned long int)(arg1);                              \
		zzq_args[2] = (unsigned long int)(arg2);                              \
		zzq_args[3] = 0;                                                      \
		zzq_args[4] = 0;                                                      \
		zzq_args[5] = 0;                                                      \
		__asm__ volatile("mov x3, %1\n\t" /*default*/                         \
		                 "mov x4, %2\n\t" /*ptr*/                             \
		                 "ror x12, x12, #3  ;  ror x12, x12, #13 \n\t"        \
		                 "ror x12, x12, #51 ;  ror x12, x12, #61 \n\t"        \
		                 /* X3 = client_request ( X4 ) */                     \
		                 "orr x10, x10, x10\n\t"                              \
		                 "mov %0, x3" /*result*/                              \
		                 : "=r"(zzq_result)                                   \
		                 : "r"((unsigned long int)(dflt)), "r"(&zzq_args[0])  \
		                 : "cc", "memory", "x3", "x4");                       \
		zzq_result;                                                           \
	})
#else
#define AJ_VALGRIND_REQUEST(dflt, request, arg1, arg2) ((unsigned long int)(dflt))
#endif
#define AJ_VG_RUNNING_ON_VALGRIND 0x1001
#define AJ_VG_STACK_REGISTER 0x1501
#define AJ_VG_STACK_DEREGISTER 0x1502
#define AJ_VG_MAKE_MEM_UNDEFINED 0x4D430001 /* memcheck's: 'M', 'C', 1 */
#define AJ_VG_MAKE_MEM_DEFINED 0x4D430002
#define AJ_VG_CHANGE_ERR_DISABLEMENT 0x1801

/* Set once, before the first task: whether the program runs under
 * Valgrind. */
static bool aj_valgrind;

/* Tells Valgrind of a stack, and returns the name it gives it; natively
 * nothing and 0. */
static unsigned long aj_vg_stack_register(void *stack, aj_size size) {
	return AJ_VALGRIND_REQUEST(0, AJ_VG_STACK_REGISTER, stack, (char *)stack + size);
}

/* A call is about to be made with the stack pointer moved to sp
 * (aj_call_on_stack), on a stack that is in use further up: a worker's
 * own under its scheduler, a task's under a foreign call. Memcheck
 * takes the move for the switch it is and marks nothing, and then
 * reports the return address the call pushes, the one word written
 * there before a frame is opened in the ordinary way, as written to
 * memory nobody owns. It is told that the word may be written. */
static inline void aj_vg_enter_stack(void *sp) {
	if (aj_valgrind) (void)AJ_VALGRIND_REQUEST(0, AJ_VG_MAKE_MEM_UNDEFINED, (uintptr_t)sp - sizeof(void *), sizeof(void *));
}

/* The stacks that are unmapped again, the large ones, are deregistered
 * first, which takes the name Valgrind gave: kept here, and only under
 * Valgrind. */
static struct {
	pthread_mutex_t mu;
	struct {
		void *stack;
		unsigned long id;
	} *v;
	int n, cap;
} aj_vg_big = { .mu = PTHREAD_MUTEX_INITIALIZER };

static void aj_vg_big_register(void *stack, aj_size size) {
	if (!aj_valgrind) return;
	unsigned long id = aj_vg_stack_register(stack, size);
	pthread_mutex_lock(&aj_vg_big.mu);
	if (aj_vg_big.n == aj_vg_big.cap) {
		aj_vg_big.cap = aj_vg_big.cap ? aj_vg_big.cap * 2 : 8;
		aj_vg_big.v = realloc(aj_vg_big.v, sizeof *aj_vg_big.v * (aj_size)aj_vg_big.cap);
		if (aj_vg_big.v == NULL) abort();
	}
	aj_vg_big.v[aj_vg_big.n].stack = stack;
	aj_vg_big.v[aj_vg_big.n].id = id;
	aj_vg_big.n++;
	pthread_mutex_unlock(&aj_vg_big.mu);
}

static void aj_vg_big_deregister(void *stack) {
	if (!aj_valgrind) return;
	pthread_mutex_lock(&aj_vg_big.mu);
	for (int i = 0; i < aj_vg_big.n; i++) {
		if (aj_vg_big.v[i].stack != stack) continue;
		(void)AJ_VALGRIND_REQUEST(0, AJ_VG_STACK_DEREGISTER, aj_vg_big.v[i].id, 0);
		aj_vg_big.v[i] = aj_vg_big.v[--aj_vg_big.n];
		break;
	}
	pthread_mutex_unlock(&aj_vg_big.mu);
}

int aj_argc;
char **aj_argv;
static uint32_t aj_rand_state = 0x9e3779b9u;
static pthread_mutex_t aj_print_mu = PTHREAD_MUTEX_INITIALIZER;

uint64_t aj_hash_k0, aj_hash_k1;
uint64_t aj_hash_a0, aj_hash_a1, aj_hash_b0, aj_hash_b1;

aj_u64 aj_rt_entropy(void);
aj_u64 aj_rt_splitmix(aj_u64 *state);
/* The random bytes being asked for are the keys below: a failure says
 * what would let the program run without them. */
static bool aj_random_seeding;

/* The keys of the tables' hashes (aj.h): six words of the system's
 * entropy, different in every process, so that neither the slots a set
 * of keys falls in nor the order a table is walked in can be known
 * beforehand. They come from the source std/rand has, and like it the
 * program ends with the reason when the system gives none: keys a
 * stranger can guess are what the keys are there to prevent, and a
 * program must not run on them without having said so.
 * ALJUNA_HASH_SEED, a number, fixes them, and nothing is asked of the
 * system: for a run that must be repeated exactly, for the tests of
 * the hashes themselves, and for a system with no random source. */
static void aj_hash_seed(void) {
	uint64_t *keys[6] = { &aj_hash_k0, &aj_hash_k1, &aj_hash_a0, &aj_hash_a1, &aj_hash_b0, &aj_hash_b1 };
	const char *env = getenv("ALJUNA_HASH_SEED");
	if (env != NULL && *env != '\0') {
		aj_u64 state = (aj_u64)strtoull(env, NULL, 0);
		for (int i = 0; i < 6; i++) *keys[i] = aj_rt_splitmix(&state);
		return;
	}
	aj_random_seeding = true;
	for (int i = 0; i < 6; i++) *keys[i] = aj_rt_entropy();
	aj_random_seeding = false;
}

void aj_init(int argc, char **argv) {
	aj_argc = argc;
	aj_argv = argv;
	aj_hash_seed();
	aj_os_init();
	const char *seed = getenv("ALJUNA_SEED");
	if (seed != NULL) {
		uint32_t v = (uint32_t)strtoul(seed, NULL, 10);
		if (v != 0) aj_rand_state = v;
	}
}

static void aj_unwind(void);
static void aj_backtrace(void);

/* The profiler and the task dump live in their own section at the end of
 * this file; these are its hooks in the rest of the runtime. */
enum { AJ_THR_WORKER, AJ_THR_TIMER, AJ_THR_POLLER };
enum {
	AJ_WAIT_NONE, AJ_WAIT_CHAN_SEND, AJ_WAIT_CHAN_RECV, AJ_WAIT_SELECT, AJ_WAIT_FOREVER,
	AJ_WAIT_SLEEP, AJ_WAIT_FD, AJ_WAIT_WG, AJ_WAIT_MUTEX
};
static void aj_prof_init(void);
static void aj_prof_thread_start(int kind, void *worker);
static void aj_prof_poll_event(void);
static void aj_prof_slab(char *base);
static void aj_prof_flush(void);

__attribute__((noreturn)) void aj_stack_overflow(void) {
	/* The limit leaves a margin, so this runs on the overflowing task's
	 * own stack. */
	aj_panic_cstr("stack overflow");
}

__attribute__((noreturn)) void aj_xl_panic(void) {
	aj_panic_cstr("exclusivity violation: the object is modified through a ref mut handle while a borrow through another handle is live");
}

__attribute__((noreturn)) void aj_panic_cstr(const char *msg) {
	fflush(stdout);
	fprintf(stderr, "panic: %s\n", msg);
	fflush(stderr);
	aj_backtrace();
	aj_unwind();
	fflush(stdout);
	aj_cov_flush();
	aj_prof_flush();
	abort();
}

__attribute__((noreturn)) void aj_panic(aj_string msg) {
	fflush(stdout);
	fprintf(stderr, "panic: %.*s\n", (int)msg.len, aj_str_data(msg));
	fflush(stderr);
	aj_backtrace();
	aj_unwind();
	fflush(stdout);
	aj_cov_flush();
	aj_prof_flush();
	abort();
}

/* print and eprint write the line with one write(2) each under a lock,
 * so lines from different tasks never interleave and a write through
 * os.stdout() never overtakes an earlier print. */
static void aj_write_raw(int fd, const char *p, aj_size left) {
	while (left > 0) {
		ssize_t n = write(fd, p, left);
		if (n < 0) {
			if (errno == EINTR) continue;
			return;
		}
		p += n;
		left -= (aj_size)n;
	}
}

static inline uint32_t aj_block_begin(void);
static void aj_block_end(uint32_t call);

/* A write to a terminal, a pipe or a file may block (aj_block_begin):
 * the lock is taken and released in between, on one thread. */
static void aj_print_fd(int fd, aj_string s) {
	char buf[4096];
	uint32_t call = aj_block_begin();
	pthread_mutex_lock(&aj_print_mu);
	if (s.len < sizeof buf) {
		memcpy(buf, aj_str_data(s), s.len);
		buf[s.len] = '\n';
		aj_write_raw(fd, buf, s.len + 1);
	} else {
		aj_write_raw(fd, aj_str_data(s), s.len);
		aj_write_raw(fd, "\n", 1);
	}
	pthread_mutex_unlock(&aj_print_mu);
	aj_block_end(call);
}

void aj_print(aj_string s) { aj_print_fd(1, s); }
void aj_eprint(aj_string s) { aj_print_fd(2, s); }

/* ------------------------------------------------------------------ */
/* Strings                                                             */

static aj_strbuf *aj_strbuf_alloc(aj_size len) {
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + len + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	return b;
}

aj_string aj_str_from(const char *data, aj_size len) {
	aj_strbuf *b = aj_strbuf_alloc(len);
	memcpy(b->data, data, len);
	return (aj_string){b, 0, len};
}

aj_string aj_str_concat(aj_string a, aj_string b) {
	aj_strbuf *r = aj_strbuf_alloc(a.len + b.len);
	memcpy(r->data, aj_str_data(a), a.len);
	memcpy(r->data + a.len, aj_str_data(b), b.len);
	return (aj_string){r, 0, a.len + b.len};
}

bool aj_str_eq(aj_string a, aj_string b) {
	return a.len == b.len && memcmp(aj_str_data(a), aj_str_data(b), a.len) == 0;
}

int aj_str_cmp(aj_string a, aj_string b) {
	aj_size n = a.len < b.len ? a.len : b.len;
	int c = memcmp(aj_str_data(a), aj_str_data(b), n);
	if (c != 0) return c;
	return a.len < b.len ? -1 : a.len > b.len ? 1 : 0;
}

/* ------------------------------------------------------------------ */
/* strbuf                                                              */

void aj_sb_reserve(aj_sb *sb, aj_size extra) {
	if (extra <= sb->cap - sb->len) return;
	if (extra > (SIZE_MAX >> 2) - sb->len) aj_panic_cstr("out of memory");
	aj_size cap = sb->cap ? sb->cap * 2 : 64;
	while (cap < sb->len + extra) cap *= 2;
	/* The block is an aj_strbuf with room for cap bytes and the NUL
	 * that ends a string's buffer. */
	char *blk = realloc(sb->data ? sb->data - AJ_SB_HDR : NULL, AJ_SB_HDR + cap + 1);
	if (blk == NULL) aj_panic_cstr("out of memory");
	sb->data = blk + AJ_SB_HDR;
	sb->cap = cap;
}

void aj_sb_copy_within_slow(aj_sb *sb, aj_size from, aj_size n) {
	aj_size len = sb->len;
	if (from >= len) {
		if (n == 0 && from == len) return;
		aj_panic_cstr("index out of range");
	}
	if (n == 0) return;
	/* Thirty-two bytes more than asked, so that the matches that
	 * follow find the room their fixed copies need. */
	if (sb->cap - len < n || sb->cap - len - n < 32) {
		if (n > (SIZE_MAX >> 3)) aj_panic_cstr("out of memory");
		aj_sb_reserve(sb, n + 32);
	}
	char *d = sb->data + len;
	const char *s = sb->data + from;
	aj_size dist = len - from;
	if (dist >= n) {
		memcpy(d, s, n);
	} else if (dist == 1) {
		memset(d, (unsigned char)*s, n);
	} else {
		/* The pattern of dist bytes, then what is written so far
		 * again, doubling: each copy reads only bytes already there. */
		memcpy(d, s, dist);
		aj_size done = dist;
		while (done < n) {
			aj_size k = done < n - done ? done : n - done;
			memcpy(d + done, d, k);
			done += k;
		}
	}
	sb->len = len + n;
}

aj_offset aj_bytes_index(const void *hay, aj_size n, const void *needle, aj_size m) {
	if (m == 0) return 0;
	if (m > n) return -1;
	const unsigned char *h = hay, *nd = needle;
	const unsigned char *p = h, *end = h + (n - m) + 1;
	while (p < end) {
		p = memchr(p, nd[0], (size_t)(end - p));
		if (p == NULL) return -1;
		if (memcmp(p, nd, m) == 0) return (aj_offset)(p - h);
		p++;
	}
	return -1;
}

/* ASCII case mapping of a string that is all ASCII; false, and nothing
 * left allocated, when a byte above 127 is in it: those are for
 * std/unicode. The bytes are ORed together as they are mapped, so the
 * test costs no second pass, and they are mapped straight into the new
 * string's buffer. */
bool aj_str_case_ascii(aj_string s, bool upper, aj_string *out) {
	aj_strbuf *r = aj_strbuf_alloc(s.len);
	const unsigned char *d = (const unsigned char *)aj_str_data(s);
	unsigned char *o = (unsigned char *)r->data;
	unsigned char lo = upper ? 'a' : 'A', hi = upper ? 'z' : 'Z';
	uint64_t seen = 0;
	aj_size i = 0;
#if AJ_VEC
	for (; i + 16 <= s.len; i += 16) {
		uint64_t a, b;
		memcpy(&a, d + i, 8);
		memcpy(&b, d + i + 8, 8);
		seen |= a | b;
		aj_vec_case(d + i, o + i, lo, hi);
	}
#endif
	for (; i < s.len; i++) {
		unsigned char c = d[i];
		seen |= c;
		o[i] = (c >= lo && c <= hi) ? (unsigned char)(c ^ 0x20) : c;
	}
	if (seen & 0x8080808080808080ull) {
		aj_str_drop((aj_string){r, 0, s.len});
		return false;
	}
	*out = (aj_string){r, 0, s.len};
	return true;
}

void aj_sb_push_bytes(aj_sb *sb, const char *data, aj_size len) {
	/* Nothing onto a builder that has no block yet would be a copy
	 * to a null pointer. */
	if (len == 0) return;
	aj_sb_reserve(sb, len);
	memcpy(sb->data + sb->len, data, len);
	sb->len += len;
}

/* Decimal conversion by hand: snprintf parses its format and goes
 * through the locale for every call, several times the cost of the
 * digits themselves. */
void aj_sb_push_uint(aj_sb *sb, aj_uint v) {
	char tmp[20];
	int i = sizeof tmp;
	do {
		tmp[--i] = (char)('0' + v % 10);
		v /= 10;
	} while (v != 0);
	aj_sb_push_bytes(sb, tmp + i, (aj_size)(sizeof tmp - (aj_size)i));
}

void aj_sb_push_int(aj_sb *sb, aj_int v) {
	if (v < 0) {
		aj_sb_push_bytes(sb, "-", 1);
		/* Negating INT64_MIN overflows; its magnitude as unsigned is fine. */
		aj_sb_push_uint(sb, (aj_uint)0 - (aj_uint)v);
		return;
	}
	aj_sb_push_uint(sb, (aj_uint)v);
}

void aj_sb_push_u128(aj_sb *sb, aj_u128 v) {
	char tmp[40];
	int i = sizeof tmp;
	do {
		tmp[--i] = (char)('0' + (int)(v % 10));
		v /= 10;
	} while (v != 0);
	aj_sb_push_bytes(sb, tmp + i, (aj_size)(sizeof tmp - (aj_size)i));
}

void aj_sb_push_i128(aj_sb *sb, aj_i128 v) {
	if (v < 0) {
		aj_sb_push_bytes(sb, "-", 1);
		aj_sb_push_u128(sb, (aj_u128)0 - (aj_u128)v);
		return;
	}
	aj_sb_push_u128(sb, (aj_u128)v);
}

void aj_sb_push_f64(aj_sb *sb, aj_f64 v) {
	char tmp[64];
	int n = snprintf(tmp, sizeof tmp, "%g", v);
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

void aj_sb_push_bool(aj_sb *sb, aj_bool v) {
	aj_sb_push_cstr(sb, v ? "true" : "false");
}

void aj_sb_push_rune(aj_sb *sb, aj_rune r) {
	char tmp[4];
	int n;
	if (r < 0x80) { tmp[0] = (char)r; n = 1; }
	else if (r < 0x800) { tmp[0] = (char)(0xC0 | (r >> 6)); tmp[1] = (char)(0x80 | (r & 0x3F)); n = 2; }
	else if (r < 0x10000) { tmp[0] = (char)(0xE0 | (r >> 12)); tmp[1] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[2] = (char)(0x80 | (r & 0x3F)); n = 3; }
	else { tmp[0] = (char)(0xF0 | (r >> 18)); tmp[1] = (char)(0x80 | ((r >> 12) & 0x3F)); tmp[2] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[3] = (char)(0x80 | (r & 0x3F)); n = 4; }
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

/* The builder's block becomes the string's buffer: no byte is copied.
 * What the builder had in reserve is given back first, so a string
 * never holds more than its bytes. */
aj_string aj_sb_into_string(aj_sb *sb) {
	if (sb->data == NULL) return aj_str_from("", 0);
	aj_strbuf *b = (aj_strbuf *)(sb->data - AJ_SB_HDR);
	aj_size len = sb->len;
	if (sb->cap != len) {
		aj_strbuf *t = realloc(b, AJ_SB_HDR + len + 1);
		if (t != NULL) b = t;
	}
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	sb->data = NULL;
	sb->len = sb->cap = 0;
	return (aj_string){b, 0, len};
}

aj_sb aj_sb_copy(const aj_sb *sb) {
	aj_sb r = aj_sb_new();
	if (sb->len) aj_sb_push_bytes(&r, sb->data, sb->len);
	return r;
}

/* ------------------------------------------------------------------ */
/* Lists                                                               */

void aj_list_grow(aj_list_raw *l, aj_size elem_size) {
	aj_size cap = l->cap ? l->cap * 2 : 8;
	l->items = realloc(l->items, cap * elem_size);
	if (l->items == NULL) aj_panic_cstr("out of memory");
	l->cap = cap;
}

void aj_sort(void *items, aj_size n, aj_size elem_size,
	bool (*less)(void *ctx, const void *a, const void *b), void *ctx) {
	if (n < 2) return;
	char *a = items;
	char *tmp = malloc(n * elem_size);
	if (tmp == NULL) aj_panic_cstr("out of memory");
	for (aj_size width = 1; width < n; width *= 2) {
		for (aj_size lo = 0; lo < n; lo += 2 * width) {
			aj_size mid = lo + width < n ? lo + width : n;
			aj_size hi = lo + 2 * width < n ? lo + 2 * width : n;
			aj_size i = lo, j = mid, k = lo;
			while (i < mid && j < hi) {
				/* Stable: take from the right only when strictly less. */
				if (less(ctx, a + j * elem_size, a + i * elem_size)) {
					memcpy(tmp + k * elem_size, a + j * elem_size, elem_size);
					j++;
				} else {
					memcpy(tmp + k * elem_size, a + i * elem_size, elem_size);
					i++;
				}
				k++;
			}
			if (i < mid) memcpy(tmp + k * elem_size, a + i * elem_size, (mid - i) * elem_size), k += mid - i;
			if (j < hi) memcpy(tmp + k * elem_size, a + j * elem_size, (hi - j) * elem_size), k += hi - j;
			memcpy(a + lo * elem_size, tmp + lo * elem_size, (hi - lo) * elem_size);
		}
	}
	free(tmp);
}

/* ------------------------------------------------------------------ */
/* Context switching                                                   */

/* The saved registers, aj_ctx, and the three routines below are the
 * system's and the processor's (aj_os.h). */

/* void aj_ctx_switch(aj_ctx *from, aj_ctx *to): saves the callee-saved
 * state into from, restores to, and continues there. */
void aj_ctx_switch(aj_ctx *from, aj_ctx *to);

/* void aj_call_on_stack(void *sp, void (*fn)(void *), void *arg): calls
 * fn(arg) with the stack pointer at sp (16-byte aligned) and returns on
 * the original stack. The frame pointer, callee-saved, carries the
 * original stack pointer across the call. */
void aj_call_on_stack(void *sp, void (*fn)(void *), void *arg);

/* int aj_stack_strip(void): what a prologue check calls when the stack
 * pointer is in the lowest AJ_STACK_MARGIN bytes of a default-sized
 * stride. The answer is aj_stack_strip_c's: nonzero at the end of the
 * stack, zero at a stride boundary inside a larger one. Every general
 * register but the result's is returned as it was found, which is what
 * the callers were promised (aj.h): on x86-64 all of them, and the C
 * function is built not to touch the vector ones; on arm64 x9 to x15 on
 * top of what the C convention keeps. The x86-64 version may be entered
 * with the stack pointer at any alignment, so it aligns it itself. */
int aj_stack_strip_c(uintptr_t sp);

/* ------------------------------------------------------------------ */
/* Tasks                                                               */

enum { AJ_RUNNABLE, AJ_RUNNING, AJ_PARKED, AJ_FINISHED };

struct aj_sel;

/* A sleeping task's place among the timers: in the sleeper's frame, and
 * in the heap from the push to the moment it fires or is taken out. */
typedef struct aj_timer {
	int64_t deadline;
	aj_task *task;
	int at;             /* its index in the heap, -1 when not in it */
	struct aj_sel *sel; /* shared with a channel waiter in aj_sleep_or, else NULL */
} aj_timer;

struct aj_task {
	aj_pad *pads; /* cleanup handlers of the live frames, innermost first */
	/* Cycle-root buffer: candidate boxes whose count dropped without
	 * reaching zero (SPEC §2.4). Per task, so no synchronisation. */
	aj_hdr **roots;
	aj_size nroots, croots, threshold;
	aj_ctx ctx;
	void *stack;
	aj_size stack_size;
	void (*fn)(void *);
	void *arg;
	int state;
	bool is_main;
	/* Foreign calls in progress and callbacks from them (SPEC §6.1):
	 * task_sp is where the task's stack was left by the innermost foreign
	 * call, sys_sp where the system stack was left by the innermost
	 * callback, so nested switches never overwrite live frames. */
	int foreign, callback;
	uintptr_t task_sp, sys_sp;
	aj_task *next; /* run queue link */
	/* Set by a parking task: unlocked by the worker once the task is off
	 * its stack, so a waker can never resume a task that is still running. */
	pthread_mutex_t **unlock_after;
	int unlock_count;
	/* For the task dump and the profiler: what a parked task waits on,
	 * the frame of the innermost foreign call, and whether stack and
	 * stack_size are being swapped (aj_with_stack) and disagree. */
	int wait;
	void *wait_on;
	uintptr_t task_fp;
	volatile bool swapping;
#ifdef AJ_ASAN
	void *asan_fake; /* the sanitizer's fake frames of this task while it is off a thread */
#endif
};

/* The last word of a task's stack names the task while it lives: the
 * task dump finds every task by reading that word of every stack, so
 * spawning one costs a store and no lock. */
#define AJ_STACK_OWNER(stack, size) ((aj_task **)((char *)(stack) + (size) - sizeof(aj_task *)))
static aj_task *aj_main_task_ptr;

#define AJ_LOCAL_CAP 256

/* A worker is two things, as in Go: the state tasks are scheduled
 * with (aj_proc: the next slot, the ring, what a thread caches while it
 * runs tasks), of which there are ALJUNA_WORKERS, and the OS thread that
 * holds one and runs its tasks (aj_worker). They part when a task stays
 * in foreign code: the thread is C's for as long as the call lasts, and
 * the monitor gives the state to another thread (aj_mon_scan) so that
 * what is queued there, and what becomes runnable meanwhile, runs.
 *
 * status says who may use a proc. Zero: the thread that holds it. A
 * thread that enters foreign code leaves there the number of the call,
 * which is odd and the proc's own count (fcall), and whoever moves that
 * back to zero with a compare-and-swap holds the proc from then on: the
 * same thread when its call returns, which is all a short call costs,
 * or the monitor on behalf of another thread. The number lets the
 * monitor tell one long call from many short ones, and a thread that
 * comes back late from another thread's call. */
typedef struct aj_proc {
	int id;
	_Atomic uint32_t status;
	uint32_t fcall; /* the holder's */
	/* The task readied last by the running task: run next, on this very
	 * thread, so a hand-off between two tasks never leaves the core. Only
	 * the holder fills it; a worker with nothing to do takes from it what
	 * has waited AJ_NEXT_GRACE_NS (aj_steal_next), which next_seq, counting
	 * the fills, lets it tell. */
	_Atomic(aj_task *) runnext;
	_Atomic uint32_t next_seq;
	uint32_t *seen;   /* aj_steal_next's: the other procs' next_seq */
	int64_t noted_at; /* and when they were noted, or 0 */
	uint32_t tick;    /* scheduling turns, for the fairness checks */
	/* A ring of runnable tasks; stealers take from it under mu. */
	pthread_mutex_t mu;
	aj_task *local[AJ_LOCAL_CAP];
	uint32_t head, tail;
	uint32_t rng;
	bool spinning; /* counted in aj_sched.spinning */
	/* A few stacks of finished tasks, reused without the global lock. */
	void *stacks[16];
	int nstacks;
	struct aj_proc *pending; /* aj_mon.pending's link */
} aj_proc;

typedef struct aj_worker {
	aj_ctx ctx; /* the thread's scheduler loop, while a task runs */
	aj_task *current;
	int id; /* the thread's number: its place in aj_stop.threads */
	/* The proc this thread holds, or left when it entered foreign code;
	 * NULL once it found that one taken (aj_proc_lost), until it is
	 * given another. Only the thread itself reads it, and writes it but
	 * for the monitor's gift to a spare. */
	aj_proc *p;
	bool ending; /* this thread began the end of the process (aj_stop) */
	/* A thread without a proc waits here for one (aj_spare_wait). */
	struct aj_worker *spare_next;
	pthread_cond_t cv;
#ifdef AJ_ASAN
	/* The thread's own stack, as the sanitizer reported it when the
	 * first task left it, and its fake frames while a task runs. */
	const void *asan_bottom;
	size_t asan_size;
	void *asan_fake;
#endif
} aj_worker;

static __thread aj_worker *aj_cur_worker;

/* A task may resume on another OS thread after it parks, so thread-local
 * state must be re-read through a call the compiler cannot hoist across
 * the switch. */
static __attribute__((noinline)) aj_worker *aj_worker_now(void) {
	__asm__ volatile("" ::: "memory");
	return aj_cur_worker;
}

uintptr_t aj_stack_mask;

/* AddressSanitizer keeps the bounds of the stack each thread is on: it
 * unpoisons that stack at a call that does not return and keeps its
 * fake frames by it. The runtime moves between stacks of its own, which
 * the sanitizer has to be told at every move or it reports the frames
 * of one stack as wild writes into another: the fiber interface of
 * <sanitizer/common_interface_defs.h>, a start before each switch and a
 * finish after it. Each of the four functions goes next to an
 * aj_ctx_switch and is nothing in an uninstrumented build; a call on
 * another stack (aj_call_on_stack) goes through AJ_CALL_ON_STACK. */
#ifdef AJ_ASAN
void __sanitizer_start_switch_fiber(void **fake_stack_save, const void *bottom, size_t size);
void __sanitizer_finish_switch_fiber(void *fake_stack_save, const void **bottom_old, size_t *size_old);

/* The worker is about to run t. */
static void aj_asan_to_task(aj_worker *w, aj_task *t) {
	__sanitizer_start_switch_fiber(&w->asan_fake, t->stack, t->stack_size);
}
/* The worker is back on its thread's stack. */
static void aj_asan_in_worker(aj_worker *w) {
	__sanitizer_finish_switch_fiber(w->asan_fake, NULL, NULL);
}
/* t is about to leave its stack for the worker's, for good when it has
 * ended: its fake frames are then freed, not kept. */
static void aj_asan_to_worker(aj_task *t, bool ended) {
	aj_worker *w = aj_worker_now();
	__sanitizer_start_switch_fiber(ended ? NULL : &t->asan_fake, w->asan_bottom, w->asan_size);
}
/* t runs, for the first time or again, perhaps on another thread: the
 * stack it came from is that thread's. */
static void aj_asan_in_task(aj_task *t) {
	const void *bottom;
	size_t size;
	__sanitizer_finish_switch_fiber(t->asan_fake, &bottom, &size);
	t->asan_fake = NULL;
	aj_worker *w = aj_worker_now();
	w->asan_bottom = bottom;
	w->asan_size = size;
}

/* What the sanitizer does unless ASAN_OPTIONS says otherwise. Its check
 * for a use after return moves the locals of a function into fake
 * frames off the stack, which it keeps per thread: those of a task that
 * is parked when the process ends are out of the leak check's sight,
 * and what only they point to is reported as leaked. The stacks
 * themselves it can be shown (aj_lsan_stacks), so the locals stay there. */
__attribute__((used, visibility("default"), no_sanitize("address"))) const char *__asan_default_options(void) {
	return "detect_stack_use_after_return=0";
}

typedef struct aj_asan_call {
	void (*fn)(void *);
	void *arg;
} aj_asan_call;

static void aj_asan_called(void *p) {
	aj_asan_call *c = p;
	const void *bottom;
	size_t size;
	__sanitizer_finish_switch_fiber(NULL, &bottom, &size);
	c->fn(c->arg);
	__sanitizer_start_switch_fiber(NULL, bottom, size);
}

void aj_call_on_stack(void *sp, void (*fn)(void *), void *arg);
/* fn(arg) on the stack [bottom, bottom + size), entered at sp. */
static void aj_asan_call_on_stack(void *sp, void (*fn)(void *), void *arg, const void *bottom, size_t size) {
	aj_asan_call c = { fn, arg };
	void *fake = NULL;
	__sanitizer_start_switch_fiber(&fake, bottom, size);
	aj_call_on_stack(sp, aj_asan_called, &c);
	__sanitizer_finish_switch_fiber(fake, NULL, NULL);
}
#define AJ_CALL_ON_STACK(sp, fn, arg, bottom, size) aj_asan_call_on_stack(sp, fn, arg, bottom, size)
/* The leak check at the end of the process looks for what nothing
 * points to, starting from the threads' stacks and the globals. A task
 * parked then, a timer not yet due, a reader nobody closed, holds what
 * it owns on a stack the checker does not know: the stacks are named
 * as places to start from. */
void __lsan_register_root_region(const void *p, size_t size);
void __lsan_unregister_root_region(const void *p, size_t size);
#define aj_lsan_stacks(p, size) __lsan_register_root_region(p, size)
#define aj_lsan_stacks_gone(p, size) __lsan_unregister_root_region(p, size)
/* Where the stack pointer is, about: see AJ_STACK_CHECK. */
#define AJ_SP_HERE() ((uintptr_t)__builtin_frame_address(0))
#else
#define aj_asan_to_task(w, t) ((void)0)
#define aj_asan_in_worker(w) ((void)0)
#define aj_asan_to_worker(t, ended) ((void)0)
#define aj_asan_in_task(t) ((void)0)
#define AJ_CALL_ON_STACK(sp, fn, arg, bottom, size) aj_call_on_stack(sp, fn, arg)
#define aj_lsan_stacks(p, size) ((void)0)
#define aj_lsan_stacks_gone(p, size) ((void)0)
#endif

/* Larger stacks kept mapped for the next task that asks for one. */
#define AJ_BIG_POOL 16

static struct {
	pthread_mutex_t mu;
	pthread_cond_t cv;
	aj_task *head, *tail; /* the global queue */
	_Atomic int idle;     /* workers parked on cv */
	_Atomic int spinning; /* workers looking for work after a wake-up */
	int wakes;            /* wake-ups sent and not yet taken: never more than idle */
	int nworkers; /* the number of procs */
	aj_proc **procs;
	aj_size stack_size; /* the default, a power of two */
	/* Stacks of finished tasks, reused: those of the default size, and
	 * a few larger ones. */
	void **free_stacks;
	int nfree, cfree;
	struct {
		void *stack;
		aj_size size;
	} big[AJ_BIG_POOL];
	int nbig;
} aj_sched = { .mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER };

int aj_exit_code;

/* The end of the process (the main task returned, or os.exit): the
 * runtime's threads leave their loops and are joined before exit is
 * called, so that exit handlers, C's and the libraries', do not run
 * under threads still at work, and a leak checker finds no thread
 * abandoned with what the C library allocated for it. threads holds
 * the workers by id, worker 0 being the program's first thread, then
 * the poller and the timer. */
typedef struct aj_rt_thread {
	pthread_t th;
	bool started; /* by pthread_create, and not yet joined or detached */
	bool done;    /* left its loop; under aj_stop.mu */
} aj_rt_thread;

static struct {
	_Atomic int on;
	int code;
	pthread_mutex_t mu;
	pthread_cond_t cv;
	aj_rt_thread *threads;
	int n;
	bool handoff; /* worker 0 is to finish: join the rest, call exit */
} aj_stop = { .mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER };

static inline bool aj_stopping(void) { return atomic_load_explicit(&aj_stop.on, memory_order_relaxed) != 0; }

static inline aj_task *aj_current(void) { return aj_worker_now()->current; }

/* Whether a prologue check that fired at sp found the end of the stack
 * (1) or only a stride boundary inside a larger one (0). Called from
 * aj_stack_strip, which keeps the general registers; nothing here may
 * use a vector register on the way to returning 0, and the thread-local
 * is read afresh on every call, so a task that moved is seen where it
 * is. Off any task (a callback on a thread of C's own) the stack is a
 * borrowed one of the default size, where the check is exact. */
#if defined(__x86_64__)
__attribute__((target("general-regs-only")))
#endif
__attribute__((noinline, used)) int aj_stack_strip_c(uintptr_t sp) {
	aj_worker *w = aj_cur_worker;
	if (w == NULL) return 1;
	aj_task *t = w->current;
	if (t == NULL) return 1;
	return sp - (uintptr_t)t->stack < AJ_STACK_MARGIN || sp - (uintptr_t)t->stack >= t->stack_size;
}

static inline void aj_cpu_relax(void) {
#if defined(__x86_64__)
	__asm__ volatile("pause");
#elif defined(__aarch64__)
	__asm__ volatile("yield");
#endif
}

/* The global queue, under aj_sched.mu. */
static void aj_global_push_locked(aj_task *t) {
	t->next = NULL;
	if (aj_sched.tail) aj_sched.tail->next = t; else aj_sched.head = t;
	aj_sched.tail = t;
}

static aj_task *aj_global_pop_locked(void) {
	aj_task *t = aj_sched.head;
	if (t == NULL) return NULL;
	aj_sched.head = t->next;
	if (aj_sched.head == NULL) aj_sched.tail = NULL;
	return t;
}

static void aj_mon_kick(void);

/* Wakes one parked worker when nobody is already looking for work.
 * Called after the work is where a worker can find it. No wake-up is
 * lost to the unlocked reads: a worker counts itself idle before its
 * last look at every queue (aj_next_task), and one that stops spinning
 * with work in hand wakes the next (aj_stop_spinning), so either this
 * reads the count that worker left or that worker sees this work. */
static void aj_wake_one(void) {
	if (atomic_load(&aj_sched.idle) == 0) {
		/* Work and nobody free to take it: if a worker is held by a
		 * foreign call, the monitor finds it another thread. */
		aj_mon_kick();
		return;
	}
	if (atomic_load(&aj_sched.spinning) > 0) return;
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.idle > aj_sched.wakes && aj_sched.spinning == 0) {
		aj_sched.spinning++;
		aj_sched.wakes++;
		pthread_cond_signal(&aj_sched.cv);
	}
	pthread_mutex_unlock(&aj_sched.mu);
}

/* A woken worker that found work stops spinning, and hands the baton
 * on: while it was counted, pushes woke nobody, and what they pushed may
 * be more than the one task it found. */
static void aj_stop_spinning(aj_proc *p) {
	if (!p->spinning) return;
	p->spinning = false;
	atomic_fetch_sub(&aj_sched.spinning, 1);
	aj_wake_one();
}

static void aj_global_push(aj_task *t) {
	pthread_mutex_lock(&aj_sched.mu);
	aj_global_push_locked(t);
	pthread_mutex_unlock(&aj_sched.mu);
	aj_wake_one();
}

/* Pushes onto the worker's ring; when it is full, half moves to the
 * global queue so stealers and idle workers can find it. */
static void aj_local_push(aj_proc *p, aj_task *t) {
	pthread_mutex_lock(&p->mu);
	if (p->tail - p->head == AJ_LOCAL_CAP) {
		uint32_t n = AJ_LOCAL_CAP / 2;
		pthread_mutex_lock(&aj_sched.mu);
		for (uint32_t i = 0; i < n; i++) aj_global_push_locked(p->local[(p->head++) % AJ_LOCAL_CAP]);
		pthread_mutex_unlock(&aj_sched.mu);
		pthread_mutex_unlock(&p->mu);
		aj_wake_one();
		pthread_mutex_lock(&p->mu);
	}
	p->local[(p->tail++) % AJ_LOCAL_CAP] = t;
	pthread_mutex_unlock(&p->mu);
}

static aj_task *aj_local_pop(aj_proc *p) {
	pthread_mutex_lock(&p->mu);
	aj_task *t = NULL;
	if (p->tail != p->head) t = p->local[(p->head++) % AJ_LOCAL_CAP];
	pthread_mutex_unlock(&p->mu);
	return t;
}

/* Takes half of a victim's ring into w's; returns one to run. */
static aj_task *aj_steal(aj_proc *p, aj_proc *victim) {
	pthread_mutex_lock(&victim->mu);
	uint32_t n = (victim->tail - victim->head + 1) / 2;
	if (n == 0) {
		pthread_mutex_unlock(&victim->mu);
		return NULL;
	}
	aj_task *first = victim->local[(victim->head++) % AJ_LOCAL_CAP];
	pthread_mutex_lock(&p->mu);
	for (uint32_t i = 1; i < n && p->tail - p->head < AJ_LOCAL_CAP; i++)
		p->local[(p->tail++) % AJ_LOCAL_CAP] = victim->local[(victim->head++) % AJ_LOCAL_CAP];
	pthread_mutex_unlock(&p->mu);
	pthread_mutex_unlock(&victim->mu);
	return first;
}

static void aj_ready(aj_task *t) {
	t->state = AJ_RUNNABLE;
	aj_worker *w = aj_cur_worker;
	aj_proc *p = w == NULL ? NULL : w->p;
	if (p == NULL) {
		/* From the poller or timer thread, or in a callback from C on
		 * a thread whose proc was taken meanwhile. */
		aj_global_push(t);
		return;
	}
	aj_task *old;
	if (aj_sched.nworkers == 1) {
		/* Nobody to take from the slot: no need to lock the bus. */
		old = atomic_load_explicit(&p->runnext, memory_order_relaxed);
		atomic_store_explicit(&p->runnext, t, memory_order_relaxed);
	} else {
		/* Another worker may be taking what is there; and the wake-up
		 * below must read the idle count after this store is seen. */
		old = atomic_exchange(&p->runnext, t);
		atomic_store_explicit(&p->next_seq, atomic_load_explicit(&p->next_seq, memory_order_relaxed) + 1, memory_order_release);
	}
	if (old != NULL) aj_local_push(p, old);
	/* Someone else can take the displaced task, or t itself if this
	 * task runs on for long. */
	aj_wake_one();
}

/* How long a task waits in a next slot before a worker with nothing to
 * do takes it. The slot is for the task that readies another and parks,
 * which takes some hundred nanoseconds: within the grace the two stay
 * on one core, and past it the readying task is computing and the other
 * would wait for as long as it does. */
#define AJ_NEXT_GRACE_NS 10000

/* Takes a task that has sat in another worker's next slot for the grace
 * period. The first call notes every filled slot; a later one, once the
 * grace is over, takes from a slot that was not refilled meanwhile, and
 * notes again. */
static aj_task *aj_steal_next(aj_proc *p) {
	int n = aj_sched.nworkers;
	if (n == 1) return NULL;
	for (int round = 0; round < 2; round++) {
		if (p->noted_at != 0) {
			if (aj_now_ns() - p->noted_at < AJ_NEXT_GRACE_NS) return NULL;
			p->noted_at = 0;
			for (int i = 0; i < n; i++) {
				if (p->seen[i] == 0) continue;
				aj_proc *v = aj_sched.procs[i];
				if (((atomic_load_explicit(&v->next_seq, memory_order_acquire) << 1) | 1) != p->seen[i]) continue;
				aj_task *t = atomic_load_explicit(&v->runnext, memory_order_acquire);
				if (t != NULL && atomic_compare_exchange_strong(&v->runnext, &t, NULL)) return t;
			}
		}
		if (round == 1) break;
		bool any = false;
		for (int i = 0; i < n; i++) {
			aj_proc *v = aj_sched.procs[i];
			/* An odd mark is a slot seen filled. */
			p->seen[i] = 0;
			if (v == p || atomic_load(&v->runnext) == NULL) continue;
			p->seen[i] = (atomic_load_explicit(&v->next_seq, memory_order_acquire) << 1) | 1;
			any = true;
		}
		if (!any) return NULL;
		p->noted_at = aj_now_ns();
		return NULL;
	}
	return NULL;
}

/* Takes one task, and a batch for w's ring, from the global queue. */
static aj_task *aj_global_take(aj_proc *p) {
	pthread_mutex_lock(&aj_sched.mu);
	aj_task *t = aj_global_pop_locked();
	if (t != NULL) {
		/* Bring a batch along so the next few are local. */
		pthread_mutex_lock(&p->mu);
		for (int i = 0; i < 32 && aj_sched.head != NULL && p->tail - p->head < AJ_LOCAL_CAP; i++)
			p->local[(p->tail++) % AJ_LOCAL_CAP] = aj_global_pop_locked();
		pthread_mutex_unlock(&p->mu);
	}
	pthread_mutex_unlock(&aj_sched.mu);
	return t;
}

/* One task from another worker's ring, with half of what else is there. */
static aj_task *aj_steal_any(aj_proc *p) {
	for (int i = 0; i < aj_sched.nworkers; i++) {
		p->rng = p->rng * 1664525u + 1013904223u;
		aj_proc *v = aj_sched.procs[(p->rng >> 16) % (uint32_t)aj_sched.nworkers];
		if (v == p || v->tail == v->head) continue;
		aj_task *t = aj_steal(p, v);
		if (t != NULL) return t;
	}
	return NULL;
}

#define AJ_SPINS 50

/* Finds the next task for w: its next slot, its ring, the global queue,
 * then other workers' rings and next slots; spins briefly, then parks. */
static aj_task *aj_next_task(aj_proc *p) {
	int spins = 0;
	/* Fairness, as Go keeps it: tasks that hand work to each other
	 * through channels refill the next slot for ever, so now and then
	 * the global queue, where the timer and the poller put what they
	 * wake, and the ring are served first. */
	p->tick++;
	if (p->tick % 61 == 0 && aj_sched.head != NULL) {
		pthread_mutex_lock(&aj_sched.mu);
		aj_task *g = aj_global_pop_locked();
		pthread_mutex_unlock(&aj_sched.mu);
		if (g != NULL) return g;
	}
	if (p->tick % 31 == 0 && p->tail != p->head) {
		aj_task *displaced = atomic_exchange(&p->runnext, NULL);
		if (displaced != NULL) aj_local_push(p, displaced);
	}
	for (;;) {
		aj_task *t = atomic_load_explicit(&p->runnext, memory_order_relaxed);
		/* Only this worker fills the slot: one that is gone was taken. */
		if (t != NULL) {
			if (aj_sched.nworkers == 1) atomic_store_explicit(&p->runnext, NULL, memory_order_relaxed);
			else if (!atomic_compare_exchange_strong(&p->runnext, &t, NULL)) t = NULL;
		}
		if (t == NULL) t = aj_local_pop(p);
		if (t == NULL && aj_sched.head != NULL) t = aj_global_take(p); /* unlocked hint; the pop re-checks */
		if (t == NULL) t = aj_steal_any(p);
		if (t == NULL) t = aj_steal_next(p);
		if (t != NULL) {
			aj_stop_spinning(p);
			return t;
		}
		if (aj_stopping()) return NULL;
		if (spins < AJ_SPINS) {
			spins++;
			sched_yield();
			continue;
		}
		/* Nothing anywhere. The worker counts itself idle, so that a
		 * push from here on sends a wake-up, and looks once more for
		 * what was pushed before and woke nobody. */
		pthread_mutex_lock(&aj_sched.mu);
		if (p->spinning) {
			p->spinning = false;
			aj_sched.spinning--;
		}
		aj_sched.idle++;
		pthread_mutex_unlock(&aj_sched.mu);
		if (!aj_stopping()) {
			if (aj_sched.head != NULL) t = aj_global_take(p);
			if (t == NULL) t = aj_steal_any(p);
			if (t == NULL) {
				p->noted_at = 0;
				t = aj_steal_next(p);
			}
		}
		pthread_mutex_lock(&aj_sched.mu);
		if (t == NULL && p->noted_at != 0) {
			/* A next slot was filled: the worker sleeps through the grace
			 * where a wake-up still reaches it, then looks again. */
			struct timespec until;
			clock_gettime(CLOCK_REALTIME, &until);
			until.tv_nsec += AJ_NEXT_GRACE_NS;
			if (until.tv_nsec >= 1000000000L) {
				until.tv_sec++;
				until.tv_nsec -= 1000000000L;
			}
			while (aj_sched.wakes == 0 && !aj_stopping()) {
				if (pthread_cond_timedwait(&aj_sched.cv, &aj_sched.mu, &until) != 0) break;
			}
			if (aj_sched.wakes == 0 && !aj_stopping()) {
				pthread_mutex_unlock(&aj_sched.mu);
				while (p->noted_at != 0 && aj_now_ns() - p->noted_at < AJ_NEXT_GRACE_NS) aj_cpu_relax();
				if (p->noted_at != 0) t = aj_steal_next(p);
				p->noted_at = 0;
				pthread_mutex_lock(&aj_sched.mu);
			}
		}
		/* Set before the broadcast that is sent under this lock. */
		while (t == NULL && aj_sched.wakes == 0 && !aj_stopping()) pthread_cond_wait(&aj_sched.cv, &aj_sched.mu);
		aj_sched.idle--;
		/* A wake-up counted one spinning worker. This one takes it when
		 * it was woken, and when it leaves with work and no idle worker
		 * would be left for it. */
		if (aj_sched.wakes > 0 && (t == NULL || aj_sched.wakes > aj_sched.idle)) {
			aj_sched.wakes--;
			p->spinning = true;
		}
		pthread_mutex_unlock(&aj_sched.mu);
		if (t != NULL) {
			aj_stop_spinning(p);
			return t;
		}
		if (aj_stopping()) return NULL;
		spins = 0;
	}
}

/* Stacks come from slabs of AJ_STACK_SLAB stacks in one mapping, each
 * aligned to the stack size, with no guard pages (SPEC §6.1): overflow
 * is caught by the prologue check generated into every function, which
 * finds the stack's base by masking the stack pointer. Linux caps a
 * process at about 65k mappings; guard pages would split each slab into
 * 2*AJ_STACK_SLAB of them. */
#define AJ_STACK_SLAB 32
/* Free stacks kept warm (pages resident) before the rest are returned. */
#define AJ_STACK_POOL_KEEP 256

/* A stack size as the allocator hands them out: a power of two, never
 * less than floor. */
static aj_size aj_stack_round(aj_size bytes, aj_size floor) {
	aj_size size = floor;
	while (size < bytes && size <= SIZE_MAX / 2) size *= 2;
	return size;
}

/* A stack larger than the default is a mapping of its own, aligned to
 * the default size so the prologue check's strides start at its base.
 * There are few of them (the main task's, those of runtime.with_stack),
 * so a mapping each is no threat to the mapping limit; a freed one gives
 * its pages back and stays mapped for the next of its size, up to
 * AJ_BIG_POOL of them. */
static void *aj_big_stack_alloc(aj_size size) {
	pthread_mutex_lock(&aj_sched.mu);
	for (int i = 0; i < aj_sched.nbig; i++) {
		if (aj_sched.big[i].size != size) continue;
		void *s = aj_sched.big[i].stack;
		aj_sched.big[i] = aj_sched.big[--aj_sched.nbig];
		pthread_mutex_unlock(&aj_sched.mu);
		return s;
	}
	pthread_mutex_unlock(&aj_sched.mu);
	aj_size align = aj_sched.stack_size;
	if (size > SIZE_MAX - align) aj_panic_cstr("cannot allocate a task stack");
	char *s = aj_os_stack_map(size, align);
	if (s == NULL) aj_panic_cstr("cannot allocate a task stack");
	aj_vg_big_register(s, size);
	aj_lsan_stacks(s, size);
	return s;
}

static void aj_big_stack_free(void *stack, aj_size size) {
	/* Released before it is listed: once listed it may be taken. */
	aj_os_stack_release(stack, size);
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.nbig < AJ_BIG_POOL) {
		aj_sched.big[aj_sched.nbig].stack = stack;
		aj_sched.big[aj_sched.nbig].size = size;
		aj_sched.nbig++;
		pthread_mutex_unlock(&aj_sched.mu);
		return;
	}
	pthread_mutex_unlock(&aj_sched.mu);
	aj_vg_big_deregister(stack);
	aj_lsan_stacks_gone(stack, size);
	aj_os_stack_unmap(stack, size);
}

static void *aj_stack_alloc(aj_size size) {
	if (size != aj_sched.stack_size) return aj_big_stack_alloc(size);
	aj_worker *w = aj_cur_worker;
	aj_proc *p = w == NULL ? NULL : w->p;
	if (p != NULL && p->nstacks > 0) return p->stacks[--p->nstacks];
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.nfree == 0) {
		/* A slab is aligned to the stack size, so every stack in it is. */
		char *m = size > SIZE_MAX / (AJ_STACK_SLAB + 1) ? NULL : aj_os_stack_map(size * AJ_STACK_SLAB, size);
		if (m == NULL) {
			pthread_mutex_unlock(&aj_sched.mu);
			aj_panic_cstr("cannot allocate a task stack");
		}
		aj_prof_slab(m);
		aj_lsan_stacks(m, size * AJ_STACK_SLAB);
		if (aj_sched.cfree < AJ_STACK_SLAB) {
			aj_sched.cfree = AJ_STACK_SLAB;
			aj_sched.free_stacks = realloc(aj_sched.free_stacks, sizeof(void *) * (aj_size)aj_sched.cfree);
		}
		for (int i = AJ_STACK_SLAB - 1; i >= 0; i--) {
			aj_sched.free_stacks[aj_sched.nfree++] = m + (aj_size)i * size;
			/* Each its own, or a switch to a neighbour would read as
			 * one stack growing. A slab is never unmapped. */
			if (aj_valgrind) aj_vg_stack_register(m + (aj_size)i * size, size);
		}
	}
	void *s = aj_sched.free_stacks[--aj_sched.nfree];
	pthread_mutex_unlock(&aj_sched.mu);
	return s;
}

static void aj_stack_free(void *stack, aj_size size) {
	if (size != aj_sched.stack_size) {
		aj_big_stack_free(stack, size);
		return;
	}
	aj_worker *w = aj_cur_worker;
	aj_proc *p = w == NULL ? NULL : w->p;
	if (p != NULL && p->nstacks < 16) {
		p->stacks[p->nstacks++] = stack;
		return;
	}
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.nfree == aj_sched.cfree) {
		aj_sched.cfree = aj_sched.cfree ? aj_sched.cfree * 2 : 64;
		aj_sched.free_stacks = realloc(aj_sched.free_stacks, sizeof(void *) * (aj_size)aj_sched.cfree);
	}
	aj_sched.free_stacks[aj_sched.nfree++] = stack;
	bool crowded = aj_sched.nfree > AJ_STACK_POOL_KEEP;
	pthread_mutex_unlock(&aj_sched.mu);
	/* The pool holds more than a burst of tasks will need again: give
	 * this stack's pages back to the OS while keeping the mapping, so
	 * the peak of a spawn storm does not stay resident. */
	if (crowded) aj_os_stack_release(stack, size);
}

/* The first thing a new task runs. The worker it is on may change every
 * time it parks, so the current worker is re-read, never cached. */
void aj_pad_push(aj_pad *p) {
	aj_task *t = aj_current();
	p->prev = t->pads;
	t->pads = p;
}

void aj_pad_pop(void) {
	aj_task *t = aj_current();
	t->pads = t->pads->prev;
}

/* Runs every frame's cleanup handler, innermost first. Each handler is
 * unregistered before it runs, so a panic inside a destructor continues
 * with the frames above it. Outside any task (before aj_run) there is
 * nothing to run. */
static void aj_unwind(void) {
	aj_worker *w = aj_worker_now();
	if (w == NULL || w->current == NULL) return;
	aj_task *t = w->current;
	while (t->pads != NULL) {
		aj_pad *p = t->pads;
		t->pads = p->prev;
		p->fn(p->frame);
	}
}

static void aj_task_entry(void) {
	aj_task *t = aj_current();
	aj_asan_in_task(t);
	t->fn(t->arg);
	/* Whatever cycles the task left behind are its own to collect. */
	if (t->nroots > 0) aj_collect_cycles();
	t->state = AJ_FINISHED;
	aj_asan_to_worker(t, true);
	aj_ctx_switch(&t->ctx, &aj_worker_now()->ctx);
	abort();
}

static aj_task *aj_task_new(void (*fn)(void *), void *arg, aj_size stack_size) {
	aj_task *t = calloc(1, sizeof *t);
	if (t == NULL) aj_panic_cstr("out of memory");
	t->threshold = 64;
	t->fn = fn;
	t->arg = arg;
	t->stack_size = stack_size;
	t->stack = aj_stack_alloc(t->stack_size);
	/* Below the owner word (AJ_STACK_OWNER). */
	uintptr_t top = ((uintptr_t)t->stack + t->stack_size - 16) & ~(uintptr_t)15;
	aj_ctx_init(&t->ctx, t->stack, t->stack_size, top, aj_task_entry);
	*AJ_STACK_OWNER(t->stack, t->stack_size) = t;
	return t;
}

void aj_spawn(void (*fn)(void *), void *ctx) {
	aj_ready(aj_task_new(fn, ctx, aj_sched.stack_size));
}

/* The task's stack and its size name the stack it is running on, which
 * is what the prologue check and the panic trace go by, so they are
 * swapped for the duration. The task may park inside fn and come back
 * on another thread; it is the task that is kept, never the worker. */
void aj_with_stack(aj_size bytes, void (*fn)(void *), void *arg) {
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		/* A callback on a thread of C's own has only its borrowed stack. */
		fn(arg);
		return;
	}
	aj_size size = aj_stack_round(bytes, aj_sched.stack_size);
	void *stack = aj_stack_alloc(size);
	void *saved = t->stack;
	aj_size saved_size = t->stack_size;
	/* A profiling signal between the two stores must not take one
	 * stack's base with the other's size: the flag is set around them,
	 * and the compiler kept from moving the stores past it. */
	t->swapping = true;
	__asm__ volatile("" ::: "memory");
	t->stack = stack;
	t->stack_size = size;
	__asm__ volatile("" ::: "memory");
	t->swapping = false;
	aj_vg_enter_stack((char *)stack + size - 16);
	AJ_CALL_ON_STACK((char *)stack + size - 16, fn, arg, stack, size);
	t->swapping = true;
	__asm__ volatile("" ::: "memory");
	t->stack = saved;
	t->stack_size = saved_size;
	__asm__ volatile("" ::: "memory");
	t->swapping = false;
	aj_stack_free(stack, size);
}

/* The stack the caller is on is the task's, as large as aj_with_stack
 * made it; off any task (a callback on a thread of C's own) it is a
 * borrowed one of the default size. The check stops a function that
 * starts in the lowest AJ_STACK_MARGIN bytes. */
__attribute__((noinline)) aj_size aj_stack_remaining(void) {
	uintptr_t sp = (uintptr_t)__builtin_frame_address(0);
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	uintptr_t low = sp & ~aj_stack_mask;
	if (t != NULL && sp - (uintptr_t)t->stack < t->stack_size) low = (uintptr_t)t->stack;
	low += AJ_STACK_MARGIN;
	return sp > low ? sp - low : 0;
}

/* Room left below a stack pointer before switching: the frames of the
 * switching functions themselves plus the ABI's red zone. */
#ifdef AJ_ASAN
/* The instrumented frames are larger, and the frame's address stands in
 * for the stack pointer, which lies below it by the frame's locals. */
#define AJ_SWITCH_GAP 8192
#else
#define AJ_SWITCH_GAP 1024
#define AJ_SP_HERE() ({ char here_; (uintptr_t)&here_; })
#endif

/* A thread about to run code that is not the scheduler's to interrupt
 * (a foreign call, a system call that may block) leaves its proc where
 * the monitor can take it. */
static inline uint32_t aj_proc_release(aj_worker *w) {
	aj_proc *p = w->p;
	if (p == NULL) return 0;
	p->fcall += 2;
	atomic_store_explicit(&p->status, p->fcall, memory_order_release);
	return p->fcall;
}

/* And takes it back, by the number it left: true when the proc is the
 * thread's again, false when the monitor gave it away (or the thread
 * had none). The thread then has no
 * proc, w->p is NULL, and what it runs until it gets one works without:
 * tasks it readies go to the global queue and stacks come from the
 * shared pool, as they do on the poller's thread or on one of C's. */
static inline bool aj_proc_retake(aj_worker *w, uint32_t call) {
	aj_proc *p = w->p;
	if (p == NULL) return false;
	uint32_t was = call;
	if (__builtin_expect(atomic_compare_exchange_strong(&p->status, &was, 0), 1)) return true;
	w->p = NULL;
	return false;
}

/* The task's thread lost its proc while the task was in foreign code,
 * and the task is back on its own stack: it goes to the global queue,
 * for a thread that has a proc, and this thread waits for one
 * (aj_schedule). Returns when the task runs again, on whatever thread. */
static __attribute__((noinline)) void aj_proc_lost(aj_worker *w, aj_task *t) {
	t->state = AJ_RUNNABLE;
	/* Told to the sanitizer as every switch is: without it, the thread's
	 * loop finished a switch it had not been told had started. */
	aj_asan_to_worker(t, false);
	aj_ctx_switch(&t->ctx, &w->ctx);
	aj_asan_in_task(t);
}

/* Around a system call of the runtime's own that may block (a read or
 * write of a file, fsync, a write to a terminal or a pipe that is
 * full): to the monitor the same as a foreign call, without the change
 * of stack. Between the two the thread makes the call and reads errno,
 * nothing else; after aj_block_end the task may be on another thread,
 * so errno is read before it. Off a task, and under frames of C (a
 * callback), nothing moves. */
static inline uint32_t aj_block_begin(void) {
	aj_worker *w = aj_cur_worker;
	return w != NULL && w->current != NULL ? aj_proc_release(w) : 0;
}

static __attribute__((noinline)) void aj_block_end(uint32_t call) {
	if (call == 0) return;
	aj_worker *w = aj_worker_now();
	if (aj_proc_retake(w, call)) return;
	aj_task *t = w->current;
	if (t->callback > 0) return;
	aj_proc_lost(w, t);
}

/* The system calls made that way. Each returns what the call returned
 * and leaves its errno in *err. */
static __attribute__((noinline)) ssize_t aj_block_read(int fd, void *p, size_t n, int *err) {
	uint32_t call = aj_block_begin();
	ssize_t r = read(fd, p, n);
	*err = r < 0 ? errno : 0;
	aj_block_end(call);
	return r;
}

static __attribute__((noinline)) ssize_t aj_block_write(int fd, const void *p, size_t n, int *err) {
	uint32_t call = aj_block_begin();
	ssize_t r = write(fd, p, n);
	*err = r < 0 ? errno : 0;
	aj_block_end(call);
	return r;
}

/* The system stack is the worker thread's own: below the scheduler loop
 * suspended in aj_ctx_switch, or below the innermost callback when one is
 * in progress. The thread's proc is left for the monitor to take if the
 * call lasts; a call that returns to find it taken continues on another
 * thread. A call made from a callback has no proc to leave. */
void aj_foreign_call(void (*fn)(void *), void *arg) {
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		fn(arg);
		return;
	}
	uintptr_t base = t->callback > 0 ? t->sys_sp : AJ_CTX_SP(&w->ctx);
	uintptr_t saved_sp = t->task_sp, saved_fp = t->task_fp;
	t->task_sp = AJ_SP_HERE();
	t->task_fp = (uintptr_t)__builtin_frame_address(0);
	t->foreign++;
	uint32_t call = aj_proc_release(w);
	aj_vg_enter_stack((void *)((base - AJ_SWITCH_GAP) & ~(uintptr_t)15));
	AJ_CALL_ON_STACK((void *)((base - AJ_SWITCH_GAP) & ~(uintptr_t)15), fn, arg, w->asan_bottom, w->asan_size);
	/* C returns on the thread it was called on: w is still this one. */
	t->foreign--;
	t->task_sp = saved_sp;
	t->task_fp = saved_fp;
	if (!aj_proc_retake(w, call) && t->callback == 0) aj_proc_lost(w, t);
}

void aj_callback_call(void (*fn)(void *), void *arg) {
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		/* A thread of C's own, outside any task. Generated code needs an
		 * aligned task-sized stack for its prologue checks, so the thread
		 * borrows one, kept for its next callback. */
		static __thread void *stack;
		static __thread int depth;
		if (depth > 0) {
			fn(arg);
			return;
		}
		if (stack == NULL) stack = aj_stack_alloc(aj_sched.stack_size);
		depth++;
		aj_vg_enter_stack((char *)stack + aj_sched.stack_size - 16);
		AJ_CALL_ON_STACK((char *)stack + aj_sched.stack_size - 16, fn, arg, stack, aj_sched.stack_size);
		depth--;
		return;
	}
	if (t->foreign == 0) {
		/* Not called from C after all: already on the task's stack. */
		fn(arg);
		return;
	}
	uintptr_t saved_sp = t->sys_sp;
	t->sys_sp = AJ_SP_HERE();
	t->callback++;
	/* The proc was left when the foreign call began and is not taken
	 * back for the callback, which costs nothing that way and leaves
	 * the monitor one long call to see, however often it calls back.
	 * Generated code runs without a proc meanwhile (aj_proc_retake). */
	aj_proc *left = w->p;
	w->p = NULL;
	aj_vg_enter_stack((void *)((t->task_sp - AJ_SWITCH_GAP) & ~(uintptr_t)15));
	AJ_CALL_ON_STACK((void *)((t->task_sp - AJ_SWITCH_GAP) & ~(uintptr_t)15), fn, arg, t->stack, t->stack_size);
	t->callback--;
	t->sys_sp = saved_sp;
	w->p = left;
}

/* aj_park switches to the worker; the worker releases the given mutexes
 * once the task is off its stack. Returns when another task readies it. */
static void aj_park(int why, void *on, pthread_mutex_t **unlock, int n) {
	aj_task *t = aj_current();
	t->wait = why;
	t->wait_on = on;
	if (t->callback > 0) {
		for (int i = 0; i < n; i++) pthread_mutex_unlock(unlock[i]);
		aj_panic_cstr("a callback from C cannot wait: no channel, timer or socket operation inside it");
	}
	t->state = AJ_PARKED;
	t->unlock_after = unlock;
	t->unlock_count = n;
	aj_asan_to_worker(t, false);
	aj_ctx_switch(&t->ctx, &aj_worker_now()->ctx);
	aj_asan_in_task(t);
}

void aj_yield(void) {
	aj_task *t = aj_current();
	/* Inside a callback from C the frames of C lie on this task's stack
	 * between the callback and the code that called out: there is no
	 * switching away over them (aj_park panics for the same reason). A
	 * yield only offers the processor, so here it offers nothing. */
	if (t->callback > 0) return;
	t->state = AJ_RUNNABLE;
	aj_asan_to_worker(t, false);
	aj_ctx_switch(&t->ctx, &aj_worker_now()->ctx);
	aj_asan_in_task(t);
}

/* The monitor (aj_mon_scan, on the timer's thread) and the threads it
 * keeps for procs it takes from foreign calls.
 *
 * spares are threads without a proc, each waiting on its own condition
 * variable: a thread whose proc was taken ends up here once its call
 * has returned and its task is requeued, so there are never more
 * threads than the workers plus the foreign calls that were taken from
 * at one time, and never more than max_threads. At that limit a proc
 * stays with its call, which then holds a worker as every such call did
 * before. pending holds a proc that was taken and found no thread (one
 * could not be created): the next spare takes it. All under mu. */
static struct {
	pthread_mutex_t mu;
	aj_worker *spares;
	aj_proc *pending;
	int nthreads, max_threads;
	_Atomic int armed;  /* the monitor is scanning, or will: no kick needed */
	_Atomic int kicked; /* a kick it has not seen yet */
	/* The monitor's own: the call each proc was in at the last scan,
	 * and at how many scans in a row it was in one. */
	uint32_t *seen;
	uint8_t *streak;
} aj_mon = { .mu = PTHREAD_MUTEX_INITIALIZER };

#define AJ_MAX_THREADS 256

static void aj_poll_init(void);
static void aj_timer_init(void);
static void aj_poll_stop(void);
static void aj_timer_stop(void);

/* Begins the end of the process with this exit code: every thread of
 * the runtime is told to leave its loop. False when another thread
 * began it first, with its own code. */
static bool aj_stop_begin(int code) {
	int expected = 0;
	if (!atomic_compare_exchange_strong(&aj_stop.on, &expected, 1)) return false;
	aj_stop.code = code;
	pthread_mutex_lock(&aj_sched.mu);
	pthread_cond_broadcast(&aj_sched.cv);
	pthread_mutex_unlock(&aj_sched.mu);
	pthread_mutex_lock(&aj_mon.mu);
	for (aj_worker *w = aj_mon.spares; w != NULL; w = w->spare_next) pthread_cond_signal(&w->cv);
	pthread_mutex_unlock(&aj_mon.mu);
	aj_timer_stop();
	aj_poll_stop();
	return true;
}

/* A thread of the runtime has left its loop. */
static void aj_thread_done(int idx) {
	pthread_mutex_lock(&aj_stop.mu);
	aj_stop.threads[idx].done = true;
	pthread_cond_broadcast(&aj_stop.cv);
	pthread_mutex_unlock(&aj_stop.mu);
}

/* How long the end of the process waits for the other threads. A
 * worker leaves between two tasks, so one that is inside a foreign
 * call that blocks, or a task that never parks, would hold the exit
 * for ever: past this they are left as they are, as every thread was
 * before. Valgrind runs one thread at a time and slowly. */
#define AJ_STOP_GRACE_MS 100
#define AJ_STOP_GRACE_VALGRIND_MS 20000

/* Waits until every thread but self is done, or the grace period is
 * over. Under aj_stop.mu. */
static void aj_stop_wait(int self) {
	struct timespec until;
	clock_gettime(CLOCK_REALTIME, &until);
	long ms = aj_valgrind ? AJ_STOP_GRACE_VALGRIND_MS : AJ_STOP_GRACE_MS;
	until.tv_sec += ms / 1000;
	until.tv_nsec += (ms % 1000) * 1000000L;
	if (until.tv_nsec >= 1000000000L) {
		until.tv_sec++;
		until.tv_nsec -= 1000000000L;
	}
	for (;;) {
		bool all = true;
		for (int i = 0; i < aj_stop.n; i++) {
			if (i != self && !aj_stop.threads[i].done) all = false;
		}
		if (all) return;
		if (pthread_cond_timedwait(&aj_stop.cv, &aj_stop.mu, &until) == ETIMEDOUT) return;
	}
}

/* Joins the threads that are done, lets go of the others, and ends
 * the process. Under aj_stop.mu, on the thread self. */
__attribute__((noreturn)) static void aj_stop_finish(int self) {
	for (int i = 0; i < aj_stop.n; i++) {
		aj_rt_thread *t = &aj_stop.threads[i];
		if (i == self || !t->started) continue;
		t->started = false;
		if (t->done) pthread_join(t->th, NULL); else pthread_detach(t->th);
	}
	pthread_mutex_unlock(&aj_stop.mu);
	fflush(stdout);
	exit(aj_stop.code);
}

/* A worker has left its loop, on its own thread and stack. The worker
 * that began the end waits for the others; exit itself is called on
 * the program's first thread when that one is free to, since it is the
 * one thread that cannot be joined, and by the beginner otherwise.
 * Returns on a thread that is to end. */
static void aj_worker_end(aj_worker *w) {
	int self = w->id;
	pthread_mutex_lock(&aj_stop.mu);
	aj_stop.threads[self].done = true;
	pthread_cond_broadcast(&aj_stop.cv);
	if (w->ending) {
		aj_stop_wait(self);
		if (self == 0 || !aj_stop.threads[0].done) aj_stop_finish(self);
		aj_stop.handoff = true;
		pthread_cond_broadcast(&aj_stop.cv);
		pthread_mutex_unlock(&aj_stop.mu);
		return;
	}
	if (self == 0) {
		/* Until the beginner hands over, or ends the process itself. */
		while (!aj_stop.handoff) pthread_cond_wait(&aj_stop.cv, &aj_stop.mu);
		aj_stop_finish(0);
	}
	pthread_mutex_unlock(&aj_stop.mu);
}

/* os.exit. From a task the process ends as when the main task returns:
 * the task is left where it is, never to run again, and its worker
 * begins the end. Under frames of C (a callback), which a switch away
 * would abandon in the middle of their call, and off any task, it is
 * C's exit. */
__attribute__((noreturn)) void aj_exit(int code) {
	fflush(stdout);
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL || t->callback > 0 || t->foreign > 0) exit(code);
	if (aj_stop_begin(code)) w->ending = true;
	t->state = AJ_PARKED;
	aj_asan_to_worker(t, false);
	aj_ctx_switch(&t->ctx, &w->ctx);
	abort();
}

/* A thread without a proc waits to be given one. False at the end of
 * the process. */
static bool aj_spare_wait(aj_worker *w) {
	pthread_mutex_lock(&aj_mon.mu);
	if (aj_mon.pending != NULL) {
		w->p = aj_mon.pending;
		aj_mon.pending = w->p->pending;
	} else {
		w->spare_next = aj_mon.spares;
		aj_mon.spares = w;
		/* The end is announced under this lock (aj_stop_begin). */
		while (w->p == NULL && !aj_stopping()) pthread_cond_wait(&w->cv, &aj_mon.mu);
		if (w->p == NULL) {
			aj_worker **at = &aj_mon.spares;
			while (*at != NULL && *at != w) at = &(*at)->spare_next;
			if (*at == w) *at = w->spare_next;
		}
	}
	pthread_mutex_unlock(&aj_mon.mu);
	return w->p != NULL;
}

static void *aj_worker_main(void *p);

/* Gives a proc the monitor took to a thread: a spare, or a new one.
 * False when there is neither, and the proc is left pending. */
static bool aj_mon_hand(aj_proc *p) {
	pthread_mutex_lock(&aj_mon.mu);
	aj_worker *w = aj_mon.spares;
	if (w != NULL) {
		aj_mon.spares = w->spare_next;
		w->p = p;
		pthread_cond_signal(&w->cv);
		pthread_mutex_unlock(&aj_mon.mu);
		return true;
	}
	bool made = false;
	w = calloc(1, sizeof *w);
	if (w != NULL) {
		pthread_cond_init(&w->cv, NULL);
		w->p = p;
		pthread_attr_t attr;
		pthread_attr_init(&attr);
		pthread_attr_setstacksize(&attr, 8 << 20);
		/* A thread the end of the process is to join is not started
		 * once the end has begun. */
		pthread_mutex_lock(&aj_stop.mu);
		if (!aj_stopping() && aj_mon.nthreads < aj_mon.max_threads) {
			w->id = aj_stop.n;
			if (pthread_create(&aj_stop.threads[w->id].th, &attr, aj_worker_main, w) == 0) {
				aj_stop.threads[w->id].started = true;
				aj_stop.n++;
				aj_mon.nthreads++;
				made = true;
			}
		}
		pthread_mutex_unlock(&aj_stop.mu);
		pthread_attr_destroy(&attr);
		if (!made) {
			pthread_cond_destroy(&w->cv);
			free(w);
		}
	}
	if (!made) {
		p->pending = aj_mon.pending;
		aj_mon.pending = p;
		/* No more threads to be had: as at the limit. */
		aj_mon.max_threads = aj_mon.nthreads;
	}
	pthread_mutex_unlock(&aj_mon.mu);
	return made;
}

/* How long a foreign call lasts before its proc is taken, when there is
 * work for it: the time between two scans that find the proc in the
 * same call. Taking costs the wake-up of another thread now and the
 * requeueing of the task when its call returns, some ten microseconds
 * together, so a call ten times that long is worth it and loses a
 * tenth at most; the calls that make up a program's ordinary traffic
 * with C (a hash, a compression step, a query answered from memory)
 * are over long before and pay one compare-and-swap. What waits for
 * the proc waits this long at most once the monitor is watching, and
 * AJ_MON_SLOW_NS more when it was not. */
#define AJ_MON_FAST_NS 100000
#define AJ_MON_SLOW_NS 1000000
/* A proc is also taken when this many scans in a row found it in
 * foreign code, whatever the call: a task that makes one short call
 * after another (a loop of writes) never parks either, and this is
 * where it gives way to what waits. It then pays the requeueing once in
 * that many scans, and only while something waits. */
#define AJ_MON_STREAK 4

static bool aj_dump_active(void);

/* One look at every proc. Returns when to look again: 0 for not until
 * something asks (aj_mon_kick), which is the answer whenever a worker
 * is idle or nothing is queued: an idle worker takes what there is
 * (rings, next slots, the global queue), and with nothing queued a proc
 * in foreign code is not missed. Otherwise a proc found in the same
 * foreign call as at the last scan, or in foreign code AJ_MON_STREAK
 * scans in a row, is taken and given to another thread, one a scan, so
 * that threads are made as the work asks and no faster. */
static int64_t aj_mon_scan(void) {
	if (aj_stopping() || aj_dump_active()) return AJ_MON_SLOW_NS;
	int n = aj_sched.nworkers, nforeign = 0;
	bool demand = aj_sched.head != NULL;
	aj_proc *take = NULL;
	for (int i = 0; i < n; i++) {
		aj_proc *p = aj_sched.procs[i];
		if (p->tail != p->head || atomic_load_explicit(&p->runnext, memory_order_relaxed) != NULL) demand = true;
		uint32_t f = atomic_load_explicit(&p->status, memory_order_acquire);
		if (f == 0) {
			aj_mon.seen[i] = 0;
			aj_mon.streak[i] = 0;
			continue;
		}
		nforeign++;
		if (aj_mon.streak[i] < AJ_MON_STREAK) aj_mon.streak[i]++;
		if ((aj_mon.seen[i] == f || aj_mon.streak[i] == AJ_MON_STREAK) && take == NULL) take = p;
		aj_mon.seen[i] = f;
	}
	/* Scans that found calls and none that lasted: short ones, which
	 * are not worth a look every hundred microseconds. */
	static int quiet;
	if (!demand || atomic_load(&aj_sched.idle) > 0) {
		quiet = 0;
		return 0;
	}
	quiet++;
	if (take != NULL) {
		pthread_mutex_lock(&aj_mon.mu);
		bool can = aj_mon.spares != NULL || aj_mon.nthreads < aj_mon.max_threads;
		pthread_mutex_unlock(&aj_mon.mu);
		uint32_t was = aj_mon.seen[take->id]; /* this scan's reading */
		if (can && atomic_compare_exchange_strong(&take->status, &was, 0)) {
			aj_mon.seen[take->id] = 0;
			aj_mon.streak[take->id] = 0;
			aj_mon_hand(take);
			quiet = 0;
		}
	}
	return nforeign > 0 && quiet < 8 ? AJ_MON_FAST_NS : AJ_MON_SLOW_NS;
}

static void aj_schedule(void) {
	aj_worker *w = aj_cur_worker;
	for (;;) {
		if (aj_stopping()) break;
		if (w->p == NULL && !aj_spare_wait(w)) break;
		aj_task *t = aj_next_task(w->p);
		if (t == NULL) break;
		w->current = t;
		t->state = AJ_RUNNING;
		aj_asan_to_task(w, t);
		aj_ctx_switch(&w->ctx, &t->ctx);
		aj_asan_in_worker(w);
		w->current = NULL;
		int state = t->state;
		if (t->unlock_after) {
			pthread_mutex_t **m = t->unlock_after;
			int n = t->unlock_count;
			t->unlock_after = NULL;
			t->unlock_count = 0;
			/* After the first unlock a waker may ready t on another worker;
			 * t is not touched again below for the parked case. */
			for (int i = 0; i < n; i++) pthread_mutex_unlock(m[i]);
		}
		switch (state) {
		case AJ_FINISHED:
			if (t->is_main) {
				fflush(stdout);
				if (aj_stop_begin(aj_exit_code)) w->ending = true;
				break;
			}
			free(t->roots);
			*AJ_STACK_OWNER(t->stack, t->stack_size) = NULL;
			aj_stack_free(t->stack, t->stack_size);
			free(t);
			break;
		case AJ_RUNNABLE:
			/* It yielded: behind what this worker has to run, where
			 * another worker can take it. The next slot would run it
			 * again at once. */
			if (w->p == NULL) {
				/* Back from foreign code to a proc that was taken. */
				aj_global_push(t);
				break;
			}
			aj_local_push(w->p, t);
			aj_wake_one();
			break;
		default: /* parked: the waker requeues it */
			break;
		}
	}
	aj_worker_end(w);
}

static void *aj_worker_main(void *p) {
	aj_cur_worker = p;
	aj_prof_thread_start(AJ_THR_WORKER, p);
	aj_schedule();
	return NULL;
}

void aj_run(void (*fn)(void *), void *arg) {
	aj_valgrind = AJ_VALGRIND_REQUEST(0, AJ_VG_RUNNING_ON_VALGRIND, 0, 0) != 0;
	/* A power of two, at least twice the check margin: ALJUNA_STACK
	 * rounds up. */
	aj_sched.stack_size = 256 * 1024;
#ifdef AJ_ASAN
	/* Every frame carries the sanitizer's red zones: the same program
	 * needs about four times the stack. */
	aj_sched.stack_size *= 4;
#endif
	const char *env = getenv("ALJUNA_STACK");
	if (env != NULL) {
		long long v = atoll(env);
		aj_sched.stack_size = aj_stack_round(v > 0 ? (aj_size)v : 0, 2 * AJ_STACK_MARGIN);
	}
	aj_stack_mask = aj_sched.stack_size - 1;
	/* The main task is where a program that spawns nothing does all its
	 * work, recursion included, so it gets what a C program's main thread
	 * has; ALJUNA_MAIN_STACK says otherwise, down to the default. */
	aj_size main_stack = aj_stack_round(8 << 20, aj_sched.stack_size);
	env = getenv("ALJUNA_MAIN_STACK");
	if (env != NULL) {
		long long v = atoll(env);
		if (v > 0) main_stack = aj_stack_round((aj_size)v, aj_sched.stack_size);
	}
	int n = aj_os_ncpu();
	env = getenv("ALJUNA_WORKERS");
	if (env != NULL) {
		int v = atoi(env);
		if (v > 0) n = v;
	}
	if (n < 1) n = 1;
	aj_sched.nworkers = n;
	aj_sched.procs = calloc((aj_size)n, sizeof(aj_proc *));
	aj_worker **workers = calloc((aj_size)n, sizeof(aj_worker *));
	if (aj_sched.procs == NULL || workers == NULL) aj_panic_cstr("out of memory");
	for (int i = 0; i < n; i++) {
		aj_proc *p = calloc(1, sizeof *p);
		aj_worker *w = calloc(1, sizeof *w);
		if (p == NULL || w == NULL) aj_panic_cstr("out of memory");
		p->id = i;
		p->fcall = 1;
		p->rng = (uint32_t)(i + 1) * 2654435761u;
		p->seen = calloc((aj_size)n, sizeof *p->seen);
		if (p->seen == NULL) aj_panic_cstr("out of memory");
		pthread_mutex_init(&p->mu, NULL);
		aj_sched.procs[i] = p;
		w->id = i;
		w->p = p;
		pthread_cond_init(&w->cv, NULL);
		workers[i] = w;
	}
	/* The workers' threads, the poller, the timer, and the threads the
	 * monitor may add: ALJUNA_MAX_THREADS bounds the workers' and those
	 * together. */
	aj_mon.nthreads = n;
	aj_mon.max_threads = AJ_MAX_THREADS;
	env = getenv("ALJUNA_MAX_THREADS");
	if (env != NULL && atoi(env) > 0) aj_mon.max_threads = atoi(env);
	if (aj_mon.max_threads < n) aj_mon.max_threads = n;
	aj_mon.seen = calloc((aj_size)n, sizeof *aj_mon.seen);
	aj_mon.streak = calloc((aj_size)n, sizeof *aj_mon.streak);
	aj_stop.n = n + 2;
	aj_stop.threads = calloc((aj_size)aj_mon.max_threads + 2, sizeof(aj_rt_thread));
	if (aj_mon.seen == NULL || aj_mon.streak == NULL || aj_stop.threads == NULL) aj_panic_cstr("out of memory");
	aj_poll_init();
	aj_timer_init();
	aj_task *main_task = aj_task_new(fn, arg, main_stack);
	main_task->is_main = true;
	aj_main_task_ptr = main_task;
	aj_prof_init();
	aj_global_push(main_task);
	for (int i = 1; i < n; i++) {
		aj_worker *w = workers[i];
		pthread_attr_t attr;
		pthread_attr_init(&attr);
		/* Foreign code runs on this stack: give it what a C program's main
		 * thread would have. */
		pthread_attr_setstacksize(&attr, 8 << 20);
		if (pthread_create(&aj_stop.threads[i].th, &attr, aj_worker_main, w) != 0) aj_panic_cstr("cannot start a worker thread");
		aj_stop.threads[i].started = true;
		pthread_attr_destroy(&attr);
	}
	aj_cur_worker = workers[0];
	free(workers);
	aj_prof_thread_start(AJ_THR_WORKER, aj_cur_worker);
	aj_schedule();
	/* The end of the process was begun elsewhere and its beginner will
	 * call exit; this thread has nothing left to do, and returning to
	 * main would be a second exit. */
	for (;;) aj_os_pause();
}

/* ------------------------------------------------------------------ */
/* Panic stack traces                                                  */

/* A panic prints the frames of the panicking task after its message
 * (SPEC §7.6): the return addresses on the task's stack, each resolved
 * to a function through the executable's own symbol table and, when the
 * program was built with -g, to a file and line through its DWARF line
 * table. Nothing is run and nothing but the executable is read.
 * ALJUNA_BACKTRACE=0 turns it off. */

#define AJ_BT_MAX 64

/* Frames are found through the frame-pointer chain where the compiler
 * keeps one: a build with -g (which says so with AJ_FRAME_POINTERS),
 * arm64 and macOS. A release build on x86-64 with glibc omits frame
 * pointers (keeping them costs 2% of the instructions of call-heavy
 * code under gcc and up to 6% under LLVM, bench/RESULTS.md), and there
 * the unwinder of libgcc reads the unwind tables instead, as glibc's
 * backtrace() does. No other system is sure to have one a C program
 * can link: musl-gcc's is glibc's and does not link, OpenBSD keeps its
 * own in the C++ runtime. So for every other x86-64 target the driver
 * builds release code with frame pointers too and says so with
 * AJ_FRAME_POINTERS (needsFramePointers in cmd/aljuna). */
#if defined(AJ_OS_BACKTRACE)
/* The system has a walker of its own (aj_os.h). */
#elif defined(AJ_FRAME_POINTERS) || defined(__aarch64__) || defined(__APPLE__)
#define AJ_BT_FP 1
#elif defined(__linux__) && defined(__GLIBC__)
#include <unwind.h>
#define AJ_BT_UNWIND 1

typedef struct aj_bt_walk {
	void **pcs;
	int n, max;
	uintptr_t lo, hi; /* the task's stack */
} aj_bt_walk;

/* One frame of the unwinder's walk. It stops at the first frame whose
 * stack address is not above the last one inside the task's stack: the
 * tables of a frame that has none (the entry of a task, a C library
 * built without them) say nothing true about its caller. */
static _Unwind_Reason_Code aj_bt_step(struct _Unwind_Context *ctx, void *arg) {
	aj_bt_walk *w = arg;
	uintptr_t cfa = (uintptr_t)_Unwind_GetCFA(ctx);
	if (cfa < w->lo || cfa > w->hi) return _URC_END_OF_STACK;
	w->lo = cfa;
	uintptr_t pc = (uintptr_t)_Unwind_GetIP(ctx);
	if (pc == 0 || w->n == w->max) return _URC_END_OF_STACK;
	w->pcs[w->n++] = (void *)pc;
	return _URC_NO_REASON;
}
#endif

/* The chain is followed only inside the current task's stack, upward,
 * and no word outside the stack is ever read: a frame that kept no
 * frame pointer ends the walk or yields an address that names nothing,
 * never a fault. Off a task stack (a callback on a thread of C's own,
 * the runtime before the first task) there is no trace. */
static __attribute__((noinline)) int aj_bt_capture(void **pcs, int max) {
	int n = 0;
#if defined(AJ_OS_BACKTRACE)
	n = aj_os_backtrace(pcs, max);
#elif defined(AJ_BT_FP)
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) return 0;
	uintptr_t *fp = __builtin_frame_address(0);
	uintptr_t lo = (uintptr_t)fp;
	uintptr_t hi = (uintptr_t)t->stack + t->stack_size;
	if (lo < (uintptr_t)t->stack || lo >= hi) return 0;
	while (n < max) {
		uintptr_t a = (uintptr_t)fp;
		if (a < lo || a > hi - 2 * sizeof(uintptr_t) || (a & (sizeof(uintptr_t) - 1)) != 0) break;
		uintptr_t next = fp[0], pc = fp[1];
		if (pc == 0) break;
		pcs[n++] = (void *)pc;
		if (next <= a) break;
		fp = (uintptr_t *)next;
	}
#elif defined(AJ_BT_UNWIND)
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) return 0;
	uintptr_t here = (uintptr_t)__builtin_frame_address(0);
	aj_bt_walk walk = { pcs, 0, max, (uintptr_t)t->stack, (uintptr_t)t->stack + t->stack_size };
	if (here < walk.lo || here >= walk.hi) return 0;
	_Unwind_Backtrace(aj_bt_step, &walk);
	n = walk.n;
#else
	(void)pcs;
	(void)max;
#endif
	return n;
}

/* Appends to a bounded buffer; what does not fit is dropped. */
typedef struct aj_bt_buf {
	char *p;
	size_t len, cap;
} aj_bt_buf;

static void aj_bt_put(aj_bt_buf *b, const char *s, size_t n) {
	if (n > b->cap - b->len) n = b->cap - b->len;
	memcpy(b->p + b->len, s, n);
	b->len += n;
}

static void aj_bt_puts(aj_bt_buf *b, const char *s) { aj_bt_put(b, s, strlen(s)); }

static bool aj_bt_prefix(const char **s, const char *prefix) {
	size_t n = strlen(prefix);
	if (strncmp(*s, prefix, n) != 0) return false;
	*s += n;
	return true;
}

static bool aj_bt_upper(char c) { return c >= 'A' && c <= 'Z'; }

/* Turns the C name of a generated function back into the source form,
 * package.function or package.Type.method. The C names are what the
 * generator's mangling made of them (externalName and instance in
 * gen.go), which does not keep every boundary, so this is a reading of
 * them: a type is taken to start with a capital, and a name that reads
 * two ways is given the likelier. Returns false for what is not a
 * function of the program: the runtime, the helpers, the handlers. */
static bool aj_bt_demangle(const char *sym, aj_bt_buf *b) {
	/* A compiler that moves the unlikely part of a function out of
	 * line names the piece after it, f.cold or f.cold.1 (clang on
	 * macOS does for the path that panics): it is still f. */
	char whole[512];
	const char *cold = strstr(sym, ".cold");
	if (cold != NULL && (size_t)(cold - sym) < sizeof whole) {
		memcpy(whole, sym, (size_t)(cold - sym));
		whole[cold - sym] = '\0';
		sym = whole;
	}
	aj_bt_prefix(&sym, "ll_"); /* the LLVM backend's definitions */
	if (strcmp(sym, "ajf_panic") == 0) return false; /* says nothing the message has not */
	if (aj_bt_prefix(&sym, "ajc_fn")) {
		aj_bt_puts(b, "<closure>");
		return true;
	}
	if (aj_bt_prefix(&sym, "ajc_thunk")) {
		aj_bt_puts(b, "<spawn>");
		return true;
	}
	if (aj_bt_prefix(&sym, "aje_init_")) {
		aj_bt_puts(b, sym);
		aj_bt_puts(b, ".<init>");
		return true;
	}
	if (aj_bt_prefix(&sym, "aje_")) {
		/* aje_<package>_f_<name> or aje_<package>_<Type>_m_<name>:
		 * whichever marker comes first. */
		const char *f = strstr(sym, "_f_"), *m = strstr(sym, "_m_");
		if (f != NULL && (m == NULL || f < m)) {
			aj_bt_put(b, sym, (size_t)(f - sym));
			aj_bt_puts(b, ".");
			aj_bt_puts(b, f + 3);
			return true;
		}
		if (m != NULL) {
			/* The type is the last component with a capital, else the
			 * last one. */
			size_t n = (size_t)(m - sym), cut = 0;
			for (size_t i = 1; i < n; i++)
				if (sym[i - 1] == '_' && aj_bt_upper(sym[i])) cut = i;
			if (cut == 0)
				for (size_t i = 1; i < n; i++)
					if (sym[i - 1] == '_') cut = i;
			if (cut > 0) {
				aj_bt_put(b, sym, cut - 1);
				aj_bt_puts(b, ".");
			}
			aj_bt_put(b, sym + cut, n - cut);
			aj_bt_puts(b, ".");
			aj_bt_puts(b, m + 3);
			return true;
		}
		aj_bt_puts(b, sym);
		return true;
	}
	if (aj_bt_prefix(&sym, "ajf_")) {
		/* ajf_[<package>_][<Type>_]<name>[__<type arguments>]: an
		 * instance of a generic function, or any function of a program
		 * built as one unit. Without a type the package cannot be told
		 * from the name, and the underscores stay. */
		const char *args = strstr(sym, "__");
		size_t n = args != NULL ? (size_t)(args - sym) : strlen(sym);
		size_t type = n, name = n;
		for (size_t i = 0; i < n; i++) {
			if (i > 0 && sym[i - 1] != '_') continue;
			if (type == n) {
				if (aj_bt_upper(sym[i])) type = i;
			} else if (name == n) {
				name = i;
			}
		}
		if (type != n && name != n) {
			if (type > 0) {
				aj_bt_put(b, sym, type - 1);
				aj_bt_puts(b, ".");
			}
			aj_bt_put(b, sym + type, name - 1 - type);
			aj_bt_puts(b, ".");
			aj_bt_put(b, sym + name, n - name);
		} else {
			aj_bt_put(b, sym, n);
		}
		if (args != NULL && args[2] != '\0') {
			aj_bt_puts(b, "[");
			aj_bt_puts(b, args + 2);
			aj_bt_puts(b, "]");
		}
		return true;
	}
	return false;
}

#if defined(__linux__) && defined(__ELF__) && UINTPTR_MAX == UINT64_MAX
#include <elf.h>
#include <link.h>
#define AJ_BT_ELF 1

/* The executable, mapped read-only, and the sections a trace needs. */
typedef struct aj_bt_image {
	const uint8_t *map;
	size_t size;
	uintptr_t base; /* load address: 0 unless position-independent */
	const Elf64_Sym *syms;
	size_t nsyms;
	const char *str;
	size_t strsz;
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} aj_bt_image;

static int aj_bt_base(struct dl_phdr_info *info, size_t size, void *data) {
	(void)size;
	*(uintptr_t *)data = (uintptr_t)info->dlpi_addr;
	return 1; /* the first object is the executable */
}

static bool aj_bt_open(aj_bt_image *im) {
	memset(im, 0, sizeof *im);
	int fd = open("/proc/self/exe", O_RDONLY | O_CLOEXEC);
	if (fd < 0) return false;
	struct stat st;
	if (fstat(fd, &st) != 0 || st.st_size < (off_t)sizeof(Elf64_Ehdr)) {
		close(fd);
		return false;
	}
	void *m = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
	close(fd);
	if (m == MAP_FAILED) return false;
	im->map = m;
	im->size = (size_t)st.st_size;
	const Elf64_Ehdr *eh = m;
	if (memcmp(eh->e_ident, ELFMAG, SELFMAG) != 0 || eh->e_ident[EI_CLASS] != ELFCLASS64 ||
	    eh->e_shentsize != sizeof(Elf64_Shdr) || eh->e_shoff > im->size ||
	    (size_t)eh->e_shnum > (im->size - eh->e_shoff) / sizeof(Elf64_Shdr) || eh->e_shstrndx >= eh->e_shnum)
		return false;
	const Elf64_Shdr *sh = (const Elf64_Shdr *)(im->map + eh->e_shoff);
	const Elf64_Shdr *names = &sh[eh->e_shstrndx];
	if (names->sh_offset > im->size || names->sh_size > im->size - names->sh_offset) return false;
	for (size_t i = 0; i < eh->e_shnum; i++) {
		const Elf64_Shdr *s = &sh[i];
		if (s->sh_type == SHT_NOBITS || s->sh_offset > im->size || s->sh_size > im->size - s->sh_offset) continue;
		if (s->sh_name >= names->sh_size) continue;
		const char *name = (const char *)im->map + names->sh_offset + s->sh_name;
		size_t room = names->sh_size - s->sh_name;
		const uint8_t *data = im->map + s->sh_offset;
		if (s->sh_type == SHT_SYMTAB && s->sh_link < eh->e_shnum) {
			const Elf64_Shdr *str = &sh[s->sh_link];
			if (str->sh_offset > im->size || str->sh_size > im->size - str->sh_offset) continue;
			im->syms = (const Elf64_Sym *)data;
			im->nsyms = s->sh_size / sizeof(Elf64_Sym);
			im->str = (const char *)im->map + str->sh_offset;
			im->strsz = str->sh_size;
		} else if (s->sh_flags & SHF_COMPRESSED) {
			continue; /* compressed debug sections are not read */
		} else if (strncmp(name, ".debug_line", room) == 0) {
			im->line = data, im->linesz = s->sh_size;
		} else if (strncmp(name, ".debug_line_str", room) == 0) {
			im->line_str = data, im->line_strsz = s->sh_size;
		} else if (strncmp(name, ".debug_str", room) == 0) {
			im->debug_str = data, im->debug_strsz = s->sh_size;
		}
	}
	dl_iterate_phdr(aj_bt_base, &im->base);
	return true;
}

static void aj_bt_close(aj_bt_image *im) {
	if (im->map != NULL) munmap((void *)im->map, im->size);
	im->map = NULL;
}

/* The name of the function whose code holds the address addr of the
 * file, NULL when there is none. */
static const char *aj_bt_symbol(const aj_bt_image *im, uintptr_t addr) {
	/* The string table must end with a NUL for its names to. */
	if (im->strsz == 0 || im->str[im->strsz - 1] != '\0') return NULL;
	/* A debug build gives each function a weak alias that is its name
	 * in the source, for the debugger; the name to demangle is the
	 * function's own, wherever the alias sits in the table. */
	const char *weak = NULL;
	for (size_t i = 0; i < im->nsyms; i++) {
		const Elf64_Sym *s = &im->syms[i];
		if (ELF64_ST_TYPE(s->st_info) != STT_FUNC || s->st_shndx == SHN_UNDEF) continue;
		if (addr < s->st_value || addr - s->st_value >= s->st_size) continue;
		if (s->st_name >= im->strsz) return NULL;
		if (ELF64_ST_BIND(s->st_info) != STB_WEAK) return im->str + s->st_name;
		if (weak == NULL) weak = im->str + s->st_name;
	}
	return weak;
}
#endif

/* The reader of the DWARF line table: over the image above on Linux,
 * and over the one the system's half hands over where it says it can
 * (AJ_OS_BT_LINES, aj_os.h). */
#if defined(AJ_BT_ELF) || defined(AJ_OS_BT_LINES)
/* A cursor over DWARF data. A read past the end sets bad and returns
 * zero; every loop over the data stops on bad. */
typedef struct aj_dw {
	const uint8_t *p, *end;
	bool bad;
} aj_dw;

static uint64_t aj_dw_u(aj_dw *d, int n) {
	if ((size_t)(d->end - d->p) < (size_t)n) {
		d->bad = true;
		d->p = d->end;
		return 0;
	}
	uint64_t v = 0;
	for (int i = 0; i < n; i++) v |= (uint64_t)d->p[i] << (8 * i);
	d->p += n;
	return v;
}

static uint64_t aj_dw_uleb(aj_dw *d) {
	uint64_t v = 0;
	for (int shift = 0;; shift += 7) {
		uint8_t b = (uint8_t)aj_dw_u(d, 1);
		if (shift < 64) v |= (uint64_t)(b & 0x7f) << shift;
		if (!(b & 0x80) || d->bad) return v;
	}
}

static int64_t aj_dw_sleb(aj_dw *d) {
	uint64_t v = 0;
	int shift = 0;
	for (;;) {
		uint8_t b = (uint8_t)aj_dw_u(d, 1);
		if (shift < 64) v |= (uint64_t)(b & 0x7f) << shift;
		shift += 7;
		if (!(b & 0x80) || d->bad) {
			if (shift < 64 && (b & 0x40)) v |= ~(uint64_t)0 << shift;
			return (int64_t)v;
		}
	}
}

/* A NUL-terminated string inside the data, NULL when it runs off the end. */
static const char *aj_dw_str(aj_dw *d) {
	const uint8_t *nul = memchr(d->p, 0, (size_t)(d->end - d->p));
	if (nul == NULL) {
		d->bad = true;
		d->p = d->end;
		return NULL;
	}
	const char *s = (const char *)d->p;
	d->p = nul + 1;
	return s;
}

static const char *aj_dw_strp(const uint8_t *sec, size_t size, uint64_t off) {
	if (sec == NULL || off >= size || memchr(sec + off, 0, size - off) == NULL) return NULL;
	return (const char *)sec + off;
}

/* The header of one unit's line program: where its tables are. */
typedef struct aj_dw_unit {
	const aj_bt_image *im;
	int version;
	const uint8_t *dirs, *files, *end; /* the directory and file tables */
} aj_dw_unit;

/* Reads one entry of a version 5 directory or file table, described by
 * nfmt (content type, form) pairs at fmt, keeping its path and its
 * directory index. */
static void aj_dw_entry(const aj_dw_unit *u, aj_dw *d, const uint8_t *fmt, int nfmt, const char **path, uint64_t *dir) {
	aj_dw f = { fmt, u->end, false };
	for (int i = 0; i < nfmt && !d->bad; i++) {
		uint64_t type = aj_dw_uleb(&f), form = aj_dw_uleb(&f);
		const char *s = NULL;
		uint64_t v = 0;
		switch (form) {
		case 0x08: /* string */
			s = aj_dw_str(d);
			break;
		case 0x1f: /* line_strp */
			s = aj_dw_strp(u->im->line_str, u->im->line_strsz, aj_dw_u(d, 4));
			break;
		case 0x0e: /* strp */
			s = aj_dw_strp(u->im->debug_str, u->im->debug_strsz, aj_dw_u(d, 4));
			break;
		case 0x0f: /* udata */
			v = aj_dw_uleb(d);
			break;
		case 0x0b: /* data1 */
			v = aj_dw_u(d, 1);
			break;
		case 0x05: /* data2 */
			v = aj_dw_u(d, 2);
			break;
		case 0x06: /* data4 */
			v = aj_dw_u(d, 4);
			break;
		case 0x07: /* data8 */
			v = aj_dw_u(d, 8);
			break;
		case 0x1e: /* data16: an MD5 */
			aj_dw_u(d, 8);
			aj_dw_u(d, 8);
			break;
		case 0x09: { /* block */
			uint64_t n = aj_dw_uleb(d);
			if (n > (uint64_t)(d->end - d->p)) d->bad = true;
			else d->p += n;
			break;
		}
		default:
			d->bad = true;
			break;
		}
		if (type == 1) *path = s;
		else if (type == 2) *dir = v;
	}
	if (f.bad) d->bad = true;
}

/* Finds entry index of a table (dirs or files) of the unit. */
static bool aj_dw_lookup(const aj_dw_unit *u, const uint8_t *table, uint64_t index, const char **path, uint64_t *dir) {
	aj_dw d = { table, u->end, false };
	*path = NULL;
	*dir = 0;
	if (u->version >= 5) {
		int nfmt = (int)aj_dw_u(&d, 1);
		const uint8_t *fmt = d.p;
		for (int i = 0; i < 2 * nfmt; i++) aj_dw_uleb(&d);
		uint64_t count = aj_dw_uleb(&d);
		if (index >= count) return false;
		for (uint64_t i = 0; i <= index && !d.bad; i++) aj_dw_entry(u, &d, fmt, nfmt, path, dir);
		return !d.bad && *path != NULL;
	}
	/* Versions 2 to 4: lists of strings ended by an empty one, numbered
	 * from 1; a file carries its directory, time and length. */
	for (uint64_t i = 1;; i++) {
		const char *s = aj_dw_str(&d);
		if (s == NULL || *s == '\0') return false;
		uint64_t dv = 0;
		if (table == u->files) {
			dv = aj_dw_uleb(&d);
			aj_dw_uleb(&d);
			aj_dw_uleb(&d);
		}
		if (d.bad) return false;
		if (i == index) {
			*path = s;
			*dir = dv;
			return true;
		}
	}
}

/* Writes the path of file number index of the unit. */
static void aj_dw_file(const aj_dw_unit *u, uint64_t index, char *out, size_t cap) {
	const char *name, *dir = NULL, *sub;
	uint64_t di, unused;
	out[0] = '\0';
	if (!aj_dw_lookup(u, u->files, index, &name, &di)) return;
	if (name[0] != '/' && (u->version >= 5 || di != 0) && aj_dw_lookup(u, u->dirs, di, &sub, &unused)) dir = sub;
	if (dir != NULL) snprintf(out, cap, "%s/%s", dir, name);
	else snprintf(out, cap, "%s", name);
}

/* What a trace knows of one frame. */
typedef struct aj_bt_frame {
	uintptr_t addr; /* in the file, inside the call instruction */
	int line;       /* 0: unknown */
	char file[256];
} aj_bt_frame;

/* Runs every line program of the executable once, giving each frame the
 * row that covers its address. */
/* With sorted set the frames are in address order (the profiler's, by
 * the thousand), and a row looks only at those it covers. */
static void aj_bt_lines(const aj_bt_image *im, aj_bt_frame *fr, int n, bool sorted) {
	aj_dw all = { im->line, im->line + im->linesz, false };
	while (all.p < all.end && !all.bad) {
		uint64_t len = aj_dw_u(&all, 4);
		/* 64-bit DWARF is not read. */
		if (all.bad || len == 0xffffffffu || len > (uint64_t)(all.end - all.p)) return;
		aj_dw d = { all.p, all.p + len, false };
		all.p += len;
		aj_dw_unit u = { im, (int)aj_dw_u(&d, 2), NULL, NULL, d.end };
		if (u.version < 2 || u.version > 5) continue;
		if (u.version >= 5) {
			aj_dw_u(&d, 1); /* address size */
			aj_dw_u(&d, 1); /* segment selector size */
		}
		uint64_t hlen = aj_dw_u(&d, 4);
		if (d.bad || hlen > (uint64_t)(d.end - d.p)) continue;
		const uint8_t *prog = d.p + hlen;
		uint64_t min_inst = aj_dw_u(&d, 1);
		uint64_t max_ops = u.version >= 4 ? aj_dw_u(&d, 1) : 1;
		aj_dw_u(&d, 1); /* default is_stmt */
		int line_base = (int8_t)aj_dw_u(&d, 1);
		uint64_t line_range = aj_dw_u(&d, 1);
		uint64_t opcode_base = aj_dw_u(&d, 1);
		const uint8_t *oplens = d.p;
		if (d.bad || line_range == 0 || opcode_base == 0 || max_ops != 1 || opcode_base - 1 > (uint64_t)(d.end - d.p)) continue;
		d.p += opcode_base - 1;
		u.dirs = d.p;
		if (u.version >= 5) {
			/* Skip the directory table to find the file table. */
			int nfmt = (int)aj_dw_u(&d, 1);
			const uint8_t *fmt = d.p;
			for (int i = 0; i < 2 * nfmt; i++) aj_dw_uleb(&d);
			uint64_t count = aj_dw_uleb(&d);
			for (uint64_t i = 0; i < count && !d.bad; i++) {
				const char *s;
				uint64_t v;
				aj_dw_entry(&u, &d, fmt, nfmt, &s, &v);
			}
		} else {
			for (;;) {
				const char *s = aj_dw_str(&d);
				if (s == NULL || *s == '\0') break;
			}
		}
		if (d.bad) continue;
		u.files = d.p;
		d.p = prog;
		/* The state machine: a row covers the addresses up to the next
		 * row of its sequence. */
		uint64_t addr = 0, file = 1, prev_addr = 0, prev_file = 0;
		int64_t line = 1, prev_line = 0;
		bool have_prev = false;
		while (d.p < d.end && !d.bad) {
			bool row = false, end_seq = false;
			uint64_t op = aj_dw_u(&d, 1);
			if (op >= opcode_base) {
				uint64_t adj = op - opcode_base;
				addr += min_inst * (adj / line_range);
				line += line_base + (int64_t)(adj % line_range);
				row = true;
			} else if (op == 0) {
				uint64_t size = aj_dw_uleb(&d);
				if (d.bad || size == 0 || size > (uint64_t)(d.end - d.p)) break;
				const uint8_t *next = d.p + size;
				uint64_t sub = aj_dw_u(&d, 1);
				if (sub == 1) row = end_seq = true;
				else if (sub == 2) addr = aj_dw_u(&d, size - 1 == 4 ? 4 : 8);
				d.p = next;
			} else {
				switch (op) {
				case 1: /* copy */
					row = true;
					break;
				case 2: /* advance_pc */
					addr += min_inst * aj_dw_uleb(&d);
					break;
				case 3: /* advance_line */
					line += aj_dw_sleb(&d);
					break;
				case 4: /* set_file */
					file = aj_dw_uleb(&d);
					break;
				case 8: /* const_add_pc */
					addr += min_inst * ((255 - opcode_base) / line_range);
					break;
				case 9: /* fixed_advance_pc */
					addr += aj_dw_u(&d, 2);
					break;
				default:
					for (uint8_t i = 0; i < oplens[op - 1]; i++) aj_dw_uleb(&d);
					break;
				}
			}
			if (!row) continue;
			if (have_prev && prev_addr < addr && prev_line > 0 && prev_line <= INT32_MAX) {
				int i = 0;
				if (sorted) {
					int hi = n;
					while (i < hi) {
						int mid = i + (hi - i) / 2;
						if (fr[mid].addr < prev_addr) i = mid + 1; else hi = mid;
					}
				}
				for (; i < n; i++) {
					if (sorted && fr[i].addr >= addr) break;
					if (fr[i].addr < prev_addr || fr[i].addr >= addr || fr[i].line != 0) continue;
					fr[i].line = (int)prev_line;
					aj_dw_file(&u, prev_file, fr[i].file, sizeof fr[i].file);
				}
			}
			prev_addr = addr, prev_file = file, prev_line = line, have_prev = !end_seq;
			if (end_seq) addr = 0, file = 1, line = 1;
		}
	}
}
#endif
#if !defined(AJ_BT_ELF) && !defined(AJ_OS_DLADDR)
#include <dlfcn.h>
#endif

static void aj_backtrace(void) {
	const char *env = getenv("ALJUNA_BACKTRACE");
	if (env != NULL && strcmp(env, "0") == 0) return;
	void *pcs[AJ_BT_MAX];
	int n = aj_bt_capture(pcs, AJ_BT_MAX);
	if (n == 0) return;
	/* One buffer and one write, so two tasks panicking together do not
	 * interleave; it is static because the panicking stack may be nearly
	 * full. A panic while another is printing goes without a trace. */
	static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
	static char text[16384];
	if (pthread_mutex_trylock(&mu) != 0) return;
	aj_bt_buf b = { text, 0, sizeof text };
#if defined(AJ_BT_ELF)
	static aj_bt_frame fr[AJ_BT_MAX];
	static aj_bt_image im;
	if (aj_bt_open(&im)) {
		for (int i = 0; i < n; i++) {
			/* A return address is the instruction after the call: one
			 * byte back is inside the call, on its line. */
			fr[i].addr = (uintptr_t)pcs[i] - im.base - 1;
			fr[i].line = 0;
			fr[i].file[0] = '\0';
		}
		if (im.line != NULL) aj_bt_lines(&im, fr, n, false);
		const char *prev = NULL;
		for (int i = 0; i < n; i++) {
			const char *sym = aj_bt_symbol(&im, fr[i].addr);
			/* Under the LLVM backend a function called from C (main, the
			 * entry of a task, a closure) has a C entry that only calls
			 * the definition, ll_ and the same name: one function to the
			 * reader, so one frame. */
			bool entry = sym != NULL && prev != NULL && strncmp(prev, "ll_", 3) == 0 && strcmp(prev + 3, sym) == 0;
			prev = sym;
			if (entry) continue;
			size_t mark = b.len;
			aj_bt_puts(&b, "  at ");
			if (sym == NULL || !aj_bt_demangle(sym, &b)) {
				b.len = mark;
				continue;
			}
			/* Only source lines: a builtin's place in the generated C is
			 * of no use to the reader of a trace. */
			size_t flen = strlen(fr[i].file);
			if (fr[i].line > 0 && flen > 3 && strcmp(fr[i].file + flen - 3, ".aj") == 0) {
				char num[24];
				snprintf(num, sizeof num, ":%d)", fr[i].line);
				aj_bt_puts(&b, " (");
				aj_bt_puts(&b, fr[i].file);
				aj_bt_puts(&b, num);
			}
			aj_bt_puts(&b, "\n");
		}
	}
	aj_bt_close(&im);
#else
	/* Elsewhere the dynamic linker names what it can: exported functions,
	 * and on macOS the static ones of an unstripped executable. */
#if defined(AJ_OS_BT_LINES)
	/* And the line table gives files and lines where the system's half
	 * can read it. */
	static aj_bt_frame fr[AJ_BT_MAX];
	aj_bt_image im;
	uintptr_t bias = 0;
	bool lines = aj_os_bt_image(&im, &bias) && im.line != NULL;
	for (int i = 0; i < n; i++) {
		fr[i].addr = (uintptr_t)pcs[i] - bias - 1;
		fr[i].line = 0;
		fr[i].file[0] = '\0';
	}
	if (lines) aj_bt_lines(&im, fr, n, false);
#endif
	const char *prev = NULL;
	for (int i = 0; i < n; i++) {
		Dl_info info;
		size_t mark = b.len;
		const char *sym = dladdr((char *)pcs[i] - 1, &info) != 0 ? info.dli_sname : NULL;
		/* An IR function's C entry, as in the ELF loop above: one frame. */
		bool entry = sym != NULL && prev != NULL && strncmp(prev, "ll_", 3) == 0 && strcmp(prev + 3, sym) == 0;
		prev = sym;
		if (entry) continue;
		aj_bt_puts(&b, "  at ");
		if (sym == NULL || !aj_bt_demangle(sym, &b)) {
			b.len = mark;
			continue;
		}
#if defined(AJ_OS_BT_LINES)
		size_t flen = strlen(fr[i].file);
		if (fr[i].line > 0 && flen > 3 && strcmp(fr[i].file + flen - 3, ".aj") == 0) {
			char num[24];
			snprintf(num, sizeof num, ":%d)", fr[i].line);
			aj_bt_puts(&b, " (");
			aj_bt_puts(&b, fr[i].file);
			aj_bt_puts(&b, num);
		}
#endif
		aj_bt_puts(&b, "\n");
	}
#endif
	if (b.len > 0 && n == AJ_BT_MAX) aj_bt_puts(&b, "  ...\n"); /* the innermost frames only */
	if (b.len > 0) aj_write_raw(2, b.p, b.len);
	pthread_mutex_unlock(&mu);
}

/* ------------------------------------------------------------------ */
/* Channels                                                            */

/* A waiter is a parked task's place in a channel queue. For a select,
 * several waiters share one aj_sel; the first channel to fire claims it
 * with a compare-and-swap, and the others find it taken. */
typedef struct aj_sel {
	int fired; /* 0 open, 1 claimed */
	int index;
} aj_sel;

struct aj_waiter {
	aj_task *task;
	void *elem;
	aj_sel *sel;
	int index;
	bool ok; /* set by the waker: a value arrived (false: closed) */
	aj_waiter *next;
};

static void aj_wq_push(aj_waiter **head, aj_waiter **tail, aj_waiter *w) {
	w->next = NULL;
	if (*tail) (*tail)->next = w; else *head = w;
	*tail = w;
}

static void aj_wq_remove(aj_waiter **head, aj_waiter **tail, aj_waiter *w) {
	aj_waiter *prev = NULL;
	for (aj_waiter *x = *head; x; prev = x, x = x->next) {
		if (x != w) continue;
		if (prev) prev->next = x->next; else *head = x->next;
		if (*tail == x) *tail = prev;
		return;
	}
}

/* aj_wq_claim pops the first waiter whose select (if any) has not fired. */
static aj_waiter *aj_wq_claim(aj_waiter **head, aj_waiter **tail) {
	aj_waiter *prev = NULL;
	for (aj_waiter *w = *head; w; prev = w, w = w->next) {
		if (w->sel) {
			int expected = 0;
			if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE))
				continue;
			w->sel->index = w->index;
		}
		if (prev) prev->next = w->next; else *head = w->next;
		if (*tail == w) *tail = prev;
		return w;
	}
	return NULL;
}

aj_chan *aj_chan_new(aj_size elem_size, aj_size cap, void (*drop_elem)(void *)) {
	aj_chan *c = calloc(1, sizeof *c);
	if (c == NULL) aj_panic_cstr("out of memory");
	aj_hdr_init(&c->hdr);
	if (cap > 0) {
		c->buf = malloc(elem_size * cap);
		if (c->buf == NULL) aj_panic_cstr("out of memory");
	}
	c->elem = elem_size;
	c->cap = cap;
	c->drop_elem = drop_elem;
	pthread_mutex_init(&c->mu, NULL);
	return c;
}

static void aj_chan_put(aj_chan *c, const void *elem) {
	aj_size tail = (c->head + c->len) % c->cap;
	memcpy(c->buf + tail * c->elem, elem, c->elem);
	c->len++;
}

static void aj_chan_take(aj_chan *c, void *out) {
	memcpy(out, c->buf + c->head * c->elem, c->elem);
	c->head = (c->head + 1) % c->cap;
	c->len--;
}

/* With c locked: try to complete a send without waiting. */
static bool aj_send_now(aj_chan *c, const void *elem) {
	if (c->closed) {
		pthread_mutex_unlock(&c->mu);
		aj_panic_cstr("send on closed channel");
	}
	aj_waiter *r = aj_wq_claim(&c->recvq, &c->recvq_tail);
	if (r) {
		memcpy(r->elem, elem, c->elem);
		r->ok = true;
		aj_ready(r->task);
		return true;
	}
	if (c->cap > 0 && c->len < c->cap) {
		aj_chan_put(c, elem);
		return true;
	}
	return false;
}

/* With c locked: try to complete a receive without waiting. Returns 1
 * with a value, -1 when closed and drained, 0 when it would wait. */
static int aj_recv_now(aj_chan *c, void *out) {
	if (c->len > 0) {
		aj_chan_take(c, out);
		/* Make room for a parked sender. */
		aj_waiter *s = aj_wq_claim(&c->sendq, &c->sendq_tail);
		if (s) {
			aj_chan_put(c, s->elem);
			s->ok = true;
			aj_ready(s->task);
		}
		return 1;
	}
	aj_waiter *s = aj_wq_claim(&c->sendq, &c->sendq_tail);
	if (s) {
		memcpy(out, s->elem, c->elem);
		s->ok = true;
		aj_ready(s->task);
		return 1;
	}
	if (c->closed) return -1;
	return 0;
}

void aj_chan_send(aj_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	if (aj_send_now(c, elem)) {
		pthread_mutex_unlock(&c->mu);
		return;
	}
	aj_waiter w = { aj_current(), (void *)elem, NULL, 0, false, NULL };
	aj_wq_push(&c->sendq, &c->sendq_tail, &w);
	pthread_mutex_t *mu = &c->mu;
	aj_park(AJ_WAIT_CHAN_SEND, c, &mu, 1);
	if (!w.ok) aj_panic_cstr("send on closed channel");
}

bool aj_chan_recv(aj_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	int r = aj_recv_now(c, out);
	if (r != 0) {
		pthread_mutex_unlock(&c->mu);
		return r > 0;
	}
	aj_waiter w = { aj_current(), out, NULL, 0, false, NULL };
	aj_wq_push(&c->recvq, &c->recvq_tail, &w);
	pthread_mutex_t *mu = &c->mu;
	aj_park(AJ_WAIT_CHAN_RECV, c, &mu, 1);
	return w.ok;
}

bool aj_chan_try_send(aj_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	bool ok = aj_send_now(c, elem);
	pthread_mutex_unlock(&c->mu);
	return ok;
}

int aj_chan_try_recv(aj_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	int r = aj_recv_now(c, out);
	pthread_mutex_unlock(&c->mu);
	return r;
}

void aj_chan_close(aj_chan *c) {
	pthread_mutex_lock(&c->mu);
	c->closed = true;
	aj_waiter *w;
	while ((w = aj_wq_claim(&c->recvq, &c->recvq_tail)) != NULL) {
		w->ok = false;
		aj_ready(w->task);
	}
	while ((w = aj_wq_claim(&c->sendq, &c->sendq_tail)) != NULL) {
		w->ok = false;
		aj_ready(w->task);
	}
	pthread_mutex_unlock(&c->mu);
}

void aj_chan_drop(aj_chan *c) {
	if (!aj_dec(&c->hdr)) return;
	if (c->drop_elem != NULL) {
		while (c->len > 0) {
			char tmp[256];
			void *p = c->elem <= sizeof tmp ? (void *)tmp : malloc(c->elem);
			aj_chan_take(c, p);
			c->drop_elem(p);
			if (p != (void *)tmp) free(p);
		}
	}
	pthread_mutex_destroy(&c->mu);
	free(c->buf);
	free(c);
}

/* ------------------------------------------------------------------ */
/* select                                                              */

static int aj_cmp_chan(const void *a, const void *b) {
	aj_chan *x = *(aj_chan *const *)a, *y = *(aj_chan *const *)b;
	return x < y ? -1 : x > y ? 1 : 0;
}

static uint32_t aj_rand(void) {
	/* xorshift; seeded by aj_init when ALJUNA_SEED is set. */
	uint32_t x = __atomic_load_n(&aj_rand_state, __ATOMIC_RELAXED);
	x ^= x << 13;
	x ^= x >> 17;
	x ^= x << 5;
	__atomic_store_n(&aj_rand_state, x, __ATOMIC_RELAXED);
	return x;
}

int aj_select(aj_sel_case *cases, int n, bool has_default) {
	if (n == 0) {
		if (has_default) return -1;
		aj_park(AJ_WAIT_FOREVER, NULL, NULL, 0); /* blocks forever, as in Go */
		return -1;
	}
	/* Lock every channel once, in address order, so readiness is judged
	 * atomically and the park cannot miss a wake-up. */
	aj_chan **locks = malloc(sizeof(aj_chan *) * (aj_size)n);
	int nl = 0;
	for (int i = 0; i < n; i++) locks[nl++] = cases[i].c;
	qsort(locks, (aj_size)nl, sizeof(aj_chan *), aj_cmp_chan);
	int m = 0;
	for (int i = 0; i < nl; i++)
		if (m == 0 || locks[m - 1] != locks[i]) locks[m++] = locks[i];
	nl = m;
	for (int i = 0; i < nl; i++) pthread_mutex_lock(&locks[i]->mu);

	int start = (int)(aj_rand() % (uint32_t)n);
	for (int k = 0; k < n; k++) {
		int i = (start + k) % n;
		aj_sel_case *sc = &cases[i];
		if (sc->dir == 1) {
			if (sc->c->closed) {
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				free(locks);
				aj_panic_cstr("send on closed channel");
			}
			if (aj_send_now(sc->c, sc->elem)) {
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				free(locks);
				return i;
			}
		} else {
			int r = aj_recv_now(sc->c, sc->elem);
			if (r != 0) {
				sc->ok = r > 0;
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				free(locks);
				return i;
			}
		}
	}
	if (has_default) {
		for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
		free(locks);
		return -1;
	}
	/* Nothing ready: wait on all of them. */
	aj_sel sel = { 0, -1 };
	aj_waiter *ws = calloc((aj_size)n, sizeof *ws);
	aj_task *t = aj_current();
	for (int i = 0; i < n; i++) {
		ws[i].task = t;
		ws[i].elem = cases[i].elem;
		ws[i].sel = &sel;
		ws[i].index = i;
		if (cases[i].dir == 1) aj_wq_push(&cases[i].c->sendq, &cases[i].c->sendq_tail, &ws[i]);
		else aj_wq_push(&cases[i].c->recvq, &cases[i].c->recvq_tail, &ws[i]);
	}
	pthread_mutex_t **mus = malloc(sizeof(pthread_mutex_t *) * (aj_size)nl);
	for (int j = 0; j < nl; j++) mus[j] = &locks[j]->mu;
	aj_park(AJ_WAIT_SELECT, (void *)(uintptr_t)n, mus, nl);
	/* Woken: one case fired. Withdraw the other waiters. */
	for (int j = 0; j < nl; j++) pthread_mutex_lock(&locks[j]->mu);
	int chosen = sel.index;
	for (int i = 0; i < n; i++) {
		if (i == chosen) continue;
		if (cases[i].dir == 1) aj_wq_remove(&cases[i].c->sendq, &cases[i].c->sendq_tail, &ws[i]);
		else aj_wq_remove(&cases[i].c->recvq, &cases[i].c->recvq_tail, &ws[i]);
	}
	for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
	bool ok = ws[chosen].ok;
	free(mus);
	free(locks);
	free(ws);
	if (cases[chosen].dir == 1) {
		if (!ok) aj_panic_cstr("send on closed channel");
	} else {
		cases[chosen].ok = ok;
	}
	return chosen;
}

/* ------------------------------------------------------------------ */
/* os                                                                  */

int aj_rt_open(aj_string path, int *fd_out) {
	char *cpath = malloc(path.len + 1);
	memcpy(cpath, aj_str_data(path), path.len);
	cpath[path.len] = 0;
	int fd = open(cpath, O_RDONLY | O_CLOEXEC);
	int e = errno;
	free(cpath);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

/* read(2) that parks the task while a non-blocking descriptor has
 * nothing: the count, or -1 with *err set (ECANCELED when stop fired). */
static ssize_t aj_read_parked(int fd, char *p, aj_size n, aj_chan *stop, int *err) {
	for (;;) {
		int e;
		ssize_t r = aj_block_read(fd, p, n, &e);
		if (r >= 0) return r;
		if (e == EINTR) continue;
		if (e != EAGAIN && e != EWOULDBLOCK) {
			*err = e;
			return -1;
		}
		if ((*err = aj_wait_fd_or(fd, AJ_WAIT_READ, stop)) != 0) return -1;
	}
}

int aj_rt_read_all(int fd, aj_string *out, aj_chan *stop) {
	int e = 0;
	struct stat st;
	aj_size cap = 0;
	if (fstat(fd, &st) == 0 && st.st_size > 0) cap = (aj_size)st.st_size;
	if (cap == 0) cap = 4096;
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + cap + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	aj_size len = 0;
	for (;;) {
		if (len == cap) {
			/* The buffer is full: probe for end of file before growing, so a
			 * file read in one go never costs a second buffer. */
			char probe;
			ssize_t n = aj_read_parked(fd, &probe, 1, stop, &e);
			if (n < 0) {
				free(b);
				return e;
			}
			if (n == 0) break;
			cap *= 2;
			b = realloc(b, sizeof(aj_strbuf) + cap + 1);
			if (b == NULL) aj_panic_cstr("out of memory");
			b->data[len++] = probe;
		}
		ssize_t n = aj_read_parked(fd, b->data + len, cap - len, stop, &e);
		if (n < 0) {
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (aj_size)n;
	}
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (aj_string){b, 0, len};
	return 0;
}

/* ------------------------------------------------------------------ */
/* strings                                                             */

/* ------------------------------------------------------------------ */
/* Readiness poller                                                    */

/* A wait is a record on the waiting task's stack. Nothing outside the
 * task may keep a pointer to it past the wait, and the poller takes
 * events out of the kernel before it takes aj_poll_mu: an event already
 * taken can be looked at after the wait it was for has ended (its stop
 * channel fired) and its frame is gone. So the kernel is never given
 * the record. An event names its descriptor, the poller finds the
 * waits through aj_fds under aj_poll_mu, and a wait takes itself out
 * of aj_fds under the same lock before it returns: a record is
 * reachable exactly while its task cannot return. An event that finds
 * no wait is dropped; one that finds a later wait on the same
 * descriptor wakes it early, and every caller tries its system call
 * again.
 *
 * A descriptor has the tasks waiting to read it and those waiting to
 * write it, any number of each: a connection's reader and its writer
 * are two tasks. The kernel holds one registration per descriptor, for
 * the directions somebody waits in. On Linux it is level-triggered and
 * one-shot (EPOLLONESHOT), re-armed with EPOLL_CTL_MOD whenever the
 * set of waits grows and after an event that leaves waits behind. Not
 * edge-triggered and kept for the life of the descriptor, which would
 * save the system call of each wait: that needs the runtime to see
 * every descriptor made and closed, and a descriptor closed behind its
 * back (by foreign code) and made again under the same number would
 * never wake anybody, where MOD says ENOENT and the wait registers
 * afresh. Level-triggered, so that a wait registered after the data
 * came still fires; one-shot, so that a descriptor nobody waits on
 * costs the poller nothing. kqueue has a filter per direction, each
 * EV_ONESHOT.
 *
 * All the tasks waiting in a direction are woken together and try
 * again: which of two readers gets the bytes is not defined, as it is
 * not for two threads in read(2). */
typedef struct aj_pollwait {
	aj_task *task;
	int err;
	bool queued; /* in its descriptor's list */
	aj_sel *sel; /* shared with a channel waiter in aj_wait_fd_or, else NULL */
	struct aj_pollwait *next;
} aj_pollwait;

/* What is known of a descriptor, by its number. Under aj_poll_mu. */
typedef struct aj_fdrec {
	aj_pollwait *q[2]; /* the tasks waiting to read, and to write */
	/* Counts aj_rt_close: an event carries the count it was registered
	 * under, so one for a descriptor since closed never wakes the tasks
	 * waiting on the next descriptor of that number. */
	uint32_t gen;
} aj_fdrec;

static pthread_mutex_t aj_poll_mu = PTHREAD_MUTEX_INITIALIZER;
static aj_fdrec *aj_fds;
static int aj_nfds;

/* What an event carries instead of a pointer: the descriptor in the low
 * half and its count of closes in the high half, or one of two marks no
 * descriptor has. */
#define AJ_POLL_STOP UINT64_MAX       /* the pipe of aj_poll_stop */
#define AJ_POLL_DUMP (UINT64_MAX - 1) /* the task dump's pipe */
#define AJ_POLL_MARK(fd, r) ((uint64_t)(r)->gen << 32 | (uint32_t)(fd))

/* The list an AJ_WAIT_* direction waits in. */
#define AJ_POLL_DIR(events) (((events) & AJ_WAIT_WRITE) ? 1 : 0)

/* The record of fd, made if need be; NULL for a number that is no
 * descriptor's. Under aj_poll_mu; good until the lock is released. */
static aj_fdrec *aj_fd_rec(int fd, bool make) {
	if (fd < 0) return NULL;
	if (fd >= aj_nfds) {
		if (!make) return NULL;
		int n = aj_nfds ? aj_nfds : 64;
		while (n <= fd) n *= 2;
		aj_fdrec *p = realloc(aj_fds, (size_t)n * sizeof *p);
		if (p == NULL) aj_panic_cstr("out of memory");
		memset(p + aj_nfds, 0, (size_t)(n - aj_nfds) * sizeof *p);
		aj_fds = p;
		aj_nfds = n;
	}
	return &aj_fds[fd];
}

/* aj_pollwait_claim takes the wait's select, if it shares one with a
 * channel waiter (aj_wait_fd_or): false when the channel fired first. */
static bool aj_pollwait_claim(aj_pollwait *w) {
	if (w->sel == NULL) return true;
	int expected = 0;
	if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return false;
	w->sel->index = 0;
	return true;
}

/* Ends every wait of r in the directions dirs (AJ_WAIT_* bits) with
 * err. Under aj_poll_mu. */
static void aj_poll_wake(aj_fdrec *r, int dirs, int err) {
	for (int d = 0; d < 2; d++) {
		if ((dirs & (1 << d)) == 0) continue;
		aj_pollwait *w = r->q[d];
		r->q[d] = NULL;
		while (w != NULL) {
			/* Once readied, a task may return and take w with it. */
			aj_pollwait *next = w->next;
			w->queued = false;
			/* A wait whose channel fired first is left to its task. */
			if (aj_pollwait_claim(w)) {
				w->err = err;
				aj_ready(w->task);
			}
			w = next;
		}
	}
}

/* Has the kernel watch fd for what the tasks in r wait for, or for dir
 * alone where each direction has a registration of its own. Under
 * aj_poll_mu; 0 or errno. */
static int aj_poll_arm(int fd, aj_fdrec *r, int dir) {
	int want = (r->q[0] != NULL ? AJ_WAIT_READ : 0) | (r->q[1] != NULL ? AJ_WAIT_WRITE : 0);
	return aj_os_poll_arm(fd, want, dir, AJ_POLL_MARK(fd, r));
}

/* An event carrying mark, for the directions dirs: the waits of its
 * descriptor in those directions are over, with err. Under aj_poll_mu. */
static void aj_poll_event(uint64_t mark, int dirs, int err) {
	if (mark == AJ_POLL_DUMP) {
		aj_prof_poll_event();
		return;
	}
	if ((mark & 0xffffffffu) > 0x7fffffffu) return;
	int fd = (int)(mark & 0xffffffffu);
	aj_fdrec *r = aj_fd_rec(fd, false);
	if (r == NULL || r->gen != (uint32_t)(mark >> 32)) return;
	aj_poll_wake(r, dirs, err);
	/* Where an event disarms the whole registration, the other
	 * direction's tasks still wait. If the kernel will not have it they
	 * are told so. */
	if (AJ_OS_POLL_REARM && (r->q[0] != NULL || r->q[1] != NULL)) {
		int e = aj_poll_arm(fd, r, 0);
		if (e != 0) aj_poll_wake(r, AJ_WAIT_READ | AJ_WAIT_WRITE, e);
	}
}

/* The poller thread: blocks for events and readies the waiting tasks. A
 * task registers and parks under aj_poll_mu, released only once it is off
 * its stack, so the poller can never ready a task that is still running. */
static void *aj_poller_main(void *p) {
	AJ_UNUSED(p);
	aj_prof_thread_start(AJ_THR_POLLER, NULL);
	for (;;) {
		if (aj_stopping()) break;
		aj_os_pollev evs[64];
		int n = aj_os_poll_wait(evs, 64);
		if (n < 0) continue; /* interrupted */
		pthread_mutex_lock(&aj_poll_mu);
		for (int i = 0; i < n; i++) aj_poll_event(evs[i].mark, evs[i].dirs, evs[i].err);
		pthread_mutex_unlock(&aj_poll_mu);
	}
	aj_thread_done(aj_sched.nworkers);
	return NULL;
}

static void aj_poll_init(void) {
	if (!aj_os_poll_open()) aj_panic_cstr("cannot create the poller");
	aj_rt_thread *t = &aj_stop.threads[aj_sched.nworkers];
	if (pthread_create(&t->th, NULL, aj_poller_main, NULL) != 0) aj_panic_cstr("cannot start the poller");
	t->started = true;
}

/* Wakes the poller for the end of the process, with a mark it passes
 * over. If the system has nothing to wake it with the poller stays
 * where it is and is not waited for. */
static void aj_poll_stop(void) {
	aj_os_poll_stop(AJ_POLL_STOP);
}

/* aj_poll_register puts w among the waits of fd and arms the kernel
 * for it, under aj_poll_mu. */
static int aj_poll_register(int fd, int events, aj_pollwait *w) {
	aj_fdrec *r = aj_fd_rec(fd, true);
	if (r == NULL) return EBADF;
	int d = AJ_POLL_DIR(events);
	w->next = r->q[d];
	w->queued = true;
	r->q[d] = w;
	int e = aj_poll_arm(fd, r, d);
	if (e != 0) {
		r->q[d] = w->next;
		w->queued = false;
	}
	return e;
}

/* aj_poll_unregister ends a wait that did not fire, under aj_poll_mu:
 * from here on no event can reach the record w. */
static void aj_poll_unregister(int fd, int events, aj_pollwait *w) {
	/* Taken out already by an event that lost the claim, or by a close. */
	if (!w->queued) return;
	aj_fdrec *r = aj_fd_rec(fd, false);
	if (r == NULL) return;
	int d = AJ_POLL_DIR(events);
	for (aj_pollwait **x = &r->q[d]; *x != NULL; x = &(*x)->next) {
		if (*x != w) continue;
		*x = w->next;
		break;
	}
	w->queued = false;
	if (r->q[d] != NULL) return;
	int want = (r->q[0] != NULL ? AJ_WAIT_READ : 0) | (r->q[1] != NULL ? AJ_WAIT_WRITE : 0);
	aj_os_poll_disarm(fd, want, d, AJ_POLL_MARK(fd, r));
}

/* Closes fd. The tasks waiting on it are woken first, with EBADF: the
 * kernel forgets a closed descriptor without a word, so they would wait
 * for ever, or be woken by the next descriptor to get the number. */
void aj_rt_close(int fd) {
	pthread_mutex_lock(&aj_poll_mu);
	aj_fdrec *r = aj_fd_rec(fd, false);
	if (r != NULL) {
		r->gen++;
		aj_poll_wake(r, AJ_WAIT_READ | AJ_WAIT_WRITE, EBADF);
	}
	pthread_mutex_unlock(&aj_poll_mu);
	close(fd);
}

/* Ends the sending half of a connection: the peer reads what was sent
 * and then the end, and what it still sends can be read. Nobody waits
 * on a descriptor for this, and a failure (the peer is gone already)
 * changes nothing for the caller, who closes next. */
void aj_rt_close_write(int fd) {
	if (fd >= 0) (void)shutdown(fd, SHUT_WR);
}

int aj_wait_fd(int fd, int events) {
	aj_pollwait w = { aj_current(), 0, false, NULL, NULL };
	pthread_mutex_lock(&aj_poll_mu);
	int e = aj_poll_register(fd, events, &w);
	if (e) {
		pthread_mutex_unlock(&aj_poll_mu);
		return e;
	}
	pthread_mutex_t *mu = &aj_poll_mu;
	aj_park(AJ_WAIT_FD, (void *)(uintptr_t)((unsigned)fd << 2 | (unsigned)(events & 3)), &mu, 1);
	return w.err;
}

/* The task parks on the descriptor and on the stop channel at once, as
 * a select does: the poller and the channel share one claim, so exactly
 * one of them readies the task, and the other registration is
 * withdrawn afterwards. */
int aj_wait_fd_or(int fd, int events, aj_chan *stop) {
	if (stop == NULL) return aj_wait_fd(fd, events);
	char tmp[64];
	void *buf = stop->elem <= sizeof tmp ? (void *)tmp : malloc(stop->elem);
	pthread_mutex_lock(&stop->mu);
	int r = aj_recv_now(stop, buf);
	if (r != 0) {
		pthread_mutex_unlock(&stop->mu);
		if (r > 0 && stop->drop_elem) stop->drop_elem(buf);
		if (buf != tmp) free(buf);
		return ECANCELED;
	}
	aj_sel sel = { 0, -1 };
	aj_pollwait w = { aj_current(), 0, false, &sel, NULL };
	pthread_mutex_lock(&aj_poll_mu);
	int e = aj_poll_register(fd, events, &w);
	if (e) {
		pthread_mutex_unlock(&aj_poll_mu);
		pthread_mutex_unlock(&stop->mu);
		if (buf != tmp) free(buf);
		return e;
	}
	aj_waiter cw;
	memset(&cw, 0, sizeof cw);
	cw.task = w.task;
	cw.elem = buf;
	cw.sel = &sel;
	cw.index = 1;
	aj_wq_push(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_t *mus[2] = { &aj_poll_mu, &stop->mu };
	aj_park(AJ_WAIT_FD, (void *)(uintptr_t)((unsigned)fd << 2 | (unsigned)(events & 3)), mus, 2);
	/* Woken by one side; take the other down. */
	pthread_mutex_lock(&stop->mu);
	if (sel.index != 1) aj_wq_remove(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_unlock(&stop->mu);
	if (sel.index == 1) {
		pthread_mutex_lock(&aj_poll_mu);
		aj_poll_unregister(fd, events, &w);
		pthread_mutex_unlock(&aj_poll_mu);
		if (cw.ok && stop->drop_elem) stop->drop_elem(buf);
		if (buf != tmp) free(buf);
		return ECANCELED;
	}
	if (buf != tmp) free(buf);
	return w.err;
}

/* ------------------------------------------------------------------ */
/* net                                                                 */

/* Every descriptor the runtime makes is close-on-exec, so a child
 * process spawned by one task does not hold open the pipes, sockets
 * and files of the others: a pipe's reader would otherwise see no end
 * of file until that unrelated child exited. */
static void aj_cloexec(int fd) {
	int fl = fcntl(fd, F_GETFD, 0);
	if (fl >= 0) fcntl(fd, F_SETFD, fl | FD_CLOEXEC);
}

static int aj_set_nonblock(int fd) {
	aj_cloexec(fd);
	int fl = fcntl(fd, F_GETFL, 0);
	if (fl < 0) return errno;
	if (fcntl(fd, F_SETFL, fl | O_NONBLOCK) < 0) return errno;
	return 0;
}

/* Small writes go out as they are made: a line protocol that answers
 * in two writes otherwise waits on the peer's delayed acknowledgement. */
static void aj_nodelay(int fd) {
	int one = 1;
	setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof one);
}

/* A host name is looked up by the system's resolver, which blocks for
 * as long as the network likes: seconds, when a name server does not
 * answer. On a worker that would hold every task the worker has, and
 * with one worker the whole program, so a lookup runs on a thread of
 * its own while its task parks, on the answer and on its stop channel
 * at once.
 *
 * A lookup belongs to its task and to the thread that runs it, and is
 * freed by whichever lets go last: the resolver cannot be interrupted,
 * so a task that was stopped leaves, and the answer that comes late is
 * freed with the lookup by the thread. The threads are at most
 * AJ_DNS_THREADS, beyond which lookups queue; each ends when the queue
 * is empty, so a program that is not looking anything up has none, and
 * none has to be told that the process is ending. */
#define AJ_DNS_THREADS 8

typedef struct aj_lookup {
	char *buf; /* holds host and port */
	const char *host, *port;
	struct addrinfo hints;
	/* The answer: written by the thread before it sends on done. */
	int rc;
	struct addrinfo *res;
	aj_chan *done; /* one byte, once */
	int refs;      /* the task's and the thread's; atomic */
	struct aj_lookup *next;
} aj_lookup;

static struct {
	pthread_mutex_t mu;
	aj_lookup *head, *tail;
	int threads; /* those that will look at the queue again */
} aj_dns = { .mu = PTHREAD_MUTEX_INITIALIZER };

static void aj_lookup_unref(aj_lookup *l) {
	if (__atomic_sub_fetch(&l->refs, 1, __ATOMIC_ACQ_REL) != 0) return;
	if (l->res != NULL) freeaddrinfo(l->res);
	aj_chan_drop(l->done);
	free(l->buf);
	free(l);
}

static void *aj_dns_main(void *p) {
	AJ_UNUSED(p);
	for (;;) {
		pthread_mutex_lock(&aj_dns.mu);
		aj_lookup *l = aj_dns.head;
		if (l == NULL) {
			aj_dns.threads--;
			pthread_mutex_unlock(&aj_dns.mu);
			return NULL;
		}
		aj_dns.head = l->next;
		if (aj_dns.head == NULL) aj_dns.tail = NULL;
		pthread_mutex_unlock(&aj_dns.mu);
		l->rc = getaddrinfo(l->host, l->port, &l->hints, &l->res);
		char one = 1;
		aj_chan_try_send(l->done, &one);
		aj_lookup_unref(l);
	}
}

/* Queues l and sees that a thread will take it. False when there is no
 * thread to be had: l is then off the queue again and the caller's. */
static bool aj_dns_submit(aj_lookup *l) {
	pthread_mutex_lock(&aj_dns.mu);
	l->next = NULL;
	if (aj_dns.tail != NULL) aj_dns.tail->next = l; else aj_dns.head = l;
	aj_dns.tail = l;
	bool start = aj_dns.threads < AJ_DNS_THREADS;
	if (start) aj_dns.threads++;
	pthread_mutex_unlock(&aj_dns.mu);
	if (!start) return true;
	/* The program's signals are for its own threads. */
	sigset_t all, old;
	sigfillset(&all);
	pthread_sigmask(SIG_BLOCK, &all, &old);
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	pthread_t th;
	int e = pthread_create(&th, &attr, aj_dns_main, NULL);
	pthread_attr_destroy(&attr);
	pthread_sigmask(SIG_SETMASK, &old, NULL);
	if (e == 0) return true;
	pthread_mutex_lock(&aj_dns.mu);
	aj_dns.threads--;
	bool taken = true;
	if (aj_dns.threads == 0) {
		/* Nobody will come for it. */
		aj_lookup *prev = NULL;
		for (aj_lookup *x = aj_dns.head; x != NULL; prev = x, x = x->next) {
			if (x != l) continue;
			if (prev != NULL) prev->next = x->next; else aj_dns.head = x->next;
			if (aj_dns.tail == x) aj_dns.tail = prev;
			taken = false;
			break;
		}
	}
	pthread_mutex_unlock(&aj_dns.mu);
	return taken;
}

/* getaddrinfo for a name, off the worker when the caller is a task that
 * can park. buf holds host and port and is taken over. Returns the
 * resolver's code, or -1 when stop fired first. */
static int aj_dns_lookup(char *buf, const char *host, const char *port, const struct addrinfo *hints, struct addrinfo **res, aj_chan *stop) {
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	aj_lookup *l = NULL;
	if (t != NULL && t->callback == 0 && t->foreign == 0) l = calloc(1, sizeof *l);
	if (l != NULL) {
		l->buf = buf;
		l->host = host;
		l->port = port;
		l->hints = *hints;
		l->done = aj_chan_new(1, 1, NULL);
		l->refs = 2;
		if (!aj_dns_submit(l)) {
			l->refs = 1;
			l->buf = NULL;
			aj_lookup_unref(l);
			l = NULL;
		}
	}
	if (l == NULL) {
		/* A callback from C, or no thread to be had: here and now. */
		int rc = getaddrinfo(host, port, hints, res);
		free(buf);
		return rc;
	}
	char got;
	bool answered = true;
	if (stop == NULL) {
		aj_chan_recv(l->done, &got);
	} else {
		char tmp[64];
		void *sbuf = stop->elem <= sizeof tmp ? (void *)tmp : malloc(stop->elem);
		aj_sel_case cases[2] = { { l->done, 0, &got, false }, { stop, 0, sbuf, false } };
		answered = aj_select(cases, 2, false) == 0;
		if (!answered && cases[1].ok && stop->drop_elem) stop->drop_elem(sbuf);
		if (sbuf != tmp) free(sbuf);
	}
	int rc = -1;
	if (answered) {
		rc = l->rc;
		*res = l->res;
		l->res = NULL;
	}
	aj_lookup_unref(l);
	return rc;
}

/* aj_resolve parses "host:port" into a socket address. An IPv6
 * address stands in brackets, "[::1]:80", as in a URL: without them
 * nothing says which colon ends the host, so a bare one is refused, and
 * so is a bracketed host that is not an IPv6 address. An empty host is
 * every IPv4 interface. The port is decimal, 0 to 65535, or empty for
 * 0: the resolver would take 65616 and bind 80. A host that is an
 * address is parsed here; a name is looked up off the worker
 * (aj_dns_lookup), and ECANCELED says that stop fired first. */
static int aj_resolve_all(aj_string addr, struct addrinfo **out, aj_chan *stop) {
	if (memchr(aj_str_data(addr), 0, addr.len) != NULL) return EINVAL;
	char *s = malloc(addr.len + 1);
	if (s == NULL) aj_panic_cstr("out of memory");
	memcpy(s, aj_str_data(addr), addr.len);
	s[addr.len] = 0;
	const char *host, *port;
	bool v6 = s[0] == '[';
	if (v6) {
		char *end = strchr(s, ']');
		if (end == NULL || end[1] != ':' || strchr(end + 2, ':') != NULL) {
			free(s);
			return EINVAL;
		}
		*end = 0;
		host = s + 1;
		port = end + 2;
		/* Some resolvers take an empty numeric host for the loopback. */
		if (host[0] == 0) {
			free(s);
			return EINVAL;
		}
	} else {
		char *colon = strrchr(s, ':');
		if (colon == NULL || strchr(s, ':') != colon) {
			free(s);
			return EINVAL;
		}
		*colon = 0;
		host = s[0] ? s : "0.0.0.0";
		port = colon + 1;
	}
	size_t nd = strspn(port, "0123456789");
	if (port[nd] != 0 || nd > 5 || atoi(port) > 65535) {
		free(s);
		return EINVAL;
	}
	if (port[0] == 0) port = "0";
	struct addrinfo hints = {0}, *res = NULL;
	hints.ai_family = v6 ? AF_INET6 : AF_UNSPEC;
	hints.ai_socktype = SOCK_STREAM;
	/* An address first: that reads nothing and asks nobody. */
	hints.ai_flags = AI_NUMERICSERV | AI_NUMERICHOST;
	int rc = getaddrinfo(host, port, &hints, &res);
	if (rc == EAI_NONAME && !v6) {
		hints.ai_flags = AI_NUMERICSERV;
		rc = aj_dns_lookup(s, host, port, &hints, &res, stop);
		if (rc == -1) return ECANCELED;
	} else {
		free(s);
	}
	/* A name that does not resolve is not found; anything else the
	 * resolver refuses, and anything in brackets that is not an
	 * address, is a malformed address. */
	if (!v6 && (rc == EAI_NONAME || rc == EAI_AGAIN || rc == EAI_FAIL)) return ENOENT;
	if (rc != 0) return EINVAL;
	*out = res;
	return 0;
}

/* The first address of aj_resolve_all: what a listener binds. */
static int aj_resolve(aj_string addr, struct sockaddr_storage *ss, socklen_t *len) {
	struct addrinfo *res;
	int e = aj_resolve_all(addr, &res, NULL);
	if (e) return e;
	memcpy(ss, res->ai_addr, res->ai_addrlen);
	*len = res->ai_addrlen;
	freeaddrinfo(res);
	return 0;
}

int aj_rt_listen(aj_string addr, int *fd_out) {
	struct sockaddr_storage ss;
	socklen_t len;
	int e = aj_resolve(addr, &ss, &len);
	if (e) return e;
	int fd = socket(ss.ss_family, SOCK_STREAM, 0);
	if (fd < 0) return aj_errno();
	int one = 1;
	setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || listen(fd, 128) != 0 || (e = aj_set_nonblock(fd)) != 0) {
		int err = e ? e : aj_errno();
		close(fd);
		return err;
	}
	*fd_out = fd;
	return 0;
}

/* io.Error.is_temporary: the errors of a shortage that may pass. */
bool aj_rt_errno_temporary(int e) {
	return e == EMFILE || e == ENFILE || e == ENOBUFS || e == ENOMEM || e == EAGAIN || e == EWOULDBLOCK || e == EINTR;
}

/* An error of accept(2) that is about the connection that was waiting,
 * not about the listener: the peer gave up before it was accepted, or,
 * on Linux, an error was already pending on the new socket. The next
 * connection is as good as ever. */
static bool aj_accept_lost(int e) {
	switch (e) {
	case ECONNABORTED:
	case ECONNRESET:
	case EPROTO:
#if defined(__linux__)
	case ENETDOWN:
	case ENOPROTOOPT:
	case EHOSTDOWN:
	case ENONET:
	case EHOSTUNREACH:
	case EOPNOTSUPP:
	case ENETUNREACH:
#endif
		return true;
	}
	return false;
}

/* Whether a stop channel has fired: something was sent or it is closed. */
static bool aj_stop_fired(aj_chan *stop) {
	if (stop == NULL) return false;
	char tmp[64];
	void *buf = stop->elem <= sizeof tmp ? (void *)tmp : malloc(stop->elem);
	pthread_mutex_lock(&stop->mu);
	int r = aj_recv_now(stop, buf);
	pthread_mutex_unlock(&stop->mu);
	if (r > 0 && stop->drop_elem) stop->drop_elem(buf);
	if (buf != tmp) free(buf);
	return r != 0;
}

int aj_rt_accept(int lfd, int *fd_out, aj_chan *stop) {
	for (;;) {
		int fd = accept(lfd, NULL, NULL);
		if (fd >= 0) {
			int e = aj_set_nonblock(fd);
			if (e) {
				close(fd);
				return e;
			}
			aj_nodelay(fd);
			*fd_out = fd;
			return 0;
		}
		int err = aj_errno();
		if (err == EINTR || aj_accept_lost(err)) continue;
		if (err != EAGAIN && err != EWOULDBLOCK) {
			/* A caller that tries again after a shortage never reaches
			 * the wait below, where the stop channel is watched. */
			if (aj_rt_errno_temporary(err) && aj_stop_fired(stop)) return ECANCELED;
			return err;
		}
		int e = aj_wait_fd_or(lfd, AJ_WAIT_READ, stop);
		if (e) return e;
	}
}

/* One attempt at one address. */
static int aj_dial_one(const struct sockaddr *sa, socklen_t len, int *fd_out, aj_chan *stop) {
	int e;
	int fd = socket(sa->sa_family, SOCK_STREAM, 0);
	if (fd < 0) return aj_errno();
	if ((e = aj_set_nonblock(fd)) != 0) {
		close(fd);
		return e;
	}
	if (connect(fd, sa, len) != 0) {
		if (aj_errno() != EINPROGRESS) {
			e = aj_errno();
			close(fd);
			return e;
		}
		for (;;) {
			e = aj_wait_fd_or(fd, AJ_WAIT_WRITE, stop);
			/* The poller reports a failed connect as an error on the
			 * descriptor; the socket knows which one. */
			int err = 0;
			socklen_t elen = sizeof err;
			if (e != ECANCELED && getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &elen) == 0 && err != 0) e = err;
			if (e != 0) {
				aj_rt_close(fd);
				return e;
			}
			/* A wait can end early (aj_pollwait), and no system call
			 * follows this one to find that out: a socket with no
			 * error and no peer is still connecting. */
			struct sockaddr_storage peer;
			socklen_t plen = sizeof peer;
			if (getpeername(fd, (struct sockaddr *)&peer, &plen) == 0 || aj_errno() != ENOTCONN) break;
		}
	}
	aj_nodelay(fd);
	*fd_out = fd;
	return 0;
}

/* A name may have several addresses, and the first need not be the one
 * the server listens on: "localhost" is ::1 before 127.0.0.1 on many
 * machines. Each is tried in the resolver's order; the error of the
 * first is the one reported when none answers. */
int aj_rt_dial(aj_string addr, int *fd_out, aj_chan *stop) {
	struct addrinfo *res;
	int e = aj_resolve_all(addr, &res, stop);
	if (e) return e;
	int first = 0;
	for (struct addrinfo *ai = res; ai != NULL; ai = ai->ai_next) {
		e = aj_dial_one(ai->ai_addr, ai->ai_addrlen, fd_out, stop);
		if (e == 0 || e == ECANCELED) break;
		if (first == 0) first = e;
	}
	freeaddrinfo(res);
	return e == 0 || e == ECANCELED ? e : first;
}

int aj_rt_read(int fd, aj_size max, aj_string *out, aj_chan *stop) {
	/* Nothing asked, nothing read: the descriptor is not touched, so
	 * this empty string is not the one that means end of input. */
	if (max == 0) {
		*out = aj_str_from("", 0);
		return 0;
	}
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + max + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	for (;;) {
		int err;
		ssize_t n = aj_block_read(fd, b->data, max, &err);
		if (n >= 0) {
			aj_hdr_init(&b->hdr);
			b->len = (aj_size)n;
			b->data[n] = 0;
			*out = (aj_string){b, 0, (aj_size)n};
			return 0;
		}
		if (err == EINTR) continue;
		if (err != EAGAIN && err != EWOULDBLOCK) {
			free(b);
			return err;
		}
		int e = aj_wait_fd_or(fd, AJ_WAIT_READ, stop);
		if (e) {
			free(b);
			return e;
		}
	}
}

/* Writes all of data. A descriptor that would block (a full pipe, a
 * socket whose peer is slow) parks the task until it can take more or
 * stop fires; one that never says EAGAIN, a regular file or a blocking
 * terminal, is simply written. */
int aj_rt_write(int fd, aj_string data, aj_chan *stop) {
	const char *p = aj_str_data(data);
	aj_size left = data.len;
	bool hung = false;
	while (left > 0) {
		int err;
		ssize_t n = aj_block_write(fd, p, left, &err);
		if (n >= 0) {
			p += n;
			left -= (aj_size)n;
			hung = false;
			continue;
		}
		if (err == EINTR) continue;
		if (err != EAGAIN && err != EWOULDBLOCK) return err;
		if (hung) return EIO;
		int e = aj_wait_fd_or(fd, AJ_WAIT_WRITE, stop);
		/* The poller only says that the descriptor failed (a pipe whose
		 * reader left, a reset connection); one more write says how. */
		if (e == EIO) hung = true;
		else if (e) return e;
	}
	return 0;
}

static aj_string aj_format_addr(struct sockaddr_storage *ssp) {
	struct sockaddr_storage ss = *ssp;
	char host[INET6_ADDRSTRLEN], out[INET6_ADDRSTRLEN + 16];
	int port = 0;
	if (ss.ss_family == AF_INET) {
		struct sockaddr_in *a = (struct sockaddr_in *)&ss;
		inet_ntop(AF_INET, &a->sin_addr, host, sizeof host);
		port = ntohs(a->sin_port);
	} else {
		struct sockaddr_in6 *a = (struct sockaddr_in6 *)&ss;
		inet_ntop(AF_INET6, &a->sin6_addr, host, sizeof host);
		port = ntohs(a->sin6_port);
	}
	/* An IPv6 address is printed as aj_resolve reads it. */
	int n = snprintf(out, sizeof out, ss.ss_family == AF_INET6 ? "[%s]:%d" : "%s:%d", host, port);
	return aj_str_from(out, (aj_size)n);
}

aj_string aj_rt_local_addr(int fd) {
	struct sockaddr_storage ss;
	socklen_t len = sizeof ss;
	if (getsockname(fd, (struct sockaddr *)&ss, &len) != 0) return aj_str_from("", 0);
	return aj_format_addr(&ss);
}

int aj_rt_bind_udp(aj_string addr, int *fd_out) {
	struct sockaddr_storage ss;
	socklen_t len;
	int e = aj_resolve(addr, &ss, &len);
	if (e) return e;
	int fd = socket(ss.ss_family, SOCK_DGRAM, 0);
	if (fd < 0) return aj_errno();
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || (e = aj_set_nonblock(fd)) != 0) {
		int err = e ? e : aj_errno();
		close(fd);
		return err;
	}
	*fd_out = fd;
	return 0;
}

int aj_rt_send_to(int fd, aj_string data, aj_string addr) {
	struct sockaddr_storage ss;
	socklen_t len;
	int e = aj_resolve(addr, &ss, &len);
	if (e) return e;
	for (;;) {
		ssize_t n = sendto(fd, aj_str_data(data), data.len, 0, (struct sockaddr *)&ss, len);
		if (n >= 0) return 0;
		if (aj_errno() == EINTR) continue;
		if (aj_errno() != EAGAIN && aj_errno() != EWOULDBLOCK) return aj_errno();
		if ((e = aj_wait_fd(fd, AJ_WAIT_WRITE)) != 0) return e;
	}
}

int aj_rt_recv_from(int fd, aj_size max, aj_string *out, aj_string *from) {
	if (max == 0) max = 1;
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + max + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	for (;;) {
		struct sockaddr_storage ss;
		socklen_t len = sizeof ss;
		ssize_t n = recvfrom(fd, b->data, max, 0, (struct sockaddr *)&ss, &len);
		if (n >= 0) {
			aj_hdr_init(&b->hdr);
			b->len = (aj_size)n;
			b->data[n] = 0;
			*out = (aj_string){b, 0, (aj_size)n};
			*from = aj_format_addr(&ss);
			return 0;
		}
		if (aj_errno() == EINTR) continue;
		if (aj_errno() != EAGAIN && aj_errno() != EWOULDBLOCK) {
			int e = aj_errno();
			free(b);
			return e;
		}
		int e = aj_wait_fd(fd, AJ_WAIT_READ);
		if (e) {
			free(b);
			return e;
		}
	}
}

/* FNV-1a over the bytes. */
aj_u64 aj_rt_fnv64(aj_string s) {
	const unsigned char *d = (const unsigned char *)aj_str_data(s);
	aj_u64 h = 0xcbf29ce484222325ULL;
	for (aj_size i = 0; i < s.len; i++) h = (h ^ d[i]) * 0x100000001b3ULL;
	return h;
}

/* ------------------------------------------------------------------ */
/* Boxes and the cycle collector                                       */

aj_size aj_live_boxes;

void aj_box_dead(aj_hdr *h) {
	__atomic_fetch_sub(&aj_live_boxes, 1, __ATOMIC_RELAXED);
	if (!(h->flags & (AJ_SHARED | AJ_BUFFERED)) && h->weak == 0) {
		/* Owned by this task and never weakly referenced: nobody else
		 * can be looking at the header, so no atomics on the way out. */
		free(h);
		return;
	}
	__atomic_fetch_or(&h->flags, AJ_DEAD, __ATOMIC_SEQ_CST);
	if (__atomic_load_n(&h->weak, __ATOMIC_SEQ_CST) == 0 && !(h->flags & AJ_BUFFERED)) free(h);
}

void aj_weak_inc(aj_hdr *h) { __atomic_fetch_add(&h->weak, 1, __ATOMIC_RELAXED); }

void aj_weak_drop(aj_hdr *h) {
	if (__atomic_sub_fetch(&h->weak, 1, __ATOMIC_SEQ_CST) == 0) {
		uint32_t f = __atomic_load_n(&h->flags, __ATOMIC_SEQ_CST);
		if ((f & AJ_DEAD) && !(f & AJ_BUFFERED)) free(h);
	}
}

bool aj_weak_upgrade(aj_hdr *h) {
	int64_t c = __atomic_load_n(&h->count, __ATOMIC_ACQUIRE);
	for (;;) {
		if (c <= 0) return false;
		if (__atomic_compare_exchange_n(&h->count, &c, c + 1, true, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return true;
	}
}

static inline const aj_box_desc *aj_desc(aj_hdr *h) { return ((aj_cbox *)h)->desc; }

static void aj_roots_push(aj_task *t, aj_hdr *h) {
	if (t->nroots == t->croots) {
		t->croots = t->croots ? t->croots * 2 : 64;
		t->roots = realloc(t->roots, sizeof(aj_hdr *) * t->croots);
		if (t->roots == NULL) aj_panic_cstr("out of memory");
	}
	t->roots[t->nroots++] = h;
}

void aj_cbox_release(aj_hdr *h) {
	if (aj_dec(h)) {
		/* Gone for good: drop the value (which releases its children) and
		 * free, unless the root buffer or a weak handle still names it. */
		aj_desc(h)->drop(h);
		aj_box_dead(h);
		return;
	}
	/* Still referenced: it may now be only reachable from a cycle. */
	if (h->flags & AJ_BUFFERED) return;
	h->flags |= AJ_BUFFERED;
	aj_task *t = aj_current();
	aj_roots_push(t, h);
	if (t->nroots > t->threshold) aj_collect_cycles();
}

/* Trial deletion (Bacon and Rajan, 2001), synchronous, over the current
 * task's roots. Children are the candidate boxes directly reachable from
 * a value; non-candidate references are ordinary resources of the value. */

static void aj_mark_gray(aj_hdr *h);
static void aj_mark_gray_child(aj_hdr *c, void *ctx) {
	AJ_UNUSED(ctx);
	c->count--;
	aj_mark_gray(c);
}
static void aj_mark_gray(aj_hdr *h) {
	if (h->flags & AJ_GRAY) return;
	h->flags = (h->flags & ~AJ_WHITE) | AJ_GRAY;
	aj_desc(h)->trace(h, aj_mark_gray_child, NULL);
}

static void aj_scan(aj_hdr *h);
static void aj_scan_black(aj_hdr *h);
static void aj_scan_black_child(aj_hdr *c, void *ctx) {
	AJ_UNUSED(ctx);
	c->count++;
	if (c->flags & (AJ_GRAY | AJ_WHITE)) aj_scan_black(c);
}
static void aj_scan_black(aj_hdr *h) {
	h->flags &= ~(AJ_GRAY | AJ_WHITE);
	aj_desc(h)->trace(h, aj_scan_black_child, NULL);
}
static void aj_scan_child(aj_hdr *c, void *ctx) {
	AJ_UNUSED(ctx);
	aj_scan(c);
}
static void aj_scan(aj_hdr *h) {
	if (!(h->flags & AJ_GRAY)) return;
	if (h->count > 0) {
		aj_scan_black(h);
		return;
	}
	h->flags = (h->flags & ~AJ_GRAY) | AJ_WHITE;
	aj_desc(h)->trace(h, aj_scan_child, NULL);
}

/* White nodes are gathered first and freed afterwards, so that no trace
 * ever walks into memory a previous root already released. */
static aj_hdr **aj_white;
static aj_size aj_nwhite, aj_cwhite;

static void aj_collect_white(aj_hdr *h);
static void aj_collect_white_child(aj_hdr *c, void *ctx) {
	AJ_UNUSED(ctx);
	aj_collect_white(c);
}
static void aj_collect_white(aj_hdr *h) {
	if (!(h->flags & AJ_WHITE) || (h->flags & AJ_BUFFERED)) return;
	h->flags &= ~AJ_WHITE;
	if (aj_nwhite == aj_cwhite) {
		aj_cwhite = aj_cwhite ? aj_cwhite * 2 : 64;
		aj_white = realloc(aj_white, sizeof(aj_hdr *) * aj_cwhite);
		if (aj_white == NULL) aj_panic_cstr("out of memory");
	}
	aj_white[aj_nwhite++] = h;
	aj_desc(h)->trace(h, aj_collect_white_child, NULL);
}

void aj_collect_cycles(void) {
	aj_task *t = aj_current();
	aj_size before = t->nroots;
	aj_nwhite = 0;
	/* Mark: drop dead entries, trial-delete from the live ones. */
	aj_size k = 0;
	for (aj_size i = 0; i < t->nroots; i++) {
		aj_hdr *h = t->roots[i];
		if ((h->flags & AJ_DEAD) || h->count <= 0) {
			h->flags &= ~AJ_BUFFERED;
			if ((h->flags & AJ_DEAD) && h->weak == 0) free(h);
			continue;
		}
		t->roots[k++] = h;
	}
	t->nroots = k;
	for (aj_size i = 0; i < t->nroots; i++) aj_mark_gray(t->roots[i]);
	for (aj_size i = 0; i < t->nroots; i++) aj_scan(t->roots[i]);
	for (aj_size i = 0; i < t->nroots; i++) t->roots[i]->flags &= ~AJ_BUFFERED;
	for (aj_size i = 0; i < t->nroots; i++) aj_collect_white(t->roots[i]);
	/* Garbage: release what each value owns except its candidate children,
	 * which are in this list themselves, then free. */
	for (aj_size i = 0; i < aj_nwhite; i++) {
		aj_hdr *h = aj_white[i];
		aj_desc(h)->drop_shallow(h);
		h->count = 0;
		aj_box_dead(h);
	}
	aj_size freed = aj_nwhite;
	aj_nwhite = 0;
	t->nroots = 0;
	/* Adapt: a collection that found little raises the bar, one that
	 * found much lowers it. */
	if (freed * 4 < before) {
		if (t->threshold < (1u << 20)) t->threshold *= 2;
	} else if (t->threshold > 64) {
		t->threshold /= 2;
	}
}

/* ------------------------------------------------------------------ */
/* Timers                                                              */

static pthread_mutex_t aj_timer_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t aj_timer_cv = PTHREAD_COND_INITIALIZER;
/* The timers, a binary heap by deadline under aj_timer_mu: a hundred
 * thousand tasks asleep cost a push seventeen steps, and one that is
 * woken early (aj_sleep_or) is taken out from where it is. */
static aj_timer **aj_timers;
static int aj_ntimers, aj_ctimers;

static void aj_timer_place(aj_timer *t, int i) {
	aj_timers[i] = t;
	t->at = i;
}

static void aj_timer_up(int i) {
	aj_timer *t = aj_timers[i];
	while (i > 0 && aj_timers[(i - 1) / 2]->deadline > t->deadline) {
		aj_timer_place(aj_timers[(i - 1) / 2], i);
		i = (i - 1) / 2;
	}
	aj_timer_place(t, i);
}

static void aj_timer_down(int i) {
	aj_timer *t = aj_timers[i];
	for (;;) {
		int c = 2 * i + 1;
		if (c >= aj_ntimers) break;
		if (c + 1 < aj_ntimers && aj_timers[c + 1]->deadline < aj_timers[c]->deadline) c++;
		if (aj_timers[c]->deadline >= t->deadline) break;
		aj_timer_place(aj_timers[c], i);
		i = c;
	}
	aj_timer_place(t, i);
}

/* Adds t; true when it is now the first to fire. */
static bool aj_timer_push(aj_timer *t) {
	if (aj_ntimers == aj_ctimers) {
		int cap = aj_ctimers ? aj_ctimers * 2 : 64;
		aj_timer **grown = realloc(aj_timers, sizeof(aj_timer *) * (aj_size)cap);
		if (grown == NULL) aj_panic_cstr("out of memory");
		aj_timers = grown;
		aj_ctimers = cap;
	}
	aj_timers[aj_ntimers] = t;
	t->at = aj_ntimers++;
	aj_timer_up(t->at);
	return t->at == 0;
}

/* Takes t out, wherever it is. */
static void aj_timer_remove(aj_timer *t) {
	int i = t->at;
	if (i < 0) return;
	t->at = -1;
	aj_timer *last = aj_timers[--aj_ntimers];
	if (last == t) return;
	aj_timer_place(last, i);
	aj_timer_up(i);
	aj_timer_down(last->at);
}

int64_t aj_now_ns(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

int64_t aj_unix_ns(void) {
	struct timespec ts;
	clock_gettime(CLOCK_REALTIME, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

/* The timer thread readies tasks whose deadline has passed. A sleeping
 * task registers and parks under aj_timer_mu, released once it is off
 * its stack, the same discipline as channels and the poller. */
static bool aj_timer_claim(aj_timer *t) {
	if (t->sel == NULL) return true;
	int expected = 0;
	if (!__atomic_compare_exchange_n(&t->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return false;
	t->sel->index = 0;
	return true;
}

static __thread bool aj_on_timer_thread;

/* Asks the monitor to look: work was queued and no worker is idle. Once
 * it is looking it keeps on for as long as that is so, and this is a
 * load. */
static void aj_mon_kick(void) {
	if (atomic_load(&aj_mon.armed)) return;
	if (atomic_exchange(&aj_mon.armed, 1)) return;
	atomic_store(&aj_mon.kicked, 1);
	/* The timer thread readies under aj_timer_mu, and sees the kick
	 * before it waits again. */
	if (aj_on_timer_thread) return;
	pthread_mutex_lock(&aj_timer_mu);
	pthread_cond_signal(&aj_timer_cv);
	pthread_mutex_unlock(&aj_timer_mu);
}

static void *aj_timer_main(void *p) {
	AJ_UNUSED(p);
	aj_on_timer_thread = true;
	aj_prof_thread_start(AJ_THR_TIMER, NULL);
	int64_t scan_at = 0; /* when the monitor looks next, or 0 */
	bool lull = false;   /* the last look found nothing to watch */
	pthread_mutex_lock(&aj_timer_mu);
	for (;;) {
		if (aj_stopping()) break;
		int64_t now = aj_now_ns();
		if (aj_ntimers > 0 && aj_timers[0]->deadline <= now) {
			aj_timer *t = aj_timers[0];
			aj_timer_remove(t);
			/* A sleep that a channel ended first is left to its task. */
			if (aj_timer_claim(t)) aj_ready(t->task);
			continue;
		}
		if (atomic_exchange(&aj_mon.kicked, 0)) scan_at = now;
		if (scan_at != 0 && scan_at <= now) {
			/* The scan takes other locks and may start a thread. */
			pthread_mutex_unlock(&aj_timer_mu);
			int64_t again = aj_mon_scan();
			if (again != 0) {
				lull = false;
			} else if (!lull) {
				/* Nothing to watch. It stays armed for one more look a
				 * millisecond on, or a program that keeps all its
				 * workers busy would pay a kick, a system call, for
				 * every look that ends like this one. */
				lull = true;
				again = AJ_MON_SLOW_NS;
			} else {
				/* A kick is ignored while armed is set: look once more
				 * after clearing it, for what was queued meanwhile. */
				lull = false;
				atomic_store(&aj_mon.armed, 0);
				again = aj_mon_scan();
				if (again != 0) atomic_store(&aj_mon.armed, 1);
			}
			pthread_mutex_lock(&aj_timer_mu);
			scan_at = again == 0 ? 0 : aj_now_ns() + again;
			continue;
		}
		if (aj_ntimers == 0 && scan_at == 0) {
			pthread_cond_wait(&aj_timer_cv, &aj_timer_mu);
			continue;
		}
		int64_t wait = scan_at != 0 ? scan_at - now : aj_timers[0]->deadline - now;
		if (aj_ntimers > 0 && aj_timers[0]->deadline - now < wait) wait = aj_timers[0]->deadline - now;
		struct timespec until;
		clock_gettime(CLOCK_REALTIME, &until);
		until.tv_sec += wait / 1000000000LL;
		until.tv_nsec += wait % 1000000000LL;
		if (until.tv_nsec >= 1000000000L) {
			until.tv_sec++;
			until.tv_nsec -= 1000000000L;
		}
		pthread_cond_timedwait(&aj_timer_cv, &aj_timer_mu, &until);
	}
	pthread_mutex_unlock(&aj_timer_mu);
	aj_thread_done(aj_sched.nworkers + 1);
	return NULL;
}

static void aj_timer_init(void) {
	aj_rt_thread *t = &aj_stop.threads[aj_sched.nworkers + 1];
	if (pthread_create(&t->th, NULL, aj_timer_main, NULL) != 0) aj_panic_cstr("cannot start the timer thread");
	t->started = true;
}

/* Wakes the timer thread for the end of the process. */
static void aj_timer_stop(void) {
	pthread_mutex_lock(&aj_timer_mu);
	pthread_cond_signal(&aj_timer_cv);
	pthread_mutex_unlock(&aj_timer_mu);
}

void aj_sleep_ns(int64_t ns) {
	if (ns <= 0) {
		aj_yield();
		return;
	}
	aj_timer t = { aj_now_ns() + ns, aj_current(), -1, NULL };
	pthread_mutex_lock(&aj_timer_mu);
	/* The timer thread sleeps until the first deadline: only a new
	 * first one is news to it. */
	if (aj_timer_push(&t)) pthread_cond_signal(&aj_timer_cv);
	pthread_mutex_t *mu = &aj_timer_mu;
	aj_park(AJ_WAIT_SLEEP, NULL, &mu, 1);
}

/* time.sleep_or: sleeps ns, or until stop is closed or has a value,
 * which is taken. True when the time passed. The task waits on the
 * timer and on the channel at once, as aj_wait_fd_or does on a
 * descriptor and a channel: whichever claims sel first wakes it, and it
 * takes the other down before it returns, so a sleep that is cut short
 * leaves nothing behind. */
bool aj_sleep_or(int64_t ns, aj_chan *stop) {
	char tmp[64];
	void *buf = stop->elem <= sizeof tmp ? (void *)tmp : malloc(stop->elem);
	pthread_mutex_lock(&stop->mu);
	int r = aj_recv_now(stop, buf);
	if (r != 0 || ns <= 0) {
		pthread_mutex_unlock(&stop->mu);
		if (r > 0 && stop->drop_elem) stop->drop_elem(buf);
		if (buf != tmp) free(buf);
		return r == 0;
	}
	aj_sel sel = { 0, -1 };
	aj_timer t = { aj_now_ns() + ns, aj_current(), -1, &sel };
	aj_waiter cw;
	memset(&cw, 0, sizeof cw);
	cw.task = t.task;
	cw.elem = buf;
	cw.sel = &sel;
	cw.index = 1;
	aj_wq_push(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_lock(&aj_timer_mu);
	if (aj_timer_push(&t)) pthread_cond_signal(&aj_timer_cv);
	pthread_mutex_t *mus[2] = { &aj_timer_mu, &stop->mu };
	aj_park(AJ_WAIT_SLEEP, NULL, mus, 2);
	/* Woken by one side; take the other down. */
	pthread_mutex_lock(&stop->mu);
	if (sel.index != 1) aj_wq_remove(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_unlock(&stop->mu);
	bool passed = sel.index != 1;
	if (!passed) {
		pthread_mutex_lock(&aj_timer_mu);
		aj_timer_remove(&t);
		pthread_mutex_unlock(&aj_timer_mu);
		if (cw.ok && stop->drop_elem) stop->drop_elem(buf);
	}
	if (buf != tmp) free(buf);
	return passed;
}

/* ------------------------------------------------------------------ */
/* Format specs                                                        */

typedef struct aj_spec {
	bool zero, left;
	int width, prec;
	char type;
} aj_spec;

static aj_spec aj_parse_spec(const char *s, aj_size n) {
	aj_spec sp = { false, false, -1, -1, 0 };
	aj_size i = 0;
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

static void aj_pad_push_text(aj_sb *sb, const char *text, aj_size len, const aj_spec *sp, bool numeric) {
	aj_size width = sp->width < 0 ? 0 : (aj_size)sp->width;
	if (len >= width) {
		aj_sb_push_bytes(sb, text, len);
		return;
	}
	aj_size pad = width - len;
	if (sp->left) {
		aj_sb_push_bytes(sb, text, len);
		for (aj_size i = 0; i < pad; i++) aj_sb_push_bytes(sb, " ", 1);
		return;
	}
	if (sp->zero && numeric) {
		/* The sign stays in front of the zeros. */
		aj_size signlen = (len > 0 && (text[0] == '-' || text[0] == '+')) ? 1 : 0;
		aj_sb_push_bytes(sb, text, signlen);
		for (aj_size i = 0; i < pad; i++) aj_sb_push_bytes(sb, "0", 1);
		aj_sb_push_bytes(sb, text + signlen, len - signlen);
		return;
	}
	for (aj_size i = 0; i < pad; i++) aj_sb_push_bytes(sb, " ", 1);
	aj_sb_push_bytes(sb, text, len);
}

static aj_size aj_fmt_base(char *out, aj_uint v, unsigned base, bool upper) {
	char tmp[80];
	int n = 0;
	const char *digits = upper ? "0123456789ABCDEF" : "0123456789abcdef";
	if (v == 0) tmp[n++] = '0';
	while (v > 0) {
		tmp[n++] = digits[v % base];
		v /= base;
	}
	for (int i = 0; i < n; i++) out[i] = tmp[n - 1 - i];
	return (aj_size)n;
}

void aj_sb_push_fmt_uint(aj_sb *sb, aj_uint v, const char *spec, aj_size speclen) {
	aj_spec sp = aj_parse_spec(spec, speclen);
	char buf[96];
	aj_size n;
	switch (sp.type) {
	case 'x': n = aj_fmt_base(buf, v, 16, false); break;
	case 'X': n = aj_fmt_base(buf, v, 16, true); break;
	case 'o': n = aj_fmt_base(buf, v, 8, false); break;
	case 'b': n = aj_fmt_base(buf, v, 2, false); break;
	default: n = (aj_size)snprintf(buf, sizeof buf, "%" PRIu64, v); break;
	}
	aj_pad_push_text(sb, buf, n, &sp, true);
}

void aj_sb_push_fmt_int(aj_sb *sb, aj_int v, const char *spec, aj_size speclen) {
	aj_spec sp = aj_parse_spec(spec, speclen);
	char buf[96];
	aj_size n;
	if (sp.type == 'x' || sp.type == 'X' || sp.type == 'o' || sp.type == 'b') {
		/* Two's complement, as C's %x would print the unsigned bits. */
		aj_sb_push_fmt_uint(sb, (aj_uint)v, spec, speclen);
		return;
	}
	n = (aj_size)snprintf(buf, sizeof buf, "%" PRId64, v);
	aj_pad_push_text(sb, buf, n, &sp, true);
}

void aj_sb_push_fmt_f64(aj_sb *sb, aj_f64 v, const char *spec, aj_size speclen) {
	aj_spec sp = aj_parse_spec(spec, speclen);
	char fmt[16], buf[128];
	char type = sp.type == 'e' ? 'e' : sp.type == 'f' ? 'f' : 'g';
	if (sp.prec >= 0) snprintf(fmt, sizeof fmt, "%%.%d%c", sp.prec, type);
	else snprintf(fmt, sizeof fmt, "%%%c", type);
	aj_size n = (aj_size)snprintf(buf, sizeof buf, fmt, v);
	aj_pad_push_text(sb, buf, n, &sp, true);
}

void aj_sb_push_fmt_str(aj_sb *sb, aj_string v, const char *spec, aj_size speclen) {
	aj_spec sp = aj_parse_spec(spec, speclen);
	aj_size len = v.len;
	if (sp.prec >= 0 && (aj_size)sp.prec < len) len = (aj_size)sp.prec;
	aj_pad_push_text(sb, aj_str_data(v), len, &sp, false);
}

/* ------------------------------------------------------------------ */
/* os helpers                                                          */

static char *aj_cstr(aj_string s) {
	char *c = malloc(s.len + 1);
	memcpy(c, aj_str_data(s), s.len);
	c[s.len] = 0;
	return c;
}

int aj_rt_append(aj_string path, int *fd_out) {
	char *c = aj_cstr(path);
	int fd = open(c, O_WRONLY | O_CREAT | O_APPEND | O_CLOEXEC, 0644);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

/* A standard stream as a descriptor of its own, so that closing the
 * File closes a duplicate. Standard input that is a pipe or a socket
 * is made non-blocking so reads park the task instead of the thread;
 * a terminal is left as it is, since the flag would leak to the shell,
 * so reading from one blocks its worker. */
int aj_rt_std_fd(int which) {
	int fd = dup(which);
	if (fd < 0) return -1;
	if (which == 0) {
		struct stat st;
		if (fstat(fd, &st) == 0 && (S_ISFIFO(st.st_mode) || S_ISSOCK(st.st_mode))) aj_set_nonblock(fd);
	}
	return fd;
}

/* follow is stat(2), which reports what a symbolic link leads to; without
 * it lstat(2), which reports the link itself. */
int aj_rt_stat(aj_string path, bool follow, aj_size *size, bool *is_dir, bool *is_file, bool *is_link, aj_int *mtime, aj_int *mode) {
	char *c = aj_cstr(path);
	struct stat st;
	int r = follow ? stat(c, &st) : lstat(c, &st);
	int e = errno;
	free(c);
	if (r != 0) return e;
	*size = (aj_size)st.st_size;
	*is_dir = S_ISDIR(st.st_mode);
	*is_file = S_ISREG(st.st_mode);
	*is_link = S_ISLNK(st.st_mode);
#if defined(__APPLE__)
	*mtime = (aj_int)st.st_mtimespec.tv_sec * 1000000000LL + st.st_mtimespec.tv_nsec;
#else
	*mtime = (aj_int)st.st_mtim.tv_sec * 1000000000LL + st.st_mtim.tv_nsec;
#endif
	*mode = (aj_int)(st.st_mode & 07777);
	return 0;
}

static int aj_name_cmp(const void *a, const void *b) {
	const aj_string *x = a, *y = b;
	aj_size n = x->len < y->len ? x->len : y->len;
	int r = memcmp(aj_str_data(*x), aj_str_data(*y), n);
	if (r != 0) return r;
	return x->len < y->len ? -1 : x->len > y->len;
}

/* The entries of a directory, without . and .., sorted by name. */
int aj_rt_list_dir(aj_string path, aj_list_raw *out) {
	char *c = aj_cstr(path);
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	aj_string *items = NULL;
	aj_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (aj_size i = 0; i < len; i++) aj_str_drop(items[i]);
				free(items);
				closedir(d);
				return err;
			}
			break;
		}
		if (e->d_name[0] == '.' && (e->d_name[1] == 0 || (e->d_name[1] == '.' && e->d_name[2] == 0))) continue;
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = realloc(items, cap * sizeof(aj_string));
		}
		items[len++] = aj_str_from(e->d_name, strlen(e->d_name));
	}
	closedir(d);
	if (len > 1) qsort(items, len, sizeof(aj_string), aj_name_cmp);
	out->items = items;
	out->len = len;
	out->cap = cap;
	return 0;
}

/* mkdir, taking an existing directory as success. */
int aj_rt_mkdir(aj_string path) {
	char *c = aj_cstr(path);
	int r = mkdir(c, 0777);
	int e = r != 0 ? errno : 0;
	if (e == EEXIST) {
		struct stat st;
		if (stat(c, &st) == 0 && S_ISDIR(st.st_mode)) e = 0;
	}
	free(c);
	return e;
}

int aj_rt_chmod(aj_string path, aj_int mode) {
	char *c = aj_cstr(path);
	int rc = chmod(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return rc == 0 ? 0 : e;
}

/* Sets the modification time and leaves the access time alone. A final
 * symbolic link is not followed: it is the link's own time that is set,
 * which is what restoring a tree needs. */
int aj_rt_set_modified(aj_string path, aj_int ns) {
	char *c = aj_cstr(path);
	/* Floor division, so that a time before the epoch keeps a
	 * nanosecond part in range. */
	aj_int sec = ns / 1000000000LL, nsec = ns % 1000000000LL;
	if (nsec < 0) {
		sec--;
		nsec += 1000000000LL;
	}
	int rc, e;
#if defined(UTIME_OMIT) && defined(AT_SYMLINK_NOFOLLOW)
	struct timespec ts[2];
	ts[0].tv_sec = 0;
	ts[0].tv_nsec = UTIME_OMIT;
	ts[1].tv_sec = (time_t)sec;
	ts[1].tv_nsec = (long)nsec;
	rc = utimensat(AT_FDCWD, c, ts, AT_SYMLINK_NOFOLLOW);
	e = errno;
#else
	/* No utimensat: the access time has to be read back to be kept, and
	 * the times have microseconds. */
	struct stat st;
	struct timeval tv[2];
	rc = lstat(c, &st);
	e = errno;
	if (rc == 0) {
		tv[0].tv_sec = st.st_atime;
		tv[0].tv_usec = 0;
		tv[1].tv_sec = (time_t)sec;
		tv[1].tv_usec = (suseconds_t)(nsec / 1000);
		rc = lutimes(c, tv);
		e = errno;
	}
#endif
	free(c);
	return rc == 0 ? 0 : e;
}

int aj_rt_symlink(aj_string target, aj_string link) {
	char *a = aj_cstr(target), *b = aj_cstr(link);
	int r = symlink(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

/* The target of a symbolic link. readlink(2) truncates without saying
 * so, so the buffer grows until the answer is shorter than it; a target
 * is a path, and anything past a megabyte is refused as too long. */
int aj_rt_read_link(aj_string path, aj_string *out) {
	char *c = aj_cstr(path);
	size_t cap = 256;
	for (;;) {
		char *buf = malloc(cap);
		if (buf == NULL) {
			free(c);
			return ENOMEM;
		}
		ssize_t n = readlink(c, buf, cap);
		if (n < 0) {
			int e = errno;
			free(buf);
			free(c);
			return e;
		}
		if ((size_t)n < cap) {
			*out = aj_str_from(buf, (aj_size)n);
			free(buf);
			free(c);
			return 0;
		}
		free(buf);
		if (cap >= (1u << 20)) {
			free(c);
			return ENAMETOOLONG;
		}
		cap *= 2;
	}
}

int aj_rt_link(aj_string from, aj_string to) {
	char *a = aj_cstr(from), *b = aj_cstr(to);
	int r = link(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int aj_rt_truncate(aj_string path, aj_size size) {
	if (size > (aj_size)INT64_MAX) return EFBIG;
	char *c = aj_cstr(path);
	int r = truncate(c, (off_t)size);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int aj_rt_rmdir(aj_string path) {
	char *c = aj_cstr(path);
	int r = rmdir(c);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int aj_rt_rename(aj_string from, aj_string to) {
	char *a = aj_cstr(from), *b = aj_cstr(to);
	int r = rename(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int aj_rt_chdir(aj_string path) {
	char *c = aj_cstr(path);
	int r = chdir(c);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

/* ------------------------------------------------------------------ */
/* os: positioned I/O, metadata, locks, directories.                   */
/*                                                                     */
/* Every function from here to the end of this block is a thin wrapper */
/* over POSIX calls (open, lseek, pread, pwrite, ftruncate, fsync,     */
/* fdatasync, flock, fstat, stat, lstat, fstatat, chown, lchown,       */
/* mkfifo, mkdir, opendir, readdir, dirfd, closedir) and nothing else  */
/* in the runtime depends on them: the block moves as one piece when   */
/* the OS-dependent code is split out. Like read and write on a        */
/* regular file, each call runs on the worker thread of the task that  */
/* makes it and blocks that thread for as long as the system takes: a  */
/* regular file is never polled. None of them waits for another        */
/* process: aj_rt_flock only tries.                                    */

#include <sys/file.h>

static aj_int aj_ts_ns(time_t sec, long nsec) {
	return (aj_int)sec * 1000000000LL + (aj_int)nsec;
}

int aj_rt_stat_full(aj_string path, int fd, bool follow, aj_stat_info *out) {
	struct stat st;
	int r, e;
	if (fd >= 0) {
		r = fstat(fd, &st);
		e = errno;
	} else {
		char *c = aj_cstr(path);
		r = follow ? stat(c, &st) : lstat(c, &st);
		e = errno;
		free(c);
	}
	if (r != 0) return e;
	out->size = (aj_size)st.st_size;
	out->is_dir = S_ISDIR(st.st_mode);
	out->is_file = S_ISREG(st.st_mode);
	out->is_link = S_ISLNK(st.st_mode);
#if defined(__APPLE__)
	out->modified = aj_ts_ns(st.st_mtimespec.tv_sec, st.st_mtimespec.tv_nsec);
	out->accessed = aj_ts_ns(st.st_atimespec.tv_sec, st.st_atimespec.tv_nsec);
	out->changed = aj_ts_ns(st.st_ctimespec.tv_sec, st.st_ctimespec.tv_nsec);
#else
	out->modified = aj_ts_ns(st.st_mtim.tv_sec, st.st_mtim.tv_nsec);
	out->accessed = aj_ts_ns(st.st_atim.tv_sec, st.st_atim.tv_nsec);
	out->changed = aj_ts_ns(st.st_ctim.tv_sec, st.st_ctim.tv_nsec);
#endif
	out->mode = (aj_int)(st.st_mode & 07777);
	out->uid = (aj_int)st.st_uid;
	out->gid = (aj_int)st.st_gid;
	out->nlink = (aj_int)st.st_nlink;
	out->block_size = (aj_int)st.st_blksize;
	out->inode = (aj_u64)st.st_ino;
	out->device = (aj_u64)st.st_dev;
	out->allocated = (aj_size)st.st_blocks * 512;
	return 0;
}

int aj_rt_open_with(aj_string path, bool rd, bool wr, bool append, bool create, bool create_new, bool trunc, aj_int mode, int *fd_out) {
	if (append) wr = true;
	/* Nothing to do with the file, or a change asked of one opened
	 * only for reading: refused here, where the system would either
	 * refuse or quietly truncate. */
	if ((!rd && !wr) || ((create || create_new || trunc) && !wr)) return EINVAL;
	int flags = O_CLOEXEC | (rd && wr ? O_RDWR : wr ? O_WRONLY : O_RDONLY);
	if (append) flags |= O_APPEND;
	if (create_new) flags |= O_CREAT | O_EXCL;
	else if (create) flags |= O_CREAT;
	if (trunc) flags |= O_TRUNC;
	char *c = aj_cstr(path);
	int fd = open(c, flags, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int aj_rt_seek(int fd, aj_int offset, int whence, aj_u64 *pos) {
	off_t r = lseek(fd, (off_t)offset, whence == 0 ? SEEK_SET : whence == 1 ? SEEK_CUR : SEEK_END);
	if (r < 0) return errno;
	*pos = (aj_u64)r;
	return 0;
}

/* Up to max bytes at offset, without moving the file's position. The
 * read is repeated until max bytes are there or the file ends, so a
 * short result always means the end. What is asked of a regular file
 * beyond its length is not allocated: a caller may ask for "the rest"
 * with a large max. */
int aj_rt_pread(int fd, aj_size max, aj_u64 offset, aj_string *out) {
	if (offset > (aj_u64)INT64_MAX) return EINVAL;
	struct stat st;
	if (max != 0 && fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) {
		aj_u64 size = (aj_u64)st.st_size;
		if (offset >= size) max = 0;
		else if (max > size - offset) max = (aj_size)(size - offset);
	}
	if (max == 0) {
		*out = aj_str_from("", 0);
		return 0;
	}
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + max + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	aj_size len = 0;
	while (len < max) {
		uint32_t call = aj_block_begin();
		ssize_t n = pread(fd, b->data + len, max - len, (off_t)(offset + len));
		int e = n < 0 ? errno : 0;
		aj_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (aj_size)n;
	}
	if (len < max) {
		aj_strbuf *t = realloc(b, sizeof(aj_strbuf) + len + 1);
		if (t != NULL) b = t;
	}
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (aj_string){b, 0, len};
	return 0;
}

int aj_rt_pwrite(int fd, aj_string data, aj_u64 offset) {
	if (offset > (aj_u64)INT64_MAX || data.len > (aj_u64)INT64_MAX - offset) return EFBIG;
	const char *p = aj_str_data(data);
	aj_size done = 0;
	while (done < data.len) {
		uint32_t call = aj_block_begin();
		ssize_t n = pwrite(fd, p + done, data.len - done, (off_t)(offset + done));
		int e = n < 0 ? errno : 0;
		aj_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			return e;
		}
		done += (aj_size)n;
	}
	return 0;
}

int aj_rt_ftruncate(int fd, aj_u64 len) {
	if (len > (aj_u64)INT64_MAX) return EFBIG;
	for (;;) {
		if (ftruncate(fd, (off_t)len) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

int aj_rt_fsync(int fd, bool data_only) {
	for (;;) {
		uint32_t call = aj_block_begin();
#if defined(__linux__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__OpenBSD__)
		int r = data_only ? fdatasync(fd) : fsync(fd);
#else
		int r = fsync(fd);
#endif
		int e = r == 0 ? 0 : errno;
		aj_block_end(call);
		if (r == 0) return 0;
		if (e != EINTR) return e;
	}
}

int aj_rt_flock(int fd, int op, bool *got) {
	int how = op == 0 ? LOCK_UN : (op == 1 ? LOCK_SH : LOCK_EX) | LOCK_NB;
	for (;;) {
		if (flock(fd, how) == 0) {
			*got = true;
			return 0;
		}
		if (errno == EINTR) continue;
		if (errno == EWOULDBLOCK) {
			*got = false;
			return 0;
		}
		return errno;
	}
}

int aj_rt_chown(aj_string path, aj_int uid, aj_int gid, bool follow) {
	char *c = aj_cstr(path);
	uid_t u = uid < 0 ? (uid_t)-1 : (uid_t)uid;
	gid_t g = gid < 0 ? (gid_t)-1 : (gid_t)gid;
	int r = follow ? chown(c, u, g) : lchown(c, u, g);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int aj_rt_mkfifo(aj_string path, aj_int mode) {
	char *c = aj_cstr(path);
	int r = mkfifo(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int aj_rt_mkdir_new(aj_string path, aj_int mode) {
	char *c = aj_cstr(path);
	int r = mkdir(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

typedef struct aj_dirent {
	aj_string name;
	uint8_t kind;
} aj_dirent;

static int aj_dirent_cmp(const void *a, const void *b) {
	return aj_name_cmp(&((const aj_dirent *)a)->name, &((const aj_dirent *)b)->name);
}

/* The kind of a file from the type bits of its mode, in the order of
 * os.EntryKind: file, directory, link, fifo, socket, character device,
 * block device, unknown. */
static uint8_t aj_mode_kind(mode_t m) {
	if (S_ISREG(m)) return 0;
	if (S_ISDIR(m)) return 1;
	if (S_ISLNK(m)) return 2;
	if (S_ISFIFO(m)) return 3;
	if (S_ISSOCK(m)) return 4;
	if (S_ISCHR(m)) return 5;
	if (S_ISBLK(m)) return 6;
	return 7;
}

/* The entries of a directory without . and .., sorted by name, each
 * with its kind as the directory records it (d_type), so that listing
 * costs no stat per entry. A file system that records none is asked
 * with fstatat for the entries it left unknown, links not followed. */
int aj_rt_read_dir(aj_string path, aj_list_raw *names, aj_list_raw *kinds) {
	char *c = aj_cstr(path);
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	aj_dirent *items = NULL;
	aj_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (aj_size i = 0; i < len; i++) aj_str_drop(items[i].name);
				free(items);
				closedir(d);
				return err;
			}
			break;
		}
		if (e->d_name[0] == '.' && (e->d_name[1] == 0 || (e->d_name[1] == '.' && e->d_name[2] == 0))) continue;
		uint8_t kind = 7;
#if defined(DT_UNKNOWN)
		switch (e->d_type) {
		case DT_REG: kind = 0; break;
		case DT_DIR: kind = 1; break;
		case DT_LNK: kind = 2; break;
		case DT_FIFO: kind = 3; break;
		case DT_SOCK: kind = 4; break;
		case DT_CHR: kind = 5; break;
		case DT_BLK: kind = 6; break;
		default: break;
		}
#endif
		if (kind == 7) {
			struct stat st;
			if (fstatat(dirfd(d), e->d_name, &st, AT_SYMLINK_NOFOLLOW) == 0) kind = aj_mode_kind(st.st_mode);
		}
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = realloc(items, cap * sizeof(aj_dirent));
			if (items == NULL) aj_panic_cstr("out of memory");
		}
		items[len].name = aj_str_from(e->d_name, strlen(e->d_name));
		items[len].kind = kind;
		len++;
	}
	closedir(d);
	if (len == 0) {
		free(items);
		*names = (aj_list_raw){NULL, 0, 0};
		*kinds = (aj_list_raw){NULL, 0, 0};
		return 0;
	}
	if (len > 1) qsort(items, len, sizeof(aj_dirent), aj_dirent_cmp);
	aj_string *ns = malloc(len * sizeof(aj_string));
	uint8_t *ks = malloc(len);
	if (ns == NULL || ks == NULL) aj_panic_cstr("out of memory");
	for (aj_size i = 0; i < len; i++) {
		ns[i] = items[i].name;
		ks[i] = items[i].kind;
	}
	free(items);
	*names = (aj_list_raw){ns, len, len};
	*kinds = (aj_list_raw){ks, len, len};
	return 0;
}

/* Makes the names in a directory durable: what rename, create and
 * remove changed in it reaches the disk. A file system that cannot
 * sync a directory says EINVAL, which is success here: there is
 * nothing more it could be asked. */
int aj_rt_sync_dir(aj_string path) {
	char *c = aj_cstr(path);
#if defined(O_DIRECTORY)
	int fd = open(c, O_RDONLY | O_DIRECTORY | O_CLOEXEC);
#else
	int fd = open(c, O_RDONLY | O_CLOEXEC);
#endif
	int e = errno;
	free(c);
	if (fd < 0) return e;
	e = 0;
	while (fsync(fd) != 0) {
		if (errno == EINTR) continue;
		if (errno != EINVAL) e = errno;
		break;
	}
	close(fd);
	return e;
}

/* End of the os block. */
/* ------------------------------------------------------------------ */

aj_string aj_rt_cwd(void) {
	char buf[4096];
	if (getcwd(buf, sizeof buf) == NULL) return aj_str_from("", 0);
	return aj_str_from(buf, strlen(buf));
}

#if defined(__linux__)
#include <sys/random.h>
#endif
static void aj_random_fill(unsigned char *buf, size_t n);

/* Random bits from the operating system, or no return (aj_random_fill):
 * the keys of the tables' hashes and random.entropy(). */
aj_u64 aj_rt_entropy(void) {
	aj_u64 v = 0;
	aj_random_fill((unsigned char *)&v, sizeof v);
	return v;
}

/* splitmix64, which seeds the generator from one word. */
aj_u64 aj_rt_splitmix(aj_u64 *state) {
	aj_u64 z = (*state += 0x9e3779b97f4a7c15ULL);
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
	z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
	return z ^ (z >> 31);
}

/* Cryptographic randomness for std/rand: n bytes from the operating
 * system's generator, or no return. A program that asked for key
 * material must never be handed anything weaker, so a source that
 * fails ends the program with the reason; there is no fallback to the
 * clock or to a seeded generator. */
__attribute__((noreturn)) static void aj_random_failed(const char *what, int err) {
	char msg[400];
	snprintf(msg, sizeof msg, "rand: the operating system gave no random bytes: %s: %s%s", what, strerror(err),
		aj_random_seeding ? " (they were for the keys of the tables' hashes; ALJUNA_HASH_SEED set to a number runs the program with fixed keys instead)" : "");
	aj_panic_cstr(msg);
}

#if defined(__linux__)
/* /dev/urandom, for a kernel older than getrandom(2). */
static void aj_random_urandom(unsigned char *buf, size_t n) {
	int fd;
	do {
		fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
	} while (fd < 0 && errno == EINTR);
	if (fd < 0) aj_random_failed("open /dev/urandom", errno);
	size_t done = 0;
	while (done < n) {
		ssize_t r = read(fd, buf + done, n - done);
		if (r > 0) { done += (size_t)r; continue; }
		if (r < 0 && errno == EINTR) continue;
		/* End of file on a random device is as much a failure as an error. */
		int err = r < 0 ? errno : EIO;
		close(fd);
		aj_random_failed("read /dev/urandom", err);
	}
	close(fd);
}
#endif

static void aj_random_fill(unsigned char *buf, size_t n) {
#if defined(__linux__)
	size_t done = 0;
	while (done < n) {
		/* No flags: block until the pool is initialised, once per boot,
		 * then never. One call yields at most 32 MiB less a byte. */
		ssize_t r = getrandom(buf + done, n - done, 0);
		if (r > 0) { done += (size_t)r; continue; }
		if (r < 0 && errno == EINTR) continue;
		if (r < 0 && errno == ENOSYS) { aj_random_urandom(buf + done, n - done); return; }
		aj_random_failed("getrandom", r < 0 ? errno : EIO);
	}
#elif defined(__APPLE__) || defined(__OpenBSD__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__DragonFly__)
	/* Cannot fail, and is seeded from the kernel on every one of them. */
	arc4random_buf(buf, n);
#elif defined(AJ_OS_RANDOM)
	aj_os_random(buf, n);
#else
#error "aljunalang runtime: no cryptographic random source for this system (getrandom on Linux, arc4random_buf on macOS and the BSDs)"
#endif
}

/* On Linux every call of getrandom is a system call, a third of a
 * microsecond for eight bytes, so small requests are served from a
 * page of the kernel's bytes kept per thread. A byte handed out is
 * zeroed in the page, so what a program drew cannot be read back out of
 * its memory later; the page is kept out of core dumps; and the kernel
 * zeroes it in a child of fork (MADV_WIPEONFORK, Linux 4.14), where
 * its count of bytes then reads none, so parent and child never draw
 * the same bytes, however the child was made. A kernel that will not
 * promise that gets no page: each call asks it, as before. The other
 * systems' arc4random_buf does all of this itself. */
#if defined(__linux__) && defined(MADV_WIPEONFORK)
#define AJ_RANDOM_POOL 1
#define AJ_RANDOM_SMALL 64 /* requests above this go to the kernel */

typedef struct aj_random_pool {
	size_t have; /* bytes left, the last ones of data; 0 after a fork */
	unsigned char data[1024];
} aj_random_pool;

static __thread aj_random_pool *aj_random_tls;
static __thread bool aj_random_tls_off;
static pthread_key_t aj_random_key;
static pthread_once_t aj_random_once = PTHREAD_ONCE_INIT;

static void aj_random_pool_free(void *p) {
	aj_rt_wipe(p, sizeof(aj_random_pool));
	munmap(p, 4096);
}

static void aj_random_key_make(void) {
	/* Without the key a thread's page would outlive it: no pages. */
	if (pthread_key_create(&aj_random_key, aj_random_pool_free) != 0) aj_random_key = (pthread_key_t)-1;
}

static aj_random_pool *aj_random_pool_get(void) {
	if (aj_random_tls != NULL) return aj_random_tls;
	if (aj_random_tls_off) return NULL;
	aj_random_tls_off = true;
	pthread_once(&aj_random_once, aj_random_key_make);
	if (aj_random_key == (pthread_key_t)-1) return NULL;
	void *p = mmap(NULL, 4096, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (p == MAP_FAILED) return NULL;
	if (madvise(p, 4096, MADV_WIPEONFORK) != 0 || pthread_setspecific(aj_random_key, p) != 0) {
		munmap(p, 4096);
		return NULL;
	}
#if defined(MADV_DONTDUMP)
	madvise(p, 4096, MADV_DONTDUMP);
#endif
	aj_random_tls_off = false;
	aj_random_tls = p;
	return p;
}
#endif

aj_string aj_rt_random_bytes(aj_size n) {
	aj_strbuf *b = aj_strbuf_alloc(n);
#if defined(AJ_RANDOM_POOL)
	_Static_assert(sizeof(aj_random_pool) <= 4096, "the pool is one page");
	aj_random_pool *p = n <= AJ_RANDOM_SMALL ? aj_random_pool_get() : NULL;
	if (p != NULL) {
		if (p->have < n) {
			aj_random_fill(p->data, sizeof p->data);
			p->have = sizeof p->data;
		}
		p->have -= n;
		memcpy(b->data, p->data + p->have, n);
		aj_rt_wipe(p->data + p->have, n);
		return (aj_string){b, 0, n};
	}
#endif
	aj_random_fill((unsigned char *)b->data, n);
	return (aj_string){b, 0, n};
}

/* Zeros n bytes at p in a way no optimiser may drop, even when nothing
 * reads them afterwards: what subtle.wipe is. explicit_bzero where the
 * C library has it; elsewhere memset through a volatile pointer, which
 * the compiler must load and call because it cannot know its value. */
#if !((defined(__GLIBC__) && (__GLIBC__ > 2 || (__GLIBC__ == 2 && __GLIBC_MINOR__ >= 25))) || defined(__OpenBSD__) || defined(__FreeBSD__))
static void *(*const volatile aj_wipe_memset)(void *, int, size_t) = memset;
#endif

void aj_rt_wipe(void *p, aj_size n) {
	if (p == NULL || n == 0) return;
#if (defined(__GLIBC__) && (__GLIBC__ > 2 || (__GLIBC__ == 2 && __GLIBC_MINOR__ >= 25))) || defined(__OpenBSD__) || defined(__FreeBSD__)
	explicit_bzero(p, n);
#else
	aj_wipe_memset(p, 0, n);
#endif
}

/* ------------------------------------------------------------------ */
/* sync                                                                */

/* A Mutex is Go's sync.Mutex, and for Go's reasons. A lock that is
 * handed to the first waiter stays held, by a task that is not running,
 * for a trip through the scheduler; every task that wants it meanwhile
 * queues behind, and four tasks on four threads get less done than one.
 * So an unlock frees the lock and wakes one waiter, which takes the lock
 * if no task that was already running took it first (barging), and a
 * task that finds the lock held spins for a moment before it parks,
 * since most locks are held for nanoseconds.
 *
 * Barging can keep a waiter waiting for ever. One that has waited
 * AJ_MUTEX_STARVE_NS turns the lock to starving: an unlock then hands
 * the lock to the first waiter and lets it run, new arrivals queue
 * behind without trying, and the lock goes back to normal with the
 * last waiter or one that waited less.
 *
 * state is the lock bit, a bit for a waiter that has been woken and
 * not yet parked again or taken the lock (while it is set an unlock
 * wakes nobody else), the starving bit, and the number of waiters
 * from AJ_MU_SHIFT up. A waiter counts itself in state before it
 * parks, and an unlock that takes one off the count owes one wake-up:
 * sema keeps those sent before their waiter reached the queue. */
enum { AJ_MU_LOCKED = 1, AJ_MU_WOKEN = 2, AJ_MU_STARVING = 4, AJ_MU_SHIFT = 3 };
#define AJ_MUTEX_STARVE_NS 1000000
#define AJ_MUTEX_SPINS 4

void aj_mutex_init(aj_mutex *m) {
	pthread_mutex_init(&m->mu, NULL);
	m->state = 0;
	m->sema = 0;
	m->head = m->tail = NULL;
}

static inline bool aj_mu_cas(aj_mutex *m, int32_t *old, int32_t new) {
	return __atomic_compare_exchange_n(&m->state, old, new, false, __ATOMIC_ACQ_REL, __ATOMIC_RELAXED);
}

/* Parks until an unlock sends a wake-up, or takes one sent already. A
 * waiter that waited before goes to the front. */
static void aj_mutex_sleep(aj_mutex *m, bool first) {
	pthread_mutex_lock(&m->mu);
	if (m->sema > 0) {
		m->sema--;
		pthread_mutex_unlock(&m->mu);
		return;
	}
	aj_waiter w = { aj_current(), NULL, NULL, 0, false, NULL };
	if (first) {
		w.next = m->head;
		m->head = &w;
		if (m->tail == NULL) m->tail = &w;
	} else {
		aj_wq_push(&m->head, &m->tail, &w);
	}
	pthread_mutex_t *mu = &m->mu;
	aj_park(AJ_WAIT_MUTEX, m, &mu, 1);
}

/* Sends one wake-up. The woken task is readied like any other: it runs
 * when the unlocking task parks, or on a worker with nothing to do if
 * that takes long (aj_steal_next). With handoff the lock is the waiter's
 * already (starving), and the unlocking task steps aside for it. */
static void aj_mutex_wake(aj_mutex *m, bool handoff) {
	pthread_mutex_lock(&m->mu);
	aj_waiter *x = m->head;
	aj_task *t = NULL;
	if (x == NULL) {
		m->sema++;
	} else {
		m->head = x->next;
		if (m->head == NULL) m->tail = NULL;
		t = x->task;
	}
	pthread_mutex_unlock(&m->mu);
	if (t == NULL) return;
	aj_worker *w = aj_cur_worker;
	aj_task *self = w == NULL ? NULL : w->current;
	aj_ready(t);
	if (handoff && self != NULL && self->callback == 0 && self->foreign == 0) aj_yield();
}

static void aj_mutex_lock_slow(aj_mutex *m) {
	int64_t wait_start = 0;
	bool starving = false, awoke = false;
	int iter = 0;
	int32_t old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
	for (;;) {
		/* Held and not starving: worth a short spin while another
		 * thread can be the holder. */
		if ((old & (AJ_MU_LOCKED | AJ_MU_STARVING)) == AJ_MU_LOCKED && iter < AJ_MUTEX_SPINS && aj_sched.nworkers > 1) {
			/* A spinner says so, and the unlock wakes no waiter to
			 * race it. */
			if (!awoke && (old & AJ_MU_WOKEN) == 0 && (old >> AJ_MU_SHIFT) != 0) {
				int32_t seen = old;
				if (aj_mu_cas(m, &seen, old | AJ_MU_WOKEN)) awoke = true;
			}
			for (int i = 0; i < 30; i++) aj_cpu_relax();
			iter++;
			old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
			continue;
		}
		int32_t new = old;
		/* A starving lock is not taken: it is handed over. */
		if ((old & AJ_MU_STARVING) == 0) new |= AJ_MU_LOCKED;
		if ((old & (AJ_MU_LOCKED | AJ_MU_STARVING)) != 0) new += 1 << AJ_MU_SHIFT;
		if (starving && (old & AJ_MU_LOCKED) != 0) new |= AJ_MU_STARVING;
		if (awoke) new &= ~AJ_MU_WOKEN;
		if (!aj_mu_cas(m, &old, new)) continue; /* old is what was there */
		if ((old & (AJ_MU_LOCKED | AJ_MU_STARVING)) == 0) return; /* taken */
		bool first = wait_start != 0;
		if (wait_start == 0) wait_start = aj_now_ns();
		aj_mutex_sleep(m, first);
		starving = starving || aj_now_ns() - wait_start > AJ_MUTEX_STARVE_NS;
		old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
		if ((old & AJ_MU_STARVING) != 0) {
			/* Handed over: the lock bit is this task's to set, and its
			 * place among the waiters to give up. Starving ends with
			 * the last waiter, or with one that did not wait long. */
			int32_t delta = AJ_MU_LOCKED - (1 << AJ_MU_SHIFT);
			if (!starving || (old >> AJ_MU_SHIFT) == 1) delta -= AJ_MU_STARVING;
			__atomic_add_fetch(&m->state, delta, __ATOMIC_ACQ_REL);
			return;
		}
		awoke = true;
		iter = 0;
	}
}

void aj_mutex_lock(aj_mutex *m) {
	int32_t free = 0;
	if (aj_mu_cas(m, &free, AJ_MU_LOCKED)) return;
	aj_mutex_lock_slow(m);
}

void aj_mutex_unlock(aj_mutex *m) {
	int32_t new = __atomic_sub_fetch(&m->state, AJ_MU_LOCKED, __ATOMIC_ACQ_REL);
	if (new == 0) return;
	if ((new & AJ_MU_STARVING) != 0) {
		aj_mutex_wake(m, true);
		return;
	}
	int32_t old = new;
	for (;;) {
		/* Nobody to wake, or somebody is awake already: a task that
		 * took the lock, a waiter on its way, a spinner. */
		if ((old >> AJ_MU_SHIFT) == 0 || (old & (AJ_MU_LOCKED | AJ_MU_WOKEN | AJ_MU_STARVING)) != 0) return;
		if (aj_mu_cas(m, &old, (old - (1 << AJ_MU_SHIFT)) | AJ_MU_WOKEN)) {
			aj_mutex_wake(m, false);
			return;
		}
	}
}

void aj_mutex_destroy(aj_mutex *m) {
	pthread_mutex_destroy(&m->mu);
}

aj_wg *aj_wg_new(void) {
	aj_wg *w = malloc(sizeof *w);
	aj_hdr_init(&w->hdr);
	pthread_mutex_init(&w->mu, NULL);
	w->count = 0;
	w->head = w->tail = NULL;
	return w;
}

void aj_wg_add(aj_wg *w, aj_int n) {
	pthread_mutex_lock(&w->mu);
	w->count += n;
	if (w->count < 0) {
		pthread_mutex_unlock(&w->mu);
		aj_panic_cstr("wait group count went negative");
	}
	if (w->count == 0) {
		aj_waiter *x;
		while ((x = aj_wq_claim(&w->head, &w->tail)) != NULL) aj_ready(x->task);
	}
	pthread_mutex_unlock(&w->mu);
}

void aj_wg_wait(aj_wg *w) {
	pthread_mutex_lock(&w->mu);
	if (w->count == 0) {
		pthread_mutex_unlock(&w->mu);
		return;
	}
	aj_waiter x = { aj_current(), NULL, NULL, 0, false, NULL };
	aj_wq_push(&w->head, &w->tail, &x);
	pthread_mutex_t *mu = &w->mu;
	aj_park(AJ_WAIT_WG, w, &mu, 1);
}

void aj_wg_free(aj_wg *w) {
	pthread_mutex_destroy(&w->mu);
	free(w);
}

/* ------------------------------------------------------------------ */
/* Processes and signals                                               */

/* aj_rt_spawn, aj_rt_wait, aj_rt_kill and aj_rt_signal_notify are the
 * system's (aj_os.h). */

/* ================================================================== */
/* BEGIN pty and terminal (std/pty, std/term)                          */
/*                                                                     */
/* Self-contained: nothing above or below calls into this block, and   */
/* it calls nothing of the runtime but aj_cstr, aj_str_from,           */
/* aj_str_data, aj_cloexec, aj_set_nonblock and aj_child_env. The libc */
/* calls it makes: posix_openpt, grantpt, unlockpt, ptsname_r (ptsname */
/* off Linux), open, close, read, write, pipe, fcntl, ioctl with       */
/* TIOCGWINSZ, TIOCSWINSZ and TIOCSCTTY, fork, setsid, dup2, chdir,    */
/* execvp, _exit, waitpid, isatty, tcgetattr, tcsetattr, cfmakeraw.    */
/* A system without pseudo-terminals answers ENOSYS to all of it.      */
/* ================================================================== */

#if defined(_WIN32)

int aj_rt_pty_open(int *master_fd) { (void)master_fd; return ENOSYS; }
int aj_rt_pty_name(int master_fd, aj_string *name) { (void)master_fd; (void)name; return ENOSYS; }
int aj_rt_pty_spawn(aj_string slave, aj_string cmd, aj_list_raw *args, aj_string dir, aj_list_raw *env, int rows, int cols, int *pid) {
	(void)slave; (void)cmd; (void)args; (void)dir; (void)env; (void)rows; (void)cols; (void)pid;
	return ENOSYS;
}
/* The aj_rt_term_ functions are the console's, with the rest of the
 * Windows half (aj_os_windows.c). */

#else

#include <termios.h>
#include <sys/ioctl.h>
#include <sys/wait.h>

/* A new pseudo-terminal: the master end, unlocked, non-blocking so
 * that reads and writes park in the poller, and not inherited. */
int aj_rt_pty_open(int *master_fd) {
	int fd = posix_openpt(O_RDWR | O_NOCTTY);
	if (fd < 0) return errno;
	if (grantpt(fd) != 0 || unlockpt(fd) != 0) {
		int e = errno;
		close(fd);
		return e;
	}
	aj_cloexec(fd);
	aj_set_nonblock(fd);
#if defined(__APPLE__)
	/* On macOS the terminal behind a master is made when its slave is
	 * first opened: until then the master is asked for a size, or told
	 * one, in vain (ENOTTY). It is opened once here and let go. */
	const char *slave = ptsname(fd);
	int s = slave == NULL ? -1 : open(slave, O_RDWR | O_NOCTTY | O_CLOEXEC);
	if (s >= 0) close(s);
#endif
	*master_fd = fd;
	return 0;
}

/* The path of the slave end. */
int aj_rt_pty_name(int master_fd, aj_string *name) {
	char buf[128];
#if defined(__linux__)
	int e = ptsname_r(master_fd, buf, sizeof buf);
	if (e != 0) return e > 0 ? e : errno;
#else
	/* ptsname answers from one static buffer: one caller at a time. */
	static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
	pthread_mutex_lock(&mu);
	const char *p = ptsname(master_fd);
	int e = p == NULL ? errno : 0;
	if (p != NULL && strlen(p) >= sizeof buf) e = ERANGE;
	if (e == 0) strcpy(buf, p);
	pthread_mutex_unlock(&mu);
	if (e != 0) return e;
#endif
	*name = aj_str_from(buf, strlen(buf));
	return 0;
}

/* Starts cmd, found on PATH, in a session of its own whose
 * controlling terminal is the slave end, which is also its three
 * standard streams. The child is forked, not spawned: becoming the
 * session leader and taking the terminal are steps no spawn attribute
 * has everywhere. Between fork and exec it makes system calls only.
 * A pipe that closes on exec brings back the errno of a step that
 * failed, so that a command that cannot run is an error here and not
 * a child that exits 127. */
int aj_rt_pty_spawn(aj_string slave, aj_string cmd, aj_list_raw *args, aj_string dir, aj_list_raw *env, int rows, int cols, int *pid) {
	aj_string *items = args->items;
	char **argv = calloc(args->len + 2, sizeof(char *));
	if (argv == NULL) return ENOMEM;
	argv[0] = aj_cstr(cmd);
	for (aj_size i = 0; i < args->len; i++) argv[i + 1] = aj_cstr(items[i]);
	char **envp = env->len > 0 ? aj_child_env(env) : environ;
	char *cdir = dir.len > 0 ? aj_cstr(dir) : NULL;
	char *cslave = aj_cstr(slave);
	struct winsize ws;
	memset(&ws, 0, sizeof ws);
	ws.ws_row = (unsigned short)rows;
	ws.ws_col = (unsigned short)cols;
	int report[2] = {-1, -1};
	int e = 0;
	pid_t child = -1;
	if (pipe(report) != 0) e = errno;
	if (e == 0) {
		aj_cloexec(report[0]);
		aj_cloexec(report[1]);
		child = fork();
		if (child < 0) e = errno;
	}
	if (e == 0 && child == 0) {
		int failed = 0;
		if (setsid() < 0) failed = errno;
		int tty = -1;
		if (failed == 0 && (tty = open(cslave, O_RDWR)) < 0) failed = errno;
#if defined(TIOCSCTTY)
		/* Linux gave the session its terminal at the open; the BSDs
		 * and macOS want to be asked. */
		if (failed == 0 && ioctl(tty, TIOCSCTTY, 0) != 0 && errno != EPERM) failed = errno;
#endif
		if (failed == 0 && rows > 0 && cols > 0 && ioctl(tty, TIOCSWINSZ, &ws) != 0) failed = errno;
		if (failed == 0 && (dup2(tty, 0) < 0 || dup2(tty, 1) < 0 || dup2(tty, 2) < 0)) failed = errno;
		if (failed == 0 && tty > 2) close(tty);
		if (failed == 0 && cdir != NULL && chdir(cdir) != 0) failed = errno;
		if (failed == 0) {
			environ = envp;
			execvp(argv[0], argv);
			failed = errno;
		}
		ssize_t r = write(report[1], &failed, sizeof failed);
		(void)r;
		_exit(127);
	}
	if (report[1] >= 0) close(report[1]);
	if (e == 0) {
		/* Empty when the exec went through and closed the other end. */
		int failed = 0;
		ssize_t n;
		do {
			n = read(report[0], &failed, sizeof failed);
		} while (n < 0 && errno == EINTR);
		if (n == (ssize_t)sizeof failed && failed != 0) {
			int st;
			while (waitpid(child, &st, 0) < 0 && errno == EINTR) { }
			e = failed;
		}
	}
	if (report[0] >= 0) close(report[0]);
	for (aj_size i = 0; i < args->len + 1; i++) free(argv[i]);
	free(argv);
	free(cdir);
	free(cslave);
	if (envp != environ) {
		for (char **q = envp; *q != NULL; q++) free(*q);
		free(envp);
	}
	if (e == 0) *pid = (int)child;
	return e;
}

int aj_rt_term_get_size(int fd, int *rows, int *cols) {
	struct winsize ws;
	if (ioctl(fd, TIOCGWINSZ, &ws) != 0) return errno;
	*rows = ws.ws_row;
	*cols = ws.ws_col;
	return 0;
}

/* The kernel sends SIGWINCH to the terminal's foreground processes
 * when the size changes. */
int aj_rt_term_set_size(int fd, int rows, int cols) {
	struct winsize ws;
	memset(&ws, 0, sizeof ws);
	if (rows < 0 || rows > 0xFFFF || cols < 0 || cols > 0xFFFF) return EINVAL;
	ws.ws_row = (unsigned short)rows;
	ws.ws_col = (unsigned short)cols;
	return ioctl(fd, TIOCSWINSZ, &ws) == 0 ? 0 : errno;
}

int aj_rt_term_isatty(int fd) {
	return isatty(fd) == 1;
}

/* The terminal's settings, as the bytes of a struct termios: opaque
 * to the program, which only hands them back to aj_rt_term_set. */
int aj_rt_term_get(int fd, aj_string *saved) {
	struct termios t;
	/* The padding too: two readings of the same settings are the same
	 * bytes. */
	memset(&t, 0, sizeof t);
	if (tcgetattr(fd, &t) != 0) return errno;
#if defined(PENDIN) && !defined(__linux__)
	/* Not a setting: the BSD terminal driver raises it by itself when
	 * the modes change with input waiting, to say that the input is to
	 * be looked at again, and clears it when it has. Saved, it would
	 * make two readings of the same settings differ, and restored, ask
	 * for a retyping nobody wanted. */
	t.c_lflag &= ~(tcflag_t)PENDIN;
#endif
	*saved = aj_str_from((const char *)&t, sizeof t);
	return 0;
}

int aj_rt_term_set(int fd, aj_string saved) {
	struct termios t;
	if (saved.len != sizeof t) return EINVAL;
	memcpy(&t, aj_str_data(saved), sizeof t);
	for (;;) {
		if (tcsetattr(fd, TCSADRAIN, &t) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

/* Raw mode: bytes as they are typed, no echo, no signals from keys. */
int aj_rt_term_raw(int fd) {
	struct termios t;
	if (tcgetattr(fd, &t) != 0) return errno;
	cfmakeraw(&t);
	t.c_cc[VMIN] = 1;
	t.c_cc[VTIME] = 0;
	for (;;) {
		if (tcsetattr(fd, TCSADRAIN, &t) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

int aj_rt_term_echo(int fd, int on) {
	struct termios t;
	if (tcgetattr(fd, &t) != 0) return errno;
	if (on) t.c_lflag |= ECHO;
	else t.c_lflag &= ~(tcflag_t)ECHO;
	for (;;) {
		if (tcsetattr(fd, TCSADRAIN, &t) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

/* The number of the signal a window change sends. */
int aj_rt_term_winch(void) {
	return SIGWINCH;
}

#endif

/* END pty and terminal                                                */
/* ================================================================== */

int aj_rt_create(aj_string path, int *fd_out) {
	char *c = aj_cstr(path);
	int fd = open(c, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int aj_rt_write_all(int fd, aj_string data) {
	const char *p = aj_str_data(data);
	aj_size left = data.len;
	while (left > 0) {
		int err;
		ssize_t n = aj_block_write(fd, p, left, &err);
		if (n < 0) {
			if (err == EINTR) continue;
			return err;
		}
		p += n;
		left -= (aj_size)n;
	}
	return 0;
}

int aj_rt_remove(aj_string path) {
	char *c = aj_cstr(path);
	int rc = unlink(c);
	int e = errno;
	free(c);
	return rc == 0 ? 0 : e;
}

bool aj_rt_getenv(aj_string name, aj_string *out) {
	char *c = aj_cstr(name);
	const char *v = getenv(c);
	free(c);
	if (v == NULL) return false;
	*out = aj_str_from(v, strlen(v));
	return true;
}

/* An integer in the given base, 2 to 36, with an optional sign; base 0
 * takes the base from a 0x, 0o or 0b prefix and is otherwise 10.
 * Underscores between digits are skipped. */
bool aj_rt_parse_int_base(aj_string s, aj_int base, aj_int *out) {
	const char *d = aj_str_data(s);
	aj_size i = 0;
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
	aj_uint v = 0;
	bool any = false;
	for (; i < s.len; i++) {
		char ch = d[i];
		if (ch == '_' && any && i + 1 < s.len) continue;
		int dig;
		if (ch >= '0' && ch <= '9') dig = ch - '0';
		else if ((ch | 0x20) >= 'a' && (ch | 0x20) <= 'z') dig = (ch | 0x20) - 'a' + 10;
		else return false;
		if (dig >= base) return false;
		aj_uint nv = v * (aj_uint)base + (aj_uint)dig;
		if (nv / (aj_uint)base != v) return false;
		v = nv;
		any = true;
	}
	if (!any) return false;
	if (neg) {
		if (v > (aj_uint)INT64_MAX + 1) return false;
		*out = (aj_int)(0 - v);
	} else {
		if (v > (aj_uint)INT64_MAX) return false;
		*out = (aj_int)v;
	}
	return true;
}

/* A float in C's syntax, the whole string; "inf", "nan" and hex floats
 * are accepted as strtod does, surrounding space is not. */
bool aj_rt_parse_float(aj_string s, aj_f64 *out) {
	if (s.len == 0) return false;
	/* strtod wants a terminator; a number with more digits than fit
	 * here is still a number. */
	char small[513];
	char *buf = s.len < sizeof small ? small : malloc(s.len + 1);
	if (buf == NULL) aj_panic_cstr("out of memory");
	memcpy(buf, aj_str_data(s), s.len);
	buf[s.len] = 0;
	bool ok = false;
	if (buf[0] != ' ' && buf[0] != '\t' && buf[0] != '\n') {
		char *end;
		errno = 0;
		double v = strtod(buf, &end);
		ok = end == buf + s.len;
		if (ok) *out = v;
	}
	if (buf != small) free(buf);
	return ok;
}

bool aj_rt_parse_int(aj_string s, aj_int *out) {
	const char *d = aj_str_data(s);
	aj_size i = 0;
	bool neg = false;
	if (i < s.len && (d[i] == '-' || d[i] == '+')) neg = d[i++] == '-';
	if (i >= s.len) return false;
	aj_uint v = 0;
	for (; i < s.len; i++) {
		if (d[i] < '0' || d[i] > '9') return false;
		aj_uint nv = v * 10 + (aj_uint)(d[i] - '0');
		if (nv / 10 != v) return false;
		v = nv;
	}
	if (neg) {
		if (v > (aj_uint)INT64_MAX + 1) return false;
		*out = (aj_int)(0 - v);
	} else {
		if (v > (aj_uint)INT64_MAX) return false;
		*out = (aj_int)v;
	}
	return true;
}

/* The system's half of the runtime: what aj_os.h declares. */
#if defined(_WIN32)
#include "aj_os_windows.c"
#else
#include "aj_os_posix.c"
#endif

/* ------------------------------------------------------------------ */
/* Coverage (SPEC §10): begin                                          */
/*                                                                     */
/* Units register from constructors, so before aj_init. The profile is */
/* Go's text format, one line per block:                               */
/*   file:line.col,line.col statements count                           */
/* It is written by exit (the end of main and os.exit both get there)  */
/* and by a panic, which aborts without running exit's handlers. Each  */
/* process writes a file of its own name, so a program that starts     */
/* copies of itself loses nothing.                                     */

static aj_cov_unit *aj_cov_units;
static pthread_mutex_t aj_cov_mu = PTHREAD_MUTEX_INITIALIZER;
static bool aj_cov_done;

void aj_cov_register(aj_cov_unit *u) {
	if (aj_cov_units == NULL) atexit(aj_cov_flush);
	u->next = aj_cov_units;
	aj_cov_units = u;
}

void aj_cov_flush(void) {
	if (aj_cov_units == NULL) return;
	/* A second panic, or a panic during exit, waits for the first writer
	 * instead of aborting under it. */
	pthread_mutex_lock(&aj_cov_mu);
	if (aj_cov_done) {
		pthread_mutex_unlock(&aj_cov_mu);
		return;
	}
	aj_cov_done = true;
	const char *dir = getenv("ALJUNA_COVERDIR");
	if (dir == NULL || dir[0] == '\0') {
		fprintf(stderr, "warning: ALJUNA_COVERDIR is not set, so no coverage profile is written\n");
		pthread_mutex_unlock(&aj_cov_mu);
		return;
	}
	static char path[4096];
	int len = snprintf(path, sizeof path, "%s/cov.%ld.%lld.txt", dir, (long)getpid(), (long long)aj_unix_ns());
	FILE *f = len > 0 && (size_t)len < sizeof path ? fopen(path, "w") : NULL;
	if (f == NULL) {
		fprintf(stderr, "warning: cannot write the coverage profile in %s: %s\n", dir, strerror(errno));
		pthread_mutex_unlock(&aj_cov_mu);
		return;
	}
	bool count = false;
	for (aj_cov_unit *u = aj_cov_units; u != NULL; u = u->next) count = count || u->count;
	fprintf(f, "mode: %s\n", count ? "count" : "set");
	for (aj_cov_unit *u = aj_cov_units; u != NULL; u = u->next) {
		for (uint32_t i = 0; i < u->n; i++) {
			const aj_cov_block *b = &u->blocks[i];
			unsigned long long c = u->count
				? (unsigned long long)__atomic_load_n(&((const uint64_t *)u->counters)[i], __ATOMIC_RELAXED)
				: (unsigned long long)((const unsigned char *)u->counters)[i];
			fprintf(f, "%s:%u.%u,%u.%u %u %llu\n", u->files[b->file],
				(unsigned)b->line0, (unsigned)b->col0, (unsigned)b->line1, (unsigned)b->col1, (unsigned)b->stmts, c);
		}
	}
	if (fclose(f) != 0) fprintf(stderr, "warning: writing the coverage profile %s: %s\n", path, strerror(errno));
	pthread_mutex_unlock(&aj_cov_mu);
}

/* Coverage: end                                                       */
/* ------------------------------------------------------------------ */
/* Profiling and the task dump                                         */

/* Three tools for looking at a running program (SPEC §10), all off
 * until asked for:
 *
 *   - a CPU profile, by sampling: ALJUNA_CPUPROFILE=FILE, or
 *     runtime.start_cpu_profile for a window. A timer interrupts each
 *     thread as it uses CPU time; the handler records where it was.
 *   - a heap profile: ALJUNA_MEMPROFILE=FILE. One allocation in every
 *     ALJUNA_MEMPROFILE_RATE bytes (512 KiB) is recorded with its stack,
 *     and its release is noticed, so the profile knows what is in use.
 *     It counts what malloc hands out. A task's stack is not that: it
 *     is address space from a pool, touched as far as the task goes and
 *     reused by the next; a task shows as its descriptor, allocated
 *     where it was spawned.
 *   - a task dump: SIGQUIT (ALJUNA_TASKDUMP names another signal, or 0
 *     for none), or runtime.dump_tasks. Every task, what it waits on,
 *     and its stack, on stderr; the program carries on.
 *
 * Profiles are written in pprof's format (profile.proto, uncompressed),
 * with the names already resolved by the panic trace's symboliser, so
 * the file stands alone: `aljuna prof` and `go tool pprof` both read it.
 *
 * The memory this section allocates for itself is not profiled: below
 * this line malloc and free are the C library's again. */
#undef malloc
#undef calloc
#undef realloc
#undef free

#if !defined(AJ_OS_NO_PROFILER)
#if !defined(AJ_BT_ELF)
#include <dlfcn.h>
#endif

/* Program counters below this are not addresses but the names of what a
 * sample could not be walked through. */
enum {
	AJ_SYN_SCHED = 1, /* a worker with no task: looking for work, switching */
	AJ_SYN_FOREIGN,   /* C code called from a task: its frames are not walked */
	AJ_SYN_TIMER,     /* the timer thread */
	AJ_SYN_POLLER,    /* the poller thread */
	AJ_SYN_UNWALKED,  /* a task whose stack could not be told (mid stack switch) */
	AJ_SYN_LOST,      /* samples dropped: the buffer was full */
	AJ_SYN_OTHER,     /* a thread that is not the runtime's */
	AJ_SYN_RUNTIME,   /* an allocation made outside any task */
	AJ_SYN_MAX
};

static const char *const aj_syn_names[AJ_SYN_MAX] = {
	"", "runtime.scheduler", "runtime.foreign", "runtime.timer", "runtime.poller",
	"runtime.unwalkable", "runtime.lost_samples", "runtime.other_threads", "runtime.outside_tasks",
};

#define AJ_PROF_DEPTH 64

/* One record per thread of the runtime, never freed; the list is only
 * added to at its head, so it can be read without a lock. */
typedef struct aj_prof_thread {
	struct aj_prof_thread *next;
	pthread_t th;
	long tid;
	int kind;
	aj_worker *w;
	/* CPU samples: stacks with their counts, in a table only this thread
	 * writes (in its signal handler). An entry is hash, count, depth and
	 * the addresses; index maps a hash to an entry's offset plus one. */
	uintptr_t *arena;
	uint32_t *index;
	size_t used;
	uint64_t lost;
	_Atomic int busy;
	uintptr_t scratch[AJ_PROF_DEPTH];
#if defined(__linux__)
	timer_t timer;
	bool has_timer;
#endif
	/* The task dump: where this worker was when it was stopped. */
	_Atomic int dump_ack;
	int dump_n;
	uintptr_t dump_sp;
	uintptr_t dump_pcs[AJ_PROF_DEPTH];
} aj_prof_thread;

#define AJ_PROF_ARENA ((size_t)1 << 19) /* words: 4 MiB of address space a thread */
#define AJ_PROF_SLOTS ((size_t)1 << 15)

static _Atomic(aj_prof_thread *) aj_prof_threads;
static __thread aj_prof_thread *aj_prof_self;
static pthread_mutex_t aj_prof_mu = PTHREAD_MUTEX_INITIALIZER;

static struct {
	_Atomic int on;
	int fd;
	int hz;
	bool itimer; /* one process-wide timer instead of one a thread */
	bool handler;
	int64_t started;
	_Atomic uint64_t stray; /* samples that landed on threads not ours */
	char path[4096];
	bool at_exit;
} aj_cpu = { .fd = -1 };

static struct {
	_Atomic int req;  /* the number of the dump being taken */
	_Atomic int hold; /* workers stay stopped while this is the dump's number */
	_Atomic int done; /* the last dump finished */
	int pipe[2];
	int signo;
} aj_dump = { .pipe = { -1, -1 } };

/* The machine state a signal interrupted. Without it (a system this
 * was not written for) there is no CPU profile and a running task's
 * stack is not shown. */
#if defined(__linux__) && defined(__x86_64__)
#include <ucontext.h>
#define AJ_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RIP], sp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RSP], fp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RBP])
#elif defined(__linux__) && defined(__aarch64__)
#include <ucontext.h>
#define AJ_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.pc, sp = (uintptr_t)(uc)->uc_mcontext.sp, fp = (uintptr_t)(uc)->uc_mcontext.regs[29])
#define AJ_UC_LR(uc) ((uintptr_t)(uc)->uc_mcontext.regs[30])
#elif defined(__APPLE__) && defined(__x86_64__)
#include <sys/ucontext.h>
#define AJ_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext->__ss.__rip, sp = (uintptr_t)(uc)->uc_mcontext->__ss.__rsp, fp = (uintptr_t)(uc)->uc_mcontext->__ss.__rbp)
#elif defined(__APPLE__) && defined(__aarch64__)
#include <sys/ucontext.h>
#define AJ_UC(uc, pc, sp, fp) (pc = (uintptr_t)__darwin_arm_thread_state64_get_pc((uc)->uc_mcontext->__ss), sp = (uintptr_t)__darwin_arm_thread_state64_get_sp((uc)->uc_mcontext->__ss), fp = (uintptr_t)__darwin_arm_thread_state64_get_fp((uc)->uc_mcontext->__ss))
#define AJ_UC_LR(uc) ((uintptr_t)__darwin_arm_thread_state64_get_lr((uc)->uc_mcontext->__ss))
#endif
#if !defined(AJ_UC_LR)
#define AJ_UC_LR(uc) ((uintptr_t)0)
#endif

/* The caller of the function a signal interrupted, when the function
 * was at an instruction where its frame record does not exist: on its
 * way in, before the record is made, or on its way out, after it is
 * undone. The frame pointer is then still (or again) the caller's, and
 * following it alone would skip the caller. Returns 0 anywhere else.
 * Reads the instruction at pc, which was about to be executed, and at
 * most one word of the stack inside [sp, hi). */
static uintptr_t aj_prof_entry_caller(uintptr_t pc, uintptr_t sp, uintptr_t hi, uintptr_t lr) {
#if defined(__x86_64__)
	AJ_UNUSED(lr);
	if (pc >> 47 != 0) return 0; /* not the program's code: the kernel's vsyscall page cannot be read */
	const uint8_t *ip = (const uint8_t *)pc;
	uintptr_t at;
	if (ip[0] == 0x55 || ip[0] == 0xc3) at = sp; /* push %rbp; ret */
	else if (ip[0] == 0xf3 && ip[1] == 0x0f && ip[2] == 0x1e && ip[3] == 0xfa) at = sp; /* endbr64 */
	else if (ip[0] == 0x48 && ip[1] == 0x89 && ip[2] == 0xe5) at = sp + 8; /* mov %rsp, %rbp */
	else return 0;
	if (at < sp || at > hi - sizeof(uintptr_t) || (at & 7) != 0) return 0;
	return *(const uintptr_t *)at;
#elif defined(__aarch64__)
	AJ_UNUSED(sp);
	AJ_UNUSED(hi);
	if ((pc & 3) != 0) return 0;
	uint32_t insn = *(const uint32_t *)pc;
	/* stp x29, x30, [sp, #-N]!; mov x29, sp; ret */
	if ((insn & 0xffc07fffu) == 0xa9807bfdu || insn == 0x910003fdu || insn == 0xd65f03c0u) return lr;
	return 0;
#else
	return 0;
#endif
}

/* The routines written in assembly have no size in the symbol table,
 * and a sample inside one is told by its address: which of them holds
 * pc, NULL for none. They are laid out in the order they are written. */
extern const char aj_prof_strip[] __asm__(AJ_SYM(aj_stack_strip));

static const char *aj_prof_asm(uintptr_t pc) {
	uintptr_t sw = (uintptr_t)aj_ctx_switch, call = (uintptr_t)aj_call_on_stack, strip = (uintptr_t)aj_prof_strip;
	if (pc >= sw && pc - sw < (call > sw && call - sw < 256 ? call - sw : 64)) return "aj_ctx_switch";
	if (pc >= call && pc - call < (strip > call && strip - call < 64 ? strip - call : 32)) return "aj_call_on_stack";
	if (pc >= strip && pc - strip < 96) return "aj_stack_strip";
	return NULL;
}

/* Follows frame records upward from fp, reading only inside [lo, hi),
 * and appends the callers' addresses, each one byte inside its call
 * instruction. A frame that kept no frame pointer ends the walk or
 * yields an address that names nothing. Async-signal-safe. */
static int aj_prof_chain(uintptr_t fp, uintptr_t lo, uintptr_t hi, uintptr_t *pcs, int n, int max) {
	if (hi < 2 * sizeof(uintptr_t)) return n;
	while (n < max) {
		if (fp < lo || fp > hi - 2 * sizeof(uintptr_t) || (fp & (sizeof(uintptr_t) - 1)) != 0) break;
		uintptr_t next = ((const uintptr_t *)fp)[0], ret = ((const uintptr_t *)fp)[1];
		/* The outermost frame of a task has no caller: on arm64 what it
		 * holds as one is the address the task was started at. */
		if (ret < 4096 || ret == (uintptr_t)aj_task_entry) break;
		pcs[n++] = ret - 1;
		if (next <= fp) break;
		lo = fp + 2 * sizeof(uintptr_t);
		fp = next;
	}
	return n;
}

/* The stack of the code a signal interrupted on this thread, innermost
 * first, as addresses and AJ_SYN_ markers. What state the thread is in
 * is told from its stack pointer: inside the current task's stack it is
 * the task's code; outside it with a foreign call in progress it is C
 * code on the thread's own stack; otherwise it is the scheduler, which
 * includes the instants of a context switch, where the registers belong
 * half to one side and half to the other. Only a task's stack is ever
 * read, and only between the stack pointer and its end.
 * Async-signal-safe. */
static int aj_prof_walk(aj_prof_thread *pt, uintptr_t pc, uintptr_t sp, uintptr_t fp, uintptr_t lr, uintptr_t *pcs, int max) {
	int n = 0;
	pcs[n++] = pc;
	if (pt->kind == AJ_THR_TIMER) {
		pcs[n++] = AJ_SYN_TIMER;
		return n;
	}
	if (pt->kind == AJ_THR_POLLER) {
		pcs[n++] = AJ_SYN_POLLER;
		return n;
	}
	aj_task *t = pt->w->current;
	const char *in_asm = aj_prof_asm(pc);
	if (t == NULL || (in_asm != NULL && in_asm[3] == 'c' && in_asm[4] == 't')) { /* aj_ctx_switch */
		pcs[n++] = AJ_SYN_SCHED;
		return n;
	}
	if (t->swapping) {
		pcs[n++] = AJ_SYN_UNWALKED;
		return n;
	}
	uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(aj_task *);
	bool on_task = sp >= lo && sp < hi;
	if (!on_task && t->foreign == 0) {
		pcs[n++] = AJ_SYN_SCHED;
		return n;
	}
#if defined(AJ_BT_FP)
	if (on_task) {
		uintptr_t caller = aj_prof_entry_caller(pc, sp, hi, lr);
		if (caller >= 4096) pcs[n++] = caller - 1;
		n = aj_prof_chain(fp, sp, hi, pcs, n, max - 2);
	}
	if (t->foreign > 0 && n < max - 2) {
		/* In C, or in a callback from it: the C frames in between are on
		 * the thread's stack and keep no frame pointers; the task's own
		 * resume at the frame of the foreign call. */
		uintptr_t tfp = t->task_fp;
		if (tfp >= lo && tfp <= hi - 2 * sizeof(uintptr_t) && (tfp & (sizeof(uintptr_t) - 1)) == 0 && (!on_task || tfp > sp)) {
			/* Unless the walk above already came through it (the task is
			 * between entering the call and leaving its stack). */
			bool seen = false;
			uintptr_t ret = ((const uintptr_t *)tfp)[1];
			for (int i = 1; i < n; i++)
				if (pcs[i] == ret - 1) seen = true;
			if (!seen) {
				pcs[n++] = AJ_SYN_FOREIGN;
				n = aj_prof_chain(tfp, lo, hi, pcs, n, max);
			}
		} else if (!on_task) {
			pcs[n++] = AJ_SYN_FOREIGN;
		}
	}
#else
	/* No frame pointers in this build: the innermost address is exact,
	 * and under it only what the task was started with is known. */
	AJ_UNUSED(lr);
	if (!on_task) pcs[n++] = AJ_SYN_FOREIGN;
	pcs[n++] = (uintptr_t)t->fn;
#endif
	return n;
}

static uint64_t aj_prof_hash(const uintptr_t *pcs, int n) {
	uint64_t h = 0x9e3779b97f4a7c15ull ^ (uint64_t)n;
	for (int i = 0; i < n; i++) {
		h ^= (uint64_t)pcs[i];
		h *= 0xff51afd7ed558ccdull;
		h ^= h >> 29;
	}
	return h | 1;
}

/* Counts weight samples of the stack in the thread's table. Only the
 * thread itself calls this, from its handler. */
static void aj_prof_record(aj_prof_thread *pt, const uintptr_t *pcs, int n, uintptr_t weight) {
	if (pt->arena == NULL) return;
	uint64_t h = aj_prof_hash(pcs, n);
	size_t slot = (size_t)(h >> 20) & (AJ_PROF_SLOTS - 1);
	for (size_t probe = 0; probe < 64; probe++, slot = (slot + 1) & (AJ_PROF_SLOTS - 1)) {
		uint32_t at = pt->index[slot];
		if (at == 0) {
			if (pt->used + 3 + (size_t)n > AJ_PROF_ARENA) break;
			uintptr_t *e = pt->arena + pt->used;
			e[0] = (uintptr_t)h;
			e[1] = weight;
			e[2] = (uintptr_t)n;
			for (int i = 0; i < n; i++) e[3 + i] = pcs[i];
			pt->index[slot] = (uint32_t)pt->used + 1;
			pt->used += 3 + (size_t)n;
			return;
		}
		uintptr_t *e = pt->arena + (at - 1);
		if (e[0] != (uintptr_t)h || e[2] != (uintptr_t)n) continue;
		bool same = true;
		for (int i = 0; i < n && same; i++) same = e[3 + i] == pcs[i];
		if (same) {
			e[1] += weight;
			return;
		}
	}
	pt->lost += weight;
}

/* SIGPROF: a profiling tick, or the task dump stopping the workers. */
static void aj_prof_handler(int sig, siginfo_t *si, void *ucv) {
	AJ_UNUSED(sig);
	int saved = errno;
	aj_prof_thread *pt = aj_prof_self;
	bool tick = true;
#if defined(SI_TKILL)
	if (si != NULL && si->si_code == SI_TKILL) tick = false;
#endif
	if (si != NULL && si->si_code == SI_USER) tick = false;
	if (pt == NULL) {
		if (tick && atomic_load(&aj_cpu.on)) atomic_fetch_add(&aj_cpu.stray, 1);
		errno = saved;
		return;
	}
	uintptr_t pc = 0, sp = 0, fp = 0, lr = 0;
#if defined(AJ_UC)
	const ucontext_t *uc = ucv;
	AJ_UC(uc, pc, sp, fp);
	lr = AJ_UC_LR(uc);
#else
	AJ_UNUSED(ucv);
#endif
	int req = atomic_load(&aj_dump.req);
	if (pt->kind == AJ_THR_WORKER && req != atomic_load(&pt->dump_ack) && atomic_load(&aj_dump.hold) == req) {
		pt->dump_n = pc != 0 ? aj_prof_walk(pt, pc, sp, fp, lr, pt->dump_pcs, AJ_PROF_DEPTH) : 0;
		pt->dump_sp = sp;
		atomic_store(&pt->dump_ack, req);
		while (atomic_load(&aj_dump.hold) == req) {
			struct timespec ts = { 0, 200000 };
			nanosleep(&ts, NULL);
		}
	}
	if (tick && pc != 0 && atomic_load(&aj_cpu.on)) {
		atomic_store(&pt->busy, 1);
		if (atomic_load(&aj_cpu.on)) {
			/* A timer that expired again before its signal was taken (the
			 * kernel counts CPU time in ticks, coarser than a high sampling
			 * rate) says how often: this stack stands for them all. */
			uintptr_t weight = 1;
#if defined(__linux__) && defined(SI_TIMER)
			if (si != NULL && si->si_code == SI_TIMER && si->si_overrun > 0) weight += (uintptr_t)si->si_overrun;
#endif
			int n = aj_prof_walk(pt, pc, sp, fp, lr, pt->scratch, AJ_PROF_DEPTH);
			aj_prof_record(pt, pt->scratch, n, weight);
		}
		atomic_store(&pt->busy, 0);
	}
	errno = saved;
}

static void aj_prof_install(void) {
	if (aj_cpu.handler) return;
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_sigaction = aj_prof_handler;
	sa.sa_flags = SA_SIGINFO | SA_RESTART;
	sigemptyset(&sa.sa_mask);
	sigaction(SIGPROF, &sa, NULL);
	aj_cpu.handler = true;
}

static void *aj_prof_map(size_t bytes) {
	void *m = mmap(NULL, bytes, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	return m == MAP_FAILED ? NULL : m;
}

/* Per-thread CPU-time timers (Linux): each thread is interrupted in
 * proportion to the CPU time it used itself. One process-wide
 * ITIMER_PROF undercounts a program on several cores, because the kernel
 * delivers its signal to one thread at a time and merges those still
 * pending, which is why Go left it for these. The timer functions are
 * weak, so a C library that keeps them in a librt the program was not
 * linked with falls back on the process-wide timer. */
#if defined(__linux__)
#include <sys/syscall.h>
#pragma weak timer_create
#pragma weak timer_settime
#pragma weak timer_delete
static bool aj_prof_timer_arm(aj_prof_thread *pt) {
	if (timer_create == NULL || timer_settime == NULL || timer_delete == NULL) return false;
	clockid_t clock;
	if (pthread_getcpuclockid(pt->th, &clock) != 0) return false;
	struct sigevent sev;
	memset(&sev, 0, sizeof sev);
	sev.sigev_notify = SIGEV_THREAD_ID;
	sev.sigev_signo = SIGPROF;
#if defined(sigev_notify_thread_id)
	sev.sigev_notify_thread_id = (pid_t)pt->tid;
#else
	sev._sigev_un._tid = (pid_t)pt->tid;
#endif
	if (timer_create(clock, &sev, &pt->timer) != 0) return false;
	long ns = 1000000000L / aj_cpu.hz;
	struct itimerspec its = { { ns / 1000000000L, ns % 1000000000L }, { ns / 1000000000L, ns % 1000000000L } };
	if (timer_settime(pt->timer, 0, &its, NULL) != 0) {
		timer_delete(pt->timer);
		return false;
	}
	pt->has_timer = true;
	return true;
}

static void aj_prof_timer_disarm(aj_prof_thread *pt) {
	if (!pt->has_timer) return;
	timer_delete(pt->timer);
	pt->has_timer = false;
}
#else
static bool aj_prof_timer_arm(aj_prof_thread *pt) {
	AJ_UNUSED(pt);
	return false;
}
static void aj_prof_timer_disarm(aj_prof_thread *pt) { AJ_UNUSED(pt); }
#endif

static void aj_prof_itimer(int hz) {
	struct itimerval it;
	memset(&it, 0, sizeof it);
	if (hz > 0) {
		it.it_interval.tv_sec = 0;
		it.it_interval.tv_usec = 1000000 / hz;
		if (it.it_interval.tv_usec == 0) it.it_interval.tv_usec = 1;
		it.it_value = it.it_interval;
	}
	setitimer(ITIMER_PROF, &it, NULL);
}

/* With aj_prof_mu held: an empty sample table for the thread. */
static bool aj_prof_thread_reset(aj_prof_thread *pt) {
	if (pt->arena == NULL) {
		uintptr_t *arena = aj_prof_map(AJ_PROF_ARENA * sizeof(uintptr_t));
		uint32_t *index = aj_prof_map(AJ_PROF_SLOTS * sizeof(uint32_t));
		if (arena == NULL || index == NULL) return false;
		pt->index = index;
		pt->arena = arena;
	} else {
		memset(pt->index, 0, AJ_PROF_SLOTS * sizeof(uint32_t));
	}
	pt->used = 0;
	pt->lost = 0;
	return true;
}

static void aj_prof_thread_start(int kind, void *worker) {
	aj_prof_thread *pt = calloc(1, sizeof *pt);
	if (pt == NULL) return;
	pt->th = pthread_self();
	pt->kind = kind;
	pt->w = worker;
#if defined(__linux__)
	pt->tid = (long)syscall(SYS_gettid);
#elif defined(__APPLE__)
	/* The number a debugger knows the thread by (aljuna-tasks). */
	uint64_t id = 0;
	if (pthread_threadid_np(NULL, &id) == 0) pt->tid = (long)id;
#endif
	pthread_mutex_lock(&aj_prof_mu);
	pt->next = atomic_load(&aj_prof_threads);
	aj_prof_self = pt;
	atomic_store(&aj_prof_threads, pt);
	/* A thread that starts while a profile is being taken joins it. */
	if (atomic_load(&aj_cpu.on) && aj_prof_thread_reset(pt) && !aj_cpu.itimer && !aj_prof_timer_arm(pt)) {
		aj_cpu.itimer = true;
		for (aj_prof_thread *o = pt; o != NULL; o = o->next) aj_prof_timer_disarm(o);
		aj_prof_itimer(aj_cpu.hz);
	}
	pthread_mutex_unlock(&aj_prof_mu);
}

/* A growing byte buffer; mem is set when memory ran out, and whatever
 * was being built is then not written. */
typedef struct aj_pb {
	uint8_t *p;
	size_t len, cap;
	bool mem;
} aj_pb;

static void aj_pb_bytes(aj_pb *b, const void *data, size_t n) {
	if (b->mem) return;
	if (b->len + n > b->cap) {
		size_t cap = b->cap ? b->cap * 2 : 4096;
		while (cap < b->len + n) cap *= 2;
		uint8_t *p = realloc(b->p, cap);
		if (p == NULL) {
			b->mem = true;
			return;
		}
		b->p = p;
		b->cap = cap;
	}
	memcpy(b->p + b->len, data, n);
	b->len += n;
}

static void aj_pb_varint(aj_pb *b, uint64_t v) {
	uint8_t tmp[10];
	int n = 0;
	do {
		tmp[n] = (uint8_t)(v & 0x7f);
		v >>= 7;
		if (v != 0) tmp[n] |= 0x80;
		n++;
	} while (v != 0);
	aj_pb_bytes(b, tmp, (size_t)n);
}

/* The protocol buffer encodings a profile needs: an integer field, and
 * a field holding bytes (a string, a message, a packed list). */
static void aj_pb_int(aj_pb *b, int field, uint64_t v) {
	if (v == 0) return;
	aj_pb_varint(b, (uint64_t)field << 3);
	aj_pb_varint(b, v);
}

static void aj_pb_data(aj_pb *b, int field, const void *data, size_t n) {
	aj_pb_varint(b, (uint64_t)field << 3 | 2);
	aj_pb_varint(b, n);
	aj_pb_bytes(b, data, n);
}

/* What is known of one address of a profile or a dump. */
typedef struct aj_prof_loc {
	uintptr_t addr;
	uint64_t name, sysname, file; /* string table indexes */
	int line;
	uint64_t func; /* function id, 1-based */
	bool program;  /* a function of the program, not the runtime's or C's */
	bool glue;     /* what stands between a task's entry and the program */
} aj_prof_loc;

/* The generated function that calls main.main is nothing a profile's
 * reader wrote or can change. Where the compiler makes its call a jump
 * (gcc on Linux does) it leaves no frame; where it does not (clang on
 * macOS) a stack would read aj_task_entry;aj_main_task;main.main. The
 * frame is left out of every stack, so that a profile reads the same
 * on every system. */
static bool aj_prof_glue(const char *sym) {
	return sym != NULL && strcmp(sym, "aj_main_task") == 0;
}

/* Interned strings: the profile's string table. */
typedef struct aj_prof_strs {
	char **v;
	size_t n, cap;
	uint32_t *slots; /* index plus one */
	size_t nslots;
	bool mem;
} aj_prof_strs;

static uint64_t aj_prof_strhash(const char *s) {
	uint64_t h = 0xcbf29ce484222325ull;
	for (; *s != '\0'; s++) h = (h ^ (uint8_t)*s) * 0x100000001b3ull;
	return h ^ h >> 29;
}

static uint64_t aj_prof_str(aj_prof_strs *t, const char *s) {
	if (t->mem) return 0;
	if ((t->n + 1) * 2 > t->nslots) {
		size_t ns = t->nslots ? t->nslots * 2 : 1024;
		uint32_t *slots = calloc(ns, sizeof *slots);
		if (slots == NULL) {
			t->mem = true;
			return 0;
		}
		for (size_t i = 0; i < t->n; i++) {
			size_t h = (size_t)aj_prof_strhash(t->v[i]) & (ns - 1);
			while (slots[h] != 0) h = (h + 1) & (ns - 1);
			slots[h] = (uint32_t)i + 1;
		}
		free(t->slots);
		t->slots = slots;
		t->nslots = ns;
	}
	size_t h = (size_t)aj_prof_strhash(s) & (t->nslots - 1);
	for (; t->slots[h] != 0; h = (h + 1) & (t->nslots - 1))
		if (strcmp(t->v[t->slots[h] - 1], s) == 0) return t->slots[h] - 1;
	if (t->n == t->cap) {
		size_t cap = t->cap ? t->cap * 2 : 256;
		char **v = realloc(t->v, cap * sizeof *v);
		if (v == NULL) {
			t->mem = true;
			return 0;
		}
		t->v = v;
		t->cap = cap;
	}
	char *copy = strdup(s);
	if (copy == NULL) {
		t->mem = true;
		return 0;
	}
	t->v[t->n] = copy;
	t->slots[h] = (uint32_t)t->n + 1;
	return t->n++;
}

static void aj_prof_strs_free(aj_prof_strs *t) {
	for (size_t i = 0; i < t->n; i++) free(t->v[i]);
	free(t->v);
	free(t->slots);
	memset(t, 0, sizeof *t);
}

static int aj_prof_cmp_addr(const void *a, const void *b) {
	uintptr_t x = *(const uintptr_t *)a, y = *(const uintptr_t *)b;
	return x < y ? -1 : x > y ? 1 : 0;
}

#if defined(AJ_BT_ELF)
typedef struct aj_prof_fn {
	uintptr_t lo, hi;
	const char *name;
} aj_prof_fn;

static int aj_prof_cmp_fn(const void *a, const void *b) {
	const aj_prof_fn *x = a, *y = b;
	return x->lo < y->lo ? -1 : x->lo > y->lo ? 1 : 0;
}

/* The shared object an address outside the executable belongs to. */
typedef struct aj_prof_obj {
	uintptr_t addr;
	const char *name;
} aj_prof_obj;

static int aj_prof_find_obj(struct dl_phdr_info *info, size_t size, void *data) {
	AJ_UNUSED(size);
	aj_prof_obj *o = data;
	for (int i = 0; i < info->dlpi_phnum; i++) {
		const ElfW(Phdr) *ph = &info->dlpi_phdr[i];
		if (ph->p_type != PT_LOAD) continue;
		uintptr_t lo = (uintptr_t)info->dlpi_addr + ph->p_vaddr;
		if (o->addr >= lo && o->addr - lo < ph->p_memsz) {
			o->name = info->dlpi_name;
			return 1;
		}
	}
	return 0;
}

#include <dlfcn.h>
#pragma weak dladdr
#endif

/* Resolves n sorted, distinct addresses: the function each is in,
 * demangled to its source form when it is the program's, and its file
 * and line when the executable has a line table. locs[i] answers
 * addrs[i]. The markers resolve to their names. */
static void aj_prof_symbolize(const uintptr_t *addrs, size_t n, aj_prof_loc *locs, aj_prof_strs *strs, bool *has_lines) {
	char name[512];
	name[0] = '\0';
	*has_lines = false;
	for (size_t i = 0; i < n; i++) {
		memset(&locs[i], 0, sizeof locs[i]);
		locs[i].addr = addrs[i];
	}
#if defined(AJ_BT_ELF)
	aj_bt_image im;
	bool open = aj_bt_open(&im);
	aj_prof_fn *fns = NULL;
	size_t nfns = 0;
	aj_bt_frame *fr = NULL;
	if (open && im.strsz > 0 && im.str[im.strsz - 1] == '\0') {
		fns = malloc((im.nsyms + 1) * sizeof *fns);
		for (size_t i = 0; fns != NULL && i < im.nsyms; i++) {
			const Elf64_Sym *s = &im.syms[i];
			if (ELF64_ST_TYPE(s->st_info) != STT_FUNC || s->st_shndx == SHN_UNDEF || s->st_name >= im.strsz) continue;
			fns[nfns].lo = s->st_value;
			fns[nfns].hi = s->st_value + (s->st_size ? s->st_size : 1);
			fns[nfns].name = im.str + s->st_name;
			nfns++;
		}
		if (fns != NULL) qsort(fns, nfns, sizeof *fns, aj_prof_cmp_fn);
	}
	if (open && im.line != NULL && n > 0) {
		fr = calloc(n, sizeof *fr);
		if (fr != NULL) {
			/* Subtracting the load address keeps the order. */
			for (size_t i = 0; i < n; i++) fr[i].addr = addrs[i] >= AJ_SYN_MAX ? addrs[i] - im.base : 0;
			aj_bt_lines(&im, fr, (int)n, true);
		}
	}
#elif defined(AJ_OS_BT_LINES)
	/* The system's half hands over the line table (a .dSYM's on macOS),
	 * and the dynamic linker names the functions, as in a panic's
	 * trace. */
	aj_bt_image im;
	uintptr_t bias = 0;
	aj_bt_frame *fr = NULL;
	if (n > 0 && aj_os_bt_image(&im, &bias) && im.line != NULL) {
		fr = calloc(n, sizeof *fr);
		if (fr != NULL) {
			for (size_t i = 0; i < n; i++) fr[i].addr = addrs[i] >= AJ_SYN_MAX ? addrs[i] - bias : 0;
			aj_bt_lines(&im, fr, (int)n, true);
		}
	}
#endif
	for (size_t i = 0; i < n; i++) {
		aj_prof_loc *l = &locs[i];
		const char *sym = NULL;
		const char *file = "";
		if (addrs[i] < AJ_SYN_MAX) {
			sym = aj_syn_names[addrs[i]];
			snprintf(name, sizeof name, "%s", sym);
		} else {
#if defined(AJ_BT_ELF)
			uintptr_t a = addrs[i] - im.base;
			size_t lo = 0, hi = nfns;
			while (lo < hi) {
				size_t mid = lo + (hi - lo) / 2;
				if (fns[mid].lo <= a) lo = mid + 1; else hi = mid;
			}
			if (lo > 0 && a < fns[lo - 1].hi) sym = fns[lo - 1].name;
			if (sym == NULL) sym = aj_prof_asm(addrs[i]);
			if (fr != NULL && fr[i].line > 0) {
				l->line = fr[i].line;
				file = fr[i].file;
				*has_lines = true;
			}
			if (sym == NULL) {
				Dl_info info;
				aj_prof_obj o = { addrs[i], NULL };
				if (dladdr != NULL && dladdr((void *)addrs[i], &info) != 0 && info.dli_sname != NULL) {
					sym = info.dli_sname;
					if (info.dli_fname != NULL) file = info.dli_fname;
				} else if (dl_iterate_phdr(aj_prof_find_obj, &o) != 0 && o.name != NULL && o.name[0] != '\0') {
					const char *base = strrchr(o.name, '/');
					snprintf(name, sizeof name, "[%s]", base != NULL ? base + 1 : o.name);
					file = o.name;
				}
			}
#else
			Dl_info info;
			if (dladdr((void *)addrs[i], &info) != 0 && info.dli_sname != NULL) sym = info.dli_sname;
#if defined(AJ_OS_BT_LINES)
			if (fr != NULL && fr[i].line > 0) {
				l->line = fr[i].line;
				file = fr[i].file;
				*has_lines = true;
			}
#endif
#endif
			if (sym != NULL) {
				aj_bt_buf b = { name, 0, sizeof name - 1 };
				if (aj_bt_demangle(sym, &b)) {
					l->program = true;
					name[b.len] = '\0';
					/* Closures and spawned calls have no name of their own:
					 * the number the compiler gave them tells them apart. */
					const char *raw = strncmp(sym, "ll_", 3) == 0 ? sym + 3 : sym;
					/* The LLVM backend's bodies are ajc_fnll<n> and
					 * ajc_thunkll<n>: the same number. */
					if (strncmp(raw, "ajc_fn", 6) == 0) snprintf(name, sizeof name, "<closure %.20s>", raw + (strncmp(raw + 6, "ll", 2) == 0 ? 8 : 6));
					else if (strncmp(raw, "ajc_thunk", 9) == 0) snprintf(name, sizeof name, "<spawn %.20s>", raw + (strncmp(raw + 9, "ll", 2) == 0 ? 11 : 9));
				} else if (strncmp(sym, "ajcb_", 5) == 0) {
					/* What C calls to reach a function of the program. */
					size_t len = strlen(sym + 5);
					if (len > 6 && strcmp(sym + 5 + len - 6, "_thunk") == 0) len -= 6;
					snprintf(name, sizeof name, "<callback %.*s>", (int)(len > 200 ? 200 : len), sym + 5);
					l->program = true;
				} else {
					snprintf(name, sizeof name, "%s", sym);
				}
			} else if (name[0] != '[' || file[0] == '\0') {
				snprintf(name, sizeof name, "[unknown]");
			}
		}
		l->glue = aj_prof_glue(sym);
		l->name = aj_prof_str(strs, name);
		l->sysname = aj_prof_str(strs, sym != NULL ? sym : name);
		l->file = aj_prof_str(strs, file);
		name[0] = '\0';
	}
#if defined(AJ_BT_ELF)
	free(fns);
	free(fr);
	if (open) aj_bt_close(&im);
#elif defined(AJ_OS_BT_LINES)
	free(fr);
#endif
}

/* One stack of a profile with its values. */
typedef struct aj_prof_sample {
	const uintptr_t *pcs;
	int n;
	int64_t v[4];
} aj_prof_sample;

typedef struct aj_prof_types {
	int nv;
	const char *type[4], *unit[4];
	const char *period_type, *period_unit;
	int64_t period;
	const char *default_type;
	int64_t time_ns, duration_ns;
} aj_prof_types;

static void aj_pb_value_type(aj_pb *out, int field, aj_prof_strs *strs, const char *type, const char *unit) {
	aj_pb m = { 0 };
	aj_pb_int(&m, 1, aj_prof_str(strs, type));
	aj_pb_int(&m, 2, aj_prof_str(strs, unit));
	aj_pb_data(out, field, m.p, m.len);
	out->mem |= m.mem;
	free(m.p);
}

/* Writes the samples to fd as a pprof profile: every address a
 * location, every function it resolved to a function with its name,
 * and one mapping, the executable, marked as already symbolised.
 * Returns 0 or an errno. */
static int aj_prof_write(int fd, const aj_prof_types *ty, const aj_prof_sample *samples, size_t nsamples) {
	size_t total = 0;
	for (size_t i = 0; i < nsamples; i++) total += (size_t)samples[i].n;
	uintptr_t *addrs = malloc((total + 1) * sizeof *addrs);
	if (addrs == NULL) return ENOMEM;
	size_t na = 0;
	for (size_t i = 0; i < nsamples; i++)
		for (int j = 0; j < samples[i].n; j++) addrs[na++] = samples[i].pcs[j];
	qsort(addrs, na, sizeof *addrs, aj_prof_cmp_addr);
	size_t nu = 0;
	for (size_t i = 0; i < na; i++)
		if (nu == 0 || addrs[nu - 1] != addrs[i]) addrs[nu++] = addrs[i];
	aj_prof_loc *locs = calloc(nu + 1, sizeof *locs);
	aj_prof_strs strs = { 0 };
	aj_pb out = { 0 }, m = { 0 }, sub = { 0 };
	uint64_t *func_of = NULL; /* by name's string index: the function id */
	int err = 0;
	if (locs == NULL) {
		err = ENOMEM;
		goto done;
	}
	aj_prof_str(&strs, ""); /* index 0 is the empty string */
	bool has_lines = false;
	aj_prof_symbolize(addrs, nu, locs, &strs, &has_lines);

	for (int i = 0; i < ty->nv; i++) aj_pb_value_type(&out, 1, &strs, ty->type[i], ty->unit[i]);
	for (size_t i = 0; i < nsamples; i++) {
		m.len = sub.len = 0;
		for (int j = 0; j < samples[i].n; j++) {
			const uintptr_t *at = bsearch(&samples[i].pcs[j], addrs, nu, sizeof *addrs, aj_prof_cmp_addr);
			if (locs[at - addrs].glue) continue;
			aj_pb_varint(&sub, (uint64_t)(at - addrs) + 1);
		}
		aj_pb_data(&m, 1, sub.p, sub.len);
		sub.len = 0;
		for (int j = 0; j < ty->nv; j++) aj_pb_varint(&sub, (uint64_t)samples[i].v[j]);
		aj_pb_data(&m, 2, sub.p, sub.len);
		aj_pb_data(&out, 2, m.p, m.len);
	}
	/* The mapping: the executable. */
	char exe[4096] = "";
#if defined(__linux__)
	ssize_t en = readlink("/proc/self/exe", exe, sizeof exe - 1);
	exe[en > 0 ? en : 0] = '\0';
#endif
	m.len = 0;
	aj_pb_int(&m, 1, 1);
	aj_pb_int(&m, 5, aj_prof_str(&strs, exe));
	aj_pb_int(&m, 7, 1);
	aj_pb_int(&m, 8, has_lines);
	aj_pb_int(&m, 9, has_lines);
	aj_pb_data(&out, 3, m.p, m.len);
	/* Functions, one a name, numbered as they are first met. */
	uint64_t nfunc = 0;
	func_of = calloc(strs.n + 1, sizeof *func_of);
	if (func_of == NULL || strs.mem) {
		err = ENOMEM;
		goto done;
	}
	for (size_t i = 0; i < nu; i++) {
		if (func_of[locs[i].name] == 0) {
			func_of[locs[i].name] = ++nfunc;
			m.len = 0;
			aj_pb_int(&m, 1, nfunc);
			aj_pb_int(&m, 2, locs[i].name);
			aj_pb_int(&m, 3, locs[i].sysname);
			aj_pb_int(&m, 4, locs[i].file);
			aj_pb_data(&out, 5, m.p, m.len);
		}
		locs[i].func = func_of[locs[i].name];
		m.len = sub.len = 0;
		aj_pb_int(&m, 1, i + 1);
		if (locs[i].addr >= AJ_SYN_MAX) {
			aj_pb_int(&m, 2, 1);
			aj_pb_int(&m, 3, locs[i].addr);
		}
		aj_pb_int(&sub, 1, locs[i].func);
		aj_pb_int(&sub, 2, (uint64_t)locs[i].line);
		aj_pb_data(&m, 4, sub.p, sub.len);
		aj_pb_data(&out, 4, m.p, m.len);
	}
	/* The strings these name must be interned before the table is
	 * written. */
	uint64_t pt = aj_prof_str(&strs, ty->period_type), pu = aj_prof_str(&strs, ty->period_unit);
	uint64_t dt = ty->default_type != NULL ? aj_prof_str(&strs, ty->default_type) : 0;
	for (size_t i = 0; i < strs.n; i++) aj_pb_data(&out, 6, strs.v[i], strlen(strs.v[i]));
	aj_pb_int(&out, 9, (uint64_t)ty->time_ns);
	aj_pb_int(&out, 10, (uint64_t)ty->duration_ns);
	m.len = 0;
	aj_pb_int(&m, 1, pt);
	aj_pb_int(&m, 2, pu);
	aj_pb_data(&out, 11, m.p, m.len);
	aj_pb_int(&out, 12, (uint64_t)ty->period);
	aj_pb_int(&out, 14, dt);
	if (out.mem || m.mem || sub.mem || strs.mem) {
		err = ENOMEM;
		goto done;
	}
	if (ftruncate(fd, 0) != 0 || lseek(fd, 0, SEEK_SET) < 0) {
		err = errno;
		goto done;
	}
	for (size_t off = 0; off < out.len;) {
		ssize_t w = write(fd, out.p + off, out.len - off);
		if (w < 0) {
			if (errno == EINTR) continue;
			err = errno;
			break;
		}
		off += (size_t)w;
	}
done:
	free(func_of);
	free(out.p);
	free(m.p);
	free(sub.p);
	aj_prof_strs_free(&strs);
	free(locs);
	free(addrs);
	return err;
}

static int aj_prof_open(const char *path) {
	int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
	return fd;
}

static void aj_prof_atexit(void) { aj_prof_flush(); }

static void aj_prof_at_exit(void) {
	if (aj_cpu.at_exit) return;
	aj_cpu.at_exit = true;
	atexit(aj_prof_atexit);
}

/* Starts sampling into the file at path, which is created now so that
 * a path that cannot be written is an error before anything is
 * measured. */
static int aj_prof_cpu_start_c(const char *path) {
#if !defined(AJ_UC)
	AJ_UNUSED(path);
	return ENOTSUP;
#else
	pthread_mutex_lock(&aj_prof_mu);
	if (atomic_load(&aj_cpu.on)) {
		pthread_mutex_unlock(&aj_prof_mu);
		return EBUSY;
	}
	if (strlen(path) >= sizeof aj_cpu.path) {
		pthread_mutex_unlock(&aj_prof_mu);
		return ENAMETOOLONG;
	}
	int fd = aj_prof_open(path);
	if (fd < 0) {
		int e = errno;
		pthread_mutex_unlock(&aj_prof_mu);
		return e;
	}
	for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
		if (aj_prof_thread_reset(pt)) continue;
		close(fd);
		pthread_mutex_unlock(&aj_prof_mu);
		return ENOMEM;
	}
	strcpy(aj_cpu.path, path);
	aj_cpu.fd = fd;
	aj_cpu.hz = 100;
	const char *env = getenv("ALJUNA_CPUPROFILE_HZ");
	if (env != NULL) {
		int v = atoi(env);
		if (v >= 1 && v <= 10000) aj_cpu.hz = v;
	}
	atomic_store(&aj_cpu.stray, 0);
	aj_prof_install();
	aj_prof_at_exit();
	aj_cpu.started = aj_now_ns();
	/* ALJUNA_CPUPROFILE_TIMER=process asks for the one process-wide
	 * timer where per-thread timers exist, to compare the two. */
	env = getenv("ALJUNA_CPUPROFILE_TIMER");
	aj_cpu.itimer = env != NULL && strcmp(env, "process") == 0;
	atomic_store(&aj_cpu.on, 1);
	for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); !aj_cpu.itimer && pt != NULL; pt = pt->next) {
		if (aj_prof_timer_arm(pt)) continue;
		aj_cpu.itimer = true;
		break;
	}
	if (aj_cpu.itimer) {
		for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) aj_prof_timer_disarm(pt);
		aj_prof_itimer(aj_cpu.hz);
	}
	pthread_mutex_unlock(&aj_prof_mu);
	return 0;
#endif
}

/* Stops sampling and writes the profile. */
int aj_prof_cpu_stop(void) {
	pthread_mutex_lock(&aj_prof_mu);
	if (!atomic_load(&aj_cpu.on)) {
		pthread_mutex_unlock(&aj_prof_mu);
		return 0;
	}
	atomic_store(&aj_cpu.on, 0);
	if (aj_cpu.itimer) aj_prof_itimer(0);
	size_t nsamples = 2;
	for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
		aj_prof_timer_disarm(pt);
		/* A handler that began before the flag fell finishes its sample. */
		for (int i = 0; i < 20000 && atomic_load(&pt->busy); i++) {
			struct timespec ts = { 0, 100000 };
			nanosleep(&ts, NULL);
		}
		for (size_t at = 0; at < pt->used; at += 3 + pt->arena[at + 2]) nsamples++;
		nsamples++;
	}
	int64_t period = 1000000000LL / aj_cpu.hz;
	aj_prof_types ty = {
		.nv = 2,
		.type = { "samples", "cpu" },
		.unit = { "count", "nanoseconds" },
		.period_type = "cpu",
		.period_unit = "nanoseconds",
		.period = period,
		.time_ns = aj_unix_ns() - (aj_now_ns() - aj_cpu.started),
		.duration_ns = aj_now_ns() - aj_cpu.started,
	};
	static const uintptr_t lost_pc[1] = { AJ_SYN_LOST }, other_pc[1] = { AJ_SYN_OTHER };
	aj_prof_sample *samples = calloc(nsamples, sizeof *samples);
	int err = ENOMEM;
	if (samples != NULL) {
		size_t n = 0;
		uint64_t lost = 0;
		for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
			for (size_t at = 0; at < pt->used; at += 3 + pt->arena[at + 2]) {
				samples[n].pcs = pt->arena + at + 3;
				samples[n].n = (int)pt->arena[at + 2];
				samples[n].v[0] = (int64_t)pt->arena[at + 1];
				samples[n].v[1] = (int64_t)pt->arena[at + 1] * period;
				n++;
			}
			lost += pt->lost;
		}
		uint64_t stray = atomic_load(&aj_cpu.stray);
		if (lost > 0) samples[n++] = (aj_prof_sample){ lost_pc, 1, { (int64_t)lost, (int64_t)lost * period } };
		if (stray > 0) samples[n++] = (aj_prof_sample){ other_pc, 1, { (int64_t)stray, (int64_t)stray * period } };
		err = aj_prof_write(aj_cpu.fd, &ty, samples, n);
		free(samples);
	}
	if (close(aj_cpu.fd) != 0 && err == 0) err = errno;
	aj_cpu.fd = -1;
	pthread_mutex_unlock(&aj_prof_mu);
	return err;
}

int aj_prof_cpu_start(const char *path, size_t len) {
	char *c = malloc(len + 1);
	if (c == NULL) return ENOMEM;
	memcpy(c, path, len);
	c[len] = '\0';
	int e = memchr(path, 0, len) != NULL ? EINVAL : aj_prof_cpu_start_c(c);
	free(c);
	return e;
}

/* --- the heap profile --- */

#define AJ_MEM_DEPTH 32

/* An allocation site: a stack, and what was sampled there. */
typedef struct aj_mem_site {
	uint64_t hash;
	int n;
	uintptr_t pcs[AJ_MEM_DEPTH];
	int64_t allocs, alloc_bytes, frees, free_bytes;
} aj_mem_site;

/* A sampled block that has not been released. */
typedef struct aj_mem_live {
	void *p;
	aj_mem_site *site;
	size_t size;
} aj_mem_live;

int aj_memprof_on;

static struct {
	pthread_mutex_t mu;
	int64_t rate;
	aj_mem_site **sites;
	size_t nsites, csites;
	aj_mem_live *live;
	size_t nlive, clive;
	char path[4096];
} aj_mem = { .mu = PTHREAD_MUTEX_INITIALIZER };

/* How many sampled blocks hash to each slot: a release looks here
 * first, without the lock, and nearly always finds zero. */
#define AJ_MEM_FILTER ((size_t)1 << 16)
static _Atomic uint32_t aj_mem_filter[AJ_MEM_FILTER];

static __thread int64_t aj_mem_next;
static __thread uint64_t aj_mem_rng;

static inline size_t aj_mem_hash(const void *p) {
	uint64_t h = (uint64_t)(uintptr_t)p * 0x9e3779b97f4a7c15ull;
	return (size_t)(h >> 20);
}

/* The natural logarithm of x/2^53 for 1 <= x <= 2^53, and e^-x for
 * x >= 0, each within 2e-7, far finer than sampling is: written out so
 * that the runtime asks nothing of libm that a program linked without
 * it would miss. */
static double aj_mem_ln53(uint64_t x) {
	int k = 63 - __builtin_clzll(x);
	double m = (double)x / (double)((uint64_t)1 << k); /* in [1, 2) */
	double z = (m - 1) / (m + 1), z2 = z * z;
	double ln_m = 2 * z * (1 + z2 * (1.0 / 3 + z2 * (1.0 / 5 + z2 * (1.0 / 7 + z2 * (1.0 / 9 + z2 * (1.0 / 11))))));
	return ln_m + (double)(k - 53) * 0.6931471805599453;
}

static double aj_mem_exp_neg(double x) {
	if (x > 40) return 0;
	double y = x / 1024;
	double e = 1 - y * (1 - y / 2 * (1 - y / 3 * (1 - y / 4)));
	for (int i = 0; i < 10; i++) e *= e;
	return e;
}

/* The bytes until the next sample: exponentially distributed around the
 * rate, as Go's are, so that every byte allocated is as likely as any
 * other to be the sampled one whatever rhythm the program allocates in. */
static int64_t aj_mem_interval(void) {
	if (aj_mem.rate <= 1) return 0;
	uint64_t x = aj_mem_rng;
	x ^= x << 13;
	x ^= x >> 7;
	x ^= x << 17;
	aj_mem_rng = x;
	double v = -aj_mem_ln53((x >> 11) | 1) * (double)aj_mem.rate;
	if (v > (double)aj_mem.rate * 32) v = (double)aj_mem.rate * 32;
	return (int64_t)v + 1;
}

static void aj_mem_live_put(aj_mem_live *tab, size_t cap, aj_mem_live e) {
	size_t i = aj_mem_hash(e.p) & (cap - 1);
	while (tab[i].p != NULL) i = (i + 1) & (cap - 1);
	tab[i] = e;
}

/* With the lock held: forgets a live block and counts its release. */
static void aj_mem_release_locked(void *p) {
	if (aj_mem.clive == 0) return;
	size_t cap = aj_mem.clive, i = aj_mem_hash(p) & (cap - 1);
	while (aj_mem.live[i].p != NULL && aj_mem.live[i].p != p) i = (i + 1) & (cap - 1);
	if (aj_mem.live[i].p == NULL) return;
	aj_mem.live[i].site->frees++;
	aj_mem.live[i].site->free_bytes += (int64_t)aj_mem.live[i].size;
	/* Close the gap so that later entries of the run stay findable. */
	size_t j = i;
	for (;;) {
		j = (j + 1) & (cap - 1);
		if (aj_mem.live[j].p == NULL) break;
		size_t home = aj_mem_hash(aj_mem.live[j].p) & (cap - 1);
		if ((j > i && (home <= i || home > j)) || (j < i && home <= i && home > j)) {
			aj_mem.live[i] = aj_mem.live[j];
			i = j;
		}
	}
	aj_mem.live[i].p = NULL;
	aj_mem.nlive--;
	atomic_fetch_sub(&aj_mem_filter[aj_mem_hash(p) & (AJ_MEM_FILTER - 1)], 1);
}

/* Called for every allocation while the profile is on: counts its bytes
 * down, and records the one that crosses the line. */
__attribute__((noinline)) void aj_memprof_alloc(void *p, size_t n) {
	if (p == NULL) return;
	if (aj_mem_rng == 0) {
		/* This thread's first allocation: its own sequence of intervals. */
		aj_mem_rng = ((uint64_t)(uintptr_t)&aj_mem_rng * 0x9e3779b97f4a7c15ull) ^ (uint64_t)aj_now_ns() | 1;
		aj_mem_next = aj_mem_interval();
	}
	int64_t left = aj_mem_next - (int64_t)n;
	if (left >= 0) {
		aj_mem_next = left;
		return;
	}
	aj_mem_next = aj_mem_interval();
	/* The stack, without this function and those it calls. */
	void *raw[AJ_MEM_DEPTH + 2];
	int nraw = aj_bt_capture(raw, AJ_MEM_DEPTH + 2);
#if defined(AJ_BT_FP)
	int skip = 1;
#else
	int skip = 2;
#endif
	aj_mem_site key;
	key.n = 0;
	for (int i = skip; i < nraw && key.n < AJ_MEM_DEPTH; i++) key.pcs[key.n++] = (uintptr_t)raw[i] - 1;
	if (key.n == 0) key.pcs[key.n++] = AJ_SYN_RUNTIME;
	key.hash = aj_prof_hash(key.pcs, key.n);
	pthread_mutex_lock(&aj_mem.mu);
	if ((aj_mem.nsites + 1) * 2 > aj_mem.csites) {
		size_t cap = aj_mem.csites ? aj_mem.csites * 2 : 1024;
		aj_mem_site **sites = calloc(cap, sizeof *sites);
		if (sites == NULL) goto out;
		for (size_t i = 0; i < aj_mem.csites; i++) {
			if (aj_mem.sites[i] == NULL) continue;
			size_t h = (size_t)(aj_mem.sites[i]->hash >> 20) & (cap - 1);
			while (sites[h] != NULL) h = (h + 1) & (cap - 1);
			sites[h] = aj_mem.sites[i];
		}
		free(aj_mem.sites);
		aj_mem.sites = sites;
		aj_mem.csites = cap;
	}
	size_t h = (size_t)(key.hash >> 20) & (aj_mem.csites - 1);
	aj_mem_site *site = NULL;
	for (; aj_mem.sites[h] != NULL; h = (h + 1) & (aj_mem.csites - 1)) {
		aj_mem_site *s = aj_mem.sites[h];
		if (s->hash == key.hash && s->n == key.n && memcmp(s->pcs, key.pcs, (size_t)key.n * sizeof(uintptr_t)) == 0) {
			site = s;
			break;
		}
	}
	if (site == NULL) {
		site = calloc(1, sizeof *site);
		if (site == NULL) goto out;
		site->hash = key.hash;
		site->n = key.n;
		memcpy(site->pcs, key.pcs, (size_t)key.n * sizeof(uintptr_t));
		aj_mem.sites[h] = site;
		aj_mem.nsites++;
	}
	if ((aj_mem.nlive + 1) * 2 > aj_mem.clive) {
		size_t cap = aj_mem.clive ? aj_mem.clive * 2 : 1024;
		aj_mem_live *live = calloc(cap, sizeof *live);
		if (live == NULL) goto out;
		for (size_t i = 0; i < aj_mem.clive; i++)
			if (aj_mem.live[i].p != NULL) aj_mem_live_put(live, cap, aj_mem.live[i]);
		free(aj_mem.live);
		aj_mem.live = live;
		aj_mem.clive = cap;
	}
	/* The address of a block released behind the profile's back (by C
	 * code) and handed out again. */
	aj_mem_release_locked(p);
	site->allocs++;
	site->alloc_bytes += (int64_t)n;
	aj_mem_live_put(aj_mem.live, aj_mem.clive, (aj_mem_live){ p, site, n });
	aj_mem.nlive++;
	atomic_fetch_add(&aj_mem_filter[aj_mem_hash(p) & (AJ_MEM_FILTER - 1)], 1);
out:
	pthread_mutex_unlock(&aj_mem.mu);
}

__attribute__((noinline)) void aj_memprof_free(void *p) {
	if (p == NULL || atomic_load_explicit(&aj_mem_filter[aj_mem_hash(p) & (AJ_MEM_FILTER - 1)], memory_order_relaxed) == 0) return;
	pthread_mutex_lock(&aj_mem.mu);
	aj_mem_release_locked(p);
	pthread_mutex_unlock(&aj_mem.mu);
}

void *aj_malloc_ext(size_t n) { return aj_malloc(n); }
void aj_free_ext(void *p) { aj_free(p); }

/* Writes the heap profile: for every site, what was allocated there
 * since the program began and what of it is still in use, each scaled
 * from the sampled blocks to an estimate of them all (a block of s bytes
 * is sampled with probability 1 - exp(-s/rate)). */
static int aj_prof_heap_write_c(const char *path, bool at_exit) {
	if (!aj_memprof_on) return ENOTSUP;
	int fd = aj_prof_open(path);
	if (fd < 0) return errno;
	pthread_mutex_lock(&aj_mem.mu);
	aj_prof_sample *samples = calloc(aj_mem.nsites + 1, sizeof *samples);
	aj_mem_site *copy = calloc(aj_mem.nsites + 1, sizeof *copy);
	size_t n = 0;
	if (samples != NULL && copy != NULL) {
		for (size_t i = 0; i < aj_mem.csites; i++) {
			aj_mem_site *s = aj_mem.sites[i];
			if (s == NULL || s->allocs == 0) continue;
			copy[n] = *s;
			double scale = 1;
			if (aj_mem.rate > 1) {
				double avg = (double)s->alloc_bytes / (double)s->allocs;
				scale = 1 / (1 - aj_mem_exp_neg(avg / (double)aj_mem.rate));
			}
			samples[n].pcs = copy[n].pcs;
			samples[n].n = s->n;
			samples[n].v[0] = (int64_t)((double)s->allocs * scale);
			samples[n].v[1] = (int64_t)((double)s->alloc_bytes * scale);
			samples[n].v[2] = (int64_t)((double)(s->allocs - s->frees) * scale);
			samples[n].v[3] = (int64_t)((double)(s->alloc_bytes - s->free_bytes) * scale);
			n++;
		}
	}
	pthread_mutex_unlock(&aj_mem.mu);
	int err = ENOMEM;
	if (samples != NULL && copy != NULL) {
		aj_prof_types ty = {
			.nv = 4,
			.type = { "alloc_objects", "alloc_space", "inuse_objects", "inuse_space" },
			.unit = { "count", "bytes", "count", "bytes" },
			.period_type = "space",
			.period_unit = "bytes",
			.period = aj_mem.rate,
			/* When the program ends it has let go of nearly everything:
			 * what it allocated is the thing to look at. */
			.default_type = at_exit ? "alloc_space" : "inuse_space",
			.time_ns = aj_unix_ns(),
		};
		err = aj_prof_write(fd, &ty, samples, n);
	}
	free(samples);
	free(copy);
	if (close(fd) != 0 && err == 0) err = errno;
	return err;
}

int aj_prof_heap_write(const char *path, size_t len) {
	char *c = malloc(len + 1);
	if (c == NULL) return ENOMEM;
	memcpy(c, path, len);
	c[len] = '\0';
	int e = memchr(path, 0, len) != NULL ? EINVAL : aj_prof_heap_write_c(c, false);
	free(c);
	return e;
}

/* Writes what is being profiled: at exit, and before a panic aborts. */
static void aj_prof_flush(void) {
	static _Atomic int once;
	if (!atomic_load(&aj_cpu.on) && !aj_memprof_on) return;
	if (atomic_exchange(&once, 1)) return;
	if (atomic_load(&aj_cpu.on)) {
		int e = aj_prof_cpu_stop();
		if (e != 0) fprintf(stderr, "aljuna: cannot write the CPU profile %s: %s\n", aj_cpu.path, strerror(e));
	}
	if (aj_memprof_on && aj_mem.path[0] != '\0') {
		int e = aj_prof_heap_write_c(aj_mem.path, true);
		if (e != 0) fprintf(stderr, "aljuna: cannot write the heap profile %s: %s\n", aj_mem.path, strerror(e));
	}
	atomic_store(&once, 0);
}

/* --- the task dump --- */

/* The slabs task stacks are cut from, newest first; added to under
 * aj_sched.mu, read by the dump without a lock. */
typedef struct aj_prof_slabs {
	struct aj_prof_slabs *next;
	char *base;
} aj_prof_slabs;

static _Atomic(aj_prof_slabs *) aj_prof_slab_list;

static void aj_prof_slab(char *base) {
	aj_prof_slabs *s = malloc(sizeof *s);
	if (s == NULL) return;
	s->base = base;
	s->next = atomic_load(&aj_prof_slab_list);
	atomic_store(&aj_prof_slab_list, s);
}

#define AJ_DUMP_DEPTH 48
#define AJ_DUMP_MAX 10000

/* A task as the dump found it, copied while nothing was running. */
typedef struct aj_dump_task {
	aj_task *t;
	void (*fn)(void *);
	void *wait_on;
	int state, wait, worker, foreign, n;
	bool is_main, fresh, scanned;
	uintptr_t pcs[AJ_DUMP_DEPTH];
} aj_dump_task;

#if !defined(AJ_BT_FP) && defined(__x86_64__) && defined(__linux__)
/* Without frame pointers a stack is read for what looks like return
 * addresses: words that point into the program's code just after a call
 * instruction. Every live frame's is found; so may be one left behind in
 * a part of a frame its function has not written yet. */
extern char __executable_start[] __attribute__((weak));
extern char etext[] __attribute__((weak));
#define AJ_DUMP_SCAN 1

static bool aj_dump_after_call(uintptr_t v) {
	uintptr_t lo = (uintptr_t)__executable_start, hi = (uintptr_t)etext;
	if (lo == 0 || hi <= lo || v < lo + 8 || v >= hi) return false;
	const uint8_t *p = (const uint8_t *)v;
	if (p[-5] == 0xe8) return true;                                  /* call rel32 */
	if (p[-2] == 0xff && (p[-1] & 0xf8) == 0xd0) return true;         /* call *%reg */
	if (p[-2] == 0xff && (p[-1] & 0xf8) == 0x10) return true;         /* call *(%reg) */
	if (p[-3] == 0xff && (p[-2] & 0xf8) == 0x50) return true;         /* call *disp8(%reg) */
	if (p[-6] == 0xff && ((p[-5] & 0xf8) == 0x90 || p[-5] == 0x15)) return true; /* call *disp32 */
	return false;
}

static int aj_dump_scan(uintptr_t sp, uintptr_t hi, uintptr_t *pcs, int n, int max) {
	sp = (sp + 7) & ~(uintptr_t)7;
	/* The scan reads words no frame has written yet, on purpose, and
	 * what it finds decides what is printed: under memcheck that is a
	 * use of uninitialised memory at every step after. It is told not
	 * to report here, and that the result is what it is. */
	if (aj_valgrind) (void)AJ_VALGRIND_REQUEST(0, AJ_VG_CHANGE_ERR_DISABLEMENT, 1, 0);
	for (uintptr_t p = sp; p + sizeof(uintptr_t) <= hi && n < max; p += sizeof(uintptr_t)) {
		uintptr_t v = *(const uintptr_t *)p;
		if (aj_dump_after_call(v)) pcs[n++] = v - 1;
	}
	if (aj_valgrind) {
		volatile int found = n;
		(void)AJ_VALGRIND_REQUEST(0, AJ_VG_MAKE_MEM_DEFINED, pcs, (size_t)max * sizeof *pcs);
		(void)AJ_VALGRIND_REQUEST(0, AJ_VG_MAKE_MEM_DEFINED, &found, sizeof found);
		n = found;
		(void)AJ_VALGRIND_REQUEST(0, AJ_VG_CHANGE_ERR_DISABLEMENT, -1, 0);
	}
	return n;
}
#endif

/* The stack of a task that is not running, from the context it saved
 * when it parked or yielded. Its stack does not change while the
 * workers are stopped, and only the stack is read. */
static void aj_dump_parked(aj_task *t, aj_dump_task *d) {
	uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(aj_task *);
	uintptr_t sp = AJ_CTX_SP(&t->ctx), fp, ret;
	if (sp < lo || sp > hi - sizeof(uintptr_t)) return;
#if defined(__aarch64__)
	ret = (uintptr_t)t->ctx.x30;
	fp = (uintptr_t)t->ctx.x29;
#else
	ret = *(const uintptr_t *)sp;
	fp = (uintptr_t)t->ctx.rbp;
	sp += sizeof(uintptr_t);
#endif
	if (ret == (uintptr_t)aj_task_entry) {
		d->fresh = true;
		return;
	}
	if (ret >= 4096) d->pcs[d->n++] = ret - 1;
#if defined(AJ_BT_FP)
	d->n = aj_prof_chain(fp, sp, hi, d->pcs, d->n, AJ_DUMP_DEPTH);
#elif defined(AJ_DUMP_SCAN)
	AJ_UNUSED(fp);
	d->n = aj_dump_scan(sp, hi, d->pcs, d->n, AJ_DUMP_DEPTH);
	d->scanned = true;
#else
	AJ_UNUSED(fp);
#endif
}

static void aj_dump_one(aj_task *t, aj_dump_task *d, bool walk) {
	memset(d, 0, offsetof(aj_dump_task, pcs));
	d->t = t;
	d->fn = t->fn;
	d->state = t->state;
	d->wait = t->wait;
	d->wait_on = t->wait_on;
	d->foreign = t->foreign;
	d->is_main = t->is_main;
	d->worker = -1;
	for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
		if (pt->kind != AJ_THR_WORKER || pt->w->current != t) continue;
		d->worker = pt->w->id;
		d->state = AJ_RUNNING;
		if (atomic_load(&pt->dump_ack) != atomic_load(&aj_dump.req)) return; /* not stopped: not looked at */
		for (int i = 0; i < pt->dump_n && d->n < AJ_DUMP_DEPTH; i++) d->pcs[d->n++] = pt->dump_pcs[i];
#if defined(AJ_DUMP_SCAN)
		uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(aj_task *);
		if (!t->swapping && pt->dump_sp >= lo && pt->dump_sp < hi) {
			d->n = aj_dump_scan(pt->dump_sp, hi, d->pcs, d->n > 0 ? 1 : 0, AJ_DUMP_DEPTH);
			d->scanned = true;
		}
#endif
		return;
	}
	if (walk && t->state != AJ_FINISHED) aj_dump_parked(t, d);
}

static bool aj_dump_active(void) { return atomic_load(&aj_dump.hold) != 0; }

static void aj_dump_puts(aj_pb *b, const char *s) { aj_pb_bytes(b, s, strlen(s)); }

/* Takes the dump: stops the workers, copies every task's state and
 * stack, lets them go, then resolves the addresses and prints. Runs on
 * the poller thread. While the workers are stopped (each inside its
 * signal handler, wherever it was) nothing here takes a lock or
 * allocates from the C library: one of them may be holding either. */
static void aj_dump_run(void) {
	/* The process is ending: its workers are leaving, to be joined,
	 * and a thread that is gone is not to be signalled. */
	if (aj_stopping()) return;
	pthread_mutex_lock(&aj_prof_mu);
	aj_prof_install();
	pthread_mutex_unlock(&aj_prof_mu);
	int req = atomic_load(&aj_dump.req) + 1;
	atomic_store(&aj_dump.hold, req);
	atomic_store(&aj_dump.req, req);
	int nworkers = 0, stopped = 0;
	for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
		if (pt->kind != AJ_THR_WORKER) continue;
		nworkers++;
		pthread_kill(pt->th, SIGPROF);
	}
	for (int spin = 0; spin < 20000; spin++) {
		stopped = 0;
		for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next)
			if (pt->kind == AJ_THR_WORKER && atomic_load(&pt->dump_ack) == req) stopped++;
		if (stopped >= nworkers) break;
		struct timespec ts = { 0, 100000 };
		nanosleep(&ts, NULL);
	}
	/* A worker that did not answer (C code that blocks the signal) is
	 * still running tasks, so no stack but those of the stopped workers'
	 * own tasks can be read. */
	bool all = stopped >= nworkers;
	aj_size size = aj_sched.stack_size;
	size_t count = aj_main_task_ptr != NULL ? 1 : 0;
	if (all) {
		for (aj_prof_slabs *s = atomic_load(&aj_prof_slab_list); s != NULL; s = s->next)
			for (int i = 0; i < AJ_STACK_SLAB; i++)
				if (*AJ_STACK_OWNER(s->base + (aj_size)i * size, size) != NULL) count++;
	} else {
		count += (size_t)nworkers;
	}
	size_t kept = count < AJ_DUMP_MAX ? count : AJ_DUMP_MAX, n = 0;
	aj_dump_task *tasks = aj_prof_map((kept + 1) * sizeof *tasks);
	if (tasks != NULL) {
		if (aj_main_task_ptr != NULL && aj_main_task_ptr->state != AJ_FINISHED) aj_dump_one(aj_main_task_ptr, &tasks[n++], all);
		if (all) {
			for (aj_prof_slabs *s = atomic_load(&aj_prof_slab_list); s != NULL; s = s->next) {
				for (int i = 0; i < AJ_STACK_SLAB && n < kept; i++) {
					aj_task *t = *AJ_STACK_OWNER(s->base + (aj_size)i * size, size);
					if (t != NULL && t != aj_main_task_ptr) aj_dump_one(t, &tasks[n++], true);
				}
			}
		} else {
			for (aj_prof_thread *pt = atomic_load(&aj_prof_threads); pt != NULL; pt = pt->next) {
				if (pt->kind != AJ_THR_WORKER || atomic_load(&pt->dump_ack) != req || n >= kept) continue;
				aj_task *t = pt->w->current;
				if (t != NULL && t != aj_main_task_ptr) aj_dump_one(t, &tasks[n++], false);
			}
		}
	}
	atomic_store(&aj_dump.hold, 0);

	/* The world runs again: resolve and print. */
	aj_pb out = { 0 };
	char line[1024];
	if (tasks == NULL) {
		aj_dump_puts(&out, "task dump: out of memory\n");
	} else {
		size_t total = 0;
		for (size_t i = 0; i < n; i++) total += (size_t)tasks[i].n;
		uintptr_t *addrs = malloc((total + 1) * sizeof *addrs);
		aj_prof_loc *locs = NULL;
		aj_prof_strs strs = { 0 };
		size_t nu = 0;
		if (addrs != NULL) {
			size_t na = 0;
			for (size_t i = 0; i < n; i++)
				for (int j = 0; j < tasks[i].n; j++) addrs[na++] = tasks[i].pcs[j];
			qsort(addrs, na, sizeof *addrs, aj_prof_cmp_addr);
			for (size_t i = 0; i < na; i++)
				if (nu == 0 || addrs[nu - 1] != addrs[i]) addrs[nu++] = addrs[i];
			locs = calloc(nu + 1, sizeof *locs);
			bool has_lines;
			aj_prof_str(&strs, "");
			if (locs != NULL) aj_prof_symbolize(addrs, nu, locs, &strs, &has_lines);
		}
		nworkers = aj_sched.nworkers;
		snprintf(line, sizeof line, "task dump: %zu task%s, %d worker%s%s\n", count, count == 1 ? "" : "s", nworkers, nworkers == 1 ? "" : "s",
			all ? "" : " (a worker did not stop: only running tasks are shown)");
		aj_dump_puts(&out, line);
		bool scanned = false;
		for (size_t i = 0; i < n; i++) {
			aj_dump_task *d = &tasks[i];
			char what[160];
			unsigned long on = (unsigned long)(uintptr_t)d->wait_on;
			if (d->state == AJ_RUNNING) {
				if (d->foreign > 0) snprintf(what, sizeof what, "in a foreign call on worker %d", d->worker);
				else snprintf(what, sizeof what, "running on worker %d", d->worker);
			} else if (d->state == AJ_RUNNABLE) {
				snprintf(what, sizeof what, d->fresh ? "runnable, not started" : "runnable");
			} else if (d->state == AJ_PARKED) {
				switch (d->wait) {
				case AJ_WAIT_CHAN_SEND: snprintf(what, sizeof what, "chan send on %p", d->wait_on); break;
				case AJ_WAIT_CHAN_RECV: snprintf(what, sizeof what, "chan receive on %p", d->wait_on); break;
				case AJ_WAIT_SELECT: snprintf(what, sizeof what, "select on %lu channel operation%s", on, on == 1 ? "" : "s"); break;
				case AJ_WAIT_FOREVER: snprintf(what, sizeof what, "select with no cases"); break;
				case AJ_WAIT_SLEEP: snprintf(what, sizeof what, "sleep"); break;
				case AJ_WAIT_FD: snprintf(what, sizeof what, "descriptor %lu, to %s", on >> 2, (on & AJ_WAIT_WRITE) ? "write" : "read"); break;
				case AJ_WAIT_WG: snprintf(what, sizeof what, "WaitGroup wait on %p", d->wait_on); break;
				case AJ_WAIT_MUTEX: snprintf(what, sizeof what, "mutex lock on %p", d->wait_on); break;
				default: snprintf(what, sizeof what, "parked"); break;
				}
			} else {
				snprintf(what, sizeof what, "finished");
			}
			snprintf(line, sizeof line, "\ntask %zu%s [%s]:\n", i + 1, d->is_main ? " (main)" : "", what);
			aj_dump_puts(&out, line);
			int shown = 0;
			for (int j = 0; j < d->n && locs != NULL; j++) {
				const uintptr_t *at = bsearch(&d->pcs[j], addrs, nu, sizeof *addrs, aj_prof_cmp_addr);
				const aj_prof_loc *l = &locs[at - addrs];
				if (!l->program) continue;
				const char *file = strs.v[l->file];
				size_t flen = strlen(file);
				if (l->line > 0 && flen > 3 && strcmp(file + flen - 3, ".aj") == 0) snprintf(line, sizeof line, "  at %s (%s:%d)\n", strs.v[l->name], file, l->line);
				else snprintf(line, sizeof line, "  at %s\n", strs.v[l->name]);
				aj_dump_puts(&out, line);
				shown++;
			}
			if (shown > 0 && d->scanned) scanned = true;
			if (shown == 0 && d->fresh) aj_dump_puts(&out, "  (not started)\n");
		}
		if (count > n) {
			snprintf(line, sizeof line, "\n... and %zu more tasks\n", count - n);
			aj_dump_puts(&out, line);
		}
		if (scanned) aj_dump_puts(&out, "\n(built without frame pointers: the frames were found by scanning each stack, and a function that already returned may be among them; build with -profile or -g for exact stacks)\n");
		aj_prof_strs_free(&strs);
		free(locs);
		free(addrs);
		munmap(tasks, (kept + 1) * sizeof *tasks);
	}
	if (out.p != NULL) {
		pthread_mutex_lock(&aj_print_mu);
		aj_write_raw(2, (const char *)out.p, out.len);
		pthread_mutex_unlock(&aj_print_mu);
	}
	free(out.p);
	atomic_store(&aj_dump.done, req);
}

/* The poller woke for the dump's pipe. */
static void aj_prof_poll_event(void) {
	char buf[64];
	while (read(aj_dump.pipe[0], buf, sizeof buf) > 0) {
	}
	aj_dump_run();
}

static void aj_dump_signal(int signo) {
	AJ_UNUSED(signo);
	int saved = errno;
	if (aj_dump.pipe[1] >= 0 && write(aj_dump.pipe[1], "q", 1) < 0) {
		/* A full pipe already holds a request. */
	}
	errno = saved;
}

/* runtime.dump_tasks: asks for a dump and waits until it is printed. */
void aj_dump_tasks(void) {
	if (aj_dump.pipe[1] < 0) return;
	int before = atomic_load(&aj_dump.done);
	if (write(aj_dump.pipe[1], "q", 1) < 0) return;
	for (int i = 0; i < 100000 && atomic_load(&aj_dump.done) == before; i++) {
		struct timespec ts = { 0, 200000 };
		nanosleep(&ts, NULL);
	}
}

/* Called once the scheduler exists and before the first task runs:
 * reads the environment, and makes the dump's signal wake the poller. */
static void aj_prof_init(void) {
	const char *env = getenv("ALJUNA_TASKDUMP");
	int signo = SIGQUIT;
	if (env != NULL) {
		if (strcmp(env, "0") == 0 || strcmp(env, "off") == 0 || env[0] == '\0') signo = 0;
		else if (strcmp(env, "QUIT") == 0) signo = SIGQUIT;
		else if (strcmp(env, "USR1") == 0) signo = SIGUSR1;
		else if (strcmp(env, "USR2") == 0) signo = SIGUSR2;
#if defined(SIGINFO)
		else if (strcmp(env, "INFO") == 0) signo = SIGINFO;
#endif
		else signo = atoi(env);
		if (signo < 0 || signo == SIGPROF || signo == SIGKILL || signo == SIGSTOP) signo = 0;
	}
	if (pipe(aj_dump.pipe) == 0) {
		aj_set_nonblock(aj_dump.pipe[0]);
		aj_set_nonblock(aj_dump.pipe[1]);
		bool armed = aj_os_poll_watch(aj_dump.pipe[0], AJ_POLL_DUMP);
		if (!armed) {
			close(aj_dump.pipe[0]);
			close(aj_dump.pipe[1]);
			aj_dump.pipe[0] = aj_dump.pipe[1] = -1;
		}
	} else {
		aj_dump.pipe[0] = aj_dump.pipe[1] = -1;
	}
	if (signo != 0 && aj_dump.pipe[1] >= 0) {
		struct sigaction sa;
		memset(&sa, 0, sizeof sa);
		sa.sa_handler = aj_dump_signal;
		sa.sa_flags = SA_RESTART;
		sigemptyset(&sa.sa_mask);
		if (sigaction(signo, &sa, NULL) == 0) aj_dump.signo = signo;
	}
	env = getenv("ALJUNA_MEMPROFILE");
	if (env != NULL && env[0] != '\0' && strlen(env) < sizeof aj_mem.path) {
		strcpy(aj_mem.path, env);
		aj_mem.rate = 512 * 1024;
		const char *rate = getenv("ALJUNA_MEMPROFILE_RATE");
		if (rate != NULL && atoll(rate) > 0) aj_mem.rate = atoll(rate);
		aj_prof_at_exit();
		aj_memprof_on = 1;
	}
	env = getenv("ALJUNA_CPUPROFILE");
	if (env != NULL && env[0] != '\0') {
		int e = aj_prof_cpu_start_c(env);
		if (e != 0) fprintf(stderr, "aljuna: cannot take the CPU profile %s: %s\n", env, strerror(e));
	}
}
#endif /* AJ_OS_NO_PROFILER */

/* ---- debugger support (internal/debugger) -------------------------------
 * What the gdb and lldb scripts cannot read from debug information,
 * because it is a macro or an enumerator of an anonymous enum: the
 * version of this table, the number of stacks in a slab, the states of a
 * task, the things a parked task waits on, in the order the scripts name
 * them, and the kind of a worker thread. Nothing in the runtime reads it.
 * A change to the structures the scripts walk (aj_task, aj_worker,
 * aj_ctx, the stack slabs and their owner word, aj_prof_thread) or to
 * this table bumps the version here and in aljuna_core.py. Version 2:
 * a worker's queues are an aj_proc, an aj_worker is a thread, and the
 * threads are found through aj_prof_threads alone. */
__attribute__((used)) const int aj_debug_layout[16] = {
	2,
	AJ_STACK_SLAB,
	AJ_RUNNABLE, AJ_RUNNING, AJ_PARKED, AJ_FINISHED,
	AJ_WAIT_NONE, AJ_WAIT_CHAN_SEND, AJ_WAIT_CHAN_RECV, AJ_WAIT_SELECT, AJ_WAIT_FOREVER,
	AJ_WAIT_SLEEP, AJ_WAIT_FD, AJ_WAIT_WG, AJ_WAIT_MUTEX,
	AJ_THR_WORKER,
};
/* ---- end of debugger support ------------------------------------------ */
