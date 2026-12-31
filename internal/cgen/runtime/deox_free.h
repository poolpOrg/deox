/* The runtime's header for a freestanding build (-target none/ARCH):
 * what generated code includes as deox.h there. It is the core
 * (deox_core.h) and what a program needs beyond it, over the hooks its
 * host defines (docs/freestanding.md). There are no tasks and no
 * channels, which the checker has refused, and no C library. */
#ifndef DX_H
#define DX_H
/* One thread: what the core keeps per thread is plain static here. */
#define DX_FREESTANDING 1

/* The head of the stack of pads (deox_core.h): one thread, a global,
 * which a context switch saves and loads (dx_context_switch, and the
 * task switch of deox_tasks.c), so a push and a pop are a load and a
 * store. */
#define DX_PAD_PUSH(p) do { dx_pad *dx_pp_ = (p); dx_pp_->prev = dx_pads; dx_pads = dx_pp_; } while (0)
#define DX_PAD_POP() do { dx_pads = dx_pads->prev; } while (0)

#include "deox_core.h"

extern dx_pad *dx_pads;

/* The stack scrub's mark (deox_core.h): one context, a global. */
extern uintptr_t dx_scrub_low;

/* The hooks: what the host defines.
 *
 * dx_host_alloc returns size bytes aligned to align, or NULL when out
 * of memory; dx_host_free and dx_host_realloc take the size the block
 * was allocated with. dx_host_panic is given the message of a panic,
 * after every frame's cleanup has run, and does not return; under WASI
 * the message is said before them too (dx_host_panic_say).
 * dx_host_write is where print and eprint go, a line at a time; it may
 * drop what it cannot write. */
void *dx_host_alloc(size_t size, size_t align);
void dx_host_free(void *p, size_t size);
void *dx_host_realloc(void *p, size_t old, size_t size, size_t align);
__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len);
void dx_host_write(int fd, const char *p, size_t len);
/* The message of the panic whose frames' cleanups are running, its
 * first bytes, and its length; 0 while none is. A cleanup can wait
 * (a task group's drop waits for its tasks), and a scheduler that then
 * finds every task waiting says it was that panic's cleanup, not a
 * deadlock of the program's own (deox_tasks.c). */
extern char dx_panic_unwinding[256];
extern size_t dx_panic_unwinding_len;

#if (defined(__riscv) && __riscv_xlen == 32) || defined(__arm__)
/* A critical section, which the runtime's atomics on rv32 and the
 * Cortex-Ms run in (deox_free.c): enter returns what exit restores. The
 * runtime's are weak, for a single core: on rv32 in machine mode they
 * clear and restore mstatus.MIE, on a Cortex-M they set and restore
 * PRIMASK. A host that runs elsewhere (in user mode, or on more than
 * one core) defines its own. */
uintptr_t dx_host_critical_enter(void);
void dx_host_critical_exit(uintptr_t saved);
#endif

/* The entry point the host calls in place of main: it runs the
 * initialisers of the program's packages, then its main function. A
 * panic does not return from it: it ends in dx_host_panic. */
void dx_start(void);

/* For a host that goes on after a panic on the stack that panicked, as
 * a kernel built with -DDX_PANIC_NO_CLEANUP may: call it first thing
 * where control comes back (after the longjmp out of dx_host_panic),
 * from that frame. It zeroes the stack below the caller down to where
 * the panic was. The functions the panic left never returned, so
 * neither their scrub nor the wipe of a secret local at the end of its
 * scope ran, and their frames keep what they held (docs/freestanding.md,
 * #1792). It knows the stack by its limit, dx_stack_limit, which must be
 * set and be the one the panic began on: 1 when it zeroed, 0 when no
 * panic was pending, -1 when the limit says another stack, or none, and
 * it wrote nothing. A host that resumes on another stack wipes or
 * discards the panicked one itself. */
int dx_panic_scrub(void);
extern uintptr_t dx_panic_low;
extern uintptr_t dx_panic_limit;

/* The stacks an interrupt-time panic zeroes before it tells the host
 * (dx_panic_interrupt, #2447): no context runs again after it, so each
 * whole stack, its frames' secret locals and the registers its entry
 * saved included, is written with zeros. dx_stack_register adds the
 * stack from low up to top (std/runtime/switch registers each context
 * it starts, and its interrupt stack), 0 when the table, DX_WIPE_STACKS
 * of them, is full, which its caller refuses; dx_stack_unregister takes
 * it out, for a stack given back to the program (switch.release). The
 * stack the panic runs on is zeroed up to its stack pointer. The
 * message is copied first to a buffer of the runtime's, as it may lie
 * in a stack zeroed: one past 256 bytes is told cut to them, ending
 * " [cut at 256 bytes]". A stack whose bounds are out of order, a low
 * of 0 or not below its top, is not zeroed, and the message ends
 * " [N stacks not zeroed: their bounds out of order]".
 *
 * dx_host_stack_wipeable is the host's, for the program's own stack,
 * which nothing registers: answering true, with that stack's bounds,
 * says that dx_host_panic never returns into the program's frames, so
 * the panic may zero them. The runtime's own, weak, answers false.
 * dx_host_panic, called after the zeroing, may use floating point: on a
 * Cortex-M with an FPU the panic first cancels the lazy FP save an
 * interrupt from a context with live FP state leaves pending, which the
 * first FP instruction would otherwise write into that context's stack
 * just zeroed, and zeroes the FP registers (the reviews of #2502). */
