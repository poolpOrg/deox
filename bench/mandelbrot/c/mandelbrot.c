#include <stdio.h>
#include <stdlib.h>

int main(int argc, char **argv) {
	long size = argc > 1 ? atol(argv[1]) : 2000, w = size, h = size, total = 0;
	for (long y = 0; y < h; y++) {
		double ci = 2.0 * (double)y / (double)h - 1.0;
		for (long x = 0; x < w; x++) {
			double cr = 2.0 * (double)x / (double)w - 1.5, zr = 0, zi = 0;
			long i = 0;
			while (i < 50 && zr * zr + zi * zi <= 4.0) {
				double t = zr * zr - zi * zi + cr;
				zi = 2.0 * zr * zi + ci;
				zr = t;
				i++;
			}
			total += i;
		}
	}
	printf("%ldx%ld iterations: %ld\n", w, h, total);
	return 0;
}
