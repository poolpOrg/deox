/* The host of TestCShared: loads two shared libraries built from
 * different packages, greet and tally, and calls both from its main
 * thread and from four threads of its own at once. Each starts a
 * runtime of its own and shows nothing of it. */
#define _POSIX_C_SOURCE 200809L
#include <dlfcn.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>

/* What greet calls to learn which thread it runs on. */
uint64_t host_thread(void);
uint64_t host_thread(void) {
	return (uint64_t)(uintptr_t)pthread_self();
}

static int (*greet_add)(int, int);
static int64_t (*greet_square)(int64_t);
static int64_t (*greet_sum)(int64_t);
static uint64_t (*greet_where)(int64_t);
static int64_t (*tally_count)(void);
static int64_t (*tally_sum)(void);

static void *sym(void *lib, const char *name) {
	void *p = dlsym(lib, name);
	if (p == NULL) {
		printf("no %s: %s\n", name, dlerror());
	}
	return p;
}

static void *run(void *p) {
	long k = (long)p;
	for (int i = 0; i < 200; i++) {
		int64_t n = 1000 + k + i;
		if (greet_sum(n) != n * (n - 1) / 2) return "greet_sum";
		if (greet_add(i, (int)k) != i + (int)k) return "greet_add";
		if (tally_sum() != 129) return "tally_sum";
		if (tally_count() != 10) return "tally_count";
		if (greet_where(3) != host_thread()) return "greet_where";
	}
	return NULL;
}

int main(int argc, char **argv) {
	if (argc != 3) {
		printf("usage: host libgreet libtally\n");
		return 2;
	}
	void *greet = dlopen(argv[1], RTLD_NOW | RTLD_GLOBAL);
	void *tally = dlopen(argv[2], RTLD_NOW | RTLD_GLOBAL);
	if (greet == NULL || tally == NULL) {
		printf("dlopen: %s\n", dlerror());
		return 1;
	}
	/* A function pointer from dlsym's object pointer, as POSIX allows. */
	*(void **)&greet_add = sym(greet, "greet_add");
	*(void **)&greet_square = sym(greet, "greet_square");
	*(void **)&greet_sum = sym(greet, "greet_sum");
	*(void **)&greet_where = sym(greet, "greet_where");
	*(void **)&tally_count = sym(tally, "tally_count");
	*(void **)&tally_sum = sym(tally, "tally_sum");
	const int32_t *version = sym(greet, "greet_version");
	if (!greet_add || !greet_square || !greet_sum || !greet_where || !tally_count || !tally_sum || !version) return 1;
	int hidden = dlsym(greet, "dx_callback_call") == NULL && dlsym(tally, "dx_callback_call") == NULL;

	printf("version=%d square=%lld sum=%lld count=%lld tally=%lld runtime hidden=%d\n", *version,
	       (long long)greet_square(7), (long long)greet_sum(100), (long long)tally_count(),
	       (long long)tally_sum(), hidden);
	pthread_t th[4];
	for (long k = 0; k < 4; k++) {
		if (pthread_create(&th[k], NULL, run, (void *)k) != 0) return 1;
	}
	int bad = 0;
	for (int k = 0; k < 4; k++) {
		void *r;
		pthread_join(th[k], &r);
		if (r != NULL) {
			printf("thread %d: wrong %s\n", k, (const char *)r);
			bad = 1;
		}
	}
	if (!bad) printf("threads agree\n");
	return bad;
}
