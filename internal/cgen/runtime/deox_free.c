/* The runtime of a freestanding build (-target none/ARCH): the core,
 * and what the core leaves to its host, over the hooks deox_free.h
 * declares (docs/freestanding.md). One context runs the program, the
 * host's: the pad stack and the cycle collector's roots are its. */
#include "deox.h"

/* Where an interrupt may switch stacks (a Cortex-M's, an rv32's), a
 * cycle collection runs with interrupts masked: its white list is one
 * for the program, and a collection must not be interleaved with
 * another context's (docs/freestanding.md, "Contexts"). */
#if (defined(__riscv) && __riscv_xlen == 32) || defined(__arm__)
#define DX_COLLECT_ENTER() uintptr_t dx_collect_mask_ = dx_host_critical_enter()
#define DX_COLLECT_LEAVE() dx_host_critical_exit(dx_collect_mask_)
#define DX_PANIC_MASK() ((void)dx_host_critical_enter())
#else
#define DX_PANIC_MASK() ((void)0)
#endif

#include "deox_core.c"

uintptr_t dx_stack_limit;
/* DX_STACK_MARGIN as the LLVM backend's IR reads it: the IR is not
 * compiled with the host's $DEOX_CFLAGS, the runtime is. */
const uintptr_t dx_stack_margin = DX_STACK_MARGIN;

/* A stack overflow lowers the limit by half the margin for the panic's
 * own checked calls (dx_stack_overflow): the limit the host set, and the
 * one it was lowered to, while it is. */
static uintptr_t dx_overflow_from, dx_overflow_low;

/* The limit the host set: under an overflow's panic, the one before it
 * was lowered, which the scrub and a host that goes on measure against. */
static uintptr_t dx_limit_set(void) {
	return dx_overflow_low != 0 && dx_stack_limit == dx_overflow_low ? dx_overflow_from : dx_stack_limit;
}

/* The stack scrub's floor (deox_core.h): above the limit by room for
 * the scrub's own frames, or 0 when the host set no limit. */
uintptr_t dx_scrub_floor(uintptr_t sp) {
	(void)sp;
	uintptr_t limit = dx_limit_set();
	return limit == 0 ? 0 : limit + 1024;
}

uintptr_t dx_scrub_low;
uintptr_t *dx_scrub_slot(void) { return &dx_scrub_low; }

/* ------------------------------------------------------------------ */
/* Memory. The host's free and realloc take the size of the block, which
 * the core's do not: each block carries it in a header of 16 bytes,
 * the alignment the core asks for. */

#define DX_FREE_HDR 16

static void *dx_free_block(void *p, size_t n) {
	if (p == NULL) return NULL;
	*(size_t *)p = n;
	return (char *)p + DX_FREE_HDR;
}

/* A test build's refusal (#1594): built with -DDX_TEST_ALLOC_FAIL=N,
 * the allocation numbered N from the start, counting from 0, and every
 * one after it, fail as a host's allocator out of memory does. No
 * build the driver makes defines the macro (TestAllocChecked). */
#ifdef DX_TEST_ALLOC_FAIL
static unsigned long dx_test_alloc_n;
#define DX_TEST_REFUSE() do { if (dx_test_alloc_n++ >= (unsigned long)(DX_TEST_ALLOC_FAIL)) return NULL; } while (0)
#else
#define DX_TEST_REFUSE() ((void)0)
#endif

void *dx_malloc(size_t n) {
	DX_TEST_REFUSE();
	if (n > (size_t)-1 - DX_FREE_HDR) return NULL;
	return dx_free_block(dx_host_alloc(n + DX_FREE_HDR, DX_FREE_HDR), n);
}

void *dx_calloc(size_t count, size_t n) {
	if (n != 0 && count > ((size_t)-1 - DX_FREE_HDR) / n) return NULL;
	size_t total = count * n;
	char *p = dx_malloc(total);
	if (p != NULL) __builtin_memset(p, 0, total);
	return p;
}

void *dx_realloc(void *old, size_t n) {
	if (old == NULL) return dx_malloc(n);
	DX_TEST_REFUSE();
	if (n > (size_t)-1 - DX_FREE_HDR) return NULL;
	char *base = (char *)old - DX_FREE_HDR;
	size_t was = *(size_t *)base;
	return dx_free_block(dx_host_realloc(base, was + DX_FREE_HDR, n + DX_FREE_HDR, DX_FREE_HDR), n);
}

/* The IR's allocation that cannot fail quietly (#1594), as the hosted
 * runtime's: a closure's environment. */
void *dx_xmalloc_ext(size_t n) { return dx_xmalloc(n); }

void dx_free(void *p) {
	if (p == NULL) return;
	char *base = (char *)p - DX_FREE_HDR;
	dx_host_free(base, *(size_t *)base + DX_FREE_HDR);
}

/* A C compiler calls these even under -ffreestanding, for a struct
 * copy or a zeroed array. They are weak, for a host that has its own,
 * and written a byte at a time through volatile so that the compiler
 * does not turn their loops back into calls of themselves. */
__attribute__((weak)) void *memcpy(void *dst, const void *src, size_t n) {
	volatile unsigned char *d = dst;
	const unsigned char *s = src;
	for (size_t i = 0; i < n; i++) d[i] = s[i];
	return dst;
}

__attribute__((weak)) void *memmove(void *dst, const void *src, size_t n) {
	volatile unsigned char *d = dst;
	const unsigned char *s = src;
	if (d < s) {
		for (size_t i = 0; i < n; i++) d[i] = s[i];
	} else {
		for (size_t i = n; i > 0; i--) d[i - 1] = s[i - 1];
	}
	return dst;
}

__attribute__((weak)) void *memset(void *dst, int c, size_t n) {
	volatile unsigned char *d = dst;
	for (size_t i = 0; i < n; i++) d[i] = (unsigned char)c;
	return dst;
}

#if defined(__ARM_EABI__)
/* The ARM EABI's names for the same, which clang calls on arm; a C
 * library has them, libgcc does not. __aeabi_memset takes the length
 * before the byte. */
__attribute__((weak)) void __aeabi_memcpy(void *dst, const void *src, size_t n) { memcpy(dst, src, n); }
__attribute__((weak)) void __aeabi_memcpy4(void *dst, const void *src, size_t n) { memcpy(dst, src, n); }
__attribute__((weak)) void __aeabi_memcpy8(void *dst, const void *src, size_t n) { memcpy(dst, src, n); }
__attribute__((weak)) void __aeabi_memmove(void *dst, const void *src, size_t n) { memmove(dst, src, n); }
__attribute__((weak)) void __aeabi_memmove4(void *dst, const void *src, size_t n) { memmove(dst, src, n); }
__attribute__((weak)) void __aeabi_memmove8(void *dst, const void *src, size_t n) { memmove(dst, src, n); }
__attribute__((weak)) void __aeabi_memset(void *dst, size_t n, int c) { memset(dst, c, n); }
__attribute__((weak)) void __aeabi_memset4(void *dst, size_t n, int c) { memset(dst, c, n); }
__attribute__((weak)) void __aeabi_memset8(void *dst, size_t n, int c) { memset(dst, c, n); }
__attribute__((weak)) void __aeabi_memclr(void *dst, size_t n) { memset(dst, 0, n); }
__attribute__((weak)) void __aeabi_memclr4(void *dst, size_t n) { memset(dst, 0, n); }
__attribute__((weak)) void __aeabi_memclr8(void *dst, size_t n) { memset(dst, 0, n); }
#endif

