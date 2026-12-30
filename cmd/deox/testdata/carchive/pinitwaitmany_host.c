/* The host of testdata/carchive/pinitwaitmany (#2293): host_hook, which
 * the initialiser's 65 tasks call, calls an export back at once. */
#include <stdio.h>
#include "libpinitwaitmany.h"

int host_hook(void) {
	long s = pinitwaitmany_seven();
	printf("hook: seven %ld\n", s);
	fflush(stdout);
	return (int)s;
}

int main(void) {
	printf("get %ld\n", (long)pinitwaitmany_get());
	return 0;
}
