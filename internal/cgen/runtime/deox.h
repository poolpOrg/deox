/* deox runtime, version 0.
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

/* The sanitizer of `deox test -effects` (docs/effects.md, step 5), in
 * a build with -DDX_EFFECTS: the entry of a function declared with
 * effects pushes them with its name on the task's stack of effects, and
 * what the runtime does that breaks one of the effects there aborts,
 * naming the innermost function that declared it. The bits are the
 * checker's: 1 @noblock, 2 @noalloc, 4 @nopanic, 8 @realtime. A loop
 * under @bound(n) counts its rounds and calls dx_fx_bound past n; the
 * entry of a function under @bound(n) calls dx_fx_depth, which counts
 * its frames on the stack of effects. */
#ifdef DX_EFFECTS
void dx_fx_enter(unsigned mask, const char *name);
void dx_fx_leave(void);
void dx_fx_check(unsigned eff, const char *what);
void dx_fx_panicking(void);
void dx_fx_bound(const char *loop, unsigned long long n);
void dx_fx_depth(const char *name, unsigned long long n);
#define DX_FX_ENTER(mask, name) dx_fx_enter((mask), (name))
#define DX_FX_LEAVE() dx_fx_leave()
#define DX_FX_CHECK(eff, what) dx_fx_check((eff), (what))
#define DX_FX_PANICKING() dx_fx_panicking()
#else
#define DX_FX_PANICKING() ((void)0)
#define DX_FX_ENTER(mask, name) ((void)0)
#define DX_FX_LEAVE() ((void)0)
#define DX_FX_CHECK(eff, what) ((void)0)
#endif

/* A test build's refusal (#1594): built with -DDX_TEST_ALLOC_FAIL, the
 * allocation numbered $DEOX_TEST_ALLOC_FAIL from the start, counting
 * from 0, and every one after it, fail as the C library's would. No
 * build the driver makes defines the macro (TestAllocChecked), so a
 * program as shipped neither has the counter nor reads the variable. */
#ifdef DX_TEST_ALLOC_FAIL
bool dx_test_alloc_refused(void);
#define DX_TEST_REFUSE(ret) do { if (dx_test_alloc_refused()) return (ret); } while (0)
#else
#define DX_TEST_REFUSE(ret) ((void)0)
#endif

static inline void *dx_malloc(size_t n) {
	DX_FX_CHECK(2, "allocates");
	DX_TEST_REFUSE(NULL);
	void *p = malloc(n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, n);
	return p;
}
static inline void *dx_calloc(size_t count, size_t n) {
	DX_FX_CHECK(2, "allocates");
	DX_TEST_REFUSE(NULL);
	void *p = calloc(count, n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, count * n);
	return p;
}
static inline void *dx_realloc(void *old, size_t n) {
	DX_FX_CHECK(2, "allocates");
	DX_TEST_REFUSE(NULL);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_free(old);
	void *p = realloc(old, n);
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_alloc(p, n);
	return p;
}
static inline void dx_free(void *p) {
	if (p != NULL) DX_FX_CHECK(2, "frees");
	if (__builtin_expect(dx_memprof_on, 0)) dx_memprof_free(p);
	free(p);
}
#define DX_ALLOC_DEFINED 1
/* Boxes come from a cache of each thread (deox.c, dx_box_new). */
#define DX_BOX_CACHE 1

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

/* The head of the stack of pads (deox_core.h) is the thread's,
 * dx_pads: the running task's, which the scheduler loads where it
 * switches to a task and saves where the task switches back, both on
 * the worker's thread. A task that parks may resume on another thread,
 * so the code made must never reach the head through a thread pointer
 * read before a park (deox.c, dx_worker_now). Inline, each push and
 * pop reads the thread pointer afresh in a volatile asm and adds the
 * head's offset, initial-exec, then loads and stores through that
 * address at once. The asm clobbers memory: GCC's manual lets even a
 * volatile asm move relative to other code, a call included, and an
 * asm with no inputs and no clobber has nothing else to hold it. With
 * the clobber it stays after every call written before it, and its
 * address is used at once and never kept (TestPadMigration, whose
 * hazard is that address kept across the park).
 *
 * Only where that is sound and written: Linux on x86-64 and aarch64,
 * in an executable (no -fPIC without -fPIE: a shared library, which a
 * host may dlopen, has no initial-exec room to count on). Elsewhere,
 * macOS whose TLS is Mach-O's, Android (whose NDK may emulate TLS, with
 * no initial-exec symbol to reach), Windows, the other architectures, x32
 * and aarch64's ILP32 (whose pointers are 32 bits), and a c-shared or
 * c-archive build compiled -fPIC, push and pop stay calls
 * of dx_pad_push and dx_pad_pop, as the IR's do there too (llvm3.go,
 * padSlotAsm). DX_PADS_CALLS asks for the calls on any target; given
 * in $DEOX_CFLAGS, it has the driver build the IR's with the calls as
 * well (checker.Info.PadsCalls), so that both backends take one form. */