__attribute__((weak)) int memcmp(const void *a, const void *b, size_t n) {
	const volatile unsigned char *x = a;
	const unsigned char *y = b;
	for (size_t i = 0; i < n; i++) {
		if (x[i] != y[i]) return x[i] < y[i] ? -1 : 1;
	}
	return 0;
}

__attribute__((weak)) void *memchr(const void *p, int c, size_t n) {
	const volatile unsigned char *s = p;
	for (size_t i = 0; i < n; i++) {
		if (s[i] == (unsigned char)c) return (void *)(s + i);
	}
	return NULL;
}

__attribute__((weak)) size_t strlen(const char *s) {
	const volatile char *p = s;
	size_t n = 0;
	while (p[n] != 0) n++;
	return n;
}

/* ------------------------------------------------------------------ */
/* Panics. Every frame's cleanup runs, innermost first, as in a hosted
 * build (SPEC §2.8); then the host has the message. There is no trace:
 * a host that wants one walks the frame pointers itself. */

/* The innermost frame's cleanup; a task switch saves it (deox_tasks.c). */
dx_pad *dx_pads;
/* What the cycle collector and a cell's release keep for one context:
 * the program's first, the host's, here; each other context's made the
 * first time it is switched to, and kept in its Context from then on
 * (dx_context_switch). An interrupt that switches in the middle of a
 * root's push or a cell's release leaves the other context's own. */
typedef struct dx_ctx_state {
	dx_roots roots;
	dx_cells *cells;
	dx_drops drops;
	/* The mutexes held through lock and get (deox_free.h, #2105): a
	 * struct by its tag, which only a WebAssembly build defines. */
	struct dx_mutex *held;
} dx_ctx_state;
static dx_ctx_state dx_state_of_host = { { NULL, 0, 0, 64, false }, NULL };
static dx_ctx_state *dx_state_cur = &dx_state_of_host;
dx_cells **dx_cells_slot = &dx_state_of_host.cells;
struct dx_mutex **dx_held_slot = &dx_state_of_host.held;
dx_drops *dx_drops_cur = &dx_state_of_host.drops;

dx_roots *dx_roots_cur = &dx_state_of_host.roots;

dx_roots *dx_current_roots(void) { return dx_roots_cur; }
dx_roots *dx_host_roots(void) { return &dx_state_of_host.roots; }
dx_drops *dx_host_drops(void) { return &dx_state_of_host.drops; }
dx_cells **dx_host_cells(void) { return &dx_state_of_host.cells; }
struct dx_mutex **dx_host_held(void) { return &dx_state_of_host.held; }

/* The walk of the held list (#2105): deox_tasks.c's, set by the first
 * mutex made (dx_mutex_init), so that a program that makes none, a page
 * that never locks, and a build with no tasks' runtime, links no walk.
 * Its list is empty then. */
void (*dx_held_walk)(const char *msg, size_t len);

void dx_pad_push(dx_pad *p) {
	p->prev = dx_pads;
	dx_pads = p;
}

void dx_pad_pop(void) { dx_pads = dx_pads->prev; }

/* What the runtime keeps for the stack that is running
 * (docs/freestanding.md, "Contexts: what follows a stack"): the bound
 * its functions check their stack against (dx_stack_limit), the
 * innermost frame's cleanup a panic would run (dx_pads), and how far
 * down a secret has been (dx_scrub_low). A program that switches stacks
 * keeps one per stack and calls dx_context_switch around its own switch
 * of the registers. Each word is 64 bits whatever the target's, the
 * layout of std/runtime's Context, which is where the generated code
 * has its declaration from: none is in deox_free.h, where it would be a
 * second, of another struct type. Unchecked and with no frame to clean
 * up, it may be called from an interrupt entry written in assembly,
 * between saving one context's registers and loading the other's.
 * Left behind, the words would have a switch check the new stack
 * against the old one's limit, a panic run the cleanups of frames live
 * on the other stack, and the scrub wipe toward a mark on the other
 * stack, or not far enough. */
typedef struct dx_context {
	uint64_t words;
	uint64_t limit;
	uint64_t pads;
	uint64_t scrub;
	uint64_t state;
} dx_context;
/* The words of a Context, its first word, as the std that made it
 * wrote it (std/runtime/context_none.dx): one made for a runtime of
 * another layout is refused, not read past. */
#define DX_CONTEXT_WORDS 5
void dx_context_switch(dx_context *save, const dx_context *load);
void dx_context_switch_irq(dx_context *save, const dx_context *load);
__attribute__((noreturn)) void dx_panic_interrupt(const char *msg, uint32_t len);
/* The message a Context of another layout is refused with, into msg;
 * its length. */
static size_t dx_context_refused_msg(char *msg, uint64_t words) {
	static const char head[] = "a runtime.Context made for another runtime: ";
	static const char tail[] = " words, want 5";
	/* Two digits, by subtraction: a 32-bit core without a divider
	 * links no libgcc for a division (docs/microcontrollers.md). */
	unsigned w = words > 99 ? 99 : (unsigned)words, tens = 0;
	while (w >= 10) w -= 10, tens++;
	char *d = msg;
	for (const char *p = head; *p; p++) *d++ = *p;
	if (tens > 0) *d++ = (char)('0' + tens);
	*d++ = (char)('0' + w);
	for (const char *p = tail; *p; p++) *d++ = *p;
	*d = 0;
	return (size_t)(d - msg);
}
#define DX_CONTEXT_REFUSED_BYTES (sizeof "a runtime.Context made for another runtime: " + 3 + sizeof " words, want 5")
static __attribute__((noreturn, noinline)) void dx_context_refused(uint64_t words) {
	char msg[DX_CONTEXT_REFUSED_BYTES];
	dx_context_refused_msg(msg, words);
	dx_panic_cstr(msg);
}
/* From an interrupt's entry, on the interrupt's stack: not unwound
 * there (dx_panic_interrupt). */
static __attribute__((noreturn, noinline)) void dx_context_refused_irq(uint64_t words) {
	char msg[DX_CONTEXT_REFUSED_BYTES];
	size_t n = dx_context_refused_msg(msg, words);
	dx_panic_interrupt(msg, (uint32_t)n);
}
static __attribute__((noreturn, noinline)) void dx_context_oom_irq(void) {
	static const char msg[] = "out of memory";
	dx_panic_interrupt(msg, (uint32_t)(sizeof msg - 1));
}
static __attribute__((noreturn, noinline)) void dx_context_oom(void) {
	dx_panic_cstr("out of memory");
}
/* The switch, twice: dx_context_switch for a host's own code, and
 * dx_context_switch_irq for an interrupt's entry (std/runtime/switch),
 * whose panics, a Context of another layout or no memory for a
 * context's first state, are told at once and not unwound
 * (dx_panic_interrupt, #2447). Written once, so that neither has the
 * other's way out, whatever the optimiser folds. */
