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
 * first, its Next dropping the values it declared that no later input
 * took (dx_repl_hold), as a block does at its end. */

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

/* The values each waiting input owns (#2046): an input's Next takes the
 * values its input declared, keeps them in its frame for the session,
 * and drops at the end those still live. Each entry is a waiting Next:
 * the addresses of its values and their live flags, the innermost
 * last. A later input that takes a value by own clears its flag
 * (dx_repl_take), and the value is then that input's to end: one drop,
 * where a compiled program has it, and never again at the end. */
struct dx_repl_held {
	void **slots;
	dx_bool *live;
	int n;
};
static struct dx_repl_held *dx_repl_held;
static int dx_repl_nheld, dx_repl_cheld;

void dx_repl_hold(void **slots, dx_bool *live, int n) {
	if (dx_repl_nheld == dx_repl_cheld) {
		dx_repl_cheld = dx_repl_cheld ? dx_repl_cheld * 2 : 16;
		dx_repl_held = realloc(dx_repl_held, sizeof *dx_repl_held * dx_repl_cheld);
		if (dx_repl_held == NULL) abort();
	}
	dx_repl_held[dx_repl_nheld++] = (struct dx_repl_held){ slots, live, n };
}

void dx_repl_unhold(void) {
	dx_repl_nheld--;
}

/* An input took the value at p by own: its owner no longer drops it. A
 * value passed on unchanged has the one address its owner gave it. No
 * owner still holding it would be a value dropped twice, by the input
 * and by whoever does hold it: the host stops (values' review). */
void dx_repl_take(void *p) {
	for (int i = dx_repl_nheld - 1; i >= 0; i--) {
		struct dx_repl_held *h = &dx_repl_held[i];
		for (int k = 0; k < h->n; k++) {
			if (h->slots[k] == p && h->live[k]) {
				h->live[k] = false;
				return;
			}
		}
	}
	fflush(stdout);
	fprintf(stderr, "deox repl: an input took a value that no earlier input holds; the session stops rather than drop it twice\n");
	abort();
}

/* The imported packages' values, one storage each for the session
 * (cgen's replGlobal): each input's unit is the whole program, with its
 * own copy of every package's values, so a package's state set in one
 * input was not seen by the next. A unit points its values here before
 * its initialisers run, and runs a package's initialiser only when it
 * is the first unit to load that package. The storage lives until the
 * host exits: what it holds is never dropped, as a program's package
 * values are not. The key is the package's path, the value's name and
 * its type; a key asked for with another size is a fault of the
 * generator's, or a package changed on disk during the session, and
 * stops the host rather than share a wrong layout. Only the size is
 * compared: a layout changed at the same size is not caught. */
struct dx_repl_global {
	char *key;
	size_t size;
	void *p;
	struct dx_repl_global *next;
};
static struct dx_repl_global *dx_repl_globals;

void *dx_repl_global(const char *key, size_t size) {
	for (struct dx_repl_global *g = dx_repl_globals; g != NULL; g = g->next) {
		if (strcmp(g->key, key) != 0) continue;
		if (g->size != size) {
			fprintf(stderr, "deox repl: %s is laid out otherwise in this input than in an earlier one\n", key);
			abort();
		}
		return g->p;
	}
	struct dx_repl_global *g = malloc(sizeof *g);
	char *k = strdup(key);
	void *p = calloc(1, size == 0 ? 1 : size);
	if (g == NULL || k == NULL || p == NULL) {
		free(g);
		free(k);
		free(p);
		dx_panic_cstr("out of memory");
	}
	*g = (struct dx_repl_global){ k, size, p, dx_repl_globals };
	dx_repl_globals = g;
	return p;
}

/* Whether this is the first time a unit of the session loads path: then
 * that unit runs the package's initialiser, and no later one does. The
 * package counts as loaded before its initialiser runs, which is sound
 * because a panic in an input ends the host: an initialiser that panics
 * runs again in the next host. Were a REPL ever to recover an input's
 * panic, a half-run initialiser would leave its values zeroed and the
 * package marked as loaded. */
struct dx_repl_package {
	char *path;
	struct dx_repl_package *next;
};
static struct dx_repl_package *dx_repl_packages;

int dx_repl_package(const char *path) {
	for (struct dx_repl_package *p = dx_repl_packages; p != NULL; p = p->next) {
		if (strcmp(p->path, path) == 0) return 0;
	}
	struct dx_repl_package *p = malloc(sizeof *p);
	char *s = strdup(path);
	if (p == NULL || s == NULL) {
		free(p);
		free(s);
		dx_panic_cstr("out of memory");
	}
	*p = (struct dx_repl_package){ s, dx_repl_packages };
	dx_repl_packages = p;
	return 1;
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
