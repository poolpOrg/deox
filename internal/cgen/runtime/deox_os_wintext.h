/* deox runtime: the part of the Windows half that calls nothing of
 * Windows, so that it can be compiled and tested on any system
 * (internal/cgen/wintext_test.go, winonce_test.go): UTF-8 to and from
 * UTF-16, the quoting of a command line, the reading of the
 * executable's symbol and line tables, and the once-only load of them.
 *
 * UTF-16 units are uint16_t here, which is what wchar_t is on Windows
 * and is not anywhere else. Memory comes from the allocator named by
 * DX_WT_ALLOC and DX_WT_FREE (malloc and free unless said otherwise). */
#ifndef DX_OS_WINTEXT_H
#define DX_OS_WINTEXT_H

#include <stddef.h>
#include <stdint.h>
#include <stdbool.h>
#include <string.h>
#include <stdatomic.h>

#ifndef DX_WT_ALLOC
#define DX_WT_ALLOC(n) malloc(n)
#define DX_WT_FREE(p) free(p)
#endif

/* UTF-8 to UTF-16, terminated by a zero unit; *out_len is the count
 * without it. A file name on Windows is any sequence of 16-bit units,
 * half a surrogate pair included, and such a name must be writable in
 * UTF-8 and come back as it was: a lone surrogate is written in the
 * three-byte form UTF-8 forbids (WTF-8), and read back here. Every
 * other ill-formed byte becomes U+FFFD. NULL when there is no memory. */
static uint16_t *dx_wt_to_utf16(const char *s, size_t n, size_t *out_len) {
	/* No sequence yields more units than it has bytes. */
	uint16_t *w = DX_WT_ALLOC((n + 1) * sizeof(uint16_t));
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
static char *dx_wt_to_utf8(const uint16_t *w, size_t n, size_t *out_len) {
	/* A unit yields at most three bytes; a pair, two units, four. */
	if (n > (SIZE_MAX - 1) / 3) return NULL;
	char *s = DX_WT_ALLOC(n * 3 + 1);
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
static size_t dx_wt_utf8_tail(const char *s, size_t n) {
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
typedef struct dx_wt_buf {
	char *p;
	size_t len, cap;
	bool bad;
} dx_wt_buf;

static void dx_wt_put(dx_wt_buf *b, const char *s, size_t n) {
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
		char *p = DX_WT_ALLOC(cap);
		if (p == NULL) {
			b->bad = true;
			return;
		}
		if (b->len > 0) memcpy(p, b->p, b->len);
		if (b->p != NULL) DX_WT_FREE(b->p);
		b->p = p;
		b->cap = cap;
	}
	memcpy(b->p + b->len, s, n);
	b->len += n;
}

static void dx_wt_putc(dx_wt_buf *b, char c) { dx_wt_put(b, &c, 1); }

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
static void dx_wt_quote_arg(dx_wt_buf *b, const char *arg, size_t n) {
	bool plain = n > 0;
	for (size_t i = 0; i < n && plain; i++) {
		char c = arg[i];
		if (c == ' ' || c == '\t' || c == '\n' || c == '\v' || c == '"') plain = false;
	}
	if (plain) {
		dx_wt_put(b, arg, n);
		return;
	}
	dx_wt_putc(b, '"');
	size_t slashes = 0;
	for (size_t i = 0; i < n; i++) {
		char c = arg[i];
		if (c == '\\') {
			slashes++;
			continue;
		}
		if (c == '"') {
			/* Each backslash twice, and one more for the quote. */
			for (size_t j = 0; j < slashes * 2 + 1; j++) dx_wt_putc(b, '\\');
		} else {
			for (size_t j = 0; j < slashes; j++) dx_wt_putc(b, '\\');
		}
		slashes = 0;
		dx_wt_putc(b, c);
	}
	/* Those before the closing quote, twice: they must not escape it. */
	for (size_t j = 0; j < slashes * 2; j++) dx_wt_putc(b, '\\');
	dx_wt_putc(b, '"');
}

/* The first word of a command line, the program's name, is read by a
 * simpler rule: it ends at a space or tab outside quotes, and nothing
 * escapes anything. A name cannot hold a quote, so one that is given
 * with one is refused: false. */
static bool dx_wt_quote_program(dx_wt_buf *b, const char *name, size_t n) {
	bool quote = n == 0;
	for (size_t i = 0; i < n; i++) {
		if (name[i] == '"') return false;
		if (name[i] == ' ' || name[i] == '\t') quote = true;
	}
	if (quote) dx_wt_putc(b, '"');
	dx_wt_put(b, name, n);
	if (quote) dx_wt_putc(b, '"');
	return true;
}

/* Cuts a command line into arguments as the C runtime does (the rules
 * above, and inside a quoted stretch two quotes in a row are one quote
 * of the argument): each is appended to out followed by a zero byte,
 * and the count is returned. The program's own arguments are read with
 * this, from the command line Windows keeps in UTF-16, rather than
 * from main's argv, which the C runtime has already forced through the
 * process's code page. */
static int dx_wt_split_cmdline(const char *s, size_t n, dx_wt_buf *out) {
	size_t i = 0;
	int argc = 0;
	/* The program name. */
	if (i < n && s[i] == '"') {
		i++;
		while (i < n && s[i] != '"') dx_wt_putc(out, s[i++]);
		if (i < n) i++;
	} else {
		while (i < n && s[i] != ' ' && s[i] != '\t') dx_wt_putc(out, s[i++]);
	}
	dx_wt_putc(out, 0);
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
					for (size_t j = 0; j < slashes / 2; j++) dx_wt_putc(out, '\\');
					if (slashes % 2 == 1) dx_wt_putc(out, '"');
					else i--; /* the quote is read as a quote, next */
				} else {
					for (size_t j = 0; j < slashes; j++) dx_wt_putc(out, '\\');
					i--;
				}
				continue;
			}
			if (c == '"') {
				if (quoted && i + 1 < n && s[i + 1] == '"') {
					dx_wt_putc(out, '"');
					i++;
				} else {
					quoted = !quoted;
				}
				continue;
			}
			dx_wt_putc(out, c);
		}
		dx_wt_putc(out, 0);
		argc++;
	}
	return argc;
}

