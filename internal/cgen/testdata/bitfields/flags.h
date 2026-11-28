/* Bit-fields as a C header writes them: a register of flags, and a
   packet whose runs of bit-fields lie between other fields, with a
   signed width, a bool and a 40-bit address after a zero width. */
#include <stdint.h>
#include <stdbool.h>
struct bf_reg { unsigned enable : 1; unsigned mode : 3; unsigned : 4; unsigned count : 24; };
struct bf_packet {
	char tag;
	unsigned lo : 3;
	unsigned hi : 30;
	uint8_t x;
	int delta : 5;
	bool urgent : 1;
	unsigned : 0;
	uint64_t addr : 40;
};
struct bf_packet bf_make(int seed);
long long bf_sum(const struct bf_packet *p);
struct bf_reg bf_reg_echo(struct bf_reg r);
