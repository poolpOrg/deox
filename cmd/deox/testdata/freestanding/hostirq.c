/* A host's own interrupt handler for IRQ0 that overruns the program's
 * interrupt stack (TestSwitchHostHandlerOverrun, #2447): it fills a
 * local of 2,560 bytes, more than the 2 KiB stack it runs on, from its
 * lowest word up, as a handler with a large buffer would. It is the
 * host's, outside the program's objects, so the build's sum of the
 * interrupt's chain cannot see it, and only the canary can. */
#include <stdint.h>

void IRQ0_Handler(void) {
	volatile uint32_t big[640];
	for (int i = 0; i < 640; i++) big[i] = 0xB16B00B5u ^ (uint32_t)i;
}
