/* The host's IRQ0 handler for switchfpwipe.dx (TestSwitchPanicWipe,
 * #2447): it runs the program's fpirq_body, which panics, between
 * dx_interrupt_enter and dx_interrupt_leave, on the switch's interrupt
 * stack, and runs no FP instruction itself, so the lazy FP frame the
 * interrupt reserved on the context's stack is still pending when the
 * panic zeroes the stacks. */
unsigned long long dx_interrupt_enter(unsigned long long low);
void dx_interrupt_leave(unsigned long long limit);
void fpirq_body(void);
extern uint32_t runtime_switch_irq_low;

void IRQ0_Handler(void) {
	unsigned long long limit = dx_interrupt_enter(runtime_switch_irq_low);
	fpirq_body();
	dx_interrupt_leave(limit);
}
