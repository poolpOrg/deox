/* The host of TestCArchive: calls the library from its main thread and
 * from four threads of its own at once. */
#include <pthread.h>
#include <stdio.h>

#include "libgreet.h"

static void *run(void *p) {
	long k = (long)p;
	for (int i = 0; i < 200; i++) {
		int64_t n = 1000 + k + i;
		if (greet_sum(n) != n * (n - 1) / 2) return "sum";
		if (greet_add(i, (int)k) != i + (int)k) return "add";
		if (greet_square(i % 10) != (i % 10) * (i % 10)) return "square";
	}
	return NULL;
}

int main(void) {
	struct Point p = {3, 4};
	printf("version=%d add=%d square=%lld norm2=%g sum=%lld\n", greet_version, greet_add(2, 3),
	       (long long)greet_square(7), greet_norm2(&p), (long long)greet_sum(100));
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
