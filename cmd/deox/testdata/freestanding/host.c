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
#elif defined(__arm__)
/* The EABI's: the number in r7, which Thumb code keeps the frame
 * pointer in, so the call is assembly that saves it. */
#define SYS_WRITE 4
#define SYS_EXIT 1
long sys3(long n, long a, long b, long c);
__asm__(".globl sys3\n.type sys3, %function\n.thumb_func\nsys3:\n\tpush {r7}\n\tmov r7, r0\n\tmov r0, r1\n\tmov r1, r2\n\tmov r2, r3\n\tsvc #0\n\tpop {r7}\n\tbx lr\n");
#elif defined(__riscv)
#define SYS_WRITE 64
#define SYS_EXIT 93
static long sys3(long n, long a, long b, long c) {
	register long a7 __asm__("a7") = n;
	register long a0 __asm__("a0") = a;
	register long a1 __asm__("a1") = b;
	register long a2 __asm__("a2") = c;
	__asm__ volatile("ecall" : "+r"(a0) : "r"(a7), "r"(a1), "r"(a2) : "memory");
	return a0;
}
#endif

#if defined(__riscv) && __riscv_xlen == 32
/* The runtime's critical section on rv32 clears mstatus.MIE, which a
 * program in user mode under qemu may not touch; it has one thread, so
 * the section is nothing here (deox_free.h). */
unsigned long dx_host_critical_enter(void) { return 0; }
void dx_host_critical_exit(unsigned long saved) { (void)saved; }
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

#ifdef HOST_CHECKED
/* The checking allocator (free_test.go's "checked" case): a bump
 * allocator still, which never reuses memory, but each block has a
 * header, live or freed, and its size. A free fills the block with 0xDD,
 * so that a read after the free reads the fill, and a free of a block
 * that is not live, or with a size that is not the block's, says so: a
 * program whose output is right reads no freed memory it prints, and
 * frees nothing twice. A read after a free shows only where what it
 * read reaches the output. Without it the bump allocator sees none of
 * these (the audit of #2020 and #2021). */
#define HOST_HDR 32
#define HOST_LIVE 0x4c4956454c495645ULL
#define HOST_FREED 0x4652454544465245ULL

static void put(const char *s);
static void put_u(unsigned long long v);

void *dx_host_alloc(size_t size, size_t align) {
	if (align < 16) align = 16;
	size_t at = (used + HOST_HDR + align - 1) & ~(align - 1);
	if (at + size > sizeof heap) return 0;
	used = at + size;
	live += size;
	unsigned long long *h = (unsigned long long *)(heap + at - HOST_HDR);
	h[0] = HOST_LIVE;
	h[1] = size;
	return heap + at;
}

void dx_host_free(void *p, size_t size) {
	if (p == 0) return;
	unsigned long long *h = (unsigned long long *)((unsigned char *)p - HOST_HDR);
	if (h[0] != HOST_LIVE) {
		static const char msg[] = "host: CHECK: a free of a block that is not live\n";
		out(2, msg, sizeof msg - 1);
		return;
	}
	if (h[1] != size) {
		put("host: CHECK: a free of ");
		put_u(size);
		put(" bytes of a block of ");
		put_u(h[1]);
		put("\n");
	}
	h[0] = HOST_FREED;
	for (size_t i = 0; i < h[1]; i++) ((unsigned char *)p)[i] = 0xDD;
	live -= size;
}
#else
void *dx_host_alloc(size_t size, size_t align) {
	size_t at = (used + align - 1) & ~(align - 1);
	if (at + size > sizeof heap) return 0;
	used = at + size;
	live += size;
	return heap + at;
}

void dx_host_free(void *p, size_t size) { (void)p; live -= size; }
#endif

void *dx_host_realloc(void *p, size_t old, size_t size, size_t align) {
	unsigned char *n = dx_host_alloc(size, align);
	if (n == 0) return 0;
	for (size_t i = 0; i < old && i < size; i++) n[i] = ((unsigned char *)p)[i];
	dx_host_free(p, old);
	return n;
}

void dx_host_write(int fd, const char *p, size_t len) { out(fd, p, len); }

static void put(const char *s) {
	size_t n = 0;
	while (s[n]) n++;
	out(1, s, n);
}

