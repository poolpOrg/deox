/* The product of two n by n float matrices, the loop a C programmer
   writes first, i-k-j so the inner loop runs along rows; compiled at
   -O2, which vectorizes it. Prints its time and a checksum. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <time.h>

static float *noise(size_t n, uint64_t s) {
	float *out = malloc(n * sizeof *out);
	for (size_t i = 0; i < n; i++) {
		s = s * 6364136223846793005ULL + 1442695040888963407ULL;
		out[i] = ((float)((s >> 33) % 2001) - 1000.0f) / 1000.0f;
	}
	return out;
}

static double now_ms(void) {
	struct timespec t;
	clock_gettime(CLOCK_MONOTONIC, &t);
	return t.tv_sec * 1e3 + t.tv_nsec / 1e6;
}

int main(int argc, char **argv) {
	size_t n = argc > 1 ? (size_t)atol(argv[1]) : 512;
	float *a = noise(n * n, 1), *b = noise(n * n, 2), *c = calloc(n * n, sizeof *c);
	double t0 = now_ms();
	for (size_t i = 0; i < n; i++)
		for (size_t p = 0; p < n; p++) {
			float x = a[i * n + p];
			for (size_t j = 0; j < n; j++)
				c[i * n + j] += x * b[p * n + j];
		}
	double ms = now_ms() - t0;
	float sum = 0;
	for (size_t i = 0; i < n * n; i++)
		sum += c[i];
	printf("matmul %zux%zu f32: %.0f ms\nchecksum %g\n", n, n, ms, sum);
	free(a);
	free(b);
	free(c);
	return 0;
}
