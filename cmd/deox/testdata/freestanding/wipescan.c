/* A host that looks at the stacks after an interrupt-time panic
 * (docs/freestanding.md, "Panics"; #2447), on a board:
 * TestSwitchPanicWipe writes the board host's source (internal/board)
 * after three defines that rename its dx_host_panic, its
 * dx_host_stack_wipeable and its call of dx_start, and this after it,
 * in one file. The program notes each context's stack with
 * wipescan_note and has wipescan_tell count, in each noted stack and in
 * the program's own, the words that hold its marker and those that
 * hold its data. dx_host_panic says the message and counts them again,
 * then ends the machine as a program's return does. Its
 * dx_host_stack_wipeable answers WIPE_MAIN: 1, as the board's, or 0,
 * which leaves the program's own stack as it was; wipescan_mode answers
 * WIPE_MODE, the shape wipeodd.dx plants. */
#undef dx_host_panic
#undef dx_host_stack_wipeable
#undef dx_start

#ifndef WIPE_MAIN
#define WIPE_MAIN 1
#endif
#ifndef WIPE_MODE
#define WIPE_MODE 0
#endif
#ifndef WIPE_FP
#define WIPE_FP 0
#endif

/* The words the programs plant (switchwipe, switchreuse). */
#define WIPE_MARKER 0x5ec2e7a1u
#define WIPE_DATA 0xda7ada7au

void dx_start(void);
void board_program(void) { dx_start(); }

_Bool dx_host_stack_wipeable(uintptr_t *low, uintptr_t *top) {
	*low = (uintptr_t)_stack_bottom;
	*top = (uintptr_t)_stack_top;
	return WIPE_MAIN;
}

/* The shape wipeodd plants, its WIPE_MODE (wipeodd.dx). */
uint32_t wipescan_mode(void) { return WIPE_MODE; }

static uintptr_t scan_low[4], scan_top[4];
static int scan_n;

void wipescan_note(unsigned long long low, unsigned long long bytes) {
	if (scan_n < 4) {
		scan_low[scan_n] = (uintptr_t)low;
		scan_top[scan_n] = (uintptr_t)(low + bytes);
		scan_n++;
	}
}

static void scan_say(const char *s) {
	size_t n = 0;
	while (s[n])
		n++;
	dx_host_write(1, s, n);
}

static void scan_num(uint32_t v) {
	char b[12];
	int i = sizeof b;
	do {
		b[--i] = (char)('0' + v % 10);
		v /= 10;
	} while (v);
	dx_host_write(1, b + i, sizeof b - i);
}

/* One stack's count: its markers, then its data words. */
static void scan_one(const char *name, uintptr_t low, uintptr_t top) {
	uint32_t m = 0, d = 0;
	for (uintptr_t a = low; a + 4 <= top; a += 4) {
		uint32_t w = *(volatile uint32_t *)a;
		m += w == WIPE_MARKER;
		d += w == WIPE_DATA;
	}
	scan_say(" ");
	scan_say(name);
	scan_say(" ");
	scan_num(m);
	scan_say("/");
	scan_num(d);
}

/* "WHEN: context 1 M/D ... main M/D": each stack's markers and data,
 * WHEN 0 "before", 1 "released" or 2 "after". */
void wipescan_tell(uint32_t when) {
	static const char *const names[4] = {"context 1", "context 2", "context 3", "context 4"};
	static const char *const whens[3] = {"before", "released", "after"};
	scan_say(whens[when < 3 ? when : 2]);
	scan_say(":");
	for (int i = 0; i < scan_n; i++)
		scan_one(names[i], scan_low[i], scan_top[i]);
	scan_one("main", (uintptr_t)_stack_bottom, (uintptr_t)_stack_top);
	scan_say("\n");
}

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
#if WIPE_FP && defined(__ARM_FP)
	/* A host's FP instruction after the wipe (switchfpwipe.dx): on the
	 * M33 the first one in handler mode fills a lazy FP frame reserved
	 * on the interrupted context's stack, unless the panic cancelled it. */
	__asm__ volatile("vmov.f32 s0, s0" ::: "memory");
#endif
	dx_host_write(1, "panic: ", 7);
	dx_host_write(1, msg, len);
	dx_host_write(1, "\n", 1);
	wipescan_tell(2);
	board_exit(0);
}