static void put_u(unsigned long long v) {
	char b[24];
	int i = sizeof b;
	do { b[--i] = (char)('0' + v % 10); v /= 10; } while (v);
	out(1, b + i, sizeof b - (size_t)i);
}

static void put_field(const char *name, unsigned long long v, int is_bool) {
	put(" ");
	put(name);
	put("=");
	if (is_bool) put(v ? "true" : "false");
	else put_u(v);
}

/* A page-table entry of prog.dx's @bits(u64) struct Pte, read and built
 * with C shifts. The struct is passed as the integer it is: every
 * supported ABI passes a struct of one uint64_t as the uint64_t. */
unsigned long long host_pte(unsigned long long raw) {
	unsigned long long frame_mask = (1ULL << 40) - 1;
	unsigned long long frame = (raw >> 12) & frame_mask;
	long long key = (long long)(raw << 1) >> 60;
	put("host pte");
	put_field("present", raw & 1, 1);
	put_field("writable", (raw >> 1) & 1, 1);
	put_field("user", (raw >> 2) & 1, 1);
	put_field("frame", frame, 0);
	put_field("avail", (raw >> 52) & 0x7f, 0);
	put(" key=");
	if (key < 0) put("-");
	put_u((unsigned long long)(key < 0 ? -key : key));
	put_field("nx", raw >> 63, 1);
	put("\n");
	unsigned long long r = raw & ~(frame_mask << 12);
	r |= ((frame + 1) & frame_mask) << 12;
	r &= ~(0xFULL << 59);
	r |= ((unsigned long long)-key & 0xF) << 59;
	r ^= 1ULL << 2;
	r |= 0x1FFULL << 3;
	return r;
}

/* A program that exports after_panic (nocleanup.dx) is one this host
 * goes on with after its panic, as a kernel built with
 * -DDX_PANIC_NO_CLEANUP may: dx_host_panic jumps back to host_main,
 * which calls it. The others have none. */
__attribute__((weak)) void after_panic(void);
/* A program that exports residue_base (panicscan.dx) has the host count,
 * once a panic has come back to it and dx_panic_scrub has run, the
 * words of its key in the stack below the host's frame, the base with
 * an index of 1 to 32 in the low byte; then its own control's, 33 to
 * 64, which residue_plant leaves there (#1792). */
__attribute__((weak)) unsigned long long residue_base(void);
/* panicscan.dx's: a function that panics, which the host calls with a
 * mark it set within 1 KiB above the stack's limit. */
__attribute__((weak)) void panic_near(void);
static unsigned long long residue_words[16384];
int dx_panic_scrub(void);

/* Leaves the control's 32 words, the base with 33 to 64 in the low
 * byte, at the deep end of a 32 KiB array of its frame, deeper than the
 * key lay: volatile, so that they are stored, and left as the function
 * returns. */
__attribute__((noinline)) static void residue_plant(unsigned long long base) {
	volatile unsigned long long a[4096];
	for (int i = 0; i < 32; i++) a[i] = base | (unsigned long long)(33 + i);
	a[4095] = 0;
}

/* How many words of the residue's base, with a low byte from lo to hi,
 * are in the 128 KiB below the caller's frame: copied first, with no
 * call, then compared. Inlined, so that it adds no frame of its own
 * over what it reads. */
static unsigned long residue_deepest;
/* How many of the indices lo to hi were seen at least once: a word left
 * twice (a copy a call was passed by itself) counts once here. */
