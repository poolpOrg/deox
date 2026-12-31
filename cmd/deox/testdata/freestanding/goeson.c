/* A host that goes on after a panic (docs/freestanding.md, "Panics";
 * #2374), on a board: TestBoardPanicReturn writes the board host's
 * source (internal/board) after two defines that rename its
 * dx_host_panic and its call of dx_start, and this after it, in one
 * file. Its dx_host_panic says the message and does not end the
 * machine: it leaves the panic's frames for a fresh stack, from the
 * top, and goes on there in host_goes_on, which says whether
 * interrupts are masked where control came back to the host, then
 * ends the machine as a program's return does. For a panic in thread
 * mode on the main stack alone, as these programs' are: one taken in an
 * interrupt's handler would go on in handler mode, its exception still
 * active, which this does not undo. */
#undef dx_host_panic
#undef dx_start

void dx_start(void);
void board_program(void) { dx_start(); }

static int host_masked(void) {
	uint32_t m;
#if defined(__arm__)
	__asm__ volatile("mrs %0, primask" : "=r"(m));
	return (m & 1) != 0;
#else
	__asm__ volatile("csrr %0, mstatus" : "=r"(m));
	return (m & 8) == 0;
#endif
}

__attribute__((noreturn, used)) void host_goes_on(void) {
	static const char yes[] = "the host goes on with interrupts masked\n";
	static const char no[] = "the host goes on with interrupts not masked\n";
	if (host_masked())
		dx_host_write(1, yes, sizeof yes - 1);
	else
		dx_host_write(1, no, sizeof no - 1);
	board_exit(0);
}

__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	dx_host_write(2, "panic: ", 7);
	dx_host_write(2, msg, len);
	dx_host_write(2, "\n", 1);
#if defined(__arm__)
	__asm__ volatile("mov sp, %0\n\tb host_goes_on" : : "r"(_stack_top));
#else
	__asm__ volatile("mv sp, %0\n\tj host_goes_on" : : "r"(_stack_top));
#endif
	__builtin_unreachable();
}
