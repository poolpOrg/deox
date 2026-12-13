/* deox runtime: the system's half for Linux, macOS and the BSDs
 * (deox_os.h). Included by deox.c; not a unit of its own. */

/* A write to a closed pipe or socket reports EPIPE instead of ending
 * the process. A library leaves the signal to its host, which may have
 * a handler of its own (dx_os_lib_threads). */
static void dx_os_init(void) {
#ifndef DX_LIB
	signal(SIGPIPE, SIG_IGN);
#endif
}

#if defined(DX_LIB) && !defined(DX_SIM)
/* SIGPIPE blocked on the calling thread while it makes the runtime's
 * threads, which inherit the mask: a write on one of them raises the
 * signal at that thread, where it stays pending, and returns EPIPE. */
static void dx_os_lib_threads(bool begin) {
	static sigset_t old;
	if (begin) {
		sigset_t pipe;
		sigemptyset(&pipe);
		sigaddset(&pipe, SIGPIPE);
		pthread_sigmask(SIG_BLOCK, &pipe, &old);
	} else {
		pthread_sigmask(SIG_SETMASK, &old, NULL);
	}
}
#endif

#if defined(__linux__)
#include <sched.h>
#include <limits.h>

/* The processors a cgroup's CPU limit allows, from the text of its
 * limit: cgroup v2's cpu.max, "QUOTA PERIOD" in microseconds, where the
 * quota is "max" when there is none. The quota over the period, rounded
 * up, so that 1.5 CPUs are two workers; 0 for no limit, and for a text
 * that is not one. */
static int dx_cgroup_cpus(const char *max) {
	char *end;
	if (strncmp(max, "max", 3) == 0) return 0;
	long long quota = strtoll(max, &end, 10);
	if (end == max || quota <= 0) return 0;
	long long period = strtoll(end, &end, 10);
	if (period <= 0) return 0;
	long long n = (quota + period - 1) / period;
	return n > INT_MAX ? INT_MAX : (int)n;
}

/* Reads the start of a small file of /proc or /sys into buf as a
 * string; false when there is none. */
static bool dx_os_read_small(const char *path, char *buf, size_t size) {
	int fd = open(path, O_RDONLY | O_CLOEXEC);
	if (fd < 0) return false;
	size_t n = 0;
	for (;;) {
		ssize_t r = read(fd, buf + n, size - 1 - n);
		if (r < 0 && errno == EINTR) continue;
		if (r <= 0) break;
		n += (size_t)r;
		if (n == size - 1) break;
	}
	close(fd);
	buf[n] = 0;
	return n > 0;
}

/* The limit of the cgroup at dir under /sys/fs/cgroup, v2's cpu.max or
 * v1's cpu.cfs_quota_us over cpu.cfs_period_us; 0 for none. */
static int dx_cgroup_limit_at(const char *dir, bool v2) {
	char path[512], text[128];
	if (v2) {
		if (snprintf(path, sizeof path, "/sys/fs/cgroup%s/cpu.max", dir) >= (int)sizeof path) return 0;
		return dx_os_read_small(path, text, sizeof text) ? dx_cgroup_cpus(text) : 0;
	}
	char period[64];
	if (snprintf(path, sizeof path, "/sys/fs/cgroup%s/cpu.cfs_quota_us", dir) >= (int)sizeof path) return 0;
	if (!dx_os_read_small(path, text, sizeof text - sizeof period)) return 0;
	if (snprintf(path, sizeof path, "/sys/fs/cgroup%s/cpu.cfs_period_us", dir) >= (int)sizeof path) return 0;
	if (!dx_os_read_small(path, period, sizeof period)) return 0;
	/* v1 writes -1 for no quota, which dx_cgroup_cpus reads as none. */
	size_t n = strlen(text);
	text[n] = ' ';
	memcpy(text + n + 1, period, strlen(period) + 1);
	return dx_cgroup_cpus(text);
}

/* The CPU limit of the cgroup this process is in, in processors, or 0
 * for none. /proc/self/cgroup names the cgroup: "0::/PATH" under v2,
 * "N:cpu,cpuacct:/PATH" under v1. In a container the path is often the
 * host's while /sys/fs/cgroup holds the container's own cgroup at its
 * root, so a path with no limit file falls back to the root. Only this
 * cgroup is read, not its parents, and once: a limit changed while the
 * program runs is not seen. */
static int dx_cgroup_limit(void) {
	char cg[4096];
	if (!dx_os_read_small("/proc/self/cgroup", cg, sizeof cg)) return 0;
	for (char *line = cg; line != NULL && *line != 0;) {
		char *next = strchr(line, '\n');
		if (next != NULL) *next++ = 0;
		char *ctl = strchr(line, ':');
		char *dir = ctl != NULL ? strchr(ctl + 1, ':') : NULL;
		if (dir != NULL) {
			*dir++ = 0;
			ctl++;
			if (strcmp(dir, "/") == 0) dir = "";
			int n = 0;
			if (*ctl == 0) {
				n = dx_cgroup_limit_at(dir, true);
				if (n == 0 && *dir != 0) n = dx_cgroup_limit_at("", true);
			} else if (strcmp(ctl, "cpu") == 0 || strncmp(ctl, "cpu,", 4) == 0 || strstr(ctl, ",cpu") != NULL) {
				/* The controller's hierarchy is mounted under its
				 * names, as /proc/self/cgroup writes them, or under cpu. */
				char at[512];
				const char *mounts[] = {ctl, "cpu"};
				for (int i = 0; i < 2 && n == 0; i++) {
					if (snprintf(at, sizeof at, "/%s%s", mounts[i], dir) < (int)sizeof at) n = dx_cgroup_limit_at(at, false);
					if (n == 0 && snprintf(at, sizeof at, "/%s", mounts[i]) < (int)sizeof at) n = dx_cgroup_limit_at(at, false);
				}
			}
			if (n > 0) return n;
		}
		line = next;
	}
	return 0;
}
#endif

/* The processors the program may use. On Linux, the smaller of those
 * its affinity mask holds (taskset, a container's cpuset) and those its
 * cgroup's CPU limit allows (a container's --cpus), since workers past
 * either only take turns on the same processors; elsewhere, those that
 * are online. */
static int dx_os_ncpu(void) {
	int n = (int)sysconf(_SC_NPROCESSORS_ONLN);
#if defined(__linux__)
	cpu_set_t set;
	if (sched_getaffinity(0, sizeof set, &set) == 0) {
		int in = CPU_COUNT(&set);
		if (in > 0 && (n < 1 || in < n)) n = in;
	}
	int limit = dx_cgroup_limit();
	if (limit > 0 && (n < 1 || limit < n)) n = limit;
#endif
	return n;
}