static unsigned long residue_distinct;
__attribute__((always_inline)) static inline unsigned long long residue_count(unsigned lo, unsigned hi) {
	unsigned long sp = (unsigned long)__builtin_frame_address(0);
	volatile const unsigned long long *w = (volatile const unsigned long long *)(sp - sizeof residue_words);
	for (int j = 0; j < 16384; j++) residue_words[j] = w[j];
	unsigned long long base = residue_base(), n = 0, seen[4] = {0, 0, 0, 0};
	residue_deepest = 0;
	residue_distinct = 0;
	for (int j = 0; j < 16384; j++) {
		unsigned long long v = residue_words[j];
		if ((v & ~0xFFULL) == base && (v & 0xFF) >= lo && (v & 0xFF) <= hi) {
			n++;
			unsigned idx = (unsigned)(v & 0xFF);
			if (!(seen[idx / 64] & (1ULL << (idx % 64)))) {
				seen[idx / 64] |= 1ULL << (idx % 64);
				residue_distinct++;
			}
			/* How far below this frame the deepest found lies. */
			unsigned long d = sizeof residue_words - 8 * (unsigned long)j;
			if (d > residue_deepest) residue_deepest = d;
		}
	}
	return n;
}
/* __builtin_setjmp and __builtin_longjmp: gcc has them on every target,
 * clang on x86-64 and not on arm64 or riscv, where the host has its
 * own, below (#2374): the callee-saved registers, the stack pointer and
 * the return address, the callee-saved floats too where the ABI has
 * them. On 32-bit Arm, built by clang, the host does not go on and says
 * so; TestFreestanding goes on on amd64, arm64 and riscv64. */
#if defined(__x86_64__) || (defined(__GNUC__) && !defined(__clang__))
#define HOST_GOES_ON 1
#define HOST_SETJMP(b) __builtin_setjmp(b)
#define HOST_LONGJMP(b) __builtin_longjmp(b, 1)
#elif defined(__aarch64__) || defined(__riscv)
#define HOST_GOES_ON 1
/* 0 when it returns from saving, 1 from host_longjmp. */
__attribute__((returns_twice)) int host_setjmp(void **buf);
__attribute__((noreturn)) void host_longjmp(void **buf);
#define HOST_SETJMP(b) host_setjmp(b)
#define HOST_LONGJMP(b) host_longjmp(b)
#if defined(__aarch64__)
#if defined(__ARM_FP)
#define HOST_FP_SAVE "\tstp d8, d9, [x0, #104]\n\tstp d10, d11, [x0, #120]\n\tstp d12, d13, [x0, #136]\n\tstp d14, d15, [x0, #152]\n"
#define HOST_FP_LOAD "\tldp d8, d9, [x0, #104]\n\tldp d10, d11, [x0, #120]\n\tldp d12, d13, [x0, #136]\n\tldp d14, d15, [x0, #152]\n"
#else
#define HOST_FP_SAVE ""
#define HOST_FP_LOAD ""
#endif
__asm__(".pushsection .text\n.p2align 2\n.globl host_setjmp\n.type host_setjmp, %function\nhost_setjmp:\n"
	"\tstp x19, x20, [x0, #0]\n\tstp x21, x22, [x0, #16]\n\tstp x23, x24, [x0, #32]\n"
	"\tstp x25, x26, [x0, #48]\n\tstp x27, x28, [x0, #64]\n\tstp x29, x30, [x0, #80]\n"
	"\tmov x16, sp\n\tstr x16, [x0, #96]\n" HOST_FP_SAVE "\tmov w0, #0\n\tret\n"
	".size host_setjmp, . - host_setjmp\n"
	".p2align 2\n.globl host_longjmp\n.type host_longjmp, %function\nhost_longjmp:\n"
	"\tldp x19, x20, [x0, #0]\n\tldp x21, x22, [x0, #16]\n\tldp x23, x24, [x0, #32]\n"
	"\tldp x25, x26, [x0, #48]\n\tldp x27, x28, [x0, #64]\n\tldp x29, x30, [x0, #80]\n"
	"\tldr x16, [x0, #96]\n\tmov sp, x16\n" HOST_FP_LOAD "\tmov w0, #1\n\tret\n"
	".size host_longjmp, . - host_longjmp\n.popsection\n");
#else
/* Each register in a slot of eight bytes, whatever XLEN is. */
#if __riscv_xlen == 64
#define HOST_RS(r, o) "\tsd " r ", " o "(a0)\n"
#define HOST_RL(r, o) "\tld " r ", " o "(a0)\n"
#else
#define HOST_RS(r, o) "\tsw " r ", " o "(a0)\n"
#define HOST_RL(r, o) "\tlw " r ", " o "(a0)\n"
#endif
#define HOST_REGS(X) X("ra", "0") X("sp", "8") X("s0", "16") X("s1", "24") X("s2", "32") X("s3", "40") \
	X("s4", "48") X("s5", "56") X("s6", "64") X("s7", "72") X("s8", "80") X("s9", "88") X("s10", "96") X("s11", "104")
