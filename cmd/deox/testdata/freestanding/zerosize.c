/* C's size of zerosize.dx's @c struct Hdr, a uint32_t and a trailing
 * zero-length array (TestFreeZeroSize, #2492). */
#include <stdint.h>

struct zs_hdr {
	uint32_t len;
	uint8_t data[0];
};

uint64_t zs_c_hdr_size(void) { return sizeof(struct zs_hdr); }