static void dx_os_pause(void) {
	pause();
}

#if defined(__APPLE__)
/* ------------------------------------------------------------------ */
/* The line table of a -g build on macOS                               */

#include <mach-o/dyld.h>
#include <mach-o/loader.h>
#include <limits.h>

/* A section of the __DWARF segment by name, bounded by the file. The
 * name field is 16 bytes and has no terminator when the name fills it,
 * as __debug_line_str does. */
static void dx_macho_section(const uint8_t *map, size_t size, const struct section_64 *sec, const char *name, const uint8_t **p, size_t *n) {
	if (strncmp(sec->sectname, name, 16) != 0) return;
	if (sec->offset > size || sec->size > size - sec->offset) return;
	*p = map + sec->offset;
	*n = (size_t)sec->size;
}

/* The line table of this program: from PROGRAM.dSYM beside the
 * executable, which `deox build -g` has dsymutil make, mapped once
 * and kept. The bias is how far the system slid the program from the
 * addresses it was linked at, which are the table's. False when there
 * is no bundle (a release build, or one moved without it): the trace
 * then has names and no lines. A panic's trace, a profile and a task
 * dump all ask, from whatever thread they are written on. */
static bool dx_os_bt_image_once(dx_bt_image *im, uintptr_t *bias);
static bool dx_os_bt_image(dx_bt_image *im, uintptr_t *bias) {
	static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
	pthread_mutex_lock(&mu);
	bool ok = dx_os_bt_image_once(im, bias);
	pthread_mutex_unlock(&mu);
	return ok;
}

static bool dx_os_bt_image_once(dx_bt_image *im, uintptr_t *bias) {
	static bool tried, found;
	static dx_bt_image saved;
	if (!tried) {
		tried = true;
		char exe[PATH_MAX], real[PATH_MAX], path[PATH_MAX + 64];
		uint32_t esize = sizeof exe;
		if (_NSGetExecutablePath(exe, &esize) != 0 || realpath(exe, real) == NULL) return false;
		const char *base = strrchr(real, '/');
		base = base == NULL ? real : base + 1;
		if (snprintf(path, sizeof path, "%s.dSYM/Contents/Resources/DWARF/%s", real, base) >= (int)sizeof path) return false;
		int fd = open(path, O_RDONLY | O_CLOEXEC);
		if (fd < 0) return false;
		struct stat st;
		if (fstat(fd, &st) != 0 || st.st_size < (off_t)sizeof(struct mach_header_64)) {
			close(fd);
			return false;
		}
		size_t size = (size_t)st.st_size;
		const uint8_t *map = mmap(NULL, size, PROT_READ, MAP_PRIVATE, fd, 0);
		close(fd);
		if (map == MAP_FAILED) return false;
		const struct mach_header_64 *mh = (const struct mach_header_64 *)map;
		/* One architecture, this one's byte order: what dsymutil writes
		 * for a program built for one. */
		if (mh->magic != MH_MAGIC_64 || mh->sizeofcmds > size - sizeof *mh) {
			munmap((void *)map, size);
			return false;
		}
		const uint8_t *p = map + sizeof *mh, *end = p + mh->sizeofcmds;
		for (uint32_t i = 0; i < mh->ncmds && (size_t)(end - p) >= sizeof(struct load_command); i++) {
			const struct load_command *lc = (const struct load_command *)p;
			if (lc->cmdsize < sizeof *lc || lc->cmdsize > (size_t)(end - p)) break;
			if (lc->cmd == LC_SEGMENT_64 && lc->cmdsize >= sizeof(struct segment_command_64)) {
				const struct segment_command_64 *seg = (const struct segment_command_64 *)p;
				const struct section_64 *sec = (const struct section_64 *)(seg + 1);
				uint64_t room = (lc->cmdsize - sizeof *seg) / sizeof *sec;
				for (uint32_t k = 0; k < seg->nsects && k < room; k++) {
					dx_macho_section(map, size, &sec[k], "__debug_line", &saved.line, &saved.linesz);
					dx_macho_section(map, size, &sec[k], "__debug_line_str", &saved.line_str, &saved.line_strsz);
					dx_macho_section(map, size, &sec[k], "__debug_str", &saved.debug_str, &saved.debug_strsz);
				}
			}
			p += lc->cmdsize;
		}
		found = saved.line != NULL;
		if (!found) munmap((void *)map, size);
	}
	if (!found) return false;
	*im = saved;
	/* Image 0 is the program itself. */
	*bias = (uintptr_t)_dyld_get_image_vmaddr_slide(0);
	return true;
}
#endif

/* ------------------------------------------------------------------ */
/* Task stacks                                                         */

static void dx_os_stack_release(void *stack, size_t size) {
#if defined(MADV_FREE)
	madvise(stack, size, MADV_FREE);
#elif defined(MADV_DONTNEED)
	madvise(stack, size, MADV_DONTNEED);
#endif
}

static int dx_stack_flags(void) {
	int flags = MAP_PRIVATE | MAP_ANONYMOUS;
#if defined(MAP_STACK) && !defined(__FreeBSD__) && !defined(__DragonFly__)
	/* OpenBSD refuses a stack pointer outside a MAP_STACK mapping. On
	 * FreeBSD and DragonFly the flag means something else, and must
	 * not be given: a region of which only the top 128 KiB exist, the
	 * rest appearing as the stack above grows into it. A slab of task
	 * stacks is not one stack, and dx_os_stack_map cuts the mapping
	 * back at both ends: when the cut at the top takes those 128 KiB
	 * (half the time, with a random address and stacks of 256 KiB),
	 * nothing is left to grow, and the first task to touch its stack
	 * dies of a segmentation fault. */
	flags |= MAP_STACK;
#endif
	return flags;
}

/* The mapping is made larger by align and cut back to the aligned
 * block, so that unmapping the block later is exact too. */
static void *dx_os_stack_map(size_t size, size_t align) {
	if (size > SIZE_MAX - align) return NULL;
	char *m = mmap(NULL, size + align, PROT_READ | PROT_WRITE, dx_stack_flags(), -1, 0);
	if (m == MAP_FAILED) return NULL;
	char *s = (char *)(((uintptr_t)m + align - 1) & ~(uintptr_t)(align - 1));
	if (s > m) munmap(m, (size_t)(s - m));
	if (s + size < m + size + align) munmap(s + size, (size_t)((m + size + align) - (s + size)));
	return s;
}

static void dx_os_stack_unmap(void *stack, size_t size) {
	munmap(stack, size);
}

