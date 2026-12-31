#include "deox.h"

#include <inttypes.h>
#include <stdatomic.h>
#include <math.h>
#include <time.h>
#include "deox_os.h"
#ifdef DX_SIM
#include <stdarg.h>
#if !defined(_WIN32)
#include <dlfcn.h>
#pragma weak dladdr
#endif
#endif

/* errno of the thread this task is on now. The C library declares the
 * function behind errno const, so a compiler may ask for the address
 * once in a function and keep it; a function that parks and wakes on
 * another worker would then read the errno of the thread it left. Every
 * function here that can park reads errno through this instead, which
 * is not inlined and so asks again each time. */
__attribute__((noinline)) static int dx_errno(void) { return errno; }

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
 * DX_VALGRIND_REQUEST and the request numbers below are taken from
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
#if defined(DX_OS_NO_VALGRIND)
/* A system Valgrind does not run on (deox_os.h). */
#define DX_VALGRIND_REQUEST(dflt, request, arg1, arg2) ((void)(arg1), (void)(arg2), (unsigned long int)(dflt))
#elif defined(__x86_64__)
#define DX_VALGRIND_REQUEST(dflt, request, arg1, arg2)                        \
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
#define DX_VALGRIND_REQUEST(dflt, request, arg1, arg2)                        \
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
#define DX_VALGRIND_REQUEST(dflt, request, arg1, arg2) ((unsigned long int)(dflt))
#endif
#define DX_VG_RUNNING_ON_VALGRIND 0x1001
#define DX_VG_STACK_REGISTER 0x1501
#define DX_VG_STACK_DEREGISTER 0x1502
#define DX_VG_MAKE_MEM_UNDEFINED 0x4D430001 /* memcheck's: 'M', 'C', 1 */
#define DX_VG_MAKE_MEM_DEFINED 0x4D430002
#define DX_VG_CHANGE_ERR_DISABLEMENT 0x1801

/* Set once, before the first task: whether the program runs under
 * Valgrind. */
static bool dx_valgrind;

/* std/internal/ct's poison and unpoison. A request is a no-op natively,
 * so neither asks whether Valgrind runs. Built with DX_CT_MSAN, under
 * -fsanitize=memory (TestCtMsan), they are MemorySanitizer's marks
 * instead, which the instrumented code itself checks. */
#if defined(DX_CT_MSAN)
#include <sanitizer/msan_interface.h>
void dx_rt_ct_poison(const void *p, dx_size n) {
	if (n > 0) __msan_poison(p, n);
}
void dx_rt_ct_unpoison(const void *p, dx_size n) {
	if (n > 0) __msan_unpoison(p, n);
}
#else
void dx_rt_ct_poison(const void *p, dx_size n) {
	if (n > 0) (void)DX_VALGRIND_REQUEST(0, DX_VG_MAKE_MEM_UNDEFINED, (uintptr_t)p, n);
}
void dx_rt_ct_unpoison(const void *p, dx_size n) {
	if (n > 0) (void)DX_VALGRIND_REQUEST(0, DX_VG_MAKE_MEM_DEFINED, (uintptr_t)p, n);
}
#endif

/* Under Valgrind, the blocks of the lists and maps that are alive, by
 * their start (dx_list_track_hook). A list's handle points at its
 * items, DX_LIST_HDR bytes into the block, and a block that only such a
 * pointer reaches is "possibly lost" to Memcheck's leak check: a list a
 * package-level value or a task still holds at exit would be reported,
 * though it is as reachable as any. This set of the starts, which a
 * global reaches, makes each one "still reachable", which is what it is.
 * It is an open-addressed table, grown at half full, behind a spin
 * lock: Valgrind runs one thread at a time, but takes them in turns at
 * any instruction. Natively it is never used. */
static struct {
	void **slot;
	size_t cap, n;
	int lock;
} dx_vg_lists;

static size_t dx_vg_list_at(void **slot, size_t cap, void *b) {
	size_t i = ((uintptr_t)b >> 4) & (cap - 1);
	while (slot[i] != NULL && slot[i] != b) i = (i + 1) & (cap - 1);
	return i;
}

static void dx_vg_list_track(void *old_block, void *new_block) {
	while (__atomic_exchange_n(&dx_vg_lists.lock, 1, __ATOMIC_ACQUIRE)) {
	}
	if (old_block != NULL && dx_vg_lists.cap > 0) {
		/* Removed by moving the rest of its cluster back, so that a
		 * search never stops at the hole. */
		size_t i = dx_vg_list_at(dx_vg_lists.slot, dx_vg_lists.cap, old_block);
		if (dx_vg_lists.slot[i] == old_block) {
			dx_vg_lists.slot[i] = NULL;
			dx_vg_lists.n--;
			for (size_t j = (i + 1) & (dx_vg_lists.cap - 1); dx_vg_lists.slot[j] != NULL; j = (j + 1) & (dx_vg_lists.cap - 1)) {
				void *b = dx_vg_lists.slot[j];
				dx_vg_lists.slot[j] = NULL;
				dx_vg_lists.slot[dx_vg_list_at(dx_vg_lists.slot, dx_vg_lists.cap, b)] = b;
			}
		}
	}
	if (new_block != NULL) {
		if ((dx_vg_lists.n + 1) * 2 > dx_vg_lists.cap) {
			/* The C library's own: dx_malloc would count it. */
			size_t cap = dx_vg_lists.cap ? dx_vg_lists.cap * 2 : 1024;
			void **slot = DX_LIBC_SITE((calloc)(cap, sizeof *slot));
			if (slot != NULL) {
				for (size_t i = 0; i < dx_vg_lists.cap; i++)
					if (dx_vg_lists.slot[i] != NULL) slot[dx_vg_list_at(slot, cap, dx_vg_lists.slot[i])] = dx_vg_lists.slot[i];
				(free)(dx_vg_lists.slot);
				dx_vg_lists.slot = slot;
				dx_vg_lists.cap = cap;
			}
		}
		if (dx_vg_lists.cap > 0 && (dx_vg_lists.n + 1) * 2 <= dx_vg_lists.cap) {
			size_t i = dx_vg_list_at(dx_vg_lists.slot, dx_vg_lists.cap, new_block);
			if (dx_vg_lists.slot[i] == NULL) {
				dx_vg_lists.slot[i] = new_block;
				dx_vg_lists.n++;
			}
		}
	}
	__atomic_store_n(&dx_vg_lists.lock, 0, __ATOMIC_RELEASE);
}

/* Tells Valgrind of a stack, and returns the name it gives it; natively
 * nothing and 0. */
static unsigned long dx_vg_stack_register(void *stack, dx_size size) {
	return DX_VALGRIND_REQUEST(0, DX_VG_STACK_REGISTER, stack, (char *)stack + size);
}

/* A call is about to be made with the stack pointer moved to sp
 * (dx_call_on_stack), on a stack that is in use further up: a worker's
 * own under its scheduler, a task's under a foreign call. Memcheck
 * takes the move for the switch it is and marks nothing, and then
 * reports the return address the call pushes, the one word written
 * there before a frame is opened in the ordinary way, as written to
 * memory nobody owns. It is told that the word may be written. */
static inline void dx_vg_enter_stack(void *sp) {
	if (dx_valgrind) (void)DX_VALGRIND_REQUEST(0, DX_VG_MAKE_MEM_UNDEFINED, (uintptr_t)sp - sizeof(void *), sizeof(void *));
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
} dx_vg_big = { .mu = PTHREAD_MUTEX_INITIALIZER };

static void dx_vg_big_register(void *stack, dx_size size) {
	if (!dx_valgrind) return;
	unsigned long id = dx_vg_stack_register(stack, size);
	pthread_mutex_lock(&dx_vg_big.mu);
	if (dx_vg_big.n == dx_vg_big.cap) {
		dx_vg_big.cap = dx_vg_big.cap ? dx_vg_big.cap * 2 : 8;
		dx_vg_big.v = realloc(dx_vg_big.v, sizeof *dx_vg_big.v * (dx_size)dx_vg_big.cap);
		if (dx_vg_big.v == NULL) abort();
	}
	dx_vg_big.v[dx_vg_big.n].stack = stack;
	dx_vg_big.v[dx_vg_big.n].id = id;
	dx_vg_big.n++;
	pthread_mutex_unlock(&dx_vg_big.mu);
}

static void dx_vg_big_deregister(void *stack) {
	if (!dx_valgrind) return;
	pthread_mutex_lock(&dx_vg_big.mu);
	for (int i = 0; i < dx_vg_big.n; i++) {
		if (dx_vg_big.v[i].stack != stack) continue;
		(void)DX_VALGRIND_REQUEST(0, DX_VG_STACK_DEREGISTER, dx_vg_big.v[i].id, 0);
		dx_vg_big.v[i] = dx_vg_big.v[--dx_vg_big.n];
		break;
	}
	pthread_mutex_unlock(&dx_vg_big.mu);
}

int dx_argc;
char **dx_argv;
static uint32_t dx_rand_state = 0x9e3779b9u;
static pthread_mutex_t dx_print_mu = PTHREAD_MUTEX_INITIALIZER;

#ifdef DX_SIM
/* The simulated scheduler (docs/simulation.md): every task on the
 * program's first thread and no other, the next task to run and the
 * case a select starts from drawn from generators seeded by
 * DEOX_SCHED. The runnable tasks are an array in the order they were
 * readied, which the schedule's draw indexes. The scheduler itself is
 * after the timers (dx_sim_schedule), and so is the virtual clock. */
static struct {
	uint64_t seed;
	uint64_t sched;  /* the schedule's generator, a splitmix state */
	uint64_t choice; /* select's */
	uint64_t entropy; /* random.entropy's, os.entropy's and rand.bytes' */
	uint64_t net;     /* the network's latencies */
	uint64_t faults;  /* every fault's draw, and buggify's */
	double disk_error, disk_short, disk_fsync; /* sim.disk */
	double buggify;   /* how often sim.buggify is true in this run */
	uint64_t switches; /* how many times a task was given the thread */
	int nfaults;       /* the faults injected */
	char **flog;       /* the first DX_SIM_FAULT_LOG of them, worded */
	bool strict;       /* DEOX_SCHED_STRICT: a foreign call fails the run */
	struct dx_sim_ffi { const void *fp; char *name; uint64_t n; } *ffi; /* the foreign code called, in the order first called */
	int nffi;
	uint64_t yields;  /* the yield points' stream */
	double yield;     /* how often a yield point yields in this run */
	int64_t lat_min, lat_max; /* the bounds of a latency, sim.Network.latency */
	dx_task **runq;
	int n, cap;
	int live; /* the tasks made and not freed: runq has room for each (dx_sim_reserve) */
	int64_t now; /* the virtual clock, in nanoseconds since the Unix epoch */
	int reads;   /* the clock reads by tasks since one last parked */
	bool dump;   /* runtime.dump_tasks asked for a dump */
} dx_sim;
/* Where the virtual clock starts, 2025-01-01T00:00:00Z, and how many
 * times tasks may read it without one parking (dx_sim_clock_read). */
#define DX_SIM_EPOCH_NS (1735689600LL * 1000000000LL)
#define DX_SIM_CLOCK_READS 10000
/* The bounds of a delivery's latency until sim.Network.latency sets
 * them: 10 microseconds to a millisecond. */
#define DX_SIM_LAT_MIN 10000LL
#define DX_SIM_LAT_MAX 1000000LL
/* How many injected faults a failed run lists; the rest are counted. */
#define DX_SIM_FAULT_LOG 50
#endif


dx_u64 dx_rt_entropy(void);
dx_u64 dx_rt_splitmix(dx_u64 *state);
/* The random bytes being asked for are the keys below: a failure says
 * what would let the program run without them. */
static bool dx_random_seeding;

/* The keys of the tables' hashes (deox.h): six words of the system's
 * entropy, different in every process, so that neither the slots a set
 * of keys falls in nor the order a table is walked in can be known
 * beforehand. They come from the source std/rand has, and like it the
 * program ends with the reason when the system gives none: keys a
 * stranger can guess are what the keys are there to prevent, and a
 * program must not run on them without having said so.
 * DEOX_HASH_SEED, a number, fixes them, and nothing is asked of the
 * system: for a run that must be repeated exactly, for the tests of
 * the hashes themselves, and for a system with no random source. */
#ifndef DX_SIM
static void dx_hash_seed(void) {
	uint64_t *keys[6] = { &dx_hash_k0, &dx_hash_k1, &dx_hash_a0, &dx_hash_a1, &dx_hash_b0, &dx_hash_b1 };
	const char *env = getenv("DEOX_HASH_SEED");
	if (env != NULL && *env != '\0') {
		dx_u64 state = (dx_u64)strtoull(env, NULL, 0);
		for (int i = 0; i < 6; i++) *keys[i] = dx_rt_splitmix(&state);
		return;
	}
	dx_random_seeding = true;
	for (int i = 0; i < 6; i++) *keys[i] = dx_rt_entropy();
	dx_random_seeding = false;
}
#endif

/* The CPU's features as the hardware or the system gives them, less
 * those DEOX_CPU takes away: a comma-separated list of names, each with
 * a -, or none. It cannot add one, which would be an illegal
 * instruction. A fast build's tcc compiles no @cpu function, so it has
 * none of them. */
static const struct { const char *name; uint64_t bit; } dx_cpu_names[] = {
	{ "aes", DX_CPU_AES }, { "clmul", DX_CPU_CLMUL }, { "sha1", DX_CPU_SHA1 },
	{ "sha2", DX_CPU_SHA2 }, { "sha512", DX_CPU_SHA512 }, { "sha3", DX_CPU_SHA3 },
	{ "vaes", DX_CPU_VAES }, { "vclmul", DX_CPU_VCLMUL }, { "avx512", DX_CPU_AVX512 },
	{ "avx2", DX_CPU_AVX2 }, { "bmi2", DX_CPU_BMI2 }, { "adx", DX_CPU_ADX },
};

uint64_t dx_cpu_probe(void) {
#if defined(__TINYC__)
	uint64_t w = 0;
#elif defined(__x86_64__)
	uint64_t w = dx_cpu_x86();
#elif defined(__aarch64__)
	uint64_t w = dx_os_cpu_arm64();
#else
	uint64_t w = 0;
#endif
	const char *env = getenv("DEOX_CPU");
	if (env == NULL) return w;
	for (const char *p = env; *p != '\0';) {
		const char *end = strchr(p, ',');
		size_t n = end != NULL ? (size_t)(end - p) : strlen(p);
		bool known = n == 0;
		if (n == 4 && memcmp(p, "none", 4) == 0) {
			w = 0;
			known = true;
		} else if (n > 1 && p[0] == '-') {
			for (size_t i = 0; i < sizeof dx_cpu_names / sizeof dx_cpu_names[0]; i++) {
				if (strlen(dx_cpu_names[i].name) == n - 1 && memcmp(p + 1, dx_cpu_names[i].name, n - 1) == 0) {
					w &= ~dx_cpu_names[i].bit;
					known = true;
				}
			}
		}
		if (!known) {
			/* The names from the table, so that the message lists
			 * every one the table has. */
			char names[256];
			size_t at = 0;
			for (size_t i = 0; i < sizeof dx_cpu_names / sizeof dx_cpu_names[0] && at < sizeof names; i++)
				at += (size_t)snprintf(names + at, sizeof names - at, "-%s, ", dx_cpu_names[i].name);
			if (at >= 2 && at < sizeof names) names[at - 2] = '\0';
			fprintf(stderr, "deox: DEOX_CPU: \"%.*s\" is not %s or none; it is ignored\n", (int)n, p, names);
		}
		p += n;
		if (*p == ',') p++;
	}
	return w;
}

#ifdef DX_SIM
/* DEOX_SCHED is the seed, a zero included; unset, it is zero. A stream
 * is split from it for each purpose, the schedule's, select's, the
 * hash keys' and the entropy's, so that a program that selects or
 * draws once more shifts that stream's draws and not the schedule.
 * DEOX_SEED and DEOX_HASH_SEED are not read. */
/* The decisions of a run (docs/simulation.md, step 7): every choice the
 * seed makes, which runnable task runs, the case a select starts from,
 * a latency, whether a fault falls and how, is an index among n
 * candidates, drawn from that purpose's stream. DEOX_SCHED_TRACE=FILE
 * writes them as they are made, a line each, "KIND INDEX N", with KIND
 * s for the schedule, c for select, l for a latency, f for whether a
 * fault falls (1) or not, a for how it falls, b for buggify's rate;
 * DEOX_SCHED_REPLAY=FILE takes them from a file instead, in order,
 * and the first candidate, 0, where the file has none, names another
 * kind or an index out of range. The streams are drawn from either
 * way, so what is not decided by the file is what the seed gives. */
static struct {
	FILE *trace;
	char *kind;
	uint64_t *idx;
	size_t n, at;
	bool replay;
} dx_simdec;

static uint64_t dx_sim_decide(char kind, uint64_t n, uint64_t raw) {
	uint64_t i = raw % n;
	if (dx_simdec.replay) {
		size_t k = dx_simdec.at++;
		i = k < dx_simdec.n && dx_simdec.kind[k] == kind && dx_simdec.idx[k] < n ? dx_simdec.idx[k] : 0;
	}
	if (dx_simdec.trace != NULL) fprintf(dx_simdec.trace, "%c %llu %llu\n", kind, (unsigned long long)i, (unsigned long long)n);
	return i;
}

static void dx_sim_trace_flush(void) {
	if (dx_simdec.trace != NULL) fflush(dx_simdec.trace);
}

static void dx_sim_decisions_open(uint64_t seed) {
	const char *path = getenv("DEOX_SCHED_REPLAY");
	if (path != NULL && path[0] != 0) {
		FILE *f = fopen(path, "r");
		if (f == NULL) {
			fprintf(stderr, "deox: DEOX_SCHED_REPLAY: cannot read %s: %s\n", path, strerror(errno));
			exit(2);
		}
		dx_simdec.replay = true;
		size_t cap = 0;
		char line[128];
		while (fgets(line, sizeof line, f) != NULL) {
			char k;
			unsigned long long i, n;
			if (line[0] == '#' || sscanf(line, "%c %llu %llu", &k, &i, &n) != 3) continue;
			if (dx_simdec.n == cap) {
				cap = cap ? cap * 2 : 1024;
				dx_simdec.kind = realloc(dx_simdec.kind, cap);
				dx_simdec.idx = realloc(dx_simdec.idx, cap * sizeof *dx_simdec.idx);
				if (dx_simdec.kind == NULL || dx_simdec.idx == NULL) dx_panic_cstr("out of memory");
			}
			dx_simdec.kind[dx_simdec.n] = k;
			dx_simdec.idx[dx_simdec.n++] = i;
		}
		fclose(f);
	}
	path = getenv("DEOX_SCHED_TRACE");
	if (path != NULL && path[0] != 0) {
		if ((dx_simdec.trace = fopen(path, "w")) == NULL) {
			fprintf(stderr, "deox: DEOX_SCHED_TRACE: cannot write %s: %s\n", path, strerror(errno));
			exit(2);
		}
		fprintf(dx_simdec.trace, "# the decisions of DEOX_SCHED=%llu (docs/simulation.md)\n", (unsigned long long)seed);
	}
}

static void dx_sim_seed(void) {
	const char *seed = getenv("DEOX_SCHED");
	dx_sim.seed = seed != NULL ? (uint64_t)strtoull(seed, NULL, 0) : 0;
	dx_sim_decisions_open(dx_sim.seed);
	uint64_t state = dx_sim.seed;
	dx_sim.sched = dx_rt_splitmix(&state);
	dx_sim.choice = dx_rt_splitmix(&state);
	uint64_t hash = dx_rt_splitmix(&state);
	dx_sim.entropy = dx_rt_splitmix(&state);
	dx_sim.net = dx_rt_splitmix(&state);
	dx_sim.faults = dx_rt_splitmix(&state);
	dx_sim.yields = dx_rt_splitmix(&state);
	/* The yield points (dx_sim_yield_point): none in a quarter of the
	 * runs, and in the others one in fifty, ten or three yields. */
	static const double yrates[4] = { 0, 0.02, 0.1, 0.3 };
	dx_sim.yield = yrates[dx_sim_decide('p', 4, dx_rt_splitmix(&dx_sim.yields))];
	const char *strict = getenv("DEOX_SCHED_STRICT");
	dx_sim.strict = strict != NULL && strict[0] != 0 && strcmp(strict, "0") != 0;
	/* buggify: off in a quarter of the runs, and else true at a rate
	 * of one in a hundred, one in ten or one in four. */
	static const double rates[4] = { 0, 0.01, 0.1, 0.25 };
	dx_sim.buggify = rates[dx_sim_decide('b', 4, dx_rt_splitmix(&dx_sim.faults))];
	dx_sim.lat_min = DX_SIM_LAT_MIN;
	dx_sim.lat_max = DX_SIM_LAT_MAX;
	uint64_t *keys[6] = { &dx_hash_k0, &dx_hash_k1, &dx_hash_a0, &dx_hash_a1, &dx_hash_b0, &dx_hash_b1 };
	for (int i = 0; i < 6; i++) *keys[i] = dx_rt_splitmix(&hash);
	dx_sim.now = DX_SIM_EPOCH_NS;
}
#endif

/* A program built for an x86-64 level (deox build -cpu, docs/simd.md)
 * runs only where the CPU has what the level promises: the compiler
 * may use any of it anywhere. What the C compiler was told is in its
 * macros, -march=x86-64-v3 or $DEOX_CFLAGS's own, and this asks the
 * CPU before main, rather than let the program die of an illegal
 * instruction. It and dx_cpu_x86_level are built for the baseline:
 * nothing they run may need the level, nor call what the C library
 * inlines, as _FORTIFY_SOURCE's fprintf, which is built for the level.
 * A constructor of the first priority, it runs before the others. */
#if defined(__x86_64__) && defined(__SSE4_2__)
#if defined(__AVX512F__)
#define DX_CPU_LEVEL 4
#elif defined(__AVX2__)
#define DX_CPU_LEVEL 3
#else
#define DX_CPU_LEVEL 2
#endif
__attribute__((constructor(101), target("arch=x86-64"))) static void dx_cpu_level(void) {
	const char *lacks = NULL;
	if (dx_cpu_x86_level(&lacks) < DX_CPU_LEVEL) {
		fputs("panic: this program is built for x86-64-v", stderr);
		fputc('0' + DX_CPU_LEVEL, stderr);
		fputs(" (deox build -cpu), and this CPU has no ", stderr);
		fputs(lacks, stderr);
		fputc('\n', stderr);
		fflush(stderr);
		abort();
	}
}
#endif

#ifdef DX_SIM
/* A draw from the faults' stream. */
static uint64_t dx_sim_fault_draw(void) { return dx_rt_splitmix(&dx_sim.faults); }

/* How a fault falls: one of n ways. */
static uint64_t dx_sim_fault_arg(uint64_t n) { return dx_sim_decide('a', n, dx_sim_fault_draw()); }

/* Whether a fault of probability p is injected now. */
static bool dx_sim_fault(double p) {
	if (p <= 0) return false;
	bool hit = (double)(dx_sim_fault_draw() >> 11) * 0x1p-53 < p;
	return dx_sim_decide('f', 2, hit ? 1 : 0) == 1;
}

/* Logs a fault that was injected, at the virtual time it was. */
__attribute__((format(printf, 1, 2))) static void dx_sim_log_fault(const char *fmt, ...) {
	int i = dx_sim.nfaults++;
	if (i >= DX_SIM_FAULT_LOG) return;
	if (dx_sim.flog == NULL && (dx_sim.flog = calloc(DX_SIM_FAULT_LOG, sizeof *dx_sim.flog)) == NULL) return;
	char what[320];
	va_list ap;
	va_start(ap, fmt);
	vsnprintf(what, sizeof what, fmt, ap);
	va_end(ap);
	int64_t t = dx_sim.now - DX_SIM_EPOCH_NS;
	char line[400];
	snprintf(line, sizeof line, "%lld.%06lld s: %s", (long long)(t / 1000000000), (long long)(t % 1000000000 / 1000), what);
	dx_sim.flog[i] = strdup(line);
}

/* Foreign code (docs/simulation.md, step 6): what a C function does,
 * the threads it starts, the clock it reads, is outside the
 * simulation. Each one called is counted, by its address, and named by
 * the dynamic linker where it can be, which it can for a library's;
 * one in the program itself is named by its offset there, the same in
 * every run. A child process is foreign code too, by its command. Under
 * DEOX_SCHED_STRICT the first of either ends the run. */
#define DX_SIM_FFI_SHOWN 10

/* A thread of C's own that called into the program (dx_callback_enter,
 * #2092). It runs beside the simulator's thread, so it touches none of
 * the simulator's state: its foreign calls are not counted (the thread
 * itself is foreign code, counted where the program called what started
 * it), and its panic reports only the seed (dx_sim_report). */
static __thread bool dx_sim_c_thread;

/* What such a thread cannot do under simulation, refused where it
 * begins: what it would read, draw or change is the simulator thread's,
 * which runs on beside it. */
__attribute__((noreturn)) static void dx_sim_c_thread_refuse(const char *what) {
	static __thread char msg[200];
	snprintf(msg, sizeof msg, "a callback from a thread that is not the program's cannot %s under simulation", what);
	dx_panic_cstr(msg);
}
#define DX_SIM_OFF(what) \
	do { \
		if (dx_sim_c_thread) dx_sim_c_thread_refuse(what); \
	} while (0)

static void dx_sim_foreign_at(const void *fp, const char *what) {
	if (dx_sim_c_thread) return;
	for (int i = 0; i < dx_sim.nffi; i++) {
		if (fp != NULL ? dx_sim.ffi[i].fp == fp : dx_sim.ffi[i].fp == NULL && strcmp(dx_sim.ffi[i].name, what) == 0) {
			dx_sim.ffi[i].n++;
			return;
		}
	}
	char name[300];
	if (what != NULL) {
		snprintf(name, sizeof name, "%s", what);
	} else {
		snprintf(name, sizeof name, "a C function");
#if !defined(_WIN32)
		Dl_info info;
		if (dladdr != NULL && dladdr(fp, &info) != 0) {
			if (info.dli_sname != NULL) snprintf(name, sizeof name, "%s", info.dli_sname);
			else if (info.dli_fbase != NULL) snprintf(name, sizeof name, "the C function at +0x%llx", (unsigned long long)((uintptr_t)fp - (uintptr_t)info.dli_fbase));
		}
#endif
	}
	if (dx_sim.strict) {
		static char msg[512];
		snprintf(msg, sizeof msg, "this test called foreign code, %s, under -sched=strict: what C code does is outside the simulation, so a seed need not repeat it; run the test without strict, or keep the call out of it (DEOX_SCHED=%llu)", name, (unsigned long long)dx_sim.seed);
		dx_panic_cstr(msg);
	}
	struct dx_sim_ffi *grown = realloc(dx_sim.ffi, sizeof *grown * (dx_size)(dx_sim.nffi + 1));
	if (grown == NULL) dx_panic_cstr("out of memory");
	dx_sim.ffi = grown;
	dx_sim.ffi[dx_sim.nffi].fp = fp;
	dx_sim.ffi[dx_sim.nffi].name = strdup(name);
	dx_sim.ffi[dx_sim.nffi].n = 1;
	dx_sim.nffi++;
}

/* dx_foreign_call's: the carrier of every foreign call cgen makes
 * begins with the C function's pointer. */
static void dx_sim_foreign(const void *arg) { dx_sim_foreign_at(*(void *const *)arg, NULL); }

/* The line that says a run called foreign code, and what. */
static void dx_sim_foreign_report(void) {
	if (dx_sim_c_thread || dx_sim.nffi == 0) return;
	fprintf(stderr, "simulation: this run called foreign code (");
	for (int i = 0; i < dx_sim.nffi && i < DX_SIM_FFI_SHOWN; i++)
		fprintf(stderr, "%s%s %llu time%s", i > 0 ? ", " : "", dx_sim.ffi[i].name, (unsigned long long)dx_sim.ffi[i].n, dx_sim.ffi[i].n == 1 ? "" : "s");
	if (dx_sim.nffi > DX_SIM_FFI_SHOWN) fprintf(stderr, ", and %d more", dx_sim.nffi - DX_SIM_FFI_SHOWN);
	fprintf(stderr, "): the schedule of its tasks repeats, what the C code did need not\n");
	fflush(stderr);
}

/* What a failed run says of itself, after its own report: the seed,
 * how many switches it made, the virtual time, and the faults injected. */
static void dx_sim_report(void) {
	dx_sim_trace_flush();
	if (dx_sim_c_thread) {
		/* The switches, the clock, the faults and the foreign calls are
		 * the simulator thread's, which runs on. The seed was set before
		 * any thread of C's began. */
		fprintf(stderr, "simulation: DEOX_SCHED=%llu, the panic on a thread of C's own, outside the simulation\n", (unsigned long long)dx_sim.seed);
		fflush(stderr);
		return;
	}
	int64_t t = dx_sim.now - DX_SIM_EPOCH_NS;
	fprintf(stderr, "simulation: DEOX_SCHED=%llu, %llu switch%s, %d fault%s, %lld.%03lld s virtual\n", (unsigned long long)dx_sim.seed,
		(unsigned long long)dx_sim.switches, dx_sim.switches == 1 ? "" : "es", dx_sim.nfaults, dx_sim.nfaults == 1 ? "" : "s", (long long)(t / 1000000000), (long long)(t % 1000000000 / 1000000));
	for (int i = 0; i < dx_sim.nfaults && i < DX_SIM_FAULT_LOG; i++)
		if (dx_sim.flog != NULL && dx_sim.flog[i] != NULL) fprintf(stderr, "  fault at %s\n", dx_sim.flog[i]);
	if (dx_sim.nfaults > DX_SIM_FAULT_LOG) fprintf(stderr, "  and %d more\n", dx_sim.nfaults - DX_SIM_FAULT_LOG);
	fflush(stderr);
	dx_sim_foreign_report();
}

/* Disk faults (sim.disk) on the runtime's calls on files. A descriptor
 * that is not a regular file, a pipe or a terminal, never fails here:
 * the program's output is not the disk. */
enum { DX_DISK_OPEN, DX_DISK_READ, DX_DISK_WRITE, DX_DISK_RENAME, DX_DISK_SYNC };

static bool dx_sim_is_file(int fd) {
	struct stat st;
	return fd >= 0 && fstat(fd, &st) == 0 && S_ISREG(st.st_mode);
}

/* The error to fail op with, or 0: EIO, or for a write ENOSPC as
 * often, at sim.disk's rate of errors, or of failed syncs for a sync. */
static int dx_sim_disk_fault(int op, int fd) {
	/* A thread of C's own: no fault, and no draw from the faults' stream. */
	if (dx_sim_c_thread) return 0;
	double p = op == DX_DISK_SYNC ? dx_sim.disk_fsync : dx_sim.disk_error;
	if (p <= 0 || (fd >= 0 && !dx_sim_is_file(fd))) return 0;
	if (!dx_sim_fault(p)) return 0;
	static const char *ops[] = { "an open", "a read", "a write", "a rename", "a sync" };
	int e = op == DX_DISK_WRITE && dx_sim_fault_arg(2) == 1 ? ENOSPC : EIO;
	dx_sim_log_fault("%s failed with %s", ops[op], e == EIO ? "EIO" : "ENOSPC");
	return e;
}

/* How much of a write of n bytes to fd is made before it fails with
 * ENOSPC, at sim.disk's rate of short writes; n when it is not cut. */
static dx_size dx_sim_short_write(int fd, dx_size n) {
	if (dx_sim_c_thread || n < 2 || dx_sim.disk_short <= 0 || !dx_sim_is_file(fd) || !dx_sim_fault(dx_sim.disk_short)) return n;
	dx_size k = 1 + (dx_size)dx_sim_fault_arg((uint64_t)(n - 1));
	dx_sim_log_fault("a write of %zu bytes stopped after %zu, with ENOSPC", (size_t)n, (size_t)k);
	return k;
}

void dx_rt_sim_disk(double error, double short_write, double fsync) {
	DX_SIM_OFF("change the simulation");
	dx_sim.disk_error = error;
	dx_sim.disk_short = short_write;
	dx_sim.disk_fsync = fsync;
}

bool dx_rt_sim_buggify(void) {
	if (dx_sim_c_thread || !dx_sim_fault(dx_sim.buggify)) return false;
	dx_sim_log_fault("buggify");
	return true;
}
#else
void dx_rt_sim_disk(double error, double short_write, double fsync) {
	DX_UNUSED(error);
	DX_UNUSED(short_write);
	DX_UNUSED(fsync);
}

bool dx_rt_sim_buggify(void) { return false; }
#endif

void dx_init(int argc, char **argv) {
	dx_argc = argc;
	dx_argv = argv;
#ifdef DX_SIM
	/* The hash keys are the seed's too. */
	dx_sim_seed();
#else
	dx_hash_seed();
#endif
	dx_os_init();
	/* The CPU's word is read now: a word of DEOX_CPU it does not know
	 * is said at the start and not at the first question, and that
	 * question, asked from a @noalloc function, does not read the
	 * environment, which allocates on Windows. */
	dx_cpu_word();
#ifndef DX_SIM
	const char *seed = getenv("DEOX_SEED");
	if (seed != NULL) {
		uint32_t v = (uint32_t)strtoul(seed, NULL, 10);
		if (v != 0) dx_rand_state = v;
	}
#endif
}

static void dx_unwind(const char *msg, size_t len);
static void dx_backtrace(void);
static bool dx_panic_again(const char *msg);
__attribute__((noreturn)) static void dx_panic_wait(const char *msg);

/* The profiler and the task dump live in their own section at the end of
 * this file; these are its hooks in the rest of the runtime. */
enum { DX_THR_WORKER, DX_THR_TIMER, DX_THR_POLLER };
enum {
	DX_WAIT_NONE, DX_WAIT_CHAN_SEND, DX_WAIT_CHAN_RECV, DX_WAIT_SELECT, DX_WAIT_FOREVER,
	DX_WAIT_SLEEP, DX_WAIT_FD, DX_WAIT_WG, DX_WAIT_MUTEX,
	DX_WAIT_MAIN_THREAD /* not in dx_debug_layout: the scripts say "parked" */
};
static void dx_prof_init(void);
static void dx_prof_thread_start(int kind, void *worker);
static void dx_prof_poll_event(void);
static void dx_prof_slab(char *base);
static void dx_prof_flush(void);
static bool dx_prof_cpu_running(void);

__attribute__((noreturn)) void dx_stack_overflow(void) {
	/* The limit leaves a margin, so this runs on the overflowing task's
	 * own stack. */
	dx_panic_cstr("stack overflow");
}

__attribute__((noreturn)) void dx_xl_panic(void) {
	dx_panic_cstr("exclusivity violation: the object is modified through a shared handle while a borrow through another handle is live");
}

/* A full count's text names the number the target's count holds (SPEC
 * §11.21). */
__attribute__((noreturn, cold)) void dx_xl_trap(unsigned x) {
	if (x != DX_XL_EXCL - 1) dx_xl_panic();
#if UINTPTR_MAX > 0xffffffffu
	dx_panic_cstr("too many borrows of one object at once: its header counts 2147483647");
#else
	dx_panic_cstr("too many borrows of one object at once: a 32-bit target's header counts 32767");
#endif
}

/* On Android a panic's message goes to logcat as well: an app's
 * standard error goes nowhere. The trace stays on standard error, which
 * a test run through adb shows. */
#if defined(__ANDROID__)
#include <android/log.h>
static void dx_panic_log(const char *msg, int len) {
	__android_log_print(ANDROID_LOG_FATAL, "deox", "panic: %.*s", len, msg);
}
#else
#define dx_panic_log(msg, len) ((void)0)
#endif

#ifndef DX_SIM
static void dx_sched_report_if(void);
#endif

static void dx_panic_note_wait(const char *msg);

/* wait: msg refuses a wait (dx_panic_wait). */
__attribute__((noreturn)) static void dx_panic_at(const char *msg, bool wait) {
	DX_FX_CHECK(4, "panics");
	DX_FX_PANICKING();
	fflush(stdout);
	/* A refused wait met again by a cleanup of its own unwind: said
	 * once, and the cleanups left run as the first panic's would have. */
	bool again = dx_panic_again(msg);
	if (wait && !again) dx_panic_note_wait(msg);
	if (!again) {
		fprintf(stderr, "panic: %s\n", msg);
		dx_panic_log(msg, (int)strlen(msg));
		fflush(stderr);
		dx_backtrace();
#ifdef DX_SIM
		dx_sim_report();
#endif
	}
	dx_unwind(msg, strlen(msg));
	fflush(stdout);
	dx_cov_flush();
	dx_prof_flush();
#ifndef DX_SIM
	dx_sched_report_if();
#endif
	abort();
}

__attribute__((noreturn)) void dx_panic_cstr(const char *msg) { dx_panic_at(msg, false); }

__attribute__((noreturn)) void dx_panic(dx_string msg) {
	DX_FX_CHECK(4, "panics");
	DX_FX_PANICKING();
	fflush(stdout);
	fprintf(stderr, "panic: %.*s\n", (int)msg.len, dx_str_data(msg));
	dx_panic_log(dx_str_data(msg), (int)msg.len);
	fflush(stderr);
	dx_backtrace();
#ifdef DX_SIM
	dx_sim_report();
#endif
	dx_unwind(dx_str_data(msg), msg.len);
	fflush(stdout);
	dx_cov_flush();
	dx_prof_flush();
#ifndef DX_SIM
	dx_sched_report_if();
#endif
	abort();
}

/* print and eprint write the line with one write(2) each under a lock,
 * so lines from different tasks never interleave and a write through
 * os.stdout() never overtakes an earlier print. */
static void dx_write_raw(int fd, const char *p, dx_size left) {
	while (left > 0) {
		ssize_t n = write(fd, p, left);
		if (n < 0) {
			if (errno == EINTR) continue;
			return;
		}
		p += n;
		left -= (dx_size)n;
	}
}

static inline uint32_t dx_block_begin(void);
static void dx_block_end(uint32_t call);

/* A write to a terminal, a pipe or a file may block (dx_block_begin):
 * the lock is taken and released in between, on one thread. */
static void dx_print_fd(int fd, dx_string s, bool line) {
	char buf[4096];
	uint32_t call = dx_block_begin();
	pthread_mutex_lock(&dx_print_mu);
	if (!line) {
		dx_write_raw(fd, dx_str_data(s), s.len);
	} else if (s.len < sizeof buf) {
		memcpy(buf, dx_str_data(s), s.len);
		buf[s.len] = '\n';
		dx_write_raw(fd, buf, s.len + 1);
	} else {
		dx_write_raw(fd, dx_str_data(s), s.len);
		dx_write_raw(fd, "\n", 1);
	}
	pthread_mutex_unlock(&dx_print_mu);
	dx_block_end(call);
}

/* println and eprintln, and the runtime's own lines: the text and a
 * newline, in one piece. */
void dx_print(dx_string s) {
	DX_FX_CHECK(8, "writes to a file");
	dx_print_fd(1, s, true);
}
void dx_eprint(dx_string s) {
	DX_FX_CHECK(8, "writes to a file");
	dx_print_fd(2, s, true);
}
/* print and eprint: the text alone (SPEC 5.5). */
void dx_print_text(dx_string s) {
	DX_FX_CHECK(8, "writes to a file");
	dx_print_fd(1, s, false);
}
void dx_eprint_text(dx_string s) {
	DX_FX_CHECK(8, "writes to a file");
	dx_print_fd(2, s, false);
}

/* The memory of boxes (deox_core.h, dx_box_new). A box of up to 128
 * bytes comes from a cache of the thread: a free list for each size, in
 * steps of 16 bytes, filled from chunks of 64 KiB, and a freed box goes
 * on the list of the thread that frees it. This is what a counted tree
 * costs most: once the scheduler has started its workers, the C library
 * takes a lock on every malloc and free, and keeps few freed blocks of a
 * size for the thread to take back. The chunks are never given back; the
 * blocks in them serve boxes of their size again.
 *
 * The live count is the sum of each thread's, which only that thread
 * changes. A task may resume on another thread after it parks, so the
 * thread's cache is read inside these functions, which never park, and
 * not in generated code. The address sanitizer sees every box: under it,
 * and while the memory profiler runs, a box is the C library's. */
#define DX_BOX_STEPS 8
#define DX_BOX_CHUNK 65536

typedef struct dx_box_cache {
	void *free[DX_BOX_STEPS];
	char *bump, *end;
	_Alignas(8) int64_t live; /* aligned for a lock-free atomic on i386 too */
	struct dx_box_cache *next;
} dx_box_cache;

static __thread dx_box_cache *dx_bcache;
static dx_box_cache *dx_bcaches; /* every thread's, for dx_box_live; pushed by compare-and-swap */

static __attribute__((noinline)) dx_box_cache *dx_bcache_make(void) {
	dx_box_cache *c = calloc(1, sizeof *c);
	if (c == NULL) dx_panic_cstr("out of memory");
	c->next = __atomic_load_n(&dx_bcaches, __ATOMIC_ACQUIRE);
	while (!__atomic_compare_exchange_n(&dx_bcaches, &c->next, c, true, __ATOMIC_RELEASE, __ATOMIC_ACQUIRE)) {
	}
	dx_bcache = c;
	return c;
}

static inline dx_box_cache *dx_bcache_get(void) {
	dx_box_cache *c = dx_bcache;
	return __builtin_expect(c != NULL, 1) ? c : dx_bcache_make();
}

static inline dx_hdr *dx_box_mem(dx_box_cache *c, size_t n) {
	dx_hdr *h;
#ifndef DX_ASAN
	if (__builtin_expect(n <= 16 * DX_BOX_STEPS && !dx_memprof_on, 1)) {
		unsigned k = (unsigned)((n + 15) >> 4);
		h = c->free[k - 1];
		if (h != NULL) {
			c->free[k - 1] = *(void **)h;
		} else {
			size_t size = (size_t)k << 4;
			if ((size_t)(c->end - c->bump) < size) {
				/* The cache keeps its old chunk's end until a new one
				 * comes: a refusal leaves no bump at NULL behind it
				 * (#2103, TestAllocSiteRows). */
				char *chunk = malloc(DX_BOX_CHUNK);
				if (chunk == NULL) dx_panic_cstr("out of memory");
				c->bump = chunk;
				c->end = chunk + DX_BOX_CHUNK;
			}
			h = (dx_hdr *)c->bump;
			c->bump += size;
		}
		dx_hdr_init(h);
		h->flags = (uint16_t)(k << DX_CLASS_SHIFT);
		return h;
	}
#endif
	h = malloc(n);
	if (h == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(h);
	return h;
}

dx_hdr *dx_box_new(size_t n) {
	DX_FX_CHECK(2, "allocates a box");
	dx_box_cache *c = dx_bcache_get();
	__atomic_store_n(&c->live, c->live + 1, __ATOMIC_RELAXED);
	return dx_box_mem(c, n);
}

/* The box of an interface value (deox_core.h): the cache's memory, not
 * counted among the live boxes, which are the handles' (runtime.live_boxes). */
dx_hdr *dx_box_raw(size_t n) {
	DX_FX_CHECK(2, "allocates a box");
	return dx_box_mem(dx_bcache_get(), n);
}

void dx_box_free(dx_hdr *h) {
	DX_FX_CHECK(2, "frees a box");
	unsigned k = (h->flags & DX_CLASS_MASK) >> DX_CLASS_SHIFT;
	if (k == 0) {
		free(h);
		return;
	}
	dx_box_cache *c = dx_bcache_get();
	*(void **)h = c->free[k - 1];
	c->free[k - 1] = h;
}

void dx_box_live_dec(void) {
	dx_box_cache *c = dx_bcache_get();
	__atomic_store_n(&c->live, c->live - 1, __ATOMIC_RELAXED);
}

dx_size dx_box_live(void) {
	int64_t n = 0;
	for (dx_box_cache *c = __atomic_load_n(&dx_bcaches, __ATOMIC_ACQUIRE); c != NULL; c = c->next)
		n += __atomic_load_n(&c->live, __ATOMIC_RELAXED);
	return n < 0 ? 0 : (dx_size)n;
}

/* The core's thread-local storage (its collector's lists); the cells of
 * recursive values keep their release list per task (dx_cells_now). */
#define DX_CELL_TLS __thread
#include "deox_core.c"

/* Floats are formatted exactly, as the freestanding build formats
 * them, never by the C library into a buffer of a fixed size: the
 * digits are the same on every backend and target, and every NaN is
 * "nan" (SYNTAX §19), where glibc writes "-nan" for x86's default NaN. */
#include "deox_float.c"

/* ------------------------------------------------------------------ */
/* Context switching                                                   */

/* The saved registers, dx_ctx, and the three routines below are the
 * system's and the processor's (deox_os.h). */

/* void dx_ctx_switch(dx_ctx *from, dx_ctx *to): saves the callee-saved
 * state into from, restores to, and continues there. */
void dx_ctx_switch(dx_ctx *from, dx_ctx *to);

/* void dx_call_on_stack(void *sp, void (*fn)(void *), void *arg): calls
 * fn(arg) with the stack pointer at sp (16-byte aligned) and returns on
 * the original stack. The frame pointer, callee-saved, carries the
 * original stack pointer across the call. */
void dx_call_on_stack(void *sp, void (*fn)(void *), void *arg);

/* int dx_stack_strip(void): what a prologue check calls when the stack
 * pointer is in the lowest DX_STACK_MARGIN bytes of a default-sized
 * stride. The answer is dx_stack_strip_c's: nonzero at the end of the
 * stack, zero at a stride boundary inside a larger one. Every general
 * register but the result's is returned as it was found, which is what
 * the callers were promised (deox.h): on x86-64 all of them, and the C
 * function is built not to touch the vector ones; on arm64 x9 to x15 on
 * top of what the C convention keeps. The x86-64 version may be entered
 * with the stack pointer at any alignment, so it aligns it itself. */
int dx_stack_strip_c(uintptr_t sp);

/* ------------------------------------------------------------------ */
/* Tasks                                                               */

enum { DX_RUNNABLE, DX_RUNNING, DX_PARKED, DX_FINISHED };

struct dx_sel;

/* A sleeping task's place among the timers: in the sleeper's frame, and
 * in the heap from the push to the moment it fires or is taken out. */
typedef struct dx_timer {
	int64_t deadline;
	dx_task *task;
	int at;             /* its index in the heap, -1 when not in it */
	struct dx_sel *sel; /* shared with a channel waiter in dx_sleep_or, else NULL */
	/* A channel timer (time.after, Timer, Ticker) has no task: it sends a
	 * unit on ch, without waiting, each time it fires, and fires again
	 * period later when period is not 0. It is malloc'd and counted:
	 * one count while it is in the heap or firing, one for its owner. */
	dx_chan *ch;
	int64_t period;
	int refs;     /* under dx_timer_mu */
	bool stopped; /* under dx_timer_mu: the owner called it off */
	/* A deadline timer (a context's, a scope's within) has neither: it
	 * cancels scope with DeadlineExceeded when it fires, then frees
	 * itself. */
	dx_scope *scope;
} dx_timer;

struct dx_task {
	dx_pad *pads; /* cleanup handlers of the live frames, innermost first */
	/* The stack scrub's mark (dx_scrub_low) while the task is off its
	 * thread, put back where it runs next (dx_pads_in): the task's own,
	 * so that a task that parks inside a marked body keeps it, whichever
	 * thread runs it next and whatever ran there meanwhile, and a stale
	 * mark of another task never lies in its stack. 0, no entry active,
	 * as calloc makes it. */
	uintptr_t scrub;
	/* Its drops in progress and those deferred (deox_core.h, #1377):
	 * the task's, since a drop may park and go on on another thread. */
	dx_drops drops;
	/* The list of its release of a recursive value's cells, on that
	 * release's stack while it runs, NULL otherwise (deox_core.c,
	 * dx_cell_release): the task's, since a release may park and go on
	 * on another thread (#2078). */
	dx_cells *cells;
	/* The head of the list of the mutexes it holds through lock and get
	 * (deox.h, dx_mu_held): the task's, since f may park and go on on
	 * another thread (#2105). */
	dx_mutex *held;
	/* Cycle-root buffer: candidate boxes whose count dropped without
	 * reaching zero (SPEC §2.4). Per task, so no synchronisation. */
	dx_roots gc;
	dx_ctx ctx;
	void *stack;
	dx_size stack_size;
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
	dx_task *next; /* run queue link */
	/* Set by a parking task: unlocked by the worker once the task is off
	 * its stack, so a waker can never resume a task that is still running. */
	pthread_mutex_t **unlock_after;
	int unlock_count;
	/* For the task dump and the profiler: what a parked task waits on,
	 * the frame of the innermost foreign call, and whether stack and
	 * stack_size are being swapped (dx_with_stack) and disagree. */
	int wait;
	void *wait_on;
	uintptr_t task_fp;
	volatile bool swapping;
	/* Captures are destroyed outside cancellation, but a group dropped
	 * there must still recognize its own task and never join itself.
	 * This flag fits beside swapping without growing every task. */
	bool cleaning_captures;
#if defined(DX_LIB) && !defined(DX_SIM)
	/* The wait group of the group or scope that counts this task while
	 * it runs (dx_spawn_scoped), for a library's start: an initialiser
	 * that joins it while the task waits for the start panics (#2293). */
	struct dx_wg *counted_in;
#endif
	/* runtime.main_thread: how deep the task is in calls of it, while it
	 * holds the program's first thread or waits for it (dx_host);
	 * host_next, below, links the waiters. Beside the two flags, in
	 * what their alignment left, so that held (#2105) grows no task. */
	int host;
	dx_scope *scope; /* the task scope's node (dx_spawn_scoped), or NULL */
	dx_chan *stop;    /* and its stop channel, read at every park */
	dx_task *host_next;
	/* gpu.cpu(): the group of a kernel's invocation the task runs, or
	 * NULL (dx_gpu_group_run). */
	struct dx_gpu_group *gpu;
	/* The wait the task's panic refused (dx_panic_wait), or NULL: a
	 * cleanup of that panic's unwind that meets the same refusal again,
	 * a group's drop joining the group whose wait panicked, ends the
	 * same way without saying it a second time (#2334). */
	const char *panicked;
#ifdef DX_SIM
	int sim_host; /* the simulated host it runs as (sim.host), 0 for 127.0.0.1 */
#endif
#ifdef DX_ASAN
	void *asan_fake; /* the sanitizer's fake frames of this task while it is off a thread */
#endif
#ifdef DX_TSAN
	void *tsan_fiber; /* ThreadSanitizer's state of this task, made when it first runs */
#endif
#ifdef DX_EFFECTS
	struct dx_fx_stack *fx; /* the effects in force (dx_fx_enter), made on first use */
#endif
};

/* The last word of a task's stack names the task while it lives: the
 * task dump finds every task by reading that word of every stack, so
 * spawning one costs a store and no lock. */
#define DX_STACK_OWNER(stack, size) ((dx_task **)((char *)(stack) + (size) - sizeof(dx_task *)))
static dx_task *dx_main_task_ptr;

#define DX_LOCAL_CAP 256

/* A worker is two things, as in Go: the state tasks are scheduled
 * with (dx_proc: the next slot, the ring, what a thread caches while it
 * runs tasks), of which there are DEOX_WORKERS, and the OS thread that
 * holds one and runs its tasks (dx_worker). They part when a task stays
 * in foreign code: the thread is C's for as long as the call lasts, and
 * the monitor gives the state to another thread (dx_mon_scan) so that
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
typedef struct dx_proc {
	int id;
	_Atomic uint32_t status;
	uint32_t fcall; /* the holder's */
	/* The task readied last by the running task: run next, on this very
	 * thread, so a hand-off between two tasks never leaves the core. Only
	 * the holder fills it; a worker with nothing to do takes from it what
	 * has waited DX_NEXT_GRACE_NS (dx_steal_next), which next_seq, counting
	 * the fills, lets it tell. */
	_Atomic(dx_task *) runnext;
	_Atomic uint32_t next_seq;
	uint32_t *seen;   /* dx_steal_next's: the other procs' next_seq */
	int64_t noted_at; /* and when they were noted, or 0 */
	uint32_t tick;    /* scheduling turns, for the fairness checks */
	/* A ring of runnable tasks; stealers take from it under mu. */
	pthread_mutex_t mu;
	dx_task *local[DX_LOCAL_CAP];
	uint32_t head, tail;
	uint32_t rng;
	bool spinning; /* counted in dx_sched.spinning */
	/* What DEOX_SCHED_STATS counts (dx_sched_count): written by the
	 * proc's holder alone, read at exit. */
	struct {
		_Atomic uint64_t yields, tries, steals, parks, woken;
	} st;
	/* A few stacks of finished tasks, reused without the global lock. */
	void *stacks[16];
	int nstacks;
	struct dx_proc *pending; /* dx_mon.pending's link */
	bool refused;            /* pending for a refused thread (dx_mon.nrefused) */
} dx_proc;

typedef struct dx_worker {
	dx_ctx ctx; /* the thread's scheduler loop, while a task runs */
	dx_task *current;
	int id; /* the thread's number: its place in dx_stop.threads */
	/* The proc this thread holds, or left when it entered foreign code;
	 * NULL once it found that one taken (dx_proc_retake), until it is
	 * given another. Only the thread itself reads it, and writes it but
	 * for the monitor's gift to a spare. */
	dx_proc *p;
	bool ending; /* this thread began the end of the process (dx_stop) */
	/* A thread without a proc waits here for one (dx_spare_wait). */
	struct dx_worker *spare_next;
	pthread_cond_t cv;
#ifdef DX_ASAN
	/* The thread's own stack, as the sanitizer reported it when the
	 * first task left it, and its fake frames while a task runs. */
	const void *asan_bottom;
	size_t asan_size;
	void *asan_fake;
#endif
#ifdef DX_TSAN
	void *tsan_fiber; /* the thread's own, taken when its first task runs */
#endif
} dx_worker;

static __thread dx_worker *dx_cur_worker;

/* A task may resume on another OS thread after it parks, so thread-local
 * state must be re-read through a call the compiler cannot hoist across
 * the switch. */
static __attribute__((noinline)) dx_worker *dx_worker_now(void) {
	__asm__ volatile("" ::: "memory");
	return dx_cur_worker;
}

uintptr_t dx_stack_mask;

/* AddressSanitizer keeps the bounds of the stack each thread is on: it
 * unpoisons that stack at a call that does not return and keeps its
 * fake frames by it. The runtime moves between stacks of its own, which
 * the sanitizer has to be told at every move or it reports the frames
 * of one stack as wild writes into another: the fiber interface of
 * <sanitizer/common_interface_defs.h>, a start before each switch and a
 * finish after it. Each of the four functions goes next to an
 * dx_ctx_switch and is nothing in an uninstrumented build; a call on
 * another stack (dx_call_on_stack) goes through DX_CALL_ON_STACK. */
#ifdef DX_ASAN
void __sanitizer_start_switch_fiber(void **fake_stack_save, const void *bottom, size_t size);
void __sanitizer_finish_switch_fiber(void *fake_stack_save, const void **bottom_old, size_t *size_old);

/* The worker is about to run t. */
static void dx_san_to_task(dx_worker *w, dx_task *t) {
	__sanitizer_start_switch_fiber(&w->asan_fake, t->stack, t->stack_size);
}
/* The worker is back on its thread's stack. */
static void dx_san_in_worker(dx_worker *w) {
	__sanitizer_finish_switch_fiber(w->asan_fake, NULL, NULL);
}
/* t is about to leave its stack for the worker's, for good when it has
 * ended: its fake frames are then freed, not kept. */
static void dx_san_to_worker(dx_task *t, bool ended) {
	dx_worker *w = dx_worker_now();
	__sanitizer_start_switch_fiber(ended ? NULL : &t->asan_fake, w->asan_bottom, w->asan_size);
}
/* t runs, for the first time or again, perhaps on another thread: the
 * stack it came from is that thread's. */
static void dx_san_in_task(dx_task *t) {
	const void *bottom;
	size_t size;
	__sanitizer_finish_switch_fiber(t->asan_fake, &bottom, &size);
	t->asan_fake = NULL;
	dx_worker *w = dx_worker_now();
	w->asan_bottom = bottom;
	w->asan_size = size;
}

/* What the sanitizer does unless ASAN_OPTIONS says otherwise. Its check
 * for a use after return moves the locals of a function into fake
 * frames off the stack, which it keeps per thread: those of a task that
 * is parked when the process ends are out of the leak check's sight,
 * and what only they point to is reported as leaked. The stacks
 * themselves it can be shown (dx_lsan_stacks), so the locals stay there. */
__attribute__((used, visibility("default"), no_sanitize("address"))) const char *__asan_default_options(void) {
	return "detect_stack_use_after_return=0";
}

typedef struct dx_asan_call {
	void (*fn)(void *);
	void *arg;
} dx_asan_call;

static void dx_asan_called(void *p) {
	dx_asan_call *c = p;
	const void *bottom;
	size_t size;
	__sanitizer_finish_switch_fiber(NULL, &bottom, &size);
	c->fn(c->arg);
	__sanitizer_start_switch_fiber(NULL, bottom, size);
}

void dx_call_on_stack(void *sp, void (*fn)(void *), void *arg);
/* fn(arg) on the stack [bottom, bottom + size), entered at sp. */
static void dx_asan_call_on_stack(void *sp, void (*fn)(void *), void *arg, const void *bottom, size_t size) {
	dx_asan_call c = { fn, arg };
	void *fake = NULL;
	__sanitizer_start_switch_fiber(&fake, bottom, size);
	dx_call_on_stack(sp, dx_asan_called, &c);
	__sanitizer_finish_switch_fiber(fake, NULL, NULL);
}
#define DX_CALL_ON_STACK(sp, fn, arg, bottom, size) dx_asan_call_on_stack(sp, fn, arg, bottom, size)
/* The leak check at the end of the process looks for what nothing
 * points to, starting from the threads' stacks and the globals. A task
 * parked then, a timer not yet due, a reader nobody closed, holds what
 * it owns on a stack the checker does not know: the stacks are named
 * as places to start from. What that costs a test: a stale copy of a
 * pointer anywhere in a task's stack keeps its block reachable, so one
 * lost block may go unreported (one lost, none reported; 1000 lost,
 * 998). And a panic ends the process through abort(), a signal ends it
 * too, and the check runs at neither: a leak shows only in a run that
 * exits, and a test meant to show one loses many blocks. */
void __lsan_register_root_region(const void *p, size_t size);
void __lsan_unregister_root_region(const void *p, size_t size);
#define dx_lsan_stacks(p, size) __lsan_register_root_region(p, size)
#define dx_tsan_gone(t) ((void)0)
#define dx_tsan_task_unlocks(m, n) ((void)0)
#define DX_PLAIN_UNLOCK_AFTER 1
#define dx_lsan_stacks_gone(p, size) __lsan_unregister_root_region(p, size)
/* Where the stack pointer is, about: see DX_STACK_CHECK. */
#define DX_SP_HERE() ((uintptr_t)__builtin_frame_address(0))
#elif defined(DX_TSAN)
/* ThreadSanitizer keeps a shadow call stack and a clock per thread, and
 * is told of each switch between task stacks as a switch of fibers
 * (<sanitizer/tsan_interface.h>): a task is a fiber of its own, made
 * the first time it runs and destroyed when it has ended, and a worker
 * switches back to its thread's fiber. The switch carries the clock, so
 * what a task did before it parked happens before what it does on the
 * thread that resumes it, as the run queues already order it. */
void *__tsan_get_current_fiber(void);
void *__tsan_create_fiber(unsigned flags);
void __tsan_destroy_fiber(void *fiber);
void __tsan_switch_to_fiber(void *fiber, unsigned flags);

/* The two switches are not instrumented, not even their entry and exit:
 * each starts on one fiber and returns on the other, and the sanitizer
 * keeps a shadow call stack per fiber. An exit on the fiber that never
 * saw the entry pops it below its bottom, which on a task's first run
 * is a write before the start of the new fiber's stack. */
#ifdef __clang__
#define DX_TSAN_SWITCH __attribute__((noinline, disable_sanitizer_instrumentation))
#else
#define DX_TSAN_SWITCH __attribute__((noinline, no_sanitize("thread")))
#endif

static DX_TSAN_SWITCH void dx_san_to_task(dx_worker *w, dx_task *t) {
	if (w->tsan_fiber == NULL) w->tsan_fiber = __tsan_get_current_fiber();
	if (t->tsan_fiber == NULL) t->tsan_fiber = __tsan_create_fiber(0);
	__tsan_switch_to_fiber(t->tsan_fiber, 0);
}
static DX_TSAN_SWITCH void dx_san_to_worker(dx_task *t, bool ended) {
	DX_UNUSED(t);
	DX_UNUSED(ended);
	__tsan_switch_to_fiber(dx_worker_now()->tsan_fiber, 0);
}
#define dx_san_in_worker(w) ((void)0)
#define dx_san_in_task(t) ((void)0)
#define dx_tsan_gone(t) do { if ((t)->tsan_fiber != NULL) __tsan_destroy_fiber((t)->tsan_fiber); } while (0)
/* A task that parks holds mutexes its worker releases once the task is
 * off its stack (dx_park). To ThreadSanitizer a fiber is a thread, and
 * the worker's fiber does not hold what the task's locked. The task's
 * fiber is told it unlocked them as it leaves, the release its next
 * waker acquires; the worker's fiber is told it locked each just
 * before it unlocks it for real, so that the unlock is the owner's and
 * its release covers what the worker did with the task meanwhile
 * (unlock_after cleared, say). The worker holds one at a time, so the
 * order of locks it is told of is no order at all. */
int __tsan_mutex_pre_unlock(void *addr, unsigned flags);
void __tsan_mutex_post_unlock(void *addr, unsigned flags);
void __tsan_mutex_pre_lock(void *addr, unsigned flags);
void __tsan_mutex_post_lock(void *addr, unsigned flags, int recursion);
static void dx_tsan_task_unlocks(pthread_mutex_t **m, int n) {
	for (int i = 0; i < n; i++) {
		(void)__tsan_mutex_pre_unlock(m[i], 0);
		__tsan_mutex_post_unlock(m[i], 0);
	}
}
static void dx_unlock_after(pthread_mutex_t **m, int n) {
	/* The list is on the task's stack: read once, before anything is
	 * let go and the task can run again. */
	pthread_mutex_t *mus[n > 0 ? n : 1];
	for (int i = 0; i < n; i++) mus[i] = m[i];
	for (int i = 0; i < n; i++) {
		__tsan_mutex_pre_lock(mus[i], 0);
		__tsan_mutex_post_lock(mus[i], 0, 0);
		pthread_mutex_unlock(mus[i]);
	}
}
#define DX_CALL_ON_STACK(sp, fn, arg, bottom, size) dx_call_on_stack(sp, fn, arg)
#define dx_lsan_stacks(p, size) ((void)0)
#define dx_lsan_stacks_gone(p, size) ((void)0)
#else
#define dx_san_to_task(w, t) ((void)0)
#define dx_san_in_worker(w) ((void)0)
#define dx_san_to_worker(t, ended) ((void)0)
#define dx_san_in_task(t) ((void)0)
#define dx_tsan_gone(t) ((void)0)
#define dx_tsan_task_unlocks(m, n) ((void)0)
#define DX_PLAIN_UNLOCK_AFTER 1
#define DX_CALL_ON_STACK(sp, fn, arg, bottom, size) dx_call_on_stack(sp, fn, arg)
#define dx_lsan_stacks(p, size) ((void)0)
#define dx_lsan_stacks_gone(p, size) ((void)0)
#endif

/* Larger stacks kept mapped for the next task that asks for one. */
#define DX_BIG_POOL 16

static struct {
	pthread_mutex_t mu;
	pthread_cond_t cv;
	dx_task *head, *tail; /* the global queue */
	_Atomic int idle;     /* workers that found nothing: parked on cv, or about to be */
	/* Workers inside a wait on cv, under mu. One counted idle and not
	 * waiting is in its last look for work, outside mu, and may hold a
	 * task it took that no queue shows (dx_dl_check). */
	int waiting;
	_Atomic int spinning; /* workers looking for work after a wake-up */
	int wakes;            /* wake-ups sent and not yet taken: never more than idle */
	/* Counts the times a worker left the idle state, with or without
	 * work: no task ran between two equal readings (dx_dl_check). */
	uint64_t gen;
	int nworkers; /* the number of procs */
	dx_proc **procs;
	dx_size stack_size; /* the default, a power of two */
	/* Stacks of finished tasks, reused: those of the default size, and
	 * a few larger ones. */
	void **free_stacks;
	int nfree, cfree;
	/* Those among them whose pages were given back to the system
	 * (dx_stacks_trim), taken when no other is left; and whether a
	 * worker is giving pages back now. */
	void **cold_stacks;
	int ncold, ccold;
	bool trimming;
	struct {
		void *stack;
		dx_size size;
	} big[DX_BIG_POOL];
	int nbig;
} dx_sched = { .mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER };

/* Looks without the lock, where a wrong answer costs a turn of a loop
 * and a locked look confirms the right one (dx_global_take, dx_steal):
 * whether the global queue or a proc's ring seems empty. They race by
 * design, so ThreadSanitizer is not shown them. */
#if defined(DX_TSAN) && defined(__clang__)
#define DX_HINT __attribute__((noinline, no_sanitize("thread")))
#elif defined(DX_TSAN)
/* noipa, not noinline: GCC would otherwise pass the fields read rather
 * than the proc, and read them in the caller (its ISRA). */
#define DX_HINT __attribute__((noipa, no_sanitize("thread")))
#else
#define DX_HINT inline
#endif
static DX_HINT bool dx_global_seems_empty(void) {
	return dx_sched.head == NULL;
}
static DX_HINT bool dx_ring_seems_empty(dx_proc *p) {
	return p->tail == p->head;
}

int dx_exit_code;

/* The end of the process (the main task returned, or os.exit): the
 * runtime's threads leave their loops and are joined before exit is
 * called, so that exit handlers, C's and the libraries', do not run
 * under threads still at work, and a leak checker finds no thread
 * abandoned with what the C library allocated for it. threads holds
 * the program's first thread (DX_HOST_THREAD, dx_host_loop), then the
 * workers by id, then the poller and the timer. */
typedef struct dx_rt_thread {
	pthread_t th;
	bool started; /* by pthread_create, and not yet joined or detached */
	bool done;    /* left its loop; under dx_stop.mu */
} dx_rt_thread;

static struct {
	_Atomic int on;
	int code;
	pthread_mutex_t mu;
	pthread_cond_t cv;
	dx_rt_thread *threads;
	int n;
	bool handoff; /* the first thread is to finish: join the rest, call exit */
} dx_stop = { .mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER };

/* The program's first thread's place in dx_stop.threads. */
#define DX_HOST_THREAD 0

static inline bool dx_stopping(void) { return atomic_load_explicit(&dx_stop.on, memory_order_relaxed) != 0; }

static inline dx_task *dx_current(void) { return dx_worker_now()->current; }

#ifdef DX_EFFECTS
/* The sanitizer's stack of effects (docs/effects.md, step 5): one per
 * task, since a task may park inside a @noalloc function and another
 * run on its thread; one per thread for code that runs on none. Frames
 * past DX_FX_MAX are counted and not kept. */
#define DX_FX_MAX 1024
struct dx_fx_stack {
	unsigned mask[DX_FX_MAX];
	const char *name[DX_FX_MAX];
	int depth;
};
static __thread struct dx_fx_stack dx_fx_thread;

static struct dx_fx_stack *dx_fx_now(void) {
	dx_worker *w = dx_cur_worker;
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) return &dx_fx_thread;
	/* The C library's: dx_calloc would check, and come back here. */
	if (t->fx == NULL) t->fx = DX_LIBC_SITE((calloc)(1, sizeof *t->fx));
	return t->fx == NULL ? &dx_fx_thread : t->fx;
}

void dx_fx_enter(unsigned mask, const char *name) {
	struct dx_fx_stack *s = dx_fx_now();
	if (s->depth < DX_FX_MAX) {
		s->mask[s->depth] = mask;
		s->name[s->depth] = name;
	}
	s->depth++;
}

void dx_fx_leave(void) { dx_fx_now()->depth--; }

/* A panic outside @nopanic ends the test: the cleanups that unwinding
 * runs are its own, not those of the functions that were running. */
void dx_fx_panicking(void) { dx_fx_now()->depth = 0; }

/* A loop ran a round past its @bound(n). */
void dx_fx_bound(const char *loop, unsigned long long n) {
	dx_fx_now()->depth = 0;
	fflush(stdout);
	fprintf(stderr, "effects: %s runs more than its @bound(%llu) rounds\n", loop, n);
	fflush(stderr);
	abort();
}

/* name, under @bound(n), was just entered: its frames on the stack of
 * effects, this one among them, are at most n. */
void dx_fx_depth(const char *name, unsigned long long n) {
	struct dx_fx_stack *s = dx_fx_now();
	int top = s->depth < DX_FX_MAX ? s->depth : DX_FX_MAX;
	unsigned long long frames = 0;
	for (int i = 0; i < top; i++) {
		if (strcmp(s->name[i], name) == 0) frames++;
	}
	if (frames <= n) return;
	s->depth = 0;
	fflush(stdout);
	fprintf(stderr, "effects: %s calls itself deeper than its @bound(%llu)\n", name, n);
	fflush(stderr);
	abort();
}

void dx_fx_check(unsigned eff, const char *what) {
	struct dx_fx_stack *s = dx_fx_now();
	int top = s->depth < DX_FX_MAX ? s->depth : DX_FX_MAX;
	for (int i = top - 1; i >= 0; i--) {
		if (!(s->mask[i] & eff)) continue;
		const char *attr = eff == 1 ? "noblock" : eff == 2 ? "noalloc" : eff == 4 ? "nopanic" : "realtime";
		s->depth = 0; /* what follows may do what it checks */
		fflush(stdout);
		fprintf(stderr, "effects: %s is @%s, but it %s\n", s->name[i], attr, what);
		fflush(stderr);
		abort();
	}
}
#endif

/* Whether a prologue check that fired at sp found the end of the stack
 * (1) or only a stride boundary inside a larger one (0). Called from
 * dx_stack_strip, which keeps the general registers; nothing here may
 * use a vector register on the way to returning 0, and the thread-local
 * is read afresh on every call, so a task that moved is seen where it
 * is. Off any task (a callback on a thread of C's own) the stack is a
 * borrowed one of the default size, where the check is exact.
 *
 * The check assumes generated code runs only on a stack of the default
 * size and alignment: a frame in the lowest DX_STACK_MARGIN bytes of a
 * stride is near a task stack's end. A thread's own stack has neither,
 * and sp there, outside the current task's stack, answers 1: so no
 * generated code may run on a thread of C's own while a task of its is
 * current. dx_guest_call and the simulator's call in dx_callback_enter
 * run the call, and the collection its end owes (a cycle's drops), on
 * the task's stack (dx_call_then_collect); what their C face does after,
 * on the thread's stack, is runtime C: a result's conversion
 * (dx_*_to_c) and the wipe of its copies (dx_ct_wipe), with no check
 * (#2119). */
#if defined(__x86_64__)
__attribute__((target("general-regs-only")))
#endif
__attribute__((noinline, used)) int dx_stack_strip_c(uintptr_t sp) {
	dx_worker *w = dx_cur_worker;
	if (w == NULL) return 1;
	dx_task *t = w->current;
	if (t == NULL) return 1;
	return sp - (uintptr_t)t->stack < DX_STACK_MARGIN || sp - (uintptr_t)t->stack >= t->stack_size;
}

/* A split function's wrapper asks this when the stack pointer less its
 * body's frame (low) falls under the margin of a stride's base
 * (DX_STACK_NEED, #2358): the same question as dx_stack_strip_c's, for
 * low. An ordinary call, from a frame that is small, with half the
 * margin under it at least. */
int dx_stack_need_strip(uintptr_t low) {
	return dx_stack_strip_c(low);
}

static inline void dx_cpu_relax(void) {
#if defined(__x86_64__) || defined(__i386__)
	__asm__ volatile("pause");
#elif defined(__aarch64__)
	__asm__ volatile("yield");
#elif defined(__riscv)
	__asm__ volatile(".insn i 0x0F, 0, x0, x0, 0x010"); /* Zihintpause's pause, a fence that orders nothing on older cores */
#elif defined(__arm__)
	__asm__ volatile("yield");
#endif
}

/* A hand-off: a task between "made runnable" and "running", held by a
 * thread and in no queue (dx_dl_check's invariant). Built with
 * -DDX_DL_INJECT, each pauses a while at random (a yield, or a sleep of
 * up to 200 us), so that a stress test hits every window on a machine
 * that is not slow; otherwise nothing. Never under the simulator, whose
 * schedule must repeat. */
#if defined(DX_DL_INJECT) && !defined(DX_SIM)
static void dx_handoff_pause(void) {
	static __thread uint32_t r;
	if (r == 0) r = (uint32_t)(uintptr_t)&r | 1u;
	r ^= r << 13;
	r ^= r >> 17;
	r ^= r << 5;
	switch (r & 7u) {
	case 0: {
		struct timespec ts = { 0, (long)((r >> 8) % 200000u) };
		nanosleep(&ts, NULL);
		break;
	}
	case 1:
	case 2:
		sched_yield();
		break;
	default:
		break;
	}
}
#define DX_HANDOFF() dx_handoff_pause()
#else
#define DX_HANDOFF() ((void)0)
#endif

/* The global queue, under dx_sched.mu. */
static void dx_global_push_locked(dx_task *t) {
	t->next = NULL;
	if (dx_sched.tail) dx_sched.tail->next = t; else dx_sched.head = t;
	dx_sched.tail = t;
}

static dx_task *dx_global_pop_locked(void) {
	dx_task *t = dx_sched.head;
	if (t == NULL) return NULL;
	dx_sched.head = t->next;
	if (dx_sched.head == NULL) dx_sched.tail = NULL;
	return t;
}

static void dx_mon_kick(void);
static void dx_dl_kick(void);

/* DEOX_SCHED_STATS: each worker's yields while it looks for work, its
 * steal attempts and the steals that took a task, its parks and the
 * wake-ups that ended them, and the wake signals sent, printed to
 * standard error when the program ends (#1689). Off, as by default, a
 * counted event costs one load and one branch, which is predicted. */
static bool dx_sched_stats;
static _Atomic uint64_t dx_sched_signals;
#define dx_sched_count(p, field) do { \
	if (__builtin_expect(dx_sched_stats, 0)) \
		atomic_store_explicit(&(p)->st.field, atomic_load_explicit(&(p)->st.field, memory_order_relaxed) + 1, memory_order_relaxed); \
} while (0)

/* Wakes one parked worker when nobody is already looking for work.
 * Called after the work is where a worker can find it. No wake-up is
 * lost to the unlocked reads: a worker counts itself idle before its
 * last look at every queue (dx_next_task), and one that stops spinning
 * with work in hand wakes the next (dx_stop_spinning), so either this
 * reads the count that worker left or that worker sees this work. */
static void dx_wake_one(void) {
	if (atomic_load(&dx_sched.idle) == 0) {
		/* Work and nobody free to take it: if a worker is held by a
		 * foreign call, the monitor finds it another thread. */
		dx_mon_kick();
		return;
	}
	if (atomic_load(&dx_sched.spinning) > 0) return;
	pthread_mutex_lock(&dx_sched.mu);
	if (dx_sched.idle > dx_sched.wakes && dx_sched.spinning == 0) {
		dx_sched.spinning++;
		dx_sched.wakes++;
		if (__builtin_expect(dx_sched_stats, 0)) atomic_fetch_add_explicit(&dx_sched_signals, 1, memory_order_relaxed);
		pthread_cond_signal(&dx_sched.cv);
	}
	pthread_mutex_unlock(&dx_sched.mu);
}

/* A woken worker that found work stops spinning, and hands the baton
 * on: while it was counted, pushes woke nobody, and what they pushed may
 * be more than the one task it found. */
static void dx_stop_spinning(dx_proc *p) {
	if (!p->spinning) return;
	p->spinning = false;
	atomic_fetch_sub(&dx_sched.spinning, 1);
	dx_wake_one();
}

static void dx_global_push(dx_task *t) {
	DX_HANDOFF();
	pthread_mutex_lock(&dx_sched.mu);
	dx_global_push_locked(t);
	pthread_mutex_unlock(&dx_sched.mu);
	dx_wake_one();
}

/* Pushes onto the worker's ring; when it is full, half moves to the
 * global queue so stealers and idle workers can find it. That half is
 * taken out under the ring's lock and handed to the global queue once
 * the lock is let go: the ring's lock is never held while the
 * scheduler's is taken. dx_global_take holds them the other way round,
 * the scheduler's and then the ring's, and though one worker does both
 * and so cannot wait on itself, the two orders are a cycle to a tool
 * that sees only the order of the locks (ThreadSanitizer, for which a
 * task is a thread of its own). Only p's thread fills p's ring, so the
 * room made stays. */
static void dx_local_push(dx_proc *p, dx_task *t) {
	dx_task *moved[DX_LOCAL_CAP / 2];
	uint32_t n = 0;
	pthread_mutex_lock(&p->mu);
	if (p->tail - p->head == DX_LOCAL_CAP) {
		n = DX_LOCAL_CAP / 2;
		for (uint32_t i = 0; i < n; i++) moved[i] = p->local[(p->head++) % DX_LOCAL_CAP];
	}
	p->local[(p->tail++) % DX_LOCAL_CAP] = t;
	pthread_mutex_unlock(&p->mu);
	if (n == 0) return;
	DX_HANDOFF();
	pthread_mutex_lock(&dx_sched.mu);
	for (uint32_t i = 0; i < n; i++) dx_global_push_locked(moved[i]);
	pthread_mutex_unlock(&dx_sched.mu);
	dx_wake_one();
}

static dx_task *dx_local_pop(dx_proc *p) {
	pthread_mutex_lock(&p->mu);
	dx_task *t = NULL;
	if (p->tail != p->head) t = p->local[(p->head++) % DX_LOCAL_CAP];
	pthread_mutex_unlock(&p->mu);
	return t;
}

/* Takes half of a victim's ring into w's; returns one to run. The
 * victim's lock is let go before w's own is taken: two workers that
 * steal from each other never hold both rings' locks, which could not
 * deadlock anyway (a thief's ring is empty, and one that is empty is
 * left at once) but is a cycle to a tool that sees only the order of
 * the locks (ThreadSanitizer). Only w's thread fills w's ring, so the
 * room it had stays. */
static dx_task *dx_steal(dx_proc *p, dx_proc *victim) {
	dx_task *took[(DX_LOCAL_CAP + 1) / 2];
	pthread_mutex_lock(&victim->mu);
	uint32_t n = (victim->tail - victim->head + 1) / 2;
	for (uint32_t i = 0; i < n; i++) took[i] = victim->local[(victim->head++) % DX_LOCAL_CAP];
	pthread_mutex_unlock(&victim->mu);
	if (n == 0) return NULL;
	DX_HANDOFF();
	if (n > 1) {
		pthread_mutex_lock(&p->mu);
		uint32_t i = 1;
		for (; i < n && p->tail - p->head < DX_LOCAL_CAP; i++) p->local[(p->tail++) % DX_LOCAL_CAP] = took[i];
		pthread_mutex_unlock(&p->mu);
		/* Room is short only if w's ring was not empty: the rest goes
		 * where any worker finds it. */
		for (; i < n; i++) dx_global_push(took[i]);
	}
	return took[0];
}

#ifdef DX_SIM
/* Makes t a candidate for the next draw (dx_sim_schedule), behind
 * those readied before it. Only a task can ready a task here: a
 * callback from a thread of C's own has no place in a run that must
 * repeat, and the queue is nobody else's to touch. */
/* Grows the queue to hold want tasks: false, the queue as it was, when
 * there is no memory. Before #2103 dx_sim_push grew it when full and
 * panicked there, its task readied and on no queue: the group the task
 * was counted in then waited for it, and the panic came out as a
 * deadlock (TestAllocSiteRows' simqueue.dx). */
static bool dx_sim_reserve(int want) {
	if (want <= dx_sim.cap) return true;
	int cap = dx_sim.cap ? dx_sim.cap * 2 : 64;
	while (cap < want) cap *= 2;
	dx_task **grown = realloc(dx_sim.runq, sizeof *grown * (dx_size)cap);
	if (grown == NULL) return false;
	dx_sim.runq = grown;
	dx_sim.cap = cap;
	return true;
}

static void dx_sim_push(dx_task *t) {
	/* No worker, or the worker a thread of C's own calls in under
	 * (id -1: dx_callback_enter's off_worker, #2092): not the
	 * simulator's thread, whose queue this is. */
	if (dx_cur_worker == NULL || dx_cur_worker->id == -1) dx_panic_cstr("a callback from a thread that is not the program's cannot wake a task under simulation");
	/* Room for every task made (dx_sim_reserve, at the making): a task
	 * is on the queue once at most, so a push never grows it, and never
	 * fails with the task readied and nowhere. */
	if (dx_sim.n == dx_sim.cap && !dx_sim_reserve(dx_sim.n + 1)) dx_panic_cstr("out of memory");
	dx_sim.runq[dx_sim.n++] = t;
}

static void dx_ready(dx_task *t) {
	t->state = DX_RUNNABLE;
	dx_sim_push(t);
}
#else
/* The program's first thread is no worker: it runs the task that holds
 * it through runtime.main_thread, and nothing else (dx_host_loop).
 * Under mu: the tasks waiting for it, in the order they asked, and
 * whether the holder, parked, has been readied since. */
static struct {
	pthread_mutex_t mu;
	pthread_cond_t cv;
	dx_task *head, *tail;
	bool woken;
	/* Whether the thread waits, with no task running on it, and how many
	 * times it stopped waiting (dx_dl_check). */
	bool asleep;
	uint64_t gen;
} dx_host = { .mu = PTHREAD_MUTEX_INITIALIZER, .cv = PTHREAD_COND_INITIALIZER };


static void dx_ready(dx_task *t) {
	t->state = DX_RUNNABLE;
	if (t->host > 0) {
		/* It holds the first thread, which alone runs it. */
		pthread_mutex_lock(&dx_host.mu);
		dx_host.woken = true;
		pthread_cond_signal(&dx_host.cv);
		pthread_mutex_unlock(&dx_host.mu);
		return;
	}
	dx_worker *w = dx_cur_worker;
	dx_proc *p = w == NULL ? NULL : w->p;
	if (p == NULL) {
		/* From the poller or timer thread, or in a callback from C on
		 * a thread whose proc was taken meanwhile. */
		dx_global_push(t);
		return;
	}
	dx_task *old;
	if (dx_sched.nworkers == 1) {
		/* Nobody to take from the slot: no need to lock the bus. */
		old = atomic_load_explicit(&p->runnext, memory_order_relaxed);
		atomic_store_explicit(&p->runnext, t, memory_order_relaxed);
	} else {
		/* Another worker may be taking what is there; and the wake-up
		 * below must read the idle count after this store is seen. */
		old = atomic_exchange(&p->runnext, t);
		atomic_store_explicit(&p->next_seq, atomic_load_explicit(&p->next_seq, memory_order_relaxed) + 1, memory_order_release);
	}
	if (old != NULL) {
		DX_HANDOFF();
		dx_local_push(p, old);
	}
	/* Someone else can take the displaced task, or t itself if this
	 * task runs on for long. */
	dx_wake_one();
}
#endif /* DX_SIM */

/* How long a task waits in a next slot before a worker with nothing to
 * do takes it. The slot is for the task that readies another and parks,
 * which takes some hundred nanoseconds: within the grace the two stay
 * on one core, and past it the readying task is computing and the other
 * would wait for as long as it does. */
#define DX_NEXT_GRACE_NS 10000

/* Takes a task that has sat in another worker's next slot for the grace
 * period. The first call notes every filled slot; a later one, once the
 * grace is over, takes from a slot that was not refilled meanwhile, and
 * notes again. */
static dx_task *dx_steal_next(dx_proc *p) {
	int n = dx_sched.nworkers;
	if (n == 1) return NULL;
	for (int round = 0; round < 2; round++) {
		if (p->noted_at != 0) {
			if (dx_now_ns() - p->noted_at < DX_NEXT_GRACE_NS) return NULL;
			p->noted_at = 0;
			for (int i = 0; i < n; i++) {
				if (p->seen[i] == 0) continue;
				dx_proc *v = dx_sched.procs[i];
				if (((atomic_load_explicit(&v->next_seq, memory_order_acquire) << 1) | 1) != p->seen[i]) continue;
				dx_task *t = atomic_load_explicit(&v->runnext, memory_order_acquire);
				if (t != NULL && atomic_compare_exchange_strong(&v->runnext, &t, NULL)) return t;
			}
		}
		if (round == 1) break;
		bool any = false;
		for (int i = 0; i < n; i++) {
			dx_proc *v = dx_sched.procs[i];
			/* An odd mark is a slot seen filled. */
			p->seen[i] = 0;
			if (v == p || atomic_load(&v->runnext) == NULL) continue;
			p->seen[i] = (atomic_load_explicit(&v->next_seq, memory_order_acquire) << 1) | 1;
			any = true;
		}
		if (!any) return NULL;
		p->noted_at = dx_now_ns();
		return NULL;
	}
	return NULL;
}

/* Takes one task, and a batch for w's ring, from the global queue. */
static dx_task *dx_global_take(dx_proc *p) {
	pthread_mutex_lock(&dx_sched.mu);
	dx_task *t = dx_global_pop_locked();
	if (t != NULL) {
		/* Bring a batch along so the next few are local. */
		pthread_mutex_lock(&p->mu);
		for (int i = 0; i < 32 && dx_sched.head != NULL && p->tail - p->head < DX_LOCAL_CAP; i++)
			p->local[(p->tail++) % DX_LOCAL_CAP] = dx_global_pop_locked();
		pthread_mutex_unlock(&p->mu);
	}
	pthread_mutex_unlock(&dx_sched.mu);
	return t;
}

/* One task from another worker's ring, with half of what else is there.
 * Every other ring is looked at, from a random one on: the last look of
 * a worker about to sleep (dx_next_task) must miss none, since what was
 * pushed while it spun woke nobody. */
static dx_task *dx_steal_any(dx_proc *p) {
	uint32_t n = (uint32_t)dx_sched.nworkers;
	p->rng = p->rng * 1664525u + 1013904223u;
	uint32_t first = (p->rng >> 16) % n;
	for (uint32_t i = 0; i < n; i++) {
		dx_proc *v = dx_sched.procs[(first + i) % n];
		if (v == p || dx_ring_seems_empty(v)) continue;
		dx_sched_count(p, tries);
		dx_task *t = dx_steal(p, v);
		if (t != NULL) {
			dx_sched_count(p, steals);
			return t;
		}
	}
	return NULL;
}

#define DX_SPINS 50

/* Finds the next task for w: its next slot, its ring, the global queue,
 * then other workers' rings and next slots; spins briefly, then parks. */
static bool dx_stacks_trim(void);

static dx_task *dx_next_task(dx_proc *p) {
	int spins = 0;
	/* Fairness, as Go keeps it: tasks that hand work to each other
	 * through channels refill the next slot for ever, so now and then
	 * the global queue, where the timer and the poller put what they
	 * wake, and the ring are served first. */
	p->tick++;
	if (p->tick % 61 == 0 && !dx_global_seems_empty()) {
		pthread_mutex_lock(&dx_sched.mu);
		dx_task *g = dx_global_pop_locked();
		pthread_mutex_unlock(&dx_sched.mu);
		if (g != NULL) return g;
	}
	if (p->tick % 31 == 0 && !dx_ring_seems_empty(p)) {
		dx_task *displaced = atomic_exchange(&p->runnext, NULL);
		if (displaced != NULL) dx_local_push(p, displaced);
	}
	for (;;) {
		dx_task *t = atomic_load_explicit(&p->runnext, memory_order_relaxed);
		/* Only this worker fills the slot: one that is gone was taken. */
		if (t != NULL) {
			if (dx_sched.nworkers == 1) atomic_store_explicit(&p->runnext, NULL, memory_order_relaxed);
			else if (!atomic_compare_exchange_strong(&p->runnext, &t, NULL)) t = NULL;
		}
		if (t == NULL) t = dx_local_pop(p);
		if (t == NULL && !dx_global_seems_empty()) t = dx_global_take(p); /* the pop re-checks */
		if (t == NULL) t = dx_steal_any(p);
		if (t == NULL) t = dx_steal_next(p);
		if (t != NULL) {
			dx_stop_spinning(p);
			return t;
		}
		if (dx_stopping()) return NULL;
		if (spins < DX_SPINS) {
			spins++;
			dx_sched_count(p, yields);
			sched_yield();
			continue;
		}
		/* Nothing to run: before it sleeps, the worker gives back some
		 * of what a burst of tasks left in the pool of stacks, and
		 * looks for work again. */
		if (dx_stacks_trim()) continue;
		DX_HANDOFF();
		/* Nothing anywhere. The worker counts itself idle, so that a
		 * push from here on sends a wake-up, and looks once more for
		 * what was pushed before and woke nobody. */
		pthread_mutex_lock(&dx_sched.mu);
		if (p->spinning) {
			p->spinning = false;
			dx_sched.spinning--;
		}
		dx_sched.idle++;
		dx_sched_count(p, parks);
		/* The last worker to go idle: perhaps every task waits on
		 * another (dx_dl_kick, off this path). */
		bool last = dx_sched.idle == dx_sched.nworkers;
		pthread_mutex_unlock(&dx_sched.mu);
		if (last) dx_dl_kick();
		DX_HANDOFF();
		if (!dx_stopping()) {
			if (!dx_global_seems_empty()) t = dx_global_take(p);
			if (t == NULL) t = dx_steal_any(p);
			if (t == NULL) {
				p->noted_at = 0;
				t = dx_steal_next(p);
			}
		}
		if (t != NULL) DX_HANDOFF();
		pthread_mutex_lock(&dx_sched.mu);
		if (t == NULL && p->noted_at != 0) {
			/* A next slot was filled: the worker sleeps through the grace
			 * where a wake-up still reaches it, then looks again. */
			struct timespec until;
			clock_gettime(CLOCK_REALTIME, &until);
			until.tv_nsec += DX_NEXT_GRACE_NS;
			if (until.tv_nsec >= 1000000000L) {
				until.tv_sec++;
				until.tv_nsec -= 1000000000L;
			}
			dx_sched.waiting++;
			while (dx_sched.wakes == 0 && !dx_stopping()) {
				if (pthread_cond_timedwait(&dx_sched.cv, &dx_sched.mu, &until) != 0) break;
			}
			dx_sched.waiting--;
			if (dx_sched.wakes == 0 && !dx_stopping()) {
				pthread_mutex_unlock(&dx_sched.mu);
				while (p->noted_at != 0 && dx_now_ns() - p->noted_at < DX_NEXT_GRACE_NS) dx_cpu_relax();
				if (p->noted_at != 0) t = dx_steal_next(p);
				p->noted_at = 0;
				if (t != NULL) DX_HANDOFF();
				pthread_mutex_lock(&dx_sched.mu);
			}
		}
		/* Set before the broadcast that is sent under this lock. */
		dx_sched.waiting++;
		while (t == NULL && dx_sched.wakes == 0 && !dx_stopping()) pthread_cond_wait(&dx_sched.cv, &dx_sched.mu);
		dx_sched.waiting--;
		dx_sched.idle--;
		dx_sched.gen++;
		/* A wake-up counted one spinning worker. This one takes it when
		 * it was woken, and when it leaves with work and no idle worker
		 * would be left for it. */
		if (dx_sched.wakes > 0 && (t == NULL || dx_sched.wakes > dx_sched.idle)) {
			dx_sched.wakes--;
			p->spinning = true;
			dx_sched_count(p, woken);
		}
		pthread_mutex_unlock(&dx_sched.mu);
		if (t != NULL) {
			dx_stop_spinning(p);
			return t;
		}
		if (dx_stopping()) return NULL;
		spins = 0;
	}
}

/* Stacks come from slabs of DX_STACK_SLAB stacks in one mapping, each
 * aligned to the stack size, with no guard pages (SPEC §6.1): overflow
 * is caught by the prologue check generated into every function, which
 * finds the stack's base by masking the stack pointer. Linux caps a
 * process at about 65k mappings; guard pages would split each slab into
 * 2*DX_STACK_SLAB of them. */
#define DX_STACK_SLAB 32
/* Free stacks kept warm (pages resident) before the rest are returned. */
#define DX_STACK_POOL_KEEP 256

/* A stack size as the allocator hands them out: a power of two, never
 * less than floor. */
static dx_size dx_stack_round(dx_size bytes, dx_size floor) {
	dx_size size = floor;
	while (size < bytes && size <= SIZE_MAX / 2) size *= 2;
	return size;
}

/* A stack larger than the default is a mapping of its own, aligned to
 * the default size so the prologue check's strides start at its base.
 * There are few of them (the main task's, those of runtime.with_stack),
 * so a mapping each is no threat to the mapping limit; a freed one gives
 * its pages back and stays mapped for the next of its size, up to
 * DX_BIG_POOL of them. */
/* A slab of task stacks is mapped from the system, not allocated: a
 * test build refuses it in turn with the allocations (-DDX_TEST_ALLOC_FAIL,
 * TestAllocFailure's spawn.dx, #2100), which malloc and calloc are already
 * counted among (deox_core.h). */
#ifdef DX_TEST_ALLOC_FAIL
#define DX_STACK_MAP_REFUSED() dx_test_alloc_refused()
#else
#define DX_STACK_MAP_REFUSED() false
#endif

/* A stack of size, or NULL with why the system gave none, for the
 * caller to give back what it took before it panics (#2100). */
static void *dx_big_stack_try_alloc(dx_size size, const char **why) {
	pthread_mutex_lock(&dx_sched.mu);
	for (int i = 0; i < dx_sched.nbig; i++) {
		if (dx_sched.big[i].size != size) continue;
		void *s = dx_sched.big[i].stack;
		dx_sched.big[i] = dx_sched.big[--dx_sched.nbig];
		pthread_mutex_unlock(&dx_sched.mu);
		return s;
	}
	pthread_mutex_unlock(&dx_sched.mu);
	dx_size align = dx_sched.stack_size;
	char *s = size > SIZE_MAX - align ? NULL : DX_LIBC_SITE(dx_os_stack_map(size, align));
	if (s == NULL) {
		*why = "cannot allocate a task stack";
		return NULL;
	}
	dx_vg_big_register(s, size);
	dx_lsan_stacks(s, size);
	return s;
}

static void dx_big_stack_free(void *stack, dx_size size) {
	/* Released before it is listed: once listed it may be taken. */
	dx_os_stack_release(stack, size);
	pthread_mutex_lock(&dx_sched.mu);
	if (dx_sched.nbig < DX_BIG_POOL) {
		dx_sched.big[dx_sched.nbig].stack = stack;
		dx_sched.big[dx_sched.nbig].size = size;
		dx_sched.nbig++;
		pthread_mutex_unlock(&dx_sched.mu);
		return;
	}
	pthread_mutex_unlock(&dx_sched.mu);
	dx_vg_big_deregister(stack);
	dx_lsan_stacks_gone(stack, size);
	dx_os_stack_unmap(stack, size);
}

static inline __attribute__((always_inline)) void *dx_stack_try_alloc(dx_size size, const char **why) {
	if (size != dx_sched.stack_size) return dx_big_stack_try_alloc(size, why);
	dx_worker *w = dx_cur_worker;
	dx_proc *p = w == NULL ? NULL : w->p;
	if (p != NULL && p->nstacks > 0) return p->stacks[--p->nstacks];
	pthread_mutex_lock(&dx_sched.mu);
	if (dx_sched.nfree == 0 && dx_sched.ncold > 0) {
		/* One whose pages were given back: they come back as it is used. */
		void *s = dx_sched.cold_stacks[--dx_sched.ncold];
		pthread_mutex_unlock(&dx_sched.mu);
		return s;
	}
	if (dx_sched.nfree == 0) {
		/* A slab is aligned to the stack size, so every stack in it is. */
		char *m = DX_STACK_MAP_REFUSED() || size > SIZE_MAX / (DX_STACK_SLAB + 1) ? NULL : DX_LIBC_SITE(dx_os_stack_map(size * DX_STACK_SLAB, size));
		if (m == NULL) {
			pthread_mutex_unlock(&dx_sched.mu);
			*why = "cannot allocate a task stack";
			return NULL;
		}
		dx_prof_slab(m);
		dx_lsan_stacks(m, size * DX_STACK_SLAB);
		if (dx_sched.cfree < DX_STACK_SLAB) {
			/* Out of memory: the lock released first, as above (#1594). */
			void **v = realloc(dx_sched.free_stacks, sizeof(void *) * (dx_size)DX_STACK_SLAB);
			if (v == NULL) {
				/* The slab stays mapped, unlisted, as its pages are
				 * not ours to count on here. */
				pthread_mutex_unlock(&dx_sched.mu);
				*why = "out of memory";
				return NULL;
			}
			dx_sched.free_stacks = v;
			dx_sched.cfree = DX_STACK_SLAB;
		}
		for (int i = DX_STACK_SLAB - 1; i >= 0; i--) {
			dx_sched.free_stacks[dx_sched.nfree++] = m + (dx_size)i * size;
			/* Each its own, or a switch to a neighbour would read as
			 * one stack growing. A slab is never unmapped. */
			if (dx_valgrind) dx_vg_stack_register(m + (dx_size)i * size, size);
		}
	}
	void *s = dx_sched.free_stacks[--dx_sched.nfree];
	pthread_mutex_unlock(&dx_sched.mu);
	return s;
}

static void *dx_stack_alloc(dx_size size) {
	const char *why = NULL;
	void *s = dx_stack_try_alloc(size, &why);
	if (s == NULL) dx_panic_cstr(why);
	return s;
}

static void dx_stack_free(void *stack, dx_size size) {
	if (size != dx_sched.stack_size) {
		dx_big_stack_free(stack, size);
		return;
	}
	dx_worker *w = dx_cur_worker;
	dx_proc *p = w == NULL ? NULL : w->p;
	if (p != NULL && p->nstacks < 16) {
		p->stacks[p->nstacks++] = stack;
		return;
	}
	pthread_mutex_lock(&dx_sched.mu);
	if (dx_sched.nfree == dx_sched.cfree) {
		int cap = dx_sched.cfree ? dx_sched.cfree * 2 : 64;
		void **v = realloc(dx_sched.free_stacks, sizeof(void *) * (dx_size)cap);
		if (v == NULL) {
			/* No room to keep it: its pages go back to the system and
			 * the stack is not used again, rather than a panic in a
			 * task's end (#1594). */
			pthread_mutex_unlock(&dx_sched.mu);
			dx_os_stack_release(stack, size);
			return;
		}
		dx_sched.free_stacks = v;
		dx_sched.cfree = cap;
	}
	dx_sched.free_stacks[dx_sched.nfree++] = stack;
#ifdef DX_SIM
	bool crowded = dx_sched.nfree > DX_STACK_POOL_KEEP;
	pthread_mutex_unlock(&dx_sched.mu);
	/* One thread runs everything and is never idle between tasks: the
	 * pages go back here. */
	if (crowded) dx_os_stack_release(stack, size);
#else
	/* Its pages stay for now, however many the pool holds: a worker
	 * with nothing to do gives them back (dx_stacks_trim). */
	pthread_mutex_unlock(&dx_sched.mu);
#endif
}

/* How many stacks a worker gives back before it looks for work again. */
#define DX_STACK_TRIM 64

/* Gives the pages of some of the pool's stacks back to the system,
 * keeping their mappings, when the pool holds more than a burst of
 * tasks will need again, so that the peak of a spawn storm does not
 * stay resident. A worker calls it when it has found nothing to run,
 * and one worker at a time: giving a stack's pages back is a system
 * call that interrupts every processor running the program, and done
 * as each task of a storm ended (100,000 tasks ending at once, 32
 * workers) it was a third of the time they took to end and half the
 * processor time in the kernel (bench/RESULTS.md, 2026-12-07). Reports
 * whether it gave any back: the caller then looks for work before it
 * calls again or sleeps. */
static bool dx_stacks_trim(void) {
	void *took[DX_STACK_TRIM];
	int n = 0;
	pthread_mutex_lock(&dx_sched.mu);
	if (!dx_sched.trimming) {
		while (n < DX_STACK_TRIM && dx_sched.nfree > DX_STACK_POOL_KEEP) took[n++] = dx_sched.free_stacks[--dx_sched.nfree];
		if (n > 0) dx_sched.trimming = true;
	}
	pthread_mutex_unlock(&dx_sched.mu);
	if (n == 0) return false;
	/* Out of the pool while their pages go: nobody is handed one. */
	for (int i = 0; i < n; i++) dx_os_stack_release(took[i], dx_sched.stack_size);
	pthread_mutex_lock(&dx_sched.mu);
	if (dx_sched.ncold + n > dx_sched.ccold) {
		int cap = dx_sched.ccold ? dx_sched.ccold * 2 : 64;
		while (cap < dx_sched.ncold + n) cap *= 2;
		void **v = realloc(dx_sched.cold_stacks, sizeof(void *) * (dx_size)cap);
		if (v == NULL) {
			/* Their pages went back above; without room to list them
			 * they are not used again (#1594). */
			dx_sched.trimming = false;
			pthread_mutex_unlock(&dx_sched.mu);
			return true;
		}
		dx_sched.cold_stacks = v;
		dx_sched.ccold = cap;
	}
	for (int i = 0; i < n; i++) dx_sched.cold_stacks[dx_sched.ncold++] = took[i];
	dx_sched.trimming = false;
	pthread_mutex_unlock(&dx_sched.mu);
	return true;
}

/* The head of the running task's stack of pads, the thread's (deox.h):
 * the scheduler loads it from the task where it switches to one and
 * saves it back where the task switches out (dx_pads_in, dx_pads_out),
 * so t->pads holds a task's head only while it is not running. Outside
 * any task it is empty. */
#ifdef DX_PADS_INLINE
__thread dx_pad *dx_pads __attribute__((tls_model("initial-exec")));
#else
__thread dx_pad *dx_pads;
#endif

/* The out-of-line push and pop, which the IR calls, and the code made
 * where the head is not reached inline: a call, so the thread's head is
 * read afresh, whichever thread the task is on now. */
__attribute__((noinline)) void dx_pad_push(dx_pad *p) {
	p->prev = dx_pads;
	dx_pads = p;
}

__attribute__((noinline)) void dx_pad_pop(void) { dx_pads = dx_pads->prev; }

/* The thread's pointer to the head of the running task's list of held
 * mutexes (deox.h, dx_mu_held; #2105), switched with the task as dx_pads
 * is, and a thread's own head for code that runs off a task: package
 * initialisation, a call from a thread of C's own, which parks nowhere. */
#ifdef DX_PADS_INLINE
__thread dx_mutex **dx_mu_held __attribute__((tls_model("initial-exec")));
#else
static __thread dx_mutex **dx_mu_held;
#endif
static __thread dx_mutex *dx_held_off_task;

/* The head's address, read afresh: a call, which no compiler keeps
 * across a park. Off a task the thread's own, set here the first time. */
__attribute__((noinline)) dx_mutex **dx_held_slot_now(void) {
	__asm__ volatile("" ::: "memory");
	dx_mutex **h = dx_mu_held;
	if (h == NULL) {
		/* Code off a scheduled task, a guest's call from C's thread
		 * among it, runs where it was called and parks nowhere. */
		h = &dx_held_off_task;
		dx_mu_held = h;
	}
	return h;
}

/* What a poisoned mutex panics with: the first panic's message, after
 * a head that says what happened, copied, since the panic's cleanups
 * may free the string it is in. With no memory for the copy, a fixed
 * text without it. */
static const char dx_poison_head[] = "poisoned mutex: a function panicked holding its lock: ";
static const char dx_poison_fixed[] = "poisoned mutex: a function panicked holding its lock, and its message could not be kept";

/* Set by a poisoned lock's panic (dx_mutex_poisoned) for the walk that
 * panic runs next, on this thread, before the task can move: that
 * panic's message is a mark already. */
static __thread bool dx_poison_carried;

static char *dx_mutex_poison_keep(const char *msg, size_t len, bool carried) {
	size_t head = sizeof dx_poison_head - 1;
	/* The panic is itself a poisoned lock's (dx_mutex_poisoned), a
	 * waiter's that held another mutex: its message is the mark, which
	 * names the first panic already, and is kept as it is, the fixed
	 * text as the fixed text. Known by the runtime's own flag, not by
	 * the text, which a program's panic may read like (#2105). */
	if (carried) {
		if (len == sizeof dx_poison_fixed - 1 && memcmp(msg, dx_poison_fixed, len) == 0) return (char *)dx_poison_fixed;
		head = 0;
	}
	char *p = len > SIZE_MAX - head - 1 ? NULL : dx_malloc(head + len + 1);
	if (p == NULL) return (char *)dx_poison_fixed;
	memcpy(p, dx_poison_head, head);
	memcpy(p + head, msg, len);
	p[head + len] = 0;
	return p;
}

/* A panic's first act, before its cleanups (dx_unwind): every mutex the
 * running task holds through lock or get is poisoned with the panic's
 * message and released, innermost first, the list emptied before the
 * first release, which may hand the lock to a waiter and yield. */
static void dx_held_poison(const char *msg, size_t len) {
	bool carried = dx_poison_carried;
	dx_poison_carried = false;
	dx_mutex **hp = dx_held_slot_now();
	dx_mutex *m = *hp;
	*hp = NULL;
	while (m != NULL) {
		dx_mutex *next = m->held_next;
		m->held_next = NULL;
		if (m->poison == NULL) m->poison = dx_mutex_poison_keep(msg, len, carried);
		dx_mutex_unlock(m);
		m = next;
	}
}

/* A lock, get or swap that took a poisoned mutex: the lock goes to the
 * next waiter, which panics the same way, and this one panics with the
 * message, printed before any cleanup that could free it runs. */
__attribute__((noreturn, noinline, cold)) void dx_mutex_poisoned(dx_mutex *m) {
	const char *msg = m->poison;
	dx_mutex_unlock(m);
	dx_poison_carried = true;
	dx_panic_cstr(msg);
}

/* Where a worker switches to task t, and where t has switched back: on
 * the worker's own thread both times. The scrub's mark goes with the
 * cleanup handlers: the thread's is the running task's, and 0, no entry
 * active, between tasks (struct dx_task, scrub). */
static inline void dx_pads_in(dx_task *t) {
	dx_pads = t->pads;
	dx_scrub_low = t->scrub;
	dx_mu_held = &t->held;
}
static __attribute__((noinline)) dx_pad *dx_pads_now(void) {
	__asm__ volatile("" ::: "memory");
	return dx_pads;
}
static __attribute__((noinline)) void dx_pads_set(dx_pad *p) {
	__asm__ volatile("" ::: "memory");
	dx_pads = p;
}
static inline void dx_pads_out(dx_task *t) {
	t->pads = dx_pads;
	dx_pads = NULL;
	t->scrub = dx_scrub_low;
	dx_scrub_low = 0;
	dx_mu_held = NULL;
}

/* Runs every frame's cleanup handler, innermost first. Each handler is
 * unregistered before it runs, so a panic inside a destructor continues
 * with the frames above it. Outside any task (before dx_run) there is
 * nothing to run. */
static void dx_unwind(const char *msg, size_t len) {
	/* The mutexes the panicking task holds through lock and get, before
	 * any cleanup runs: poisoned with msg and released (#2105). */
	dx_held_poison(msg, len);
	/* The scrub's mark, which an entry the panic left set, in a frame
	 * that will not return: a cleanup finds no entry active, so a
	 * closure's entry scrubs for itself (DX_SCRUB_HELD). */
	dx_scrub_low = 0;
	dx_drop_unwound();
	/* A release the panic left: its queued cells dropped, its list let go
	 * and the task's slot cleared, so that the frames' cleanups below
	 * release their values (#2101). */
	dx_cells_unwound();
	dx_worker *w = dx_worker_now();
	if (w == NULL || w->current == NULL) return;
	/* A collection a member's drop panicked in is over (#2112), unless
	 * its pad, run below, drops the rest first (#2121). */
	dx_collect_unwound(dx_pads_now());
	/* The running task's head is the thread's; each pad comes off it
	 * before its handler runs. Read afresh each time round: a handler
	 * that parks (a task group's drop) may come back on another thread,
	 * which the scheduler gives the head. */
	for (dx_pad *p; (p = dx_pads_now()) != NULL;) {
		dx_pads_set(p->prev);
		p->fn(p->frame);
	}
}

/* Whether msg is the refusal of a wait that the running task's panic
 * already said (dx_panic_wait), met again by one of the cleanups its
 * unwind runs: a group's drop that joins the group whose wait panicked,
 * in a library's initialisers (DX_LIB_WAITED) or in a callback from C
 * (dx_callback_no_wait). Any other panic of a cleanup is said, the same
 * text or not: a second lock poisoned is a second panic (#2334). */
static bool dx_panic_again(const char *msg) {
	dx_worker *w = dx_worker_now();
	if (w == NULL || w->current == NULL) return false;
	dx_task *t = w->current;
	return t->panicked != NULL && strcmp(t->panicked, msg) == 0;
}

/* msg noted on the running task as the wait its panic refused. */
static void dx_panic_note_wait(const char *msg) {
	dx_worker *w = dx_worker_now();
	if (w != NULL && w->current != NULL && w->current->panicked == NULL) w->current->panicked = msg;
}

/* A wait refused: the panic, the refusal noted on the task, so that
 * the same refusal met again by the unwind's cleanups is not said
 * again. */
__attribute__((noreturn)) static void dx_panic_wait(const char *msg) { dx_panic_at(msg, true); }

/* t is the running task. Most tasks end with no root: one load. */
static inline void dx_collect_at_end(dx_task *t) {
	if (t->gc.nroots > 0) dx_collect_rounds(&t->gc);
}

/* A call from a thread of C's own, run on its task's stack, and the
 * collection its end owes, there too: a cycle's drop is generated code,
 * whose prologue check is right only on a task's stack. On the thread's
 * own, the task still current, a stack whose top lay in the lowest 64
 * KiB of a 256 KiB stride read as the task's end: "stack overflow", on
 * a runner that maps a thread's stack there (dx_guest_call, and the
 * simulator's call in dx_callback_enter). */
typedef struct {
	void (*fn)(void *);
	void *arg;
	dx_task *t;
} dx_call_collect;

static void dx_call_then_collect(void *p) {
	dx_call_collect *c = p;
	c->fn(c->arg);
	dx_collect_at_end(c->t);
}

static void dx_task_entry(void) {
	dx_task *t = dx_current();
	dx_san_in_task(t);
	t->fn(t->arg);
	/* Whatever cycles the task left behind are its own to collect, with
	 * those their destructors close in turn. */
	dx_collect_at_end(t);
	t->state = DX_FINISHED;
	dx_san_to_worker(t, true);
	dx_ctx_switch(&t->ctx, &dx_worker_now()->ctx);
	abort();
}

/* A task, or NULL with why there is none: nothing is left taken, so
 * that a launch can give back what it counted before it panics
 * (dx_spawn_scoped, #2100). */
static inline __attribute__((always_inline)) dx_task *dx_task_try_new(void (*fn)(void *), void *arg, dx_size stack_size, const char **why) {
#ifdef DX_SIM
	/* It would be readied on the simulator's queue (dx_sim_push): the
	 * caller gives back what it took, then panics with this. */
	if (dx_sim_c_thread) {
		*why = "a callback from a thread that is not the program's cannot start a task under simulation";
		return NULL;
	}
	/* Its place on the queue, before anything is taken (dx_sim_reserve). */
	if (!dx_sim_reserve(dx_sim.live + 1)) {
		*why = "out of memory";
		return NULL;
	}
#endif
	dx_task *t = calloc(1, sizeof *t);
	if (t == NULL) {
		*why = "out of memory";
		return NULL;
	}
	t->stack = dx_stack_try_alloc(stack_size, why);
	if (t->stack == NULL) {
		free(t);
		return NULL;
	}
	t->gc.threshold = 64;
	t->fn = fn;
	t->arg = arg;
	t->stack_size = stack_size;
	/* Below the owner word (DX_STACK_OWNER). */
	uintptr_t top = ((uintptr_t)t->stack + t->stack_size - 16) & ~(uintptr_t)15;
	dx_ctx_init(&t->ctx, t->stack, t->stack_size, top, dx_task_entry);
	*DX_STACK_OWNER(t->stack, t->stack_size) = t;
#ifdef DX_SIM
	/* A task runs as the host of the task that spawned it. */
	dx_worker *w = dx_worker_now();
	if (w != NULL && w->current != NULL) t->sim_host = w->current->sim_host;
	dx_sim.live++;
#endif
	return t;
}

static dx_task *dx_task_new(void (*fn)(void *), void *arg, dx_size stack_size) {
	const char *why = NULL;
	dx_task *t = dx_task_try_new(fn, arg, stack_size, &why);
	if (t == NULL) dx_panic_cstr(why);
	return t;
}

#ifdef DX_SIM
/* A yield point (docs/simulation.md, step 8): a lock, an unlock, a
 * spawn and an atomic operation of the program's may let another task
 * run, at the run's rate, decision y. Between parks two tasks of a
 * parallel run can interleave at any of them, and so here. Not in C's
 * frames (a foreign call, a callback), where a task cannot switch. */
void dx_sim_yield_point(void) {
	if (dx_sim_c_thread || dx_sim.yield <= 0) return;
	dx_worker *w = dx_cur_worker;
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL || t->callback > 0 || t->foreign > 0) return;
	bool hit = (double)(dx_rt_splitmix(&dx_sim.yields) >> 11) * 0x1p-53 < dx_sim.yield;
	if (dx_sim_decide('y', 2, hit ? 1 : 0) == 1) dx_yield();
}
#endif

void dx_spawn(void (*fn)(void *), void *ctx) {
	dx_ready(dx_task_new(fn, ctx, dx_sched.stack_size));
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
}

/* A task scope's node (deox.h). The links of the tree are under one
 * lock: scopes are made and ended far less often than they are waited
 * on, and a cancel walks a subtree under it, closing each stop. A child
 * holds a count on its parent while it is linked. */
struct dx_scope {
	dx_hdr hdr;
	int reason;          /* under dx_scope_mu */
	int64_t deadline_ns; /* under dx_scope_mu */
	dx_chan *stop;
	struct dx_scope *parent, *kids, *next, *prev;
	bool ended;
};

static pthread_mutex_t dx_scope_mu = PTHREAD_MUTEX_INITIALIZER;

static bool dx_scope_cancel_locked(dx_scope *s, int reason) {
	if (s->reason != 0 || s->ended) return false;
	s->reason = reason;
	dx_chan_close(s->stop);
	for (dx_scope *k = s->kids; k != NULL; k = k->next) dx_scope_cancel_locked(k, reason);
	return true;
}

dx_scope *dx_scope_new(dx_size stop_elem) { return dx_scope_child(dx_task_scope(), stop_elem); }

/* Whether the current task runs in s or in a scope below it: a task
 * group's last handle dropped by one of its own tasks must not wait
 * for itself. */
bool dx_scope_holds_current(dx_scope *s) {
	pthread_mutex_lock(&dx_scope_mu);
	bool in = false;
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	dx_scope *current = t == NULL ? NULL : t->scope;
	for (dx_scope *x = current; x != NULL; x = x->parent)
		if (x == s) {
			in = true;
			break;
		}
	pthread_mutex_unlock(&dx_scope_mu);
	return in;
}

dx_scope *dx_scope_child(dx_scope *p, dx_size stop_elem) {
	dx_scope *s = calloc(1, sizeof *s);
	if (s == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&s->hdr);
	s->stop = dx_chan_new(stop_elem, 0, NULL);
	if (p == NULL) return s;
	pthread_mutex_lock(&dx_scope_mu);
	s->parent = p;
	dx_inc(&p->hdr);
	s->next = p->kids;
	if (p->kids != NULL) p->kids->prev = s;
	p->kids = s;
	s->deadline_ns = p->deadline_ns;
	if (p->reason != 0) dx_scope_cancel_locked(s, p->reason);
	pthread_mutex_unlock(&dx_scope_mu);
	return s;
}

bool dx_scope_cancel(dx_scope *s, int reason) {
	pthread_mutex_lock(&dx_scope_mu);
	bool won = dx_scope_cancel_locked(s, reason);
	pthread_mutex_unlock(&dx_scope_mu);
	return won;
}

int dx_scope_reason(dx_scope *s) {
	if (s == NULL) return 0;
	pthread_mutex_lock(&dx_scope_mu);
	int r = s->reason;
	pthread_mutex_unlock(&dx_scope_mu);
	return r;
}

int64_t dx_scope_deadline(dx_scope *s) {
	if (s == NULL) return 0;
	pthread_mutex_lock(&dx_scope_mu);
	int64_t d = s->deadline_ns;
	pthread_mutex_unlock(&dx_scope_mu);
	return d;
}

void dx_scope_shorten(dx_scope *s, int64_t at_ns) {
	pthread_mutex_lock(&dx_scope_mu);
	if (s->deadline_ns == 0 || at_ns < s->deadline_ns) s->deadline_ns = at_ns;
	pthread_mutex_unlock(&dx_scope_mu);
}

/* Takes s out of its parent's children; with close, also closes its
 * stop unless a cancel did. A drop only unlinks: a channel from done()
 * that outlives a context is not closed by its going. */
static void dx_scope_leave(dx_scope *s, bool close) {
	pthread_mutex_lock(&dx_scope_mu);
	dx_scope *p = s->parent;
	if (close && !s->ended && s->reason == 0) dx_chan_close(s->stop);
	if (close) s->ended = true;
	if (p != NULL) {
		if (s->prev != NULL) s->prev->next = s->next;
		else p->kids = s->next;
		if (s->next != NULL) s->next->prev = s->prev;
		s->parent = s->next = s->prev = NULL;
	}
	pthread_mutex_unlock(&dx_scope_mu);
	if (p != NULL) dx_scope_drop(p);
}

void dx_scope_end(dx_scope *s) { dx_scope_leave(s, true); }

dx_chan *dx_scope_stop(dx_scope *s) { return s->stop; }

dx_scope *dx_scope_copy(dx_scope *s) {
	dx_inc(&s->hdr);
	return s;
}

/* A node that crosses may be dropped over there, and its drop drops its
 * parent's count: the ancestors are shared too, up to one that is. */
void dx_scope_share(dx_scope *s) {
	dx_share(&s->stop->hdr);
	pthread_mutex_lock(&dx_scope_mu);
	for (; s != NULL && !(s->hdr.flags & DX_SHARED); s = s->parent) dx_share(&s->hdr);
	pthread_mutex_unlock(&dx_scope_mu);
}

void dx_scope_drop(dx_scope *s) {
	if (!dx_dec(&s->hdr)) return;
	dx_scope_leave(s, false);
	dx_chan_drop(s->stop);
	free(s);
}

typedef struct {
	dx_task_closure f;
	dx_wg *running;
} dx_scoped;

static void dx_task_closure_run(void *p) {
	dx_scoped s = *(dx_scoped *)p;
	free(p);
	s.f.fn(s.f.env);
	dx_task *t = dx_current();
	dx_collect_at_end(t);
	dx_scope *scope = t->scope;
	t->cleaning_captures = true;
	t->stop = NULL;
	if (s.f.drop) s.f.drop(s.f.env);
	/* What the captures' drops left, in turn. The task is counted out
	 * of its group or scope only after: a wait that returns has seen
	 * every destructor of the task run (#2045), and a task one of them
	 * starts in the same group or scope is counted before this one
	 * goes. */
	dx_collect_at_end(t);
	t->scope = NULL;
	t->cleaning_captures = false;
	dx_scope_drop(scope);
#if defined(DX_LIB) && !defined(DX_SIM)
	t->counted_in = NULL;
#endif
	dx_wg_add(s.running, -1);
	if (dx_dec(&s.running->hdr)) dx_wg_free(s.running);
}

/* The caller has counted the task in running already (std/task: add(1),
 * then launch). The task is made before anything else is taken, so
 * that when there is no memory or no stack for it the count and the
 * closure are given back before the panic: a count left for a task
 * that never runs kept the group's drop, in the panic's cleanup,
 * waiting for it, and the panic came out as a deadlock, or with any
 * other task alive never came out (#2100; deox_tasks.c does the same). */
void dx_spawn_scoped(dx_task_closure f, dx_wg *running, dx_scope *scope) {
	const char *why = "out of memory";
	dx_scoped *p = malloc(sizeof *p);
	dx_task *t = p == NULL ? NULL : dx_task_try_new(dx_task_closure_run, p, dx_sched.stack_size, &why);
	if (t == NULL) {
		free(p);
		dx_wg_add(running, -1);
		if (f.drop) f.drop(f.env);
		dx_panic_cstr(why);
	}
	p->f = f;
	p->running = running;
	dx_share(&running->hdr);
	dx_inc(&running->hdr);
	dx_scope_share(scope);
	t->scope = dx_scope_copy(scope);
	t->stop = scope->stop;
#if defined(DX_LIB) && !defined(DX_SIM)
	t->counted_in = running;
#endif
	dx_ready(t);
#ifdef DX_SIM
	dx_sim_yield_point();
#endif
}

dx_scope *dx_task_scope(void) {
	dx_worker *w = dx_worker_now();
	return w == NULL || w->current == NULL || w->current->cleaning_captures
	    ? NULL : w->current->scope;
}

dx_chan *dx_task_stop(void) {
	dx_worker *w = dx_worker_now();
	return w == NULL || w->current == NULL ? NULL : w->current->stop;
}


/* The task's stack and its size name the stack it is running on, which
 * is what the prologue check and the panic trace go by, so they are
 * swapped for the duration. The task may park inside fn and come back
 * on another thread; it is the task that is kept, never the worker. */
void dx_with_stack(dx_size bytes, void (*fn)(void *), void *arg) {
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		/* A callback on a thread of C's own has only its borrowed stack. */
		fn(arg);
		return;
	}
	dx_size size = dx_stack_round(bytes, dx_sched.stack_size);
	void *stack = dx_stack_alloc(size);
	void *saved = t->stack;
	dx_size saved_size = t->stack_size;
	/* A profiling signal between the two stores must not take one
	 * stack's base with the other's size: the flag is set around them,
	 * and the compiler kept from moving the stores past it. */
	t->swapping = true;
	__asm__ volatile("" ::: "memory");
	t->stack = stack;
	t->stack_size = size;
	__asm__ volatile("" ::: "memory");
	t->swapping = false;
	dx_vg_enter_stack((char *)stack + size - 16);
	DX_CALL_ON_STACK((char *)stack + size - 16, fn, arg, stack, size);
	t->swapping = true;
	__asm__ volatile("" ::: "memory");
	t->stack = saved;
	t->stack_size = saved_size;
	__asm__ volatile("" ::: "memory");
	t->swapping = false;
	dx_stack_free(stack, size);
}

/* The stack the caller is on is the task's, as large as dx_with_stack
 * made it; off any task (a callback on a thread of C's own) it is a
 * borrowed one of the default size. The check stops a function that
 * starts in the lowest DX_STACK_MARGIN bytes. */
__attribute__((noinline)) dx_size dx_stack_remaining(void) {
	uintptr_t sp = (uintptr_t)__builtin_frame_address(0);
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	uintptr_t low = sp & ~dx_stack_mask;
	if (t != NULL && sp - (uintptr_t)t->stack < t->stack_size) low = (uintptr_t)t->stack;
	low += DX_STACK_MARGIN;
	return sp > low ? sp - low : 0;
}

/* The stack scrub's floor (deox_core.h): the bottom of the task's
 * stack, or of the borrowed one, with a page above it for the frames
 * of the scrub itself. */
uintptr_t dx_scrub_floor(uintptr_t sp) {
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	uintptr_t low = sp & ~dx_stack_mask;
	if (t != NULL && sp - (uintptr_t)t->stack < t->stack_size) low = (uintptr_t)t->stack;
	return low + 4096;
}

/* The running task's drops (deox_core.h, dx_drops): read afresh on
 * every call, as the scrub's mark is, so that a task that moved is seen
 * where it is; a thread outside any task has one of its own. */
static __thread dx_drops dx_drops_off_task;
__attribute__((noinline)) dx_drops *dx_drops_now(void) {
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	return t == NULL ? &dx_drops_off_task : &t->drops;
}

/* The running task's slot for its release of cells, likewise (#2078). */
static __thread dx_cells *dx_cells_off_task;
__attribute__((noinline)) dx_cells **dx_cells_slot_now(void) {
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	return t == NULL ? &dx_cells_off_task : &t->cells;
}

/* What a task takes, past the registers its context keeps, which are
 * the processor's, and the fields only a sanitizer's, a simulation's or
 * the effects' build adds: what a test pins (testdata/dropdone,
 * #1677), so that it cannot grow unnoticed. A program with a hundred
 * thousand tasks touches each byte of it a hundred thousand times. */
uint64_t dx_task_size(void);
uint64_t dx_task_size(void) {
	return (uint64_t)(offsetof(struct dx_task, gpu) + sizeof(struct dx_gpu_group *) - sizeof(dx_ctx));
}

/* The mark is the running task's, switched with it (dx_pads_in), in a
 * thread-local read afresh on every call: a task that moved is seen
 * where it is. */
__thread uintptr_t dx_scrub_low;
__attribute__((noinline)) uintptr_t *dx_scrub_slot(void) { return &dx_scrub_low; }

/* Room left below a stack pointer before switching: the frames of the
 * switching functions themselves plus the ABI's red zone. */
#ifdef DX_ASAN
/* The instrumented frames are larger, and the frame's address stands in
 * for the stack pointer, which lies below it by the frame's locals. */
#define DX_SWITCH_GAP 8192
#else
#define DX_SWITCH_GAP 1024
#define DX_SP_HERE() ({ char here_; (uintptr_t)&here_; })
#endif

/* A thread about to run code that is not the scheduler's to interrupt
 * (a foreign call, a system call that may block) leaves its proc where
 * the monitor can take it. */
static inline uint32_t dx_proc_release(dx_worker *w) {
	dx_proc *p = w->p;
	if (p == NULL) return 0;
	/* Once status holds the number the proc may be another thread's,
	 * which counts on from it: the number returned is this call's. */
	uint32_t call = p->fcall + 2;
	p->fcall = call;
	atomic_store_explicit(&p->status, call, memory_order_release);
	return call;
}

/* And takes it back, by the number it left: true when the proc is the
 * thread's again, false when the monitor gave it away (or the thread
 * had none). The thread then has no
 * proc, w->p is NULL, and what it runs until it gets one works without:
 * tasks it readies go to the global queue and stacks come from the
 * shared pool, as they do on the poller's thread or on one of C's. */
static inline bool dx_proc_retake(dx_worker *w, uint32_t call) {
	dx_proc *p = w->p;
	if (p == NULL) return false;
	uint32_t was = call;
	if (__builtin_expect(atomic_compare_exchange_strong(&p->status, &was, 0), 1)) return true;
	w->p = NULL;
	return false;
}

/* A task whose thread lost its proc while it was in foreign code goes
 * on, on that thread and without a proc, until it parks or yields;
 * only then does it go to a queue and the thread wait for a proc
 * (dx_schedule). Requeueing it at once would move it to another thread
 * between two foreign calls, and what C keeps per thread (OpenSSL's
 * error queue, read by the call after the one that failed) would stay
 * behind (SPEC §6). The proc meanwhile serves what waited for it. */

/* Around a system call of the runtime's own that may block (a read or
 * write of a file, fsync, a write to a terminal or a pipe that is
 * full): to the monitor the same as a foreign call, without the change
 * of stack. Between the two the thread makes the call and reads errno,
 * nothing else; after dx_block_end the task may be on another thread,
 * so errno is read before it, though the task stays on the thread
 * until it parks. Off a task, and under frames of C (a callback),
 * nothing moves. */
static inline uint32_t dx_block_begin(void) {
	dx_worker *w = dx_cur_worker;
	return w != NULL && w->current != NULL ? dx_proc_release(w) : 0;
}

static __attribute__((noinline)) void dx_block_end(uint32_t call) {
	if (call == 0) return;
	/* A proc that was taken is not waited for: see dx_proc_retake. */
	(void)dx_proc_retake(dx_worker_now(), call);
}

/* The system calls made that way. Each returns what the call returned
 * and leaves its errno in *err. */
static __attribute__((noinline)) ssize_t dx_block_read(int fd, void *p, size_t n, int *err) {
	uint32_t call = dx_block_begin();
	ssize_t r = read(fd, p, n);
	*err = r < 0 ? errno : 0;
	dx_block_end(call);
	return r;
}

static __attribute__((noinline)) ssize_t dx_block_write(int fd, const void *p, size_t n, int *err) {
	uint32_t call = dx_block_begin();
	ssize_t r = write(fd, p, n);
	*err = r < 0 ? errno : 0;
	dx_block_end(call);
	return r;
}

/* The system stack is the worker thread's own: below the scheduler loop
 * suspended in dx_ctx_switch, or below the innermost callback when one is
 * in progress. The thread's proc is left for the monitor to take if the
 * call lasts; a call that returns to find it taken goes on without
 * one, on this thread, until the task parks. A call made from a
 * callback has no proc to leave. */
void dx_foreign_call(void (*fn)(void *), void *arg) {
#ifdef DX_SIM
	dx_sim_foreign(arg);
#endif
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) {
		fn(arg);
		return;
	}
	uintptr_t base = t->callback > 0 ? t->sys_sp : DX_CTX_SP(&w->ctx);
	uintptr_t saved_sp = t->task_sp, saved_fp = t->task_fp;
	t->task_sp = DX_SP_HERE();
	t->task_fp = (uintptr_t)__builtin_frame_address(0);
	t->foreign++;
	uint32_t call = dx_proc_release(w);
	dx_vg_enter_stack((void *)((base - DX_SWITCH_GAP) & ~(uintptr_t)15));
	DX_CALL_ON_STACK((void *)((base - DX_SWITCH_GAP) & ~(uintptr_t)15), fn, arg, w->asan_bottom, w->asan_size);
	/* C returns on the thread it was called on: w is still this one. */
	t->foreign--;
	t->task_sp = saved_sp;
	t->task_fp = saved_fp;
	/* A thread that left no proc (the first one, dx_host_loop) lost none. */
	if (call != 0) (void)dx_proc_retake(w, call);
}

#if defined(DX_LIB) && !defined(DX_SIM)
static void dx_lib_enter(void);
static void dx_lib_handoff(void (*fn)(void *), void *arg);
#endif

#ifndef DX_SIM
/* A thread of C's own runs a call outside any task as a guest: a worker
 * and a task of the thread's own, which no scheduler knows of, made at
 * its first call and kept for the next. The call's frames register
 * their cleanups and cycles with the task as on a worker; the task is
 * under frames of C (callback is 1), so it cannot park, and the thread
 * holds no proc, so what it readies goes to the global queue. A foreign
 * call from it runs on the thread's own stack, where the call came in.
 * The guest goes with its thread: a key's destructor frees its task and
 * its worker when the thread exits, which nothing else holds. */
static __thread dx_worker *dx_guest;
static pthread_key_t dx_guest_key;
static pthread_once_t dx_guest_once = PTHREAD_ONCE_INIT;
static bool dx_guest_keyed;

static void dx_guest_free(void *p) {
	dx_worker *w = p;
	dx_task *t = w->current;
	dx_guest = NULL;
	free(t->gc.roots);
	dx_tsan_gone(t);
#ifdef DX_EFFECTS
	(free)(t->fx);
#endif
	*DX_STACK_OWNER(t->stack, t->stack_size) = NULL;
	dx_stack_free(t->stack, t->stack_size);
	free(t);
	free(w);
}

static void dx_guest_key_make(void) {
	/* Without the key a guest outlives its thread, as it did before. */
	dx_guest_keyed = pthread_key_create(&dx_guest_key, dx_guest_free) == 0;
}

static void dx_guest_call(void (*fn)(void *), void *arg) {
	if (dx_guest == NULL) {
		dx_worker *w = calloc(1, sizeof *w);
		if (w == NULL) dx_panic_cstr("out of memory");
		w->id = -1;
		w->current = dx_task_new(NULL, NULL, dx_sched.stack_size);
		w->current->callback = 1;
		w->current->state = DX_RUNNING;
		dx_guest = w;
		pthread_once(&dx_guest_once, dx_guest_key_make);
		if (dx_guest_keyed) (void)pthread_setspecific(dx_guest_key, w);
	}
	dx_task *t = dx_guest->current;
	uintptr_t saved_sp = t->sys_sp;
	t->sys_sp = DX_SP_HERE();
	dx_cur_worker = dx_guest;
	void *top = (void *)(((uintptr_t)t->stack + t->stack_size - 16) & ~(uintptr_t)15);
	dx_vg_enter_stack(top);
	dx_call_collect c = { fn, arg, t };
	DX_CALL_ON_STACK(top, dx_call_then_collect, &c, t->stack, t->stack_size);
	dx_cur_worker = NULL;
	t->sys_sp = saved_sp;
}
#endif

/* An exported function's C face (placement.go) enters here; noblock
 * says that nothing the function reaches parks (@noblock, inferred),
 * which in a library lets a call from a thread of the host's run on
 * that thread rather than be handed to the scheduler. */
static void dx_callback_enter(void (*fn)(void *), void *arg, bool noblock) {
#if defined(DX_LIB) && !defined(DX_SIM)
	dx_lib_enter();
#endif
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
#if defined(DX_LIB) && !defined(DX_SIM)
	if (!noblock && (t == NULL || w == dx_guest)) {
		/* A thread of the host's, outside any task or under a guest's
		 * foreign call: the call becomes a task. */
		dx_lib_handoff(fn, arg);
		return;
	}
#else
	(void)noblock;
#endif
	if (t == NULL) {
#ifdef DX_SIM
		/* A thread of C's own, outside any task. Generated code needs an
		 * aligned task-sized stack for its prologue checks, so the thread
		 * borrows one, kept for its next callback.
		 *
		 * The call runs as a task of the thread's own, as a guest's does
		 * outside the simulator (dx_guest_call), but one the runtime
		 * neither numbers nor readies (#2092): a callback (callback is
		 * 1), so that a wait is refused where it parks and a yield point
		 * passes it by; a wake of a task, refused as before (dx_sim_push:
		 * the simulator's queue is its thread's alone); with its own
		 * cycle roots, collected before the
		 * call returns, and its own drops and cells. With no task the
		 * call's first release of a cycle, or its first wait, read the
		 * running task and the process died without a word. Not a guest:
		 * dx_task_new and the global queue are the simulated tasks', and
		 * this task touches nothing they share, so the schedule a seed
		 * draws stays the same whatever the call does. */
		static __thread void *stack;
		static __thread int depth;
		static __thread dx_worker off_worker;
		static __thread dx_task off_task;
		if (depth > 0) {
			fn(arg);
			return;
		}
		if (stack == NULL) {
			stack = dx_stack_alloc(dx_sched.stack_size);
			off_task.stack = stack;
			off_task.stack_size = dx_sched.stack_size;
			off_task.callback = 1;
			off_task.state = DX_RUNNING;
			off_task.gc.threshold = 64;
			*DX_STACK_OWNER(stack, dx_sched.stack_size) = &off_task;
			off_worker.id = -1;
			off_worker.current = &off_task;
			dx_sim_c_thread = true;
		}
		depth++;
		dx_cur_worker = &off_worker;
		/* Where C's frames are, for a foreign call the callback makes
		 * (dx_foreign_call runs it there, t->sys_sp), as a guest's. */
		off_task.sys_sp = DX_SP_HERE();
		dx_vg_enter_stack((char *)stack + dx_sched.stack_size - 16);
		dx_call_collect c = { fn, arg, &off_task };
		DX_CALL_ON_STACK((char *)stack + dx_sched.stack_size - 16, dx_call_then_collect, &c, stack, dx_sched.stack_size);
		off_task.sys_sp = 0;
		/* The list let go when empty, as a guest's goes with its thread,
		 * so that no thread of C's keeps one past its calls. */
		if (off_task.gc.nroots == 0 && off_task.gc.roots != NULL) {
			free(off_task.gc.roots);
			off_task.gc.roots = NULL;
			off_task.gc.croots = 0;
		}
		dx_cur_worker = NULL;
		depth--;
#else
		dx_guest_call(fn, arg);
#endif
		return;
	}
	uintptr_t here = (uintptr_t)__builtin_frame_address(0);
	if (t->foreign == 0 || here - (uintptr_t)t->stack < (uintptr_t)t->stack_size) {
		/* Not called from C after all: already on the task's stack. A
		 * function written in assembly is called where its caller
		 * runs and may call an exported one, with a foreign call
		 * open underneath when its caller is itself a callback: the
		 * stack this runs on says it, and the count does not. */
		fn(arg);
		return;
	}
	uintptr_t saved_sp = t->sys_sp;
	t->sys_sp = DX_SP_HERE();
	t->callback++;
	/* The proc was left when the foreign call began and is not taken
	 * back for the callback, which costs nothing that way and leaves
	 * the monitor one long call to see, however often it calls back.
	 * Generated code runs without a proc meanwhile (dx_proc_retake). */
	dx_proc *left = w->p;
	w->p = NULL;
	dx_vg_enter_stack((void *)((t->task_sp - DX_SWITCH_GAP) & ~(uintptr_t)15));
	DX_CALL_ON_STACK((void *)((t->task_sp - DX_SWITCH_GAP) & ~(uintptr_t)15), fn, arg, t->stack, t->stack_size);
	t->callback--;
	t->sys_sp = saved_sp;
	w->p = left;
}

void dx_callback_call(void (*fn)(void *), void *arg) {
	dx_callback_enter(fn, arg, false);
}

void dx_callback_noblock(void (*fn)(void *), void *arg) {
	dx_callback_enter(fn, arg, true);
}

#ifdef DX_PLAIN_UNLOCK_AFTER
/* The worker releases what a task that parked held (dx_park). */
static void dx_unlock_after(pthread_mutex_t **m, int n) {
	for (int i = 0; i < n; i++) pthread_mutex_unlock(m[i]);
}
#endif

/* A callback from C cannot wait: the frames of C lie on its stack
 * (dx_yield). Each wait asks before it queues its waiter, holding the
 * locks it would park with, which are released first: a waiter left
 * queued by a refused wait could be woken while the callback unwinds,
 * readying a task that never parked, and under simulation from the
 * simulator's thread (#2093). */
static void dx_callback_no_wait(dx_task *t, pthread_mutex_t **unlock, int n) {
	if (t->callback == 0) return;
	for (int i = 0; i < n; i++)
		if (unlock[i] != NULL) pthread_mutex_unlock(unlock[i]);
	dx_panic_wait("a callback from C cannot wait: no channel, timer, socket, mutex or task group wait inside it, a mutex the call that made the callback holds among them");
}

/* dx_park switches to the worker; the worker releases the given mutexes
 * once the task is off its stack. Returns when another task readies it. */
static void dx_park(int why, void *on, pthread_mutex_t **unlock, int n) {
	DX_FX_CHECK(1, "parks");
	dx_task *t = dx_current();
	t->wait = why;
	t->wait_on = on;
	dx_callback_no_wait(t, unlock, n);
	t->state = DX_PARKED;
	t->unlock_after = unlock;
	t->unlock_count = n;
	dx_tsan_task_unlocks(unlock, n);
	dx_san_to_worker(t, false);
	dx_ctx_switch(&t->ctx, &dx_worker_now()->ctx);
	dx_san_in_task(t);
}

void dx_yield(void) {
	dx_task *t = dx_current();
	/* Inside a callback from C the frames of C lie on this task's stack
	 * between the callback and the code that called out: there is no
	 * switching away over them (dx_park panics for the same reason). A
	 * yield only offers the processor, so here it offers nothing. */
	if (t->callback > 0) return;
#ifndef DX_SIM
	/* Nothing but this task runs on the first thread while it holds it. */
	if (t->host > 0) return;
#endif
	t->state = DX_RUNNABLE;
	dx_san_to_worker(t, false);
	dx_ctx_switch(&t->ctx, &dx_worker_now()->ctx);
	dx_san_in_task(t);
}

/* The monitor (dx_mon_scan, on the timer's thread) and the threads it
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
	dx_worker *spares;
	dx_proc *pending;
	int nthreads, max_threads;
	/* The pending procs whose thread could not be started for want of
	 * memory or of the system's leave, not at the limit, each marked
	 * (dx_proc.refused): the monitor tries one again at its next look
	 * until each has a thread or a spare took it (#2320). Counted and
	 * marked under mu wherever a proc joins or leaves the list, so a
	 * start for one proc says nothing of another's (#2325's review). */
	int nrefused;
	_Atomic int armed;  /* the monitor is scanning, or will: no kick needed */
	_Atomic int kicked; /* a kick it has not seen yet */
	/* The monitor's own: the call each proc was in at the last scan,
	 * and at how many scans in a row it was in one. */
	uint32_t *seen;
	uint8_t *streak;
} dx_mon = { .mu = PTHREAD_MUTEX_INITIALIZER };

#define DX_MAX_THREADS 256

static void dx_poll_init(void);
static void dx_timer_init(void);
static void dx_poll_stop(void);
static void dx_timer_stop(void);

/* Begins the end of the process with this exit code: every thread of
 * the runtime is told to leave its loop. False when another thread
 * began it first, with its own code. */
static bool dx_stop_begin(int code) {
	int expected = 0;
	if (!atomic_compare_exchange_strong(&dx_stop.on, &expected, 1)) return false;
	dx_stop.code = code;
#ifndef DX_SIM
	/* Under simulation there is no other thread to tell: the scheduler
	 * sees the flag at its next turn (dx_sim_schedule). */
	pthread_mutex_lock(&dx_sched.mu);
	pthread_cond_broadcast(&dx_sched.cv);
	pthread_mutex_unlock(&dx_sched.mu);
	pthread_mutex_lock(&dx_mon.mu);
	for (dx_worker *w = dx_mon.spares; w != NULL; w = w->spare_next) pthread_cond_signal(&w->cv);
	pthread_mutex_unlock(&dx_mon.mu);
	pthread_mutex_lock(&dx_host.mu);
	pthread_cond_signal(&dx_host.cv);
	pthread_mutex_unlock(&dx_host.mu);
	dx_timer_stop();
	dx_poll_stop();
#endif
	return true;
}

/* A thread of the runtime has left its loop. */
static void dx_thread_done(int idx) {
	pthread_mutex_lock(&dx_stop.mu);
	dx_stop.threads[idx].done = true;
	pthread_cond_broadcast(&dx_stop.cv);
	pthread_mutex_unlock(&dx_stop.mu);
}

/* How long the end of the process waits for the other threads. A
 * worker leaves between two tasks, so one that is inside a foreign
 * call that blocks, or a task that never parks, would hold the exit
 * for ever: past this they are left as they are, as every thread was
 * before. Valgrind runs one thread at a time and slowly. */
#define DX_STOP_GRACE_MS 100
#define DX_STOP_GRACE_VALGRIND_MS 20000

/* Waits until every thread but self is done, or the grace period is
 * over. Under dx_stop.mu. */
static void dx_stop_wait(int self) {
	struct timespec until;
	clock_gettime(CLOCK_REALTIME, &until);
	long ms = dx_valgrind ? DX_STOP_GRACE_VALGRIND_MS : DX_STOP_GRACE_MS;
	until.tv_sec += ms / 1000;
	until.tv_nsec += (ms % 1000) * 1000000L;
	if (until.tv_nsec >= 1000000000L) {
		until.tv_sec++;
		until.tv_nsec -= 1000000000L;
	}
	for (;;) {
		bool all = true;
		for (int i = 0; i < dx_stop.n; i++) {
			if (i != self && !dx_stop.threads[i].done) all = false;
		}
		if (all) return;
		if (pthread_cond_timedwait(&dx_stop.cv, &dx_stop.mu, &until) == ETIMEDOUT) return;
	}
}

/* Joins the threads that are done, lets go of the others, and ends
 * the process. Under dx_stop.mu, on the thread self. */
__attribute__((noreturn)) static void dx_stop_finish(int self) {
	for (int i = 0; i < dx_stop.n; i++) {
		dx_rt_thread *t = &dx_stop.threads[i];
		if (i == self || !t->started) continue;
		t->started = false;
		if (t->done) pthread_join(t->th, NULL); else pthread_detach(t->th);
	}
	pthread_mutex_unlock(&dx_stop.mu);
	fflush(stdout);
	exit(dx_stop.code);
}

/* A worker, or the first thread (dx_host_loop), has left its loop, on
 * its own thread and stack. The thread that began the end waits for the
 * others; exit itself is called on the program's first thread when that
 * one is free to, since it is the one thread that cannot be joined, and
 * by the beginner otherwise. Returns on a thread that is to end. */
static void dx_worker_end(dx_worker *w) {
	int self = w->id;
	pthread_mutex_lock(&dx_stop.mu);
	dx_stop.threads[self].done = true;
	pthread_cond_broadcast(&dx_stop.cv);
	if (w->ending) {
		dx_stop_wait(self);
		if (self == DX_HOST_THREAD || !dx_stop.threads[DX_HOST_THREAD].done) dx_stop_finish(self);
		dx_stop.handoff = true;
		pthread_cond_broadcast(&dx_stop.cv);
		pthread_mutex_unlock(&dx_stop.mu);
		return;
	}
	if (self == DX_HOST_THREAD) {
		/* Until the beginner hands over, or ends the process itself. */
		while (!dx_stop.handoff) pthread_cond_wait(&dx_stop.cv, &dx_stop.mu);
		dx_stop_finish(DX_HOST_THREAD);
	}
	pthread_mutex_unlock(&dx_stop.mu);
}

/* os.exit. From a task the process ends as when the main task returns:
 * the task is left where it is, never to run again, and its worker
 * begins the end. Under frames of C (a callback), which a switch away
 * would abandon in the middle of their call, and off any task, it is
 * C's exit. */
__attribute__((noreturn)) void dx_exit(int code) {
	fflush(stdout);
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL || t->callback > 0 || t->foreign > 0) exit(code);
	if (dx_stop_begin(code)) w->ending = true;
	t->state = DX_PARKED;
	dx_san_to_worker(t, false);
	dx_ctx_switch(&t->ctx, &w->ctx);
	abort();
}

/* A thread without a proc waits to be given one. False at the end of
 * the process. */
static bool dx_spare_wait(dx_worker *w) {
	pthread_mutex_lock(&dx_mon.mu);
	if (dx_mon.pending != NULL) {
		w->p = dx_mon.pending;
		dx_mon.pending = w->p->pending;
		if (w->p->refused) {
			w->p->refused = false;
			dx_mon.nrefused--;
		}
	} else {
		w->spare_next = dx_mon.spares;
		dx_mon.spares = w;
		/* The end is announced under this lock (dx_stop_begin). */
		while (w->p == NULL && !dx_stopping()) pthread_cond_wait(&w->cv, &dx_mon.mu);
		if (w->p == NULL) {
			dx_worker **at = &dx_mon.spares;
			while (*at != NULL && *at != w) at = &(*at)->spare_next;
			if (*at == w) *at = w->spare_next;
		}
	}
	pthread_mutex_unlock(&dx_mon.mu);
	return w->p != NULL;
}

static void *dx_worker_main(void *p);

/* pthread_create for a thread that takes a proc from foreign code: its
 * own allocation site in a test build, so that a test refuses the
 * system's leave by name, as it refuses an allocation (#2320). */
static int dx_mon_thread(pthread_t *th, const pthread_attr_t *attr, void *(*fn)(void *), void *arg) {
#ifdef DX_ASITES
	if (DX_ASITE_REFUSED()) return EAGAIN;
#endif
	return pthread_create(th, attr, fn, arg);
}

/* Gives a proc the monitor took to a thread: a spare, or a new one.
 * False when there is neither, and the proc is left pending. A thread
 * refused for want of memory or by the system is no limit: the proc is
 * left pending, the monitor tries again, less often each time
 * (DX_MON_REFUSED_MAX_NS), and the run says once why its tasks wait
 * (#2320). A thread that is never started leaves the proc to the first
 * thread whose call returns, and the tasks wait until then, however
 * long. A thread in a foreign call may
 * return at any time and give the proc its thread, so this is not a
 * deadlock the runtime can call one, and a panic here could end a
 * program that was only slow. */
static bool dx_mon_hand(dx_proc *p) {
	pthread_mutex_lock(&dx_mon.mu);
	dx_worker *w = dx_mon.spares;
	if (w != NULL) {
		dx_mon.spares = w->spare_next;
		w->p = p;
		pthread_cond_signal(&w->cv);
		pthread_mutex_unlock(&dx_mon.mu);
		return true;
	}
	bool made = false;
	int failed = 0;
	w = calloc(1, sizeof *w);
	if (w == NULL) failed = ENOMEM;
	if (w != NULL) {
		pthread_cond_init(&w->cv, NULL);
		w->p = p;
		pthread_attr_t attr;
		pthread_attr_init(&attr);
		pthread_attr_setstacksize(&attr, 8 << 20);
		/* A thread the end of the process is to join is not started
		 * once the end has begun. */
		pthread_mutex_lock(&dx_stop.mu);
		if (!dx_stopping() && dx_mon.nthreads < dx_mon.max_threads) {
			w->id = dx_stop.n;
			int e = dx_mon_thread(&dx_stop.threads[w->id].th, &attr, dx_worker_main, w);
			if (e == 0) {
				dx_stop.threads[w->id].started = true;
				dx_stop.n++;
				dx_mon.nthreads++;
				made = true;
			} else {
				failed = e;
			}
		}
		pthread_mutex_unlock(&dx_stop.mu);
		pthread_attr_destroy(&attr);
		if (!made) {
			pthread_cond_destroy(&w->cv);
			free(w);
		}
	}
	if (!made) {
		p->pending = dx_mon.pending;
		dx_mon.pending = p;
		if (failed != 0) {
			p->refused = true;
			dx_mon.nrefused++;
			static bool said;
			if (!said) {
				said = true;
				char b[256];
				int n = snprintf(b, sizeof b, "deox: no thread could be started to run tasks while the others are in foreign calls (%s); the runtime tries again\n", strerror(failed));
				if (n > 0) (void)!write(2, b, n < (int)sizeof b ? (size_t)n : sizeof b - 1);
			}
		}
	}
	pthread_mutex_unlock(&dx_mon.mu);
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
 * DX_MON_SLOW_NS more when it was not. */
#define DX_MON_FAST_NS 100000
#define DX_MON_SLOW_NS 1000000
/* A proc is also taken when this many scans in a row found it in
 * foreign code, whatever the call: a task that makes one short call
 * after another (a loop of writes) never parks either, and this is
 * where it gives way to what waits. It then pays the requeueing once in
 * that many scans, and only while something waits. */
#define DX_MON_STREAK 4
/* The longest wait between two tries at a refused thread (#2320): the
 * first comes DX_MON_SLOW_NS after the refusal and each later one twice
 * as long after the last, up to this, so a system that keeps refusing
 * is asked some fifteen times a second, not a thousand. A thread whose
 * foreign call returns takes the pending proc meanwhile (dx_spare_wait),
 * whatever the wait. */
#define DX_MON_REFUSED_MAX_NS 64000000

static bool dx_dump_active(void);

/* One look at every proc. Returns when to look again: 0 for not until
 * something asks (dx_mon_kick), which is the answer whenever a worker
 * is idle or nothing is queued: an idle worker takes what there is
 * (rings, next slots, the global queue), and with nothing queued a proc
 * in foreign code is not missed. Otherwise a proc found in the same
 * foreign call as at the last scan, or in foreign code DX_MON_STREAK
 * scans in a row, is taken and given to another thread, one a scan, so
 * that threads are made as the work asks and no faster. */
static int64_t dx_mon_scan(void) {
	if (dx_stopping() || dx_dump_active()) return DX_MON_SLOW_NS;
	/* A proc left pending by a refused thread, the first of them in
	 * the list: given again, and looked at again until it has one
	 * (dx_mon_hand). A proc pending at the limit is not one: it waits
	 * for a spare, and the scan goes on. */
	pthread_mutex_lock(&dx_mon.mu);
	dx_proc *again = NULL;
	if (dx_mon.nrefused > 0) {
		dx_proc **at = &dx_mon.pending;
		while (*at != NULL && !(*at)->refused) at = &(*at)->pending;
		if (*at != NULL) {
			again = *at;
			*at = again->pending;
			again->refused = false;
			dx_mon.nrefused--;
		}
	}
	pthread_mutex_unlock(&dx_mon.mu);
	static int64_t backoff; /* the wait before the next try, or 0 */
	if (again != NULL) {
		bool made = dx_mon_hand(again);
		pthread_mutex_lock(&dx_mon.mu);
		bool still = !made && again->refused;
		pthread_mutex_unlock(&dx_mon.mu);
		if (still) {
			backoff = backoff == 0 ? DX_MON_SLOW_NS : backoff * 2;
			if (backoff > DX_MON_REFUSED_MAX_NS) backoff = DX_MON_REFUSED_MAX_NS;
			return backoff;
		}
	}
	/* Nothing refused waits, or the retry started, or a spare took it:
	 * the next refusal waits a millisecond first, as the first did
	 * (asm's review of #2325). */
	backoff = 0;
	int n = dx_sched.nworkers, nforeign = 0;
	bool demand = !dx_global_seems_empty();
	dx_proc *take = NULL;
	for (int i = 0; i < n; i++) {
		dx_proc *p = dx_sched.procs[i];
		if (!dx_ring_seems_empty(p) || atomic_load_explicit(&p->runnext, memory_order_relaxed) != NULL) demand = true;
		uint32_t f = atomic_load_explicit(&p->status, memory_order_acquire);
		if (f == 0) {
			dx_mon.seen[i] = 0;
			dx_mon.streak[i] = 0;
			continue;
		}
		nforeign++;
		if (dx_mon.streak[i] < DX_MON_STREAK) dx_mon.streak[i]++;
		if ((dx_mon.seen[i] == f || dx_mon.streak[i] == DX_MON_STREAK) && take == NULL) take = p;
		dx_mon.seen[i] = f;
	}
	/* Scans that found calls and none that lasted: short ones, which
	 * are not worth a look every hundred microseconds. */
	static int quiet;
	if (!demand || atomic_load(&dx_sched.idle) > 0) {
		quiet = 0;
		return 0;
	}
	quiet++;
	if (take != NULL) {
		pthread_mutex_lock(&dx_mon.mu);
		/* A take that passes this gate meets no limit in dx_mon_hand:
		 * only this thread hands, nthreads only grows there, and a spare
		 * is made only by dx_spare_wait, which takes a pending proc
		 * first. So a take fails only by a refusal (or at the end), and
		 * with one take a look and none while a retry is refused, a
		 * refused proc and a proc pending at the limit are not the same
		 * one. The count of refused procs (dx_mon.nrefused) keeps that
		 * true without resting on this gate (#2325's review). */
		bool can = dx_mon.spares != NULL || dx_mon.nthreads < dx_mon.max_threads;
		pthread_mutex_unlock(&dx_mon.mu);
		uint32_t was = dx_mon.seen[take->id]; /* this scan's reading */
		if (can && atomic_compare_exchange_strong(&take->status, &was, 0)) {
			dx_mon.seen[take->id] = 0;
			dx_mon.streak[take->id] = 0;
			dx_mon_hand(take);
			quiet = 0;
		}
	}
	return nforeign > 0 && quiet < 8 ? DX_MON_FAST_NS : DX_MON_SLOW_NS;
}

static void dx_schedule(void) {
	dx_worker *w = dx_cur_worker;
	for (;;) {
		if (dx_stopping()) break;
		if (w->p == NULL && !dx_spare_wait(w)) break;
		dx_task *t = dx_next_task(w->p);
		if (t == NULL) break;
		w->current = t;
		t->state = DX_RUNNING;
		dx_san_to_task(w, t);
		dx_pads_in(t);
		dx_ctx_switch(&w->ctx, &t->ctx);
		dx_pads_out(t);
		dx_san_in_worker(w);
		w->current = NULL;
		int state = t->state;
		if (t->unlock_after) {
			pthread_mutex_t **m = t->unlock_after;
			int n = t->unlock_count;
			t->unlock_after = NULL;
			t->unlock_count = 0;
			/* After the first unlock a waker may ready t on another worker;
			 * t is not touched again below for the parked case. */
			dx_unlock_after(m, n);
		}
		switch (state) {
		case DX_FINISHED:
			if (t->is_main) {
				fflush(stdout);
				if (dx_stop_begin(dx_exit_code)) w->ending = true;
				break;
			}
			free(t->gc.roots);
			dx_tsan_gone(t);
#ifdef DX_EFFECTS
			(free)(t->fx);
#endif
			*DX_STACK_OWNER(t->stack, t->stack_size) = NULL;
			dx_stack_free(t->stack, t->stack_size);
			free(t);
			break;
		case DX_RUNNABLE:
			/* It yielded: behind what this worker has to run, where
			 * another worker can take it. The next slot would run it
			 * again at once. */
			if (w->p == NULL) {
				/* It ran on after its proc was taken in foreign code. */
				dx_global_push(t);
				break;
			}
			dx_local_push(w->p, t);
			dx_wake_one();
			break;
		default: /* parked: the waker requeues it */
			break;
		}
	}
	dx_worker_end(w);
}

static void *dx_worker_main(void *p) {
	dx_cur_worker = p;
	dx_prof_thread_start(DX_THR_WORKER, p);
	dx_schedule();
	return NULL;
}

#ifdef DX_SIM
__attribute__((noreturn)) static void dx_sim_run(void (*fn)(void *), void *arg, dx_size main_stack);

/* Every task is on the first thread already, but one at a time holds
 * it, as without simulation: the others wait their turn, in order. */
static struct {
	dx_task *holder, *head, *tail;
} dx_sim_host;

void dx_main_thread(void (*fn)(void *), void *arg) {
	dx_task *t = dx_current();
	if (t == NULL) dx_panic_cstr("runtime.main_thread is called outside any task, on a thread of C's own: call it from a task");
	if (t->host > 0) {
		t->host++;
		fn(arg);
		t->host--;
		return;
	}
	if (t->callback > 0) dx_panic_cstr("a callback from C cannot move to the main thread: call runtime.main_thread before the foreign call");
	if (dx_sim_host.holder != NULL) {
		if (dx_sim_host.tail != NULL) dx_sim_host.tail->host_next = t;
		else dx_sim_host.head = t;
		dx_sim_host.tail = t;
		/* The holder hands it over (below). */
		dx_park(DX_WAIT_MAIN_THREAD, NULL, NULL, 0);
	} else {
		dx_sim_host.holder = t;
	}
	t->host = 1;
	fn(arg);
	t->host = 0;
	dx_task *next = dx_sim_host.head;
	dx_sim_host.holder = next;
	if (next != NULL) {
		dx_sim_host.head = next->host_next;
		if (dx_sim_host.head == NULL) dx_sim_host.tail = NULL;
		next->host_next = NULL;
		dx_ready(next);
	}
}
#else
/* The program's first thread, once the workers are started: it waits
 * for a task that asks for it (dx_main_thread), runs that task and no
 * other until the task lets it go, then waits for the next. It holds no
 * proc, as a thread back from a foreign call that was taken from does
 * not: what its task readies goes to the global queue, and the monitor
 * has nothing to take from it. Its task parks here, and dx_ready, which
 * sees the task's host count, wakes this thread to run it again. */
static void dx_host_loop(void) {
	dx_worker *w = calloc(1, sizeof *w);
	if (w == NULL) dx_panic_cstr("out of memory");
	w->id = DX_HOST_THREAD;
	pthread_cond_init(&w->cv, NULL);
	dx_cur_worker = w;
	dx_prof_thread_start(DX_THR_WORKER, w);
	pthread_mutex_lock(&dx_host.mu);
	for (;;) {
		dx_host.asleep = true;
		while (dx_host.head == NULL && !dx_stopping()) pthread_cond_wait(&dx_host.cv, &dx_host.mu);
		dx_host.asleep = false;
		dx_host.gen++;
		if (dx_stopping()) break;
		dx_task *t = dx_host.head;
		dx_host.head = t->host_next;
		if (dx_host.head == NULL) dx_host.tail = NULL;
		t->host_next = NULL;
		dx_host.woken = false;
		pthread_mutex_unlock(&dx_host.mu);
		for (;;) {
			w->current = t;
			t->state = DX_RUNNING;
			dx_san_to_task(w, t);
			dx_pads_in(t);
			dx_ctx_switch(&w->ctx, &t->ctx);
			dx_pads_out(t);
			dx_san_in_worker(w);
			w->current = NULL;
			bool released = t->host == 0;
			if (t->unlock_after) {
				pthread_mutex_t **m = t->unlock_after;
				int n = t->unlock_count;
				t->unlock_after = NULL;
				t->unlock_count = 0;
				dx_unlock_after(m, n);
			}
			if (released) {
				/* Back to the workers, now that it is off this stack. */
				dx_global_push(t);
				break;
			}
			/* It parked, or ended the process (dx_exit). */
			pthread_mutex_lock(&dx_host.mu);
			dx_host.asleep = true;
			while (!dx_host.woken && !dx_stopping()) pthread_cond_wait(&dx_host.cv, &dx_host.mu);
			dx_host.asleep = false;
			dx_host.gen++;
			dx_host.woken = false;
			pthread_mutex_unlock(&dx_host.mu);
			if (dx_stopping()) goto end;
		}
		pthread_mutex_lock(&dx_host.mu);
	}
	pthread_mutex_unlock(&dx_host.mu);
end:
	dx_worker_end(w);
	/* The end of the process was begun elsewhere and its beginner will
	 * call exit; this thread has nothing left to do, and returning to
	 * main would be a second exit. */
	for (;;) dx_os_pause();
}

/* runtime.main_thread: the task moves onto the program's first thread,
 * runs fn there and only there, parks included, and moves back. A task
 * that already holds the thread runs fn at once; one that asks while
 * another holds it waits its turn. */
void dx_main_thread(void (*fn)(void *), void *arg) {
	dx_task *t = dx_current();
	if (t == NULL) dx_panic_cstr("runtime.main_thread is called outside any task, on a thread of C's own: call it from a task");
	if (t->host > 0) {
		t->host++;
		fn(arg);
		t->host--;
		return;
	}
	if (t->callback > 0) dx_panic_cstr("a callback from C cannot move to the main thread: call runtime.main_thread before the foreign call");
#ifdef DX_LIB
	/* The first thread is the host program's, which runs its own loop. */
	dx_panic_cstr("a library has no main thread of its own: the program that links it runs its event loop, and calls into the library from there");
#endif
	pthread_mutex_lock(&dx_host.mu);
	if (dx_host.tail != NULL) dx_host.tail->host_next = t;
	else dx_host.head = t;
	dx_host.tail = t;
	pthread_cond_signal(&dx_host.cv);
	t->host = 1;
	/* Unlocked once the task is off this worker's stack: only then can
	 * the first thread take it. */
	pthread_mutex_t *mu = &dx_host.mu;
	dx_park(DX_WAIT_MAIN_THREAD, NULL, &mu, 1);
	fn(arg);
	t->host = 0;
	t->state = DX_RUNNABLE;
	dx_san_to_worker(t, false);
	dx_ctx_switch(&t->ctx, &dx_worker_now()->ctx);
	dx_san_in_task(t);
}
#endif

/* Whether the task runs on the program's first thread for
 * runtime.main_thread. */
bool dx_is_main_thread(void) {
	dx_task *t = dx_current();
	return t != NULL && t->host > 0;
}

/* The sizes of a task's stack and of the main task's, which dx_run and
 * a library's start (dx_lib_start) both need first. */
static dx_size dx_stack_sizes(void) {
	dx_valgrind = DX_VALGRIND_REQUEST(0, DX_VG_RUNNING_ON_VALGRIND, 0, 0) != 0;
	if (dx_valgrind) dx_list_track_hook = dx_vg_list_track;
	/* A power of two, at least twice the check margin: DEOX_STACK
	 * rounds up. */
	dx_sched.stack_size = 256 * 1024;
#ifdef DX_ASAN
	/* Every frame carries the sanitizer's red zones: the same program
	 * needs about four times the stack. */
	dx_sched.stack_size *= 4;
#endif
	const char *env = getenv("DEOX_STACK");
	if (env != NULL) {
		long long v = atoll(env);
		dx_sched.stack_size = dx_stack_round(v > 0 ? (dx_size)v : 0, 2 * DX_STACK_MARGIN);
	}
	dx_stack_mask = dx_sched.stack_size - 1;
	/* The main task is where a program that spawns nothing does all its
	 * work, recursion included, so it gets what a C program's main thread
	 * has; DEOX_MAIN_STACK says otherwise, down to the default. */
	dx_size main_stack = dx_stack_round(8 << 20, dx_sched.stack_size);
	env = getenv("DEOX_MAIN_STACK");
	if (env != NULL) {
		long long v = atoll(env);
		if (v > 0) main_stack = dx_stack_round((dx_size)v, dx_sched.stack_size);
	}
	return main_stack;
}

#ifndef DX_SIM
/* DEOX_SCHED_STATS's report, at exit, or at a panic, which ends in
 * abort() and so runs no atexit handler: one line a worker and the
 * sum. */
static void dx_sched_report(void) {
	uint64_t sum[5] = {0};
	if (dx_sched.procs == NULL) return;
	fprintf(stderr, "deox: scheduler, %d workers (DEOX_SCHED_STATS)\n", dx_sched.nworkers);
	for (int i = 0; i < dx_sched.nworkers; i++) {
		dx_proc *p = dx_sched.procs[i];
		if (p == NULL) continue; /* a panic while the procs are made */
		uint64_t v[5] = {
			atomic_load_explicit(&p->st.yields, memory_order_relaxed),
			atomic_load_explicit(&p->st.tries, memory_order_relaxed),
			atomic_load_explicit(&p->st.steals, memory_order_relaxed),
			atomic_load_explicit(&p->st.parks, memory_order_relaxed),
			atomic_load_explicit(&p->st.woken, memory_order_relaxed),
		};
		for (int k = 0; k < 5; k++) sum[k] += v[k];
		fprintf(stderr, "  worker %d: yields %llu, steal tries %llu, steals %llu, parks %llu, woken %llu\n", i,
		        (unsigned long long)v[0], (unsigned long long)v[1], (unsigned long long)v[2], (unsigned long long)v[3], (unsigned long long)v[4]);
	}
	fprintf(stderr, "  all: yields %llu, steal tries %llu, steals %llu, parks %llu, woken %llu, wake signals %llu\n",
	        (unsigned long long)sum[0], (unsigned long long)sum[1], (unsigned long long)sum[2], (unsigned long long)sum[3], (unsigned long long)sum[4],
	        (unsigned long long)atomic_load_explicit(&dx_sched_signals, memory_order_relaxed));
}

static void dx_sched_report_if(void) {
	if (dx_sched_stats) dx_sched_report();
}

/* The procs and their workers, the poller and the timer: the scheduler
 * with nothing to run yet. The workers are returned for the caller to
 * give threads to; none is running. */
static dx_worker **dx_sched_init(void) {
	const char *env;
	int n = dx_os_ncpu();
	env = getenv("DEOX_WORKERS");
	if (env != NULL) {
		int v = atoi(env);
		if (v > 0) n = v;
	}
	if (n < 1) n = 1;
	env = getenv("DEOX_SCHED_STATS");
	dx_sched_stats = env != NULL && env[0] != '\0' && strcmp(env, "0") != 0;
	dx_sched.nworkers = n;
	dx_sched.procs = calloc((dx_size)n, sizeof(dx_proc *));
	dx_worker **workers = calloc((dx_size)n, sizeof(dx_worker *));
	if (dx_sched.procs == NULL || workers == NULL) dx_panic_cstr("out of memory");
	for (int i = 0; i < n; i++) {
		dx_proc *p = calloc(1, sizeof *p);
		dx_worker *w = calloc(1, sizeof *w);
		if (p == NULL || w == NULL) dx_panic_cstr("out of memory");
		p->id = i;
		p->fcall = 1;
		p->rng = (uint32_t)(i + 1) * 2654435761u;
		p->seen = calloc((dx_size)n, sizeof *p->seen);
		if (p->seen == NULL) dx_panic_cstr("out of memory");
		pthread_mutex_init(&p->mu, NULL);
		dx_sched.procs[i] = p;
		w->id = i + 1;
		w->p = p;
		pthread_cond_init(&w->cv, NULL);
		workers[i] = w;
	}
	/* The workers' threads, the poller, the timer, and the threads the
	 * monitor may add: DEOX_MAX_THREADS bounds the workers' and those
	 * together. */
	dx_mon.nthreads = n;
	dx_mon.max_threads = DX_MAX_THREADS;
	env = getenv("DEOX_MAX_THREADS");
	if (env != NULL && atoi(env) > 0) dx_mon.max_threads = atoi(env);
	if (dx_mon.max_threads < n) dx_mon.max_threads = n;
	dx_mon.seen = dx_xcalloc((dx_size)n, sizeof *dx_mon.seen);
	dx_mon.streak = calloc((dx_size)n, sizeof *dx_mon.streak);
	dx_stop.n = n + 3;
	dx_stop.threads = calloc((dx_size)dx_mon.max_threads + 3, sizeof(dx_rt_thread));
	if (dx_mon.seen == NULL || dx_mon.streak == NULL || dx_stop.threads == NULL) dx_panic_cstr("out of memory");
	dx_poll_init();
	dx_timer_init();
	if (dx_sched_stats) atexit(dx_sched_report);
	return workers;
}

/* Gives a worker a thread of its own, at its place in dx_stop.threads. */
static void dx_worker_start(dx_worker *w) {
	int i = w->id;
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	/* Foreign code runs on this stack: give it what a C program's main
	 * thread would have. */
	pthread_attr_setstacksize(&attr, 8 << 20);
	if (pthread_create(&dx_stop.threads[i].th, &attr, dx_worker_main, w) != 0) dx_panic_cstr("cannot start a worker thread");
	dx_stop.threads[i].started = true;
	pthread_attr_destroy(&attr);
}
#endif

void dx_run(void (*fn)(void *), void *arg) {
	dx_size main_stack = dx_stack_sizes();
#ifdef DX_SIM
	dx_sim_run(fn, arg, main_stack);
#else
	dx_worker **workers = dx_sched_init();
	int n = dx_sched.nworkers;
	dx_task *main_task = dx_task_new(fn, arg, main_stack);
	main_task->is_main = true;
	dx_main_task_ptr = main_task;
	dx_prof_init();
	dx_global_push(main_task);
	for (int i = 0; i < n; i++) dx_worker_start(workers[i]);
	free(workers);
	dx_host_loop();
	/* The end of the process was begun elsewhere and its beginner will
	 * call exit; this thread has nothing left to do, and returning to
	 * main would be a second exit. */
	for (;;) dx_os_pause();
#endif
}

#if defined(DX_LIB) && !defined(DX_SIM)
/* A library (-buildmode=c-archive, docs/mobile.md) has no main: its
 * runtime starts on the first call into it, from whatever thread made
 * the call, with every worker on a thread of its own and no main task,
 * and nothing ends the process when no task is left. */

/* The program's: its packages' initialisers, in order. */
void dx_lib_inits(void);

/* A call handed to the scheduler, and the calling thread's wait for it. */
typedef struct {
	void (*fn)(void *);
	void *arg;
	pthread_mutex_t mu;
	pthread_cond_t cv;
	bool done;
} dx_lib_job;

static void dx_lib_job_run(void *p) {
	dx_lib_job *j = p;
	j->fn(j->arg);
	/* The caller frees j once it sees done, which it cannot before the
	 * unlock: nothing touches j after it. */
	pthread_mutex_lock(&j->mu);
	j->done = true;
	pthread_cond_signal(&j->cv);
	pthread_mutex_unlock(&j->mu);
}

/* Runs fn(arg) as a task and waits, on the calling thread, for it to
 * end: what it calls may park, spawn and use the poller like any task. */
static void dx_lib_handoff(void (*fn)(void *), void *arg) {
	dx_lib_job j = {.fn = fn, .arg = arg, .done = false};
	pthread_mutex_init(&j.mu, NULL);
	pthread_cond_init(&j.cv, NULL);
	dx_ready(dx_task_new(dx_lib_job_run, &j, dx_sched.stack_size));
	pthread_mutex_lock(&j.mu);
	while (!j.done) pthread_cond_wait(&j.cv, &j.mu);
	pthread_mutex_unlock(&j.mu);
	pthread_cond_destroy(&j.cv);
	pthread_mutex_destroy(&j.mu);
}

/* The task that runs the initialisers, while it runs them (#2273): the
 * one task whose call back into the library cannot wait for the start,
 * since the start waits for it. Set by the task itself and cleared
 * before it ends, so no later task at the same address matches. */
static _Atomic(dx_task *) dx_lib_init_task;

static void dx_lib_inits_task(void *arg) {
	(void)arg;
	atomic_store_explicit(&dx_lib_init_task, dx_current(), memory_order_release);
	dx_lib_inits();
	atomic_store_explicit(&dx_lib_init_task, NULL, memory_order_release);
}

/* While the start runs, the tasks a call back into the library has
 * made wait for it (dx_lib_enter), and the wait group the initialisers'
 * task joins (dx_wg_wait), both under dx_lib_mu: an initialiser that
 * joins a group whose task waits for the start would wait for good, in
 * either order, the task first or the join first, so each side looks
 * for the other and the program panics (#2293). A task of a task of
 * the group, a channel the initialisers wait on and a thread of C's
 * they join are not seen: those still wait for good (SPEC §9). */
static pthread_mutex_t dx_lib_mu = PTHREAD_MUTEX_INITIALIZER;
/* The record grows with the tasks waiting for the start. Where it
 * cannot, out of memory, the start is noted as overflowed, and any
 * later join of the initialisers' task panics saying so: a panic that
 * may be false is better than a wait for good (the leader's review of
 * #2312). */
static dx_task **dx_lib_blocked;
static int dx_lib_nblocked, dx_lib_cblocked;
static bool dx_lib_overflowed;
static struct dx_wg *dx_lib_init_wait;
#define DX_LIB_WAITED "the library's initialisers wait for a task that called the library back through C, which waits for the start to end (SPEC §9)"
#define DX_LIB_OVERFLOWED "the library's initialisers wait while more tasks wait for the start than the runtime had memory to note, and the wait may be on one of them (SPEC §9)"

/* Under dx_lib_mu: t, waiting for the start, is noted. */
static void dx_lib_note(dx_task *t) {
	if (dx_lib_nblocked == dx_lib_cblocked) {
		int c = dx_lib_cblocked == 0 ? 16 : dx_lib_cblocked * 2;
		dx_task **p = realloc(dx_lib_blocked, (size_t)c * sizeof *p);
		if (p == NULL) {
			dx_lib_overflowed = true;
			return;
		}
		dx_lib_blocked = p;
		dx_lib_cblocked = c;
	}
	dx_lib_blocked[dx_lib_nblocked++] = t;
}

/* The initialisers' task joins w, whose lock it holds: it panics if a
 * task w counts waits for the start, and is otherwise noted as joining
 * w for a task that comes to wait while it does. */
static void dx_lib_join(struct dx_wg *w) {
	pthread_mutex_lock(&dx_lib_mu);
	if (dx_lib_overflowed) {
		pthread_mutex_unlock(&dx_lib_mu);
		pthread_mutex_unlock(&w->mu);
		dx_panic_wait(DX_LIB_OVERFLOWED);
	}
	for (int i = 0; i < dx_lib_nblocked; i++) {
		if (dx_lib_blocked[i]->counted_in == w) {
			pthread_mutex_unlock(&dx_lib_mu);
			pthread_mutex_unlock(&w->mu);
			dx_panic_wait(DX_LIB_WAITED);
		}
	}
	dx_lib_init_wait = w;
	pthread_mutex_unlock(&dx_lib_mu);
}

static void dx_lib_joined(void) {
	pthread_mutex_lock(&dx_lib_mu);
	dx_lib_init_wait = NULL;
	pthread_mutex_unlock(&dx_lib_mu);
}

static void dx_lib_start(void) {
	dx_init(0, NULL);
	dx_stack_sizes();
	dx_os_lib_threads(true);
	dx_worker **workers = dx_sched_init();
	dx_prof_init();
	for (int i = 0; i < dx_sched.nworkers; i++) dx_worker_start(workers[i]);
	dx_os_lib_threads(false);
	free(workers);
	dx_lib_handoff(dx_lib_inits_task, NULL);
	pthread_mutex_lock(&dx_lib_mu);
	free(dx_lib_blocked);
	dx_lib_blocked = NULL;
	dx_lib_nblocked = dx_lib_cblocked = 0;
	dx_lib_overflowed = false;
	dx_lib_init_wait = NULL;
	pthread_mutex_unlock(&dx_lib_mu);
}

static pthread_once_t dx_lib_once = PTHREAD_ONCE_INIT;

static void dx_lib_enter(void) {
	/* An export entered from the initialisers' own task, through C,
	 * would wait in the once for the start that waits for that task,
	 * for ever: it panics instead (SPEC §9). Any other caller waits for
	 * the start to end, as it always has: a thread of the host's, or a
	 * task the initialisers started on a worker. */
	dx_task *init = atomic_load_explicit(&dx_lib_init_task, memory_order_acquire);
	if (__builtin_expect(init != NULL, 0)) {
		dx_worker *w = dx_worker_now();
		if (w != NULL && w->current == init)
			dx_panic_cstr("an export of this library was called while its initialisers run: they called C, which called the library back before its start was done (SPEC §9)");
		if (w != NULL && w->current != NULL) {
			/* Another task, waiting for the start below: a panic if the
			 * initialisers already join its group, and noted for a join
			 * that comes after (#2293). */
			dx_task *t = w->current;
			pthread_mutex_lock(&dx_lib_mu);
			if (t->counted_in != NULL && t->counted_in == dx_lib_init_wait) {
				pthread_mutex_unlock(&dx_lib_mu);
				dx_panic_cstr(DX_LIB_WAITED);
			}
			dx_lib_note(t);
			pthread_mutex_unlock(&dx_lib_mu);
		}
	}
	pthread_once(&dx_lib_once, dx_lib_start);
}
#endif

/* ------------------------------------------------------------------ */
/* Panic stack traces                                                  */

/* A panic prints the frames of the panicking task after its message
 * (SPEC §7.6): the return addresses on the task's stack, each resolved
 * to a function through the executable's own symbol table and, when the
 * program was built with -g, to a file and line through its DWARF line
 * table. Nothing is run and nothing but the executable is read.
 * DEOX_BACKTRACE=0 turns it off. */

#define DX_BT_MAX 64

/* Where a frame pointer leads: a record of the caller's frame pointer
 * and then the return address, at it on x86-64 and arm64, and just
 * below it on RISC-V, whose frame pointer is the caller's stack
 * pointer. */
#if defined(__riscv)
#define DX_FP_RECORD(fp) ((uintptr_t)(fp) - 2 * sizeof(uintptr_t))
#else
#define DX_FP_RECORD(fp) ((uintptr_t)(fp))
#endif

/* A return address as a frame record holds it, without the signature
 * that pointer authentication (-mbranch-protection, docs/hardening.md)
 * puts in its top bits on arm64: xpaclri strips x30, and is a no-op on
 * a core without the feature. */
#if defined(__aarch64__)
static inline uintptr_t dx_ret_addr(uintptr_t p) {
	register uintptr_t lr __asm__("x30") = p;
	__asm__("hint #7" : "+r"(lr));
	return lr;
}
#else
#define dx_ret_addr(p) (p)
#endif

/* Frames are found through the frame-pointer chain where the compiler
 * keeps one: a build with -g (which says so with DX_FRAME_POINTERS),
 * arm64 and macOS. A release build on x86-64 with glibc omits frame
 * pointers (keeping them costs 2% of the instructions of call-heavy
 * code under gcc and up to 6% under LLVM, bench/RESULTS.md), and there
 * the unwinder of libgcc reads the unwind tables instead, as glibc's
 * backtrace() does. No other system is sure to have one a C program
 * can link: musl-gcc's is glibc's and does not link, OpenBSD keeps its
 * own in the C++ runtime. So for every other x86-64 target the driver
 * builds release code with frame pointers too and says so with
 * DX_FRAME_POINTERS (needsFramePointers in cmd/deox). */
#if defined(DX_OS_BACKTRACE)
/* The system has a walker of its own (deox_os.h). */
#elif defined(DX_FRAME_POINTERS) || defined(__aarch64__) || defined(__APPLE__)
#define DX_BT_FP 1
#elif defined(__linux__) && defined(__GLIBC__)
#include <unwind.h>
#define DX_BT_UNWIND 1

typedef struct dx_bt_walk {
	void **pcs;
	int n, max;
	uintptr_t lo, hi; /* the task's stack */
} dx_bt_walk;

/* One frame of the unwinder's walk. It stops at the first frame whose
 * stack address is not above the last one inside the task's stack: the
 * tables of a frame that has none (the entry of a task, a C library
 * built without them) say nothing true about its caller. */
static _Unwind_Reason_Code dx_bt_step(struct _Unwind_Context *ctx, void *arg) {
	dx_bt_walk *w = arg;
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
static __attribute__((noinline)) int dx_bt_capture(void **pcs, int max) {
	int n = 0;
#if defined(DX_OS_BACKTRACE)
	n = dx_os_backtrace(pcs, max);
#elif defined(DX_BT_FP)
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) return 0;
	uintptr_t *fp = (uintptr_t *)DX_FP_RECORD(__builtin_frame_address(0));
	uintptr_t lo = (uintptr_t)fp;
	uintptr_t hi = (uintptr_t)t->stack + t->stack_size;
	if (lo < (uintptr_t)t->stack || lo >= hi) return 0;
	while (n < max) {
		uintptr_t a = (uintptr_t)fp;
		if (a < lo || a > hi - 2 * sizeof(uintptr_t) || (a & (sizeof(uintptr_t) - 1)) != 0) break;
		uintptr_t next = fp[0], pc = dx_ret_addr(fp[1]);
		if (pc == 0) break;
		pcs[n++] = (void *)pc;
		if (DX_FP_RECORD(next) <= a) break;
		fp = (uintptr_t *)DX_FP_RECORD(next);
	}
#elif defined(DX_BT_UNWIND)
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	if (t == NULL) return 0;
	uintptr_t here = (uintptr_t)__builtin_frame_address(0);
	dx_bt_walk walk = { pcs, 0, max, (uintptr_t)t->stack, (uintptr_t)t->stack + t->stack_size };
	if (here < walk.lo || here >= walk.hi) return 0;
	_Unwind_Backtrace(dx_bt_step, &walk);
	n = walk.n;
#else
	(void)pcs;
	(void)max;
#endif
	return n;
}

/* Appends to a bounded buffer; what does not fit is dropped. */
typedef struct dx_bt_buf {
	char *p;
	size_t len, cap;
} dx_bt_buf;

static void dx_bt_put(dx_bt_buf *b, const char *s, size_t n) {
	if (n > b->cap - b->len) n = b->cap - b->len;
	memcpy(b->p + b->len, s, n);
	b->len += n;
}

static void dx_bt_puts(dx_bt_buf *b, const char *s) { dx_bt_put(b, s, strlen(s)); }

static bool dx_bt_prefix(const char **s, const char *prefix) {
	size_t n = strlen(prefix);
	if (strncmp(*s, prefix, n) != 0) return false;
	*s += n;
	return true;
}

static bool dx_bt_upper(char c) { return c >= 'A' && c <= 'Z'; }

/* Turns the C name of a generated function back into the source form,
 * package.function or package.Type.method. The C names are what the
 * generator's mangling made of them (externalName and instance in
 * gen.go), which does not keep every boundary, so this is a reading of
 * them: a type is taken to start with a capital, and a name that reads
 * two ways is given the likelier. Returns false for what is not a
 * function of the program: the runtime, the helpers, the handlers. */
static bool dx_bt_demangle(const char *sym, dx_bt_buf *b) {
	/* A compiler that makes a copy or a piece of a function names it
	 * after the function and a suffix: f.cold or f.cold.1 for the
	 * unlikely part moved out of line (clang on macOS does for the
	 * path that panics), f.part.0 for what GCC's partial inlining
	 * leaves, f.isra.0 and f.constprop.0 for its specialised copies,
	 * f.llvm.N for LLVM's. A name of the generator's has no dot, so
	 * all of it is still f. */
	char whole[512];
	const char *dot = strchr(sym, '.');
	if (dot != NULL && (size_t)(dot - sym) < sizeof whole) {
		memcpy(whole, sym, (size_t)(dot - sym));
		whole[dot - sym] = '\0';
		sym = whole;
	}
	/* A drop method compiled to run where its value is, for the cycle
	 * collector's first phase (gen.go, inPlaceDrop): it is the drop. */
	const char *inplace = strstr(sym, "_inplace");
	if (inplace != NULL && inplace[8] == '\0' && (size_t)(inplace - sym) < sizeof whole) {
		memmove(whole, sym, (size_t)(inplace - sym));
		whole[inplace - sym] = '\0';
		sym = whole;
	}
	/* The body of a function whose frame was split, below the wrapper
	 * that checks the stack for it (internal/framesplit, #2358): it is
	 * the function. */
	const char *body = strstr(sym, "__dxbody");
	if (body != NULL && body[8] == '\0' && (size_t)(body - sym) < sizeof whole) {
		memmove(whole, sym, (size_t)(body - sym));
		whole[body - sym] = '\0';
		sym = whole;
	}
	dx_bt_prefix(&sym, "ll_"); /* the LLVM backend's definitions */
	if (strcmp(sym, "dxf_panic") == 0) return false; /* says nothing the message has not */
	if (dx_bt_prefix(&sym, "dxc_fn")) {
		dx_bt_puts(b, "<closure>");
		return true;
	}
	if (strncmp(sym, "dxc_c", 5) == 0 && sym[5] >= '0' && sym[5] <= '9') {
		/* The LLVM backend's C entry of a closure, dxc_c<n>, into which
		 * the link folds its IR body, dxc_fnll<n> (#2187). */
		dx_bt_puts(b, "<closure>");
		return true;
	}
	if (dx_bt_prefix(&sym, "dxc_thunk")) {
		dx_bt_puts(b, "<spawn>");
		return true;
	}
	if (dx_bt_prefix(&sym, "dxe_init_")) {
		dx_bt_puts(b, sym);
		dx_bt_puts(b, ".<init>");
		return true;
	}
	if (dx_bt_prefix(&sym, "dxe_")) {
		/* dxe_<package>_f_<name> or dxe_<package>_<Type>_m_<name>:
		 * whichever marker comes first. */
		const char *f = strstr(sym, "_f_"), *m = strstr(sym, "_m_");
		if (f != NULL && (m == NULL || f < m)) {
			dx_bt_put(b, sym, (size_t)(f - sym));
			dx_bt_puts(b, ".");
			dx_bt_puts(b, f + 3);
			return true;
		}
		if (m != NULL) {
			/* The type is the last component with a capital, else the
			 * last one. */
			size_t n = (size_t)(m - sym), cut = 0;
			for (size_t i = 1; i < n; i++)
				if (sym[i - 1] == '_' && dx_bt_upper(sym[i])) cut = i;
			if (cut == 0)
				for (size_t i = 1; i < n; i++)
					if (sym[i - 1] == '_') cut = i;
			if (cut > 0) {
				dx_bt_put(b, sym, cut - 1);
				dx_bt_puts(b, ".");
			}
			dx_bt_put(b, sym + cut, n - cut);
			dx_bt_puts(b, ".");
			dx_bt_puts(b, m + 3);
			return true;
		}
		dx_bt_puts(b, sym);
		return true;
	}
	if (dx_bt_prefix(&sym, "dxf_")) {
		/* dxf_[<package>_][<Type>_]<name>[__<type arguments>]: an
		 * instance of a generic function, or any function of a program
		 * built as one unit. Without a type the package cannot be told
		 * from the name, and the underscores stay. */
		const char *args = strstr(sym, "__");
		size_t n = args != NULL ? (size_t)(args - sym) : strlen(sym);
		size_t type = n, name = n;
		for (size_t i = 0; i < n; i++) {
			if (i > 0 && sym[i - 1] != '_') continue;
			if (type == n) {
				if (dx_bt_upper(sym[i])) type = i;
			} else if (name == n) {
				name = i;
			}
		}
		if (type != n && name != n) {
			if (type > 0) {
				dx_bt_put(b, sym, type - 1);
				dx_bt_puts(b, ".");
			}
			dx_bt_put(b, sym + type, name - 1 - type);
			dx_bt_puts(b, ".");
			dx_bt_put(b, sym + name, n - name);
		} else {
			dx_bt_put(b, sym, n);
		}
		if (args != NULL && args[2] != '\0') {
			dx_bt_puts(b, "[");
			dx_bt_puts(b, args + 2);
			dx_bt_puts(b, "]");
		}
		return true;
	}
	return false;
}

#if defined(__linux__) && defined(__ELF__)
#include <elf.h>
#include <link.h>
#include <sys/auxv.h>
#define DX_BT_ELF 1
/* The executable's own class: ELF64, or ELF32 on a 32-bit target
 * (ElfW is link.h's). */
#if UINTPTR_MAX == UINT64_MAX
#define DX_ELFCLASS ELFCLASS64
#else
#define DX_ELFCLASS ELFCLASS32
#endif

/* The executable, mapped read-only, and the sections a trace needs. */
typedef struct dx_bt_image {
	const uint8_t *map;
	size_t size;
	uintptr_t base; /* load address: 0 unless position-independent */
	const ElfW(Sym) *syms;
	size_t nsyms;
	const char *str;
	size_t strsz;
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} dx_bt_image;

static int dx_bt_base(struct dl_phdr_info *info, size_t size, void *data) {
	(void)size;
	*(uintptr_t *)data = (uintptr_t)info->dlpi_addr;
	return 1; /* the first object is the executable */
}

/* Opens the executable. /proc/self/exe is it, except when the dynamic
 * linker was run as a command (ld-linux.so.2 PROGRAM): then it is the
 * linker, and AT_EXECFN, which glibc's linker points at the program,
 * names another file, which is opened instead. AT_EXECFN alone would
 * not do: it is the path as given to execve, often relative, and the
 * program may have changed directory since. /proc/self/maps would
 * name the file in every case, but qemu's user-mode emulator (8.2,
 * Ubuntu 24.04's) often crashes building that file while other threads
 * of the program map or unmap memory. */
static int dx_bt_open_self(void) {
	int fd = open("/proc/self/exe", O_RDONLY | O_CLOEXEC);
	const char *execfn = (const char *)getauxval(AT_EXECFN);
	struct stat self, named;
	if (fd >= 0 && execfn != NULL && fstat(fd, &self) == 0 && stat(execfn, &named) == 0 &&
	    (self.st_dev != named.st_dev || self.st_ino != named.st_ino)) {
		int prog = open(execfn, O_RDONLY | O_CLOEXEC);
		if (prog >= 0) {
			close(fd);
			fd = prog;
		}
	}
	return fd;
}

static bool dx_bt_open(dx_bt_image *im) {
	memset(im, 0, sizeof *im);
	int fd = dx_bt_open_self();
	if (fd < 0) return false;
	struct stat st;
	if (fstat(fd, &st) != 0 || st.st_size < (off_t)sizeof(ElfW(Ehdr))) {
		close(fd);
		return false;
	}
	void *m = mmap(NULL, (size_t)st.st_size, PROT_READ, MAP_PRIVATE, fd, 0);
	close(fd);
	if (m == MAP_FAILED) return false;
	im->map = m;
	im->size = (size_t)st.st_size;
	const ElfW(Ehdr) *eh = m;
	if (memcmp(eh->e_ident, ELFMAG, SELFMAG) != 0 || eh->e_ident[EI_CLASS] != DX_ELFCLASS ||
	    eh->e_shentsize != sizeof(ElfW(Shdr)) || eh->e_shoff > im->size ||
	    (size_t)eh->e_shnum > (im->size - eh->e_shoff) / sizeof(ElfW(Shdr)) || eh->e_shstrndx >= eh->e_shnum)
		return false;
	const ElfW(Shdr) *sh = (const ElfW(Shdr) *)(im->map + eh->e_shoff);
	const ElfW(Shdr) *names = &sh[eh->e_shstrndx];
	if (names->sh_offset > im->size || names->sh_size > im->size - names->sh_offset) return false;
	for (size_t i = 0; i < eh->e_shnum; i++) {
		const ElfW(Shdr) *s = &sh[i];
		if (s->sh_type == SHT_NOBITS || s->sh_offset > im->size || s->sh_size > im->size - s->sh_offset) continue;
		if (s->sh_name >= names->sh_size) continue;
		const char *name = (const char *)im->map + names->sh_offset + s->sh_name;
		size_t room = names->sh_size - s->sh_name;
		const uint8_t *data = im->map + s->sh_offset;
		if (s->sh_type == SHT_SYMTAB && s->sh_link < eh->e_shnum) {
			const ElfW(Shdr) *str = &sh[s->sh_link];
			if (str->sh_offset > im->size || str->sh_size > im->size - str->sh_offset) continue;
			im->syms = (const ElfW(Sym) *)data;
			im->nsyms = s->sh_size / sizeof(ElfW(Sym));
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
	dl_iterate_phdr(dx_bt_base, &im->base);
	return true;
}

static void dx_bt_close(dx_bt_image *im) {
	if (im->map != NULL) munmap((void *)im->map, im->size);
	im->map = NULL;
}

/* The name of the function whose code holds the address addr of the
 * file, NULL when there is none. */
static const char *dx_bt_symbol(const dx_bt_image *im, uintptr_t addr) {
	/* The string table must end with a NUL for its names to. */
	if (im->strsz == 0 || im->str[im->strsz - 1] != '\0') return NULL;
	/* A debug build gives each function a weak alias that is its name
	 * in the source, for the debugger; the name to demangle is the
	 * function's own, wherever the alias sits in the table. */
	const char *weak = NULL;
	for (size_t i = 0; i < im->nsyms; i++) {
		const ElfW(Sym) *s = &im->syms[i];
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
 * (DX_OS_BT_LINES, deox_os.h). */
#if defined(DX_BT_ELF) || defined(DX_OS_BT_LINES)
/* A cursor over DWARF data. A read past the end sets bad and returns
 * zero; every loop over the data stops on bad. */
typedef struct dx_dw {
	const uint8_t *p, *end;
	bool bad;
} dx_dw;

static uint64_t dx_dw_u(dx_dw *d, int n) {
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

static uint64_t dx_dw_uleb(dx_dw *d) {
	uint64_t v = 0;
	for (int shift = 0;; shift += 7) {
		uint8_t b = (uint8_t)dx_dw_u(d, 1);
		if (shift < 64) v |= (uint64_t)(b & 0x7f) << shift;
		if (!(b & 0x80) || d->bad) return v;
	}
}

static int64_t dx_dw_sleb(dx_dw *d) {
	uint64_t v = 0;
	int shift = 0;
	for (;;) {
		uint8_t b = (uint8_t)dx_dw_u(d, 1);
		if (shift < 64) v |= (uint64_t)(b & 0x7f) << shift;
		shift += 7;
		if (!(b & 0x80) || d->bad) {
			if (shift < 64 && (b & 0x40)) v |= ~(uint64_t)0 << shift;
			return (int64_t)v;
		}
	}
}

/* A NUL-terminated string inside the data, NULL when it runs off the end. */
static const char *dx_dw_str(dx_dw *d) {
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

static const char *dx_dw_strp(const uint8_t *sec, size_t size, uint64_t off) {
	if (sec == NULL || off >= size || memchr(sec + off, 0, size - off) == NULL) return NULL;
	return (const char *)sec + off;
}

/* The header of one unit's line program: where its tables are. */
typedef struct dx_dw_unit {
	const dx_bt_image *im;
	int version;
	const uint8_t *dirs, *files, *end; /* the directory and file tables */
} dx_dw_unit;

/* Reads one entry of a version 5 directory or file table, described by
 * nfmt (content type, form) pairs at fmt, keeping its path and its
 * directory index. */
static void dx_dw_entry(const dx_dw_unit *u, dx_dw *d, const uint8_t *fmt, int nfmt, const char **path, uint64_t *dir) {
	dx_dw f = { fmt, u->end, false };
	for (int i = 0; i < nfmt && !d->bad; i++) {
		uint64_t type = dx_dw_uleb(&f), form = dx_dw_uleb(&f);
		const char *s = NULL;
		uint64_t v = 0;
		switch (form) {
		case 0x08: /* string */
			s = dx_dw_str(d);
			break;
		case 0x1f: /* line_strp */
			s = dx_dw_strp(u->im->line_str, u->im->line_strsz, dx_dw_u(d, 4));
			break;
		case 0x0e: /* strp */
			s = dx_dw_strp(u->im->debug_str, u->im->debug_strsz, dx_dw_u(d, 4));
			break;
		case 0x0f: /* udata */
			v = dx_dw_uleb(d);
			break;
		case 0x0b: /* data1 */
			v = dx_dw_u(d, 1);
			break;
		case 0x05: /* data2 */
			v = dx_dw_u(d, 2);
			break;
		case 0x06: /* data4 */
			v = dx_dw_u(d, 4);
			break;
		case 0x07: /* data8 */
			v = dx_dw_u(d, 8);
			break;
		case 0x1e: /* data16: an MD5 */
			dx_dw_u(d, 8);
			dx_dw_u(d, 8);
			break;
		case 0x09: { /* block */
			uint64_t n = dx_dw_uleb(d);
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
static bool dx_dw_lookup(const dx_dw_unit *u, const uint8_t *table, uint64_t index, const char **path, uint64_t *dir) {
	dx_dw d = { table, u->end, false };
	*path = NULL;
	*dir = 0;
	if (u->version >= 5) {
		int nfmt = (int)dx_dw_u(&d, 1);
		const uint8_t *fmt = d.p;
		for (int i = 0; i < 2 * nfmt; i++) dx_dw_uleb(&d);
		uint64_t count = dx_dw_uleb(&d);
		if (index >= count) return false;
		for (uint64_t i = 0; i <= index && !d.bad; i++) dx_dw_entry(u, &d, fmt, nfmt, path, dir);
		return !d.bad && *path != NULL;
	}
	/* Versions 2 to 4: lists of strings ended by an empty one, numbered
	 * from 1; a file carries its directory, time and length. */
	for (uint64_t i = 1;; i++) {
		const char *s = dx_dw_str(&d);
		if (s == NULL || *s == '\0') return false;
		uint64_t dv = 0;
		if (table == u->files) {
			dv = dx_dw_uleb(&d);
			dx_dw_uleb(&d);
			dx_dw_uleb(&d);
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
static void dx_dw_file(const dx_dw_unit *u, uint64_t index, char *out, size_t cap) {
	const char *name, *dir = NULL, *sub;
	uint64_t di, unused;
	out[0] = '\0';
	if (!dx_dw_lookup(u, u->files, index, &name, &di)) return;
	if (name[0] != '/' && (u->version >= 5 || di != 0) && dx_dw_lookup(u, u->dirs, di, &sub, &unused)) dir = sub;
	if (dir != NULL) snprintf(out, cap, "%s/%s", dir, name);
	else snprintf(out, cap, "%s", name);
}

/* What a trace knows of one frame. */
typedef struct dx_bt_frame {
	uintptr_t addr; /* in the file, inside the call instruction */
	int line;       /* 0: unknown */
	char file[256];
} dx_bt_frame;

/* Runs every line program of the executable once, giving each frame the
 * row that covers its address. */
/* With sorted set the frames are in address order (the profiler's, by
 * the thousand), and a row looks only at those it covers. */
static void dx_bt_lines(const dx_bt_image *im, dx_bt_frame *fr, int n, bool sorted) {
	dx_dw all = { im->line, im->line + im->linesz, false };
	while (all.p < all.end && !all.bad) {
		uint64_t len = dx_dw_u(&all, 4);
		/* 64-bit DWARF is not read. */
		if (all.bad || len == 0xffffffffu || len > (uint64_t)(all.end - all.p)) return;
		dx_dw d = { all.p, all.p + len, false };
		all.p += len;
		dx_dw_unit u = { im, (int)dx_dw_u(&d, 2), NULL, NULL, d.end };
		if (u.version < 2 || u.version > 5) continue;
		if (u.version >= 5) {
			dx_dw_u(&d, 1); /* address size */
			dx_dw_u(&d, 1); /* segment selector size */
		}
		uint64_t hlen = dx_dw_u(&d, 4);
		if (d.bad || hlen > (uint64_t)(d.end - d.p)) continue;
		const uint8_t *prog = d.p + hlen;
		uint64_t min_inst = dx_dw_u(&d, 1);
		uint64_t max_ops = u.version >= 4 ? dx_dw_u(&d, 1) : 1;
		dx_dw_u(&d, 1); /* default is_stmt */
		int line_base = (int8_t)dx_dw_u(&d, 1);
		uint64_t line_range = dx_dw_u(&d, 1);
		uint64_t opcode_base = dx_dw_u(&d, 1);
		const uint8_t *oplens = d.p;
		if (d.bad || line_range == 0 || opcode_base == 0 || max_ops != 1 || opcode_base - 1 > (uint64_t)(d.end - d.p)) continue;
		d.p += opcode_base - 1;
		u.dirs = d.p;
		if (u.version >= 5) {
			/* Skip the directory table to find the file table. */
			int nfmt = (int)dx_dw_u(&d, 1);
			const uint8_t *fmt = d.p;
			for (int i = 0; i < 2 * nfmt; i++) dx_dw_uleb(&d);
			uint64_t count = dx_dw_uleb(&d);
			for (uint64_t i = 0; i < count && !d.bad; i++) {
				const char *s;
				uint64_t v;
				dx_dw_entry(&u, &d, fmt, nfmt, &s, &v);
			}
		} else {
			for (;;) {
				const char *s = dx_dw_str(&d);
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
			uint64_t op = dx_dw_u(&d, 1);
			if (op >= opcode_base) {
				uint64_t adj = op - opcode_base;
				addr += min_inst * (adj / line_range);
				line += line_base + (int64_t)(adj % line_range);
				row = true;
			} else if (op == 0) {
				uint64_t size = dx_dw_uleb(&d);
				if (d.bad || size == 0 || size > (uint64_t)(d.end - d.p)) break;
				const uint8_t *next = d.p + size;
				uint64_t sub = dx_dw_u(&d, 1);
				if (sub == 1) row = end_seq = true;
				else if (sub == 2) addr = dx_dw_u(&d, size - 1 == 4 ? 4 : 8);
				d.p = next;
			} else {
				switch (op) {
				case 1: /* copy */
					row = true;
					break;
				case 2: /* advance_pc */
					addr += min_inst * dx_dw_uleb(&d);
					break;
				case 3: /* advance_line */
					line += dx_dw_sleb(&d);
					break;
				case 4: /* set_file */
					file = dx_dw_uleb(&d);
					break;
				case 8: /* const_add_pc */
					addr += min_inst * ((255 - opcode_base) / line_range);
					break;
				case 9: /* fixed_advance_pc */
					addr += dx_dw_u(&d, 2);
					break;
				default:
					for (uint8_t i = 0; i < oplens[op - 1]; i++) dx_dw_uleb(&d);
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
					dx_dw_file(&u, prev_file, fr[i].file, sizeof fr[i].file);
				}
			}
			prev_addr = addr, prev_file = file, prev_line = line, have_prev = !end_seq;
			if (end_seq) addr = 0, file = 1, line = 1;
		}
	}
}
#endif
#if !defined(DX_BT_ELF) && !defined(DX_OS_DLADDR)
#include <dlfcn.h>
#endif

/* Whether sym, a frame's function, is the C entry of prev, the frame
 * below it, under the LLVM backend: one function to the reader, so one
 * frame. A function called from C (main, the entry of a task) has an
 * entry that only calls the definition, ll_ and the same name; a
 * closure's entry is dxc_c<n> and its body dxc_fnll<n>, of the same
 * number, which the link may fold into the entry (#2187), and then only
 * the entry is a frame. A closure that calls itself again is a body
 * above that entry, and stays (#2230, as the task dump since #2192). */
static bool dx_bt_entry_of(const char *prev, const char *sym) {
	if (sym == NULL || prev == NULL) return false;
	if (strncmp(prev, "ll_", 3) == 0 && strcmp(prev + 3, sym) == 0) return true;
	/* A split function's wrapper above its body, X above X__dxbody
	 * (#2358): one frame, the body's, whose line is the call's. */
	size_t sl = strlen(sym);
	if (strncmp(prev, sym, sl) == 0 && strncmp(prev + sl, "__dxbody", 8) == 0 && (prev[sl + 8] == '\0' || prev[sl + 8] == '.')) return true;
	if (strncmp(prev, "dxc_fnll", 8) != 0 || strncmp(sym, "dxc_c", 5) != 0) return false;
	const char *a = prev + 8, *b = sym + 5;
	while (*a >= '0' && *a <= '9' && *a == *b) a++, b++;
	/* The same number, at least a digit, each name ending there or at
	 * a compiler's suffix (dx_bt_demangle). */
	return a != prev + 8 && (*a == '\0' || *a == '.') && (*b == '\0' || *b == '.');
}

/* A run of the same frame, a recursion that overflowed the stack, is
 * written once and counted: the frame just written at [mark, b->len)
 * is taken back when it is the one before it, and the count is written
 * when the run ends (dx_bt_fold_end). */
typedef struct {
	size_t at, len; /* the last frame written */
	int more;       /* how many more of it were taken back */
} dx_bt_fold;

static void dx_bt_fold_end(dx_bt_buf *b, dx_bt_fold *f) {
	if (f->more == 0) return;
	char num[64];
	snprintf(num, sizeof num, "  ... the frame above %d more time%s\n", f->more, f->more == 1 ? "" : "s");
	dx_bt_puts(b, num);
	f->more = 0;
	f->len = 0;
}

static void dx_bt_folded(dx_bt_buf *b, dx_bt_fold *f, size_t mark) {
	size_t len = b->len - mark;
	/* The builtin assert is where its panic is raised, not where the
	 * assertion is: its caller is the first frame to read. */
	static const char builtin[] = "  at assert\n";
	if (mark == 0 && len == sizeof builtin - 1 && memcmp(b->p, builtin, len) == 0) {
		b->len = 0;
		return;
	}
	if (f->len == len && f->more >= 0 && memcmp(b->p + f->at, b->p + mark, len) == 0) {
		b->len = mark;
		f->more++;
		return;
	}
	if (f->more > 0) {
		/* The new frame moves down past the count. */
		char line[512];
		if (len > sizeof line) len = sizeof line;
		memcpy(line, b->p + mark, len);
		b->len = mark;
		dx_bt_fold_end(b, f);
		mark = b->len;
		dx_bt_put(b, line, len);
	}
	f->at = mark;
	f->len = b->len - mark;
}

/* Set by the deadlock check (dx_dl_check) before it panics: the stack
 * then is the timer thread's, which says nothing of the program; the
 * task dump printed before the panic is what does. */
static _Atomic int dx_bt_none;

static void dx_backtrace(void) {
	if (atomic_load(&dx_bt_none)) return;
	const char *env = getenv("DEOX_BACKTRACE");
	if (env != NULL && strcmp(env, "0") == 0) return;
	void *pcs[DX_BT_MAX];
	int n = dx_bt_capture(pcs, DX_BT_MAX);
	if (n == 0) return;
	/* One buffer and one write, so two tasks panicking together do not
	 * interleave; it is static because the panicking stack may be nearly
	 * full. A panic while another is printing goes without a trace. */
	static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
	static char text[16384];
	if (pthread_mutex_trylock(&mu) != 0) return;
	dx_bt_buf b = { text, 0, sizeof text };
	dx_bt_fold fold = { 0, 0, 0 };
#if defined(DX_BT_ELF)
	static dx_bt_frame fr[DX_BT_MAX];
	static dx_bt_image im;
	if (dx_bt_open(&im)) {
		for (int i = 0; i < n; i++) {
			/* A return address is the instruction after the call: one
			 * byte back is inside the call, on its line. */
			fr[i].addr = (uintptr_t)pcs[i] - im.base - 1;
			fr[i].line = 0;
			fr[i].file[0] = '\0';
		}
		if (im.line != NULL) dx_bt_lines(&im, fr, n, false);
		const char *prev = NULL;
		for (int i = 0; i < n; i++) {
			const char *sym = dx_bt_symbol(&im, fr[i].addr);
			/* An IR function's C entry above its definition: one frame
			 * (dx_bt_entry_of). */
			bool entry = dx_bt_entry_of(prev, sym);
			prev = sym;
			if (entry) continue;
			size_t mark = b.len;
			dx_bt_puts(&b, "  at ");
			if (sym == NULL || !dx_bt_demangle(sym, &b)) {
				b.len = mark;
				continue;
			}
			/* Only source lines: a builtin's place in the generated C is
			 * of no use to the reader of a trace. */
			size_t flen = strlen(fr[i].file);
			if (fr[i].line > 0 && flen > 3 && strcmp(fr[i].file + flen - 3, ".dx") == 0) {
				char num[24];
				snprintf(num, sizeof num, ":%d)", fr[i].line);
				dx_bt_puts(&b, " (");
				dx_bt_puts(&b, fr[i].file);
				dx_bt_puts(&b, num);
			}
			dx_bt_puts(&b, "\n");
			dx_bt_folded(&b, &fold, mark);
		}
	}
	dx_bt_close(&im);
#else
	/* Elsewhere the dynamic linker names what it can: exported functions,
	 * and on macOS the static ones of an unstripped executable. */
#if defined(DX_OS_BT_LINES)
	/* And the line table gives files and lines where the system's half
	 * can read it. */
	static dx_bt_frame fr[DX_BT_MAX];
	dx_bt_image im;
	uintptr_t bias = 0;
	bool lines = dx_os_bt_image(&im, &bias) && im.line != NULL;
	for (int i = 0; i < n; i++) {
		fr[i].addr = (uintptr_t)pcs[i] - bias - 1;
		fr[i].line = 0;
		fr[i].file[0] = '\0';
	}
	if (lines) dx_bt_lines(&im, fr, n, false);
#endif
	const char *prev = NULL;
	for (int i = 0; i < n; i++) {
		Dl_info info;
		size_t mark = b.len;
		const char *sym = dladdr((char *)pcs[i] - 1, &info) != 0 ? info.dli_sname : NULL;
		/* An IR function's C entry, as in the ELF loop above: one frame. */
		bool entry = dx_bt_entry_of(prev, sym);
		prev = sym;
		if (entry) continue;
		dx_bt_puts(&b, "  at ");
		if (sym == NULL || !dx_bt_demangle(sym, &b)) {
			b.len = mark;
			continue;
		}
#if defined(DX_OS_BT_LINES)
		size_t flen = strlen(fr[i].file);
		if (fr[i].line > 0 && flen > 3 && strcmp(fr[i].file + flen - 3, ".dx") == 0) {
			char num[24];
			snprintf(num, sizeof num, ":%d)", fr[i].line);
			dx_bt_puts(&b, " (");
			dx_bt_puts(&b, fr[i].file);
			dx_bt_puts(&b, num);
		}
#endif
		dx_bt_puts(&b, "\n");
		dx_bt_folded(&b, &fold, mark);
	}
#endif
	dx_bt_fold_end(&b, &fold);
	if (b.len > 0 && n == DX_BT_MAX) dx_bt_puts(&b, "  ...\n"); /* the innermost frames only */
	if (b.len > 0) dx_write_raw(2, b.p, b.len);
	pthread_mutex_unlock(&mu);
}

/* ------------------------------------------------------------------ */
/* Channels                                                            */

/* A waiter is a parked task's place in a channel queue. For a select,
 * several waiters share one dx_sel; the first channel to fire claims it
 * with a compare-and-swap, and the others find it taken. */
typedef struct dx_sel {
	int fired; /* 0 open, 1 claimed */
	int index;
} dx_sel;

struct dx_waiter {
	dx_task *task;
	void *elem;
	dx_sel *sel;
	int index;
	bool ok; /* set by the waker: a value arrived (false: closed) */
	dx_waiter *next;
	/* The queue is linked both ways, so that a select withdraws a waiter
	 * without walking to it: a scope's stop channel has a waiter for
	 * every task of the scope that is parked. queued says the waiter is
	 * in a queue. */
	dx_waiter *prev;
	bool queued;
};

static void dx_wq_push(dx_waiter **head, dx_waiter **tail, dx_waiter *w) {
	w->next = NULL;
	w->prev = *tail;
	w->queued = true;
	if (*tail) (*tail)->next = w; else *head = w;
	*tail = w;
}

/* dx_wq_remove takes w out of the queue it is in, if it is in one, in
 * constant time. */
static void dx_wq_remove(dx_waiter **head, dx_waiter **tail, dx_waiter *w) {
	if (!w->queued) return;
	if (w->prev) w->prev->next = w->next; else *head = w->next;
	if (w->next) w->next->prev = w->prev; else *tail = w->prev;
	w->next = w->prev = NULL;
	w->queued = false;
}

/* dx_wq_claim pops the first waiter whose select (if any) has not fired. */
static dx_waiter *dx_wq_claim(dx_waiter **head, dx_waiter **tail) {
	for (dx_waiter *w = *head; w; w = w->next) {
		if (w->sel) {
			int expected = 0;
			if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE))
				continue;
			w->sel->index = w->index;
		}
		dx_wq_remove(head, tail, w);
		return w;
	}
	return NULL;
}

dx_chan *dx_chan_new(dx_size elem_size, dx_size cap, void (*drop_elem)(void *)) {
	dx_chan *c = calloc(1, sizeof *c);
	if (c == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&c->hdr);
	if (cap > 0) {
		/* A byte at least: a channel of a zero-sized value (a [0]T,
		 * #2492) has cap slots of 0 bytes, and malloc(0) may return
		 * NULL. */
		c->buf = malloc(elem_size * cap > 0 ? elem_size * cap : 1);
		if (c->buf == NULL) dx_panic_cstr("out of memory");
	}
	c->elem = elem_size;
	c->cap = cap;
	c->drop_elem = drop_elem;
	pthread_mutex_init(&c->mu, NULL);
	return c;
}

static void dx_chan_put(dx_chan *c, const void *elem) {
	dx_size tail = (c->head + c->len) % c->cap;
	memcpy(c->buf + tail * c->elem, elem, c->elem);
	c->len++;
}

/* Marks c as carrying secrets: each slot is wiped once its value is
 * taken, and the buffer when the channel is freed (docs/secrets.md). */
dx_chan *dx_chan_wiping(dx_chan *c) {
	c->wipe = true;
	return c;
}

static void dx_chan_take(dx_chan *c, void *out) {
	memcpy(out, c->buf + c->head * c->elem, c->elem);
	if (c->wipe) dx_rt_wipe(c->buf + c->head * c->elem, c->elem);
	c->head = (c->head + 1) % c->cap;
	c->len--;
}

/* With c locked: try to complete a send without waiting. */
static bool dx_send_now(dx_chan *c, const void *elem) {
	if (c->closed) {
		pthread_mutex_unlock(&c->mu);
		dx_panic_cstr("send on closed channel");
	}
	dx_waiter *r = dx_wq_claim(&c->recvq, &c->recvq_tail);
	if (r) {
		memcpy(r->elem, elem, c->elem);
		r->ok = true;
		dx_ready(r->task);
		return true;
	}
	if (c->cap > 0 && c->len < c->cap) {
		dx_chan_put(c, elem);
		return true;
	}
	return false;
}

/* With c locked: try to complete a receive without waiting. Returns 1
 * with a value, -1 when closed and drained, 0 when it would wait. */
static int dx_recv_now(dx_chan *c, void *out) {
	if (c->len > 0) {
		dx_chan_take(c, out);
		/* Make room for a parked sender. */
		dx_waiter *s = dx_wq_claim(&c->sendq, &c->sendq_tail);
		if (s) {
			dx_chan_put(c, s->elem);
			s->ok = true;
			dx_ready(s->task);
		}
		return 1;
	}
	dx_waiter *s = dx_wq_claim(&c->sendq, &c->sendq_tail);
	if (s) {
		memcpy(out, s->elem, c->elem);
		s->ok = true;
		dx_ready(s->task);
		return 1;
	}
	if (c->closed) return -1;
	return 0;
}

static int dx_select_in(dx_sel_case *cases, int n, bool has_default, dx_chan *stop);

void dx_chan_send(dx_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	if (dx_send_now(c, elem)) {
		pthread_mutex_unlock(&c->mu);
		return;
	}
	dx_task *t = dx_current();
	if (t->stop != NULL && t->stop != c) {
		/* In a task scope: the send waits on the scope's stop too, and
		 * when that comes first drops its value and returns. */
		pthread_mutex_unlock(&c->mu);
		dx_sel_case sc = { c, 1, (void *)elem, false };
		if (dx_select_in(&sc, 1, false, t->stop) == 1 && c->drop_elem) c->drop_elem((void *)elem);
		return;
	}
	pthread_mutex_t *mu = &c->mu;
	dx_callback_no_wait(t, &mu, 1);
	dx_waiter w = { t, (void *)elem, NULL, 0, false, NULL };
	dx_wq_push(&c->sendq, &c->sendq_tail, &w);
	dx_park(DX_WAIT_CHAN_SEND, c, &mu, 1);
	if (!w.ok) dx_panic_cstr("send on closed channel");
}

bool dx_chan_recv(dx_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	int r = dx_recv_now(c, out);
	if (r != 0) {
		pthread_mutex_unlock(&c->mu);
		return r > 0;
	}
	dx_task *t = dx_current();
	if (t->stop != NULL && t->stop != c) {
		/* In a task scope: the stop yields None, as a closed channel. */
		pthread_mutex_unlock(&c->mu);
		dx_sel_case sc = { c, 0, out, false };
		return dx_select_in(&sc, 1, false, t->stop) == 0 && sc.ok;
	}
	pthread_mutex_t *mu = &c->mu;
	dx_callback_no_wait(t, &mu, 1);
	dx_waiter w = { t, out, NULL, 0, false, NULL };
	dx_wq_push(&c->recvq, &c->recvq_tail, &w);
	dx_park(DX_WAIT_CHAN_RECV, c, &mu, 1);
	return w.ok;
}

bool dx_chan_try_send(dx_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	bool ok = dx_send_now(c, elem);
	pthread_mutex_unlock(&c->mu);
	return ok;
}

int dx_chan_try_recv(dx_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	int r = dx_recv_now(c, out);
	pthread_mutex_unlock(&c->mu);
	return r;
}

void dx_chan_close(dx_chan *c) {
	pthread_mutex_lock(&c->mu);
	c->closed = true;
	dx_waiter *w;
	while ((w = dx_wq_claim(&c->recvq, &c->recvq_tail)) != NULL) {
		w->ok = false;
		dx_ready(w->task);
	}
	while ((w = dx_wq_claim(&c->sendq, &c->sendq_tail)) != NULL) {
		w->ok = false;
		dx_ready(w->task);
	}
	pthread_mutex_unlock(&c->mu);
}

void dx_chan_drop(dx_chan *c) {
	if (!dx_dec(&c->hdr)) return;
	if (c->drop_elem != NULL) {
		while (c->len > 0) {
			char tmp[256];
			void *p = c->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(c->elem);
			dx_chan_take(c, p);
			c->drop_elem(p);
			if (p != (void *)tmp) free(p);
		}
	}
	pthread_mutex_destroy(&c->mu);
	if (c->wipe && c->buf != NULL) dx_rt_wipe(c->buf, c->elem * c->cap);
	free(c->buf);
	free(c);
}

/* ------------------------------------------------------------------ */
/* select                                                              */

static int dx_cmp_chan(const void *a, const void *b) {
	dx_chan *x = *(dx_chan *const *)a, *y = *(dx_chan *const *)b;
	return x < y ? -1 : x > y ? 1 : 0;
}

#ifdef DX_SIM
static uint32_t dx_rand(void) {
	/* select's stream of the seed (dx_init). */
	return (uint32_t)(dx_rt_splitmix(&dx_sim.choice) >> 32);
}
#else
static uint32_t dx_rand(void) {
	/* xorshift; seeded by dx_init when DEOX_SEED is set. */
	uint32_t x = __atomic_load_n(&dx_rand_state, __ATOMIC_RELAXED);
	x ^= x << 13;
	x ^= x >> 17;
	x ^= x << 5;
	__atomic_store_n(&dx_rand_state, x, __ATOMIC_RELAXED);
	return x;
}
#endif

/* dx_select_in chooses among the cases, and when stop is not NULL waits
 * on it beside them: a receive judged after every case, so a case that
 * is ready wins, which returns n when it fires. What a send to stop
 * left there is dropped. */
static int dx_select_in(dx_sel_case *cases, int n, bool has_default, dx_chan *stop) {
	int nc = n + (stop != NULL);
	if (nc == 0) {
		if (has_default) return -1;
		dx_park(DX_WAIT_FOREVER, NULL, NULL, 0); /* blocks forever, as in Go */
		return -1;
	}
	char tmp[64];
	void *sbuf = stop == NULL || stop->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(stop->elem);
	/* A few cases, as a receive or a send in a scope makes, need no
	 * allocation. */
	dx_chan *lbuf[4];
	dx_waiter wbuf[4];
	pthread_mutex_t *mbuf[4];
	bool small = nc <= 4;
	/* Lock every channel once, in address order, so readiness is judged
	 * atomically and the park cannot miss a wake-up. */
	dx_chan **locks = small ? lbuf : dx_xmalloc(sizeof(dx_chan *) * (dx_size)nc);
	int nl = 0;
	for (int i = 0; i < n; i++) locks[nl++] = cases[i].c;
	if (stop != NULL) locks[nl++] = stop;
	if (nl > 1) qsort(locks, (dx_size)nl, sizeof(dx_chan *), dx_cmp_chan);
	int m = 0;
	for (int i = 0; i < nl; i++)
		if (m == 0 || locks[m - 1] != locks[i]) locks[m++] = locks[i];
	nl = m;
	/* What a wait needs, its waiters and the list of its locks, is taken
	 * before the first lock: out of memory after it would panic with
	 * every channel locked and waiters of a dead frame on them (#2103,
	 * TestAllocSiteRows' selectwide.dx). */
	pthread_mutex_t **mus = small ? mbuf : dx_malloc(sizeof(pthread_mutex_t *) * (dx_size)nl);
	dx_waiter *ws = small ? wbuf : dx_calloc((dx_size)nc, sizeof *ws);
	if (mus == NULL || ws == NULL) {
		/* Nothing locked yet: all three given back (values' review). */
		free(locks), free(mus), free(ws);
		if (sbuf != tmp) free(sbuf);
		dx_panic_cstr("out of memory");
	}
	for (int i = 0; i < nl; i++) pthread_mutex_lock(&locks[i]->mu);

#ifdef DX_SIM
	/* A thread of C's own starts at the first case: the stream and the
	 * draws are the simulator thread's. */
	int start = n > 1 && !dx_sim_c_thread ? (int)dx_sim_decide('c', (uint64_t)n, dx_rand()) : 0;
#else
	int start = n > 1 ? (int)(dx_rand() % (uint32_t)n) : 0;
#endif
	for (int k = 0; k < n; k++) {
		int i = (start + k) % n;
		dx_sel_case *sc = &cases[i];
		if (sc->dir == 1) {
			if (sc->c->closed) {
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				if (!small) free(locks), free(mus), free(ws);
				if (sbuf != tmp) free(sbuf);
				dx_panic_cstr("send on closed channel");
			}
			if (dx_send_now(sc->c, sc->elem)) {
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				if (!small) free(locks), free(mus), free(ws);
				if (sbuf != tmp) free(sbuf);
				return i;
			}
		} else {
			int r = dx_recv_now(sc->c, sc->elem);
			if (r != 0) {
				sc->ok = r > 0;
				for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
				if (!small) free(locks), free(mus), free(ws);
				if (sbuf != tmp) free(sbuf);
				return i;
			}
		}
	}
	int r = stop != NULL ? dx_recv_now(stop, sbuf) : 0;
	if (r != 0 || has_default) {
		for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
		if (!small) free(locks), free(mus), free(ws);
		if (r > 0 && stop->drop_elem) stop->drop_elem(sbuf);
		if (sbuf != tmp) free(sbuf);
		return r != 0 ? n : -1;
	}
	/* Nothing ready: wait on all of them. */
	for (int j = 0; j < nl; j++) mus[j] = &locks[j]->mu;
	dx_task *t = dx_current();
	dx_callback_no_wait(t, mus, nl);
	dx_sel sel = { 0, -1 };
	if (small) memset(wbuf, 0, sizeof wbuf);
	for (int i = 0; i < nc; i++) {
		dx_chan *c = i < n ? cases[i].c : stop;
		ws[i].task = t;
		ws[i].elem = i < n ? cases[i].elem : sbuf;
		ws[i].sel = &sel;
		ws[i].index = i;
		if (i < n && cases[i].dir == 1) dx_wq_push(&c->sendq, &c->sendq_tail, &ws[i]);
		else dx_wq_push(&c->recvq, &c->recvq_tail, &ws[i]);
	}
	/* A send or a receive in a task of a scope or a group waits on its
	 * channel and on the task's stop: it is shown as the send or the
	 * receive it is, not as a select the program did not write. */
	if (stop != NULL && n == 1) dx_park(cases[0].dir == 1 ? DX_WAIT_CHAN_SEND : DX_WAIT_CHAN_RECV, cases[0].c, mus, nl);
	else dx_park(DX_WAIT_SELECT, (void *)(uintptr_t)n, mus, nl);
	/* Woken: one case fired. Withdraw the other waiters. */
	for (int j = 0; j < nl; j++) pthread_mutex_lock(&locks[j]->mu);
	int chosen = sel.index;
	for (int i = 0; i < nc; i++) {
		if (i == chosen) continue;
		dx_chan *c = i < n ? cases[i].c : stop;
		if (i < n && cases[i].dir == 1) dx_wq_remove(&c->sendq, &c->sendq_tail, &ws[i]);
		else dx_wq_remove(&c->recvq, &c->recvq_tail, &ws[i]);
	}
	for (int j = 0; j < nl; j++) pthread_mutex_unlock(&locks[j]->mu);
	bool ok = ws[chosen].ok;
	if (!small) free(mus);
	if (!small) free(locks);
	if (!small) free(ws);
	if (chosen == n && ok && stop->drop_elem) stop->drop_elem(sbuf);
	if (sbuf != tmp) free(sbuf);
	if (chosen == n) return n;
	if (cases[chosen].dir == 1) {
		if (!ok) dx_panic_cstr("send on closed channel");
	} else {
		cases[chosen].ok = ok;
	}
	return chosen;
}

/* A select that would wait in a task scope waits on the scope's stop
 * too, unless one of its cases receives from it (task.done()). When the
 * stop comes first, the select takes its first receive, as from a
 * closed channel, or with only sends its first send, whose value is
 * dropped as a plain send's is: a select always takes a case. One with
 * no case at all waits for ever, cancelled or not. */
int dx_select(dx_sel_case *cases, int n, bool has_default) {
	dx_chan *stop = has_default || n == 0 ? NULL : dx_current()->stop;
	for (int i = 0; stop != NULL && i < n; i++)
		if (cases[i].dir == 0 && cases[i].c == stop) stop = NULL;
	int r = dx_select_in(cases, n, has_default, stop);
	if (stop == NULL || r != n) return r;
	for (int i = 0; i < n; i++) {
		if (cases[i].dir != 0) continue;
		cases[i].ok = false;
		return i;
	}
	if (cases[0].c->drop_elem) cases[0].c->drop_elem(cases[0].elem);
	return 0;
}

/* ------------------------------------------------------------------ */
/* os                                                                  */

static char *dx_cstr(dx_string s); /* below, with the other file operations */

/* Every open of a path the program gives passes O_NOCTTY: a process
 * that leads its session with no controlling terminal would otherwise
 * take the first terminal it opens as its controlling one, on Linux and
 * Android, and die of the hangup when the terminal's other side closes
 * (a test of std/os/pty, in a batch adb's shell had exec'd, #2244).
 * Nothing of std's wants a terminal that way: pty.spawn's child opens
 * its slave itself and asks for it with TIOCSCTTY. 0 where there is no
 * such flag. */
#ifdef O_NOCTTY
#define DX_NOCTTY O_NOCTTY
#else
#define DX_NOCTTY 0
#endif

int dx_rt_open(dx_string path, int *fd_out) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_OPEN, -1);
	if (fe) return fe;
#endif
	char *cpath = dx_cstr(path);
	if (cpath == NULL) return EINVAL;
	int fd = open(cpath, O_RDONLY | O_CLOEXEC | DX_NOCTTY);
	int e = errno;
	free(cpath);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

/* read(2) that parks the task while a non-blocking descriptor has
 * nothing: the count, or -1 with *err set (ECANCELED when stop fired). */
static ssize_t dx_read_parked(int fd, char *p, dx_size n, dx_chan *stop, int *err) {
	bool hung = false;
	for (;;) {
		int e;
		ssize_t r = dx_block_read(fd, p, n, &e);
		if (r >= 0) return r;
		if (e == EINTR) continue;
		if (e != EAGAIN && e != EWOULDBLOCK) {
			*err = e;
			return -1;
		}
		if (hung) {
			*err = EIO;
			return -1;
		}
		/* The poller only says that the descriptor failed (a reset
		 * connection); one more read says how, as one more write does
		 * (dx_rt_write). */
		*err = dx_wait_fd_or(fd, DX_WAIT_READ, stop);
		if (*err == EIO) hung = true;
		else if (*err != 0) return -1;
	}
}

int dx_rt_read_all(int fd, dx_string *out, dx_chan *stop) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_READ, fd);
	if (fe) return fe;
#endif
	int e = 0;
	struct stat st;
	dx_size cap = 0;
	if (fstat(fd, &st) == 0 && st.st_size > 0) cap = (dx_size)st.st_size;
	if (cap == 0) cap = 4096;
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + cap + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_size len = 0;
	for (;;) {
		if (len == cap) {
			/* The buffer is full: probe for end of file before growing, so a
			 * file read in one go never costs a second buffer. */
			char probe;
			ssize_t n = dx_read_parked(fd, &probe, 1, stop, &e);
			if (n < 0) {
				free(b);
				return e;
			}
			if (n == 0) break;
			cap *= 2;
			b = realloc(b, sizeof(dx_strbuf) + cap + 1);
			if (b == NULL) dx_panic_cstr("out of memory");
			b->data[len++] = probe;
		}
		ssize_t n = dx_read_parked(fd, b->data + len, cap - len, stop, &e);
		if (n < 0) {
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (dx_size)n;
	}
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (dx_string){b, 0, len};
	return 0;
}

/* ------------------------------------------------------------------ */
/* strings                                                             */

/* ------------------------------------------------------------------ */
/* Readiness poller                                                    */

/* A wait is a record on the waiting task's stack. Nothing outside the
 * task may keep a pointer to it past the wait, and the poller takes
 * events out of the kernel before it takes dx_poll_mu: an event already
 * taken can be looked at after the wait it was for has ended (its stop
 * channel fired) and its frame is gone. So the kernel is never given
 * the record. An event names its descriptor, the poller finds the
 * waits through dx_fds under dx_poll_mu, and a wait takes itself out
 * of dx_fds under the same lock before it returns: a record is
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
typedef struct dx_pollwait {
	dx_task *task;
	int err;
	bool queued; /* in its descriptor's list */
	dx_sel *sel; /* shared with a channel waiter in dx_wait_fd_or, else NULL */
	struct dx_pollwait *next;
} dx_pollwait;

/* What is known of a descriptor, by its number. Under dx_poll_mu. */
typedef struct dx_fdrec {
	dx_pollwait *q[2]; /* the tasks waiting to read, and to write */
	/* Counts dx_rt_close: an event carries the count it was registered
	 * under, so one for a descriptor since closed never wakes the tasks
	 * waiting on the next descriptor of that number. */
	uint32_t gen;
} dx_fdrec;

static pthread_mutex_t dx_poll_mu = PTHREAD_MUTEX_INITIALIZER;
static dx_fdrec *dx_fds;
static int dx_nfds;

/* What an event carries instead of a pointer: the descriptor in the low
 * half and its count of closes in the high half, or one of two marks no
 * descriptor has. */
#define DX_POLL_STOP UINT64_MAX       /* the pipe of dx_poll_stop */
#define DX_POLL_DUMP (UINT64_MAX - 1) /* the task dump's pipe */
#define DX_POLL_MARK(fd, r) ((uint64_t)(r)->gen << 32 | (uint32_t)(fd))

/* The list an DX_WAIT_* direction waits in. */
#define DX_POLL_DIR(events) (((events) & DX_WAIT_WRITE) ? 1 : 0)

/* The record of fd, made if need be; NULL for a number that is no
 * descriptor's. Under dx_poll_mu; good until the lock is released. */
/* Grows the table to hold fd: false, the table as it was, when there is
 * no memory, for the caller to give back what it holds before its panic
 * (dx_poll_register, #2103). */
static bool dx_fd_grow(int fd) {
	int n = dx_nfds ? dx_nfds : 64;
	while (n <= fd) n *= 2;
	dx_fdrec *p = realloc(dx_fds, (size_t)n * sizeof *p);
	if (p == NULL) return false;
	memset(p + dx_nfds, 0, (size_t)(n - dx_nfds) * sizeof *p);
	dx_fds = p;
	dx_nfds = n;
	return true;
}

static dx_fdrec *dx_fd_rec(int fd, bool make) {
	if (fd < 0) return NULL;
	if (fd >= dx_nfds && !(make && dx_fd_grow(fd))) return NULL;
	return &dx_fds[fd];
}

/* dx_pollwait_claim takes the wait's select, if it shares one with a
 * channel waiter (dx_wait_fd_or): false when the channel fired first. */
static bool dx_pollwait_claim(dx_pollwait *w) {
	if (w->sel == NULL) return true;
	int expected = 0;
	if (!__atomic_compare_exchange_n(&w->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return false;
	w->sel->index = 0;
	return true;
}

/* Ends every wait of r in the directions dirs (DX_WAIT_* bits) with
 * err. Under dx_poll_mu. */
static void dx_poll_wake(dx_fdrec *r, int dirs, int err) {
	for (int d = 0; d < 2; d++) {
		if ((dirs & (1 << d)) == 0) continue;
		dx_pollwait *w = r->q[d];
		r->q[d] = NULL;
		while (w != NULL) {
			/* Once readied, a task may return and take w with it. */
			dx_pollwait *next = w->next;
			w->queued = false;
			/* A wait whose channel fired first is left to its task. */
			if (dx_pollwait_claim(w)) {
				w->err = err;
				dx_ready(w->task);
			}
			w = next;
		}
	}
}

/* Has the kernel watch fd for what the tasks in r wait for, or for dir
 * alone where each direction has a registration of its own. Under
 * dx_poll_mu; 0 or errno. */
static int dx_poll_arm(int fd, dx_fdrec *r, int dir) {
	int want = (r->q[0] != NULL ? DX_WAIT_READ : 0) | (r->q[1] != NULL ? DX_WAIT_WRITE : 0);
	return dx_os_poll_arm(fd, want, dir, DX_POLL_MARK(fd, r));
}

/* An event carrying mark, for the directions dirs: the waits of its
 * descriptor in those directions are over, with err. Under dx_poll_mu. */
static void dx_poll_event(uint64_t mark, int dirs, int err) {
	if (mark == DX_POLL_DUMP) {
		dx_prof_poll_event();
		return;
	}
	if ((mark & 0xffffffffu) > 0x7fffffffu) return;
	int fd = (int)(mark & 0xffffffffu);
	dx_fdrec *r = dx_fd_rec(fd, false);
	if (r == NULL || r->gen != (uint32_t)(mark >> 32)) return;
	dx_poll_wake(r, dirs, err);
	/* Where an event disarms the whole registration, the other
	 * direction's tasks still wait. If the kernel will not have it they
	 * are told so. */
	if (DX_OS_POLL_REARM && (r->q[0] != NULL || r->q[1] != NULL)) {
		int e = dx_poll_arm(fd, r, 0);
		if (e != 0) dx_poll_wake(r, DX_WAIT_READ | DX_WAIT_WRITE, e);
	}
}

/* The poller thread: blocks for events and readies the waiting tasks. A
 * task registers and parks under dx_poll_mu, released only once it is off
 * its stack, so the poller can never ready a task that is still running. */
static void *dx_poller_main(void *p) {
	DX_UNUSED(p);
	dx_prof_thread_start(DX_THR_POLLER, NULL);
	for (;;) {
		if (dx_stopping()) break;
		dx_os_pollev evs[64];
		int n = dx_os_poll_wait(evs, 64);
		if (n < 0) continue; /* interrupted */
		pthread_mutex_lock(&dx_poll_mu);
		for (int i = 0; i < n; i++) dx_poll_event(evs[i].mark, evs[i].dirs, evs[i].err);
		pthread_mutex_unlock(&dx_poll_mu);
	}
	dx_thread_done(dx_sched.nworkers + 1);
	return NULL;
}

static void dx_poll_init(void) {
	if (!dx_os_poll_open()) dx_panic_cstr("cannot create the poller");
	dx_rt_thread *t = &dx_stop.threads[dx_sched.nworkers + 1];
	if (pthread_create(&t->th, NULL, dx_poller_main, NULL) != 0) dx_panic_cstr("cannot start the poller");
	t->started = true;
}

/* Wakes the poller for the end of the process, with a mark it passes
 * over. If the system has nothing to wake it with the poller stays
 * where it is and is not waited for. */
static void dx_poll_stop(void) {
	dx_os_poll_stop(DX_POLL_STOP);
}

/* dx_poll_register puts w among the waits of fd and arms the kernel
 * for it, under dx_poll_mu: 0, an errno, or -1 when the table cannot
 * grow for fd, nothing registered, for the caller to let its locks go
 * and panic (#2103, TestAllocSiteRows' pollwait.dx). */
static int dx_poll_register(int fd, int events, dx_pollwait *w) {
	if (fd >= 0 && fd >= dx_nfds && !dx_fd_grow(fd)) return -1;
	dx_fdrec *r = dx_fd_rec(fd, false);
	if (r == NULL) return EBADF;
	int d = DX_POLL_DIR(events);
	w->next = r->q[d];
	w->queued = true;
	r->q[d] = w;
	int e = dx_poll_arm(fd, r, d);
	if (e != 0) {
		r->q[d] = w->next;
		w->queued = false;
	}
	return e;
}

/* dx_poll_unregister ends a wait that did not fire, under dx_poll_mu:
 * from here on no event can reach the record w. */
static void dx_poll_unregister(int fd, int events, dx_pollwait *w) {
	/* Taken out already by an event that lost the claim, or by a close. */
	if (!w->queued) return;
	dx_fdrec *r = dx_fd_rec(fd, false);
	if (r == NULL) return;
	int d = DX_POLL_DIR(events);
	for (dx_pollwait **x = &r->q[d]; *x != NULL; x = &(*x)->next) {
		if (*x != w) continue;
		*x = w->next;
		break;
	}
	w->queued = false;
	if (r->q[d] != NULL) return;
	int want = (r->q[0] != NULL ? DX_WAIT_READ : 0) | (r->q[1] != NULL ? DX_WAIT_WRITE : 0);
	dx_os_poll_disarm(fd, want, d, DX_POLL_MARK(fd, r));
}

#ifdef DX_SIM
/* Under simulation the network is the simulator's (below, after the
 * hosted calls it stands in for) and there is no poller: a wait on any
 * other descriptor, a pipe or a terminal, would wait for ever, and is
 * refused where it begins, with the reason. */
__attribute__((noreturn)) static void dx_sim_no_wait(void) {
	dx_panic_wait("cannot wait on a descriptor under simulation: only sockets are simulated, and a pipe or a terminal is not one; run this test without -sched");
}

/* A simulated socket's descriptor is DX_SIM_FD0 or more, far above
 * any the system gives, so that a file and a socket can be told
 * apart by the number. */
#define DX_SIM_FD0 (1 << 30)
#define DX_SIM_FD(fd) ((fd) >= DX_SIM_FD0)
static int dx_sim_listen(dx_string addr, int *fd_out);
static int dx_sim_accept(int lfd, int *fd_out, dx_chan *stop);
static int dx_sim_dial(dx_string addr, int *fd_out, dx_chan *stop);
static int dx_sim_lookup(dx_string addr, dx_string *out);
static int dx_sim_read(int fd, dx_size max, dx_string *out, dx_chan *stop);
static int dx_sim_write(int fd, dx_string data, dx_chan *stop);
static void dx_sim_close(int fd);
static void dx_sim_close_write(int fd);
static dx_string dx_sim_local_addr(int fd);
static int dx_sim_bind_udp(dx_string addr, int *fd_out);
static int dx_sim_send_to(int fd, dx_string data, dx_string addr);
static int dx_sim_recv_from(int fd, dx_size max, dx_string *out, dx_string *from, dx_chan *stop);
#endif

/* Closes fd. The tasks waiting on it are woken first, with EBADF: the
 * kernel forgets a closed descriptor without a word, so they would wait
 * for ever, or be woken by the next descriptor to get the number. */
void dx_rt_close(int fd) {
#ifdef DX_SIM
	if (DX_SIM_FD(fd)) {
		dx_sim_close(fd);
		return;
	}
#endif
	pthread_mutex_lock(&dx_poll_mu);
	dx_fdrec *r = dx_fd_rec(fd, false);
	if (r != NULL) {
		r->gen++;
		dx_poll_wake(r, DX_WAIT_READ | DX_WAIT_WRITE, EBADF);
	}
	pthread_mutex_unlock(&dx_poll_mu);
	close(fd);
}

/* Ends the sending half of a connection: the peer reads what was sent
 * and then the end, and what it still sends can be read. Nobody waits
 * on a descriptor for this, and a failure (the peer is gone already)
 * changes nothing for the caller, who closes next. */
void dx_rt_close_write(int fd) {
#ifdef DX_SIM
	if (DX_SIM_FD(fd)) {
		dx_sim_close_write(fd);
		return;
	}
#endif
	if (fd >= 0) (void)shutdown(fd, SHUT_WR);
}

int dx_wait_fd(int fd, int events) {
#ifdef DX_SIM
	dx_sim_no_wait();
#endif
	dx_pollwait w = { dx_current(), 0, false, NULL, NULL };
	dx_callback_no_wait(w.task, NULL, 0);
	pthread_mutex_lock(&dx_poll_mu);
	int e = dx_poll_register(fd, events, &w);
	if (e) {
		pthread_mutex_unlock(&dx_poll_mu);
		if (e < 0) dx_panic_cstr("out of memory");
		return e;
	}
	pthread_mutex_t *mu = &dx_poll_mu;
	dx_park(DX_WAIT_FD, (void *)(uintptr_t)((unsigned)fd << 2 | (unsigned)(events & 3)), &mu, 1);
	return w.err;
}

/* The task parks on the descriptor and on the stop channel at once, as
 * a select does: the poller and the channel share one claim, so exactly
 * one of them readies the task, and the other registration is
 * withdrawn afterwards. With no stop of its own, the call stops with
 * the task's scope. */
int dx_wait_fd_or(int fd, int events, dx_chan *stop) {
#ifdef DX_SIM
	dx_sim_no_wait();
#endif
	if (stop == NULL) stop = dx_task_stop();
	if (stop == NULL) return dx_wait_fd(fd, events);
	char tmp[64];
	void *buf = stop->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(stop->elem);
	pthread_mutex_lock(&stop->mu);
	int r = dx_recv_now(stop, buf);
	if (r != 0) {
		pthread_mutex_unlock(&stop->mu);
		if (r > 0 && stop->drop_elem) stop->drop_elem(buf);
		if (buf != tmp) free(buf);
		return ECANCELED;
	}
	dx_sel sel = { 0, -1 };
	dx_pollwait w = { dx_current(), 0, false, &sel, NULL };
	pthread_mutex_t *held = &stop->mu;
	dx_callback_no_wait(w.task, &held, 1);
	pthread_mutex_lock(&dx_poll_mu);
	int e = dx_poll_register(fd, events, &w);
	if (e) {
		pthread_mutex_unlock(&dx_poll_mu);
		pthread_mutex_unlock(&stop->mu);
		if (buf != tmp) free(buf);
		if (e < 0) dx_panic_cstr("out of memory");
		return e;
	}
	dx_waiter cw;
	memset(&cw, 0, sizeof cw);
	cw.task = w.task;
	cw.elem = buf;
	cw.sel = &sel;
	cw.index = 1;
	dx_wq_push(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_t *mus[2] = { &dx_poll_mu, &stop->mu };
	dx_park(DX_WAIT_FD, (void *)(uintptr_t)((unsigned)fd << 2 | (unsigned)(events & 3)), mus, 2);
	/* Woken by one side; take the other down. */
	pthread_mutex_lock(&stop->mu);
	if (sel.index != 1) dx_wq_remove(&stop->recvq, &stop->recvq_tail, &cw);
	pthread_mutex_unlock(&stop->mu);
	if (sel.index == 1) {
		pthread_mutex_lock(&dx_poll_mu);
		dx_poll_unregister(fd, events, &w);
		pthread_mutex_unlock(&dx_poll_mu);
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
static void dx_cloexec(int fd) {
	int fl = fcntl(fd, F_GETFD, 0);
	if (fl >= 0) fcntl(fd, F_SETFD, fl | FD_CLOEXEC);
}

static int dx_set_nonblock(int fd) {
	dx_cloexec(fd);
	int fl = fcntl(fd, F_GETFL, 0);
	if (fl < 0) return errno;
	if (fcntl(fd, F_SETFL, fl | O_NONBLOCK) < 0) return errno;
	return 0;
}

/* Small writes go out as they are made: a line protocol that answers
 * in two writes otherwise waits on the peer's delayed acknowledgement. */
/* A connection's options: no delay, and where the system raises SIGPIPE
 * for the whole process on a write to a closed socket (Darwin), not
 * that, which a library's host may handle its own way and a program
 * ignores already: the write reports EPIPE. Elsewhere the signal is the
 * writing thread's, and a library's threads block it
 * (dx_os_lib_threads). */
static void dx_conn_opts(int fd) {
	int one = 1;
	setsockopt(fd, IPPROTO_TCP, TCP_NODELAY, &one, sizeof one);
#ifdef SO_NOSIGPIPE
	setsockopt(fd, SOL_SOCKET, SO_NOSIGPIPE, &one, sizeof one);
#endif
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
 * DX_DNS_THREADS, beyond which lookups queue; each ends when the queue
 * is empty, so a program that is not looking anything up has none, and
 * none has to be told that the process is ending. */
#define DX_DNS_THREADS 8

typedef struct dx_lookup {
	char *buf; /* holds host and port */
	const char *host, *port;
	struct addrinfo hints;
	/* The answer: written by the thread before it sends on done. */
	int rc;
	struct addrinfo *res;
	dx_chan *done; /* one byte, once */
	int refs;      /* the task's and the thread's; atomic */
	struct dx_lookup *next;
} dx_lookup;

static struct {
	pthread_mutex_t mu;
	dx_lookup *head, *tail;
	int threads; /* those that will look at the queue again */
} dx_dns = { .mu = PTHREAD_MUTEX_INITIALIZER };

static void dx_lookup_unref(dx_lookup *l) {
	if (__atomic_sub_fetch(&l->refs, 1, __ATOMIC_ACQ_REL) != 0) return;
	if (l->res != NULL) freeaddrinfo(l->res);
	dx_chan_drop(l->done);
	free(l->buf);
	free(l);
}

static void *dx_dns_main(void *p) {
	DX_UNUSED(p);
	for (;;) {
		pthread_mutex_lock(&dx_dns.mu);
		dx_lookup *l = dx_dns.head;
		if (l == NULL) {
			dx_dns.threads--;
			pthread_mutex_unlock(&dx_dns.mu);
			return NULL;
		}
		dx_dns.head = l->next;
		if (dx_dns.head == NULL) dx_dns.tail = NULL;
		pthread_mutex_unlock(&dx_dns.mu);
		l->rc = getaddrinfo(l->host, l->port, &l->hints, &l->res);
		char one = 1;
		dx_chan_try_send(l->done, &one);
		dx_lookup_unref(l);
	}
}

/* Queues l and sees that a thread will take it. False when there is no
 * thread to be had: l is then off the queue again and the caller's. */
static bool dx_dns_submit(dx_lookup *l) {
	pthread_mutex_lock(&dx_dns.mu);
	l->next = NULL;
	if (dx_dns.tail != NULL) dx_dns.tail->next = l; else dx_dns.head = l;
	dx_dns.tail = l;
	bool start = dx_dns.threads < DX_DNS_THREADS;
	if (start) dx_dns.threads++;
	pthread_mutex_unlock(&dx_dns.mu);
	if (!start) return true;
	/* The program's signals are for its own threads. */
	sigset_t all, old;
	sigfillset(&all);
	pthread_sigmask(SIG_BLOCK, &all, &old);
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	pthread_t th;
	int e = pthread_create(&th, &attr, dx_dns_main, NULL);
	pthread_attr_destroy(&attr);
	pthread_sigmask(SIG_SETMASK, &old, NULL);
	if (e == 0) return true;
	pthread_mutex_lock(&dx_dns.mu);
	dx_dns.threads--;
	bool taken = true;
	if (dx_dns.threads == 0) {
		/* Nobody will come for it. */
		dx_lookup *prev = NULL;
		for (dx_lookup *x = dx_dns.head; x != NULL; prev = x, x = x->next) {
			if (x != l) continue;
			if (prev != NULL) prev->next = x->next; else dx_dns.head = x->next;
			if (dx_dns.tail == x) dx_dns.tail = prev;
			taken = false;
			break;
		}
	}
	pthread_mutex_unlock(&dx_dns.mu);
	return taken;
}

/* getaddrinfo for a name, off the worker when the caller is a task that
 * can park. buf holds host and port and is taken over. Returns the
 * resolver's code, or -1 when stop fired first. */
static int dx_dns_lookup(char *buf, const char *host, const char *port, const struct addrinfo *hints, struct addrinfo **res, dx_chan *stop) {
	dx_worker *w = dx_worker_now();
	dx_task *t = w == NULL ? NULL : w->current;
	dx_lookup *l = NULL;
	if (t != NULL && t->callback == 0 && t->foreign == 0) l = calloc(1, sizeof *l);
	if (l != NULL) {
		l->buf = buf;
		l->host = host;
		l->port = port;
		l->hints = *hints;
		l->done = dx_chan_new(1, 1, NULL);
		l->refs = 2;
		if (!dx_dns_submit(l)) {
			l->refs = 1;
			l->buf = NULL;
			dx_lookup_unref(l);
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
	dx_sel_case done = { l->done, 0, &got, false };
	bool answered = dx_select_in(&done, 1, false, stop != NULL ? stop : t->stop) == 0;
	int rc = -1;
	if (answered) {
		rc = l->rc;
		*res = l->res;
		l->res = NULL;
	}
	dx_lookup_unref(l);
	return rc;
}

/* Whether host's last label, after a trailing dot if there is one, is
 * a number, decimal or 0x hexadecimal, as the URL standard's host
 * parser asks: such a host is an IPv4 address or invalid, never a name,
 * since no top-level domain is a number. */
static bool dx_ends_in_number(const char *host) {
	size_t n = strlen(host);
	if (n > 0 && host[n - 1] == '.') n--;
	size_t start = n;
	while (start > 0 && host[start - 1] != '.') start--;
	const char *l = host + start;
	size_t len = n - start;
	if (len == 0) return false;
	size_t i = 0;
	bool hex = len >= 2 && l[0] == '0' && (l[1] == 'x' || l[1] == 'X');
	if (hex) i = 2;
	for (; i < len; i++) {
		if (hex ? !isxdigit((unsigned char)l[i]) : !isdigit((unsigned char)l[i])) return false;
	}
	return true;
}

/* A host that ends in a number (dx_ends_in_number) is an IPv4 address
 * or malformed (#1457): EINVAL unless it is four decimal bytes, each 0
 * to 255 with no leading zero, with the one trailing dot a URL allows
 * taken off here, in place. 0 for any other host, which is a name.
 * Parsed here rather than by inet_pton, which bionic's lets take 01 as
 * a byte and glibc's does not. */
static int dx_check_ipv4_literal(char *host) {
	if (!dx_ends_in_number(host)) return 0;
	size_t n = strlen(host);
	if (n > 0 && host[n - 1] == '.') host[n - 1] = 0;
	const char *p = host;
	for (int part = 0; part < 4; part++) {
		if (part > 0 && *p++ != '.') return EINVAL;
		int v = 0, digits = 0;
		while (*p >= '0' && *p <= '9') {
			if (digits > 0 && v == 0) return EINVAL;
			v = v * 10 + (*p++ - '0');
			if (++digits > 3 || v > 255) return EINVAL;
		}
		if (digits == 0) return EINVAL;
	}
	return *p == 0 ? 0 : EINVAL;
}

/* dx_resolve parses "host:port" into a socket address. An IPv6
 * address stands in brackets, "[::1]:80", as in a URL: without them
 * nothing says which colon ends the host, so a bare one is refused, and
 * so is a bracketed host that is not an IPv6 address. An empty host is
 * every IPv4 interface. The port is decimal, 0 to 65535, or empty for
 * 0: the resolver would take 65616 and bind 80. A host that is an
 * address is parsed here; a name is looked up off the worker
 * (dx_dns_lookup), and ECANCELED says that stop fired first. */
static int dx_resolve_all(dx_string addr, struct addrinfo **out, dx_chan *stop) {
	if (memchr(dx_str_data(addr), 0, addr.len) != NULL) return EINVAL;
	char *s = malloc(addr.len + 1);
	if (s == NULL) dx_panic_cstr("out of memory");
	memcpy(s, dx_str_data(addr), addr.len);
	s[addr.len] = 0;
	char *host;
	const char *port;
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
		host = s[0] ? s : (char *)"0.0.0.0";
		port = colon + 1;
	}
	size_t nd = strspn(port, "0123456789");
	if (port[nd] != 0 || nd > 5 || atoi(port) > 65535) {
		free(s);
		return EINVAL;
	}
	if (port[0] == 0) port = "0";
	/* An IPv4 address or nothing: no name ends in a number, and the
	 * resolver's parse takes 1.2.3, 127.1 and 0x7f.0.0.1 as inet_aton
	 * does; the address is the dotted decimal of four bytes, and a
	 * lookup is never asked. "0.0.0.0" is no buffer's, and passes. */
	if (!v6 && s[0] != 0 && dx_check_ipv4_literal(host) != 0) {
		free(s);
		return EINVAL;
	}
	struct addrinfo hints = {0}, *res = NULL;
	hints.ai_family = v6 ? AF_INET6 : AF_UNSPEC;
	hints.ai_socktype = SOCK_STREAM;
	/* An address first: that reads nothing and asks nobody. */
	hints.ai_flags = AI_NUMERICSERV | AI_NUMERICHOST;
	int rc = getaddrinfo(host, port, &hints, &res);
	if (rc == EAI_NONAME && !v6) {
		hints.ai_flags = AI_NUMERICSERV;
		rc = dx_dns_lookup(s, host, port, &hints, &res, stop);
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

/* The first address of dx_resolve_all: what a listener binds. */
static int dx_resolve(dx_string addr, struct sockaddr_storage *ss, socklen_t *len) {
	struct addrinfo *res;
	int e = dx_resolve_all(addr, &res, NULL);
	if (e) return e;
	memcpy(ss, res->ai_addr, res->ai_addrlen);
	*len = res->ai_addrlen;
	freeaddrinfo(res);
	return 0;
}

int dx_rt_listen(dx_string addr, int *fd_out) {
#ifdef DX_SIM
	return dx_sim_listen(addr, fd_out);
#endif
	struct sockaddr_storage ss;
	socklen_t len;
	int e = dx_resolve(addr, &ss, &len);
	if (e) return e;
	int fd = socket(ss.ss_family, SOCK_STREAM, 0);
	if (fd < 0) return dx_errno();
	int one = 1;
	setsockopt(fd, SOL_SOCKET, SO_REUSEADDR, &one, sizeof one);
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || listen(fd, 128) != 0 || (e = dx_set_nonblock(fd)) != 0) {
		int err = e ? e : dx_errno();
		close(fd);
		return err;
	}
	*fd_out = fd;
	return 0;
}

/* io.Error.is_temporary: the errors of a shortage that may pass. */
bool dx_rt_errno_temporary(int e) {
	return e == EMFILE || e == ENFILE || e == ENOBUFS || e == ENOMEM || e == EAGAIN || e == EWOULDBLOCK || e == EINTR;
}

/* net.addr_in_use: another socket holds the address, as this system's C
 * library numbers it (on Windows, WSAEADDRINUSE comes as EADDRINUSE,
 * deox_os_windows.c). */
bool dx_rt_errno_addr_in_use(int e) {
	return e == EADDRINUSE;
}

/* An error of accept(2) that is about the connection that was waiting,
 * not about the listener: the peer gave up before it was accepted, or,
 * on Linux, an error was already pending on the new socket. The next
 * connection is as good as ever. */
static bool dx_accept_lost(int e) {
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

/* Whether a stop channel, or with none the task's scope, has fired:
 * something was sent or it is closed. */
static bool dx_stop_fired(dx_chan *stop) {
	if (stop == NULL) stop = dx_task_stop();
	if (stop == NULL) return false;
	char tmp[64];
	void *buf = stop->elem <= sizeof tmp ? (void *)tmp : dx_xmalloc(stop->elem);
	pthread_mutex_lock(&stop->mu);
	int r = dx_recv_now(stop, buf);
	pthread_mutex_unlock(&stop->mu);
	if (r > 0 && stop->drop_elem) stop->drop_elem(buf);
	if (buf != tmp) free(buf);
	return r != 0;
}

int dx_rt_accept(int lfd, int *fd_out, dx_chan *stop) {
#ifdef DX_SIM
	return dx_sim_accept(lfd, fd_out, stop);
#endif
	for (;;) {
		int fd = accept(lfd, NULL, NULL);
		if (fd >= 0) {
			int e = dx_set_nonblock(fd);
			if (e) {
				close(fd);
				return e;
			}
			dx_conn_opts(fd);
			*fd_out = fd;
			return 0;
		}
		int err = dx_errno();
		if (err == EINTR || dx_accept_lost(err)) continue;
		if (err != EAGAIN && err != EWOULDBLOCK) {
			/* A caller that tries again after a shortage never reaches
			 * the wait below, where the stop channel is watched. */
			if (dx_rt_errno_temporary(err) && dx_stop_fired(stop)) return ECANCELED;
			return err;
		}
		int e = dx_wait_fd_or(lfd, DX_WAIT_READ, stop);
		if (e) return e;
	}
}

/* One attempt at one address. */
static int dx_dial_one(const struct sockaddr *sa, socklen_t len, int *fd_out, dx_chan *stop) {
	int e;
	int fd = socket(sa->sa_family, SOCK_STREAM, 0);
	if (fd < 0) return dx_errno();
	if ((e = dx_set_nonblock(fd)) != 0) {
		close(fd);
		return e;
	}
	if (connect(fd, sa, len) != 0) {
		if (dx_errno() != EINPROGRESS) {
			e = dx_errno();
			close(fd);
			return e;
		}
		for (;;) {
			e = dx_wait_fd_or(fd, DX_WAIT_WRITE, stop);
			/* The poller reports a failed connect as an error on the
			 * descriptor; the socket knows which one. */
			int err = 0;
			socklen_t elen = sizeof err;
			if (e != ECANCELED && getsockopt(fd, SOL_SOCKET, SO_ERROR, &err, &elen) == 0 && err != 0) e = err;
			if (e != 0) {
				dx_rt_close(fd);
				return e;
			}
			/* A wait can end early (dx_pollwait), and no system call
			 * follows this one to find that out: a socket with no
			 * error and no peer is still connecting. */
			struct sockaddr_storage peer;
			socklen_t plen = sizeof peer;
			if (getpeername(fd, (struct sockaddr *)&peer, &plen) == 0 || dx_errno() != ENOTCONN) break;
		}
	}
	dx_conn_opts(fd);
	*fd_out = fd;
	return 0;
}

/* A name may have several addresses, and the first need not be the one
 * the server listens on: "localhost" is ::1 before 127.0.0.1 on many
 * machines. Each is tried in the resolver's order; the error of the
 * first is the one reported when none answers. */
int dx_rt_dial(dx_string addr, int *fd_out, dx_chan *stop) {
#ifdef DX_SIM
	return dx_sim_dial(addr, fd_out, stop);
#endif
	struct addrinfo *res;
	int e = dx_resolve_all(addr, &res, stop);
	if (e) return e;
	int first = 0;
	for (struct addrinfo *ai = res; ai != NULL; ai = ai->ai_next) {
		e = dx_dial_one(ai->ai_addr, ai->ai_addrlen, fd_out, stop);
		if (e == 0 || e == ECANCELED) break;
		if (first == 0) first = e;
	}
	freeaddrinfo(res);
	return e == 0 || e == ECANCELED ? e : first;
}

/* net.lookup: the addresses dx_rt_dial would try for addr, in its
 * order, each as its length, 4 or 16, then its bytes in network order.
 * One address for each that getaddrinfo gives, the same one twice not
 * repeated. */
int dx_rt_lookup(dx_string addr, dx_string *out, dx_chan *stop) {
	/* An empty host is every interface to listen on, and no host to
	 * look up. */
	if (addr.len == 0 || dx_str_data(addr)[0] == ':') return EINVAL;
#ifdef DX_SIM
	/* What the simulator's dial reaches, never the system's resolver. */
	DX_UNUSED(stop);
	return dx_sim_lookup(addr, out);
#endif
	struct addrinfo *res;
	int e = dx_resolve_all(addr, &res, stop);
	if (e) return e;
	dx_sb sb = dx_sb_new();
	for (struct addrinfo *ai = res; ai != NULL; ai = ai->ai_next) {
		const unsigned char *b;
		unsigned char n;
		if (ai->ai_family == AF_INET) {
			b = (const unsigned char *)&((struct sockaddr_in *)ai->ai_addr)->sin_addr;
			n = 4;
		} else if (ai->ai_family == AF_INET6) {
			b = (const unsigned char *)&((struct sockaddr_in6 *)ai->ai_addr)->sin6_addr;
			n = 16;
		} else {
			continue;
		}
		/* Already given, at the same length. */
		bool seen = false;
		for (dx_size at = 0; at + 1 + n <= sb.len && !seen; ) {
			unsigned char m = (unsigned char)sb.data[at];
			if (m == n && memcmp(sb.data + at + 1, b, n) == 0) seen = true;
			at += 1 + m;
		}
		if (seen) continue;
		dx_sb_push_byte(&sb, n);
		for (int i = 0; i < n; i++) dx_sb_push_byte(&sb, b[i]);
	}
	freeaddrinfo(res);
	*out = dx_sb_into_string(&sb);
	return 0;
}

int dx_rt_read(int fd, dx_size max, dx_string *out, dx_chan *stop) {
#ifdef DX_SIM
	if (DX_SIM_FD(fd)) return dx_sim_read(fd, max, out, stop);
#endif
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_READ, fd);
	if (fe) return fe;
#endif
	/* Nothing asked, nothing read: the descriptor is not touched, so
	 * this empty string is not the one that means end of input. */
	if (max == 0) {
		*out = dx_str_from("", 0);
		return 0;
	}
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + max + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	int err;
	ssize_t n = dx_read_parked(fd, b->data, max, stop, &err);
	if (n < 0) {
		free(b);
		return err;
	}
	dx_hdr_init(&b->hdr);
	b->len = (dx_size)n;
	b->data[n] = 0;
	*out = (dx_string){b, 0, (dx_size)n};
	return 0;
}

/* Writes all of data. A descriptor that would block (a full pipe, a
 * socket whose peer is slow) parks the task until it can take more or
 * stop fires; one that never says EAGAIN, a regular file or a blocking
 * terminal, is simply written. */
int dx_rt_write(int fd, dx_string data, dx_chan *stop) {
#ifdef DX_SIM
	if (DX_SIM_FD(fd)) return dx_sim_write(fd, data, stop);
#endif
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_WRITE, fd);
	if (fe) return fe;
	dx_size whole = data.len;
	data.len = dx_sim_short_write(fd, data.len);
#endif
	const char *p = dx_str_data(data);
	dx_size left = data.len;
	bool hung = false;
	while (left > 0) {
		int err;
		ssize_t n = dx_block_write(fd, p, left, &err);
		if (n >= 0) {
			p += n;
			left -= (dx_size)n;
			hung = false;
			continue;
		}
		if (err == EINTR) continue;
		if (err != EAGAIN && err != EWOULDBLOCK) return err;
		if (hung) return EIO;
		int e = dx_wait_fd_or(fd, DX_WAIT_WRITE, stop);
		/* The poller only says that the descriptor failed (a pipe whose
		 * reader left, a reset connection); one more write says how. */
		if (e == EIO) hung = true;
		else if (e) return e;
	}
#ifdef DX_SIM
	if (data.len < whole) return ENOSPC;
#endif
	return 0;
}

static dx_string dx_format_addr(struct sockaddr_storage *ssp) {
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
	/* An IPv6 address is printed as dx_resolve reads it. */
	int n = snprintf(out, sizeof out, ss.ss_family == AF_INET6 ? "[%s]:%d" : "%s:%d", host, port);
	return dx_str_from(out, (dx_size)n);
}

dx_string dx_rt_local_addr(int fd) {
#ifdef DX_SIM
	return dx_sim_local_addr(fd);
#endif
	struct sockaddr_storage ss;
	socklen_t len = sizeof ss;
	if (getsockname(fd, (struct sockaddr *)&ss, &len) != 0) return dx_str_from("", 0);
	return dx_format_addr(&ss);
}

int dx_rt_bind_udp(dx_string addr, int *fd_out) {
#ifdef DX_SIM
	return dx_sim_bind_udp(addr, fd_out);
#endif
	struct sockaddr_storage ss;
	socklen_t len;
	int e = dx_resolve(addr, &ss, &len);
	if (e) return e;
	int fd = socket(ss.ss_family, SOCK_DGRAM, 0);
	if (fd < 0) return dx_errno();
	if (bind(fd, (struct sockaddr *)&ss, len) != 0 || (e = dx_set_nonblock(fd)) != 0) {
		int err = e ? e : dx_errno();
		close(fd);
		return err;
	}
	*fd_out = fd;
	return 0;
}

int dx_rt_send_to(int fd, dx_string data, dx_string addr) {
#ifdef DX_SIM
	return dx_sim_send_to(fd, data, addr);
#endif
	/* Of the addresses a name has, the first of the socket's own family:
	 * a socket on 0.0.0.0 cannot send to ::1, which localhost may name
	 * first. */
	struct addrinfo *res;
	int e = dx_resolve_all(addr, &res, NULL);
	if (e) return e;
	struct sockaddr_storage mine;
	socklen_t mlen = sizeof mine;
	int family = getsockname(fd, (struct sockaddr *)&mine, &mlen) == 0 ? mine.ss_family : AF_UNSPEC;
	struct addrinfo *pick = res;
	for (struct addrinfo *r = res; r != NULL; r = r->ai_next) {
		if (r->ai_family == family) {
			pick = r;
			break;
		}
	}
	struct sockaddr_storage ss;
	memcpy(&ss, pick->ai_addr, pick->ai_addrlen);
	socklen_t len = pick->ai_addrlen;
	freeaddrinfo(res);
	for (;;) {
		ssize_t n = sendto(fd, dx_str_data(data), data.len, 0, (struct sockaddr *)&ss, len);
		if (n >= 0) return 0;
		if (dx_errno() == EINTR) continue;
		if (dx_errno() != EAGAIN && dx_errno() != EWOULDBLOCK) return dx_errno();
		if ((e = dx_wait_fd_or(fd, DX_WAIT_WRITE, NULL)) != 0) return e;
	}
}

int dx_rt_recv_from(int fd, dx_size max, dx_string *out, dx_string *from, dx_chan *stop) {
#ifdef DX_SIM
	return dx_sim_recv_from(fd, max, out, from, stop);
#endif
	if (max == 0) max = 1;
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + max + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	bool hung = false;
	for (;;) {
		struct sockaddr_storage ss;
		socklen_t len = sizeof ss;
		ssize_t n = recvfrom(fd, b->data, max, 0, (struct sockaddr *)&ss, &len);
		if (n >= 0) {
			dx_hdr_init(&b->hdr);
			b->len = (dx_size)n;
			b->data[n] = 0;
			*out = (dx_string){b, 0, (dx_size)n};
			*from = dx_format_addr(&ss);
			return 0;
		}
		if (dx_errno() == EINTR) continue;
		if (dx_errno() != EAGAIN && dx_errno() != EWOULDBLOCK) {
			int e = dx_errno();
			free(b);
			return e;
		}
		if (hung) {
			free(b);
			return EIO;
		}
		/* The poller only says that the socket failed (an ICMP error
		 * queued on it); one more receive says which (dx_read_parked). */
		int e = dx_wait_fd_or(fd, DX_WAIT_READ, stop);
		if (e == EIO) {
			hung = true;
		} else if (e) {
			free(b);
			return e;
		}
	}
}


#ifdef DX_SIM
/* ------------------------------------------------------------------ */
/* The simulated network (docs/simulation.md, step 4)                  */
/*                                                                     */
/* Sockets are the simulator's, in memory, and nothing leaves the      */
/* process. A listener and a UDP socket are an address in a table; a   */
/* connection is a pair of ends, each with the bytes delivered to it   */
/* and not yet read. What one end writes reaches the other after a     */
/* latency drawn from the network's stream of the seed, between the    */
/* bounds of sim.Network.latency, and in the order it was written. A   */
/* delivery is an event on the virtual clock: the scheduler fires the  */
/* events that are due before each draw, and when nothing can run the */
/* clock moves to the first timer or event, whichever comes first.     */
/*                                                                     */
/* A task that must wait for a socket waits on the socket's channel of */
/* one byte, and on its stop channel when it has one: a delivery, a    */
/* read that makes room, a close send on it, and the task looks again. */
/* A task that leaves something for another waiter sends once more.    */
/*                                                                     */
/* Names resolve from the table: a name is known once something listens */
/* or binds on it, or a task runs as it, an address is itself, and     */
/* localhost is the task's host, or 127.0.0.1 and then ::1. A dial to   */
/* an address nobody listens on is refused, as on a host, and a name   */
/* nobody bound is not found.                                          */
/*                                                                     */
/* Every task runs as a host (sim.host), the one of the task that      */
/* spawned it, and 127.0.0.1 for the main task: a dial comes from it,  */
/* and a listener on every interface is bound on it. A partition holds */
/* back what is delivered between two hosts until it heals, and the    */
/* faults of sim.Network.faults and sim.disk are drawn from a stream of */
/* the seed of their own; every fault injected is logged, and the log  */
/* is printed when the run fails (dx_sim_report).                      */

/* What a connection holds that its peer has not read, delivered or on
 * the way: a write past it waits for the peer to read. A delivery is
 * at most a segment. A listener holds as many connections as a hosted
 * one's backlog, and a UDP socket as many datagrams as DX_SIM_DGRAMS. */
#define DX_SIM_WINDOW (256 * 1024)
#define DX_SIM_SEGMENT (64 * 1024)
#define DX_SIM_BACKLOG 128
#define DX_SIM_DGRAMS 256
#define DX_SIM_PORT0 49152

enum { DX_SS_LISTEN, DX_SS_CONN, DX_SS_UDP };

typedef struct dx_simdgram {
	struct dx_simdgram *next;
	dx_string from;
	dx_size n;
	char data[];
} dx_simdgram;

typedef struct dx_simsock {
	int kind;
	int refs; /* the table's, each event's that names it, the peer's */
	int fd;
	char host[256]; /* bound to, or connected to */
	int port;
	bool v6, wild;
	bool closed;
	dx_chan *kick;
	/* A listener: the connections that arrived and wait to be accepted. */
	struct dx_simsock **backlog;
	int nback, capback;
	/* A connection. */
	struct dx_simsock *peer;
	char *in; /* delivered and not read: in[in_off .. in_off+in_len] */
	dx_size in_off, in_len, in_cap;
	dx_size flight; /* written by this end and not yet delivered */
	int64_t last;   /* the time of this end's last delivery */
	bool eof;       /* the peer's end of stream has arrived */
	bool shut;      /* this end's sending half is closed */
	bool reset;     /* ECONNRESET: refused when dialed, or a fault */
	bool connected; /* a dialer's: the listener's answer has arrived */
	bool orphan;    /* a write went to a peer that had closed */
	/* A UDP socket: the datagrams delivered and not received. */
	dx_simdgram *dq, *dq_tail;
	int ndq;
} dx_simsock;

enum { DX_SE_DATA, DX_SE_EOF, DX_SE_ARRIVE, DX_SE_CONNECTED, DX_SE_DGRAM };

typedef struct dx_simev {
	int64_t at;
	uint64_t seq;
	int kind;
	int src, dst; /* the hosts it goes between (dx_sim_host_id) */
	dx_simsock *to, *from;
	char *data;
	dx_size n;
	dx_simdgram *dg;
	struct dx_simev *next; /* held back by a partition */
} dx_simev;

static struct {
	dx_simsock **tab; /* by descriptor, less DX_SIM_FD0 */
	int ntab;
	dx_simev **ev; /* a binary heap by time, then by order made */
	int nev, capev;
	uint64_t seq;
	int next_port;
	char **names; /* the names something was bound on */
	int nnames;
	char **hosts; /* every host named, by id less one; 0 is 127.0.0.1 */
	int nhosts;
	int *cut; /* the partitions, as pairs of host ids */
	int ncut;
	dx_simev *held, *held_tail; /* what partitions hold back, in order */
	double reset, partial_read, loss; /* sim.Network.faults */
} dx_simnet = { .next_port = DX_SIM_PORT0 };

static void *dx_sim_alloc(dx_size n) {
	void *p = calloc(1, n);
	if (p == NULL) dx_panic_cstr("out of memory");
	return p;
}

/* A host's id: 0 for 127.0.0.1, and one more than its place in the
 * table for any other, which is added the first time it is named. */
static int dx_sim_host_id(const char *h) {
	if (strcmp(h, "127.0.0.1") == 0) return 0;
	for (int i = 0; i < dx_simnet.nhosts; i++)
		if (strcmp(dx_simnet.hosts[i], h) == 0) return i + 1;
	char **grown = realloc(dx_simnet.hosts, sizeof *grown * (dx_size)(dx_simnet.nhosts + 1));
	if (grown == NULL) dx_panic_cstr("out of memory");
	dx_simnet.hosts = grown;
	if ((dx_simnet.hosts[dx_simnet.nhosts] = strdup(h)) == NULL) dx_panic_cstr("out of memory");
	return ++dx_simnet.nhosts;
}

static const char *dx_sim_host_name(int id) {
	return id == 0 ? "127.0.0.1" : dx_simnet.hosts[id - 1];
}

/* The host the running task is. */
static const char *dx_sim_task_host(void) {
	dx_worker *w = dx_worker_now();
	return dx_sim_host_name(w != NULL && w->current != NULL ? w->current->sim_host : 0);
}

static bool dx_sim_cut(int a, int b) {
	for (int i = 0; i < dx_simnet.ncut; i += 2)
		if ((dx_simnet.cut[i] == a && dx_simnet.cut[i + 1] == b) || (dx_simnet.cut[i] == b && dx_simnet.cut[i + 1] == a)) return true;
	return false;
}

static void dx_ss_unref(dx_simsock *s) {
	if (--s->refs > 0) return;
	if (s->kick) dx_chan_drop(s->kick);
	free(s->backlog);
	free(s->in);
	for (dx_simdgram *d = s->dq; d != NULL;) {
		dx_simdgram *next = d->next;
		dx_str_drop(d->from);
		free(d);
		d = next;
	}
	free(s);
}

/* Something changed that a task waiting on s may want. */
static void dx_ss_kick(dx_simsock *s) {
	if (s == NULL || s->closed) return;
	char one = 1;
	dx_chan_try_send(s->kick, &one);
}

/* Gives s the lowest descriptor free, as a host does. */
static void dx_ss_place(dx_simsock *s) {
	int i = 0;
	while (i < dx_simnet.ntab && dx_simnet.tab[i] != NULL) i++;
	if (i == dx_simnet.ntab) {
		int cap = (dx_simnet.ntab + 1) * 2;
		dx_simsock **grown = realloc(dx_simnet.tab, sizeof *grown * (dx_size)cap);
		if (grown == NULL) dx_panic_cstr("out of memory");
		for (int j = dx_simnet.ntab; j < cap; j++) grown[j] = NULL;
		dx_simnet.tab = grown;
		dx_simnet.ntab = cap;
	}
	dx_simnet.tab[i] = s;
	s->fd = DX_SIM_FD0 + i;
}

/* A socket with one reference, the caller's, and no descriptor. */
static dx_simsock *dx_ss_new(int kind) {
	dx_simsock *s = dx_sim_alloc(sizeof *s);
	s->kind = kind;
	s->refs = 1;
	s->fd = -1;
	s->kick = dx_chan_new(1, 1, NULL);
	return s;
}

static dx_simsock *dx_ss_get(int fd) {
	int i = fd - DX_SIM_FD0;
	if (i < 0 || i >= dx_simnet.ntab) return NULL;
	return dx_simnet.tab[i];
}

/* A latency drawn from the network's stream, within its bounds. */
static int64_t dx_sim_latency(void) {
	int64_t lo = dx_sim.lat_min, hi = dx_sim.lat_max;
	if (hi <= lo) return lo;
	return lo + (int64_t)dx_sim_decide('l', (uint64_t)(hi - lo + 1), dx_rt_splitmix(&dx_sim.net));
}

static bool dx_simev_before(const dx_simev *a, const dx_simev *b) {
	return a->at < b->at || (a->at == b->at && a->seq < b->seq);
}

static void dx_simev_insert(dx_simev *e);

/* Grows the event heap to hold want events: false, the heap as it was,
 * when there is no memory. An event's room is taken before the event
 * and its counts (dx_simev_push), and a heal's before it takes what the
 * partitions held (dx_sim_heal): an insert never grows the heap. Before
 * #2103 an insert doubled the heap's size before the realloc, and a
 * refused one left the heap claiming room it had not, the event and its
 * counts taken (TestAllocSiteRows' simnet.dx). */
static bool dx_simev_reserve(int want) {
	if (want <= dx_simnet.capev) return true;
	int cap = dx_simnet.capev ? dx_simnet.capev * 2 : 64;
	while (cap < want) cap *= 2;
	dx_simev **grown = realloc(dx_simnet.ev, sizeof *grown * (dx_size)cap);
	if (grown == NULL) return false;
	dx_simnet.ev = grown;
	dx_simnet.capev = cap;
	return true;
}

/* An event from host src to host dst, which a partition between the
 * two holds back. */
static dx_simev *dx_simev_push(int64_t at, int kind, dx_simsock *to, dx_simsock *from, const char *src, const char *dst) {
	if (!dx_simev_reserve(dx_simnet.nev + 1)) dx_panic_cstr("out of memory");
	dx_simev *e = dx_sim_alloc(sizeof *e);
	e->at = at;
	e->kind = kind;
	e->to = to;
	e->from = from;
	e->src = dx_sim_host_id(src);
	e->dst = dx_sim_host_id(dst);
	e->seq = dx_simnet.seq++;
	to->refs++;
	if (from) from->refs++;
	dx_simev_insert(e);
	return e;
}

static void dx_simev_insert(dx_simev *e) {
	/* Its room was taken before (dx_simev_reserve). */
	int i = dx_simnet.nev++;
	while (i > 0 && dx_simev_before(e, dx_simnet.ev[(i - 1) / 2])) {
		dx_simnet.ev[i] = dx_simnet.ev[(i - 1) / 2];
		i = (i - 1) / 2;
	}
	dx_simnet.ev[i] = e;
}

static dx_simev *dx_simev_pop(void) {
	dx_simev *top = dx_simnet.ev[0];
	dx_simev *last = dx_simnet.ev[--dx_simnet.nev];
	int i = 0, n = dx_simnet.nev;
	for (;;) {
		int c = 2 * i + 1;
		if (c >= n) break;
		if (c + 1 < n && dx_simev_before(dx_simnet.ev[c + 1], dx_simnet.ev[c])) c++;
		if (!dx_simev_before(dx_simnet.ev[c], last)) break;
		dx_simnet.ev[i] = dx_simnet.ev[c];
		i = c;
	}
	if (n > 0) dx_simnet.ev[i] = last;
	return top;
}

/* When a delivery from s may arrive: after a latency, and not before
 * what s sent earlier. */
static int64_t dx_ss_when(dx_simsock *s) {
	int64_t at = dx_sim.now + dx_sim_latency();
	if (at < s->last) at = s->last;
	s->last = at;
	return at;
}

static void dx_ss_append(dx_simsock *s, const char *p, dx_size n) {
	if (s->in_off > 0 && s->in_off + s->in_len + n > s->in_cap) {
		memmove(s->in, s->in + s->in_off, s->in_len);
		s->in_off = 0;
	}
	if (s->in_len + n > s->in_cap) {
		dx_size cap = s->in_cap ? s->in_cap : 4096;
		while (cap < s->in_len + n) cap *= 2;
		char *grown = realloc(s->in, cap);
		if (grown == NULL) dx_panic_cstr("out of memory");
		s->in = grown;
		s->in_cap = cap;
	}
	memcpy(s->in + s->in_off + s->in_len, p, n);
	s->in_len += n;
}

static void dx_ss_enqueue_dgram(dx_simsock *s, dx_simdgram *d) {
	if (s->closed || s->ndq >= DX_SIM_DGRAMS) {
		/* Nobody to take it, or no room: a datagram is lost. */
		dx_str_drop(d->from);
		free(d);
		return;
	}
	d->next = NULL;
	if (s->dq_tail) s->dq_tail->next = d; else s->dq = d;
	s->dq_tail = d;
	s->ndq++;
	dx_ss_kick(s);
}

static void dx_ss_refuse(dx_simsock *c);

/* ECONNRESET for s from here on, what it holds read first. */
static void dx_ss_reset(dx_simsock *s) {
	s->reset = true;
	dx_ss_kick(s);
}

/* Fires one event, or holds it back while a partition is between its
 * hosts. */
static void dx_simev_fire(dx_simev *e) {
	if (e->src != e->dst && dx_sim_cut(e->src, e->dst)) {
		e->next = NULL;
		if (dx_simnet.held_tail) dx_simnet.held_tail->next = e; else dx_simnet.held = e;
		dx_simnet.held_tail = e;
		return;
	}
	dx_simsock *to = e->to;
	switch (e->kind) {
	case DX_SE_DATA:
		e->from->flight -= e->n;
		if (to->closed || to->reset) break;
		if (dx_simnet.reset > 0 && dx_sim_fault(dx_simnet.reset)) {
			dx_sim_log_fault("reset the connection between %s and %s", dx_sim_host_name(e->src), dx_sim_host_name(e->dst));
			dx_ss_reset(to);
			dx_ss_reset(e->from);
			break;
		}
		dx_ss_append(to, e->data, e->n);
		dx_ss_kick(to);
		break;
	case DX_SE_EOF:
		to->eof = true;
		dx_ss_kick(to);
		break;
	case DX_SE_ARRIVE:
		/* to is the listener, from the end it will accept. */
		if (to->closed || to->nback >= DX_SIM_BACKLOG) {
			dx_ss_refuse(e->from);
			break;
		}
		if (to->nback == to->capback) {
			to->capback = to->capback ? to->capback * 2 : 8;
			dx_simsock **grown = realloc(to->backlog, sizeof *grown * (dx_size)to->capback);
			if (grown == NULL) dx_panic_cstr("out of memory");
			to->backlog = grown;
		}
		to->backlog[to->nback++] = e->from;
		e->from->refs++;
		dx_ss_kick(to);
		/* The dialer hears after another latency: a round trip. */
		if (e->from->peer != NULL) dx_simev_push(dx_ss_when(e->from), DX_SE_CONNECTED, e->from->peer, NULL, dx_sim_host_name(e->dst), dx_sim_host_name(e->src));
		break;
	case DX_SE_CONNECTED:
		to->connected = true;
		dx_ss_kick(to);
		break;
	case DX_SE_DGRAM:
		dx_ss_enqueue_dgram(to, e->dg);
		e->dg = NULL;
		break;
	}
	dx_ss_unref(to);
	if (e->from) dx_ss_unref(e->from);
	if (e->dg != NULL) {
		dx_str_drop(e->dg->from);
		free(e->dg);
	}
	free(e->data);
	free(e);
}

/* sim.Network.partition: what is delivered between hosts a and b, both
 * ways, is held back from here on. */
static void dx_sim_partition(const char *a, const char *b) {
	int x = dx_sim_host_id(a), y = dx_sim_host_id(b);
	if (x == y || dx_sim_cut(x, y)) return;
	int *grown = realloc(dx_simnet.cut, sizeof *grown * (dx_size)(dx_simnet.ncut + 2));
	if (grown == NULL) dx_panic_cstr("out of memory");
	dx_simnet.cut = grown;
	dx_simnet.cut[dx_simnet.ncut++] = x;
	dx_simnet.cut[dx_simnet.ncut++] = y;
}

/* sim.Network.heal: every partition ends, and what they held back is
 * delivered now, in the order it was sent: each keeps its place in
 * the order events were made, which is before anything sent since. */
static void dx_sim_heal(void) {
	int n = 0;
	for (dx_simev *h = dx_simnet.held; h != NULL; h = h->next) n++;
	/* Room for all of them first: a refusal leaves the partitions and
	 * what they hold as they were. */
	if (!dx_simev_reserve(dx_simnet.nev + n)) dx_panic_cstr("out of memory");
	dx_simnet.ncut = 0;
	dx_simev *e = dx_simnet.held;
	dx_simnet.held = dx_simnet.held_tail = NULL;
	while (e != NULL) {
		dx_simev *next = e->next;
		if (e->at < dx_sim.now) e->at = dx_sim.now;
		dx_simev_insert(e);
		e = next;
	}
}

/* The scheduler's: fires every event whose time has come. */
static void dx_sim_net_fire(void) {
	while (dx_simnet.nev > 0 && dx_simnet.ev[0]->at <= dx_sim.now) dx_simev_fire(dx_simev_pop());
}

/* The time of the first event, if there is one. */
static bool dx_sim_net_next(int64_t *at) {
	if (dx_simnet.nev == 0) return false;
	*at = dx_simnet.ev[0]->at;
	return true;
}

/* An address, parsed as the hosted dx_resolve_all reads one: "host:port",
 * an IPv6 address in brackets, an empty host for every interface, a
 * decimal port of 0 to 65535 or none for 0. The host is an address,
 * written as the system writes it, or a name. */
typedef struct {
	char host[256];
	int port;
	bool v6, name, wild;
} dx_simaddr;

static int dx_sim_parse(dx_string addr, dx_simaddr *a) {
	memset(a, 0, sizeof *a);
	if (memchr(dx_str_data(addr), 0, addr.len) != NULL || addr.len >= 300) return EINVAL;
	char s[300];
	memcpy(s, dx_str_data(addr), addr.len);
	s[addr.len] = 0;
	char *host;
	const char *port;
	bool v6 = s[0] == '[';
	if (v6) {
		char *end = strchr(s, ']');
		if (end == NULL || end[1] != ':' || strchr(end + 2, ':') != NULL) return EINVAL;
		*end = 0;
		host = s + 1;
		port = end + 2;
	} else {
		char *colon = strrchr(s, ':');
		if (colon == NULL || strchr(s, ':') != colon) return EINVAL;
		*colon = 0;
		host = s[0] ? s : (char *)"0.0.0.0";
		port = colon + 1;
	}
	size_t nd = strspn(port, "0123456789");
	if (port[nd] != 0 || nd > 5 || atoi(port) > 65535) return EINVAL;
	/* As dx_resolve_all: a host that ends in a number is an address. */
	if (!v6 && s[0] != 0 && dx_check_ipv4_literal(host) != 0) return EINVAL;
	a->port = atoi(port);
	unsigned char bin[16];
	if (v6) {
		if (inet_pton(AF_INET6, host, bin) != 1) return EINVAL;
		inet_ntop(AF_INET6, bin, a->host, sizeof a->host);
		a->v6 = true;
	} else if (inet_pton(AF_INET, host, bin) == 1) {
		inet_ntop(AF_INET, bin, a->host, sizeof a->host);
	} else {
		if (strlen(host) >= sizeof a->host) return EINVAL;
		strcpy(a->host, host);
		a->name = true;
	}
	a->wild = strcmp(a->host, "0.0.0.0") == 0 || strcmp(a->host, "::") == 0;
	return 0;
}

static bool dx_sim_known(const char *name) {
	for (int i = 0; i < dx_simnet.nnames; i++)
		if (strcmp(dx_simnet.names[i], name) == 0) return true;
	return false;
}

static void dx_sim_register(const char *name) {
	if (dx_sim_known(name)) return;
	char **grown = realloc(dx_simnet.names, sizeof *grown * (dx_size)(dx_simnet.nnames + 1));
	if (grown == NULL) dx_panic_cstr("out of memory");
	dx_simnet.names = grown;
	dx_simnet.names[dx_simnet.nnames] = strdup(name);
	if (dx_simnet.names[dx_simnet.nnames] == NULL) dx_panic_cstr("out of memory");
	dx_simnet.nnames++;
}

/* The open socket of kind bound to host:port: on that host, or on
 * every interface. */
static dx_simsock *dx_sim_find(int kind, const char *host, int port, bool exact) {
	dx_simsock *wild = NULL;
	for (int i = 0; i < dx_simnet.ntab; i++) {
		dx_simsock *s = dx_simnet.tab[i];
		if (s == NULL || s->kind != kind || s->closed || s->port != port) continue;
		if (strcmp(s->host, host) == 0) return s;
		if (s->wild && wild == NULL) wild = s;
	}
	return exact ? NULL : wild;
}

static bool dx_sim_port_used(int kind, int port) {
	for (int i = 0; i < dx_simnet.ntab; i++) {
		dx_simsock *s = dx_simnet.tab[i];
		if (s != NULL && s->kind == kind && !s->closed && s->port == port) return true;
	}
	return false;
}

/* Binds s to a, a port of 0 being the next free one from DX_SIM_PORT0,
 * the same in every run. */
static int dx_sim_bind(dx_simsock *s, dx_simaddr *a) {
	/* Every interface of a task's host is that host: the main task's,
	 * 127.0.0.1, has them all. */
	const char *me = dx_sim_task_host();
	if (a->wild && strcmp(me, "127.0.0.1") != 0) {
		strcpy(a->host, me);
		a->wild = false;
		a->v6 = strchr(me, ':') != NULL;
		a->name = !a->v6 && strspn(me, "0123456789.") != strlen(me);
	}
	int port = a->port;
	if (port == 0) {
		for (int tries = 0;; tries++) {
			if (tries > 65535 - DX_SIM_PORT0) return EADDRINUSE;
			port = dx_simnet.next_port++;
			if (dx_simnet.next_port > 65535) dx_simnet.next_port = DX_SIM_PORT0;
			if (!dx_sim_port_used(s->kind, port)) break;
		}
	} else {
		/* One socket per address, and one on every interface per port. */
		dx_simsock *other = dx_sim_find(s->kind, a->host, port, true);
		if (other == NULL && a->wild) {
			for (int i = 0; i < dx_simnet.ntab; i++) {
				dx_simsock *x = dx_simnet.tab[i];
				if (x != NULL && x != s && x->kind == s->kind && !x->closed && x->port == port && x->wild) other = x;
			}
		}
		if (other != NULL && other != s) return EADDRINUSE;
	}
	strcpy(s->host, a->host);
	s->port = port;
	s->v6 = a->v6;
	s->wild = a->wild;
	if (a->name) dx_sim_register(a->host);
	return 0;
}

static dx_string dx_sim_format(const char *host, bool v6, int port) {
	char out[300];
	int n = snprintf(out, sizeof out, v6 ? "[%s]:%d" : "%s:%d", host, port);
	return dx_str_from(out, (dx_size)n);
}

/* The hosts a dial or a datagram to a tries, in order: none when a
 * names what nobody bound (ENOENT). */
static int dx_sim_hosts(dx_simaddr *a, const char *hosts[2]) {
	if (a->name && strcmp(a->host, "localhost") == 0) {
		/* A task's own host, or the loopback's two addresses. */
		const char *me = dx_sim_task_host();
		if (strcmp(me, "127.0.0.1") != 0) {
			hosts[0] = me;
			return 1;
		}
		hosts[0] = "127.0.0.1";
		hosts[1] = "::1";
		return 2;
	}
	if (a->name && !dx_sim_known(a->host)) return 0;
	hosts[0] = a->host;
	return 1;
}

/* Waits for s to change, or for stop to fire, or with none the task's
 * scope: ECANCELED then. Only that stop is watched, as dx_wait_fd_or
 * does: a select would watch the scope's stop too and, once it fired,
 * answer as if s had changed, and the caller would spin. The caller
 * holds a reference to s across the wait. */
static int dx_ss_wait(dx_simsock *s, dx_chan *stop) {
	if (stop == NULL) stop = dx_task_stop();
	if (dx_stop_fired(stop)) return ECANCELED;
	char got;
	dx_sel_case kick = { s->kick, 0, &got, false };
	return dx_select_in(&kick, 1, false, stop) == 1 ? ECANCELED : 0;
}

static int dx_sim_listen(dx_string addr, int *fd_out) {
	DX_SIM_OFF("use the simulated network");
	dx_simaddr a;
	int e = dx_sim_parse(addr, &a);
	if (e) return e;
	dx_simsock *s = dx_ss_new(DX_SS_LISTEN);
	dx_ss_place(s);
	if ((e = dx_sim_bind(s, &a)) != 0) {
		dx_sim_close(s->fd);
		return e;
	}
	*fd_out = s->fd;
	return 0;
}

static int dx_sim_accept(int lfd, int *fd_out, dx_chan *stop) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *l = dx_ss_get(lfd);
	if (l == NULL || l->kind != DX_SS_LISTEN) return EBADF;
	l->refs++;
	int e = 0;
	for (;;) {
		if (l->closed) {
			e = EBADF;
			break;
		}
		if (l->nback > 0) {
			dx_simsock *c = l->backlog[0];
			memmove(&l->backlog[0], &l->backlog[1], sizeof *l->backlog * (dx_size)(l->nback - 1));
			l->nback--;
			if (l->nback > 0) dx_ss_kick(l);
			/* The backlog's reference is the table's now. */
			dx_ss_place(c);
			*fd_out = c->fd;
			break;
		}
		if ((e = dx_ss_wait(l, stop)) != 0) break;
	}
	dx_ss_unref(l);
	return e;
}

/* c, an end that was never accepted, is let go, and its dialer is
 * reset: what a host says when the listener went away. */
static void dx_ss_refuse(dx_simsock *c) {
	c->closed = true;
	dx_simsock *dialer = c->peer;
	if (dialer == NULL) return;
	c->peer = NULL;
	dialer->reset = true;
	dx_ss_kick(dialer);
	dx_ss_unref(dialer);
}

/* net.lookup under the simulator: the hosts a dial of addr tries
 * (dx_sim_hosts), "localhost" being the task's own host, encoded as
 * dx_rt_lookup encodes them; a host that is a name the simulator knows
 * and not an address has no bytes to give, and is left out. ENOENT when
 * none is left, as dial has it for a name nobody bound. */
static int dx_sim_lookup(dx_string addr, dx_string *out) {
	DX_SIM_OFF("use the simulated network");
	dx_simaddr a;
	int e = dx_sim_parse(addr, &a);
	if (e) return e;
	const char *hosts[2];
	int nh = dx_sim_hosts(&a, hosts);
	dx_sb sb = dx_sb_new();
	for (int i = 0; i < nh; i++) {
		unsigned char b[16];
		int n = 0;
		if (inet_pton(AF_INET, hosts[i], b) == 1) n = 4;
		else if (inet_pton(AF_INET6, hosts[i], b) == 1) n = 16;
		if (n == 0) continue;
		dx_sb_push_byte(&sb, (char)n);
		for (int j = 0; j < n; j++) dx_sb_push_byte(&sb, (char)b[j]);
	}
	if (sb.len == 0) {
		free(sb.data);
		return ENOENT;
	}
	*out = dx_sb_into_string(&sb);
	return 0;
}

static int dx_sim_dial(dx_string addr, int *fd_out, dx_chan *stop) {
	DX_SIM_OFF("use the simulated network");
	dx_simaddr a;
	int e = dx_sim_parse(addr, &a);
	if (e) return e;
	const char *hosts[2];
	int nh = dx_sim_hosts(&a, hosts);
	if (nh == 0) return ENOENT;
	dx_simsock *l = NULL;
	const char *host = NULL;
	for (int i = 0; i < nh && l == NULL; i++) {
		l = dx_sim_find(DX_SS_LISTEN, hosts[i], a.port, false);
		host = hosts[i];
	}
	if (l == NULL) return ECONNREFUSED;
	dx_simsock *c = dx_ss_new(DX_SS_CONN);
	dx_ss_place(c);
	/* The accepted end has no descriptor until it is accepted. */
	dx_simsock *srv = dx_ss_new(DX_SS_CONN);
	bool v6 = strchr(host, ':') != NULL;
	strcpy(srv->host, host);
	srv->port = a.port;
	srv->v6 = v6;
	/* The dialer is the task's host, or the loopback of the dialed
	 * address's family. */
	const char *me = dx_sim_task_host();
	if (strcmp(me, "127.0.0.1") == 0 && v6) me = "::1";
	strcpy(c->host, me);
	c->v6 = strchr(me, ':') != NULL;
	c->port = dx_simnet.next_port++;
	if (dx_simnet.next_port > 65535) dx_simnet.next_port = DX_SIM_PORT0;
	c->peer = srv;
	srv->peer = c;
	srv->refs++;
	c->refs++;
	/* The connection reaches the listener after a latency, and the
	 * listener's answer the dialer after another (DX_SE_CONNECTED): a
	 * round trip, which a partition between the two holds back. What
	 * either end writes meanwhile follows. */
	int64_t at = dx_ss_when(c);
	srv->last = at;
	dx_simev_push(at, DX_SE_ARRIVE, l, srv, c->host, srv->host);
	dx_ss_unref(srv);
	for (;;) {
		if (c->reset) {
			e = ECONNREFUSED;
			break;
		}
		if (c->connected) break;
		if ((e = dx_ss_wait(c, stop)) != 0) break;
	}
	if (e != 0) {
		dx_sim_close(c->fd);
		return e;
	}
	*fd_out = c->fd;
	return 0;
}

static int dx_sim_read(int fd, dx_size max, dx_string *out, dx_chan *stop) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL || s->kind != DX_SS_CONN) return EBADF;
	if (max == 0) {
		*out = dx_str_from("", 0);
		return 0;
	}
	s->refs++;
	int e = 0;
	for (;;) {
		if (s->closed) {
			e = EBADF;
			break;
		}
		if (s->in_len > 0) {
			dx_size n = s->in_len < max ? s->in_len : max;
			if (n > 1 && dx_simnet.partial_read > 0 && dx_sim_fault(dx_simnet.partial_read)) {
				dx_size k = 1 + (dx_size)dx_sim_fault_arg((uint64_t)(n - 1));
				dx_sim_log_fault("a read on %s:%d returned %zu of %zu bytes", s->host, s->port, (size_t)k, (size_t)n);
				n = k;
			}
			*out = dx_str_from(s->in + s->in_off, n);
			s->in_off += n;
			s->in_len -= n;
			if (s->in_len == 0) s->in_off = 0;
			else dx_ss_kick(s);
			/* Room for the peer to write into. */
			if (s->peer != NULL) dx_ss_kick(s->peer);
			break;
		}
		if (s->reset) {
			e = ECONNRESET;
			break;
		}
		if (s->eof) {
			*out = dx_str_from("", 0);
			dx_ss_kick(s);
			break;
		}
		if ((e = dx_ss_wait(s, stop)) != 0) break;
	}
	dx_ss_unref(s);
	return e;
}

static int dx_sim_write(int fd, dx_string data, dx_chan *stop) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL || s->kind != DX_SS_CONN) return EBADF;
	const char *p = dx_str_data(data);
	dx_size left = data.len;
	s->refs++;
	int e = 0;
	while (left > 0) {
		dx_simsock *peer = s->peer;
		if (s->closed) {
			e = EBADF;
			break;
		}
		if (s->reset) {
			e = ECONNRESET;
			break;
		}
		if (s->shut || ((peer == NULL || peer->closed) && s->orphan)) {
			e = EPIPE;
			break;
		}
		if (peer == NULL || peer->closed) {
			/* As on a host, the first write after the peer closed is
			 * taken and lost, and the next fails. */
			s->orphan = true;
			break;
		}
		dx_size used = s->flight + peer->in_len;
		dx_size room = used < DX_SIM_WINDOW ? DX_SIM_WINDOW - used : 0;
		if (room == 0) {
			if ((e = dx_ss_wait(s, stop)) != 0) break;
			continue;
		}
		dx_size n = left < room ? left : room;
		if (n > DX_SIM_SEGMENT) n = DX_SIM_SEGMENT;
		dx_simev *ev = dx_simev_push(dx_ss_when(s), DX_SE_DATA, peer, s, s->host, peer->host);
		ev->data = malloc(n);
		if (ev->data == NULL) dx_panic_cstr("out of memory");
		memcpy(ev->data, p, n);
		ev->n = n;
		s->flight += n;
		p += n;
		left -= n;
	}
	/* Another writer may have room left. */
	if (e == 0) dx_ss_kick(s);
	dx_ss_unref(s);
	return e;
}

/* The end of what s sends, after what it sent. */
static void dx_ss_send_eof(dx_simsock *s) {
	if (s->shut) return;
	s->shut = true;
	if (s->peer != NULL && !s->peer->closed) dx_simev_push(dx_ss_when(s), DX_SE_EOF, s->peer, NULL, s->host, s->peer->host);
}

static void dx_sim_close_write(int fd) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL || s->kind != DX_SS_CONN) return;
	dx_ss_send_eof(s);
}

/* Closes s, which is in no table any more: what is on the way still
 * arrives, and then the end; a waiter on s is woken and finds it closed. */
static void dx_ss_close(dx_simsock *s) {
	if (s->kind == DX_SS_CONN) {
		dx_ss_send_eof(s);
		if (s->peer != NULL) {
			dx_simsock *peer = s->peer;
			s->peer = NULL;
			dx_ss_kick(peer); /* a writer waiting for room finds nobody */
			dx_ss_unref(peer);
		}
	}
	if (s->kind == DX_SS_LISTEN) {
		/* Those that arrived and were never accepted are reset. */
		for (int i = 0; i < s->nback; i++) {
			dx_ss_refuse(s->backlog[i]);
			dx_ss_unref(s->backlog[i]);
		}
		s->nback = 0;
	}
	s->closed = true;
	dx_chan_close(s->kick);
	dx_ss_unref(s);
}

static void dx_sim_close(int fd) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL) return;
	dx_simnet.tab[fd - DX_SIM_FD0] = NULL;
	dx_ss_close(s);
}

static dx_string dx_sim_local_addr(int fd) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL) return dx_str_from("", 0);
	return dx_sim_format(s->host, s->v6, s->port);
}

static int dx_sim_bind_udp(dx_string addr, int *fd_out) {
	DX_SIM_OFF("use the simulated network");
	dx_simaddr a;
	int e = dx_sim_parse(addr, &a);
	if (e) return e;
	dx_simsock *s = dx_ss_new(DX_SS_UDP);
	dx_ss_place(s);
	if ((e = dx_sim_bind(s, &a)) != 0) {
		dx_sim_close(s->fd);
		return e;
	}
	*fd_out = s->fd;
	return 0;
}

/* A datagram reaches the socket bound to addr after a latency, each on
 * its own, so two may arrive in either order; one that nobody is bound
 * to receive is lost, as on a host. */
static int dx_sim_send_to(int fd, dx_string data, dx_string addr) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL || s->kind != DX_SS_UDP) return EBADF;
	dx_simaddr a;
	int e = dx_sim_parse(addr, &a);
	if (e) return e;
	const char *hosts[2];
	int nh = dx_sim_hosts(&a, hosts);
	if (nh == 0) return ENOENT;
	dx_simsock *to = NULL;
	const char *dst = NULL;
	for (int i = 0; i < nh && to == NULL; i++) {
		to = dx_sim_find(DX_SS_UDP, hosts[i], a.port, false);
		dst = hosts[i];
	}
	if (to == NULL) return 0;
	/* A datagram the network loses on its way, at the rate of
	 * sim.NetFaults.loss: sent, as far as the sender knows. */
	if (dx_simnet.loss > 0 && dx_sim_fault(dx_simnet.loss)) {
		dx_sim_log_fault("a datagram of %zu bytes to %s:%d lost", (size_t)data.len, dst, a.port);
		return 0;
	}
	dx_simdgram *d = malloc(sizeof *d + data.len);
	if (d == NULL) dx_panic_cstr("out of memory");
	d->next = NULL;
	d->n = data.len;
	memcpy(d->data, dx_str_data(data), data.len);
	/* From every interface, a datagram comes from the loopback. */
	const char *from = s->host;
	if (s->wild) from = s->v6 ? "::1" : "127.0.0.1";
	d->from = dx_sim_format(from, s->v6, s->port);
	dx_simev *ev = dx_simev_push(dx_sim.now + dx_sim_latency(), DX_SE_DGRAM, to, NULL, from, dst);
	ev->dg = d;
	return 0;
}

static int dx_sim_recv_from(int fd, dx_size max, dx_string *out, dx_string *from, dx_chan *stop) {
	DX_SIM_OFF("use the simulated network");
	dx_simsock *s = dx_ss_get(fd);
	if (s == NULL || s->kind != DX_SS_UDP) return EBADF;
	if (max == 0) max = 1;
	s->refs++;
	int e = 0;
	for (;;) {
		if (s->closed) {
			e = EBADF;
			break;
		}
		if (s->dq != NULL) {
			dx_simdgram *d = s->dq;
			s->dq = d->next;
			if (s->dq == NULL) s->dq_tail = NULL;
			s->ndq--;
			if (s->dq != NULL) dx_ss_kick(s);
			*out = dx_str_from(d->data, d->n < max ? d->n : max);
			*from = d->from;
			free(d);
			break;
		}
		if ((e = dx_ss_wait(s, stop)) != 0) break;
	}
	dx_ss_unref(s);
	return e;
}

/* A host's name as sim.host and sim.Network.partition take it: a name,
 * or an address written as the system writes it. */
static void dx_sim_host_arg(dx_string name, char out[256], const char *what) {
	if (name.len == 0 || name.len >= 256 || memchr(dx_str_data(name), 0, name.len) != NULL || memchr(dx_str_data(name), ':', name.len) != NULL) {
		static char msg[512];
		snprintf(msg, sizeof msg, "%s: \"%.*s\" is not a host; give a name (\"a\") or an IPv4 address (\"10.0.0.1\")", what, (int)(name.len < 200 ? name.len : 200), dx_str_data(name));
		dx_panic_cstr(msg);
	}
	memcpy(out, dx_str_data(name), name.len);
	out[name.len] = 0;
	unsigned char bin[4];
	if (inet_pton(AF_INET, out, bin) == 1) inet_ntop(AF_INET, bin, out, 256);
}

/* The runtime's side of runtime/sim. */
void dx_rt_sim_latency(int64_t lo, int64_t hi) {
	DX_SIM_OFF("change the simulation");
	if (lo < 0) lo = 0;
	if (hi < lo) hi = lo;
	dx_sim.lat_min = lo;
	dx_sim.lat_max = hi;
}

void dx_rt_sim_net_faults(double reset, double partial_read, double loss) {
	DX_SIM_OFF("change the simulation");
	dx_simnet.reset = reset;
	dx_simnet.partial_read = partial_read;
	dx_simnet.loss = loss;
}

void dx_rt_sim_partition(dx_string a, dx_string b) {
	DX_SIM_OFF("change the simulation");
	char x[256], y[256];
	dx_sim_host_arg(a, x, "sim.Network.partition");
	dx_sim_host_arg(b, y, "sim.Network.partition");
	dx_sim_partition(x, y);
}

void dx_rt_sim_heal(void) {
	DX_SIM_OFF("change the simulation");
	dx_sim_heal();
}

/* sim.host: the running task is host name from here on, and what it
 * spawns too; the host it was is returned, for sim_host_leave. */
dx_int dx_rt_sim_host_enter(dx_string name) {
	DX_SIM_OFF("change the simulation");
	char h[256];
	dx_sim_host_arg(name, h, "sim.host");
	if (strspn(h, "0123456789.") != strlen(h)) dx_sim_register(h);
	dx_task *t = dx_current();
	int old = t->sim_host;
	t->sim_host = dx_sim_host_id(h);
	return old;
}

void dx_rt_sim_host_leave(dx_int old) { dx_current()->sim_host = (int)old; }
#else
/* Outside the simulator the network is the host's: its latencies, its
 * faults and its hosts are its own. */
void dx_rt_sim_latency(int64_t lo, int64_t hi) {
	DX_UNUSED(lo);
	DX_UNUSED(hi);
}
void dx_rt_sim_net_faults(double reset, double partial_read, double loss) {
	DX_UNUSED(reset);
	DX_UNUSED(partial_read);
	DX_UNUSED(loss);
}
void dx_rt_sim_partition(dx_string a, dx_string b) {
	DX_UNUSED(a);
	DX_UNUSED(b);
}
void dx_rt_sim_heal(void) {}
dx_int dx_rt_sim_host_enter(dx_string name) {
	DX_UNUSED(name);
	return 0;
}
void dx_rt_sim_host_leave(dx_int old) { DX_UNUSED(old); }
#endif /* DX_SIM */


/* The cycle collector is the core's (deox_core.c); its roots are the
 * current task's. */
dx_roots *dx_current_roots(void) { return &dx_current()->gc; }

/* ------------------------------------------------------------------ */
/* Timers                                                              */

static pthread_mutex_t dx_timer_mu = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t dx_timer_cv = PTHREAD_COND_INITIALIZER;
/* The timers, a binary heap by deadline under dx_timer_mu: a hundred
 * thousand tasks asleep cost a push seventeen steps, and one that is
 * woken early (dx_sleep_or) is taken out from where it is. */
static dx_timer **dx_timers;
static int dx_ntimers, dx_ctimers;

static void dx_timer_place(dx_timer *t, int i) {
	dx_timers[i] = t;
	t->at = i;
}

static void dx_timer_up(int i) {
	dx_timer *t = dx_timers[i];
	while (i > 0 && dx_timers[(i - 1) / 2]->deadline > t->deadline) {
		dx_timer_place(dx_timers[(i - 1) / 2], i);
		i = (i - 1) / 2;
	}
	dx_timer_place(t, i);
}

static void dx_timer_down(int i) {
	dx_timer *t = dx_timers[i];
	for (;;) {
		int c = 2 * i + 1;
		if (c >= dx_ntimers) break;
		if (c + 1 < dx_ntimers && dx_timers[c + 1]->deadline < dx_timers[c]->deadline) c++;
		if (dx_timers[c]->deadline >= t->deadline) break;
		dx_timer_place(dx_timers[c], i);
		i = c;
	}
	dx_timer_place(t, i);
}

/* Adds t: 1 when it is now the first to fire, 0 when not, and -1 when
 * the heap cannot grow, t not added and dx_timer_mu still held, for a
 * caller that has more to give back before its panic (dx_sleep_on). */
static int dx_timer_try_push(dx_timer *t) {
	if (dx_ntimers == dx_ctimers) {
		int cap = dx_ctimers ? dx_ctimers * 2 : 64;
		dx_timer **grown = realloc(dx_timers, sizeof(dx_timer *) * (dx_size)cap);
		if (grown == NULL) return -1;
		dx_timers = grown;
		dx_ctimers = cap;
	}
	dx_timers[dx_ntimers] = t;
	t->at = dx_ntimers++;
	dx_timer_up(t->at);
	return t->at == 0;
}

/* Adds t; true when it is now the first to fire. Every caller holds
 * dx_timer_mu, which out of memory lets go before the panic: a drop on
 * the panic's way out may sleep (#2103, TestAllocSiteRows). */
static bool dx_timer_push(dx_timer *t) {
	int r = dx_timer_try_push(t);
	if (r < 0) {
		pthread_mutex_unlock(&dx_timer_mu);
		dx_panic_cstr("out of memory");
	}
	return r;
}

/* Takes t out, wherever it is. */
static void dx_timer_remove(dx_timer *t) {
	int i = t->at;
	if (i < 0) return;
	t->at = -1;
	dx_timer *last = dx_timers[--dx_ntimers];
	if (last == t) return;
	dx_timer_place(last, i);
	dx_timer_up(i);
	dx_timer_down(last->at);
}

#ifdef DX_SIM
/* The virtual clock (docs/simulation.md, step 2). It starts at the
 * same instant in every run, 2025-01-01T00:00:00Z, which is the wall
 * clock's reading and the monotonic clock's alike, and moves only when
 * every task waits: the scheduler then sets it to the first sleeper's
 * deadline (dx_sim_wait_timer). Compute does not move it, so a task
 * that waits for it to change without parking would spin for ever: the
 * reads by tasks are counted, the count starts again whenever a task
 * parks, and past DX_SIM_CLOCK_READS the run panics saying so. The
 * runtime's own reads (a sleep's deadline, the scheduler's) are not
 * counted. */
static void dx_sim_clock_read(void) {
	dx_worker *w = dx_cur_worker;
	if (w == NULL || w->current == NULL) return;
	if (++dx_sim.reads <= DX_SIM_CLOCK_READS) return;
	static char msg[256];
	snprintf(msg, sizeof msg, "this task reads the clock %d times without parking; under simulation time moves only when every task waits: sleep, or wait on a channel or a timer (DEOX_SCHED=%llu)", DX_SIM_CLOCK_READS, (unsigned long long)dx_sim.seed);
	dx_panic_cstr(msg);
}

int64_t dx_now_ns(void) {
	DX_SIM_OFF("read the simulated clock");
	dx_sim_clock_read();
	return dx_sim.now;
}

int64_t dx_unix_ns(void) {
	DX_SIM_OFF("read the simulated clock");
	dx_sim_clock_read();
	return dx_sim.now;
}

/* The clock as the runtime reads it for itself: not counted. */
#define DX_TIMER_NOW() dx_sim.now
#else
int64_t dx_now_ns(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

int64_t dx_unix_ns(void) {
	struct timespec ts;
	clock_gettime(CLOCK_REALTIME, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

#define DX_TIMER_NOW() dx_now_ns()
#endif

/* The timer thread readies tasks whose deadline has passed. A sleeping
 * task registers and parks under dx_timer_mu, released once it is off
 * its stack, the same discipline as channels and the poller. */
static bool dx_timer_claim(dx_timer *t) {
	if (t->sel == NULL) return true;
	int expected = 0;
	if (!__atomic_compare_exchange_n(&t->sel->fired, &expected, 1, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE)) return false;
	t->sel->index = 0;
	return true;
}

static __thread bool dx_on_timer_thread;

/* Lets go of one count of a channel timer, under dx_timer_mu; the last
 * frees it, and returns its channel for the caller to drop once the
 * lock is released, else NULL. */
static dx_chan *dx_timer_unref(dx_timer *t) {
	if (--t->refs > 0) return NULL;
	dx_chan *ch = t->ch;
	free(t);
	return ch;
}

/* Fires t, which was just taken out of the heap, under dx_timer_mu: a
 * sleeper is readied; a channel timer sends its unit with the lock
 * released, since a send takes the channel's lock, which is taken
 * before dx_timer_mu elsewhere, then goes back in the heap a period on
 * unless it was stopped meanwhile. */
static void dx_timer_fire(dx_timer *t, int64_t now) {
	if (t->scope != NULL) {
		dx_scope *s = t->scope;
		free(t);
		pthread_mutex_unlock(&dx_timer_mu);
		(void)dx_scope_cancel(s, 2);
		dx_scope_drop(s);
		pthread_mutex_lock(&dx_timer_mu);
		return;
	}
	if (t->ch == NULL) {
		/* A sleep that a channel ended first is left to its task. */
		if (dx_timer_claim(t)) dx_ready(t->task);
		return;
	}
	dx_chan *ch = t->ch;
	pthread_mutex_unlock(&dx_timer_mu);
	char unit[16] = { 0 };
	(void)dx_chan_try_send(ch, unit);
	pthread_mutex_lock(&dx_timer_mu);
	if (t->period > 0 && !t->stopped) {
		t->deadline += t->period;
		/* A tick that is late by more than a period is skipped. */
		if (t->deadline <= now) t->deadline = now + t->period;
		(void)dx_timer_push(t);
		return;
	}
	dx_chan *last = dx_timer_unref(t);
	if (last != NULL) {
		pthread_mutex_unlock(&dx_timer_mu);
		dx_chan_drop(last);
		pthread_mutex_lock(&dx_timer_mu);
	}
}

/* Asks the monitor to look: work was queued and no worker is idle. Once
 * it is looking it keeps on for as long as that is so, and this is a
 * load. */
static void dx_mon_kick(void) {
	if (atomic_load(&dx_mon.armed)) return;
	if (atomic_exchange(&dx_mon.armed, 1)) return;
	atomic_store(&dx_mon.kicked, 1);
	/* The timer thread readies under dx_timer_mu, and sees the kick
	 * before it waits again. */
	if (dx_on_timer_thread) return;
	pthread_mutex_lock(&dx_timer_mu);
	pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_unlock(&dx_timer_mu);
}

/* Deadlocks (SPEC §11.16): the program is ended, as a panic ends it,
 * when every task waits on another and nothing outside the tasks can
 * wake one. This is a proof, not a guess: whatever the check cannot see
 * keeps it silent. The ways a parked task is woken are these, and each
 * is read below:
 *
 *   another task                  every worker waiting on dx_sched.cv,
 *                                 every queue empty, and no worker left
 *                                 idle meanwhile (dx_sched.gen); a
 *                                 worker counted idle that is not yet
 *                                 waiting is in its last look and may
 *                                 hold a task no queue shows, and the
 *                                 check is made again later
 *   a task back from C            no thread in a foreign call: every
 *                                 worker thread idle or spare
 *   the timer thread              no timer armed (a sleep, time.after, a
 *                                 Ticker, a scope's deadline); the check
 *                                 runs on that thread, so none is firing
 *   the poller                    no task waits on a descriptor (sockets,
 *                                 pipes, stdin, a child's pidfd, the
 *                                 signal pipe), read under dx_poll_mu,
 *                                 which the poller readies under
 *   the resolver's threads        none left (dx_dns.threads)
 *   the program's first thread    asleep, with nothing for it
 *   a thread of C's own           never, once a unit gave C a way in
 *                                 (dx_note_c_faces)
 *   a signal                      never, once the program asked for one
 *                                 (os.notify, dx_signals_heard), on every
 *                                 platform
 *
 * The invariant. A task made runnable is somewhere until a worker runs
 * it, and the check must see it wherever it is. Each place, and what
 * the check reads that rules it out (every count under its lock):
 *
 *   the global queue              dx_sched.head, under dx_sched.mu
 *   a worker's ring               p->tail != p->head, under p->mu
 *   a worker's next slot          p->runnext
 *   a proc in a foreign call      p->status
 *   a worker's hand: after any    the worker is not idle (dx_sched.idle
 *     take (its own slot or       < nworkers), or it is counted idle and
 *     ring, the global queue, a   is in its last look or its grace look,
 *     steal of a ring or a slot)  outside dx_sched.mu, and not waiting:
 *                                 dx_sched.waiting < nworkers. A worker
 *                                 enters and leaves the wait on cv only
 *                                 under dx_sched.mu, and leaves it with
 *                                 idle-- and gen++ in that same hold
 *   a thief's other half          dx_steal's took[]: its thief's hand
 *   a full ring's half moved      dx_local_push's moved[]: pushed by a
 *     to the global queue         running task, so its worker is not idle
 *   a next slot's task displaced  dx_ready's old: readied by a running
 *                                 task, the same
 *   the timer thread's hand       none during the check, which runs on
 *                                 that thread between fires
 *   the poller's hand             none: it readies under dx_poll_mu,
 *                                 which the check takes
 *   a thread back from C          counted in dx_mon.nthreads, neither
 *                                 idle nor a spare
 *   the first thread              dx_host.head and woken, under
 *                                 dx_host.mu, with dx_host.gen read twice
 *   a wake-up sent, not taken     dx_sched.wakes; a spinning worker,
 *                                 dx_sched.spinning
 *   the timer heap                dx_ntimers == 0, read by the caller
 *                                 under dx_timer_mu, which is held until
 *                                 the first read of dx_sched.gen: inside
 *                                 the generation's window
 *
 * Each is read under its lock in turn; dx_sched.gen read first and last
 * says no worker left the wait between. A worker counted idle and not
 * waiting makes the check look again after the delay. Built with
 * -DDX_DL_INJECT, every hand-off above that a thread can hold across a
 * lock pauses at random (DX_HANDOFF), and TestDeadlock runs a busy
 * program so on two and three workers: none may be reported.
 *
 * A new way to park or to wake a task from outside the tasks registers
 * here: a condition in dx_dl_check that holds only while nothing of it
 * is pending, read under the lock its waker readies under. A new place
 * where a runnable task can be outside a queue registers in the
 * invariant above, with its DX_HANDOFF.
 *
 * The check costs the tasks nothing: the last worker to go idle asks
 * for it (dx_dl_kick), and it runs on the timer thread a moment later,
 * once for any number of asks meanwhile. Under simulation, and in a
 * library, whose host may call in, there is none. */
static _Atomic int dx_c_faces;
void dx_note_c_faces(void) { atomic_store(&dx_c_faces, 1); }

/* Set for good by the first os.notify, on every platform: a signal may
 * come at any time, and where it comes in on a thread of the system's
 * own (a console handler on Windows) no wait of a task's shows it. */
static _Atomic int dx_signals_heard;

/* deox test's batch (DEOX_TEST_BATCH, internal/testrun/batch.go,
 * #2203): the named tests one after another in this process, each
 * between two lines on the standard error that the runner reads, in
 * the state a process of its own would start it in as far as the
 * runtime sees it: the exit code cleared, the directory the batch
 * started in, the environment it started with (but on Windows), and,
 * under $DEOX_TEST_TMPBASE, a TMPDIR of its own; a CPU profile a test
 * started and left running is stopped, and written, after it (#2219).
 * deox has no detached task, so no task or timer of a test's outlives
 * it; what else a test leaves is C's, through an import. A test that
 * made os.notify heard ends the batch after its end line,
 * with a break line: the deadlock check is off for good from then on,
 * and the runner starts the rest in another process.
 *
 * Each line carries the launch's key, the first argument after
 * --run-batch, which the runner made at random for this launch: a line
 * without it is a test's own output, whatever it says (#2219). The key
 * is taken out before the package's initialisers run
 * (dx_test_batch_key): its bytes in the argument area are cleared, which
 * /proc/self/cmdline and macOS's KERN_PROCARGS2 read, and os.args lists
 * the names alone. On Windows the process's command line
 * (GetCommandLineW) keeps it, out of reach of std. */
static char dx_batch_key[65];

void dx_test_batch_key(void) {
	if (dx_argc < 3 || strcmp(dx_argv[1], "--run-batch") != 0) return;
	char *k = dx_argv[2];
	size_t len = strlen(k);
	if (len >= sizeof dx_batch_key) len = sizeof dx_batch_key - 1;
	memcpy(dx_batch_key, k, len);
	dx_batch_key[len] = 0;
	memset(k, 0, strlen(k));
	for (int i = 2; i + 1 < dx_argc; i++) dx_argv[i] = dx_argv[i + 1];
	dx_argc--;
	dx_argv[dx_argc] = NULL;
}

#ifndef _WIN32
/* The environment as the batch found it, each "NAME=value" a copy. */
static char **dx_batch_env_save(void) {
	size_t n = 0;
	while (environ[n] != NULL) n++;
	char **saved = calloc(n + 1, sizeof *saved);
	if (saved == NULL) dx_panic_cstr("out of memory");
	for (size_t i = 0; i < n; i++) {
		saved[i] = strdup(environ[i]);
		if (saved[i] == NULL) dx_panic_cstr("out of memory");
	}
	return saved;
}

static bool dx_batch_env_has(char **saved, const char *entry) {
	for (size_t i = 0; saved[i] != NULL; i++)
		if (strcmp(saved[i], entry) == 0) return true;
	return false;
}

/* Makes the environment saved again: a variable the last test set,
 * changed or removed (C's setenv through an import of stdlib.h; std has
 * none) is not the next test's, as it is not a process of its own's. */
static void dx_batch_env_restore(char **saved) {
	size_t n = 0;
	while (environ[n] != NULL) n++;
	char **drop = calloc(n + 1, sizeof *drop);
	if (drop == NULL) dx_panic_cstr("out of memory");
	size_t k = 0;
	for (size_t i = 0; i < n; i++) {
		const char *eq = strchr(environ[i], '=');
		if (eq == NULL || dx_batch_env_has(saved, environ[i])) continue;
		drop[k] = strndup(environ[i], (size_t)(eq - environ[i]));
		if (drop[k] == NULL) dx_panic_cstr("out of memory");
		k++;
	}
	/* Unset after the walk: unsetenv moves environ's entries. */
	for (size_t i = 0; i < k; i++) {
		unsetenv(drop[i]);
		free(drop[i]);
	}
	free(drop);
	for (size_t i = 0; saved[i] != NULL; i++) {
		const char *eq = strchr(saved[i], '=');
		if (eq == NULL) continue;
		char *name = strndup(saved[i], (size_t)(eq - saved[i]));
		if (name == NULL) dx_panic_cstr("out of memory");
		const char *cur = getenv(name);
		if (cur == NULL || strcmp(cur, eq + 1) != 0) setenv(name, eq + 1, 1);
		free(name);
	}
}
#endif

void dx_test_batch(int n, char **names, void (*run)(const char *), void (*reset)(int)) {
	/* The size dx_rt_cwd reads the directory with (os.cwd). */
	char start_buf[4096];
	const char *start = getcwd(start_buf, sizeof start_buf);
	/* A profile taken from the start (DEOX_CPUPROFILE) is the batch's;
	 * one a test starts and leaves running is that test's, which its
	 * own process would write at its end (#2219). Read once: a test that
	 * stops the batch's profile and starts one of its own leaves its own
	 * running into the next test, which only that test can do. */
	bool profiled = dx_prof_cpu_running();
#ifndef _WIN32
	char **env = dx_batch_env_save();
	const char *base = getenv("DEOX_TEST_TMPBASE");
	/* The two streams on one descriptor, so that a test's output and
	 * the lines around it reach the runner in the order they were
	 * written, wherever they are carried: simctl and adb relay a
	 * process's standard output and error apart (values' review of
	 * #2209). The runner gives them one pipe here already. */
	fflush(stdout);
	if (dup2(2, 1) < 0) fprintf(stderr, "cannot join the standard output to the error: %s\n", strerror(errno));
#endif
	for (int i = 0; i < n; i++) {
		fflush(stdout);
		if (start != NULL && chdir(start) != 0) fprintf(stderr, "cannot enter %s: %s\n", start, strerror(errno));
#ifndef _WIN32
		if (i > 0) dx_batch_env_restore(env);
#endif
		/* The imported packages' let muts, as the initialisers left
		 * them, which a process of its own starts with (#2263): copied
		 * aside before the first test, back before each later one. */
		if (reset != NULL) reset(i > 0);
#ifndef _WIN32
		if (base != NULL && *base != 0) {
			size_t len = strlen(base) + strlen(names[i]) + 2;
			char *dir = malloc(len);
			if (dir == NULL) dx_panic_cstr("out of memory");
			snprintf(dir, len, "%s/%s", base, names[i]);
			if (mkdir(dir, 0700) != 0 && errno != EEXIST) fprintf(stderr, "cannot make %s: %s\n", dir, strerror(errno));
			setenv("TMPDIR", dir, 1);
			free(dir);
		}
#endif
		dx_exit_code = 0;
		fprintf(stderr, "\036deox-test %s start %s\n", dx_batch_key, names[i]);
		fflush(stderr);
		int64_t t0 = dx_now_ns();
		run(names[i]);
		int64_t dt = dx_now_ns() - t0;
		if (!profiled && dx_prof_cpu_running()) {
			int e = dx_prof_cpu_stop();
			if (e != 0) fprintf(stderr, "deox: cannot write the CPU profile: %s\n", strerror(e));
		}
		fflush(stdout);
		fprintf(stderr, "\036deox-test %s end %s %d %lld\n", dx_batch_key, names[i], dx_exit_code, (long long)dt);
		if (atomic_load(&dx_signals_heard) && i + 1 < n) {
			fprintf(stderr, "\036deox-test %s break %s os.notify\n", dx_batch_key, names[i]);
			fflush(stderr);
			break;
		}
		fflush(stderr);
	}
#ifndef _WIN32
	for (size_t i = 0; env[i] != NULL; i++) free(env[i]);
	free(env);
#endif
	dx_exit_code = 0;
}

#define DX_DL_DELAY_NS 20000000 /* from the ask to the check */

#if !defined(DX_SIM) && !defined(DX_LIB)
static _Atomic int dx_dl_asked;

static void dx_dl_kick(void) {
	if (atomic_load(&dx_c_faces) || atomic_exchange(&dx_dl_asked, 1)) return;
	pthread_mutex_lock(&dx_timer_mu);
	pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_unlock(&dx_timer_mu);
}

static void dx_dump_run(void);

/* On the timer thread, with dx_timer_mu held and no timer armed: ends
 * the process when the tasks are deadlocked. Every lock is taken alone,
 * in turn: what each reading proves holds until a task runs, and the
 * generation read first and last says none did. */
static void dx_dl_check(void) {
	if (atomic_load(&dx_c_faces) || atomic_load(&dx_signals_heard) || dx_stopping() || dx_dump_active()) return;
	bool dead = false;
	/* Every worker idle, and one not yet waiting: it is in its last
	 * look for work, outside dx_sched.mu, where a task it took is in no
	 * queue and the generation has not moved. Looked at again later. */
	bool again = false;
	/* The generation is read before dx_timer_mu is let go, so that the
	 * timer heap, found empty under it by the caller, is read inside the
	 * window the generation closes: a task that arms a timer after this
	 * runs on a worker that was not waiting here, or that left the wait
	 * and moved the generation. Read after the unlock instead, a sleep
	 * pushed in between, by a task whose worker then waits, went unseen
	 * (the main lane's review of #1283). The order dx_timer_mu, then
	 * dx_sched.mu, is the timer thread's already (dx_timer_fire,
	 * dx_ready, dx_global_push). */
	pthread_mutex_lock(&dx_sched.mu);
	uint64_t gen = dx_sched.gen;
	bool idle = dx_sched.idle == dx_sched.nworkers;
	again = idle && dx_sched.waiting != dx_sched.nworkers;
	pthread_mutex_unlock(&dx_sched.mu);
	pthread_mutex_unlock(&dx_timer_mu);
	DX_HANDOFF();
	if (!idle || again) goto out;
	/* Nothing waits on a descriptor. */
	pthread_mutex_lock(&dx_poll_mu);
	bool fds = false;
	for (int fd = 0; fd < dx_nfds && !fds; fd++) fds = dx_fds[fd].q[0] != NULL || dx_fds[fd].q[1] != NULL;
	pthread_mutex_unlock(&dx_poll_mu);
	if (fds) goto out;
	/* No lookup under way. */
	pthread_mutex_lock(&dx_dns.mu);
	int dns = dx_dns.threads;
	pthread_mutex_unlock(&dx_dns.mu);
	if (dns != 0) goto out;
	/* The first thread waits, with nothing for it. */
	pthread_mutex_lock(&dx_host.mu);
	bool host = dx_host.asleep && dx_host.head == NULL && !dx_host.woken;
	uint64_t hgen = dx_host.gen;
	pthread_mutex_unlock(&dx_host.mu);
	if (!host) goto out;
	/* No thread in a foreign call: every worker thread is idle or a
	 * spare, and no proc waits for one. */
	pthread_mutex_lock(&dx_mon.mu);
	int nspares = 0;
	for (dx_worker *w = dx_mon.spares; w != NULL; w = w->spare_next) nspares++;
	int nthreads = dx_mon.nthreads;
	bool pending = dx_mon.pending != NULL;
	pthread_mutex_unlock(&dx_mon.mu);
	if (pending) goto out;
	/* Nothing runnable, and still no worker has left the idle state. */
	pthread_mutex_lock(&dx_sched.mu);
	bool still = dx_sched.gen == gen && dx_sched.idle == dx_sched.nworkers && dx_sched.idle + nspares == nthreads &&
		dx_sched.head == NULL && dx_sched.wakes == 0 && dx_sched.spinning == 0;
	if (still && dx_sched.waiting != dx_sched.nworkers) {
		still = false;
		again = true;
	}
	for (int i = 0; i < dx_sched.nworkers && still; i++) {
		dx_proc *p = dx_sched.procs[i];
		pthread_mutex_lock(&p->mu);
		if (p->tail != p->head) still = false;
		pthread_mutex_unlock(&p->mu);
		if (atomic_load(&p->runnext) != NULL || atomic_load(&p->status) != 0) still = false;
	}
	pthread_mutex_unlock(&dx_sched.mu);
	if (!still) goto out;
	pthread_mutex_lock(&dx_host.mu);
	dead = dx_host.asleep && dx_host.gen == hgen && dx_host.head == NULL && !dx_host.woken;
	pthread_mutex_unlock(&dx_host.mu);
out:
	if (again) atomic_store(&dx_dl_asked, 1);
	/* The two flags set for good by running code, re-read after the
	 * window: os.notify on Windows sets dx_signals_heard and waits on a
	 * channel, with no descriptor for the poller to show, and its
	 * worker can go idle with the generation unmoved (the main lane's
	 * review of #1283). */
	if (dead && !atomic_load(&dx_c_faces) && !atomic_load(&dx_signals_heard) && !dx_stopping()) {
#if !defined(DX_OS_NO_PROFILER)
		fflush(stdout);
		dx_dump_run();
#endif
		/* The tasks are in the dump; this thread's stack is not theirs. */
		atomic_store(&dx_bt_none, 1);
		dx_panic_cstr("every task is waiting, and nothing can wake one: a deadlock");
	}
	pthread_mutex_lock(&dx_timer_mu);
}
#else
static void dx_dl_kick(void) { }
#endif

static void *dx_timer_main(void *p) {
	DX_UNUSED(p);
	dx_on_timer_thread = true;
	dx_prof_thread_start(DX_THR_TIMER, NULL);
	int64_t scan_at = 0; /* when the monitor looks next, or 0 */
	bool lull = false;   /* the last look found nothing to watch */
	int64_t dl_at = 0;   /* when to look for a deadlock, or 0 */
	pthread_mutex_lock(&dx_timer_mu);
	for (;;) {
		if (dx_stopping()) break;
		int64_t now = dx_now_ns();
		if (dx_ntimers > 0 && dx_timers[0]->deadline <= now) {
			dx_timer *t = dx_timers[0];
			dx_timer_remove(t);
			dx_timer_fire(t, now);
			continue;
		}
#if !defined(DX_SIM) && !defined(DX_LIB)
		if (dl_at == 0 && atomic_load(&dx_dl_asked)) dl_at = now + DX_DL_DELAY_NS;
		if (dl_at != 0 && dl_at <= now) {
			/* Asked again from here on: a worker that goes idle after
			 * this look asks for the next. */
			dl_at = 0;
			atomic_store(&dx_dl_asked, 0);
			if (dx_ntimers == 0) dx_dl_check();
			continue;
		}
#endif
		if (atomic_exchange(&dx_mon.kicked, 0)) scan_at = now;
		if (scan_at != 0 && scan_at <= now) {
			/* The scan takes other locks and may start a thread. */
			pthread_mutex_unlock(&dx_timer_mu);
			int64_t again = dx_mon_scan();
			if (again != 0) {
				lull = false;
			} else if (!lull) {
				/* Nothing to watch. It stays armed for one more look a
				 * millisecond on, or a program that keeps all its
				 * workers busy would pay a kick, a system call, for
				 * every look that ends like this one. */
				lull = true;
				again = DX_MON_SLOW_NS;
			} else {
				/* A kick is ignored while armed is set: look once more
				 * after clearing it, for what was queued meanwhile. */
				lull = false;
				atomic_store(&dx_mon.armed, 0);
				again = dx_mon_scan();
				if (again != 0) atomic_store(&dx_mon.armed, 1);
			}
			pthread_mutex_lock(&dx_timer_mu);
			scan_at = again == 0 ? 0 : dx_now_ns() + again;
			continue;
		}
		if (dx_ntimers == 0 && scan_at == 0 && dl_at == 0) {
			pthread_cond_wait(&dx_timer_cv, &dx_timer_mu);
			continue;
		}
		int64_t wait = scan_at != 0 ? scan_at - now : dl_at != 0 ? dl_at - now : dx_timers[0]->deadline - now;
		if (dl_at != 0 && dl_at - now < wait) wait = dl_at - now;
		if (dx_ntimers > 0 && dx_timers[0]->deadline - now < wait) wait = dx_timers[0]->deadline - now;
		struct timespec until;
		clock_gettime(CLOCK_REALTIME, &until);
		until.tv_sec += wait / 1000000000LL;
		until.tv_nsec += wait % 1000000000LL;
		if (until.tv_nsec >= 1000000000L) {
			until.tv_sec++;
			until.tv_nsec -= 1000000000L;
		}
		pthread_cond_timedwait(&dx_timer_cv, &dx_timer_mu, &until);
	}
	pthread_mutex_unlock(&dx_timer_mu);
	dx_thread_done(dx_sched.nworkers + 2);
	return NULL;
}

static void dx_timer_init(void) {
	dx_rt_thread *t = &dx_stop.threads[dx_sched.nworkers + 2];
	if (pthread_create(&t->th, NULL, dx_timer_main, NULL) != 0) dx_panic_cstr("cannot start the timer thread");
	t->started = true;
}

/* Wakes the timer thread for the end of the process. */
static void dx_timer_stop(void) {
	pthread_mutex_lock(&dx_timer_mu);
	pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_unlock(&dx_timer_mu);
}

static bool dx_sleep_on(int64_t ns, dx_chan *a, dx_chan *b);

/* A task in a scope sleeps until its scope's stop, as time.sleep_or. */
void dx_sleep_ns(int64_t ns) {
	if (ns <= 0) {
		dx_yield();
		return;
	}
	dx_task *self = dx_current();
	if (self->stop != NULL) {
		(void)dx_sleep_on(ns, self->stop, NULL);
		return;
	}
	dx_callback_no_wait(self, NULL, 0);
	dx_timer t = { DX_TIMER_NOW() + ns, self, -1, NULL };
	pthread_mutex_lock(&dx_timer_mu);
	/* The timer thread sleeps until the first deadline: only a new
	 * first one is news to it. */
	if (dx_timer_push(&t)) pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_t *mu = &dx_timer_mu;
	dx_park(DX_WAIT_SLEEP, NULL, &mu, 1);
}

/* time.sleep_or: sleeps ns, or until stop, or the stop of the task's
 * scope, is closed or has a value, which is taken. True when the time
 * passed. */
bool dx_sleep_or(int64_t ns, dx_chan *stop) {
	dx_chan *own = dx_current()->stop;
	return dx_sleep_on(ns, stop, own == stop ? NULL : own);
}

/* Sleeps ns or until a or b (when not NULL) fires: true when the time
 * passed. The task waits on the timer and on the channels at once, as
 * dx_wait_fd_or does on a descriptor and a channel: whichever claims
 * sel first wakes it, and it takes the others down before it returns,
 * so a sleep that is cut short leaves nothing behind. */
static bool dx_sleep_on(int64_t ns, dx_chan *a, dx_chan *b) {
	dx_chan *chs[2] = { a, b };
	int nc = b != NULL ? 2 : 1;
	/* Locked in address order, as a select locks. */
	dx_chan *lo = nc == 2 && b < a ? b : a, *hi = nc == 2 ? (lo == a ? b : a) : NULL;
	char tmp[2][64];
	void *buf[2] = { NULL, NULL };
	for (int i = 0; i < nc; i++) buf[i] = chs[i]->elem <= sizeof tmp[i] ? (void *)tmp[i] : dx_xmalloc(chs[i]->elem);
	pthread_mutex_lock(&lo->mu);
	if (hi != NULL) pthread_mutex_lock(&hi->mu);
	int fired = -1, r = 0;
	for (int i = 0; i < nc && fired < 0; i++)
		if ((r = dx_recv_now(chs[i], buf[i])) != 0) fired = i;
	if (fired >= 0 || ns <= 0) {
		if (hi != NULL) pthread_mutex_unlock(&hi->mu);
		pthread_mutex_unlock(&lo->mu);
		if (r > 0 && chs[fired]->drop_elem) chs[fired]->drop_elem(buf[fired]);
		for (int i = 0; i < nc; i++)
			if (buf[i] != tmp[i]) free(buf[i]);
		return fired < 0;
	}
	pthread_mutex_t *held[2] = { &lo->mu, hi != NULL ? &hi->mu : NULL };
	dx_task *self = dx_current();
	dx_callback_no_wait(self, held, 2);
	dx_sel sel = { 0, -1 };
	dx_timer t = { DX_TIMER_NOW() + ns, self, -1, &sel };
	dx_waiter cw[2];
	memset(cw, 0, sizeof cw);
	for (int i = 0; i < nc; i++) {
		cw[i].task = t.task;
		cw[i].elem = buf[i];
		cw[i].sel = &sel;
		cw[i].index = i + 1;
		dx_wq_push(&chs[i]->recvq, &chs[i]->recvq_tail, &cw[i]);
	}
	pthread_mutex_lock(&dx_timer_mu);
	int first = dx_timer_try_push(&t);
	if (first < 0) {
		/* Out of memory: everything given back before the panic, the
		 * waiters, on this frame, off the channels and their locks
		 * let go, so that a drop on the panic's way out may send or
		 * close there (#2103, TestAllocSiteRows' sleepor.dx). */
		pthread_mutex_unlock(&dx_timer_mu);
		for (int i = 0; i < nc; i++) dx_wq_remove(&chs[i]->recvq, &chs[i]->recvq_tail, &cw[i]);
		if (hi != NULL) pthread_mutex_unlock(&hi->mu);
		pthread_mutex_unlock(&lo->mu);
		for (int i = 0; i < nc; i++)
			if (buf[i] != tmp[i]) free(buf[i]);
		dx_panic_cstr("out of memory");
	}
	if (first) pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_t *mus[3] = { &dx_timer_mu, &lo->mu, hi != NULL ? &hi->mu : NULL };
	dx_park(DX_WAIT_SLEEP, NULL, mus, hi != NULL ? 3 : 2);
	/* Woken by one side; take the others down. */
	pthread_mutex_lock(&lo->mu);
	if (hi != NULL) pthread_mutex_lock(&hi->mu);
	for (int i = 0; i < nc; i++)
		if (sel.index != i + 1) dx_wq_remove(&chs[i]->recvq, &chs[i]->recvq_tail, &cw[i]);
	if (hi != NULL) pthread_mutex_unlock(&hi->mu);
	pthread_mutex_unlock(&lo->mu);
	bool passed = sel.index == 0;
	if (!passed) {
		pthread_mutex_lock(&dx_timer_mu);
		dx_timer_remove(&t);
		pthread_mutex_unlock(&dx_timer_mu);
		int i = sel.index - 1;
		if (cw[i].ok && chs[i]->drop_elem) chs[i]->drop_elem(buf[i]);
	}
	for (int i = 0; i < nc; i++)
		if (buf[i] != tmp[i]) free(buf[i]);
	return passed;
}

/* time.after, Timer and Ticker: a timer that sends a unit on ch after
 * ns, and every period after that when period is not 0, with no task
 * behind it. ch is a buffered channel of units; a unit the receiver has
 * not taken yet is not doubled. With owned, the caller keeps a count,
 * given back by dx_timer_chan_stop; without, the timer frees itself
 * once it has fired, and must not repeat. */
void *dx_timer_chan_start(int64_t ns, int64_t period, dx_chan *ch, bool owned) {
#ifdef DX_SIM
	/* Its deadline is on the simulated clock (DX_TIMER_NOW). */
	DX_SIM_OFF("start a timer");
#endif
	dx_timer *t = calloc(1, sizeof *t);
	if (t == NULL) dx_panic_cstr("out of memory");
	/* The timer thread sends on ch: its count moves atomically. */
	dx_chan_share(ch);
	t->ch = dx_chan_copy(ch);
	t->period = period;
	t->at = -1;
	t->refs = owned ? 2 : 1;
	t->deadline = DX_TIMER_NOW() + (ns > 0 ? ns : 0);
	pthread_mutex_lock(&dx_timer_mu);
	int first = dx_timer_try_push(t);
	if (first > 0) pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_unlock(&dx_timer_mu);
	if (first < 0) {
		/* Out of memory: the timer and its count of ch given back
		 * before the panic (values' review of #2126, #2103). */
		free(t);
		dx_chan_drop(ch);
		dx_panic_cstr("out of memory");
	}
	return t;
}

/* Cancels s with DeadlineExceeded once the Unix time at_ns has passed,
 * from the timer heap, with no task: the deadline of a context and of a
 * scope's within. A scope done before then is not cancelled again; the
 * timer holds a count on it until it fires. That count is dropped on the
 * timer's thread while the task drops its own, so the scope and its
 * ancestors are shared first, as for a task started in it: their counts
 * move atomically from then on. */
void dx_scope_expire_at(dx_scope *s, int64_t at_ns) {
	dx_timer *t = calloc(1, sizeof *t);
	if (t == NULL) dx_panic_cstr("out of memory");
	dx_scope_share(s);
	t->scope = dx_scope_copy(s);
	t->at = -1;
	int64_t left = at_ns - dx_unix_ns();
	t->deadline = DX_TIMER_NOW() + (left > 0 ? left : 0);
	pthread_mutex_lock(&dx_timer_mu);
	int first = dx_timer_try_push(t);
	if (first > 0) pthread_cond_signal(&dx_timer_cv);
	pthread_mutex_unlock(&dx_timer_mu);
	if (first < 0) {
		/* Out of memory: the timer and its count of s given back
		 * before the panic (values' review of #2126, #2103). */
		free(t);
		dx_scope_drop(s);
		dx_panic_cstr("out of memory");
	}
}

/* Calls an owned channel timer off: it fires no more. With release,
 * the owner's count is given back too, which the owner does once, last;
 * without, it may be called any number of times. */
void dx_timer_chan_stop(void *p, bool release) {
	dx_timer *t = p;
	pthread_mutex_lock(&dx_timer_mu);
	t->stopped = true;
	dx_chan *last = NULL;
	if (t->at >= 0) {
		dx_timer_remove(t);
		last = dx_timer_unref(t);
	}
	if (release && last == NULL) last = dx_timer_unref(t);
	pthread_mutex_unlock(&dx_timer_mu);
	if (last != NULL) dx_chan_drop(last);
}

#ifdef DX_SIM
/* ------------------------------------------------------------------ */
/* The simulated scheduler (docs/simulation.md, step 1)                */
/*                                                                     */
/* Every task runs on the program's first thread, the one worker, and  */
/* the runtime starts no other: no second worker, no poller, no timer  */
/* thread and so no monitor, no resolver threads. A task runs until it */
/* parks, yields or ends, as a hosted task does, and the next one is   */
/* drawn from the runnable ones by the seed. The stack pool, the       */
/* prologue check, foreign calls and the panic trace are the hosted    */
/* runtime's, through the one proc and worker a hosted build with      */
/* DEOX_WORKERS=1 would have; channels, select and wait groups are the */
/* hosted code too, whose locks nothing contends. The mutex is the     */
/* WebAssembly scheduler's (above), and dx_ready, dx_rand and dx_init  */
/* are the simulator's.                                                */

/* The sleepers are the hosted heap of timers, without its thread, on
 * the virtual clock. Readies, in deadline order, every sleeper whose
 * time has come. */
static void dx_sim_fire_timers(void) {
	/* Under its lock: a thread of C's own may stop a timer (dx_timer_chan_stop). */
	pthread_mutex_lock(&dx_timer_mu);
	int64_t now = dx_sim.now;
	while (dx_ntimers > 0 && dx_timers[0]->deadline <= now) {
		dx_timer *t = dx_timers[0];
		dx_timer_remove(t);
		dx_timer_fire(t, now);
	}
	pthread_mutex_unlock(&dx_timer_mu);
}

/* Nothing can run: moves the clock to the first sleeper's deadline or
 * the network's first delivery, at once, so that a test that sleeps
 * for an hour takes as long as its computation. False when none is
 * asleep and nothing is on the way. */
static bool dx_sim_wait_timer(void) {
	int64_t at = 0;
	bool any = dx_sim_net_next(&at);
	pthread_mutex_lock(&dx_timer_mu);
	if (dx_ntimers > 0 && (!any || dx_timers[0]->deadline < at)) {
		at = dx_timers[0]->deadline;
		any = true;
	}
	pthread_mutex_unlock(&dx_timer_mu);
	if (!any) return false;
	if (at > dx_sim.now) dx_sim.now = at;
	return true;
}

#if !defined(DX_OS_NO_PROFILER)
static void dx_dump_run(void);
#endif

/* The end of the process: the main task returned, or os.exit. There
 * is no other thread to join. */
__attribute__((noreturn)) static void dx_sim_exit(int code) {
	fflush(stdout);
	dx_sim_trace_flush();
	if (code != 0) dx_sim_report();
	else dx_sim_foreign_report();
	exit(code);
}

/* Runs the tasks until the main task ends. The next task is drawn
 * from the runnable ones, kept in the order they were readied, by the
 * schedule's stream of the seed, one draw per switch where there is a
 * choice: a task readied by the one running is a candidate like any
 * other, no likelier to run next. Before each draw the sleepers that
 * are due are readied, and the network's deliveries that are due are
 * made; when nothing is runnable the clock moves to the first of
 * either. When nothing is runnable, nothing is asleep and nothing is on
 * the way, every task waits on another and nothing from outside can
 * come (a wait on a descriptor is refused, dx_sim_no_wait): the run is a deadlock, and
 * ends saying so, with every task and what it waits on, and the seed.
 * A dump that runtime.dump_tasks asked for is taken here too, between
 * two tasks, where every one of them is parked or runnable and its
 * stack can be walked. */
__attribute__((noreturn)) static void dx_sim_schedule(dx_worker *w) {
	for (;;) {
		if (dx_stopping()) dx_sim_exit(dx_stop.code);
#if !defined(DX_OS_NO_PROFILER)
		if (dx_sim.dump) {
			dx_sim.dump = false;
			dx_dump_run();
		}
#endif
		dx_sim_net_fire();
		dx_sim_fire_timers();
		if (dx_sim.n == 0) {
			if (dx_sim_wait_timer()) continue;
#if !defined(DX_OS_NO_PROFILER)
			fflush(stdout);
			dx_dump_run();
#endif
			static char msg[128];
			snprintf(msg, sizeof msg, "every task is waiting, and nothing can wake one: a deadlock (DEOX_SCHED=%llu)", (unsigned long long)dx_sim.seed);
			dx_panic_cstr(msg);
		}
		int i = 0;
		if (dx_sim.n > 1) i = (int)dx_sim_decide('s', (uint64_t)dx_sim.n, dx_rt_splitmix(&dx_sim.sched));
		dx_task *t = dx_sim.runq[i];
		memmove(&dx_sim.runq[i], &dx_sim.runq[i + 1], sizeof *dx_sim.runq * (dx_size)(dx_sim.n - i - 1));
		dx_sim.n--;
		dx_sim.switches++;
		w->current = t;
		t->state = DX_RUNNING;
		dx_san_to_task(w, t);
		dx_pads_in(t);
		dx_ctx_switch(&w->ctx, &t->ctx);
		dx_pads_out(t);
		dx_san_in_worker(w);
		w->current = NULL;
		int state = t->state;
		if (t->unlock_after) {
			pthread_mutex_t **m = t->unlock_after;
			int n = t->unlock_count;
			t->unlock_after = NULL;
			t->unlock_count = 0;
			dx_unlock_after(m, n);
		}
		switch (state) {
		case DX_FINISHED:
			if (t->is_main) dx_sim_exit(dx_exit_code);
			free(t->gc.roots);
			dx_tsan_gone(t);
#ifdef DX_EFFECTS
			(free)(t->fx);
#endif
			*DX_STACK_OWNER(t->stack, t->stack_size) = NULL;
			dx_stack_free(t->stack, t->stack_size);
			free(t);
			dx_sim.live--;
			break;
		case DX_RUNNABLE:
			/* It yielded: a candidate again, behind the others. A
			 * yield does not let the clock move while it is runnable,
			 * so its reads go on counting. */
			dx_sim_push(t);
			break;
		default: /* parked: the waker readies it */
			break;
		}
		if (state != DX_RUNNABLE) dx_sim.reads = 0;
	}
}

/* dx_run under simulation: one proc and one worker, on the program's
 * first thread, and the main task; nothing else is started. */
__attribute__((noreturn)) static void dx_sim_run(void (*fn)(void *), void *arg, dx_size main_stack) {
	dx_proc *p = calloc(1, sizeof *p);
	dx_worker *w = calloc(1, sizeof *w);
	dx_sched.procs = calloc(1, sizeof(dx_proc *));
	if (p == NULL || w == NULL || dx_sched.procs == NULL) dx_panic_cstr("out of memory");
	dx_sched.nworkers = 1;
	p->fcall = 1;
	pthread_mutex_init(&p->mu, NULL);
	dx_sched.procs[0] = p;
	w->p = p;
	pthread_cond_init(&w->cv, NULL);
	dx_task *main_task = dx_task_new(fn, arg, main_stack);
	main_task->is_main = true;
	dx_main_task_ptr = main_task;
	dx_prof_init();
	dx_cur_worker = w;
	dx_prof_thread_start(DX_THR_WORKER, w);
	dx_ready(main_task);
	dx_sim_schedule(w);
}
#endif /* DX_SIM */

/* ------------------------------------------------------------------ */
/* os helpers                                                          */

/* Whether s holds a NUL byte, which a C string would end at: a path or
 * a name that holds one would name another file, so it is refused. */
static bool dx_str_holds_nul(dx_string s) {
	return s.len > 0 && memchr(dx_str_data(s), 0, s.len) != NULL;
}

/* s as a C string to free, or NULL when s holds a NUL byte: "keep\0.txt"
 * must not open, write or remove "keep". Every caller answers EINVAL to
 * NULL, as a spawn does (dx_spawn_has_nul). */
static char *dx_cstr(dx_string s) {
	if (dx_str_holds_nul(s)) return NULL;
	char *c = malloc(s.len + 1);
	if (c == NULL) dx_panic_cstr("out of memory");
	memcpy(c, dx_str_data(s), s.len);
	c[s.len] = 0;
	return c;
}

int dx_rt_append(dx_string path, int *fd_out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, O_WRONLY | O_CREAT | O_APPEND | O_CLOEXEC | DX_NOCTTY, 0644);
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
int dx_rt_std_fd(int which) {
	int fd = dup(which);
	if (fd < 0) return -1;
	if (which == 0) {
		struct stat st;
		if (fstat(fd, &st) == 0 && (S_ISFIFO(st.st_mode) || S_ISSOCK(st.st_mode))) dx_set_nonblock(fd);
	}
	return fd;
}

/* follow is stat(2), which reports what a symbolic link leads to; without
 * it lstat(2), which reports the link itself. */
int dx_rt_stat(dx_string path, bool follow, dx_size *size, bool *is_dir, bool *is_file, bool *is_link, dx_int *mtime, dx_int *mode) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	struct stat st;
	int r = follow ? stat(c, &st) : lstat(c, &st);
	int e = errno;
	free(c);
	if (r != 0) return e;
	*size = (dx_size)st.st_size;
	*is_dir = S_ISDIR(st.st_mode);
	*is_file = S_ISREG(st.st_mode);
	*is_link = S_ISLNK(st.st_mode);
#if defined(__APPLE__)
	*mtime = (dx_int)st.st_mtimespec.tv_sec * 1000000000LL + st.st_mtimespec.tv_nsec;
#else
	*mtime = (dx_int)st.st_mtim.tv_sec * 1000000000LL + st.st_mtim.tv_nsec;
#endif
	*mode = (dx_int)(st.st_mode & 07777);
	return 0;
}

static int dx_name_cmp(const void *a, const void *b) {
	const dx_string *x = a, *y = b;
	dx_size n = x->len < y->len ? x->len : y->len;
	int r = memcmp(dx_str_data(*x), dx_str_data(*y), n);
	if (r != 0) return r;
	return x->len < y->len ? -1 : x->len > y->len;
}

/* The entries of a directory, without . and .., sorted by name. */
int dx_rt_list_dir(dx_string path, dx_list_raw *out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	dx_string *items = NULL;
	dx_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (dx_size i = 0; i < len; i++) dx_str_drop(items[i]);
				free(items);
				closedir(d);
				return err;
			}
			break;
		}
		if (e->d_name[0] == '.' && (e->d_name[1] == 0 || (e->d_name[1] == '.' && e->d_name[2] == 0))) continue;
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = dx_xrealloc(items, cap * sizeof(dx_string));
		}
		items[len++] = dx_str_from(e->d_name, strlen(e->d_name));
	}
	closedir(d);
	if (len > 1) qsort(items, len, sizeof(dx_string), dx_name_cmp);
	/* A list's buffer is counted (dx_list_alloc). */
	out->items = NULL;
	if (len > 0) {
		out->items = dx_list_alloc(len, sizeof(dx_string), false);
		memcpy(out->items, items, len * sizeof(dx_string));
	}
	free(items);
	out->len = len;
	out->cap = len;
	(void)cap;
	return 0;
}

/* mkdir, taking an existing directory as success. */
int dx_rt_mkdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = mkdir(c, 0777);
	int e = r != 0 ? errno : 0;
	if (e == EEXIST) {
		struct stat st;
		if (stat(c, &st) == 0 && S_ISDIR(st.st_mode)) e = 0;
	}
	free(c);
	return e;
}

int dx_rt_chmod(dx_string path, dx_int mode) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int rc = chmod(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return rc == 0 ? 0 : e;
}

/* Sets the modification time and leaves the access time alone. A final
 * symbolic link is not followed: it is the link's own time that is set,
 * which is what restoring a tree needs. */
int dx_rt_set_modified(dx_string path, dx_int ns) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	/* Floor division, so that a time before the epoch keeps a
	 * nanosecond part in range. */
	dx_int sec = ns / 1000000000LL, nsec = ns % 1000000000LL;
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

int dx_rt_symlink(dx_string target, dx_string link) {
	char *a = dx_cstr(target), *b = dx_cstr(link);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = symlink(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

/* The target of a symbolic link. readlink(2) truncates without saying
 * so, so the buffer grows until the answer is shorter than it; a target
 * is a path, and anything past a megabyte is refused as too long. */
int dx_rt_read_link(dx_string path, dx_string *out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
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
			*out = dx_str_from(buf, (dx_size)n);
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

int dx_rt_link(dx_string from, dx_string to) {
	char *a = dx_cstr(from), *b = dx_cstr(to);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = link(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int dx_rt_truncate(dx_string path, dx_size size) {
	if (size > (dx_size)INT64_MAX) return EFBIG;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = truncate(c, (off_t)size);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_rmdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = rmdir(c);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_rename(dx_string from, dx_string to) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_RENAME, -1);
	if (fe) return fe;
#endif
	char *a = dx_cstr(from), *b = dx_cstr(to);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = rename(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int dx_rt_chdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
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
/* process: dx_rt_flock only tries.                                    */

#include <sys/file.h>

static dx_int dx_ts_ns(time_t sec, long nsec) {
	return (dx_int)sec * 1000000000LL + (dx_int)nsec;
}

int dx_rt_stat_full(dx_string path, int fd, bool follow, dx_stat_info *out) {
	struct stat st;
	int r, e;
	if (fd >= 0) {
		r = fstat(fd, &st);
		e = errno;
	} else {
		char *c = dx_cstr(path);
		if (c == NULL) return EINVAL;
		r = follow ? stat(c, &st) : lstat(c, &st);
		e = errno;
		free(c);
	}
	if (r != 0) return e;
	out->size = (dx_size)st.st_size;
	out->is_dir = S_ISDIR(st.st_mode);
	out->is_file = S_ISREG(st.st_mode);
	out->is_link = S_ISLNK(st.st_mode);
#if defined(__APPLE__)
	out->modified = dx_ts_ns(st.st_mtimespec.tv_sec, st.st_mtimespec.tv_nsec);
	out->accessed = dx_ts_ns(st.st_atimespec.tv_sec, st.st_atimespec.tv_nsec);
	out->changed = dx_ts_ns(st.st_ctimespec.tv_sec, st.st_ctimespec.tv_nsec);
#else
	out->modified = dx_ts_ns(st.st_mtim.tv_sec, st.st_mtim.tv_nsec);
	out->accessed = dx_ts_ns(st.st_atim.tv_sec, st.st_atim.tv_nsec);
	out->changed = dx_ts_ns(st.st_ctim.tv_sec, st.st_ctim.tv_nsec);
#endif
	out->mode = (dx_int)(st.st_mode & 07777);
	out->uid = (dx_int)st.st_uid;
	out->gid = (dx_int)st.st_gid;
	out->nlink = (dx_int)st.st_nlink;
	out->block_size = (dx_int)st.st_blksize;
	out->inode = (dx_u64)st.st_ino;
	out->device = (dx_u64)st.st_dev;
	out->allocated = (dx_size)st.st_blocks * 512;
	return 0;
}

int dx_rt_open_with(dx_string path, bool rd, bool wr, bool append, bool create, bool create_new, bool trunc, dx_int mode, int *fd_out) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_OPEN, -1);
	if (fe) return fe;
#endif
	if (append) wr = true;
	/* Nothing to do with the file, or a change asked of one opened
	 * only for reading: refused here, where the system would either
	 * refuse or quietly truncate. */
	if ((!rd && !wr) || ((create || create_new || trunc) && !wr)) return EINVAL;
	int flags = O_CLOEXEC | DX_NOCTTY | (rd && wr ? O_RDWR : wr ? O_WRONLY : O_RDONLY);
	if (append) flags |= O_APPEND;
	if (create_new) flags |= O_CREAT | O_EXCL;
	else if (create) flags |= O_CREAT;
	if (trunc) flags |= O_TRUNC;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, flags, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_seek(int fd, dx_offset offset, int whence, dx_u64 *pos) {
	off_t r = lseek(fd, (off_t)offset, whence == 0 ? SEEK_SET : whence == 1 ? SEEK_CUR : SEEK_END);
	if (r < 0) return errno;
	*pos = (dx_u64)r;
	return 0;
}

/* Up to max bytes at offset, without moving the file's position. The
 * read is repeated until max bytes are there or the file ends, so a
 * short result always means the end. What is asked of a regular file
 * beyond its length is not allocated: a caller may ask for "the rest"
 * with a large max. */
int dx_rt_pread(int fd, dx_size max, dx_u64 offset, dx_string *out) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_READ, fd);
	if (fe) return fe;
#endif
	if (offset > (dx_u64)INT64_MAX) return EINVAL;
	struct stat st;
	if (max != 0 && fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) {
		dx_u64 size = (dx_u64)st.st_size;
		if (offset >= size) max = 0;
		else if (max > size - offset) max = (dx_size)(size - offset);
	}
	if (max == 0) {
		*out = dx_str_from("", 0);
		return 0;
	}
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + max + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_size len = 0;
	while (len < max) {
		uint32_t call = dx_block_begin();
		ssize_t n = pread(fd, b->data + len, max - len, (off_t)(offset + len));
		int e = n < 0 ? errno : 0;
		dx_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (dx_size)n;
	}
	if (len < max) {
		dx_strbuf *t = realloc(b, sizeof(dx_strbuf) + len + 1);
		if (t != NULL) b = t;
	}
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (dx_string){b, 0, len};
	return 0;
}

int dx_rt_pwrite(int fd, dx_string data, dx_u64 offset) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_WRITE, fd);
	if (fe) return fe;
	dx_size whole = data.len;
	data.len = dx_sim_short_write(fd, data.len);
#endif
	if (offset > (dx_u64)INT64_MAX || data.len > (dx_u64)INT64_MAX - offset) return EFBIG;
	const char *p = dx_str_data(data);
	dx_size done = 0;
	while (done < data.len) {
		uint32_t call = dx_block_begin();
		ssize_t n = pwrite(fd, p + done, data.len - done, (off_t)(offset + done));
		int e = n < 0 ? errno : 0;
		dx_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			return e;
		}
		done += (dx_size)n;
	}
#ifdef DX_SIM
	if (data.len < whole) return ENOSPC;
#endif
	return 0;
}

int dx_rt_ftruncate(int fd, dx_u64 len) {
	if (len > (dx_u64)INT64_MAX) return EFBIG;
	for (;;) {
		if (ftruncate(fd, (off_t)len) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

int dx_rt_fsync(int fd, bool data_only) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_SYNC, fd);
	if (fe) return fe;
#endif
	for (;;) {
		uint32_t call = dx_block_begin();
#if defined(__linux__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__OpenBSD__)
		int r = data_only ? fdatasync(fd) : fsync(fd);
#else
		int r = fsync(fd);
#endif
		int e = r == 0 ? 0 : errno;
		dx_block_end(call);
		if (r == 0) return 0;
		if (e != EINTR) return e;
	}
}

int dx_rt_flock(int fd, int op, bool *got) {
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

int dx_rt_chown(dx_string path, dx_int uid, dx_int gid, bool follow) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	uid_t u = uid < 0 ? (uid_t)-1 : (uid_t)uid;
	gid_t g = gid < 0 ? (gid_t)-1 : (gid_t)gid;
	int r = follow ? chown(c, u, g) : lchown(c, u, g);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_mkfifo(dx_string path, dx_int mode) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = mkfifo(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_mkdir_new(dx_string path, dx_int mode) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = mkdir(c, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

typedef struct dx_dirent {
	dx_string name;
	uint8_t kind;
} dx_dirent;

static int dx_dirent_cmp(const void *a, const void *b) {
	return dx_name_cmp(&((const dx_dirent *)a)->name, &((const dx_dirent *)b)->name);
}

/* The kind of a file from the type bits of its mode, in the order of
 * os.EntryKind: file, directory, link, fifo, socket, character device,
 * block device, unknown. */
static uint8_t dx_mode_kind(mode_t m) {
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
int dx_rt_read_dir(dx_string path, dx_list_raw *names, dx_list_raw *kinds) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	dx_dirent *items = NULL;
	dx_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (dx_size i = 0; i < len; i++) dx_str_drop(items[i].name);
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
			if (fstatat(dirfd(d), e->d_name, &st, AT_SYMLINK_NOFOLLOW) == 0) kind = dx_mode_kind(st.st_mode);
		}
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = realloc(items, cap * sizeof(dx_dirent));
			if (items == NULL) dx_panic_cstr("out of memory");
		}
		items[len].name = dx_str_from(e->d_name, strlen(e->d_name));
		items[len].kind = kind;
		len++;
	}
	closedir(d);
	if (len == 0) {
		free(items);
		*names = (dx_list_raw){NULL, 0, 0};
		*kinds = (dx_list_raw){NULL, 0, 0};
		return 0;
	}
	if (len > 1) qsort(items, len, sizeof(dx_dirent), dx_dirent_cmp);
	dx_string *ns = dx_list_alloc(len, sizeof(dx_string), false);
	uint8_t *ks = dx_list_alloc(len, 1, false);
	for (dx_size i = 0; i < len; i++) {
		ns[i] = items[i].name;
		ks[i] = items[i].kind;
	}
	free(items);
	*names = (dx_list_raw){ns, len, len};
	*kinds = (dx_list_raw){ks, len, len};
	return 0;
}

/* Makes the names in a directory durable: what rename, create and
 * remove changed in it reaches the disk. A file system that cannot
 * sync a directory says EINVAL, which is success here: there is
 * nothing more it could be asked. */
int dx_rt_sync_dir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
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

dx_string dx_rt_cwd(void) {
	char buf[4096];
	if (getcwd(buf, sizeof buf) == NULL) return dx_str_from("", 0);
	return dx_str_from(buf, strlen(buf));
}

#if defined(__linux__)
#include <sys/random.h>
#endif
static void dx_random_fill(unsigned char *buf, size_t n);

/* Random bits from the operating system, or no return (dx_random_fill):
 * the keys of the tables' hashes and random.entropy(). */
dx_u64 dx_rt_entropy(void) {
	dx_u64 v = 0;
	dx_random_fill((unsigned char *)&v, sizeof v);
	return v;
}


/* Cryptographic randomness for std/rand: n bytes from the operating
 * system's generator, or no return. A program that asked for key
 * material must never be handed anything weaker, so a source that
 * fails ends the program with the reason; there is no fallback to the
 * clock or to a seeded generator. */
__attribute__((noreturn)) static void dx_random_failed(const char *what, int err) {
	char msg[400];
	snprintf(msg, sizeof msg, "rand: the operating system gave no random bytes: %s: %s%s", what, strerror(err),
		dx_random_seeding ? " (they were for the keys of the tables' hashes; DEOX_HASH_SEED set to a number runs the program with fixed keys instead)" : "");
	dx_panic_cstr(msg);
}

#if defined(__linux__)
/* /dev/urandom, for a kernel older than getrandom(2). */
static void dx_random_urandom(unsigned char *buf, size_t n) {
	int fd;
	do {
		fd = open("/dev/urandom", O_RDONLY | O_CLOEXEC);
	} while (fd < 0 && errno == EINTR);
	if (fd < 0) dx_random_failed("open /dev/urandom", errno);
	size_t done = 0;
	while (done < n) {
		ssize_t r = read(fd, buf + done, n - done);
		if (r > 0) { done += (size_t)r; continue; }
		if (r < 0 && errno == EINTR) continue;
		/* End of file on a random device is as much a failure as an error. */
		int err = r < 0 ? errno : EIO;
		close(fd);
		dx_random_failed("read /dev/urandom", err);
	}
	close(fd);
}
#endif

static void dx_random_fill(unsigned char *buf, size_t n) {
#if defined(DX_SIM)
	/* Under simulation every random byte is the seed's: a simulated
	 * test is a test build, and nothing in it is a secret. A thread of
	 * C's own is outside the simulation, and the stream is the
	 * simulator thread's: it gets the system's bytes, as without it. */
	if (!dx_sim_c_thread) {
		for (size_t i = 0; i < n; i += 8) {
			uint64_t w = dx_rt_splitmix(&dx_sim.entropy);
			memcpy(buf + i, &w, n - i < 8 ? n - i : 8);
		}
		return;
	}
#endif
#if defined(__linux__)
	size_t done = 0;
	while (done < n) {
		/* No flags: block until the pool is initialised, once per boot,
		 * then never. One call yields at most 32 MiB less a byte. */
		ssize_t r = getrandom(buf + done, n - done, 0);
		if (r > 0) { done += (size_t)r; continue; }
		if (r < 0 && errno == EINTR) continue;
		if (r < 0 && errno == ENOSYS) { dx_random_urandom(buf + done, n - done); return; }
		dx_random_failed("getrandom", r < 0 ? errno : EIO);
	}
#elif defined(__APPLE__) || defined(__OpenBSD__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__DragonFly__)
	/* Cannot fail, and is seeded from the kernel on every one of them. */
	arc4random_buf(buf, n);
#elif defined(DX_OS_RANDOM)
	dx_os_random(buf, n);
#else
#error "deox runtime: no cryptographic random source for this system (getrandom on Linux, arc4random_buf on macOS and the BSDs)"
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
#define DX_RANDOM_POOL 1
#define DX_RANDOM_SMALL 64 /* requests above this go to the kernel */

typedef struct dx_random_pool {
	size_t have; /* bytes left, the last ones of data; 0 after a fork */
	unsigned char data[1024];
} dx_random_pool;

static __thread dx_random_pool *dx_random_tls;
static __thread bool dx_random_tls_off;
static pthread_key_t dx_random_key;
static pthread_once_t dx_random_once = PTHREAD_ONCE_INIT;

static void dx_random_pool_free(void *p) {
	dx_rt_wipe(p, sizeof(dx_random_pool));
	munmap(p, 4096);
}

static void dx_random_key_make(void) {
	/* Without the key a thread's page would outlive it: no pages. */
	if (pthread_key_create(&dx_random_key, dx_random_pool_free) != 0) dx_random_key = (pthread_key_t)-1;
}

static dx_random_pool *dx_random_pool_get(void) {
	if (dx_random_tls != NULL) return dx_random_tls;
	if (dx_random_tls_off) return NULL;
	dx_random_tls_off = true;
	pthread_once(&dx_random_once, dx_random_key_make);
	if (dx_random_key == (pthread_key_t)-1) return NULL;
	void *p = mmap(NULL, 4096, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (p == MAP_FAILED) return NULL;
	if (madvise(p, 4096, MADV_WIPEONFORK) != 0 || pthread_setspecific(dx_random_key, p) != 0) {
		munmap(p, 4096);
		return NULL;
	}
#if defined(MADV_DONTDUMP)
	madvise(p, 4096, MADV_DONTDUMP);
#endif
	dx_random_tls_off = false;
	dx_random_tls = p;
	return p;
}
#endif

dx_string dx_rt_random_bytes(dx_size n) {
	dx_strbuf *b = dx_strbuf_alloc(n);
#if defined(DX_RANDOM_POOL)
	_Static_assert(sizeof(dx_random_pool) <= 4096, "the pool is one page");
	dx_random_pool *p = n <= DX_RANDOM_SMALL ? dx_random_pool_get() : NULL;
	if (p != NULL) {
		if (p->have < n) {
			dx_random_fill(p->data, sizeof p->data);
			p->have = sizeof p->data;
		}
		p->have -= n;
		memcpy(b->data, p->data + p->have, n);
		dx_rt_wipe(p->data + p->have, n);
		return (dx_string){b, 0, n};
	}
#endif
	dx_random_fill((unsigned char *)b->data, n);
	return (dx_string){b, 0, n};
}

/* ---- timing tests (@ct_test, docs/secrets.md) -------------------------- */

/* The processor's cycle counter, fenced so that the reading is taken
 * after what comes before it: rdtsc on amd64, the virtual counter on
 * arm64. Elsewhere the monotonic clock, which makes no promise. */
static inline uint64_t dx_ct_cycles(void) {
#if defined(__x86_64__)
	uint32_t lo, hi;
	__asm__ volatile("lfence\n\trdtsc" : "=a"(lo), "=d"(hi) : : "memory");
	return ((uint64_t)hi << 32) | lo;
#elif defined(__aarch64__)
	uint64_t v;
	__asm__ volatile("isb\n\tmrs %0, cntvct_el0" : "=r"(v) : : "memory");
	return v;
#else
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (uint64_t)ts.tv_sec * 1000000000u + (uint64_t)ts.tv_nsec;
#endif
}

static double dx_ct_clock(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (double)ts.tv_sec + (double)ts.tv_nsec / 1e9;
}

/* xorshift64*: the class of each call and the bytes of the random
 * class, seeded from the system's random source, and the bytes of the
 * fixed class, from DX_CT_FIXED_SEED. */
static uint64_t dx_ct_next(uint64_t *s) {
	*s ^= *s >> 12;
	*s ^= *s << 25;
	*s ^= *s >> 27;
	return *s * 0x2545F4914F6CDD1DULL;
}

/* The classes of a timing test's input (docs/secrets.md): zeros; a
 * fixed pattern, the same bytes for every call and every run, from
 * xorshift64* seeded with DX_CT_FIXED_SEED, which has no structure a
 * zero or a repeated byte has; and random bytes. Zeros and the fixed
 * pattern are each compared with random bytes. */
#define DX_CT_ZEROS 0
#define DX_CT_FIXED 1
#define DX_CT_RANDOM 2
#define DX_CT_CLASSES 3
#define DX_CT_FIXED_SEED 0x9E3779B97F4A7C15ULL

/* An input of n bytes of class c. */
static dx_string dx_ct_input(int c, dx_size n, uint64_t *rng) {
	dx_strbuf *b = dx_strbuf_alloc(n);
	unsigned char *p = (unsigned char *)b->data;
	/* The same work for every class: both streams are drawn and masked,
	 * with no branch on the class. */
	uint64_t m_random = (uint64_t)0 - (uint64_t)(c == DX_CT_RANDOM);
	uint64_t m_fixed = (uint64_t)0 - (uint64_t)(c == DX_CT_FIXED);
	uint64_t fs = DX_CT_FIXED_SEED;
	for (dx_size i = 0; i < n; i += 8) {
		uint64_t r = (dx_ct_next(rng) & m_random) | (dx_ct_next(&fs) & m_fixed);
		for (dx_size j = 0; j < 8 && i + j < n; j++) p[i + j] = (unsigned char)(r >> (8 * j));
	}
	return (dx_string){b, 0, n};
}

/* A class drawn uniformly. */
static int dx_ct_class_of(uint64_t *rng) {
	return (int)(((dx_ct_next(rng) >> 32) * DX_CT_CLASSES) >> 32);
}

static uint64_t dx_ct_seed(void) {
	dx_string s = dx_rt_random_bytes(8);
	uint64_t seed = 0;
	memcpy(&seed, dx_str_data(s), 8);
	dx_str_drop(s);
	return seed | 1;
}

int dx_ct_plain(int (*f)(dx_string), dx_size n) {
	uint64_t rng = dx_ct_seed();
	int failed = 0;
	for (int c = 0; c < DX_CT_CLASSES; c++) {
		dx_string s = dx_ct_input(c, n, &rng);
		failed |= f(s);
		dx_str_drop(s);
	}
	return failed;
}

/* Welford's running mean and variance of one class. */
typedef struct { double n, mean, m2; } dx_ct_class;

static void dx_ct_add(dx_ct_class *k, double x) {
	k->n += 1;
	double d = x - k->mean;
	k->mean += d / k->n;
	k->m2 += d * (x - k->mean);
}

/* The square root of x > 0 by Newton's method from above, which
 * decreases to it: sqrt is libm's, which the runtime does not link. */
static double dx_ct_sqrt(double x) {
	if (!(x < INFINITY)) return x;
	double y = x < 1 ? 1 : x;
	for (;;) {
		double z = (y + x / y) / 2;
		if (!(z < y)) return y;
		y = z;
	}
}

/* Welch's t of the two classes. */
static double dx_ct_t(const dx_ct_class *a, const dx_ct_class *b) {
	if (a->n < 2 || b->n < 2) return 0;
	double se = a->m2 / (a->n - 1) / a->n + b->m2 / (b->n - 1) / b->n;
	if (se == 0) return a->mean == b->mean ? 0 : INFINITY;
	return (a->mean - b->mean) / dx_ct_sqrt(se);
}

static int dx_ct_cmp(const void *a, const void *b) {
	uint64_t x = *(const uint64_t *)a, y = *(const uint64_t *)b;
	return x < y ? -1 : x > y;
}

/* DEOX_CT_CYCLES=1 (#1944): beside the ticks, each call's core cycles
 * and instructions, read from user space from two perf events this
 * thread opens, as a diagnostic: the ticks stay the verdict. Linux on
 * x86-64 only; elsewhere, or where the kernel refuses the events, cannot
 * give them to user space, or shares the counters with another user,
 * the mode says it is unavailable, and why, and the run goes on with
 * the ticks alone. */
#if defined(__linux__) && defined(__x86_64__) && defined(__has_include)
#if __has_include(<linux/perf_event.h>)
#define DX_CT_PMC 1
#include <linux/perf_event.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#endif
#endif

typedef struct {
#ifdef DX_CT_PMC
	struct perf_event_mmap_page *page;
	int fd;
#endif
	int lost; /* a read found no counter: shared, or taken away */
} dx_ct_pmc;

/* Opens one counter of this thread, user space only; NULL, or the
 * reason it cannot be read from user space. */
static const char *dx_ct_pmc_open(dx_ct_pmc *c, uint64_t config) {
	/* defined(__linux__) spelled out, which DX_CT_PMC implies, for the
	 * guard that holds every syscall( to a branch for Linux
	 * (TestRuntimeOpenBSDGuards). */
#if defined(__linux__) && defined(DX_CT_PMC)
	struct perf_event_attr a;
	memset(&a, 0, sizeof a);
	a.type = PERF_TYPE_HARDWARE;
	a.size = sizeof a;
	a.config = config;
	a.exclude_kernel = 1;
	a.exclude_hv = 1;
	/* read() then gives the times the event was enabled and running,
	 * as of the read: the whole-run check (dx_ct_pmc_whole). */
	a.read_format = PERF_FORMAT_TOTAL_TIME_ENABLED | PERF_FORMAT_TOTAL_TIME_RUNNING;
	c->lost = 0;
	c->fd = (int)syscall(SYS_perf_event_open, &a, 0, -1, -1, 0);
	if (c->fd < 0) return strerror(errno);
	c->page = mmap(NULL, (size_t)sysconf(_SC_PAGESIZE), PROT_READ, MAP_SHARED, c->fd, 0);
	if (c->page == MAP_FAILED) {
		c->page = NULL;
		return "the counter's page cannot be mapped";
	}
	if (!c->page->cap_user_rdpmc) return "the kernel does not let user space read the counter (rdpmc)";
	if (c->page->index == 0) return "the event is not on a counter of its own";
	if (c->page->pmc_width == 0 || c->page->pmc_width > 64) return "the kernel gives the counter no width";
	return NULL;
#else
	(void)c;
	(void)config;
	return "not on this target: Linux on x86-64 only";
#endif
}

static void dx_ct_pmc_close(dx_ct_pmc *c) {
#ifdef DX_CT_PMC
	if (c->page != NULL) munmap(c->page, (size_t)sysconf(_SC_PAGESIZE));
	if (c->fd >= 0) close(c->fd);
	c->page = NULL;
	c->fd = -1;
#else
	(void)c;
#endif
}

/* Whether the counter ran the whole time it was enabled: another user
 * of the counters multiplexes them, and a reading is then a part. By a
 * read() of the event, outside the timed calls, whose times are the
 * kernel's as of the read; the page's are only as of its last update. */
static int dx_ct_pmc_whole(const dx_ct_pmc *c) {
#ifdef DX_CT_PMC
	uint64_t v[3];
	if (c->fd < 0 || read(c->fd, v, sizeof v) != (ssize_t)sizeof v) return 0;
	return v[1] == v[2];
#else
	(void)c;
	return 0;
#endif
}

/* The counter's value, by the page's sequence lock: the index, the
 * offset the kernel keeps across a migration, and rdpmc, read again if
 * the kernel changed the page meanwhile. */
static inline uint64_t dx_ct_pmc_read(dx_ct_pmc *c) {
#ifdef DX_CT_PMC
	struct perf_event_mmap_page *p = c->page;
	uint32_t seq, idx;
	uint64_t count;
	do {
		seq = p->lock;
		__asm__ volatile("" ::: "memory");
		idx = p->index;
		count = (uint64_t)p->offset;
		if (idx != 0) {
			uint32_t lo, hi;
			__asm__ volatile("rdpmc" : "=a"(lo), "=d"(hi) : "c"(idx - 1));
			int64_t v = (int64_t)(((uint64_t)hi << 32) | lo);
			v = (int64_t)((uint64_t)v << (64 - p->pmc_width)) >> (64 - p->pmc_width);
			count += (uint64_t)v;
		} else {
			c->lost = 1;
		}
		__asm__ volatile("" ::: "memory");
	} while (p->lock != seq);
	return count;
#else
	(void)c;
	return 0;
#endif
}

#define DX_CT_FIRST 10000 /* the calls that set the cut-off */
#define DX_CT_ROUND 1000  /* the most calls between two looks at t */
#define DX_CT_BYTES (4 << 20) /* the most input made ahead of a round */
#define DX_CT_LEAK 10.0   /* |t| above this is a leak, as dudect takes it */

/* Times f on inputs of n bytes, of a class chosen at random for each
 * call, until the |t| of zeros or of the fixed pattern against random
 * bytes exceeds DX_CT_LEAK or seconds have passed (only the latter with
 * DEOX_CT_FULL=1). The inputs of a round are all made before the first
 * is timed, so that none is timed just after it was written. The slowest
 * tenth of the first DX_CT_FIRST calls sets a cut-off above which a time
 * is dropped: an interrupt or a migration, not f. Prints NAME, the larger t, the
 * number of times kept, and the t of zeros and of the fixed pattern
 * against random bytes, and returns 1 for a leak or an error of f's. */
int dx_ct_time(const char *name, int (*f)(dx_string), dx_size n, double seconds) {
	uint64_t rng = dx_ct_seed();
	dx_ct_class k[DX_CT_CLASSES] = {{0, 0, 0}, {0, 0, 0}, {0, 0, 0}};
	/* The times of each class above the cut-off, dropped: the cut is one
	 * for all classes, so a faster class loses less of its tail. */
	double cut_off[DX_CT_CLASSES] = {0, 0, 0};
	int round = n >= DX_CT_BYTES / DX_CT_ROUND ? (int)(DX_CT_BYTES / n) : DX_CT_ROUND;
	if (round < 1) round = 1;
	uint64_t *first = dx_xmalloc(DX_CT_FIRST * sizeof *first);
	unsigned char *first_c = dx_xmalloc(DX_CT_FIRST);
	dx_string *in = malloc((size_t)round * sizeof *in);
	unsigned char *cls = malloc((size_t)round);
	uint64_t *took = malloc((size_t)round * sizeof *took);
	if (first == NULL || first_c == NULL || in == NULL || cls == NULL || took == NULL) dx_panic_cstr("out of memory");
	/* DEOX_CT_CYCLES: the counters, each call's cycles and instructions,
	 * the first calls' cycles for a cut-off of their own, and per class
	 * their statistics; instructions are never cut. */
	const char *cyc_env = getenv("DEOX_CT_CYCLES");
	int pmc = 0;
	const char *pmc_why = NULL;
	dx_ct_pmc pc, pi;
	memset(&pc, 0, sizeof pc);
	memset(&pi, 0, sizeof pi);
#ifdef DX_CT_PMC
	pc.fd = pi.fd = -1;
#endif
	uint64_t *tcyc = NULL, *tins = NULL, *fcyc = NULL, ccut = UINT64_MAX;
	dx_ct_class kc[DX_CT_CLASSES] = {{0, 0, 0}, {0, 0, 0}, {0, 0, 0}};
	dx_ct_class ki[DX_CT_CLASSES] = {{0, 0, 0}, {0, 0, 0}, {0, 0, 0}};
	double ccut_off[DX_CT_CLASSES] = {0, 0, 0};
	if (cyc_env != NULL && strcmp(cyc_env, "force-unavailable") == 0) {
		pmc_why = "forced by DEOX_CT_CYCLES=force-unavailable";
	} else if (cyc_env != NULL && cyc_env[0] != 0 && strcmp(cyc_env, "1") != 0) {
		/* Only 1 turns it on: any other value is said, not ignored. */
		static char why[160];
		snprintf(why, sizeof why, "DEOX_CT_CYCLES=%.64s is neither 1 nor force-unavailable", cyc_env);
		pmc_why = why;
	} else if (cyc_env != NULL && strcmp(cyc_env, "1") == 0) {
		pmc_why = dx_ct_pmc_open(&pc, 0 /* PERF_COUNT_HW_CPU_CYCLES */);
		if (pmc_why == NULL) pmc_why = dx_ct_pmc_open(&pi, 1 /* PERF_COUNT_HW_INSTRUCTIONS */);
		if (pmc_why == NULL && !(dx_ct_pmc_whole(&pc) && dx_ct_pmc_whole(&pi))) pmc_why = "the counters are shared with another user (multiplexed)";
		if (pmc_why == NULL) {
			tcyc = malloc((size_t)round * sizeof *tcyc);
			tins = malloc((size_t)round * sizeof *tins);
			fcyc = malloc(DX_CT_FIRST * sizeof *fcyc);
			if (tcyc == NULL || tins == NULL || fcyc == NULL) dx_panic_cstr("out of memory");
			pmc = 1;
		}
	}
	uint64_t cut = UINT64_MAX;
	double start = dx_ct_clock(), t = 0, tz = 0, tf = 0, end = start + seconds;
	uint64_t ticks0 = dx_ct_cycles();
	/* DEOX_CT_FULL=1: the whole of seconds, without the stop at a leak,
	 * so that runs to be compared measure for the same time; a |t| over
	 * DX_CT_LEAK at the end is a leak still. */
	const char *full_env = getenv("DEOX_CT_FULL");
	int full = full_env != NULL && strcmp(full_env, "1") == 0;
	long long calls = 0;
	int failed = 0;
	while (!failed) {
		for (int i = 0; i < round; i++) {
			cls[i] = (unsigned char)dx_ct_class_of(&rng);
			in[i] = dx_ct_input(cls[i], n, &rng);
		}
		for (int i = 0; i < round && !failed; i++) {
			/* The counters are read outside the ticks' fenced reads, the
			 * same instructions for every class. */
			uint64_t i0 = 0, c0 = 0, c1 = 0, i1 = 0;
			if (pmc) {
				i0 = dx_ct_pmc_read(&pi);
				c0 = dx_ct_pmc_read(&pc);
			}
			uint64_t t0 = dx_ct_cycles();
			failed = f(in[i]);
			uint64_t t1 = dx_ct_cycles();
			if (pmc) {
				c1 = dx_ct_pmc_read(&pc);
				i1 = dx_ct_pmc_read(&pi);
				tcyc[i] = c1 - c0;
				tins[i] = i1 - i0;
			}
			took[i] = t1 - t0;
		}
		for (int i = 0; i < round; i++) dx_str_drop(in[i]);
		for (int i = 0; i < round && !failed; i++, calls++) {
			if (pmc) dx_ct_add(&ki[cls[i]], (double)tins[i]);
			if (calls >= DX_CT_FIRST) {
				if (took[i] <= cut) dx_ct_add(&k[cls[i]], (double)took[i]);
				else cut_off[cls[i]] += 1;
				if (pmc) {
					if (tcyc[i] <= ccut) dx_ct_add(&kc[cls[i]], (double)tcyc[i]);
					else ccut_off[cls[i]] += 1;
				}
				continue;
			}
			first[calls] = took[i];
			first_c[calls] = cls[i];
			if (pmc) fcyc[calls] = tcyc[i];
			if (calls < DX_CT_FIRST - 1) continue;
			uint64_t *sorted = malloc(DX_CT_FIRST * sizeof *sorted);
			if (sorted == NULL) dx_panic_cstr("out of memory");
			memcpy(sorted, first, DX_CT_FIRST * sizeof *sorted);
			qsort(sorted, DX_CT_FIRST, sizeof *sorted, dx_ct_cmp);
			cut = sorted[DX_CT_FIRST * 9 / 10];
			if (pmc) {
				/* Cycles are cut on their own 90th percentile, never on
				 * the ticks': a cut on ticks biases what moves with them. */
				memcpy(sorted, fcyc, DX_CT_FIRST * sizeof *sorted);
				qsort(sorted, DX_CT_FIRST, sizeof *sorted, dx_ct_cmp);
				ccut = sorted[DX_CT_FIRST * 9 / 10];
			}
			free(sorted);
			for (int j = 0; j < DX_CT_FIRST; j++) {
				if (first[j] <= cut) dx_ct_add(&k[first_c[j]], (double)first[j]);
				else cut_off[first_c[j]] += 1;
				if (pmc) {
					if (fcyc[j] <= ccut) dx_ct_add(&kc[first_c[j]], (double)fcyc[j]);
					else ccut_off[first_c[j]] += 1;
				}
			}
		}
		if (failed || calls < DX_CT_FIRST) continue;
		tz = dx_ct_t(&k[DX_CT_ZEROS], &k[DX_CT_RANDOM]);
		tf = dx_ct_t(&k[DX_CT_FIXED], &k[DX_CT_RANDOM]);
		t = fabs(tz) >= fabs(tf) ? tz : tf;
		if ((!full && fabs(t) > DX_CT_LEAK) || dx_ct_clock() >= end) break;
	}
	free(first);
	free(first_c);
	free(in);
	free(cls);
	free(took);
	free(tcyc);
	free(tins);
	free(fcyc);
	if (pmc && (pc.lost || pi.lost)) {
		/* A read found no counter: another user took it, or, on a CPU
		 * with two kinds of core, the thread ran on a kind whose PMU
		 * does not have the event. */
		pmc = 0;
		pmc_why = "a read found no counter: the counters were shared with another user, or the thread ran on a core type without this event (hybrid CPUs)";
	} else if (pmc && !(dx_ct_pmc_whole(&pc) && dx_ct_pmc_whole(&pi))) {
		pmc = 0;
		pmc_why = "the counters were shared with another user during the run (multiplexed)";
	}
	dx_ct_pmc_close(&pc);
	dx_ct_pmc_close(&pi);
	if (failed) return 1;
	printf("%s %.2f %.0f %.2f %.2f\n", name, t, k[0].n + k[1].n + k[2].n, tz, tf);
	/* The diagnostic, after the verdict's line: the t of zeros and of the
	 * fixed pattern against random bytes in core cycles and in
	 * instructions, or why there are none. */
	if (pmc) {
		printf("cycles %.2f %.2f\n", dx_ct_t(&kc[DX_CT_ZEROS], &kc[DX_CT_RANDOM]), dx_ct_t(&kc[DX_CT_FIXED], &kc[DX_CT_RANDOM]));
		printf("instructions %.2f %.2f\n", dx_ct_t(&ki[DX_CT_ZEROS], &ki[DX_CT_RANDOM]), dx_ct_t(&ki[DX_CT_FIXED], &ki[DX_CT_RANDOM]));
	} else if (pmc_why != NULL) {
		printf("cycles unavailable %s\n", pmc_why);
	}
	/* With DEOX_CT_STATS=1, the size of an effect beside its t: each
	 * class's calls kept, mean and standard deviation in the counter's
	 * ticks, and the counter's ticks per nanosecond over the run, by
	 * the monotonic clock. Each class's line ends with the fraction of its
	 * times the cut-off dropped. */
	const char *stats = getenv("DEOX_CT_STATS");
	if (stats != NULL && strcmp(stats, "1") == 0) {
		double ns = (dx_ct_clock() - start) * 1e9;
		uint64_t ticks = dx_ct_cycles() - ticks0;
		static const char *const names[DX_CT_CLASSES] = {"zeros", "fixed", "random"};
		for (int c = 0; c < DX_CT_CLASSES; c++) {
			double sd = k[c].n > 1 ? dx_ct_sqrt(k[c].m2 / (k[c].n - 1)) : 0;
			double seen = k[c].n + cut_off[c];
			printf("class %s %.0f %.3f %.3f %.6f\n", names[c], k[c].n, k[c].mean, sd, seen > 0 ? cut_off[c] / seen : 0);
		}
		for (int c = 0; pmc && c < DX_CT_CLASSES; c++) {
			double csd = kc[c].n > 1 ? dx_ct_sqrt(kc[c].m2 / (kc[c].n - 1)) : 0;
			double cseen = kc[c].n + ccut_off[c];
			double isd = ki[c].n > 1 ? dx_ct_sqrt(ki[c].m2 / (ki[c].n - 1)) : 0;
			printf("cycles_class %s %.0f %.3f %.3f %.6f\n", names[c], kc[c].n, kc[c].mean, csd, cseen > 0 ? ccut_off[c] / cseen : 0);
			printf("instructions_class %s %.0f %.3f %.3f\n", names[c], ki[c].n, ki[c].mean, isd);
		}
		printf("ticks_per_ns %.6f\n", ns > 0 ? (double)ticks / ns : 0);
	}
	return fabs(t) > DX_CT_LEAK;
}

/* Zeros n bytes at p in a way no optimiser may drop, even when nothing
 * reads them afterwards: what subtle.wipe is. explicit_bzero where the
 * C library has it; elsewhere memset through a volatile pointer, which
 * the compiler must load and call because it cannot know its value. */
#if !((defined(__GLIBC__) && (__GLIBC__ > 2 || (__GLIBC__ == 2 && __GLIBC_MINOR__ >= 25))) || defined(__OpenBSD__) || defined(__FreeBSD__))
static void *(*const volatile dx_wipe_memset)(void *, int, size_t) = memset;
#endif

void dx_rt_wipe(void *p, dx_size n) {
	if (p == NULL || n == 0) return;
#if (defined(__GLIBC__) && (__GLIBC__ > 2 || (__GLIBC__ == 2 && __GLIBC_MINOR__ >= 25))) || defined(__OpenBSD__) || defined(__FreeBSD__)
	explicit_bzero(p, n);
#else
	dx_wipe_memset(p, 0, n);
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
 * DX_MUTEX_STARVE_NS turns the lock to starving: an unlock then hands
 * the lock to the first waiter and lets it run, new arrivals queue
 * behind without trying, and the lock goes back to normal with the
 * last waiter or one that waited less.
 *
 * state is the lock bit, a bit for a waiter that has been woken and
 * not yet parked again or taken the lock (while it is set an unlock
 * wakes nobody else), the starving bit, and the number of waiters
 * from DX_MU_SHIFT up. A waiter counts itself in state before it
 * parks, and an unlock that takes one off the count owes one wake-up:
 * sema keeps those sent before their waiter reached the queue. */
enum { DX_MU_LOCKED = 1, DX_MU_WOKEN = 2, DX_MU_STARVING = 4, DX_MU_SHIFT = 3 };

/* Under ThreadSanitizer a Mutex is told to be one: its atomics already
 * order what the holders do, but as a lock the sanitizer names it among
 * the locks held in a report and checks the order deox code takes them
 * in. What the lock does inside, its parking and its wake-ups, is code
 * of the runtime's own the sanitizer is shown (the divert annotations
 * end the region pre_lock and pre_unlock begin, where it looks away). */
#if defined(DX_TSAN) && !defined(DX_SIM)
void __tsan_mutex_create(void *addr, unsigned flags);
void __tsan_mutex_destroy(void *addr, unsigned flags);
void __tsan_mutex_pre_lock(void *addr, unsigned flags);
void __tsan_mutex_post_lock(void *addr, unsigned flags, int recursion);
int __tsan_mutex_pre_unlock(void *addr, unsigned flags);
void __tsan_mutex_post_unlock(void *addr, unsigned flags);
void __tsan_mutex_pre_divert(void *addr, unsigned flags);
void __tsan_mutex_post_divert(void *addr, unsigned flags);
#define DX_TSAN_MU(call) (call)
#else
#define DX_TSAN_MU(call) ((void)0)
#endif
#define DX_MUTEX_STARVE_NS 1000000
#define DX_MUTEX_SPINS 4

void dx_mutex_init(dx_mutex *m) {
	pthread_mutex_init(&m->mu, NULL);
	m->state = 0;
	m->sema = 0;
	m->head = m->tail = NULL;
	m->poison = NULL;
	m->held_next = NULL;
	DX_TSAN_MU(__tsan_mutex_create(m, 0));
}

#ifdef DX_SIM
/* Under simulation the lock is the WebAssembly scheduler's
 * (deox_tasks.c): on one thread it is taken, or the task waits its
 * turn in order, and an unlock hands the lock to the first waiter,
 * which runs when the seed draws it, so a task that comes meanwhile
 * queues behind. The hosted lock's barging and its spin are races
 * between threads, of which there are none here, and its starvation
 * bound is a millisecond of real time, which a run that must repeat
 * cannot read. */
/* Its fields are under m->mu, which nothing on the simulator's thread
 * contends: a thread of C's own that calls in may take the lock too
 * (#2093), and must wait for it, or wake its waiter, no more than any
 * callback may. */
void dx_mutex_lock(dx_mutex *m) {
	dx_sim_yield_point();
	pthread_mutex_lock(&m->mu);
	if (m->state == 0) {
		m->state = DX_MU_LOCKED;
		pthread_mutex_unlock(&m->mu);
		return;
	}
	pthread_mutex_t *mu = &m->mu;
	dx_task *self = dx_current();
	dx_callback_no_wait(self, &mu, 1);
	dx_waiter w = { self, NULL, NULL, 0, false, NULL };
	dx_wq_push(&m->head, &m->tail, &w);
	dx_park(DX_WAIT_MUTEX, m, &mu, 1);
	/* Handed over by the unlock: the lock is this task's. */
}

void dx_mutex_unlock(dx_mutex *m) {
	pthread_mutex_lock(&m->mu);
	dx_waiter *w = m->head;
	if (w == NULL) {
		m->state = 0;
	} else {
		/* Refused before the lock is handed over (dx_sim_push). */
		if (dx_sim_c_thread) {
			pthread_mutex_unlock(&m->mu);
			dx_sim_c_thread_refuse("wake a task");
		}
		m->head = w->next;
		if (m->tail == w) m->tail = NULL;
	}
	pthread_mutex_unlock(&m->mu);
	if (w != NULL) dx_ready(w->task);
	dx_sim_yield_point();
}
#else
static inline bool dx_mu_cas(dx_mutex *m, int32_t *old, int32_t new) {
	return __atomic_compare_exchange_n(&m->state, old, new, false, __ATOMIC_ACQ_REL, __ATOMIC_RELAXED);
}

/* Parks until an unlock sends a wake-up, or takes one sent already. A
 * waiter that waited before goes to the front. */
static void dx_mutex_sleep(dx_mutex *m, bool first) {
	pthread_mutex_lock(&m->mu);
	if (m->sema > 0) {
		m->sema--;
		pthread_mutex_unlock(&m->mu);
		return;
	}
	pthread_mutex_t *mu = &m->mu;
	dx_task *self = dx_current();
	dx_callback_no_wait(self, &mu, 1);
	dx_waiter w = { self, NULL, NULL, 0, false, NULL };
	if (first) {
		w.next = m->head;
		m->head = &w;
		if (m->tail == NULL) m->tail = &w;
	} else {
		dx_wq_push(&m->head, &m->tail, &w);
	}
	dx_park(DX_WAIT_MUTEX, m, &mu, 1);
}

/* Sends one wake-up. The woken task is readied like any other: it runs
 * when the unlocking task parks, or on a worker with nothing to do if
 * that takes long (dx_steal_next). With handoff the lock is the waiter's
 * already (starving), and the unlocking task steps aside for it. */
static void dx_mutex_wake(dx_mutex *m, bool handoff) {
	pthread_mutex_lock(&m->mu);
	dx_waiter *x = m->head;
	dx_task *t = NULL;
	if (x == NULL) {
		m->sema++;
	} else {
		m->head = x->next;
		if (m->head == NULL) m->tail = NULL;
		t = x->task;
	}
	pthread_mutex_unlock(&m->mu);
	if (t == NULL) return;
	dx_worker *w = dx_cur_worker;
	dx_task *self = w == NULL ? NULL : w->current;
	dx_ready(t);
	if (handoff && self != NULL && self->callback == 0 && self->foreign == 0) dx_yield();
}

static void dx_mutex_lock_slow(dx_mutex *m) {
	int64_t wait_start = 0;
	bool starving = false, awoke = false;
	int iter = 0;
	int32_t old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
	for (;;) {
		/* Held and not starving: worth a short spin while another
		 * thread can be the holder. */
		if ((old & (DX_MU_LOCKED | DX_MU_STARVING)) == DX_MU_LOCKED && iter < DX_MUTEX_SPINS && dx_sched.nworkers > 1) {
			/* A spinner says so, and the unlock wakes no waiter to
			 * race it. */
			if (!awoke && (old & DX_MU_WOKEN) == 0 && (old >> DX_MU_SHIFT) != 0) {
				int32_t seen = old;
				if (dx_mu_cas(m, &seen, old | DX_MU_WOKEN)) awoke = true;
			}
			for (int i = 0; i < 30; i++) dx_cpu_relax();
			iter++;
			old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
			continue;
		}
		int32_t new = old;
		/* A starving lock is not taken: it is handed over. */
		if ((old & DX_MU_STARVING) == 0) new |= DX_MU_LOCKED;
		if ((old & (DX_MU_LOCKED | DX_MU_STARVING)) != 0) new += 1 << DX_MU_SHIFT;
		if (starving && (old & DX_MU_LOCKED) != 0) new |= DX_MU_STARVING;
		if (awoke) new &= ~DX_MU_WOKEN;
		if (!dx_mu_cas(m, &old, new)) continue; /* old is what was there */
		if ((old & (DX_MU_LOCKED | DX_MU_STARVING)) == 0) return; /* taken */
		bool first = wait_start != 0;
		if (wait_start == 0) wait_start = dx_now_ns();
		DX_TSAN_MU(__tsan_mutex_pre_divert(m, 0));
		dx_mutex_sleep(m, first);
		DX_TSAN_MU(__tsan_mutex_post_divert(m, 0));
		starving = starving || dx_now_ns() - wait_start > DX_MUTEX_STARVE_NS;
		old = __atomic_load_n(&m->state, __ATOMIC_RELAXED);
		if ((old & DX_MU_STARVING) != 0) {
			/* Handed over: the lock bit is this task's to set, and its
			 * place among the waiters to give up. Starving ends with
			 * the last waiter, or with one that did not wait long. */
			int32_t delta = DX_MU_LOCKED - (1 << DX_MU_SHIFT);
			if (!starving || (old >> DX_MU_SHIFT) == 1) delta -= DX_MU_STARVING;
			__atomic_add_fetch(&m->state, delta, __ATOMIC_ACQ_REL);
			return;
		}
		awoke = true;
		iter = 0;
	}
}

void dx_mutex_lock(dx_mutex *m) {
	DX_TSAN_MU(__tsan_mutex_pre_lock(m, 0));
	int32_t free = 0;
	if (!dx_mu_cas(m, &free, DX_MU_LOCKED)) dx_mutex_lock_slow(m);
	DX_TSAN_MU(__tsan_mutex_post_lock(m, 0, 0));
}

/* The wake-up an unlock owes, if any: none when nobody waits or
 * somebody is awake already (a task that took the lock, a waiter on
 * its way, a spinner). */
static void dx_mutex_unlock_wake(dx_mutex *m, int32_t new) {
	if (new == 0) return;
	if ((new & DX_MU_STARVING) != 0) {
		DX_TSAN_MU(__tsan_mutex_pre_divert(m, 0));
		dx_mutex_wake(m, true);
		DX_TSAN_MU(__tsan_mutex_post_divert(m, 0));
		return;
	}
	int32_t old = new;
	for (;;) {
		if ((old >> DX_MU_SHIFT) == 0 || (old & (DX_MU_LOCKED | DX_MU_WOKEN | DX_MU_STARVING)) != 0) return;
		if (dx_mu_cas(m, &old, (old - (1 << DX_MU_SHIFT)) | DX_MU_WOKEN)) {
			DX_TSAN_MU(__tsan_mutex_pre_divert(m, 0));
			dx_mutex_wake(m, false);
			DX_TSAN_MU(__tsan_mutex_post_divert(m, 0));
			return;
		}
	}
}

void dx_mutex_unlock(dx_mutex *m) {
	DX_TSAN_MU(__tsan_mutex_pre_unlock(m, 0));
	dx_mutex_unlock_wake(m, __atomic_sub_fetch(&m->state, DX_MU_LOCKED, __ATOMIC_ACQ_REL));
	DX_TSAN_MU(__tsan_mutex_post_unlock(m, 0));
}
#endif /* DX_SIM */

void dx_mutex_destroy(dx_mutex *m) {
	DX_TSAN_MU(__tsan_mutex_destroy(m, 0));
	pthread_mutex_destroy(&m->mu);
	if (m->poison != NULL && m->poison != dx_poison_fixed) dx_free(m->poison);
}

dx_wg *dx_wg_new(void) {
	dx_wg *w = dx_xmalloc(sizeof *w);
	dx_hdr_init(&w->hdr);
	pthread_mutex_init(&w->mu, NULL);
	w->count = 0;
	w->head = w->tail = NULL;
	return w;
}

/* An add that would take the count below zero is refused before it
 * changes anything (#2102): the group is left as it was, so another
 * task's add while the refusal's panic unwinds counts from where the
 * count was, and a wait does not return before the work it counts. */
void dx_wg_add(dx_wg *w, dx_int n) {
	pthread_mutex_lock(&w->mu);
	if (w->count + n < 0) {
		pthread_mutex_unlock(&w->mu);
		dx_panic_cstr("wait group count went negative");
	}
	w->count += n;
	if (w->count == 0) {
		dx_waiter *x;
		while ((x = dx_wq_claim(&w->head, &w->tail)) != NULL) dx_ready(x->task);
	}
	pthread_mutex_unlock(&w->mu);
}

void dx_wg_wait(dx_wg *w) {
	pthread_mutex_lock(&w->mu);
	if (w->count == 0) {
		pthread_mutex_unlock(&w->mu);
		return;
	}
	pthread_mutex_t *mu = &w->mu;
	dx_task *self = dx_current();
	dx_callback_no_wait(self, &mu, 1);
#if defined(DX_LIB) && !defined(DX_SIM)
	/* The initialisers' task, joining while the library starts (#2293). */
	bool joining = atomic_load_explicit(&dx_lib_init_task, memory_order_acquire) == self;
	if (__builtin_expect(joining, 0)) dx_lib_join(w);
#endif
	dx_waiter x = { self, NULL, NULL, 0, false, NULL };
	dx_wq_push(&w->head, &w->tail, &x);
	dx_park(DX_WAIT_WG, w, &mu, 1);
#if defined(DX_LIB) && !defined(DX_SIM)
	if (__builtin_expect(joining, 0)) dx_lib_joined();
#endif
}

void dx_wg_free(dx_wg *w) {
	pthread_mutex_destroy(&w->mu);
	free(w);
}

/* gpu.cpu()'s workgroups (docs/gpu.md, step 7): the invocations of a
 * group of a kernel that calls gpu.barrier() run as tasks, and a
 * barrier parks each until every invocation still running is there,
 * then wakes them all: each phase between two barriers runs for the
 * whole group before the next begins. An invocation that ends counts
 * as there from then on. */
typedef struct dx_gpu_group {
	pthread_mutex_t mu;
	dx_size alive, arrived;
	dx_waiter *head, *tail;
	dx_wg *done;
} dx_gpu_group;

typedef struct {
	dx_gpu_group *g;
	void (*fn)(void *);
	void *env;
} dx_gpu_inv;

/* Under mu: once every invocation still running is at the barrier,
 * wakes them. */
static void dx_gpu_release(dx_gpu_group *g) {
	if (g->arrived == 0 || g->arrived < g->alive) return;
	g->arrived = 0;
	dx_waiter *x;
	while ((x = dx_wq_claim(&g->head, &g->tail)) != NULL) dx_ready(x->task);
}

static void dx_gpu_inv_main(void *p) {
	dx_gpu_inv *inv = p;
	dx_gpu_group *g = inv->g;
	dx_current()->gpu = g;
	inv->fn(inv->env);
	/* Collected before the invocation is counted out (#2045). */
	dx_collect_at_end(dx_current());
	dx_current()->gpu = NULL;
	pthread_mutex_lock(&g->mu);
	g->alive--;
	dx_gpu_release(g);
	pthread_mutex_unlock(&g->mu);
	dx_wg_add(g->done, -1);
}

void dx_gpu_group_run(dx_size n, void (*fn)(void *), void *envs, dx_size env_size) {
	dx_gpu_group g;
	pthread_mutex_init(&g.mu, NULL);
	g.alive = n;
	g.arrived = 0;
	g.head = g.tail = NULL;
	g.done = dx_wg_new();
	dx_wg_add(g.done, (dx_int)n);
	dx_gpu_inv *invs = malloc(n * sizeof *invs);
	if (invs == NULL) dx_panic_cstr("out of memory");
	for (dx_size k = 0; k < n; k++) {
		invs[k] = (dx_gpu_inv){ &g, fn, (char *)envs + k * env_size };
		dx_spawn(dx_gpu_inv_main, &invs[k]);
	}
	dx_wg_wait(g.done);
	/* The last invocation readies this task while it holds done's lock,
	 * and lets go after: taking the lock once waits for that, so done is
	 * not freed, and its memory handed to the next group's, under a
	 * thread still unlocking it. The wait groups of the language are
	 * counted references, which the waker holds; this one is not. */
	pthread_mutex_lock(&g.done->mu);
	pthread_mutex_unlock(&g.done->mu);
	dx_wg_free(g.done);
	free(invs);
	pthread_mutex_destroy(&g.mu);
}

void dx_gpu_barrier(void) {
	dx_gpu_group *g = dx_current()->gpu;
	if (g == NULL) return; /* a kernel called as a function: a group of one */
	pthread_mutex_lock(&g->mu);
	g->arrived++;
	if (g->arrived >= g->alive) {
		dx_gpu_release(g);
		pthread_mutex_unlock(&g->mu);
		return;
	}
	pthread_mutex_t *mu = &g->mu;
	dx_task *self = dx_current();
	dx_callback_no_wait(self, &mu, 1);
	dx_waiter x = { self, NULL, NULL, 0, false, NULL };
	dx_wq_push(&g->head, &g->tail, &x);
	dx_park(DX_WAIT_WG, g, &mu, 1);
}

/* ------------------------------------------------------------------ */
/* Processes and signals                                               */

/* dx_rt_spawn, dx_rt_wait, dx_rt_kill and dx_rt_signal_notify are the
 * system's (deox_os.h). */

/* ================================================================== */
/* BEGIN pty and terminal (std/pty, std/term)                          */
/*                                                                     */
/* Self-contained: nothing above or below calls into this block, and   */
/* it calls nothing of the runtime but dx_cstr, dx_str_from,           */
/* dx_str_data, dx_cloexec, dx_set_nonblock and dx_child_env. The libc */
/* calls it makes: posix_openpt, grantpt, unlockpt, ptsname_r (ptsname */
/* off Linux), open, close, read, write, pipe, fcntl, ioctl with       */
/* TIOCGWINSZ, TIOCSWINSZ and TIOCSCTTY, fork, setsid, dup2, chdir,    */
/* execvp, _exit, waitpid, isatty, tcgetattr, tcsetattr, cfmakeraw.    */
/* A system without pseudo-terminals answers ENOSYS to all of it.      */
/* ================================================================== */

#if defined(_WIN32)

int dx_rt_pty_open(int *master_fd) { (void)master_fd; return ENOSYS; }
int dx_rt_pty_name(int master_fd, dx_string *name) { (void)master_fd; (void)name; return ENOSYS; }
int dx_rt_pty_spawn(dx_string slave, dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, int rows, int cols, int *pid) {
	(void)slave; (void)cmd; (void)args; (void)dir; (void)env; (void)rows; (void)cols; (void)pid;
	return ENOSYS;
}
/* The dx_rt_term_ functions are the console's, with the rest of the
 * Windows half (deox_os_windows.c). */

#else

#include <termios.h>
#include <sys/ioctl.h>
#include <sys/wait.h>

/* A new pseudo-terminal: the master end, unlocked, non-blocking so
 * that reads and writes park in the poller, and not inherited. */
int dx_rt_pty_open(int *master_fd) {
	int fd = posix_openpt(O_RDWR | O_NOCTTY);
	if (fd < 0) return errno;
	if (grantpt(fd) != 0 || unlockpt(fd) != 0) {
		int e = errno;
		close(fd);
		return e;
	}
	dx_cloexec(fd);
	dx_set_nonblock(fd);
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
int dx_rt_pty_name(int master_fd, dx_string *name) {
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
	*name = dx_str_from(buf, strlen(buf));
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
int dx_rt_pty_spawn(dx_string slave, dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, int rows, int cols, int *pid) {
	dx_string *items = args->items;
	/* As dx_spawn_has_nul refuses for a spawn: no word, directory,
	 * variable or terminal name is cut at a NUL. */
	if (dx_str_holds_nul(cmd) || dx_str_holds_nul(dir) || dx_str_holds_nul(slave)) return EINVAL;
	for (dx_size i = 0; i < args->len; i++)
		if (dx_str_holds_nul(items[i])) return EINVAL;
	dx_string *vars = env->items;
	for (dx_size i = 0; i < env->len; i++)
		if (dx_str_holds_nul(vars[i])) return EINVAL;
	char **argv = calloc(args->len + 2, sizeof(char *));
	if (argv == NULL) return ENOMEM;
	argv[0] = dx_cstr(cmd);
	for (dx_size i = 0; i < args->len; i++) argv[i + 1] = dx_cstr(items[i]);
	char **envp = env->len > 0 ? dx_child_env(env) : environ;
	char *cdir = dir.len > 0 ? dx_cstr(dir) : NULL;
	char *cslave = dx_cstr(slave);
	struct winsize ws;
	memset(&ws, 0, sizeof ws);
	ws.ws_row = (unsigned short)rows;
	ws.ws_col = (unsigned short)cols;
	int report[2] = {-1, -1};
	int e = 0;
	pid_t child = -1;
	if (pipe(report) != 0) e = errno;
	if (e == 0) {
		dx_cloexec(report[0]);
		dx_cloexec(report[1]);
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
	for (dx_size i = 0; i < args->len + 1; i++) free(argv[i]);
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

int dx_rt_term_get_size(int fd, int *rows, int *cols) {
	struct winsize ws;
	if (ioctl(fd, TIOCGWINSZ, &ws) != 0) return errno;
	*rows = ws.ws_row;
	*cols = ws.ws_col;
	return 0;
}

/* The kernel sends SIGWINCH to the terminal's foreground processes
 * when the size changes. */
int dx_rt_term_set_size(int fd, int rows, int cols) {
	struct winsize ws;
	memset(&ws, 0, sizeof ws);
	if (rows < 0 || rows > 0xFFFF || cols < 0 || cols > 0xFFFF) return EINVAL;
	ws.ws_row = (unsigned short)rows;
	ws.ws_col = (unsigned short)cols;
	return ioctl(fd, TIOCSWINSZ, &ws) == 0 ? 0 : errno;
}

int dx_rt_term_isatty(int fd) {
	return isatty(fd) == 1;
}

/* The terminal's settings, as the bytes of a struct termios: opaque
 * to the program, which only hands them back to dx_rt_term_set. */
int dx_rt_term_get(int fd, dx_string *saved) {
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
	*saved = dx_str_from((const char *)&t, sizeof t);
	return 0;
}

int dx_rt_term_set(int fd, dx_string saved) {
	struct termios t;
	if (saved.len != sizeof t) return EINVAL;
	memcpy(&t, dx_str_data(saved), sizeof t);
	for (;;) {
		if (tcsetattr(fd, TCSADRAIN, &t) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

/* Raw mode: bytes as they are typed, no echo, no signals from keys. */
int dx_rt_term_raw(int fd) {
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

int dx_rt_term_echo(int fd, int on) {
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
int dx_rt_term_winch(void) {
	return SIGWINCH;
}

#endif

/* END pty and terminal                                                */
/* ================================================================== */

int dx_rt_create(dx_string path, int *fd_out) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_OPEN, -1);
	if (fe) return fe;
#endif
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | DX_NOCTTY, 0644);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_write_all(int fd, dx_string data) {
#ifdef DX_SIM
	int fe = dx_sim_disk_fault(DX_DISK_WRITE, fd);
	if (fe) return fe;
	dx_size whole = data.len;
	data.len = dx_sim_short_write(fd, data.len);
#endif
	const char *p = dx_str_data(data);
	dx_size left = data.len;
	while (left > 0) {
		int err;
		ssize_t n = dx_block_write(fd, p, left, &err);
		if (n < 0) {
			if (err == EINTR) continue;
			return err;
		}
		p += n;
		left -= (dx_size)n;
	}
#ifdef DX_SIM
	if (data.len < whole) return ENOSPC;
#endif
	return 0;
}

int dx_rt_remove(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int rc = unlink(c);
	int e = errno;
	free(c);
	return rc == 0 ? 0 : e;
}

bool dx_rt_getenv(dx_string name, dx_string *out) {
	/* A name with a NUL is no variable's: "PATH\0X" is not PATH. */
	char *c = dx_cstr(name);
	if (c == NULL) return false;
	const char *v = getenv(c);
	free(c);
	if (v == NULL) return false;
	*out = dx_str_from(v, strlen(v));
	return true;
}

/* A float in C's syntax, the whole string; "inf", "nan" and hex floats
 * are accepted as strtod does, surrounding space is not. */
bool dx_rt_parse_float(dx_string s, dx_f64 *out) {
	if (s.len == 0) return false;
	/* strtod wants a terminator; a number with more digits than fit
	 * here is still a number. */
	char small[513];
	char *buf = s.len < sizeof small ? small : malloc(s.len + 1);
	if (buf == NULL) dx_panic_cstr("out of memory");
	memcpy(buf, dx_str_data(s), s.len);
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

/* The narrow floats' parse (docs/f16.md, step 5): a float read exactly
 * and rounded to odd, with each thread's big numbers. */
#define DX_PARSE_STATE static __thread
#include "deox_parse.c"


/* The system's half of the runtime: what deox_os.h declares. */
#if defined(_WIN32)
#include "deox_os_windows.c"
#else
#include "deox_os_posix.c"
#endif

/* ------------------------------------------------------------------ */
/* Coverage (SPEC §10): begin                                          */
/*                                                                     */
/* Units register from constructors, so before dx_init. The profile is */
/* Go's text format, one line per block:                               */
/*   file:line.col,line.col statements count                           */
/* It is written by exit (the end of main and os.exit both get there)  */
/* and by a panic, which aborts without running exit's handlers. Each  */
/* process writes a file of its own name, so a program that starts     */
/* copies of itself loses nothing.                                     */

static dx_cov_unit *dx_cov_units;
static pthread_mutex_t dx_cov_mu = PTHREAD_MUTEX_INITIALIZER;
static bool dx_cov_done;

void dx_cov_register(dx_cov_unit *u) {
	if (dx_cov_units == NULL) atexit(dx_cov_flush);
	u->next = dx_cov_units;
	dx_cov_units = u;
}

void dx_cov_flush(void) {
	if (dx_cov_units == NULL) return;
	/* A second panic, or a panic during exit, waits for the first writer
	 * instead of aborting under it. */
	pthread_mutex_lock(&dx_cov_mu);
	if (dx_cov_done) {
		pthread_mutex_unlock(&dx_cov_mu);
		return;
	}
	dx_cov_done = true;
	const char *dir = getenv("DEOX_COVERDIR");
	if (dir == NULL || dir[0] == '\0') {
		fprintf(stderr, "warning: DEOX_COVERDIR is not set, so no coverage profile is written\n");
		pthread_mutex_unlock(&dx_cov_mu);
		return;
	}
	/* Named by the system's clock, not the program's: under simulation
	 * dx_unix_ns is the simulated clock, whose read may panic (a task
	 * past its reads, a thread of C's own), and that panic's flush would
	 * wait on dx_cov_mu, held here, for ever (#2113). */
	struct timespec now;
	clock_gettime(CLOCK_REALTIME, &now);
	static char path[4096];
	int len = snprintf(path, sizeof path, "%s/cov.%ld.%lld.txt", dir, (long)getpid(), (long long)now.tv_sec * 1000000000LL + now.tv_nsec);
	FILE *f = len > 0 && (size_t)len < sizeof path ? fopen(path, "w") : NULL;
	if (f == NULL) {
		fprintf(stderr, "warning: cannot write the coverage profile in %s: %s\n", dir, strerror(errno));
		pthread_mutex_unlock(&dx_cov_mu);
		return;
	}
	bool count = false;
	for (dx_cov_unit *u = dx_cov_units; u != NULL; u = u->next) count = count || u->count;
	fprintf(f, "mode: %s\n", count ? "count" : "set");
	for (dx_cov_unit *u = dx_cov_units; u != NULL; u = u->next) {
		for (uint32_t i = 0; i < u->n; i++) {
			const dx_cov_block *b = &u->blocks[i];
			unsigned long long c = u->count
				? (unsigned long long)__atomic_load_n(&((const dx_u64_aligned *)u->counters)[i], __ATOMIC_RELAXED)
				: (unsigned long long)((const unsigned char *)u->counters)[i];
			fprintf(f, "%s:%u.%u,%u.%u %u %llu\n", u->files[b->file],
				(unsigned)b->line0, (unsigned)b->col0, (unsigned)b->line1, (unsigned)b->col1, (unsigned)b->stmts, c);
		}
	}
	if (fclose(f) != 0) fprintf(stderr, "warning: writing the coverage profile %s: %s\n", path, strerror(errno));
	pthread_mutex_unlock(&dx_cov_mu);
}

/* Coverage: end                                                       */
/* ------------------------------------------------------------------ */
/* Profiling and the task dump                                         */

/* Three tools for looking at a running program (SPEC §10), all off
 * until asked for:
 *
 *   - a CPU profile, by sampling: DEOX_CPUPROFILE=FILE, or
 *     runtime.start_cpu_profile for a window. A timer interrupts each
 *     thread as it uses CPU time; the handler records where it was.
 *   - a heap profile: DEOX_MEMPROFILE=FILE. One allocation in every
 *     DEOX_MEMPROFILE_RATE bytes (512 KiB) is recorded with its stack,
 *     and its release is noticed, so the profile knows what is in use.
 *     It counts what malloc hands out. A task's stack is not that: it
 *     is address space from a pool, touched as far as the task goes and
 *     reused by the next; a task shows as its descriptor, allocated
 *     where it was spawned.
 *   - a task dump: SIGQUIT (DEOX_TASKDUMP names another signal, or 0
 *     for none), or runtime.dump_tasks. Every task, what it waits on,
 *     and its stack, on stderr; the program carries on.
 *
 * Profiles are written in pprof's format (profile.proto, uncompressed),
 * with the names already resolved by the panic trace's symboliser, so
 * the file stands alone: `deox prof` and `go tool pprof` both read it.
 *
 * The memory this section allocates for itself is not profiled: below
 * this line malloc and free are the C library's again. */
#undef malloc
#undef calloc
#undef realloc
#undef free
#ifdef DX_ASITES
/* Still sites in a test build (deox_core.h, DX_ASITES). */
#define malloc(n) DX_LIBC_SITE((malloc)(n))
#define calloc(count, n) DX_LIBC_SITE((calloc)(count, n))
#define realloc(p, n) DX_LIBC_SITE((realloc)(p, n))
#endif

#if !defined(DX_OS_NO_PROFILER)
#if !defined(DX_BT_ELF)
#include <dlfcn.h>
#endif

/* Program counters below this are not addresses but the names of what a
 * sample could not be walked through. */
enum {
	DX_SYN_SCHED = 1, /* a worker with no task: looking for work, switching */
	DX_SYN_FOREIGN,   /* C code called from a task: its frames are not walked */
	DX_SYN_TIMER,     /* the timer thread */
	DX_SYN_POLLER,    /* the poller thread */
	DX_SYN_UNWALKED,  /* a task whose stack could not be told (mid stack switch) */
	DX_SYN_LOST,      /* samples dropped: the buffer was full */
	DX_SYN_OTHER,     /* a thread that is not the runtime's */
	DX_SYN_RUNTIME,   /* an allocation made outside any task */
	DX_SYN_MAX
};

static const char *const dx_syn_names[DX_SYN_MAX] = {
	"", "runtime.scheduler", "runtime.foreign", "runtime.timer", "runtime.poller",
	"runtime.unwalkable", "runtime.lost_samples", "runtime.other_threads", "runtime.outside_tasks",
};

#define DX_PROF_DEPTH 64

/* One record per thread of the runtime, never freed; the list is only
 * added to at its head, so it can be read without a lock. */
typedef struct dx_prof_thread {
	struct dx_prof_thread *next;
	pthread_t th;
	long tid;
	int kind;
	dx_worker *w;
	/* CPU samples: stacks with their counts, in a table only this thread
	 * writes (in its signal handler). An entry is hash, count, depth and
	 * the addresses; index maps a hash to an entry's offset plus one. */
	uintptr_t *arena;
	uint32_t *index;
	size_t used;
	uint64_t lost;
	_Atomic int busy;
	uintptr_t scratch[DX_PROF_DEPTH];
#if defined(__linux__)
	timer_t timer;
	bool has_timer;
#endif
	/* The task dump: where this worker was when it was stopped. */
	_Atomic int dump_ack;
	int dump_n;
	uintptr_t dump_sp;
	uintptr_t dump_pcs[DX_PROF_DEPTH];
} dx_prof_thread;

#define DX_PROF_ARENA ((size_t)1 << 19) /* words: 4 MiB of address space a thread */
#define DX_PROF_SLOTS ((size_t)1 << 15)

static _Atomic(dx_prof_thread *) dx_prof_threads;
static __thread dx_prof_thread *dx_prof_self;
static pthread_mutex_t dx_prof_mu = PTHREAD_MUTEX_INITIALIZER;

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
} dx_cpu = { .fd = -1 };

/* Whether a CPU profile is being taken: deox test's batch stops one a
 * test left running (dx_test_batch). */
static bool dx_prof_cpu_running(void) { return atomic_load(&dx_cpu.on) != 0; }

static struct {
	_Atomic int req;  /* the number of the dump being taken */
	_Atomic int hold; /* workers stay stopped while this is the dump's number */
	_Atomic int done; /* the last dump finished */
	int pipe[2];
	int signo;
} dx_dump = { .pipe = { -1, -1 } };

/* The machine state a signal interrupted. Without it (a system this
 * was not written for) there is no CPU profile and a running task's
 * stack is not shown. */
#if defined(__linux__) && defined(__x86_64__)
#include <ucontext.h>
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RIP], sp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RSP], fp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_RBP])
#elif defined(__linux__) && defined(__aarch64__)
#include <ucontext.h>
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.pc, sp = (uintptr_t)(uc)->uc_mcontext.sp, fp = (uintptr_t)(uc)->uc_mcontext.regs[29])
#define DX_UC_LR(uc) ((uintptr_t)(uc)->uc_mcontext.regs[30])
#elif defined(__linux__) && defined(__i386__)
#include <ucontext.h>
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.gregs[REG_EIP], sp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_ESP], fp = (uintptr_t)(uc)->uc_mcontext.gregs[REG_EBP])
#elif defined(__linux__) && defined(__arm__)
#include <ucontext.h>
/* Thumb code's frame pointer is r7. */
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.arm_pc, sp = (uintptr_t)(uc)->uc_mcontext.arm_sp, fp = (uintptr_t)(uc)->uc_mcontext.arm_r7)
#define DX_UC_LR(uc) ((uintptr_t)(uc)->uc_mcontext.arm_lr)
#elif defined(__linux__) && defined(__riscv)
#include <ucontext.h>
/* __gregs is x0 to x31 with the pc in x0's place: 1 is ra, 2 sp, 8 s0. */
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.__gregs[0], sp = (uintptr_t)(uc)->uc_mcontext.__gregs[2], fp = (uintptr_t)(uc)->uc_mcontext.__gregs[8])
#define DX_UC_LR(uc) ((uintptr_t)(uc)->uc_mcontext.__gregs[1])
#elif defined(__FreeBSD__) && defined(__riscv)
#include <ucontext.h>
/* FreeBSD names the registers: the pc is sepc, s0 the first of gp_s. */
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext.mc_gpregs.gp_sepc, sp = (uintptr_t)(uc)->uc_mcontext.mc_gpregs.gp_sp, fp = (uintptr_t)(uc)->uc_mcontext.mc_gpregs.gp_s[0])
#define DX_UC_LR(uc) ((uintptr_t)(uc)->uc_mcontext.mc_gpregs.gp_ra)
#elif defined(__APPLE__) && defined(__x86_64__)
#include <sys/ucontext.h>
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)(uc)->uc_mcontext->__ss.__rip, sp = (uintptr_t)(uc)->uc_mcontext->__ss.__rsp, fp = (uintptr_t)(uc)->uc_mcontext->__ss.__rbp)
#elif defined(__APPLE__) && defined(__aarch64__)
#include <sys/ucontext.h>
#define DX_UC(uc, pc, sp, fp) (pc = (uintptr_t)__darwin_arm_thread_state64_get_pc((uc)->uc_mcontext->__ss), sp = (uintptr_t)__darwin_arm_thread_state64_get_sp((uc)->uc_mcontext->__ss), fp = (uintptr_t)__darwin_arm_thread_state64_get_fp((uc)->uc_mcontext->__ss))
#define DX_UC_LR(uc) ((uintptr_t)__darwin_arm_thread_state64_get_lr((uc)->uc_mcontext->__ss))
#endif
#if !defined(DX_UC_LR)
#define DX_UC_LR(uc) ((uintptr_t)0)
#endif

/* Whether the arm64 code at ip is a function's way in or out at an
 * instruction where its own frame record is not what x29 points at:
 * before the record is made, or after it is undone, so that x29 is
 * still (or again) the caller's frame pointer and x30 holds the
 * return address into the caller (#1953). What a way in is:
 * paciasp, pacibsp, bti c or bti jc, the first instruction of a
 * function under -mbranch-protection; and any instruction from which
 * nothing but the prologue's stores and stack moves (stp, str, sub
 * sp) lead to the add (or mov) that sets x29, gcc's `sub sp; stp
 * x29, x30, [sp, #M]; add x29, sp, #M` and clang's callee-saved stp
 * before its mov included. A way out: any instruction from which
 * nothing but the epilogue's loads, stack moves and autiasp lead to a
 * return, unless one of the loads is into x29 or x30 (the ldp of the
 * two, or either alone, by ldp or ldr), before which the record is
 * still in use. A leaf that makes no
 * record has x29 its caller's throughout and is told only at its
 * return; a profile build gives every leaf a record
 * (-mno-omit-leaf-frame-pointer, cmd/deox). A tail call's branch is
 * not told: a sample on it misses the caller. Reads ip[0] and at most
 * DX_A64_SCAN - 1 more words, each only after the one before matched
 * a prologue's or an epilogue's form, and never one outside the 4 KiB
 * block that holds ip: that block lies inside the page of the code
 * the signal interrupted, whatever the page size (4, 16 or 64 KiB),
 * while the next page may be unmapped, past the end of a freestanding
 * object's text, after an asm fn that ends without a return. A scan
 * that would cross returns false, as one that meets an unknown form
 * does: the sample misses its caller, and names no wrong frame. Pure,
 * and tested on any host (internal/cgen, TestProfEntryArm64). */
#define DX_A64_SCAN 8
static inline bool dx_a64_frameless_at(const uint32_t *ip) {
	uint32_t w = ip[0];
	if (w == 0xd503233fu || w == 0xd503237fu || w == 0xd503245fu || w == 0xd50324dfu) return true; /* paciasp, pacibsp, bti c, bti jc */
	uintptr_t end = ((uintptr_t)ip | 4095u) + 1; /* the first byte past ip's 4 KiB block */
	for (int i = 0; i < DX_A64_SCAN; i++) {
		if ((uintptr_t)(ip + i) + sizeof(uint32_t) > end) return false;
		w = ip[i];
		if (w == 0xd65f03c0u || w == 0xd65f0bffu || w == 0xd65f0fffu) return true; /* ret, retaa, retab */
		if (w == 0xd50323bfu || w == 0xd50323ffu) continue;                        /* autiasp, autibsp */
		if ((w & 0xff8003ffu) == 0x910003fdu) return true;                         /* add x29, sp, #N; mov x29, sp */
		if ((w & 0xff8003ffu) == 0xd10003ffu || (w & 0xff8003ffu) == 0x910003ffu) continue; /* sub sp, sp, #N; add sp, sp, #N */
		if (((w >> 5) & 31) != 31) return false; /* every other form here has sp for its base */
		uint32_t op = w & 0xffc00000u, rt = w & 31, rt2 = (w >> 10) & 31;
		if (op == 0xa8c00000u || op == 0xa9400000u || op == 0xa9c00000u) { /* ldp x, post-index, offset, pre-index */
			if (rt == 29 || rt == 30 || rt2 == 29 || rt2 == 30) return false; /* the record is in use until this load */
			continue;
		}
		if (op == 0xf9400000u || (w & 0xffe00c00u) == 0xf8400400u) { /* ldr x, offset and post-index */
			if (rt == 29 || rt == 30) return false;
			continue;
		}
		if (op == 0xa9800000u || op == 0xa9000000u || op == 0xa8800000u ||       /* stp x */
		    op == 0x6d800000u || op == 0x6d000000u || op == 0x6c800000u ||       /* stp d */
		    op == 0x6cc00000u || op == 0x6d400000u || op == 0x6dc00000u ||       /* ldp d */
		    op == 0xfd000000u || op == 0xfd400000u ||                            /* str d, ldr d */
		    op == 0xf9000000u || (w & 0xffe00c00u) == 0xf8000c00u)               /* str x, offset and pre-index */
			continue;
		return false;
	}
	return false;
}

/* The caller of the function a signal interrupted, when the function
 * was at an instruction where its frame record does not exist: on its
 * way in, before the record is made, or on its way out, after it is
 * undone. The frame pointer is then still (or again) the caller's, and
 * following it alone would skip the caller. Returns 0 anywhere else.
 * Reads the instruction at pc, which was about to be executed, and at
 * most one word of the stack inside [sp, hi). */
static uintptr_t dx_prof_entry_caller(uintptr_t pc, uintptr_t sp, uintptr_t hi, uintptr_t lr) {
#if defined(__x86_64__)
	DX_UNUSED(lr);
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
	DX_UNUSED(sp);
	DX_UNUSED(hi);
	if ((pc & 3) != 0) return 0;
	return dx_a64_frameless_at((const uint32_t *)pc) ? lr : 0;
#else
	return 0;
#endif
}

/* The routines written in assembly have no size in the symbol table,
 * and a sample inside one is told by its address: which of them holds
 * pc, NULL for none. They are laid out in the order they are written. */
extern const char dx_prof_strip[] __asm__(DX_SYM(dx_stack_strip));

static const char *dx_prof_asm(uintptr_t pc) {
	uintptr_t sw = (uintptr_t)dx_ctx_switch, call = (uintptr_t)dx_call_on_stack, strip = (uintptr_t)dx_prof_strip;
	if (pc >= sw && pc - sw < (call > sw && call - sw < 256 ? call - sw : 64)) return "dx_ctx_switch";
	if (pc >= call && pc - call < (strip > call && strip - call < 64 ? strip - call : 32)) return "dx_call_on_stack";
	if (pc >= strip && pc - strip < 96) return "dx_stack_strip";
	return NULL;
}

/* A walk of a task's stack from outside its frames: the deadlock
 * reporter's and the profiler's. It reads the words of other functions'
 * live frames, the parts AddressSanitizer poisons between a frame's
 * locals among them (the redzones), which no instrumented read may
 * touch (#2053). Each such function checks its own bound, the task's
 * stack [lo, hi) with hi below the task pointer at its top, and reads
 * nothing outside it, so it is not instrumented: what it reads is the
 * task's memory, only not that frame's to read. */
#define DX_STACK_WALK __attribute__((no_sanitize("address")))

/* Follows frame records upward from fp, reading only inside [lo, hi),
 * and appends the callers' addresses, each one byte inside its call
 * instruction. A frame that kept no frame pointer ends the walk or
 * yields an address that names nothing: a frame pointer register that
 * held something else may point at a redzone (DX_STACK_WALK).
 * Async-signal-safe. */
static DX_STACK_WALK int dx_prof_chain(uintptr_t fp, uintptr_t lo, uintptr_t hi, uintptr_t *pcs, int n, int max) {
	if (hi < 2 * sizeof(uintptr_t)) return n;
	fp = DX_FP_RECORD(fp);
	while (n < max) {
		if (fp < lo || fp > hi - 2 * sizeof(uintptr_t) || (fp & (sizeof(uintptr_t) - 1)) != 0) break;
		uintptr_t next = ((const uintptr_t *)fp)[0], ret = dx_ret_addr(((const uintptr_t *)fp)[1]);
		/* The outermost frame of a task has no caller: on arm64 what it
		 * holds as one is the address the task was started at. */
		if (ret < 4096 || ret == (uintptr_t)dx_task_entry) break;
		pcs[n++] = ret - 1;
		if (DX_FP_RECORD(next) <= fp) break;
		lo = fp + 2 * sizeof(uintptr_t);
		fp = DX_FP_RECORD(next);
	}
	return n;
}

/* The stack of the code a signal interrupted on this thread, innermost
 * first, as addresses and DX_SYN_ markers. What state the thread is in
 * is told from its stack pointer: inside the current task's stack it is
 * the task's code; outside it with a foreign call in progress it is C
 * code on the thread's own stack; otherwise it is the scheduler, which
 * includes the instants of a context switch, where the registers belong
 * half to one side and half to the other. Only a task's stack is ever
 * read, and only between the stack pointer and its end.
 * Async-signal-safe. */
static int dx_prof_walk(dx_prof_thread *pt, uintptr_t pc, uintptr_t sp, uintptr_t fp, uintptr_t lr, uintptr_t *pcs, int max) {
	int n = 0;
	pcs[n++] = pc;
	if (pt->kind == DX_THR_TIMER) {
		pcs[n++] = DX_SYN_TIMER;
		return n;
	}
	if (pt->kind == DX_THR_POLLER) {
		pcs[n++] = DX_SYN_POLLER;
		return n;
	}
	dx_task *t = pt->w->current;
	const char *in_asm = dx_prof_asm(pc);
	if (t == NULL || (in_asm != NULL && in_asm[3] == 'c' && in_asm[4] == 't')) { /* dx_ctx_switch */
		pcs[n++] = DX_SYN_SCHED;
		return n;
	}
	if (t->swapping) {
		pcs[n++] = DX_SYN_UNWALKED;
		return n;
	}
	uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(dx_task *);
	bool on_task = sp >= lo && sp < hi;
	if (!on_task && t->foreign == 0) {
		pcs[n++] = DX_SYN_SCHED;
		return n;
	}
#if defined(DX_BT_FP)
	if (on_task) {
		/* lr is x30 as the signal handler read it, already stripped of
		 * its pointer-authentication signature (dx_ret_addr there):
		 * between paciasp and autiasp x30 is signed, and the caller taken
		 * from it is an address the symbols know. */
		uintptr_t caller = dx_prof_entry_caller(pc, sp, hi, lr);
		if (caller >= 4096) pcs[n++] = caller - 1;
		n = dx_prof_chain(fp, sp, hi, pcs, n, max - 2);
	}
	if (t->foreign > 0 && n < max - 2) {
		/* In C, or in a callback from it: the C frames in between are on
		 * the thread's stack and keep no frame pointers; the task's own
		 * resume at the frame of the foreign call. */
		uintptr_t tfp = DX_FP_RECORD(t->task_fp);
		if (tfp >= lo && tfp <= hi - 2 * sizeof(uintptr_t) && (tfp & (sizeof(uintptr_t) - 1)) == 0 && (!on_task || tfp > sp)) {
			/* Unless the walk above already came through it (the task is
			 * between entering the call and leaving its stack). */
			bool seen = false;
			uintptr_t ret = dx_ret_addr(((const uintptr_t *)tfp)[1]);
			for (int i = 1; i < n; i++)
				if (pcs[i] == ret - 1) seen = true;
			if (!seen) {
				pcs[n++] = DX_SYN_FOREIGN;
				n = dx_prof_chain(t->task_fp, lo, hi, pcs, n, max);
			}
		} else if (!on_task) {
			pcs[n++] = DX_SYN_FOREIGN;
		}
	}
#else
	/* No frame pointers in this build: the innermost address is exact,
	 * and under it only what the task was started with is known. */
	DX_UNUSED(lr);
	if (!on_task) pcs[n++] = DX_SYN_FOREIGN;
	pcs[n++] = (uintptr_t)t->fn;
#endif
	return n;
}

static uint64_t dx_prof_hash(const uintptr_t *pcs, int n) {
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
static void dx_prof_record(dx_prof_thread *pt, const uintptr_t *pcs, int n, uintptr_t weight) {
	if (pt->arena == NULL) return;
	uint64_t h = dx_prof_hash(pcs, n);
	size_t slot = (size_t)(h >> 20) & (DX_PROF_SLOTS - 1);
	for (size_t probe = 0; probe < 64; probe++, slot = (slot + 1) & (DX_PROF_SLOTS - 1)) {
		uint32_t at = pt->index[slot];
		if (at == 0) {
			if (pt->used + 3 + (size_t)n > DX_PROF_ARENA) break;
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
static void dx_prof_handler(int sig, siginfo_t *si, void *ucv) {
	DX_UNUSED(sig);
	int saved = errno;
	dx_prof_thread *pt = dx_prof_self;
	bool tick = true;
#if defined(SI_TKILL)
	if (si != NULL && si->si_code == SI_TKILL) tick = false;
#endif
#if defined(SI_LWP)
	/* FreeBSD's pthread_kill, the dump's, as SI_TKILL is Linux's. */
	if (si != NULL && si->si_code == SI_LWP) tick = false;
#endif
	if (si != NULL && si->si_code == SI_USER) tick = false;
	if (pt == NULL) {
		if (tick && atomic_load(&dx_cpu.on)) atomic_fetch_add(&dx_cpu.stray, 1);
		errno = saved;
		return;
	}
	uintptr_t pc = 0, sp = 0, fp = 0, lr = 0;
#if defined(DX_UC)
	const ucontext_t *uc = ucv;
	DX_UC(uc, pc, sp, fp);
	lr = dx_ret_addr(DX_UC_LR(uc));
#else
	DX_UNUSED(ucv);
#endif
	int req = atomic_load(&dx_dump.req);
	if (pt->kind == DX_THR_WORKER && req != atomic_load(&pt->dump_ack) && atomic_load(&dx_dump.hold) == req) {
		pt->dump_n = pc != 0 ? dx_prof_walk(pt, pc, sp, fp, lr, pt->dump_pcs, DX_PROF_DEPTH) : 0;
		pt->dump_sp = sp;
		atomic_store(&pt->dump_ack, req);
		while (atomic_load(&dx_dump.hold) == req) {
			struct timespec ts = { 0, 200000 };
			nanosleep(&ts, NULL);
		}
	}
	if (tick && pc != 0 && atomic_load(&dx_cpu.on)) {
		atomic_store(&pt->busy, 1);
		if (atomic_load(&dx_cpu.on)) {
			/* A timer that expired again before its signal was taken (the
			 * kernel counts CPU time in ticks, coarser than a high sampling
			 * rate) says how often: this stack stands for them all. */
			uintptr_t weight = 1;
#if defined(__linux__) && defined(SI_TIMER)
			if (si != NULL && si->si_code == SI_TIMER && si->si_overrun > 0) weight += (uintptr_t)si->si_overrun;
#endif
			int n = dx_prof_walk(pt, pc, sp, fp, lr, pt->scratch, DX_PROF_DEPTH);
			dx_prof_record(pt, pt->scratch, n, weight);
		}
		atomic_store(&pt->busy, 0);
	}
	errno = saved;
}

static void dx_prof_install(void) {
	if (dx_cpu.handler) return;
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_sigaction = dx_prof_handler;
	sa.sa_flags = SA_SIGINFO | SA_RESTART;
	sigemptyset(&sa.sa_mask);
	sigaction(SIGPROF, &sa, NULL);
	dx_cpu.handler = true;
}

static void *dx_prof_map(size_t bytes) {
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
static bool dx_prof_timer_arm(dx_prof_thread *pt) {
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
	long ns = 1000000000L / dx_cpu.hz;
	struct itimerspec its = { { ns / 1000000000L, ns % 1000000000L }, { ns / 1000000000L, ns % 1000000000L } };
	if (timer_settime(pt->timer, 0, &its, NULL) != 0) {
		timer_delete(pt->timer);
		return false;
	}
	pt->has_timer = true;
	return true;
}

static void dx_prof_timer_disarm(dx_prof_thread *pt) {
	if (!pt->has_timer) return;
	timer_delete(pt->timer);
	pt->has_timer = false;
}
#else
static bool dx_prof_timer_arm(dx_prof_thread *pt) {
	DX_UNUSED(pt);
	return false;
}
static void dx_prof_timer_disarm(dx_prof_thread *pt) { DX_UNUSED(pt); }
#endif

static void dx_prof_itimer(int hz) {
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

/* With dx_prof_mu held: an empty sample table for the thread. */
static bool dx_prof_thread_reset(dx_prof_thread *pt) {
	if (pt->arena == NULL) {
		uintptr_t *arena = dx_prof_map(DX_PROF_ARENA * sizeof(uintptr_t));
		uint32_t *index = dx_prof_map(DX_PROF_SLOTS * sizeof(uint32_t));
		if (arena == NULL || index == NULL) return false;
		pt->index = index;
		pt->arena = arena;
	} else {
		memset(pt->index, 0, DX_PROF_SLOTS * sizeof(uint32_t));
	}
	pt->used = 0;
	pt->lost = 0;
	return true;
}

static void dx_prof_thread_start(int kind, void *worker) {
	dx_prof_thread *pt = calloc(1, sizeof *pt);
	if (pt == NULL) return;
	pt->th = pthread_self();
	pt->kind = kind;
	pt->w = worker;
#if defined(__linux__)
	pt->tid = (long)syscall(SYS_gettid);
#elif defined(__APPLE__)
	/* The number a debugger knows the thread by (deox-tasks). */
	uint64_t id = 0;
	if (pthread_threadid_np(NULL, &id) == 0) pt->tid = (long)id;
#endif
	pthread_mutex_lock(&dx_prof_mu);
	pt->next = atomic_load(&dx_prof_threads);
	dx_prof_self = pt;
	atomic_store(&dx_prof_threads, pt);
	/* A thread that starts while a profile is being taken joins it. */
	if (atomic_load(&dx_cpu.on) && dx_prof_thread_reset(pt) && !dx_cpu.itimer && !dx_prof_timer_arm(pt)) {
		dx_cpu.itimer = true;
		for (dx_prof_thread *o = pt; o != NULL; o = o->next) dx_prof_timer_disarm(o);
		dx_prof_itimer(dx_cpu.hz);
	}
	pthread_mutex_unlock(&dx_prof_mu);
}

/* A growing byte buffer; mem is set when memory ran out, and whatever
 * was being built is then not written. */
typedef struct dx_pb {
	uint8_t *p;
	size_t len, cap;
	bool mem;
} dx_pb;

static void dx_pb_bytes(dx_pb *b, const void *data, size_t n) {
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

static void dx_pb_varint(dx_pb *b, uint64_t v) {
	uint8_t tmp[10];
	int n = 0;
	do {
		tmp[n] = (uint8_t)(v & 0x7f);
		v >>= 7;
		if (v != 0) tmp[n] |= 0x80;
		n++;
	} while (v != 0);
	dx_pb_bytes(b, tmp, (size_t)n);
}

/* The protocol buffer encodings a profile needs: an integer field, and
 * a field holding bytes (a string, a message, a packed list). */
static void dx_pb_int(dx_pb *b, int field, uint64_t v) {
	if (v == 0) return;
	dx_pb_varint(b, (uint64_t)field << 3);
	dx_pb_varint(b, v);
}

static void dx_pb_data(dx_pb *b, int field, const void *data, size_t n) {
	dx_pb_varint(b, (uint64_t)field << 3 | 2);
	dx_pb_varint(b, n);
	dx_pb_bytes(b, data, n);
}

/* What is known of one address of a profile or a dump. */
typedef struct dx_prof_loc {
	uintptr_t addr;
	uint64_t name, sysname, file; /* string table indexes */
	int line;
	uint64_t func; /* function id, 1-based */
	bool program;  /* a function of the program, not the runtime's or C's */
	bool glue;     /* what stands between a task's entry and the program */
	bool entry;    /* the LLVM backend's C entry of a closure, dxc_c<n> */
} dx_prof_loc;

/* The generated function that calls main.main is nothing a profile's
 * reader wrote or can change. Where the compiler makes its call a jump
 * (gcc on Linux does) it leaves no frame; where it does not (clang on
 * macOS) a stack would read dx_task_entry;dx_main_task;main.main. The
 * frame is left out of every stack, so that a profile reads the same
 * on every system. */
static bool dx_prof_glue(const char *sym) {
	return sym != NULL && strcmp(sym, "dx_main_task") == 0;
}

/* Interned strings: the profile's string table. */
typedef struct dx_prof_strs {
	char **v;
	size_t n, cap;
	uint32_t *slots; /* index plus one */
	size_t nslots;
	bool mem;
} dx_prof_strs;

static uint64_t dx_prof_strhash(const char *s) {
	uint64_t h = 0xcbf29ce484222325ull;
	for (; *s != '\0'; s++) h = (h ^ (uint8_t)*s) * 0x100000001b3ull;
	return h ^ h >> 29;
}

static uint64_t dx_prof_str(dx_prof_strs *t, const char *s) {
	if (t->mem) return 0;
	if ((t->n + 1) * 2 > t->nslots) {
		size_t ns = t->nslots ? t->nslots * 2 : 1024;
		uint32_t *slots = calloc(ns, sizeof *slots);
		if (slots == NULL) {
			t->mem = true;
			return 0;
		}
		for (size_t i = 0; i < t->n; i++) {
			size_t h = (size_t)dx_prof_strhash(t->v[i]) & (ns - 1);
			while (slots[h] != 0) h = (h + 1) & (ns - 1);
			slots[h] = (uint32_t)i + 1;
		}
		free(t->slots);
		t->slots = slots;
		t->nslots = ns;
	}
	size_t h = (size_t)dx_prof_strhash(s) & (t->nslots - 1);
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

static void dx_prof_strs_free(dx_prof_strs *t) {
	for (size_t i = 0; i < t->n; i++) free(t->v[i]);
	free(t->v);
	free(t->slots);
	memset(t, 0, sizeof *t);
}

static int dx_prof_cmp_addr(const void *a, const void *b) {
	uintptr_t x = *(const uintptr_t *)a, y = *(const uintptr_t *)b;
	return x < y ? -1 : x > y ? 1 : 0;
}

#if defined(DX_BT_ELF)
typedef struct dx_prof_fn {
	uintptr_t lo, hi;
	const char *name;
	bool weak;
} dx_prof_fn;

/* By address, and at one address a weak symbol before the others: the
 * lookup takes the last function that starts at or below an address,
 * so the name it finds is the function's own, not the weak alias a
 * debug build gives it under its name in the source, which clang's
 * assembler types as a function of the same size (gcc's leaves it
 * untyped, and out of the table). Picked by qsort's whim instead, the
 * alias did not demangle, and a task dump left the frame out (#1967),
 * as dx_bt_symbol avoids for a panic's trace. */
static int dx_prof_cmp_fn(const void *a, const void *b) {
	const dx_prof_fn *x = a, *y = b;
	if (x->lo != y->lo) return x->lo < y->lo ? -1 : 1;
	return (int)y->weak - (int)x->weak;
}

/* The shared object an address outside the executable belongs to. */
typedef struct dx_prof_obj {
	uintptr_t addr;
	const char *name;
} dx_prof_obj;

static int dx_prof_find_obj(struct dl_phdr_info *info, size_t size, void *data) {
	DX_UNUSED(size);
	dx_prof_obj *o = data;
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
static void dx_prof_symbolize(const uintptr_t *addrs, size_t n, dx_prof_loc *locs, dx_prof_strs *strs, bool *has_lines) {
	char name[512];
	name[0] = '\0';
	*has_lines = false;
	for (size_t i = 0; i < n; i++) {
		memset(&locs[i], 0, sizeof locs[i]);
		locs[i].addr = addrs[i];
	}
#if defined(DX_BT_ELF)
	dx_bt_image im;
	bool open = dx_bt_open(&im);
	dx_prof_fn *fns = NULL;
	size_t nfns = 0;
	dx_bt_frame *fr = NULL;
	if (open && im.strsz > 0 && im.str[im.strsz - 1] == '\0') {
		fns = malloc((im.nsyms + 1) * sizeof *fns);
		for (size_t i = 0; fns != NULL && i < im.nsyms; i++) {
			const ElfW(Sym) *s = &im.syms[i];
			if (ELF64_ST_TYPE(s->st_info) != STT_FUNC || s->st_shndx == SHN_UNDEF || s->st_name >= im.strsz) continue;
			fns[nfns].lo = s->st_value;
			fns[nfns].hi = s->st_value + (s->st_size ? s->st_size : 1);
			fns[nfns].name = im.str + s->st_name;
			fns[nfns].weak = ELF64_ST_BIND(s->st_info) == STB_WEAK;
			nfns++;
		}
		if (fns != NULL) qsort(fns, nfns, sizeof *fns, dx_prof_cmp_fn);
	}
	if (open && im.line != NULL && n > 0) {
		fr = calloc(n, sizeof *fr);
		if (fr != NULL) {
			/* Subtracting the load address keeps the order. */
			for (size_t i = 0; i < n; i++) fr[i].addr = addrs[i] >= DX_SYN_MAX ? addrs[i] - im.base : 0;
			dx_bt_lines(&im, fr, (int)n, true);
		}
	}
#elif defined(DX_OS_BT_LINES)
	/* The system's half hands over the line table (a .dSYM's on macOS),
	 * and the dynamic linker names the functions, as in a panic's
	 * trace. */
	dx_bt_image im;
	uintptr_t bias = 0;
	dx_bt_frame *fr = NULL;
	if (n > 0 && dx_os_bt_image(&im, &bias) && im.line != NULL) {
		fr = calloc(n, sizeof *fr);
		if (fr != NULL) {
			for (size_t i = 0; i < n; i++) fr[i].addr = addrs[i] >= DX_SYN_MAX ? addrs[i] - bias : 0;
			dx_bt_lines(&im, fr, (int)n, true);
		}
	}
#endif
	for (size_t i = 0; i < n; i++) {
		dx_prof_loc *l = &locs[i];
		const char *sym = NULL;
		const char *file = "";
		if (addrs[i] < DX_SYN_MAX) {
			sym = dx_syn_names[addrs[i]];
			snprintf(name, sizeof name, "%s", sym);
		} else {
#if defined(DX_BT_ELF)
			uintptr_t a = addrs[i] - im.base;
			size_t lo = 0, hi = nfns;
			while (lo < hi) {
				size_t mid = lo + (hi - lo) / 2;
				if (fns[mid].lo <= a) lo = mid + 1; else hi = mid;
			}
			if (lo > 0 && a < fns[lo - 1].hi) sym = fns[lo - 1].name;
			if (sym == NULL) sym = dx_prof_asm(addrs[i]);
			if (fr != NULL && fr[i].line > 0) {
				l->line = fr[i].line;
				file = fr[i].file;
				*has_lines = true;
			}
			if (sym == NULL) {
				Dl_info info;
				dx_prof_obj o = { addrs[i], NULL };
				if (dladdr != NULL && dladdr((void *)addrs[i], &info) != 0 && info.dli_sname != NULL) {
					sym = info.dli_sname;
					if (info.dli_fname != NULL) file = info.dli_fname;
				} else if (dl_iterate_phdr(dx_prof_find_obj, &o) != 0 && o.name != NULL && o.name[0] != '\0') {
					const char *base = strrchr(o.name, '/');
					snprintf(name, sizeof name, "[%s]", base != NULL ? base + 1 : o.name);
					file = o.name;
				}
			}
#else
			Dl_info info;
			if (dladdr((void *)addrs[i], &info) != 0 && info.dli_sname != NULL) sym = info.dli_sname;
#if defined(DX_OS_BT_LINES)
			if (fr != NULL && fr[i].line > 0) {
				l->line = fr[i].line;
				file = fr[i].file;
				*has_lines = true;
			}
#endif
#endif
			if (sym != NULL) {
				dx_bt_buf b = { name, 0, sizeof name - 1 };
				if (dx_bt_demangle(sym, &b)) {
					l->program = true;
					name[b.len] = '\0';
					/* Closures and spawned calls have no name of their own:
					 * the number the compiler gave them tells them apart. */
					const char *raw = strncmp(sym, "ll_", 3) == 0 ? sym + 3 : sym;
					/* The LLVM backend's bodies are dxc_fnll<n> and
					 * dxc_thunkll<n>: the same number. */
					if (strncmp(raw, "dxc_fn", 6) == 0) snprintf(name, sizeof name, "<closure %.20s>", raw + (strncmp(raw + 6, "ll", 2) == 0 ? 8 : 6));
					/* Its C entry, dxc_c<n>, where the link folded the
					 * body in: the same number. */
					else if (strncmp(raw, "dxc_c", 5) == 0 && raw[5] >= '0' && raw[5] <= '9') {
						snprintf(name, sizeof name, "<closure %.20s>", raw + 5);
						l->entry = true;
					}
					else if (strncmp(raw, "dxc_thunk", 9) == 0) snprintf(name, sizeof name, "<spawn %.20s>", raw + (strncmp(raw + 9, "ll", 2) == 0 ? 11 : 9));
				} else if (strncmp(sym, "dxcb_", 5) == 0) {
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
		l->glue = dx_prof_glue(sym);
		l->name = dx_prof_str(strs, name);
		l->sysname = dx_prof_str(strs, sym != NULL ? sym : name);
		l->file = dx_prof_str(strs, file);
		name[0] = '\0';
	}
#if defined(DX_BT_ELF)
	free(fns);
	free(fr);
	if (open) dx_bt_close(&im);
#elif defined(DX_OS_BT_LINES)
	free(fr);
#endif
}

/* One stack of a profile with its values. */
typedef struct dx_prof_sample {
	const uintptr_t *pcs;
	int n;
	int64_t v[4];
} dx_prof_sample;

typedef struct dx_prof_types {
	int nv;
	const char *type[4], *unit[4];
	const char *period_type, *period_unit;
	int64_t period;
	const char *default_type;
	int64_t time_ns, duration_ns;
} dx_prof_types;

static void dx_pb_value_type(dx_pb *out, int field, dx_prof_strs *strs, const char *type, const char *unit) {
	dx_pb m = { 0 };
	dx_pb_int(&m, 1, dx_prof_str(strs, type));
	dx_pb_int(&m, 2, dx_prof_str(strs, unit));
	dx_pb_data(out, field, m.p, m.len);
	out->mem |= m.mem;
	free(m.p);
}

/* Writes the samples to fd as a pprof profile: every address a
 * location, every function it resolved to a function with its name,
 * and one mapping, the executable, marked as already symbolised.
 * Returns 0 or an errno. */
static int dx_prof_write(int fd, const dx_prof_types *ty, const dx_prof_sample *samples, size_t nsamples) {
	size_t total = 0;
	for (size_t i = 0; i < nsamples; i++) total += (size_t)samples[i].n;
	uintptr_t *addrs = malloc((total + 1) * sizeof *addrs);
	if (addrs == NULL) return ENOMEM;
	size_t na = 0;
	for (size_t i = 0; i < nsamples; i++)
		for (int j = 0; j < samples[i].n; j++) addrs[na++] = samples[i].pcs[j];
	qsort(addrs, na, sizeof *addrs, dx_prof_cmp_addr);
	size_t nu = 0;
	for (size_t i = 0; i < na; i++)
		if (nu == 0 || addrs[nu - 1] != addrs[i]) addrs[nu++] = addrs[i];
	dx_prof_loc *locs = calloc(nu + 1, sizeof *locs);
	dx_prof_strs strs = { 0 };
	dx_pb out = { 0 }, m = { 0 }, sub = { 0 };
	uint64_t *func_of = NULL; /* by name's string index: the function id */
	int err = 0;
	if (locs == NULL) {
		err = ENOMEM;
		goto done;
	}
	dx_prof_str(&strs, ""); /* index 0 is the empty string */
	bool has_lines = false;
	dx_prof_symbolize(addrs, nu, locs, &strs, &has_lines);

	for (int i = 0; i < ty->nv; i++) dx_pb_value_type(&out, 1, &strs, ty->type[i], ty->unit[i]);
	for (size_t i = 0; i < nsamples; i++) {
		m.len = sub.len = 0;
		for (int j = 0; j < samples[i].n; j++) {
			const uintptr_t *at = bsearch(&samples[i].pcs[j], addrs, nu, sizeof *addrs, dx_prof_cmp_addr);
			if (locs[at - addrs].glue) continue;
			dx_pb_varint(&sub, (uint64_t)(at - addrs) + 1);
		}
		dx_pb_data(&m, 1, sub.p, sub.len);
		sub.len = 0;
		for (int j = 0; j < ty->nv; j++) dx_pb_varint(&sub, (uint64_t)samples[i].v[j]);
		dx_pb_data(&m, 2, sub.p, sub.len);
		dx_pb_data(&out, 2, m.p, m.len);
	}
	/* The mapping: the executable. */
	char exe[4096] = "";
#if defined(__linux__)
	ssize_t en = readlink("/proc/self/exe", exe, sizeof exe - 1);
	exe[en > 0 ? en : 0] = '\0';
#endif
	m.len = 0;
	dx_pb_int(&m, 1, 1);
	dx_pb_int(&m, 5, dx_prof_str(&strs, exe));
	dx_pb_int(&m, 7, 1);
	dx_pb_int(&m, 8, has_lines);
	dx_pb_int(&m, 9, has_lines);
	dx_pb_data(&out, 3, m.p, m.len);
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
			dx_pb_int(&m, 1, nfunc);
			dx_pb_int(&m, 2, locs[i].name);
			dx_pb_int(&m, 3, locs[i].sysname);
			dx_pb_int(&m, 4, locs[i].file);
			dx_pb_data(&out, 5, m.p, m.len);
		}
		locs[i].func = func_of[locs[i].name];
		m.len = sub.len = 0;
		dx_pb_int(&m, 1, i + 1);
		if (locs[i].addr >= DX_SYN_MAX) {
			dx_pb_int(&m, 2, 1);
			dx_pb_int(&m, 3, locs[i].addr);
		}
		dx_pb_int(&sub, 1, locs[i].func);
		dx_pb_int(&sub, 2, (uint64_t)locs[i].line);
		dx_pb_data(&m, 4, sub.p, sub.len);
		dx_pb_data(&out, 4, m.p, m.len);
	}
	/* The strings these name must be interned before the table is
	 * written. */
	uint64_t pt = dx_prof_str(&strs, ty->period_type), pu = dx_prof_str(&strs, ty->period_unit);
	uint64_t dt = ty->default_type != NULL ? dx_prof_str(&strs, ty->default_type) : 0;
	for (size_t i = 0; i < strs.n; i++) dx_pb_data(&out, 6, strs.v[i], strlen(strs.v[i]));
	dx_pb_int(&out, 9, (uint64_t)ty->time_ns);
	dx_pb_int(&out, 10, (uint64_t)ty->duration_ns);
	m.len = 0;
	dx_pb_int(&m, 1, pt);
	dx_pb_int(&m, 2, pu);
	dx_pb_data(&out, 11, m.p, m.len);
	dx_pb_int(&out, 12, (uint64_t)ty->period);
	dx_pb_int(&out, 14, dt);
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
	dx_prof_strs_free(&strs);
	free(locs);
	free(addrs);
	return err;
}

static int dx_prof_open(const char *path) {
	int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC | DX_NOCTTY, 0644);
	return fd;
}

static void dx_prof_atexit(void) { dx_prof_flush(); }

static void dx_prof_at_exit(void) {
	if (dx_cpu.at_exit) return;
	dx_cpu.at_exit = true;
	atexit(dx_prof_atexit);
}

/* Starts sampling into the file at path, which is created now so that
 * a path that cannot be written is an error before anything is
 * measured. */
static int dx_prof_cpu_start_c(const char *path) {
#if !defined(DX_UC)
	DX_UNUSED(path);
	return ENOTSUP;
#else
	pthread_mutex_lock(&dx_prof_mu);
	if (atomic_load(&dx_cpu.on)) {
		pthread_mutex_unlock(&dx_prof_mu);
		return EBUSY;
	}
	if (strlen(path) >= sizeof dx_cpu.path) {
		pthread_mutex_unlock(&dx_prof_mu);
		return ENAMETOOLONG;
	}
	int fd = dx_prof_open(path);
	if (fd < 0) {
		int e = errno;
		pthread_mutex_unlock(&dx_prof_mu);
		return e;
	}
	for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
		if (dx_prof_thread_reset(pt)) continue;
		close(fd);
		pthread_mutex_unlock(&dx_prof_mu);
		return ENOMEM;
	}
	strcpy(dx_cpu.path, path);
	dx_cpu.fd = fd;
	dx_cpu.hz = 100;
	const char *env = getenv("DEOX_CPUPROFILE_HZ");
	if (env != NULL) {
		int v = atoi(env);
		if (v >= 1 && v <= 10000) dx_cpu.hz = v;
	}
	atomic_store(&dx_cpu.stray, 0);
	dx_prof_install();
	dx_prof_at_exit();
	dx_cpu.started = dx_now_ns();
	/* DEOX_CPUPROFILE_TIMER=process asks for the one process-wide
	 * timer where per-thread timers exist, to compare the two. */
	env = getenv("DEOX_CPUPROFILE_TIMER");
	dx_cpu.itimer = env != NULL && strcmp(env, "process") == 0;
	atomic_store(&dx_cpu.on, 1);
	for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); !dx_cpu.itimer && pt != NULL; pt = pt->next) {
		if (dx_prof_timer_arm(pt)) continue;
		dx_cpu.itimer = true;
		break;
	}
	if (dx_cpu.itimer) {
		for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) dx_prof_timer_disarm(pt);
		dx_prof_itimer(dx_cpu.hz);
	}
	pthread_mutex_unlock(&dx_prof_mu);
	return 0;
#endif
}

/* Stops sampling and writes the profile. */
int dx_prof_cpu_stop(void) {
	pthread_mutex_lock(&dx_prof_mu);
	if (!atomic_load(&dx_cpu.on)) {
		pthread_mutex_unlock(&dx_prof_mu);
		return 0;
	}
	atomic_store(&dx_cpu.on, 0);
	if (dx_cpu.itimer) dx_prof_itimer(0);
	size_t nsamples = 2;
	for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
		dx_prof_timer_disarm(pt);
		/* A handler that began before the flag fell finishes its sample. */
		for (int i = 0; i < 20000 && atomic_load(&pt->busy); i++) {
			struct timespec ts = { 0, 100000 };
			nanosleep(&ts, NULL);
		}
		for (size_t at = 0; at < pt->used; at += 3 + pt->arena[at + 2]) nsamples++;
		nsamples++;
	}
	int64_t period = 1000000000LL / dx_cpu.hz;
	dx_prof_types ty = {
		.nv = 2,
		.type = { "samples", "cpu" },
		.unit = { "count", "nanoseconds" },
		.period_type = "cpu",
		.period_unit = "nanoseconds",
		.period = period,
		.time_ns = dx_unix_ns() - (dx_now_ns() - dx_cpu.started),
		.duration_ns = dx_now_ns() - dx_cpu.started,
	};
	static const uintptr_t lost_pc[1] = { DX_SYN_LOST }, other_pc[1] = { DX_SYN_OTHER };
	dx_prof_sample *samples = calloc(nsamples, sizeof *samples);
	int err = ENOMEM;
	if (samples != NULL) {
		size_t n = 0;
		uint64_t lost = 0;
		for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
			for (size_t at = 0; at < pt->used; at += 3 + pt->arena[at + 2]) {
				samples[n].pcs = pt->arena + at + 3;
				samples[n].n = (int)pt->arena[at + 2];
				samples[n].v[0] = (int64_t)pt->arena[at + 1];
				samples[n].v[1] = (int64_t)pt->arena[at + 1] * period;
				n++;
			}
			lost += pt->lost;
		}
		uint64_t stray = atomic_load(&dx_cpu.stray);
		if (lost > 0) samples[n++] = (dx_prof_sample){ lost_pc, 1, { (int64_t)lost, (int64_t)lost * period } };
		if (stray > 0) samples[n++] = (dx_prof_sample){ other_pc, 1, { (int64_t)stray, (int64_t)stray * period } };
		err = dx_prof_write(dx_cpu.fd, &ty, samples, n);
		free(samples);
	}
	if (close(dx_cpu.fd) != 0 && err == 0) err = errno;
	dx_cpu.fd = -1;
	pthread_mutex_unlock(&dx_prof_mu);
	return err;
}

int dx_prof_cpu_start(const char *path, size_t len) {
	char *c = malloc(len + 1);
	if (c == NULL) return ENOMEM;
	memcpy(c, path, len);
	c[len] = '\0';
	int e = memchr(path, 0, len) != NULL ? EINVAL : dx_prof_cpu_start_c(c);
	free(c);
	return e;
}

/* --- the heap profile --- */

#define DX_MEM_DEPTH 32

/* An allocation site: a stack, and what was sampled there. */
typedef struct dx_mem_site {
	uint64_t hash;
	int n;
	uintptr_t pcs[DX_MEM_DEPTH];
	int64_t allocs, alloc_bytes, frees, free_bytes;
} dx_mem_site;

/* A sampled block that has not been released. */
typedef struct dx_mem_live {
	void *p;
	dx_mem_site *site;
	size_t size;
} dx_mem_live;

int dx_memprof_on;

static struct {
	pthread_mutex_t mu;
	int64_t rate;
	dx_mem_site **sites;
	size_t nsites, csites;
	dx_mem_live *live;
	size_t nlive, clive;
	char path[4096];
} dx_mem = { .mu = PTHREAD_MUTEX_INITIALIZER };

/* How many sampled blocks hash to each slot: a release looks here
 * first, without the lock, and nearly always finds zero. */
#define DX_MEM_FILTER ((size_t)1 << 16)
static _Atomic uint32_t dx_mem_filter[DX_MEM_FILTER];

static __thread int64_t dx_mem_next;
static __thread uint64_t dx_mem_rng;

static inline size_t dx_mem_hash(const void *p) {
	uint64_t h = (uint64_t)(uintptr_t)p * 0x9e3779b97f4a7c15ull;
	return (size_t)(h >> 20);
}

/* The natural logarithm of x/2^53 for 1 <= x <= 2^53, and e^-x for
 * x >= 0, each within 2e-7, far finer than sampling is: written out so
 * that the runtime asks nothing of libm that a program linked without
 * it would miss. */
static double dx_mem_ln53(uint64_t x) {
	int k = 63 - __builtin_clzll(x);
	double m = (double)x / (double)((uint64_t)1 << k); /* in [1, 2) */
	double z = (m - 1) / (m + 1), z2 = z * z;
	double ln_m = 2 * z * (1 + z2 * (1.0 / 3 + z2 * (1.0 / 5 + z2 * (1.0 / 7 + z2 * (1.0 / 9 + z2 * (1.0 / 11))))));
	return ln_m + (double)(k - 53) * 0.6931471805599453;
}

static double dx_mem_exp_neg(double x) {
	if (x > 40) return 0;
	double y = x / 1024;
	double e = 1 - y * (1 - y / 2 * (1 - y / 3 * (1 - y / 4)));
	for (int i = 0; i < 10; i++) e *= e;
	return e;
}

/* The bytes until the next sample: exponentially distributed around the
 * rate, as Go's are, so that every byte allocated is as likely as any
 * other to be the sampled one whatever rhythm the program allocates in. */
static int64_t dx_mem_interval(void) {
	if (dx_mem.rate <= 1) return 0;
	uint64_t x = dx_mem_rng;
	x ^= x << 13;
	x ^= x >> 7;
	x ^= x << 17;
	dx_mem_rng = x;
	double v = -dx_mem_ln53((x >> 11) | 1) * (double)dx_mem.rate;
	if (v > (double)dx_mem.rate * 32) v = (double)dx_mem.rate * 32;
	return (int64_t)v + 1;
}

static void dx_mem_live_put(dx_mem_live *tab, size_t cap, dx_mem_live e) {
	size_t i = dx_mem_hash(e.p) & (cap - 1);
	while (tab[i].p != NULL) i = (i + 1) & (cap - 1);
	tab[i] = e;
}

/* With the lock held: forgets a live block and counts its release. */
static void dx_mem_release_locked(void *p) {
	if (dx_mem.clive == 0) return;
	size_t cap = dx_mem.clive, i = dx_mem_hash(p) & (cap - 1);
	while (dx_mem.live[i].p != NULL && dx_mem.live[i].p != p) i = (i + 1) & (cap - 1);
	if (dx_mem.live[i].p == NULL) return;
	dx_mem.live[i].site->frees++;
	dx_mem.live[i].site->free_bytes += (int64_t)dx_mem.live[i].size;
	/* Close the gap so that later entries of the run stay findable. */
	size_t j = i;
	for (;;) {
		j = (j + 1) & (cap - 1);
		if (dx_mem.live[j].p == NULL) break;
		size_t home = dx_mem_hash(dx_mem.live[j].p) & (cap - 1);
		if ((j > i && (home <= i || home > j)) || (j < i && home <= i && home > j)) {
			dx_mem.live[i] = dx_mem.live[j];
			i = j;
		}
	}
	dx_mem.live[i].p = NULL;
	dx_mem.nlive--;
	atomic_fetch_sub(&dx_mem_filter[dx_mem_hash(p) & (DX_MEM_FILTER - 1)], 1);
}

/* Called for every allocation while the profile is on: counts its bytes
 * down, and records the one that crosses the line. */
__attribute__((noinline)) void dx_memprof_alloc(void *p, size_t n) {
	if (p == NULL) return;
	if (dx_mem_rng == 0) {
		/* This thread's first allocation: its own sequence of intervals. */
		dx_mem_rng = ((uint64_t)(uintptr_t)&dx_mem_rng * 0x9e3779b97f4a7c15ull) ^ (uint64_t)dx_now_ns() | 1;
		dx_mem_next = dx_mem_interval();
	}
	int64_t left = dx_mem_next - (int64_t)n;
	if (left >= 0) {
		dx_mem_next = left;
		return;
	}
	dx_mem_next = dx_mem_interval();
	/* The stack, without this function and those it calls. */
	void *raw[DX_MEM_DEPTH + 2];
	int nraw = dx_bt_capture(raw, DX_MEM_DEPTH + 2);
#if defined(DX_BT_FP)
	int skip = 1;
#else
	int skip = 2;
#endif
	dx_mem_site key;
	key.n = 0;
	for (int i = skip; i < nraw && key.n < DX_MEM_DEPTH; i++) key.pcs[key.n++] = (uintptr_t)raw[i] - 1;
	if (key.n == 0) key.pcs[key.n++] = DX_SYN_RUNTIME;
	key.hash = dx_prof_hash(key.pcs, key.n);
	pthread_mutex_lock(&dx_mem.mu);
	if ((dx_mem.nsites + 1) * 2 > dx_mem.csites) {
		size_t cap = dx_mem.csites ? dx_mem.csites * 2 : 1024;
		dx_mem_site **sites = calloc(cap, sizeof *sites);
		if (sites == NULL) goto out;
		for (size_t i = 0; i < dx_mem.csites; i++) {
			if (dx_mem.sites[i] == NULL) continue;
			size_t h = (size_t)(dx_mem.sites[i]->hash >> 20) & (cap - 1);
			while (sites[h] != NULL) h = (h + 1) & (cap - 1);
			sites[h] = dx_mem.sites[i];
		}
		free(dx_mem.sites);
		dx_mem.sites = sites;
		dx_mem.csites = cap;
	}
	size_t h = (size_t)(key.hash >> 20) & (dx_mem.csites - 1);
	dx_mem_site *site = NULL;
	for (; dx_mem.sites[h] != NULL; h = (h + 1) & (dx_mem.csites - 1)) {
		dx_mem_site *s = dx_mem.sites[h];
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
		dx_mem.sites[h] = site;
		dx_mem.nsites++;
	}
	if ((dx_mem.nlive + 1) * 2 > dx_mem.clive) {
		size_t cap = dx_mem.clive ? dx_mem.clive * 2 : 1024;
		dx_mem_live *live = calloc(cap, sizeof *live);
		if (live == NULL) goto out;
		for (size_t i = 0; i < dx_mem.clive; i++)
			if (dx_mem.live[i].p != NULL) dx_mem_live_put(live, cap, dx_mem.live[i]);
		free(dx_mem.live);
		dx_mem.live = live;
		dx_mem.clive = cap;
	}
	/* The address of a block released behind the profile's back (by C
	 * code) and handed out again. */
	dx_mem_release_locked(p);
	site->allocs++;
	site->alloc_bytes += (int64_t)n;
	dx_mem_live_put(dx_mem.live, dx_mem.clive, (dx_mem_live){ p, site, n });
	dx_mem.nlive++;
	atomic_fetch_add(&dx_mem_filter[dx_mem_hash(p) & (DX_MEM_FILTER - 1)], 1);
out:
	pthread_mutex_unlock(&dx_mem.mu);
}

__attribute__((noinline)) void dx_memprof_free(void *p) {
	if (p == NULL || atomic_load_explicit(&dx_mem_filter[dx_mem_hash(p) & (DX_MEM_FILTER - 1)], memory_order_relaxed) == 0) return;
	pthread_mutex_lock(&dx_mem.mu);
	dx_mem_release_locked(p);
	pthread_mutex_unlock(&dx_mem.mu);
}

#ifdef DX_TEST_ALLOC_FAIL
#ifdef __linux__
#include <sys/prctl.h>
#endif
/* The count of allocations still allowed: -1 until the variable is read,
 * then the variable's number, or INT64_MAX without one. getenv
 * allocates nothing. */
static int64_t dx_test_alloc_left = -1;
/* With $DEOX_TEST_ALLOC_ONLY set, the allocation numbered
 * $DEOX_TEST_ALLOC_FAIL alone is refused and every later one made: what
 * a refusal leaves is then seen by code that can allocate, a report the
 * runtime makes after it among them (TestAllocFailure's spawn.dx, #2100). */
static bool dx_test_alloc_only;
bool dx_test_alloc_refused(void) {
	int64_t left = __atomic_load_n(&dx_test_alloc_left, __ATOMIC_RELAXED);
	if (left == -1) {
#ifdef __linux__
		/* Each refusal ends in a panic's abort: no core for each, which
		 * systemd-coredump would keep whatever RLIMIT_CORE says. */
		prctl(PR_SET_DUMPABLE, 0, 0, 0, 0);
#endif
		const char *v = getenv("DEOX_TEST_ALLOC_FAIL");
		int64_t n = v != NULL ? strtoll(v, NULL, 10) : INT64_MAX;
		const char *only = getenv("DEOX_TEST_ALLOC_ONLY");
		__atomic_store_n(&dx_test_alloc_only, only != NULL && only[0] != 0, __ATOMIC_RELEASE);
		__atomic_compare_exchange_n(&dx_test_alloc_left, &left, n < 0 ? INT64_MAX : n, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE);
	}
	for (;;) {
		left = __atomic_load_n(&dx_test_alloc_left, __ATOMIC_ACQUIRE);
		if (left <= 0) {
			if (!__atomic_load_n(&dx_test_alloc_only, __ATOMIC_ACQUIRE)) return true;
			/* This one refused, and the count past it: every later one made. */
			if (__atomic_compare_exchange_n(&dx_test_alloc_left, &left, INT64_MAX, false, __ATOMIC_RELAXED, __ATOMIC_RELAXED)) return true;
			continue;
		}
		if (left == INT64_MAX) return false;
		if (__atomic_compare_exchange_n(&dx_test_alloc_left, &left, left - 1, false, __ATOMIC_RELAXED, __ATOMIC_RELAXED)) return false;
	}
}
#endif

#ifdef DX_ASITES
/* The refusal by site (deox_core.h, DX_ASITES): the variable is read
 * once; 0 lists, 1 refuses the sites of dx_asite_func. A list is
 * "dx-asite site FUNC FILE:LINE 0" for each site the build has, then
 * "dx-asite hit FUNC FILE:LINE K" at a site's K-th call, K a power of
 * two; a refusal says "dx-asite refused" once. Nothing here allocates,
 * since every allocation comes here first. */
extern dx_asite __start_dx_asites[], __stop_dx_asites[];
static pthread_once_t dx_asite_once = PTHREAD_ONCE_INIT;
static int dx_asite_mode = -1;
static char dx_asite_func[128];
static int dx_asite_line, dx_asite_from = 1;
/* FUNC...@K-L refuses the K-th call to the L-th, and makes the later
 * ones: a refusal that lasts a while and then ends, a thread the system
 * refused for a time (#2325). 0 when no L was given. */
static int dx_asite_to;
/* FUNC...@K! refuses the K-th call alone: what a refusal left is then
 * met by code that can allocate, a collection in the panic's cleanup
 * among them (TestAllocSiteRows). */
static bool dx_asite_only;

static void dx_asite_say(const char *what, const dx_asite *s, int k) {
	const char *f = strrchr(s->file, '/');
	char b[320];
	int n = snprintf(b, sizeof b, "dx-asite %s %s %s:%d %d\n", what, s->func, f != NULL ? f + 1 : s->file, s->line, k);
	if (n > 0) (void)!write(2, b, n < (int)sizeof b ? (size_t)n : sizeof b - 1);
}

/* The table, word by word: a sanitizer may pad the section's entries,
 * so each is found by its mark, not by its size. */
__attribute__((no_sanitize("address"))) static void dx_asite_list(void) {
	for (uint64_t *w = (uint64_t *)(void *)__start_dx_asites; w < (uint64_t *)(void *)__stop_dx_asites; w++) {
		if (*w == DX_ASITE_MAGIC) dx_asite_say("site", (const dx_asite *)(void *)w, 0);
	}
}

static void dx_asite_init(void) {
	const char *v = getenv("DEOX_TEST_ALLOC_SITE");
	if (v == NULL || *v == 0) return;
#ifdef __linux__
	/* As dx_test_alloc_refused: no core for a refusal's abort. */
	prctl(PR_SET_DUMPABLE, 0, 0, 0, 0);
#endif
	if (strcmp(v, "list") == 0) {
		dx_asite_list();
		dx_asite_mode = 0;
		return;
	}
	size_t n = strcspn(v, ":@");
	if (n == 0 || n >= sizeof dx_asite_func) return;
	memcpy(dx_asite_func, v, n);
	v += n;
	if (*v == ':') dx_asite_line = (int)strtol(v + 1, (char **)&v, 10);
	if (*v == '@') dx_asite_from = (int)strtol(v + 1, (char **)&v, 10);
	if (*v == '-') dx_asite_to = (int)strtol(v + 1, (char **)&v, 10);
	if (*v == '!') dx_asite_only = true;
	if (dx_asite_from < 1) dx_asite_from = 1;
	dx_asite_mode = 1;
}

bool dx_asite_refused(dx_asite *s) {
	pthread_once(&dx_asite_once, dx_asite_init);
	if (dx_asite_mode < 0) return false;
	int hits = __atomic_add_fetch(&s->hits, 1, __ATOMIC_RELAXED);
	if (dx_asite_mode == 0) {
		/* Its 1st, 2nd, 4th... call: where a table that doubles grows. */
		if ((hits & (hits - 1)) == 0) dx_asite_say("hit", s, hits);
		return false;
	}
	if (hits < dx_asite_from || (dx_asite_only && hits != dx_asite_from) || (dx_asite_to != 0 && hits > dx_asite_to) || strcmp(s->func, dx_asite_func) != 0) return false;
	if (dx_asite_line != 0 && s->line != dx_asite_line) return false;
	/* Its 1st, 2nd, 4th... refusal, so that a run can tell how often a
	 * refused site was tried again (#2320) without a line for each. */
	int nth = hits - dx_asite_from + 1;
	if ((nth & (nth - 1)) == 0) dx_asite_say("refused", s, hits);
	return true;
}
#endif

void *dx_malloc_ext(size_t n) { return dx_malloc(n); }
/* The IR's allocation that cannot fail quietly (#1594): a closure's
 * environment. */
void *dx_xmalloc_ext(size_t n) { return dx_xmalloc(n); }
void dx_free_ext(void *p) { dx_free(p); }

/* Writes the heap profile: for every site, what was allocated there
 * since the program began and what of it is still in use, each scaled
 * from the sampled blocks to an estimate of them all (a block of s bytes
 * is sampled with probability 1 - exp(-s/rate)). */
static int dx_prof_heap_write_c(const char *path, bool at_exit) {
	if (!dx_memprof_on) return ENOTSUP;
	int fd = dx_prof_open(path);
	if (fd < 0) return errno;
	pthread_mutex_lock(&dx_mem.mu);
	dx_prof_sample *samples = calloc(dx_mem.nsites + 1, sizeof *samples);
	dx_mem_site *copy = calloc(dx_mem.nsites + 1, sizeof *copy);
	size_t n = 0;
	if (samples != NULL && copy != NULL) {
		for (size_t i = 0; i < dx_mem.csites; i++) {
			dx_mem_site *s = dx_mem.sites[i];
			if (s == NULL || s->allocs == 0) continue;
			copy[n] = *s;
			double scale = 1;
			if (dx_mem.rate > 1) {
				double avg = (double)s->alloc_bytes / (double)s->allocs;
				scale = 1 / (1 - dx_mem_exp_neg(avg / (double)dx_mem.rate));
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
	pthread_mutex_unlock(&dx_mem.mu);
	int err = ENOMEM;
	if (samples != NULL && copy != NULL) {
		dx_prof_types ty = {
			.nv = 4,
			.type = { "alloc_objects", "alloc_space", "inuse_objects", "inuse_space" },
			.unit = { "count", "bytes", "count", "bytes" },
			.period_type = "space",
			.period_unit = "bytes",
			.period = dx_mem.rate,
			/* When the program ends it has let go of nearly everything:
			 * what it allocated is the thing to look at. */
			.default_type = at_exit ? "alloc_space" : "inuse_space",
			.time_ns = dx_unix_ns(),
		};
		err = dx_prof_write(fd, &ty, samples, n);
	}
	free(samples);
	free(copy);
	if (close(fd) != 0 && err == 0) err = errno;
	return err;
}

int dx_prof_heap_write(const char *path, size_t len) {
	char *c = malloc(len + 1);
	if (c == NULL) return ENOMEM;
	memcpy(c, path, len);
	c[len] = '\0';
	int e = memchr(path, 0, len) != NULL ? EINVAL : dx_prof_heap_write_c(c, false);
	free(c);
	return e;
}

/* Writes what is being profiled: at exit, and before a panic aborts. */
static void dx_prof_flush(void) {
	static _Atomic int once;
	if (!atomic_load(&dx_cpu.on) && !dx_memprof_on) return;
	if (atomic_exchange(&once, 1)) return;
	if (atomic_load(&dx_cpu.on)) {
		int e = dx_prof_cpu_stop();
		if (e != 0) fprintf(stderr, "deox: cannot write the CPU profile %s: %s\n", dx_cpu.path, strerror(e));
	}
	if (dx_memprof_on && dx_mem.path[0] != '\0') {
		int e = dx_prof_heap_write_c(dx_mem.path, true);
		if (e != 0) fprintf(stderr, "deox: cannot write the heap profile %s: %s\n", dx_mem.path, strerror(e));
	}
	atomic_store(&once, 0);
}

/* --- the task dump --- */

/* The slabs task stacks are cut from, newest first; added to under
 * dx_sched.mu, read by the dump without a lock. */
typedef struct dx_prof_slabs {
	struct dx_prof_slabs *next;
	char *base;
} dx_prof_slabs;

static _Atomic(dx_prof_slabs *) dx_prof_slab_list;

static void dx_prof_slab(char *base) {
	dx_prof_slabs *s = malloc(sizeof *s);
	if (s == NULL) return;
	s->base = base;
	s->next = atomic_load(&dx_prof_slab_list);
	atomic_store(&dx_prof_slab_list, s);
}

#define DX_DUMP_DEPTH 48
#define DX_DUMP_MAX 10000

/* A task as the dump found it, copied while nothing was running. */
typedef struct dx_dump_task {
	dx_task *t;
	void (*fn)(void *);
	void *wait_on;
	int state, wait, worker, foreign, n;
	bool is_main, fresh, scanned;
	uintptr_t pcs[DX_DUMP_DEPTH];
} dx_dump_task;

#if !defined(DX_BT_FP) && defined(__x86_64__) && defined(__linux__)
/* Without frame pointers a stack is read for what looks like return
 * addresses: words that point into the program's code just after a call
 * instruction. Every live frame's is found; so may be one left behind in
 * a part of a frame its function has not written yet. */
extern char __executable_start[] __attribute__((weak));
extern char etext[] __attribute__((weak));
#define DX_DUMP_SCAN 1

static bool dx_dump_after_call(uintptr_t v) {
	uintptr_t lo = (uintptr_t)__executable_start, hi = (uintptr_t)etext;
	if (lo == 0 || hi <= lo || v < lo + 8 || v >= hi) return false;
	const uint8_t *p = (const uint8_t *)v;
	if (p[-5] == 0xe8) return true;                                  /* call rel32 */
	if (p[-2] == 0xff && (p[-1] & 0xf8) == 0xd0) return true;         /* call *%reg */
	if (p[-2] == 0xff && (p[-1] & 0xf8) == 0x10) return true;         /* call *(%reg) */
	if (p[-3] == 0xff && (p[-2] & 0xf8) == 0x50) return true;         /* call *disp8(%reg) */
	if (p[-6] == 0xff && ((p[-5] & 0xf8) == 0x90 || p[-5] == 0x15)) return true; /* call *disp32 */
	/* The same through a SIB byte, as a call of a fn value kept on the
	 * stack is (call *0x28(%rsp), ff 54 24 28): left out, the caller
	 * of such a call was missing from a release dump (#2187). A SIB
	 * with no base and a disp32 (mod 00, base 101) is not taken. */
	if (p[-3] == 0xff && p[-2] == 0x14) return true;                  /* call *(sib) */
	if (p[-4] == 0xff && p[-3] == 0x54) return true;                  /* call *disp8(sib) */
	if (p[-7] == 0xff && p[-6] == 0x94) return true;                  /* call *disp32(sib) */
	return false;
}

/* Reads the words of [align8(sp), hi), a task's stack from its stack
 * pointer to the task pointer at its top, which the callers check sp
 * against first (dx_dump_parked: lo <= sp <= hi - 8; dx_dump_one: lo
 * <= dump_sp < hi): every frame's, redzones and all (DX_STACK_WALK). */
static DX_STACK_WALK int dx_dump_scan(uintptr_t sp, uintptr_t hi, uintptr_t *pcs, int n, int max) {
	sp = (sp + 7) & ~(uintptr_t)7;
	/* The scan reads words no frame has written yet, on purpose, and
	 * what it finds decides what is printed: under memcheck that is a
	 * use of uninitialised memory at every step after. It is told not
	 * to report here, and that the result is what it is. */
	if (dx_valgrind) (void)DX_VALGRIND_REQUEST(0, DX_VG_CHANGE_ERR_DISABLEMENT, 1, 0);
	for (uintptr_t p = sp; p + sizeof(uintptr_t) <= hi && n < max; p += sizeof(uintptr_t)) {
		uintptr_t v = *(const uintptr_t *)p;
		if (dx_dump_after_call(v)) pcs[n++] = v - 1;
	}
	if (dx_valgrind) {
		volatile int found = n;
		(void)DX_VALGRIND_REQUEST(0, DX_VG_MAKE_MEM_DEFINED, pcs, (size_t)max * sizeof *pcs);
		(void)DX_VALGRIND_REQUEST(0, DX_VG_MAKE_MEM_DEFINED, &found, sizeof found);
		n = found;
		(void)DX_VALGRIND_REQUEST(0, DX_VG_CHANGE_ERR_DISABLEMENT, -1, 0);
	}
	return n;
}
#endif

/* The stack of a task that is not running, from the context it saved
 * when it parked or yielded. Its stack does not change while the
 * workers are stopped, and only the stack is read. */
static void dx_dump_parked(dx_task *t, dx_dump_task *d) {
	uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(dx_task *);
	uintptr_t sp = DX_CTX_SP(&t->ctx), fp, ret;
	if (sp < lo || sp > hi - sizeof(uintptr_t)) return;
#if defined(__aarch64__)
	ret = (uintptr_t)t->ctx.x30;
	fp = (uintptr_t)t->ctx.x29;
#elif defined(__riscv)
	ret = (uintptr_t)t->ctx.ra;
	fp = (uintptr_t)t->ctx.s0_s11[0];
#elif defined(__arm__)
	ret = (uintptr_t)t->ctx.lr;
	fp = (uintptr_t)t->ctx.r4_r11[3]; /* r7 */
#elif defined(__i386__)
	ret = *(const uintptr_t *)sp;
	fp = (uintptr_t)t->ctx.ebp;
	sp += sizeof(uintptr_t);
#else
	ret = *(const uintptr_t *)sp;
	fp = (uintptr_t)t->ctx.rbp;
	sp += sizeof(uintptr_t);
#endif
	if (ret == (uintptr_t)dx_task_entry) {
		d->fresh = true;
		return;
	}
	if (ret >= 4096) d->pcs[d->n++] = ret - 1;
#if defined(DX_BT_FP)
	d->n = dx_prof_chain(fp, sp, hi, d->pcs, d->n, DX_DUMP_DEPTH);
#elif defined(DX_DUMP_SCAN)
	DX_UNUSED(fp);
	d->n = dx_dump_scan(sp, hi, d->pcs, d->n, DX_DUMP_DEPTH);
	d->scanned = true;
#else
	DX_UNUSED(fp);
#endif
}

static void dx_dump_one(dx_task *t, dx_dump_task *d, bool walk) {
	memset(d, 0, offsetof(dx_dump_task, pcs));
	d->t = t;
	d->fn = t->fn;
	d->state = t->state;
	d->wait = t->wait;
	d->wait_on = t->wait_on;
	d->foreign = t->foreign;
	d->is_main = t->is_main;
	d->worker = -1;
	for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
		if (pt->kind != DX_THR_WORKER || pt->w->current != t) continue;
		d->worker = pt->w->id;
		d->state = DX_RUNNING;
		if (atomic_load(&pt->dump_ack) != atomic_load(&dx_dump.req)) return; /* not stopped: not looked at */
		for (int i = 0; i < pt->dump_n && d->n < DX_DUMP_DEPTH; i++) d->pcs[d->n++] = pt->dump_pcs[i];
#if defined(DX_DUMP_SCAN)
		uintptr_t lo = (uintptr_t)t->stack, hi = lo + t->stack_size - sizeof(dx_task *);
		if (!t->swapping && pt->dump_sp >= lo && pt->dump_sp < hi) {
			d->n = dx_dump_scan(pt->dump_sp, hi, d->pcs, d->n > 0 ? 1 : 0, DX_DUMP_DEPTH);
			d->scanned = true;
		}
#endif
		return;
	}
	if (walk && t->state != DX_FINISHED) dx_dump_parked(t, d);
}

static bool dx_dump_active(void) { return atomic_load(&dx_dump.hold) != 0; }

static void dx_dump_puts(dx_pb *b, const char *s) { dx_pb_bytes(b, s, strlen(s)); }

/* Takes the dump: stops the workers, copies every task's state and
 * stack, lets them go, then resolves the addresses and prints. Runs on
 * the poller thread. While the workers are stopped (each inside its
 * signal handler, wherever it was) nothing here takes a lock or
 * allocates from the C library: one of them may be holding either. */
static void dx_dump_run(void) {
	/* The process is ending: its workers are leaving, to be joined,
	 * and a thread that is gone is not to be signalled. */
	if (dx_stopping()) return;
	pthread_mutex_lock(&dx_prof_mu);
	dx_prof_install();
	pthread_mutex_unlock(&dx_prof_mu);
	int req = atomic_load(&dx_dump.req) + 1;
	atomic_store(&dx_dump.hold, req);
	atomic_store(&dx_dump.req, req);
	int nworkers = 0, stopped = 0;
#ifndef DX_SIM
	/* Under simulation the dump is taken by the one worker between two
	 * tasks (dx_sim_schedule): there is nobody to stop. */
	for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
		if (pt->kind != DX_THR_WORKER) continue;
		nworkers++;
		pthread_kill(pt->th, SIGPROF);
	}
#endif
	for (int spin = 0; spin < 20000; spin++) {
		stopped = 0;
		for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next)
			if (pt->kind == DX_THR_WORKER && atomic_load(&pt->dump_ack) == req) stopped++;
		if (stopped >= nworkers) break;
		struct timespec ts = { 0, 100000 };
		nanosleep(&ts, NULL);
	}
	/* A worker that did not answer (C code that blocks the signal) is
	 * still running tasks, so no stack but those of the stopped workers'
	 * own tasks can be read. */
	bool all = stopped >= nworkers;
	dx_size size = dx_sched.stack_size;
	size_t count = dx_main_task_ptr != NULL ? 1 : 0;
	if (all) {
		for (dx_prof_slabs *s = atomic_load(&dx_prof_slab_list); s != NULL; s = s->next)
			for (int i = 0; i < DX_STACK_SLAB; i++)
				if (*DX_STACK_OWNER(s->base + (dx_size)i * size, size) != NULL) count++;
	} else {
		count += (size_t)nworkers;
	}
	size_t kept = count < DX_DUMP_MAX ? count : DX_DUMP_MAX, n = 0;
	dx_dump_task *tasks = dx_prof_map((kept + 1) * sizeof *tasks);
	if (tasks != NULL) {
		if (dx_main_task_ptr != NULL && dx_main_task_ptr->state != DX_FINISHED) dx_dump_one(dx_main_task_ptr, &tasks[n++], all);
		if (all) {
			for (dx_prof_slabs *s = atomic_load(&dx_prof_slab_list); s != NULL; s = s->next) {
				for (int i = 0; i < DX_STACK_SLAB && n < kept; i++) {
					dx_task *t = *DX_STACK_OWNER(s->base + (dx_size)i * size, size);
					if (t != NULL && t != dx_main_task_ptr) dx_dump_one(t, &tasks[n++], true);
				}
			}
		} else {
			for (dx_prof_thread *pt = atomic_load(&dx_prof_threads); pt != NULL; pt = pt->next) {
				if (pt->kind != DX_THR_WORKER || atomic_load(&pt->dump_ack) != req || n >= kept) continue;
				dx_task *t = pt->w->current;
				if (t != NULL && t != dx_main_task_ptr) dx_dump_one(t, &tasks[n++], false);
			}
		}
	}
	atomic_store(&dx_dump.hold, 0);

	/* The world runs again: resolve and print. */
	dx_pb out = { 0 };
	char line[1024];
	if (tasks == NULL) {
		dx_dump_puts(&out, "task dump: out of memory\n");
	} else {
		size_t total = 0;
		for (size_t i = 0; i < n; i++) total += (size_t)tasks[i].n;
		uintptr_t *addrs = malloc((total + 1) * sizeof *addrs);
		dx_prof_loc *locs = NULL;
		dx_prof_strs strs = { 0 };
		size_t nu = 0;
		if (addrs != NULL) {
			size_t na = 0;
			for (size_t i = 0; i < n; i++)
				for (int j = 0; j < tasks[i].n; j++) addrs[na++] = tasks[i].pcs[j];
			qsort(addrs, na, sizeof *addrs, dx_prof_cmp_addr);
			for (size_t i = 0; i < na; i++)
				if (nu == 0 || addrs[nu - 1] != addrs[i]) addrs[nu++] = addrs[i];
			locs = calloc(nu + 1, sizeof *locs);
			bool has_lines;
			dx_prof_str(&strs, "");
			if (locs != NULL) dx_prof_symbolize(addrs, nu, locs, &strs, &has_lines);
		}
		nworkers = dx_sched.nworkers;
		snprintf(line, sizeof line, "task dump: %zu task%s, %d worker%s%s\n", count, count == 1 ? "" : "s", nworkers, nworkers == 1 ? "" : "s",
			all ? "" : " (a worker did not stop: only running tasks are shown)");
		dx_dump_puts(&out, line);
		bool scanned = false;
		for (size_t i = 0; i < n; i++) {
			dx_dump_task *d = &tasks[i];
			char what[160];
			unsigned long on = (unsigned long)(uintptr_t)d->wait_on;
			if (d->state == DX_RUNNING) {
				if (d->foreign > 0) snprintf(what, sizeof what, "in a foreign call on worker %d", d->worker);
				else snprintf(what, sizeof what, "running on worker %d", d->worker);
			} else if (d->state == DX_RUNNABLE) {
				snprintf(what, sizeof what, d->fresh ? "runnable, not started" : "runnable");
			} else if (d->state == DX_PARKED) {
				switch (d->wait) {
				case DX_WAIT_CHAN_SEND: snprintf(what, sizeof what, "chan send on %p", d->wait_on); break;
				case DX_WAIT_CHAN_RECV: snprintf(what, sizeof what, "chan receive on %p", d->wait_on); break;
				case DX_WAIT_SELECT: snprintf(what, sizeof what, "select on %lu channel operation%s", on, on == 1 ? "" : "s"); break;
				case DX_WAIT_FOREVER: snprintf(what, sizeof what, "select with no cases"); break;
				case DX_WAIT_SLEEP: snprintf(what, sizeof what, "sleep"); break;
				case DX_WAIT_FD: snprintf(what, sizeof what, "descriptor %lu, to %s", on >> 2, (on & DX_WAIT_WRITE) ? "write" : "read"); break;
				case DX_WAIT_WG: snprintf(what, sizeof what, "WaitGroup wait on %p", d->wait_on); break;
				case DX_WAIT_MUTEX: snprintf(what, sizeof what, "mutex lock on %p", d->wait_on); break;
				case DX_WAIT_MAIN_THREAD: snprintf(what, sizeof what, "waiting for the main thread"); break;
				default: snprintf(what, sizeof what, "parked"); break;
				}
			} else {
				snprintf(what, sizeof what, "finished");
			}
			snprintf(line, sizeof line, "\ntask %zu%s [%s]:\n", i + 1, d->is_main ? " (main)" : "", what);
			dx_dump_puts(&out, line);
			int shown = 0;
			const dx_prof_loc *prev = NULL;
			for (int j = 0; j < d->n && locs != NULL; j++) {
				const uintptr_t *at = bsearch(&d->pcs[j], addrs, nu, sizeof *addrs, dx_prof_cmp_addr);
				const dx_prof_loc *l = &locs[at - addrs];
				if (!l->program) continue;
				/* Under the LLVM backend a closure's call is two frames,
				 * its body's and, right above it, its C entry's, of the
				 * same number: one line says it. A closure that calls
				 * itself again is a body above that entry, and shown
				 * (#2191). */
				bool folded = l->entry && prev != NULL && !prev->entry && strcmp(strs.v[l->name], strs.v[prev->name]) == 0;
				prev = l;
				if (folded) continue;
				const char *file = strs.v[l->file];
				size_t flen = strlen(file);
				if (l->line > 0 && flen > 3 && strcmp(file + flen - 3, ".dx") == 0) snprintf(line, sizeof line, "  at %s (%s:%d)\n", strs.v[l->name], file, l->line);
				else snprintf(line, sizeof line, "  at %s\n", strs.v[l->name]);
				dx_dump_puts(&out, line);
				shown++;
			}
			if (shown > 0 && d->scanned) scanned = true;
			if (shown == 0 && d->fresh) dx_dump_puts(&out, "  (not started)\n");
		}
		if (count > n) {
			snprintf(line, sizeof line, "\n... and %zu more tasks\n", count - n);
			dx_dump_puts(&out, line);
		}
		if (scanned) dx_dump_puts(&out, "\n(built without frame pointers: the frames were found by scanning each stack, and a function that already returned may be among them; build with -profile or -g for exact stacks)\n");
		dx_prof_strs_free(&strs);
		free(locs);
		free(addrs);
		munmap(tasks, (kept + 1) * sizeof *tasks);
	}
	if (out.p != NULL) {
		pthread_mutex_lock(&dx_print_mu);
		dx_write_raw(2, (const char *)out.p, out.len);
		pthread_mutex_unlock(&dx_print_mu);
	}
	free(out.p);
	atomic_store(&dx_dump.done, req);
}

/* The poller woke for the dump's pipe. */
static void dx_prof_poll_event(void) {
	char buf[64];
	while (read(dx_dump.pipe[0], buf, sizeof buf) > 0) {
	}
	dx_dump_run();
}

static void dx_dump_signal(int signo) {
	DX_UNUSED(signo);
	int saved = errno;
	if (dx_dump.pipe[1] >= 0 && write(dx_dump.pipe[1], "q", 1) < 0) {
		/* A full pipe already holds a request. */
	}
	errno = saved;
}

/* runtime.dump_tasks: asks for a dump and waits until it is printed.
 * Under simulation the scheduler takes it, at the yield. */
void dx_dump_tasks(void) {
#ifdef DX_SIM
	DX_SIM_OFF("dump the tasks");
	dx_sim.dump = true;
	dx_yield();
	return;
#endif
	if (dx_dump.pipe[1] < 0) return;
	int before = atomic_load(&dx_dump.done);
	if (write(dx_dump.pipe[1], "q", 1) < 0) return;
	for (int i = 0; i < 100000 && atomic_load(&dx_dump.done) == before; i++) {
		struct timespec ts = { 0, 200000 };
		nanosleep(&ts, NULL);
	}
}

/* Called once the scheduler exists and before the first task runs:
 * reads the environment, and makes the dump's signal wake the poller. */
static void dx_prof_init(void) {
	const char *env = getenv("DEOX_TASKDUMP");
	int signo = SIGQUIT;
#if defined(DX_LIB)
	/* A library's signals are its host's: SIGQUIT is Android's thread
	 * dump, a JVM's and a Go host's. Its dump is armed only when
	 * DEOX_TASKDUMP asks for it (#2375). */
	if (env == NULL) signo = 0;
#endif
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
	if (pipe(dx_dump.pipe) == 0) {
		dx_set_nonblock(dx_dump.pipe[0]);
		dx_set_nonblock(dx_dump.pipe[1]);
		bool armed = dx_os_poll_watch(dx_dump.pipe[0], DX_POLL_DUMP);
		if (!armed) {
			close(dx_dump.pipe[0]);
			close(dx_dump.pipe[1]);
			dx_dump.pipe[0] = dx_dump.pipe[1] = -1;
		}
	} else {
		dx_dump.pipe[0] = dx_dump.pipe[1] = -1;
	}
	if (signo != 0 && dx_dump.pipe[1] >= 0) {
		struct sigaction sa;
		memset(&sa, 0, sizeof sa);
		sa.sa_handler = dx_dump_signal;
		sa.sa_flags = SA_RESTART;
		sigemptyset(&sa.sa_mask);
		if (sigaction(signo, &sa, NULL) == 0) dx_dump.signo = signo;
	}
	env = getenv("DEOX_MEMPROFILE");
	if (env != NULL && env[0] != '\0' && strlen(env) < sizeof dx_mem.path) {
		strcpy(dx_mem.path, env);
		dx_mem.rate = 512 * 1024;
		const char *rate = getenv("DEOX_MEMPROFILE_RATE");
		if (rate != NULL && atoll(rate) > 0) dx_mem.rate = atoll(rate);
		dx_prof_at_exit();
		dx_memprof_on = 1;
	}
	env = getenv("DEOX_CPUPROFILE");
	if (env != NULL && env[0] != '\0') {
		int e = dx_prof_cpu_start_c(env);
		if (e != 0) fprintf(stderr, "deox: cannot take the CPU profile %s: %s\n", env, strerror(e));
	}
}
#endif /* DX_OS_NO_PROFILER */

/* ---- debugger support (internal/debugger) -------------------------------
 * What the gdb and lldb scripts cannot read from debug information,
 * because it is a macro or an enumerator of an anonymous enum: the
 * version of this table, the number of stacks in a slab, the states of a
 * task, the things a parked task waits on, in the order the scripts name
 * them, and the kind of a worker thread. Nothing in the runtime reads it.
 * A change to the structures the scripts walk (dx_task, dx_worker,
 * dx_ctx, the stack slabs and their owner word, dx_prof_thread) or to
 * this table bumps the version here and in deox_core.py. Version 2:
 * a worker's queues are a dx_proc, a dx_worker is a thread, and the
 * threads are found through dx_prof_threads alone. */
__attribute__((used)) const int dx_debug_layout[16] = {
	2,
	DX_STACK_SLAB,
	DX_RUNNABLE, DX_RUNNING, DX_PARKED, DX_FINISHED,
	DX_WAIT_NONE, DX_WAIT_CHAN_SEND, DX_WAIT_CHAN_RECV, DX_WAIT_SELECT, DX_WAIT_FOREVER,
	DX_WAIT_SLEEP, DX_WAIT_FD, DX_WAIT_WG, DX_WAIT_MUTEX,
	DX_THR_WORKER,
};
/* ---- end of debugger support ------------------------------------------ */
