/* aljunalang runtime: the part of the Windows half that is text and
 * nothing else, so that it can be compiled and tested on any system
 * (internal/cgen/wintext_test.go): UTF-8 to and from UTF-16, and the
 * quoting of a command line.
 *
 * UTF-16 units are uint16_t here, which is what wchar_t is on Windows
 * and is not anywhere else. Memory comes from the allocator named by
 * AJ_WT_ALLOC and AJ_WT_FREE (malloc and free unless said otherwise). */
#ifndef AJ_OS_WINTEXT_H
#define AJ_OS_WINTEXT_H

#include <stddef.h>
#include <stdint.h>
#include <stdbool.h>
#include <string.h>

#ifndef AJ_WT_ALLOC
#define AJ_WT_ALLOC(n) malloc(n)
#define AJ_WT_FREE(p) free(p)
#endif

/* UTF-8 to UTF-16, terminated by a zero unit; *out_len is the count
 * without it. A file name on Windows is any sequence of 16-bit units,
 * half a surrogate pair included, and such a name must be writable in
 * UTF-8 and come back as it was: a lone surrogate is written in the
 * three-byte form UTF-8 forbids (WTF-8), and read back here. Every
 * other ill-formed byte becomes U+FFFD. NULL when there is no memory. */
static uint16_t *aj_wt_to_utf16(const char *s, size_t n, size_t *out_len) {
	/* No sequence yields more units than it has bytes. */
	uint16_t *w = AJ_WT_ALLOC((n + 1) * sizeof(uint16_t));
	if (w == NULL) return NULL;
	const unsigned char *p = (const unsigned char *)s;
	size_t i = 0, k = 0;
	while (i < n) {
		uint32_t c = p[i];
		size_t need = 0;
		uint32_t min = 0;
		if (c < 0x80) {
			w[k++] = (uint16_t)c;
			i++;
			continue;
		} else if ((c & 0xe0) == 0xc0) {
			need = 1, min = 0x80, c &= 0x1f;
		} else if ((c & 0xf0) == 0xe0) {
			need = 2, min = 0x800, c &= 0x0f;
		} else if ((c & 0xf8) == 0xf0) {
			need = 3, min = 0x10000, c &= 0x07;
		}
		bool ok = need != 0 && n - i > need;
		for (size_t j = 1; ok && j <= need; j++) {
			if ((p[i + j] & 0xc0) != 0x80) ok = false;
			else c = c << 6 | (p[i + j] & 0x3f);
		}
		if (ok && (c < min || c > 0x10ffff)) ok = false;
		if (!ok) {
			w[k++] = 0xfffd;
			i++;
			continue;
		}
		i += need + 1;
		if (c >= 0x10000) {
			c -= 0x10000;
			w[k++] = (uint16_t)(0xd800 + (c >> 10));
			w[k++] = (uint16_t)(0xdc00 + (c & 0x3ff));
		} else {
			/* Including a lone surrogate, as WTF-8 spells it. */
			w[k++] = (uint16_t)c;
		}
	}
	w[k] = 0;
	if (out_len != NULL) *out_len = k;
	return w;
}

/* UTF-16 to UTF-8, terminated by a zero byte; *out_len is the count
 * without it. A surrogate without its other half is written in three
 * bytes (WTF-8). NULL when there is no memory. */
static char *aj_wt_to_utf8(const uint16_t *w, size_t n, size_t *out_len) {
	/* A unit yields at most three bytes; a pair, two units, four. */
	if (n > (SIZE_MAX - 1) / 3) return NULL;
	char *s = AJ_WT_ALLOC(n * 3 + 1);
	if (s == NULL) return NULL;
	size_t k = 0;
	for (size_t i = 0; i < n; i++) {
		uint32_t c = w[i];
		if (c >= 0xd800 && c < 0xdc00 && i + 1 < n && w[i + 1] >= 0xdc00 && w[i + 1] < 0xe000) {
			c = 0x10000 + ((c - 0xd800) << 10) + (w[i + 1] - 0xdc00);
			i++;
		}
		if (c < 0x80) {
			s[k++] = (char)c;
		} else if (c < 0x800) {
			s[k++] = (char)(0xc0 | c >> 6);
			s[k++] = (char)(0x80 | (c & 0x3f));
		} else if (c < 0x10000) {
			s[k++] = (char)(0xe0 | c >> 12);
			s[k++] = (char)(0x80 | ((c >> 6) & 0x3f));
			s[k++] = (char)(0x80 | (c & 0x3f));
		} else {
			s[k++] = (char)(0xf0 | c >> 18);
			s[k++] = (char)(0x80 | ((c >> 12) & 0x3f));
			s[k++] = (char)(0x80 | ((c >> 6) & 0x3f));
			s[k++] = (char)(0x80 | (c & 0x3f));
		}
	}
	s[k] = 0;
	if (out_len != NULL) *out_len = k;
	return s;
}

/* How many bytes at the end of the n at s are the beginning of a UTF-8
 * sequence that is not finished: what a writer to the console keeps
 * for its next call. 0 to 3. */
static size_t aj_wt_utf8_tail(const char *s, size_t n) {
	const unsigned char *p = (const unsigned char *)s;
	for (size_t back = 1; back <= 3 && back <= n; back++) {
		unsigned char c = p[n - back];
		if ((c & 0xc0) == 0x80) continue; /* a continuation: look further back */
		size_t need = (c & 0xe0) == 0xc0 ? 2 : (c & 0xf0) == 0xe0 ? 3 : (c & 0xf8) == 0xf0 ? 4 : 1;
		return need > back ? back : 0;
	}
	return 0;
}

/* A growing byte string. A failed allocation sets bad and drops what
 * follows. */
