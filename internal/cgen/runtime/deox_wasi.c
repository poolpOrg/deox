/* The host of a WebAssembly build (-target wasi/wasm32): what the
 * freestanding runtime asks of its host (deox_free.h), over wasi-libc,
 * and the program's main. It is compiled against wasi-libc, while the
 * program and the runtime are compiled freestanding as for none/ARCH;
 * the three are linked into one module that a WASI runtime such as
 * wasmtime runs. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

extern uintptr_t dx_stack_limit;
extern uint64_t dx_hash_k0, dx_hash_k1, dx_hash_a0, dx_hash_a1, dx_hash_b0, dx_hash_b1;
/* A program defines dx_start, a test binary dx_test_main. */
__attribute__((weak)) void dx_start(void);
__attribute__((weak)) int dx_test_main(int argc, char **argv);

/* What wasm-ld places at the bottom of the stack, which grows down to
 * it: linear memory has no guard page, so the prologue's check is what
 * stops an overflow from writing over the data below. */
extern char __stack_low;

void *dx_host_alloc(size_t n, size_t align) {
	(void)align; /* malloc's alignment, 16, is all the runtime asks */
	return malloc(n);
}

void dx_host_free(void *p, size_t n) {
	(void)n;
	free(p);
}

void *dx_host_realloc(void *p, size_t old, size_t n, size_t align) {
	(void)old;
	(void)align;
	return realloc(p, n);
}

void dx_host_write(int fd, const char *p, size_t n) {
	while (n > 0) {
		ssize_t w = write(fd, p, n);
		if (w <= 0) return;
		p += w;
		n -= (size_t)w;
	}
}

/* A panic says what a hosted one says, and ends the program as a
 * hosted one's abort does, with a trap the WASI runtime reports. */
__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	fflush(stdout);
	dx_host_write(2, "panic: ", 7);
	dx_host_write(2, msg, len);
	dx_host_write(2, "\n", 1);
	abort();
}

static uint64_t dx_wasi_splitmix(uint64_t *state) {
	uint64_t z = (*state += 0x9e3779b97f4a7c15ULL);
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
	z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
	return z ^ (z >> 31);
}

int main(int argc, char **argv) {
	dx_stack_limit = (uintptr_t)&__stack_low;
	/* The tables' hash keys, as a hosted build has them: from the
	 * system's entropy, or fixed by DEOX_HASH_SEED. */
	uint64_t *keys[6] = { &dx_hash_k0, &dx_hash_k1, &dx_hash_a0, &dx_hash_a1, &dx_hash_b0, &dx_hash_b1 };
	const char *env = getenv("DEOX_HASH_SEED");
	if (env != NULL && *env != '\0') {
		uint64_t state = strtoull(env, NULL, 0);
		for (int i = 0; i < 6; i++) *keys[i] = dx_wasi_splitmix(&state);
	} else {
		uint64_t words[6];
		if (getentropy(words, sizeof words) != 0) {
			fprintf(stderr, "the WASI runtime gives no entropy for the hash keys\n");
			return 2;
		}
		for (int i = 0; i < 6; i++) *keys[i] = words[i];
	}
	if (dx_test_main != NULL) return dx_test_main(argc, argv);
	dx_start();
	return 0;
}