/* ------------------------------------------------------------------ */
/* Context switching                                                  */

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".p2align 2\n"
	DX_SYM(dx_ctx_switch) ":\n"
	DX_LANDING
	"	stp x19, x20, [x0, #0]\n"
	"	stp x21, x22, [x0, #16]\n"
	"	stp x23, x24, [x0, #32]\n"
	"	stp x25, x26, [x0, #48]\n"
	"	stp x27, x28, [x0, #64]\n"
	"	stp x29, x30, [x0, #80]\n"
	"	mov x9, sp\n"
	"	str x9, [x0, #96]\n"
	"	stp d8, d9, [x0, #104]\n"
	"	stp d10, d11, [x0, #120]\n"
	"	stp d12, d13, [x0, #136]\n"
	"	stp d14, d15, [x0, #152]\n"
	"	ldp x19, x20, [x1, #0]\n"
	"	ldp x21, x22, [x1, #16]\n"
	"	ldp x23, x24, [x1, #32]\n"
	"	ldp x25, x26, [x1, #48]\n"
	"	ldp x27, x28, [x1, #64]\n"
	"	ldp x29, x30, [x1, #80]\n"
	"	ldr x9, [x1, #96]\n"
	"	mov sp, x9\n"
	"	ldp d8, d9, [x1, #104]\n"
	"	ldp d10, d11, [x1, #120]\n"
	"	ldp d12, d13, [x1, #136]\n"
	"	ldp d14, d15, [x1, #152]\n"
	"	ret\n");
#elif defined(__riscv) && __riscv_xlen == 64
/* The record is ra, sp, s0 to s11 and, with the double-float convention,
 * fs0 to fs11: what lp64d says a call preserves (deox_os.h). */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".p2align 2\n"
	DX_SYM(dx_ctx_switch) ":\n"
	DX_LANDING
	"	sd ra, 0(a0)\n"
	"	sd sp, 8(a0)\n"
	"	sd s0, 16(a0)\n"
	"	sd s1, 24(a0)\n"
	"	sd s2, 32(a0)\n"
	"	sd s3, 40(a0)\n"
	"	sd s4, 48(a0)\n"
	"	sd s5, 56(a0)\n"
	"	sd s6, 64(a0)\n"
	"	sd s7, 72(a0)\n"
	"	sd s8, 80(a0)\n"
	"	sd s9, 88(a0)\n"
	"	sd s10, 96(a0)\n"
	"	sd s11, 104(a0)\n"
#if defined(__riscv_float_abi_double)
	"	fsd fs0, 112(a0)\n"
	"	fsd fs1, 120(a0)\n"
	"	fsd fs2, 128(a0)\n"
	"	fsd fs3, 136(a0)\n"
	"	fsd fs4, 144(a0)\n"
	"	fsd fs5, 152(a0)\n"
	"	fsd fs6, 160(a0)\n"
	"	fsd fs7, 168(a0)\n"
	"	fsd fs8, 176(a0)\n"
	"	fsd fs9, 184(a0)\n"
	"	fsd fs10, 192(a0)\n"
	"	fsd fs11, 200(a0)\n"
#endif
	"	ld ra, 0(a1)\n"
	"	ld sp, 8(a1)\n"
	"	ld s0, 16(a1)\n"
	"	ld s1, 24(a1)\n"
	"	ld s2, 32(a1)\n"
	"	ld s3, 40(a1)\n"
	"	ld s4, 48(a1)\n"
	"	ld s5, 56(a1)\n"
	"	ld s6, 64(a1)\n"
	"	ld s7, 72(a1)\n"
	"	ld s8, 80(a1)\n"
	"	ld s9, 88(a1)\n"
	"	ld s10, 96(a1)\n"
	"	ld s11, 104(a1)\n"
#if defined(__riscv_float_abi_double)
	"	fld fs0, 112(a1)\n"
	"	fld fs1, 120(a1)\n"
	"	fld fs2, 128(a1)\n"
	"	fld fs3, 136(a1)\n"
	"	fld fs4, 144(a1)\n"
	"	fld fs5, 152(a1)\n"
	"	fld fs6, 160(a1)\n"
	"	fld fs7, 168(a1)\n"
	"	fld fs8, 176(a1)\n"
	"	fld fs9, 184(a1)\n"
	"	fld fs10, 192(a1)\n"
	"	fld fs11, 200(a1)\n"
#endif
	"	ret\n");
#elif defined(__arm__)
/* The record is r4 to r11, sp, lr and d8 to d15: what the AAPCS with
 * VFP says a call preserves (deox_os.h). Thumb-2, as the program is. */
__asm__(
	".text\n"
	".syntax unified\n"
	".thumb\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".type " DX_SYM(dx_ctx_switch) ", %function\n"
	".p2align 2\n"
	".thumb_func\n"
	DX_SYM(dx_ctx_switch) ":\n"
	"	stm r0, {r4-r11}\n"
	"	mov r2, sp\n"
	"	str r2, [r0, #32]\n"
	"	str lr, [r0, #36]\n"
	"	add r2, r0, #40\n"
	"	vstmia r2, {d8-d15}\n"
	"	ldm r1, {r4-r11}\n"
	"	ldr r2, [r1, #32]\n"
	"	mov sp, r2\n"
	"	ldr lr, [r1, #36]\n"
	"	add r2, r1, #40\n"
	"	vldmia r2, {d8-d15}\n"
	"	bx lr\n");
