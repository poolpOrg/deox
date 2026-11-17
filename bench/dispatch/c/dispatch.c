/* Dynamic dispatch through a function pointer per object, like a vtable
 * with one method, then qsort through a comparator. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>

typedef struct shape { double (*area)(const struct shape *); double a, b; } shape;
static double circle(const shape *s) { return 3.141592653589793 * s->a * s->a; }
static double rect(const shape *s) { return s->a * s->b; }
static double tri(const shape *s) { return 0.5 * s->a * s->b; }
static int less(const void *x, const void *y) { int64_t a = *(const int64_t *)x, b = *(const int64_t *)y; return a < b ? -1 : a > b; }

int main(int argc, char **argv) {
	long n = argc > 1 ? atol(argv[1]) : 1000000;
	shape **shapes = malloc((size_t)n * sizeof *shapes);
	for (long i = 0; i < n; i++) {
		shape *s = malloc(sizeof *s);
		double k = (double)(i % 100);
		switch (i % 3) {
		case 0: s->area = circle; s->a = k; s->b = 0; break;
		case 1: s->area = rect; s->a = k; s->b = 2.0; break;
		default: s->area = tri; s->a = k; s->b = 3.0; break;
		}
		shapes[i] = s;
	}
	double total = 0;
	for (int r = 0; r < 10; r++) for (long i = 0; i < n; i++) total += shapes[i]->area(shapes[i]);
	int64_t *xs = malloc((size_t)n * sizeof *xs);
	int64_t seed = 42;
	for (long i = 0; i < n; i++) { seed = (seed * 1103515245 + 12345) % 2147483648; xs[i] = seed; }
	qsort(xs, (size_t)n, sizeof *xs, less);
	int64_t checksum = 0;
	for (long i = 0; i < n; i++) checksum = (checksum * 31 + xs[i]) % 1000000007;
	printf("%.1f %lld %lld %lld\n", total, (long long)xs[0], (long long)xs[n - 1], (long long)checksum);
	return 0;
}
