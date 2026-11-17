#include <ctype.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

typedef struct { char *p; size_t len, cap; } buf;
static void push(buf *b, const char *s, size_t n) {
	if (b->len + n + 1 > b->cap) { b->cap = b->cap ? b->cap * 2 : 64; while (b->len + n + 1 > b->cap) b->cap *= 2; b->p = realloc(b->p, b->cap); }
	memcpy(b->p + b->len, s, n); b->len += n; b->p[b->len] = 0;
}

int main(int argc, char **argv) {
	long n = argc > 1 ? atol(argv[1]) : 2000000;
	buf text = {0};
	char tmp[32];
	for (long i = 0; i < n; i++) { int k = snprintf(tmp, sizeof tmp, "%ld,", i); push(&text, tmp, (size_t)k); }
	/* split on ',': a trailing empty part, as the other versions produce */
	size_t nparts = 0, cap = 16;
	char **parts = malloc(cap * sizeof *parts);
	size_t *lens = malloc(cap * sizeof *lens);
	char *s = text.p;
	for (;;) {
		char *c = strchr(s, ',');
		if (nparts == cap) { cap *= 2; parts = realloc(parts, cap * sizeof *parts); lens = realloc(lens, cap * sizeof *lens); }
		size_t len = c ? (size_t)(c - s) : strlen(s);
		parts[nparts] = strndup(s, len); lens[nparts] = len; nparts++;
		if (!c) break;
		s = c + 1;
	}
	long total = 0;
	for (size_t i = 0; i < nparts; i++) total += (long)lens[i];
	buf joined = {0};
	for (size_t i = 0; i < nparts; i++) { if (i) push(&joined, ";", 1); push(&joined, parts[i], lens[i]); }
	char *upper = malloc(joined.len + 1);
	for (size_t i = 0; i <= joined.len; i++) upper[i] = (char)toupper((unsigned char)joined.p[i]);
	long hits = 0;
	for (long i = 0; i < 100; i++) { snprintf(tmp, sizeof tmp, ";%ld;", n - 1 - i); if (strstr(upper, tmp)) hits++; }
	printf("%zu %zu %ld %zu %zu %ld\n", text.len, nparts, total, joined.len, strlen(upper), hits);
	return 0;
}