#elif defined(__i386__)
/* cdecl: from at 4(%esp), to at 8(%esp); the saved stack pointer is at
 * the return address, which ret pops on the way back. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".type " DX_SYM(dx_ctx_switch) ", @function\n"
	".p2align 4\n"
	DX_SYM(dx_ctx_switch) ":\n"
	"	movl 4(%esp), %eax\n"
	"	movl 8(%esp), %edx\n"
	"	movl %ebx, 0(%eax)\n"
	"	movl %esi, 4(%eax)\n"
	"	movl %edi, 8(%eax)\n"
	"	movl %ebp, 12(%eax)\n"
	"	movl %esp, 16(%eax)\n"
	"	movl 0(%edx), %ebx\n"
	"	movl 4(%edx), %esi\n"
	"	movl 8(%edx), %edi\n"
	"	movl 12(%edx), %ebp\n"
	"	movl 16(%edx), %esp\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_ctx_switch) "\n"
	".p2align 4\n"
	DX_SYM(dx_ctx_switch) ":\n"
	DX_LANDING
	"	movq %rbx, 0(%rdi)\n"
	"	movq %rbp, 8(%rdi)\n"
	"	movq %r12, 16(%rdi)\n"
	"	movq %r13, 24(%rdi)\n"
	"	movq %r14, 32(%rdi)\n"
	"	movq %r15, 40(%rdi)\n"
	"	movq %rsp, 48(%rdi)\n"
	"	movq 0(%rsi), %rbx\n"
	"	movq 8(%rsi), %rbp\n"
	"	movq 16(%rsi), %r12\n"
	"	movq 24(%rsi), %r13\n"
	"	movq 32(%rsi), %r14\n"
	"	movq 40(%rsi), %r15\n"
	"	movq 48(%rsi), %rsp\n"
	"	ret\n");
#endif

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_call_on_stack) "\n"
	".p2align 2\n"
	DX_SYM(dx_call_on_stack) ":\n"
	DX_LANDING
	"	stp x29, x30, [sp, #-16]!\n"
	"	mov x29, sp\n"
	"	mov sp, x0\n"
	"	mov x0, x2\n"
	"	blr x1\n"
	"	mov sp, x29\n"
	"	ldp x29, x30, [sp], #16\n"
	"	ret\n");
#elif defined(__riscv)
/* A frame record as the C compiler makes one, so that a trace walks
 * through: s0 points above the saved s0 and ra. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_call_on_stack) "\n"
	".p2align 2\n"
	DX_SYM(dx_call_on_stack) ":\n"
	DX_LANDING
	"	addi sp, sp, -16\n"
	"	sd ra, 8(sp)\n"
	"	sd s0, 0(sp)\n"
	"	addi s0, sp, 16\n"
	"	mv sp, a0\n"
	"	mv a0, a2\n"
	"	jalr a1\n"
	"	addi sp, s0, -16\n"
	"	ld ra, 8(sp)\n"
	"	ld s0, 0(sp)\n"
	"	addi sp, sp, 16\n"
	"	ret\n");
#elif defined(__arm__)
/* A frame record as clang makes one in Thumb code: r7 at the saved r7,
 * the return address above it. */
__asm__(
	".text\n"
	".syntax unified\n"
	".thumb\n"
	".globl " DX_SYM(dx_call_on_stack) "\n"
	".type " DX_SYM(dx_call_on_stack) ", %function\n"
	".p2align 2\n"
	".thumb_func\n"
	DX_SYM(dx_call_on_stack) ":\n"
	"	push {r7, lr}\n"
	"	mov r7, sp\n"
	"	mov sp, r0\n"
	"	mov r0, r2\n"
	"	blx r1\n"
	"	mov sp, r7\n"
	"	pop {r7, pc}\n");
#elif defined(__i386__)
/* An ebp frame record, as on x86-64; the callee's argument on the new
 * stack, which is 16-byte aligned at the call as cdecl wants. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_call_on_stack) "\n"
	".type " DX_SYM(dx_call_on_stack) ", @function\n"
	".p2align 4\n"
	DX_SYM(dx_call_on_stack) ":\n"
	"	pushl %ebp\n"
	"	movl %esp, %ebp\n"
	"	movl 8(%ebp), %eax\n"
	"	movl 12(%ebp), %ecx\n"
	"	movl 16(%ebp), %edx\n"
	"	movl %eax, %esp\n"
	"	andl $-16, %esp\n"
	"	subl $12, %esp\n"
	"	pushl %edx\n"
	"	calll *%ecx\n"
	"	movl %ebp, %esp\n"
	"	popl %ebp\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_call_on_stack) "\n"
	".p2align 4\n"
	DX_SYM(dx_call_on_stack) ":\n"
	DX_LANDING
	"	pushq %rbp\n"
	"	movq %rsp, %rbp\n"
	"	movq %rdi, %rsp\n"
	"	movq %rdx, %rdi\n"
	"	callq *%rsi\n"
	"	movq %rbp, %rsp\n"
	"	popq %rbp\n"
	"	ret\n");
#endif

#if defined(__aarch64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".p2align 2\n"
	DX_SYM(dx_stack_strip) ":\n"
	DX_LANDING
	"	stp x29, x30, [sp, #-80]!\n"
	"	mov x29, sp\n"
	"	stp x9, x10, [sp, #16]\n"
	"	stp x11, x12, [sp, #32]\n"
	"	stp x13, x14, [sp, #48]\n"
	"	str x15, [sp, #64]\n"
	"	add x0, sp, #80\n"
	"	bl " DX_SYM(dx_stack_strip_c) "\n"
	"	ldp x9, x10, [sp, #16]\n"
	"	ldp x11, x12, [sp, #32]\n"
	"	ldp x13, x14, [sp, #48]\n"
	"	ldr x15, [sp, #64]\n"
	"	ldp x29, x30, [sp], #80\n"
	"	ret\n");
#elif defined(__riscv)
/* Called as an ordinary function (deox.h), so nothing beyond the C
 * convention is kept: the caller's stack pointer is the argument. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".p2align 2\n"
	DX_SYM(dx_stack_strip) ":\n"
	DX_LANDING
	"	mv a0, sp\n"
	"	tail " DX_SYM(dx_stack_strip_c) "\n");
#elif defined(__arm__)
/* Called as an ordinary function, as on RISC-V. */
__asm__(
	".text\n"
	".syntax unified\n"
	".thumb\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".type " DX_SYM(dx_stack_strip) ", %function\n"
	".p2align 2\n"
	".thumb_func\n"
	DX_SYM(dx_stack_strip) ":\n"
	"	mov r0, sp\n"
	"	b " DX_SYM(dx_stack_strip_c) "\n");
#elif defined(__i386__)
/* An ordinary call, as on RISC-V: the caller's stack pointer, above
 * the return address, is the argument. */
__asm__(
	".text\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".type " DX_SYM(dx_stack_strip) ", @function\n"
	".p2align 4\n"
	DX_SYM(dx_stack_strip) ":\n"
	"	pushl %ebp\n"
	"	movl %esp, %ebp\n"
	"	leal 8(%ebp), %eax\n"
	"	subl $4, %esp\n"
	"	pushl %eax\n"
	"	calll " DX_SYM(dx_stack_strip_c) "\n"
	"	movl %ebp, %esp\n"
	"	popl %ebp\n"
	"	ret\n");
#elif defined(__x86_64__)
__asm__(
	".text\n"
	".globl " DX_SYM(dx_stack_strip) "\n"
	".p2align 4\n"
	DX_SYM(dx_stack_strip) ":\n"
	DX_LANDING
	"	pushq %rbp\n"
	"	movq %rsp, %rbp\n"
	"	pushq %rcx\n"
	"	pushq %rdx\n"
	"	pushq %rsi\n"
	"	pushq %rdi\n"
	"	pushq %r8\n"
	"	pushq %r9\n"
	"	pushq %r10\n"
	"	pushq %r11\n"
	"	andq $-16, %rsp\n"
	"	leaq 16(%rbp), %rdi\n"
	"	callq " DX_SYM(dx_stack_strip_c) "\n"
	"	leaq -64(%rbp), %rsp\n"
	"	popq %r11\n"
	"	popq %r10\n"
	"	popq %r9\n"
	"	popq %r8\n"
	"	popq %rdi\n"
	"	popq %rsi\n"
	"	popq %rdx\n"
	"	popq %rcx\n"
	"	popq %rbp\n"
	"	ret\n");