#define DX_WIPE_STACKS 16
int dx_stack_register(uint64_t low, uint64_t top);
void dx_stack_unregister(uint64_t low);
bool dx_host_stack_wipeable(uintptr_t *low, uintptr_t *top);

/* The lowest address the current stack may grow to, which the host
 * sets whenever it switches stacks; 0, until it does, checks nothing.
 * A function's prologue panics when its frame is within
 * DX_STACK_MARGIN of the limit (SPEC §6.1). */
extern uintptr_t dx_stack_limit;
#ifndef DX_STACK_MARGIN
#define DX_STACK_MARGIN (8 * 1024)
#endif
/* dx_context_switch (deox_free.c) switches what the runtime keeps for
 * the running stack, for a program that switches stacks itself; std's
 * runtime package declares it, and the generated code has that
 * declaration alone (docs/freestanding.md, "Contexts"). */

/* The host may want more room below a checked frame (an interrupt that
 * runs on the stack it interrupts), through $DEOX_CFLAGS; never less
 * than a leaf, which is not checked, may use, with what an interrupt's
 * entry saves on the stack it interrupts: 7,936 and 256 bytes
 * (SPEC §6.1, #2447). */
_Static_assert(DX_STACK_MARGIN >= 8 * 1024, "DX_STACK_MARGIN is below the 8 KiB an unchecked leaf and an interrupt's saves may use");
/* The margin, for the LLVM backend's IR (llvm.go, stackCheck). */
extern const uintptr_t dx_stack_margin;
__attribute__((noreturn)) void dx_stack_overflow(void);
/* The stack pointer once the frame is made (#2358), as on hosted targets
 * (deox.h): measuring the frame's top, a frame larger than the margin
 * passed while its locals reached below the limit. The local's address
 * is an input of the read, so the frame exists before it wherever the
 * compiler puts the prologue. wasm reads the frame address (below): its stack
 * is linear memory under __stack_pointer, which no register move reads. */
#if defined(__x86_64__)
#define DX_READ_SP(v, p) __asm__ volatile("{mov %%rsp, %0|mov %0, rsp}" : "=r"(v) : "r"(p))
#elif defined(__i386__)
#define DX_READ_SP(v, p) __asm__ volatile("{mov %%esp, %0|mov %0, esp}" : "=r"(v) : "r"(p))
#elif defined(__aarch64__) || defined(__arm__)
#define DX_READ_SP(v, p) __asm__ volatile("mov %0, sp" : "=r"(v) : "r"(p))
#elif defined(__riscv)
#define DX_READ_SP(v, p) __asm__ volatile("mv %0, sp" : "=r"(v) : "r"(p))
#elif defined(__wasm__)
/* wasm: the frame address, which there is the stack pointer once the
 * frame is made (main's form). The local's address made every checked
 * function keep a frame in linear memory, and a page grew by up to 1%
 * (#2396's ready run). */
#define DX_READ_SP(v, p) ((void)(p), (v) = (uintptr_t)__builtin_frame_address(0))
#else
#define DX_READ_SP(v, p) ((v) = (uintptr_t)(p))
#endif
#define DX_STACK_CHECK() do { char probe_; uintptr_t sp_; DX_READ_SP(sp_, &probe_); if (__builtin_expect(sp_ < dx_stack_limit + DX_STACK_MARGIN, 0)) dx_stack_overflow(); } while (0)
/* A function whose frame is larger than half the margin is split by the
 * driver (internal/framesplit), as on hosted targets (deox.h): the
 * wrapper checks with DX_FRAME_NEED that the body's frame, n bytes as
 * the compiler measured it, fits above the limit and the margin before
 * the body, DX_FRAME_BODY, exists. Before the first spill of a frame
 * that would pass its own check too late (Thumb-1 spills before an
 * after-frame check). A limit of 0 checks nothing. */
#define DX_FRAME_NEED(n) do { char probe_; uintptr_t sp_; DX_READ_SP(sp_, &probe_); if (__builtin_expect(dx_stack_limit != 0 && sp_ < dx_stack_limit + DX_STACK_MARGIN + (uintptr_t)(n), 0)) dx_stack_overflow(); } while (0)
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
/* The check before entering what a @nopanic function reaches, which
 * has none of its own (docs/effects.md): need bytes, with the margin
 * under them. */
