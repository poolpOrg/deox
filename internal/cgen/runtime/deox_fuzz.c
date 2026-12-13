/* The fuzzing engine of `deox test -fuzz` (SPEC §10): coverage guided,
 * in the manner of AFL. It is its own unit, compiled without coverage
 * instrumentation, and linked only into a test binary built to fuzz.
 *
 * The program's unit is compiled with -fsanitize-coverage=trace-pc, so
 * that every edge of its code calls __sanitizer_cov_trace_pc, which
 * counts it in a map of 64 KiB indexed by the edge's two ends. An
 * input is kept when it reaches a count bucket (1, 2, 3, 4-7, 8-15,
 * 16-31, 32-127, 128 and more) some edge had not reached before. The
 * inputs kept are mutated in turn: bits flipped, bytes set, inserted,
 * removed, repeated, words that parsers look for put in, and pieces of
 * other inputs spliced in.
 *
 * A function under fuzzing fails by panicking, which aborts. The
 * handler of SIGABRT writes the input being run to the artifact
 * directory as crash-HASH, with write(2), and lets the abort go on.
 * AddressSanitizer is told to abort as well (abort_on_error). */

#include "deox.h"

#include <fcntl.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <dirent.h>
#include <sys/stat.h>
#include <unistd.h>

#define DX_FUZZ_MAP 65536

static uint8_t dx_fuzz_map[DX_FUZZ_MAP];
static uint8_t dx_fuzz_seen[DX_FUZZ_MAP]; /* the buckets each edge has reached */
static __thread uintptr_t dx_fuzz_prev;

void __sanitizer_cov_trace_pc(void) {
	uintptr_t pc = (uintptr_t)__builtin_return_address(0);
	uintptr_t cur = (pc ^ (pc >> 16) ^ (pc >> 32)) & (DX_FUZZ_MAP - 1);
	dx_fuzz_map[cur ^ dx_fuzz_prev]++;
	dx_fuzz_prev = cur >> 1;
}

typedef struct {
	uint8_t *data;
	size_t len;
} dx_fuzz_input_t;

static dx_fuzz_input_t *dx_fuzz_corpus;
static size_t dx_fuzz_n, dx_fuzz_cap;

/* What is run now, for the handler of SIGABRT. */
static const uint8_t *volatile dx_fuzz_cur;
static volatile size_t dx_fuzz_cur_len;
static const char *dx_fuzz_artifacts;

static uint64_t dx_fuzz_rng;

static uint64_t dx_fuzz_rand(void) {
	uint64_t x = dx_fuzz_rng;
	x ^= x << 13;
	x ^= x >> 7;
	x ^= x << 17;
	return dx_fuzz_rng = x;
}

static size_t dx_fuzz_below(size_t n) { return n == 0 ? 0 : (size_t)(dx_fuzz_rand() % n); }

static uint64_t dx_fuzz_hash(const uint8_t *p, size_t n) {
	uint64_t h = 14695981039346656037ull;
	for (size_t i = 0; i < n; i++) {
		h ^= p[i];
		h *= 1099511628211ull;
	}
	return h;
}

static void dx_fuzz_hex(char *out, uint64_t h) {
	static const char digits[] = "0123456789abcdef";
	for (int i = 15; i >= 0; i--) {
		out[i] = digits[h & 15];
		h >>= 4;
	}
	out[16] = 0;
}

/* Writes data to DIR/PREFIXHASH; async-signal-safe. */
static void dx_fuzz_write(const char *dir, const char *prefix, const uint8_t *data, size_t len, char *path, size_t cap) {
	char hex[17];
	dx_fuzz_hex(hex, dx_fuzz_hash(data, len));
	size_t n = 0;
	for (const char *s = dir; *s && n + 1 < cap; s++) path[n++] = *s;
	if (n + 1 < cap) path[n++] = '/';
	for (const char *s = prefix; *s && n + 1 < cap; s++) path[n++] = *s;
	for (const char *s = hex; *s && n + 1 < cap; s++) path[n++] = *s;
	path[n] = 0;
	int fd = open(path, O_WRONLY | O_CREAT | O_TRUNC, 0644);
	if (fd < 0) return;
	while (len > 0) {
		ssize_t w = write(fd, data, len);
		if (w <= 0) break;
		data += w;
		len -= (size_t)w;
	}
	close(fd);
}

static void dx_fuzz_on_abort(int sig) {
	char path[4096];
	if (dx_fuzz_cur != NULL) {
		dx_fuzz_write(dx_fuzz_artifacts, "crash-", (const uint8_t *)dx_fuzz_cur, dx_fuzz_cur_len, path, sizeof path);
		static const char msg[] = "\nfuzz: the input that failed is in ";
		(void)!write(2, msg, sizeof msg - 1);
		(void)!write(2, path, strlen(path));
		(void)!write(2, "\n", 1);
	}
	signal(sig, SIG_DFL);
	raise(sig);
}

