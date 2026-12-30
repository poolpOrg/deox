/* The host of testdata/carchive/pinitbg (#2273): its host_hook, which a
 * task the library's initialiser started calls, calls an export back;
 * main waits long enough for that task to have printed. */
#define _POSIX_C_SOURCE 200809L
#include <stdio.h>
#include <time.h>
#include "libpinitbg.h"

int host_hook(void) {
	long s = pinitbg_seven();
	printf("hook: seven %ld\n", s);
	fflush(stdout);
	return (int)s;
}

int main(void) {
	printf("get %ld\n", (long)pinitbg_get());
	fflush(stdout);
	struct timespec half = { 0, 500000000L };
	nanosleep(&half, NULL);
	return 0;
}