/* ------------------------------------------------------------------ */
/* The executable, as far as a panic's trace reads it                  */

/* A Windows executable (PE) built by gcc or clang keeps a symbol table
 * (COFF's) and, built with -g, DWARF debug sections, neither of which
 * Windows loads: they are read from the file. What is wanted of it is
 * here, found through a function that reads the file at an offset, so
 * that it can be tried on any system against an executable built for
 * Windows. Sizes come from the file and are bounded before anything
 * is allocated by them. */
typedef bool (*dx_wt_read_fn)(void *ctx, uint64_t off, void *buf, size_t n);

typedef struct dx_wt_pe_sym {
	uint32_t rva;  /* where the function starts, from the image's base */
	uint32_t name; /* offset in strs */
} dx_wt_pe_sym;

typedef struct dx_wt_pe_section {
	uint64_t off; /* in the file */
	uint32_t size;
} dx_wt_pe_section;

typedef struct dx_wt_pe {
	uint64_t image_base; /* the address the program was linked to load at */
	uint32_t image_size;
	dx_wt_pe_sym *syms; /* the functions, sorted by rva */
	size_t nsyms;
	char *strs;
	size_t nstrs;
	/* .debug_line, .debug_line_str and .debug_str; size 0 when absent. */
	dx_wt_pe_section line, line_str, debug_str;
} dx_wt_pe;

static uint32_t dx_wt_le32(const unsigned char *p) { return p[0] | (uint32_t)p[1] << 8 | (uint32_t)p[2] << 16 | (uint32_t)p[3] << 24; }
static uint32_t dx_wt_le16(const unsigned char *p) { return p[0] | (uint32_t)p[1] << 8; }

static void dx_wt_pe_sort(dx_wt_pe_sym *v, size_t n) {
	/* Shell sort: no callback, no recursion, and symbol tables come
	 * nearly sorted. */
	for (size_t gap = n / 2; gap > 0; gap /= 2) {
		for (size_t i = gap; i < n; i++) {
			dx_wt_pe_sym x = v[i];
			size_t j = i;
			for (; j >= gap && v[j - gap].rva > x.rva; j -= gap) v[j] = v[j - gap];
			v[j] = x;
		}
	}
}