typedef struct aj_wt_buf {
	char *p;
	size_t len, cap;
	bool bad;
} aj_wt_buf;

static void aj_wt_put(aj_wt_buf *b, const char *s, size_t n) {
	if (b->bad) return;
	if (n > b->cap - b->len) {
		size_t cap = b->cap ? b->cap : 64;
		while (cap - b->len < n) {
			if (cap > SIZE_MAX / 2) {
				b->bad = true;
				return;
			}
			cap *= 2;
		}
		char *p = AJ_WT_ALLOC(cap);
		if (p == NULL) {
			b->bad = true;
			return;
		}
		if (b->len > 0) memcpy(p, b->p, b->len);
		if (b->p != NULL) AJ_WT_FREE(b->p);
		b->p = p;
		b->cap = cap;
	}
	memcpy(b->p + b->len, s, n);
	b->len += n;
}

static void aj_wt_putc(aj_wt_buf *b, char c) { aj_wt_put(b, &c, 1); }

/* Appends one argument to a command line so that the program started
 * with it reads the argument back exactly. Windows hands a program one
 * string, and the program's C runtime cuts it into arguments by rules
 * of its own (Microsoft's "Parsing C command-line arguments"):
 * arguments end at a space or a tab outside quotes; a quote opens or
 * closes a quoted stretch; backslashes are themselves, except before a
 * quote, where 2n of them are n and the quote is a quote, and 2n+1 are
 * n and the quote is a character of the argument. So an argument is
 * left alone when nothing in it has a meaning, and otherwise is put in
 * quotes, with the backslashes before each quote of its own and before
 * the closing one doubled.
 *
 * This is the reading of programs built with Microsoft's C runtime or
 * mingw's, which is nearly all of them. cmd.exe reads a command line
 * by other rules, which is why the runtime does not start batch files. */
static void aj_wt_quote_arg(aj_wt_buf *b, const char *arg, size_t n) {
	bool plain = n > 0;
	for (size_t i = 0; i < n && plain; i++) {
		char c = arg[i];
		if (c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '"') plain = false;
	}
	if (plain) {
		aj_wt_put(b, arg, n);
		return;
	}
	aj_wt_putc(b, '"');
	size_t slashes = 0;
	for (size_t i = 0; i < n; i++) {
		char c = arg[i];
		if (c == '\\') {
			slashes++;
			continue;
		}
		if (c == '"') {
			/* Each backslash twice, and one more for the quote. */
			for (size_t j = 0; j < slashes * 2 + 1; j++) aj_wt_putc(b, '\\');
		} else {
			for (size_t j = 0; j < slashes; j++) aj_wt_putc(b, '\\');
		}
		slashes = 0;
		aj_wt_putc(b, c);
	}
	/* Those before the closing quote, twice: they must not escape it. */
	for (size_t j = 0; j < slashes * 2; j++) aj_wt_putc(b, '\\');
	aj_wt_putc(b, '"');
}

/* The first word of a command line, the program's name, is read by a
 * simpler rule: it ends at a space or tab outside quotes, and nothing
 * escapes anything. A name cannot hold a quote, so one that is given
 * with one is refused: false. */
static bool aj_wt_quote_program(aj_wt_buf *b, const char *name, size_t n) {
	bool quote = n == 0;
	for (size_t i = 0; i < n; i++) {
		if (name[i] == '"') return false;
		if (name[i] == ' ' || name[i] == '\t') quote = true;
	}
	if (quote) aj_wt_putc(b, '"');
	aj_wt_put(b, name, n);
	if (quote) aj_wt_putc(b, '"');
	return true;
}

/* Cuts a command line into arguments as the C runtime does (the rules
 * above, and inside a quoted stretch two quotes in a row are one quote
 * of the argument): each is appended to out followed by a zero byte,
 * and the count is returned. The program's own arguments are read with
 * this, from the command line Windows keeps in UTF-16, rather than
 * from main's argv, which the C runtime has already forced through the
 * process's code page. */
static int aj_wt_split_cmdline(const char *s, size_t n, aj_wt_buf *out) {
	size_t i = 0;
	int argc = 0;
	/* The program name. */
	if (i < n && s[i] == '"') {
		i++;
		while (i < n && s[i] != '"') aj_wt_putc(out, s[i++]);
		if (i < n) i++;
	} else {
		while (i < n && s[i] != ' ' && s[i] != '\t') aj_wt_putc(out, s[i++]);
	}
	aj_wt_putc(out, 0);
	argc++;
	for (;;) {
		while (i < n && (s[i] == ' ' || s[i] == '\t')) i++;
		if (i >= n) break;
		bool quoted = false;
		for (; i < n; i++) {
			char c = s[i];
			if (!quoted && (c == ' ' || c == '\t')) break;
			if (c == '\\') {
				size_t slashes = 0;
				while (i < n && s[i] == '\\') slashes++, i++;
				if (i < n && s[i] == '"') {
					for (size_t j = 0; j < slashes / 2; j++) aj_wt_putc(out, '\\');
					if (slashes % 2 == 1) aj_wt_putc(out, '"');
					else i--; /* the quote is read as a quote, next */
				} else {
					for (size_t j = 0; j < slashes; j++) aj_wt_putc(out, '\\');
					i--;
				}
				continue;
			}
			if (c == '"') {
				if (quoted && i + 1 < n && s[i + 1] == '"') {
					aj_wt_putc(out, '"');
					i++;
				} else {
					quoted = !quoted;
				}
				continue;
			}
			aj_wt_putc(out, c);
		}
		aj_wt_putc(out, 0);
		argc++;
	}
	return argc;
}

#endif
