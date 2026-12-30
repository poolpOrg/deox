/* The host of a WebAssembly build (-target wasi/wasm32): what the
 * freestanding runtime asks of its host (deox_free.h), over wasi-libc,
 * and the program's main. It is compiled against wasi-libc, while the
 * program and the runtime are compiled freestanding as for none/ARCH;
 * the three are linked into one module that a WASI runtime such as
 * wasmtime runs. */
#include <dirent.h>
#include <errno.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/stat.h>
#include <time.h>
#include <unistd.h>
#include <wasi/api.h>

/* The runtime's types and the declarations of the system's builtins
 * (deox_sys.h). Below this, malloc and free are the core's, as they are
 * in all of the runtime: strings this file makes are freed by the core.
 * Only the hooks call wasi-libc's, as (malloc)(n). */
#include "deox.h"


/* A program defines dx_start, a test binary dx_test_main. */
__attribute__((weak)) void dx_start(void);
__attribute__((weak)) int dx_test_main(int argc, char **argv);

/* What wasm-ld places at the bottom of the stack, which grows down to
 * it: linear memory has no guard page, so the prologue's check is what
 * stops an overflow from writing over the data below. */
extern char __stack_low, __stack_high;

/* A call from JavaScript into the program (docs/js.md), an export's or
 * a js.Func's: on the module's own stack when the page called while the
 * program waits, whose limit is then that stack's rather than the last
 * task's, or on a task's when JavaScript the task called calls back.
 * Nothing parks under it. */
uintptr_t dx_js_enter(void) {
	uintptr_t old = dx_stack_limit;
	char here;
	if ((uintptr_t)&here < (uintptr_t)&__stack_high) dx_stack_limit = (uintptr_t)&__stack_low;
	dx_js_depth++;
	return old;
}

void dx_js_leave(uintptr_t old) {
	dx_js_depth--;
	dx_stack_limit = old;
}

void *dx_host_alloc(size_t n, size_t align) {
	(void)align; /* malloc's alignment, 16, is all the runtime asks */
	return (malloc)(n);
}

void dx_host_free(void *p, size_t n) {
	(void)n;
	(free)(p);
}

void *dx_host_realloc(void *p, size_t old, size_t n, size_t align) {
	(void)old;
	(void)align;
	return (realloc)(p, n);
}

void dx_host_write(int fd, const char *p, size_t n) {
	while (n > 0) {
		ssize_t w = write(fd, p, n);
		if (w <= 0) return;
		p += w;
		n -= (size_t)w;
	}
}

/* The C library's stdout and its flush, weak: deox's own output does
 * not go through stdio (dx_host_write), so a page whose C writes nothing
 * to stdout links none of it (docs/web-page-size.md), where a call of
 * fflush would bring the streams in. Where the program's own C does use
 * stdout, they are the C library's, and a panic flushes what it wrote
 * before saying why. */
extern FILE *const stdout __attribute__((weak));
extern int fflush(FILE *) __attribute__((weak));

/* A panic says what a hosted one says, when a hosted one says it:
 * dx_panic calls this before any cleanup runs (SPEC §7.6, #2254). The
 * message it said last is kept by its address, which no cleanup reads. */
static const char *dx_wasi_said;

void dx_host_panic_say(const char *msg, size_t len) {
	if (fflush != NULL && &stdout != NULL) fflush(stdout);
	dx_host_write(2, "panic: ", 7);
	dx_host_write(2, msg, len);
	dx_host_write(2, "\n", 1);
	dx_wasi_said = msg;
}

/* The end of a panic, after its cleanups: the program ends as a hosted
 * one's abort ends it, with a trap the WASI runtime reports. The
 * message was said, unless it is not the one said last: the scheduler's
 * report that a cleanup waited (deox_tasks.c), which comes here alone. */
__attribute__((noreturn)) void dx_host_panic(const char *msg, size_t len) {
	if (msg != dx_wasi_said) dx_host_panic_say(msg, len);
	abort();
}

static uint64_t dx_wasi_splitmix(uint64_t *state) {
	uint64_t z = (*state += 0x9e3779b97f4a7c15ULL);
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9ULL;
	z = (z ^ (z >> 27)) * 0x94d049bb133111ebULL;
	return z ^ (z >> 31);
}

/* strtoull(s, NULL, 0), for the seeds a native build reads with it: space
 * skipped, a sign (a minus wraps), 0x for hexadecimal, a leading 0 for
 * octal, up to the first character that is not a digit, the largest
 * value past it. By hand: strtoull links the C library's scanner,
 * 3.7 KB of code in every page (docs/web-page-size.md). */