/* The sanitizer of deox test -effects is a hosted one. */
#define DX_FX_ENTER(mask, name) ((void)0)
#define DX_FX_LEAVE() ((void)0)
#define DX_STACK_NEED(need) do { if (__builtin_expect((uintptr_t)__builtin_frame_address(0) < dx_stack_limit + DX_STACK_MARGIN + (need), 0)) dx_stack_overflow(); } while (0)
/* Where a drop runs without recursing (deox_core.h, DX_DROP_JOB):
 * within half the margin above the limit. A limit of 0 checks nothing, as the prologue's check
 * does not. */
#define DX_DROP_SLACK (DX_STACK_MARGIN / 2)
#define DX_DROP_NEAR() (dx_stack_limit != 0 && (uintptr_t)__builtin_frame_address(0) < dx_stack_limit + DX_STACK_MARGIN + DX_DROP_SLACK)
#define DX_DROP_LOW() 1
/* The running context's drops (deox_core.h): the program's first, a
 * context's own once it is switched to (dx_context_switch), a WASI
 * task's own while it runs (deox_tasks.c). */
extern dx_drops *dx_drops_cur;
#define DX_DROPS() dx_drops_cur
/* The running context's cycle roots (dx_current_roots): the program's
 * first, a context's own once it is switched to, a WebAssembly task's
 * own while it runs (deox_tasks.c, #2047: the collector is per task,
 * SPEC §2.4). dx_host_roots is the program's. */
extern dx_roots *dx_roots_cur;
dx_roots *dx_host_roots(void);
/* The program's running drop list, what dx_drops_cur is between two of
 * a page's task runs (deox_tasks.c, #2068). */
dx_drops *dx_host_drops(void);
/* The running slot for a release of cells (deox_core.c,
 * dx_cell_release): the program's, a context's own once it is switched
 * to, a WebAssembly task's own while it runs (deox_tasks.c, #2078).
 * dx_host_cells is the program's. */
extern dx_cells **dx_cells_slot;
dx_cells **dx_host_cells(void);
/* The program's head of held mutexes, likewise (#2105). */
struct dx_mutex;
struct dx_mutex **dx_host_held(void);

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

/* A call into C and a call back from it. A hosted build switches
 * stacks for both (SPEC §6.1, §9); here there is one stack, the
 * host's, which the prologue check bounds by dx_stack_limit, so both
 * are plain calls. */
static inline void dx_foreign_call(void (*fn)(void *), void *arg) { fn(arg); }
static inline void dx_callback_call(void (*fn)(void *), void *arg) { fn(arg); }

/* Binds a declaration to a C symbol under another name. */
#define DX_ASM_NAME(sym) __asm__(#sym)

void dx_print(dx_string s);
void dx_eprint(dx_string s);
void dx_print_text(dx_string s);
void dx_eprint_text(dx_string s);

/* What a C compiler calls on its own, and generated code by name; the
 * runtime defines them weakly, for a host that has none. */
void *memcpy(void *dst, const void *src, size_t n);
void *memmove(void *dst, const void *src, size_t n);
void *memset(void *dst, int c, size_t n);
int memcmp(const void *a, const void *b, size_t n);
size_t strlen(const char *s);

/* Zeros n bytes at p; the store is never optimised away. */
void dx_rt_wipe(void *p, dx_size n);
/* The text of an error code: a freestanding build has no system and so
 * no codes of its own; the text says the number. */
const char *dx_rt_strerror(int code);

#if defined(DX_WASI)
/* WebAssembly under WASI (-target wasi/wasm32): the program sees the
 * system through the builtins deox_wasi.c defines over wasi-libc, whose
 * errno codes the generated code names. */
#include <errno.h>
#include <unistd.h>
#include "deox_sys.h"
/* A panic's message, said before any cleanup runs, as a hosted build
 * says it (SPEC §7.6): dx_host_panic, reached after them, says only a
 * message this did not, so a drop's panic is said after the first
 * panic's, not in its place (#2254). */
void dx_host_panic_say(const char *msg, size_t len);
int64_t dx_now_ns(void);  /* monotonic */
int64_t dx_unix_ns(void); /* wall clock */
void dx_sleep_ns(int64_t ns);
/* The signals os names, which WASI has none of: dx_rt_kill says ENOSYS
 * whichever is asked. */
#ifndef SIGINT
#define SIGHUP 1
#define SIGINT 2
#define SIGUSR1 10
#define SIGUSR2 12
#define SIGTERM 15
#endif
#endif

#if defined(DX_WASI)
/* Tasks on one thread (deox_tasks.c): the hosted runtime's types under
 * its names, with nothing for a lock to hold. */
