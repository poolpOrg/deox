/* A host with no C library: Linux system calls by hand, a bump
 * allocator over a static array, and the five hooks. */
typedef unsigned long size_t;

#if defined(__x86_64__)
#define SYS_WRITE 1
#define SYS_EXIT 60
static long sys3(long n, long a, long b, long c) {
	long r;
	__asm__ volatile("syscall" : "=a"(r) : "a"(n), "D"(a), "S"(b), "d"(c) : "rcx", "r11", "memory");
	return r;
}
#elif defined(__aarch64__)
#define SYS_WRITE 64
#define SYS_EXIT 93
static long sys3(long n, long a, long b, long c) {
	register long x8 __asm__("x8") = n;
	register long x0 __asm__("x0") = a;
	register long x1 __asm__("x1") = b;
	register long x2 __asm__("x2") = c;
	__asm__ volatile("svc 0" : "+r"(x0) : "r"(x8), "r"(x1), "r"(x2) : "memory");
	return x0;
}
#endif

static void out(int fd, const char *p, size_t n) {
	while (n > 0) {
		long w = sys3(SYS_WRITE, fd, (long)p, (long)n);
		if (w <= 0) return;
		p += w;
		n -= (size_t)w;
	}
}

__attribute__((noreturn)) static void quit(int code) {
	sys3(SYS_EXIT, code, 0, 0);
	for (;;) {}
}

static _Alignas(16) unsigned char heap[1 << 24];
static size_t used, live;

void *dx_host_alloc(size_t size, size_t align) {
	size_t at = (used + align - 1) & ~(align - 1);
	if (at + size > sizeof heap) return 0;
	used = at + size;
	live += size;
	return heap + at;
}

void dx_host_free(void *p, size_t size) { (void)p; live -= size; }

void *dx_host_realloc(void *p, size_t old, size_t size, size_t align) {
	unsigned char *n = dx_host_alloc(size, align);
	if (n == 0) return 0;
	for (size_t i = 0; i < old && i < size; i++) n[i] = ((unsigned char *)p)[i];
	dx_host_free(p, old);
	return n;
}

void dx_host_write(int fd, const char *p, size_t len) { out(fd, p, len); }

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	out(2, "host: panic: ", 13);
	out(2, msg, len);
	out(2, "\n", 1);
	quit(3);
}

void dx_start(void);

__attribute__((noreturn)) void host_main(void) {
	dx_start();
	quit(0);
}

#if defined(__x86_64__)
__asm__(".globl _start\n_start:\n\txor %rbp, %rbp\n\tand $-16, %rsp\n\tcall host_main\n");
#elif defined(__aarch64__)
__asm__(".globl _start\n_start:\n\tmov x29, #0\n\tmov x30, #0\n\tbl host_main\n");
#endif
