#include "aj.h"

#include <inttypes.h>
#include <math.h>

int aj_argc;
char **aj_argv;
static pthread_mutex_t aj_print_mu = PTHREAD_MUTEX_INITIALIZER;

void aj_init(int argc, char **argv) {
	aj_argc = argc;
	aj_argv = argv;
}

__attribute__((noreturn)) void aj_panic_cstr(const char *msg) {
	fprintf(stderr, "panic: %s\n", msg);
	fflush(stderr);
	abort();
}

__attribute__((noreturn)) void aj_panic(aj_string msg) {
	fprintf(stderr, "panic: %.*s\n", (int)msg.len, aj_str_data(msg));
	fflush(stderr);
	abort();
}

void aj_print(aj_string s) {
	pthread_mutex_lock(&aj_print_mu);
	fwrite(aj_str_data(s), 1, s.len, stdout);
	fputc('\n', stdout);
	pthread_mutex_unlock(&aj_print_mu);
}

/* ------------------------------------------------------------------ */
/* Strings                                                             */

static aj_strbuf *aj_strbuf_alloc(aj_size len) {
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + len + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	return b;
}

aj_string aj_str_from(const char *data, aj_size len) {
	aj_strbuf *b = aj_strbuf_alloc(len);
	memcpy(b->data, data, len);
	return (aj_string){b, 0, len};
}

aj_string aj_str_concat(aj_string a, aj_string b) {
	aj_strbuf *r = aj_strbuf_alloc(a.len + b.len);
	memcpy(r->data, aj_str_data(a), a.len);
	memcpy(r->data + a.len, aj_str_data(b), b.len);
	return (aj_string){r, 0, a.len + b.len};
}

bool aj_str_eq(aj_string a, aj_string b) {
	return a.len == b.len && memcmp(aj_str_data(a), aj_str_data(b), a.len) == 0;
}

int aj_str_cmp(aj_string a, aj_string b) {
	aj_size n = a.len < b.len ? a.len : b.len;
	int c = memcmp(aj_str_data(a), aj_str_data(b), n);
	if (c != 0) return c;
	return a.len < b.len ? -1 : a.len > b.len ? 1 : 0;
}

/* ------------------------------------------------------------------ */
/* strbuf                                                              */

void aj_sb_reserve(aj_sb *sb, aj_size extra) {
	if (sb->len + extra <= sb->cap) return;
	aj_size cap = sb->cap ? sb->cap * 2 : 64;
	while (cap < sb->len + extra) cap *= 2;
	sb->data = realloc(sb->data, cap);
	if (sb->data == NULL) aj_panic_cstr("out of memory");
	sb->cap = cap;
}

void aj_sb_push_bytes(aj_sb *sb, const char *data, aj_size len) {
	aj_sb_reserve(sb, len);
	memcpy(sb->data + sb->len, data, len);
	sb->len += len;
}

