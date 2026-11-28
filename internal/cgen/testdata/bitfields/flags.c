/* What main.dx calls, linked with it: C sets the bit-fields that
   deoxlang reads, and reads those it sets. */
#include "flags.h"

struct bf_packet bf_make(int seed) {
	struct bf_packet p = {0};
	p.tag = 'P';
	p.lo = seed;
	p.hi = seed * 100000;
	p.x = 200;
	p.delta = -seed;
	p.urgent = seed & 1;
	p.addr = 0x123456789AULL;
	return p;
}

long long bf_sum(const struct bf_packet *p) {
	return p->tag + p->lo + p->hi + p->x + p->delta + p->urgent + (long long)p->addr;
}

struct bf_reg bf_reg_echo(struct bf_reg r) {
	r.enable = !r.enable;
	r.mode = r.mode + 1;
	r.count = r.count * 2;
	return r;
}