#define DX_CONTEXT_SWITCH(name, refused, oom) \
void name(dx_context *save, const dx_context *load) { \
	if (__builtin_expect(save->words != DX_CONTEXT_WORDS, 0)) refused(save->words); \
	if (__builtin_expect(load->words != DX_CONTEXT_WORDS, 0)) refused(load->words); \
	uint64_t limit = load->limit, pads = load->pads, scrub = load->scrub, state = load->state; \
	save->limit = dx_stack_limit; \
	save->pads = (uintptr_t)dx_pads; \
	save->scrub = dx_scrub_low; \
	save->state = (uintptr_t)dx_state_cur; \
	dx_ctx_state *next = (dx_ctx_state *)(uintptr_t)state; \
	if (next == NULL) { \
		/* Its first time, for a Context runtime.stack_context did not \
		 * make: a collector's and a release's own, which the next save \
		 * keeps in it. */ \
		next = dx_calloc(1, sizeof *next); \
		if (next == NULL) oom(); \
		next->roots.threshold = 64; \
	} \
	dx_stack_limit = (uintptr_t)limit; \
	dx_pads = (dx_pad *)(uintptr_t)pads; \
	dx_scrub_low = (uintptr_t)scrub; \
	dx_state_cur = next; \
	dx_cells_slot = &next->cells; \
	dx_held_slot = &next->held; \
	dx_drops_cur = &next->drops; \
	dx_roots_cur = &next->roots; \
}
DX_CONTEXT_SWITCH(dx_context_switch, dx_context_refused, dx_context_oom)
DX_CONTEXT_SWITCH(dx_context_switch_irq, dx_context_refused_irq, dx_context_oom_irq)

/* A context's roots and cell list, made ahead of its first switch by
 * runtime.stack_context, so that the switch, which may be an interrupt
 * entry's, allocates nothing then; a Context made without them gets
 * them at its first switch. */
uint64_t dx_context_state(void);
uint64_t dx_context_state(void) {
	dx_ctx_state *st = dx_calloc(1, sizeof *st);
	if (st == NULL) dx_panic_cstr("out of memory");
	st->roots.threshold = 64;
	return (uintptr_t)st;
}

/* The runtime's margin under a checked frame (DX_STACK_MARGIN), for
 * std's runtime.stack_context, which refuses a stack no larger. */
uint64_t dx_context_margin(void);
uint64_t dx_context_margin(void) { return DX_STACK_MARGIN; }

/* A panic runs every frame's cleanup before the host is told, as a
 * hosted one does (SPEC §2.8). A host for which that is wrong, a kernel
 * whose cleanups take locks the failed code may hold, builds with
 * -DDX_PANIC_NO_CLEANUP through $DEOX_CFLAGS: the host is told at once,
 * with every frame as the panic found it. */
static void dx_unwind(const char *msg, size_t len) {
	/* The mutexes the running task holds through lock and get, before
	 * any cleanup and with none too: poisoned with the panic's message
	 * and released (#2105). They are runtime state, not the frames',
	 * and a host that goes on finds them refusing with that message,
	 * where they would stay locked for good. */
	if (dx_held_walk != NULL) dx_held_walk(msg, len);
	/* How deep the panic's frames go, and on which stack, for a host
	 * that goes on and calls dx_panic_scrub: here, or the scrub's mark
	 * where it is deeper. The cleanups below run deeper still, but each
	 * function among them that holds a secret marks the stack and, the
	 * mark being cleared here, scrubs it in full when it returns, so
	 * what they leave below this depth holds none. */
	uintptr_t sp = DX_SP();
	dx_panic_low = dx_scrub_low != 0 && dx_scrub_low < sp ? dx_scrub_low : sp;
	dx_panic_limit = dx_limit_set();
	/* The scrub's mark, which an entry the panic left set, in a frame
	 * that will not return: a cleanup, or a host that goes on, finds no
	 * entry active, so a closure's entry scrubs for itself
	 * (DX_SCRUB_HELD). */
	dx_scrub_low = 0;
#if defined(DX_PANIC_NO_CLEANUP)
	/* The frames are left as they are, the list of drops that wait too,
	 * but not its head, which points into one of them (#1677), and a
	 * release's list of cells likewise (#2078). */
	dx_drop_abandoned();
	dx_cells_abandoned();
	/* A collection a member's drop panicked in is over, for a host that
	 * goes on (#2112): its pad runs no more than the others do. */
	dx_collect_unwound(NULL);
	return;
#endif
	dx_drop_unwound();
	/* A release the panic left: the cells it had queued are dropped, and
	 * its list, on a frame that will not return, let go (#2078, #2101). */
	dx_cells_unwound();
	/* A collection a member's drop panicked in is over (#2112), unless
	 * its pad, run below, drops the rest first (#2121). */
	dx_collect_unwound(dx_pads);
	while (dx_pads != NULL) {
		dx_pad *p = dx_pads;
		dx_pads = p->prev;
		p->fn(p->frame);
	}
}

char dx_panic_unwinding[256];
size_t dx_panic_unwinding_len;

/* Keeps the first panic's message while its cleanups run: copied, since
 * a cleanup may free the string it was in. */
static void dx_note_panic(const char *msg, size_t len) {
	if (dx_panic_unwinding_len > 0) return;
	if (len > sizeof dx_panic_unwinding) len = sizeof dx_panic_unwinding;
	__builtin_memcpy(dx_panic_unwinding, msg, len);
	dx_panic_unwinding_len = len;
}

/* Under WASI the message is said before the cleanups (deox_wasi.c). */
#if defined(DX_WASI)
#define DX_PANIC_SAY(msg, len) dx_host_panic_say(msg, len)
#else
#define DX_PANIC_SAY(msg, len) ((void)0)
#endif

/* How many handlers an interrupt's entry is running on a stack of its
 * own, between dx_interrupt_enter and dx_interrupt_leave (#2447): a
 * handler written in deox, whose checks then see that stack's limit.
 * While it is above 0, a panic tells the host at once and does not
 * unwind (dx_panic_interrupt): the interrupted code's cleanups, drops,
 * cells and held mutexes are on its own stack and in its own state, not
 * the handler's. The panic sets it back to 0: the handler it ends, and
 * every one it interrupted, never reach their dx_interrupt_leave, and a
 * host that goes on (after_panic) is out of every interrupt, where a
 * panic unwinds again. A handler that lets interrupts in again and is
 * interrupted nests: each enter's limit goes to its own leave, innermost
 * first, and each interrupt stack holds the margin under its handler. */
