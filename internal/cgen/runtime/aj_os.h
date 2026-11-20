/* aljunalang runtime: what it asks of the operating system.
 *
 * aj.c is written against POSIX: descriptors, read and write, sockets,
 * errno, pthreads. What POSIX does not say, or says differently from
 * one system to the next, is behind the few names declared here, and
 * each system's half of the runtime defines them: aj_os_posix.c for
 * Linux, macOS and the BSDs, aj_os_windows.c for Windows, where POSIX
 * itself is provided by aj_os_windows.h. All of them are part of aj.c
 * (it includes them); nothing here is seen by generated code. */
#ifndef AJ_OS_H
#define AJ_OS_H

#if defined(_WIN32)
#include "aj_os_windows.h"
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
#error "aljunalang runtime: no readiness poller for this system (epoll on Linux, kqueue on macOS and the BSDs)"
#endif

/* The name of a C symbol as the assembler sees it. */
#if defined(__APPLE__)
#define AJ_SYM(x) "_" #x
#else
#define AJ_SYM(x) #x
#endif

/* What a task that is not running keeps of the processor: the registers
 * the C calling convention says a call preserves, and the stack
 * pointer. */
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

#if defined(__aarch64__)
#define AJ_CTX_SP(c) ((uintptr_t)(c)->sp)
#else
#define AJ_CTX_SP(c) ((uintptr_t)(c)->rsp)
#endif

/* Makes c the context of a task that has not run yet: the first switch
 * to it enters entry with the stack pointer at top, which is 16-byte
 * aligned and inside the stack of size bytes at stack. */
static inline void aj_ctx_init(aj_ctx *c, void *stack, size_t size, uintptr_t top, void (*entry)(void)) {
	(void)stack;
	(void)size;
#if defined(__aarch64__)
	c->sp = top;
	c->x30 = (uint64_t)(uintptr_t)entry;
#elif defined(__x86_64__)
	uint64_t *sp = (uint64_t *)(top - 16);
	sp[0] = (uint64_t)(uintptr_t)entry; /* popped by ret */
	sp[1] = 0;                          /* fake return address */
	c->rsp = (uint64_t)(uintptr_t)sp;
#endif
}

/* The environment of a child process, which the pseudo-terminals of
 * aj.c start one with as aj_rt_spawn does: defined with it, in the
 * system's half. */
extern char **environ;
static char **aj_child_env(aj_list_raw *env);

#if defined(__APPLE__)
/* macOS keeps a program's DWARF out of the executable: in the object
 * files, or, after dsymutil, in a .dSYM bundle beside it, which is
 * where a -g build's line table is read from (AJ_OS_BT_LINES, below). */
#define AJ_OS_BT_LINES 1
typedef struct aj_bt_image {
	const uint8_t *line, *line_str, *debug_str;
	size_t linesz, line_strsz, debug_strsz;
} aj_bt_image;
static bool aj_os_bt_image(aj_bt_image *im, uintptr_t *bias);
#endif
#endif /* !_WIN32 */

/* ------------------------------------------------------------------ */
/* The interface                                                       */

/* Called once from aj_init, after the arguments are known and before
 * anything else is asked of the system. */
static void aj_os_init(void);

/* The processors the program may use: the default number of workers. */
static int aj_os_ncpu(void);

/* Blocks the calling thread until the process ends. */
static void aj_os_pause(void);

/* Task stacks. aj_os_stack_map returns size bytes of zeroed, readable
 * and writable memory whose address is a multiple of align (a power of
 * two), or NULL; aj_os_stack_unmap gives exactly such a block back.
 * aj_os_stack_release keeps the block but lets the system take its
 * pages: they read as anything, or zero, afterwards. */
static void *aj_os_stack_map(size_t size, size_t align);
static void aj_os_stack_unmap(void *stack, size_t size);
static void aj_os_stack_release(void *stack, size_t size);

/* The readiness poller's half in the kernel. The runtime keeps, for
 * every descriptor, the tasks that wait to read it and those that wait
 * to write it (aj.c, Readiness poller); the system is asked only to
 * say when a descriptor is ready.
 *
 * aj_os_poll_arm has the system watch fd. want is the AJ_WAIT_* bits
 * of every direction somebody waits in, dir (0 read, 1 write) the one
 * that was just added: a system with one registration per descriptor
 * goes by want, one with a registration per direction by dir. Either
 * way a registration is for one event and then gone. mark is what the
 * event is to carry. aj_os_poll_disarm is its opposite, called when
 * the last wait in direction dir was withdrawn: want is what is left.
 * Both are called under the poller's lock.
 *
 * AJ_OS_POLL_REARM says that one event ends the registration of both
 * directions (so the runtime arms again for the tasks still waiting).
 *
 * aj_os_poll_watch has events with mark come, for good, whenever fd
 * can be read. aj_os_poll_stop makes one event with mark come soon,
 * from any thread. aj_os_poll_wait blocks for events and returns how
 * many it stored, or -1 when it was interrupted and is to be called
 * again; it does not return on a failure that would repeat. */
typedef struct aj_os_pollev {
	uint64_t mark;
	int dirs; /* AJ_WAIT_* bits */
	int err;  /* 0, or an errno for the waits to end with */
} aj_os_pollev;

static bool aj_os_poll_open(void);
static int aj_os_poll_arm(int fd, int want, int dir, uint64_t mark); /* 0 or errno */
static void aj_os_poll_disarm(int fd, int want, int dir, uint64_t mark);
static bool aj_os_poll_watch(int fd, uint64_t mark);
static void aj_os_poll_stop(uint64_t mark);
static int aj_os_poll_wait(aj_os_pollev *evs, int max);
#if defined(__linux__)
#define AJ_OS_POLL_REARM 1
#elif !defined(AJ_OS_POLL_REARM)
#define AJ_OS_POLL_REARM 0
#endif

/* A system that is neither Linux nor a BSD may define, in its header:
 *
 *   AJ_OS_RANDOM       aj_os_random(buf, n) fills buf with n bytes of
 *                      the system's cryptographic generator, or does
 *                      not return;
 *   AJ_OS_BACKTRACE    aj_os_backtrace(pcs, max) stores the return
 *                      addresses of the calling task's frames,
 *                      innermost first, and returns how many;
 *   AJ_OS_DLADDR       it declares dladdr and Dl_info itself, there
 *                      being no <dlfcn.h>;
 *   AJ_OS_BT_LINES     it can hand over the program's DWARF line
 *                      table: it defines aj_bt_image with the fields
 *                      line, line_str and debug_str and their sizes,
 *                      and aj_os_bt_image(im, bias), which fills one
 *                      and says what to subtract from a running
 *                      address to have the table's; a trace then has
 *                      files and lines as on Linux;
 *   AJ_OS_NO_VALGRIND  Valgrind does not run there: the requests that
 *                      tell it of the task stacks are compiled out;
 *   AJ_OS_NO_PROFILER  it has no signals to sample with: the profiler
 *                      and the task dump of aj.c are left out, and the
 *                      system's half defines what the rest of the
 *                      runtime calls of them.
 *
 * and its half then defines aj_rt_spawn, aj_rt_wait, aj_rt_kill and
 * aj_rt_signal_notify (aj.h) as every system's does. */

#endif
