#include "aj.h"

#include <inttypes.h>
#include <stdatomic.h>
#include <math.h>
#include <time.h>
#include <sys/mman.h>
#include <sys/time.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <arpa/inet.h>
#include <netdb.h>
/* The poller below is epoll on Linux and kqueue everywhere else; a
 * system with neither is told so here, not by a missing header. */
#if defined(__linux__)
#include <sys/epoll.h>
#elif defined(__APPLE__) || defined(__OpenBSD__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__DragonFly__)
#include <sys/event.h>
#else
#error "aljunalang runtime: no readiness poller for this system (epoll on Linux, kqueue on macOS and the BSDs)"
#endif

int aj_argc;
char **aj_argv;
static uint32_t aj_rand_state = 0x9e3779b9u;
static pthread_mutex_t aj_print_mu = PTHREAD_MUTEX_INITIALIZER;

void aj_init(int argc, char **argv) {
	aj_argc = argc;
	aj_argv = argv;
	/* A write to a closed pipe or socket reports EPIPE instead of
	 * ending the process. */
	signal(SIGPIPE, SIG_IGN);
	const char *seed = getenv("ALJUNA_SEED");
	if (seed != NULL) {
		uint32_t v = (uint32_t)strtoul(seed, NULL, 10);
		if (v != 0) aj_rand_state = v;
	}
}

static void aj_unwind(void);
static void aj_backtrace(void);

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

static void aj_print_fd(int fd, aj_string s) {
	char buf[4096];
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
	if (sb->len + extra <= sb->cap) return;
	aj_size cap = sb->cap ? sb->cap * 2 : 64;
	while (cap < sb->len + extra) cap *= 2;
	sb->data = realloc(sb->data, cap);
	if (sb->data == NULL) aj_panic_cstr("out of memory");
	sb->cap = cap;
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

aj_string aj_sb_into_string(aj_sb *sb) {
	aj_string s = aj_str_from(sb->data ? sb->data : "", sb->len);
	free(sb->data);
	sb->data = NULL;
	sb->len = sb->cap = 0;
	return s;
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

#if defined(__APPLE__)
#define AJ_SYM(x) "_" #x
#else
#define AJ_SYM(x) #x
#endif

typedef struct aj_ctx {
#if defined(__aarch64__)
	uint64_t x19_x28[10]; /* 0   */
	uint64_t x29;         /* 80  */
	uint64_t x30;         /* 88  */
	uint64_t sp;          /* 96  */
	uint64_t d8_d15[8];   /* 104 */
#elif defined(__x86_64__)
	uint64_t rbx, rbp, r12, r13, r14, r15; /* 0..40 */
	uint64_t rsp;                          /* 48    */
#else
#error "aljunalang runtime: unsupported architecture"
#endif
} aj_ctx;

/* void aj_ctx_switch(aj_ctx *from, aj_ctx *to): saves the callee-saved
 * state into from, restores to, and continues there. */
void aj_ctx_switch(aj_ctx *from, aj_ctx *to);

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_ctx_switch) "\n"
	".p2align 2\n"
	AJ_SYM(aj_ctx_switch) ":\n"
	"	stp x19, x20, [x0, #0]\n"
	"	stp x21, x22, [x0, #16]\n"
	"	stp x23, x24, [x0, #32]\n"
	"	stp x25, x26, [x0, #48]\n"
	"	stp x27, x28, [x0, #64]\n"
	"	stp x29, x30, [x0, #80]\n"
	"	mov x9, sp\n"
	"	str x9, [x0, #96]\n"
	"	stp d8, d9, [x0, #104]\n"
	"	stp d10, d11, [x0, #120]\n"
	"	stp d12, d13, [x0, #136]\n"
	"	stp d14, d15, [x0, #152]\n"
	"	ldp x19, x20, [x1, #0]\n"
	"	ldp x21, x22, [x1, #16]\n"
	"	ldp x23, x24, [x1, #32]\n"
	"	ldp x25, x26, [x1, #48]\n"
	"	ldp x27, x28, [x1, #64]\n"
	"	ldp x29, x30, [x1, #80]\n"
	"	ldr x9, [x1, #96]\n"
	"	mov sp, x9\n"
	"	ldp d8, d9, [x1, #104]\n"
	"	ldp d10, d11, [x1, #120]\n"
	"	ldp d12, d13, [x1, #136]\n"
	"	ldp d14, d15, [x1, #152]\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_ctx_switch) "\n"
	".p2align 4\n"
	AJ_SYM(aj_ctx_switch) ":\n"
	"	movq %rbx, 0(%rdi)\n"
	"	movq %rbp, 8(%rdi)\n"
	"	movq %r12, 16(%rdi)\n"
	"	movq %r13, 24(%rdi)\n"
	"	movq %r14, 32(%rdi)\n"
	"	movq %r15, 40(%rdi)\n"
	"	movq %rsp, 48(%rdi)\n"
	"	movq 0(%rsi), %rbx\n"
	"	movq 8(%rsi), %rbp\n"
	"	movq 16(%rsi), %r12\n"
	"	movq 24(%rsi), %r13\n"
	"	movq 32(%rsi), %r14\n"
	"	movq 40(%rsi), %r15\n"
	"	movq 48(%rsi), %rsp\n"
	"	ret\n");
#endif

/* void aj_call_on_stack(void *sp, void (*fn)(void *), void *arg): calls
 * fn(arg) with the stack pointer at sp (16-byte aligned) and returns on
 * the original stack. The frame pointer, callee-saved, carries the
 * original stack pointer across the call. */
void aj_call_on_stack(void *sp, void (*fn)(void *), void *arg);

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_call_on_stack) "\n"
	".p2align 2\n"
	AJ_SYM(aj_call_on_stack) ":\n"
	"	stp x29, x30, [sp, #-16]!\n"
	"	mov x29, sp\n"
	"	mov sp, x0\n"
	"	mov x0, x2\n"
	"	blr x1\n"
	"	mov sp, x29\n"
	"	ldp x29, x30, [sp], #16\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_call_on_stack) "\n"
	".p2align 4\n"
	AJ_SYM(aj_call_on_stack) ":\n"
	"	pushq %rbp\n"
	"	movq %rsp, %rbp\n"
	"	movq %rdi, %rsp\n"
	"	movq %rdx, %rdi\n"
	"	callq *%rsi\n"
	"	movq %rbp, %rsp\n"
	"	popq %rbp\n"
	"	ret\n");