static volatile uint32_t dx_interrupt_depth;

/* For an interrupt's entry, on the stack of its own whose lowest
 * address is low, sized for the margin and the handler: makes low the
 * limit the handler's checks see, and returns the limit it replaced,
 * for dx_interrupt_leave. A u64 each, one register on a 64-bit core,
 * a pair (r0 and r1, a0 and a1) on a 32-bit one. */
uint64_t dx_interrupt_enter(uint64_t low);
uint64_t dx_interrupt_enter(uint64_t low) {
	uint64_t limit = (uint64_t)dx_stack_limit;
	dx_stack_limit = (uintptr_t)low;
	dx_interrupt_depth++;
	return limit;
}

/* The handler has returned: the interrupted code's limit, as
 * dx_interrupt_enter returned it, is put back. */
void dx_interrupt_leave(uint64_t limit);
void dx_interrupt_leave(uint64_t limit) {
	dx_interrupt_depth--;
	dx_stack_limit = (uintptr_t)limit;
}

/* A panic between the two: to dx_panic_interrupt, the count back to 0.
 * Not on wasm, which has no interrupt entry to call the pair: a page
 * would carry dx_panic_interrupt and what it calls for nothing
 * (TestUIChildTypeBudget, #2470's dispatch). */
#if defined(__wasm__)
#define DX_INTERRUPT_ROUTE(msg, len) ((void)0)
#else
#define DX_INTERRUPT_ROUTE(msg, len) \
	do { \
		if (dx_interrupt_depth != 0) { \
			dx_interrupt_depth = 0; \
			dx_panic_interrupt((msg), (uint32_t)(len)); \
		} \
	} while (0)
#endif

__attribute__((noreturn)) void dx_panic(dx_string msg) {
	DX_INTERRUPT_ROUTE(dx_str_data(msg), msg.len);
	DX_PANIC_MASK();
	DX_PANIC_SAY(dx_str_data(msg), msg.len);
	dx_note_panic(dx_str_data(msg), msg.len);
	dx_unwind(dx_str_data(msg), msg.len);
	dx_panic_unwinding_len = 0;
	dx_host_panic(dx_str_data(msg), msg.len);
}

__attribute__((noreturn)) void dx_panic_cstr(const char *msg) {
	DX_INTERRUPT_ROUTE(msg, __builtin_strlen(msg));
	DX_PANIC_MASK();
	DX_PANIC_SAY(msg, __builtin_strlen(msg));
	dx_note_panic(msg, __builtin_strlen(msg));
	dx_unwind(msg, __builtin_strlen(msg));
	dx_panic_unwinding_len = 0;
	dx_host_panic(msg, __builtin_strlen(msg));
}

/* The stacks an interrupt-time panic zeroes (deox_free.h, #2447): a
 * slot whose top is 0 is free. Changed from the program's own context,
 * the switch's timer running or not (switch.release), and read by
 * dx_panic_interrupt, which may interrupt a change at any store. So top
 * is the slot's publish word (rename's review of #2502): a slot is
 * filled by dx_wipe_slot_fill alone, low, a compiler barrier, then top,
 * each store volatile; and emptied by one store, top's 0, its low left
 * as it was, unread until the slot is filled again. The interrupt, on
 * the same core, sees either a free slot or a whole one, never top
 * with a stale or cleared low, which would zero from address 0, and
 * fails closed on an odd one (below). TestWipeSlotStoreOrder reads the
 * order of the two stores in the built objects. */
static volatile struct { uintptr_t low, top; } dx_wipe_stacks[DX_WIPE_STACKS];
#define DX_WIPE_BARRIER() __asm__ volatile("" ::: "memory")

/* The two stores that fill slot i, low before top: a function of its
 * own, so that its object holds the two and nothing else of the table's
 * (TestWipeSlotStoreOrder). */
void dx_wipe_slot_fill(int i, uintptr_t low, uintptr_t top);
__attribute__((noinline, used)) void dx_wipe_slot_fill(int i, uintptr_t low, uintptr_t top) {
	dx_wipe_stacks[i].low = low;
	DX_WIPE_BARRIER();
	dx_wipe_stacks[i].top = top;
}

int dx_stack_register(uint64_t low, uint64_t top) {
	int free_slot = -1;
	for (int i = 0; i < DX_WIPE_STACKS; i++) {
		if (dx_wipe_stacks[i].top != 0 && dx_wipe_stacks[i].low == (uintptr_t)low) {
			dx_wipe_stacks[i].top = (uintptr_t)top;
			return 1;
		}
		if (dx_wipe_stacks[i].top == 0 && free_slot < 0) free_slot = i;
	}
	if (free_slot < 0) return 0;
	dx_wipe_slot_fill(free_slot, (uintptr_t)low, (uintptr_t)top);
	return 1;
}

void dx_stack_unregister(uint64_t low) {
	for (int i = 0; i < DX_WIPE_STACKS; i++) {
		if (dx_wipe_stacks[i].top != 0 && dx_wipe_stacks[i].low == (uintptr_t)low) {
			dx_wipe_stacks[i].top = 0;
		}
	}
}

__attribute__((weak)) bool dx_host_stack_wipeable(uintptr_t *low, uintptr_t *top) {
	(void)low;
	(void)top;
	return false;
}

/* Zeroes the words of [low, top), or of [low, sp) where sp, the stack
 * pointer of the panic, lies in it: what is below sp there is no
 * frame's. Volatile stores, a word at a time, with no call: the loop
 * runs on the interrupt stack, under nothing but this function's
 * caller's frame, and a call would put a frame where it writes. */
__attribute__((always_inline)) static inline void dx_wipe_stack(uintptr_t low, uintptr_t top, uintptr_t sp) {
	uintptr_t hi = (sp >= low && sp < top) ? (sp & ~(uintptr_t)3) : top;
	for (uintptr_t p = (low + 3) & ~(uintptr_t)3; p + 4 <= hi; p += 4) *(volatile uint32_t *)p = 0;
}

/* The message of an interrupt-time panic, copied before the stacks are
 * zeroed, as it may lie in one of them: its first DX_IRQ_MSG bytes, and
 * what the panic adds, said in the message itself: that it was cut, and
 * how many of the table's slots it did not zero, their bounds out of
 * order (a low of 0, or not below its top). */
#define DX_IRQ_MSG 256
static char dx_irq_panic_msg[DX_IRQ_MSG + 96];

/* Appends the NUL-ended s to dx_irq_panic_msg at n, as room allows. */
__attribute__((always_inline)) static inline uint32_t dx_irq_msg_add(uint32_t n, const char *s) {
	while (*s && n < sizeof dx_irq_panic_msg) dx_irq_panic_msg[n++] = *s++;
	return n;
}