static uint64_t dx_wasi_seed_of(const char *s) {
	while (*s == ' ' || (*s >= '\t' && *s <= '\r')) s++;
	bool neg = *s == '-';
	if (*s == '+' || *s == '-') s++;
	unsigned base = 10;
	if (s[0] == '0' && (s[1] == 'x' || s[1] == 'X') &&
	    ((s[2] >= '0' && s[2] <= '9') || ((s[2] | 32) >= 'a' && (s[2] | 32) <= 'f'))) {
		base = 16;
		s += 2;
	} else if (s[0] == '0') {
		base = 8;
	}
	uint64_t v = 0;
	bool over = false;
	for (;; s++) {
		unsigned d;
		if (*s >= '0' && *s <= '9') d = (unsigned)(*s - '0');
		else if ((*s | 32) >= 'a' && (*s | 32) <= 'z') d = (unsigned)((*s | 32) - 'a' + 10);
		else break;
		if (d >= base) break;
		if (v > (UINT64_MAX - d) / base) over = true;
		v = v * base + d;
	}
	if (over) return UINT64_MAX;
	return neg ? -v : v;
}

#ifdef DX_SIM
/* The simulator under WebAssembly (docs/simulation.md, step 8): the
 * scheduler of deox_tasks.c with the next task and select's first case
 * drawn from DEOX_SCHED, a virtual clock that moves to the first
 * sleeper when nothing can run, the hash keys and every random byte
 * from the seed, and the yield points. The streams are split from the
 * seed in the order of a native simulated build's. */
static struct {
	uint64_t seed, sched, choice, entropy, yields;
	double yield;
	int64_t now;
} dx_wsim;

static void dx_wsim_seed(void) {
	const char *seed = getenv("DEOX_SCHED");
	dx_wsim.seed = seed != NULL ? dx_wasi_seed_of(seed) : 0;
	uint64_t state = dx_wsim.seed;
	dx_wsim.sched = dx_wasi_splitmix(&state);
	dx_wsim.choice = dx_wasi_splitmix(&state);
	uint64_t hash = dx_wasi_splitmix(&state);
	dx_wsim.entropy = dx_wasi_splitmix(&state);
	(void)dx_wasi_splitmix(&state); /* the network's, which WASI has none of */
	(void)dx_wasi_splitmix(&state); /* the faults', which are not injected here */
	dx_wsim.yields = dx_wasi_splitmix(&state);
	static const double yrates[4] = { 0, 0.02, 0.1, 0.3 };
	dx_wsim.yield = yrates[dx_wasi_splitmix(&dx_wsim.yields) % 4];
	uint64_t *keys[6] = { &dx_hash_k0, &dx_hash_k1, &dx_hash_a0, &dx_hash_a1, &dx_hash_b0, &dx_hash_b1 };
	for (int i = 0; i < 6; i++) *keys[i] = dx_wasi_splitmix(&hash);
	dx_wsim.now = 1735689600LL * 1000000000LL; /* 2025-01-01T00:00:00Z */
}
#if defined(DX_WASM_NO_TASKS)
/* With no tasks there is nobody to yield to. */
void dx_sim_yield_point(void) {}
#endif
#endif

/* ------------------------------------------------------------------ */
/* The system as std/os, std/time and std/rand see it, over wasi-libc.
 * What WASI has is the hosted runtime's own code (deox.c), copied by
 * name; what it does without the poller and the scheduler, reading,
 * writing and sleeping, blocks the one thread there is; what WASI does
 * not have (modes, owners, locks, signals, other processes) says so with
 * ENOTSUP or ENOSYS, as an error the program sees. */

int dx_argc;
char **dx_argv;

/* A call that may block lets the other tasks run first, as a hosted
 * build's hands its processor to them for the call: on one thread that
 * is the only way a task that loops on reads lets another write. A
 * program with no tasks has nothing to let run. */
#if !defined(DX_WASM_NO_TASKS)
void dx_yield(void);
static inline uint32_t dx_block_begin(void) {
	dx_yield();
	return 0;
}
#else
static inline uint32_t dx_block_begin(void) { return 0; }
#endif
static void dx_block_end(uint32_t call) { (void)call; }

/* s as a C string to free, or NULL when s holds a NUL byte, which the
 * C string would end at: "keep\0.txt" must not name "keep". Every
 * caller answers EINVAL to NULL, as the hosted runtime does. */
static char *dx_cstr(dx_string s) {
	if (s.len > 0 && memchr(dx_str_data(s), 0, s.len) != NULL) return NULL;
	char *c = malloc(s.len + 1);
	if (c == NULL) dx_panic_cstr("out of memory");
	memcpy(c, dx_str_data(s), s.len);
	c[s.len] = 0;
	return c;
}

static int dx_name_cmp(const void *a, const void *b) {
	const dx_string *x = a, *y = b;
	dx_size n = x->len < y->len ? x->len : y->len;
	int r = memcmp(dx_str_data(*x), dx_str_data(*y), n);
	if (r != 0) return r;
	return x->len < y->len ? -1 : x->len > y->len;
}

static dx_int dx_ts_ns(time_t sec, long nsec) {
	return (dx_int)sec * 1000000000LL + (dx_int)nsec;
}