#endif

/* ------------------------------------------------------------------ */
/* Readiness poller                                                    */

/* On Linux the registration of a descriptor is level-triggered and
 * one-shot (EPOLLONESHOT), re-armed with EPOLL_CTL_MOD whenever the set
 * of waits grows and after an event that leaves waits behind. kqueue
 * has a filter per direction, each EV_ONESHOT. The reasons are with
 * the poller in deox.c. */
static int dx_poll_fd = -1;

static bool dx_os_poll_open(void) {
#if defined(__linux__)
	dx_poll_fd = epoll_create1(EPOLL_CLOEXEC);
#else
	dx_poll_fd = kqueue();
#endif
	return dx_poll_fd >= 0;
}

static int dx_os_poll_arm(int fd, int want, int dir, uint64_t mark) {
#if defined(__linux__)
	DX_UNUSED(dir);
	struct epoll_event ev;
	ev.events = EPOLLONESHOT | ((want & DX_WAIT_READ) ? EPOLLIN : 0) | ((want & DX_WAIT_WRITE) ? EPOLLOUT : 0);
	ev.data.u64 = mark;
	if (epoll_ctl(dx_poll_fd, EPOLL_CTL_MOD, fd, &ev) != 0) {
		if (errno != ENOENT || epoll_ctl(dx_poll_fd, EPOLL_CTL_ADD, fd, &ev) != 0) return errno;
	}
#else
	DX_UNUSED(want);
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)fd, dir == 1 ? EVFILT_WRITE : EVFILT_READ, EV_ADD | EV_ONESHOT, 0, 0, (void *)(uintptr_t)mark);
	if (kevent(dx_poll_fd, &ev, 1, NULL, 0, NULL) != 0) return errno;
#endif
	return 0;
}

static void dx_os_poll_disarm(int fd, int want, int dir, uint64_t mark) {
#if defined(__linux__)
	/* What is left is for the tasks that still wait; an event for a
	 * direction nobody waits in any more would only be dropped, so the
	 * kernel is told only when nobody is left at all. */
	if (want == 0) epoll_ctl(dx_poll_fd, EPOLL_CTL_DEL, fd, NULL);
	else dx_os_poll_arm(fd, want, dir, mark);
#else
	DX_UNUSED(want);
	DX_UNUSED(mark);
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)fd, dir == 1 ? EVFILT_WRITE : EVFILT_READ, EV_DELETE, 0, 0, NULL);
	kevent(dx_poll_fd, &ev, 1, NULL, 0, NULL);
#endif
}

static bool dx_os_poll_watch(int fd, uint64_t mark) {
#if defined(__linux__)
	struct epoll_event ev;
	ev.events = EPOLLIN;
	ev.data.u64 = mark;
	return epoll_ctl(dx_poll_fd, EPOLL_CTL_ADD, fd, &ev) == 0;
#else
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)fd, EVFILT_READ, EV_ADD, 0, 0, (void *)(uintptr_t)mark);
	return kevent(dx_poll_fd, &ev, 1, NULL, 0, NULL) == 0;
#endif
}

/* A pipe with a byte in it, made now so that a running program holds
 * no descriptors for this. */
static void dx_os_poll_stop(uint64_t mark) {
	int p[2];
	if (pipe(p) != 0) return;
	if (!dx_os_poll_watch(p[0], mark)) return;
	ssize_t r = write(p[1], "", 1);
	(void)r;
}

static int dx_os_poll_wait(dx_os_pollev *out, int max) {
	if (max > 64) max = 64;
#if defined(__linux__)
	struct epoll_event evs[64];
	int n = epoll_wait(dx_poll_fd, evs, max, -1);
	if (n < 0) {
		if (errno == EINTR) return -1;
		dx_panic_cstr("epoll_wait failed");
	}
	for (int i = 0; i < n; i++) {
		uint32_t e = evs[i].events;
		/* An error or a hang-up ends both directions: neither will
		 * ever see its own event, and the system call each task
		 * tries next says what happened. */
		out[i].dirs = ((e & (EPOLLIN | EPOLLERR | EPOLLHUP)) ? DX_WAIT_READ : 0) | ((e & (EPOLLOUT | EPOLLERR | EPOLLHUP)) ? DX_WAIT_WRITE : 0);
		out[i].mark = evs[i].data.u64;
		out[i].err = (e & EPOLLERR) ? EIO : 0;
	}
#else
	struct kevent evs[64];
	int n = kevent(dx_poll_fd, NULL, 0, evs, max, NULL);
	if (n < 0) {
		if (errno == EINTR) return -1;
		dx_panic_cstr("kevent failed");
	}
	for (int i = 0; i < n; i++) {
		out[i].dirs = evs[i].filter == EVFILT_WRITE ? DX_WAIT_WRITE : DX_WAIT_READ;
		out[i].mark = (uint64_t)(uintptr_t)evs[i].udata;
		out[i].err = (evs[i].flags & EV_ERROR) ? (int)evs[i].data : 0;
	}
#endif
	return n;
}

/* ------------------------------------------------------------------ */
/* Processes and signals                                              */

extern char **environ;

/* The child's environment: the given KEY=VALUE entries, then the
 * parent's entries whose keys they do not override. */
static char **dx_child_env(dx_list_raw *env) {
	dx_string *items = env->items;
	dx_size n = 0;
	while (environ[n] != NULL) n++;
	char **out = dx_xcalloc(env->len + n + 1, sizeof(char *));
	dx_size k = 0;
	for (dx_size i = 0; i < env->len; i++) out[k++] = dx_cstr(items[i]);
	for (dx_size j = 0; j < n; j++) {
		const char *eq = strchr(environ[j], '=');
		dx_size klen = eq ? (dx_size)(eq - environ[j]) : strlen(environ[j]);
		bool overridden = false;
		for (dx_size i = 0; i < env->len && !overridden; i++)
			overridden = items[i].len > klen && dx_str_data(items[i])[klen] == '=' && memcmp(dx_str_data(items[i]), environ[j], klen) == 0;
		if (!overridden) out[k++] = strdup(environ[j]);
	}
	return out;
}