#if defined(__riscv_flen) && __riscv_flen == 64
#define HOST_FS(r, o) "\tfsd " r ", " o "(a0)\n"
#define HOST_FL(r, o) "\tfld " r ", " o "(a0)\n"
#define HOST_FREGS(X) X("fs0", "112") X("fs1", "120") X("fs2", "128") X("fs3", "136") X("fs4", "144") X("fs5", "152") \
	X("fs6", "160") X("fs7", "168") X("fs8", "176") X("fs9", "184") X("fs10", "192") X("fs11", "200")
#elif defined(__riscv_flen)
/* F without D: fs0-fs11 are callee-saved there too, as 32-bit
 * registers, which these slots do not save; no case builds it. */
#error "host.c: host_setjmp saves no 32-bit float registers (F without D)"
#else
#define HOST_FREGS(X)
#endif
__asm__(".pushsection .text\n.p2align 2\n.globl host_setjmp\n.type host_setjmp, @function\nhost_setjmp:\n"
	HOST_REGS(HOST_RS) HOST_FREGS(HOST_FS) "\tli a0, 0\n\tret\n"
	".size host_setjmp, . - host_setjmp\n"
	".p2align 2\n.globl host_longjmp\n.type host_longjmp, @function\nhost_longjmp:\n"
	HOST_REGS(HOST_RL) HOST_FREGS(HOST_FL) "\tli a0, 1\n\tret\n"
	".size host_longjmp, . - host_longjmp\n.popsection\n");
#endif
#endif
#ifdef HOST_GOES_ON
/* Room for every target's registers: 26 slots of eight bytes on rv64. */
static void *resume[32] __attribute__((aligned(16)));
/* Where a second panic, near the stack's limit, comes back to. */
static void *near[32] __attribute__((aligned(16)));
static volatile int near_armed;
#endif

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	out(2, "host: panic: ", 13);
	out(2, msg, len);
	out(2, "\n", 1);
#ifdef HOST_GOES_ON
	if (near_armed) HOST_LONGJMP(near);
	/* Once: a program that panics again in after_panic ends here. */
	static int resumed;
	if (after_panic && !resumed++) HOST_LONGJMP(resume);
#endif
	quit(3);
}

void dx_start(void);

/* The runtime's stack limit (deox_free.h), which this host sets, for a
 * program it goes on with, 128 KiB under its own frame: the program's
 * deep drops then run from the runtime's list, as on a context's stack. */
extern unsigned long dx_stack_limit;
/* The stack scrub's mark (deox_free.h), pointer-wide as the limit. */
extern unsigned long dx_scrub_low; /* a uintptr_t: a long is pointer-wide on every target this host builds for */

/* prog.dx's interrupt handler, @nopanic @noblock: called first, before
 * the program has started, as an interrupt may be. The other programs
 * built with this host have none. */
__attribute__((weak)) unsigned long long on_tick(unsigned long long n);

