/* A board host for an ESP32 RISC-V chip: the program's entry after the
 * second-stage bootloader, and the hooks of deox_free.h over the chip's
 * RAM and UART0. Freestanding: no C library. The UART's figures are
 * defined above this text, from the chip's reference manual. */
typedef __SIZE_TYPE__ size_t;
typedef __UINTPTR_TYPE__ uintptr_t;
typedef __UINT32_TYPE__ uint32_t;

extern char _bss_start[], _bss_end[], _heap_start[], _heap_end[], _stack_top[], _stack_bottom[];
extern uintptr_t dx_stack_limit;
void dx_start(void);

#define REG(off) (*(volatile uint32_t *)(UART_BASE + (off)))

void dx_host_write(int fd, const char *p, size_t len) {
	(void)fd;
	for (size_t i = 0; i < len; i++) {
		/* Wait for room in the TX FIFO, then write the byte to it. */
		while (((REG(UART_STATUS_OFF) >> UART_TXCNT_SHIFT) & UART_TXCNT_MASK) >= UART_TXFIFO) {
		}
		REG(UART_FIFO_OFF) = (unsigned char)p[i];
	}
}

/* A bump allocator over what dram leaves between the program's data and
 * its stack: free gives nothing back. */
static char *heap_next = _heap_start;

void *dx_host_alloc(size_t size, size_t align) {
	uintptr_t p = ((uintptr_t)heap_next + align - 1) & ~(uintptr_t)(align - 1);
	if (p + size < p || p + size > (uintptr_t)_heap_end) return 0;
	heap_next = (char *)(p + size);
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
	for (;;) __asm__ volatile("wfi");
}

/* After the entry has set the stack: .bss zeroed (the bootloader loads
 * .data, and nothing of .bss), the stack's limit given to the runtime,
 * then the program. */
__attribute__((noreturn, used)) void board_main(void) {
	for (char *p = _bss_start; p < _bss_end; p++) *(volatile char *)p = 0;
	dx_stack_limit = (uintptr_t)_stack_bottom;
	dx_start();
	for (;;) __asm__ volatile("wfi");
}

/* The entry the bootloader jumps to, in iram: the stack, then C. No gp:
 * the link does not relax against it. */
__attribute__((section(".iram.entry"), naked, noreturn)) void _start(void) {
	__asm__ volatile("la sp, _stack_top\n\tcall board_main\n");
}