#if defined(__linux__) && !defined(__ANDROID__) && (defined(__x86_64__) || defined(__aarch64__)) && !defined(__ILP32__) && (!defined(__PIC__) || defined(__PIE__)) && !defined(DX_PADS_CALLS)
#define DX_PADS_INLINE 1
#if defined(__x86_64__)
/* %fs:0 is the thread pointer (the x86-64 TLS ABI); in both dialects,
 * as a unit with Intel-syntax asm is built -masm=intel. */
#define DX_PADS_SLOT() ({ struct dx_pad **dx_slot_; __asm__ __volatile__( \
	"{movq dx_pads@gottpoff(%%rip), %0\n\taddq %%fs:0, %0|mov %0, QWORD PTR [rip + dx_pads@gottpoff]\n\tadd %0, QWORD PTR fs:0}" \
	: "=r"(dx_slot_) : : "memory"); dx_slot_; })
#else
#define DX_PADS_SLOT() ({ struct dx_pad **dx_slot_; uintptr_t dx_off_; __asm__ __volatile__( \
	"mrs %0, tpidr_el0\n\tadrp %1, :gottprel:dx_pads\n\tldr %1, [%1, #:gottprel_lo12:dx_pads]\n\tadd %0, %0, %1" \
	: "=&r"(dx_slot_), "=&r"(dx_off_) : : "memory"); dx_slot_; })
#endif
#ifdef DX_PADS_HAZARD
/* For TestPadMigration alone: the slot read once at the push and kept
 * to the pop, as a thread pointer the compiler hoisted across a park
 * would be. The test must fail with it. */
#define DX_PAD_PUSH(p) struct dx_pad **dx_pads_slot_ = DX_PADS_SLOT(); (p)->prev = *dx_pads_slot_; *dx_pads_slot_ = (p)
#define DX_PAD_POP() do { *dx_pads_slot_ = (*dx_pads_slot_)->prev; } while (0)
#else
#define DX_PAD_PUSH(p) do { struct dx_pad *dx_pp_ = (p); struct dx_pad **dx_ps_ = DX_PADS_SLOT(); dx_pp_->prev = *dx_ps_; *dx_ps_ = dx_pp_; } while (0)
#define DX_PAD_POP() do { struct dx_pad **dx_ps_ = DX_PADS_SLOT(); *dx_ps_ = (*dx_ps_)->prev; } while (0)
#endif
#endif

#include "deox_core.h"

#ifdef DX_PADS_INLINE
extern __thread dx_pad *dx_pads __attribute__((tls_model("initial-exec")));
#else
extern __thread dx_pad *dx_pads;
#endif

/* The stack scrub's mark (deox_core.h): the thread's. */
extern __thread uintptr_t dx_scrub_low;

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

/* @inline (SYNTAX §16): always_inline where the C compiler optimises.
 * Without optimisation it is the hint alone, which gcc and clang do not
 * take at -O0: inlined there, every call's locals would get slots of
 * their own in the caller's frame, none shared, and a function inlining
 * a dozen field multiplications took 64 KiB of stack. */
#if defined(__OPTIMIZE__)
#define DX_INLINE inline __attribute__((always_inline))
#else
#define DX_INLINE inline
#endif

/* A function that may park (one not known never to, #2182) keeps its
 * frame under every call it makes: a call it ends with is not turned
 * into a jump, which left no frame of it on a parked task's stack, so
 * that a task dump or a profile did not name it. The empty asm after
 * the call is what the compiler cannot move above it, and it emits no
 * instruction. WebAssembly has no tail calls unless asked (-mtail-call), so there
 * it is nothing. */