/* Reads the headers, the function symbols and where the debug sections
 * are. False for a file that is not a 64-bit PE; a file without a
 * symbol table (stripped) loads with no symbols. */
static bool dx_wt_pe_load(dx_wt_read_fn read, void *ctx, dx_wt_pe *pe) {
	enum { MAX_SYMS = 4 << 20, MAX_STRS = 256 << 20, MAX_SECTIONS = 4096 };
	memset(pe, 0, sizeof *pe);
	unsigned char dos[64], hdr[24], opt[60], *secs = NULL, *raw = NULL;
	char *strs = NULL;
	dx_wt_pe_sym *v = NULL;
	bool ok = false;
	if (!read(ctx, 0, dos, sizeof dos) || dos[0] != 'M' || dos[1] != 'Z') return false;
	uint32_t peoff = dx_wt_le32(dos + 0x3c);
	if (!read(ctx, peoff, hdr, sizeof hdr) || memcmp(hdr, "PE\0\0", 4) != 0) return false;
	uint32_t nsec = dx_wt_le16(hdr + 6), symoff = dx_wt_le32(hdr + 12), nsym = dx_wt_le32(hdr + 16), optsz = dx_wt_le16(hdr + 20);
	/* PE32+: the 64-bit form of the optional header. */
	if (optsz < sizeof opt || !read(ctx, (uint64_t)peoff + 24, opt, sizeof opt) || dx_wt_le16(opt) != 0x20b) return false;
	pe->image_base = (uint64_t)dx_wt_le32(opt + 24) | (uint64_t)dx_wt_le32(opt + 28) << 32;
	pe->image_size = dx_wt_le32(opt + 56);
	if (nsec == 0 || nsec > MAX_SECTIONS) return false;
	secs = DX_WT_ALLOC((size_t)nsec * 40);
	if (secs == NULL || !read(ctx, (uint64_t)peoff + 24 + optsz, secs, (size_t)nsec * 40)) goto out;
	/* The strings: names of symbols, and of sections whose names are
	 * longer than the eight bytes a header has for one. */
	uint64_t stroff = (uint64_t)symoff + (uint64_t)nsym * 18;
	uint32_t strsz = 0;
	if (symoff != 0 && nsym <= MAX_SYMS) {
		unsigned char szb[4];
		if (read(ctx, stroff, szb, 4)) strsz = dx_wt_le32(szb);
		if (strsz < 4 || strsz > MAX_STRS) strsz = 0;
	} else {
		nsym = 0;
	}
	/* Short symbol names, eight bytes in the record, go after the table. */
	strs = DX_WT_ALLOC((size_t)strsz + (size_t)nsym * 9 + 1);
	if (strs == NULL) goto out;
	if (strsz > 0 && !read(ctx, stroff, strs, strsz)) strsz = 0, nsym = 0;
	if (strsz > 0) strs[strsz - 1] = 0;
	size_t nstrs = strsz;
	for (uint32_t i = 0; i < nsec; i++) {
		const unsigned char *s = secs + (size_t)i * 40;
		char name[32];
		memcpy(name, s, 8);
		name[8] = 0;
		if (name[0] == '/') {
			/* "/123": the name is at that offset in the strings. */
			uint32_t at = 0;
			for (int k = 1; k < 8 && name[k] >= '0' && name[k] <= '9'; k++) at = at * 10 + (uint32_t)(name[k] - '0');
			name[0] = 0;
			if (at >= 4 && at < strsz) {
				size_t k = 0;
				while (k < sizeof name - 1 && strs[at + k] != 0) name[k] = strs[at + k], k++;
				name[k] = 0;
			}
		}
		dx_wt_pe_section *into = strcmp(name, ".debug_line") == 0 ? &pe->line : strcmp(name, ".debug_line_str") == 0 ? &pe->line_str : strcmp(name, ".debug_str") == 0 ? &pe->debug_str : NULL;
		if (into == NULL) continue;
		uint32_t vsize = dx_wt_le32(s + 8), rsize = dx_wt_le32(s + 16);
		into->off = dx_wt_le32(s + 20);
		/* The file holds the section padded; its own size is the other. */
		into->size = vsize != 0 && vsize < rsize ? vsize : rsize;
	}
	if (nsym > 0) {
		raw = DX_WT_ALLOC((size_t)nsym * 18);
		v = DX_WT_ALLOC((size_t)nsym * sizeof *v);
		if (raw == NULL || v == NULL || !read(ctx, symoff, raw, (size_t)nsym * 18)) goto out;
		size_t n = 0;
		for (uint32_t i = 0; i < nsym; i++) {
			const unsigned char *s = raw + (size_t)i * 18;
			uint32_t value = dx_wt_le32(s + 8), type = dx_wt_le16(s + 14), aux = s[17];
			int sec = (int16_t)dx_wt_le16(s + 12);
			/* A function defined in a section of this image. */
			if (type == 0x20 && sec >= 1 && (uint32_t)sec <= nsec) {
				uint32_t name;
				if (dx_wt_le32(s) == 0) {
					name = dx_wt_le32(s + 4);
					if (name >= strsz) name = strsz - 1;
				} else {
					name = (uint32_t)nstrs;
					memcpy(strs + nstrs, s, 8);
					strs[nstrs + 8] = 0;
					nstrs += 9;
				}
				v[n].rva = dx_wt_le32(secs + (size_t)(sec - 1) * 40 + 12) + value;
				v[n].name = name;
				n++;
			}
			i += aux;
		}
		dx_wt_pe_sort(v, n);
		pe->syms = v;
		pe->nsyms = n;
		v = NULL;
	}
	pe->strs = strs;
	pe->nstrs = nstrs;
	strs = NULL;
	ok = true;
out:
	if (secs != NULL) DX_WT_FREE(secs);
	if (raw != NULL) DX_WT_FREE(raw);
	if (strs != NULL) DX_WT_FREE(strs);
	if (v != NULL) DX_WT_FREE(v);
	return ok;
}

