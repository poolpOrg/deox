/* The dot product of two vectors of 4096 numbers, stored as _Float16,
 * bf16 and float and computed in float, eight accumulators wide. Each
 * element is k/64 for an integer k in -63..63, exact in all three, and
 * so is every product and partial sum: the total is the same in any
 * order. C has no bf16 arithmetic everywhere, so it is its 16 bits,
 * widened by a shift. Each repetition negates one element of a, so the
 * products are not hoisted out of the loop. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#define N 4096

static float a32[N], b32[N];
static _Float16 a16[N], b16[N];
static uint16_t abf[N], bbf[N];

static void noise(float *out, uint64_t s) {
	for (int i = 0; i < N; i++) {
		s = s * 6364136223846793005ULL + 1442695040888963407ULL;
		out[i] = ((float)((s >> 33) % 127) - 63.0f) / 64.0f;
	}
}

static uint16_t to_bf16(float x) {
	uint32_t u;
	memcpy(&u, &x, 4);
	return (uint16_t)(u >> 16); /* exact for these values */
}

static float of_bf16(uint16_t h) {
	uint32_t u = (uint32_t)h << 16;
	float x;
	memcpy(&x, &u, 4);
	return x;
}

static float dot_f16(const _Float16 *a, const _Float16 *b) {
	float acc[8] = {0};
	for (int i = 0; i < N; i += 8)
		for (int j = 0; j < 8; j++)
			acc[j] += (float)a[i + j] * (float)b[i + j];
	float s = 0;
	for (int j = 0; j < 8; j++) s += acc[j];
	return s;
}

static float dot_bf16(const uint16_t *a, const uint16_t *b) {
	float acc[8] = {0};
	for (int i = 0; i < N; i += 8)
		for (int j = 0; j < 8; j++)
			acc[j] += of_bf16(a[i + j]) * of_bf16(b[i + j]);
	float s = 0;
	for (int j = 0; j < 8; j++) s += acc[j];
	return s;
}

static float dot_f32(const float *a, const float *b) {
	float acc[8] = {0};
	for (int i = 0; i < N; i += 8)
		for (int j = 0; j < 8; j++)
			acc[j] += a[i + j] * b[i + j];
	float s = 0;
	for (int j = 0; j < 8; j++) s += acc[j];
	return s;
}

int main(int argc, char **argv) {
	long reps = argc > 1 ? atol(argv[1]) : 100000;
	noise(a32, 1);
	noise(b32, 2);
	for (int i = 0; i < N; i++) {
		a16[i] = (_Float16)a32[i];
		b16[i] = (_Float16)b32[i];
		abf[i] = to_bf16(a32[i]);
		bbf[i] = to_bf16(b32[i]);
	}
	int64_t t16 = 0, tbf = 0, t32 = 0;
	for (long r = 0; r < reps; r++) {
		int j = (int)(r % N);
		a16[j] = -a16[j];
		abf[j] ^= 0x8000;
		a32[j] = -a32[j];
		t16 += (int64_t)(dot_f16(a16, b16) * 4096.0f);
		tbf += (int64_t)(dot_bf16(abf, bbf) * 4096.0f);
		t32 += (int64_t)(dot_f32(a32, b32) * 4096.0f);
	}
	printf("dot %d x %ld: f16 %lld bf16 %lld f32 %lld\n", N, reps, (long long)t16, (long long)tbf, (long long)t32);
	return 0;
}