#if defined(__wasm__)
#define DX_NO_SIBCALL() ((void)0)
#define DX_NOTAIL(...) (__VA_ARGS__)
#else
#define DX_NO_SIBCALL() __asm__ volatile("")
#define DX_NOTAIL(...) ({ __typeof__(__VA_ARGS__) dx_nt_ = (__VA_ARGS__); DX_NO_SIBCALL(); dx_nt_; })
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
	/* In either dialect: a unit with inline assembly is compiled with
	 * -masm=intel (cgen.AsmFlags). */
	__asm__ volatile("{leaq -128(%%rsp), %%rsp|lea rsp, [rsp - 128]}\n\tcall dx_stack_strip\n\t{leaq 128(%%rsp), %%rsp|lea rsp, [rsp + 128]}" : "=a"(over) : : "cc");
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
void dx_main_thread(void (*fn)(void *), void *arg);
bool dx_is_main_thread(void);

/* Foreign calls run on the worker thread's own stack, not the task's
 * (SPEC §6.1): fn(arg) runs there and returns here. A callback from C
 * into generated code goes through dx_callback_call, which switches back
 * to the task's stack for the duration; a callback cannot park. */
/* arg begins with the C function's pointer, which the simulator names
 * the call by (docs/simulation.md, step 6). */
void dx_foreign_call(void (*fn)(void *), void *arg);
void dx_callback_call(void (*fn)(void *), void *arg);
/* The same for an exported function that nothing it reaches parks
 * (@noblock, inferred): in a library a call from a thread of the
 * host's runs on that thread instead of becoming a task. */
void dx_callback_noblock(void (*fn)(void *), void *arg);
/* A unit that gives C a way into generated code (an exported function's
 * C face, a deox function passed as an extern "c" fn) says so before
 * main, from a constructor: from then on a C thread may call in at any
 * time, and the runtime never reports a deadlock (dx_dl_check). */
void dx_note_c_faces(void);
/* Under AddressSanitizer a local whose address is taken may live in a
 * fake frame on the heap (its use-after-return check), so the address of
 * one says nothing of the stack: the frame's own address does. */
#if defined(__SANITIZE_THREAD__)
#define DX_TSAN 1
#elif defined(__has_feature)
#if __has_feature(thread_sanitizer)
#define DX_TSAN 1
#endif
#endif
#if defined(__SANITIZE_ADDRESS__)
#define DX_ASAN 1
#elif defined(__has_feature)
#if __has_feature(address_sanitizer)
#define DX_ASAN 1
#endif
#endif
/* The check measures the stack pointer once the frame is made (#2358),
 * masked to its place in its stack: a task's stacks sit aligned to their
 * size, 32 to a slab with no guard page between them. Measuring a frame's
 * top, or a local the compiler placed where it liked, passed a frame
 * larger than the margin, which then wrote below the stack. The masked
 * stack pointer is the frame's own place only because no frame is larger
 * than half the margin: the driver splits a function whose frame is, and
 * its wrapper checks the body's frame before it exists, against the base
 * of the stack it runs on (DX_FRAME_NEED); a frame near a whole stack's
 * size took the stack pointer into the neighbouring stack, above that
 * stack's margin, where the mask alone read room. dx_stack_strip says
 * what a low reading is, as before: a stride boundary inside the main
 * task's larger stack, or the end. The local's address is an input of
 * the read, so the frame exists before it, wherever the compiler puts the
 * prologue; units with inline assembly are compiled -masm=intel, hence
 * both dialects on x86. */
#if defined(__TINYC__)
/* tcc: no dialect alternatives in its inline assembly, and no prologue
 * it moves, so the local's address is in the frame. A build leaves tcc
 * out while its frames cannot be measured (framesplit.TCCMeasured,
 * #2358); this keeps the runtime compilable by it. */