/* The chdir action of posix_spawn: POSIX 2024 named it without the _np,
 * and macOS 26 deprecated the old name for the new one, which earlier
 * releases lack; a build for one of those keeps the old. Bionic has it
 * from API 34, above the android targets' 29, and iOS not at all: there
 * a child given a directory is forked instead (dx_fork_spawn). */
#if defined(__APPLE__)
#include <TargetConditionals.h>
#endif
#if (defined(__ANDROID__) && __ANDROID_API__ < 34) || (defined(TARGET_OS_IPHONE) && TARGET_OS_IPHONE)
#define DX_SPAWN_NO_CHDIR 1
#endif
#ifndef DX_SPAWN_NO_CHDIR
static int dx_spawn_addchdir(posix_spawn_file_actions_t *fa, const char *dir) {
#if defined(__APPLE__) && defined(__ENVIRONMENT_MAC_OS_X_VERSION_MIN_REQUIRED__) && __ENVIRONMENT_MAC_OS_X_VERSION_MIN_REQUIRED__ >= 260000
	return posix_spawn_file_actions_addchdir(fa, dir);
#else
	return posix_spawn_file_actions_addchdir_np(fa, dir);
#endif
}
#endif

#if defined(__ANDROID__) || defined(DX_SPAWN_NO_CHDIR)
/* The command as posix_spawnp would find it on $PATH: what an exec
 * after a fork runs (dx_fork_spawn), and on Android what every spawn
 * runs, since Bionic's posix_spawnp reports a command it cannot run as
 * a child that exits with 127, where glibc's and the BSDs' return the
 * error. One that is nowhere is ENOENT. The path is malloc'd. */
static int dx_spawn_find(const char *cmd, char **path) {
	if (strchr(cmd, '/') != NULL) {
		*path = strdup(cmd);
		return access(cmd, X_OK) == 0 ? 0 : errno;
	}
	const char *dirs = getenv("PATH");
	if (dirs == NULL || *dirs == 0) dirs = "/system/bin:/system/xbin";
	int e = ENOENT;
	for (const char *d = dirs;; d++) {
		const char *end = strchr(d, ':');
		size_t n = end ? (size_t)(end - d) : strlen(d);
		char *full = dx_xmalloc(n + strlen(cmd) + 3);
		snprintf(full, n + strlen(cmd) + 3, "%.*s/%s", (int)n, n > 0 ? d : ".", cmd);
		if (access(full, X_OK) == 0) {
			*path = full;
			return 0;
		}
		if (errno == EACCES) e = EACCES;
		free(full);
		if (end == NULL) break;
		d = end;
	}
	*path = NULL;
	return e;
}

#endif

#if defined(DX_SPAWN_NO_CHDIR)
/* A child given a directory, without posix_spawn's chdir action: fork,
 * and in the child only what may be called there (dup2, fcntl, signal,
 * sigprocmask, chdir, execve), each stream as the file actions would
 * set it; an error before the exec comes back through a pipe closed on
 * exec, so that a directory that is not there is the spawn's error. */
static int dx_fork_spawn(const char *path, char **argv, char **envp, const char *dir, const int dups[3], pid_t *child) {
	int ep[2];
	if (pipe(ep) != 0) return errno; /* pipe2 is iOS 27's */
	dx_cloexec(ep[0]);
	dx_cloexec(ep[1]);
	pid_t pid = fork();
	if (pid < 0) {
		int e = errno;
		close(ep[0]);
		close(ep[1]);
		return e;
	}
	if (pid == 0) {
		int e = 0;
		for (int i = 0; i < 3 && e == 0; i++) {
			if (dups[i] < 0) continue;
			if (dups[i] == i) {
				if (fcntl(i, F_SETFD, 0) != 0) e = errno;
			} else if (dup2(dups[i], i) < 0) {
				e = errno;
			}
		}
		signal(SIGPIPE, SIG_DFL);
		sigset_t none;
		sigemptyset(&none);
		sigprocmask(SIG_SETMASK, &none, NULL);
		if (e == 0 && chdir(dir) != 0) e = errno;
		if (e == 0) {
			execve(path, argv, envp);
			e = errno;
		}
		while (write(ep[1], &e, sizeof e) < 0 && errno == EINTR) {
		}
		_exit(127);
	}
	close(ep[1]);
	int e = 0;
	ssize_t n;
	while ((n = read(ep[0], &e, sizeof e)) < 0 && errno == EINTR) {
	}
	close(ep[0]);
	if (n == (ssize_t)sizeof e) {
		while (waitpid(pid, NULL, 0) < 0 && errno == EINTR) {
		}
		return e;
	}
	*child = pid;
	return 0;
}
#endif

/* Whether s holds a NUL byte, which no argument, name, directory or
 * environment entry of a child can carry: the system would end the
 * string there, and the child would see less than was given. */
static bool dx_has_nul(dx_string s) {
	return s.len > 0 && memchr(dx_str_data(s), 0, s.len) != NULL;
}

static bool dx_spawn_has_nul(dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env) {
	if (dx_has_nul(cmd) || dx_has_nul(dir)) return true;
	dx_string *a = args->items, *v = env->items;
	for (dx_size i = 0; i < args->len; i++)
		if (dx_has_nul(a[i])) return true;
	for (dx_size i = 0; i < env->len; i++)
		if (dx_has_nul(v[i])) return true;
	return false;
}

/* Starts cmd, found on PATH unless it holds a slash. streams says what
 * each of the child's standard streams is (DX_STREAM_*, deox_sys.h): a
 * pipe, whose end is the parent's and given back in fds, non-blocking
 * so reads and writes park; this process's own; the null device; the
 * descriptor given, which stays the caller's; or, for standard error,
 * where standard output goes. fds[i] is -1 for a stream not a pipe. */