/* A panic taken inside an interrupt's handler, on the interrupt's own
 * stack (std/runtime/switch, #2447): the frames under the interrupted
 * code are on another stack, and its cleanups, its drops and a
 * collection are not run there, on a stack sized for the handler alone
 * (and where a collection's depth check would read the other stack's
 * limit). The host is told at once, as under -DDX_PANIC_NO_CLEANUP:
 * the interrupted context's frames are left as they are, a secret in
 * them included. dx_panic_low is the interrupt stack's, for a host that
 * goes on and scrubs. */
__attribute__((noreturn)) void dx_panic_interrupt(const char *msg, uint32_t len) {
	DX_PANIC_MASK();
	DX_PANIC_SAY(msg, (size_t)len);
	dx_note_panic(msg, (size_t)len);
	/* What a host that goes on finds (main's and asm's reviews): each
	 * piece of the runtime's state that dx_unwind leaves pointing at
	 * the frames, or set for them, let go here as it is there, since
	 * these frames are never unwound:
	 * - the mutexes the context holds, poisoned and released (#2105).
	 *   std/sync is not built for none, so none is held there and
	 *   dx_held_walk is NULL; called all the same;
	 * - dx_panic_low and dx_panic_limit, the interrupt stack's depth
	 *   and the limit the host set, for a scrub;
	 * - the scrub's mark, cleared;
	 * - the drops that wait, and a release's cells: their lists'
	 *   heads, in the frames, abandoned (#1677, #2078);
	 * - a collection under way, over (#2112). On a none target one
	 *   runs with interrupts masked (DX_COLLECT_ENTER), so none is;
	 * - the cleanups' chain, dx_pads, whose head is in the frames:
	 *   let go, where dx_unwind runs it, or the host's next panic, an
	 *   ordinary one, would run cleanups of frames it has written over
	 *   (TestFreestanding's irqpanicpads.dx);
	 * - the first panic's message, cleared below, so the next is told.
	 * Left as they are: the stack's limit, which a host that goes on
	 * sets again, as after any panic; interrupts, masked
	 * (DX_PANIC_MASK); the context's roots, cells and drops lists
	 * themselves, the interrupted context's, still current; and what
	 * the interrupt cut in the middle, which a panic at a call never
	 * does: a root's push, a reference count's update, a block of the
	 * host's allocator. A host that goes on after an interrupt's panic
	 * runs on that, and docs/freestanding.md says to start afresh. */
	if (dx_held_walk != NULL) dx_held_walk(msg, (size_t)len);
	dx_panic_low = DX_SP();
	dx_panic_limit = dx_limit_set();
	dx_scrub_low = 0;
	dx_drop_abandoned();
	dx_cells_abandoned();
	dx_collect_over();
	dx_pads = NULL;
	dx_panic_unwinding_len = 0;
	/* No context runs again: each one's stack is zeroed, the one the
	 * interrupt stopped and every other the switch started, their
	 * secret locals and saved registers with them; the program's own
	 * stack too where the host says dx_host_panic never returns into
	 * it; and the stack this runs on up to its stack pointer. The
	 * message first, which one of them may hold. A heap-held secret a
	 * drop would have wiped stays: no drop runs (docs/secrets.md). */
	uint32_t n = len < DX_IRQ_MSG ? len : DX_IRQ_MSG;
	for (uint32_t i = 0; i < n; i++) dx_irq_panic_msg[i] = msg[i];
	if (len > DX_IRQ_MSG) n = dx_irq_msg_add(n, " [cut at 256 bytes]");
	/* On a Cortex-M with an FPU, an interrupt from a context with live
	 * FP state reserves a lazy FP frame on that context's stack
	 * (FPCCR.LSPEN), which the first FP instruction in handler mode
	 * fills with the interrupted s0 to s15 and FPSCR: after the wipe,
	 * into a stack just zeroed, by the host's dx_host_panic (asm's,
	 * rename's and the leader's reviews of #2502). The pending save is
	 * cancelled, LSPACT cleared, so no FP instruction after this writes
	 * it; and the registers, which still hold the interrupted
	 * context's values, are zeroed, s0 to s31 and FPSCR, so that what
	 * the host's FP code finds there is 0, not the context's. The
	 * interrupted context's FP state is not saved anywhere: it never
	 * runs again. Only with the FPU on (CPACR's CP10): a host that
	 * never turns it on runs no FP instruction, so no lazy frame is
	 * pending and no register holds a context's value, and these
	 * instructions would fault (asm's review of #2502). FPCCR's write
	 * is in the block, before its barrier, so that no instruction the
	 * compiler schedules comes between them. The stack this runs on
	 * keeps its frames above sp: this function's, the handler's under
	 * it, and what the interrupt's entry saved there. */
#if defined(__ARM_ARCH_PROFILE) && __ARM_ARCH_PROFILE == 'M' && defined(__ARM_FP)
	if (((*(volatile uint32_t *)0xE000ED88u >> 20) & 3u) != 0)
		__asm__ volatile("ldr r1, =0xE000EF34\n\t"
			 "ldr r0, [r1]\n\t"
			 "bic r0, r0, #1\n\t"
			 "str r0, [r1]\n\t"
			 "dsb\n\tisb\n\t"
			 "movs r0, #0\n\t"
			 "vmsr fpscr, r0\n\t"
			 "vmov s0, r0\n\tvmov s1, r0\n\tvmov s2, r0\n\tvmov s3, r0\n\t"
			 "vmov s4, r0\n\tvmov s5, r0\n\tvmov s6, r0\n\tvmov s7, r0\n\t"
			 "vmov s8, r0\n\tvmov s9, r0\n\tvmov s10, r0\n\tvmov s11, r0\n\t"
			 "vmov s12, r0\n\tvmov s13, r0\n\tvmov s14, r0\n\tvmov s15, r0\n\t"
			 "vmov s16, r0\n\tvmov s17, r0\n\tvmov s18, r0\n\tvmov s19, r0\n\t"
			 "vmov s20, r0\n\tvmov s21, r0\n\tvmov s22, r0\n\tvmov s23, r0\n\t"
			 "vmov s24, r0\n\tvmov s25, r0\n\tvmov s26, r0\n\tvmov s27, r0\n\t"
			 "vmov s28, r0\n\tvmov s29, r0\n\tvmov s30, r0\n\tvmov s31, r0"
			 ::: "r0", "r1", "memory");
#endif
	uintptr_t sp = DX_SP();
	uint32_t odd = 0;
	for (int i = 0; i < DX_WIPE_STACKS; i++) {
		/* top before low, as the slot is published (above). A slot
		 * whose bounds are not in order fails closed: not zeroed, and
		 * said below (the leader's review of #2502). */
		uintptr_t top = dx_wipe_stacks[i].top;
		DX_WIPE_BARRIER();
		uintptr_t low = dx_wipe_stacks[i].low;
		if (top == 0) continue;
		if (low == 0 || low >= top) {
			odd++;
			continue;
		}
		dx_wipe_stack(low, top, sp);
	}
	uintptr_t mlow = 0, mtop = 0;
	if (dx_host_stack_wipeable(&mlow, &mtop)) {
		if (mlow != 0 && mlow < mtop) dx_wipe_stack(mlow, mtop, sp);
		else odd++;
	}
	if (odd != 0) {
		/* At most 17, said with no division: a core without one, the
		 * M0+, would call the compiler's helper. */
		char d[3] = {'1', (char)('0' + (odd >= 10 ? odd - 10 : odd)), 0};
		n = dx_irq_msg_add(n, " [");
		n = dx_irq_msg_add(n, odd < 10 ? d + 1 : d);
		n = dx_irq_msg_add(n, odd == 1 ? " stack not zeroed: its bounds out of order]" : " stacks not zeroed: their bounds out of order]");
	}
	dx_host_panic(dx_irq_panic_msg, (size_t)n);
}