static uint8_t dx_mode_kind(mode_t m) {
	if (S_ISREG(m)) return 0;
	if (S_ISDIR(m)) return 1;
	if (S_ISLNK(m)) return 2;
	if (S_ISFIFO(m)) return 3;
	if (S_ISSOCK(m)) return 4;
	if (S_ISCHR(m)) return 5;
	if (S_ISBLK(m)) return 6;
	return 7;
}

typedef struct dx_dirent {
	dx_string name;
	uint8_t kind;
} dx_dirent;

static int dx_dirent_cmp(const void *a, const void *b) {
	return dx_name_cmp(&((const dx_dirent *)a)->name, &((const dx_dirent *)b)->name);
}

int dx_rt_open(dx_string path, int *fd_out) {
	char *cpath = dx_cstr(path);
	if (cpath == NULL) return EINVAL;
	int fd = open(cpath, O_RDONLY | O_CLOEXEC);
	int e = errno;
	free(cpath);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_create(dx_string path, int *fd_out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, O_WRONLY | O_CREAT | O_TRUNC | O_CLOEXEC, 0644);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_append(dx_string path, int *fd_out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, O_WRONLY | O_CREAT | O_APPEND | O_CLOEXEC, 0644);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_open_with(dx_string path, bool rd, bool wr, bool append, bool create, bool create_new, bool trunc, dx_int mode, int *fd_out) {
	if (append) wr = true;
	/* Nothing to do with the file, or a change asked of one opened
	 * only for reading: refused here, where the system would either
	 * refuse or quietly truncate. */
	if ((!rd && !wr) || ((create || create_new || trunc) && !wr)) return EINVAL;
	int flags = O_CLOEXEC | (rd && wr ? O_RDWR : wr ? O_WRONLY : O_RDONLY);
	if (append) flags |= O_APPEND;
	if (create_new) flags |= O_CREAT | O_EXCL;
	else if (create) flags |= O_CREAT;
	if (trunc) flags |= O_TRUNC;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, flags, (mode_t)(mode & 07777));
	int e = errno;
	free(c);
	if (fd < 0) return e;
	*fd_out = fd;
	return 0;
}

int dx_rt_remove(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int rc = unlink(c);
	int e = errno;
	free(c);
	return rc == 0 ? 0 : e;
}

