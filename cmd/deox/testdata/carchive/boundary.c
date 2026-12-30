/* TestLibraryBoundary's host for testdata/carchive/boundary (#2391): one
 * line a part, "ok" when every value it got back is the one it wants. */
#define _POSIX_C_SOURCE 200809L
#include <pthread.h>
#include <stdatomic.h>
#include <stdint.h>
#include <stdio.h>
#include "libboundary.h"

typedef struct S8 S8; typedef struct S16 S16; typedef struct S24 S24; typedef struct S64 S64;
typedef struct Mix Mix; typedef struct F3 F3; typedef struct D4 D4; typedef struct Odd Odd;

static int bad;
#define CHECK(c) do { if (!(c)) { printf("FAIL %s\n", #c); bad = 1; } } while (0)

static S16 via_cb(S24 s, F3 f, Odd o, double d) {
	S16 r = {s.a + s.b + s.c, (int64_t)(f.x + f.y + f.z + d * 4) + o.a + o.b + o.c};
	return r;
}
static int cb_add(int n) { return b_add(n, 10); }
static int cb_rec(int n) { return n <= 0 ? 0 : b_call(cb_rec, n - 1); }
static int cb_park(int n) { return b_parks(n); }

/* The first calls' start line, an atomic count every thread waits on
 * until all are there: macOS has no pthread_barrier_t. */
#define N 16
static atomic_int arrived;
static void *first(void *arg) {
	long k = (long)arg;
	atomic_fetch_add(&arrived, 1);
	while (atomic_load(&arrived) < N) {
	}
	return (void *)(long)(b_get((int)k * 10) != (int)k * 30);
}

static atomic_int notes;
void host_note(int n);
void host_note(int n) { atomic_fetch_add(&notes, n); }

int main(void) {
	/* The first calls first, all at once, before any other. */
	pthread_t th[N];
	for (long k = 0; k < N; k++) pthread_create(&th[k], NULL, first, (void *)k);
	int wrong = 0;
	for (int k = 0; k < N; k++) {
		void *r;
		pthread_join(th[k], &r);
		wrong |= r != NULL;
	}
	printf("first calls: %s\n", wrong ? "wrong" : "ok");

	S8 a = b_s8((S8){41}); CHECK(a.a == 42);
	S16 b = b_s16((S16){1, 2}); CHECK(b.a == 2 && b.b == 1);
	S24 c = b_s24((S24){1, 2, 3}); CHECK(c.a == 3 && c.b == 2 && c.c == 1);
	S64 d = b_s64((S64){1, 2, 3, 4, 5, 6, 7, 8}); CHECK(d.a == 8 && d.d == 5 && d.h == 1);
	Mix m = b_mix((Mix){1.5, -3}); CHECK(m.d == 3.0 && m.i == -2);
	F3 f = b_f3((F3){1, 2, 3}); CHECK(f.x == 3 && f.y == 2 && f.z == 1);
	D4 g = b_d4((D4){1, 2, 3, 4}); CHECK(g.a == 4 && g.d == 1);
	Odd o = b_odd((Odd){200, -300, 7}); CHECK(o.a == 7 && o.b == 300 && o.c == 200);
	CHECK(b_small(-5, 250, -1234, 65000, true) == -5 * 1000000LL + 250 * 10000LL - 12340 + 65000 + 7);
	CHECK(b_many(1, 2, 3, 4, 5, 6, 7, 8, 9, 10) == 385);
	CHECK(b_manyf(1, 2, 3, 4, 5, 6, 7, 8, 9, 10) == 385.0);
	CHECK(b_mixed(1, 0.5, (S24){1, 2, 3}, 0.25f, (S16){10, 4}, 2.0) == 1 + 0.5 + 6 + 0.25 + 6 + 2.0);
	CHECK(b_via(via_cb) == 6 * 100 + 8 + 250 - 7 + 9);
	printf("by value: %s\n", bad ? "wrong" : "ok");

	int was = bad;
	CHECK(b_call(cb_add, 5) == 16);
	CHECK(b_call(cb_rec, 20) == 21);
	CHECK(b_call(cb_park, 21) == 43);
	printf("callbacks: %s\n", bad != was ? "wrong" : "ok");

	for (int i = 1; i <= 4; i++) b_start(i);
	int sum = 0;
	for (int i = 1; i <= 4; i++) sum += b_collect();
	printf("tasks after return: %s\n", sum == 20 && atomic_load(&notes) == 10 ? "ok" : "wrong");
	return 0;
}