/* A frame that would reach within the margin of the limit (#2358). A
 * function whose frame is over half the margin is split, its check made
 * before its frame exists (internal/framesplit), so the frame that
 * failed its check is at most half the margin below a frame that passed:
 * the stack pointer here is at least half the margin above the limit.
 * The limit is lowered by half the margin for the panic's way to the
 * host, whose hook may call checked deox code (a console written by a
 * deox function): without it that code found itself under the limit
 * again and re-entered here until it wrote below the stack. Checked code
 * on that way still keeps half the margin above the stack's end. A
 * second overflow, under the lowered limit, goes to the host's panic
 * with no check left. The scrub and a host that goes on see the limit
 * the host set (dx_limit_set). A host that goes on after the panic sets
 * its limit again, which ends the lowering: no code of the runtime runs
 * after dx_host_panic to do it (docs/freestanding.md, "Stacks";
 * TestFreestanding's stackagain.dx). */
__attribute__((noreturn)) void dx_stack_overflow(void) {
	/* Both straight paths to the host below leave every interrupt, as
	 * DX_INTERRUPT_ROUTE does (#2470's review). A host that goes on is
	 * then out of them, and its next panic unwinds. No path reaches
	 * either with the count set today: the first overflow's panic, in a
	 * handler, sets the count back before the host's hook can overflow
	 * again; an ordinary panic masks interrupts (DX_PANIC_MASK); and no
	 * handler's stack lies within half the margin of 0. The reset keeps
	 * that from resting on the order. */
	if (dx_overflow_low != 0 && dx_stack_limit == dx_overflow_low) {
		dx_stack_limit = 0;
		dx_interrupt_depth = 0;
		static const char again[] = "stack overflow while panicking for a stack overflow";
		dx_host_panic(again, sizeof again - 1);
	}
	if (dx_stack_limit != 0 && dx_stack_limit <= DX_STACK_MARGIN / 2) {
		/* A limit within half the margin of address 0 cannot be
		 * lowered: the panic's checked calls would come back here, so
		 * the host is told directly, as for a second overflow. No
		 * target deox builds for has a stack there (hosted systems map
		 * nothing, and the boards' RAM is far above it), so no test
		 * reaches it; it ends as the straight path above does. */
		dx_stack_limit = 0;
		dx_interrupt_depth = 0;
		static const char low[] = "stack overflow";
		dx_host_panic(low, sizeof low - 1);
	}
	if (dx_stack_limit != 0) {
		dx_overflow_from = dx_stack_limit;
		dx_overflow_low = dx_stack_limit - DX_STACK_MARGIN / 2;
		dx_stack_limit = dx_overflow_low;
	}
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

/* ------------------------------------------------------------------ */
/* println and eprintln: a line each, the newline included. print and
 * eprint: the text alone. */

static void dx_print_to(int fd, dx_string s, bool line) {
	dx_host_write(fd, dx_str_data(s), s.len);
	if (line) dx_host_write(fd, "\n", 1);
}

void dx_print(dx_string s) { dx_print_to(1, s, true); }
void dx_eprint(dx_string s) { dx_print_to(2, s, true); }
void dx_print_text(dx_string s) { dx_print_to(1, s, false); }
void dx_eprint_text(dx_string s) { dx_print_to(2, s, false); }

/* Floats to text and back, exactly, as glibc's printf and strtod. */
#if !defined(DX_GENERAL_REGS_ONLY)
#include "deox_float.c"
#include "deox_parse.c"

/* strtod in the C locale, held to consuming all of s. */
bool dx_rt_parse_float(dx_string s, dx_f64 *out) { return dx_parse_exact(s, out, false); }
#endif


void dx_rt_wipe(void *p, dx_size n) {
	volatile unsigned char *d = p;
	for (dx_size i = 0; i < n; i++) d[i] = 0;
}

/* amd64's cpuid answers at any privilege. arm64's ID_AA64ISAR0_EL1 is
 * readable at EL1 and above, but a freestanding program may run at EL0
 * under a host, where reading it traps, so the word there is zero: the
 * portable code (docs/hwcrypto.md). wasm32 has none of the features. */
uint64_t dx_cpu_probe(void) {
	return dx_cpu_x86();
}

__attribute__((weak)) const char *dx_rt_strerror(int code) {
	(void)code;
	return "error code from no system";
}

/* ------------------------------------------------------------------ */
/* The exact half of std/math, on the bits. Each is weak, for a host
 * that links a C math library. */

#if !defined(DX_GENERAL_REGS_ONLY)
typedef union { double f; uint64_t u; } dx_bits;

__attribute__((weak)) double fabs(double x) {
	dx_bits b = { x };
	b.u &= ~(UINT64_C(1) << 63);
	return b.f;
}

__attribute__((weak)) double copysign(double x, double y) {
	dx_bits b = { x }, s = { y };
	b.u = (b.u & ~(UINT64_C(1) << 63)) | (s.u & (UINT64_C(1) << 63));
	return b.f;
}

/* sqrt without a double-precision unit (a Cortex-M4, rv32imac), where
 * the compiler's own would call sqrt: the mantissa m, made even in its
 * exponent, shifted so that its root has 54 bits, root and remainder
 * found two bits at a time; the 54th bit and the remainder round to
 * nearest even. Correctly rounded, as the instructions are. */
static double dx_sqrt_bits(double x) {
	dx_bits b = { x };
	int e = (int)((b.u >> 52) & 0x7ff);
	if (e == 0x7ff || x <= 0) {
		if (x == 0 || x != x || (e == 0x7ff && !(b.u >> 63))) return x; /* 0, -0, NaN, +inf */
		dx_bits nan;
		nan.u = UINT64_C(0x7ff8000000000000);
		return nan.f;
	}
	uint64_t m = b.u & ((UINT64_C(1) << 52) - 1);
	if (e == 0) {
		while (!(m >> 52)) {
			m <<= 1;
			e--;
		}
		e++;
	} else {
		m |= UINT64_C(1) << 52;
	}
	e -= 1023;
	if (e & 1) {
		m <<= 1;
		e--;
	}
	/* N = m * 2^54, in [2^106, 2^108): its root q in [2^53, 2^54). */
	dx_w128 n = dx_w128_shl(dx_w128_of(m), 54);
	uint64_t q = 0, r = 0;
	for (int i = 63; i >= 0; i--) {
		uint64_t two = (i >= 32 ? n.hi >> (2 * (i - 32)) : n.lo >> (2 * i)) & 3;
		r = (r << 2) | two;
		uint64_t t = (q << 2) | 1;
		if (r >= t) {
			r -= t;
			q = (q << 1) | 1;
		} else {
			q <<= 1;
		}
	}
	uint64_t mant = q >> 1;
	if ((q & 1) && (r != 0 || (mant & 1))) mant++;
	int exp = e / 2;
	if (mant >> 53) {
		mant >>= 1;
		exp++;
	}
	dx_bits out;
	out.u = ((uint64_t)(exp + 1023) << 52) | (mant & ((UINT64_C(1) << 52) - 1));
	return out.f;
}

/* sqrt is one instruction where there is a double-precision unit,
 * correctly rounded. */
__attribute__((weak)) double sqrt(double x) {
#if defined(DX_SOFT_SQRT) /* the soft one everywhere, for its test */
	return dx_sqrt_bits(x);
#elif defined(__x86_64__)
	double r;
	__asm__("sqrtsd %1, %0" : "=x"(r) : "x"(x));
	return r;
#elif defined(__aarch64__)
	double r;
	__asm__("fsqrt %d0, %d1" : "=w"(r) : "w"(x));
	return r;
#elif defined(__riscv) && defined(__riscv_flen) && __riscv_flen >= 64
	double r;
	__asm__("fsqrt.d %0, %1" : "=f"(r) : "f"(x));
	return r;
#elif defined(__wasm__)
	return __builtin_sqrt(x); /* f64.sqrt */
#else
	return dx_sqrt_bits(x);
#endif
}

__attribute__((weak)) double trunc(double x) {
	dx_bits b = { x };
	int e = (int)((b.u >> 52) & 0x7ff) - 1023;
	if (e >= 52) return x; /* already an integer, an infinity or a NaN */
	if (e < 0) {
		b.u &= UINT64_C(1) << 63; /* a signed zero */
		return b.f;
	}
	b.u &= ~((UINT64_C(1) << (52 - e)) - 1);
	return b.f;
}

__attribute__((weak)) double floor(double x) {
	double t = trunc(x);
	return (t != x && x < 0) ? t - 1.0 : t;
}

__attribute__((weak)) double ceil(double x) {
	double t = trunc(x);
	return (t != x && x > 0) ? t + 1.0 : t;
}

/* Half away from zero, as C's round. */
__attribute__((weak)) double round(double x) {
	double t = trunc(x);
	double frac = fabs(x - t);
	if (frac >= 0.5) t += x < 0 ? -1.0 : 1.0;
	return t;
}

__attribute__((weak)) double fmin(double a, double b) {
	if (a != a) return b;
	if (b != b) return a;
	if (a == b) { /* -0 is the smaller zero */
		dx_bits x = { a };
		return (x.u >> 63) ? a : b;
	}
	return a < b ? a : b;
}

__attribute__((weak)) double fmax(double a, double b) {
	if (a != a) return b;
	if (b != b) return a;
	if (a == b) {
		dx_bits x = { a };
		return (x.u >> 63) ? b : a;
	}
	return a > b ? a : b;
}

/* x = m * 2^e with m in [2^52, 2^53), for a finite nonzero x. */
static int dx_fma_split(dx_bits b, uint64_t *m) {
	int e = (int)((b.u >> 52) & 0x7ff);
	uint64_t f = b.u & (UINT64_MAX >> 12);
	if (e == 0) {
		/* Subnormal: normalised by hand. */
		e = 1;
		while (!(f >> 52)) {
			f <<= 1;
			e--;
		}
	} else {
		f |= UINT64_C(1) << 52;
	}
	*m = f;
	return e - 1075;
}

/* x * y + z rounded once, to nearest even: the product is exact in 128
 * bits (two words, dx_w128), z is aligned with it (what is shifted out is kept as a sticky
 * bit, far below where the result rounds) and the sum is rounded as a
 * double is. */
__attribute__((weak)) double fma(double x, double y, double z) {
	dx_bits bx = { x }, by = { y }, bz = { z };
	int fx = ((bx.u >> 52) & 0x7ff) != 0x7ff && x == x, fy = ((by.u >> 52) & 0x7ff) != 0x7ff && y == y;
	if (!fx || !fy || x == 0 || y == 0) return x * y + z;
	if (((bz.u >> 52) & 0x7ff) == 0x7ff) return z;
	if (z == 0) return x * y;
	uint64_t mx, my, mz;
	int ep = dx_fma_split(bx, &mx) + dx_fma_split(by, &my) - 20;
	int ez = dx_fma_split(bz, &mz) - 73;
	dx_w128 p = dx_w128_shl(dx_w128_mul(mx, my), 20); /* in [2^124, 2^126) */
	dx_w128 q = dx_w128_shl(dx_w128_of(mz), 73);       /* in [2^125, 2^126) */
	int e = ep;
	if (ez > ep) {
		int d = ez - ep;
		p = d >= 128 ? dx_w128_of(1) : dx_w128_or(dx_w128_shr(p, d), dx_w128_of(!dx_w128_is_zero(dx_w128_and(p, dx_w128_mask(d)))));
		e = ez;
	} else if (ep > ez) {
		int d = ep - ez;
		q = d >= 128 ? dx_w128_of(1) : dx_w128_or(dx_w128_shr(q, d), dx_w128_of(!dx_w128_is_zero(dx_w128_and(q, dx_w128_mask(d)))));
	}
	uint64_t sp = (bx.u ^ by.u) >> 63, sz = bz.u >> 63, sign;
	dx_w128 r;
	if (sp == sz) {
		r = dx_w128_add(p, q);
		sign = sp;
	} else if (dx_w128_cmp(p, q) >= 0) {
		r = dx_w128_sub(p, q);
		sign = sp;
	} else {
		r = dx_w128_sub(q, p);
		sign = sz;
	}
	if (dx_w128_is_zero(r)) return 0.0; /* an exact cancellation is +0 */
	int t = dx_w128_bits(r) - 1;
	/* Keep 53 bits, or fewer where the result is subnormal. */
	int s = t - 52;
	if (e + s < -1074) s = -1074 - e;
	uint64_t m;
	if (s <= 0) {
		m = dx_w128_shl(r, -s).lo;
	} else {
		dx_w128 rem = dx_w128_and(r, dx_w128_mask(s));
		dx_w128 half = dx_w128_shl(dx_w128_of(1), s - 1);
		m = dx_w128_shr(r, s).lo;
		int c = dx_w128_cmp(rem, half);
		if (c > 0 || (c == 0 && (m & 1))) m++;
	}
	int e2 = e + s;
	if (m >> 53) {
		m >>= 1;
		e2++;
	}
	dx_bits out;
	if (e2 == -1074 && !(m >> 52)) {
		out.u = (sign << 63) | m; /* subnormal, or 2^52: the smallest normal */
	} else {
		int biased = e2 + 52 + 1023;
		if (biased >= 0x7ff) {
			out.u = (sign << 63) | (UINT64_C(0x7ff) << 52);
		} else {
			out.u = (sign << 63) | ((uint64_t)biased << 52) | (m & (UINT64_MAX >> 12));
		}
	}
	return out.f;
}

/* The remainder of a / b with a's sign, exact: the long division of the
 * two significands a bit at a time, as musl does it. */
__attribute__((weak)) double fmod(double a, double b) {
	dx_bits ux = { a }, uy = { b };
	int ex = (int)((ux.u >> 52) & 0x7ff), ey = (int)((uy.u >> 52) & 0x7ff);
	uint64_t sx = ux.u >> 63, uxi = ux.u;
	if ((uy.u << 1) == 0 || b != b || ex == 0x7ff) return (a * b) / (a * b);
	if ((uxi << 1) <= (uy.u << 1)) {
		if ((uxi << 1) == (uy.u << 1)) return 0 * a;
		return a;
	}
	if (!ex) {
		for (uint64_t i = uxi << 12; i >> 63 == 0; ex--, i <<= 1) {}
		uxi <<= -ex + 1;
	} else {
		uxi &= UINT64_MAX >> 12;
		uxi |= UINT64_C(1) << 52;
	}
	uint64_t uyi = uy.u;
	if (!ey) {
		for (uint64_t i = uyi << 12; i >> 63 == 0; ey--, i <<= 1) {}
		uyi <<= -ey + 1;
	} else {
		uyi &= UINT64_MAX >> 12;
		uyi |= UINT64_C(1) << 52;
	}
	for (; ex > ey; ex--) {
		uint64_t i = uxi - uyi;
		if (i >> 63 == 0) {
			if (i == 0) return 0 * a;
			uxi = i;
		}
		uxi <<= 1;
	}
	uint64_t i = uxi - uyi;
	if (i >> 63 == 0) {
		if (i == 0) return 0 * a;
		uxi = i;
	}
	for (; uxi >> 52 == 0; uxi <<= 1, ex--) {}
	if (ex > 0) {
		uxi -= UINT64_C(1) << 52;
		uxi |= (uint64_t)ex << 52;
	} else {
		uxi >>= -ex + 1;
	}
	uxi |= sx << 63;
	ux.u = uxi;
	return ux.f;
}
#endif /* DX_GENERAL_REGS_ONLY */

#if (defined(__riscv) && __riscv_xlen == 32) || defined(__arm__)
/* Atomics on rv32 and the Cortex-Ms (docs/microcontrollers.md, step 4).
 * A C compiler, and LLVM for the IR, call __atomic_*_N where the machine
 * has no instruction for the operation: an 8-byte one on every rv32,
 * which has no 64-bit AMO, and on every Cortex-M, which has no LDREXD;
 * every size on an rv32 without the A extension, such as the
 * ESP32-C3's rv32imc, and on ARMv6-M, the Cortex-M0+'s, which has no
 * LDREX. Each is a plain load and store in a critical section, which is
 * atomic on a single core. They are defined under their libatomic
 * names through asm labels, since C may not define a builtin's name,
 * and their order arguments are ignored: the section orders
 * everything. */
#if defined(__riscv)
__attribute__((weak)) uintptr_t dx_host_critical_enter(void) {
	uintptr_t saved;
	__asm__ volatile("csrrci %0, mstatus, 8" : "=r"(saved) : : "memory");
	return saved;
}

__attribute__((weak)) void dx_host_critical_exit(uintptr_t saved) {
	if (saved & 8) __asm__ volatile("csrsi mstatus, 8" : : : "memory");
}
#else
/* PRIMASK masks every interrupt of configurable priority: saved, then
 * set, then put back as it was. */
__attribute__((weak)) uintptr_t dx_host_critical_enter(void) {
	uintptr_t saved;
	__asm__ volatile("mrs %0, primask\n\tcpsid i" : "=r"(saved) : : "memory");
	return saved;
}

__attribute__((weak)) void dx_host_critical_exit(uintptr_t saved) {
	__asm__ volatile("msr primask, %0" : : "r"(saved) : "memory");
}
#endif

#define DX_ATOMIC_RMW(N, T, NAME, EXPR) \
	T dx_atomic_##NAME##_##N(volatile void *p, T v, int order) __asm__("__atomic_" #NAME "_" #N); \
	T dx_atomic_##NAME##_##N(volatile void *p, T v, int order) { \
		(void)order; \
		uintptr_t s = dx_host_critical_enter(); \
		T old = *(volatile T *)p; \
		*(volatile T *)p = (T)(EXPR); \
		dx_host_critical_exit(s); \
		return old; \
	}

