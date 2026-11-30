/* The host of `deox repl` (docs/repl.md): the runtime and a loop that
 * loads each input, a shared object, and runs it on the main task.
 *
 * The driver writes commands on descriptor 3, one a line: "run PATH"
 * loads the shared object at PATH and calls its dx_repl_enter, and
 * "quit", or the end of the descriptor, ends the session. The host
 * answers on descriptor 4: "show N" and N bytes for each value an input
 * shows, each maybe followed by "display N" and N bytes, the map of its
 * mime_bundle method (dx_repl_display), then "ok" when the input ran, "err" when it failed through an
 * error, which it has printed, or "load TEXT" when it could not be
 * loaded. Before each answer, with DEOX_REPL_MARK in its environment,
 * it writes a mark on its standard output and error, which the driver
 * then reads through pipes: what came before the mark is the input's.
 *
 * An input that runs calls dx_repl_wait at its end, with the addresses
 * of the values the next input sees, so the next input runs inside it
 * and its frame keeps its values alive. When the session ends every
 * dx_repl_wait returns false, and each input returns in turn, the last
 * first, dropping its values as a block does at its end. */

#include "deox.h"

#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>

#ifdef _WIN32
/* A Windows process inherits no descriptor but its standard three: the
 * driver passes the two pipes as inherited handles, named in the
 * environment, and each input is a DLL linked against the import
 * library of this executable. */
#include <windows.h>
#include <fcntl.h>
#include <io.h>

static int DX_REPL_IN = -1, DX_REPL_OUT = -1;

static int dx_repl_handle(const char *name, int flags) {
	const char *v = getenv(name);
	if (v == NULL) return -1;
	return _open_osfhandle((intptr_t)_strtoui64(v, NULL, 10), flags | _O_BINARY);
}

static void dx_repl_open(void) {
	DX_REPL_IN = dx_repl_handle("DEOX_REPL_IN", _O_RDONLY);
	DX_REPL_OUT = dx_repl_handle("DEOX_REPL_OUT", _O_WRONLY);
}

static void *dx_repl_load(const char *path) { return (void *)LoadLibraryA(path); }

static void *dx_repl_sym(void *h, const char *name) { return (void *)GetProcAddress((HMODULE)h, name); }

static const char *dx_repl_error(void) {
	static char msg[64];
	snprintf(msg, sizeof msg, "LoadLibrary failed: error %lu", (unsigned long)GetLastError());
	return msg;
}
#else
#include <dlfcn.h>

enum { DX_REPL_IN = 3, DX_REPL_OUT = 4 };

static void dx_repl_open(void) {}

static void *dx_repl_load(const char *path) { return dlopen(path, RTLD_NOW | RTLD_LOCAL); }

static void *dx_repl_sym(void *h, const char *name) { return dlsym(h, name); }

static const char *dx_repl_error(void) { return dlerror(); }
#endif

static int dx_repl_ending;

static void dx_repl_write(const char *p, size_t n) {
	while (n > 0) {
		ssize_t w = write(DX_REPL_OUT, p, n);
		if (w <= 0) {
			dx_repl_ending = 1;
			return;
		}
		p += w;
		n -= (size_t)w;
	}
}

/* Set when the driver reads the program's output (deox repl -json): a
 * mark on each stream ends what an input wrote. */
static int dx_repl_mark = -1;

static void dx_repl_marks(void) {
	static const char mark[] = "\x1e" "deox-repl\x1e";
	if (dx_repl_mark < 0) dx_repl_mark = getenv("DEOX_REPL_MARK") != NULL;
	if (!dx_repl_mark) return;
	for (int fd = 1; fd <= 2; fd++) {
		const char *p = mark;
		size_t n = sizeof mark - 1;
		while (n > 0) {
			ssize_t w = write(fd, p, n);
			if (w <= 0) break;
			p += w;
			n -= (size_t)w;
		}
	}
}

static void dx_repl_reply(const char *s) {
	fflush(stdout);
	fflush(stderr);
	dx_repl_marks();
	dx_repl_write(s, strlen(s));
}

/* What an input shows: its text, which the driver puts after the type. */
void dx_repl_show(dx_string s) {
	char head[32];
	int n = snprintf(head, sizeof head, "show %zu\n", (size_t)s.len);
	dx_repl_write(head, (size_t)n);
	dx_repl_write(dx_str_data(s), (size_t)s.len);
}

/* What a shown value displays beside its text (deox repl -json): the
 * map its mime_bundle method returns, a MIME type to its data, as
 * fields that dx_repl_push_field wrote, a key and its value in turn. */
