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


/* Memory profiling (SPEC §10). Every allocation and release of the
 * runtime and of generated code goes through these, so a profile sees
 * them all; with profiling off each costs one predictable branch on
 * dx_memprof_on. */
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
#define DX_ALLOC_DEFINED 1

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

#include "deox_core.h"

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
