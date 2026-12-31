/* An LD_PRELOAD shim for TestAesGcmHeap: every block malloc hands out is
 * zeroed whole, so that what a block holds when it is given back was
 * written since; every block given back (free, and the old block of a
 * realloc, which always moves here) is scanned for a 16-byte window of
 * the program's plaintext marker, or of the 16 bytes that
 * DEOX_HEAPSCAN_MARKER spells in hex (TestMLDSAHeap's, which only the
 * test knows). At exit it prints how many were given back and how many
 * held the marker. */
#define _GNU_SOURCE
#include <dlfcn.h>
#include <malloc.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

static void *(*real_malloc)(size_t);
static void (*real_free)(void *);
static long given, held;
static unsigned char marker[16] = "PLAINTEXT-MARKER";

static int hexval(char c) {
	if (c >= '0' && c <= '9') return c - '0';
	if (c >= 'a' && c <= 'f') return c - 'a' + 10;
	return -1;
}

static void init(void) {
	if (!real_free) {
		real_malloc = dlsym(RTLD_NEXT, "malloc");
		real_free = dlsym(RTLD_NEXT, "free");
		const char *hex = getenv("DEOX_HEAPSCAN_MARKER");
		if (hex && strlen(hex) == 32) {
			for (int i = 0; i < 16; i++) {
				int hi = hexval(hex[2 * i]), lo = hexval(hex[2 * i + 1]);
				if (hi < 0 || lo < 0) abort();
				marker[i] = (unsigned char)(hi << 4 | lo);
			}
		} else if (hex) {
			abort();
		}
	}
}

static void scan(void *p) {
	size_t n = malloc_usable_size(p);
	given++;
	if (n >= 16 && memmem(p, n, marker, 16)) held++;
}

void *malloc(size_t n) {
	init();
	void *p = real_malloc(n);
	if (p) memset(p, 0, malloc_usable_size(p));
	return p;
}

void free(void *p) {
	init();
	if (p) scan(p);
	real_free(p);
}

void *realloc(void *p, size_t n) {
	init();
	if (!p) return malloc(n);
	size_t old = malloc_usable_size(p);
	void *q = malloc(n);
	if (!q) return NULL;
	memcpy(q, p, old < n ? old : n);
	scan(p);
	real_free(p);
	return q;
}

__attribute__((destructor)) static void report(void) {
	fprintf(stderr, "HEAP given %ld held %ld\n", given, held);
}
