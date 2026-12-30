/* TestAndroidLibrary's host for testdata/cshared/panicky: it opens the
 * library named by its first argument, calls the export that panics
 * with the token its second argument gives, and says what it reached.
 * A panic aborts the process inside the call (docs/mobile.md), so
 * "returned" is never printed. */
#include <dlfcn.h>
#include <stdio.h>
#include <stdlib.h>

int main(int argc, char **argv) {
	if (argc != 3) return 2;
	void *h = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
	if (h == NULL) {
		printf("dlopen: %s\n", dlerror());
		return 2;
	}
	int (*go)(int);
	*(void **)&go = dlsym(h, "panicky_go");
	if (go == NULL) {
		printf("dlsym: %s\n", dlerror());
		return 2;
	}
	printf("calling\n");
	fflush(stdout);
	int r = go(atoi(argv[2]));
	printf("returned %d\n", r);
	return 0;
}