void dx_repl_display(dx_string s) {
	char head[32];
	int n = snprintf(head, sizeof head, "display %zu\n", (size_t)s.len);
	dx_repl_write(head, (size_t)n);
	dx_repl_write(dx_str_data(s), (size_t)s.len);
}

/* A field of what dx_repl_display sends: its length, a newline, and
 * its bytes. */
void dx_repl_push_field(dx_sb *sb, dx_string s) {
	char head[32];
	snprintf(head, sizeof head, "%zu\n", (size_t)s.len);
	dx_sb_push_cstr(sb, head);
	dx_sb_push_str(sb, s);
}

/* A string as the session shows it: quoted, with what would not read
 * back escaped. */
void dx_sb_push_quoted(dx_sb *sb, dx_string s) {
	const unsigned char *p = (const unsigned char *)dx_str_data(s);
	dx_sb_push_byte(sb, '"');
	for (dx_size i = 0; i < s.len; i++) {
		unsigned char c = p[i];
		switch (c) {
		case '"': dx_sb_push_cstr(sb, "\\\""); break;
		case '\\': dx_sb_push_cstr(sb, "\\\\"); break;
		case '\n': dx_sb_push_cstr(sb, "\\n"); break;
		case '\t': dx_sb_push_cstr(sb, "\\t"); break;
		case '\r': dx_sb_push_cstr(sb, "\\r"); break;
		default:
			if (c < 0x20 || c == 0x7f) {
				char e[8];
				snprintf(e, sizeof e, "\\x%02x", c);
				dx_sb_push_cstr(sb, e);
			} else {
				dx_sb_push_byte(sb, (char)c);
			}
		}
	}
	dx_sb_push_byte(sb, '"');
}

/* The slots of the session's functions, by key: each holds the newest
 * loaded definition, which the copies of earlier inputs call (step 4 of
 * docs/repl.md). A slot is never freed: the units stay loaded. */
struct dx_repl_slot {
	struct dx_repl_slot *next;
	void *fn;
	char key[];
};

static struct dx_repl_slot *dx_repl_slots;

void **dx_repl_slot(const char *key) {
	for (struct dx_repl_slot *s = dx_repl_slots; s != NULL; s = s->next)
		if (strcmp(s->key, key) == 0) return &s->fn;
	size_t n = strlen(key) + 1;
	struct dx_repl_slot *s = malloc(sizeof *s + n);
	if (s == NULL) abort();
	memcpy(s->key, key, n);
	s->fn = NULL;
	s->next = dx_repl_slots;
	dx_repl_slots = s;
	return &s->fn;
}

/* A command, read on the thread's system stack: the read blocks. */
struct dx_repl_line {
	char buf[4096];
	int ok;
};

static void dx_repl_read(void *arg) {
	struct dx_repl_line *l = arg;
	size_t n = 0;
	l->ok = 0;
	while (n + 1 < sizeof l->buf) {
		char c;
		ssize_t r = read(DX_REPL_IN, &c, 1);
		if (r <= 0) return;
		if (c == '\n') break;
		l->buf[n++] = c;
	}
	l->buf[n] = 0;
	l->ok = 1;
}

dx_bool dx_repl_wait(void **slots) {
	if (slots != NULL) dx_repl_reply("ok\n");
	struct dx_repl_line line;
	while (!dx_repl_ending) {
		dx_foreign_call(dx_repl_read, &line);
		if (!line.ok || strcmp(line.buf, "quit") == 0) break;
		if (strncmp(line.buf, "run ", 4) != 0) {
			dx_repl_reply("load unknown command\n");
			continue;
		}
		void *h = dx_repl_load(line.buf + 4);
		int (*enter)(void **) = h ? (int (*)(void **))dx_repl_sym(h, "dx_repl_enter") : NULL;
		if (enter == NULL) {
			char msg[1200];
			snprintf(msg, sizeof msg, "load %s\n", dx_repl_error());
			dx_repl_reply(msg);
			continue;
		}
		/* The shared object stays loaded: the values it made point at
		 * its code and its data. */
		enter(slots);
		if (dx_repl_ending) break;
		dx_repl_reply("err\n");
	}
	dx_repl_ending = 1;
	return false;
}

static void dx_repl_main(void *arg) {
	(void)arg;
	dx_repl_wait(NULL);
}

int main(int argc, char **argv) {
	dx_repl_open();
	dx_init(argc, argv);
	dx_run(dx_repl_main, NULL);
}