/* The function whose code holds the address rva: the last one that
 * starts at or before it, and where it starts. NULL outside the image
 * or before the first function. */
static const char *dx_wt_pe_symbol(const dx_wt_pe *pe, uint64_t rva, uint32_t *start) {
	if (rva >= pe->image_size) return NULL;
	size_t lo = 0, hi = pe->nsyms;
	while (lo < hi) {
		size_t mid = lo + (hi - lo) / 2;
		if (pe->syms[mid].rva <= rva) lo = mid + 1; else hi = mid;
	}
	if (lo == 0) return NULL;
	if (start != NULL) *start = pe->syms[lo - 1].rva;
	return pe->strs + pe->syms[lo - 1].name;
}


/* A load done once, by whichever caller asks first (#2444): the
 * executable's tables, which a panic's trace asks for under its lock,
 * and a profile written at exit or a task dump under none, so that two
 * threads may ask at once. The first to ask is told to load, and calls
 * dx_wt_once_end when every word of it is written. A call that finds
 * the load under way, another thread's or its own (a fault taken in
 * it, traced), is told so and goes on without the tables, as a trace
 * of a build without -g does: it does not wait, since the thread it
 * would wait on may be the one stopped. One told it is done reads what
 * the load wrote: done is stored with release after it, and read with
 * acquire. In a struct with the tables, zero is "not asked". */
typedef _Atomic int dx_wt_once;
enum { DX_WT_ONCE_NONE, DX_WT_ONCE_BUSY, DX_WT_ONCE_DONE };

/* True when the caller is to load. False otherwise, with *done saying
 * whether the load is done (true) or under way (false). */
static bool dx_wt_once_begin(dx_wt_once *o, bool *done) {
	int s = atomic_load_explicit(o, memory_order_acquire);
	if (s == DX_WT_ONCE_NONE &&
	    atomic_compare_exchange_strong_explicit(o, &s, DX_WT_ONCE_BUSY, memory_order_acquire, memory_order_acquire)) {
		*done = false;
		return true;
	}
	*done = s == DX_WT_ONCE_DONE;
	return false;
}

/* The load is written: a call from now on is told it is done. */
static void dx_wt_once_end(dx_wt_once *o) {
	atomic_store_explicit(o, DX_WT_ONCE_DONE, memory_order_release);
}
#endif