int dx_rt_rename(dx_string from, dx_string to) {
	char *a = dx_cstr(from), *b = dx_cstr(to);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = rename(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int dx_rt_mkdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = mkdir(c, 0777);
	int e = r != 0 ? errno : 0;
	if (e == EEXIST) {
		struct stat st;
		if (stat(c, &st) == 0 && S_ISDIR(st.st_mode)) e = 0;
	}
	free(c);
	return e;
}

int dx_rt_rmdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = rmdir(c);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_chdir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = chdir(c);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

dx_string dx_rt_cwd(void) {
	char buf[4096];
	if (getcwd(buf, sizeof buf) == NULL) return dx_str_from("", 0);
	return dx_str_from(buf, strlen(buf));
}

int dx_rt_read_link(dx_string path, dx_string *out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	size_t cap = 256;
	for (;;) {
		char *buf = malloc(cap);
		if (buf == NULL) {
			free(c);
			return ENOMEM;
		}
		ssize_t n = readlink(c, buf, cap);
		if (n < 0) {
			int e = errno;
			free(buf);
			free(c);
			return e;
		}
		if ((size_t)n < cap) {
			*out = dx_str_from(buf, (dx_size)n);
			free(buf);
			free(c);
			return 0;
		}
		free(buf);
		if (cap >= (1u << 20)) {
			free(c);
			return ENAMETOOLONG;
		}
		cap *= 2;
	}
}

int dx_rt_symlink(dx_string target, dx_string link) {
	char *a = dx_cstr(target), *b = dx_cstr(link);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = symlink(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int dx_rt_link(dx_string from, dx_string to) {
	char *a = dx_cstr(from), *b = dx_cstr(to);
	if (a == NULL || b == NULL) {
		free(a);
		free(b);
		return EINVAL;
	}
	int r = link(a, b);
	int e = errno;
	free(a);
	free(b);
	return r != 0 ? e : 0;
}

int dx_rt_set_modified(dx_string path, dx_int ns) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	/* Floor division, so that a time before the epoch keeps a
	 * nanosecond part in range. */
	dx_int sec = ns / 1000000000LL, nsec = ns % 1000000000LL;
	if (nsec < 0) {
		sec--;
		nsec += 1000000000LL;
	}
	int rc, e;
#if defined(UTIME_OMIT) && defined(AT_SYMLINK_NOFOLLOW)
	struct timespec ts[2];
	ts[0].tv_sec = 0;
	ts[0].tv_nsec = UTIME_OMIT;
	ts[1].tv_sec = (time_t)sec;
	ts[1].tv_nsec = (long)nsec;
	rc = utimensat(AT_FDCWD, c, ts, AT_SYMLINK_NOFOLLOW);
	e = errno;
#else
	/* No utimensat: the access time has to be read back to be kept, and
	 * the times have microseconds. */
	struct stat st;
	struct timeval tv[2];
	rc = lstat(c, &st);
	e = errno;
	if (rc == 0) {
		tv[0].tv_sec = st.st_atime;
		tv[0].tv_usec = 0;
		tv[1].tv_sec = (time_t)sec;
		tv[1].tv_usec = (suseconds_t)(nsec / 1000);
		rc = lutimes(c, tv);
		e = errno;
	}
#endif
	free(c);
	return rc == 0 ? 0 : e;
}

int dx_rt_truncate(dx_string path, dx_size size) {
	if (size > (dx_size)INT64_MAX) return EFBIG;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = truncate(c, (off_t)size);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

int dx_rt_ftruncate(int fd, dx_u64 len) {
	if (len > (dx_u64)INT64_MAX) return EFBIG;
	for (;;) {
		if (ftruncate(fd, (off_t)len) == 0) return 0;
		if (errno != EINTR) return errno;
	}
}

int dx_rt_seek(int fd, dx_offset offset, int whence, dx_u64 *pos) {
	off_t r = lseek(fd, (off_t)offset, whence == 0 ? SEEK_SET : whence == 1 ? SEEK_CUR : SEEK_END);
	if (r < 0) return errno;
	*pos = (dx_u64)r;
	return 0;
}

int dx_rt_pread(int fd, dx_size max, dx_u64 offset, dx_string *out) {
	if (offset > (dx_u64)INT64_MAX) return EINVAL;
	struct stat st;
	if (max != 0 && fstat(fd, &st) == 0 && S_ISREG(st.st_mode)) {
		dx_u64 size = (dx_u64)st.st_size;
		if (offset >= size) max = 0;
		else if (max > size - offset) max = (dx_size)(size - offset);
	}
	if (max == 0) {
		*out = dx_str_from("", 0);
		return 0;
	}
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + max + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_size len = 0;
	while (len < max) {
		uint32_t call = dx_block_begin();
		ssize_t n = pread(fd, b->data + len, max - len, (off_t)(offset + len));
		int e = n < 0 ? errno : 0;
		dx_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (dx_size)n;
	}
	if (len < max) {
		dx_strbuf *t = realloc(b, sizeof(dx_strbuf) + len + 1);
		if (t != NULL) b = t;
	}
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (dx_string){b, 0, len};
	return 0;
}

int dx_rt_pwrite(int fd, dx_string data, dx_u64 offset) {
	if (offset > (dx_u64)INT64_MAX || data.len > (dx_u64)INT64_MAX - offset) return EFBIG;
	const char *p = dx_str_data(data);
	dx_size done = 0;
	while (done < data.len) {
		uint32_t call = dx_block_begin();
		ssize_t n = pwrite(fd, p + done, data.len - done, (off_t)(offset + done));
		int e = n < 0 ? errno : 0;
		dx_block_end(call);
		if (n < 0) {
			if (e == EINTR) continue;
			return e;
		}
		done += (dx_size)n;
	}
	return 0;
}

bool dx_rt_getenv(dx_string name, dx_string *out) {
	/* A name with a NUL is no variable's: "PATH\0X" is not PATH. */
	char *c = dx_cstr(name);
	if (c == NULL) return false;
	const char *v = getenv(c);
	free(c);
	if (v == NULL) return false;
	*out = dx_str_from(v, strlen(v));
	return true;
}

int dx_rt_list_dir(dx_string path, dx_list_raw *out) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	dx_string *items = NULL;
	dx_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (dx_size i = 0; i < len; i++) dx_str_drop(items[i]);
				free(items);
				closedir(d);
				return err;
			}
			break;
		}
		if (e->d_name[0] == '.' && (e->d_name[1] == 0 || (e->d_name[1] == '.' && e->d_name[2] == 0))) continue;
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = dx_xrealloc(items, cap * sizeof(dx_string));
		}
		items[len++] = dx_str_from(e->d_name, strlen(e->d_name));
	}
	closedir(d);
	if (len > 1) qsort(items, len, sizeof(dx_string), dx_name_cmp);
	/* A list's buffer is counted (dx_list_alloc). */
	out->items = NULL;
	if (len > 0) {
		out->items = dx_list_alloc(len, sizeof(dx_string), false);
		memcpy(out->items, items, len * sizeof(dx_string));
	}
	free(items);
	out->len = len;
	out->cap = len;
	(void)cap;
	return 0;
}

