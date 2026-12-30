/* The host of testdata/carchive/pinitwaitb (#2293): host_hook waits
 * 300 ms, by when the initialisers' task is parked in its join, then
 * calls an export back. */
#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <time.h>
#include "libpinitwaitb.h"

int host_hook(void) {
	struct timespec d = { 0, 300000000L };
	nanosleep(&d, NULL);
	long s = pinitwaitb_seven();
	printf("hook: seven %ld\n", s);
	fflush(stdout);
	return (int)s;
}

int main(void) {
	printf("get %ld\n", (long)pinitwaitb_get());
	return 0;
}