static void dx_fuzz_add(const uint8_t *data, size_t len) {
	if (dx_fuzz_n == dx_fuzz_cap) {
		dx_fuzz_cap = dx_fuzz_cap ? dx_fuzz_cap * 2 : 64;
		dx_fuzz_corpus = dx_xrealloc(dx_fuzz_corpus, dx_fuzz_cap * sizeof *dx_fuzz_corpus);
	}
	uint8_t *copy = dx_xmalloc(len ? len : 1);
	memcpy(copy, data, len);
	dx_fuzz_corpus[dx_fuzz_n].data = copy;
	dx_fuzz_corpus[dx_fuzz_n].len = len;
	dx_fuzz_n++;
}

static uint8_t dx_fuzz_bucket(uint8_t c) {
	if (c == 0) return 0;
	if (c == 1) return 1;
	if (c == 2) return 2;
	if (c == 3) return 4;
	if (c < 8) return 8;
	if (c < 16) return 16;
	if (c < 32) return 32;
	if (c < 128) return 64;
	return 128;
}

static size_t dx_fuzz_edges;

/* Runs f on the input and reports whether it reached a bucket no input
 * had reached before. */
static int dx_fuzz_run(void (*f)(dx_string), const uint8_t *data, size_t len) {
	memset(dx_fuzz_map, 0, sizeof dx_fuzz_map);
	dx_fuzz_prev = 0;
	dx_fuzz_cur_len = len;
	dx_fuzz_cur = data;
	dx_string s = dx_str_from((const char *)data, (dx_size)len);
	f(s);
	dx_str_drop(s);
	dx_fuzz_cur = NULL;
	int fresh = 0;
	for (size_t i = 0; i < DX_FUZZ_MAP; i++) {
		if (dx_fuzz_map[i] == 0) continue;
		uint8_t b = dx_fuzz_bucket(dx_fuzz_map[i]);
		if (b & ~dx_fuzz_seen[i]) {
			if (dx_fuzz_seen[i] == 0) dx_fuzz_edges++;
			dx_fuzz_seen[i] |= b;
			fresh = 1;
		}
	}
	return fresh;
}

static const char *const dx_fuzz_words[] = {
	"\"", "'", "{", "}", "[", "]", "(", ")", "<", ">", ",", ":", ";", "=", "\\", "/", "*", "-", "+", ".",
	"\n", "\r\n", "\t", " ", "0", "1", "-1", "255", "256", "65535", "4294967296", "1e308", "NaN", "true",
	"false", "null", "\x00", "\xff", "\xc3\xa9", "\xf0\x9f\x98\x80", "%s", "\\u0000",
};

static const uint8_t dx_fuzz_bytes[] = {0, 1, 0x7f, 0x80, 0xff, ' ', '0', '9', 'a', 'z', 'A', 'Z', '\n', '"'};

/* Writes into buf (of room cap) a mutation of in, and returns its length. */
static size_t dx_fuzz_mutate(uint8_t *buf, size_t cap, const dx_fuzz_input_t *in) {
	size_t len = in->len < cap ? in->len : cap;
	memcpy(buf, in->data, len);
	int ops = 1 + (int)dx_fuzz_below(8);
	for (int k = 0; k < ops; k++) {
		switch (dx_fuzz_below(10)) {
		case 0: /* flip a bit */
			if (len) buf[dx_fuzz_below(len)] ^= (uint8_t)(1u << dx_fuzz_below(8));
			break;
		case 1: /* a random byte */
			if (len) buf[dx_fuzz_below(len)] = (uint8_t)dx_fuzz_rand();
			break;
		case 2: /* a byte that matters */
			if (len) buf[dx_fuzz_below(len)] = dx_fuzz_bytes[dx_fuzz_below(sizeof dx_fuzz_bytes)];
			break;
		case 3: /* insert random bytes */
		{
			size_t n = 1 + dx_fuzz_below(4);
			if (len + n > cap) break;
			size_t at = dx_fuzz_below(len + 1);
			memmove(buf + at + n, buf + at, len - at);
			for (size_t i = 0; i < n; i++) buf[at + i] = (uint8_t)dx_fuzz_rand();
			len += n;
			break;
		}
		case 4: /* remove a run */
		{
			if (len == 0) break;
			size_t at = dx_fuzz_below(len), n = 1 + dx_fuzz_below(len - at < 16 ? len - at : 16);
			memmove(buf + at, buf + at + n, len - at - n);
			len -= n;
			break;
		}
		case 5: /* repeat a run */
		{
			if (len == 0) break;
			size_t at = dx_fuzz_below(len), n = 1 + dx_fuzz_below(len - at < 32 ? len - at : 32);
			if (len + n > cap) break;
			memmove(buf + at + n, buf + at, len - at);
			len += n;
			break;
		}
		case 6:
		case 7: /* a word parsers look for */
		{
			const char *w = dx_fuzz_words[dx_fuzz_below(sizeof dx_fuzz_words / sizeof *dx_fuzz_words)];
			size_t n = strlen(w);
			if (n == 0 || len + n > cap) break;
			size_t at = dx_fuzz_below(len + 1);
			memmove(buf + at + n, buf + at, len - at);
			memcpy(buf + at, w, n);
			len += n;
			break;
		}
		case 8: /* splice in a piece of another input */
		{
			const dx_fuzz_input_t *o = &dx_fuzz_corpus[dx_fuzz_below(dx_fuzz_n)];
			if (o->len == 0) break;
			size_t from = dx_fuzz_below(o->len), n = 1 + dx_fuzz_below(o->len - from);
			size_t at = dx_fuzz_below(len + 1);
			if (at + n > cap) n = cap - at;
			if (at + n > len) len = at + n;
			memcpy(buf + at, o->data + from, n);
			break;
		}
		case 9: /* cut the end */
			if (len) len = dx_fuzz_below(len + 1);
			break;
		}
	}
	return len;
}

