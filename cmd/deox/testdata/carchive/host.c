/* The host of TestCArchive: calls the library from its main thread and
 * from four threads of its own at once. With an argument "bench" it
 * times a call that runs on the calling thread against one handed to
 * the library's scheduler instead (BenchmarkCArchiveCall). */
#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <signal.h>
#include <stdio.h>
#include <string.h>
#include <time.h>

#include "libgreet.h"

/* What the library calls to learn which thread it runs on. */
uint64_t host_thread(void);
uint64_t host_thread(void) {
	return (uint64_t)(uintptr_t)pthread_self();
}

static volatile sig_atomic_t pipes;

static void on_pipe(int signo) {
	(void)signo;
	pipes++;
}

static void *run(void *p) {
	long k = (long)p;
	uint64_t self = host_thread();
	for (int i = 0; i < 200; i++) {
		int64_t n = 1000 + k + i;
		if (greet_sum(n) != n * (n - 1) / 2) return "sum";
		if (greet_add(i, (int)k) != i + (int)k) return "add";
		if (greet_square(i % 10) != (i % 10) * (i % 10)) return "square";
		if (greet_where_task() == self) return "where_task, on the calling thread";
	}
	/* A million calls in all, each on the thread that made it. */
	for (int i = 0; i < 250000; i++) {
		if (greet_where(i % 8) != self) return "where, off the calling thread";
	}
	return NULL;
}

static double now_ns(void) {
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (double)ts.tv_sec * 1e9 + (double)ts.tv_nsec;
}

static int bench(void) {
	enum { N = 200000 };
	greet_where(0);
	double t0 = now_ns();
	for (int i = 0; i < N; i++) greet_where(0);
	double t1 = now_ns();
	for (int i = 0; i < N / 10; i++) greet_where_task();
	double t2 = now_ns();
	printf("%.0f %.0f\n", (t1 - t0) / N, (t2 - t1) / (N / 10));
	return 0;
}

int main(int argc, char **argv) {
	if (argc > 1 && strcmp(argv[1], "bench") == 0) return bench();
	struct sigaction sa, was;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = on_pipe;
	sigemptyset(&sa.sa_mask);
	sigaction(SIGPIPE, &sa, NULL);

	struct Point p = {3, 4};
	printf("version=%d add=%d square=%lld norm2=%g sum=%lld\n", greet_version, greet_add(2, 3),
	       (long long)greet_square(7), greet_norm2(&p), (long long)greet_sum(100));
	int bad = 0;
	if (greet_where(3) != host_thread()) {
		printf("main thread: where ran elsewhere\n");
		bad = 1;
	}
	if (greet_where_task() == host_thread()) {
		printf("main thread: where_task ran here\n");
		bad = 1;
	}
	pthread_t th[4];
	for (long k = 0; k < 4; k++) {
		if (pthread_create(&th[k], NULL, run, (void *)k) != 0) return 1;
	}
	for (int k = 0; k < 4; k++) {
		void *r;
		pthread_join(th[k], &r);
		if (r != NULL) {
			printf("thread %d: wrong %s\n", k, (const char *)r);
			bad = 1;
		}
	}
	if (!bad) printf("threads agree\n");

	bool failed = greet_closed_write();
	sigaction(SIGPIPE, NULL, &was);
	printf("closed write failed=%d handler kept=%d raised=%d\n", failed, was.sa_handler == on_pipe, (int)pipes);
	return bad;
}
