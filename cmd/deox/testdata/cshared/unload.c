/* The host of TestCSharedUnload (#2272), as a plug-in host does on a
 * rescan: three times over, it opens a deox shared library, calls its
 * export, closes it, and waits 200 ms while the runtime's threads,
 * started by the first call, go on running. A library that unloading
 * unmapped left those threads in unmapped text, and the host died of
 * SIGSEGV with nothing printed, on some runs. On Linux the host also
 * reads /proc/self/maps after each close, which says every time
 * whether the library is still mapped. */
#define _POSIX_C_SOURCE 200809L
#include <dlfcn.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <time.h>

/* Whether path is mapped in this process: "yes", "no", or "?" where
 * there is no /proc/self/maps to say. */
static const char *mapped(const char *path) {
	FILE *f = fopen("/proc/self/maps", "r");
	if (f == NULL) return "?";
	char line[4096];
	const char *found = "no";
	while (fgets(line, sizeof line, f) != NULL) {
		if (strstr(line, path) != NULL) {
			found = "yes";
			break;
		}
	}
	fclose(f);
	return found;
}

int main(int argc, char **argv) {
	if (argc != 2) {
		printf("usage: unload LIBRARY\n");
		return 2;
	}
	for (int round = 1; round <= 3; round++) {
		void *lib = dlopen(argv[1], RTLD_NOW | RTLD_LOCAL);
		if (lib == NULL) {
			printf("round %d: dlopen: %s\n", round, dlerror());
			return 1;
		}
		int64_t (*run)(int64_t);
		/* POSIX's way to take a function from dlsym, which ISO C
		 * does not let an object pointer be converted to. */
		*(void **)&run = dlsym(lib, "churn_run");
		if (run == NULL) {
			printf("round %d: no churn_run: %s\n", round, dlerror());
			return 1;
		}
		int64_t got = run(1000);
		if (dlclose(lib) != 0) {
			printf("round %d: dlclose: %s\n", round, dlerror());
			return 1;
		}
		struct timespec ts = {0, 200 * 1000 * 1000};
		nanosleep(&ts, NULL);
		printf("round %d: %lld, mapped %s\n", round, (long long)got, mapped(argv[1]));
		fflush(stdout);
	}
	return 0;
}