__attribute__((noreturn)) void host_main(void) {
	if (on_tick) {
		put("irq ");
		put_u(on_tick(14));
		put("\n");
	}
	if (after_panic) {
#ifdef HOST_GOES_ON
		static unsigned long host_limit;
		host_limit = (unsigned long)__builtin_frame_address(0) - 128 * 1024;
		dx_stack_limit = host_limit;
		if (HOST_SETJMP(resume) == 0) dx_start();
		else {
			/* A host that goes on sets its limit again: an overflow's
			 * panic left it lowered by half the margin, for the
			 * panic's own way here (deox_free.c, dx_stack_overflow;
			 * docs/freestanding.md, "Stacks"). */
			dx_stack_limit = host_limit;
			if (residue_base) {
				/* A host on another stack, which has another limit:
				 * nothing written, the key still below, the record kept
				 * (#1792). */
				unsigned long limit = dx_stack_limit;
				dx_stack_limit = limit - 4096;
				int other = dx_panic_scrub();
				dx_stack_limit = limit;
				put(other == -1 ? "host: another stack refused\n" : "host: another stack NOT refused\n");
				put("host: residue after it ");
				put_u(residue_count(1, 32));
				put(", the deepest ");
				put_u(residue_deepest);
				put(" bytes down; vault ");
				unsigned long distinct = residue_distinct;
				put_u(residue_count(65, 96));
				put("\n");
				put("host: the key's words after it, each once: ");
				put_u(distinct);
				put(" of 32\n");
			}
			/* The panic's dead frames below this one zeroed
			 * (deox_free.h, #1792). */
			int scrubbed = dx_panic_scrub();
			if (residue_base) {
				put(scrubbed == 1 ? "host: scrubbed\n" : "host: NOT scrubbed\n");
				put("host: residue ");
				put_u(residue_count(1, 32));
				put(", vault ");
				put_u(residue_count(65, 96));
				put("\n");
			}
			/* The stack scrub's mark, which the entry the panic left
			 * set: clear after the panic, and after a closure that
			 * holds a key has run (nocleanup.dx, #1699). */
			put(dx_scrub_low == 0 ? "host: mark clear\n" : "host: mark set\n");
			if (residue_base) {
				/* The control: words a returned function left where the
				 * panic's frames were, which nothing scrubs, seen by the
				 * same count. */
				residue_plant(residue_base());
				put("host: control ");
				put_u(residue_count(33, 64));
				put(", the deepest ");
				put_u(residue_deepest);
				put(" bytes down\n");
			}
			after_panic();
			put(dx_scrub_low == 0 ? "host: mark clear\n" : "host: mark set\n");
			if (panic_near) {
				/* A panic recorded within 1 KiB above the limit, under
				 * the floor the scrub keeps: the mark a leaf left there
				 * under an entry still held, the deepest an unchecked
				 * leaf reaches within DX_STACK_MARGIN, which the panic
				 * takes as its depth. dx_panic_scrub zeroes from the
				 * floor up and writes nothing below the limit (#1792):
				 * low - floor wrapped there before the clamp, and the
				 * scrub went 512 bytes under the limit. */
				static unsigned long near_limit;
				near_limit = dx_stack_limit;
				dx_scrub_low = near_limit + 512;
				near_armed = 1;
				if (HOST_SETJMP(near) == 0) panic_near();
				near_armed = 0;
				/* 1 KiB of guard just below the limit, and 512 bytes of
				 * the same from the floor up, both in the dead stack
				 * under the host's frame. */
				const unsigned long long guard = 0xA5A55AA5C3C33CC3ULL;
				volatile unsigned long long *below = (volatile unsigned long long *)(near_limit - 1024);
				volatile unsigned long long *above = (volatile unsigned long long *)(near_limit + 1024);
				for (int i = 0; i < 128; i++) below[i] = guard;
				for (int i = 0; i < 64; i++) above[i] = guard;
				int near_scrubbed = dx_panic_scrub();
				unsigned long long kept = 0, left = 0;
				for (int i = 0; i < 128; i++) kept += below[i] == guard;
				for (int i = 0; i < 64; i++) left += above[i] == guard;
				put(near_scrubbed == 1 ? "host: near the limit scrubbed\n" : "host: near the limit NOT scrubbed\n");
				put("host: guard below the limit ");
				put_u(kept);
				put(" of 128, above the floor ");
				put_u(left);
				put(" of 64\n");
			}
		}
		quit(0);
#else
		put("host: this compiler cannot go on after a panic\n");
		quit(0);
#endif
	}
	dx_start();
	quit(0);
}

#if defined(__x86_64__)
__asm__(".globl _start\n_start:\n\txor %rbp, %rbp\n\tand $-16, %rsp\n\tcall host_main\n");
#elif defined(__aarch64__)
__asm__(".globl _start\n_start:\n\tmov x29, #0\n\tmov x30, #0\n\tbl host_main\n");
#elif defined(__riscv)
__asm__(".globl _start\n_start:\n\tmv fp, zero\n\tmv ra, zero\n\tcall host_main\n");
#elif defined(__arm__)
__asm__(".globl _start\n.type _start, %function\n.thumb_func\n_start:\n\tmovs r0, #0\n\tmov r7, r0\n\tmov lr, r0\n\tbl host_main\n");
#endif
