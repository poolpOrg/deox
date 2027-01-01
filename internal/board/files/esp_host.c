/* A board host for an ESP32 RISC-V chip: the program's entry after the
 * second-stage bootloader, and the hooks of deox_free.h over the chip's
 * RAM and UART0. Freestanding: no C library. The UART's figures are
 * defined above this text, from the chip's reference manual. The same
 * host runs on qemu's riscv32 virt machine (board.Virt), with a 16550
 * for the UART (UART_16550) and a device whose write ends the machine
 * (EXIT_BASE), so that the chip's path runs on an emulated one. */
typedef __SIZE_TYPE__ size_t;
typedef __UINTPTR_TYPE__ uintptr_t;
typedef __UINT32_TYPE__ uint32_t;

extern char _bss_start[], _bss_end[], _heap_start[], _heap_end[], _stack_top[], _stack_bottom[];
extern uintptr_t dx_stack_limit;
void dx_start(void);

#if defined(UART_16550)
/* A 16550: the transmit holding register at 0, the line status register
 * at 5, whose bit 5 says the holding register is empty. */
#define REG8(off) (*(volatile unsigned char *)(UART_BASE + (off)))

void dx_host_write(int fd, const char *p, size_t len) {
	(void)fd;
	for (size_t i = 0; i < len; i++) {
		while ((REG8(5) & 0x20) == 0) {
		}
		REG8(0) = (unsigned char)p[i];
	}
}
#else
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
#endif

/* The program's end: on a chip, waiting for an interrupt that resets
 * it; where there is a device to end the machine, its pass for 0 and
 * its fail with the status otherwise (SiFive's test device, as qemu's
 * virt has it: 0x5555, and 0x3333 under the status). */
__attribute__((noreturn)) static void board_exit(int status) {
#if defined(EXIT_BASE)
	*(volatile uint32_t *)EXIT_BASE = status == 0 ? 0x5555u : ((uint32_t)status << 16) | 0x3333u;
#endif
	(void)status;
	for (;;) __asm__ volatile("wfi");
}

/* A bump allocator over what dram leaves between the program's data and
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
	board_exit(1);
}

/* The program's own stack, which an interrupt-time panic may zero
 * (deox_free.h, #2447): dx_host_panic above never returns into it. */
_Bool dx_host_stack_wipeable(uintptr_t *low, uintptr_t *top) {
	*low = (uintptr_t)_stack_bottom;
	*top = (uintptr_t)_stack_top;
	return 1;
}

/* After the entry has set the stack: .bss zeroed (the bootloader loads
 * .data, and nothing of .bss), the stack's limit given to the runtime,
 * then the program. */
__attribute__((noreturn, used)) void board_main(void) {
	for (char *p = _bss_start; p < _bss_end; p++) *(volatile char *)p = 0;
	dx_stack_limit = (uintptr_t)_stack_bottom;
	dx_start();
	board_exit(0);
}

/* The app descriptor, esp_app_desc_t, that the second-stage bootloader
 * and esptool read at the start of the image's first flash segment: 256
 * bytes, as esptool 5.7.0 reads them (cmds.py, _parse_app_info). The
 * image writer puts the ELF's SHA-256 into app_elf_sha256. No time or
 * date, so that the same program gives the same image. */
struct esp_app_desc {
	uint32_t magic_word, secure_version, reserv1[2];
	char version[32], project_name[32], time[16], date[16], idf_ver[32];
	unsigned char app_elf_sha256[32];
	unsigned short min_efuse_blk_rev_full, max_efuse_blk_rev_full;
	unsigned char mmu_page_size, reserv3[3];
	uint32_t reserv2[18];
};
_Static_assert(sizeof(struct esp_app_desc) == 256, "esp_app_desc_t is 256 bytes");
_Static_assert(__builtin_offsetof(struct esp_app_desc, app_elf_sha256) == 0x90, "the image writer patches the ELF's hash at 0x90");

__attribute__((section(".flash.appdesc"), used)) const struct esp_app_desc esp_app_desc = {
	.magic_word = 0xABCD5432u,
	.version = "1",
	.project_name = "deox",
	.max_efuse_blk_rev_full = 0xFFFF,
	.mmu_page_size = 16, /* log2 of the 64 KB block */
};

/* The entry the bootloader jumps to, in iram: the stack, then C. No gp:
 * the link does not relax against it. */
__attribute__((section(".iram.entry"), naked, noreturn)) void _start(void) {
	__asm__ volatile("la sp, _stack_top\n\tcall board_main\n");
}