#define DX_READ_SP(v, p) ((v) = (uintptr_t)(p))
#elif defined(__x86_64__)
#define DX_READ_SP(v, p) __asm__ volatile("{mov %%rsp, %0|mov %0, rsp}" : "=r"(v) : "r"(p))
#elif defined(__i386__)
#define DX_READ_SP(v, p) __asm__ volatile("{mov %%esp, %0|mov %0, esp}" : "=r"(v) : "r"(p))
#elif defined(__aarch64__) || defined(__arm__)
#define DX_READ_SP(v, p) __asm__ volatile("mov %0, sp" : "=r"(v) : "r"(p))
#elif defined(__riscv)
#define DX_READ_SP(v, p) __asm__ volatile("mv %0, sp" : "=r"(v) : "r"(p))
#else
#define DX_READ_SP(v, p) ((v) = (uintptr_t)(p))
#endif
#define DX_STACK_CHECK() do { char probe_; uintptr_t sp_; DX_READ_SP(sp_, &probe_); if (__builtin_expect((sp_ & dx_stack_mask) < DX_STACK_MARGIN, 0) && DX_STACK_STRIP()) dx_stack_overflow(); } while (0)
/* A function whose frame is larger than half the margin is split by the
 * driver (internal/framesplit): its name, as a wrapper, checks with
 * DX_FRAME_NEED that the body's frame, n bytes as the compiler measured
 * it, fits below the stack pointer before the body exists, then calls
 * the body, which is DX_FRAME_BODY: never inlined, so that its frame is
 * never merged into a caller's unmeasured. What the compiler writes as it
 * makes the body's frame (a spill, a stack-clash probe) then lands in the
 * task's own stack. dx_stack_need_strip says, as dx_stack_strip does for
 * the stack pointer, whether low is past the stack's end or only past a
 * stride boundary of a larger stack (#2358). */
int dx_stack_need_strip(uintptr_t low);
#define DX_FRAME_NEED(n) do { char probe_; uintptr_t sp_; DX_READ_SP(sp_, &probe_); uintptr_t low_ = sp_ - (uintptr_t)(n); if (__builtin_expect((intptr_t)(low_ - ((uintptr_t)__builtin_frame_address(0) & ~dx_stack_mask)) < (intptr_t)DX_STACK_MARGIN, 0) && dx_stack_need_strip(low_)) dx_stack_overflow(); } while (0)
#if defined(__clang__)
#define DX_FRAME_BODY __attribute__((noinline))
#else
#define DX_FRAME_BODY __attribute__((noinline, noclone))
#endif
/* A split function's inline copy, which the other split bodies call so
 * that its frame merges into theirs, checked by their wrappers: it never
 * has a definition of its own (#2396). gcc makes a failure to inline an
 * always_inline function an error, and emits no unused static one;
 * clang's GNU extern inline is never emitted, so a call it did not
 * inline is an undefined symbol at the link, naming the copy. clang
 * takes the latter without a word where gcc warns of the statics such a
 * copy uses. */
#if defined(__clang__)
#define DX_FRAME_COPY extern inline __attribute__((gnu_inline, always_inline))
#else
#define DX_FRAME_COPY static inline __attribute__((always_inline))
#endif
/* The same in a unit the LLVM backend's IR module links in as bitcode
 * (the driver's whole-bitcode path): a definition of its own, which the
 * module inlines, as clang drops an inline-only one the unit does not
 * use before the module is linked to it. The driver then reads the
 * object's relocations and fails the build if any still names a copy
 * (framesplit.CopiesCalled). */
#if defined(_WIN32)
#define DX_FRAME_COPY_LINKED __attribute__((always_inline))
#else
#define DX_FRAME_COPY_LINKED __attribute__((always_inline, visibility("hidden")))
#endif
/* The bytes left on the stack the caller runs on before the prologue
 * check would stop it (runtime.stack_remaining). */
dx_size dx_stack_remaining(void);
/* The check made before entering what a @nopanic function reaches,
 * which has none of its own (docs/effects.md): need bytes below this
 * frame, with the margin under them. Where the stride says there is
 * room, there is; near a stride's end the stack itself is asked. */
#ifdef DX_ASAN
#define DX_STACK_NEED(need) do { if (__builtin_expect(((uintptr_t)__builtin_frame_address(0) & dx_stack_mask) < DX_STACK_MARGIN + (need), 0) && dx_stack_remaining() < (need)) dx_stack_overflow(); } while (0)
#else
#define DX_STACK_NEED(need) do { char probe_; if (__builtin_expect(((uintptr_t)&probe_ & dx_stack_mask) < DX_STACK_MARGIN + (need), 0) && dx_stack_remaining() < (need)) dx_stack_overflow(); } while (0)
#endif
/* Where a drop runs without recursing (deox_core.h, DX_DROP_JOB): with
 * less than DX_DROP_SLACK left above the margin, room for the frames of
 * a drop method of the program's, which checks its stack. Where the
 * stride says there is room, there is; near a stride's end the stack
 * itself is asked. So the same program may defer on a task's stack
 * (256 KiB) and not on main's (8 MiB). On a thread outside any task (a
 * foreign thread calling in), dx_stack_remaining knows no stack's
 * bounds and guesses by the stride, so a drop there may stop
 * recursing sooner than it needed to: safe, and only the order among
 * the objects that wait differs. */
