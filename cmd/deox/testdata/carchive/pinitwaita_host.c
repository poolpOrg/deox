/* The host of testdata/carchive/pinitwaita (#2293): host_hook, which a
 * task the initialiser waits for calls, calls an export back at once. */
#include <stdio.h>
#include "libpinitwaita.h"

int host_hook(void) {
	long s = pinitwaita_seven();
	printf("hook: seven %ld\n", s);
	fflush(stdout);
	return (int)s;
}

int main(void) {
	printf("get %ld\n", (long)pinitwaita_get());
	return 0;
}
