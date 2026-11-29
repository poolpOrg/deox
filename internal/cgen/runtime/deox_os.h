/* deoxlang runtime: what it asks of the operating system.
 *
 * deox.c is written against POSIX: descriptors, read and write, sockets,
 * errno, pthreads. What POSIX does not say, or says differently from
 * one system to the next, is behind the few names declared here, and
 * each system's half of the runtime defines them: deox_os_posix.c for
 * Linux, macOS and the BSDs, deox_os_windows.c for Windows, where POSIX
 * itself is provided by deox_os_windows.h. All of them are part of deox.c
 * (it includes them); nothing here is seen by generated code. */
#ifndef DX_OS_H
#define DX_OS_H

#if defined(_WIN32)
#include "deox_os_windows.h"
#else
#include <sys/mman.h>
#include <sys/time.h>
#include <sys/socket.h>
#include <netinet/in.h>
#include <netinet/tcp.h>
#include <arpa/inet.h>
#include <netdb.h>
/* The poller is epoll on Linux and kqueue everywhere else; a system
 * with neither is told so here, not by a missing header. */
#if defined(__linux__)
#include <sys/epoll.h>
#elif defined(__APPLE__) || defined(__OpenBSD__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__DragonFly__)
#include <sys/event.h>
#else
#error "deoxlang runtime: no readiness poller for this system (epoll on Linux, kqueue on macOS and the BSDs)"
#endif

/* The name of a C symbol as the assembler sees it. */
#if defined(__APPLE__)
#define DX_SYM(x) "_" #x
#else
#define DX_SYM(x) #x
#endif

/* DX_LANDING opens each routine of deox_os_posix.c: the landing pad an
 * indirect branch must reach when the compiler enforces them, endbr64
 * under -fcf-protection=branch (IBT) and bti c under
 * -mbranch-protection (BTI), so that a routine stays a valid target if
 * it is ever called through a pointer (docs/hardening.md, step 2). Both
 * are hints that hardware without the feature runs as no-ops. */
#if defined(__x86_64__) && defined(__CET__) && (__CET__ & 1)
#define DX_LANDING "\tendbr64\n"
#elif defined(__aarch64__) && defined(__ARM_FEATURE_BTI_DEFAULT)
#define DX_LANDING "\tbti c\n"
#else
#define DX_LANDING ""
#endif

/* What a task that is not running keeps of the processor: the registers
 * the C calling convention says a call preserves, and the stack
 * pointer. */
typedef struct dx_ctx {
#if defined(__aarch64__)
	uint64_t x19_x28[10]; /* 0   */
	uint64_t x29;         /* 80  */
	uint64_t x30;         /* 88  */
	uint64_t sp;          /* 96  */
	uint64_t d8_d15[8];   /* 104 */
#elif defined(__x86_64__)
	uint64_t rbx, rbp, r12, r13, r14, r15; /* 0..40 */
	uint64_t rsp;                          /* 48    */
#elif defined(__riscv) && __riscv_xlen == 64
	uint64_t ra;         /* 0   */
	uint64_t sp;         /* 8   */
	uint64_t s0_s11[12]; /* 16  */
#if defined(__riscv_float_abi_double)
	uint64_t fs0_fs11[12]; /* 112 */
#endif
#elif defined(__arm__) && defined(__thumb2__) && defined(__ARM_PCS_VFP)
	/* armv7 with the hard-float convention, as Thumb-2 (docs/targets.md,
	 * step 8): r7 is the frame pointer, r4_r11[3]. */
	uint32_t r4_r11[8]; /* 0  */
	uint32_t sp;        /* 32 */
	uint32_t lr;        /* 36 */
	uint64_t d8_d15[8]; /* 40 */
#elif defined(__i386__)
	/* i386 System V: what cdecl says a call preserves (docs/targets.md,
	 * step 9). */
	uint32_t ebx, esi, edi, ebp; /* 0..12 */
	uint32_t esp;                /* 16    */
#else
#error "deoxlang runtime: unsupported architecture"
#endif
} dx_ctx;

#if defined(__aarch64__) || defined(__riscv) || defined(__arm__)
#define DX_CTX_SP(c) ((uintptr_t)(c)->sp)
#elif defined(__i386__)
#define DX_CTX_SP(c) ((uintptr_t)(c)->esp)
#else
#define DX_CTX_SP(c) ((uintptr_t)(c)->rsp)
#endif

/* Makes c the context of a task that has not run yet: the first switch
 * to it enters entry with the stack pointer at top, which is 16-byte
 * aligned and inside the stack of size bytes at stack. */
static inline void dx_ctx_init(dx_ctx *c, void *stack, size_t size, uintptr_t top, void (*entry)(void)) {
	(void)stack;
	(void)size;
#if defined(__aarch64__)
	c->sp = top;
	c->x30 = (uint64_t)(uintptr_t)entry;
#elif defined(__riscv)
	c->sp = top;
	c->ra = (uint64_t)(uintptr_t)entry;
#elif defined(__arm__)
	c->sp = (uint32_t)top;
	c->lr = (uint32_t)(uintptr_t)entry; /* a Thumb address: bx enters it as Thumb */
#elif defined(__i386__)
	/* ret pops the entry, which then finds a return address of 0 at its
	 * stack pointer, 4 below a 16-byte boundary, as after a call. */
	uint32_t *sp = (uint32_t *)(top - 8);
	sp[0] = (uint32_t)(uintptr_t)entry;
	sp[1] = 0;
	c->esp = (uint32_t)(uintptr_t)sp;
#elif defined(__x86_64__)
	uint64_t *sp = (uint64_t *)(top - 16);
	sp[0] = (uint64_t)(uintptr_t)entry; /* popped by ret */
	sp[1] = 0;                          /* fake return address */
	c->rsp = (uint64_t)(uintptr_t)sp;
#endif
}