void aj_sb_push_int(aj_sb *sb, aj_int v) {
	char tmp[32];
	int n = snprintf(tmp, sizeof tmp, "%" PRId64, v);
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

void aj_sb_push_uint(aj_sb *sb, aj_uint v) {
	char tmp[32];
	int n = snprintf(tmp, sizeof tmp, "%" PRIu64, v);
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

void aj_sb_push_f64(aj_sb *sb, aj_f64 v) {
	char tmp[64];
	int n = snprintf(tmp, sizeof tmp, "%g", v);
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

void aj_sb_push_bool(aj_sb *sb, aj_bool v) {
	aj_sb_push_cstr(sb, v ? "true" : "false");
}

void aj_sb_push_rune(aj_sb *sb, aj_rune r) {
	char tmp[4];
	int n;
	if (r < 0x80) { tmp[0] = (char)r; n = 1; }
	else if (r < 0x800) { tmp[0] = (char)(0xC0 | (r >> 6)); tmp[1] = (char)(0x80 | (r & 0x3F)); n = 2; }
	else if (r < 0x10000) { tmp[0] = (char)(0xE0 | (r >> 12)); tmp[1] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[2] = (char)(0x80 | (r & 0x3F)); n = 3; }
	else { tmp[0] = (char)(0xF0 | (r >> 18)); tmp[1] = (char)(0x80 | ((r >> 12) & 0x3F)); tmp[2] = (char)(0x80 | ((r >> 6) & 0x3F)); tmp[3] = (char)(0x80 | (r & 0x3F)); n = 4; }
	aj_sb_push_bytes(sb, tmp, (aj_size)n);
}

aj_string aj_sb_into_string(aj_sb *sb) {
	aj_string s = aj_str_from(sb->data ? sb->data : "", sb->len);
	free(sb->data);
	sb->data = NULL;
	sb->len = sb->cap = 0;
	return s;
}

aj_sb aj_sb_copy(const aj_sb *sb) {
	aj_sb r = aj_sb_new();
	if (sb->len) aj_sb_push_bytes(&r, sb->data, sb->len);
	return r;
}

/* ------------------------------------------------------------------ */
/* Lists                                                               */

void aj_list_grow(aj_list_raw *l, aj_size elem_size) {
	aj_size cap = l->cap ? l->cap * 2 : 8;
	l->items = realloc(l->items, cap * elem_size);
	if (l->items == NULL) aj_panic_cstr("out of memory");
	l->cap = cap;
}

/* ------------------------------------------------------------------ */
/* Channels                                                            */

aj_chan *aj_chan_new(aj_size elem_size, aj_size cap, void (*drop_elem)(void *)) {
	aj_chan *c = calloc(1, sizeof *c);
	if (c == NULL) aj_panic_cstr("out of memory");
	aj_hdr_init(&c->hdr);
	/* An unbuffered channel is a one-slot channel in this runtime; the
	 * rendezvous semantics come with the scheduler. */
	if (cap == 0) cap = 1;
	c->buf = malloc(elem_size * cap);
	if (c->buf == NULL) aj_panic_cstr("out of memory");
	c->elem = elem_size;
	c->cap = cap;
	c->drop_elem = drop_elem;
	pthread_mutex_init(&c->mu, NULL);
	pthread_cond_init(&c->can_send, NULL);
	pthread_cond_init(&c->can_recv, NULL);
	return c;
}

static void aj_chan_put(aj_chan *c, const void *elem) {
	aj_size tail = (c->head + c->len) % c->cap;
	memcpy(c->buf + tail * c->elem, elem, c->elem);
	c->len++;
}

static void aj_chan_take(aj_chan *c, void *out) {
	memcpy(out, c->buf + c->head * c->elem, c->elem);
	c->head = (c->head + 1) % c->cap;
	c->len--;
}

void aj_chan_send(aj_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	while (c->len == c->cap && !c->closed) pthread_cond_wait(&c->can_send, &c->mu);
	if (c->closed) {
		pthread_mutex_unlock(&c->mu);
		aj_panic_cstr("send on closed channel");
	}
	aj_chan_put(c, elem);
	pthread_cond_signal(&c->can_recv);
	pthread_mutex_unlock(&c->mu);
}

bool aj_chan_recv(aj_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	while (c->len == 0 && !c->closed) pthread_cond_wait(&c->can_recv, &c->mu);
	if (c->len == 0) {
		pthread_mutex_unlock(&c->mu);
		return false;
	}
	aj_chan_take(c, out);
	pthread_cond_signal(&c->can_send);
	pthread_mutex_unlock(&c->mu);
	return true;
}

bool aj_chan_try_send(aj_chan *c, const void *elem) {
	pthread_mutex_lock(&c->mu);
	if (c->closed) {
		pthread_mutex_unlock(&c->mu);
		aj_panic_cstr("send on closed channel");
	}
	if (c->len == c->cap) {
		pthread_mutex_unlock(&c->mu);
		return false;
	}
	aj_chan_put(c, elem);
	pthread_cond_signal(&c->can_recv);
	pthread_mutex_unlock(&c->mu);
	return true;
}

int aj_chan_try_recv(aj_chan *c, void *out) {
	pthread_mutex_lock(&c->mu);
	if (c->len == 0) {
		int r = c->closed ? -1 : 0;
		pthread_mutex_unlock(&c->mu);
		return r;
	}
	aj_chan_take(c, out);
	pthread_cond_signal(&c->can_send);
	pthread_mutex_unlock(&c->mu);
	return 1;
}

void aj_chan_close(aj_chan *c) {
	pthread_mutex_lock(&c->mu);
	c->closed = true;
	pthread_cond_broadcast(&c->can_recv);
	pthread_cond_broadcast(&c->can_send);
	pthread_mutex_unlock(&c->mu);
}

void aj_chan_drop(aj_chan *c) {
	if (!aj_dec(&c->hdr)) return;
	if (c->drop_elem != NULL) {
		while (c->len > 0) {
			char tmp[256];
			void *p = c->elem <= sizeof tmp ? (void *)tmp : malloc(c->elem);
			aj_chan_take(c, p);
			c->drop_elem(p);
			if (p != (void *)tmp) free(p);
		}
	}
	pthread_mutex_destroy(&c->mu);
	pthread_cond_destroy(&c->can_send);
	pthread_cond_destroy(&c->can_recv);
	free(c->buf);
	free(c);
}

/* ------------------------------------------------------------------ */
/* Tasks                                                               */

struct aj_task_start {
	void (*fn)(void *);
	void *ctx;
};

static void *aj_task_main(void *p) {
	struct aj_task_start s = *(struct aj_task_start *)p;
	free(p);
	s.fn(s.ctx);
	return NULL;
}

void aj_spawn(void (*fn)(void *), void *ctx) {
	struct aj_task_start *s = malloc(sizeof *s);
	if (s == NULL) aj_panic_cstr("out of memory");
	s->fn = fn;
	s->ctx = ctx;
	pthread_attr_t attr;
	pthread_attr_init(&attr);
	pthread_attr_setdetachstate(&attr, PTHREAD_CREATE_DETACHED);
	pthread_attr_setstacksize(&attr, 256 * 1024);
	pthread_t t;
	if (pthread_create(&t, &attr, aj_task_main, s) != 0) aj_panic_cstr("cannot spawn task");
	pthread_attr_destroy(&attr);
}

void aj_yield(void) { sched_yield(); }

/* ------------------------------------------------------------------ */
/* os                                                                  */

int aj_rt_open(aj_string path, int *fd_out) {
	char *cpath = malloc(path.len + 1);
	memcpy(cpath, aj_str_data(path), path.len);
	cpath[path.len] = 0;
	int fd = open(cpath, O_RDONLY);
	free(cpath);
	if (fd < 0) return errno;
	*fd_out = fd;
	return 0;
}

int aj_rt_read_all(int fd, aj_string *out) {
	struct stat st;
	aj_size cap = 0;
	if (fstat(fd, &st) == 0 && st.st_size > 0) cap = (aj_size)st.st_size;
	if (cap == 0) cap = 4096;
	aj_strbuf *b = malloc(sizeof(aj_strbuf) + cap + 1);
	if (b == NULL) aj_panic_cstr("out of memory");
	aj_size len = 0;
	for (;;) {
		if (len == cap) {
			/* The buffer is full: probe for end of file before growing, so a
			 * file read in one go never costs a second buffer. */
			char probe;
			ssize_t n = read(fd, &probe, 1);
			if (n < 0) {
				int e = errno;
				free(b);
				return e;
			}
			if (n == 0) break;
			cap *= 2;
			b = realloc(b, sizeof(aj_strbuf) + cap + 1);
			if (b == NULL) aj_panic_cstr("out of memory");
			b->data[len++] = probe;
		}
		ssize_t n = read(fd, b->data + len, cap - len);
		if (n < 0) {
			int e = errno;
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (aj_size)n;
	}
	aj_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (aj_string){b, 0, len};
	return 0;
}

void aj_rt_close(int fd) { close(fd); }

/* ------------------------------------------------------------------ */
/* strings                                                             */