typedef struct dx_task dx_task;
typedef struct dx_waiter dx_waiter;
typedef struct dx_chan {
	dx_hdr hdr;
	int mu;
	char *buf;
	dx_size elem;
	dx_size cap;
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
int dx_chan_try_recv(dx_chan *c, void *out);
void dx_chan_close(dx_chan *c);
static inline dx_chan *dx_chan_copy(dx_chan *c) { dx_inc(&c->hdr); return c; }
void dx_chan_drop(dx_chan *c);
static inline void dx_chan_share(dx_chan *c) { dx_share(&c->hdr); }
typedef struct dx_sel_case {
	dx_chan *c;
	int dir; /* 0 receive, 1 send */
	void *elem;
	bool ok;
} dx_sel_case;
int dx_select(dx_sel_case *cases, int n, bool has_default);
typedef struct dx_mutex {
	int32_t state;
	dx_waiter *head, *tail;
	/* As a hosted mutex's (deox.h, #2105): what a later lock panics
	 * with, and the next mutex on the holder's list. */
	char *poison;
	struct dx_mutex *held_next;
} dx_mutex;
void dx_mutex_init(dx_mutex *m);
void dx_mutex_lock(dx_mutex *m);
void dx_mutex_unlock(dx_mutex *m);
void dx_mutex_destroy(dx_mutex *m);
/* The head of the running list of mutexes held through lock and get
 * (deox.h, dx_mu_held; #2105): one thread, a global pointer to the
 * running task's head, or a context's, which the schedulers and
 * dx_context_switch switch (deox_tasks.c, deox_free.c). */
extern dx_mutex **dx_held_slot;
#define DX_HELD_SLOT(after) ((void)(after), dx_held_slot)
__attribute__((noreturn)) void dx_mutex_poisoned(dx_mutex *m);
/* A panic's walk of the running list (deox_tasks.c), which the first
 * mutex made sets (dx_mutex_init); NULL in a program that makes none. */
extern void (*dx_held_walk)(const char *msg, size_t len);
typedef struct dx_atomic {
	dx_hdr hdr;
	dx_int v;
} dx_atomic;
typedef struct dx_wg {
	dx_hdr hdr;
	int mu;
	dx_int count;
	dx_waiter *head, *tail;
} dx_wg;
dx_wg *dx_wg_new(void);
void dx_wg_add(dx_wg *w, dx_int n);
void dx_wg_wait(dx_wg *w);
void dx_wg_free(dx_wg *w);
void dx_spawn(void (*fn)(void *), void *ctx);
void dx_yield(void);
/* A task of a task scope, as deox.h has it (std/task). */
typedef struct dx_task_closure {
	void *env;
	void (*fn)(void *);
	void (*drop)(void *);
} dx_task_closure;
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
void dx_spawn_scoped(dx_task_closure f, dx_wg *running, dx_scope *scope);
dx_scope *dx_task_scope(void);
dx_chan *dx_task_stop(void);
#else
/* A channel, in a signature only: a target with no tasks makes none, so
 * one is never there to copy or drop, and making one panics. */
typedef struct dx_chan dx_chan;
void dx_chan_drop(dx_chan *c);
dx_chan *dx_chan_new(dx_size elem_size, dx_size cap, void (*drop_elem)(void *));
static inline dx_chan *dx_chan_copy(dx_chan *c) { return c; }
#endif
__attribute__((noreturn)) void dx_exit(int code);

/* The constants generated code names, which math.h has in a hosted
 * build. */
#ifndef NAN
#define NAN (__builtin_nanf(""))
#endif
#ifndef INFINITY
#define INFINITY (__builtin_inff())
#endif

/* std/math. What IEEE 754 defines exactly, the runtime has (weakly):
 * sqrt, the roundings, fabs, copysign, fmin, fmax, fmod and fma. The rest, sin, exp,
 * log, pow and the others, is the host's, which links a C math
 * library or defines them: they are left undefined in the object, as
 * the hooks are, so that a program's results are those of the library
 * its host chose. */
double sqrt(double x);
double floor(double x);
double ceil(double x);
double trunc(double x);
double round(double x);
double fabs(double x);
double copysign(double x, double y);
double fmin(double a, double b);
double fmax(double a, double b);
double fmod(double a, double b);
double fma(double x, double y, double z);
double sin(double x);
double cos(double x);
double tan(double x);
double asin(double x);
double acos(double x);
double atan(double x);
double atan2(double y, double x);
double sinh(double x);
double cosh(double x);
double tanh(double x);
double exp(double x);
double exp2(double x);
double log(double x);
double log2(double x);
double log10(double x);
double pow(double x, double y);
double cbrt(double x);
double hypot(double x, double y);
double log1p(double x);
double expm1(double x);
double asinh(double x);
double acosh(double x);
double atanh(double x);

#endif /* DX_H */