int dx_rt_spawn(dx_string cmd, dx_list_raw *args, dx_string dir, dx_list_raw *env, const int streams[3], int *pid, int fds[3]) {
#ifdef DX_SIM
	{
		char what[300];
		snprintf(what, sizeof what, "the child process %.*s", (int)(cmd.len < 200 ? cmd.len : 200), dx_str_data(cmd));
		dx_sim_foreign_at(NULL, what);
	}
#endif
	if (dx_spawn_has_nul(cmd, args, dir, env)) return EINVAL;
	dx_string *items = args->items;
	char **argv = dx_xcalloc(args->len + 2, sizeof(char *));
	argv[0] = dx_cstr(cmd);
	for (dx_size i = 0; i < args->len; i++) argv[i + 1] = dx_cstr(items[i]);
	char **envp = env->len > 0 ? dx_child_env(env) : environ;
	char *cdir = dir.len > 0 ? dx_cstr(dir) : NULL;
	/* p[i] is the pipe of stream i: [0] reads, [1] writes. */
	int p[3][2] = {{-1, -1}, {-1, -1}, {-1, -1}};
	int nul = -1;
	int e = 0;
	for (int i = 0; i < 3 && e == 0; i++) {
		if (streams[i] == DX_STREAM_PIPE) {
			if (pipe(p[i]) != 0) e = errno;
			else dx_cloexec(p[i][0]), dx_cloexec(p[i][1]);
		} else if (streams[i] == DX_STREAM_NULL && nul < 0) {
			nul = open("/dev/null", O_RDWR | O_CLOEXEC);
			if (nul < 0) e = errno;
		}
	}
	posix_spawn_file_actions_t fa;
	posix_spawn_file_actions_init(&fa);
	/* The child gets SIGPIPE back, which this process ignores and a
	 * child would otherwise inherit ignored: `yes | head -1` ends yes
	 * with the signal, as under a shell, rather than with an error of
	 * its own. */
	posix_spawnattr_t at;
	posix_spawnattr_init(&at);
	sigset_t def, none;
	sigemptyset(&def);
	sigaddset(&def, SIGPIPE);
	sigemptyset(&none);
	posix_spawnattr_setsigdefault(&at, &def);
	posix_spawnattr_setsigmask(&at, &none);
	posix_spawnattr_setflags(&at, POSIX_SPAWN_SETSIGDEF | POSIX_SPAWN_SETSIGMASK);
	if (e == 0) {
		/* Each stream in order, so that standard error may follow
		 * standard output to wherever that was sent. */
		for (int i = 0; i < 3; i++) {
			int s = streams[i];
			if (s == DX_STREAM_PIPE) posix_spawn_file_actions_adddup2(&fa, i == 0 ? p[i][0] : p[i][1], i);
			else if (s == DX_STREAM_NULL) posix_spawn_file_actions_adddup2(&fa, nul, i);
			else if (s == DX_STREAM_STDOUT && i == 2) posix_spawn_file_actions_adddup2(&fa, 1, 2);
			else if (s >= 0) posix_spawn_file_actions_adddup2(&fa, s, i);
		}
		pid_t child;
#if defined(DX_SPAWN_NO_CHDIR)
		char *path = NULL;
		if (cdir != NULL) e = dx_spawn_find(argv[0], &path);
		if (e == 0 && cdir != NULL) {
			int dups[3];
			for (int i = 0; i < 3; i++) {
				int s = streams[i];
				dups[i] = s == DX_STREAM_PIPE ? (i == 0 ? p[i][0] : p[i][1])
				        : s == DX_STREAM_NULL ? nul
				        : s == DX_STREAM_STDOUT && i == 2 ? 1
				        : s >= 0 ? s : -1;
			}
			e = dx_fork_spawn(path, argv, envp, cdir, dups, &child);
		} else if (e == 0) {
#if defined(__ANDROID__)
			e = dx_spawn_find(argv[0], &path);
			if (e == 0) e = posix_spawn(&child, path, &fa, &at, argv, envp);
#else
			e = posix_spawnp(&child, argv[0], &fa, &at, argv, envp);
#endif
		}
		free(path);
#elif defined(__ANDROID__)
		char *path = NULL;
		e = dx_spawn_find(argv[0], &path);
		if (e == 0) e = posix_spawn(&child, path, &fa, &at, argv, envp);
		free(path);
#else
		if (cdir != NULL) e = dx_spawn_addchdir(&fa, cdir);
		if (e == 0) e = posix_spawnp(&child, argv[0], &fa, &at, argv, envp);
#endif
		if (e == 0) *pid = (int)child;
	}
	posix_spawnattr_destroy(&at);
	posix_spawn_file_actions_destroy(&fa);
	for (dx_size i = 0; i < args->len + 1; i++) free(argv[i]);
	free(argv);
	free(cdir);
	if (envp != environ) {
		for (char **q = envp; *q != NULL; q++) free(*q);
		free(envp);
	}
	if (nul >= 0) close(nul);
	/* The child's ends, which it now holds for itself. */
	for (int i = 0; i < 3; i++) {
		int child_end = i == 0 ? 0 : 1;
		if (p[i][child_end] >= 0) close(p[i][child_end]);
		p[i][child_end] = -1;
	}
	for (int i = 0; i < 3; i++) {
		int mine = p[i][i == 0 ? 1 : 0];
		if (e != 0 && mine >= 0) close(mine), mine = -1;
		if (mine >= 0) dx_set_nonblock(mine);
		fds[i] = mine;
	}
	return e;
}

/* A pipe for two children to share, as `a | b` gives them: both ends
 * blocking, since the children are the ones who use them, and closed
 * on exec, so that only the child given an end holds it. */
int dx_rt_pipe(int fds[2]) {
	int p[2];
	if (pipe(p) != 0) return errno;
	dx_cloexec(p[0]);
	dx_cloexec(p[1]);
	fds[0] = p[0];
	fds[1] = p[1];
	return 0;
}

#if defined(__linux__)
#include <sys/syscall.h>
#ifndef SYS_pidfd_open
#define SYS_pidfd_open 434 /* the same number on every architecture */
#endif
#endif

/* A descriptor that turns readable once the child has exited, for the
 * poller to wake the waiting task on, or -1 when the system gives
 * none: a pidfd on Linux 5.3 and later, and elsewhere a kqueue that
 * watches the child's exit, since a kqueue's own descriptor is
 * readable while it holds an event. A child that is gone already, or a
 * system that refuses (seccomp, an old kernel), is -1 too, and the
 * caller polls. */
static int dx_exit_fd(int pid) {
#if defined(__linux__)
	return (int)syscall(SYS_pidfd_open, (pid_t)pid, 0); /* close-on-exec */
#else
	int kq = kqueue();
	if (kq < 0) return -1;
	dx_cloexec(kq);
	struct kevent ev;
	EV_SET(&ev, (uintptr_t)pid, EVFILT_PROC, EV_ADD | EV_ONESHOT, NOTE_EXIT, 0, NULL);
	if (kevent(kq, &ev, 1, NULL, 0, NULL) != 0) {
		close(kq);
		return -1;
	}
	return kq;
#endif
}

/* Reaps the child: its exit status, or 128 plus the signal that ended
 * it. A child still running is waited for through the poller, which
 * parks the task, not its worker thread, until the child exits
 * (dx_exit_fd). Where the system gives no descriptor for that, and
 * under simulation, the wait polls with a backoff that tops out at ten
 * milliseconds, so it never holds a worker thread either. */
