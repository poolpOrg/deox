/* What C offers without a runtime: OS threads, a mutex and a condition
 * variable per hand-off, and a thread per task in the storm. */
#include <pthread.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

static long now_ms(void) { struct timespec ts; clock_gettime(CLOCK_MONOTONIC, &ts); return ts.tv_sec * 1000 + ts.tv_nsec / 1000000; }

typedef struct { pthread_mutex_t mu; pthread_cond_t cv; int full; long v; } slot;
static void put(slot *s, long v) { pthread_mutex_lock(&s->mu); while (s->full) pthread_cond_wait(&s->cv, &s->mu); s->full = 1; s->v = v; pthread_cond_broadcast(&s->cv); pthread_mutex_unlock(&s->mu); }
static long take(slot *s) { pthread_mutex_lock(&s->mu); while (!s->full) pthread_cond_wait(&s->cv, &s->mu); s->full = 0; long v = s->v; pthread_cond_broadcast(&s->cv); pthread_mutex_unlock(&s->mu); return v; }

static slot a = { PTHREAD_MUTEX_INITIALIZER, PTHREAD_COND_INITIALIZER, 0, 0 };
static slot b = { PTHREAD_MUTEX_INITIALIZER, PTHREAD_COND_INITIALIZER, 0, 0 };
static long rounds = 200000;
static void *pinger(void *arg) { (void)arg; for (long i = 0; i < rounds; i++) { put(&a, i); take(&b); } return NULL; }

static pthread_mutex_t smu = PTHREAD_MUTEX_INITIALIZER;
static long ssum;
static void *one(void *arg) { (void)arg; pthread_mutex_lock(&smu); ssum += 1; pthread_mutex_unlock(&smu); return NULL; }

int main(void) {
	pthread_t th;
	long t0 = now_ms();
	pthread_create(&th, NULL, pinger, NULL);
	for (long i = 0; i < rounds; i++) { long v = take(&a); put(&b, v); }
	pthread_join(th, NULL);
	printf("pingpong %ld round trips: %ld ms\n", rounds, now_ms() - t0);
	long n = 100000;
	t0 = now_ms();
	pthread_t *ths = malloc((size_t)n * sizeof *ths);
	for (long i = 0; i < n; i++) if (pthread_create(&ths[i], NULL, one, NULL) != 0) { perror("pthread_create"); exit(1); }
	for (long i = 0; i < n; i++) pthread_join(ths[i], NULL);
	printf("spawn storm %ld tasks: %ld ms (sum %ld)\n", n, now_ms() - t0, ssum);
	return 0;
}
