/* The host of testdata/carchive/twoa and twob, two deox static
 * libraries in one program, which do not link (#2274). */
#include <stdio.h>
#include "libtwoa.h"
#include "libtwob.h"

int main(void) {
	printf("%ld %ld\n", (long)twoa_get(), (long)twob_get());
	return 0;
}
