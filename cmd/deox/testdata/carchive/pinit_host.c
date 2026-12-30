/* The host of testdata/carchive/pinit (#2273): its host_hook, which the
 * library's initialiser calls, calls an export of the library back. */
#include <stdio.h>
#include "libpinit.h"

int host_hook(void) {
	long s = pinit_seven();
	printf("hook: seven %ld\n", s);
	fflush(stdout);
	return (int)s;
}

int main(void) {
	printf("get %ld\n", (long)pinit_get());
	return 0;
}
