#include <stdio.h>
#include <stdlib.h>

int main(int argc, char **argv) {
	long n = argc > 1 ? atol(argv[1]) : 50000000;
	unsigned char *composite = calloc((size_t)n + 1, 1);
	long count = 0;
	for (long i = 2; i <= n; i++) {
		if (!composite[i]) {
			count++;
			for (long j = i * i; j <= n; j += i) composite[j] = 1;
		}
	}
	printf("primes up to %ld: %ld\n", n, count);
	free(composite);
	return 0;
}