#endif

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

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_stack_strip) "\n"
	".p2align 2\n"
	AJ_SYM(aj_stack_strip) ":\n"
	"	stp x29, x30, [sp, #-80]!\n"
	"	mov x29, sp\n"
	"	stp x9, x10, [sp, #16]\n"
	"	stp x11, x12, [sp, #32]\n"
	"	stp x13, x14, [sp, #48]\n"
	"	str x15, [sp, #64]\n"
	"	add x0, sp, #80\n"
	"	bl " AJ_SYM(aj_stack_strip_c) "\n"
	"	ldp x9, x10, [sp, #16]\n"
	"	ldp x11, x12, [sp, #32]\n"
	"	ldp x13, x14, [sp, #48]\n"
	"	ldr x15, [sp, #64]\n"
	"	ldp x29, x30, [sp], #80\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " AJ_SYM(aj_stack_strip) "\n"
	".p2align 4\n"
	AJ_SYM(aj_stack_strip) ":\n"
	"	pushq %rbp\n"
	"	movq %rsp, %rbp\n"
	"	pushq %rcx\n"
	"	pushq %rdx\n"
	"	pushq %rsi\n"
	"	pushq %rdi\n"
	"	pushq %r8\n"
	"	pushq %r9\n"
	"	pushq %r10\n"
	"	pushq %r11\n"
	"	andq $-16, %rsp\n"
	"	leaq 16(%rbp), %rdi\n"
	"	callq " AJ_SYM(aj_stack_strip_c) "\n"
	"	leaq -64(%rbp), %rsp\n"
	"	popq %r11\n"
	"	popq %r10\n"
	"	popq %r9\n"
	"	popq %r8\n"
	"	popq %rdi\n"
	"	popq %rsi\n"
	"	popq %rdx\n"
	"	popq %rcx\n"
	"	popq %rbp\n"
	"	ret\n");
#endif

/* ------------------------------------------------------------------ */
/* Tasks                                                               */

enum { AJ_RUNNABLE, AJ_RUNNING, AJ_PARKED, AJ_FINISHED };

typedef struct aj_timer {
	int64_t deadline;
	aj_task *task;
	struct aj_timer *next;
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
};

#define AJ_LOCAL_CAP 256