static void dx_fuzz_load(const char *dir, void (*f)(dx_string), int keep_all) {
	DIR *d = opendir(dir);
	if (d == NULL) return;
	struct dirent *e;
	while ((e = readdir(d)) != NULL) {
		if (e->d_name[0] == '.') continue;
		char path[4096];
		snprintf(path, sizeof path, "%s/%s", dir, e->d_name);
		FILE *in = fopen(path, "rb");
		if (in == NULL) continue;
		size_t cap = 4096, len = 0;
		uint8_t *buf = dx_xmalloc(cap);
		for (;;) {
			if (len == cap) buf = dx_xrealloc(buf, cap *= 2);
			size_t got = fread(buf + len, 1, cap - len, in);
			if (got == 0) break;
			len += got;
		}
		fclose(in);
		if (dx_fuzz_run(f, buf, len) || keep_all) dx_fuzz_add(buf, len);
		free(buf);
	}
	closedir(d);
}

/* dx_fuzz_main fuzzes f: args are the directory the inputs kept are
 * written to, the directories of the corpus to start from (each file an
 * input), the directory a failing input is written to, the seconds to
 * go on for (0 for until one fails), the longest input to make, and the
 * seed of the generator (0 for the clock). It returns when the time is
 * up. */
void dx_fuzz_main(void (*f)(dx_string), const char *work, const char *seeds, const char *artifacts, long seconds, long max_len, uint64_t seed) {
	dx_fuzz_artifacts = artifacts;
	dx_fuzz_rng = seed ? seed : (uint64_t)dx_now_ns() | 1;
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = dx_fuzz_on_abort;
	sigaction(SIGABRT, &sa, NULL);
	if (max_len <= 0) max_len = 4096;
	dx_fuzz_run(f, (const uint8_t *)"", 0);
	dx_fuzz_add((const uint8_t *)"", 0);
	dx_fuzz_load(seeds, f, 1);
	dx_fuzz_load(work, f, 0);
	uint8_t *buf = dx_xmalloc((size_t)max_len);
	int64_t start = dx_now_ns(), last = start;
	uint64_t execs = 0;
	fprintf(stderr, "fuzz: %zu inputs to start from, %zu edges\n", dx_fuzz_n, dx_fuzz_edges);
	for (;;) {
		const dx_fuzz_input_t *in = &dx_fuzz_corpus[dx_fuzz_below(dx_fuzz_n)];
		size_t len = dx_fuzz_mutate(buf, (size_t)max_len, in);
		if (dx_fuzz_run(f, buf, len)) {
			dx_fuzz_add(buf, len);
			char path[4096];
			dx_fuzz_write(work, "", buf, len, path, sizeof path);
		}
		execs++;
		if ((execs & 255) == 0) {
			int64_t now = dx_now_ns();
			if (now - last >= 3000000000ll) {
				double secs = (double)(now - start) / 1e9;
				fprintf(stderr, "fuzz: %llu runs, %.0f a second, %zu inputs kept, %zu edges\n",
					(unsigned long long)execs, (double)execs / secs, dx_fuzz_n, dx_fuzz_edges);
				last = now;
			}
			if (seconds > 0 && now - start >= (int64_t)seconds * 1000000000ll) break;
		}
	}
	fprintf(stderr, "fuzz: %llu runs, %zu inputs kept, %zu edges, no input failed\n",
		(unsigned long long)execs, dx_fuzz_n, dx_fuzz_edges);
	free(buf);
}
