/* A board host for a Cortex-M core on its qemu machine: the vector
 * table, the reset handler, and the hooks of deox_free.h, which write
 * and exit through Arm semihosting (a BKPT 0xAB that the debugger, here
 * qemu, serves). Freestanding: no C library. */
typedef __SIZE_TYPE__ size_t;
typedef __UINTPTR_TYPE__ uintptr_t;
typedef __UINT32_TYPE__ uint32_t;

extern char _data_start[], _data_end[], _data_load[], _bss_start[], _bss_end[];
extern char _heap_start[], _heap_end[], _stack_top[], _stack_bottom[];
extern uintptr_t dx_stack_limit;
void dx_start(void);

/* Semihosting's operations, and SYS_EXIT's reasons: an application's
 * exit, which qemu ends with status 0, and a run-time error, 1. */
#define SYS_WRITEC 0x03
#define SYS_WRITE0 0x04
#define SYS_EXIT 0x18
#define ADP_STOPPED_APPLICATION_EXIT 0x20026
#define ADP_STOPPED_RUNTIME_ERROR 0x20023

static uintptr_t semihost(uintptr_t op, uintptr_t arg) {
	register uintptr_t r0 __asm__("r0") = op;
	register uintptr_t r1 __asm__("r1") = arg;
	__asm__ volatile("bkpt 0xab" : "+r"(r0) : "r"(r1) : "memory");
	return r0;
}

__attribute__((noreturn)) static void board_exit(int status) {
	semihost(SYS_EXIT, status == 0 ? ADP_STOPPED_APPLICATION_EXIT : ADP_STOPPED_RUNTIME_ERROR);
	for (;;) __asm__ volatile("wfi");
}

/* In pieces of 64 bytes, each with a NUL after it for SYS_WRITE0; a NUL
 * of the text goes by SYS_WRITEC. Both write to qemu's console. */
void dx_host_write(int fd, const char *p, size_t len) {
	(void)fd;
	char buf[65];
	while (len > 0) {
		if (*p == 0) {
			semihost(SYS_WRITEC, (uintptr_t)p);
			p++, len--;
			continue;
		}
		size_t n = 0;
		while (n < len && n < 64 && p[n] != 0) {
			buf[n] = p[n];
			n++;
		}
		buf[n] = 0;
		semihost(SYS_WRITE0, (uintptr_t)buf);
		p += n, len -= n;
	}
}

/* A bump allocator over what ram leaves between the program's data and
 * its stack: free gives nothing back. */
static char *heap_next = _heap_start;

/* In the runtime's critical section: a program whose stacks an
 * interrupt switches may be in here from two contexts at once
 * (docs/freestanding.md, "Contexts"). */
uintptr_t dx_host_critical_enter(void);
void dx_host_critical_exit(uintptr_t saved);

void *dx_host_alloc(size_t size, size_t align) {
	uintptr_t s = dx_host_critical_enter();
	uintptr_t p = ((uintptr_t)heap_next + align - 1) & ~(uintptr_t)(align - 1);
	if (p + size < p || p + size > (uintptr_t)_heap_end) {
		dx_host_critical_exit(s);
		return 0;
	}
	heap_next = (char *)(p + size);
	dx_host_critical_exit(s);
	return (void *)p;
}

void dx_host_free(void *p, size_t size) { (void)p, (void)size; }

void *dx_host_realloc(void *p, size_t old, size_t size, size_t align) {
	char *q = dx_host_alloc(size, align);
	if (q != 0 && p != 0) {
		const char *s = p;
		for (size_t i = 0; i < old && i < size; i++) q[i] = s[i];
	}
	return q;
}

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	dx_host_write(2, "panic: ", 7);
	dx_host_write(2, msg, len);
	dx_host_write(2, "\n", 1);
	board_exit(2);
}

/* The program's own stack, which an interrupt-time panic may zero
 * (deox_free.h, #2447): dx_host_panic above never returns into it. */
_Bool dx_host_stack_wipeable(uintptr_t *low, uintptr_t *top) {
	*low = (uintptr_t)_stack_bottom;
	*top = (uintptr_t)_stack_top;
	return 1;
}

/* A fault the program did not expect: said, then a run-time error. */
__attribute__((noreturn)) static void board_fault(void) {
	dx_host_write(2, "fault\n", 6);
	board_exit(2);
}

/* After reset: the floating-point unit on, where there is one and the
 * code uses it (CPACR, CP10 and CP11 in full); .data copied from its
 * image in flash and .bss zeroed; the stack's limit given to the
 * runtime; then the program, whose return is the application's exit. */
__attribute__((noreturn)) void board_reset(void) {
#if defined(__ARM_FP)
	*(volatile uint32_t *)0xE000ED88u |= 0xFu << 20;
	__asm__ volatile("dsb\n\tisb" : : : "memory");
#endif
	for (char *d = _data_start, *s = _data_load; d < _data_end;) *(volatile char *)d++ = *s++;
	for (char *p = _bss_start; p < _bss_end; p++) *(volatile char *)p = 0;
	dx_stack_limit = (uintptr_t)_stack_bottom;
	dx_start();
	board_exit(0);
}

/* PendSV and SysTick, the two exceptions a program may take for its
 * own: one that defines PendSV_Handler or SysTick_Handler, in C's
 * names for them, has its function in the table, and one that does not
 * has the fault. */
__attribute__((weak, noreturn)) void PendSV_Handler(void) { board_fault(); }
__attribute__((weak, noreturn)) void SysTick_Handler(void) { board_fault(); }

/* The vector table: the initial stack pointer, then reset, NMI,
 * HardFault and the system exceptions of ARMv6-M and ARMv8-M, which
 * end in board_fault but for the two above. No interrupt is enabled,
 * so none has a vector. */
__attribute__((section(".vectors"), used)) void *const board_vectors[16] = {
	_stack_top,
	board_reset,
	board_fault, board_fault, board_fault, board_fault, board_fault, board_fault,
	0, 0, 0,
	board_fault, board_fault, 0,
	PendSV_Handler, SysTick_Handler,
};