#define DX_ATOMIC_N(N, T) \
	T dx_atomic_load_##N(const volatile void *p, int order) __asm__("__atomic_load_" #N); \
	T dx_atomic_load_##N(const volatile void *p, int order) { \
		(void)order; \
		uintptr_t s = dx_host_critical_enter(); \
		T v = *(const volatile T *)p; \
		dx_host_critical_exit(s); \
		return v; \
	} \
	void dx_atomic_store_##N(volatile void *p, T v, int order) __asm__("__atomic_store_" #N); \
	void dx_atomic_store_##N(volatile void *p, T v, int order) { \
		(void)order; \
		uintptr_t s = dx_host_critical_enter(); \
		*(volatile T *)p = v; \
		dx_host_critical_exit(s); \
	} \
	bool dx_atomic_cas_##N(volatile void *p, void *expected, T desired, int ok, int fail) __asm__("__atomic_compare_exchange_" #N); \
	bool dx_atomic_cas_##N(volatile void *p, void *expected, T desired, int ok, int fail) { \
		(void)ok, (void)fail; \
		uintptr_t s = dx_host_critical_enter(); \
		T cur = *(volatile T *)p; \
		bool same = cur == *(T *)expected; \
		if (same) \
			*(volatile T *)p = desired; \
		else \
			*(T *)expected = cur; \
		dx_host_critical_exit(s); \
		return same; \
	} \
	DX_ATOMIC_RMW(N, T, exchange, v) \
	DX_ATOMIC_RMW(N, T, fetch_add, old + v) \
	DX_ATOMIC_RMW(N, T, fetch_sub, old - v) \
	DX_ATOMIC_RMW(N, T, fetch_and, old & v) \
	DX_ATOMIC_RMW(N, T, fetch_or, old | v) \
	DX_ATOMIC_RMW(N, T, fetch_xor, old ^ v) \
	DX_ATOMIC_RMW(N, T, fetch_nand, ~(old & v))

DX_ATOMIC_N(8, uint64_t)
#if (defined(__riscv) && !defined(__riscv_atomic)) || (defined(__arm__) && !defined(__ARM_FEATURE_LDREX))
DX_ATOMIC_N(1, uint8_t)
DX_ATOMIC_N(2, uint16_t)
DX_ATOMIC_N(4, uint32_t)
#endif
#endif
