/* C's sizes of zerosize.dx's @c structs (TestFreeZeroSize, #2492): Hdr,
 * a uint32_t and a trailing zero-length array; OnlyZero, a zero-length
 * array alone; Mid, one between two uint8_ts. */
#include <stdint.h>

struct zs_hdr {
	uint32_t len;
	uint8_t data[0];
};

uint64_t zs_c_hdr_size(void) { return sizeof(struct zs_hdr); }

struct zs_only_zero {
	uint8_t data[0];
};

uint64_t zs_c_only_zero_size(void) { return sizeof(struct zs_only_zero); }

struct zs_mid {
	uint8_t a;
	uint32_t z[0];
	uint8_t b;
};

uint64_t zs_c_mid_size(void) { return sizeof(struct zs_mid); }