int dx_rt_stat_full(dx_string path, int fd, bool follow, dx_stat_info *out) {
	struct stat st;
	int r, e;
	if (fd >= 0) {
		r = fstat(fd, &st);
		e = errno;
	} else {
		char *c = dx_cstr(path);
		if (c == NULL) return EINVAL;
		r = follow ? stat(c, &st) : lstat(c, &st);
		e = errno;
		free(c);
	}
	if (r != 0) return e;
	out->size = (dx_size)st.st_size;
	out->is_dir = S_ISDIR(st.st_mode);
	out->is_file = S_ISREG(st.st_mode);
	out->is_link = S_ISLNK(st.st_mode);
#if defined(__APPLE__)
	out->modified = dx_ts_ns(st.st_mtimespec.tv_sec, st.st_mtimespec.tv_nsec);
	out->accessed = dx_ts_ns(st.st_atimespec.tv_sec, st.st_atimespec.tv_nsec);
	out->changed = dx_ts_ns(st.st_ctimespec.tv_sec, st.st_ctimespec.tv_nsec);
#else
	out->modified = dx_ts_ns(st.st_mtim.tv_sec, st.st_mtim.tv_nsec);
	out->accessed = dx_ts_ns(st.st_atim.tv_sec, st.st_atim.tv_nsec);
	out->changed = dx_ts_ns(st.st_ctim.tv_sec, st.st_ctim.tv_nsec);
#endif
	out->mode = (dx_int)(st.st_mode & 07777);
	out->uid = (dx_int)st.st_uid;
	out->gid = (dx_int)st.st_gid;
	out->nlink = (dx_int)st.st_nlink;
	out->block_size = (dx_int)st.st_blksize;
	out->inode = (dx_u64)st.st_ino;
	out->device = (dx_u64)st.st_dev;
	out->allocated = (dx_size)st.st_blocks * 512;
	return 0;
}

bool dx_rt_errno_temporary(int e) {
	return e == EMFILE || e == ENFILE || e == ENOBUFS || e == ENOMEM || e == EAGAIN || e == EWOULDBLOCK || e == EINTR;
}