typedef struct aj_worker {
	aj_ctx ctx;
	aj_task *current;
	int id;
	/* The task readied last by the running task: run next, on this very
	 * thread, so a hand-off between two tasks never leaves the core. Owner
	 * only. */
	aj_task *runnext;
	uint32_t tick;        /* scheduling turns, for the fairness checks */
	/* A ring of runnable tasks; stealers take from it under mu. */
	pthread_mutex_t mu;
	aj_task *local[AJ_LOCAL_CAP];
	uint32_t head, tail;
	uint32_t rng;
	bool spinning; /* counted in aj_sched.spinning */
	/* A few stacks of finished tasks, reused without the global lock. */
	void *stacks[16];
	int nstacks;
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

/* Larger stacks kept mapped for the next task that asks for one. */
#define AJ_BIG_POOL 16

static struct {
	pthread_mutex_t mu;
	pthread_cond_t cv;
	aj_task *head, *tail; /* the global queue */
	_Atomic int idle;     /* workers parked on cv */
	_Atomic int spinning; /* workers looking for work after a wake-up */
	int wakes;            /* wake-ups signalled but not yet taken by a woken worker */
	int nworkers;
	aj_worker **workers;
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

/* Wakes one parked worker when nobody is already looking for work. */
static void aj_wake_one(void) {
	/* Unlocked hints: a stale read only delays a wake-up, and a worker
	 * about to park re-checks the global queue under the lock. */
	if (atomic_load_explicit(&aj_sched.idle, memory_order_acquire) == 0) return;
	if (atomic_load_explicit(&aj_sched.spinning, memory_order_acquire) > 0) return;
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.idle > 0 && aj_sched.spinning == 0) {
		aj_sched.spinning++;
		aj_sched.wakes++;
		pthread_cond_signal(&aj_sched.cv);
	}
	pthread_mutex_unlock(&aj_sched.mu);
}

/* A woken worker that found work stops spinning, and hands the baton on
 * when there may be more. */
static void aj_stop_spinning(aj_worker *w, bool more) {
	if (!w->spinning) return;
	w->spinning = false;
	atomic_fetch_sub_explicit(&aj_sched.spinning, 1, memory_order_acq_rel);
	if (more) aj_wake_one();
}

static void aj_global_push(aj_task *t) {
	pthread_mutex_lock(&aj_sched.mu);
	aj_global_push_locked(t);
	pthread_mutex_unlock(&aj_sched.mu);
	aj_wake_one();
}

/* Pushes onto the worker's ring; when it is full, half moves to the
 * global queue so stealers and idle workers can find it. */
static void aj_local_push(aj_worker *w, aj_task *t) {
	pthread_mutex_lock(&w->mu);
	if (w->tail - w->head == AJ_LOCAL_CAP) {
		uint32_t n = AJ_LOCAL_CAP / 2;
		pthread_mutex_lock(&aj_sched.mu);
		for (uint32_t i = 0; i < n; i++) aj_global_push_locked(w->local[(w->head++) % AJ_LOCAL_CAP]);
		pthread_mutex_unlock(&aj_sched.mu);
		pthread_mutex_unlock(&w->mu);
		aj_wake_one();
		pthread_mutex_lock(&w->mu);
	}
	w->local[(w->tail++) % AJ_LOCAL_CAP] = t;
	pthread_mutex_unlock(&w->mu);
}

static aj_task *aj_local_pop(aj_worker *w) {
	pthread_mutex_lock(&w->mu);
	aj_task *t = NULL;
	if (w->tail != w->head) t = w->local[(w->head++) % AJ_LOCAL_CAP];
	pthread_mutex_unlock(&w->mu);
	return t;
}

/* Takes half of a victim's ring into w's; returns one to run. */
static aj_task *aj_steal(aj_worker *w, aj_worker *victim) {
	pthread_mutex_lock(&victim->mu);
	uint32_t n = (victim->tail - victim->head + 1) / 2;
	if (n == 0) {
		pthread_mutex_unlock(&victim->mu);
		return NULL;
	}
	aj_task *first = victim->local[(victim->head++) % AJ_LOCAL_CAP];
	pthread_mutex_lock(&w->mu);
	for (uint32_t i = 1; i < n && w->tail - w->head < AJ_LOCAL_CAP; i++)
		w->local[(w->tail++) % AJ_LOCAL_CAP] = victim->local[(victim->head++) % AJ_LOCAL_CAP];
	pthread_mutex_unlock(&w->mu);
	pthread_mutex_unlock(&victim->mu);
	return first;
}

static void aj_ready(aj_task *t) {
	t->state = AJ_RUNNABLE;
	aj_worker *w = aj_cur_worker;
	if (w == NULL) {
		/* From the poller or timer thread. */
		aj_global_push(t);
		return;
	}
	aj_task *old = w->runnext;
	w->runnext = t;
	if (old != NULL) aj_local_push(w, old);
	/* Someone else can take the displaced task, or steal later. */
	aj_wake_one();
}

/* Finds the next task for w: its next slot, its ring, the global queue,
 * then other workers' rings; spins briefly, then parks. */
static aj_task *aj_next_task(aj_worker *w) {
	int spins = 0;
	/* Fairness, as Go keeps it: tasks that hand work to each other
	 * through channels refill the next slot for ever, so now and then
	 * the global queue, where the timer and the poller put what they
	 * wake, and the ring are served first. */
	w->tick++;
	if (w->tick % 61 == 0 && aj_sched.head != NULL) {
		pthread_mutex_lock(&aj_sched.mu);
		aj_task *g = aj_global_pop_locked();
		pthread_mutex_unlock(&aj_sched.mu);
		if (g != NULL) return g;
	}
	if (w->tick % 31 == 0 && w->runnext != NULL && w->tail != w->head) {
		aj_task *displaced = w->runnext;
		w->runnext = NULL;
		aj_local_push(w, displaced);
	}
	for (;;) {
		aj_task *t = w->runnext;
		if (t != NULL) {
			w->runnext = NULL;
			aj_stop_spinning(w, w->tail != w->head);
			return t;
		}
		if ((t = aj_local_pop(w)) != NULL) {
			aj_stop_spinning(w, w->tail != w->head);
			return t;
		}
		if (aj_sched.head != NULL) { /* unlocked hint; the pop re-checks */
			pthread_mutex_lock(&aj_sched.mu);
			t = aj_global_pop_locked();
			if (t != NULL) {
				/* Bring a batch along so the next few are local. */
				pthread_mutex_lock(&w->mu);
				for (int i = 0; i < 32 && aj_sched.head != NULL && w->tail - w->head < AJ_LOCAL_CAP; i++)
					w->local[(w->tail++) % AJ_LOCAL_CAP] = aj_global_pop_locked();
				pthread_mutex_unlock(&w->mu);
				bool more = aj_sched.head != NULL;
				pthread_mutex_unlock(&aj_sched.mu);
				aj_stop_spinning(w, true);
				if (more) aj_wake_one();
				return t;
			}
			pthread_mutex_unlock(&aj_sched.mu);
		}
		for (int i = 0; i < aj_sched.nworkers; i++) {
			w->rng = w->rng * 1664525u + 1013904223u;
			aj_worker *v = aj_sched.workers[(w->rng >> 16) % (uint32_t)aj_sched.nworkers];
			if (v == w || v->tail == v->head) continue;
			if ((t = aj_steal(w, v)) != NULL) {
				aj_stop_spinning(w, w->tail != w->head);
				return t;
			}
		}
		if (spins < 50) {
			spins++;
			sched_yield();
			continue;
		}
		/* Nothing anywhere: park until a push wakes a worker. */
		pthread_mutex_lock(&aj_sched.mu);
		if (aj_sched.head != NULL) {
			pthread_mutex_unlock(&aj_sched.mu);
			continue;
		}
		if (w->spinning) {
			w->spinning = false;
			aj_sched.spinning--;
		}
		aj_sched.idle++;
		pthread_cond_wait(&aj_sched.cv, &aj_sched.mu);
		aj_sched.idle--;
		/* The waker counted one spinning worker per signal; a worker
		 * woken without one (a spurious wake-up, as after a signal
		 * handler ran on this thread) looks around without being
		 * counted, or the count would drift and wake-ups be lost. */
		if (aj_sched.wakes > 0) {
			aj_sched.wakes--;
			w->spinning = true;
		} else {
			w->spinning = false;
		}
		pthread_mutex_unlock(&aj_sched.mu);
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

static void aj_stack_release(void *stack, aj_size size) {
#if defined(MADV_FREE)
	madvise(stack, size, MADV_FREE);
#elif defined(MADV_DONTNEED)
	madvise(stack, size, MADV_DONTNEED);
#endif
}

static int aj_stack_flags(void) {
	int flags = MAP_PRIVATE | MAP_ANONYMOUS;
#ifdef MAP_STACK
	/* OpenBSD refuses a stack pointer outside a MAP_STACK mapping. */
	flags |= MAP_STACK;
#endif
	return flags;
}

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
	char *m = mmap(NULL, size + align, PROT_READ | PROT_WRITE, aj_stack_flags(), -1, 0);
	if (m == MAP_FAILED) aj_panic_cstr("cannot allocate a task stack");
	char *s = (char *)(((uintptr_t)m + align - 1) & ~(uintptr_t)(align - 1));
	/* Keep exactly the stack, so that unmapping it later is exact too. */
	if (s > m) munmap(m, (aj_size)(s - m));
	if (s + size < m + size + align) munmap(s + size, (aj_size)((m + size + align) - (s + size)));
	return s;
}

static void aj_big_stack_free(void *stack, aj_size size) {
	/* Released before it is listed: once listed it may be taken. */
	aj_stack_release(stack, size);
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.nbig < AJ_BIG_POOL) {
		aj_sched.big[aj_sched.nbig].stack = stack;
		aj_sched.big[aj_sched.nbig].size = size;
		aj_sched.nbig++;
		pthread_mutex_unlock(&aj_sched.mu);
		return;
	}
	pthread_mutex_unlock(&aj_sched.mu);
	munmap(stack, size);
}

static void *aj_stack_alloc(aj_size size) {
	if (size != aj_sched.stack_size) return aj_big_stack_alloc(size);
	aj_worker *w = aj_cur_worker;
	if (w != NULL && w->nstacks > 0) return w->stacks[--w->nstacks];
	pthread_mutex_lock(&aj_sched.mu);
	if (aj_sched.nfree == 0) {
		/* One stack of slack so the first can be aligned to the size. */
		char *m = mmap(NULL, size * (AJ_STACK_SLAB + 1), PROT_READ | PROT_WRITE, aj_stack_flags(), -1, 0);
		if (m == MAP_FAILED) {
			pthread_mutex_unlock(&aj_sched.mu);
			aj_panic_cstr("cannot allocate a task stack");
		}
		m = (char *)(((uintptr_t)m + size - 1) & ~(uintptr_t)(size - 1));
		if (aj_sched.cfree < AJ_STACK_SLAB) {
			aj_sched.cfree = AJ_STACK_SLAB;
			aj_sched.free_stacks = realloc(aj_sched.free_stacks, sizeof(void *) * (aj_size)aj_sched.cfree);
		}
		for (int i = AJ_STACK_SLAB - 1; i >= 0; i--)
			aj_sched.free_stacks[aj_sched.nfree++] = m + (aj_size)i * size;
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
	if (w != NULL && w->nstacks < 16) {
		w->stacks[w->nstacks++] = stack;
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
	if (crowded) aj_stack_release(stack, size);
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
	t->fn(t->arg);
	/* Whatever cycles the task left behind are its own to collect. */
	if (t->nroots > 0) aj_collect_cycles();
	t->state = AJ_FINISHED;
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
	uintptr_t top = ((uintptr_t)t->stack + t->stack_size) & ~(uintptr_t)15;
#if defined(__aarch64__)
	t->ctx.sp = top;
	t->ctx.x30 = (uint64_t)(uintptr_t)aj_task_entry;
#elif defined(__x86_64__)
	uint64_t *sp = (uint64_t *)(top - 16);
	sp[0] = (uint64_t)(uintptr_t)aj_task_entry; /* popped by ret */
	sp[1] = 0;                                   /* fake return address */
	t->ctx.rsp = (uint64_t)(uintptr_t)sp;
#endif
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
	t->stack = stack;
	t->stack_size = size;
	aj_call_on_stack((char *)stack + size - 16, fn, arg);
	t->stack = saved;
	t->stack_size = saved_size;
	aj_stack_free(stack, size);
}

#if defined(__aarch64__)
#define AJ_CTX_SP(c) ((uintptr_t)(c)->sp)
#else
#define AJ_CTX_SP(c) ((uintptr_t)(c)->rsp)
#endif

/* Room left below a stack pointer before switching: the frames of the
 * switching functions themselves plus the ABI's red zone. */
#define AJ_SWITCH_GAP 1024

/* The system stack is the worker thread's own: below the scheduler loop
 * suspended in aj_ctx_switch, or below the innermost callback when one is
 * in progress. */
void aj_foreign_call(void (*fn)(void *), void *arg) {
	aj_worker *w = aj_worker_now();
	aj_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		fn(arg);
		return;
	}
	char here;
	uintptr_t base = t->callback > 0 ? t->sys_sp : AJ_CTX_SP(&w->ctx);
	uintptr_t saved_sp = t->task_sp;
	t->task_sp = (uintptr_t)&here;
	t->foreign++;
	aj_call_on_stack((void *)((base - AJ_SWITCH_GAP) & ~(uintptr_t)15), fn, arg);
	t->foreign--;
	t->task_sp = saved_sp;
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
		aj_call_on_stack((char *)stack + aj_sched.stack_size - 16, fn, arg);
		depth--;
		return;
	}
	if (t->foreign == 0) {
		/* Not called from C after all: already on the task's stack. */
		fn(arg);
		return;
	}
	char here;
	uintptr_t saved_sp = t->sys_sp;
	t->sys_sp = (uintptr_t)&here;
	t->callback++;
	aj_call_on_stack((void *)((t->task_sp - AJ_SWITCH_GAP) & ~(uintptr_t)15), fn, arg);
	t->callback--;
	t->sys_sp = saved_sp;
}

/* aj_park switches to the worker; the worker releases the given mutexes
 * once the task is off its stack. Returns when another task readies it. */
static void aj_park(pthread_mutex_t **unlock, int n) {
	aj_task *t = aj_current();
	if (t->callback > 0) {
		for (int i = 0; i < n; i++) pthread_mutex_unlock(unlock[i]);
		aj_panic_cstr("a callback from C cannot wait: no channel, timer or socket operation inside it");
	}
	t->state = AJ_PARKED;
	t->unlock_after = unlock;
	t->unlock_count = n;
	aj_ctx_switch(&t->ctx, &aj_worker_now()->ctx);
}

void aj_yield(void) {
	aj_task *t = aj_current();
	t->state = AJ_RUNNABLE;
	aj_ctx_switch(&t->ctx, &aj_worker_now()->ctx);
}

static void aj_poll_init(void);
static void aj_timer_init(void);

static void aj_schedule(void) {
	aj_worker *w = aj_cur_worker;
	for (;;) {
		aj_task *t = aj_next_task(w);
		w->current = t;
		t->state = AJ_RUNNING;
		aj_ctx_switch(&w->ctx, &t->ctx);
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
				exit(aj_exit_code);
			}
			free(t->roots);
			aj_stack_free(t->stack, t->stack_size);
			free(t);
			break;
		case AJ_RUNNABLE:
			aj_ready(t);
			break;
		default: /* parked: the waker requeues it */
			break;
		}
	}
}