#define DX_DROP_SLACK (32 * 1024)
/* DX_DROP_NEAR is the test every such drop makes: four instructions,
 * the stack pointer masked by the stride and compared, with no frame
 * pointer forced. The stack pointer is DX_SP()'s (deox_core.h), read
 * as the scrub reads it: the builtin, or the register where a compiler
 * has none (#1464). Only where it fires does dx_drop_near ask the
 * stack itself (DX_DROP_LOW). */
#define DX_DROP_NEAR() ((DX_SP() & dx_stack_mask) < DX_STACK_MARGIN + DX_DROP_SLACK)
#define DX_DROP_LOW() (dx_stack_remaining() < DX_DROP_SLACK)
/* The running task's list of drops that wait (deox_core.h): a call, as
 * dx_scrub_slot is, since a task may have moved to another thread, and
 * a thread outside any task has a list of its own. Only dx_drop_low,
 * where the stack is low, asks for it. */
dx_drops *dx_drops_now(void);
#define DX_DROPS() dx_drops_now()
/* Parks the task until ns nanoseconds have passed. */
void dx_sleep_ns(int64_t ns);
int64_t dx_now_ns(void);  /* monotonic */
/* deox test --run-batch KEY NAME... (internal/testrun/batch.go): the
 * key taken out of the arguments, then the names run; reset(0) copies
 * the imported packages' let muts aside first, reset(1) copies them back
 * before each later test. */
void dx_test_batch_key(void);
void dx_test_batch(int n, char **names, void (*run)(const char *), void (*reset)(int));
int64_t dx_unix_ns(void); /* wall clock */

/* Timing tests (@ct_test, docs/secrets.md): dx_ct_plain calls f once on
 * each class, zeros, a fixed pattern and random bytes, n of each, and
 * dx_ct_time compares the cycles f takes on zeros and on the fixed
 * pattern each with random bytes, by Welch's t-test, for up to seconds,
 * printing "NAME T KEPT TZEROS TFIXED", T the larger. Each returns 1
 * when f fails or leaks. */
int dx_ct_plain(int (*f)(dx_string), dx_size n);
int dx_ct_time(const char *name, int (*f)(dx_string), dx_size n, double seconds);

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
	bool wipe; /* the elements hold secrets: a slot is wiped once taken */
} dx_chan;

dx_chan *dx_chan_new(dx_size elem_size, dx_size cap, void (*drop_elem)(void *));
/* Marks c as carrying secrets (docs/secrets.md), and returns it. */
dx_chan *dx_chan_wiping(dx_chan *c);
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
	/* What a later lock panics with, once a function that held it
	 * panicked (#2105): the whole message, naming that panic, or NULL.
	 * Set under the lock and never cleared. */
	char *poison;
	/* The next mutex the holding task holds through lock or get, on its
	 * list (dx_held_slot_now): under the lock, the holder's. */
	struct dx_mutex *held_next;
} dx_mutex;

void dx_mutex_init(dx_mutex *m);
void dx_mutex_lock(dx_mutex *m);
void dx_mutex_unlock(dx_mutex *m);
void dx_mutex_destroy(dx_mutex *m);

/* The mutexes a task holds through Mutex.lock and get (#2105): a list
 * through held_next, innermost first, whose head is the running task's
 * (struct dx_task, held), or a thread's own outside any task. The body
 * of lock and get takes the head's address once, after the lock and
 * before f, pushes the mutex there and pops it through the same
 * address after f: f may park and go on on another thread, and the
 * address is the task's, not the thread's. A panic walks the list
 * before any cleanup runs, poisons each mutex with its message and
 * releases it (dx_held_poison), so that a cleanup or another task that
 * locks it next panics naming the first panic, where it waited for
 * ever. dx_mu_held is the thread's pointer to the head: the running
 * task's, set where the scheduler switches to it (dx_pads_in), the
 * thread's own off a task, or NULL until a call of dx_held_slot_now
 * sets it. Inline it is read in a volatile asm that reads the thread
 * pointer afresh, as DX_PADS_SLOT's does, after the lock is taken
 * (DX_HELD_ADDR); elsewhere through the call. */