int dx_rt_wait(int pid, dx_int *status) {
	int64_t backoff = 100000;
	bool waited = false;
	for (;;) {
		int st;
		pid_t r = waitpid((pid_t)pid, &st, WNOHANG);
		if (r == (pid_t)pid) {
			if (WIFEXITED(st)) *status = WEXITSTATUS(st);
			else if (WIFSIGNALED(st)) *status = 128 + WTERMSIG(st);
			else *status = -1;
			return 0;
		}
		if (r < 0) {
			if (dx_errno() == EINTR) continue;
			return dx_errno();
		}
#ifndef DX_SIM
		if (!waited) {
			waited = true;
			int fd = dx_exit_fd(pid);
			if (fd >= 0) {
				dx_wait_fd(fd, DX_WAIT_READ);
				close(fd);
				continue;
			}
		}
#endif
		dx_sleep_ns(backoff);
		if (backoff < 10000000) backoff *= 2;
	}
}

int dx_rt_kill(int pid, int signo) {
	return kill((pid_t)pid, signo) == 0 ? 0 : errno;
}


/* Signals: the handler writes the number to a pipe; a task of the
 * runtime reads it and offers the signal to every channel subscribed
 * to it, dropping it when the channel is full. */
static int dx_sig_pipe[2] = {-1, -1};
static pthread_mutex_t dx_sig_mu = PTHREAD_MUTEX_INITIALIZER;
static struct { int signo; dx_chan *c; uint32_t tag; } dx_sig_subs[64];
static int dx_sig_n;

static void dx_sig_handler(int signo) {
	unsigned char b = (unsigned char)signo;
	int saved = errno;
	ssize_t r = write(dx_sig_pipe[1], &b, 1);
	(void)r;
	errno = saved;
}

static void dx_sig_pump(void *ctx) {
	(void)ctx;
	for (;;) {
		unsigned char buf[64];
		ssize_t n = read(dx_sig_pipe[0], buf, sizeof buf);
		if (n < 0) {
			if (dx_errno() == EINTR) continue;
			if (dx_errno() == EAGAIN || dx_errno() == EWOULDBLOCK) {
				if (dx_wait_fd(dx_sig_pipe[0], DX_WAIT_READ) != 0) return;
				continue;
			}
			return;
		}
		for (ssize_t i = 0; i < n; i++) {
			pthread_mutex_lock(&dx_sig_mu);
			for (int j = 0; j < dx_sig_n; j++) {
				if (dx_sig_subs[j].signo != buf[i]) continue;
				uint32_t tag = dx_sig_subs[j].tag;
				dx_chan_try_send(dx_sig_subs[j].c, &tag);
			}
			pthread_mutex_unlock(&dx_sig_mu);
		}
	}
}

void dx_rt_signal_notify(int signo, dx_chan *c, uint32_t tag) {
	atomic_store(&dx_signals_heard, 1);
	pthread_mutex_lock(&dx_sig_mu);
	if (dx_sig_pipe[0] < 0) {
		if (pipe(dx_sig_pipe) != 0) dx_panic_cstr("cannot create the signal pipe");
		dx_set_nonblock(dx_sig_pipe[0]);
		dx_set_nonblock(dx_sig_pipe[1]);
		dx_spawn(dx_sig_pump, NULL);
	}
	if (dx_sig_n < 64) {
		dx_sig_subs[dx_sig_n].signo = signo;
		dx_sig_subs[dx_sig_n].c = dx_chan_copy(c);
		dx_sig_subs[dx_sig_n].tag = tag;
		dx_sig_n++;
	}
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = dx_sig_handler;
	sa.sa_flags = SA_RESTART;
	sigemptyset(&sa.sa_mask);
	sigaction(signo, &sa, NULL);
	pthread_mutex_unlock(&dx_sig_mu);
}

/* The CPU's features on arm64, as each system reports them: Linux and
 * FreeBSD in the auxiliary vector's HWCAP bits, which are the same on
 * both, OpenBSD as the register itself, macOS by name. NetBSD's
 * answer is a struct of every ID register, not read yet: none. */
#if defined(__aarch64__)
#if defined(__linux__) || defined(__FreeBSD__)
#include <sys/auxv.h>
#elif defined(__OpenBSD__)
#include <sys/sysctl.h>
#include <machine/cpu.h>
#elif defined(__APPLE__)
#include <sys/sysctl.h>
#endif

#if defined(__APPLE__)
static bool dx_os_cpu_has(const char *name, bool otherwise) {
	int v = 0;
	size_t n = sizeof v;
	if (sysctlbyname(name, &v, &n, NULL, 0) != 0) return otherwise;
	return v != 0;
}
#endif

static uint64_t dx_os_cpu_arm64(void) {
	uint64_t w = 0;
#if defined(__linux__) || defined(__FreeBSD__)
	unsigned long h = 0;
#if defined(__linux__)
	h = getauxval(AT_HWCAP);
#else
	elf_aux_info(AT_HWCAP, &h, sizeof h);
#endif
	if (h & (1ul << 3)) w |= DX_CPU_AES;
	if (h & (1ul << 4)) w |= DX_CPU_CLMUL;
	if (h & (1ul << 5)) w |= DX_CPU_SHA1;
	if (h & (1ul << 6)) w |= DX_CPU_SHA2;
	if (h & (1ul << 17)) w |= DX_CPU_SHA3;
	if (h & (1ul << 21)) w |= DX_CPU_SHA512;
#elif defined(__OpenBSD__)
	int mib[2] = { CTL_MACHDEP, CPU_ID_AA64ISAR0 };
	uint64_t isar0 = 0;
	size_t n = sizeof isar0;
	if (sysctl(mib, 2, &isar0, &n, NULL, 0) == 0) w = dx_cpu_arm64_isar0(isar0);
#elif defined(__APPLE__)
	/* Every Apple core has AES, PMULL, SHA1 and SHA2; the names are
	 * macOS 12's, and an older system answers for none of them. */
	if (dx_os_cpu_has("hw.optional.arm.FEAT_AES", true)) w |= DX_CPU_AES;
	if (dx_os_cpu_has("hw.optional.arm.FEAT_PMULL", true)) w |= DX_CPU_CLMUL;
	if (dx_os_cpu_has("hw.optional.arm.FEAT_SHA1", true)) w |= DX_CPU_SHA1;
	if (dx_os_cpu_has("hw.optional.arm.FEAT_SHA256", true)) w |= DX_CPU_SHA2;
	if (dx_os_cpu_has("hw.optional.arm.FEAT_SHA512", false)) w |= DX_CPU_SHA512;
	if (dx_os_cpu_has("hw.optional.arm.FEAT_SHA3", false)) w |= DX_CPU_SHA3;
#endif
	return w;
}
#endif