static void *aj_worker_main(void *p) {
	aj_cur_worker = p;
	aj_schedule();
	return NULL;
}

void aj_run(void (*fn)(void *), void *arg) {
	/* A power of two, at least twice the check margin: ALJUNA_STACK
	 * rounds up. */
	aj_sched.stack_size = 256 * 1024;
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
	int n = (int)sysconf(_SC_NPROCESSORS_ONLN);
	env = getenv("ALJUNA_WORKERS");
	if (env != NULL) {
		int v = atoi(env);
		if (v > 0) n = v;
	}
	if (n < 1) n = 1;
	aj_sched.nworkers = n;
	aj_sched.workers = calloc((aj_size)n, sizeof(aj_worker *));
	for (int i = 0; i < n; i++) {
		aj_worker *w = calloc(1, sizeof *w);
		w->id = i;
		w->rng = (uint32_t)(i + 1) * 2654435761u;
		pthread_mutex_init(&w->mu, NULL);
		aj_sched.workers[i] = w;
	}
	aj_poll_init();
	aj_timer_init();
	aj_task *main_task = aj_task_new(fn, arg, main_stack);
	main_task->is_main = true;
	aj_global_push(main_task);
	for (int i = 1; i < n; i++) {
		aj_worker *w = aj_sched.workers[i];
		pthread_t th;
		pthread_attr_t attr;
		pthread_attr_init(&attr);
		pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
		/* Foreign code runs on this stack: give it what a C program's main
		 * thread would have. */
		pthread_attr_setstacksize(&attr, 8 << 20);
		if (pthread_create(&th, &attr, aj_worker_main, w) != 0) aj_panic_cstr("cannot start a worker thread");
		pthread_attr_destroy(&attr);
	}
	aj_cur_worker = aj_sched.workers[0];
	aj_schedule();
	abort();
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
 * arm64 and macOS. A release build on x86-64 Linux omits frame pointers,
 * so there the C library's unwinder reads the unwind tables instead. */
#if defined(AJ_FRAME_POINTERS) || defined(__aarch64__) || defined(__APPLE__)
#define AJ_BT_FP 1
#elif defined(__linux__) && defined(__GLIBC__)
#include <execinfo.h>
#define AJ_BT_UNWIND 1
#endif

/* The chain is followed only inside the current task's stack, upward,
 * and no word outside the stack is ever read: a frame that kept no
 * frame pointer ends the walk or yields an address that names nothing,
 * never a fault. Off a task stack (a callback on a thread of C's own,
 * the runtime before the first task) there is no trace. */
static __attribute__((noinline)) int aj_bt_capture(void **pcs, int max) {
	int n = 0;
#if defined(AJ_BT_FP)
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
	n = backtrace(pcs, max);
	if (n < 0) n = 0;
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
	for (size_t i = 0; i < im->nsyms; i++) {
		const Elf64_Sym *s = &im->syms[i];
		if (ELF64_ST_TYPE(s->st_info) != STT_FUNC || s->st_shndx == SHN_UNDEF) continue;
		if (addr < s->st_value || addr - s->st_value >= s->st_size) continue;
		if (s->st_name >= im->strsz) return NULL;
		return im->str + s->st_name;
	}
	return NULL;
}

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
static void aj_bt_lines(const aj_bt_image *im, aj_bt_frame *fr, int n) {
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
				for (int i = 0; i < n; i++) {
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
#else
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
		if (im.line != NULL) aj_bt_lines(&im, fr, n);
		for (int i = 0; i < n; i++) {
			const char *sym = aj_bt_symbol(&im, fr[i].addr);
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
	for (int i = 0; i < n; i++) {
		Dl_info info;
		size_t mark = b.len;
		aj_bt_puts(&b, "  at ");
		if (dladdr((char *)pcs[i] - 1, &info) == 0 || info.dli_sname == NULL || !aj_bt_demangle(info.dli_sname, &b)) {
			b.len = mark;
			continue;
		}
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
	aj_park(&mu, 1);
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
	aj_park(&mu, 1);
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
		aj_park(NULL, 0); /* blocks forever, as in Go */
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
	aj_park(mus, nl);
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
	free(cpath);
	if (fd < 0) return errno;
	*fd_out = fd;
	return 0;
}

/* read(2) that parks the task while a non-blocking descriptor has
 * nothing: the count, or -1 with *err set (ECANCELED when stop fired). */
static ssize_t aj_read_parked(int fd, char *p, aj_size n, aj_chan *stop, int *err) {
	for (;;) {
		ssize_t r = read(fd, p, n);
		if (r >= 0) return r;
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) {
			*err = errno;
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

void aj_rt_close(int fd) { close(fd); }

/* ------------------------------------------------------------------ */
/* strings                                                             */

/* ------------------------------------------------------------------ */
/* Readiness poller                                                    */

typedef struct aj_pollwait {
	aj_task *task;
	int fd;
	int err;
	aj_sel *sel; /* shared with a channel waiter in aj_wait_fd_or, else NULL */
} aj_pollwait;

static int aj_poll_fd = -1;
static pthread_mutex_t aj_poll_mu = PTHREAD_MUTEX_INITIALIZER;

/* aj_pollwait_claim takes the wait's select, if it shares one with a
 * channel waiter (aj_wait_fd_or): false when the channel fired first. */
static bool aj_pollwait_claim(aj_pollwait *w) {
	if (w->sel == NULL) return true;
	int expected = 0;
	if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return false;
	w->sel->index = 0;
	return true;
}

/* The poller thread: blocks for events and readies the waiting tasks. A
 * task registers and parks under aj_poll_mu, released only once it is off
 * its stack, so the poller can never ready a task that is still running. */
static void *aj_poller_main(void *p) {
	AJ_UNUSED(p);
	for (;;) {
#if defined(__linux__)
		struct epoll_event evs[64];
		int n = epoll_wait(aj_poll_fd, evs, 64, -1);
		if (n < 0) {
			if (errno == EINTR) continue;
			aj_panic_cstr("epoll_wait failed");
		}
		pthread_mutex_lock(&aj_poll_mu);
		for (int i = 0; i < n; i++) {
			aj_pollwait *w = evs[i].data.ptr;
			if (w == NULL || !aj_pollwait_claim(w)) continue;
			w->err = (evs[i].events & EPOLLERR) ? EIO : 0;
			aj_ready(w->task);
		}
		pthread_mutex_unlock(&aj_poll_mu);
#else
		struct kevent evs[64];
		int n = kevent(aj_poll_fd, NULL, 0, evs, 64, NULL);
		if (n < 0) {
			if (errno == EINTR) continue;
			aj_panic_cstr("kevent failed");
		}
		pthread_mutex_lock(&aj_poll_mu);
		for (int i = 0; i < n; i++) {
			aj_pollwait *w = evs[i].udata;
			if (w == NULL || !aj_pollwait_claim(w)) continue;
			w->err = (evs[i].flags & EV_ERROR) ? (int)evs[i].data : 0;
			aj_ready(w->task);
		}
		pthread_mutex_unlock(&aj_poll_mu);
#endif
	}
	return NULL;
}

static void aj_poll_init(void) {
#if defined(__linux__)
	aj_poll_fd = epoll_create1(EPOLL_CLOEXEC);
#else
	aj_poll_fd = kqueue();
#endif
	if (aj_poll_fd < 0) aj_panic_cstr("cannot create the poller");
	pthread_t th;
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	if (pthread_create(&th, &attr, aj_poller_main, NULL) != 0) aj_panic_cstr("cannot start the poller");
	pthread_attr_destroy(&attr);
}

/* aj_poll_register arms a one-shot wait for fd under aj_poll_mu. */
static int aj_poll_register(int fd, int events, aj_pollwait *w) {
#if defined(__linux__)
	struct epoll_event ev;
	ev.events = EPOLLONESHOT | ((events & AJ_WAIT_READ) ? EPOLLIN : 0) | ((events & AJ_WAIT_WRITE) ? EPOLLOUT : 0);
	ev.data.ptr = w;
	if (epoll_ctl(aj_poll_fd, EPOLL_CTL_MOD, fd, &ev) != 0) {
		if (errno != ENOENT || epoll_ctl(aj_poll_fd, EPOLL_CTL_ADD, fd, &ev) != 0) return errno;
	}
#else
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)fd, (events & AJ_WAIT_WRITE) ? EVFILT_WRITE : EVFILT_READ, EV_ADD | EV_ONESHOT, 0, 0, w);
	if (kevent(aj_poll_fd, &ev, 1, NULL, 0, NULL) != 0) return errno;
#endif
	return 0;
}

/* aj_poll_unregister disarms a wait that did not fire, under aj_poll_mu,
 * so the poller never sees its stack-held record again. */
static void aj_poll_unregister(int fd, int events) {
#if defined(__linux__)
	epoll_ctl(aj_poll_fd, EPOLL_CTL_DEL, fd, NULL);
#else
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)fd, (events & AJ_WAIT_WRITE) ? EVFILT_WRITE : EVFILT_READ, EV_DELETE, 0, 0, NULL);
	kevent(aj_poll_fd, &ev, 1, NULL, 0, NULL);
#endif
}

int aj_wait_fd(int fd, int events) {
	aj_pollwait w = { aj_current(), fd, 0, NULL };
	pthread_mutex_lock(&aj_poll_mu);
	int e = aj_poll_register(fd, events, &w);
	if (e) {
		pthread_mutex_unlock(&aj_poll_mu);
		return e;
	}
	pthread_mutex_t *mu = &aj_poll_mu;
	aj_park(&mu, 1);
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
	aj_pollwait w = { aj_current(), fd, 0, &sel };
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
	aj_park(mus, 2);
	/* Woken by one side; take the other down. */
	pthread_mutex_lock(&stop->mu);
	if (sel.index != 1) aj_wq_remove(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_unlock(&stop->mu);
	if (sel.index == 1) {
		pthread_mutex_lock(&aj_poll_mu);
		aj_poll_unregister(fd, events);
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

/* aj_resolve parses "host:port" into a socket address. An IPv6
 * address stands in brackets, "[::1]:80", as in a URL: without them
 * nothing says which colon ends the host, so a bare one is refused, and
 * so is a bracketed host that is not an IPv6 address. An empty host is
 * every IPv4 interface. The port is decimal, 0 to 65535, or empty for
 * 0: the resolver would take 65616 and bind 80. */
static int aj_resolve(aj_string addr, struct sockaddr_storage *ss, socklen_t *len) {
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
	struct addrinfo hints = {0}, *res;
	hints.ai_family = v6 ? AF_INET6 : AF_UNSPEC;
	hints.ai_socktype = SOCK_STREAM;
	hints.ai_flags = AI_NUMERICSERV | (v6 ? AI_NUMERICHOST : 0);
	int rc = getaddrinfo(host, port[0] ? port : "0", &hints, &res);
	free(s);
	/* A name that does not resolve is not found; anything else the
	 * resolver refuses, and anything in brackets that is not an
	 * address, is a malformed address. */
	if (!v6 && (rc == EAI_NONAME || rc == EAI_AGAIN || rc == EAI_FAIL)) return ENOENT;
	if (rc != 0) return EINVAL;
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
	if (fd < 0) return errno;
	int one = 1;
	setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || listen(fd, 128) != 0 || (e = aj_set_nonblock(fd)) != 0) {
		int err = e ? e : errno;
		close(fd);
		return err;
	}
	*fd_out = fd;
	return 0;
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
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) return errno;
		int e = aj_wait_fd_or(lfd, AJ_WAIT_READ, stop);
		if (e) return e;
	}
}

int aj_rt_dial(aj_string addr, int *fd_out, aj_chan *stop) {
	struct sockaddr_storage ss;
	socklen_t len;
	int e = aj_resolve(addr, &ss, &len);
	if (e) return e;
	int fd = socket(ss.ss_family, SOCK_STREAM, 0);
	if (fd < 0) return errno;
	if ((e = aj_set_nonblock(fd)) != 0) {
		close(fd);
		return e;
	}
	if (connect(fd, (struct sockaddr *)&ss, len) != 0) {
		if (errno != EINPROGRESS) {
			e = errno;
			close(fd);
			return e;
		}
		e = aj_wait_fd_or(fd, AJ_WAIT_WRITE, stop);
		/* The poller reports a failed connect as an error on the
		 * descriptor; the socket knows which one. */
		int err = 0;
		socklen_t elen = sizeof err;
		if (e != ECANCELED && getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &elen) == 0 && err != 0) e = err;
		if (e != 0) {
			close(fd);
			return e;
		}
	}
	aj_nodelay(fd);
	*fd_out = fd;
	return 0;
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
		ssize_t n = read(fd, b->data, max);
		if (n >= 0) {
			aj_hdr_init(&b->hdr);
			b->len = (aj_size)n;
			b->data[n] = 0;
			*out = (aj_string){b, 0, (aj_size)n};
			return 0;
		}
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) {
			int e = errno;
			free(b);
			return e;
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
		ssize_t n = write(fd, p, left);
		if (n >= 0) {
			p += n;
			left -= (aj_size)n;
			hung = false;
			continue;
		}
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) return errno;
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
	if (fd < 0) return errno;
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || (e = aj_set_nonblock(fd)) != 0) {
		int err = e ? e : errno;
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
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) return errno;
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
		if (errno == EINTR) continue;
		if (errno != EAGAIN && errno != EWOULDBLOCK) {
			int e = errno;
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
static aj_timer *aj_timers; /* sorted by deadline */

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
static void *aj_timer_main(void *p) {
	AJ_UNUSED(p);
	pthread_mutex_lock(&aj_timer_mu);
	for (;;) {
		if (aj_timers == NULL) {
			pthread_cond_wait(&aj_timer_cv, &aj_timer_mu);
			continue;
		}
		int64_t now = aj_now_ns();
		if (aj_timers->deadline <= now) {
			aj_timer *t = aj_timers;
			aj_timers = t->next;
			aj_ready(t->task);
			continue;
		}
		int64_t wait = aj_timers->deadline - now;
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
	return NULL;
}

static void aj_timer_init(void) {
	pthread_t th;
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	if (pthread_create(&th, &attr, aj_timer_main, NULL) != 0) aj_panic_cstr("cannot start the timer thread");
	pthread_attr_destroy(&attr);
}

void aj_sleep_ns(int64_t ns) {
	if (ns <= 0) {
		aj_yield();
		return;
	}
	aj_timer t = { aj_now_ns() + ns, aj_current(), NULL };
	pthread_mutex_lock(&aj_timer_mu);
	aj_timer **pp = &aj_timers;
	while (*pp != NULL && (*pp)->deadline <= t.deadline) pp = &(*pp)->next;
	t.next = *pp;
	*pp = &t;
	pthread_cond_signal(&aj_timer_cv);
	pthread_mutex_t *mu = &aj_timer_mu;
	aj_park(&mu, 1);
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
	free(c);
	if (fd < 0) return errno;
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
	free(c);
	if (d == NULL) return errno;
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
	qsort(items, len, sizeof(aj_string), aj_name_cmp);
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
	free(c);
	return rc == 0 ? 0 : errno;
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
	free(c);
	return r != 0 ? errno : 0;
}

int aj_rt_rename(aj_string from, aj_string to) {
	char *a = aj_cstr(from), *b = aj_cstr(to);
	int r = rename(a, b);
	free(a);
	free(b);
	return r != 0 ? errno : 0;
}

int aj_rt_chdir(aj_string path) {
	char *c = aj_cstr(path);
	int r = chdir(c);
	free(c);
	return r != 0 ? errno : 0;
}

aj_string aj_rt_cwd(void) {
	char buf[4096];
	if (getcwd(buf, sizeof buf) == NULL) return aj_str_from("", 0);
	return aj_str_from(buf, strlen(buf));
}

/* Random bits from the operating system. */
#if defined(__linux__)
#include <sys/random.h>
#endif
aj_u64 aj_rt_entropy(void) {
	aj_u64 v = 0;
#if defined(__linux__)
	if (getrandom(&v, sizeof v, 0) != (ssize_t)sizeof v) {
		int fd = open("/dev/urandom", O_RDONLY);
		if (fd >= 0) { if (read(fd, &v, sizeof v) != (ssize_t)sizeof v) v ^= (aj_u64)aj_now_ns(); close(fd); }
	}
#else
	arc4random_buf(&v, sizeof v);
#endif
	return v;
}

/* splitmix64, which seeds the generator from one word. */
aj_u64 aj_rt_splitmix(aj_u64 *state) {
	aj_u64 z = (*state += 0x9e3779b97f4a7c15ULL);
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
	z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
	return z ^ (z >> 31);
}

/* ------------------------------------------------------------------ */
/* sync                                                                */

void aj_mutex_init(aj_mutex *m) {
	pthread_mutex_init(&m->mu, NULL);
	m->locked = false;
	m->head = m->tail = NULL;
}

/* The lock is handed over: an unlock with a waiter leaves it locked
 * and readies the waiter, which owns it when it runs. */
void aj_mutex_lock(aj_mutex *m) {
	pthread_mutex_lock(&m->mu);
	if (!m->locked) {
		m->locked = true;
		pthread_mutex_unlock(&m->mu);
		return;
	}
	aj_waiter w = { aj_current(), NULL, NULL, 0, false, NULL };
	aj_wq_push(&m->head, &m->tail, &w);
	pthread_mutex_t *mu = &m->mu;
	aj_park(&mu, 1);
}

void aj_mutex_unlock(aj_mutex *m) {
	pthread_mutex_lock(&m->mu);
	aj_waiter *w = aj_wq_claim(&m->head, &m->tail);
	if (w == NULL) m->locked = false;
	pthread_mutex_unlock(&m->mu);
	if (w != NULL) aj_ready(w->task);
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
	aj_park(&mu, 1);
}

void aj_wg_free(aj_wg *w) {
	pthread_mutex_destroy(&w->mu);
	free(w);
}

/* ------------------------------------------------------------------ */
/* Processes and signals                                               */

extern char **environ;

/* Starts cmd, found on PATH, with pipes on its three standard streams;
 * the parent's ends are non-blocking so reads and writes park. */
/* The child's environment: the given KEY=VALUE entries, then the
 * parent's entries whose keys they do not override. */
static char **aj_child_env(aj_list_raw *env) {
	aj_string *items = env->items;
	aj_size n = 0;
	while (environ[n] != NULL) n++;
	char **out = calloc(env->len + n + 1, sizeof(char *));
	aj_size k = 0;
	for (aj_size i = 0; i < env->len; i++) out[k++] = aj_cstr(items[i]);
	for (aj_size j = 0; j < n; j++) {
		const char *eq = strchr(environ[j], '=');
		aj_size klen = eq ? (aj_size)(eq - environ[j]) : strlen(environ[j]);
		bool overridden = false;
		for (aj_size i = 0; i < env->len && !overridden; i++)
			overridden = items[i].len > klen && aj_str_data(items[i])[klen] == '=' && memcmp(aj_str_data(items[i]), environ[j], klen) == 0;
		if (!overridden) out[k++] = strdup(environ[j]);
	}
	return out;
}

int aj_rt_spawn(aj_string cmd, aj_list_raw *args, aj_string dir, aj_list_raw *env, int *pid, int *in_fd, int *out_fd, int *err_fd) {
	aj_string *items = args->items;
	char **argv = calloc(args->len + 2, sizeof(char *));
	argv[0] = aj_cstr(cmd);
	for (aj_size i = 0; i < args->len; i++) argv[i + 1] = aj_cstr(items[i]);
	char **envp = env->len > 0 ? aj_child_env(env) : environ;
	char *cdir = dir.len > 0 ? aj_cstr(dir) : NULL;
	int in[2] = {-1, -1}, out[2] = {-1, -1}, err[2] = {-1, -1};
	int e = 0;
	if (pipe(in) != 0 || pipe(out) != 0 || pipe(err) != 0) e = errno;
	if (e == 0) {
		int fds[6] = {in[0], in[1], out[0], out[1], err[0], err[1]};
		for (int i = 0; i < 6; i++) aj_cloexec(fds[i]);
	}
	posix_spawn_file_actions_t fa;
	posix_spawn_file_actions_init(&fa);
	if (e == 0) {
		posix_spawn_file_actions_adddup2(&fa, in[0], 0);
		posix_spawn_file_actions_adddup2(&fa, out[1], 1);
		posix_spawn_file_actions_adddup2(&fa, err[1], 2);
		int fds[6] = {in[0], in[1], out[0], out[1], err[0], err[1]};
		for (int i = 0; i < 6; i++) posix_spawn_file_actions_addclose(&fa, fds[i]);
		if (cdir != NULL) posix_spawn_file_actions_addchdir_np(&fa, cdir);
		pid_t p;
		e = posix_spawnp(&p, argv[0], &fa, NULL, argv, envp);
		if (e == 0) *pid = (int)p;
	}
	posix_spawn_file_actions_destroy(&fa);
	for (aj_size i = 0; i < args->len + 1; i++) free(argv[i]);
	free(argv);
	free(cdir);
	if (envp != environ) {
		for (char **q = envp; *q != NULL; q++) free(*q);
		free(envp);
	}
	if (in[0] >= 0) close(in[0]);
	if (out[1] >= 0) close(out[1]);
	if (err[1] >= 0) close(err[1]);
	if (e != 0) {
		if (in[1] >= 0) close(in[1]);
		if (out[0] >= 0) close(out[0]);
		if (err[0] >= 0) close(err[0]);
		return e;
	}
	aj_set_nonblock(in[1]);
	aj_set_nonblock(out[0]);
	aj_set_nonblock(err[0]);
	*in_fd = in[1];
	*out_fd = out[0];
	*err_fd = err[0];
	return 0;
}

/* Reaps the child: its exit status, or 128 plus the signal that ended
 * it. The wait polls with a backoff that tops out at ten milliseconds,
 * so it never holds a worker thread. */
int aj_rt_wait(int pid, aj_int *status) {
	int64_t backoff = 100000;
	for (;;) {
		int st;
		pid_t r = waitpid((pid_t)pid, &st, WNOHANG);
		if (r == (pid_t)pid) {
			if (WIFEXITED(st)) *status = WEXITSTATUS(st);
			else if (WIFSIGNALED(st)) *status = 128 + WTERMSIG(st);
			else *status = -1;
			return 0;
		}
		if (r < 0) {
			if (errno == EINTR) continue;
			return errno;
		}
		aj_sleep_ns(backoff);
		if (backoff < 10000000) backoff *= 2;
	}
}

int aj_rt_kill(int pid, int signo) {
	return kill((pid_t)pid, signo) == 0 ? 0 : errno;
}

/* Signals: the handler writes the number to a pipe; a task of the
 * runtime reads it and offers the signal to every channel subscribed
 * to it, dropping it when the channel is full. */
static int aj_sig_pipe[2] = {-1, -1};
static pthread_mutex_t aj_sig_mu = PTHREAD_MUTEX_INITIALIZER;
static struct { int signo; aj_chan *c; uint32_t tag; } aj_sig_subs[64];
static int aj_sig_n;

static void aj_sig_handler(int signo) {
	unsigned char b = (unsigned char)signo;
	int saved = errno;
	ssize_t r = write(aj_sig_pipe[1], &b, 1);
	(void)r;
	errno = saved;
}

static void aj_sig_pump(void *ctx) {
	(void)ctx;
	for (;;) {
		unsigned char buf[64];
		ssize_t n = read(aj_sig_pipe[0], buf, sizeof buf);
		if (n < 0) {
			if (errno == EINTR) continue;
			if (errno == EAGAIN || errno == EWOULDBLOCK) {
				if (aj_wait_fd(aj_sig_pipe[0], AJ_WAIT_READ) != 0) return;
				continue;
			}
			return;
		}
		for (ssize_t i = 0; i < n; i++) {
			pthread_mutex_lock(&aj_sig_mu);
			for (int j = 0; j < aj_sig_n; j++) {
				if (aj_sig_subs[j].signo != buf[i]) continue;
				uint32_t tag = aj_sig_subs[j].tag;
				aj_chan_try_send(aj_sig_subs[j].c, &tag);
			}
			pthread_mutex_unlock(&aj_sig_mu);
		}
	}
}

void aj_rt_signal_notify(int signo, aj_chan *c, uint32_t tag) {
	pthread_mutex_lock(&aj_sig_mu);
	if (aj_sig_pipe[0] < 0) {
		if (pipe(aj_sig_pipe) != 0) aj_panic_cstr("cannot create the signal pipe");
		aj_set_nonblock(aj_sig_pipe[0]);
		aj_set_nonblock(aj_sig_pipe[1]);
		aj_spawn(aj_sig_pump, NULL);
	}
	if (aj_sig_n < 64) {
		aj_sig_subs[aj_sig_n].signo = signo;
		aj_sig_subs[aj_sig_n].c = aj_chan_copy(c);
		aj_sig_subs[aj_sig_n].tag = tag;
		aj_sig_n++;
	}
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = aj_sig_handler;
	sa.sa_flags = SA_RESTART;
	sigemptyset(&sa.sa_mask);
	sigaction(signo, &sa, NULL);
	pthread_mutex_unlock(&aj_sig_mu);
}

int aj_rt_create(aj_string path, int *fd_out) {
	char *c = aj_cstr(path);
	int fd = open(c, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
	free(c);
	if (fd < 0) return errno;
	*fd_out = fd;
	return 0;
}

int aj_rt_write_all(int fd, aj_string data) {
	const char *p = aj_str_data(data);
	aj_size left = data.len;
	while (left > 0) {
		ssize_t n = write(fd, p, left);
		if (n < 0) {
			if (errno == EINTR) continue;
			return errno;
		}
		p += n;
		left -= (aj_size)n;
	}
	return 0;
}

int aj_rt_remove(aj_string path) {
	char *c = aj_cstr(path);
	int rc = unlink(c);
	free(c);
	return rc == 0 ? 0 : errno;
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