dx_mutex **dx_held_slot_now(void);
__attribute__((noreturn)) void dx_mutex_poisoned(dx_mutex *m);
#ifdef DX_PADS_INLINE
/* after is the mutex just taken: the asm reads a byte of it, so it
 * stays after dx_mutex_lock, which may park and go on on another thread,
 * as the memory clobber of DX_PADS_SLOT keeps that asm after every call.
 * A clobber here would also have the compiler forget what it knows of
 * the caller's locals in memory, f's closure among them, whose drop it
 * then calls in full (#2105's cost). Volatile, it is never merged with
 * another read. */
#if defined(__x86_64__)
#define DX_HELD_ADDR(after) ({ dx_mutex ***dx_ha_; __asm__ __volatile__( \
	"{movq dx_mu_held@gottpoff(%%rip), %0\n\taddq %%fs:0, %0|mov %0, QWORD PTR [rip + dx_mu_held@gottpoff]\n\tadd %0, QWORD PTR fs:0}" \
	: "=r"(dx_ha_) : "m"(*(const char *)(after))); dx_ha_; })
#else
#define DX_HELD_ADDR(after) ({ dx_mutex ***dx_ha_; uintptr_t dx_ho_; __asm__ __volatile__( \
	"mrs %0, tpidr_el0\n\tadrp %1, :gottprel:dx_mu_held\n\tldr %1, [%1, #:gottprel_lo12:dx_mu_held]\n\tadd %0, %0, %1" \
	: "=&r"(dx_ha_), "=&r"(dx_ho_) : "m"(*(const char *)(after))); dx_ha_; })
#endif
#define DX_HELD_SLOT(after) ({ dx_mutex **dx_hs_ = *DX_HELD_ADDR(after); __builtin_expect(dx_hs_ == NULL, 0) ? dx_held_slot_now() : dx_hs_; })
#else
#define DX_HELD_SLOT(after) ((void)(after), dx_held_slot_now())
#endif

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

/* gpu.cpu()'s workgroups: runs fn(envs + k * env_size) for k from 0 to
 * n as tasks and waits for them; dx_gpu_barrier holds each until the
 * group is there (deox.c). */
void dx_gpu_group_run(dx_size n, void (*fn)(void *), void *envs, dx_size env_size);
void dx_gpu_barrier(void);

/* A task scope's node in the runtime (std/task, docs/scopes.md): why it
 * was cancelled (0 while it is not, 1 cancelled, 2 its deadline), its
 * deadline as Unix nanoseconds (0 for none), and its stop channel,
 * closed when it is cancelled or ends. A node made by a task of another
 * scope is that scope's child: cancelling a node cancels its children,
 * from the root down, through the links the runtime keeps, and a child
 * made in a cancelled scope is cancelled at once. dx_scope_child makes
 * a node under a given parent, or a root for NULL: std/context's tree
 * is one of such nodes. dx_scope_end takes a node out of its parent's
 * children and closes its stop. */
typedef struct dx_scope dx_scope;
dx_scope *dx_scope_new(dx_size stop_elem);
dx_scope *dx_scope_child(dx_scope *parent, dx_size stop_elem);
bool dx_scope_cancel(dx_scope *s, int reason);
int dx_scope_reason(dx_scope *s);
int64_t dx_scope_deadline(dx_scope *s);
void dx_scope_shorten(dx_scope *s, int64_t at_ns);
void dx_scope_end(dx_scope *s);
dx_chan *dx_scope_stop(dx_scope *s);
dx_scope *dx_scope_copy(dx_scope *s);
bool dx_scope_holds_current(dx_scope *s);
void dx_scope_expire_at(dx_scope *s, int64_t at_ns);
void dx_scope_share(dx_scope *s);
void dx_scope_drop(dx_scope *s);

/* A task of a task scope runs a closure and carries the scope's node,
 * which task.cancelled() reads, and its stop channel: a receive, a
 * send, a select, a sleep or an I/O wait of the task that would park
 * waits on it too, and completes when it is closed (dx_select). It
 * holds a count on the node and on the scope's wait group, and when the
 * closure has returned it collects its cycles, forgets the node, drops
 * the closure and only then takes itself off the wait group: by
 * the time the scope's wait returns, nothing of the task refers to what
 * it handed over, which may then be of any type. */
typedef struct dx_task_closure {
	void *env;
	void (*fn)(void *);
	void (*drop)(void *);
} dx_task_closure;
void dx_spawn_scoped(dx_task_closure f, dx_wg *running, dx_scope *scope);
dx_scope *dx_task_scope(void);
dx_chan *dx_task_stop(void);

/* ------------------------------------------------------------------ */
/* Program                                                             */

#include "deox_sys.h"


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
