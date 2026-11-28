/* The C half of the kernels TestBoot boots (docs/freestanding.md, step
 * 5): the five hooks over a bump allocator and the serial driver the
 * deoxlang half exports, the initrd found where the boot loader says
 * it is, and a way out of qemu with a status. No C library. */
typedef unsigned long size_t;
typedef unsigned long uintptr_t;
typedef unsigned int u32;
typedef unsigned long long u64;

/* What the deoxlang half defines. */
void dx_start(void);
void uart_init(void);
void uart_putc(unsigned char c);
extern size_t initrd_base, initrd_len;
extern uintptr_t dx_stack_limit;

/* The boot code's stack, which the prologue check bounds. */
extern unsigned char boot_stack[];

#if defined(__x86_64__)
void port_out8(unsigned short port, unsigned char v) { __asm__ volatile("outb %0, %1" : : "a"(v), "Nd"(port)); }
unsigned char port_in8(unsigned short port) {
	unsigned char v;
	__asm__ volatile("inb %1, %0" : "=a"(v) : "Nd"(port));
	return v;
}

/* qemu's isa-debug-exit at 0xf4: qemu exits with (code << 1) | 1. */
__attribute__((noreturn)) static void quit(int code) {
	port_out8(0xf4, (unsigned char)code);
	for (;;) __asm__ volatile("cli; hlt");
}
#elif defined(__aarch64__)
/* Semihosting's SYS_EXIT_EXTENDED: qemu exits with the code. */
__attribute__((noreturn)) static void quit(int code) {
	static u64 block[2];
	block[0] = 0x20026; /* ADP_Stopped_ApplicationExit */
	block[1] = (u64)code;
	register u64 x0 __asm__("x0") = 0x20;
	register u64 x1 __asm__("x1") = (u64)block;
	__asm__ volatile("hlt #0xf000" : : "r"(x0), "r"(x1) : "memory");
	for (;;) __asm__ volatile("wfe");
}
#elif defined(__riscv)
/* The virt machine's SiFive test device: a failure ends qemu with the
 * code in the upper half, a pass with 0. */
__attribute__((noreturn)) static void quit(int code) {
	*(volatile u32 *)0x100000 = code == 0 ? 0x5555 : ((u32)code << 16) | 0x3333;
	for (;;) __asm__ volatile("wfi");
}
#endif

static void out(const char *p, size_t n) {
	for (size_t i = 0; i < n; i++) uart_putc((unsigned char)p[i]);
}

static _Alignas(16) unsigned char heap[32 << 20];
static size_t used;

void *dx_host_alloc(size_t size, size_t align) {
	size_t at = (used + align - 1) & ~(align - 1);
	if (at + size > sizeof heap) return 0;
	used = at + size;
	return heap + at;
}

void dx_host_free(void *p, size_t size) { (void)p; (void)size; }

void *dx_host_realloc(void *p, size_t old, size_t size, size_t align) {
	unsigned char *n = dx_host_alloc(size, align);
	if (n == 0) return 0;
	for (size_t i = 0; i < old && i < size; i++) n[i] = ((unsigned char *)p)[i];
	return n;
}

void dx_host_write(int fd, const char *p, size_t len) { (void)fd; out(p, len); }

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	out("panic: ", 7);
	out(msg, len);
	out("\n", 1);
	quit(3);
}

#if defined(__x86_64__)
/* Multiboot 1, as qemu's -kernel loads it, or 2, as GRUB does: either
 * way the first module is the initrd. */
static void find_initrd(u32 magic, u32 info) {
	if (magic == 0x2BADB002) {
		u32 *mbi = (u32 *)(uintptr_t)info;
		if ((mbi[0] & (1u << 3)) && mbi[5] > 0) {
			u32 *mod = (u32 *)(uintptr_t)mbi[6];
			initrd_base = mod[0];
			initrd_len = mod[1] - mod[0];
		}
	} else if (magic == 0x36D76289) {
		unsigned char *p = (unsigned char *)(uintptr_t)info + 8;
		for (;;) {
			u32 type = ((u32 *)p)[0], size = ((u32 *)p)[1];
			if (type == 0) break;
			if (type == 3) { /* a module */
				initrd_base = ((u32 *)p)[2];
				initrd_len = ((u32 *)p)[3] - ((u32 *)p)[2];
				break;
			}
			p += (size + 7) & ~7u;
		}
	}
}

__attribute__((noreturn)) void host_main(u32 magic, u32 info) {
	dx_stack_limit = (uintptr_t)boot_stack;
	uart_init();
	find_initrd(magic, info);
#else
/* qemu's generic loader puts the initrd at INITRD, 64 MiB into RAM,
 * after its length as eight little-endian bytes. */
#if defined(__aarch64__)
#define INITRD 0x44000000
#else
#define INITRD 0x84000000
#endif
__attribute__((noreturn)) void host_main(void) {
	dx_stack_limit = (uintptr_t)boot_stack;
	uart_init();
	initrd_len = *(volatile u64 *)INITRD;
	initrd_base = INITRD + 8;
#endif
	if (initrd_len == 0) {
		out("host: no initrd\n", 16);
		quit(4);
	}
	dx_start();
	quit(0);
}