int64_t dx_now_ns(void) {
#ifdef DX_SIM
	return dx_wsim.now;
#endif
	struct timespec ts;
	clock_gettime(CLOCK_MONOTONIC, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

int64_t dx_unix_ns(void) {
#ifdef DX_SIM
	return dx_wsim.now;
#endif
	struct timespec ts;
	clock_gettime(CLOCK_REALTIME, &ts);
	return (int64_t)ts.tv_sec * 1000000000LL + ts.tv_nsec;
}

int dx_rt_fsync(int fd, bool data_only) {
	for (;;) {
		uint32_t call = dx_block_begin();
#if defined(__linux__) || defined(__FreeBSD__) || defined(__NetBSD__) || defined(__OpenBSD__)
		int r = data_only ? fdatasync(fd) : fsync(fd);
#else
		int r = fsync(fd);
#endif
		int e = r == 0 ? 0 : errno;
		dx_block_end(call);
		if (r == 0) return 0;
		if (e != EINTR) return e;
	}
}

int dx_rt_read_dir(dx_string path, dx_list_raw *names, dx_list_raw *kinds) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	DIR *d = opendir(c);
	int oe = errno;
	free(c);
	if (d == NULL) return oe;
	dx_dirent *items = NULL;
	dx_size len = 0, cap = 0;
	for (;;) {
		errno = 0;
		struct dirent *e = readdir(d);
		if (e == NULL) {
			if (errno != 0) {
				int err = errno;
				for (dx_size i = 0; i < len; i++) dx_str_drop(items[i].name);
				free(items);
				closedir(d);
				return err;
			}
			break;
		}
		if (e->d_name[0] == '.' && (e->d_name[1] == 0 || (e->d_name[1] == '.' && e->d_name[2] == 0))) continue;
		uint8_t kind = 7;
#if defined(DT_UNKNOWN)
		switch (e->d_type) {
		case DT_REG: kind = 0; break;
		case DT_DIR: kind = 1; break;
		case DT_LNK: kind = 2; break;
		case DT_FIFO: kind = 3; break;
		case DT_SOCK: kind = 4; break;
		case DT_CHR: kind = 5; break;
		case DT_BLK: kind = 6; break;
		default: break;
		}
#endif
		if (kind == 7) {
			struct stat st;
			if (fstatat(dirfd(d), e->d_name, &st, AT_SYMLINK_NOFOLLOW) == 0) kind = dx_mode_kind(st.st_mode);
		}
		if (len == cap) {
			cap = cap ? cap * 2 : 16;
			items = realloc(items, cap * sizeof(dx_dirent));
			if (items == NULL) dx_panic_cstr("out of memory");
		}
		items[len].name = dx_str_from(e->d_name, strlen(e->d_name));
		items[len].kind = kind;
		len++;
	}
	closedir(d);
	if (len == 0) {
		free(items);
		*names = (dx_list_raw){NULL, 0, 0};
		*kinds = (dx_list_raw){NULL, 0, 0};
		return 0;
	}
	if (len > 1) qsort(items, len, sizeof(dx_dirent), dx_dirent_cmp);
	dx_string *ns = dx_list_alloc(len, sizeof(dx_string), false);
	uint8_t *ks = dx_list_alloc(len, 1, false);
	for (dx_size i = 0; i < len; i++) {
		ns[i] = items[i].name;
		ks[i] = items[i].kind;
	}
	free(items);
	*names = (dx_list_raw){ns, len, len};
	*kinds = (dx_list_raw){ks, len, len};
	return 0;
}

int dx_rt_read(int fd, dx_size max, dx_string *out, dx_chan *stop) {
	(void)stop;
	dx_block_begin();
	if (max == 0) {
		*out = dx_str_from("", 0);
		return 0;
	}
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + max + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	for (;;) {
		ssize_t n = read(fd, b->data, max);
		if (n >= 0) {
			dx_hdr_init(&b->hdr);
			b->len = (dx_size)n;
			b->data[n] = 0;
			*out = (dx_string){b, 0, (dx_size)n};
			return 0;
		}
		if (errno == EINTR) continue;
		int e = errno;
		free(b);
		return e;
	}
}

int dx_rt_read_all(int fd, dx_string *out, dx_chan *stop) {
	(void)stop;
	dx_block_begin();
	struct stat st;
	dx_size cap = 0;
	if (fstat(fd, &st) == 0 && st.st_size > 0) cap = (dx_size)st.st_size;
	if (cap == 0) cap = 4096;
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + cap + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_size len = 0;
	for (;;) {
		if (len == cap) {
			cap *= 2;
			b = realloc(b, sizeof(dx_strbuf) + cap + 1);
			if (b == NULL) dx_panic_cstr("out of memory");
		}
		ssize_t n = read(fd, b->data + len, (size_t)(cap - len));
		if (n < 0) {
			if (errno == EINTR) continue;
			int e = errno;
			free(b);
			return e;
		}
		if (n == 0) break;
		len += (dx_size)n;
	}
	dx_hdr_init(&b->hdr);
	b->len = len;
	b->data[len] = 0;
	*out = (dx_string){b, 0, len};
	return 0;
}

static int dx_wasi_write_all(int fd, const char *p, dx_size left) {
	dx_block_begin();
	while (left > 0) {
		ssize_t n = write(fd, p, (size_t)left);
		if (n < 0) {
			if (errno == EINTR) continue;
			return errno;
		}
		p += n;
		left -= (dx_size)n;
	}
	return 0;
}

int dx_rt_write(int fd, dx_string data, dx_chan *stop) {
	(void)stop;
	return dx_wasi_write_all(fd, dx_str_data(data), data.len);
}

int dx_rt_write_all(int fd, dx_string data) { return dx_wasi_write_all(fd, dx_str_data(data), data.len); }

/* WASI has no dup: a File of a standard stream is the stream itself,
 * and closing it leaves the stream open, as closing a hosted File's
 * duplicate does. */
int dx_rt_std_fd(int which) { return which; }

void dx_rt_close(int fd) {
	if (fd > 2) close(fd);
}

int dx_rt_sync_dir(dx_string path) {
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int fd = open(c, O_RDONLY | O_DIRECTORY);
	int e = errno;
	free(c);
	if (fd < 0) return e;
	int r = fsync(fd);
	e = errno;
	close(fd);
	/* A directory WASI opens but will not sync (EBADF from wasmtime) has
	 * nothing to sync that the runtime would do: as a system that cannot
	 * sync a directory says EINVAL. */
	return r == 0 ? 0 : (e == EINVAL || e == ENOTSUP || e == EBADF ? 0 : e);
}

/* WASI has no permissions: a mode is kept by nothing (os.mode_kept
 * says 0 there), so setting one succeeds on a path that is there and
 * changes nothing, as setting a bit a system does not keep does. */
int dx_rt_chmod(dx_string path, dx_int mode) {
	(void)mode;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	struct stat st;
	int r = stat(c, &st);
	int e = errno;
	free(c);
	return r == 0 ? 0 : e;
}

int dx_rt_mkdir_new(dx_string path, dx_int mode) {
	(void)mode;
	char *c = dx_cstr(path);
	if (c == NULL) return EINVAL;
	int r = mkdir(c, 0777);
	int e = errno;
	free(c);
	return r != 0 ? e : 0;
}

/* What WASI does not have. */
int dx_rt_mkfifo(dx_string path, dx_int mode) {
	(void)path;
	(void)mode;
	return ENOTSUP;
}


int dx_rt_chown(dx_string path, dx_int uid, dx_int gid, bool follow) {
	(void)path;
	(void)uid;
	(void)gid;
	(void)follow;
	return ENOTSUP;
}

int dx_rt_flock(int fd, int op, bool *got) {
	(void)fd;
	(void)op;
	*got = false;
	return ENOTSUP;
}

int dx_rt_kill(int pid, int signo) {
	(void)pid;
	(void)signo;
	return ENOSYS;
}



void dx_rt_signal_notify(int signo, dx_chan *c, uint32_t tag) {
	(void)signo;
	(void)c;
	(void)tag;
}

/* The system's text for an error code, and the clock. */
const char *dx_rt_strerror(int code) { return strerror(code); }



/* Randomness: WASI's random_get, through getentropy, 256 bytes a call. */
static void dx_wasi_random(unsigned char *p, dx_size n) {
#ifdef DX_SIM
	while (n > 0) {
		uint64_t w = dx_wasi_splitmix(&dx_wsim.entropy);
		size_t k = n < 8 ? (size_t)n : 8;
		memcpy(p, &w, k);
		p += k;
		n -= k;
	}
	return;
#endif
	while (n > 0) {
		size_t k = n < 256 ? (size_t)n : 256;
		if (getentropy(p, k) != 0) dx_panic_cstr("the WASI runtime gives no randomness");
		p += k;
		n -= k;
	}
}

/* Valgrind does not run WebAssembly: std/internal/ct's marks are none. */
void dx_rt_ct_poison(const void *p, dx_size n) { (void)p; (void)n; }
void dx_rt_ct_unpoison(const void *p, dx_size n) { (void)p; (void)n; }

dx_u64 dx_rt_entropy(void) {
	dx_u64 v = 0;
	dx_wasi_random((unsigned char *)&v, sizeof v);
	return v;
}

dx_string dx_rt_random_bytes(dx_size n) {
	dx_strbuf *b = malloc(sizeof(dx_strbuf) + n + 1);
	if (b == NULL) dx_panic_cstr("out of memory");
	dx_hdr_init(&b->hdr);
	b->len = n;
	b->data[n] = 0;
	dx_wasi_random((unsigned char *)b->data, n);
	return (dx_string){b, 0, n};
}

__attribute__((noreturn)) void dx_exit(int code) { exit(code); }

#if !defined(DX_WASM_NO_TASKS)
/* Tasks, channels and the scheduler. A program that has none is linked
 * with this file compiled without them (DX_WASM_NO_TASKS), and runs
 * without Asyncify (internal/wasmbuild). */
#include "deox_tasks.c"
#else
void dx_sleep_ns(int64_t ns) {
	if (ns <= 0) return;
	struct timespec ts = { (time_t)(ns / 1000000000), (long)(ns % 1000000000) };
	while (nanosleep(&ts, &ts) != 0 && errno == EINTR) {}
}
#endif

static int dx_wasm_argc;
static char **dx_wasm_argv;
static int dx_wasm_status;

static void dx_wasm_main_task(void *arg) {
	(void)arg;
	if (dx_test_main != NULL) dx_wasm_status = dx_test_main(dx_wasm_argc, dx_wasm_argv);
	else dx_start();
}

#if !defined(DX_WASM_NO_TASKS)
/* What a task waits on from the page: std/js's promises, std/web's
 * fetch among them (docs/js.md). The host numbers each; the task parks
 * on that number, and the others run meanwhile. When it settles the
 * page calls dx_web_settle, which readies the task. A wait is the
 * page's, so a program that waits on one is linked with the scheduler,
 * to be entered through dx_web_start, which is the page's way in:
 * entered through _start instead, it is refused. */

/* A task parked on the page, on its own stack while it waits. */
typedef struct dx_web_wait {
	int32_t id, len;
	dx_task *task;
	struct dx_web_wait *next;
} dx_web_wait;

static dx_web_wait *dx_web_waits;

/* Parks the task until the page settles id, and returns what
 * dx_web_settle was given. */
static int32_t dx_web_park(int32_t id) {
	/* Refused before the waiter is on the list or counted (#2113). */
	dx_wasm_refuse_js_park();
	dx_web_wait w = { id, 0, dx_wasm_cur, dx_web_waits };
	dx_web_waits = &w;
	dx_wasm_on_page++;
	dx_wasm_park();
	/* Settled: dx_web_settle took w off the list. */
	return w.len;
}

/* std/js's wait (docs/js.md): one that has settled already is not
 * waited for, since its settling went by when no task waited on it. */
__attribute__((import_module("deox_js"), import_name("settled")))
int32_t dx_js_settled(int32_t id);

int dx_rt_js_wait(int32_t id) {
	if (!dx_wasm_in_page) return ENOTSUP;
	if (!dx_js_settled(id)) (void)dx_web_park(id);
	return 0;
}

/* The page's word that what id numbers has settled: its task is
 * ready, and runs when the page next resumes the scheduler. A number
 * no task waits on is let go. */
void dx_web_settle(int32_t id, int32_t len) __attribute__((export_name("dx_web_settle")));
void dx_web_settle(int32_t id, int32_t len) {
	for (dx_web_wait **p = &dx_web_waits; *p; p = &(*p)->next) {
		dx_web_wait *w = *p;
		if (w->id != id) continue;
		*p = w->next;
		w->len = len;
		dx_wasm_on_page--;
		dx_ready(w->task);
		return;
	}
}
#endif

/* What main does before the program: the arguments, the stack's limit
 * and the tables' hash keys. Nonzero when the program cannot start. */
static int dx_wasi_init(int argc, char **argv) {
	dx_argc = argc;
	dx_argv = argv;
	dx_stack_limit = (uintptr_t)&__stack_low;
	/* The tables' hash keys, as a hosted build has them: from the
	 * system's entropy, or fixed by DEOX_HASH_SEED. */
#ifdef DX_SIM
	dx_wsim_seed();
	dx_wasm_argc = argc;
	dx_wasm_argv = argv;
	return 0;
#endif
	uint64_t *keys[6] = { &dx_hash_k0, &dx_hash_k1, &dx_hash_a0, &dx_hash_a1, &dx_hash_b0, &dx_hash_b1 };
	const char *env = getenv("DEOX_HASH_SEED");
	if (env != NULL && *env != '\0') {
		uint64_t state = dx_wasi_seed_of(env);
		for (int i = 0; i < 6; i++) *keys[i] = dx_wasi_splitmix(&state);
	} else {
		uint64_t words[6];
		if (getentropy(words, sizeof words) != 0) {
			/* Written by hand, not with fprintf, which a compiler
			 * makes fwrite: that links the C library's stdio streams
			 * into every page, about 5 KB gzipped
			 * (docs/web-page-size.md). */
			dx_host_write(2, "the WASI runtime gives no entropy for the hash keys\n", 52);
			return 2;
		}
		for (int i = 0; i < 6; i++) *keys[i] = words[i];
	}
	dx_wasm_argc = argc;
	dx_wasm_argv = argv;
	return 0;
}

int main(int argc, char **argv) {
	int r = dx_wasi_init(argc, argv);
	if (r != 0) return r;
	/* The program, or its tests, is the first task: when it ends, the
	 * program ends, whatever the others are doing, as a hosted one does. */
#if defined(DX_WASM_JSPI)
	/* A -jspi build's tasks are the page's to run (dx_jspi_pick). */
	static const char only_a_page[] = "this module was built with deox web -jspi, and runs only in a page, which starts it through dx_web_start\n";
	dx_host_write(2, only_a_page, sizeof only_a_page - 1);
	return 2;
#elif !defined(DX_WASM_NO_TASKS)
	dx_wasm_run_main(dx_wasm_main_task, NULL);
#else
	dx_wasm_main_task(NULL);
#endif
	return dx_wasm_status;
}

#if !defined(DX_WASM_NO_TASKS)
/* A page's way in (docs/web-event-loop.md), in place of _start: the
 * page's event loop is the scheduler's idle. dx_web_start runs the
 * program until no task is ready, and returns the nanoseconds until the
 * first sleeper's deadline, or -1 when none sleeps and tasks wait on the
 * page alone (a fetch); the page calls dx_web_resume when the time has
 * passed or a fetch has settled, which runs it again until the next.
 * When the main task ends the program exits, as from main, through
 * proc_exit. Between two calls the module is off the stack and the page
 * goes on. */
#ifdef DX_WASM_JSPI
/* The page's word that the main task has ended (dx_jspi_run): the
 * program exits, as from main. */
void dx_jspi_exit(void) __attribute__((export_name("dx_jspi_exit")));
void dx_jspi_exit(void) { exit(dx_wasm_status); }
#else
int64_t dx_web_resume(void) __attribute__((export_name("dx_web_resume")));
int64_t dx_web_resume(void) {
	int64_t d = dx_wasm_schedule();
	if (d == DX_WASM_ENDED) exit(dx_wasm_status);
	return d == DX_WASM_PAGE ? -1 : d;
}
#endif

int64_t dx_web_start(void) __attribute__((export_name("dx_web_start")));
int64_t dx_web_start(void) {
#ifdef DX_WASM_JSPI
	dx_jspi_sp = dx_wasm_get_sp();
#endif
	size_t argc = 0, size = 0;
	char **argv = NULL, *buf = NULL;
	if (__wasi_args_sizes_get(&argc, &size) == 0 && argc > 0) {
		argv = calloc(argc + 1, sizeof *argv);
		buf = malloc(size);
		if (argv == NULL || buf == NULL || __wasi_args_get((uint8_t **)argv, (uint8_t *)buf) != 0) exit(2);
	}
	int r = dx_wasi_init((int)argc, argv);
	if (r != 0) exit(r);
	dx_wasm_in_page = true;
	dx_wasm_main = dx_task_new(dx_wasm_main_task, NULL);
	dx_ready(dx_wasm_main);
#ifdef DX_WASM_JSPI
	/* The page runs it, through dx_jspi_pick. */
	return 0;
#else
	return dx_web_resume();
#endif
}
#endif
