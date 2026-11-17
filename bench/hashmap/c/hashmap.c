/* Open addressing with linear probing at half load, the shape of the
 * aljunalang Map, with 64-bit mixing for ints and FNV-1a for strings. */
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct { int64_t key, val; int used; } ient;
typedef struct { ient *e; size_t len, cap; } imap;
static uint64_t ihash(int64_t k) { uint64_t x = (uint64_t)k * 0x9E3779B97F4A7C15ull; return x ^ (x >> 32); }
static void iput(imap *m, int64_t k, int64_t v) {
	if ((m->len + 1) * 2 > m->cap) {
		size_t ncap = m->cap ? m->cap * 2 : 8;
		ient *old = m->e; size_t ocap = m->cap;
		m->e = calloc(ncap, sizeof *m->e); m->cap = ncap;
		for (size_t j = 0; j < ocap; j++) {
			if (!old[j].used) continue;
			size_t i = ihash(old[j].key) & (ncap - 1);
			while (m->e[i].used) i = (i + 1) & (ncap - 1);
			m->e[i] = old[j];
		}
		free(old);
	}
	size_t i = ihash(k) & (m->cap - 1);
	while (m->e[i].used && m->e[i].key != k) i = (i + 1) & (m->cap - 1);
	if (!m->e[i].used) { m->e[i].used = 1; m->e[i].key = k; m->len++; }
	m->e[i].val = v;
}
static ient *iget(imap *m, int64_t k) {
	if (!m->cap) return NULL;
	size_t i = ihash(k) & (m->cap - 1);
	while (m->e[i].used) { if (m->e[i].key == k) return &m->e[i]; i = (i + 1) & (m->cap - 1); }
	return NULL;
}

typedef struct { char *key; int64_t val; int used; } sent;
typedef struct { sent *e; size_t len, cap; } smap;
static uint64_t shash(const char *s) { uint64_t h = 1469598103934665603ull; for (; *s; s++) { h ^= (unsigned char)*s; h *= 1099511628211ull; } return h; }
static void sput(smap *m, char *k, int64_t v) {
	if ((m->len + 1) * 2 > m->cap) {
		size_t ncap = m->cap ? m->cap * 2 : 8;
		sent *old = m->e; size_t ocap = m->cap;
		m->e = calloc(ncap, sizeof *m->e); m->cap = ncap;
		for (size_t j = 0; j < ocap; j++) {
			if (!old[j].used) continue;
			size_t i = shash(old[j].key) & (ncap - 1);
			while (m->e[i].used) i = (i + 1) & (ncap - 1);
			m->e[i] = old[j];
		}
		free(old);
	}
	size_t i = shash(k) & (m->cap - 1);
	while (m->e[i].used && strcmp(m->e[i].key, k) != 0) i = (i + 1) & (m->cap - 1);
	if (!m->e[i].used) { m->e[i].used = 1; m->e[i].key = k; m->len++; } else free(k);
	m->e[i].val = v;
}
static sent *sget(smap *m, const char *k) {
	if (!m->cap) return NULL;
	size_t i = shash(k) & (m->cap - 1);
	while (m->e[i].used) { if (strcmp(m->e[i].key, k) == 0) return &m->e[i]; i = (i + 1) & (m->cap - 1); }
	return NULL;
}

int main(int argc, char **argv) {
	int64_t n = argc > 1 ? atol(argv[1]) : 2000000;
	imap ints = {0};
	for (int64_t i = 0; i < n; i++) iput(&ints, i, i * 2);
	int64_t sum = 0, misses = 0;
	for (int64_t i = 0; i < n; i++) { ient *e = iget(&ints, i); sum += e ? e->val : 0; }
	for (int64_t i = n; i < 2 * n; i++) if (!iget(&ints, i)) misses++;
	printf("ints: %zu sum %lld misses %lld\n", ints.len, (long long)sum, (long long)misses);
	int64_t m = n / 8;
	smap strs = {0};
	char buf[64];
	for (int64_t i = 0; i < m; i++) { snprintf(buf, sizeof buf, "key-%lld", (long long)i); sput(&strs, strdup(buf), i); }
	int64_t hits = 0;
	for (int64_t i = 0; i < m; i++) { snprintf(buf, sizeof buf, "key-%lld", (long long)i); sent *e = sget(&strs, buf); hits += e ? e->val : 0; }
	printf("strings: %zu hits %lld\n", strs.len, (long long)hits);
	return 0;
}