/* The environment of a child process, which the pseudo-terminals of
 * deox.c start one with as dx_rt_spawn does: defined with it, in the
 * system's half. */
extern char **environ;
static char **dx_child_env(dx_list_raw *env);

#if defined(__APPLE__)
/* macOS keeps a program's DWARF out of the executable: in the object
 * files, or, after dsymutil, in a .dSYM bundle beside it, which is
 * where a -g build's line table is read from (DX_OS_BT_LINES, below). */
#define DX_OS_BT_LINES 1
typedef struct dx_bt_image {
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} dx_bt_image;
static bool dx_os_bt_image(dx_bt_image *im, uintptr_t *bias);
#endif
#endif /* !_WIN32 */

/* ------------------------------------------------------------------ */
/* The interface                                                       */

/* Called once from dx_init, after the arguments are known and before
 * anything else is asked of the system. */
static void dx_os_init(void);

#if defined(DX_LIB) && !defined(DX_SIM)
/* Around the start of a library's threads (dx_lib_start), begin true
 * then false: the threads the runtime makes, and those they make in
 * turn, are to report a write to a closed pipe or socket as an error
 * and leave the host's handling of whatever signal that raises its
 * own. */
static void dx_os_lib_threads(bool begin);
#endif

/* The processors the program may use: the default number of workers. */
static int dx_os_ncpu(void);

/* The CPU's features (DX_CPU_ bits) as the system reports them, on
 * arm64, where reading the register itself may trap. */
#if defined(__aarch64__)
static uint64_t dx_os_cpu_arm64(void);
#endif

/* Blocks the calling thread until the process ends. */
static void dx_os_pause(void);

/* Task stacks. dx_os_stack_map returns size bytes of zeroed, readable
 * and writable memory whose address is a multiple of align (a power of
 * two), or NULL; dx_os_stack_unmap gives exactly such a block back.
 * dx_os_stack_release keeps the block but lets the system take its
 * pages: they read as anything, or zero, afterwards. */
static void *dx_os_stack_map(size_t size, size_t align);
static void dx_os_stack_unmap(void *stack, size_t size);
static void dx_os_stack_release(void *stack, size_t size);

/* The readiness poller's half in the kernel. The runtime keeps, for
 * every descriptor, the tasks that wait to read it and those that wait
 * to write it (deox.c, Readiness poller); the system is asked only to
 * say when a descriptor is ready.
 *
 * dx_os_poll_arm has the system watch fd. want is the DX_WAIT_* bits
 * of every direction somebody waits in, dir (0 read, 1 write) the one
 * that was just added: a system with one registration per descriptor
 * goes by want, one with a registration per direction by dir. Either
 * way a registration is for one event and then gone. mark is what the
 * event is to carry. dx_os_poll_disarm is its opposite, called when
 * the last wait in direction dir was withdrawn: want is what is left.
 * Both are called under the poller's lock.
 *
 * DX_OS_POLL_REARM says that one event ends the registration of both
 * directions (so the runtime arms again for the tasks still waiting).
 *
 * dx_os_poll_watch has events with mark come, for good, whenever fd
 * can be read. dx_os_poll_stop makes one event with mark come soon,
 * from any thread. dx_os_poll_wait blocks for events and returns how
 * many it stored, or -1 when it was interrupted and is to be called
 * again; it does not return on a failure that would repeat. */
typedef struct dx_os_pollev {
	uint64_t mark;
	int dirs; /* DX_WAIT_* bits */
	int err;  /* 0, or an errno for the waits to end with */
} dx_os_pollev;

static bool dx_os_poll_open(void);
static int dx_os_poll_arm(int fd, int want, int dir, uint64_t mark); /* 0 or errno */
static void dx_os_poll_disarm(int fd, int want, int dir, uint64_t mark);
static bool dx_os_poll_watch(int fd, uint64_t mark);
static void dx_os_poll_stop(uint64_t mark);
static int dx_os_poll_wait(dx_os_pollev *evs, int max);
#if defined(__linux__)
#define DX_OS_POLL_REARM 1
#elif !defined(DX_OS_POLL_REARM)
#define DX_OS_POLL_REARM 0
#endif

/* A system that is neither Linux nor a BSD may define, in its header:
 *
 *   DX_OS_RANDOM       dx_os_random(buf, n) fills buf with n bytes of
 *                      the system's cryptographic generator, or does
 *                      not return;
 *   DX_OS_BACKTRACE    dx_os_backtrace(pcs, max) stores the return
 *                      addresses of the calling task's frames,
 *                      innermost first, and returns how many;
 *   DX_OS_DLADDR       it declares dladdr and Dl_info itself, there
 *                      being no <dlfcn.h>;
 *   DX_OS_BT_LINES     it can hand over the program's DWARF line
 *                      table: it defines dx_bt_image with the fields
 *                      line, line_str and debug_str and their sizes,
 *                      and dx_os_bt_image(im, bias), which fills one
 *                      and says what to subtract from a running
 *                      address to have the table's; a trace then has
 *                      files and lines as on Linux;
 *   DX_OS_NO_VALGRIND  Valgrind does not run there: the requests that
 *                      tell it of the task stacks are compiled out;
 *   DX_OS_NO_PROFILER  it has no signals to sample with: the profiler
 *                      and the task dump of deox.c are left out, and the
 *                      system's half defines what the rest of the
 *                      runtime calls of them.
 *
 * and its half then defines dx_rt_spawn, dx_rt_wait, dx_rt_kill and
 * dx_rt_signal_notify (deox.h) as every system's does. */

#endif
